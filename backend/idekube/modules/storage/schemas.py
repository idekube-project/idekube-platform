from datetime import datetime
from typing import Annotated
from uuid import UUID

from pydantic import BaseModel, ConfigDict, Field, StringConstraints

MountPath = Annotated[str, StringConstraints(pattern=r"^/[^\s]*$", max_length=256)]


class VolumeOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: str
    owner_id: UUID
    name: str
    size_mb: int
    storage_class: str
    phase: str
    status_message: str
    workspace_id: str | None
    mount_path: str
    auto_delete: bool
    created_at: datetime


class VolumeCreate(BaseModel):
    name: str = Field(min_length=1, max_length=128)
    size_mb: int = Field(ge=64)
    storage_class: str = ""
    # Requires storage:manage when it is not the caller.
    owner_id: UUID | None = None


class VolumeUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    # Volumes only grow.
    size_mb: int | None = Field(None, ge=64)
