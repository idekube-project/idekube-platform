from idekube.core.module import Module

from .router import router
from .settings import AuthSettings

module = Module(name="auth", router=router, settings=(AuthSettings,))
