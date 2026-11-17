from idekube.modules.audit.module import module as audit
from idekube.modules.auth.module import module as auth
from idekube.modules.storage.module import module as storage
from idekube.modules.system.module import module as system
from idekube.modules.template.module import module as template
from idekube.modules.user.module import module as user
from idekube.modules.workspace.module import module as workspace

# Order matters where modules release what a user owns: a workspace goes before its volumes.
BUILTIN = (user, auth, template, workspace, storage, audit, system)
