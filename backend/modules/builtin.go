// Package modules lists the modules every build includes.
package modules

import (
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	"github.com/idekube-project/idekube-platform/backend/modules/job"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/system"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// Builtin builds the built-in modules. Order matters where modules release
// what a user owns: a workspace goes before its volumes.
func Builtin(d *module.Deps, drivers *worker.Registry) []*module.Module {
	users := user.New(d)
	teams := team.New(d, users)
	volumes := storage.New(d, teams, drivers)
	workspaces := workspace.New(d, teams, volumes, drivers)
	return []*module.Module{
		users.Module(),
		teams.Module(),
		auth.New(d, users).Module(),
		template.New(d, teams).Module(),
		workspaces.Module(),
		volumes.Module(),
		audit.New(d),
		job.New(d).Module(),
		system.New(d),
	}
}
