---
title: Modules and composition
sidebar_label: Overview
---

## Processes

| Component | What it is |
|---|---|
| API server | Python 3.12, FastAPI, SQLAlchemy 2 (async) with Alembic. Serves the REST API under `/v1`, authorizes workspace traffic for the ingress controller, and runs the reconciler and periodic tasks. |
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
backend/idekube/
  app.py        assembles the modules into the application
  core/         config, db, bus (Valkey), settings, authz, reconcile, tasks, errors, metrics
  modules/      auth, user, workspace, storage, template, audit, system
  worker/       Driver interface and the Kubernetes driver
  gen/          generated protobuf code
  migrations/   Alembic migrations
```

## Modules

The backend is the sum of its modules. A module owns its tables, schemas, service functions, routes, runtime settings, permissions and background work, and declares them in a `Module` object (`core/module.py`):

| Field | Contributes |
|---|---|
| `name` | Identifier. |
| `router` | The module's routes. |
| `settings` | [Runtime settings](../administration/settings.md) sections. |
| `grants` | Permissions the module gives to each role. |
| `reconcilers` | Reconcilers for the module's resources. |
| `tasks` | Periodic, leader-only tasks. |
| `usage` | What a user holds, counted against the quota, for example `{"storage_mb": 2048}`. |
| `release` | Schedules everything a user owns for deletion. |

Built-in modules:

| Module | Routes | Settings | Background work |
|---|---|---|---|
| `user` | `/v1/users` | `users` | `user.collect_deleted` |
| `auth` | `/v1/auth` | `auth` | |
| `template` | `/v1/templates` | | |
| `workspace` | `/v1/workspaces` | `workspaces`, `cluster` | workspace reconciler, `workspace.sweep_idle` |
| `storage` | `/v1/volumes` | `storage` | volume reconciler |
| `audit` | `/v1/audit` | `audit` | `audit.prune` |
| `system` | `/v1/meta`, `/v1/settings`, `/v1/system`, `/healthz`, `/readyz` | `platform` | |

The order of the built-in list matters where modules release what a user owns: workspaces go before their volumes.

### Plugins

Out-of-tree modules are discovered through the `idekube.modules` entry-point group. A package that exposes a `Module` object there is loaded after the built-in modules, with the same capabilities:

```toml title="pyproject.toml of a plugin"
[project.entry-points."idekube.modules"]
example = "idekube_example.module:module"
```

Install the package into the API server image to enable it.

## Start-up

`create_app()` loads the modules, registers their settings sections and grants, and includes their routers. When the server starts it:

1. connects to PostgreSQL and Valkey and loads the settings;
2. registers the Kubernetes driver for the cluster named `default`;
3. starts the background jobs: the bus listener, the periodic settings refresh, the leader election with its periodic tasks, and one loop per reconciler.

## Rules that keep it correct

- **Desired state lives in PostgreSQL; the cluster is reconciled to it.** Request handlers change rows and never call the cluster. See [Desired state and reconciliation](reconciliation.md).
- **The driver boundary is the protobuf contract.** Nothing outside `idekube/worker/` imports a Kubernetes client. See [Worker contract](worker.md).
- **One transaction per request.** Services receive the session and never commit. The transaction commits before the response is sent, so a failed commit becomes an error response. Work that must follow a commit, such as notifying other replicas, is registered as an on-commit hook.
- **Audit records share the transaction** of the change they describe.
- **Quota checks lock the owner row**, so concurrent requests cannot overspend. The lock order is always owner, then workspace, then volume.
- **Runtime settings, not environment variables**, for anything an operator may change.
- **Leader-only work is still idempotent**: leadership can move between two runs.
- **Bus messages are hints.** Every subscriber also converges by polling the database, so a lost message only costs latency.
