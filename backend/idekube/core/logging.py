import json
import logging
import sys
from typing import Any

from loguru import logger


class _Intercept(logging.Handler):
    def emit(self, record: logging.LogRecord) -> None:
        logger.opt(depth=6, exception=record.exc_info).log(record.levelname, record.getMessage())


def _json_line(message: Any) -> None:
    record = message.record
    line = {
        "time": record["time"].isoformat(),
        "level": record["level"].name,
        "logger": record["name"],
        "message": record["message"],
    }
    if record["exception"]:
        line["exception"] = str(message).partition("\n")[2].strip()
    sys.stdout.write(json.dumps(line, ensure_ascii=False) + "\n")


def setup(level: str, as_json: bool) -> None:
    """Log to stdout only; shipping and retention belong to the cluster."""
    logger.remove()
    logger.add(_json_line if as_json else sys.stdout, level=level.upper(), backtrace=False, diagnose=False)
    logging.basicConfig(handlers=[_Intercept()], level=level.upper(), force=True)
    for name in ("uvicorn", "uvicorn.error", "uvicorn.access"):
        logging.getLogger(name).handlers = []
        logging.getLogger(name).propagate = True
    logging.getLogger("uvicorn.access").setLevel(logging.WARNING)
