---
title: Data model
---

All persistent state is in PostgreSQL. The schema is managed with SQL migrations in `backend/migrations/`, applied by goose.

```mermaid
erDiagram
  users ||--o{ user_identities : "signs in as"
  users ||--o{ workspaces : owns
  users ||--o{ volumes : owns
  templates |o--o{ workspaces : "created from"
  workspaces |o--o{ volumes : mounts

  users {
    uuid id PK
    string username "unique, case-insensitive"
    string email
    string display_name
    string password_hash "null: identity provider only"
    string role
    string status "active, disabled, deleting"
    jsonb quota "null: platform default"
    timestamptz last_login_at
  }
  user_identities {
    string provider PK
    string subject PK
    uuid user_id FK
  }
  templates {
    uuid id PK
    string name "unique"
    text description
    jsonb spec "stored as written"
    boolean enabled
    uuid created_by FK
  }
  workspaces {
    string id PK "also the DNS label"
    uuid owner_id FK
    string name
    uuid template_id FK "null once the template is deleted"
    jsonb spec "copy of the template spec"
    int cpu_m
    int memory_mb
    int gpu
    string desired "running, stopped"
    string cluster
    int idle_timeout_s
    timestamptz last_active_at
    timestamptz started_at
  }
  volumes {
    string id PK
    uuid owner_id FK
    string name
    bigint size_mb
    string storage_class
    string cluster
    string workspace_id FK "null: detached"
    string mount_path
    boolean auto_delete "deleted with its workspace"
  }
```

| Table | Notes |
|---|---|
| `users` | One role per user. `status = deleting` marks a user whose resources are still being torn down. |
| `user_identities` | Links a user to (provider, subject) pairs of identity providers. Removed with the user. |
| `templates` | The spec is stored exactly as written, unknown fields included. |
| `workspaces` | Reconciled. The id is a random 10-character string of lower-case letters and digits, valid as a DNS label and as a Kubernetes name suffix. |
| `volumes` | Reconciled. Same id format. A volume is mounted by at most one workspace. |
| `settings` | One row per settings section, holding only the fields an operator has overridden. |
| `audit_logs` | Append-only. `actor_id` is deliberately not a foreign key: a record must outlive the user. |

`workspaces` and `volumes` also carry the reconciliation columns `generation`, `observed_generation`, `reconcile_at`, `deleted_at`, `phase` and `status_message`, described under [Reconciliation](reconciliation.md#the-columns). `users`, `templates`, `workspaces` and `volumes` have `created_at` and `updated_at`.

Not in PostgreSQL: refresh tokens, pending identity-provider sign-ins and buffered workspace activity live in Valkey under the `idekube:` key prefix and may be lost without affecting any resource.
