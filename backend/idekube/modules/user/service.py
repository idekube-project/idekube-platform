from uuid import UUID

from sqlalchemy import func, select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import authz, db, ownership, settings
from idekube.core.errors import Conflict, Forbidden, NotFound, QuotaExceeded
from idekube.core.security import hash_password
from idekube.core.settings import Section
from idekube.modules.audit.service import record

from .models import User
from .schemas import Quota, UserCreate, UserUpdate


class UserSettings(Section):
    name = "users"
    title = "Users"

    default_quota: Quota = Quota()


async def get(session: AsyncSession, user_id: UUID, *, lock: bool = False) -> User:
    user = await session.get(User, user_id, with_for_update=lock)
    if user is None or user.status == "deleting":
        raise NotFound("user not found")
    return user


async def by_username(session: AsyncSession, username: str) -> User | None:
    return await session.scalar(select(User).where(func.lower(User.username) == username.lower()))


async def lock_owner(session: AsyncSession, owner_id: UUID, *rows: object) -> User:
    """Serialize changes to what one user owns, and reload `rows` under the lock.

    Every mutation of an owned resource starts here. Lock order is always
    owner, then workspace, then volume.
    """
    owner = await get(session, owner_id, lock=True)
    for row in rows:
        await session.refresh(row)
    return owner


def effective_quota(user: User) -> Quota:
    return Quota(**user.quota) if user.quota else settings.get(UserSettings).default_quota


async def check_quota(session: AsyncSession, owner_id: UUID, **delta: int) -> None:
    """Fail if adding `delta` would exceed the owner's quota. Call under lock_owner."""
    owner = await get(session, owner_id)
    quota = effective_quota(owner)
    used = await ownership.usage(session, owner_id)
    for dimension, extra in delta.items():
        limit = getattr(quota, dimension)
        if extra > 0 and used[dimension] + extra > limit:
            raise QuotaExceeded(
                f"{dimension} quota exceeded: {used[dimension]} used + {extra} requested > {limit}",
                code=f"quota_exceeded.{dimension}",
            )


def _must_cover(actor: User, role: str) -> None:
    """An actor only manages roles that grant nothing beyond its own permissions."""
    if role not in authz.roles():
        raise NotFound(f"unknown role '{role}'")
    if not all(authz.allows(actor.role, p) for p in authz.permissions_of(role)):
        raise Forbidden(f"role '{role}' is beyond your own permissions")


async def create(session: AsyncSession, actor: User | None, data: UserCreate) -> User:
    if actor:
        _must_cover(actor, data.role)
    user = User(
        username=data.username,
        email=data.email,
        display_name=data.display_name,
        password_hash=hash_password(data.password) if data.password else None,
        role=data.role,
        quota=data.quota.model_dump() if data.quota else None,
    )
    session.add(user)
    try:
        async with session.begin_nested():
            await session.flush()
    except IntegrityError as exc:
        raise Conflict(f"username '{data.username}' is taken", code="username_taken") from exc
    record(session, actor, "user.create", user.id, username=user.username, role=user.role)
    return user


async def update(session: AsyncSession, actor: User, user: User, data: UserUpdate) -> User:
    _must_cover(actor, user.role)
    fields = {
        name: value
        for name, value in data.model_dump(exclude_unset=True).items()
        if value is not None or name in ("email", "quota")
    }
    if actor.id == user.id and fields.keys() & {"role", "status"}:
        raise Forbidden("you cannot change your own role or status")
    if "role" in fields:
        _must_cover(actor, fields["role"])
    if password := fields.pop("password", None):
        user.password_hash = hash_password(password)
    for name, value in fields.items():
        setattr(user, name, value)
    await session.flush()
    record(
        session, actor, "user.update", user.id, username=user.username, fields=sorted(data.model_fields_set)
    )
    return user


async def delete(session: AsyncSession, actor: User, user: User) -> None:
    _must_cover(actor, user.role)
    if actor.id == user.id:
        raise Forbidden("you cannot delete yourself")
    # The row stays until everything it owns is torn down; see collect_deleted.
    user.status = "deleting"
    await ownership.release(session, user.id)
    record(session, actor, "user.delete", user.id, username=user.username)


async def collect_deleted() -> None:
    """Remove users under deletion once nothing references them any more."""
    async with db.transaction() as session:
        for user in await session.scalars(select(User).where(User.status == "deleting")):
            try:
                async with session.begin_nested():
                    await session.delete(user)
            except IntegrityError:
                continue
