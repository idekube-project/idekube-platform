from urllib.parse import parse_qs, urlsplit

import httpx
import pytest
from httpx import AsyncClient

from idekube.modules.auth import oidc

ISSUER = "https://sso.example.org"
PROVIDER = {
    "name": "sso",
    "client_id": "idekube",
    "client_secret": "s3cret",
    "issuer": ISSUER,
    "userinfo_path": "entities[0]",
    "username_path": "account",
    "subject_path": "id",
    "user_filter": {"org.id": "26000"},
}


@pytest.fixture
async def idp(api: AsyncClient, admin: dict, monkeypatch) -> dict:
    """An identity provider that signs in whoever `people[code]` says."""
    people: dict[str, dict] = {}

    def handle(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/.well-known/openid-configuration":
            return httpx.Response(
                200,
                json={
                    "authorization_endpoint": f"{ISSUER}/authorize",
                    "token_endpoint": f"{ISSUER}/token",
                    "userinfo_endpoint": f"{ISSUER}/userinfo",
                },
            )
        if request.url.path == "/token":
            form = parse_qs(request.content.decode())
            assert form["client_secret"] == ["s3cret"] and form["code_verifier"][0]
            return httpx.Response(200, json={"access_token": form["code"][0]})
        code = request.headers["authorization"].removeprefix("Bearer ")
        return httpx.Response(200, json={"entities": [people[code]]})

    real = httpx.AsyncClient
    monkeypatch.setattr(
        oidc.httpx, "AsyncClient", lambda **kwargs: real(transport=httpx.MockTransport(handle), **kwargs)
    )
    await api.patch(
        "/v1/settings/platform", json={"external_url": "https://idekube.example.org"}, headers=admin
    )
    await api.patch("/v1/settings/auth", json={"providers": [PROVIDER]}, headers=admin)
    return people


async def _sign_in(api: AsyncClient, code: str) -> dict[str, list[str]]:
    started = await api.get("/v1/auth/oidc/sso/login", params={"next": "/volumes"})
    assert started.status_code == 307
    authorize = urlsplit(started.headers["location"])
    query = parse_qs(authorize.query)
    assert authorize.path == "/authorize" and query["code_challenge_method"] == ["S256"]
    assert query["redirect_uri"] == ["https://idekube.example.org/v1/auth/oidc/sso/callback"]
    done = await api.get("/v1/auth/oidc/sso/callback", params={"code": code, "state": query["state"][0]})
    landed = urlsplit(done.headers["location"])
    return {"path": [landed.path], **parse_qs(landed.query)}


async def test_first_sign_in_creates_the_user_and_later_ones_reuse_it(
    api: AsyncClient, admin: dict, idp: dict
) -> None:
    idp["c1"] = {"id": 42, "account": "carol", "email": "carol@example.org", "org": {"id": "26000"}}
    landed = await _sign_in(api, "c1")
    assert (landed["path"], landed["next"]) == (["/login/callback"], ["/volumes"])
    tokens = (await api.post("/v1/auth/exchange", json={"ticket": landed["ticket"][0]})).json()
    me = (await api.get("/v1/users/me", headers={"Authorization": f"Bearer {tokens['access_token']}"})).json()
    assert (me["username"], me["email"], me["role"], me["has_password"]) == (
        "carol",
        "carol@example.org",
        "user",
        False,
    )
    # A ticket is single-use.
    assert (await api.post("/v1/auth/exchange", json={"ticket": landed["ticket"][0]})).status_code == 401

    # The subject, not the username, identifies the account.
    idp["c2"] = {"id": 42, "account": "carol-renamed", "org": {"id": "26000"}}
    assert "ticket" in await _sign_in(api, "c2")
    assert (await api.get("/v1/users", params={"q": "carol"}, headers=admin)).json()["total"] == 1


async def test_sign_in_is_refused(api: AsyncClient, admin: dict, idp: dict) -> None:
    idp["outsider"] = {"id": 1, "account": "mallory", "org": {"id": "1"}}
    assert (await _sign_in(api, "outsider"))["error"] == ["oidc_filtered"]

    # An upstream account must not take over a local password account of the same name.
    idp["impostor"] = {"id": 2, "account": "admin", "org": {"id": "26000"}}
    assert (await _sign_in(api, "impostor"))["error"] == ["oidc_username_taken"]

    # An account provisioned without a password is linked on first sign-in.
    await api.post("/v1/users", json={"username": "dave", "role": "admin"}, headers=admin)
    idp["dave"] = {"id": 3, "account": "dave", "org": {"id": "26000"}}
    landed = await _sign_in(api, "dave")
    tokens = (await api.post("/v1/auth/exchange", json={"ticket": landed["ticket"][0]})).json()
    me = (await api.get("/v1/users/me", headers={"Authorization": f"Bearer {tokens['access_token']}"})).json()
    assert me["role"] == "admin"

    replayed = await api.get("/v1/auth/oidc/sso/callback", params={"code": "dave", "state": "forged"})
    assert parse_qs(urlsplit(replayed.headers["location"]).query)["error"] == ["oidc_state"]
