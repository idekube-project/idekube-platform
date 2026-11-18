// Package module is the unit of composition: the application is the sum of
// its modules.
//
// A module owns its tables, routes, settings, permissions and background
// work. Modules are compiled in: cmd/idekube lists them, and a build with
// extra plugins is a main package that lists more.
package module

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/tasks"
)

type Module struct {
	Name     string
	Routes   func(*api.API)
	Settings []settings.Entry
	// Role -> permissions this module grants to it.
	Grants      map[string][]string
	Reconcilers []*reconcile.Reconciler
	Tasks       []tasks.Periodic
	// What an owner holds, counted against its quota.
	Usage ownership.Usage
	// Schedules everything an owner holds for deletion.
	Release ownership.Release
}

// Deps are the shared services a module is built with.
type Deps struct {
	Config    config.Config
	Pool      *pgxpool.Pool
	Bus       *bus.Bus
	Settings  *settings.Store
	Signer    *security.Signer
	Ownership *ownership.Registry
	// Whether this replica runs the periodic tasks.
	Leading func() bool
}
