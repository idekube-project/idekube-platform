from idekube.core.module import Module
from idekube.core.reconcile import Reconciler

from . import service
from .models import Volume
from .router import router

module = Module(
    name="storage",
    router=router,
    settings=(service.StorageSettings,),
    grants={"admin": frozenset({"storage:manage"})},
    reconcilers=(Reconciler(Volume, service.handle, service.finalize),),
    usage=service.usage,
    release=service.release,
)
