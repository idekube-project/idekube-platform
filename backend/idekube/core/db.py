from collections.abc import AsyncIterator, Awaitable, Callable
from contextlib import asynccontextmanager
from datetime import UTC, datetime
from typing import Annotated

from fastapi import Depends
from sqlalchemy import DateTime, MetaData, func
from sqlalchemy.ext.asyncio import AsyncEngine, AsyncSession, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column

_engine: AsyncEngine | None = None
_sessionmaker: async_sessionmaker[AsyncSession] | None = None


class Base(DeclarativeBase):
    # Fetch server-generated values with RETURNING; async code cannot lazy-load them.
    __mapper_args__ = {"eager_defaults": True}
    metadata = MetaData(
        naming_convention={
            "ix": "ix_%(column_0_label)s",
            "uq": "uq_%(table_name)s_%(column_0_name)s",
            "ck": "ck_%(table_name)s_%(constraint_name)s",
            "fk": "fk_%(table_name)s_%(column_0_name)s_%(referred_table_name)s",
            "pk": "pk_%(table_name)s",
        }
    )


class Timestamps:
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), onupdate=func.now()
    )


def now() -> datetime:
    """Timestamp for attributes a response may read back; SQL expressions
    assigned to an attribute are not loaded until the next query."""
    return datetime.now(UTC)


def init(url: str) -> AsyncEngine:
    global _engine, _sessionmaker
    _engine = create_async_engine(url, pool_size=20, max_overflow=20, pool_pre_ping=True)
    _sessionmaker = async_sessionmaker(_engine, expire_on_commit=False)
    return _engine


def engine() -> AsyncEngine:
    assert _engine is not None, "db.init() has not been called"
    return _engine


async def dispose() -> None:
    global _engine, _sessionmaker
    if _engine is not None:
        await _engine.dispose()
    _engine = _sessionmaker = None


def on_commit(session: AsyncSession, hook: Callable[[], Awaitable[None]]) -> None:
    """Run `hook` once the transaction is durable, e.g. to notify other replicas."""
    session.info.setdefault("on_commit", []).append(hook)


@asynccontextmanager
async def transaction() -> AsyncIterator[AsyncSession]:
    assert _sessionmaker is not None, "db.init() has not been called"
    async with _sessionmaker() as session:
        async with session.begin():
            yield session
        for hook in session.info.pop("on_commit", []):
            await hook()


async def _session() -> AsyncIterator[AsyncSession]:
    async with transaction() as session:
        yield session


# scope="function": commit before the response is sent, so a client that reads
# right after a write sees it and a failed commit becomes an error response.
Session = Annotated[AsyncSession, Depends(_session, scope="function")]
