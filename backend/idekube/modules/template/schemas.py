from datetime import datetime
from typing import Annotated, Any
from uuid import UUID

from pydantic import AfterValidator, BaseModel, ConfigDict, Field, computed_field


class Resources(BaseModel):
    model_config = ConfigDict(extra="ignore")

    cpu_m: int = Field(2000, ge=100)
    memory_mb: int = Field(4096, ge=128)
    storage_mb: int = Field(10240, ge=0)
    gpu: int = Field(0, ge=0)


class TemplateSpec(BaseModel):
    """What a workspace runs. Fields this version does not know are ignored,
    so a spec written for a plugin or a newer release still loads."""

    model_config = ConfigDict(extra="ignore")

    image: str = Field(min_length=1)
    # The single HTTP port the workspace serves on.
    port: int = Field(80, ge=1, le=65535)
    command: list[str] = []
    args: list[str] = []
    env: dict[str, str] = {}
    # Mount path of the home volume; empty means the workspace has none.
    home: str = "/home/idekube"
    resources: Resources = Resources()
    gpu_resource: str = "nvidia.com/gpu"
    runtime_class: str = ""
    # Path prefixes served without platform authentication.
    public_paths: list[str] = []


def _valid_spec(spec: dict[str, Any]) -> dict[str, Any]:
    TemplateSpec.model_validate(spec)
    return spec


Spec = Annotated[dict[str, Any], AfterValidator(_valid_spec)]


class TemplateOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: UUID
    name: str
    description: str
    # As written, including fields this version does not interpret.
    spec: dict[str, Any]
    enabled: bool
    created_at: datetime
    updated_at: datetime

    @computed_field  # type: ignore[prop-decorator]
    @property
    def resolved(self) -> TemplateSpec:
        """`spec` as the platform reads it, with defaults filled in."""
        return TemplateSpec.model_validate(self.spec)


class TemplateCreate(BaseModel):
    name: str = Field(min_length=1, max_length=128)
    description: str = ""
    spec: Spec
    enabled: bool = True


class TemplateUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    description: str | None = None
    spec: Spec | None = None
    enabled: bool | None = None
