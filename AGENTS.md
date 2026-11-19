# AGENTS.md

Guidance for coding agents (and humans) working in this repository.

## What this is

IDEKube Platform is the control plane that gives each user browser-accessible
workspaces (containers from the `idekube-container` family) on Kubernetes.

```
backend/    Go: Huma, pgx + sqlc, goose, client-go; PostgreSQL, Valkey
frontend/   Vue 3 + TypeScript + Vite SPA
proto/      Control plane <-> worker contract (protobuf)
deploy/     Helm chart, Dockerfiles, local development stack
docs/       Docusaurus site
e2e/        Browser end-to-end suite (Playwright) against a running installation
scripts/    Developer scripts by purpose (cluster/), not part of the product
```

## Commands

Everything goes through the root `Makefile`; run `make help` for the full list.

```shell
make dev.up            # PostgreSQL + Valkey for local development
make backend.run       # API server on :8080 (applies migrations first)
make frontend.run      # Vite dev server on :5173, proxies /v1 to :8080
make gen               # regenerate protobuf and sqlc code, openapi.json and the TS client
make fmt lint test     # format, lint and test everything
make images            # docker buildx bake, see docker-bake.hcl
make minikube.up       # build, load and install the chart into minikube
```

`make gen` output is committed. CI fails when it is stale, so run it after
touching `proto/`, a migration, a query, an API type or an operation.

## Writing code

- **English only** for code, comments, commit messages and docs.
- **Comments are rare.** Write one only when the code cannot say it: a
  non-obvious constraint, an invariant, a reason. Never narrate what the next
  line does, never leave commented-out code.
- **Let the structure prevent the bug.** Reach for a data model, a state
  machine, a constraint or a single code path before reaching for another
  `if`. Nested conditionals that patch special cases are a design smell;
  fix the design.
- **Standard and concise.** Use the idiom of the framework. No wrappers around
  things that already work, no speculative abstraction, no compatibility shims
  for code that has no users yet.
- **Always think distributed.** Several API replicas run at once and any of
  them can die between two statements. For every write ask: what if this runs
  twice, concurrently, or stops half-way? Prefer idempotent, level-triggered
  logic and database-enforced invariants over in-memory state and locks.
- **Edge cases are part of the feature**: empty input, the last item, the
  deleted parent, the expired token, the resource that vanished upstream.
- **No defensive theatre.** Validate at the system boundary (HTTP input,
  external APIs) and trust internal code after that. No redundant checks, no
  hash or checksum verification without a threat it actually answers, no
  error that is only logged and then ignored.
- **Do not fix what you are about to replace.** When a component is scheduled
  for a rewrite, rewrite it; do not polish it first.
- **Reuse before you write.** Share one component, constant or helper instead
  of defining it twice. When a stable, well-maintained library already does
  the job, use it; do not build your own.
- **Do not paper over a concurrency problem.** A race, a lost update or a
  flaky ordering means the model is wrong. No retry loop, sleep or swallowed
  conflict to hide it; remodel until it cannot happen: event-driven flow, an
  explicit state machine, idempotent operations.
- **Always think production.** This is a production system, not a demo.
  Partial failure is always present: the call that times out after it
  succeeded, the dependency that is down, the step that ran while the next
  one did not. Design for the real scenario, not the happy path.

## Backend architecture

The backend is one Go module. `app` assembles a list of modules into the
server. A module (`modules/<name>/`) owns its tables, queries, routes, runtime
settings, permissions and background work, and declares them in a
`module.Module`. Modules are compiled in: `cmd/idekube` lists the built-in ones
and the plugins of `plugins/`, and a distribution with other plugins is a main
package that lists those, so `core/` and `modules/` stay importable (no
`internal/`). A plugin is a module with a `Plugin` description that
administrators turn on and off at runtime; see docs/development/plugins.md.

```
cmd/idekube/   the command: serve, migrate, openapi
app/           assembly and the server's lifecycle
core/          api, apierr, audit, db, bus (Valkey), settings, authz, reconcile, jobs,
               events, plugin, ownership, security, schema, metrics, logging,
               config, platform
modules/       auth, user, team, workspace, storage, template, audit, job, system
plugins/       the plugins of this distribution, one package each
worker/        Driver interface, manifests and the Kubernetes driver
migrations/    goose SQL migrations, embedded
gen/           generated protobuf code (do not edit)
```

Queries are SQL in each module's `queries.sql`; sqlc generates the module's
`store` package. Routes and the OpenAPI document come from Huma.

Rules that keep it correct:

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.**
  API handlers only change rows and bump `generation`. The reconciler
  (`core/reconcile`) claims due rows with `FOR UPDATE SKIP LOCKED`, calls the
  driver, and records what it observed. It is level-triggered and safe to run
  on every replica, to crash and to repeat. Never call the cluster from a
  request handler.
- **The driver boundary is the protobuf contract** in `proto/`. The control
  plane builds a `WorkspaceSpec`/`VolumeSpec`; a driver turns it into cluster
  objects. Nothing outside `worker/` may import a Kubernetes client. Remote
  workers will speak the same messages.
- **One transaction per request.** Register every operation with
  `api.Register`; the handler gets a transaction that commits before the
  response is written. Services take the transaction and never commit. Audit
  records are written in the same transaction as the change they describe.
- **Resources belong to teams.** Every account has a personal team. Quota and
  credit checks lock the team row (`Teams.Lock`, then `Teams.Admit`) so
  concurrent requests cannot overspend; lock order is team, workspace, volume.
- **Authorization is by permission, not by role.** Operations require
  `api.Require("workspace:manage")`; roles are only bundles of permissions.
  A module declares its `Permissions` and grants them to built-in roles;
  access to a team's resources goes through `team.Authorize`.
- **Runtime settings, not environment variables.** Anything an operator may
  want to change lives in a settings section (`core/settings`), is stored in
  the database, edited through the API and hot-reloaded on every replica.
  Environment variables are reserved for what is needed to reach the database.
- **Background work is a job** (`core/jobs`): a module lists `jobs.Kind`s,
  periodic ones with `Every`, and enqueues others in the request's
  transaction. Any replica runs them under a lease; a crash means the job runs
  again, so jobs are idempotent. There is no leader.
- **Schema changes ship with a migration** in `backend/migrations/`, and the
  database holds the invariants: defaults, constraints, the `updated_at` trigger.
- **Plugins hook in, the platform does not reach out.** A plugin acts through
  events (every audit record, observed phases), template fields and workspace
  contributions; core code never names a plugin. Its tables are named
  `<plugin>_...` and let go of the platform's rows (`ON DELETE CASCADE` or
  `SET NULL`); its event handlers are idempotent on the event's ID; whatever
  it manages outside the database converges to its off state when it is off.
- Errors the client should see are `apierr` errors; anything else is a 500
  that is logged.
- Unknown fields in a template spec are preserved and ignored, never rejected.

## Frontend architecture

- API types and the client come from `src/api/schema.d.ts`, generated from the
  backend OpenAPI document. Never hand-write a request or response type.
- Server state goes through TanStack Query; there is no global store for it.
- Every user-facing string goes through `vue-i18n` (`en`, `zh`, `fr`).
- Colours come from the design tokens in `src/styles/`; both themes must work.

## Git

- Conventional commits (`feat:`, `fix:`, `refactor:`, `docs:`, `build:`, `ci:`,
  `test:`, `chore:`), imperative mood, in English. The body explains why.
- One logical change per commit. Do not mix a refactor with a behaviour change.
