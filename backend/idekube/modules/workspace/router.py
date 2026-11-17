from typing import Any
from uuid import UUID

from fastapi import APIRouter
from sqlalchemy import select

from idekube.core import authz
from idekube.core.db import Session
from idekube.core.errors import AppError, Forbidden
from idekube.core.pagination import Page, Paging, paginate
from idekube.modules.storage import service as volumes
from idekube.modules.storage.schemas import VolumeOut
from idekube.modules.user.deps import CurrentUser
from idekube.modules.user.models import User
from idekube.modules.user.schemas import BatchResult

from . import service
from .models import Workspace
from .schemas import (
    Mount,
    SessionOut,
    SessionRequest,
    WorkspaceBatch,
    WorkspaceCreate,
    WorkspaceOut,
    WorkspaceUpdate,
)

router = APIRouter(prefix="/v1/workspaces", tags=["workspaces"])


def _out(workspace: Workspace) -> WorkspaceOut:
    out = WorkspaceOut.model_validate(workspace)
    out.url = service.url(workspace.id)
    return out


@router.get("", response_model=Page[WorkspaceOut])
async def list_workspaces(
    session: Session,
    user: CurrentUser,
    paging: Paging,
    q: str = "",
    phase: str = "",
    all: bool = False,
    owner_id: UUID | None = None,
) -> Any:
    stmt = select(Workspace).order_by(Workspace.created_at.desc(), Workspace.id)
    if not (all and authz.allows(user.role, service.MANAGE)):
        stmt = stmt.where(Workspace.owner_id == user.id)
    if owner_id:
        stmt = stmt.where(Workspace.owner_id == owner_id)
    if phase:
        stmt = stmt.where(Workspace.phase == phase)
    if q:
        stmt = stmt.where(
            Workspace.name.icontains(q)
            | Workspace.id.icontains(q)
            | Workspace.owner.has(User.username.icontains(q))
        )
    page = await paginate(session, stmt, paging)
    return {"items": [_out(w) for w in page["items"]], "total": page["total"]}


@router.post("", response_model=WorkspaceOut, status_code=201)
async def create_workspace(session: Session, user: CurrentUser, data: WorkspaceCreate) -> Any:
    owner_id = data.owner_id or user.id
    if owner_id != user.id and not authz.allows(user.role, service.MANAGE):
        raise Forbidden("you can only create workspaces for yourself")
    return _out(await service.create(session, user, owner_id, data))


@router.post("/batch", response_model=BatchResult)
async def batch_workspaces(session: Session, user: CurrentUser, data: WorkspaceBatch) -> Any:
    action = {"start": service.start, "stop": service.stop, "delete": service.delete}[data.action]
    result = BatchResult(succeeded=[], failed={})
    for workspace_id in dict.fromkeys(data.ids):
        try:
            async with session.begin_nested():
                await action(session, user, await service.get(session, user, workspace_id, write=True))
            result.succeeded.append(workspace_id)
        except AppError as exc:
            result.failed[workspace_id] = exc.message
    return result


@router.get("/{workspace_id}", response_model=WorkspaceOut)
async def get_workspace(session: Session, user: CurrentUser, workspace_id: str) -> Any:
    return _out(await service.get(session, user, workspace_id))


@router.patch("/{workspace_id}", response_model=WorkspaceOut)
async def update_workspace(
    session: Session, user: CurrentUser, workspace_id: str, data: WorkspaceUpdate
) -> Any:
    workspace = await service.get(session, user, workspace_id, write=True)
    return _out(await service.update(session, user, workspace, data))


@router.post("/{workspace_id}/start", response_model=WorkspaceOut)
async def start_workspace(session: Session, user: CurrentUser, workspace_id: str) -> Any:
    return _out(
        await service.start(session, user, await service.get(session, user, workspace_id, write=True))
    )


@router.post("/{workspace_id}/stop", response_model=WorkspaceOut)
async def stop_workspace(session: Session, user: CurrentUser, workspace_id: str) -> Any:
    return _out(await service.stop(session, user, await service.get(session, user, workspace_id, write=True)))


@router.delete("/{workspace_id}", status_code=204)
async def delete_workspace(session: Session, user: CurrentUser, workspace_id: str) -> None:
    await service.delete(session, user, await service.get(session, user, workspace_id, write=True))


@router.post("/{workspace_id}/session", response_model=SessionOut)
async def open_workspace(session: Session, user: CurrentUser, workspace_id: str, data: SessionRequest) -> Any:
    workspace = await service.get(session, user, workspace_id)
    return SessionOut(url=service.open_url(user, workspace, data.path))


@router.put("/{workspace_id}/volumes/{volume_id}", response_model=VolumeOut)
async def attach_volume(
    session: Session, user: CurrentUser, workspace_id: str, volume_id: str, data: Mount
) -> Any:
    workspace = await service.get(session, user, workspace_id, write=True)
    volume = await volumes.get(session, user, volume_id, write=True)
    return await service.attach(session, user, workspace, volume, data.mount_path)


@router.delete("/{workspace_id}/volumes/{volume_id}", status_code=204)
async def detach_volume(session: Session, user: CurrentUser, workspace_id: str, volume_id: str) -> None:
    workspace = await service.get(session, user, workspace_id, write=True)
    volume = await volumes.get(session, user, volume_id, write=True)
    await service.detach(session, user, workspace, volume)
