---
title: High availability
---

## API server replicas

Set `apiserver.replicas` to 2 or more. The chart runs the API servers as a StatefulSet with a preferred anti-affinity across nodes and, with more than one replica, a PodDisruptionBudget that allows one replica to be unavailable.

Replicas are identical. Each one:

- serves the API, and the authorization checks the workers' gateways send over their agents' links;
- runs the reconciler, which claims work with leases fenced by a claim count, so that two replicas never handle the same workspace or volume at once;
- keeps an in-memory copy of the runtime settings, refreshed on change and every 30 seconds.

- runs [background jobs](../architecture/jobs.md), including the scheduled ones below. A job runs on one replica at a time under a lease; when that replica dies, another one picks the job up after 30 seconds.

| Job | Interval | Purpose |
|---|---|---|
| `access.sweep_idle` | 60 s | Persist activity timestamps and stop idle workspaces. |
| `user.collect_deleted` | 30 s | Remove deleted users once everything they owned is gone. |
| `audit.prune` | 1 h | Delete audit records past their retention. |
| `jobs.prune` | 1 h | Delete finished jobs past their retention. |

There is no leader to elect. `GET /v1/system` reports the version and the name of the replica that answered.

A replica that dies in the middle of reconciling a workspace loses its claim after 60 seconds and another replica repeats the work. See [Desired state and reconciliation](../architecture/reconciliation.md).

The frontend is stateless; scale it with `frontend.replicas`.

## Worker agents

Each worker runs two agents by default (`agent.replicas`), both active: either applies commands and serves the worker's workspaces. One of them leads and alone does what needs doing once; an agent that lost its link to the control plane gives way to one that has it, and one that stops hands over at once and keeps serving until its gateway is drained, so that a rollout of the agents drops no request. See [Workers](workers.md#agents).

## PostgreSQL and Valkey

The bundled PostgreSQL and Valkey are single instances. For high availability, run them outside the chart and point the platform at them:

```yaml title="values.yaml"
apiserver:
  replicas: 3

postgresql:
  enabled: false
externalDatabase:
  url: postgresql://idekube:password@postgres.example.org:5432/idekube

valkey:
  enabled: false
externalValkey:
  url: valkey://:password@valkey.example.org:6379/0
```

Both URLs are stored in the release secret. In the Helm chart, `apiserver.poolMaxConns` caps each API replica's PostgreSQL pool (default `20`; standalone binaries without `?pool_max_conns=` default to `40`), and the bundled PostgreSQL sets `postgresql.maxConnections` to `200`. Keep `apiserver.replicas * apiserver.poolMaxConns` safely below your PostgreSQL server's `max_connections` (leaving headroom for migration init containers and superuser slots), or place PgBouncer in front of PostgreSQL when scaling past ~8 replicas. To offload read-heavy traffic to a PostgreSQL read replica, set `externalDatabase.readUrl` in the chart (which sets `IDEKUBE_DATABASE_READ_URL`; when unset, reads use `IDEKUBE_DATABASE_URL`). Each pooled connection enforces a 30-second `lock_timeout` alongside `statement_timeout` and `idle_in_transaction_session_timeout` defaults (migrations excepted), which can be tuned in the database URL (e.g. `&statement_timeout=120s`).

What each store means for availability:

- **PostgreSQL** is the source of truth. Without it the API does not answer and nothing is reconciled. Running workspaces keep running, and requests to them keep being admitted as the workers' gateways keep a decision: an allowed one stands a minute, and up to 15 minutes while the control plane does not answer.
- **Valkey** holds refresh tokens, pending sign-ins and buffered activity timestamps, and carries notifications between replicas. Losing its data signs users out of the UI once their access token expires and may delay an idle stop; no resource is lost. Notifications are only hints: every replica also polls the database.
