from typing import Annotated, Any
from uuid import UUID

from fastapi import APIRouter, Depends
from sqlalchemy import select

from idekube.core import authz
from idekube.core.db import Session
from idekube.core.errors import NotFound
from idekube.core.pagination import Page, Paging, paginate
from idekube.modules.audit.service import record
from idekube.modules.user.deps import require
from idekube.modules.user.models import User

from .models import Template
from .schemas import TemplateCreate, TemplateOut, TemplateUpdate

router = APIRouter(prefix="/v1/templates", tags=["templates"])

Reader = Annotated[User, Depends(require("template:read"))]
Writer = Annotated[User, Depends(require("template:write"))]


async def get(session: Session, template_id: UUID) -> Template:
    template = await session.get(Template, template_id)
    if template is None:
        raise NotFound("template not found")
    return template


@router.get("", response_model=Page[TemplateOut])
async def list_templates(session: Session, user: Reader, paging: Paging, q: str = "") -> Any:
    stmt = select(Template).order_by(Template.name)
    if not authz.allows(user.role, "template:write"):
        stmt = stmt.where(Template.enabled)
    if q:
        stmt = stmt.where(Template.name.icontains(q) | Template.description.icontains(q))
    return await paginate(session, stmt, paging)


@router.post("", response_model=TemplateOut, status_code=201)
async def create_template(session: Session, actor: Writer, data: TemplateCreate) -> Any:
    template = Template(**data.model_dump(), created_by=actor.id)
    session.add(template)
    await session.flush()
    record(session, actor, "template.create", template.id, name=template.name)
    return template


@router.get("/{template_id}", response_model=TemplateOut)
async def get_template(session: Session, _: Reader, template_id: UUID) -> Any:
    return await get(session, template_id)


@router.patch("/{template_id}", response_model=TemplateOut)
async def update_template(session: Session, actor: Writer, template_id: UUID, data: TemplateUpdate) -> Any:
    template = await get(session, template_id)
    for name, value in data.model_dump(exclude_unset=True, exclude_none=True).items():
        setattr(template, name, value)
    await session.flush()
    record(session, actor, "template.update", template.id, name=template.name)
    return template


@router.delete("/{template_id}", status_code=204)
async def delete_template(session: Session, actor: Writer, template_id: UUID) -> None:
    template = await get(session, template_id)
    await session.delete(template)
    record(session, actor, "template.delete", template.id, name=template.name)
