from idekube.core.module import Module
from idekube.core.reconcile import Reconciler
from idekube.core.tasks import PeriodicTask
from idekube.worker.manifests import ClusterSettings

from . import service
from .models import Workspace
from .router import router

module = Module(
    name="workspace",
    router=router,
    settings=(service.WorkspaceSettings, ClusterSettings),
    grants={"admin": frozenset({"workspace:manage"})},
    reconcilers=(Reconciler(Workspace, service.handle, service.finalize),),
    tasks=(PeriodicTask("workspace.sweep_idle", 60, service.sweep_idle),),
    usage=service.usage,
    release=service.release,
)
