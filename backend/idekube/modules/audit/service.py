from datetime import timedelta
from typing import Any, Protocol
from uuid import UUID

from sqlalchemy import delete, func
from sqlalchemy.ext.asyncio import AsyncSession

from idekube.core import db, settings
from idekube.core.context import client_ip
from idekube.core.settings import Section

from .models import AuditLog


class AuditSettings(Section):
    name = "audit"
    title = "Audit"

    retention_days: int = 180
    """Audit records older than this are deleted."""


class Actor(Protocol):
    id: UUID
    username: str


def record(
    session: AsyncSession, actor: Actor | None, action: str, target: object = "", **detail: Any
) -> None:
    """Add an audit record to the caller's transaction: it commits with the change or not at all."""
    session.add(
        AuditLog(
            actor_id=actor.id if actor else None,
            actor_name=actor.username if actor else "system",
            action=action,
            target=str(target),
            ip=client_ip.get(),
            detail=detail,
        )
    )


async def prune() -> None:
    retention = timedelta(days=settings.get(AuditSettings).retention_days)
    async with db.transaction() as session:
        await session.execute(delete(AuditLog).where(AuditLog.at < func.now() - retention))
