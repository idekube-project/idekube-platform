from datetime import datetime
from typing import Any
from uuid import UUID

from fastapi import APIRouter, Depends
from pydantic import BaseModel, ConfigDict
from sqlalchemy import select

from idekube.core.db import Session
from idekube.core.pagination import Page, Paging, paginate
from idekube.modules.user.deps import require

from .models import AuditLog

router = APIRouter(prefix="/v1/audit", tags=["audit"])


class AuditLogOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: int
    at: datetime
    actor_id: UUID | None
    actor_name: str
    action: str
    target: str
    ip: str
    detail: dict[str, Any]


@router.get("", response_model=Page[AuditLogOut], dependencies=[Depends(require("audit:read"))])
async def list_audit_logs(
    session: Session,
    paging: Paging,
    q: str = "",
    action: str = "",
    since: datetime | None = None,
    until: datetime | None = None,
) -> Any:
    stmt = select(AuditLog).order_by(AuditLog.id.desc())
    if q:
        stmt = stmt.where(AuditLog.actor_name.icontains(q) | AuditLog.target.icontains(q))
    if action:
        stmt = stmt.where(AuditLog.action.startswith(action))
    if since:
        stmt = stmt.where(AuditLog.at >= since)
    if until:
        stmt = stmt.where(AuditLog.at < until)
    return await paginate(session, stmt, paging)
