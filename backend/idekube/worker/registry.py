from .driver import Driver

_drivers: dict[str, Driver] = {}


def register(cluster: str, driver: Driver) -> None:
    _drivers[cluster] = driver


def get(cluster: str) -> Driver:
    return _drivers[cluster]
