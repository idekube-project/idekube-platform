"""Valkey client and a small pub/sub bus used to nudge other replicas.

Messages are hints, never the source of truth: every subscriber also converges
by polling the database, so a lost message only costs latency.
"""

import asyncio
from collections import defaultdict
from collections.abc import Awaitable, Callable

import valkey.asyncio as valkey
from loguru import logger

PREFIX = "idekube:"

_client: valkey.Valkey | None = None
_handlers: dict[str, list[Callable[[], Awaitable[None] | None]]] = defaultdict(list)


def init(url: str) -> valkey.Valkey:
    global _client
    _client = valkey.from_url(url, decode_responses=True)
    return _client


def client() -> valkey.Valkey:
    assert _client is not None, "bus.init() has not been called"
    return _client


async def close() -> None:
    global _client
    if _client is not None:
        await _client.aclose()
    _client = None
    _handlers.clear()


def key(*parts: str) -> str:
    return PREFIX + ":".join(parts)


def subscribe(topic: str, handler: Callable[[], Awaitable[None] | None]) -> None:
    _handlers[topic].append(handler)


async def publish(topic: str) -> None:
    await client().publish(key("bus", topic), "")


async def _dispatch(topic: str) -> None:
    for handler in _handlers[topic]:
        result = handler()
        if result is not None:
            await result


async def listen() -> None:
    """Deliver published topics to local handlers until cancelled."""
    channels = {key("bus", topic): topic for topic in _handlers}
    if not channels:
        return
    while True:
        try:
            async with client().pubsub() as pubsub:
                await pubsub.subscribe(*channels)
                # A reconnect may have skipped messages; replay every topic once.
                for topic in channels.values():
                    await _dispatch(topic)
                while True:
                    message = await pubsub.get_message(ignore_subscribe_messages=True, timeout=30)
                    if message is not None:
                        await _dispatch(channels[message["channel"]])
        except (valkey.ConnectionError, valkey.TimeoutError, OSError) as exc:
            logger.warning("bus disconnected: {}", exc)
            await asyncio.sleep(1)
