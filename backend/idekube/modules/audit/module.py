from idekube.core.module import Module
from idekube.core.tasks import PeriodicTask

from .router import router
from .service import AuditSettings, prune

module = Module(
    name="audit",
    router=router,
    settings=(AuditSettings,),
    grants={"admin": frozenset({"audit:read"})},
    tasks=(PeriodicTask("audit.prune", 3600, prune),),
)
