"""Runtime settings: typed sections, layered and hot-reloaded.

A module declares a `Section` subclass. Its effective value is, from weakest
to strongest: the defaults in code, the deployment's settings file, and the
overrides operators make through the API, which are stored in PostgreSQL.
Each replica keeps a validated in-memory copy that is refreshed when another
replica publishes a change, and periodically in case the message was lost.
"""

from datetime import datetime
from typing import Any, ClassVar

import yaml
from pydantic import BaseModel, ConfigDict, SecretStr
from sqlalchemy import DateTime, String, func, select
from sqlalchemy.dialects.postgresql import JSONB, insert
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import Mapped, mapped_column

from . import bus, db
from .config import get_config
from .errors import NotFound

MASK = "**********"
TOPIC = "settings"


class Section(BaseModel):
    # A docstring under a field is its description in the schema the UI renders.
    model_config = ConfigDict(extra="ignore", use_attribute_docstrings=True)
    name: ClassVar[str]
    title: ClassVar[str]


class SettingsRow(db.Base):
    __tablename__ = "settings"

    name: Mapped[str] = mapped_column(String(64), primary_key=True)
    # Only the fields an operator has overridden.
    value: Mapped[dict[str, Any]] = mapped_column(JSONB)
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), onupdate=func.now()
    )


_sections: dict[str, type[Section]] = {}
_values: dict[type[Section], Section] = {}


def register(section: type[Section]) -> None:
    _sections[section.name] = section
    _values[section] = section()


def get[T: Section](section: type[T]) -> T:
    return _values[section]  # type: ignore[return-value]


def _plain(value: Any) -> Any:
    """Like model_dump(mode="json") but keeps secrets, for storage."""
    if isinstance(value, BaseModel):
        return {k: _plain(getattr(value, k)) for k in type(value).model_fields}
    if isinstance(value, SecretStr):
        return value.get_secret_value()
    if isinstance(value, dict):
        return {k: _plain(v) for k, v in value.items()}
    if isinstance(value, list | tuple):
        return [_plain(v) for v in value]
    return value


def _unmask(new: Any, old: Any) -> Any:
    """Replace masked secrets in an incoming document with the stored ones."""
    if new == MASK:
        return old
    if isinstance(new, dict):
        old = old if isinstance(old, dict) else {}
        return {k: _unmask(v, old.get(k)) for k, v in new.items()}
    if isinstance(new, list):
        old = old if isinstance(old, list) else []
        by_name = {o["name"]: o for o in old if isinstance(o, dict) and "name" in o}
        return [
            _unmask(n, by_name.get(n["name"]) if isinstance(n, dict) and "name" in n else None) for n in new
        ]
    return new


def _deployment() -> dict[str, dict[str, Any]]:
    path = get_config().settings_file
    return (yaml.safe_load(path.read_text()) or {}) if path and path.exists() else {}


async def load(session: AsyncSession) -> None:
    deployed = _deployment()
    rows = {row.name: row.value for row in await session.scalars(select(SettingsRow))}
    for name, section in _sections.items():
        _values[section] = section.model_validate(deployed.get(name, {}) | rows.get(name, {}))


async def reload() -> None:
    async with db.transaction() as session:
        await load(session)


def describe() -> list[dict[str, Any]]:
    return [
        {
            "name": name,
            "title": section.title,
            "schema": section.model_json_schema(),
            "value": _values[section].model_dump(mode="json"),
        }
        for name, section in _sections.items()
    ]


async def update(session: AsyncSession, name: str, patch: dict[str, Any]) -> Section:
    section = _sections.get(name)
    if section is None:
        raise NotFound(f"unknown settings section '{name}'")
    await session.execute(insert(SettingsRow).values(name=name, value={}).on_conflict_do_nothing())
    row = await session.get(SettingsRow, name, with_for_update=True)
    assert row is not None
    deployed = _deployment().get(name, {})
    current = _plain(section.model_validate(deployed | row.value))
    merged = row.value | _unmask(patch, current)
    # null drops the override, handing the field back to the deployment.
    row.value = {key: value for key, value in merged.items() if value is not None}
    value = section.model_validate(deployed | row.value)
    db.on_commit(session, lambda: bus.publish(TOPIC))
    # Read-your-writes for this replica; the others follow through the bus.
    db.on_commit(session, reload)
    return value
