# 领域模型

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 领域模型 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [../01-requirements/functional-requirements.md](../01-requirements/functional-requirements.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md), [../00-vision/constraints.md](../00-vision/constraints.md)（C-004：模型不出现 K8s 概念） |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：PlatformRecovery 的世代号跨时间线唯一由 proposed 改为 decided。
> 0.7.2 变更（proposed，OQ-096）：PlatformRecovery 的世代号跨时间线唯一（ADR-0030 补充 0.7.2）。
> 0.7.1 变更（MS-00 收尾）：错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1）。
> 0.7.0 变更（所有者 2026-10-18 裁决，ADR-0037）：身份按 realm 隔离——User 增加 `realm`，`username`/`primaryEmail` 改为 realm 内唯一，限定用户名 `username@realm`；Identity 与 User 1:1、`linkMethod` 改为 `JIT`/`ADMIN`/`REALM_MIGRATION`；IdentityProvider 的 `id` 即 realm slug，增加 `usernameClaim`、`deletedAt`，删除 `linkByEmail`/`emailAuthoritative`；OWN-06 改写；新增事件 `iam.user.realm_migrated`。
> 0.6.7 变更（ADR-0017 补充 0.6.7）：User 的创建来源写明管理员创建 local 账号（`user.create`）。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：User 增加 `primaryEmailTrust` 与预留的 `backupEmails[]`，Identity 的 `emailVerified` 派生规则，新增 `IdentitySettings`（全局 `emailVerifiedPolicy`），IdentityProvider 删除该字段；OWN-12 统一继承模型。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：Quota 的空值解析与逐级钳制（PR-081、ARCH-111）；User 行 `primaryEmail` 规则按 OQ-040 decided 更正（ARCH-112）。
> 0.6.3 变更（所有者 2026-10-17 裁决与 0.6.2 复审）：ServiceIdentity 删除 `GATEWAY` 种类、WorkspaceInstance 删除 `upstreamTokenEncrypted`（ADR-0035）；Shard 删除 `acknowledgeNoBrowserIsolation`（OQ-073）；Template 的英文正式名为 WorkspaceTemplate，Workspace 的模板引用只写 slug 为 LATEST（ADR-0025 补充 0.6.3）；§8 的 OQ-040/067/068/069/073 改为已裁决。
> 0.6.1 变更（所有者裁决 10、11）：Shard 删除 `gatewayMode` 与 `tunnelHost`、RuntimeProvider 能力删除 `tunnel`（ADR-0031）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决）：Workspace 的模板设置改为模板引用 `templateRef`（GitHub Actions 式）并增加 `templateVersionFloor`、`sshHostPublicKey`（host key 私钥加密保存，可由用户设置）、一次性的 `reinitializeHomeOnNextStart`；TemplateVersion 的 `version` 改为语义化版本（ADR-0025 补充 0.6.0）；PlatformRecovery 改为数据库世代记录 DbIdentity（ADR-0030）；新增值对象 WorkloadIdentity（ADR-0028），ServiceIdentity 说明更新；OWN-17 删除 `idk-sup-*`、增加 Shard CA；Volume 与 Snapshot 的所有权标签/元数据增加 owner；审计事件名统一为 `workspace.template.*`（PR-071）。
> 0.5.0 变更（所有者 issue #1~#7，2026-10-16）：新增实体 Template 与 TemplateVersion（暂定名，OQ-068，ADR-0025）与 PlatformRecovery（db，ADR-0022）；WorkspaceClass 增加能力字段 `arch[]`/`accelerator`/`acceleratorCount`；TeamSettings 增加 `defaultTemplateId`/`allowedTemplateIds`；Project 覆盖增加模板；Workspace 增加 `templateId`/`templateVersion` 与 `settings` 中的模板字段、缓存的仓库偏好 `repoConfig`；IDE 改为入口种类的注册表；WorkspaceConfig 的 `image` 不再支持、增加 `template`/`parameters`；Shard 删除 `sshHost`/`sshPort`、增加 `tunnelHost` 与 `acknowledgeNoBrowserIsolation`；WorkspaceInstance 增加加密的上游访问令牌；RuntimeProvider 能力增加 `securityProfiles`；OrphanVolume 的分类只有 `KNOWN_DELETED` 可自动删除（ADR-0027）；condition 增加 `RecoveryReviewRequired`、`ConfigChangePending`、`TemplateDeprecated`、`SupervisorUnavailable`、`ContentInitConflict`，`FAILED` 原因增加 `VolumeLost`；ServiceIdentity 与 Supervisor 的关系按 ADR-0024 改写；§7 增加 0.5.0 的矛盾与解决。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：IdentityProvider 增加 `emailVerifiedPolicy`（OQ-064 decided）；Workspace 增加 `archiveReason`、`pinnedBy`、`contentInitializedAt`、`lastShardId`、`purgeRequestedAt`，condition `EndpointChanged`，`AutoStopped` 增加 reason `AdminArchive`；新增实体 TeamMove 与 WorkspaceTransfer（发送与接收两步，OWN-16）；`revocations` 的写入与读取（§6 注）；§7 增加 0.4.0 的矛盾与解决。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：User 增加派生字段 `primaryEmailVerified`，Identity 的 `emailVerified` 按 FR-IAM-015 确定（外部 IdP 视为已验证）；Workspace 增加 `settings`（工作空间自身的 class、IDE 与环境变量覆盖，只能在停止时修改），`workspaceClassId`/`ideId` 改为最近一次启动解析出的有效值，`source` 不可变（FR-WS-024）；归档意图的来源改为停止超时、立即归档与管理员操作，命令增加 `cancelArchive`，`stop` 对已停止的工作空间纯幂等（FR-WS-006）；Cluster/Shard 删除排空字段（`drainStartedAt`、`drainNoticePeriod`、`drainPinnedNoticePeriod`），`DRAINING` 只表示不再接受新放置（FR-RT-015）；领域事件 `workspace.drain.notified` 删除；§7 新增矛盾条目。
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
  USER ||--o| IDENTITY : has
  IDENTITY_PROVIDER ||--o{ IDENTITY : issues
  IDENTITY_PROVIDER ||--o{ USER : "realm of"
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
  PROJECT |o--o{ WORKSPACE : workspace_template_for
  WORKSPACE_CLASS ||--o{ WORKSPACE : sizes
  TEMPLATE ||--|{ WORKSPACE_TEMPLATE_VERSION : versions
  WORKSPACE_TEMPLATE_VERSION ||--o{ WORKSPACE : configures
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
| **User** | `id`, `realm`（0.7.0，ADR-0037：所属 realm 的 slug，即其身份源 IdentityProvider 的 `id`，local 为 `local`；只经跨 realm 迁移改变）, `username`（0.7.0：在 realm 内唯一（非 `DEACTIVATED` 用户之间），DNS label 1~32 字符；创建后不可改，只有迁移可改）, `primaryEmail`（0.7.0：非空时在 realm 内唯一，不区分大小写）, `displayName`, `avatarUrl`, `status: ACTIVE\|SUSPENDED\|DEACTIVATED`, `suspensionSource?: MANUAL\|IDP_DEPROVISIONED`（0.3.6：只有 `IDP_DEPROVISIONED` 的挂起会在 IdP 重新启用后自动解除，OQ-029；0.7.0：跨 realm 迁移把它改记为 `MANUAL`）, `suspendReason?`, `personalTeamId`, `lastLoginAt`, `primaryEmailTrust: UNSET\|TRUSTED\|UNTRUSTED`（0.6.6：管理员对 `primaryEmail` 的显式信任设置，默认 `UNSET`，`primaryEmail` 改变时重置，FR-IAM-015）；预留（不实现，MS-01~MS-03 之外）：`backupEmails[]{address, verifiedAt?}`（备用邮箱，须经邮件验证才可用） | 平台内的人在一个 realm 中的账号（0.7.0：同一个人在两个 realm 中是两个 User）。**限定用户名** `username@realm` 是全局用户标识的唯一写法（显示、搜索、CLI、审计展示、邮件），机器引用用 `id`。创建来源（0.6.7）：外部 IdP 首次登录 JIT（用户名按该 IdP 的 `usernameClaim` 生成，FR-IAM-007）、platform-admin 创建 local 账号（`CreateLocalUser`，`user.create`，只在 local realm，同时设置 `primaryEmail` 与 `primaryEmailTrust`，FR-IAM-006）、bootstrap admin（local realm）、显式开启的 local 自助注册。`displayName`、`avatarUrl` 可由持有 `user.update` 者修改，`primaryEmail` 与 `primaryEmailTrust` 只能由 `platform-admin` 修改（`user.email.update`），可改为任意邮箱；用户不能自行修改（OQ-040 decided；0.6.6）。派生字段 `primaryEmailVerified`（不存储，0.6.6 三级判定）：`primaryEmailTrust` 为 `TRUSTED`/`UNTRUSTED` 时即为 true/false；`UNSET` 时为"该用户的 Identity 为 `ACTIVE`、`emailVerified=true` 且其邮箱等于 `primaryEmail`"（0.7.0），为 false 时控制台标示"邮件通知不可达"（0.3.9，FR-IAM-015）。FR-IAM-003/008/015/016, FR-TEN-007, FR-ADM-006 |
| **Identity** | `id`, `userId`, `providerId`（0.7.0：等于其 User 的 `realm`）, `subject`（IdP 侧唯一标识）, `email`, `emailVerifiedClaim: TRUE\|FALSE\|ABSENT`（0.6.4：外部 IdP 最近一次登录或同步返回的声明）, `emailVerified`（派生，FR-IAM-015；0.6.6：外部 Identity 在读取时按全局 `emailVerifiedPolicy`（`IdentitySettings`）与 `emailVerifiedClaim` 派生，修改即时生效；local Identity 恒为 false，local 用户邮箱的信任只来自 User 的 `primaryEmailTrust`）, `rawClaims`（加密）, `status: ACTIVE\|DISABLED`（0.3.0：IdP 停用时由目录同步置 `DISABLED`）, `linkMethod: JIT\|ADMIN\|REALM_MIGRATION`（0.7.0，ADR-0037：`MANUAL` 与 `AUTO_EMAIL` 删除）, `groups[]`（最近一次同步的组快照）, `lastSyncedAt`, `lastUsedAt` | `(providerId, subject)` 唯一。0.7.0：每个非 `DEACTIVATED` 的 User 恰有一个 Identity，来自其 realm（INV-IAM-002）；没有跨 realm 的关联，也没有用户自助的关联与解绑；用户注销时 Identity 删除（审计保留 `subject`），跨 realm 迁移时源 Identity 删除、目标 Identity 由管理员显式给出。`DISABLED` 的 Identity 不能用于登录。FR-IAM-003/014/016 |
| **IdentityProvider** | `id`（slug；0.7.0：即 **realm slug**，DNS label 1~32 字符，创建后不可变，`local` 保留给内置本地账号源，ADR-0037）, `type`, `displayName`, `enabled`, `order`, `config`（类型特定，机密字段加密）, `usernameClaim`（0.7.0：JIT 用户名来源声明名，默认 `preferred_username`，FR-IAM-007；`linkByEmail`、`emailAuthoritative` 删除）, `allowSignup`, `allowedEmailDomains[]`, `groupMappings[]{group, teamSlug, role, additionalRoles[]}`, `platformRoleMappings[]{group, role}`（仅当静态配置 `identity.groupMapping.allowPlatformRoles = true`，ADR-0017；角色不得含不可委派权限或角色管理权，0.7.0 唯一例外为内置 `platform-user-admin`，其 `user.realm.migrate` 在映射绑定中剔除）, `directorySync{enabled, interval, maxDeprovisionRatio, maxMappingRemovalRatio}`（仅当插件声明该能力；`maxMappingRemovalRatio` 0.3.6，REL-021）, `sessionMaxAge?`（0.6.6：`emailVerifiedPolicy` 由每个 IdP 的字段改为全局 `IdentitySettings`，见下一行）, `deletedAt?`（0.7.0：软删除；realm 内仍有非 `DEACTIVATED` 用户时不可删除，slug 不复用）, `health: HEALTHY\|UNHEALTHY\|UNKNOWN` | 配置实体，存库可运行时改；每个 IdentityProvider 定义一个 realm（0.7.0，不另设 Realm 实体）。FR-IAM-001/003/007/009/014/015 |
| **IdentitySettings** | 单例：`emailVerifiedPolicy: FOLLOW_IDP_CLAIM\|ALWAYS_VERIFIED\|NEVER_VERIFIED`（0.6.6，默认 `FOLLOW_IDP_CLAIM`；"是否信任 OIDC"的全局配置） | 运行时配置，存库，只能经 `idp.manage` 写入（信任锚，不可委派），提交即生效。FR-IAM-015，ADR-0017 补充 0.6.6 |
| **Session** | `id`, `userId`, `identityId`, `refreshTokenHash`, `createdAt`, `lastSeenAt`, `expiresAt`, `ip`, `userAgent`, `revokedAt` | FR-IAM-004 |
| **PersonalAccessToken** | `id`, `userId`, `name`, `tokenHash`, `prefix`（展示用前 8 位）, `scopes[]`, `expiresAt`, `lastUsedAt`, `revokedAt` | FR-IAM-005 |
| **SSHPublicKey** | `id`, `userId`, `name`, `publicKey`, `fingerprint`（唯一） | FR-IAM-011 |
| **ServiceIdentity** | `id`, `kind: AGENT`（0.6.3 删除 `GATEWAY`：Gateway 的身份改为本 Shard CA 签发的证书，经 Agent 中继访问控制面，ADR-0035）, `subjectRef`（AGENT → shardId（0.3.4，ADR-0018：同一 Shard 的活跃与备用 Agent 共享））, `credentialHash`, `scopes[]`, `expiresAt` | 与控制面通信的系统组件身份。0.3.7 删除 `SUPERVISOR` 种类（ARCH-047）：Supervisor 不直接与控制面通信，只接受本 Shard 活跃 Agent 的连接，以 Shard 工作负载 CA 签发的证书相互确认（0.6.0，ADR-0028，取代 ADR-0024 决策 3 的实例身份证明形式）；工作负载身份（WorkloadIdentity：`kind: INSTANCE\|SNAPSHOT_HELPER`、`id`、`shardId`）是值对象，由 Provider 校验证据后得出、只存在于证书中，不持久化；0.6.3 起 Gateway 的身份同样是 Shard CA 签发的证书（`kind = GATEWAY`），不是 ServiceIdentity；容器访问令牌也不是 ServiceIdentity（ADR-0035）。FR-IAM-012, FR-NET-011 |

#### 租户上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Team** | `id`, `slug`（全局唯一，用户确认 OQ-027）, `displayName`, `kind: ORGANIZATIONAL\|PERSONAL`, `status: ACTIVE\|ARCHIVED\|DELETING\|DELETED`, `ownerUserId`（PERSONAL 时的主人）, **`parentTeamId?`**（自引用；null = 根 Team）, **`path`**（物化路径，祖先 ID 以 `/` 连接，如 `/01A/01B/01C`）, **`depth`**（根 = 0，≤ `maxTeamDepth`）, `archivedAt`, `archivedReason: USER\|PARENT_ARCHIVED\|USER_DEACTIVATED` | 租户单元；可嵌套成树（ADR-0010）。根 Team 与子 Team 语义相同，仅继承来源不同。FR-TEN-001/007/011/013 |
| **Membership** | `id`, `teamId`, `userId`, `role`（**基础角色**：`owner\|admin\|member\|auditor`）, `source: MANUAL\|IDP_MAPPING`, `sourceProviderId?`（`IDP_MAPPING` 时为产生该行的 IdP）, `invitedBy`, `joinedAt` | `(teamId, userId)` 唯一。`IDP_MAPPING` 行只由组映射同步维护，平台内只读（INV-TEN-014）。附加角色不记录在此，见 RoleBinding。FR-TEN-002/005, FR-IAM-009 |
| **Role** | `id`, `slug`（全局唯一）, `scope: TEAM\|PLATFORM`, `permissions[]`（权限项 = 权限字符串 + 可选 `own` 限定）, `builtin: bool`, `rank?`（仅基础角色：owner 4 / admin 3 / member 2 / auditor 1）, `description` | 角色只在平台目录中定义（OQ-036）。TEAM 作用域只含 TEAM 类权限；PLATFORM 作用域可含两类，其中 TEAM 类对所有 Team 生效。内置：基础角色 4 个、`workspace-operator`、`platform-admin`、`platform-auditor`、`platform-user-admin`、`platform-workspace-operator`。FR-TEN-003/004/009/020/022, ADR-0017 |
| **RoleBinding** | `id`, `userId`, `roleId`, `teamId?`（非空 = 附加角色绑定；空 = 平台角色绑定）, `source: MANUAL\|IDP_MAPPING`, `sourceProviderId?`, `grantedBy`, `grantedAt` | 附加角色绑定要求角色 `scope = TEAM` 且非基础角色、用户在该 Team 有直接 Membership（INV-TEN-015）；平台角色绑定要求 `scope = PLATFORM`。同一 (user, role, team) 允许 `MANUAL` 与 `IDP_MAPPING` 并存。`IDP_MAPPING` 行只由组映射同步维护、平台内只读。FR-TEN-004/021, FR-IAM-009, ADR-0017 |
| ~~PlatformRoleBinding~~ | — | **deprecated（0.3.3）**：由 `RoleBinding`（`teamId` 为空）取代，不再建表（ADR-0017） |
| **Quota** | `teamId`（1:1）, `maxWorkspaces`, `maxRunningWorkspaces`, `maxWorkspacesPerUser`, `maxRunningPerUser`, `maxCpuCores`, `maxMemoryGiB`, `maxStorageGiB`, `maxSnapshotStorageGiB`, `maxPinnedWorkspaces`, `allowBackgroundActivity`（0.6.4，FR-WS-026） | 空值：子 Team 取父 Team 的有效值，根 Team 取平台默认；有效值按上限逐级钳制（根 ≤ 平台上限，子 ≤ 父有效，布尔 false < true；0.6.5，PR-081/ARCH-111，FR-TEN-015）。允许使用的 class 不属于配额，由 TeamSettings 的 `allowedWorkspaceClassIds` 定义（0.3.7 删除重复字段，PR-032）。FR-TEN-006 |
| **TeamSettings** | `teamId`（1:1）, 字段的唯一定义见 FR-TEN-008（含 `defaultWorkspaceClassId`、`allowedWorkspaceClassIds[]`、`clusterSelector{matchLabels}`、`boundClusterIds[]`、`defaultWorkspaceTemplateRef`（0.6.0，取代 `defaultTemplateId`）、`allowedWorkspaceTemplateIds[]`（0.5.0）；0.3.8 删除 `isolationLevel`，用户裁决删除 `dedicated-cluster`） | Team 侧的调度约束；与 Cluster 侧 `boundTeamIds` 同时生效（INV-RT-004）；只是调度范围，不构成隔离承诺（NFR-ISO-003）。FR-TEN-008 |
| **Invitation** | `id`, `teamId`, `email`, `role`, `token`, `expiresAt`, `acceptedByUserId` | FR-TEN-002（P1） |
| **TeamMove**（0.4.0） | `id`, `teamId`（被移动的 Team）, `sourceParentTeamId`, `targetParentTeamId`, `status: PENDING\|ACCEPTED\|DECLINED\|CANCELLED\|EXPIRED`（SM-TeamMove）, `statusReason?`, `requestedBy`, `requestedAt`, `expiresAt`, `decidedBy?`, `decidedAt?` | 待接收的 Team 移动；每个 Team 至多一个 `PENDING`；发送方在被移动 Team 上持有 `team.move.send`，接收方在目标父 Team 上持有 `team.move.receive`（用户裁决 6）。FR-TEN-016 |

#### 工作空间上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Workspace** | `id`（ULID，唯一标识与寻址键）, `teamId`, `ownerUserId`, `name`（展示名，可任意编辑、**不要求唯一**，可由系统生成；0.3.0 依 OQ-013 裁决）, `description`, `projectId?`, `source{type: PROJECT\|REPOSITORY\|EMPTY\|SNAPSHOT, repositoryUrl?, ref?, refType?, snapshotId?}`（创建时写入、不可变，只在第一次启动时用于拉取代码，0.3.9，FR-WS-024）, `settings{workspaceTemplateRef?（`<slug>@<MAJOR>[.<MINOR>[.<PATCH>]]`，0.6.0 取代 0.5.0 的 `workspaceTemplateId`/`templateVersionPolicy`/`pinnedTemplateVersion`）, workspaceTemplateParameters{}, workspaceClassId?, ideId?, envOverrides{}, reinitializeHomeOnNextStart?（0.6.0，一次性，P1）}`（0.3.9：工作空间自身的设置，空 = 继承 Project/Team/平台默认；只能在停止时修改；0.5.0 增加模板字段，ADR-0025）, `workspaceTemplateVersionFloor?`（0.6.0：以当前模板启动过的最高版本，解析不得低于它，换用其他模板时重置，ADR-0025 补充 0.6.0 §3）, `sshHostPublicKey`（0.6.0：该工作空间 SSH host key 的公钥；私钥信封加密保存、只写，平台在创建时生成或由 owner 设置，ADR-0026 补充 0.6.0 §6）, `workspaceTemplateId`、`workspaceTemplateVersion`、`workspaceClassId`、`ideId`（0.3.9 起为最近一次启动时解析出的有效值，只读；模板两项 0.5.0）, `repoConfig?`（0.5.0：最近一次内容初始化后缓存的 `.idekube.yaml` 偏好，供下次启动的阶段 1 使用）, `phase`（见 state-machines.md）, `conditions[]{type, status, reason, message, lastTransitionTime}`, `desiredState: RUNNING\|STOPPED\|ARCHIVED\|DELETED`（`ARCHIVED` 0.3.7 新增；0.3.9 起只由停止超时计时器、owner 的立即归档与管理员的 `ArchiveShardWorkspaces`/`RetryArchive` 经命令入口写入，与 Shard 生命周期无关；只在所绑定 Cluster 具备快照能力与 SnapshotStore 时写入）, `archiveTimerResetAt?`（0.3.8：取消待定归档的时刻，停止超时计时从它与 `stoppedAt` 中较晚者起算）, `archiveAttempts`（本轮归档意图下已失败的次数，达到上限即放弃并清回 `STOPPED`；0.3.9 写明清零时机：写入新的归档意图、归档成功、`start`、取消）, `currentInstanceId?`, `volumeId?`, `lastClusterId?`, `shardId?`（持有卷期间绑定的 Shard，与 `volumeId` 同时写入与清空，INV-WS-014）, `lastShardId?`（0.4.0：最近一次解绑前所在的 Shard；从归档恢复到不同 Shard 时据此加 `EndpointChanged`）, `pinned`, `pinnedBy?`（0.4.0：最近一次固定者；只有 owner 本人的固定取消待定归档）, `archiveReason?`（0.4.0：期望为 `ARCHIVED` 时的原因；`AdminRequested`/`AdminRetry` 不可由 owner 取消）, `contentInitializedAt?`（0.4.0：首次内容初始化成功的时间，为空时下次启动按 `source` 初始化，REL-073）, `purgeRequestedAt?`（0.4.0：管理员提前清除的请求时间，只对 `DELETED`）, `lastActivityAt`, `stoppedAt`, `archivedAt`, `deletedAt`, `phaseDeadline`, `deadlineExtendedTotal`（0.3.6：累计失联顺延量，持久化，REL-031）, `generation`（期望状态版本号，每次期望状态写操作 +1，含系统发起的写入；`settings` 的修改同样 +1 以与 `start` 串行化；`name`/`description` 更新不改变它）, `observedGeneration` | 聚合根。**期望状态 vs 观察状态**分离：`desiredState` 只经 `WorkspaceCommands` 写入（用户与系统同一入口，ARCH-023），Controller 推进 `phase`。API、URL、SSH、CLI、审计一律以 `id` 寻址（FR-WS-022）。FR-WS-* |
| **WorkspaceTransfer**（0.4.0） | `id`, `workspaceId`, `fromUserId`, `toUserId`, `status: PENDING\|ACCEPTED\|DECLINED\|CANCELLED\|EXPIRED`（SM-WorkspaceTransfer）, `statusReason?`, `requestedAt`, `expiresAt`, `decidedAt?` | 待接收的所有权转移；每个工作空间至多一个 `PENDING`；接收要求工作空间已停止，接收后清空 `settings.envOverrides`（用户裁决 6）。FR-WS-013 |
| **WorkspaceInstance** | `id`, `workspaceId`, `clusterId`, `shardId`（0.3.6：创建时写入、不可变，用于用量、审计与迟到事件的归属校验，ARCH-027）, `providerInstanceRef`（Provider 侧句柄，不透明字符串）, `phase`（实例级：`PENDING\|CREATING\|RUNNING\|STOPPING\|STOPPED\|FAILED`）, `supervisorEndpoint{host, port}`（0.3.6 删除 0.3.1 前残留的 `token`）, （0.6.3 删除 `upstreamTokenEncrypted`：Gateway → Supervisor 改为 mTLS，容器访问令牌由 Agent 在实例 Secret 中生成，ADR-0035 决策 3）, `workspaceTemplateVersion`、`imageDigest`（0.5.0）, `supervisorVersion`, `ideUrl`, `startedAt`, `stoppedAt`, `stopReason`, `exitCode?`, `resourceSpecSnapshot`（启动时 class 的快照） | 一次运行。一个 Workspace 同时最多一个非终态实例（INV-WS-002） |
| **WorkspaceClass** | `id`, `name`, `description`, `cpu{request, limit}`, `memory{request, limit}`, `storageGiB`, `ephemeralStorageGiB`, `extendedResources{}`, `arch[]`、`accelerator: NONE\|NVIDIA\|ASCEND`、`acceleratorCount`（0.5.0：与模板组合的能力字段，ADR-0025 决策 6）, `providerExtensions{}`（Provider 特定扩展字段，如 `kubernetes.nodeSelector`，键只能取 Provider 声明的白名单；只表达放置与资源偏好，不构成隔离承诺；0.3.6 由 `providerHints` 改名，以免与 Shard 的放置提示同名，PR-026）, `status: ACTIVE\|DEPRECATED`, `priceHint`（0.3.7 删除 `dedicatedTeamIds`，用户裁决，PR-032） | FR-WS-007, FR-ADM-002 |
| **WorkspaceConfig** | 值对象，来自 `.idekube.yaml` 解析：偏好 `workspaceTemplate`、`workspaceClass`、`ide`；补充 `tasks[]{name, init, command, openMode}`, `ports[]{port, visibility, onOpen, name}`, `env{}`, `parameters{}`, `vscode{extensions[]}`；0.5.0 起 `image` 不再支持（ConfigWarning，ADR-0023） | FR-WS-011。偏好缓存为 Workspace 的 `repoConfig`（下次启动阶段 1 使用），补充存于 WorkspaceInstance 的 `resolvedConfig` |
| **EnvVar** | `id`, `scope: USER\|TEAM\|PROJECT`, `ownerRef`（userId/teamId/projectId）, `name`, `valueEncrypted`, `secret`, `repoPattern?` | FR-WS-008 |
| **PortExposure** | `id`, `workspaceId`, `port`, `visibility: private\|team`（0.3.0 删除 `public`，C-016）, `name`, `protocol: http\|tcp`, `discovered: bool` | FR-WS-009 |
| **IDE** | `id`（如 `vscode-web`、`jupyter`、`desktop`、`terminal`、`jetbrains-gateway`、`none`）, `displayName`, `kind: WEB\|TERMINAL\|DESKTOP\|DESKTOP_GATEWAY\|NONE`, `enabled` | 0.5.0 改为入口种类的注册表（ADR-0025）：不再携带镜像、启动命令与就绪探针（IDE 进程由 idekube-container 镜像托管，ADR-0023）；工作空间的 `ideId` 必须是所选模板版本 `ide[]` 中的一项。FR-WS-015 |
| **WorkspaceTemplate**（0.5.0；0.6.3 英文正式名 WorkspaceTemplate，OQ-068 decided，改名清单见 ADR-0025 补充 0.6.3） | `id`, `slug`（全局唯一）, `displayName`, `description`, `scope: PLATFORM`（不提供 Team 级模板，OQ-077 decided）, `status: ACTIVE\|DEPRECATED`（SM-Template）, `latestVersion` | 平台目录中的环境内容与启动配置，与 WorkspaceClass 正交组合；只能由持有不可委派的 `workspacetemplate.manage` 者管理（ADR-0025）。FR-WS-025 |
| **WorkspaceTemplateVersion**（0.5.0） | `workspaceTemplateId`, `version`（0.6.0：语义化版本 `MAJOR.MINOR.PATCH`，严格大于该模板已发布的全部版本，不复用）, `status: ACTIVE\|WITHDRAWN`, `imageContract`（如 `idekube-container/v1`）, `image`, `imageDigest`, `flavor`, `lineup`, `user{name, uid}`, `persistentDir`, `workingDir`, `services[]{name, kind, port, path, entry}`, `mainService`, `ssh{enabled, wsPort}`, `ide[]`, `tasks[]`, `env{}`, `parameters[]{name, type, default, allowedValues?, overridableBy[]}`, `requirements{minCpu, minMemoryGiB, minStorageGiB, arch[], accelerator, accelerationOptional, shmSizeGiB?, securityProfile}`, `releaseNotes`, `publishedAt`, `publishedBy` | 发布后内容不可变；撤回只改 `status`，且要求同一主版本内已有更高的 `ACTIVE` 版本。工作空间按模板引用在每次启动时解析为满足引用、`ACTIVE`、不低于 `workspaceTemplateVersionFloor` 的最高版本（ADR-0025 补充 0.6.0）。FR-WS-025 |

#### 运行时上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **RuntimeProvider** | `type`（如 `kubernetes`、`docker`）, `pluginRef`, `interfaceVersion`, `capabilities{snapshot, volumeResize, gpu, exec, scopedManagement, localLeaderElection, capacitySource, providerExtensionKeys[], volumeAttachmentObservable, securityProfiles[]}`（0.3.7：删除 `isolationLevels`——Shard 与 Provider 都不声明隔离级别；`providerExtensionKeys` 为 WorkspaceClass `providerExtensions` 与 Shard `providerHints` 的键白名单；0.3.8：`volumeAttachmentObservable` 表示 Provider 能否观察卷的挂载状态，REL-057；0.5.0：`securityProfiles` 为 Provider 能运行的工作空间主容器安全档位，K8s 当前只有 `BASELINE`，ADR-0023；0.6.1：`tunnel` 能力随 tunnel 模式删除，ADR-0031） | 来自插件注册。FR-RT-001 |
| **Cluster** | `id`, `name`（唯一）, `providerType`, `region`, `labels{}`, `status`（**管理生命周期**，见 SM-Cluster）, `snapshotStoreId`, `providerConfig`（必须跨 Shard 一致的 Provider 配置，带单调递增 `version`，经 ShardConfig/UpdateConfig 按 Shard 下发；其中 `supervisorImage` 只作可选覆盖，默认跟随 Agent 发布版本，ADR-0018 补充 0.3.6 §3）, `boundTeamIds[]`（Cluster 侧调度范围：空 = 不限；非空时只为这些 Team 及其后代调度新的工作空间；用户确认 OQ-008；0.3.8：只是调度范围，不构成隔离承诺，修改只影响此后的调度，不做承诺校验，NFR-ISO-003）（0.3.9 删除 `drainStartedAt`）；派生：`health: READY\|DEGRADED\|UNREACHABLE`（由各 Shard 计算，不存储）、`capabilities`（各 Shard 交集） | 0.3.0：`gatewayMode` 移至 Shard。0.3.4（ADR-0018）：`agentVersion`、`lastHeartbeatAt`、`capabilities` 移至 Shard，Cluster 健康改为派生视图。每个 Cluster 有 ≥ 1 个 Shard。FR-RT-003/004/009 |
| **Shard** | `id`, `clusterId`, `name`（Cluster 内唯一，首个为 `default`）, `status`（见 SM-Shard）, `providerScope`（Provider 作用域：不透明非空字符串，Cluster 内唯一，有绑定工作空间时不可改；K8s 为 namespace）, `routingMode: subdomain\|path`, `workspaceDomain?`（subdomain 模式，全局唯一）, `pathHost?`（path 模式；0.6.3 删除 `acknowledgeNoBrowserIsolation`：path 模式不提供工作空间之间的浏览器隔离，作为已知限制、不设确认门槛，OQ-073 decided）（0.5.0 删除 `sshHost`、`sshPort`：SSH 经工作空间主机的 WebSocket 进入；`routingMode`、`workspaceDomain`、`pathHost` 合称入口字段（0.6.1 删除 `gatewayMode` 与 `tunnelHost`：Gateway 部署在 Shard 所在集群并直连，ADR-0031）：只能由持有 `cluster.trust.manage` 者修改，有绑定工作空间时不可修改，0.3.7，REL-038；`pathHost` 不得等于控制台主机，控制台主机不得等于 `workspaceDomain` 或位于其下，0.3.8，REL-049、ADR-0021）, `providerHints{}`（可选放置提示，OQ-028；键限于 Provider 声明的 `providerExtensionKeys`，与 class 的 `providerExtensions` 按键合并、冲突时以 Shard 为准，0.3.8，REL-055）, `forcedDecommissionReason?: ShardLost\|ClusterLost`（0.3.7：强制退役时写入，协调器据此推进 T24）（0.3.9 删除 0.3.8 的排空字段 `drainStartedAt`、`drainNoticePeriod`、`drainPinnedNoticePeriod`：`DRAINING` 只表示不再接受新放置，用户裁决）, `agentCredentialGeneration`、`pendingAgentCredentialGeneration?`（0.3.8 由 `shard_leases` 移来，ARCH-054）, `gatewayLastSeenAt`, `unreachableSince?`（0.3.6：持久化的失联起点，计时会计与强制退役守卫用，REL-031）；Agent 上报：`agentVersion`, `protocolVersion`, `capabilities`, `agentLastSeenAt`, `standbyPresent`, `appliedProviderConfigVersion`（0.3.6）, `conditions[]`（`ConfigDrift`（只比较 Agent 本地持有的作用域与 Provider 类型）、`IncompatibleAgent`、`ProviderUnavailable`、`ScopeConflict`、`ScopeNotClean`（0.3.6））；派生：`agentConnectivity: PENDING\|CONNECTED\|UNREACHABLE`（由 Shard 租约与 `agentLastSeenAt` 计算，不存储） | **Cluster 的统一分区单元**（0.3.4，ADR-0018）：调度绑定、Agent 连接、协调租约、网络接入与故障域都以 Shard 为单元；恰有 1 个 Provider 作用域、1 组 Agent（1 活跃 + 可关闭的备用）与 1 个逻辑 Gateway；工作空间持有卷期间绑定一个 Shard。FR-RT-013/014, FR-NET-011, ADR-0011, ADR-0018 |
| **ShardCapacity** | `shardId`, `source: NODE_ALLOCATABLE\|SCOPE_QUOTA\|INSTANCE_COUNT_ONLY\|UNKNOWN`, `allocatableCpu?`, `allocatableMemory?`, `allocatedCpu`, `allocatedMemory`, `runningInstances`, `maxInstances?`, `observedAt` | 该 Shard 的活跃 Agent 周期上报，调度打分输入；共享节点池的 Shard 容量可能重叠，Cluster 级不求和（0.3.4，原 ClusterCapacity，ADR-0018 §9） |
| **RegistryCredential** | `id`, `scope: PLATFORM\|TEAM\|USER`, `ownerRef`, `registry`, `usernameEncrypted`, `passwordEncrypted` | FR-RT-007 |

#### 存储上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **Volume** | `id`（ULID，亦作 Provider 侧卷命名与幂等键）, `workspaceId`（1:1）, `clusterId`, `providerVolumeRef`, `sizeGiB`, `status: CREATING\|READY\|DELETING\|DELETED\|FAILED`, `statusReason?`（如 `ShardLost`）, `lastAttachedInstanceId` | 卷固定于 Cluster 内一个 Shard 的作用域（NG-010；不跨 Shard 迁移）；卷所在 Shard 以 `Workspace.shardId` 为唯一权威，Volume 不复制该字段（INV-WS-014）；Volume 记录与 `Workspace.volumeId` 在绑定 Shard 的同一事务中写入（ARCH-028）。FR-STO-001 |
| **Snapshot** | `id`, `teamId`, `workspaceId`, `createdByUserId?`, `kind: USER\|ARCHIVE`, `name`, `status: CREATING\|READY\|FAILED\|DELETING\|DELETED`, `storeId`, `objectKey`, `sizeBytes`, `checksum`, `sourceInstanceId?`, `metadata{image, workspaceClassId, ideId, workspaceTemplateVersion?, volumeSizeGiB, consistency: FILESYSTEM\|CRASH_CONSISTENT, ownerUserId（0.6.0）, skippedFiles, unreadableFiles}`（0.5.0：同时以对象元数据写入，供恢复后收养校验，FR-STO-009；0.6.0：`skippedFiles`/`unreadableFiles` 非零的快照不能 `READY`，ADR-0024 补充 0.6.0 §2）, `retain: bool`, `expiresAt` | FR-WS-005/006, FR-STO-002/003/005 |
| **SnapshotStore** | `id`, `type: s3\|...`, `config`（加密）, `region`, `health` | FR-STO-004 |
| **OrphanVolume** | `id`, `clusterId`, `shardId?`（来自 Provider 标签，0.3.4）, `providerVolumeRef`, `labels{volumeId?, workspaceId?, teamId?, ownerUserId?（0.6.0）}`（来自 Provider 管理标记，未经校验）, `classification: KNOWN_DELETED\|UNKNOWN_OLD\|UNKNOWN_NEW\|CONFLICT`, `status`（见 SM-OrphanVolume）, `firstSeenAt`, `lastSeenAt`, `eligibleAt?`, `preservedObjectKey?`, `retainedBy?` | 平台级运维记录（非租户资源，不受 INV-TEN-003 约束）：Provider 中存在、控制面无对应非 `DELETED`/`FAILED` Volume 的卷；0.5.0（ADR-0027）：只有 `KNOWN_DELETED`（有墓碑记录）可被自动删除，`UNKNOWN_OLD`/`UNKNOWN_NEW`/`CONFLICT` 永不自动删除，卷 ID 高水位只用于告警分级与回退检测。FR-STO-008, INV-STO-005 |
| **UnrecordedSnapshotObject**（0.5.0） | `id`, `storeId`, `objectKey`, `parsedTeamId?`, `parsedWorkspaceId?`, `parsedSnapshotId?`, `objectMetadata{}`, `sizeBytes`, `firstSeenAt`, `status: RETAINED\|ADOPTED\|DELETED\|RESOLVED`, `retainedBy?` | SnapshotStore 中无 DB 记录的快照对象的登记（平台级运维记录）；永不自动删除，可经收养重建 Snapshot 记录（FR-STO-009，ADR-0027） |

#### SCM 上下文

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **SCMConnection** | `id`, `type: github\|gitlab\|generic-git\|bitbucket`, `host`（如 `github.com`、`gitlab.corp`）, `displayName`, `oauth{clientId, clientSecretEncrypted}`, `enabled` | 平台级配置。FR-SCM-001 |
| **SCMAuthorization** | `id`, `userId`, `connectionId`, `scmUserId`, `scmUsername`, `accessTokenEncrypted`, `refreshTokenEncrypted`, `expiresAt`, `scopes[]` | FR-SCM-002 |
| **Project** | `id`, `teamId`, `name`（Team 内唯一）, `repositoryUrl`, `defaultBranch`, `connectionId`, `overrides{workspaceTemplateId?, workspaceTemplateParameters{}, workspaceClassId, ideId}`（模板两项 0.5.0）, `webhookId?` | `repositoryUrl`/`defaultBranch` 只在创建工作空间时复制到其 `source`；`overrides` 与 Project 级环境变量在工作空间每次启动时重新解析（0.3.9，FR-WS-024）。FR-SCM-003 |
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

#### 平台运维上下文（0.5.0）

| 实体 | 关键字段 | 说明 |
|---|---|---|
| **PlatformRecovery**（0.6.0 改为数据库世代记录，表 `db_identity`） | `systemIdentifier`, `timelineId`, `databaseOid`（最近一次确认的数据库身份）, `generation`（只增；0.7.2 提出、0.7.3 decided：跨时间线唯一，取 `GREATEST(+1, 数据库时钟毫秒数)`，OQ-096）, `changedAt`, `changeReason: IDENTITY_CHANGED\|POSITION_AHEAD\|EPOCH_REGRESSION\|DECLARED`, `heartbeatAt`, `restorePointEstimate?`, `lostWindowEstimate?`, `deletionNotBefore?`, `holdDeletions`；派生状态 `NORMAL\|RECONCILING`（SM-PlatformRecovery，由各 Shard 与 SnapshotStore 的已对账世代计算） | 单行平台级记录，归 db 模块（ADR-0030，取代 ADR-0022 决策 5 的四状态记录）；世代的递增只由连接建立时的身份检测、强证据与平台侧运维子命令执行；各范围的已对账世代分别归 runtime/storage（`shards.reconciled_generation`、`snapshot_stores.reconciled_generation`）。FR-ADM-009 |

## 3. 所有权与生命周期规则

| 规则 | 内容 | 关联 |
|---|---|---|
| OWN-01 | 每个 Workspace / Project / Snapshot / Volume / Team-scope EnvVar 恰好属于一个 Team；`teamId` 创建后不可变。 | FR-TEN-010, INV-TEN-003 |
| OWN-02 | Workspace 有一个 `ownerUserId`，必须是该 Team 的成员（或 platform-admin）；成员被移除时按 `memberRemovalPolicy` 处理。 | FR-TEN-002 |
| OWN-03 | Volume 的生命周期从属于 Workspace：Workspace 硬删除 → Volume 删除；Workspace 归档 → Volume 删除（先快照）。 | FR-STO-001/003 |
| OWN-04 | Snapshot 生命周期独立于 Workspace：Workspace 删除后 `retain: true` 的快照保留。 | FR-WS-004 |
| OWN-05 | WorkspaceInstance 从属于 Workspace，但历史实例作为审计/用量记录保留（终态实例不删除，仅归档到冷表，P2）。 | FR-OBS-005 |
| OWN-06 | Identity 从属于 User；每个非 `DEACTIVATED` 的 User 恰有一个 Identity，且来自其 realm（0.7.0，ADR-0037；原"至少保留一个"）；User 属于且只属于一个 realm，只有跨 realm 迁移（FR-IAM-016）能改变它，迁移不改变 User 的 ID 与其他归属。 | FR-IAM-003, FR-IAM-016 |
| OWN-07 | Cluster 为平台资源，不属于 Team；可通过 `boundTeamIds` 限定可调度到它的 Team（用户确认 OQ-008；0.3.8 写明：只是调度范围，不构成独占或隔离承诺）。 | FR-RT-004, OQ-008 |
| OWN-08 | WorkspaceClass / WorkspaceTemplate（0.5.0）/ IDE / IdentityProvider / SCMConnection / SnapshotStore 为平台级配置资源，由 platform-admin 管理（模板由不可委派的 `workspacetemplate.manage` 管理）。 | FR-ADM-002, FR-WS-025 |
| OWN-09 | 个人 Team（`kind: PERSONAL`）与其 User 同生命周期：User `DEACTIVATED` → 个人 Team `ARCHIVED`。 | FR-TEN-007 |
| OWN-10 | Team 树：每个 Team 最多一个父 Team；子 Team 从属于父 Team 的生命周期（父归档 → 子级联归档；父删除前子必须已删除）。Workspace/Project/Snapshot 归属于树中**任意层级**的 Team（不限叶子）[Assumption]，且仍只属于一个 Team（INV-TEN-003 不变）。 | FR-TEN-013/018, ADR-0010 |
| OWN-11 | Membership 只记录**直接**成员身份；继承成员身份是从祖先 Membership 推导的视图，不落表。 | FR-TEN-014/017 |
| OWN-12 | Quota/TeamSettings 按 Team 存储覆盖值；有效值沿树向上解析（child ?? parent ?? … ?? platform）；配额与设置共用同一继承模型（0.6.6，ADR-0034 补充 0.6.6）：上限类字段取 min、集合类字段求交、偏好类只继承，上级收紧后下级覆盖值保留但不生效。 | FR-TEN-015/019 |
| OWN-13 | Shard 从属于恰好一个 Cluster（平台资源，由 platform-admin 管理）；Cluster `DECOMMISSIONED` ⇒ 其全部 Shard `DECOMMISSIONED`；Workspace 在持有卷期间绑定其卷所在 Cluster 的一个 Shard，卷释放（归档/清除）或卷创建失败时解除绑定。Provider 在 Shard 作用域内创建的全部对象归该 Shard 所有，只能由该 Shard 的活跃 Agent 变更（INV-RT-010）；无主对象（`UNLABELED`/`UNOWNED`）不属于任何 Shard，只登记不自动删除。 | FR-NET-011, FR-RT-014, INV-WS-014, INV-RT-010 |
| OWN-14 | OrphanVolume 与 UnrecordedSnapshotObject（0.5.0）是平台级运维记录，由 storage 子系统拥有；其标签或对象键中的 Team/Workspace 引用仅作线索，不建立所有权——只有经管理员收养（FR-STO-009）才重新建立。 | FR-STO-008, FR-STO-009 |
| OWN-16 | TeamMove 由 tenancy 拥有、WorkspaceTransfer 由 workspace 拥有（0.4.0）：都是"待接收的转移"，从属于被转移的 Team 或工作空间；被转移对象删除（Team `DELETED`、工作空间 `DELETED`）时 `PENDING` 的记录置 `CANCELLED`；终态记录作为审计线索保留。 | FR-TEN-016, FR-WS-013 |
| OWN-17 | 实例作用域的凭据对象（K8s：Secret `idk-pull-*`、`idk-ws-*`）从属于该实例（创建时即带指向实例对象的所有者引用），随实例回收；实例终态时 Agent 立即删除（0.5.0，ADR-0024、ADR-0027；0.6.0 删除 `idk-sup-*`，ADR-0028）。Shard 的工作负载 CA 与 Agent 自身凭据从属于该 Shard 的 Agent，不随任何实例回收。 | NFR-SEC-010, INV-RT-007 |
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

- 用户 API、系统动作与管理操作（不活动、最长运行时长、用户挂起、Team 归档、停止超时归档、管理员归档、强制退役）都只经 `WorkspaceCommands` 修改 `desiredState` 与 `generation`（命令：`start` → `RUNNING`，`stop` → `STOPPED`（对已停止的工作空间纯幂等，0.3.9），`archive` → `ARCHIVED`（停止超时计时器、owner 的立即归档、管理员的 `ArchiveShardWorkspaces`/`RetryArchive`；只对已停止的工作空间，0.3.9），`cancelArchive` → `STOPPED`（取消待定归档并写 `archiveTimerResetAt`，0.3.9），`delete` → `DELETED`，`restore`（P1，T21）→ `STOPPED` 或 `ARCHIVED`，`updateSettings`（只在停止时，期望状态不变、`generation` +1，0.3.9）），每次 CAS 并 +1（0.3.6，ARCH-023；`archive` 0.3.7；`restore` 0.3.8，ARCH-060）。`start` 对 `phase ∈ {FAILED, ARCHIVED}` 的工作空间即使期望已是 `RUNNING` 也写一次（generation + 1），作为新的用户意图；协调器从失败回退的状态出发只在 `generation > observedGeneration` 时推进（0.3.8，ARCH-056）。
- 管理操作只写期望状态与 Shard/Cluster 自身的管理生命周期，从不直接设置 `phase`（0.3.7，用户裁决，ARCH-045）；Shard/Cluster 的排空只写其自身的管理生命周期，不写任何工作空间（0.3.9）。
- Workspace Controller 以 `desiredState` 与 Runtime 实际状态为输入，推进 `phase` 并写回 `observedGeneration`。
- 这是 ADR-0006（协调模型）的领域基础。

## 5. Condition 类型枚举（Workspace）

| type | 含义 |
|---|---|
| `AgentUnreachable` | 所绑定 Shard 的 Agent 失联（NFR-AVL-003；0.3.4 取代 `ClusterUnreachable`，ADR-0018 §8，术语待 OQ-048 确认） |
| `OwnershipConflict` | Provider 中存在该实例的对象但所有权标签与记录不符；不判 `InstanceLost`，待人工处置（INV-RT-010） |
| `Unreachable` | 主容器的主服务持续不健康但实例存在（0.5.0 改写：由 Supervisor 观察 `/health`，FR-WS-017） |
| `SupervisorUnavailable` | 0.5.0：Agent 无法连接实例的 Supervisor sidecar（崩溃重启中或凭据错误）；0.6.0 起为**警告级**：sidecar 是工作空间入口（ADR-0029），期间该工作空间的 IDE、端口、SSH 与 CLI 隧道不可用，持续超过 `unhealthyAfter` 时为 `Unreachable` 并暂停不活动计时；reason ∈ {`Restarting`, `IdentityMismatch`, `PortConflict`, `CertificateExpired`}（ADR-0029 决策 6、ADR-0028） |
| `NetworkPolicyNotEnforced` | 0.6.0：Shard 级 condition，NetworkPolicy 生效探测失败；Scheduler 不再向该 Shard 放置新工作空间（ADR-0029 决策 2） |
| `ContentInitConflict` | 0.5.0：内容初始化的目标目录已存在且不是平台上次失败留下的残留，未覆盖（ADR-0024 决策 4） |
| `ConfigChangePending` | 0.5.0：内容初始化后读到的仓库偏好（模板、class、IDE 或影响实例定义的参数）与本次运行不同，下次启动生效（FR-WS-011） |
| `WorkspaceTemplateDeprecated` | 0.5.0：所用模板已弃用，信息级（FR-WS-025） |
| `RecoveryReviewRequired` | 0.5.0：数据库恢复后发现指向该工作空间的无记录卷或快照对象，恢复点之后可能有更新的数据在别处；`start` 被拒，待管理员处置（ADR-0022 决策 6 R3/R4） |
| `StopUnconfirmed` / `DeleteUnconfirmed` | 停止或删除超时后仍无法确认实例对象已消失（节点分区、Agent 失联超限），停留在过渡态等待人工处置（0.3.6，state-machines §1.5） |
| `VolumeDetaching` | 复用卷的启动在等待上一个实例消失、卷分离（有界等待，`workspace.timeouts.volumeDetach`）；正常路径，不告警（0.3.8，REL-050） |
| `VolumeStillAttached` | 复用卷的启动在有界等待后仍无法确认上一个实例消失且卷已分离（或 Provider 无法确认），需人工处置并告警（0.3.6，REL-025；0.3.7 扩展到全部复用卷的启动；0.3.8 改为协调器在等待超时后才加，REL-050） |
| `SupervisorOutdated` | 运行中实例的 Supervisor 版本超出 Agent 的兼容窗口，下次启动即更新（0.3.6，NFR-OPS-005） |
| `RestoreFailed` | 从快照恢复失败，回到 `ARCHIVED`（T17） |
| `ConfigWarning` | `.idekube.yaml` 解析问题（FR-WS-011） |
| `InitTaskFailed` | init 任务非零退出 |
| `AutoStopped` | 被自动停止（reason: `Inactivity` / `MaxDuration` / `UserSuspended` / `TeamArchived` / `Unreachable` / `AdminArchive`（0.4.0：管理员的停止后归档）；0.3.9 删除 `ClusterDrain` / `ShardDrain`：排空不再停止工作空间） |
| `EndpointChanged` | 0.4.0（DQ-23，PR-053）：从归档恢复到与上次不同的 Shard 后访问地址已变（reason `RestoredToNewShard`，消息含新的 IDE 地址与 SSH 端点）；信息级，控制台列表、详情页与 CLI 显示，下一次从 `STOPPED` 启动时清除 |
| `ForcedStop` | 优雅停止超时后强制 |
| `ArchiveFailed` | 归档上传失败（含已失败次数；达到上限时 reason `RetryExhausted`，停止超时计时器不再为它写入归档意图，直到用户 `start` 或管理员 `RetryArchive` 清除，0.3.8/0.3.9） |
| `ArchivePending` | 已写入归档意图（`desiredState = ARCHIVED`）、尚未完成；reason ∈ {`StoppedTimeout`, `UserRequested`, `AdminRequested`, `AdminRetry`}（0.3.9 删除 `ShardDrain`），含预计时间，供控制台显示"即将归档"（0.3.8，PR-039）；0.4.0：管理员原因时控制台说明"平台管理员正在迁移此工作空间"，owner 不能取消 |
| `ArchiveUnavailable` | 所绑定 Cluster 没有快照能力或未配置 SnapshotStore，不写入归档意图（0.3.8，REL-053）；信息级，控制台不作为故障展示（0.3.9，PR-050） |
| `PurgeFailed` | 硬删除清理失败 |

`FAILED` 的 reason 0.5.0 增加 `VolumeLost`（恢复后对账确认卷在 Provider 中已不存在，SM-Workspace T28；之后的 `start` 须显式选择恢复来源）、`WorkspaceTemplateVersionWithdrawn` 不作为失败原因（启动在 API 被拒，`FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`）。
| `QuotaWarning` | 接近配额 |

## 6. 领域事件（摘要）

事件名采用 `<context>.<entity>.<verb>` 小写点分格式；完整 schema 在各子系统 interfaces.md。

| 事件 | 触发 |
|---|---|
| `iam.user.created` / `iam.user.status.changed` / `iam.user.realm_migrated`（0.7.0）/ `iam.session.revoked` / `iam.identity.status.changed` / `iam.directory.sync.completed` | IAM |
| `tenancy.team.created` / `tenancy.membership.changed` / `tenancy.role.changed` / `tenancy.role_binding.changed` / `tenancy.authz.changed`（0.3.6：授权相关事件闭集，ADR-0017 补充 §C；0.4.0 起只用于授权缓存失效，撤销条目在同一事务经 iam 的 `RevocationWriter` 写入）/ `tenancy.team.move.*`、`tenancy.team.moved`（0.4.0）/ `tenancy.quota.updated` | TEN |
| `workspace.created` / `workspace.phase.changed` / `workspace.deleted` / `workspace.port.exposed` / `workspace.transfer.*`（0.4.0）（0.3.9 删除 0.3.8 的 `workspace.drain.notified`：排空不再产生通知） | WS |
| `runtime.cluster.status.changed` / `runtime.instance.observed` / `runtime.shard.status.changed` / `runtime.shard.epoch_regression`（0.3.6）/ `runtime.orphan.detected` | RT |
| `storage.snapshot.status.changed` / `storage.volume.deleted` / `storage.orphan_volume.status.changed` | STO |
| `audit.event.recorded` | OBS |
| `workspace_template.created` / `updated` / `deprecated` / `undeprecated` / `deleted` / `version_published` / `version_withdrawn`（0.5.0；0.6.0 统一写法，PR-071；名称随 OQ-068） | WS |
| `platform.db.generation_changed`（0.6.0：身份、原因、恢复点与丢失窗口估计）/ `platform.recovery.reconciled` / `platform.recovery.hold` / `platform.recovery.released`（0.6.0 取代 `platform.recovery.status.changed`） | DB |

## 7. 相互矛盾的假设与解决

| 矛盾 | 解决 |
|---|---|
| A-009（个人 Team）与 FR-TEN-002（Team 可邀请成员） | 个人 Team `kind: PERSONAL` 禁止邀请；由 INV-TEN-005 保证 |
| NG-010（不跨集群迁移）与 FR-WS-006（归档后可在任意集群恢复） | 归档不是迁移：归档释放卷，恢复是新建卷；`lastClusterId` 仅作调度偏好 |
| FR-WS-005（RUNNING 时快照）与 NFR-AVL-006（数据持久性） | RUNNING 快照只保证文件系统级一致，文档明示；归档只在 STOPPED 执行 |
| 0.2.0 `Workspace.name` Team 内唯一 与 OQ-013 裁决（name 可任意编辑） | 0.3.0 取消唯一约束；寻址只用 `id`（FR-WS-022） |
| 0.2.0 `public` 端口（FR-NET-004）与 OQ-010 裁决（必须认证） | 0.3.0 删除 `public` 可见性与 `allowPublicPorts`（C-016, ADR-0012） |
| FR-STO-008（孤儿卷自动删除）与 NFR-AVL-006（数据持久性）、NFR-OPS-004（DB 从备份恢复） | 只删除"有证据应删除"的孤儿卷，晚于卷 ID 高水位的孤儿卷永不自动删除（INV-STO-005）。**0.5.0 更正**（issue #6，ADR-0027）：卷 ID 高水位会随恢复后新建的卷前移，`UNKNOWN_OLD` 并不能证明应删除；改为只有带墓碑记录的 `KNOWN_DELETED` 可自动删除，无记录的卷与快照对象一律保留（INV-STO-006） |
| 0.4.0 "工作空间机密只在 Agent/Supervisor 内存中"（NFR-SEC-010 (1)）与 idekube-container 自带服务需要以环境变量与文件读取凭据（`IDEKUBE_ACCESS_TOKEN`、git、SSH 公钥） | 0.5.0 所有者放宽（issue #2）：按类型经实例作用域的 Secret 以 `secretKeyRef` 或 tmpfs 文件提供，不进入 Pod 对象、ConfigMap、持久卷与快照（ADR-0024 决策 5） |
| C-003/NFR-SEC-004 的"非 root"基线与 idekube-container 入口必须以 root 运行 | 0.5.0：主容器为 PSS `baseline`（容器内 root、受限能力集、可用时 user namespace），平台组件仍为 `restricted`；残余风险写入 ADR-0023 决策 3 |
| FR-NET-013（浏览器隔离同时适用于 path 模式）与 path 模式同源 | 0.5.0：subdomain 模式以 Fetch Metadata/`Origin` 校验满足；path 模式无法满足，作为已知限制记录、不设确认门槛（0.6.3，OQ-073 decided，ADR-0026 补充 0.6.3） |
| `.idekube.yaml` 的 `image`/`workspaceClass`（需在实例创建前确定）与"仓库内容在克隆之后才可读" | 0.5.0：两阶段解析——影响实例定义的字段使用上一次缓存的仓库偏好（或 SCM 预读），本次读到的变化在下次启动生效（`ConfigChangePending`，ADR-0025 决策 4）；`image` 不再支持 |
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
| 0.3.8 "排空 → 通知 → 停止 → 排空归档"（含 `pinned` 的排空通知期与不可取消的排空归档）与用户裁决"归档和 shard 是无关的"（REL-061、ARCH-063、PR-051、DQ-15） | 0.3.9：删除排空归档及其通知、停止与时间字段；`DRAINING` 只表示不再接受新放置；归档只由停止超时、owner 的立即归档与管理员的显式操作写入；Shard 退役前由用户或管理员显式归档（FR-WS-006、FR-RT-015） |
| 0.3.8 "对已停止的工作空间执行 `stop` 即取消待定归档"与运维批量停止、系统停止也走 `stop`（PR-045、DQ-14） | 0.3.9（用户裁决）：取消待定归档改为独立 RPC 与权限（默认 `own`），`stop` 对已停止的工作空间纯幂等 |
| 0.3.8 只为 `repositoryUrl` 规定"只影响此后创建"，Project 的其他字段与工作空间自身设置的生效时机未定义（PR-047、DQ-16） | 0.3.9（用户裁决）：来源在创建时固定且不可变；其他设置只能在停止时修改，Project/Team 侧的修改在下次启动时生效（FR-WS-024） |
| 期望驱动的协调与"失败后回退到稳定态"：T17/T24 之后 `desiredState` 仍为 `RUNNING`，协调器会立即再次恢复（ARCH-056） | 0.3.8：从 `FAILED` 与失败回退形成的 `ARCHIVED` 出发的转换只在 `generation > observedGeneration` 时执行；失败回退的写回把 `observedGeneration` 推进到 `generation`（state-machines §1.4） |
| NFR-SEC-009"控制台会话永不发送到工作空间域"与没有任何校验阻止 `pathHost` 等于控制台主机或控制台主机落入 `*.<workspaceDomain>`（REL-049） | 0.3.8：入口与控制台主机不重叠由 Shard 写入与进程启动时校验，控制台会话 cookie 为 host-only 且带 `__Host-` 前缀，Gateway 转发前剥离平台 cookie 与凭据头（ADR-0021） |
| 0.3.9 "计划内退役依赖用户或管理员显式归档、owner 可取消管理员写入的待定归档、运行中与 `FAILED`/`DELETED` 持卷者没有迁出路径"与"退役必须能完成、不得诱导断开 Agent 再强制退役"（REL-070、PR-054） | 0.4.0（用户裁决 2）：`DRAINING` 下管理员可强制迁出——管理员归档不可由 owner 取消、运行中的先停止再归档、保留卷的 `FAILED` 可归档（T27）、`DELETED` 持卷者可提前清除；按 Shard 列出剩余工作空间与阻塞原因；强制退役只用于真正丢失（FR-RT-015，ADR-0018 补充 0.4.0） |
| 0.3.9 `UpdateWorkspaceSettings` 归 `workspace.update`（运维职能角色持有）与"运维不进入内容"、`workspace-operator` 不含 `envvar.*`（PR-052、REL-066） | 0.4.0（用户裁决 1）：拆出 `workspace.settings.update`，职能角色不持有；只有 owner 本人的固定取消待定归档 |
| 0.3.9 "每个 RPC 恰好一个权限"与需要两侧同意的 `MoveTeam`、以服务身份调用的 RPC（OQ-065、ARCH-076） | 0.4.0（用户裁决 5、6）：每个 RPC 恰好一个授权声明（用户 `permission` / 服务 `principal`）；需要两侧同意的操作拆为发送与接收两步（TeamMove、WorkspaceTransfer） |
| 0.3.9 "`stop` 对已停止者纯幂等"与重试耗尽、强制退役仍经 `Stop` 清回期望（REL-067） | 0.4.0：系统路径改经 `CancelArchive`（`CancelReason` 增加 `RetryExhausted`、`ShardLost`、`ClusterLost`），命令 × 状态矩阵写入 workspace spec §10 |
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
- OQ-014（decided，0.6.2）：`WorkspaceInstance` 历史保留 1 年，超过者由 controller 定期清理（ADR-0034 决策 1）。
- OQ-040（decided，0.6.2）：platform-admin 可把 `primaryEmail` 改为任意邮箱；`primaryEmailVerified` 按 FR-IAM-015 派生（等于某个已验证 Identity 的邮箱才为已验证），修改不改变任何 Identity 的邮箱（0.6.3，PR-075）；OQ-083（decided，0.6.4）：不提供邮箱验证流程，已验证状态只来自身份源（FR-IAM-015）。0.6.6（所有者 2026-10-18）：三级判定（管理员 `primaryEmailTrust` > 全局 `emailVerifiedPolicy` > IdP 声明），备用邮箱只预留（ADR-0017 补充 0.6.6）。
- OQ-053：**CRD 部分已裁决（decided，所有者 issue #5，0.5.0）**——不使用任何 CRD，PostgreSQL 为唯一事实来源（ADR-0022）；RPO/RTO 与复制要求移至 OQ-066，恢复期间的可用性策略为 OQ-067。
- OQ-068（decided，0.6.2）：英文正式名 WorkspaceTemplate（改名清单见 ADR-0025 补充 0.6.3）。OQ-069（decided，0.6.2）：只写 slug 为 LATEST（原样保存、每次启动跟随最新 `ACTIVE`，可跨主版本），工作空间不降级。OQ-077（decided）：不允许 Team 级模板。
- OQ-067（decided，0.6.3）：数据库世代变更后，受影响 Shard 完成对账前拒绝新建、启动与恢复（ADR-0036）。OQ-073（decided，0.6.3）：path 模式保留，无工作空间之间的浏览器隔离，不设确认门槛。
