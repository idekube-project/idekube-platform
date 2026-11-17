from idekube.core.module import Module

from .router import router
from .settings import PlatformSettings

module = Module(
    name="system",
    router=router,
    settings=(PlatformSettings,),
    grants={"admin": frozenset({"settings:read"})},
)
