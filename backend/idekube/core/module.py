"""The unit of composition. The application is the sum of its modules."""

from collections.abc import Mapping
from dataclasses import dataclass, field
from importlib.metadata import entry_points
from typing import Any

from fastapi import APIRouter

from .ownership import Release, Usage
from .reconcile import Reconciler
from .settings import Section
from .tasks import PeriodicTask

ENTRY_POINT_GROUP = "idekube.modules"


@dataclass(frozen=True)
class Module:
    name: str
    router: APIRouter | None = None
    settings: tuple[type[Section], ...] = ()
    # role -> permissions this module grants to it
    grants: Mapping[str, frozenset[str]] = field(default_factory=dict)
    reconcilers: tuple[Reconciler[Any], ...] = ()
    tasks: tuple[PeriodicTask, ...] = ()
    # Resources a user holds, counted against the quota, e.g. {"storage_mb": 2048}.
    usage: Usage | None = None
    # Schedules everything a user owns for deletion.
    release: Release | None = None


def discover() -> list[Module]:
    from idekube.modules.registry import BUILTIN

    plugins = [ep.load() for ep in entry_points(group=ENTRY_POINT_GROUP)]
    return [*BUILTIN, *plugins]
