# 领域模型

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 领域模型 |
| 状态 | Draft |
| 版本 | 0.3.8 |
| 最后更新 | 2026-10-17 |
| 上游依赖 | [../01-requirements/functional-requirements.md](../01-requirements/functional-requirements.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md), [../00-vision/constraints.md](../00-vision/constraints.md)（C-004：模型不出现 K8s 概念） |

> 0.3.8 变更：TeamSettings 删除 `isolationLevel`，Cluster 的 `boundTeamIds` 与 Team 的 `boundClusterIds` 只是调度范围（用户裁决删除 `dedicated-cluster`，REL-043/ARCH-055/PR-040）；Workspace 增加 `archiveTimerResetAt`、`archiveAttempts`，命令增加 `restore`，`stop` 可取消待定归档（PR-039、REL-053、ARCH-060）；Shard 增加排空通知期与 Agent 凭据代（ARCH-053、ARCH-054），入口字段不得与控制台主机重叠（REL-049）；RuntimeProvider 能力增加 `volumeAttachmentObservable`（REL-057）；condition 增加 `VolumeDetaching`、`ArchivePending`、`ArchiveUnavailable`（REL-050、PR-039、REL-053）；领域事件增加 `workspace.drain.notified`（ARCH-053）；Identity 的停用在授予平台角色的同一事务内（ARCH-057）；§7 新增矛盾条目。
> 0.3.7 变更：Identity 增加 `linkMethod`（REL-048）；Workspace 的 `desiredState` 增加 `ARCHIVED`（归档也只经命令入口写期望状态，用户裁决"管理操作只写期望状态"，ARCH-045）；Quota 删除 `allowedWorkspaceClassIds`、TeamSettings 删除 `dedicated-nodes`、WorkspaceClass 删除 `dedicatedTeamIds`（用户裁决，PR-032/REL-043）；Cluster 的 `boundTeamIds` 在被 `dedicated-cluster` Team 依赖时修改受校验；Shard 增加 `forcedDecommissionReason`，入口字段有绑定工作空间时不可修改（REL-038）；ServiceIdentity 删除 `SUPERVISOR` 种类（ARCH-047）；§7 新增矛盾条目。
> 0.3.6 变更：User 增加 `suspensionSource`（OQ-029）；IdentityProvider 增加 `emailAuthoritative` 与映射移除阈值（REL-018/021/034）；WorkspaceInstance 增加不可变的 `shardId`、删除 `supervisorEndpoint.token`（ARCH-019/027）；WorkspaceClass 的 Provider 特定字段改名 `providerExtensions` 并增加 `dedicatedTeamIds`（PR-024、PR-026）；Workspace 增加 `deadlineExtendedTotal`；Shard 增加 `unreachableSince`、`appliedProviderConfigVersion` 与 condition `ScopeNotClean`；Cluster 的 `providerConfig` 带 `version`；UsageRecord 增加 `shardId`；AuditEvent 的 actor 类型增加 `OPERATOR`（PR-022）；condition 表与领域事件补充；§7 新增矛盾条目。

## 1. 限界上下文（Bounded Contexts）

领域按子系统划分为以下上下文，上下文之间只通过 ID 引用、领域事件与具名接口（含发起方定义的回调接口，ADR-0020）交互，不共享表。

```mermaid
flowchart TB
  subgraph IdentityCtx[身份上下文 IAM]
    User; Identity; IdentityProvider; Session; PersonalAccessToken; SSHPublicKey; ServiceIdentity
  end
  subgraph TenancyCtx[租户上下文 TEN]
    Team; Membership; Role; RoleBinding; Quota; TeamSettings
  end
  subgraph WorkspaceCtx[工作空间上下文 WS]
    Workspace; WorkspaceInstance; WorkspaceClass; WorkspaceConfig; EnvVar; PortExposure; IDE
  end
  subgraph RuntimeCtx[运行时上下文 RT]
    RuntimeProvider; Cluster; Shard; ShardCapacity
  end
  subgraph StorageCtx[存储上下文 STO]
    Volume; Snapshot; SnapshotStore; OrphanVolume
  end
  subgraph ScmCtx[SCM 上下文]
    Project; SCMConnection; SCMAuthorization
  end
  subgraph ObsCtx[可观测上下文 OBS]
    AuditEvent; UsageRecord
  end
  subgraph PluginCtx[插件上下文 PLG]
    PluginRegistration; ExtensionPoint
  end
  IdentityCtx -->|userId| TenancyCtx
  TenancyCtx -->|teamId| WorkspaceCtx
  TenancyCtx -->|teamId| ScmCtx
  WorkspaceCtx -->|clusterId · shardId| RuntimeCtx
  WorkspaceCtx -->|volumeId · snapshotId| StorageCtx
  WorkspaceCtx -->|projectId| ScmCtx
  RuntimeCtx -->|providerRef| PluginCtx
  IdentityCtx -->|providerRef| PluginCtx
  StorageCtx -->|storeRef| PluginCtx
```

## 2. 核心实体与关系

### 2.1 ER 图（核心）

```mermaid
erDiagram
  USER ||--o{ IDENTITY : has
  IDENTITY_PROVIDER ||--o{ IDENTITY : issues
  USER ||--o{ SESSION : owns
  USER ||--o{ PERSONAL_ACCESS_TOKEN : owns
  USER ||--o{ SSH_PUBLIC_KEY : owns
  USER ||--o{ MEMBERSHIP : has
  TEAM |o--o{ TEAM : parent_of
  TEAM ||--o{ MEMBERSHIP : contains
  MEMBERSHIP }o--|| ROLE : base_role
  MEMBERSHIP ||--o{ ROLE_BINDING : additional_roles
  ROLE ||--o{ ROLE_BINDING : bound_by
  TEAM ||--|| QUOTA : constrained_by
  TEAM ||--|| TEAM_SETTINGS : configured_by
  USER ||--o{ ROLE_BINDING : granted
  TEAM ||--o{ PROJECT : owns
  PROJECT }o--o| SCM_CONNECTION : uses
  USER ||--o{ SCM_AUTHORIZATION : grants
  SCM_CONNECTION ||--o{ SCM_AUTHORIZATION : scoped_to
  TEAM ||--o{ WORKSPACE : owns
  USER ||--o{ WORKSPACE : owner_of
  PROJECT |o--o{ WORKSPACE : template_for
  WORKSPACE_CLASS ||--o{ WORKSPACE : sizes
  IDE ||--o{ WORKSPACE : selected_for
  WORKSPACE ||--o{ WORKSPACE_INSTANCE : runs_as
  WORKSPACE ||--o| VOLUME : persists_in
  WORKSPACE ||--o{ SNAPSHOT : captured_as
  SNAPSHOT }o--|| SNAPSHOT_STORE : stored_in
  WORKSPACE ||--o{ PORT_EXPOSURE : exposes
  SHARD ||--o{ WORKSPACE_INSTANCE : hosts
  CLUSTER ||--|{ SHARD : partitioned_into
  SHARD ||--o{ WORKSPACE : serves
  CLUSTER ||--o{ ORPHAN_VOLUME : reports
  CLUSTER ||--o{ VOLUME : hosts
  CLUSTER }o--|| RUNTIME_PROVIDER : implemented_by
  CLUSTER }o--o| SNAPSHOT_STORE : default_store
  TEAM ||--o{ ENV_VAR : team_scope
  USER ||--o{ ENV_VAR : user_scope
  PROJECT ||--o{ ENV_VAR : project_scope
  TEAM ||--o{ AUDIT_EVENT : scoped
  TEAM ||--o{ USAGE_RECORD : metered
```

### 2.2 实体定义

字段类型使用语言无关记法。`id` 一律为 ULID 字符串（时间有序，便于索引）。所有实体含 `createdAt`、`updatedAt`；带 `teamId` 的实体为**租户资源**（NFR-ISO-001）。

#### 身份上下文

| 实体 | 关键字段 | 说明 / 关联 FR |
|---|---|---|
| **User** | `id`, `username`（全局唯一，DNS-safe）, `primaryEmail`, `displayName`, `avatarUrl`, `status: ACTIVE\|SUSPENDED\|DEACTIVATED`, `suspensionSource?: MANUAL\|IDP_DEPROVISIONED`（0.3.6：只有 `IDP_DEPROVISIONED` 的挂起会在 IdP 重新启用后自动解除，OQ-029）, `suspendReason?`, `personalTeamId`, `lastLoginAt` | 平台内的人。`displayName`、`avatarUrl` 可由持有 `user.update` 者修改，`primaryEmail` 只能由 `platform-admin` 修改且须为该用户某个 `ACTIVE`、已验证 Identity 的邮箱（`user.email.update`，OQ-040）。FR-IAM-003/008, FR-TEN-007, FR-ADM-006 |
| **Identity** | `id`, `userId`, `providerId`, `subject`（IdP 侧唯一标识）, `email`, `emailVerified`, `rawClaims`（加密）, `status: ACTIVE\|DISABLED`（0.3.0：IdP 停用时由目录同步置 `DISABLED`；0.3.7：经邮箱自动关联的 Identity 在其用户被授予平台角色时置 `DISABLED`，reason `RelinkRequired`，REL-048；0.3.8：在授予绑定的同一事务内，经 iam 的 `IdentityLinkGuard`，ARCH-057）, `linkMethod: JIT\|MANUAL\|AUTO_EMAIL`（0.3.7）, `groups[]`（最近一次同步的组快照）, `lastSyncedAt`, `lastUsedAt` | `(providerId, subject)` 唯一。`DISABLED` 的 Identity 不能用于登录，也不计为"可用 Identity"。FR-IAM-003/014 |
| **IdentityProvider** | `id`（slug）, `type`, `displayName`, `enabled`, `order`, `config`（类型特定，机密字段加密）, `linkByEmail`, `emailAuthoritative`（0.3.6：`linkByEmail=true` 要求为 true，ADR-0017 补充 §A.7）, `allowSignup`, `allowedEmailDomains[]`, `groupMappings[]{group, teamSlug, role, additionalRoles[]}`, `platformRoleMappings[]{group, role}`（仅当静态配置 `identity.groupMapping.allowPlatformRoles = true`，ADR-0017；角色不得含不可委派权限或角色管理权）, `directorySync{enabled, interval, maxDeprovisionRatio, maxMappingRemovalRatio}`（仅当插件声明该能力；`maxMappingRemovalRatio` 0.3.6，REL-021）, `sessionMaxAge?`, `health: HEALTHY\|UNHEALTHY\|UNKNOWN` | 配置实体，存库可运行时改。FR-IAM-001/007/009/014 |
| **Session** | `id`, `userId`, `identityId`, `refreshTokenHash`, `createdAt`, `lastSeenAt`, `expiresAt`, `ip`, `userAgent`, `revokedAt` | FR-IAM-004 |
| **PersonalAccessToken** | `id`, `userId`, `name`, `tokenHash`, `prefix`（展示用前 8 位）, `scopes[]`, `expiresAt`, `lastUsedAt`, `revokedAt` | FR-IAM-005 |
| **SSHPublicKey** | `id`, `userId`, `name`, `publicKey`, `fingerprint`（唯一） | FR-IAM-011 |
| **ServiceIdentity** | `id`, `kind: AGENT\|GATEWAY`, `subjectRef`（AGENT → shardId（0.3.4，ADR-0018：同一 Shard 的活跃与备用 Agent 共享）；GATEWAY → shardId）, `credentialHash`, `scopes[]`, `expiresAt` | 与控制面通信的系统组件身份。0.3.7 删除 `SUPERVISOR` 种类（ARCH-047）：Supervisor 不直接与控制面通信，以实例身份证明向 Agent 注册（ADR-0016）；Gateway → Supervisor 的实例 token 不是 ServiceIdentity，其机制待 OQ-054 第 2 项，在此之前不得实现 Supervisor 的控制面身份。FR-IAM-012, FR-NET-011 |

#### 租户上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Team** | `id`, `slug`（全局唯一，用户确认 OQ-027）, `displayName`, `kind: ORGANIZATIONAL\|PERSONAL`, `status: ACTIVE\|ARCHIVED\|DELETING\|DELETED`, `ownerUserId`（PERSONAL 时的主人）, **`parentTeamId?`**（自引用；null = 根 Team）, **`path`**（物化路径，祖先 ID 以 `/` 连接，如 `/01A/01B/01C`）, **`depth`**（根 = 0，≤ `maxTeamDepth`）, `archivedAt`, `archivedReason: USER\|PARENT_ARCHIVED\|USER_DEACTIVATED` | 租户单元；可嵌套成树（ADR-0010）。根 Team 与子 Team 语义相同，仅继承来源不同。FR-TEN-001/007/011/013 |
| **Membership** | `id`, `teamId`, `userId`, `role`（**基础角色**：`owner\|admin\|member\|auditor`）, `source: MANUAL\|IDP_MAPPING`, `sourceProviderId?`（`IDP_MAPPING` 时为产生该行的 IdP）, `invitedBy`, `joinedAt` | `(teamId, userId)` 唯一。`IDP_MAPPING` 行只由组映射同步维护，平台内只读（INV-TEN-014）。附加角色不记录在此，见 RoleBinding。FR-TEN-002/005, FR-IAM-009 |
| **Role** | `id`, `slug`（全局唯一）, `scope: TEAM\|PLATFORM`, `permissions[]`（权限项 = 权限字符串 + 可选 `own` 限定）, `builtin: bool`, `rank?`（仅基础角色：owner 4 / admin 3 / member 2 / auditor 1）, `description` | 角色只在平台目录中定义（OQ-036）。TEAM 作用域只含 TEAM 类权限；PLATFORM 作用域可含两类，其中 TEAM 类对所有 Team 生效。内置：基础角色 4 个、`workspace-operator`、`platform-admin`、`platform-auditor`、`platform-user-admin`、`platform-workspace-operator`。FR-TEN-003/004/009/020/022, ADR-0017 |
| **RoleBinding** | `id`, `userId`, `roleId`, `teamId?`（非空 = 附加角色绑定；空 = 平台角色绑定）, `source: MANUAL\|IDP_MAPPING`, `sourceProviderId?`, `grantedBy`, `grantedAt` | 附加角色绑定要求角色 `scope = TEAM` 且非基础角色、用户在该 Team 有直接 Membership（INV-TEN-015）；平台角色绑定要求 `scope = PLATFORM`。同一 (user, role, team) 允许 `MANUAL` 与 `IDP_MAPPING` 并存。`IDP_MAPPING` 行只由组映射同步维护、平台内只读。FR-TEN-004/021, FR-IAM-009, ADR-0017 |
| ~~PlatformRoleBinding~~ | — | **deprecated（0.3.3）**：由 `RoleBinding`（`teamId` 为空）取代，不再建表（ADR-0017） |
| **Quota** | `teamId`（1:1）, `maxWorkspaces`, `maxRunningWorkspaces`, `maxWorkspacesPerUser`, `maxRunningPerUser`, `maxCpuCores`, `maxMemoryGiB`, `maxStorageGiB`, `maxSnapshotStorageGiB`, `maxPinnedWorkspaces` | 空值 = 继承平台默认。允许使用的 class 不属于配额，由 TeamSettings 的 `allowedWorkspaceClassIds` 定义（0.3.7 删除重复字段，PR-032）。FR-TEN-006 |
| **TeamSettings** | `teamId`（1:1）, 字段的唯一定义见 FR-TEN-008（含 `defaultWorkspaceClassId`、`allowedWorkspaceClassIds[]`、`clusterSelector{matchLabels}`、`boundClusterIds[]`；0.3.8 删除 `isolationLevel`，用户裁决删除 `dedicated-cluster`） | Team 侧的调度约束；与 Cluster 侧 `boundTeamIds` 同时生效（INV-RT-004）；只是调度范围，不构成隔离承诺（NFR-ISO-003）。FR-TEN-008 |
| **Invitation** | `id`, `teamId`, `email`, `role`, `token`, `expiresAt`, `acceptedByUserId` | FR-TEN-002（P1） |

#### 工作空间上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Workspace** | `id`（ULID，唯一标识与寻址键）, `teamId`, `ownerUserId`, `name`（展示名，可任意编辑、**不要求唯一**，可由系统生成；0.3.0 依 OQ-013 裁决）, `description`, `projectId?`, `source{type: PROJECT\|REPOSITORY\|EMPTY\|SNAPSHOT, repositoryUrl?, ref?, refType?, snapshotId?}`, `workspaceClassId`, `ideId`, `phase`（见 state-machines.md）, `conditions[]{type, status, reason, message, lastTransitionTime}`, `desiredState: RUNNING\|STOPPED\|ARCHIVED\|DELETED`（`ARCHIVED` 0.3.7：由自动归档与 Shard 排空经命令入口写入；0.3.8：只在所绑定 Cluster 具备快照能力与 SnapshotStore 时写入）, `archiveTimerResetAt?`（0.3.8：用户取消待定归档的时刻，自动归档计时从它与 `stoppedAt` 中较晚者起算，PR-039）, `archiveAttempts`（0.3.8：本轮归档意图下已失败的次数，达到上限即放弃并清回 `STOPPED`，REL-053）, `currentInstanceId?`, `volumeId?`, `lastClusterId?`, `shardId?`（持有卷期间绑定的 Shard，与 `volumeId` 同时写入与清空，INV-WS-014）, `pinned`, `lastActivityAt`, `stoppedAt`, `archivedAt`, `deletedAt`, `phaseDeadline`, `deadlineExtendedTotal`（0.3.6：累计失联顺延量，持久化，REL-031）, `generation`（期望状态版本号，每次期望状态写操作 +1，含系统发起的写入；`name`/`description` 更新不改变它）, `observedGeneration` | 聚合根。**期望状态 vs 观察状态**分离：`desiredState` 只经 `WorkspaceCommands` 写入（用户与系统同一入口，ARCH-023），Controller 推进 `phase`。API、URL、SSH、CLI、审计一律以 `id` 寻址（FR-WS-022）。FR-WS-* |
| **WorkspaceInstance** | `id`, `workspaceId`, `clusterId`, `shardId`（0.3.6：创建时写入、不可变，用于用量、审计与迟到事件的归属校验，ARCH-027）, `providerInstanceRef`（Provider 侧句柄，不透明字符串）, `phase`（实例级：`PENDING\|CREATING\|RUNNING\|STOPPING\|STOPPED\|FAILED`）, `supervisorEndpoint{host, port}`（0.3.6 删除 0.3.1 前残留的 `token`：实例 token 不入库，机制待 OQ-054）, `supervisorVersion`, `ideUrl`, `startedAt`, `stoppedAt`, `stopReason`, `exitCode?`, `resourceSpecSnapshot`（启动时 class 的快照） | 一次运行。一个 Workspace 同时最多一个非终态实例（INV-WS-002） |
| **WorkspaceClass** | `id`, `name`, `description`, `cpu{request, limit}`, `memory{request, limit}`, `storageGiB`, `ephemeralStorageGiB`, `extendedResources{}`, `providerExtensions{}`（Provider 特定扩展字段，如 `kubernetes.nodeSelector`，键只能取 Provider 声明的白名单；只表达放置与资源偏好，不构成隔离承诺；0.3.6 由 `providerHints` 改名，以免与 Shard 的放置提示同名，PR-026）, `status: ACTIVE\|DEPRECATED`, `priceHint`（0.3.7 删除 `dedicatedTeamIds`，用户裁决，PR-032） | FR-WS-007, FR-ADM-002 |
| **WorkspaceConfig** | 值对象，来自 `.idekube.yaml` 解析：`image`, `tasks[]{name, init, command, openMode}`, `ports[]{port, visibility, onOpen, name}`, `ide`, `workspaceClass`, `env{}`, `vscode{extensions[]}` | FR-WS-011。存于 WorkspaceInstance 的 `resolvedConfig` |
| **EnvVar** | `id`, `scope: USER\|TEAM\|PROJECT`, `ownerRef`（userId/teamId/projectId）, `name`, `valueEncrypted`, `secret`, `repoPattern?` | FR-WS-008 |
| **PortExposure** | `id`, `workspaceId`, `port`, `visibility: private\|team`（0.3.0 删除 `public`，C-016）, `name`, `protocol: http\|tcp`, `discovered: bool` | FR-WS-009 |
| **IDE** | `id`（如 `vscode-web`）, `displayName`, `kind: WEB\|DESKTOP_GATEWAY\|NONE`, `image`, `launchCommand`, `readinessProbe`, `defaultPort`, `enabled` | 插件注册的 IDE。FR-WS-015 |

#### 运行时上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **RuntimeProvider** | `type`（如 `kubernetes`、`docker`）, `pluginRef`, `interfaceVersion`, `capabilities{snapshot, volumeResize, gpu, exec, tunnel, scopedManagement, localLeaderElection, capacitySource, providerExtensionKeys[], volumeAttachmentObservable}`（0.3.7：删除 `isolationLevels`——Shard 与 Provider 都不声明隔离级别；`providerExtensionKeys` 为 WorkspaceClass `providerExtensions` 与 Shard `providerHints` 的键白名单；0.3.8：`volumeAttachmentObservable` 表示 Provider 能否观察卷的挂载状态，REL-057） | 来自插件注册。FR-RT-001 |
| **Cluster** | `id`, `name`（唯一）, `providerType`, `region`, `labels{}`, `status`（**管理生命周期**，见 SM-Cluster）, `snapshotStoreId`, `providerConfig`（必须跨 Shard 一致的 Provider 配置，带单调递增 `version`，经 ShardConfig/UpdateConfig 按 Shard 下发；其中 `supervisorImage` 只作可选覆盖，默认跟随 Agent 发布版本，ADR-0018 补充 0.3.6 §3）, `boundTeamIds[]`（Cluster 侧调度范围：空 = 不限；非空时只为这些 Team 及其后代调度新的工作空间；用户确认 OQ-008；0.3.8：只是调度范围，不构成隔离承诺，修改只影响此后的调度，不做承诺校验，NFR-ISO-003）, `drainStartedAt`；派生：`health: READY\|DEGRADED\|UNREACHABLE`（由各 Shard 计算，不存储）、`capabilities`（各 Shard 交集） | 0.3.0：`gatewayMode` 移至 Shard。0.3.4（ADR-0018）：`agentVersion`、`lastHeartbeatAt`、`capabilities` 移至 Shard，Cluster 健康改为派生视图。每个 Cluster 有 ≥ 1 个 Shard。FR-RT-003/004/009 |
| **Shard** | `id`, `clusterId`, `name`（Cluster 内唯一，首个为 `default`）, `status`（见 SM-Shard）, `providerScope`（Provider 作用域：不透明非空字符串，Cluster 内唯一，有绑定工作空间时不可改；K8s 为 namespace）, `gatewayMode: direct\|tunnel`, `routingMode: subdomain\|path`, `workspaceDomain?`（subdomain 模式，全局唯一）, `pathHost?`（path 模式）, `sshHost`, `sshPort`（`routingMode`、`workspaceDomain`、`pathHost`、`sshHost`、`sshPort` 与 `gatewayMode` 合称入口字段：只能由持有 `cluster.trust.manage` 者修改，有绑定工作空间时不可修改，0.3.7，REL-038；`pathHost` 不得等于控制台主机，控制台主机不得等于 `workspaceDomain` 或位于其下，0.3.8，REL-049、ADR-0021）, `providerHints{}`（可选放置提示，OQ-028；键限于 Provider 声明的 `providerExtensionKeys`，与 class 的 `providerExtensions` 按键合并、冲突时以 Shard 为准，0.3.8，REL-055）, `forcedDecommissionReason?: ShardLost\|ClusterLost`（0.3.7：强制退役时写入，协调器据此推进 T24）, `drainStartedAt?`、`drainNoticePeriod?`、`drainPinnedNoticePeriod?`（0.3.8：排空 RPC 只写这些字段，通知、停止与排空归档由该 Shard 租约持有者的计时器据此推进，ARCH-053）, `agentCredentialGeneration`、`pendingAgentCredentialGeneration?`（0.3.8 由 `shard_leases` 移来，ARCH-054）, `gatewayLastSeenAt`, `unreachableSince?`（0.3.6：持久化的失联起点，计时会计与强制退役守卫用，REL-031）；Agent 上报：`agentVersion`, `protocolVersion`, `capabilities`, `agentLastSeenAt`, `standbyPresent`, `appliedProviderConfigVersion`（0.3.6）, `conditions[]`（`ConfigDrift`（只比较 Agent 本地持有的作用域与 Provider 类型）、`IncompatibleAgent`、`ProviderUnavailable`、`ScopeConflict`、`ScopeNotClean`（0.3.6））；派生：`agentConnectivity: PENDING\|CONNECTED\|UNREACHABLE`（由 Shard 租约与 `agentLastSeenAt` 计算，不存储） | **Cluster 的统一分区单元**（0.3.4，ADR-0018）：调度绑定、Agent 连接、协调租约、网络接入与故障域都以 Shard 为单元；恰有 1 个 Provider 作用域、1 组 Agent（1 活跃 + 可关闭的备用）与 1 个逻辑 Gateway；工作空间持有卷期间绑定一个 Shard。FR-RT-013/014, FR-NET-011, ADR-0011, ADR-0018 |
| **ShardCapacity** | `shardId`, `source: NODE_ALLOCATABLE\|SCOPE_QUOTA\|INSTANCE_COUNT_ONLY\|UNKNOWN`, `allocatableCpu?`, `allocatableMemory?`, `allocatedCpu`, `allocatedMemory`, `runningInstances`, `maxInstances?`, `observedAt` | 该 Shard 的活跃 Agent 周期上报，调度打分输入；共享节点池的 Shard 容量可能重叠，Cluster 级不求和（0.3.4，原 ClusterCapacity，ADR-0018 §9） |
| **RegistryCredential** | `id`, `scope: PLATFORM\|TEAM\|USER`, `ownerRef`, `registry`, `usernameEncrypted`, `passwordEncrypted` | FR-RT-007 |

#### 存储上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Volume** | `id`（ULID，亦作 Provider 侧卷命名与幂等键）, `workspaceId`（1:1）, `clusterId`, `providerVolumeRef`, `sizeGiB`, `status: CREATING\|READY\|DELETING\|DELETED\|FAILED`, `statusReason?`（如 `ShardLost`）, `lastAttachedInstanceId` | 卷固定于 Cluster 内一个 Shard 的作用域（NG-010；不跨 Shard 迁移）；卷所在 Shard 以 `Workspace.shardId` 为唯一权威，Volume 不复制该字段（INV-WS-014）；Volume 记录与 `Workspace.volumeId` 在绑定 Shard 的同一事务中写入（ARCH-028）。FR-STO-001 |
| **Snapshot** | `id`, `teamId`, `workspaceId`, `createdByUserId?`, `kind: USER\|ARCHIVE`, `name`, `status: CREATING\|READY\|FAILED\|DELETING\|DELETED`, `storeId`, `objectKey`, `sizeBytes`, `checksum`, `sourceInstanceId?`, `metadata{image, workspaceClassId, ideId}`, `retain: bool`, `expiresAt` | FR-WS-005/006, FR-STO-002/003/005 |
| **SnapshotStore** | `id`, `type: s3\|...`, `config`（加密）, `region`, `health` | FR-STO-004 |
| **OrphanVolume** | `id`, `clusterId`, `shardId?`（来自 Provider 标签，0.3.4）, `providerVolumeRef`, `labels{volumeId?, workspaceId?, teamId?}`（来自 Provider 管理标记，未经校验）, `classification: KNOWN_DELETED\|UNKNOWN_OLD\|UNKNOWN_NEW\|CONFLICT`, `status`（见 SM-OrphanVolume）, `firstSeenAt`, `lastSeenAt`, `eligibleAt?`, `preservedObjectKey?`, `retainedBy?` | 平台级运维记录（非租户资源，不受 INV-TEN-003 约束）：Provider 中存在、控制面无对应非 `DELETED` Volume 的卷。FR-STO-008, INV-STO-005 |

#### SCM 上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **SCMConnection** | `id`, `type: github\|gitlab\|generic-git\|bitbucket`, `host`（如 `github.com`、`gitlab.corp`）, `displayName`, `oauth{clientId, clientSecretEncrypted}`, `enabled` | 平台级配置。FR-SCM-001 |
| **SCMAuthorization** | `id`, `userId`, `connectionId`, `scmUserId`, `scmUsername`, `accessTokenEncrypted`, `refreshTokenEncrypted`, `expiresAt`, `scopes[]` | FR-SCM-002 |
| **Project** | `id`, `teamId`, `name`（Team 内唯一）, `repositoryUrl`, `defaultBranch`, `connectionId`, `overrides{workspaceClassId, ideId}`, `webhookId?` | FR-SCM-003 |
| **DeployKey** | `id`, `teamId`, `name`, `privateKeyEncrypted`, `publicKey`, `hostPattern` | FR-SCM-006 |
| **StartContext** | 值对象：`repositoryUrl`, `ref`, `refType: branch\|tag\|commit\|pull-request\|merge-request`, `prNumber?`, `checkoutStrategy` | FR-SCM-004 |

#### 可观测上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **AuditEvent** | `id`, `time`, `actor{type: USER\|SERVICE\|SYSTEM\|OPERATOR, id, ip, userAgent}`（`OPERATOR` 0.3.6：平台侧运维子命令的执行者，`id = <OS 用户>@<主机名>`，FR-ADM-008）, `action`（点分字符串，如 `workspace.start`）, `resource{type, id, teamId, name}`, `outcome: SUCCESS\|DENIED\|FAILURE`, `details{}`（脱敏）, `requestId`, `traceId` | 追加写。FR-OBS-001 |
| **UsageRecord** | `id`, `teamId`, `userId`, `workspaceId`, `workspaceClassId`, `clusterId`, `shardId`（0.3.6）, `kind: WORKSPACE_RUNNING\|VOLUME\|SNAPSHOT`, `periodStart`, `periodEnd`, `quantity`（秒 / GiB-秒） | FR-OBS-005 |

#### 插件上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **ExtensionPoint** | `name`（如 `runtime.provider.v1`）, `interfaceVersion`, `cardinality: ONE\|MANY` | FR-PLG-001 |
| **PluginRegistration** | `name`, `extensionPoint`, `mode: builtin\|external`, `endpoint?`, `version`, `supportedInterfaceVersions[]`, `health`, `configSchema` | FR-PLG-002~005 |

## 3. 所有权与生命周期规则

| 规则 | 内容 | 关联 |
|---|---|---|
| OWN-01 | 每个 Workspace / Project / Snapshot / Volume / Team-scope EnvVar 恰好属于一个 Team；`teamId` 创建后不可变。 | FR-TEN-010, INV-TEN-003 |
| OWN-02 | Workspace 有一个 `ownerUserId`，必须是该 Team 的成员（或 platform-admin）；成员被移除时按 `memberRemovalPolicy` 处理。 | FR-TEN-002 |
| OWN-03 | Volume 的生命周期从属于 Workspace：Workspace 硬删除 → Volume 删除；Workspace 归档 → Volume 删除（先快照）。 | FR-STO-001/003 |
| OWN-04 | Snapshot 生命周期独立于 Workspace：Workspace 删除后 `retain: true` 的快照保留。 | FR-WS-004 |
| OWN-05 | WorkspaceInstance 从属于 Workspace，但历史实例作为审计/用量记录保留（终态实例不删除，仅归档到冷表，P2）。 | FR-OBS-005 |
| OWN-06 | Identity 从属于 User；User 至少保留一个 Identity（除 `DEACTIVATED`）。 | FR-IAM-003 |
| OWN-07 | Cluster 为平台资源，不属于 Team；可通过 `boundTeamIds` 限定可调度到它的 Team（用户确认 OQ-008；0.3.8 写明：只是调度范围，不构成独占或隔离承诺）。 | FR-RT-004, OQ-008 |
| OWN-08 | WorkspaceClass / IDE / IdentityProvider / SCMConnection / SnapshotStore 为平台级配置资源，由 platform-admin 管理。 | FR-ADM-002 |
| OWN-09 | 个人 Team（`kind: PERSONAL`）与其 User 同生命周期：User `DEACTIVATED` → 个人 Team `ARCHIVED`。 | FR-TEN-007 |
| OWN-10 | Team 树：每个 Team 最多一个父 Team；子 Team 从属于父 Team 的生命周期（父归档 → 子级联归档；父删除前子必须已删除）。Workspace/Project/Snapshot 归属于树中**任意层级**的 Team（不限叶子）[Assumption]，且仍只属于一个 Team（INV-TEN-003 不变）。 | FR-TEN-013/018, ADR-0010 |
| OWN-11 | Membership 只记录**直接**成员身份；继承成员身份是从祖先 Membership 推导的视图，不落表。 | FR-TEN-014/017 |
| OWN-12 | Quota/TeamSettings 按 Team 存储覆盖值；有效值沿树向上解析（child ?? parent ?? … ?? platform）。 | FR-TEN-015/019 |
| OWN-13 | Shard 从属于恰好一个 Cluster（平台资源，由 platform-admin 管理）；Cluster `DECOMMISSIONED` ⇒ 其全部 Shard `DECOMMISSIONED`；Workspace 在持有卷期间绑定其卷所在 Cluster 的一个 Shard，卷释放（归档/清除）或卷创建失败时解除绑定。Provider 在 Shard 作用域内创建的全部对象归该 Shard 所有，只能由该 Shard 的活跃 Agent 变更（INV-RT-010）；无主对象（`UNLABELED`/`UNOWNED`）不属于任何 Shard，只登记不自动删除。 | FR-NET-011, FR-RT-014, INV-WS-014, INV-RT-010 |
| OWN-14 | OrphanVolume 是平台级运维记录，由 storage 子系统拥有；其 `labels` 中的 Team/Workspace 引用仅作线索，不建立所有权。 | FR-STO-008 |
| OWN-15 | Role 与 RoleBinding 由 tenancy 拥有；附加角色绑定从属于 (Team, User) 的直接 Membership——Membership 删除时其附加角色绑定一并删除；平台角色绑定从属于 User，用户 `DEACTIVATED` 时保留记录但不参与授权（User 非 `ACTIVE` 已使其所有凭据失效）。 | FR-TEN-021, INV-TEN-015 |

## 4. 期望状态 / 观察状态模型（Workspace 聚合）

```mermaid
classDiagram
  class Workspace {
    +id
    +teamId
    +ownerUserId
    +desiredState: RUNNING|STOPPED|ARCHIVED|DELETED
    +generation: int
    +phase: WorkspacePhase
    +observedGeneration: int
    +conditions: Condition[]
    +currentInstanceId
    +volumeId
    +lastClusterId
    +shardId
    +start()
    +stop()
    +delete()
    +snapshot()
  }
  class WorkspaceInstance {
    +id
    +workspaceId
    +clusterId
    +shardId
    +providerInstanceRef
    +phase: InstancePhase
    +supervisorEndpoint
  }
  class Volume {
    +id
    +clusterId
    +status
  }
  class Condition {
    +type
    +status: True|False|Unknown
    +reason
    +message
    +lastTransitionTime
  }
  Workspace "1" --> "0..*" WorkspaceInstance
  Workspace "1" --> "0..1" Volume
  Workspace "1" --> "*" Condition
```

- 用户 API 与系统动作（不活动、最长运行时长、drain、用户挂起、Team 归档、自动归档、强制退役）都只经 `WorkspaceCommands` 修改 `desiredState` 与 `generation`（命令：`start` → `RUNNING`，`stop` → `STOPPED`（对待定的自动归档即取消归档，0.3.8），`archive`（仅系统）→ `ARCHIVED`，`delete` → `DELETED`，`restore`（P1，T21）→ `STOPPED` 或 `ARCHIVED`），每次 CAS 并 +1（0.3.6，ARCH-023；`archive` 0.3.7；`restore` 0.3.8，ARCH-060）。`start` 对 `phase ∈ {FAILED, ARCHIVED}` 的工作空间即使期望已是 `RUNNING` 也写一次（generation + 1），作为新的用户意图；协调器从失败回退的状态出发只在 `generation > observedGeneration` 时推进（0.3.8，ARCH-056）。
- 管理操作（含 Shard/Cluster 强制退役与排空）只写期望状态与 Shard/Cluster 自身的管理生命周期，从不直接设置 `phase`（0.3.7，用户裁决，ARCH-045）。
- Workspace Controller 以 `desiredState` 与 Runtime 实际状态为输入，推进 `phase` 并写回 `observedGeneration`。
- 这是 ADR-0006（协调模型）的领域基础。

## 5. Condition 类型枚举（Workspace）

| type | 含义 |
|---|---|
| `AgentUnreachable` | 所绑定 Shard 的 Agent 失联（NFR-AVL-003；0.3.4 取代 `ClusterUnreachable`，ADR-0018 §8，术语待 OQ-048 确认） |
| `OwnershipConflict` | Provider 中存在该实例的对象但所有权标签与记录不符；不判 `InstanceLost`，待人工处置（INV-RT-010） |
| `Unreachable` | Supervisor 心跳丢失但实例存在（FR-WS-017） |
| `StopUnconfirmed` / `DeleteUnconfirmed` | 停止或删除超时后仍无法确认实例对象已消失（节点分区、Agent 失联超限），停留在过渡态等待人工处置（0.3.6，state-machines §1.5） |
| `VolumeDetaching` | 复用卷的启动在等待上一个实例消失、卷分离（有界等待，`workspace.timeouts.volumeDetach`）；正常路径，不告警（0.3.8，REL-050） |
| `VolumeStillAttached` | 复用卷的启动在有界等待后仍无法确认上一个实例消失且卷已分离（或 Provider 无法确认），需人工处置并告警（0.3.6，REL-025；0.3.7 扩展到全部复用卷的启动；0.3.8 改为协调器在等待超时后才加，REL-050） |
| `SupervisorOutdated` | 运行中实例的 Supervisor 版本超出 Agent 的兼容窗口，下次启动即更新（0.3.6，NFR-OPS-005） |
| `RestoreFailed` | 从快照恢复失败，回到 `ARCHIVED`（T17） |
| `ConfigWarning` | `.idekube.yaml` 解析问题（FR-WS-011） |
| `InitTaskFailed` | init 任务非零退出 |
| `AutoStopped` | 被自动停止（reason: `Inactivity` / `MaxDuration` / `UserSuspended` / `TeamArchived` / `ClusterDrain` / `ShardDrain` / `Unreachable`） |
| `ForcedStop` | 优雅停止超时后强制 |
| `ArchiveFailed` | 归档上传失败（含已失败次数；达到上限时 reason `RetryExhausted`，计时器不再自动重试，0.3.8） |
| `ArchivePending` | 已写入归档意图（`desiredState = ARCHIVED`）、尚未完成；reason `StoppedTimeout` 或 `ShardDrain`，含预计时间，供控制台显示"即将归档"（0.3.8，PR-039） |
| `ArchiveUnavailable` | 所绑定 Cluster 没有快照能力或未配置 SnapshotStore，不写入归档意图（0.3.8，REL-053） |
| `PurgeFailed` | 硬删除清理失败 |
| `QuotaWarning` | 接近配额 |

## 6. 领域事件（摘要）

事件名采用 `<context>.<entity>.<verb>` 小写点分格式；完整 schema 在各子系统 interfaces.md。

| 事件 | 触发 |
|---|---|
| `iam.user.created` / `iam.user.status.changed` / `iam.session.revoked` / `iam.identity.status.changed` / `iam.directory.sync.completed` | IAM |
| `tenancy.team.created` / `tenancy.membership.changed` / `tenancy.role.changed` / `tenancy.role_binding.changed` / `tenancy.authz.changed`（0.3.6：授权相关事件闭集，ADR-0017 补充 §C）/ `tenancy.quota.updated` | TEN |
| `workspace.created` / `workspace.phase.changed` / `workspace.deleted` / `workspace.port.exposed` / `workspace.drain.notified`（0.3.8：排空通知已发出，Notifier 据此给已停止与 `pinned` 工作空间的 owner 发邮件） | WS |
| `runtime.cluster.status.changed` / `runtime.instance.observed` / `runtime.shard.status.changed` / `runtime.shard.epoch_regression`（0.3.6）/ `runtime.orphan.detected` | RT |
| `storage.snapshot.status.changed` / `storage.volume.deleted` / `storage.orphan_volume.status.changed` | STO |
| `audit.event.recorded` | OBS |

## 7. 相互矛盾的假设与解决

| 矛盾 | 解决 |
|---|---|
| A-009（个人 Team）与 FR-TEN-002（Team 可邀请成员） | 个人 Team `kind: PERSONAL` 禁止邀请；由 INV-TEN-005 保证 |
| NG-010（不跨集群迁移）与 FR-WS-006（归档后可在任意集群恢复） | 归档不是迁移：归档释放卷，恢复是新建卷；`lastClusterId` 仅作调度偏好 |
| FR-WS-005（RUNNING 时快照）与 NFR-AVL-006（数据持久性） | RUNNING 快照只保证文件系统级一致，文档明示；归档只在 STOPPED 执行 |
| 0.2.0 `Workspace.name` Team 内唯一 与 OQ-013 裁决（name 可任意编辑） | 0.3.0 取消唯一约束；寻址只用 `id`（FR-WS-022） |
| 0.2.0 `public` 端口（FR-NET-004）与 OQ-010 裁决（必须认证） | 0.3.0 删除 `public` 可见性与 `allowPublicPorts`（C-016, ADR-0012） |
| FR-STO-008（孤儿卷自动删除）与 NFR-AVL-006（数据持久性）、NFR-OPS-004（DB 从备份恢复） | 只删除"有证据应删除"的孤儿卷（`KNOWN_DELETED`/`UNKNOWN_OLD`），晚于 DB 高水位的孤儿卷永不自动删除（INV-STO-005） |
| IdP 单向同步（`IDP_MAPPING` 只读）与 FR-TEN-002（admin 可移除成员） | 映射成员身份只能通过 IdP 组或映射配置变更；紧急处置使用平台级挂起用户（FR-IAM-008） |
| 0.2.0 `effectiveRole = max(roles)`（全序）与自定义/附加角色（无序权限集合） | 0.3.3：`max` 只用于有效**基础角色**；最终授权依据为基础角色、附加角色、平台角色的权限并集（ADR-0017） |
| ADR-0003 否决 R1（所有工作空间同一 namespace）与 OQ-043 裁决（一个 Shard 一个 namespace，弱隔离） | 0.3.4 接受降级：Team 隔离由 namespace 边界改为按 Team 标签的 NetworkPolicy + Provider 层引用校验（INV-RT-011）+ namespace 平台独占前提；降级后果记入 ADR-0018 §后果 |
| 0.3.5 "信任锚"类平台权限（`idp.manage`、`cluster.manage` 中的凭据签发等）可委派，与"任何委派路径不可提权"（ADR-0017 驱动 2） | 0.3.6（用户裁决，REL-018）：信任锚类权限不可委派、只属于 platform-admin；IdP 映射写入纳入授予上界（INV-TEN-016） |
| 0.3.5 `team` 端口"Team 成员可访问"与签发 token 只认 `workspace.access(own)`、以及 `workspace-operator` 可借 `workspace.update` 改端口可见性 | 0.3.6（用户裁决，PR-017）：新增 `workspace.port.access.team` 与 `workspace.port.update`，token 区分 `scope`（INV-IAM-007） |
| 0.3.5 强制退役"有归档快照即转 `ARCHIVED`"与"归档可能陈旧"（REL-026） | 0.3.6（用户裁决）：强制退役一律不自动采用归档，`start` 须显式选择恢复来源（T18/T25） |
| 0.3.5 "IdP 恢复后不自动解除挂起"与用户批注"IdP 重新启用后自动解封" | 0.3.6：只对 `IDP_DEPROVISIONED` 挂起自动解封，人工挂起不受影响（SM-User，ADR-0013 补充） |
| 0.3.6 `dedicated-nodes`"专属节点池，不能被其他 Team 使用"与实际只在设置时按 class 的 `dedicatedTeamIds` 校验、祖先专属 class 可被兄弟 Team 共用（PR-032、REL-043） | 0.3.7（用户裁决"没有这种设计，删除此类表达"）：删除 `dedicated-nodes` 及 `dedicatedTeamIds`；`dedicated-cluster` 有 Cluster 绑定作为设计支撑，保留并写明承诺范围与变更时重新校验（NFR-ISO-003） |
| 0.3.6 "`phase` 只由 reconcile 写"与强制退役事务中直接按 T24 设定 `phase`、归档流程同一步写 `phase=ARCHIVING`（ARCH-045） | 0.3.7（用户裁决"管理操作只写期望状态"）：管理 RPC 只写 Shard/Cluster 生命周期与工作空间期望状态（新增 `desiredState = ARCHIVED`），`phase` 一律由协调器推进；绑定已强制退役 Shard 的工作空间由 `global_lease` 持有者协调 |
| NFR-SEC-009"IDE 子域与控制台域隔离 cookie"被读作工作空间之间的隔离，而 path 模式同源、subdomain 模式同站点（REL-040） | 0.3.7（用户裁决）：工作空间之间的浏览器隔离是 Gateway 必须支持、尚未设计的要求（FR-NET-013，OQ-054 第 5 项）；NFR-SEC-009 只描述控制台与工作空间之间的 cookie 边界 |
| `allowAdminAccess=false`（不让 Team 管理员进入成员工作空间）与 Team 管理员可写入在成员工作空间中生效的 Team 级环境变量与 Project 配置（REL-044） | 0.3.7（用户裁决）：写明 Team 级环境变量与 Project 配置不是安全边界，并以平台配置的受限名单限制可注入的变量名（FR-WS-008） |
| 0.3.7 保留的 `dedicated-cluster`（承诺"只运行在这些 Cluster、这些 Cluster 只接受所列 Team"）与可委派的 `boundTeamIds` 修改、并发的设置修改、兄弟 Team 共用以及承诺范围对设置者不可见（REL-043、ARCH-055、PR-040） | 0.3.8（用户裁决"问题不成立，dedicated-cluster 概念需要整体删除"）：删除 `dedicated-cluster` 与 `isolationLevel`；Cluster–Team 绑定（OQ-008）保留为调度范围，不作任何隔离承诺，因此不再需要变更时的承诺校验与跨模块序列化点（NFR-ISO-003） |
| 0.3.7 排空 RPC 在事务内为运行中的工作空间写 `desiredState=STOPPED` 与"先 IDE 内倒计时通知、再停止"（ARCH-053） | 0.3.8：排空 RPC 只写 Shard/Cluster 的 `DRAINING` 与通知期，通知、停止与排空归档由 Shard 租约持有者的计时器推进；删除 `ShardDrainHandler` |
| 期望驱动的协调与"失败后回退到稳定态"：T17/T24 之后 `desiredState` 仍为 `RUNNING`，协调器会立即再次恢复（ARCH-056） | 0.3.8：从 `FAILED` 与失败回退形成的 `ARCHIVED` 出发的转换只在 `generation > observedGeneration` 时执行；失败回退的写回把 `observedGeneration` 推进到 `generation`（state-machines §1.4） |
| NFR-SEC-009"控制台会话永不发送到工作空间域"与没有任何校验阻止 `pathHost` 等于控制台主机或控制台主机落入 `*.<workspaceDomain>`（REL-049） | 0.3.8：入口与控制台主机不重叠由 Shard 写入与进程启动时校验，控制台会话 cookie 为 host-only 且带 `__Host-` 前缀，Gateway 转发前剥离平台 cookie 与凭据头（ADR-0021） |
| "admin 不可授予 owner"（基于 rank）与自定义角色（无 rank） | 改为授予上界子集规则：授予的角色权限必须 ⊆ 操作者有效权限；原规则是其推论（INV-TEN-016） |

### 7.1 Team 树（0.2.0 新增）

```mermaid
classDiagram
  class Team {
    +id
    +slug
    +parentTeamId
    +path
    +depth
    +kind
    +status
    +effectiveBaseRole(userId)
    +effectivePermissions(userId)
    +effectiveQuota()
    +effectiveSettings()
    +subtreeUsage()
  }
  Team "0..1" --> "*" Team : parent_of
  Team "1" --> "*" Membership : direct members
  Membership "1" --> "*" RoleBinding : additional roles
  Team "1" --> "0..1" Quota : override
  Team "1" --> "0..1" TeamSettings : override
```

| 概念 | 定义 |
|---|---|
| 根 Team | `parentTeamId = null`；个人 Team 永远是根且无子 |
| 子 Team | `parentTeamId ≠ null`；`path = parent.path + '/' + id`，`depth = parent.depth + 1` |
| 祖先 / 子树 | `ancestors(T)` = path 中的 ID；`subtree(T)` = `path LIKE T.path \|\| '/%'` ∪ {T} |
| 继承成员 | 用户在某祖先 A 有直接 Membership 且 A→T 路径上无 `memberInheritance: none` 阻断（对 member/auditor）；owner/admin 永不阻断 |
| 有效基础角色 | max(直接基础角色, 各祖先继承的基础角色) |
| 继承附加角色 | 用户在某祖先 A 的附加角色绑定，且 A→T 路径上无 `memberInheritance: none` 阻断（规则同 member/auditor） |
| 有效权限 | 有效基础角色的权限 ∪ 本 Team 与未阻断祖先的附加角色权限 ∪ 平台角色中的 TEAM 类权限；`platform-admin` 为全集（0.3.3，ADR-0017） |
| 聚合用量 | subtree(T) 内所有 Team 直接资源之和 |

## 8. 开放问题

- OQ-013：**已裁决（decided, 2026-10-10）**——`name` 可任意编辑、不要求唯一；工作空间以 ULID `id` 标识与寻址（FR-WS-022）。
- OQ-014：是否需要 `WorkspaceInstance` 历史保留上限（如每 Workspace 100 条）？
- OQ-040：`primaryEmail` 由 `platform-admin` 修改时是否限于该用户已关联且已验证的 Identity 邮箱（默认：是）。
- OQ-053（deferred）：是否重新审视"平台状态不用 CRD、PostgreSQL 为唯一事实来源"（C-005、ADR-0004）；DB 的 RPO/RTO 与 DR 后安全状态重建依赖此决策。
