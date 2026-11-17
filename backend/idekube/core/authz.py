"""Permission-based authorization. A role is nothing but a set of permissions.

Modules contribute their grants; routes ask for a permission, never a role, so
adding a role later is a data change.
"""

from collections import defaultdict
from collections.abc import Iterable

ALL = "*"
SUPER_ADMIN = "super_admin"

_grants: dict[str, set[str]] = defaultdict(set, {SUPER_ADMIN: {ALL}})


def grant(role: str, permissions: Iterable[str]) -> None:
    _grants[role].update(permissions)


def roles() -> list[str]:
    return sorted(_grants)


def permissions_of(role: str) -> frozenset[str]:
    return frozenset(_grants.get(role, ()))


def allows(role: str, permission: str) -> bool:
    granted = _grants.get(role, ())
    return ALL in granted or permission in granted
