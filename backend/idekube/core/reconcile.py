"""Level-triggered reconciliation of database rows against the outside world.

A row is due when `reconcile_at` has passed. A replica claims due rows by
pushing `reconcile_at` into the future (a lease), acts outside of any
transaction, then records the outcome. If the replica dies the lease expires
and another one repeats the work, so handlers must be idempotent. A row that
changed while it was being handled is made due again immediately.
"""

import asyncio
import contextlib
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field
from datetime import datetime, timedelta

from loguru import logger
from sqlalchemy import DateTime, Integer, String, func, select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import Mapped, mapped_column

from . import bus, db

TOPIC = "reconcile"
LEASE = timedelta(seconds=60)
RETRY = timedelta(seconds=10)
POLL_S = 2.0
BATCH = 32


class Reconciled:
    generation: Mapped[int] = mapped_column(Integer, default=1)
    observed_generation: Mapped[int] = mapped_column(Integer, default=0)
    reconcile_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), index=True
    )
    deleted_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))
    phase: Mapped[str] = mapped_column(String(16), default="pending")
    status_message: Mapped[str] = mapped_column(String(512), default="")


def request(session: AsyncSession, row: Reconciled) -> None:
    """Mark `row` as changed so that it is reconciled as soon as possible."""
    row.generation += 1
    row.reconcile_at = func.now()
    db.on_commit(session, lambda: bus.publish(TOPIC))


@dataclass(frozen=True)
class Outcome:
    phase: str
    message: str = ""
    # None parks the row until its next change.
    requeue: timedelta | None = None
    gone: bool = False


@dataclass(frozen=True)
class Reconciler[T: Reconciled]:
    model: type[T]
    handle: Callable[[T], Awaitable[Outcome]]
    # Called in the recording transaction once the external resource is gone.
    finalize: Callable[[AsyncSession, T], Awaitable[None]]
    wake: asyncio.Event = field(default_factory=asyncio.Event, init=False, compare=False)

    async def _claim(self) -> list[T]:
        async with db.transaction() as session:
            rows = (
                await session.scalars(
                    select(self.model)
                    .where(self.model.reconcile_at <= func.now())
                    .order_by(self.model.reconcile_at)
                    .limit(BATCH)
                    .with_for_update(skip_locked=True, of=self.model)
                )
            ).all()
            for row in rows:
                row.reconcile_at = func.now() + LEASE
            await session.flush()
            session.expunge_all()
            return list(rows)

    async def _record(self, claimed: T, outcome: Outcome) -> None:
        key = self.model.__mapper__.primary_key_from_instance(claimed)
        async with db.transaction() as session:
            row = await session.get(self.model, key, with_for_update={"of": self.model})
            if row is None:
                return
            if row.generation != claimed.generation:
                # The outcome describes a spec that is no longer wanted.
                row.reconcile_at = func.now()
                return
            if outcome.gone:
                await self.finalize(session, row)
                return
            row.phase = outcome.phase
            row.status_message = outcome.message
            row.observed_generation = claimed.generation
            row.reconcile_at = None if outcome.requeue is None else func.now() + outcome.requeue

    async def _one(self, row: T) -> None:
        try:
            outcome = await self.handle(row)
        except Exception as exc:
            logger.opt(exception=exc).error("reconcile {} failed", self.model.__tablename__)
            outcome = Outcome(row.phase, f"{type(exc).__name__}: {exc}"[:500], RETRY)
        await self._record(row, outcome)

    async def run_once(self) -> int:
        rows = await self._claim()
        await asyncio.gather(*(self._one(row) for row in rows))
        return len(rows)

    async def run(self) -> None:
        while True:
            self.wake.clear()
            try:
                while await self.run_once() == BATCH:
                    pass
            except Exception as exc:
                logger.opt(exception=exc).error("reconciler {} loop failed", self.model.__tablename__)
            with contextlib.suppress(TimeoutError):
                await asyncio.wait_for(self.wake.wait(), POLL_S)
