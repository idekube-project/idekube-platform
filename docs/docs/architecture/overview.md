---
title: Modules and composition
sidebar_label: Overview
---

## Processes

| Component | What it is |
|---|---|
| API server | Go, a single static binary. Serves the REST API under `/v1`, authorizes workspace traffic for the ingress controller, holds the links to the workers' agents, and runs the reconciler and background jobs. |
| Agent | Go, a single static binary, in each [worker](worker.md)'s cluster. Dials the control plane and drives its cluster. The only component that speaks to Kubernetes. |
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
  cmd/idekube/        the API server; lists the modules compiled in
  cmd/idekube-agent/  the agent of a worker
  app/                assembles the modules into the server and runs it
  core/               what modules build on: api, db, bus (Valkey), settings, authz,
                      reconcile, jobs, ownership, security, metrics
  modules/            auth, user, team, worker, workspace, storage, template, audit, job, system
  worker/             the contract: Driver, the worker settings and the registry of drivers
    link/             the WebSocket link between an agent and the control plane
    agent/            what an agent does with its link
    kubernetes/       the Kubernetes driver and the manifests it applies
  migrations/         SQL migrations (goose), embedded in the binary
  gen/                generated protobuf code
```

The stack: [Huma](https://huma.rocks) on `net/http` for routes and the OpenAPI document, pgx with [sqlc](https://sqlc.dev) for queries, goose for migrations, valkey-go, coder/websocket for the link, and client-go in the agent only.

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
| `worker` | `/v1/workers`, `/v1/workers/connect` | `worker` | links to agents, placement |
| `workspace` | `/v1/workspaces`, `/v1/auth/workspace` | `workspaces` | workspace reconciler, `workspace.sweep_idle`, `workspace.mark_unreachable` |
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
2. accepts the links of the workers' agents, each of which attaches its worker's driver;
3. starts the background work: the bus listener, the periodic settings refresh, the job runner with its schedules, and one loop per reconciler;
4. serves HTTP until it receives SIGTERM, then fails `/readyz`, drains in-flight requests and stops the background work.

## Rules that keep it correct

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.** Request handlers change rows and never call the cluster. See [Desired state and reconciliation](reconciliation.md).
- **The driver boundary is the protobuf contract.** Nothing outside `worker/` imports a Kubernetes client, and the API server links none: agents drive the clusters. See [Workers, agents and the link](worker.md).
- **One transaction per request.** Every operation is registered with `api.Register`, which hands the handler a transaction that begins on its first statement and commits before the response is written, so a failed commit becomes an error response. Services take the transaction and never commit. Work that must follow a commit, such as notifying other replicas, is registered with `tx.OnCommit`.
- **Audit records share the transaction** of the change they describe.
- **Quota checks lock the owner row**, so concurrent requests cannot overspend. The lock order is always owner, then workspace, then volume.
- **Runtime settings, not environment variables**, for anything an operator may change.
- **Jobs are idempotent**: a job interrupted by a crash runs again on another replica.
- **Bus messages are hints.** Every subscriber also converges by polling the database, so a lost message only costs latency.
