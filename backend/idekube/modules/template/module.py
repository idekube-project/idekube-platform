from idekube.core.module import Module

from .router import router

module = Module(
    name="template",
    router=router,
    grants={
        "user": frozenset({"template:read"}),
        "admin": frozenset({"template:read", "template:write"}),
    },
)
