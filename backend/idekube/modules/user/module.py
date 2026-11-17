from idekube.core.module import Module
from idekube.core.tasks import PeriodicTask

from .router import router
from .service import UserSettings, collect_deleted

module = Module(
    name="user",
    router=router,
    settings=(UserSettings,),
    grants={"admin": frozenset({"user:read", "user:write"})},
    tasks=(PeriodicTask("user.collect_deleted", 30, collect_deleted),),
)
