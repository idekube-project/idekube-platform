import asyncio

from httpx import AsyncClient

from idekube.core import db, settings
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.modules.user import service as users
from idekube.modules.workspace import service as workspaces
from idekube.modules.workspace.models import Workspace
from idekube.worker.manifests import SESSION_COOKIE, ClusterSettings

from .conftest import ADMIN, FakeDriver, login, reconcile


async def _workspace(api: AsyncClient, headers: dict, template: str, **extra: object) -> dict:
    response = await api.post(
        "/v1/workspaces", json={"name": "dev", "template_id": template, **extra}, headers=headers
    )
    assert response.status_code == 201, response.text
    return response.json()


async def test_login_refresh_logout(api: AsyncClient) -> None:
    assert (await api.post("/v1/auth/login", json={**ADMIN, "password": "nope"})).status_code == 401
    tokens = (await api.post("/v1/auth/login", json=ADMIN)).json()
    rotated = await api.post("/v1/auth/refresh", json={"refresh_token": tokens["refresh_token"]})
    assert rotated.status_code == 200
    # A refresh token works once.
    assert (
        await api.post("/v1/auth/refresh", json={"refresh_token": tokens["refresh_token"]})
    ).status_code == 401
    await api.post("/v1/auth/logout", json={"refresh_token": rotated.json()["refresh_token"]})
    again = await api.post("/v1/auth/refresh", json={"refresh_token": rotated.json()["refresh_token"]})
    assert again.status_code == 401

    me = await api.get("/v1/users/me", headers={"Authorization": f"Bearer {tokens['access_token']}"})
    assert me.json()["permissions"] == ["*"]
    failures = await api.get(
        "/v1/audit", params={"action": "auth.login_failed"}, headers=await login(api, **ADMIN)
    )
    assert failures.json()["total"] == 1


async def test_permissions_follow_roles(api: AsyncClient, admin: dict, alice: dict) -> None:
    assert (await api.get("/v1/users", headers=alice)).status_code == 403
    assert (await api.get("/v1/settings", headers=alice)).status_code == 403
    assert (await api.get("/v1/users")).status_code == 401

    promoted = await api.post(
        "/v1/users", json={"username": "bob", "password": "bob-password", "role": "admin"}, headers=admin
    )
    bob = await login(api, "bob", "bob-password")
    # An admin cannot hand out or touch a role that exceeds its own.
    assert (
        await api.post("/v1/users", json={"username": "eve", "role": "super_admin"}, headers=bob)
    ).status_code == 403
    root = (await api.get("/v1/users", params={"q": "admin", "role": "super_admin"}, headers=bob)).json()[
        "items"
    ][0]
    assert (
        await api.patch(f"/v1/users/{root['id']}", json={"status": "disabled"}, headers=bob)
    ).status_code == 403
    assert (
        await api.patch(f"/v1/users/{promoted.json()['id']}", json={"role": "user"}, headers=bob)
    ).status_code == 403
    assert (await api.post("/v1/users", json={"username": "ALICE"}, headers=admin)).status_code == 409


async def test_workspace_lifecycle(api: AsyncClient, alice: dict, template: str, driver: FakeDriver) -> None:
    created = await _workspace(api, alice, template)
    assert (created["phase"], created["owner_name"], created["url"]) == ("starting", "alice", None)
    await reconcile()

    wid = created["id"]
    spec = driver.workspaces[wid]
    assert spec.running and spec.cpu_m == 1000 and spec.env["IDEKUBE_USER"] == "alice"

    # Renaming must not touch what the worker runs, or it would restart the workspace.
    await api.patch(f"/v1/workspaces/{created['id']}", json={"name": "renamed"}, headers=alice)
    await reconcile()
    assert driver.workspaces[created["id"]] == spec
    (home,) = (await api.get("/v1/volumes", params={"workspace_id": wid}, headers=alice)).json()["items"]
    assert (home["phase"], home["size_mb"], home["auto_delete"]) == ("ready", 1024, True)
    assert [(m.volume_id, m.path) for m in spec.mounts] == [(home["id"], "/home/idekube")]
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "running"

    assert (await api.post(f"/v1/workspaces/{wid}/stop", headers=alice)).json()["phase"] == "stopping"
    await reconcile()
    assert not driver.workspaces[wid].running
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "stopped"

    # Resources can change at any time; the worker receives the new spec.
    resized = await api.patch(f"/v1/workspaces/{wid}", json={"cpu_m": 2000}, headers=alice)
    assert resized.status_code == 200
    await api.post(f"/v1/workspaces/{wid}/start", headers=alice)
    await reconcile()
    assert driver.workspaces[wid].cpu_m == 2000 and driver.workspaces[wid].running

    assert (await api.delete(f"/v1/workspaces/{wid}", headers=alice)).status_code == 204
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "deleting"
    await reconcile()
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).status_code == 404
    assert wid not in driver.workspaces and home["id"] not in driver.volumes
    assert (await api.get("/v1/volumes", headers=alice)).json()["total"] == 0


async def test_failure_is_reported_and_recovers(
    api: AsyncClient, alice: dict, template: str, driver: FakeDriver
) -> None:
    driver.forced = pb.Observation(phase=pb.PHASE_FAILED, message="ImagePullBackOff: no such image")
    wid = (await _workspace(api, alice, template))["id"]
    from idekube.modules.registry import workspace as module

    await module.reconcilers[0].run_once()
    seen = (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()
    assert (seen["phase"], seen["status_message"]) == ("failed", "ImagePullBackOff: no such image")

    driver.forced = None
    async with db.transaction() as session:
        (await session.get_one(Workspace, wid)).reconcile_at = None
    await api.post(f"/v1/workspaces/{wid}/stop", headers=alice)
    await api.post(f"/v1/workspaces/{wid}/start", headers=alice)
    await reconcile()
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "running"


async def test_quota_holds_under_concurrency(
    api: AsyncClient, admin: dict, alice: dict, template: str
) -> None:
    me = (await api.get("/v1/users/me", headers=alice)).json()
    quota = {"workspaces": 2, "cpu_m": 8000, "memory_mb": 8192, "storage_mb": 8192, "gpu": 0}
    assert (await api.patch(f"/v1/users/{me['id']}", json={"quota": quota}, headers=admin)).status_code == 200

    responses = await asyncio.gather(
        *(
            api.post("/v1/workspaces", json={"name": f"w{i}", "template_id": template}, headers=alice)
            for i in range(6)
        )
    )
    assert sorted(r.status_code for r in responses) == [201, 201, 422, 422, 422, 422]
    assert {r.json()["code"] for r in responses if r.status_code == 422} == {"quota_exceeded.workspaces"}
    usage = (await api.get("/v1/users/me/usage", headers=alice)).json()
    assert usage["used"] == {"workspaces": 2, "cpu_m": 2000, "memory_mb": 2048, "storage_mb": 2048, "gpu": 0}

    # A stopped workspace gives its compute back but keeps its storage.
    first = responses[[r.status_code for r in responses].index(201)].json()["id"]
    await api.post(f"/v1/workspaces/{first}/stop", headers=alice)
    usage = (await api.get("/v1/users/me/usage", headers=alice)).json()
    assert (usage["used"]["cpu_m"], usage["used"]["storage_mb"]) == (1000, 2048)
    too_big = await api.patch(f"/v1/workspaces/{first}", json={"memory_mb": 9000}, headers=alice)
    assert too_big.status_code == 200
    assert (await api.post(f"/v1/workspaces/{first}/start", headers=alice)).json()[
        "code"
    ] == "quota_exceeded.memory_mb"


async def test_isolation_between_users(api: AsyncClient, admin: dict, alice: dict, template: str) -> None:
    await api.post("/v1/users", json={"username": "bob", "password": "bob-password"}, headers=admin)
    bob = await login(api, "bob", "bob-password")
    wid = (await _workspace(api, alice, template))["id"]

    assert (await api.get(f"/v1/workspaces/{wid}", headers=bob)).status_code == 404
    assert (await api.delete(f"/v1/workspaces/{wid}", headers=bob)).status_code == 404
    assert (await api.get("/v1/workspaces", params={"all": True}, headers=bob)).json()["total"] == 0
    assert (await api.get("/v1/workspaces", params={"all": True, "q": "ali"}, headers=admin)).json()[
        "total"
    ] == 1
    assert (await api.get("/v1/workspaces", headers=admin)).json()["total"] == 0

    batch = await api.post(
        "/v1/workspaces/batch", json={"ids": [wid, "missing"], "action": "stop"}, headers=admin
    )
    assert batch.json() == {"succeeded": [wid], "failed": {"missing": "workspace not found"}}


async def test_volumes(api: AsyncClient, alice: dict, template: str, driver: FakeDriver) -> None:
    wid = (await _workspace(api, alice, template, start=False))["id"]
    data = (await api.post("/v1/volumes", json={"name": "data", "size_mb": 512}, headers=alice)).json()
    attached = await api.put(
        f"/v1/workspaces/{wid}/volumes/{data['id']}", json={"mount_path": "/data"}, headers=alice
    )
    assert attached.status_code == 200
    clash = (await api.post("/v1/volumes", json={"name": "other", "size_mb": 512}, headers=alice)).json()
    taken = await api.put(
        f"/v1/workspaces/{wid}/volumes/{clash['id']}", json={"mount_path": "/data"}, headers=alice
    )
    assert taken.json()["code"] == "mount_path_taken"
    await reconcile()
    assert sorted(m.path for m in driver.workspaces[wid].mounts) == ["/data", "/home/idekube"]

    assert (await api.delete(f"/v1/volumes/{data['id']}", headers=alice)).json()["code"] == "volume_attached"
    assert (await api.patch(f"/v1/volumes/{data['id']}", json={"size_mb": 256}, headers=alice)).json()[
        "code"
    ] == "volume_shrink"
    assert (
        await api.patch(f"/v1/volumes/{data['id']}", json={"size_mb": 1024}, headers=alice)
    ).status_code == 200
    huge = await api.post("/v1/volumes", json={"name": "huge", "size_mb": 10**7}, headers=alice)
    assert huge.json()["code"] == "quota_exceeded.storage_mb"

    # Deleting the workspace removes its home volume and leaves the user's own volume.
    await api.delete(f"/v1/workspaces/{wid}", headers=alice)
    await reconcile()
    left = (await api.get("/v1/volumes", headers=alice)).json()["items"]
    assert sorted((v["name"], v["workspace_id"]) for v in left) == [("data", None), ("other", None)]
    assert set(driver.volumes) == {data["id"], clash["id"]}


async def test_deleting_a_user_releases_everything(
    api: AsyncClient, admin: dict, alice: dict, template: str, driver: FakeDriver
) -> None:
    await _workspace(api, alice, template)
    await api.post("/v1/volumes", json={"name": "data", "size_mb": 512}, headers=alice)
    await reconcile()
    me = (await api.get("/v1/users/me", headers=alice)).json()

    assert (await api.delete(f"/v1/users/{me['id']}", headers=admin)).status_code == 204
    assert (await api.get("/v1/users/me", headers=alice)).status_code == 401
    await users.collect_deleted()
    async with db.transaction() as session:
        assert await users.by_username(session, "alice") is not None
    await reconcile()
    await users.collect_deleted()
    async with db.transaction() as session:
        assert await users.by_username(session, "alice") is None
    assert not driver.workspaces and not driver.volumes
    assert (await api.get("/v1/audit", params={"q": "alice"}, headers=admin)).json()["total"] > 0


async def test_settings_are_typed_masked_and_live(api: AsyncClient, admin: dict) -> None:
    provider = {
        "name": "sso",
        "client_id": "idekube",
        "client_secret": "s3cret",
        "issuer": "https://sso.example.org",
    }
    saved = await api.patch("/v1/settings/auth", json={"providers": [provider]}, headers=admin)
    assert saved.json()["value"]["providers"][0]["client_secret"] == settings.MASK
    assert (await api.get("/v1/meta")).json()["providers"] == [{"name": "sso", "display_name": "sso"}]

    # Sending the mask back keeps the secret.
    masked = saved.json()["value"]["providers"]
    masked[0]["display_name"] = "Company SSO"
    await api.patch("/v1/settings/auth", json={"providers": masked}, headers=admin)
    from idekube.modules.auth.settings import AuthSettings

    live = settings.get(AuthSettings).providers[0]
    assert (live.display_name, live.client_secret.get_secret_value()) == ("Company SSO", "s3cret")

    assert (
        await api.patch("/v1/settings/cluster", json={"image_pull_policy": "Sometimes"}, headers=admin)
    ).status_code == 422
    assert (await api.patch("/v1/settings/nope", json={}, headers=admin)).status_code == 404
    await api.patch("/v1/settings/cluster", json={"ingress_class": "traefik"}, headers=admin)
    assert settings.get(ClusterSettings).ingress_class == "traefik"


async def test_workspace_access_and_idle_stop(
    api: AsyncClient, admin: dict, alice: dict, template: str
) -> None:
    await api.patch("/v1/settings/workspaces", json={"domain": "ws.example.org"}, headers=admin)
    workspace = await _workspace(api, alice, template, idle_timeout_s=600)
    wid = workspace["id"]
    assert workspace["url"] == f"https://{wid}.ws.example.org/"
    await reconcile()

    origin = f"https://{wid}.ws.example.org"
    assert (await api.get("/v1/auth/workspace", headers={"X-Original-URL": f"{origin}/"})).status_code == 401
    url = (
        await api.post(f"/v1/workspaces/{wid}/session", json={"path": "/coder?folder=/x"}, headers=alice)
    ).json()["url"]
    assert url.startswith(f"{origin}/coder?folder=%2Fx&idekube_ticket=")
    granted = await api.get("/v1/auth/workspace", headers={"X-Original-URL": url})
    assert granted.status_code == 200
    cookie = granted.cookies[SESSION_COOKIE]

    by_cookie = {"X-Original-URL": f"{origin}/any", "Cookie": f"{SESSION_COOKIE}={cookie}"}
    assert (await api.get("/v1/auth/workspace", headers=by_cookie)).status_code == 200
    # A session is bound to one workspace.
    elsewhere = {**by_cookie, "X-Original-URL": "https://other.ws.example.org/"}
    assert (await api.get("/v1/auth/workspace", headers=elsewhere)).status_code == 401

    async with db.transaction() as session:
        from sqlalchemy import text

        await session.execute(text("UPDATE workspaces SET last_active_at = now() - interval '1 hour'"))
    await workspaces.sweep_idle()
    # The traffic above was buffered and counts as activity.
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["desired"] == "running"
    async with db.transaction() as session:
        await session.execute(text("UPDATE workspaces SET last_active_at = now() - interval '1 hour'"))
    await workspaces.sweep_idle()
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "stopping"


async def test_templates_keep_unknown_fields(
    api: AsyncClient, admin: dict, alice: dict, template: str
) -> None:
    listed = (await api.get("/v1/templates", headers=alice)).json()["items"]
    assert listed[0]["spec"]["x-plugin"] == {"anything": True}
    assert (
        await api.post("/v1/templates", json={"name": "bad", "spec": {"port": 80}}, headers=admin)
    ).status_code == 422
    assert (
        await api.post("/v1/templates", json={"name": "mine", "spec": {"image": "x"}}, headers=alice)
    ).status_code == 403
    await api.patch(f"/v1/templates/{template}", json={"enabled": False}, headers=admin)
    assert (await api.get("/v1/templates", headers=alice)).json()["total"] == 0
    refused = await api.post("/v1/workspaces", json={"name": "dev", "template_id": template}, headers=alice)
    assert refused.json()["code"] == "template_unavailable"


async def test_deployment_settings_sit_below_operator_overrides(
    api: AsyncClient, admin: dict, tmp_path, monkeypatch
) -> None:
    from idekube.core.config import get_config

    deployed = tmp_path / "settings.yaml"
    deployed.write_text("cluster: {ingress_class: traefik, tls_secret: wildcard}\n")
    monkeypatch.setattr(get_config(), "settings_file", deployed)
    await settings.reload()
    assert settings.get(ClusterSettings).ingress_class == "traefik"

    await api.patch("/v1/settings/cluster", json={"ingress_class": "haproxy"}, headers=admin)
    deployed.write_text("cluster: {ingress_class: nginx, tls_secret: renewed}\n")
    await settings.reload()
    # The override wins; what the operator never touched follows the deployment.
    live = settings.get(ClusterSettings)
    assert (live.ingress_class, live.tls_secret) == ("haproxy", "renewed")

    await api.patch("/v1/settings/cluster", json={"ingress_class": None}, headers=admin)
    assert settings.get(ClusterSettings).ingress_class == "nginx"
    assert (await api.post("/v1/auth/login", json={"username": "admin"})).json()["code"] == "invalid"
