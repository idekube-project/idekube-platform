---
title: Extending the backend
sidebar_label: Extending
---

How the pieces fit is described in [Modules and composition](../architecture/overview.md). This page lists the steps for common changes.

## Add a migration

Every schema change ships with an Alembic migration in `backend/idekube/migrations/versions/`. Change the SQLAlchemy model, then, with the development database up to date:

```shell
cd backend
uv run idekube migrate
uv run alembic revision --autogenerate --rev-id 0002 -m "add volume labels"
```

Review the generated file: autogeneration does not see everything. Files are named `<revision>_<slug>.py`, and revisions are numbered sequentially after `0001`.

`idekube migrate` applies migrations; every API server pod runs it before serving. Concurrent runs serialize on a PostgreSQL advisory lock. During a rolling upgrade old replicas keep running against the new schema, so keep migrations compatible with the previous release.

## Add a settings section

1. Subclass `Section` from `idekube.core.settings` with a `name`, a `title` and typed fields with defaults. Comment each field: operators read them.
2. Add the class to the `settings` tuple of the module's `Module` object.
3. Read it with `settings.get(MySettings)` at the point of use. Do not cache the result: the value changes at runtime.

The section then appears in `GET /v1/settings` and on the Settings page, which renders a form from its JSON Schema. Use `SecretStr` for secrets; they are masked in responses. If the chart should derive a value, add it to `deploy/helm/idekube-platform/templates/settings.yaml`.

Add an environment variable to `core/config.py` only for something the process needs before it can reach the database.

## Add a permission

1. Protect the route with the `require` dependency from `idekube.modules.user.deps`:

   ```python
   @router.get("", dependencies=[Depends(require("report:read"))])
   ```

2. Grant it in the module's `Module` object:

   ```python
   grants={"admin": frozenset({"report:read"})}
   ```

`super_admin` needs no grant. If the UI should show or hide something for it, add the permission to the frontend's permission type as well.

## Add a module

1. Create `backend/idekube/modules/<name>/` with what the module needs: `models.py`, `schemas.py`, `service.py`, `router.py`, and a `module.py` that builds the `Module` object.
2. Add it to `BUILTIN` in `modules/registry.py`. Order matters for `release`: a module whose resources reference another's goes first.
3. Add a migration for its tables, run `make gen`, and write tests.

A module that lives in its own package is exposed through the `idekube.modules` entry-point group instead of step 2; see [Plugins](../architecture/overview.md#plugins).

Conventions a module follows:

- Services take the request's session and never commit.
- Write the audit record with `record(session, actor, "thing.action", target, ...)` in the same transaction as the change.
- Every mutation of something a user owns starts with `users.lock_owner(...)`. If it counts against a quota, call `users.check_quota(...)` under that lock, and contribute to usage through the module's `usage` hook.
- Provide a `release` hook if users own the module's resources, so that deleting a user tears them down.

### A resource that exists outside the database

1. Add the `Reconciled` mixin to the model.
2. Write `handle(row) -> Outcome`, which makes the outside world match the row and reports what it saw, and `finalize(session, row)`, which removes the row once the outside resource is gone. Both must be idempotent.
3. Register `Reconciler(Model, handle, finalize)` in the module.
4. In services, change the row and call `reconcile.request(session, row)`. Never call the cluster from a request handler.

If the resource lives in the cluster, extend the contract in `proto/` and the `Driver` protocol rather than importing a Kubernetes client in the module.

### Periodic work

Register a `PeriodicTask(name, interval_s, run)` in the module. It runs on the leader only and must still be idempotent.
