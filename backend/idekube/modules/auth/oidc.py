"""Sign-in through external identity providers (authorization code + PKCE)."""

import base64
import hashlib
import json
import secrets
from typing import Any
from urllib.parse import urlencode

import httpx
from jsonpath_ng import parse
from mongoquery import Query
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import bus, settings
from idekube.core.errors import AppError, Forbidden, NotFound
from idekube.modules.system.settings import PlatformSettings
from idekube.modules.user import service as users
from idekube.modules.user.models import User, UserIdentity
from idekube.modules.user.schemas import UserCreate

from .settings import AuthSettings, Provider

STATE_TTL_S = 600
TICKET_TTL_S = 60


def provider(name: str) -> Provider:
    found = next((p for p in settings.get(AuthSettings).providers if p.name == name), None)
    if found is None:
        raise NotFound(f"unknown identity provider '{name}'")
    return found


def external_url() -> str:
    url = settings.get(PlatformSettings).external_url.rstrip("/")
    if not url:
        raise AppError("platform.external_url is not configured", code="external_url_unset")
    return url


def _callback_url(p: Provider) -> str:
    return f"{external_url()}/v1/auth/oidc/{p.name}/callback"


async def _endpoints(p: Provider, http: httpx.AsyncClient) -> dict[str, str]:
    explicit = {
        "authorization_endpoint": p.authorization_url,
        "token_endpoint": p.token_url,
        "userinfo_endpoint": p.userinfo_url,
    }
    if all(explicit.values()) or not p.issuer:
        return explicit
    discovered = (
        await http.get(f"{p.issuer.rstrip('/')}/.well-known/openid-configuration")
    ).raise_for_status()
    return {key: value or discovered.json()[key] for key, value in explicit.items()}


async def authorization_url(p: Provider, next_path: str) -> str:
    state, verifier = secrets.token_urlsafe(24), secrets.token_urlsafe(48)
    await bus.client().set(
        bus.key("oidc", "state", state), json.dumps({"verifier": verifier, "next": next_path}), ex=STATE_TTL_S
    )
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    async with httpx.AsyncClient(timeout=10) as http:
        endpoints = await _endpoints(p, http)
    query = {
        "response_type": "code",
        "client_id": p.client_id,
        "redirect_uri": _callback_url(p),
        "scope": " ".join(p.scopes),
        "state": state,
        "code_challenge": challenge,
        "code_challenge_method": "S256",
    }
    return f"{endpoints['authorization_endpoint']}?{urlencode(query)}"


def _pick(document: Any, path: str) -> Any:
    found = parse(path).find(document)
    return found[0].value if found else None


async def _userinfo(p: Provider, code: str, verifier: str) -> dict[str, Any]:
    async with httpx.AsyncClient(timeout=10) as http:
        endpoints = await _endpoints(p, http)
        token = await http.post(
            endpoints["token_endpoint"],
            data={
                "grant_type": "authorization_code",
                "code": code,
                "redirect_uri": _callback_url(p),
                "client_id": p.client_id,
                "client_secret": p.client_secret.get_secret_value(),
                "code_verifier": verifier,
            },
        )
        token.raise_for_status()
        info = await http.get(
            endpoints["userinfo_endpoint"],
            headers={"Authorization": f"Bearer {token.json()['access_token']}"},
        )
        info.raise_for_status()
    document = _pick(info.json(), p.userinfo_path)
    if not isinstance(document, dict):
        raise Forbidden("the identity provider returned no user", code="oidc_no_user")
    return document


async def authenticate(session: AsyncSession, p: Provider, code: str, state: str) -> tuple[User, str]:
    """Complete the flow; returns the local user and the path to continue to."""
    saved = await bus.client().getdel(bus.key("oidc", "state", state))
    if saved is None:
        raise Forbidden("the sign-in attempt expired, try again", code="oidc_state")
    pending = json.loads(saved)
    info = await _userinfo(p, code, pending["verifier"])
    if not Query(p.user_filter).match(info):
        raise Forbidden("this account is not allowed to sign in", code="oidc_filtered")

    username = _pick(info, p.username_path)
    subject = str(_pick(info, p.subject_path) or username or "")
    if not subject or not username:
        raise Forbidden("the identity provider returned no username", code="oidc_no_user")

    identity = await session.get(UserIdentity, (p.name, subject))
    if identity is not None:
        user = await users.get(session, identity.user_id)
    else:
        user = await users.by_username(session, str(username))
        if user is None:
            user = await users.create(
                session,
                None,
                UserCreate(
                    username=str(username),
                    email=_pick(info, p.email_path) or None,
                    display_name=str(_pick(info, p.display_name_path) or "")[:128],
                ),
            )
        elif user.password_hash is not None:
            # Linking by name would hand a password account to whoever holds that name upstream.
            raise Forbidden("the username belongs to a local account", code="oidc_username_taken")
        session.add(UserIdentity(provider=p.name, subject=subject, user_id=user.id))
    if user.status != "active":
        raise Forbidden("account is not active", code="account_inactive")
    return user, pending["next"]


async def ticket_for(user: User) -> str:
    ticket = secrets.token_urlsafe(32)
    await bus.client().set(bus.key("oidc", "ticket", ticket), str(user.id), ex=TICKET_TTL_S)
    return ticket


async def redeem(ticket: str) -> str | None:
    return await bus.client().getdel(bus.key("oidc", "ticket", ticket))
