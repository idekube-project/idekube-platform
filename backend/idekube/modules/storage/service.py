from uuid import UUID

from sqlalchemy import func, select
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import authz, db, reconcile, settings
from idekube.core.errors import AppError, Conflict, NotFound
from idekube.core.reconcile import Outcome
from idekube.core.settings import Section
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.modules.audit.service import record
from idekube.modules.user import service as users
from idekube.modules.user.models import User
from idekube.worker import registry

from .models import Volume
from .schemas import VolumeCreate, VolumeUpdate


class StorageSettings(Section):
    name = "storage"
    title = "Storage"

    storage_classes: list[str] = []
    """Storage classes users may choose from; empty allows only the cluster default."""


MANAGE = "storage:manage"


async def get(session: AsyncSession, actor: User, volume_id: str, *, write: bool = False) -> Volume:
    volume = await session.get(Volume, volume_id)
    if volume is None or (volume.owner_id != actor.id and not authz.allows(actor.role, MANAGE)):
        raise NotFound("volume not found")
    if write:
        await users.lock_owner(session, volume.owner_id, volume)
        if volume.deleted_at is not None:
            raise NotFound("volume not found")
    return volume


def new(owner_id: UUID, name: str, size_mb: int, storage_class: str = "", **attrs: object) -> Volume:
    if storage_class and storage_class not in settings.get(StorageSettings).storage_classes:
        raise AppError(f"storage class '{storage_class}' is not offered", code="unknown_storage_class")
    return Volume(owner_id=owner_id, name=name, size_mb=size_mb, storage_class=storage_class, **attrs)


async def create(session: AsyncSession, actor: User, owner_id: UUID, data: VolumeCreate) -> Volume:
    await users.lock_owner(session, owner_id)
    await users.check_quota(session, owner_id, storage_mb=data.size_mb)
    volume = new(owner_id, data.name, data.size_mb, data.storage_class)
    session.add(volume)
    await session.flush()
    reconcile.request(session, volume)
    record(session, actor, "volume.create", volume.id, name=volume.name, size_mb=volume.size_mb)
    return volume


async def update(session: AsyncSession, actor: User, volume: Volume, data: VolumeUpdate) -> Volume:
    if data.name:
        volume.name = data.name
    if data.size_mb and data.size_mb != volume.size_mb:
        if data.size_mb < volume.size_mb:
            raise AppError("a volume cannot shrink", code="volume_shrink")
        await users.check_quota(session, volume.owner_id, storage_mb=data.size_mb - volume.size_mb)
        volume.size_mb = data.size_mb
        reconcile.request(session, volume)
    await session.flush()
    record(session, actor, "volume.update", volume.id, name=volume.name, size_mb=volume.size_mb)
    return volume


def mark_deleted(session: AsyncSession, volume: Volume) -> None:
    volume.deleted_at = db.now()
    volume.phase = "deleting"
    volume.workspace_id = None
    reconcile.request(session, volume)


async def delete(session: AsyncSession, actor: User | None, volume: Volume) -> None:
    if volume.workspace_id:
        raise Conflict("detach the volume from its workspace first", code="volume_attached")
    mark_deleted(session, volume)
    record(session, actor, "volume.delete", volume.id, name=volume.name)


async def usage(session: AsyncSession, owner_id: UUID) -> dict[str, int]:
    total = await session.scalar(
        select(func.coalesce(func.sum(Volume.size_mb), 0)).where(
            Volume.owner_id == owner_id, Volume.deleted_at.is_(None)
        )
    )
    return {"storage_mb": int(total or 0)}


async def release(session: AsyncSession, owner_id: UUID) -> None:
    for volume in await session.scalars(
        select(Volume).where(Volume.owner_id == owner_id, Volume.deleted_at.is_(None))
    ):
        mark_deleted(session, volume)


_PHASES = {pb.PHASE_READY: "ready", pb.PHASE_PENDING: "pending", pb.PHASE_FAILED: "failed"}


async def handle(volume: Volume) -> Outcome:
    driver = registry.get(volume.cluster)
    if volume.deleted_at is not None:
        seen = await driver.delete_volume(volume.id)
        return Outcome("deleting", seen.message, reconcile.RETRY, gone=seen.phase == pb.PHASE_ABSENT)
    seen = await driver.apply_volume(
        pb.VolumeSpec(id=volume.id, size_mb=volume.size_mb, storage_class=volume.storage_class)
    )
    # A volume may legitimately stay pending until its first consumer is scheduled.
    return Outcome(
        _PHASES[seen.phase], seen.message, None if seen.phase == pb.PHASE_READY else reconcile.RETRY * 3
    )


async def finalize(session: AsyncSession, volume: Volume) -> None:
    await session.delete(volume)
