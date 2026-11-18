---
title: Desired state and reconciliation
sidebar_label: Reconciliation
---

Workspaces and volumes are **reconciled resources**. An API request records what should exist; the reconciler makes the cluster match and records what it saw. The reconciler is level-triggered: it acts on the current row, not on the event that changed it, so it is safe to run on every replica, to crash and to repeat.

## The columns

Every reconciled table carries the same columns (see `core/reconcile`):

| Column | Meaning |
|---|---|
| `generation` | Incremented on every change to the desired state. |
| `observed_generation` | The generation the recorded `phase` describes. |
| `reconcile_at` | When the row is next due. `NULL` parks it until its next change. |
| `deleted_at` | Set when deletion was requested. The row stays until the external resource is gone. |
| `phase`, `status_message` | What was last observed. |

A request handler changes the row and calls `reconcile.request()`, which increments `generation`, sets `reconcile_at` to now and, after the commit, publishes a wake-up on Valkey.

## Claim, act, record

```mermaid
sequenceDiagram
  participant H as API handler
  participant DB as PostgreSQL
  participant R as Reconciler (any replica)
  participant D as Driver
  H->>DB: change row, generation += 1, reconcile_at = now()
  H-->>R: wake (Valkey, best effort)
  R->>DB: claim due rows FOR UPDATE SKIP LOCKED, reconcile_at = now() + 60 s
  Note over R,DB: The claim commits. No transaction is held while acting.
  R->>D: apply or delete (idempotent)
  D-->>R: observation
  R->>DB: lock row, compare reconcile_at with the lease
  alt lease still held
    R->>DB: phase, status_message, observed_generation, next reconcile_at
  else row rescheduled meanwhile
    Note over R,DB: outcome dropped, the row is already due
  end
```

1. **Claim.** A reconciler selects up to 32 rows whose `reconcile_at` has passed, with `FOR UPDATE SKIP LOCKED`, and pushes their `reconcile_at` 60 seconds into the future. That is a lease: for its duration no other replica sees the rows as due.
2. **Act.** Outside any transaction, it calls the driver with a spec built from the row. Rows of one batch are handled concurrently.
3. **Record.** It locks the row again. If `reconcile_at` still holds the lease it set when claiming, it stores the outcome and schedules the next visit. Otherwise something rescheduled the row meanwhile, and the outcome is dropped: a change of the row, a nudge to look again, or another replica's claim after the lease ran out. Each of those has already made the row due, or is about to record a newer outcome. The lease is the fencing token.

Each replica runs one such loop per reconciled table. A loop wakes on a bus message and at least every 2 seconds.

## Why this is safe across replicas

- **No double handling.** `SKIP LOCKED` lets concurrent claims pass over each other's rows, and the lease keeps a claimed row invisible after the claiming transaction commits.
- **A crash loses nothing.** If a replica dies between claim and record, the lease expires and another replica repeats the work. Driver calls are idempotent, so repeating is harmless.
- **A change during reconciliation is not lost.** A change bumps `generation` and sets `reconcile_at` to now, which breaks the lease: the outcome is dropped and the row is reconciled again at once.
- **A late replica cannot overwrite a newer outcome.** If a replica stalls past its lease and another one claims the row, the first one finds its lease gone and records nothing.
- **A lost wake-up only costs latency.** The loop polls the database regardless.
- **Errors do not stall a row.** An exception from the driver keeps the phase, stores the error as the status message and retries after 10 seconds.

## Next visit

The handler returns an outcome that says when to look again:

| Resource | Observed | Next visit |
|---|---|---|
| Workspace | `running` | 60 s, to notice a workspace that stops being ready |
| Workspace | `starting`, `stopping`, `deleting` | 2 s |
| Workspace | `failed` | 15 s |
| Workspace | `stopped` | parked until the next change |
| Volume | `ready` | parked until the next change |
| Volume | `pending`, `failed` | 30 s |
| Volume | `deleting` | 10 s |

## Deletion

Deleting sets `deleted_at` and requests reconciliation. The handler then calls the driver's delete method until it reports that nothing is left. Only then is the row removed, in the recording transaction, together with the module's clean-up: for a workspace, its home volume is scheduled for deletion and other volumes are detached.

Deleting a user works the same way one level up: the user is marked `deleting`, every module releases what the user owns, and a scheduled [job](jobs.md) removes the row once no workspace or volume references it.
