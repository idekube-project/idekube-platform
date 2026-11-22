---
title: Data model
---

All persistent state is in PostgreSQL. The schema is managed with SQL migrations, applied by goose: the server's own in `backend/migrations/`, then each module's from `backend/modules/<module>/migrations/` in module order, each recorded in a version table of its own.

```mermaid
erDiagram
  users ||--o{ user_identities : "signs in as"
  users ||--o{ user_roles : holds
  roles ||--o{ user_roles : "held by"
  users ||--|| teams : "has a personal"
  users ||--o{ team_members : "belongs to"
  teams ||--o{ team_members : has
  teams ||--o{ workspaces : holds
  teams ||--o{ volumes : holds
  users ||--o{ variables : sets
  workspaces ||--o{ variables : has
  workers ||--o{ workspaces : runs
  workers ||--o{ volumes : stores
  teams ||--o{ credit_ledger : "is charged in"
  teams ||--o{ templates : writes
  templates ||--|{ template_revisions : "is revised in"
  templates |o--o{ workspaces : "created from"
  volumes ||--o{ volume_mounts : "mounted as"
  workspaces ||--o{ volume_mounts : mounts

  users {
    uuid id PK
    string username "unique, case-insensitive"
    string email
    string display_name
    string password_hash "null: identity provider only"
    string status "active, disabled, deleting"
    timestamptz last_login_at
  }
  roles {
    string name PK
    text[] permissions "custom roles only"
    boolean builtin
  }
  teams {
    uuid id PK
    string name
    uuid personal_user_id FK "null: shared team"
    jsonb quota "null: platform default"
    jsonb credit_policy "null: platform default"
    string status "active, deleting"
    timestamptz metered_at
  }
  team_members {
    uuid team_id PK
    uuid user_id PK
    string role "owner, admin, member, viewer"
  }
  credit_ledger {
    bigint id PK
    uuid team_id FK
    string kind "grant, allowance, usage"
    bigint amount "millicredits"
    string key "unique per team"
  }
  templates {
    uuid id PK
    uuid team_id FK
    string visibility "team, public"
    boolean enabled
    int published "approved revision workspaces use"
  }
  template_revisions {
    uuid template_id PK
    int number PK
    text source "as written"
    jsonb spec "parsed, unknown fields included"
    string status "draft, pending, approved, rejected, withdrawn"
  }
  workers {
    uuid id PK
    string name UK
    string state "active, cordoned, maintenance"
    int weight
    bytea token_digest UK
    jsonb overrides "of the worker settings"
    string domain UK "as its agents report"
    jsonb inventory "as its agents report"
    timestamptz seen_at
  }
  variables {
    uuid id PK
    uuid user_id FK "or workspace_id"
    string workspace_id FK
    string name
    bytea value "sealed"
  }
  workspaces {
    string id PK "also the DNS label"
    uuid worker_id FK
    bigint config_revision "of what its sidecar serves"
    uuid team_id FK
    uuid created_by FK "null once the creator is deleted"
    uuid template_id FK "null once the template is deleted"
    int template_revision "the revision copied"
    jsonb spec "copy of the template revision"
    int cpu_m
    int memory_mb
    int gpu
    string accelerator "device class; empty without devices"
    int shm_mb
    string desired "running, stopped"
  }
  volumes {
    string id PK
    uuid worker_id FK "null: unbound"
    uuid team_id FK
    uuid created_by FK
    bigint size_mb
    string class "volume class"
    boolean shared
    timestamptz last_used_at
  }
  volume_mounts {
    string volume_id PK
    string workspace_id PK
    string mount_path
    boolean read_only
  }
```

| Table | Notes |
|---|---|
| `users` | `status = deleting` marks a user whose personal team is still being torn down. |
| `roles`, `user_roles` | The built-in roles are rows so that assignments are foreign keys; their permissions come from code. |
| `teams`, `team_members` | One personal team per user (`personal_user_id` is unique). The team row is the lock for quota checks and metering. |
| `credit_ledger` | Amounts in millicredits. `key` makes entries idempotent: one usage entry per day, one allowance per period. |
| `user_identities` | Links a user to (provider, subject) pairs of identity providers. Removed with the user. |
| `templates`, `template_revisions` | A revision's source is stored as written. At most one revision per template is a draft or pending (a partial unique index); a submitted revision never changes, so an approval covers what was read. |
| `workers` | Where workspaces run; see [Workers](worker.md). The row named `local` is created by the first migration and gets its token from the deployment. A worker with workspaces or volumes cannot be deleted. |
| `variables` | Environment variables of a user or a workspace, sealed with the secret key (AES-GCM). Triggers on `variables`, `ssh_keys` and `team_members` raise `workspaces.config_revision` from the sequence `workspace_config_revisions` for the workspaces whose sidecars serve what changed, as do changes of `users.status`; a contribution raises it for what it reads (`Workspaces.Revise`, `Reconfigure`). |
| `workspaces` | Reconciled. The id is a random 10-character string of lower-case letters and digits, valid as a DNS label and as a Kubernetes name suffix. |
| `volumes`, `volume_mounts` | Reconciled. Same id format. A volume is mounted by one workspace, or by any number when it is `shared` (a partial unique index); a mount may be read-only. A volume waits `unbound`, without a worker, until its first workspace places it, and is `lost` when its worker no longer has it. The volume's `workspace_id` and `mount_path` columns are no longer used. |
| `jobs`, `job_schedules` | [Background jobs](jobs.md) and the state of their schedules. |
| `settings` | One row per settings section, holding only the fields an operator has overridden. |
| `audit_logs` | Append-only. `actor_id` is deliberately not a foreign key: a record must outlive the user. |

`workspaces` and `volumes` also carry the reconciliation columns `worker_id`, `generation`, `observed_generation`, `reconcile_at`, `lease_until`, `claims`, `failures`, `deleted_at`, `phase`, `status_code` and `status_message`, described under [Reconciliation](reconciliation.md#the-columns).

The diagram leaves out what hangs off these rows in other modules: the sign-in credentials of a user (`api_tokens`, `ssh_keys`, `avatars`, `recovery_codes`, `webauthn_credentials`), the agents of a worker and their logs (`worker_agents`, `worker_agent_logs`, `worker_state` with the epoch), the network between workspaces (`network_rules`, `network_workers`), notifications (`notification_inbox`, `notification_preferences`, `notification_announcements`), clusters (`cluster_clusters`, `cluster_members`, each node a workspace), the outbox of events (`events`), and the tables of plugins, named after them.

Not in PostgreSQL: refresh tokens, pending identity-provider sign-ins and buffered workspace activity live in Valkey under the `idekube:` key prefix and may be lost without affecting any resource.
