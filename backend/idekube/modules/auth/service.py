import hashlib
import secrets
from uuid import UUID

from pydantic import BaseModel
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import authz, bus, db, settings
from idekube.core.errors import Unauthorized
from idekube.core.security import encode_token, hash_password, verify_password
from idekube.modules.audit.service import record
from idekube.modules.user import service as users
from idekube.modules.user.deps import ACCESS
from idekube.modules.user.models import User

from .settings import AuthSettings

# Verified when the account does not exist, so that the response time does not reveal it.
_DUMMY_HASH = hash_password(secrets.token_hex(16))


class Tokens(BaseModel):
    access_token: str
    refresh_token: str
    token_type: str = "bearer"
    # Lifetime of the access token in seconds.
    expires_in: int


def _refresh_key(token: str) -> str:
    return bus.key("refresh", hashlib.sha256(token.encode()).hexdigest())


async def issue(user: User) -> Tokens:
    cfg = settings.get(AuthSettings)
    refresh_token = secrets.token_urlsafe(32)
    await bus.client().set(_refresh_key(refresh_token), str(user.id), ex=cfg.refresh_token_ttl_s)
    return Tokens(
        access_token=encode_token(ACCESS, str(user.id), cfg.access_token_ttl_s),
        refresh_token=refresh_token,
        expires_in=cfg.access_token_ttl_s,
    )


async def login(session: AsyncSession, username: str, password: str) -> Tokens:
    user = await users.by_username(session, username)
    verified = verify_password(password, user.password_hash if user and user.password_hash else _DUMMY_HASH)
    allowed = user is not None and (
        settings.get(AuthSettings).password_login or authz.allows(user.role, "settings:write")
    )
    if not (user and verified and allowed and user.status == "active"):
        # Recorded on its own: the request's transaction is about to roll back.
        async with db.transaction() as audit:
            record(audit, user, "auth.login_failed", username)
        raise Unauthorized("wrong username or password", code="invalid_credentials")
    return await signed_in(session, user, "password")


async def signed_in(session: AsyncSession, user: User, method: str) -> Tokens:
    user.last_login_at = db.now()
    record(session, user, "auth.login", user.id, method=method)
    return await issue(user)


async def refresh(session: AsyncSession, refresh_token: str) -> Tokens:
    # GETDEL makes the token single-use even when two requests race for it.
    user_id = await bus.client().getdel(_refresh_key(refresh_token))
    user = await session.get(User, UUID(user_id)) if user_id else None
    if user is None or user.status != "active":
        raise Unauthorized("invalid or expired refresh token", code="invalid_token")
    return await issue(user)


async def logout(refresh_token: str) -> None:
    await bus.client().delete(_refresh_key(refresh_token))
