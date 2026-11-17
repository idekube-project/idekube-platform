import time
from collections.abc import Awaitable, Callable

from fastapi import FastAPI, Request, Response
from prometheus_client import CONTENT_TYPE_LATEST, Counter, Gauge, Histogram, generate_latest
from sqlalchemy import text

from . import db, tasks

REQUESTS = Counter("idekube_http_requests_total", "HTTP requests", ["method", "route", "status"])
DURATION = Histogram("idekube_http_request_duration_seconds", "HTTP request duration", ["method", "route"])
LEADER = Gauge("idekube_leader", "1 on the replica that runs the periodic tasks")
OBJECTS = Gauge("idekube_objects", "Rows by kind and phase", ["kind", "phase"])

_COUNTS = text(
    "SELECT 'workspace', phase, count(*) FROM workspaces GROUP BY phase "
    "UNION ALL SELECT 'volume', phase, count(*) FROM volumes GROUP BY phase"
)


def install(app: FastAPI) -> None:
    @app.middleware("http")
    async def _observe(request: Request, call_next: Callable[[Request], Awaitable[Response]]) -> Response:
        started = time.perf_counter()
        response = await call_next(request)
        # The route template, not the path: label values must stay bounded.
        route = getattr(request.scope.get("route"), "path", "unmatched")
        REQUESTS.labels(request.method, route, response.status_code).inc()
        DURATION.labels(request.method, route).observe(time.perf_counter() - started)
        return response

    @app.get("/metrics", include_in_schema=False)
    async def metrics() -> Response:
        LEADER.set(tasks.is_leader())
        OBJECTS.clear()
        async with db.transaction() as session:
            for kind, phase, count in await session.execute(_COUNTS):
                OBJECTS.labels(kind, phase).set(count)
        return Response(generate_latest(), media_type=CONTENT_TYPE_LATEST)
