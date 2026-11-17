from typing import Any
from uuid import UUID

from fastapi import APIRouter
from sqlalchemy import select

from idekube.core import authz
from idekube.core.db import Session
from idekube.core.errors import Forbidden
from idekube.core.pagination import Page, Paging, paginate
from idekube.modules.user.deps import CurrentUser

from . import service
from .models import Volume
from .schemas import VolumeCreate, VolumeOut, VolumeUpdate

router = APIRouter(prefix="/v1/volumes", tags=["volumes"])


@router.get("", response_model=Page[VolumeOut])
async def list_volumes(
    session: Session,
    user: CurrentUser,
    paging: Paging,
    q: str = "",
    all: bool = False,
    owner_id: UUID | None = None,
    workspace_id: str = "",
) -> Any:
    stmt = select(Volume).order_by(Volume.created_at.desc(), Volume.id)
    if not (all and authz.allows(user.role, service.MANAGE)):
        stmt = stmt.where(Volume.owner_id == user.id)
    if owner_id:
        stmt = stmt.where(Volume.owner_id == owner_id)
    if workspace_id:
        stmt = stmt.where(Volume.workspace_id == workspace_id)
    if q:
        stmt = stmt.where(Volume.name.icontains(q) | Volume.id.icontains(q))
    return await paginate(session, stmt, paging)


@router.post("", response_model=VolumeOut, status_code=201)
async def create_volume(session: Session, user: CurrentUser, data: VolumeCreate) -> Any:
    owner_id = data.owner_id or user.id
    if owner_id != user.id and not authz.allows(user.role, service.MANAGE):
        raise Forbidden("you can only create volumes for yourself")
    return await service.create(session, user, owner_id, data)


@router.get("/{volume_id}", response_model=VolumeOut)
async def get_volume(session: Session, user: CurrentUser, volume_id: str) -> Any:
    return await service.get(session, user, volume_id)


@router.patch("/{volume_id}", response_model=VolumeOut)
async def update_volume(session: Session, user: CurrentUser, volume_id: str, data: VolumeUpdate) -> Any:
    return await service.update(session, user, await service.get(session, user, volume_id, write=True), data)


@router.delete("/{volume_id}", status_code=204)
async def delete_volume(session: Session, user: CurrentUser, volume_id: str) -> None:
    await service.delete(session, user, await service.get(session, user, volume_id, write=True))
