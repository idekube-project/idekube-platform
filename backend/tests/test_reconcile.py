import asyncio

from httpx import AsyncClient
from sqlalchemy import text

from idekube.core import db
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.modules.registry import workspace as workspace_module

from .conftest import FakeDriver

reconciler = workspace_module.reconcilers[0]


async def _create(api: AsyncClient, headers: dict, template: str) -> str:
    created = await api.post("/v1/workspaces", json={"name": "dev", "template_id": template}, headers=headers)
    return created.json()["id"]


async def test_a_row_is_claimed_by_one_replica_at_a_time(
    api: AsyncClient, alice: dict, template: str
) -> None:
    await _create(api, alice, template)
    claims = await asyncio.gather(*(reconciler._claim() for _ in range(8)))
    assert sorted(len(rows) for rows in claims) == [0, 0, 0, 0, 0, 0, 0, 1]


async def test_a_crashed_replica_loses_its_claim(api: AsyncClient, alice: dict, template: str) -> None:
    wid = await _create(api, alice, template)
    assert len(await reconciler._claim()) == 1
    # The replica dies here: nothing is recorded, the lease simply runs out.
    assert await reconciler.run_once() == 0
    async with db.transaction() as session:
        await session.execute(text("UPDATE workspaces SET reconcile_at = now() - interval '1 second'"))
    assert await reconciler.run_once() == 1
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "running"


async def test_a_change_during_reconciliation_is_not_lost(
    api: AsyncClient, alice: dict, template: str, driver: FakeDriver
) -> None:
    wid = await _create(api, alice, template)
    (claimed,) = await reconciler._claim()
    # The user stops the workspace while a replica is still applying the old spec.
    await api.post(f"/v1/workspaces/{wid}/stop", headers=alice)
    await reconciler._one(claimed)

    seen = (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()
    assert (seen["desired"], seen["phase"]) == ("stopped", "stopping")
    assert await reconciler.run_once() == 1
    assert not driver.workspaces[wid].running
    assert (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()["phase"] == "stopped"


async def test_a_driver_error_is_surfaced_and_retried(
    api: AsyncClient, alice: dict, template: str, driver: FakeDriver, monkeypatch
) -> None:
    wid = await _create(api, alice, template)

    async def unreachable(spec: pb.WorkspaceSpec) -> pb.Observation:
        raise ConnectionError("cluster unreachable")

    monkeypatch.setattr(driver, "apply_workspace", unreachable)
    await reconciler.run_once()
    seen = (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()
    assert (seen["phase"], seen["status_message"]) == ("starting", "ConnectionError: cluster unreachable")

    monkeypatch.undo()
    async with db.transaction() as session:
        await session.execute(text("UPDATE workspaces SET reconcile_at = now()"))
    await reconciler.run_once()
    seen = (await api.get(f"/v1/workspaces/{wid}", headers=alice)).json()
    assert (seen["phase"], seen["status_message"]) == ("running", "")
