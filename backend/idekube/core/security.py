import secrets
import string
from datetime import UTC, datetime, timedelta
from typing import Any

import jwt
from argon2 import PasswordHasher
from argon2.exceptions import InvalidHashError, VerificationError

from .config import get_config
from .errors import Unauthorized

_hasher = PasswordHasher()
_ID_ALPHABET = string.ascii_lowercase + string.digits


def hash_password(password: str) -> str:
    return _hasher.hash(password)


def verify_password(password: str, hashed: str | None) -> bool:
    if not hashed:
        return False
    try:
        return _hasher.verify(hashed, password)
    except (VerificationError, InvalidHashError):
        return False


def short_id(length: int = 10) -> str:
    """Random identifier that is a valid DNS label and Kubernetes name suffix."""
    return "".join(secrets.choice(_ID_ALPHABET) for _ in range(length))


def encode_token(audience: str, subject: str, ttl_s: int, **claims: Any) -> str:
    now = datetime.now(UTC)
    payload = {"aud": audience, "sub": subject, "iat": now, "exp": now + timedelta(seconds=ttl_s), **claims}
    return jwt.encode(payload, get_config().secret_key.get_secret_value(), algorithm="HS256")


def decode_token(audience: str, token: str) -> dict[str, Any]:
    try:
        return jwt.decode(
            token, get_config().secret_key.get_secret_value(), algorithms=["HS256"], audience=audience
        )
    except jwt.PyJWTError as exc:
        raise Unauthorized("invalid or expired token", code="invalid_token") from exc
