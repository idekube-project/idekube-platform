from typing import Any
from urllib.parse import parse_qs, urlencode, urlsplit
from uuid import UUID

import httpx
from fastapi import APIRouter, Request, Response
from fastapi.responses import RedirectResponse
from loguru import logger
from pydantic import BaseModel

from idekube.core import authz, settings
from idekube.core.db import Session
from idekube.core.errors import AppError, Unauthorized
from idekube.core.security import decode_token, encode_token
from idekube.modules.user.models import User
from idekube.modules.workspace import service as workspaces
from idekube.modules.workspace.models import Workspace
from idekube.worker.manifests import SESSION_COOKIE, TICKET_PARAM

from . import oidc, service
from .service import Tokens
from .settings import AuthSettings

router = APIRouter(prefix="/v1/auth", tags=["auth"])


class Credentials(BaseModel):
    username: str
    password: str


class RefreshRequest(BaseModel):
    refresh_token: str


class TicketRequest(BaseModel):
    ticket: str


@router.post("/login", response_model=Tokens)
async def login(session: Session, data: Credentials) -> Any:
    return await service.login(session, data.username, data.password)


@router.post("/refresh", response_model=Tokens)
async def refresh(session: Session, data: RefreshRequest) -> Any:
    """Trade a refresh token for a new pair. The old refresh token stops working."""
    return await service.refresh(session, data.refresh_token)


@router.post("/logout", status_code=204)
async def logout(data: RefreshRequest) -> None:
    await service.logout(data.refresh_token)


@router.get("/oidc/{name}/login", status_code=307, response_class=RedirectResponse)
async def oidc_login(name: str, next: str = "/") -> Any:
    """Start a sign-in with the identity provider `name`; navigate the browser here."""
    return RedirectResponse(await oidc.authorization_url(oidc.provider(name), next))


@router.get("/oidc/{name}/callback", include_in_schema=False)
async def oidc_callback(session: Session, name: str, code: str = "", state: str = "", error: str = "") -> Any:
    ui = oidc.external_url()
    try:
        if error or not code:
            raise AppError(error or "missing code", code="oidc_denied")
        user, next_path = await oidc.authenticate(session, oidc.provider(name), code, state)
        await service.signed_in(session, user, name)
        return RedirectResponse(
            f"{ui}/login/callback?{urlencode({'ticket': await oidc.ticket_for(user), 'next': next_path})}"
        )
    except (AppError, httpx.HTTPError, KeyError, ValueError) as exc:
        logger.warning("sign-in through {} failed: {!r}", name, exc)
        code_ = exc.code if isinstance(exc, AppError) else "oidc_failed"
        return RedirectResponse(f"{ui}/login?{urlencode({'error': code_})}")


@router.post("/exchange", response_model=Tokens)
async def exchange(session: Session, data: TicketRequest) -> Any:
    """Trade the single-use ticket from a provider sign-in for tokens."""
    user_id = await oidc.redeem(data.ticket)
    user = await session.get(User, UUID(user_id)) if user_id else None
    if user is None or user.status != "active":
        raise Unauthorized("invalid or expired ticket", code="invalid_token")
    return await service.issue(user)


@router.get("/workspace", include_in_schema=False)
async def authorize_workspace(session: Session, request: Request) -> Response:
    """Decide whether a request to a workspace may pass; called by the ingress.

    The first request carries a ticket in its query string, which is traded
    for a session cookie scoped to that workspace's host.
    """
    original = urlsplit(request.headers.get("x-original-url", ""))
    workspace_id = (original.hostname or "").split(".")[0]
    audience = workspaces.session_audience(workspace_id)
    ticket = next(iter(parse_qs(original.query).get(TICKET_PARAM, [])), None)
    token = ticket or request.cookies.get(SESSION_COOKIE)
    if not token:
        raise Unauthorized("no workspace session")
    user = await session.get(User, UUID(decode_token(audience, token)["sub"]))
    workspace = await session.get(Workspace, workspace_id)
    if (
        user is None
        or user.status != "active"
        or workspace is None
        or workspace.deleted_at is not None
        or (workspace.owner_id != user.id and not authz.allows(user.role, workspaces.MANAGE))
    ):
        raise Unauthorized("no access to this workspace")
    await workspaces.touch(workspace_id)

    response = Response(status_code=200)
    if ticket:
        ttl = settings.get(AuthSettings).workspace_session_ttl_s
        response.set_cookie(
            SESSION_COOKIE,
            encode_token(audience, str(user.id), ttl),
            max_age=ttl,
            httponly=True,
            samesite="lax",
            secure=original.scheme == "https",
        )
    return response
