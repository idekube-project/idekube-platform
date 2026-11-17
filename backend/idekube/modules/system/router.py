from typing import Annotated, Any

from fastapi import APIRouter, Depends
from pydantic import BaseModel
from sqlalchemy import text

import idekube
from idekube.core import authz, bus, settings, tasks
from idekube.core.config import get_config
from idekube.core.db import Session
from idekube.modules.audit.service import record
from idekube.modules.auth.settings import AuthSettings
from idekube.modules.storage.service import StorageSettings
from idekube.modules.user.deps import require
from idekube.modules.user.models import User
from idekube.modules.workspace.service import WorkspaceSettings

from .settings import PlatformSettings

router = APIRouter(tags=["system"])


class LoginProvider(BaseModel):
    name: str
    display_name: str


class Meta(BaseModel):
    version: str
    site_name: str
    announcement: str
    password_login: bool
    providers: list[LoginProvider]
    roles: list[str]
    workspace_domain: str
    # Defaults and choices the forms offer.
    idle_timeout_s: int
    storage_classes: list[str]


class SettingsSection(BaseModel):
    name: str
    title: str
    # JSON Schema of `value`.
    json_schema: dict[str, Any]
    # Secrets are masked; send the mask back unchanged to keep a secret.
    value: dict[str, Any]


class SystemInfo(BaseModel):
    version: str
    replica: str
    leader: bool


@router.get("/healthz", include_in_schema=False)
async def healthz() -> dict[str, str]:
    return {"status": "ok"}


@router.get("/readyz", include_in_schema=False)
async def readyz(session: Session) -> dict[str, str]:
    await session.execute(text("SELECT 1"))
    await bus.client().ping()
    return {"status": "ok"}


@router.get("/v1/meta", response_model=Meta)
async def get_meta() -> Any:
    """Everything the UI needs before anyone is signed in."""
    platform, auth = settings.get(PlatformSettings), settings.get(AuthSettings)
    return Meta(
        version=idekube.__version__,
        site_name=platform.site_name,
        announcement=platform.announcement,
        password_login=auth.password_login,
        providers=[LoginProvider(name=p.name, display_name=p.display_name or p.name) for p in auth.providers],
        roles=authz.roles(),
        workspace_domain=settings.get(WorkspaceSettings).domain,
        idle_timeout_s=settings.get(WorkspaceSettings).idle_timeout_s,
        storage_classes=settings.get(StorageSettings).storage_classes,
    )


def _sections() -> list[SettingsSection]:
    return [SettingsSection(json_schema=s.pop("schema"), **s) for s in settings.describe()]


@router.get(
    "/v1/settings", response_model=list[SettingsSection], dependencies=[Depends(require("settings:read"))]
)
async def list_settings() -> Any:
    return _sections()


@router.patch("/v1/settings/{name}", response_model=SettingsSection)
async def update_settings(
    session: Session,
    name: str,
    patch: dict[str, Any],
    actor: Annotated[User, Depends(require("settings:write"))],
) -> Any:
    """Merge `patch` into the section's top-level fields. Takes effect on every replica without a restart."""
    value = await settings.update(session, name, patch)
    record(session, actor, "settings.update", name, fields=sorted(patch))
    section = next(s for s in _sections() if s.name == name)
    section.value = value.model_dump(mode="json")
    return section


@router.get("/v1/system", response_model=SystemInfo, dependencies=[Depends(require("settings:read"))])
async def get_system() -> Any:
    return SystemInfo(version=idekube.__version__, replica=get_config().replica, leader=tasks.is_leader())
