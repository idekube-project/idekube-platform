// Package module is the unit of composition: the application is the sum of
// its modules.
//
// A module owns its tables, routes, settings, permissions and background
// jobs. Modules are compiled in: cmd/idekube lists them, and a distribution
// with other plugins is a main package that lists those. A plugin is a module
// with a Plugin description, turned on and off at runtime.
package module

import (
	"context"
	"embed"
	"io/fs"
	"reflect"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/ops"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Module struct {
	Name string
	// Set for a plugin. Its Name is then also the plugin's name.
	Plugin *plugin.Info
	// A plugin's own goose migrations, applied after the built-in ones and
	// recorded apart. Its tables reference rows of the built-in modules ON
	// DELETE CASCADE: those are deleted outright.
	Migrations fs.FS
	Routes     func(*api.API)
	Settings   []settings.Entry
	// The permissions this module checks.
	Permissions []authz.Permission
	// Resource capability scopes API tokens may restrict themselves to for this module's routes.
	DomainScopes []authz.DomainScope
	// What a client is told when it breaks one of the module's constraints,
	// by constraint name. Breaking any other is the server's fault.
	Constraints map[string]*apierr.Error
	// Built-in role -> permissions this module grants to it.
	Grants      map[string][]string
	Reconcilers []*reconcile.Reconciler
	// Runs in `idekube migrate` once the schema is up to date, e.g. to seed data.
	Setup func(ctx context.Context) error
	// Runs in `idekube reseal` inside a transaction to re-encrypt rows sealed
	// with a previous secret key under the current key, returning the count updated.
	Reseal func(ctx context.Context, tx *db.Tx) (int, error)
	// Called once settings are loaded and the replica begins running background
	// work; must return promptly after starting any goroutines.
	Start func(ctx context.Context)
	// Called once the replica serves no more requests and runs no more
	// work, to end what the module holds beyond them, e.g. the links of
	// agents; it returns once that has ended, or ctx has.
	Stop func(ctx context.Context)
	// Dependency probes registered on the internal ops server's /healthz/dependencies.
	HealthChecks []ops.DependencyCheck
	// Optional JSON payload callback served on /internal/v1/telemetry/summary.
	TelemetrySummary func(ctx context.Context) (any, error)
	Jobs             []jobs.Kind
	// The actions it audits, e.g. workspace.stop: each is published as an
	// event of its type too, and listed for the audit log's filter.
	Actions []string
	// The other events it publishes, e.g. workspace.running.
	Events []string
	// What it does about events, each run as a job of its own.
	Handlers []events.Handler
	// What it has people told of, named <module>.*.
	Notices []notice.Kind
	// What it tells the UI before anyone is signed in, under its name in
	// /v1/meta while it runs.
	Public *Public
	// What a team holds, counted against its quota.
	Usage ownership.Usage
	// What a team is charged for; nil charges what Usage counts.
	Billable ownership.Usage
	// Settles unsampled billable usage deltas (in unit-hours) inside the billing transaction.
	Settle ownership.Settlement
	// Schedules everything a team holds for deletion.
	Release ownership.Release
	// Stops what a team runs, e.g. when it is out of credit.
	Suspend ownership.Release
}

// Deps are the shared services a module is built with.
type Deps struct {
	Config config.Config
	Pool   *pgxpool.Pool
	// What errors mean, for every module alike.
	Errors    *apierr.Errors
	Bus       *bus.Bus
	Settings  *settings.Store
	Signer    *security.Signer
	Passwords *security.Passwords
	Ownership *ownership.Registry
	Jobs      *jobs.Runner
	Guard     *guard.Guard
	// Where modules register their metrics, served on /metrics.
	Metrics prometheus.Registerer
	// Which plugins are on.
	Plugins *plugin.Registry
	// Where modules publish what they observe happen.
	Events *events.Dispatcher
	// Where modules record who changed what; records are events too.
	Audit *audit.Recorder
	// What modules have people told of, and the module that tells them.
	Notices *notice.Registry
	// The object store of the settings section object_storage.
	Objects *objectstore.Store
}

// Public is what a module tells the UI before anyone is signed in.
type Public struct {
	Type reflect.Type
	Get  func(ctx context.Context, q db.DBTX) (any, error)
}

// Tells makes a module's Public of what get returns.
func Tells[T any](get func(ctx context.Context, q db.DBTX) (T, error)) *Public {
	return &Public{Type: reflect.TypeFor[T](), Get: func(ctx context.Context, q db.DBTX) (any, error) {
		return get(ctx, q)
	}}
}

// Migrations is a module's own migrations, embedded from its migrations
// directory:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
// and declared with Migrations: module.Migrations(migrations).
func Migrations(embedded embed.FS) fs.FS {
	own, err := fs.Sub(embedded, "migrations")
	if err != nil {
		// Only a malformed path fails, and the path is fixed.
		panic(err)
	}
	return own
}
