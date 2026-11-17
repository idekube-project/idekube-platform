import time
from datetime import timedelta
from typing import Literal
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit
from uuid import UUID

import sqlalchemy as sa
from sqlalchemy import bindparam, func, select
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import authz, bus, db, reconcile, settings
from idekube.core.errors import AppError, Conflict, NotFound
from idekube.core.reconcile import Outcome
from idekube.core.security import encode_token
from idekube.core.settings import Section
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.modules.audit.service import record
from idekube.modules.storage import service as volumes
from idekube.modules.storage.models import Volume
from idekube.modules.system.settings import PlatformSettings
from idekube.modules.template.models import Template
from idekube.modules.template.schemas import TemplateSpec
from idekube.modules.user import service as users
from idekube.modules.user.models import User
from idekube.worker import registry
from idekube.worker.manifests import TICKET_PARAM

from .models import Workspace
from .schemas import WorkspaceCreate, WorkspaceUpdate

MANAGE = "workspace:manage"
TICKET_TTL_S = 60
_ACTIVITY = bus.key("activity")


class WorkspaceSettings(Section):
    name = "workspaces"
    title = "Workspaces"

    # Workspaces are served on <id>.<domain>; empty disables exposure.
    domain: str = ""
    scheme: Literal["http", "https"] = "https"
    # Default idle timeout of new workspaces; 0 never stops them.
    idle_timeout_s: int = 3600


def session_audience(workspace_id: str) -> str:
    return f"ws:{workspace_id}"


def host(workspace_id: str) -> str:
    domain = settings.get(WorkspaceSettings).domain
    return f"{workspace_id}.{domain}" if domain else ""


def url(workspace_id: str) -> str | None:
    name = host(workspace_id)
    return f"{settings.get(WorkspaceSettings).scheme}://{name}/" if name else None


async def get(session: AsyncSession, actor: User, workspace_id: str, *, write: bool = False) -> Workspace:
    workspace = await session.get(Workspace, workspace_id)
    if workspace is None or (workspace.owner_id != actor.id and not authz.allows(actor.role, MANAGE)):
        raise NotFound("workspace not found")
    if write:
        await users.lock_owner(session, workspace.owner_id, workspace)
        if workspace.deleted_at is not None:
            raise NotFound("workspace not found")
    return workspace


def _compute(workspace: Workspace) -> dict[str, int]:
    return {"cpu_m": workspace.cpu_m, "memory_mb": workspace.memory_mb, "gpu": workspace.gpu}


def _converge(session: AsyncSession, workspace: Workspace) -> None:
    """Record that the workspace must be driven to its desired state again."""
    if workspace.deleted_at is not None:
        workspace.phase = "deleting"
    elif workspace.desired == "running":
        workspace.phase = "starting"
    elif workspace.phase != "stopped":
        workspace.phase = "stopping"
    workspace.status_message = ""
    reconcile.request(session, workspace)


async def _template_spec(session: AsyncSession, template_id: UUID) -> dict:
    template = await session.get(Template, template_id)
    if template is None or not template.enabled:
        raise NotFound("template not found or disabled", code="template_unavailable")
    return template.spec


async def create(session: AsyncSession, actor: User, owner_id: UUID, data: WorkspaceCreate) -> Workspace:
    owner = await users.lock_owner(session, owner_id)
    raw = await _template_spec(session, data.template_id)
    spec = TemplateSpec.model_validate(raw)
    defaults = spec.resources
    workspace = Workspace(
        owner=owner,
        name=data.name,
        description=data.description,
        template_id=data.template_id,
        spec=raw,
        cpu_m=data.cpu_m or defaults.cpu_m,
        memory_mb=data.memory_mb or defaults.memory_mb,
        gpu=defaults.gpu if data.gpu is None else data.gpu,
        desired="running" if data.start else "stopped",
        idle_timeout_s=(
            settings.get(WorkspaceSettings).idle_timeout_s
            if data.idle_timeout_s is None
            else data.idle_timeout_s
        ),
        started_at=db.now() if data.start else None,
    )
    storage_mb = (data.storage_mb or defaults.storage_mb) if spec.home else 0
    await users.check_quota(
        session, owner_id, workspaces=1, storage_mb=storage_mb, **(_compute(workspace) if data.start else {})
    )
    session.add(workspace)
    await session.flush()
    if storage_mb:
        home = volumes.new(
            owner_id,
            f"{data.name} home",
            storage_mb,
            workspace_id=workspace.id,
            mount_path=spec.home,
            auto_delete=True,
        )
        session.add(home)
        await session.flush()
        reconcile.request(session, home)
    _converge(session, workspace)
    await session.flush()
    record(
        session, actor, "workspace.create", workspace.id, name=workspace.name, template=str(data.template_id)
    )
    return workspace


async def update(
    session: AsyncSession, actor: User, workspace: Workspace, data: WorkspaceUpdate
) -> Workspace:
    fields = data.model_dump(exclude_unset=True, exclude_none=True)
    before = _compute(workspace)
    if "template_id" in fields:
        workspace.spec = await _template_spec(session, fields["template_id"])
    for name, value in fields.items():
        setattr(workspace, name, value)
    after = _compute(workspace)
    if workspace.desired == "running":
        await users.check_quota(session, workspace.owner_id, **{k: after[k] - before[k] for k in after})
    if after != before or "template_id" in fields:
        _converge(session, workspace)
    await session.flush()
    record(session, actor, "workspace.update", workspace.id, name=workspace.name, fields=sorted(fields))
    return workspace


async def start(session: AsyncSession, actor: User | None, workspace: Workspace) -> Workspace:
    if workspace.desired != "running":
        await users.check_quota(session, workspace.owner_id, **_compute(workspace))
        if workspace.template_id:
            # A start is the moment a workspace picks up its template's latest revision.
            template = await session.get(Template, workspace.template_id)
            if template is not None and template.enabled:
                workspace.spec = template.spec
        workspace.desired = "running"
        workspace.started_at = workspace.last_active_at = db.now()
        _converge(session, workspace)
        await session.flush()
        record(session, actor, "workspace.start", workspace.id, name=workspace.name)
    return workspace


async def stop(
    session: AsyncSession, actor: User | None, workspace: Workspace, *, reason: str = ""
) -> Workspace:
    if workspace.desired != "stopped":
        workspace.desired = "stopped"
        _converge(session, workspace)
        await session.flush()
        record(session, actor, "workspace.stop", workspace.id, name=workspace.name, reason=reason)
    return workspace


async def delete(session: AsyncSession, actor: User | None, workspace: Workspace) -> None:
    workspace.deleted_at = db.now()
    _converge(session, workspace)
    record(session, actor, "workspace.delete", workspace.id, name=workspace.name)


async def attach(
    session: AsyncSession, actor: User, workspace: Workspace, volume: Volume, path: str
) -> Volume:
    if volume.owner_id != workspace.owner_id:
        raise NotFound("volume not found")
    if volume.workspace_id not in (None, workspace.id):
        raise Conflict("the volume is attached to another workspace", code="volume_attached")
    taken = await session.scalar(
        select(Volume.id).where(
            Volume.workspace_id == workspace.id, Volume.mount_path == path, Volume.id != volume.id
        )
    )
    if taken:
        raise Conflict(f"'{path}' is already used by another volume", code="mount_path_taken")
    volume.workspace_id, volume.mount_path = workspace.id, path
    _converge(session, workspace)
    await session.flush()
    record(session, actor, "workspace.attach", workspace.id, volume=volume.id, path=path)
    return volume


async def detach(session: AsyncSession, actor: User, workspace: Workspace, volume: Volume) -> None:
    if volume.workspace_id != workspace.id:
        raise NotFound("the volume is not attached to this workspace")
    volume.workspace_id, volume.mount_path, volume.auto_delete = None, "", False
    _converge(session, workspace)
    record(session, actor, "workspace.detach", workspace.id, volume=volume.id)


def open_url(actor: User, workspace: Workspace, path: str) -> str:
    """URL that signs `actor` into the workspace: it carries a short-lived ticket
    which the ingress auth endpoint trades for a session cookie."""
    base = url(workspace.id)
    if base is None:
        raise AppError("no workspace domain is configured", code="workspace_domain_unset")
    target = urlsplit(path if path.startswith("/") and not path.startswith("//") else "/")
    ticket = encode_token(session_audience(workspace.id), str(actor.id), TICKET_TTL_S)
    query = urlencode([*parse_qsl(target.query, keep_blank_values=True), (TICKET_PARAM, ticket)])
    scheme, netloc, *_ = urlsplit(base)
    return urlunsplit((scheme, netloc, target.path, query, ""))


async def usage(session: AsyncSession, owner_id: UUID) -> dict[str, int]:
    running = Workspace.desired == "running"
    row = (
        await session.execute(
            select(
                func.count(),
                func.coalesce(func.sum(Workspace.cpu_m).filter(running), 0),
                func.coalesce(func.sum(Workspace.memory_mb).filter(running), 0),
                func.coalesce(func.sum(Workspace.gpu).filter(running), 0),
            ).where(Workspace.owner_id == owner_id, Workspace.deleted_at.is_(None))
        )
    ).one()
    return dict(zip(("workspaces", "cpu_m", "memory_mb", "gpu"), map(int, row), strict=True))


async def release(session: AsyncSession, owner_id: UUID) -> None:
    for workspace in await session.scalars(
        select(Workspace).where(Workspace.owner_id == owner_id, Workspace.deleted_at.is_(None))
    ):
        await delete(session, None, workspace)


async def _worker_spec(workspace: Workspace) -> pb.WorkspaceSpec:
    async with db.transaction() as session:
        owner = await session.get_one(User, workspace.owner_id)
        mounts = (
            await session.scalars(
                select(Volume)
                .where(Volume.workspace_id == workspace.id, Volume.deleted_at.is_(None))
                .order_by(Volume.mount_path)
            )
        ).all()
    spec = TemplateSpec.model_validate(workspace.spec)
    external = settings.get(PlatformSettings).external_url.rstrip("/")
    return pb.WorkspaceSpec(
        id=workspace.id,
        running=workspace.desired == "running",
        image=spec.image,
        port=spec.port,
        command=spec.command,
        args=spec.args,
        env={
            **spec.env,
            "IDEKUBE_WORKSPACE_ID": workspace.id,
            "IDEKUBE_WORKSPACE_NAME": workspace.name,
            "IDEKUBE_USER": owner.username,
            "IDEKUBE_USER_EMAIL": owner.email or "",
        },
        cpu_m=workspace.cpu_m,
        memory_mb=workspace.memory_mb,
        gpu=workspace.gpu,
        gpu_resource=spec.gpu_resource,
        runtime_class=spec.runtime_class,
        mounts=[pb.Mount(volume_id=v.id, path=v.mount_path) for v in mounts],
        host=host(workspace.id),
        labels={"idekube.io/owner": str(workspace.owner_id)},
        signin_url=f"{external}/workspaces/{workspace.id}/open" if external else "",
        public_paths=spec.public_paths,
    )


_FAST = timedelta(seconds=2)
_RUNNING = {
    pb.PHASE_READY: Outcome("running", requeue=timedelta(seconds=60)),
    pb.PHASE_PENDING: Outcome("starting", requeue=_FAST),
    pb.PHASE_FAILED: Outcome("failed", requeue=timedelta(seconds=15)),
}


async def handle(workspace: Workspace) -> Outcome:
    driver = registry.get(workspace.cluster)
    if workspace.deleted_at is not None:
        seen = await driver.delete_workspace(workspace.id)
        return Outcome("deleting", seen.message, _FAST, gone=seen.phase == pb.PHASE_ABSENT)
    seen = await driver.apply_workspace(await _worker_spec(workspace))
    if workspace.desired == "running":
        outcome = _RUNNING[seen.phase]
        return Outcome(outcome.phase, seen.message, outcome.requeue)
    if seen.phase == pb.PHASE_STOPPED:
        return Outcome("stopped")
    return Outcome("stopping", seen.message, _FAST)


async def finalize(session: AsyncSession, workspace: Workspace) -> None:
    for volume in await session.scalars(select(Volume).where(Volume.workspace_id == workspace.id)):
        if volume.auto_delete:
            volumes.mark_deleted(session, volume)
        else:
            volume.workspace_id, volume.mount_path = None, ""
    await session.flush()
    await session.delete(workspace)


async def touch(workspace_id: str) -> None:
    """Note that the workspace is in use. Buffered in Valkey: this is on the
    path of every proxied request and must not write to PostgreSQL."""
    await bus.client().hset(_ACTIVITY, workspace_id, int(time.time()))


async def sweep_idle() -> None:
    async with bus.client().pipeline(transaction=True) as pipe:
        seen, _ = await pipe.hgetall(_ACTIVITY).delete(_ACTIVITY).execute()
    async with db.transaction() as session:
        if seen:
            table = Workspace.__table__
            seen_at = func.to_timestamp(bindparam("ts"))
            await (await session.connection()).execute(
                sa.update(table)
                .where(table.c.id == bindparam("wid"))
                .values(last_active_at=func.greatest(table.c.last_active_at, seen_at)),
                [{"wid": wid, "ts": int(ts)} for wid, ts in seen.items()],
            )
        idle = await session.scalars(
            select(Workspace)
            .where(
                Workspace.desired == "running",
                Workspace.deleted_at.is_(None),
                Workspace.idle_timeout_s > 0,
                Workspace.last_active_at
                < func.now() - func.make_interval(0, 0, 0, 0, 0, 0, Workspace.idle_timeout_s),
            )
            .with_for_update(skip_locked=True, of=Workspace)
        )
        for workspace in idle:
            await stop(session, None, workspace, reason="idle")
