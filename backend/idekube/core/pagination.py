from typing import Annotated, Any

from fastapi import Depends, Query
from pydantic import BaseModel
from sqlalchemy import Select, func, select
from sqlalchemy.ext.asyncio import AsyncSession


class Page[T](BaseModel):
    items: list[T]
    total: int


class _Paging(BaseModel):
    limit: int = Query(50, ge=1, le=500)
    offset: int = Query(0, ge=0)


Paging = Annotated[_Paging, Depends()]


async def paginate(session: AsyncSession, stmt: Select[Any], paging: _Paging) -> dict[str, Any]:
    total = await session.scalar(select(func.count()).select_from(stmt.order_by(None).subquery()))
    items = (await session.scalars(stmt.limit(paging.limit).offset(paging.offset))).all()
    return {"items": items, "total": total}
