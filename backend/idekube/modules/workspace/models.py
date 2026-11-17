from datetime import datetime
from typing import Any
from uuid import UUID

from sqlalchemy import DateTime, ForeignKey, Integer, String, Text, func
from sqlalchemy.dialects.postgresql import JSONB
from sqlalchemy.orm import Mapped, mapped_column, relationship

from idekube.core.db import Base, Timestamps
from idekube.core.reconcile import Reconciled
from idekube.core.security import short_id
from idekube.modules.user.models import User


class Workspace(Base, Timestamps, Reconciled):
    """phase: pending | starting | running | stopping | stopped | failed | deleting"""

    __tablename__ = "workspaces"

    # Also the DNS label the workspace is served on.
    id: Mapped[str] = mapped_column(String(16), primary_key=True, default=short_id)
    owner_id: Mapped[UUID] = mapped_column(ForeignKey("users.id"), index=True)
    name: Mapped[str] = mapped_column(String(128))
    description: Mapped[str] = mapped_column(Text, default="")
    template_id: Mapped[UUID | None] = mapped_column(ForeignKey("templates.id", ondelete="SET NULL"))
    # Template spec captured when the workspace was created or last started.
    spec: Mapped[dict[str, Any]] = mapped_column(JSONB)
    cpu_m: Mapped[int] = mapped_column(Integer)
    memory_mb: Mapped[int] = mapped_column(Integer)
    gpu: Mapped[int] = mapped_column(Integer, default=0)
    # running | stopped
    desired: Mapped[str] = mapped_column(String(16), default="running")
    cluster: Mapped[str] = mapped_column(String(64), default="default")
    # Stopped after this long without traffic; 0 never stops.
    idle_timeout_s: Mapped[int] = mapped_column(Integer, default=0)
    last_active_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    started_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))

    owner: Mapped[User] = relationship(lazy="joined", innerjoin=True)

    @property
    def owner_name(self) -> str:
        return self.owner.username

    @property
    def image(self) -> str:
        return self.spec.get("image", "")
