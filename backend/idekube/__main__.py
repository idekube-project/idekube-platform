import asyncio
import json
import secrets
from pathlib import Path

import click
import uvicorn
from alembic import command
from alembic.config import Config as AlembicConfig
from loguru import logger

from idekube.app import assemble, create_app
from idekube.core import db, logging
from idekube.core.config import get_config
from idekube.modules.user import service as users
from idekube.modules.user.schemas import UserCreate

_MIGRATIONS = Path(__file__).resolve().parent / "migrations"


@click.group()
def cli() -> None:
    cfg = get_config()
    logging.setup(cfg.log_level, cfg.log_json)


@cli.command()
def serve() -> None:
    """Run the API server."""
    cfg = get_config()
    uvicorn.run(
        create_app(),
        host=cfg.host,
        port=cfg.port,
        log_config=None,
        proxy_headers=True,
        forwarded_allow_ips="*",
    )


async def _seed() -> None:
    cfg = get_config()
    db.init(cfg.database_url)
    try:
        async with db.transaction() as session:
            if await users.by_username(session, cfg.bootstrap_admin_username) is None:
                password = cfg.bootstrap_admin_password
                generated = None if password else secrets.token_urlsafe(12)
                await users.create(
                    session,
                    None,
                    UserCreate(
                        username=cfg.bootstrap_admin_username,
                        password=password.get_secret_value() if password else generated,
                        role="super_admin",
                    ),
                )
                if generated:
                    logger.warning("created '{}' with password {}", cfg.bootstrap_admin_username, generated)
    finally:
        await db.dispose()


@cli.command()
def migrate() -> None:
    """Bring the database schema up to date and create the first administrator. Safe to run concurrently."""
    assemble()
    alembic = AlembicConfig()
    alembic.set_main_option("script_location", str(_MIGRATIONS))
    command.upgrade(alembic, "head")
    asyncio.run(_seed())


@cli.command()
def openapi() -> None:
    """Print the OpenAPI document."""
    click.echo(json.dumps(create_app(background=False).openapi(), indent=2, sort_keys=True))


if __name__ == "__main__":
    cli()
