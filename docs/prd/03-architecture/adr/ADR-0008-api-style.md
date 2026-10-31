# ADR-0008：API 风格

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：首个发布之前直接删除被取代的契约；0.4.0 补充：按作用域拆分的 RPC 命名规则；**0.7.1 补充**：决策 3 中"`FAILED_PRECONDITION` → 409"superseded（所有者 2026-10-31 批准：采用标准映射，客户端按 reason 区分）、code/reason 对照表（其中第 7 条 proposed，OQ-095）、注解名称 `(idekube.audit_action)`/`(idekube.service_authz)`；**0.7.2 补充**：第 7 条 decided（OQ-095，所有者 2026-10-31 批准）、幂等键按主体分命名空间且不得含 `/`、提交结果未知返回 `UNAVAILABLE`（所有者已批准的修复）、幂等指纹含机密字段（0.7.3 decided，OQ-099，所有者 2026-10-31 批准） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-ADM-004, FR-ADM-005, FR-WS-010, FR-OBS-006, NFR-PERF-003 |

## 背景

需要为 Web 控制台、CLI、第三方集成、内部组件（Gateway、Agent）和插件提供 API。需决定协议与定义语言，避免维护两套 API。

## 备选方案

| 方案 | 评估 |
|---|---|
| A1 纯 REST（OpenAPI 手写） | 浏览器友好；但内部流式接口（Agent 双向流、状态订阅）REST 表达差；两套定义（REST + gRPC）易漂移 |
| A2 纯 gRPC（+ grpc-web 代理） | 内部优秀；浏览器需 Envoy 代理；第三方集成（curl）体验差 |
| A3（选定）protobuf 定义一切；公共 API 使用 **Connect 协议**（同一 handler 同时支持 gRPC、gRPC-Web、HTTP/1.1 + JSON）；由 proto 生成 OpenAPI 文档；内部与插件使用标准 gRPC | 单一定义；浏览器直接 JSON 调用；CLI 用生成客户端；流式用 server-streaming（SSE 兼容桥接） |
| A4 GraphQL | 控制台友好；但不适合内部流式与插件接口；查询复杂度治理成本高 |

## 决策

1. **A3**。所有 API 以 `proto/idekube/<module>/v1/*.proto` 定义；公共 API 以 Connect 暴露在 `/api/...`（同时提供 `/api/v1/...` 的 REST 风格路径别名用于文档与 curl，通过 `google.api.http` 注解生成）。
2. 版本化：包级 `v1`；破坏性变更 → `v2` 并行；字段只增不删（标记 `deprecated`）。
3. 错误模型：gRPC status code + `ErrorDetail{reason: "QUOTA_EXCEEDED", domain: "idekube", metadata{}}`；HTTP 映射标准（`ALREADY_EXISTS` → 409、`PERMISSION_DENIED` → 403、`FAILED_PRECONDITION` → 409 带 reason）。
4. 流式：`WatchWorkspace`（server-streaming）供 CLI；浏览器通过 Connect 的 fetch streaming 或 `/api/v1/workspaces/{id}/events` SSE 桥接。
5. 分页：统一 `pageSize` + `pageToken`（opaque cursor）；列表默认按 `createdAt desc`。
6. 幂等：写 RPC 支持 `Idempotency-Key` 头（24 h）。
7. 鉴权：`Authorization: Bearer <PAT|access>` 或 Cookie；每个 RPC 以 proto option `(idekube.authz).permission = "workspace.create"` 声明权限，由中间件执行（ADR-0009）。

## 后果

- 正面：一套定义生成服务端、Go/TS 客户端、OpenAPI；内部与公共 API 技术栈一致。
- 负面：REST 路径风格受 proto 注解约束，不如手写 REST 自由；团队需熟悉 Connect。

## 补充（0.3.6）：首个发布之前的契约清理

上游：评审发现 ARCH-040；仓库 `AGENTS.md`（"FIXME: as we are developing the v1 now, breaking changes are allowed"；"Remove dead code and stale tests instead of preserving dead contracts"）。

- 决策 2 的"字段只增不删（标记 `deprecated`）"自**首个带 tag 的发布**起生效。在此之前，被取代的字段、RPC 与枚举值直接删除，不保留 `deprecated` 项，以免把从未被使用过的契约带进生成代码、OpenAPI 与 TS 客户端。
- 据此清理（0.3.6）：runtime interfaces 中的 `ClusterConfig`、`RegisterResponse.config`、`ShardTunnelConfig`、`RotateAgentCredential`、`RegenerateRegistrationToken`、`Capabilities.namespace_strategies`、`IsolationSpec.namespace_strategy`、`CreateInstanceRequest.team_slug`、`CreateVolumeRequest.team_slug`、`Hello.local_config_digest`、`ShardConfig.provider_config_digest`。
- 首个发布之后，破坏性变更仍按决策 2 走并行的 `v2`。

## 补充（0.4.0）：按作用域拆分的 RPC 命名

上游：用户 2026-10-19 裁决 7；评审发现 ARCH-078（`reviews/2026-10-19-architecture-v0.3.9.md`）。本补充只追加。

1. **规则**：同一资源按作用域拆分出的多个 RPC 一律命名为 `<Verb><Scope><Noun>`，`Scope ∈ {My, Team, Platform}`——`My` 指只作用于调用者本人，`Team` 指以请求中的 Team 为作用域，`Platform` 指不限 Team 的平台作用域。只有单一作用域的 RPC 不加限定词（如 `GetTeam`、`CreateChildTeam`、`SendTeam`）。同一概念的缩写只有一种大小写：`IDE`、`SSH`、`PAT`、`URL` 等首字母缩写在 RPC、消息与字段的 Go/TS 名中全部大写（`ListIDERules`），不写作 `Ide`。
2. **据此改名**（首个 tag 之前，按 0.3.6 补充直接替换、不保留旧名）：`QueryAuditEvents`/`ExportAuditEvents`/`GetAuditEvent` → `QueryTeamAuditEvents`/`ExportTeamAuditEvents`/`GetTeamAuditEvent`；`ExportUsage` → `ExportTeamUsage`；`ListUserEnvVars`/`SetUserEnvVar`/`DeleteUserEnvVar` → `ListMyEnvVars`/`SetMyEnvVar`/`DeleteMyEnvVar`；`ListTeams` → `ListMyTeams`；`ListAllTeams` → `ListPlatformTeams`；`CreateRootTeam` → `CreateMyRootTeam`；`AdminCreateRootTeam` → `CreatePlatformRootTeam`；`GetEffectiveRole` → `GetTeamEffectiveRole`；`ListIdeRules`/`UpsertIdeRule`/`DeleteIdeRule`/`TestIdeRule` → `ListIDERules`/`UpsertIDERule`/`DeleteIDERule`/`TestIDERule`。两个根 Team RPC 使用各自的请求消息（不含 `parent_team_id`）。已删除 `TransferWorkspace` 与 `MoveTeam`（由发送与接收两步取代，ADR-0017 补充 0.4.0 第 3 条）。
3. **常设检查**（traceability §6）：按作用域拆分的 RPC 名符合本规则；proto 中不出现 `Ide[A-Z]`；旧名只出现在变更记录与删除说明中。

需同步的工件：tenancy/workspace/observability interfaces、FR-TEN-020、AC、implementation-plan、traceability §6。

## 补充（0.7.1）：错误码的 HTTP 映射更正、code/reason 对照表与注解名称

上游：MS-00 实现中发现的冲突，所有者 2026-10-31 裁决（变更请求 A1、A7）。本补充只追加。所有者 2026-10-31 批准的是：第 1 条、第 2 条的四条选码规则、第 3 条、"业务错误写作 `CODE/REASON`、不写 HTTP 码"（第 4 条首句）、第 5 条（按实现）与第 8 条。作者按批准的规则补充的是：第 2 条中其余 gRPC 码的用法、第 4 条中保留 HTTP 状态码的端点范围与第 6 条的逐项归类；其中需要取舍的归类列在第 7 条，为 proposed（OQ-095）。

1. **HTTP 映射**（所有者 2026-10-31 批准）：决策 3 中"`FAILED_PRECONDITION` → 409 带 reason"superseded。Connect 协议与 REST 别名（vanguard，采用 `google.api.http` 的映射）都使用标准映射：`FAILED_PRECONDITION` → 400，409 只对应 `ALREADY_EXISTS` 与 `ABORTED`。Connect 的状态码由协议固定，平台不做任何自定义状态码改写；客户端按 `ErrorDetail.reason` 区分业务错误。
2. **选码规则**（所有者 2026-10-31 批准）：重读后可重试 → `ABORTED`；等待状态自行恢复 → `UNAVAILABLE`；需要有人改变状态 → `FAILED_PRECONDITION`；已存在 → `ALREADY_EXISTS`。其余按 gRPC 状态码的定义：请求本身需要修改 → `INVALID_ARGUMENT`；调用者没有权限 → `PERMISSION_DENIED`；未认证 → `UNAUTHENTICATED`；对象不存在 → `NOT_FOUND`；数据损坏 → `DATA_LOSS`；限流或队列满 → `RESOURCE_EXHAUSTED`。
3. **乐观锁冲突**（所有者 2026-10-31 批准）：`generation` 乐观锁的 CAS 失败（此前写作"409 CONFLICT"）改用 `ABORTED`（409，含义是"重读后重试"）；它没有领域原因，reason 与其他无领域原因的错误一样取码名 `ABORTED`（`internal/apiserver/errors.go`：`db.ErrConflict`、死锁与序列化失败都映射为 `ABORTED/ABORTED`，会话超时映射为 `UNAVAILABLE/UNAVAILABLE`）。
4. **写法**：PRD 中 RPC 的业务错误一律写作 `CODE/REASON`（如 `FAILED_PRECONDITION/WORKSPACE_NOT_STOPPED`），不写 HTTP 状态码；断言错误的验收标准断言 code 与 reason。只有不是 Connect RPC 的 HTTP 端点保留 HTTP 状态码：Gateway 数据面（gateway interfaces §6 的错误页与 Supervisor 工作空间入口）、`/auth/*` 浏览器端点（登录、回调与 `/auth/workspace-access`，如 JIT 首登的 `403 IAM_USERNAME_UNRESOLVABLE`、`409 IAM_PRIMARY_EMAIL_TAKEN`）、健康端点与 SCM webhook 接收端点。既有文本中 RPC 的通用认证与授权失败写作 401/403 之处，等价于 `UNAUTHENTICATED`/`PERMISSION_DENIED`（映射不变），新文本写 gRPC 码。
5. **已实现、须保持一致的 reason**（`internal/apiserver`）：`ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`（同一幂等键用于不同请求）、`FAILED_PRECONDITION/IDEMPOTENCY_RESPONSE_NOT_STORED`（响应含机密因而不缓存，以同一键重放时返回）、`PERMISSION_DENIED/SHARD_MISMATCH`、调用者本人被挂起、注销或 PAT scope 不足时的 `PERMISSION_DENIED/IAM_USER_SUSPENDED`、`PERMISSION_DENIED/IAM_USER_DEACTIVATED`、`PERMISSION_DENIED/IAM_SCOPE_INSUFFICIENT`；`Idempotency-Key` 头重复或格式不合法为 `INVALID_ARGUMENT/INVALID_ARGUMENT`。
6. **code/reason 对照表**（各子系统 interfaces 的错误码小节只列 reason，code 以本表为准；表中未列的新 reason 按第 2 条归类并补入本表）：

| 子系统 | code | reason |
|---|---|---|
| workspace | `FAILED_PRECONDITION` | `WORKSPACE_TEMPLATE_REQUIRED`、`WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE`、`WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`、`WORKSPACE_TEMPLATE_VERSION_UNAVAILABLE`、`WORKSPACE_TEMPLATE_VERSION_DOWNGRADE`、`WORKSPACE_TEMPLATE_FIX_REQUIRED`、`WORKSPACE_TEMPLATE_PUBLISH_CONFIRMATION_REQUIRED`、`WORKSPACE_TEMPLATE_IN_USE`、`RECOVERY_REVIEW_REQUIRED`、`RECOVERY_SOURCE_REQUIRED`、`RESTORE_SOURCE_UNAVAILABLE`、`RESTORE_WINDOW_EXPIRED`、`VOLUME_STILL_ATTACHED`、`QUOTA_EXCEEDED`、`NO_CLUSTER_AVAILABLE`、`TEAM_ARCHIVED`、`WORKSPACE_NOT_STOPPED`、`ARCHIVE_UNAVAILABLE`、`NO_PENDING_ARCHIVE`、`ADMIN_ARCHIVE_PENDING`、`SHARD_NOT_DRAINING`、`WORKSPACE_CLASS_NOT_SUPPORTED`、`WORKSPACE_CLASS_IN_USE`、`PINNED_LIMIT_EXCEEDED`、`WORKSPACE_TRANSFER_PENDING`、`WORKSPACE_TRANSFER_NOT_PENDING`、`WORKSPACE_TRANSFER_EXPIRED`、`WORKSPACE_TRANSFER_STALE`、`WORKSPACE_TRANSFER_RECIPIENT_INVALID` |
| workspace | `UNAVAILABLE` | `WORKSPACE_BUSY`、`AGENT_UNAVAILABLE`、`SHARD_RECONCILING`、`MAINTENANCE_MODE` |
| workspace | `INVALID_ARGUMENT` | `WORKSPACE_TEMPLATE_NOT_ALLOWED`、`WORKSPACE_TEMPLATE_DEPRECATED`、`WORKSPACE_TEMPLATE_VERSION_NOT_INCREASING`、`WORKSPACE_TEMPLATE_SERVICES_MISMATCH`、`WORKSPACE_TEMPLATE_IMAGE_TAG_NOT_PINNED`、`WORKSPACE_TEMPLATE_IMAGE_NOT_CONFORMANT`、`SECURITY_PROFILE_UNSUPPORTED`、`IDE_NOT_SUPPORTED_BY_TEMPLATE`、`IDE_NOT_AVAILABLE`、`SSH_HOST_KEY_INVALID`、`PORT_RESERVED`、`WORKSPACE_CLASS_NOT_ALLOWED`、`WORKSPACE_CLASS_DEPRECATED`、`ENV_VAR_NAME_RESTRICTED`、`PURGE_CONFIRMATION_REQUIRED` |
| workspace | 其他 | `NOT_FOUND/WORKSPACE_NOT_FOUND`；`PERMISSION_DENIED/WORKSPACE_TRANSFER_NOT_RECIPIENT`；`generation` 冲突 `ABORTED/ABORTED`；`HOME_NOT_REINITIALIZED` 是警告，不是错误 |
| tenancy | `FAILED_PRECONDITION` | `TEAM_MOVE_PENDING`、`TEAM_MOVE_NOT_PENDING`、`TEAM_MOVE_EXPIRED`、`TEAM_MOVE_STALE`、`SETTING_CONFIRMATION_REQUIRED`、`TEAM_CREATION_DISABLED`、`TEAM_NOT_ARCHIVED`、`TEAM_HAS_CHILDREN`、`PARENT_TEAM_NOT_ACTIVE`、`PERSONAL_TEAM_NO_CHILDREN`、`PERSONAL_TEAM_IMMUTABLE`、`LAST_OWNER`、`MEMBER_NOT_DIRECT`、`MEMBERSHIP_MANAGED_BY_IDP`、`MEMBERSHIP_REQUIRED`、`INVITATION_EXPIRED`、`ROLE_IN_USE`、`ROLE_BUILTIN_IMMUTABLE`、`CUSTOM_ROLE_LIMIT_EXCEEDED`、`ROLE_BINDING_MANAGED_BY_IDP`、`LAST_PLATFORM_ADMIN`、`QUOTA_EXCEEDED` |
| tenancy | `INVALID_ARGUMENT` | `TEAM_SLUG_RESERVED`、`TEAM_DEPTH_EXCEEDED`、`TEAM_CYCLE`、`ROLE_NOT_ASSIGNABLE`、`ROLE_SCOPE_MISMATCH`、`PERMISSION_NOT_DELEGABLE`、`QUOTA_EXCEEDS_PLATFORM_LIMIT`、`QUOTA_EXCEEDS_PARENT_LIMIT`、`SETTING_EXCEEDS_PLATFORM_LIMIT`、`SETTING_EXCEEDS_PARENT_LIMIT`、`SETTING_NOT_SUBSET_OF_PARENT`、`SETTING_CLUSTER_NOT_AVAILABLE`、`WORKSPACE_CLASS_NOT_ALLOWED` |
| tenancy | 其他 | `ALREADY_EXISTS/TEAM_SLUG_TAKEN`、`ALREADY_EXISTS/MEMBER_ALREADY_EXISTS`；`PERMISSION_DENIED/ROLE_ESCALATION_DENIED`、`PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR`、`PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR` |
| identity（RPC） | `FAILED_PRECONDITION` | `IAM_LOCAL_PROVIDER_DISABLED`、`IAM_PLATFORM_ROLE_MAPPING_DISABLED`、`IAM_DIRECTORY_SYNC_UNSUPPORTED`、`IAM_DIRECTORY_SYNC_IN_PROGRESS`、`IAM_REALM_NOT_EMPTY`、`IAM_REALM_MIGRATION_SELF`、`IAM_REALM_MIGRATION_SAME_REALM`、`IAM_IDENTITY_DISABLED`、`IAM_USER_DEACTIVATED`（作为操作目标，如 `MigrateUserRealm`）、`LAST_OWNER`、`LAST_PLATFORM_ADMIN` |
| identity（RPC） | 其他 | `ALREADY_EXISTS/IAM_USERNAME_TAKEN`、`ALREADY_EXISTS/IAM_PRIMARY_EMAIL_TAKEN`、`ALREADY_EXISTS/IAM_REALM_SLUG_TAKEN`、`ALREADY_EXISTS/IAM_REALM_MIGRATION_IDENTITY_TAKEN`；`INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`；`NOT_FOUND/IAM_REALM_NOT_FOUND`；`UNAUTHENTICATED/IAM_TOKEN_EXPIRED`、`UNAUTHENTICATED/IAM_TOKEN_REVOKED`；`UNAVAILABLE/IAM_PROVIDER_UNAVAILABLE`；调用者本人的 `PERMISSION_DENIED/IAM_USER_SUSPENDED`、`PERMISSION_DENIED/IAM_USER_DEACTIVATED`、`PERMISSION_DENIED/IAM_SCOPE_INSUFFICIENT`、`PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR` |
| identity（`/auth/*` HTTP） | HTTP 状态码 | `IAM_SIGNUP_NOT_ALLOWED`、`IAM_EMAIL_DOMAIN_NOT_ALLOWED`、`IAM_USERNAME_UNRESOLVABLE`、`IAM_PRIMARY_EMAIL_TAKEN`（JIT 首登）、`IAM_USER_SUSPENDED`、`IAM_USER_DEACTIVATED`、`IAM_INVALID_CREDENTIALS`、`IAM_ACCOUNT_LOCKED`（状态码见 identity spec 与 data-flow §1） |
| runtime（`ClusterService`） | `ALREADY_EXISTS` / `FAILED_PRECONDITION` / `INVALID_ARGUMENT` | `SCOPE_TAKEN`、`SHARD_DOMAIN_TAKEN` / `SHARD_LIMIT_EXCEEDED`、`SHARD_IN_USE`、`LAST_SHARD`、`SHARD_HAS_ORPHANS`、`FORCE_DECOMMISSION_NOT_ALLOWED`、`SCOPE_UNSUPPORTED`（`CreateShard`）/ `SHARD_HOST_CONFLICTS_CONSOLE`、`SCOPE_UNSUPPORTED`（`RuntimeProvider.Configure`） |
| runtime（Agent 与 Supervisor 协议） | 维持 runtime interfaces §2/§3 的现有写法 | `FAILED_PRECONDITION/STALE_CREDENTIAL_GENERATION`、`EPOCH_OUT_OF_RANGE`、`INCOMPATIBLE_PROTOCOL`、`LEASE_HELD_BY_OTHER_AGENT`、`STALE_EPOCH`、`CONFIG_DRIFT`、`SESSION_SUPERSEDED`；`PERMISSION_DENIED/SHARD_MISMATCH`；`RESOURCE_EXHAUSTED`（命令队列满） |
| gateway（`GatewayService`） | — | `UNAVAILABLE/NOT_LEADER`（Agent 中继的备用）、`FAILED_PRECONDITION/REAPPLY_WINDOW_CLOSED`；数据面错误页为 HTTP 状态码（gateway interfaces §6） |
| storage | `FAILED_PRECONDITION` | `SNAPSHOT_IN_PROGRESS`、`SNAPSHOT_NOT_READY`、`SNAPSHOT_EXPIRED`、`STORE_NOT_ACCESSIBLE_FROM_CLUSTER`、`VOLUME_IN_USE`、`QUOTA_EXCEEDED`、`ORPHAN_NOT_ELIGIBLE`、`ADOPTION_PRECONDITION_FAILED`、`TEAM_NOT_ACTIVE`、`HOLD_DELETIONS_ACTIVE`、`ORPHAN_GC_PAUSED` |
| storage | 其他 | `UNAVAILABLE/STORE_UNAVAILABLE`；`ABORTED/ORPHAN_STATE_CHANGED`；`INVALID_ARGUMENT/ORPHAN_CONFIRMATION_REQUIRED`；`DATA_LOSS/CHECKSUM_MISMATCH`；`LIST_INCOMPLETE` 只在内部使用 |
| scm | — | `INVALID_ARGUMENT/INVALID_CONTEXT_URL`；`FAILED_PRECONDITION/SCM_AUTHORIZATION_REQUIRED`、`FAILED_PRECONDITION/SCM_CONNECTION_DISABLED`；`PERMISSION_DENIED/SCM_ACCESS_DENIED`；`NOT_FOUND/SCM_REPOSITORY_NOT_FOUND`；`UNAVAILABLE/SCM_UNAVAILABLE`；`ALREADY_EXISTS/PROJECT_NAME_TAKEN`；`WEBHOOK_SIGNATURE_INVALID` 在 webhook 接收端点（HTTP） |
| observability | — | `INVALID_ARGUMENT/AUDIT_QUERY_RANGE_TOO_LARGE`、`INVALID_ARGUMENT/NOTIFICATION_CHANNEL_NOT_ALLOWED`；`FAILED_PRECONDITION/EXPORT_IN_PROGRESS`、`FAILED_PRECONDITION/NOTIFICATION_CHANNEL_UNAVAILABLE`；`AUDIT_UNAVAILABLE` 是 Gateway 数据面的 HTTP 503 |
| plugin-framework | — | 调用期：`DEADLINE_EXCEEDED/PLUGIN_TIMEOUT`、`UNAVAILABLE/PLUGIN_CIRCUIT_OPEN`、`UNAVAILABLE/PLUGIN_UNAVAILABLE`；`PLUGIN_INCOMPATIBLE`、`PLUGIN_CONFIG_INVALID`、`PLUGIN_EXTENSION_POINT_UNKNOWN`、`PLUGIN_CARDINALITY_VIOLATION`、`PLUGIN_NOT_REGISTERED`、`PLUGIN_DUPLICATE`、`PLUGIN_POINT_SEALED` 是启动与配置校验错误，不经 RPC 返回 |

7. **规则之外需要取舍的归类**（proposed，OQ-095，所有者确认前按此实现）：
   - 用量与数量上限（`QUOTA_EXCEEDED`、`PINNED_LIMIT_EXCEEDED`、`CUSTOM_ROLE_LIMIT_EXCEEDED`、`SHARD_LIMIT_EXCEEDED`）取 `FAILED_PRECONDITION`，不取 gRPC 定义中提到配额的 `RESOURCE_EXHAUSTED`：后者映射为 429，常见 HTTP 客户端会自动重试，而这些上限要等有人释放资源或调整配额；`RESOURCE_EXHAUSTED` 只用于限流与队列满。
   - `WORKSPACE_BUSY`（过渡态完成后即可重试）与 `MAINTENANCE_MODE`（计划内维护结束后即可重试）取 `UNAVAILABLE`（503）。
   - `VOLUME_STILL_ATTACHED` 与 `NO_CLUSTER_AVAILABLE` 取 `FAILED_PRECONDITION`：前者通常需要按 runbook 处置节点分区，后者可能只是暂时没有已连接的 Agent，但多数情形需要管理员调整 Cluster 绑定或容量。
   - `*_IN_PROGRESS`（`SNAPSHOT_IN_PROGRESS`、`EXPORT_IN_PROGRESS`、`IAM_DIRECTORY_SYNC_IN_PROGRESS`）取 `FAILED_PRECONDITION`：请求的工作已在进行，客户端不应自动重试。
   - `PERSONAL_TEAM_NO_CHILDREN` 由 0.7.0 文本中的 403 改为 `FAILED_PRECONDITION`（它不是调用者的权限问题，任何人都不能在个人 Team 下建子 Team）。
8. **注解名称**（所有者 2026-10-31 批准，变更请求 A7；定义见 `proto/idekube/annotations.proto`）：protobuf 不允许两个扩展同名 `idekube.authz`，`idekube.audit` 又与包 `idekube.audit.v1` 冲突，因此：
   - 方法级授权：`option (idekube.authz).permission = "workspace.start";`（51101，不变）；
   - 方法级审计动作：`option (idekube.audit_action) = "workspace.start";`（51102，string；未声明时由方法名推导，observability interfaces §3）；
   - service 级授权：`option (idekube.service_authz).principal = AGENT;`（51103），取值 ∈ {`GATEWAY`, `AGENT`, `AGENT_REGISTRATION`, `SHARD_AGENT`, `WORKLOAD`}（`GATEWAY_UPSTREAM` 已按 ADR-0035 删除）；
   - 机密字段：`[(idekube.secret) = true]`（51104）。
   决策 7 与 ADR-0017 补充 0.4.0 第 1 条中的 `(idekube.authz).principal` 按此读取。
9. 早于本补充的 ADR 正文中的 `409 <REASON>`、`503 SHARD_RECONCILING` 等写法不改写（ADR 只追加），按第 6 条的对照表读取。

需同步的工件：README §7（授权声明）；FR-TEN-020 说明（授权声明的写法）；state-machines、invariants、domain-model、data-flow、FR、UC、NFR、workspace/tenancy/storage/runtime spec、workspace interfaces、AC、FS、milestones 中的错误写法；gateway/runtime interfaces 的 service 级授权注释；architecture §9 错误码行；implementation-plan T-BASE-08；traceability §5.21。

## 补充（0.7.2）：错误归类 decided、幂等键的命名空间、提交结果未知与幂等指纹含机密字段

上游：所有者 2026-10-31 裁决与 MS-00 审查修复（变更请求 0.7.2 A5、B4、C）。本补充只追加。第 1~3、5 条为所有者批准的裁决或修复（修复任务 F2/F3 已实现），第 4 条为作者补的设计（proposed，OQ-099）。

1. **补充 0.7.1 第 7 条 decided**（OQ-095，所有者 2026-10-31 批准）：上限类取 `FAILED_PRECONDITION`、`WORKSPACE_BUSY` 与 `MAINTENANCE_MODE` 取 `UNAVAILABLE`、`VOLUME_STILL_ATTACHED`/`NO_CLUSTER_AVAILABLE`/`*_IN_PROGRESS` 取 `FAILED_PRECONDITION`、`PERSONAL_TEAM_NO_CHILDREN` 取 `FAILED_PRECONDITION`。
2. **幂等键的命名空间**（所有者已批准的修复，迁移 000006）：`idempotency_keys` 的主键为 `(principal_id, key)`，一个主体不能抢先占用另一个主体的键；决策 6 的"同一键"指同一主体的同一键，`ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`（补充 0.7.1 第 5 条）只在同一主体内触发，不同主体使用同一个键是两条独立的记录。客户端提供的 `Idempotency-Key` 不得包含 `/`：批量 RPC 的子记录以 `<key>/<itemId>` 记录（db spec §4.6、ADR-0038），含 `/` 的键返回 `INVALID_ARGUMENT/INVALID_ARGUMENT`（与格式不合法同一 reason，补充 0.7.1 第 5 条）。
3. **提交结果未知**（所有者已批准的修复）：`db.DB.InTx` 以 `context.WithoutCancel` 提交，上限为 `db.session.statementTimeout`（为 0 时不设上限），客户端在 COMMIT 期间断开不会取消提交。除非确定提交没有生效（没有发出、服务端以 ERROR 应答、pgx 报 `ErrTxCommitRollback`/`ErrTxClosed`），提交失败一律包装为 `db.ErrCommitOutcomeUnknown`；服务端以 FATAL 应答也算结果未知（等待同步复制时被终止的后端在本地已经提交）。结果未知时返回 `UNAVAILABLE/UNAVAILABLE`（可重试；以同一 `Idempotency-Key` 重试即得到确定结果）并记 WARN 日志，**不**记 FAILURE 审计：事务可能已经提交，它的 SUCCESS 审计行随之提交。
4. **幂等指纹含机密字段**（0.7.2 proposed；0.7.3 decided，OQ-099；MS-01 第一个携带机密的写 RPC——设置密码类，T-IAM-04/T-IAM-08——之前实现，T-BASE-15b）：
   - **问题**：MS-00 的指纹是"清除 `(idekube.secret)` 字段后的确定性编码"的 SHA-256（`internal/apiserver/secrets.go`），目的是不把低熵机密（密码）的可猜测哈希存进 `idempotency_keys`。代价是同一键带着不同的机密重试（如第一次设置密码的响应丢失，用户换了一个新密码再提交）被判为同一请求，中间件直接重放第一次的结果，处理器不执行，用户以为新密码已生效。
   - **决策**：指纹 = `<指纹密钥 ID> ‖ HMAC-SHA256(指纹密钥, 完整请求（含机密字段）的确定性编码)`。db 仍按字节比较（`db.IdempotencyStore.Begin` 的语义不变）；机密不同即指纹不同，返回 `ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`。
   - **密钥来源**：KEK 不离开 KeyProvider，"由 KEK 派生"的实现形式是"由 KEK 包装"：指纹密钥是 KeyProvider `GenerateDataKey` 返回的 32 字节数据密钥，DB 中只保存加密后的 `key_enc`（表 `idempotency_fingerprint_keys`，至多一行，db spec §3），明文只在 server 进程内存中。第一个需要它的 server 副本生成并以 `INSERT … ON CONFLICT DO NOTHING` 写入，其余副本读取同一行。每个带 `Idempotency-Key` 的写 RPC 在自己的事务中读取当前密钥行（单行表），解密结果按密钥 ID 缓存在进程内存，因此轮换立即对全部副本生效。
   - **轮换**：只由平台侧运维子命令 `idekube-platform admin keys rotate`（与签名密钥同一条应急命令，写 L0）替换密钥行，旧密钥随即不可用。轮换前 `db.idempotency.ttl`（24 h）内的记录带旧密钥 ID，以同一键重试会被判为不同请求，返回 `ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`，客户端换新键重试；轮换只在疑似泄露时进行，这一代价可以接受。KEK 轮换（KeyProvider `Rotate`）不需要更换指纹密钥（`Decrypt` 接受旧 KEK 版本）；停用某个旧 KEK 版本之前先执行一次 `admin keys rotate`。
   - **失效**：KeyProvider 不可用、而进程内尚无当前密钥时，带 `Idempotency-Key` 的写 RPC 返回 `UNAVAILABLE/UNAVAILABLE`（可重试）；不带该头的写 RPC 不受影响。
   - **安全性**：只读到数据库（含备份与 WAL 归档）的人没有指纹密钥，无法对低熵机密做离线字典攻击；机密明文与可猜测的机密哈希都不进入任何持久化数据（INV-OBS-007 不变）。
   - **备选**：(a) 机密字段加盐哈希——盐与哈希同存，低熵机密仍可离线猜测；(b) 在记录中保存以信封加密的机密摘要、重放时解密比较——每次写入多一次 KeyProvider 调用，比较也只能移到 `internal/apiserver`（`Begin` 的语义要改）；(c) 含机密字段的请求不支持重放——同一键的网络重试会失败或重复执行，违反决策 6。
   - 需新增的配置键：无。
5. **映射错误的日志**（所有者已批准的修复）：中间件把非 Connect/gRPC 状态的错误映射为对外的 `CODE/REASON` 时，按请求 ID 记录完整的错误链：映射为 `INTERNAL` 的记 ERROR；由数据库错误映射出的 `NOT_FOUND`、`ABORTED`、`UNAVAILABLE` 与提交结果未知记 WARN；取消与超时记 INFO。补充 0.7.1 第 3 条的映射不变，只是不再无日志地发生——否则包装了 `db.ErrNotFound`/`db.ErrConflict` 的内部不变量破坏会被掩盖为普通的 `NOT_FOUND`/`ABORTED`。

需同步的工件：db spec §2/§3/§4.6/§7、architecture §9 幂等与事务行、implementation-plan T-BASE-08/T-BASE-15b、AC-NFR-SEC-010（幂等部分）、README §5（OQ-095、OQ-099）。

## 补充（0.7.3）：幂等指纹含机密字段 decided（OQ-099，所有者 2026-10-31 批准）

上游：所有者 2026-10-31 裁决。本补充只追加：补充 0.7.2 第 4 条按原文接受，由 proposed 改为 decided，由 implementation-plan T-BASE-15b 实现。
