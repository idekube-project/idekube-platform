import os
from collections.abc import AsyncIterator

os.environ.setdefault(
    "IDEKUBE_DATABASE_URL", "postgresql+asyncpg://idekube:idekube@127.0.0.1:5432/idekube_test"
)
os.environ.setdefault("IDEKUBE_VALKEY_URL", "valkey://127.0.0.1:6379/15")

import pytest
from httpx import ASGITransport, AsyncClient
from sqlalchemy.ext.asyncio import create_async_engine

from idekube.app import create_app
from idekube.core import bus, db
from idekube.core.config import get_config
from idekube.core.db import Base
from idekube.core.reconcile import Reconciler
from idekube.gen.idekube.worker.v1 import worker_pb2 as pb
from idekube.modules.registry import BUILTIN
from idekube.modules.user import service as users
from idekube.modules.user.schemas import UserCreate
from idekube.worker import registry

ADMIN = {"username": "admin", "password": "admin-password"}


class FakeDriver:
    """A cluster that converges instantly, or reports whatever a test tells it to."""

    def __init__(self) -> None:
        self.workspaces: dict[str, pb.WorkspaceSpec] = {}
        self.volumes: dict[str, pb.VolumeSpec] = {}
        self.forced: pb.Observation | None = None

    async def apply_workspace(self, spec: pb.WorkspaceSpec) -> pb.Observation:
        self.workspaces[spec.id] = spec
        return self.forced or pb.Observation(phase=pb.PHASE_READY if spec.running else pb.PHASE_STOPPED)

    async def delete_workspace(self, workspace_id: str) -> pb.Observation:
        self.workspaces.pop(workspace_id, None)
        return pb.Observation(phase=pb.PHASE_ABSENT)

    async def apply_volume(self, spec: pb.VolumeSpec) -> pb.Observation:
        self.volumes[spec.id] = spec
        return pb.Observation(phase=pb.PHASE_READY)

    async def delete_volume(self, volume_id: str) -> pb.Observation:
        self.volumes.pop(volume_id, None)
        return pb.Observation(phase=pb.PHASE_ABSENT)


@pytest.fixture
async def driver() -> FakeDriver:
    fake = FakeDriver()
    registry.register("default", fake)
    return fake


@pytest.fixture
async def api(driver: FakeDriver) -> AsyncIterator[AsyncClient]:
    app = create_app(background=False)
    engine = create_async_engine(get_config().database_url)
    async with engine.begin() as conn:
        await conn.run_sync(Base.metadata.drop_all)
        await conn.run_sync(Base.metadata.create_all)
    await engine.dispose()
    async with app.router.lifespan_context(app):
        await bus.client().flushdb()
        async with db.transaction() as session:
            await users.create(session, None, UserCreate(**ADMIN, role="super_admin"))
        async with AsyncClient(transport=ASGITransport(app=app), base_url="http://test") as client:
            yield client


async def login(api: AsyncClient, username: str, password: str) -> dict[str, str]:
    response = await api.post("/v1/auth/login", json={"username": username, "password": password})
    assert response.status_code == 200, response.text
    return {"Authorization": f"Bearer {response.json()['access_token']}"}


@pytest.fixture
async def admin(api: AsyncClient) -> dict[str, str]:
    return await login(api, **ADMIN)


@pytest.fixture
async def alice(api: AsyncClient, admin: dict[str, str]) -> dict[str, str]:
    created = await api.post(
        "/v1/users", json={"username": "alice", "password": "alice-password"}, headers=admin
    )
    assert created.status_code == 201, created.text
    return await login(api, "alice", "alice-password")


@pytest.fixture
async def template(api: AsyncClient, admin: dict[str, str]) -> str:
    spec = {
        "image": "ghcr.io/idekube-project/idekube-container-coder:latest",
        "resources": {"cpu_m": 1000, "memory_mb": 1024, "storage_mb": 1024},
        "x-plugin": {"anything": True},
    }
    created = await api.post("/v1/templates", json={"name": "coder", "spec": spec}, headers=admin)
    assert created.status_code == 201, created.text
    return created.json()["id"]


async def reconcile() -> None:
    """Drive every reconciler until nothing is due."""
    reconcilers: list[Reconciler] = [r for m in BUILTIN for r in m.reconcilers]
    while sum([await r.run_once() for r in reconcilers]):
        pass
