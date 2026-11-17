from collections.abc import Awaitable, Callable
from typing import Annotated
from uuid import UUID

from fastapi import Depends
from fastapi.security import HTTPAuthorizationCredentials, HTTPBearer

from idekube.core import authz
from idekube.core.db import Session
from idekube.core.errors import Forbidden, Unauthorized
from idekube.core.security import decode_token

from .models import User

ACCESS = "access"
_bearer = HTTPBearer(auto_error=False)


async def current_user(
    session: Session, credentials: Annotated[HTTPAuthorizationCredentials | None, Depends(_bearer)]
) -> User:
    if credentials is None:
        raise Unauthorized("missing bearer token")
    claims = decode_token(ACCESS, credentials.credentials)
    user = await session.get(User, UUID(claims["sub"]))
    if user is None or user.status != "active":
        raise Unauthorized("account is not active", code="account_inactive")
    return user


CurrentUser = Annotated[User, Depends(current_user)]


def require(permission: str) -> Callable[[User], Awaitable[User]]:
    async def dependency(user: CurrentUser) -> User:
        if not authz.allows(user.role, permission):
            raise Forbidden(f"missing permission '{permission}'")
        return user

    return dependency
