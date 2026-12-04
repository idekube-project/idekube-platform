# AGENTS.md

Guidance for coding agents (and humans) working in this repository.

## What this is

IDEKube Platform is the control plane that gives each user browser-accessible
workspaces (containers from the `idekube-container` family) on Kubernetes.

```
backend/    Go: Huma, pgx + sqlc, goose, client-go; PostgreSQL, Valkey
frontend/   Vue 3 + TypeScript + Vite SPA
proto/      Control plane <-> worker contract (protobuf)
deploy/     Helm chart, Docker Compose deployment, Dockerfiles, local development stack
docs/       Docusaurus site, served at docs.idekube.io
sites/      The project's other websites, one directory each: landing/ at idekube.io
e2e/        Browser end-to-end suite (Playwright) against a running installation
scripts/    Developer scripts by purpose (cluster/, git/, test/), not part of the product
```

## Commands

Everything goes through the root `Makefile`; run `make help` for the full list.

```shell
make dev.up            # PostgreSQL + Valkey for local development
make backend.run       # API server on :8080 (applies migrations first)
make frontend.run      # Vite dev server on :5173, proxies /v1 to :8080
make gen               # regenerate protobuf and sqlc code, openapi.json and the TS clients
make fmt lint test     # format, lint and run standard tests (GROUP=<name>, TIER=extended, NOCACHE=1)
make test.unit         # backend and frontend unit tests without PostgreSQL or Valkey (GROUP=<name>)
make ci                # what main CI runs: gen.check, lint, full uncached tests (TIER=extended), docs; PR CI runs standard
make hooks             # check commit messages before each commit, as CI does
make images            # docker buildx bake, see docker-bake.hcl
make minikube.up       # build, load and install the chart into minikube
make e2e               # standard E2E suite against minikube (GROUP=<name>, TIER=extended)
make docs.shots        # retake the docs' screenshots from minikube (SHOTS=<path>, LOCALE=<lang>, UPDATE=all)
```

`make gen` output is committed. CI fails when it is stale, so run it after
touching `proto/`, a migration, a query, an API type or an operation. Two
branches that both change what it derives from conflict in its output
(`backend/gen`, the `store` packages, `openapi.json`, `frontend/src/api`):
take either side, run `make gen`, and commit what it writes.

A feature is a module of its own: what it adds is in its directory
(`backend/modules/<name>` or `backend/plugins/<name>`, and the same under
`frontend/src`), declared in its `module.Module` and found by the
frontend by its place. Where adding one means changing a file every other
feature changes too, that file is a seam to mend, not a list to extend;
docs/docs/development/extending.md lists the few places a new module is
still named.

Most rules below are checked, not only written: golangci-lint (depguard,
forbidigo) and `backend/archtest` for the backend's boundaries (store
imports, one writer per table, the schema a module may read, every error
code listed, every test assigned to a subsystem in `scripts/test/groups.json`),
assembly (`app.Assemble`) for plugins, permissions and events,
eslint for the frontend's, vitest for messages (every key a source names,
every error code, audit action and setting labelled), `buf lint`/`buf
breaking` for the worker contract, and the commit-msg hook. A check that
fails names the rule; follow it rather than silencing it. What no check
can state (the scenario that breaks security, scale, a long run, an upgrade
or a page's reader) the auditor (`SOUL.md`) looks for.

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
- **Docs move with the code.** A change people see, in the UI, the API, a
  setting, a permission or the chart, updates the page of `docs/` that
  describes it, and its pictures; docs/AGENTS.md says how.
- **Always think production.** This is a production system, not a demo.
  Partial failure is always present: the call that times out after it
  succeeded, the dependency that is down, the step that ran while the next
  one did not. Design for the real scenario, not the happy path.
- **Hold the security fences.** `docs/docs/development/security.md` is
  mandatory for every change. Test the adversarial and partial-failure
  interleavings it names. Keep open findings and their reproductions in the
  Git-ignored `FIXME.md`; public docs state invariants, not exploit steps.

## Backend architecture

The backend is one Go module. `app` assembles a list of modules into the
server. A module (`modules/<name>/`) owns its tables, queries, routes, runtime
settings, permissions and background work, and declares them in a
`module.Module`. Modules are compiled in: `modules.Builtin` builds the
built-in ones, `plugins.All` the plugins of `plugins/`, and `cmd/idekube`
lists both; a distribution with other plugins is a main package that lists
those, so `core/` and `modules/` stay importable (no `internal/`). What the
platform does by itself is a built-in module, always there, whatever it is
built on: notifications, the network between workspaces, clusters. A plugin
is a module with a `Plugin` description that administrators turn on and off
at runtime, and connects the platform to what an installation may not have
(a Git host, an LMS); see docs/docs/development/plugins.md. Both join the
platform through the same seams, and neither is named by what it builds on.

```
cmd/           idekube (serve, migrate, openapi), idekube-agent, idekube-sidecar
app/           assembly and the server's lifecycle
core/          api, apierr, audit, authz, bus (Valkey), config, db, events, guard,
               jobs, logging, metrics, module, notice, objectstore, ownership,
               platform, plugin, reconcile, safe, schema, security, settings,
               text, work
modules/       auth, user, team, worker, workspace, access, variable, storage,
               template, notification, network, cluster, audit, job, system
plugins/       the plugins of this distribution, one package each
worker/        the Driver interface and what runs in a worker's cluster: link
               (the framed WebSocket to the control plane), agent, kubernetes
               (the driver), gateway (Envoy's control plane), sidecar
archtest/      tests of the module boundaries no linter states
tests/         the assembled server against PostgreSQL and Valkey; settings golden files
migrations/    the server's own goose migrations; each module has its own
gen/           generated protobuf code (do not edit)
```

Queries are SQL in each module's `queries.sql`; sqlc generates the module's
`store` package. Routes and the OpenAPI document come from Huma.

Rules that keep it correct:

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.**
  API handlers only change rows and bump `generation` (`reconcile.Request`).
  The reconciler (`core/reconcile`) leases due rows (`lease_until`, fenced by
  `claims`), calls the driver, and records what it observed, or a failure's
  code and shown message with a backoff. It is level-triggered and safe to run
  on every replica, to crash and to repeat. Never call the cluster from a
  request handler.
- **Leased work runs on `core/work`**: jobs and reconciled rows alike, on
  slots that refill as items end, with leases renewed and an item cancelled
  before its lease may run out; a stopping replica hands its items back.
- **The driver boundary is the protobuf contract** in `proto/`. Resources are
  of a kind (`workspace`, `volume`) named by `Object{kind, id}`; a command
  applies or deletes one, and a driver turns it into cluster objects. Nothing
  outside `worker/` may import a Kubernetes client. Every worker, the local one
  too, is an agent in its cluster that dials the control plane; its link is
  held by one replica at a time, `worker.Registry` hands out drivers only for
  links this replica holds and agents that apply the kind, and a reconciler
  claims only rows of those workers. The module that owns a kind answers for
  its rows through `Workers.Resource`; what agents ask is served through
  `workers.Serve` and what they are told through `Workers.Tell`. What an
  agent does besides applying its kinds is a feature it lists when it
  connects, at a version (`worker.Feature`, e.g. `gang.v1`): say in
  `worker/features.go` what of a resource asks for it, and what needs it
  goes only to agents that list it. A feature that changes past what the
  other end can ignore takes its next version, listed beside the earlier
  ones while the agent still does those; never raise the protocol for it.
  `link.Protocol` is the link itself, how frames are framed and answered:
  a control plane speaks every protocol from `link.Oldest` (the previous
  release's) on. A new field or frame needs neither: an agent refuses a
  command with a field it does not know. No frame may exceed
  `link.MaxFrame`; page or bound what could.
- **The agent catches up by snapshots, not by replaying changes.** Objects
  carry their worker (`idekube.io/worker`) and the generation of their row;
  on every link the agent sends what its cluster holds and the control plane
  nudges only the rows that differ (`Resource.Diff`). No row is re-applied on
  a timer. A worker's agents elect a leader with a Lease: only singleton
  work (removing orphans, the network check, the inventory, sidecar TLS
  renewal checks, self-upgrade) runs on it; sidecar configuration pushes are
  Rendezvous-sharded across active sharding-capable agents (falling back to
  leader-only when standalone or without peer pod watch). A worker in
  maintenance, by hand or on evidence that the database went back
  (`worker_state.epoch`), applies and removes nothing until it is resumed.
- **A workspace's pod is never replaced in place.** It runs as a StatefulSet
  of one replica that the driver changes only through zero, so that no two
  pods ever mount its `ReadWriteOnce` volumes.
- **The sidecar makes no request.** The agent configures it with a token only
  they hold; what the sidecar does reaches no further than its workspace.
- **One transaction per request.** Register every operation with
  `api.Register`; the handler gets a transaction that commits before the
  response is written. Services take the transaction and never commit. Audit
  records are written in the same transaction as the change they describe.
- **Resources belong to teams.** Every account has a personal team. Quota and
  credit checks lock the team row (`Teams.Lock`, then `Teams.Admit`) so
  concurrent requests cannot overspend; lock order is team, a plugin's own
  rows, workspace, volume.
- **Authorization is by permission, not by role.** Operations require
  `api.Require("workspace:manage")`; roles are only bundles of permissions.
  A module declares its `Permissions` and grants them to built-in roles;
  access to a team's resources goes through `team.Authorize`.
- **Runtime settings, not environment variables.** Anything an operator may
  want to change lives in a settings section (`core/settings`), is stored in
  the database, edited through the API and hot-reloaded on every replica.
  Environment variables are reserved for what a process needs before it can
  read settings: how to reach PostgreSQL and Valkey, the secret key, where it
  listens, how it logs, the bootstrap administrator, the replica's name and
  the deployment's settings file (`core/config`). The agent and the sidecar,
  which have no database, are configured by theirs.
- **Background work is a job** (`core/jobs`): a module lists `jobs.Kind`s,
  periodic ones with `Every`, and enqueues others in the request's
  transaction. Any replica runs them under a lease; a crash means the job runs
  again, so jobs are idempotent. There is no leader. A job's `Key` holds one
  queued and one running job at most.
- **A module declares what it publishes.** The actions it audits
  (`Actions`, each also an event) and its other events (`Events`); a handler
  of an undeclared type fails assembly. What it tells the UI before sign-in is
  its `Public`, served under its name in `/v1/meta`. A settings section
  belongs to one module: others ask that module, they do not read it. What
  it has people told of are its `Notices` (`core/notice`), each about its
  own events; the notification module delivers them and names no other
  module. Why the platform stops a workspace is one of `workspace.Reason*`
  (idle, credit, a lost volume, no room to start); a module that stops
  workspaces for a reason of its own names the reason after itself.
- **Schema changes ship with a migration** in the migrations of the module
  that owns the table (`modules/<m>/migrations/`; the server's own tables in
  `backend/migrations/`), and the database holds the invariants: defaults,
  constraints, the `updated_at` trigger. Modules migrate in the order of
  `modules.Builtin` and read, in `sqlc.yaml`, only the schema of the modules
  before them. Migrations only expand the schema, as the previous release
  runs against it during a rolling upgrade: a step that drops, renames,
  retypes or newly requires a column says `-- contract:` and why, once no
  release that reads it runs (`archtest`).
- **Every table has one writer**, the module that owns it; others go through
  its service, never through its generated `store`.
- **Plugins hook in, the platform does not reach out.** A plugin acts through
  events (every audit record, observed phases), template fields and workspace
  contributions; core code never names a plugin. A contribution sees a
  workspace as a `workspace.Seen`, never its row; what a workspace asks of
  a plugin and what it tells are typed with `workspace.Extend`. A plugin
  knows nothing of the worker contract (`gen/`, `worker/`): what it adds to
  a workspace it adds through `workspace.Provisioning`; only the platform's
  own modules add to the contract's messages (`Spec`, `Sidecar`). Its tables are named
  `<plugin>_...` and let go of the platform's rows (`ON DELETE CASCADE` or
  `SET NULL`); its event handlers are idempotent on the event's ID; whatever
  it manages outside the database converges to its off state when it is off.
  What it adds is named after it: job kinds `<plugin>.*`, settings sections
  `<plugin>` or `<plugin>_*`, permissions `<plugin>:*`, events `<plugin>.*`.
- Errors the client should see are `apierr` errors; anything else is a 500
  that is logged. A database constraint a client may break is declared on its
  module (`Constraints`); breaking any other is the server's fault.
  `apierr.Errors.Classify` is the one reading of an error for the API, jobs and
  reconcilers: what is shown, whether trying again may help, whether to log.
- **A panic fails one unit of work, not the process.** Requests, job attempts,
  reconciled rows, link frames and bus handlers run behind `core/safe`; a
  goroutine of your own that runs units of work does too.
- Unknown fields in a template spec are preserved and ignored, never rejected.

## Frontend architecture

- API types and the client come from `src/api/schema.ts`, generated from the
  backend OpenAPI document with every enum's values: permissions, phases,
  audit actions and what plugins add to workspaces among them. Never
  hand-write a request or response type, nor a list the API describes.
- Server state goes through TanStack Query; there is no global store for it.
  A query of an endpoint is `apiQuery(path, params)`, keyed by what it asks;
  any other is named in `src/api`. An action invalidates the resources it
  changes, by name (`Resource`), not by key.
- A page's place in the sidebar and the permission that shows it are its
  route's `meta.menu` and `meta.permission`, a module's too.
- The UI of a built-in module is a directory of `src/modules`, a plugin's one
  of `src/plugins`; both are a `ModuleDefinition`, found by their place, and
  nothing lists them.
- Every user-facing string goes through `vue-i18n` (`en`, `zh`, `fr`); a
  module's live in its `messages/`, under `modules.<name>`.
- Colours come from the design tokens in `src/styles/`, named as shadcn-vue
  names them; both themes must work. Tailwind's own palette is not compiled
  in. A palette (`palettes.css`) colours the brand, nothing else.
- Requests go through `src/api`.
- People edit settings as forms, never as JSON: the Settings page renders a
  section from its schema, which its struct tags shape (`unit`, `advanced`,
  `when`), and every field, a nested type's too, is labelled in the
  messages. What no control fits is written as YAML.
- The components are shadcn-vue's: `src/components/ui` holds them as its CLI
  adds them (`pnpm dlx shadcn-vue add <name>`), owned and changed here, and
  is the only place that imports Reka UI. What the app composes of them
  more than once (a labelled field, a select of options, a dialog with a
  form) is in `src/components/common`.

## Git

- Conventional commits (`feat:`, `fix:`, `refactor:`, `docs:`, `build:`, `ci:`,
  `test:`, `chore:`), lower case and imperative, in English. The body explains
  why.
- One logical change per commit. Do not mix a refactor with a behaviour change.
- Legacy tags and branches prior to `v0.1.0` (`v0.0.*`, `archive/dev`, `dev`,
  `fix-rf1123`) are intentionally preserved historical snapshots from earlier
  archived prototypes (including unrelated frontend-only tags
  `v0.0.11-ng`–`v0.0.13`) and should not be rewritten or deleted. Any test OAuth
  credentials present in deleted pre-`v0.1.0` commits have already been revoked.
