"""What users own, contributed by the modules that define the resources."""

from collections import Counter
from collections.abc import Awaitable, Callable
from uuid import UUID

from sqlalchemy.ext.asyncio import AsyncSession

Usage = Callable[[AsyncSession, UUID], Awaitable[dict[str, int]]]
Release = Callable[[AsyncSession, UUID], Awaitable[None]]

usage_providers: list[Usage] = []
releasers: list[Release] = []


async def usage(session: AsyncSession, owner_id: UUID) -> Counter[str]:
    total: Counter[str] = Counter()
    for provider in usage_providers:
        total.update(await provider(session, owner_id))
    return total


async def release(session: AsyncSession, owner_id: UUID) -> None:
    """Schedule everything `owner_id` owns for deletion."""
    for releaser in releasers:
        await releaser(session, owner_id)
