# ADR-0020：模块依赖方向、横切类型位置与跨模块访问

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.7 追加补充（L0 内部顺序、observability 的库/服务拆分与 Notifier 投递路径、排空回调接口、签发处理器位置、回调签名类型归属、无"admin 模块"）；0.3.8 追加补充（租约表与写回谓词归 db、删除 `ShardDrainHandler` 与 `IsolationCommitments`、`IdentityLinkGuard`、outbox 事件载荷类型、生成层与同层边、签发编排移到 gateway 模块、未限定类型名规则、跨模块不变量的序列化点）；0.3.9 追加补充（db 的 04 层规格、跨模块边界类型、`PlatformRoleReader`、`users` 行与绑定加锁的序列化点、L6 gateway 依赖 runtime 的勘误、常设检查补充），见文末；0.4.0 追加补充（`RevocationWriter` 的向下调用边、`WorkspaceImpactReader` 回调、子树作用域由 tenancy 解析、`LockShardStatus`）；**0.6.0 补充**：`ClassCatalogReader` 扩展为 `CatalogReader`（含模板），`WorkspaceImpactReader` 增加模板维度（ARCH-086）。**0.6.1：补充 0.4.0 第 5 条的服务列表删除 `TunnelService`（[ADR-0031](ADR-0031-remove-tunnel-mode.md)）**；**0.7.0：补充 0.3.8 §5（iam 的服务接口 `IdentityLinkGuard`）、补充 0.3.9 §5（回调接口 `PlatformRoleReader`）与 §6 (a)（自动关联与平台角色授予在 `users` 行上的序列化点）superseded by [ADR-0037](ADR-0037-realm-isolated-identity.md)**：二者随跨身份源自动关联一并删除，tenancy 授予平台角色时不再向下调用 iam；iam 的回调接口 `MappingApplier` 增加 `RemoveProviderMappings`（跨 realm 迁移在 iam 的事务内删除源 realm 的映射行，依赖方向不变）；**0.7.1 补充**：补充 0.3.8 第 7 条更正——生成的插件绑定包 `<point>v1plugin` 归 plugin 层，是生成层中唯一导入 `internal/core/plugin` 的例外（所有者 2026-10-31 批准）；决策 4 的幂等中间件位于 `internal/apiserver`、表与存储仍在 db（proposed，OQ-093）；**0.7.2 补充**：补充 0.7.1 第 2 条（幂等中间件位于 `internal/apiserver`）decided（OQ-093，所有者 2026-10-31 批准）；`AuthorizeWorkspaceAccess` 的处理器随该 RPC 删除；事务接线规则（模块与 repository 只用加入式 runner，嵌套独立事务以 `ErrNestedTx` 失败，所有者已批准的修复） |
| 日期 | 2026-10-15 |
| 关联需求 | NFR-ISO-001, INV-TEN-008, INV-PLG-001, FR-TEN-006, FR-RT-015, FR-RT-016, FR-STO-008 |
| 补充 | [ADR-0007](ADR-0007-plugin-mechanism.md)/[ADR-0015](ADR-0015-plugin-registration-and-call-wrapping.md)（插件依赖方向不变，本 ADR 规定核心模块之间的方向）；[ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md)（outbox 作为反向通知的通道） |
| 上游 | 评审发现 ARCH-020（导入环与 `TenantScope` 位置，HIGH）、ARCH-031（跨模块读写表，MEDIUM），`reviews/2026-10-15-architecture-v0.3.5.md` |

## 背景

0.3.5 的 04 层接口在 Go 中会形成导入环：`iam ↔ tenancy`（`TokenIssuer` 引用 `tenancy.AccessSnapshot`，`Authorizer`/`GrantGuard`/`GlobalScope` 引用 `identity.Principal`）、`workspace ↔ runtime`（workspace 使用 `ProviderClient`，runtime 回调 workspace 的 `InstanceObserver`）。另外若干设计直接跨模块读写表：tenancy 的配额预留直接查询 `workspaces`；`idempotency_keys` 归 workspace 却缓存其他模块的响应；runtime 的强制退役在同一事务中改写 `workspaces`；storage 的孤儿卷分类直接读工作空间的 `shardId`。tenancy spec 还声明自己拥有 `TenantScope` 与 Repository 基类，而 implementation-plan 与仓库 `AGENTS.md` 把它们放在 `internal/core/db`。architecture.md §5 只写了"模块间通过领域服务接口调用"，没有依赖方向。

Go 不允许导入环；如果不定规则，实现阶段各模块会各自用复制类型、函数指针或 `any` 绕开，结果不一致，也会被 AGENTS.md 中"不得触碰其他模块的表"的 CI 规则拒绝。

## 决策驱动因素

1. 编译期无环，且可以用工具检查（`go list` / depguard）。
2. 每张表只有一个拥有模块；跨模块访问都经具名接口（AGENTS.md、domain-model §1）。
3. 同一事务内必须完成的跨模块动作（配额计数、强制退役处置工作空间）仍能在调用方的 `Tx` 中执行。
4. 不新增进程间 RPC（server 与 controller 之间仍只经 DB、outbox 与 `LISTEN/NOTIFY`）。
5. 不引入新的外部依赖。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| D1 维持现状，在 AGENTS.md 中允许例外 | 由实现者自行绕开 | 不同模块绕法不同；CI 的表访问规则要开例外；否决 |
| D2 合并互相依赖的模块（如 iam + tenancy） | 消除环 | 模块边界被破坏，所有权声明（tenancy 拥有授权与角色、identity 拥有用户与凭据）失效；否决 |
| **D3（选定）分层 DAG + 横切类型下沉 + 反向需求经调用方定义的回调接口或 outbox 事件** | 下层不感知上层；上层需要下层"回调"时，由发起调用的模块定义它所调用的窄接口，实现方在组装层注入 | 无环、可检查；回调接口窄而具名；代价是组装层多一些接线 |
| D4 全部跨模块交互改走 outbox 事件 | 最松耦合 | 配额计数与强制退役需要同事务、同步结果，事件化会破坏原子性（NFR-ISO-002、SMR-09）；只作为 D3 的一部分 |

## 决策

### 1. 分层（上层可以依赖下层，反之不行）

| 层 | 包（`internal/core/…`） | 说明 |
|---|---|---|
| L0 基础 | `db`、`crypto`、`plugin`、`observability`（库部分：审计中间件、本地审计文件、指标、日志、追踪） | `db` 拥有 `Tx`、Repository 基类、`TenantScope`/`TeamScope`/`SubtreeScope`/`GlobalScope`、`Actor` 值类型、`leases`、`idempotency_keys` 与幂等中间件 |
| L1 | `iam` | 拥有 `Principal` |
| L2 | `tenancy` | 依赖 `iam`（`Principal`、`UserStatusReader`） |
| L3 | `runtime`、`scm` | |
| L4 | `storage` | 依赖 `runtime`（`ProviderClient`） |
| L5 | `workspace` | 依赖 `tenancy`、`runtime`、`storage`、`scm` |
| L6 | `gateway`（控制面侧的 `GatewayService` 实现） | 依赖 `workspace`（路由源）、`iam`、`tenancy` |
| 组装层 | `internal/{server,controller,gateway,agent,supervisor}` | 依赖全部；负责回调接口接线与插件注册 |

子系统名与包名的对应：`identity` ↔ `iam`，`plugin-framework` ↔ `plugin`，其余同名（ADR-0019 补充 0.3.6）。

### 2. 横切值类型的位置

- `Tx`、Repository 基类、`TenantScope` 及其构造函数归 `internal/core/db`。`GlobalScope(reason string, actor db.Actor)` 只接收值类型 `db.Actor{Type, ID}`，不依赖 `iam.Principal`。tenancy spec §2 的"`TenantScope` 类型与 Repository 基类（供全平台）"改为由 db 提供，tenancy 只是使用者。
- `Principal` 归 `iam`；tenancy 及以上的模块可以直接使用。
- `iam` 不引用任何 tenancy 类型：`TokenIssuer.IssueWorkspaceAccessToken` 接收 `iam` 自己定义的 `WorkspaceAccessClaims{Roles, Own, Any, Scope}`，由调用方（server 中签发端点的处理器）从 tenancy 的 `AccessSnapshot` 填充。

### 3. 反向需求：调用方定义回调接口，或经 outbox

下层模块需要上层模块提供某项能力时，二选一：

- **回调接口**（需要同步结果或同一事务时）：由**发起调用的模块**定义一个只含其所需方法的接口（"回调接口"），接口归发起方所有；被调用方实现它；组装层在构造时注入。回调接口方法可接收调用方的 `Tx`，从而在同一事务中执行。
- **outbox 事件**（只需通知、可异步时）：发起方写 outbox 事件，订阅方处理。

本次确定的回调接口与事件：

| 发起方（定义回调接口） | 回调接口 / 事件 | 实现方 | 用途 |
|---|---|---|---|
| iam | `MappingApplier`（`SyncMappedMemberships`）、`PlatformAdminGuard`（`EnsureNotLastPlatformAdmin`）、`TargetGuard`（`CheckTarget`、`CheckMappingGrant`）、`PersonalTeamProvisioner`、`SoleOwnerChecker`、`BootstrapAdminGranter` | tenancy | 登录与目录同步时应用组映射；挂起/注销前的守卫（含注销唯一 owner，PR-021）；用户管理的目标规则；映射配置写入的授予上界（ADR-0017 补充 0.3.6）；bootstrap admin |
| tenancy | `ClassCatalogReader`、`ClusterBindingReader`（只读） | workspace、runtime | 隔离级别设置的校验（NFR-ISO-003） |
| tenancy | `WorkspaceUsageCounter`（`CountForReservation(tx, teamPathPrefix, …)`） | workspace | 配额预留在同一事务内计数，tenancy 不再直接查询 `workspaces`（ARCH-031） |
| tenancy | 事件 `tenancy.team.status.changed`、`tenancy.membership.changed`、`tenancy.authz.changed` | workspace、gateway（撤销）、observability | 停止工作空间、撤销令牌 |
| runtime | `RuntimeEventSink`（`OnInstanceEvent`、`OnVolumeEvent`、`OnHeartbeat`、`OnShardStatus`、`OnResync`） | workspace（storage 实现其中的卷事件部分） | 取代 workspace 中定义、由 runtime 回调的 `InstanceObserver` |
| runtime | `ShardLossHandler`（`ApplyShardLoss(tx, shardID, reason)`） | workspace | Shard/Cluster 强制退役在同一事务内处置工作空间（SMR-09），runtime 不再直接改写 `workspaces` |
| storage | `WorkspaceReader`（`BindingOf(volumeID)`、`IsPurged(workspaceID)`） | workspace | 孤儿卷分类读取工作空间的绑定与状态（ARCH-031） |

### 4. 幂等键

`idempotency_keys` 表与幂等中间件归 `internal/core/db`（由 T-BASE-08 的中间件链使用），不再归 workspace。缓存规则不变：不保存一次性明文（NFR-SEC-010 (4)）。

### 5. 检查

- CI 增加导入环与层次检查：`go list -deps` 结合 depguard 规则，禁止下层包导入上层包（T-BASE-07c）。
- 04 层每个 Go 接口签名中引用的外部包，都必须位于本 ADR 的下层或同层的 L0。traceability §6 增加这项常设检查。

## 后果

- 正面：编译期无环；每张表只有一个拥有模块，跨模块访问都有具名接口；同事务需求（配额、强制退役）不受影响。
- 负面：组装层的接线增加；回调接口由发起方定义，阅读时需要到发起方的包里找契约。
- 与 AGENTS.md 的关系：AGENTS.md 写"Service interfaces live in the owning module"。本 ADR 中的回调接口归**发起调用的模块**所有，是该规则在反向依赖上的具体化；建议在 AGENTS.md 中补一句说明（AGENTS.md 由用户维护，本 ADR 不修改它）。
- 需同步的工件：architecture §5（依赖图）；tenancy spec §2/§5.2/§7 与 interfaces §2；identity interfaces §3；workspace interfaces §2 与 spec §4；runtime interfaces §5；storage interfaces §3；implementation-plan T-BASE-04b/07c/08；traceability §6。

## 补充（0.3.7）：L0 内部顺序、observability 拆分、回调接口的落地与类型归属

上游：评审发现 ARCH-043、ARCH-044、ARCH-052（`reviews/2026-10-16-architecture-v0.3.6.md`）；用户 2026-10-16 裁决"增加基本的邮件通知"。本补充只追加；与上文冲突之处以本补充为准。

1. **L0 内部顺序**（ARCH-044）：`db` ← `crypto` ← observability 库 ← `plugin`（箭头指向被依赖方的反方向：`crypto` 可依赖 `db`，observability 库可依赖二者，`plugin` 可依赖前三者）。`db.GlobalScope` 需要产生审计时，经 `db` 自己定义的回调接口 `ScopeAuditHook.OnGlobalScope(ctx, reason, actor db.Actor)`，由组装层接到 `Auditor`；`plugin` 的调用包装产生指标与 `traceparent` 时依赖 observability 库。
2. **observability 拆为库与服务**（ARCH-044）：库部分（L0）= 指标、日志、追踪、`Auditor`（在调用方事务中写 outbox）、`LocalAuditLog`、健康检查框架；审计中间件从组装层放入 context 的 `db.Actor` 取 actor 字段，不依赖 `iam.Principal`。服务部分（`internal/core/observability/service`，L6，与 `gateway` 同层）= Audit Dispatcher、Audit Ingest、Audit Query、Usage Meter、Notifier；它宿主 `audit.sink.v1` 与 `notify.notifier.v1`，可以依赖 iam（收件人的已验证邮箱）、storage（存储用量）与 workspace。Usage Meter 只消费 workspace 写入的 `usage.workspace.*` outbox 事件，workspace 不调用它。
3. **Notifier 的投递路径**（ARCH-044、FR-OBS-010）：Notifier 在 `global_lease` 持有者上运行。邮件与 webhook 渠道由 Notifier 经插件直接投递。IDE 内通知不能由 Notifier 调用 `ProviderClient.SendToSupervisor`（只有该 Shard 租约的持有者副本可调用）：Notifier 调用 workspace 提供的 `IDENotificationQueue.Enqueue(ctx, workspaceID, notice)`（L6 → L5 的向下调用），workspace 写入投递记录并经 outbox 唤醒该工作空间所绑定 Shard 的租约持有者，由它调用 `SendToSupervisor`；工作空间未运行时丢弃并记录。自动停止前的倒计时提醒原本就由持有者发出，路径不变。
4. **排空回调接口**（ARCH-043 (c)）：runtime 定义 `ShardDrainHandler.RequestDrain(ctx, tx, shardID, reason)`，workspace 实现（ADR-0018 补充 0.3.7 §6）。
5. **工作空间访问 token 的签发处理器位于组装层**（ARCH-043 (d)）：`/auth/workspace-access` 与 `GatewayService.ExchangeToken`/`AuthorizeWorkspaceAccess` 的处理器装配在 `internal/server`，先调用 tenancy 的 `WorkspaceAccessDecider`，再把结果填入 iam 的 `WorkspaceAccessClaims` 调用 `TokenIssuer`；iam 不调用 tenancy。
6. **回调签名中的类型归发起方**（ARCH-043）：回调接口方法的参数与返回值类型由发起方定义，实现方直接使用这些类型，不另行定义同名类型。据此：`MappingSyncInput`、`MappingSyncResult`、`GroupMapping`、`PlatformRoleMapping`、`MappingIssue` 归 iam，tenancy 删除自己的同名定义；`AccessScope`（`FULL | TEAM_PORTS`）只在 iam 定义，tenancy 的 `WorkspaceAccessDecider` 返回 `iam.AccessScope`，拒绝以 `ErrWorkspaceAccessDenied` 表示（不再有 `DENY` 取值）。
7. **向上引用的类型改为值类型**（ARCH-043 (a)(b)）：workspace 的 `RouteSource.ListRoutes` 返回 workspace 自己定义的 `RouteEntry`（gateway 在 L6 转换为其 proto `Route`）；storage 的 `SnapshotOrchestrator.Create` 与 `VolumeRegistry.Create` 接收值类型 `storage.WorkspaceBinding{WorkspaceID, TeamID, ShardID, ClusterID}`，不再接收 workspace 的 `Workspace`。
8. **§3 回调接口清单补全并在 04 层定义**：iam 的 `UserStatusReader`（§1 中 tenancy 所依赖的 iam 只读服务接口，由 iam 自己实现，tenancy 向下调用；不是回调接口）与回调接口 `BootstrapAdminGranter`（tenancy 实现）；tenancy 的 `ClassCatalogReader`（workspace 实现，校验 `allowedWorkspaceClassIds`/`defaultWorkspaceClassId` 引用的 class 存在且非 `DEPRECATED`）与 `ClusterBindingReader`（runtime 实现，`dedicated-cluster` 校验读取 Cluster 的 `boundTeamIds`）；runtime 的 `ShardDrainHandler`。另：runtime 校验 `boundTeamIds` 修改是否破坏 `dedicated-cluster` 承诺时，调用 tenancy 的普通服务接口 `IsolationCommitments`（L3 → L2 向下调用）。
9. **`RuntimeEventSink` 的拆分实现**：一个接口只能由一个值实现。组装层提供组合适配器：实例、心跳、Shard 状态与 Resync 交给 workspace，卷事件交给 storage 的 `VolumeRegistry.OnProviderEvent`（runtime interfaces §5 注明）。
10. **不存在"admin 模块"**（ARCH-052）：各管理 RPC 由所属模块实现（`UserAdminService` 属 iam、`PlatformAdminService` 属 tenancy、`ClusterService` 属 runtime 等），Connect 处理器在组装层装配；architecture §5 删除该节点。
11. **撤销条目的写入者**（ARCH-048）：§3 事件表中 tenancy 事件的消费者"gateway（撤销）"更正为"identity（消费 `tenancy.authz.changed` 写 `revocations`）→ `GatewayService.WatchRevocations` 推送给 gateway"；`revocations` 只有 identity 一个写入者，gateway 只读取撤销流。
12. **检查**：traceability §6 的"模块依赖方向"改为按限定类型逐条列出的结果：从 04 层全部 Go 块中提取 `<pkg>.<Type>` 与未限定的跨模块类型名，逐条对照本 ADR 的层次；未限定的类型名一律视为本模块定义。

需同步的工件：architecture §5；observability spec §2/§3/§8 与 interfaces §3；identity interfaces §3；tenancy spec §5.9 与 interfaces §2；workspace interfaces §2；storage interfaces §3；runtime interfaces §5；identity spec §5；implementation-plan T-BASE-07c、T-OBS-02/09；traceability §6。

## 补充（0.3.8）：租约表归属、事件载荷类型、生成层、签发编排与跨模块不变量

上游：评审发现 ARCH-053、ARCH-054、ARCH-057、ARCH-058、ARCH-059 (3)(8)、ARCH-061、ARCH-062 (c)、REL-048、REL-052、REL-056（`reviews/2026-10-17-*-v0.3.7.md`）；用户 2026-10-17 裁决（删除 `dedicated-cluster`）。本补充只追加；与上文及 0.3.7 补充冲突之处以本补充为准，逐条注明。

1. **`shard_leases` 与租约谓词归 `internal/core/db`**（ARCH-054，选项 A；ADR-0018 补充 0.3.8 §2）：db 拥有 `leases` 与 `shard_leases` 两张租约表，提供 `db.ShardLeaseStore`（`Acquire`、`Renew`、`Release`、`Invalidate`，只由 runtime 的 Agent Endpoint 与强制退役 RPC 调用，T-BASE-07c 的调用方检查与代码评审保证）与 `db.LeaseStore`（`global_lease` 的获取与续约，`holder` 为"副本身份 + 本次获取的随机值"，REL-056）。写回 fencing 使用 db 的谓词构造 `db.ShardLeaseFence{ShardID, Holder, Epoch}` 与 `db.GlobalLeaseFence{Holder}`，二者生成以 `FOR SHARE` 读取租约行的 `EXISTS (...)` 片段，由调用方拼入自己的 `UPDATE`；任何模块的 SQL 都不直接写出租约表名。凭据代两列移到 runtime 的 `shards` 表。
2. **删除 `ShardDrainHandler`**（ARCH-053；取代 0.3.7 补充 §4 与 §8 中的该项）：排空由 Shard 租约持有者的 workspace 计时器向下读取 Shard 状态推进（ADR-0018 补充 0.3.8 §1）。
3. **删除 `IsolationCommitments`，收窄 `ClusterBindingReader`**（用户裁决删除 `dedicated-cluster`；取代 §3 表中 tenancy 行"隔离级别设置的校验"与 0.3.7 补充 §8 中的相应部分）：tenancy 不再提供 `IsolationCommitments`；`ClusterBindingReader`（runtime 实现）只用于 Team 设置写入时校验 `boundClusterIds` 所列 Cluster 存在、未退役且其 `boundTeamIds` 允许该 Team（调度范围的写入校验），不再参与任何变更时的承诺校验。
4. **`ShardLossHandler` 只写期望状态**（ARCH-059 (3)；更正 §3 表中"在同一事务内处置工作空间"）：自 0.3.7 起它只经 `WorkspaceCommands` 写期望状态，`phase` 由 `global_lease` 持有者的协调器按 T24 推进（SMR-09）。
5. **iam 的服务接口 `IdentityLinkGuard`**（ARCH-057、REL-048；非回调接口）：`DisableAutoLinked(ctx, tx db.Tx, userID string) (disabledIdentityIDs []string, err error)` 由 iam 定义并实现，在调用方事务中把该用户 `linkMethod = AUTO_EMAIL` 的 Identity 置 `DISABLED`（reason `RelinkRequired`）、把经它建立的会话置为已撤销并写撤销条目、写 `iam.identity.status.changed` outbox 事件；tenancy 在授予平台角色绑定（`GrantPlatformRole` 与映射同步产生的平台绑定）的同一事务中调用它（L2 → L1 的向下调用）。iam 不导入 tenancy。
6. **outbox 事件载荷的类型归属**（ARCH-057 (2)）：每个 outbox 事件的载荷由 proto 消息定义（`proto/idekube/<module>/v1/events.proto`，生成到 `internal/gen`），生产者与消费者都只依赖生成代码，不依赖对方模块的 Go 包。因此下层模块订阅上层事件（如 iam 消费 `tenancy.authz.changed`、observability 服务部分消费 `workspace.*` 与 `iam.*`）不产生导入边。`db.OutboxEvent` 是 outbox 行的通用封装（事件名、载荷字节、ID），归 db。
7. **生成层与 KeyProvider**（ARCH-061）：`internal/gen` 视为 L0 之下的生成层，任何模块可以依赖；它不依赖任何 `internal/core/**` 包。`crypto` 经组装层注入的、已由插件框架包装的生成接口 `KeyProviderClient` 取得 KEK，不导入 `plugin`；KeyProvider 插件自身的配置不得包含需要解密的机密（其凭据以 `${env:}`/`${file:}` 引用，由配置层在启动时解析）。
8. **同层模块之间的边**（ARCH-061）：同层模块之间只允许本 ADR 声明过的单向边。目前只有 `gateway → observability/service`（`GatewayService.ReportAuditEvents` 调用 `AuditIngest`）；observability 服务部分不依赖 gateway。T-BASE-07c 的层次检查把生成层与同层边纳入规则。
9. **工作空间访问 token 的签发编排归 gateway 模块**（ARCH-062 (c)；取代 0.3.7 补充 §5）：L6 的 gateway 模块提供应用服务 `WorkspaceAccessIssuer`，依次调用 tenancy 的 `WorkspaceAccessDecider`、runtime 的 Shard 读取（校验 `redirect` 主机是该工作空间所绑定 Shard 的工作空间主机）与 iam 的 `TokenIssuer`；组装层中 `/auth/workspace-access` 与 `GatewayService.ExchangeToken`/`AuthorizeWorkspaceAccess` 的 Connect/HTTP 处理器只做解码、授权注解检查与错误映射，然后调用它（AGENTS.md"处理器不含业务逻辑"）。
10. **未限定类型名的规则**（ARCH-058）：04 层 Go 签名中所有首字母大写的类型标识符，要么带限定名（`db.Tx`、`iam.Principal` 等），要么在本模块的 Go 块或 proto 块中有定义；两者都不满足即视为错误。据此更正：tenancy 的 `QuotaReserver.Reserve` 改收 tenancy 自己的值类型 `ClassResources{CPUCores, MemoryGiB, StorageGiB}`（不再引用 workspace 的 `WorkspaceClass`）；workspace `WorkspaceCommands` 的 `actor` 为 `db.Actor`；observability `Auditor.Record` 的 `tx` 为 `db.Tx`、`Notifier.Handle` 的事件为 `db.OutboxEvent`；scm `ProjectReader.Get` 的 `scope` 为 `db.TenantScope`。
11. **跨模块不变量的序列化点**（评审的常设检查建议）：执行层为 TX 且涉及两个模块表的不变量必须写明序列化点——INV-TEN-007/011：配额预留在调用方事务中按 `depth ASC, id ASC` 对祖先链的 Team 行 `FOR UPDATE`，再经 `WorkspaceUsageCounter` 在同一事务计数；INV-WS-014 与 INV-RT-003：强制退役 RPC 以 `FOR UPDATE` 锁住 `shard_leases` 行并置失效、同事务吊销凭据，T24 由 `global_lease` 持有者以 `db.GlobalLeaseFence` 写回；Scheduler 的绑定事务以 `FOR SHARE` 读取所选 Shard 与 Cluster 的行，与生命周期变更的 `FOR UPDATE` 串行化；INV-TEN-017：挂起、注销、撤销与目录同步停用在同一事务中经 `PlatformAdminGuard` 锁住全部 `platform-admin` 绑定行后计数。INV-RT-004 自 0.3.8 起只约束调度决策（读取 Team 有效设置与 Cluster 绑定），不再有跨模块的变更时校验，因而不需要序列化点。traceability §6 以此为常设检查。
12. **Notifier 的执行隔离**（REL-052）：Notifier 是 outbox 的独立消费者，持久化自己的消费游标，在 `global_lease` 持有者上使用独立的有界工作池，与 T24 等协调任务互不阻塞（observability spec §3、§10）。

需同步的工件：architecture §5；workspace spec §5.1/§5.3/§5.6/§7 与 interfaces §2；runtime spec §4/§5.1/§5.4/§10 与 interfaces §5；tenancy spec §3/§5.9/§7 与 interfaces §2；identity spec/interfaces §3；observability spec/interfaces；scm interfaces；gateway spec §7；implementation-plan T-BASE-04/07c、T-RT-03、T-WS-04、T-IAM-02、T-NET-07；traceability §6。

## 补充（0.3.9）：db 的规格、跨模块边界类型、序列化点与勘误

上游：评审发现 ARCH-064、ARCH-065、ARCH-066、ARCH-067、ARCH-071 (2)(3)、REL-059（`reviews/2026-10-18-*-v0.3.8.md`）。本补充只追加；与上文及 0.3.7、0.3.8 补充冲突之处以本补充为准。

1. **db 有自己的 04 层规格**（ARCH-066）：`docs/prd/04-subsystems/db/spec.md` 与 `interfaces.md` 定义 `Tx`、`Actor`、`TenantScope` 族、Repository 基类、`OutboxEvent` 与 outbox 表 schema、提交水位游标 `OutboxCursor`（ADR-0004 补充 0.3.9）、`LeaseStore`（`global_lease`）、`ShardLeaseStore`、写回谓词 `ShardLeaseFence`/`GlobalLeaseFence`、`ScopeAuditHook` 与幂等中间件的 Go 签名。0.3.8 补充 §1 中只以文字存在的契约以该文档为准。
2. **跨模块边界类型在 04 层定义**（ARCH-066 第 (1) 批）：runtime 定义 `RuntimeEventSink` 的参数类型（`InstanceEvent`、`InstanceHeartbeat`、`InstanceSummary`、`VolumeEvent`、`VolumeSummary`、`ShardStatusEvent`）、`ShardCapacity`、`ClusterFilter` 与 `SnapshotStoreRef`（storage 的 `StoreSelector` 返回 `runtime.SnapshotStoreRef`：它出现在 runtime 的命令与插件请求中，归下层 runtime，storage 引用）；workspace 定义 `IDENotice`、`PortPolicy`、`StopReason`、`ArchiveReason`；observability 定义 `AuditEvent`、`UsageStarted`；iam 定义 `PrincipalType`、`AgentCredential`、`GatewayCredential`、`UserEvent`；tenancy 定义 `Permission`、`PermissionSet`；plugin-framework 定义 `PluginConfig`、`Invoker`、`InvokerFactory`、`Cardinality`；gateway 定义 `WorkspaceAccessIssuer`。模块内部的值类型（`ClassStatus`、`ReservationKind`、`EffectiveSettings`、`OrphanGCReport`、`Usage`、`Volume`、`Cursor` 等）本轮一并给出最小定义，字段在 MS-00 接口冻结前可补充。
3. **`OnOrphanDetected` 的参数改为生成的事件消息类型**（ARCH-071 (3)；落实 0.3.8 补充 §6）：storage 的 `OrphanVolumeGC.OnOrphanDetected(ctx, ev *runtimev1.OrphanDetected)` 消费 `runtime.orphan.detected` 的 proto 载荷，不再引用 runtime 的 Go 类型。
4. **L6 gateway 依赖 runtime**（ARCH-071 (2)；勘误 §1 分层表 L6 行）：自 0.3.8 补充 §9 起，gateway 模块的 `WorkspaceAccessIssuer` 向下调用 runtime 的 Shard 读取；L6 行的依赖应为 `workspace`、`runtime`、`iam`、`tenancy`。方向向下，不成环。
5. **iam 的回调接口 `PlatformRoleReader`**（ARCH-067）：登录事务中判定自动关联需要知道目标用户是否持有平台角色绑定，iam 不能读取 tenancy 的表。iam 定义 `PlatformRoleReader.HasPlatformRoleBinding(ctx, tx db.Tx, userID string) (bool, error)`，tenancy 实现、组装层注入；"本次登录的映射是否会产生平台角色"由 iam 以自己保存的 `platform_role_mappings` 与本次组声明求值，不需要回调。
6. **序列化点补充**（REL-059、ARCH-064；扩展 0.3.8 补充 §11）：(a) 自动关联与平台角色授予：两条路径都先以 `FOR UPDATE` 锁定目标用户的 `users` 行（iam 的登录事务直接锁定；tenancy 的授予事务经 `IdentityLinkGuard.DisableAutoLinked`，其第一条语句即锁定该行），INV-IAM-009；(b) Scheduler 的绑定：经 runtime 的 `ClusterRegistry.LockForBinding(ctx, tx, shardID)`，不再写作"经 runtime 的读取接口"；(c) 加锁顺序 `clusters` → `shards` → `shard_leases`（ADR-0018 补充 0.3.9 §4）。traceability §6 的序列化点表增加"执行该锁的具名方法"一列。
7. **常设检查的补充**（ARCH-066）：类型解析检查对限定名 `<pkg>.<Type>` 解析到目标模块（含 db 与 `internal/gen` 的生成类型）的定义；04 层与本 ADR 散文中出现的 Go 风格接口名（`XxxIssuer`、`XxxStore`、`XxxGuard`、`XxxFence` 等）也必须在某个模块的 Go 块中定义。

需同步的工件：04-subsystems/db（新）、identity/tenancy/runtime/storage/workspace/observability/plugin-framework/gateway interfaces、architecture §5、implementation-plan T-BASE-04、traceability §6。

## 补充（0.4.0）：撤销同步写入、子树作用域与新增接口

上游：用户 2026-10-19 裁决 3；评审发现 ARCH-073、ARCH-074、ARCH-080、PR-055、REL-074（`reviews/2026-10-19-*-v0.3.9.md`）。本补充只追加；与 0.3.7 补充第 11 条（"`revocations` 只有 identity 一个写入者，经消费 `tenancy.authz.changed` 写入"）冲突之处以本补充为准。

1. **`RevocationWriter`（L2 tenancy → L1 iam，向下）**：iam 定义并实现的服务接口（非回调），tenancy 在授权相关事件的同一事务中调用；workspace（L5）在所有权接收事务中同样调用（向下）。`revocations` 的写入代码仍只在 iam 中，ARCH-048 的"单一写入者"约束改为"单一写入实现"；identity 对 `tenancy.authz.changed` 的消费删除。iam 另提供只读的 `RevocationReader`，由 server 的撤销缓存与 gateway 模块的 `WatchRevocations` 实现调用（L6 → L1，向下）。
2. **子树作用域由 tenancy 解析**（ARCH-074）：`db.SubtreeScope` 只接收 Team ID 列表并生成 `<col> = ANY($1)`，片段不引用调用方传入的列之外的任何表；唯一构造者是 tenancy 的 `TeamTree.SubtreeScope(ctx, tx, rootTeamID)`（在调用方事务中 `FOR SHARE` 根行后读子树）。`WorkspaceUsageCounter.CountForReservation` 同样改收 Team ID 列表，workspace 不读 `teams`。常设检查增加"db 包的 SQL 与片段不出现任何非 db 拥有的表名"。
3. **`WorkspaceImpactReader`（回调，tenancy 定义、workspace 实现）**：Team 设置与 Project 覆盖修改 class 时计算对已有工作空间的影响；scm（L3）的 `UpdateProject` 使用同一 tenancy 定义的接口类型（scm → tenancy 向下依赖类型，实现由组装层注入 workspace 的值）。
4. **`ClusterRegistry.LockShardStatus`（L5 workspace → L3 runtime，向下）**：批量退役操作的子事务以 `FOR SHARE` 读取 Shard 行（ARCH-080），与 `LockForBinding` 同属 runtime 拥有的串行化点，登记进 traceability §6 的序列化点表。
5. **服务身份的授权声明**（ADR-0017 补充 0.4.0 第 1 条）：`AgentRegistrationService`、`RuntimeAgentService`、`GatewayService`、`SupervisorService`、`TunnelService` 的中间件按 service 级 `principal` 执行，分别位于 server/controller、Agent 与 Gateway 的组装层；不新增模块边。

需同步的工件：identity/tenancy/workspace/runtime/scm/db 的 spec 与 interfaces、architecture §5、traceability §6（类型解析、序列化点、db 表名检查）。

## 补充（0.6.0）：模板目录的读取接口

- 问题（ARCH-086）：模板目录归 workspace（L5），而 tenancy（L2，Team 默认模板与允许列表）与 scm（L3，Project 覆盖的模板与参数）需要在写入时校验模板非 `DEPRECATED` 与参数的 `overridableBy`；直接依赖 workspace 违反本 ADR 的依赖方向。
- 决策：tenancy 定义的回调接口 `ClassCatalogReader` 扩展并改名为 `CatalogReader`（同一接口供 tenancy 与 scm 使用，由 workspace 实现、组装层注入）：`ClassStatus(ctx, classID)`（不变）、`TemplateStatus(ctx, templateID) (TemplateStatus{status, latestVersion}, error)`、`TemplateParameterSpec(ctx, templateRef) ([]ParameterSpec, error)`；`WorkspaceImpactReader` 增加 `CountTemplateImpact(ctx, scope, change)`（修改 Team `allowedTemplateIds`/`defaultTemplateId` 或 Project 的模板覆盖时返回受影响的工作空间数，大于 0 时与 class 同样要求确认，`SETTING_CONFIRMATION_REQUIRED`）。
- 依赖边：tenancy → `CatalogReader`（回调，workspace 实现）；scm → `CatalogReader`（同一接口，scm 只依赖 tenancy 定义的类型，不依赖 workspace）。本补充不新增向上的直接依赖。

## 补充（0.6.1）

- 补充 0.4.0 第 5 条：按 service 级 `principal` 执行的服务为 `AgentRegistrationService`、`RuntimeAgentService`、`GatewayService`、`SupervisorService`、`WorkloadIdentityService`（ADR-0028）；`TunnelService` 随 tunnel 模式删除（ADR-0031）。不新增模块边。

## 补充（0.7.1）：插件绑定包的层次；幂等中间件的位置

上游：MS-00 实现中发现的冲突（变更请求 B2、C5）。本补充只追加；第 1 条为所有者 2026-10-31 批准的裁决，第 2 条为 proposed（OQ-093，所有者批准前按实现执行）。

1. **插件绑定包是生成层中唯一的例外**（所有者 2026-10-31 批准；更正补充 0.3.8 第 7 条"`internal/gen` 不依赖任何 `internal/core/**` 包"）：
   - 代码生成器 `protoc-gen-idekube-plugin`（`scripts/protoc-gen-idekube-plugin`）为每个 `idekube.plugin.<point>.v1` 扩展点生成绑定子包 `internal/gen/idekube/plugin/<point>/v1/<point>v1plugin`（如 `cryptov1plugin`、`auditv1plugin`），其中的扩展点描述、直连适配器与装饰器导入 `internal/core/plugin`。
   - 绑定包归 plugin 层（L0 顶部）：只可导入生成代码与 `internal/core/plugin`；只可由组装层（`internal/bootstrap` 与各进程目录）、插件实现与测试导入。业务模块（含 `crypto`）只依赖生成的客户端接口（如 `KeyProviderClient`），不导入绑定包或 `plugin`。
   - 实际依赖方向没有被破坏，层次检查已按此执行（`scripts/archcheck/layers.go` 的 `kindBinding`：绑定包只可导入生成代码与 `internal/core/plugin`，`internal/core/**` 不得导入绑定包）。其余生成代码仍不依赖任何 `internal/core/**` 包。
2. **幂等中间件的位置**（proposed，OQ-093；更正决策 4 与 §1 L0 行中"幂等中间件归 `internal/core/db`"）：
   - `idempotency_keys` 表、`db.IdempotencyStore`（在调用方事务中 `Begin`/`Complete`）与过期清理（`db.PurgeExpiredIdempotencyKeys`，由 `global_lease` 持有者按 `db.idempotency.purgeInterval` 执行）归 `internal/core/db`。
   - 幂等中间件位于 `internal/apiserver`（HTTP/Connect 服务器与中间件链：认证、授权、审计、幂等与错误映射），因为它需要 RPC 框架的类型（Connect 的请求、响应与错误），而 db 只依赖 pgx、迁移库与 prometheus。`internal/apiserver` 不属于 `internal/core`，只由组装层导入；`internal/core/**` 不导入它（`scripts/archcheck` 把它归为 `internal` 下的其他包）。领域服务经组装层传入的 `apiserver.NewJoiningTxRunner`（一个 `db.TxRunner`）加入 RPC 的事务，本身不导入 `internal/apiserver`。
   - 缓存规则不变：响应不保存一次性明文；响应类型含机密字段（`(idekube.secret)`）时不缓存，重放返回 `FAILED_PRECONDITION/IDEMPOTENCY_RESPONSE_NOT_STORED`（ADR-0008 补充 0.7.1 第 5 条）。
   - 备选：把中间件放进 db 并让 db 依赖 Connect——否决，L0 基础包会依赖 RPC 框架；把表与存储也移到 `internal/apiserver`——否决，批量操作（`db.BatchRunner` 以 `key + "/" + itemID` 记录子项）与清理任务都需要它们，而它们不需要 RPC 类型。

需同步的工件：architecture §9（幂等行）、db spec §2 与 interfaces、implementation-plan T-BASE-07/08、traceability §5.21、README §5（OQ-093）。

## 补充（0.7.2）：幂等中间件的位置 decided；被删除的处理器；事务接线规则

上游：所有者 2026-10-31 裁决与批准的 MS-00 审查修复（变更请求 0.7.2 A2、A5、C；修复任务 F1 已实现第 3 条）。本补充只追加。

1. 补充 0.7.1 第 2 条（幂等中间件位于 `internal/apiserver`，表、`db.IdempotencyStore` 与清理在 db）**decided**（OQ-093，所有者 2026-10-31 批准）。0.7.2 proposed 的幂等指纹密钥（OQ-099，ADR-0008 补充 0.7.2）沿用同一划分：密文存于 db 的表，加解密与指纹计算在 `internal/apiserver`（经 `crypto`），db 不依赖 `crypto`。
2. `GatewayService.AuthorizeWorkspaceAccess` 已删除（OQ-088 选项 B，ADR-0035 补充 0.7.2）：决策 5 与补充 0.3.8 §9 中"`ExchangeToken`/`AuthorizeWorkspaceAccess` 的处理器"只剩 `ExchangeToken`（与 `/auth/workspace-access`），其余不变。
3. **事务接线规则**（所有者已批准的修复；取代 MS-00 组装层中"模块与 repository 使用非加入式 `TxRunner`"的注释）：组装层的 `observability.AuditTxRunner` 只用来开顶层事务（API server 的 RPC 事务、controller 的任务）；模块与 repository 一律使用加入式 runner（`apiserver.NewJoiningTxRunner` 等），在调用方已有的事务中执行。在一个尚未结束的事务的 ctx 中再开独立事务以 `observability.ErrNestedTx` 失败——独立事务会单独提交（RPC 回滚后它的写入仍然存在），并可能等待外层事务持有的锁；唯一的显式例外是 `db.BatchRunner`，使用 `AuditTxRunner.Independent()`（db spec §4.6/§8）。ADR-0039（proposed）的单元事务执行器遵守同一规则。
