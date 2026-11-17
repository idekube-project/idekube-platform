from typing import Annotated, Any
from uuid import UUID

from fastapi import APIRouter, Depends
from sqlalchemy import select

from idekube.core import authz, ownership
from idekube.core.db import Session
from idekube.core.errors import AppError, Forbidden
from idekube.core.pagination import Page, Paging, paginate
from idekube.core.security import hash_password, verify_password
from idekube.modules.audit.service import record

from . import service
from .deps import CurrentUser, require
from .models import User
from .schemas import BatchResult, Me, MeUpdate, Quota, Usage, UserBatch, UserCreate, UserOut, UserUpdate

router = APIRouter(prefix="/v1/users", tags=["users"])

Reader = Annotated[User, Depends(require("user:read"))]
Writer = Annotated[User, Depends(require("user:write"))]


def _me(user: User) -> Me:
    return Me.model_validate(
        {
            **UserOut.model_validate(user).model_dump(),
            "permissions": sorted(authz.permissions_of(user.role)),
            "has_password": user.password_hash is not None,
        }
    )


async def _usage(session: Session, user: User) -> Usage:
    used = await ownership.usage(session, user.id)
    return Usage(quota=service.effective_quota(user), used=Quota(**{k: used[k] for k in Quota.model_fields}))


@router.get("/me", response_model=Me)
async def get_me(user: CurrentUser) -> Any:
    return _me(user)


@router.patch("/me", response_model=Me)
async def update_me(session: Session, user: CurrentUser, data: MeUpdate) -> Any:
    if data.new_password:
        if user.password_hash and not verify_password(data.current_password or "", user.password_hash):
            raise Forbidden("current password is wrong", code="wrong_password")
        user.password_hash = hash_password(data.new_password)
        record(session, user, "user.password_change", user.id)
    for name in data.model_fields_set & {"email", "display_name"}:
        setattr(user, name, getattr(data, name))
    await session.flush()
    return _me(user)


@router.get("/me/usage", response_model=Usage)
async def get_my_usage(session: Session, user: CurrentUser) -> Any:
    return await _usage(session, user)


@router.get("", response_model=Page[UserOut])
async def list_users(
    session: Session, _: Reader, paging: Paging, q: str = "", role: str = "", status: str = ""
) -> Any:
    stmt = select(User).where(User.status != "deleting").order_by(User.created_at.desc(), User.id)
    if q:
        stmt = stmt.where(
            User.username.icontains(q) | User.email.icontains(q) | User.display_name.icontains(q)
        )
    if role:
        stmt = stmt.where(User.role == role)
    if status:
        stmt = stmt.where(User.status == status)
    return await paginate(session, stmt, paging)


@router.post("", response_model=UserOut, status_code=201)
async def create_user(session: Session, actor: Writer, data: UserCreate) -> Any:
    return await service.create(session, actor, data)


@router.post("/batch", response_model=BatchResult)
async def batch_users(session: Session, actor: Writer, data: UserBatch) -> Any:
    result = BatchResult(succeeded=[], failed={})
    for user_id in dict.fromkeys(data.ids):
        try:
            async with session.begin_nested():
                user = await service.get(session, user_id, lock=True)
                if data.action == "delete":
                    await service.delete(session, actor, user)
                else:
                    status = "active" if data.action == "enable" else "disabled"
                    await service.update(session, actor, user, UserUpdate(status=status))
            result.succeeded.append(str(user_id))
        except AppError as exc:
            result.failed[str(user_id)] = exc.message
    return result


@router.get("/{user_id}", response_model=UserOut)
async def get_user(session: Session, _: Reader, user_id: UUID) -> Any:
    return await service.get(session, user_id)


@router.get("/{user_id}/usage", response_model=Usage)
async def get_user_usage(session: Session, _: Reader, user_id: UUID) -> Any:
    return await _usage(session, await service.get(session, user_id))


@router.patch("/{user_id}", response_model=UserOut)
async def update_user(session: Session, actor: Writer, user_id: UUID, data: UserUpdate) -> Any:
    return await service.update(session, actor, await service.get(session, user_id, lock=True), data)


@router.delete("/{user_id}", status_code=204)
async def delete_user(session: Session, actor: Writer, user_id: UUID) -> None:
    await service.delete(session, actor, await service.get(session, user_id, lock=True))
