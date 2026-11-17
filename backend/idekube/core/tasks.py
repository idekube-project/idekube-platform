"""Periodic background work with leader election.

Every replica competes for a PostgreSQL session advisory lock. The holder is
the leader and runs the periodic tasks; the lock is released by the server the
moment the leader's connection dies, so failover needs no timeout tuning.
Tasks must still be idempotent: leadership can move between two runs.
"""

import asyncio
from collections.abc import Awaitable, Callable
from dataclasses import dataclass

from loguru import logger
from sqlalchemy import text

from . import db

# Arbitrary constant shared by all replicas of one database.
LEADER_LOCK = 0x1DE_C0BE
RETRY_S = 5.0

_is_leader = False


@dataclass(frozen=True)
class PeriodicTask:
    name: str
    interval_s: float
    run: Callable[[], Awaitable[None]]


def is_leader() -> bool:
    return _is_leader


async def _loop(task: PeriodicTask) -> None:
    while True:
        try:
            await task.run()
        except Exception as exc:
            logger.opt(exception=exc).error("task {} failed", task.name)
        await asyncio.sleep(task.interval_s)


async def lead(tasks: list[PeriodicTask]) -> None:
    """Run `tasks` for as long as this replica holds the leader lock."""
    global _is_leader
    while True:
        try:
            async with db.engine().connect() as conn:
                # Session-level lock: it must outlive transactions on this connection.
                await conn.execution_options(isolation_level="AUTOCOMMIT")
                if not await conn.scalar(text("SELECT pg_try_advisory_lock(:k)"), {"k": LEADER_LOCK}):
                    await asyncio.sleep(RETRY_S)
                    continue
                logger.info("acquired leadership")
                _is_leader = True
                async with asyncio.TaskGroup() as group:
                    for task in tasks:
                        group.create_task(_loop(task), name=task.name)
                    while True:
                        await asyncio.sleep(RETRY_S)
                        await conn.execute(text("SELECT 1"))
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            logger.warning("lost leadership: {}", exc)
        finally:
            _is_leader = False
        await asyncio.sleep(RETRY_S)
