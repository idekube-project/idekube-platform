// Package modules lists the modules every build includes.
package modules

import (
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/access"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	"github.com/idekube-project/idekube-platform/backend/modules/backup"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster"
	"github.com/idekube-project/idekube-platform/backend/modules/job"
	"github.com/idekube-project/idekube-platform/backend/modules/mcp"
	"github.com/idekube-project/idekube-platform/backend/modules/network"
	"github.com/idekube-project/idekube-platform/backend/modules/notification"
	"github.com/idekube-project/idekube-platform/backend/modules/observability"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/system"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/variable"
	"github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

// Platform is the built-in modules and the services plugins build on.
type Platform struct {
	Auth          *auth.Auth
	Users         *user.Users
	Teams         *team.Teams
	Workers       *worker.Workers
	Templates     *template.Templates
	Workspaces    *workspace.Workspaces
	Volumes       *storage.Volumes
	Network       *network.Network
	Observability *observability.Observability
	Modules       []*module.Module
}

// Builtin builds the built-in modules around the workers the workspaces run
// on. Order matters where modules release what a user owns: a workspace goes
// before its volumes.
func Builtin(d *module.Deps, workers *worker.Workers) *Platform {
	p := &Platform{Users: user.New(d), Workers: workers}
	p.Teams = team.New(d, p.Users)
	p.Volumes = storage.New(d, p.Teams, workers)
	p.Workspaces = workspace.New(d, p.Teams, p.Volumes, workers)
	p.Templates = template.New(d, p.Teams, workers)
	p.Auth = auth.New(d, p.Users)
	p.Network = network.New(d, p.Workspaces)
	variables := variable.New(d, p.Workspaces)
	obs, obsMod := observability.NewService(d, workers)
	p.Observability = obs
	obs.OnUsage(p.Workspaces.RecordUsageTraffic)
	obs.SetOrphanSessionCounter(p.Workspaces.OrphanUsageSessions)
	p.Modules = []*module.Module{
		workers.Module(),
		p.Users.Module(),
		p.Teams.Module(),
		p.Auth.Module(),
		p.Templates.Module(),
		p.Workspaces.Module(),
		variables.Module(),
		access.New(d, p.Workspaces, workers).Module(),
		p.Volumes.Module(),
		notification.New(d),
		p.Network.Module(),
		cluster.New(d, p.Teams, p.Workspaces, p.Network, variables),
		obsMod,
		backup.New(d, p.Users),
		audit.New(d),
		job.New(d).Module(),
		mcp.New(d),
		system.New(d),
	}
	return p
}
