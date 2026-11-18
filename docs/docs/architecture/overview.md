---
title: Modules and composition
sidebar_label: Overview
---

## Processes

| Component | What it is |
|---|---|
| API server | Go, a single static binary. Serves the REST API under `/v1`, authorizes workspace traffic for the ingress controller, and runs the reconciler and background jobs. |
| Frontend | Vue 3 + TypeScript single-page application, served as static files by nginx. Its API types are generated from the backend's OpenAPI document. |
| PostgreSQL | All persistent state: users, templates, workspaces, volumes, settings, audit log. |
| Valkey | Refresh tokens, pending sign-ins, buffered activity timestamps, and a pub/sub channel that nudges other replicas. |

The API server image has one entry point, `idekube`, with three commands:

| Command | Purpose |
|---|---|
| `idekube serve` | Run the API server. |
| `idekube migrate` | Bring the schema up to date and create the first administrator. Safe to run concurrently. |
| `idekube openapi` | Print the OpenAPI document. |

## Source layout

```text
backend/
  cmd/idekube/  the command; lists the modules compiled in
  app/          assembles the modules into the server and runs it
  core/         what modules build on: api, db, bus (Valkey), settings, authz,
                reconcile, tasks, ownership, security, metrics
  modules/      auth, user, workspace, storage, template, audit, system
  worker/       Driver interface, manifests and the Kubernetes driver
  migrations/   SQL migrations (goose), embedded in the binary
  gen/          generated protobuf code
```

The stack: [Huma](https://huma.rocks) on `net/http` for routes and the OpenAPI document, pgx with [sqlc](https://sqlc.dev) for queries, goose for migrations, valkey-go, and client-go.

## Modules

The backend is the sum of its modules. A module owns its tables, queries, routes, runtime settings, permissions and background work, and declares them in a `module.Module` (`core/module`):

| Field | Contributes |
|---|---|
| `Name` | Identifier. |
| `Routes` | Registers the module's operations. |
| `Settings` | [Runtime settings](../administration/settings.md) sections. |
| `Grants` | Permissions the module gives to each role. |
| `Reconcilers` | Reconcilers for the module's resources. |
| `Jobs` | [Background job](jobs.md) kinds, scheduled or enqueued. |
| `Usage` | What a user holds, counted against the quota, for example `{"storage_mb": 2048}`. |
| `Release` | Schedules everything a user owns for deletion. |

Built-in modules:

| Module | Routes | Settings | Background work |
|---|---|---|---|
| `user` | `/v1/users` | `users` | `user.collect_deleted` |
| `auth` | `/v1/auth` | `auth` | |
| `template` | `/v1/templates` | | |
| `workspace` | `/v1/workspaces`, `/v1/auth/workspace` | `workspaces`, `cluster` | workspace reconciler, `workspace.sweep_idle` |
| `storage` | `/v1/volumes` | `storage` | volume reconciler |
| `audit` | `/v1/audit` | `audit` | `audit.prune` |
| `job` | `/v1/jobs`, `/v1/job-kinds` | `jobs` | `jobs.prune` |
| `system` | `/v1/meta`, `/v1/settings`, `/v1/system` | `platform` | |

The server itself serves `/healthz`, `/readyz` and `/metrics`. The order of the built-in list (`modules.Builtin`) matters where modules release what a user owns: workspaces go before their volumes.

### Plugins

Modules are compiled in. A plugin is a Go package that builds a `module.Module`; a build that includes it is a copy of `cmd/idekube/main.go` that appends it to the list of modules. Everything under `core/` and `modules/` is importable, so a plugin can use the same building blocks and call the built-in modules, for example to lock an owner before it changes what the owner holds.

## Start-up

`app.Assemble` builds the modules, registers their settings sections, grants, ownership hooks and reconcilers, and lets each register its routes. It does no I/O, which is how `idekube openapi` describes the API without a database. `idekube serve` then:

1. connects to PostgreSQL and Valkey and loads the settings;
2. registers the Kubernetes driver for the cluster named `default`;
3. starts the background work: the bus listener, the periodic settings refresh, the job runner with its schedules, and one loop per reconciler;
4. serves HTTP until it receives SIGTERM, then fails `/readyz`, drains in-flight requests and stops the background work.

## Rules that keep it correct

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.** Request handlers change rows and never call the cluster. See [Desired state and reconciliation](reconciliation.md).
- **The driver boundary is the protobuf contract.** Nothing outside `worker/` imports a Kubernetes client. See [Worker contract](worker.md).
- **One transaction per request.** Every operation is registered with `api.Register`, which hands the handler a transaction that begins on its first statement and commits before the response is written, so a failed commit becomes an error response. Services take the transaction and never commit. Work that must follow a commit, such as notifying other replicas, is registered with `tx.OnCommit`.
- **Audit records share the transaction** of the change they describe.
- **Quota checks lock the owner row**, so concurrent requests cannot overspend. The lock order is always owner, then workspace, then volume.
- **Runtime settings, not environment variables**, for anything an operator may change.
- **Jobs are idempotent**: a job interrupted by a crash runs again on another replica.
- **Bus messages are hints.** Every subscriber also converges by polling the database, so a lost message only costs latency.
