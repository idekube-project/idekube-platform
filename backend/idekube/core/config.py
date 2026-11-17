"""Process bootstrap configuration.

Only what is needed before the database is reachable belongs here. Everything
an operator may change at runtime is a settings section (core/settings.py).
"""

import socket
from functools import lru_cache
from pathlib import Path

from pydantic import SecretStr
from pydantic_settings import BaseSettings, SettingsConfigDict


class Config(BaseSettings):
    model_config = SettingsConfigDict(env_prefix="IDEKUBE_")

    database_url: str = "postgresql+asyncpg://idekube:idekube@127.0.0.1:5432/idekube"
    valkey_url: str = "valkey://127.0.0.1:6379/0"
    secret_key: SecretStr = SecretStr("insecure-development-key-change-me")

    host: str = "0.0.0.0"
    port: int = 8080
    log_level: str = "INFO"
    log_json: bool = False

    # Optional YAML file of deployment-level settings, below operator overrides.
    settings_file: Path | None = None
    bootstrap_admin_username: str = "admin"
    bootstrap_admin_password: SecretStr | None = None

    replica: str = socket.gethostname()


@lru_cache
def get_config() -> Config:
    return Config()
