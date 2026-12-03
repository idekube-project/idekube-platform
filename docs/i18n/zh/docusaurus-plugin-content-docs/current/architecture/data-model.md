---
title: 数据模型
---

所有持久状态都存储在 PostgreSQL 中。数据库结构由 goose 应用 SQL 迁移来管理：先是服务器自身的 `backend/migrations/`，然后按模块顺序执行各模块的 `backend/modules/<module>/migrations/`，每个模块都记录在自己的版本表中。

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

| 表 | 说明 |
|---|---|
| `users` | `status = deleting` 标记个人团队仍在清理中的用户。 |
| `roles`、`user_roles` | 内置角色也是数据行，因此角色分配可以使用外键；其权限来自代码。 |
| `teams`、`team_members` | 每个用户有一个个人团队（`personal_user_id` 唯一）。团队行是配额检查和计量的锁。 |
| `credit_ledger` | 金额以毫额度计。`key` 使条目具有幂等性：每天一条用量条目，每个周期一条发放条目。 |
| `user_identities` | 将用户关联到身份提供方的（提供方、主体）对。随用户一起删除。 |
| `templates`、`template_revisions` | 修订的源文本按原样存储。每个模板最多有一个修订处于草稿或待审核状态（由部分唯一索引保证）；已提交的修订绝不会再改变，因此批准涵盖的正是已阅读的内容。 |
| `workers` | 工作空间的运行位置；请参阅[工作节点](worker.md)。名为 `local` 的行由第一个迁移创建，其令牌来自部署。仍有工作空间或存储卷的工作节点无法删除。 |
| `variables` | 用户或工作空间的环境变量，使用密钥密封（AES-GCM）。对于 Sidecar 提供的内容发生变化的工作空间，`variables`、`ssh_keys` 和 `team_members` 上的触发器会从序列 `workspace_config_revisions` 取值，提升其 `workspaces.config_revision`；`users.status` 的变更也会如此。贡献会针对其读取的内容提升该版本号（`Workspaces.Revise`、`Reconfigure`）。 |
| `workspaces` | 需要调和。ID 是由小写字母和数字组成的 10 字符随机字符串，可作为有效的 DNS 标签和 Kubernetes 名称后缀。 |
| `volumes`、`volume_mounts` | 需要调和。ID 格式相同。一个存储卷只能由一个工作空间挂载；如果为 `shared`，则可由任意数量的工作空间挂载（由部分唯一索引保证）；挂载可以是只读的。存储卷最初处于 `unbound` 状态，没有工作节点，直至第一个工作空间为其选定位置；当其工作节点不再持有它时，状态为 `lost`。存储卷的 `workspace_id` 和 `mount_path` 列已不再使用。 |
| `jobs`、`job_schedules` | [后台任务](jobs.md)及其调度状态。 |
| `settings` | 每个设置区段一行，只保存运维人员覆盖过的字段。 |
| `audit_logs` | 仅追加。`actor_id` 特意不设为外键：记录必须比用户存续更久。 |

`workspaces` 和 `volumes` 还带有调和列 `worker_id`、`generation`、`observed_generation`、`reconcile_at`、`lease_until`、`claims`、`failures`、`deleted_at`、`phase`、`status_code` 和 `status_message`，详见[调和](reconciliation.md#the-columns)。

图中省略了其他模块中依附于这些行的内容：用户的登录凭据（`api_tokens`、`ssh_keys`、`avatars`、`recovery_codes`、`webauthn_credentials`）、工作节点的 Agent 及其日志（`worker_agents`、`worker_agent_logs`，以及带 epoch 的 `worker_state`）、工作空间之间的网络（`network_rules`、`network_workers`）、通知（`notification_inbox`、`notification_preferences`、`notification_announcements`）、集群（`cluster_clusters`、`cluster_members`，每个节点是一个工作空间）、事件发件箱（`events`），以及以各插件命名的插件表。

不在 PostgreSQL 中的内容：刷新令牌、待处理的身份提供方登录和缓冲的工作空间活动数据存储在 Valkey 的 `idekube:` 键前缀下，即使丢失也不会影响任何资源。
