---
title: High availability
---

## API server replicas

Set `apiserver.replicas` to 2 or more. The chart runs the API servers as a StatefulSet with a preferred anti-affinity across nodes and, with more than one replica, a PodDisruptionBudget that allows one replica to be unavailable.

Replicas are identical. Each one:

- serves the API and the ingress controller's authorization requests;
- runs the reconciler, which claims work with row locks so that two replicas never handle the same workspace or volume at once;
- keeps an in-memory copy of the runtime settings, refreshed on change and every 30 seconds.

Exactly one replica is the **leader** and additionally runs the periodic tasks:

| Task | Interval | Purpose |
|---|---|---|
| `workspace.sweep_idle` | 60 s | Persist activity timestamps and stop idle workspaces. |
| `user.collect_deleted` | 30 s | Remove deleted users once everything they owned is gone. |
| `audit.prune` | 1 h | Delete audit records past their retention. |

The leader is the replica that holds a PostgreSQL session advisory lock. The database releases the lock the moment the leader's connection dies, and another replica acquires it within about 5 seconds. No timeout needs tuning.

`GET /v1/system` reports the version, the name of the replica that answered and whether it is the leader. The `idekube_leader` metric exposes the same per replica.

A replica that dies in the middle of reconciling a workspace loses its claim after 60 seconds and another replica repeats the work. See [Desired state and reconciliation](../architecture/reconciliation.md).

The frontend is stateless; scale it with `frontend.replicas`.

## PostgreSQL and Valkey

The bundled PostgreSQL and Valkey are single instances. For high availability, run them outside the chart and point the platform at them:

```yaml title="values.yaml"
apiserver:
  replicas: 3

postgresql:
  enabled: false
externalDatabase:
  url: postgresql+asyncpg://idekube:password@postgres.example.org:5432/idekube

valkey:
  enabled: false
externalValkey:
  url: valkey://:password@valkey.example.org:6379/0
```

Both URLs are stored in the release secret.

What each store means for availability:

- **PostgreSQL** is the source of truth. Without it the API does not answer and nothing is reconciled. Running workspaces keep running, and requests to them keep being admitted for as long as the ingress controller's cached authorization lasts (one minute).
- **Valkey** holds refresh tokens, pending sign-ins and buffered activity timestamps, and carries notifications between replicas. Losing its data signs users out of the UI once their access token expires and may delay an idle stop; no resource is lost. Notifications are only hints: every replica also polls the database.
