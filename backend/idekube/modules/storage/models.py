from uuid import UUID

from sqlalchemy import BigInteger, ForeignKey, String
from sqlalchemy.orm import Mapped, mapped_column

from idekube.core.db import Base, Timestamps
from idekube.core.reconcile import Reconciled
from idekube.core.security import short_id


class Volume(Base, Timestamps, Reconciled):
    """A persistent disk. phase: pending | ready | failed | deleting"""

    __tablename__ = "volumes"

    id: Mapped[str] = mapped_column(String(16), primary_key=True, default=short_id)
    owner_id: Mapped[UUID] = mapped_column(ForeignKey("users.id"), index=True)
    name: Mapped[str] = mapped_column(String(128))
    size_mb: Mapped[int] = mapped_column(BigInteger)
    # Empty selects the cluster default.
    storage_class: Mapped[str] = mapped_column(String(128), default="")
    cluster: Mapped[str] = mapped_column(String(64), default="default")
    # A volume is mounted by at most one workspace.
    workspace_id: Mapped[str | None] = mapped_column(ForeignKey("workspaces.id"), index=True)
    mount_path: Mapped[str] = mapped_column(String(256), default="")
    # Deleted together with the workspace it is attached to.
    auto_delete: Mapped[bool] = mapped_column(default=False)
