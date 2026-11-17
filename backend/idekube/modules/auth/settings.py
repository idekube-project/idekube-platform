from typing import Annotated, Any

from pydantic import BaseModel, ConfigDict, SecretStr, StringConstraints

from idekube.core.settings import Section


class Provider(BaseModel):
    """An OpenID Connect or plain OAuth 2.0 identity provider."""

    model_config = ConfigDict(extra="ignore", use_attribute_docstrings=True)

    name: Annotated[str, StringConstraints(pattern=r"^[a-z0-9][a-z0-9-]{0,31}$")]
    display_name: str = ""
    client_id: str
    client_secret: SecretStr
    issuer: str = ""
    """OIDC issuer; its discovery document supplies any endpoint left empty below."""
    authorization_url: str = ""
    token_url: str = ""
    userinfo_url: str = ""
    scopes: list[str] = ["openid", "profile", "email"]
    userinfo_path: str = "$"
    """JSONPath expressions into the userinfo response."""
    subject_path: str = "sub"
    username_path: str = "preferred_username"
    email_path: str = "email"
    display_name_path: str = "name"
    user_filter: dict[str, Any] = {}
    """MongoDB-style query the userinfo must match for the sign-in to be accepted."""


class AuthSettings(Section):
    name = "auth"
    title = "Authentication"

    password_login: bool = True
    """Accounts allowed to change settings can always sign in with a password."""
    access_token_ttl_s: int = 900
    refresh_token_ttl_s: int = 7 * 86400
    """How long a signed-in browser stays signed in without activity, in seconds."""
    workspace_session_ttl_s: int = 12 * 3600
    """How long an opened workspace stays open before it asks to sign in again, in seconds."""
    providers: list[Provider] = []
