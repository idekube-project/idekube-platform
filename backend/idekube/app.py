import asyncio
from collections.abc import AsyncIterator, Awaitable, Callable
from contextlib import asynccontextmanager

from fastapi import FastAPI, Request, Response
from loguru import logger

import idekube
from idekube.core import authz, bus, db, errors, metrics, ownership, reconcile, settings, tasks
from idekube.core.config import get_config
from idekube.core.context import client_ip
from idekube.core.module import Module, discover
from idekube.worker import registry
from idekube.worker.kubernetes import KubernetesDriver

SETTINGS_REFRESH_S = 30


def assemble() -> list[Module]:
    """Load every module and wire what it contributes. Idempotent."""
    modules = discover()
    for module in modules:
        for section in module.settings:
            settings.register(section)
        for role, permissions in module.grants.items():
            authz.grant(role, permissions)
    ownership.usage_providers[:] = [m.usage for m in modules if m.usage]
    ownership.releasers[:] = [m.release for m in modules if m.release]
    return modules


async def _forever(interval_s: float, work: Callable[[], Awaitable[None]]) -> None:
    while True:
        await asyncio.sleep(interval_s)
        try:
            await work()
        except Exception as exc:
            logger.opt(exception=exc).error("{} failed", work.__qualname__)


def create_app(*, background: bool = True) -> FastAPI:
    modules = assemble()

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        cfg = get_config()
        db.init(cfg.database_url)
        bus.init(cfg.valkey_url)
        await settings.reload()
        jobs: list[asyncio.Task[None]] = []
        if background:
            registry.register("default", KubernetesDriver())
            reconcilers = [r for m in modules for r in m.reconcilers]
            bus.subscribe(settings.TOPIC, settings.reload)
            for reconciler in reconcilers:
                bus.subscribe(reconcile.TOPIC, reconciler.wake.set)
            work = [
                bus.listen(),
                _forever(SETTINGS_REFRESH_S, settings.reload),
                tasks.lead([t for m in modules for t in m.tasks]),
                *(r.run() for r in reconcilers),
            ]
            jobs = [asyncio.create_task(w) for w in work]
        logger.info("idekube {} ready, {} modules", idekube.__version__, len(modules))
        try:
            yield
        finally:
            for job in jobs:
                job.cancel()
            await asyncio.gather(*jobs, return_exceptions=True)
            await bus.close()
            await db.dispose()

    app = FastAPI(
        title="IDEKube Platform",
        version=idekube.__version__,
        lifespan=lifespan,
        responses={"4XX": {"model": errors.ErrorBody, "description": "Error"}},
    )
    errors.install(app)
    metrics.install(app)

    @app.middleware("http")
    async def _remember_client(
        request: Request, call_next: Callable[[Request], Awaitable[Response]]
    ) -> Response:
        client_ip.set(request.client.host if request.client else "")
        return await call_next(request)

    for module in modules:
        if module.router is not None:
            app.include_router(module.router)
    return app
