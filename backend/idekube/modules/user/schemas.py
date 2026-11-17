from datetime import datetime
from typing import Annotated, Literal
from uuid import UUID

from pydantic import BaseModel, ConfigDict, EmailStr, Field, StringConstraints

Username = Annotated[str, StringConstraints(pattern=r"^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$")]
Password = Annotated[str, StringConstraints(min_length=8, max_length=256)]


class Quota(BaseModel):
    model_config = ConfigDict(extra="ignore")

    workspaces: int = Field(10, ge=0)
    cpu_m: int = Field(8000, ge=0)
    memory_mb: int = Field(16384, ge=0)
    storage_mb: int = Field(51200, ge=0)
    gpu: int = Field(0, ge=0)


class UserOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: UUID
    username: str
    email: str | None
    display_name: str
    role: str
    status: str
    quota: Quota | None
    created_at: datetime
    last_login_at: datetime | None


class Me(UserOut):
    permissions: list[str]
    has_password: bool


class Usage(BaseModel):
    quota: Quota
    used: Quota


class UserCreate(BaseModel):
    username: Username
    password: Password | None = None
    email: EmailStr | None = None
    display_name: str = Field("", max_length=128)
    role: str = "user"
    quota: Quota | None = None


class UserUpdate(BaseModel):
    password: Password | None = None
    email: EmailStr | None = None
    display_name: str | None = Field(None, max_length=128)
    role: str | None = None
    status: Literal["active", "disabled"] | None = None
    quota: Quota | None = None


class MeUpdate(BaseModel):
    email: EmailStr | None = None
    display_name: str | None = Field(None, max_length=128)
    current_password: str | None = None
    new_password: Password | None = None


class UserBatch(BaseModel):
    ids: list[UUID] = Field(min_length=1, max_length=500)
    action: Literal["enable", "disable", "delete"]


class BatchResult(BaseModel):
    succeeded: list[str]
    failed: dict[str, str]
