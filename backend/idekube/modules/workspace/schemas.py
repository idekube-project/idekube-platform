from datetime import datetime
from typing import Literal
from uuid import UUID

from pydantic import BaseModel, ConfigDict, Field

from idekube.modules.storage.schemas import MountPath

Name = Field(min_length=1, max_length=128)


class WorkspaceOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: str
    owner_id: UUID
    owner_name: str
    name: str
    description: str
    template_id: UUID | None
    image: str
    cpu_m: int
    memory_mb: int
    gpu: int
    desired: str
    phase: str
    status_message: str
    idle_timeout_s: int
    last_active_at: datetime
    started_at: datetime | None
    created_at: datetime
    # Where the workspace is served; null until a workspace domain is configured.
    url: str | None = None


class WorkspaceCreate(BaseModel):
    name: str = Name
    description: str = ""
    template_id: UUID
    # Unset values fall back to the template.
    cpu_m: int | None = Field(None, ge=100)
    memory_mb: int | None = Field(None, ge=128)
    gpu: int | None = Field(None, ge=0)
    # Size of the home volume.
    storage_mb: int | None = Field(None, ge=64)
    idle_timeout_s: int | None = Field(None, ge=0)
    start: bool = True
    # Requires workspace:manage when it is not the caller.
    owner_id: UUID | None = None


class WorkspaceUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    description: str | None = None
    template_id: UUID | None = None
    cpu_m: int | None = Field(None, ge=100)
    memory_mb: int | None = Field(None, ge=128)
    gpu: int | None = Field(None, ge=0)
    idle_timeout_s: int | None = Field(None, ge=0)


class WorkspaceBatch(BaseModel):
    ids: list[str] = Field(min_length=1, max_length=500)
    action: Literal["start", "stop", "delete"]


class Mount(BaseModel):
    mount_path: MountPath


class SessionRequest(BaseModel):
    # Path inside the workspace to land on.
    path: str = "/"


class SessionOut(BaseModel):
    url: str
