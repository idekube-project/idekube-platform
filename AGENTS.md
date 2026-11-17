# AGENTS.md

Guidance for coding agents (and humans) working in this repository.

## What this is

IDEKube Platform is the control plane that gives each user browser-accessible
workspaces (containers from the `idekube-container` family) on Kubernetes.

```
backend/    Python 3.12, FastAPI, SQLAlchemy 2 (async) + Alembic, PostgreSQL, Valkey
frontend/   Vue 3 + TypeScript + Vite SPA
proto/      Control plane <-> worker contract (protobuf)
deploy/     Helm chart, Dockerfiles, local development stack
docs/       Docusaurus site
hack/       One-off cluster bootstrap scripts, not part of the product
```

## Commands

Everything goes through the root `Makefile`; run `make help` for the full list.

```shell
make dev.up            # PostgreSQL + Valkey for local development
make backend.run       # API server on :8080 (applies migrations first)
make frontend.run      # Vite dev server on :5173, proxies /v1 to :8080
make gen               # regenerate protobuf code, openapi.json and the TS client
make fmt lint test     # format, lint and test everything
make images            # docker buildx bake, see docker-bake.hcl
make minikube.up       # build, load and install the chart into minikube
```

`make gen` output is committed. CI fails when it is stale, so run it after
touching `proto/`, an API schema or a route.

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
  `try/except` that only logs and continues.
- **Do not fix what you are about to replace.** When a component is scheduled
  for a rewrite, rewrite it; do not polish it first.

## Backend architecture

The backend is a set of modules assembled by `idekube/app.py`. A module
(`idekube/modules/<name>/`) owns its tables, schemas, service functions, routes,
runtime settings, permissions and background work, and declares them in a
`Module` object. Out-of-tree modules are discovered through the
`idekube.modules` entry-point group; this is the plugin seam.

```
idekube/core/      config, db, bus (Valkey), settings, authz, reconcile, tasks, errors
idekube/modules/   auth, user, workspace, storage, template, audit, system
idekube/worker/    Driver interface and the Kubernetes driver
idekube/gen/       generated protobuf code (do not edit)
```

Rules that keep it correct:

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.**
  API handlers only change rows and bump `generation`. The reconciler
  (`core/reconcile.py`) claims due rows with `FOR UPDATE SKIP LOCKED`, calls
  the driver, and records what it observed. It is level-triggered and safe to
  run on every replica, to crash and to repeat. Never call the cluster from a
  request handler.
- **The driver boundary is the protobuf contract** in `proto/`. The control
  plane builds a `WorkspaceSpec`/`VolumeSpec`; a driver turns it into cluster
  objects. Nothing above `idekube/worker/` may import a Kubernetes client.
  Remote workers will speak the same messages.
- **One transaction per request**, opened by the `Session` dependency.
  Services receive the session and never commit. Audit records are written in
  the same transaction as the change they describe.
- **Quota checks lock the owner row** (`SELECT ... FOR UPDATE`) so concurrent
  requests cannot overspend.
- **Authorization is by permission, not by role.** Routes depend on
  `require("workspace:manage")`; roles are only bundles of permissions.
- **Runtime settings, not environment variables.** Anything an operator may
  want to change lives in a settings section (`core/settings.py`), is stored in
  the database, edited through the API and hot-reloaded on every replica.
  Environment variables are reserved for what is needed to reach the database.
- **Leader-only work** (periodic sweeps) registers a `PeriodicTask`; the task
  runner elects a leader with a PostgreSQL advisory lock. Tasks must still be
  idempotent.
- **Schema changes ship with an Alembic migration** in `backend/idekube/migrations/`.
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
