# 子系统规格：工作空间生命周期（workspace）

| 项目 | 值 |
|---|---|
| 标题 | workspace 子系统规格 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [FR-WS-*](../../01-requirements/functional-requirements.md#ws-工作空间生命周期), [state-machines §1-2](../../02-domain/state-machines.md), [invariants INV-WS-*](../../02-domain/invariants.md), [ADR-0006](../../03-architecture/adr/ADR-0006-workspace-reconciliation-model.md), [ADR-0004](../../03-architecture/adr/ADR-0004-stateless-control-plane-and-state-store.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md) |

## 1. 目的

拥有 Workspace / WorkspaceInstance / WorkspaceClass / EnvVar / PortExposure / IDE 注册，提供工作空间命令 API 与状态订阅（server 侧），并以声明式协调器推进生命周期（controller 侧）。实现 FR-WS-001 ~ FR-WS-024（FR-WS-023 于 0.3.9 删除）。

> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：工作空间设置改用独立权限 `workspace.settings.update`，运维职能角色不持有；只有 owner 本人固定才取消待定归档（用户裁决 1，PR-052、REL-066）；计划内退役的管理员路径——管理员归档不可被 owner 取消、可先停止运行中的工作空间、可归档保留卷的 `FAILED`（T27）、可提前清除仍持卷的 `DELETED`，按 Shard 列出剩余工作空间与阻塞原因（§5.7，用户裁决 2，REL-070、PR-054）；批量操作每个工作空间一个短事务（用户裁决 4）；系统路径改经 `CancelArchive`（REL-067）；所有权转移拆为发送与接收（§5.8，用户裁决 6）；写回先锁工作空间行、最后求值租约谓词（REL-069）；`ArchiveShardWorkspaces` 与 `UncordonShard` 经 `LockShardStatus` 串行化（ARCH-080）；内容初始化以 `content_initialized_at` 判定（REL-073）；有效设置的来源与预览、恢复卷大小（PR-055）；退役提示与地址变更告知（DQ-23，PR-053）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：归档与 Shard 无关——删除排空计时器、排空通知与排空归档，归档意图只来自停止超时、立即归档（`ArchiveWorkspace`）与管理员的 `ArchiveShardWorkspaces`/`RetryArchive`；取消待定归档改为独立的 `CancelPendingArchive`，`stop` 对已停止的工作空间纯幂等（PR-045、PR-046、REL-061）；T13 删卷无法确认时加 `DeleteUnconfirmed`（REL-064）；工作空间来源不可变，自身设置只在停止时修改，Team/Project 的设置在下次启动时生效（FR-WS-024，PR-047）；Scheduler 经 runtime 的 `LockForBinding` 在绑定事务中加锁（ARCH-064）；class 弃用对引用方的处理（PR-044）；环境变量 RPC 按作用域拆分（ARCH-068）。
> 0.3.8 变更：排空由本 Shard 租约持有者的计时器推进，删除 `ShardDrainHandler` 实现（ARCH-053）；写回条件改用 `internal/core/db` 的租约谓词（ARCH-054、REL-056）；从 `FAILED` 与失败回退的 `ARCHIVED` 出发只在 `generation > observedGeneration` 时推进（ARCH-056）；复用卷的启动在协调器中有界等待卷分离（`VolumeDetaching`），超时才 `VolumeStillAttached`（REL-050）；归档意图的写入前提、`pinned` 复核、`stop` 取消待定归档、T13 先写意图再删卷、T14 退避与上限（PR-039、REL-053）；`WorkspaceCommands.Restore` 与 `(STOPPED|ARCHIVED, DELETED)` 分支（ARCH-060）；受限变量名单补齐类别并改为不区分大小写，`project.update` 修改仓库只影响此后创建的工作空间（REL-054）；Scheduler 删除 `dedicated-cluster` 过滤（用户裁决）；`providerHints` 与 class 扩展字段按键合并、冲突时以 Shard 为准（REL-055 (b)）。
> 0.3.7 变更（用户 2026-10-16 裁决）：管理操作只写期望状态——`desiredState` 增加 `ARCHIVED`（自动归档与排空经 `WorkspaceCommands.Archive` 写入），`ShardLossHandler` 只写期望状态、T24 由 `global_lease` 持有者推进，新增 `ShardDrainHandler` 实现（ARCH-043/045）；reconcile 补齐 `(非 RUNNING, PENDING)`（T26）、副作用后写回失败的收敛与 T21 卷存在守卫（REL-042）；复用卷的启动一律确认旧实例消失且卷未挂载（REL-039）；删除 `dedicated-nodes` 与 `dedicated_team_ids`，`allowedWorkspaceClassIds` 归 TeamSettings（PR-032/REL-043）；Team 级与 Project 级环境变量名受限（REL-044）；IDE 内通知改经投递队列由 Shard 持有者投递（ARCH-044）；Scheduler 伪代码中的 `providerHints` 改为 `providerExtensions`（PR-035）。
> 0.3.6 变更：`desiredState` 的全部写入（含系统发起）经 `WorkspaceCommands`（ARCH-023）；`phase` 写回附加租约 epoch 条件（ARCH-024，用户裁决采纳）；绑定 Shard 与写入 Volume 同一事务、T23 改写（ARCH-028）；过渡态 × 超时/失联超限出边（REL-024）；计时会计持久化（REL-031）；强制退役后的恢复来源（REL-026，§5.6）；端口权限拆分（PR-017）；Scheduler 的隔离过滤改为专属 class 与 Cluster 绑定（PR-024）；`idempotency_keys` 移到 `internal/core/db`，workspace 实现 tenancy/runtime/storage 定义的回调接口（ADR-0020）；WorkspaceInstance 增加不可变 `shardId`（ARCH-027）。
> 0.3.4 变更（ADR-0018）：协调按 Shard 分片（`shardId` 非空 → 该 Shard 租约持有者，否则 global）；Scheduler 对 (Cluster, Shard) 对过滤与打分，只选 Agent `CONNECTED` 的 Shard，容量按 Shard 并标明来源；全部守卫与计时器改读所绑定 Shard 的 Agent 连通性（condition `AgentUnreachable`、错误 `AGENT_UNAVAILABLE`）；过渡态截止时间按累计失联时长顺延并设上限；Shard 排空归档（FR-WS-023）；`shardId` 与卷双向一致（INV-WS-014）。
> 0.3.0 变更：`name` 不再唯一、以 ID 寻址（OQ-013）；端口可见性仅 `private`/`team`（OQ-010）；Scheduler 同时绑定 Shard（OQ-015）；`inactivityTimeout` 平台默认 2 h（OQ-012）；Cluster `UNREACHABLE` 时 `stop` 的 MS-01 拒绝 / MS-02 排队（OQ-020）；init 失败不阻止 RUNNING（OQ-017 确认）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 工作空间命令（create/start/stop/delete/snapshot/pin/update、archive/cancelArchive、updateSettings，0.3.9；所有权转移的发送与接收、管理员的退役操作，0.4.0）与状态查询/订阅 | 配额判定（调用 tenancy.Reserve） |
| `.idekube.yaml` 解析与配置合并（Project 覆盖、Team 默认、Class） | 仓库访问与上下文解析（scm） |
| Workspace Reconciler、Scheduler（Cluster 与 Shard 选择、Shard 绑定）、超时与自动停止、归档/恢复编排、GC | Provider 调用的具体实现（runtime 子系统封装 Agent 流） |
| EnvVar 三级作用域与合并 | 机密加密（crypto 库） |
| PortExposure 与路由发布（向 gateway 子系统提交路由变更） | 流量转发（gateway） |
| Supervisor 协议的**控制面侧语义**（心跳、活动、端口、状态） | Supervisor 进程本身（runtime 子系统交付） |
| WorkspaceClass、IDE 注册管理 API | — |

**宿主进程**：server（API 模块）+ controller（Reconciler/Scheduler/Archiver/GC）。

## 3. 内部组件

```mermaid
flowchart TB
  subgraph server
    WSAPI[Workspace API<br/>命令校验 · 配额预留 · desiredState 写入]
    SUBS[Status Subscription<br/>NOTIFY → SSE/stream]
    CFG[Config Resolver<br/>.idekube.yaml + Project + Team + Class → ResolvedConfig]
    ENV[EnvVar Service]
    PORTS[Port Service]
    CLASS[Class & IDE Registry API]
  end
  subgraph controller
    RECON[Reconciler<br/>per-shard（租约持有者）, 表驱动状态机]
    SCHED[Scheduler<br/>filter → score → bind]
    TIMERS[Deadline & Inactivity Timers]
    ARCH[Archiver / Restorer]
    GC[GC & Purger]
    ROUTEPUB[Route Publisher]
  end
  WSAPI --> CFG
  WSAPI -->|outbox| RECON
  SCHED --> RECON
  TIMERS --> RECON
  RECON -->|runtime.ProviderClient| RT[(runtime 子系统)]
  RECON --> ROUTEPUB -->|outbox| GW[(gateway 子系统)]
```

## 4. 拥有的数据

| 表 | 关键列 | 约束/索引 |
|---|---|---|
| `workspaces` | id, team_id, owner_user_id, name, description, project_id, source jsonb（创建时写入、不可变，0.3.9）, settings jsonb（0.3.9：自身的 `workspaceClassId?`、`ideId?`、`envOverrides`，只在停止时修改）, workspace_class_id、ide_id（0.3.9 起为最近一次启动解析出的有效值）, phase, phase_deadline, deadline_extended_total（0.3.6）, conditions jsonb, desired_state, generation, observed_generation, current_instance_id, volume_id, last_cluster_id, **shard_id**, last_shard_id（0.4.0）, pinned, pinned_by（0.4.0）, last_activity_at, stopped_at, archive_timer_reset_at（0.3.8）, archive_attempts（0.3.8）, archive_reason（0.4.0）, content_initialized_at（0.4.0，REL-073）, archived_at, deleted_at, purge_requested_at（0.4.0）, purged_at | `name` **无唯一约束**（OQ-013，FR-WS-022）；`INDEX(team_id, phase)`; `INDEX(shard_id) WHERE shard_id IS NOT NULL`; `INDEX(owner_user_id)`; `INDEX(phase, phase_deadline)`; `INDEX(phase, stopped_at)` |
| `workspace_instances` | id, workspace_id, cluster_id, shard_id（0.3.6，创建时写入、不可变）, provider_instance_ref, phase, supervisor_endpoint jsonb（`{host, port}`，不含 token）, supervisor_version, ide_url, resolved_config jsonb, resource_spec jsonb, started_at, stopped_at, stop_reason, exit_code | `UNIQUE(workspace_id) WHERE phase NOT IN ('STOPPED','FAILED')` (INV-WS-002) |
| `workspace_classes` | id, name, description, cpu_request, cpu_limit, memory_request, memory_limit, storage_gib, ephemeral_storage_gib, extended_resources jsonb, provider_extensions jsonb（0.3.6 由 provider_hints 改名）, status, price_hint（0.3.7 删除 `dedicated_team_ids`，PR-032） | `UNIQUE(name)`；`provider_extensions` 的键 ⊆ 目标 Provider 声明的 `provider_extension_keys` |
| `ides` | id, display_name, kind, image, launch_command, readiness_probe jsonb, default_port, enabled, plugin_name | — |
| `env_vars` | id, scope, owner_ref, name, value_enc, secret, repo_pattern | `UNIQUE(scope, owner_ref, name, repo_pattern)` |
| `port_exposures` | id, workspace_id, port, visibility, name, protocol, discovered | `UNIQUE(workspace_id, port)`；`CHECK(visibility IN ('private','team'))`（INV-WS-013） |
| `workspace_events` | id, txid（`xid8 DEFAULT pg_current_xact_id()`，0.4.0）, workspace_id, instance_id, time, type, message | 启动日志/事件时间线（FR-WS-020），保留 30 天；`INDEX(workspace_id, txid, id)`；`GetWorkspaceLogs(follow=true)` 按 `(txid, id)` 增量读取提交水位以下的行（db `WatermarkPredicate`，INV-OBS-006，0.4.0 常设检查发现） |
| `workspace_transfers`（0.4.0，P2，§5.8） | id, workspace_id, from_user_id, to_user_id, status（`PENDING`\|`ACCEPTED`\|`DECLINED`\|`CANCELLED`\|`EXPIRED`）, status_reason, requested_at, expires_at, decided_at | `UNIQUE(workspace_id) WHERE status = 'PENDING'`；`INDEX(to_user_id) WHERE status = 'PENDING'`；SM-WorkspaceTransfer |
| `ide_notifications`（0.3.7） | id, workspace_id, instance_id, payload jsonb（level/title/message/actions，不含机密）, created_at, delivered_at, outcome | IDE 内通知的投递队列（ADR-0020 补充 0.3.7）：Notifier 经 `IDENotificationQueue.Enqueue` 写入，所绑定 Shard 的租约持有者经 `ProviderClient.SendToSupervisor` 投递；实例非运行时记 `outcome=DROPPED`；保留 7 天 |
| （`idempotency_keys`） | — | 0.3.6 起归 `internal/core/db` 的幂等中间件（ADR-0020，ARCH-031），规则不变：TTL 24 h，`response` 不得包含一次性明文（NFR-SEC-010 (4)） |

## 5. 核心算法

### 5.1 Reconciler（ADR-0006）

```
reconcile(wsId):
  ws := load(ws, instance, volume, shard)   // 一次事务读取; 只有协调所有者执行，否则跳过：shardId 非空且 Shard 非 DECOMMISSIONED → 该 Shard 租约持有者；否则（shardId 为空，或 Shard 已强制退役、T24 待执行）→ global_lease 持有者（0.3.7）
  if ws.shardId != nil && shard.status == DECOMMISSIONED: -> T24（按 shard.forcedDecommissionReason）: 同一次写回中设定 phase、清空 volumeId/shardId/currentInstanceId、VolumeRegistry.MarkLost、route.delete；return   // 0.3.7（ARCH-045）
  switch (ws.desiredState, ws.phase):
    case (RUNNING, PENDING):          -> 若无 shard: 交给 Scheduler（绑定 shard 与 INSERT volume(CREATING)、写 volumeId 同一事务）; 若 Volume CREATING 且 shard 的 Agent UNREACHABLE 超过 pendingRebindAfter 或 shard 非 ACTIVE: Volume 记录置 FAILED、解绑重调度 (T23); 若 Volume CREATING: CreateVolume（幂等）; 若 volume READY: CreateInstance → PROVISIONING
    case (RUNNING, PROVISIONING):     -> 等待 Agent 事件; 超时 → FAILED(ProvisioningTimeout) + DeleteInstance
    case (RUNNING, INITIALIZING):     -> 等待 ideReady; 超时 → FAILED(InitTimeout)
    case (RUNNING, RUNNING):          -> 校验路由已发布; 校验 instance 存在 (对账)
    case (RUNNING, STOPPED):          -> 先经 Provider 一致性读确认上一个实例对象消失且卷已分离（0.3.7 对所有复用卷的启动生效，REL-039）；未确认 → 不推进，在 timeouts.volumeDetach 内置 VolumeDetaching（不告警），超时或 Provider 无法确认 → VolumeStillAttached 并告警（0.3.8，REL-050）→ 确认后预留配额(START) → PROVISIONING(复用 volume, 必须在所绑定 Shard)
    case (RUNNING, ARCHIVED):         -> 仅当 generation > observedGeneration（0.3.8，ARCH-056：T17/T24 回退之后不自动重试）: RESTORING: 选 (cluster, shard) → CreateVolume（大小 = max(归档快照元数据中的原卷大小, 当时有效 class 的存储)，0.4.0，PR-055）→ RestoreVolume；新 shardId ≠ last_shard_id 时在绑定写回中加 condition EndpointChanged（reason RestoredToNewShard，消息含新的 IDE 地址与 SSH 端点，0.4.0，DQ-23）
    case (RUNNING, FAILED):           -> 仅当 generation > observedGeneration（用户再次 start，0.3.8，ARCH-056）: 清 conditions → PENDING/PROVISIONING；volumeId 非空时卷守卫同 (RUNNING, STOPPED)（任何 FAILED 原因，REL-039/REL-050）；reason ∈ {ShardLost, ClusterLost} 时按请求中的恢复来源走 T18（EMPTY）或 T25（snapshotId），无恢复来源的 start 已在 API 被拒（§5.6）
    case (STOPPED|ARCHIVED, PENDING): -> T26（0.3.7，REL-042）：未绑定时照常调度与建卷，不创建实例；Volume READY → STOPPED；建卷失败或超时 → FAILED（T3）
    case (ARCHIVED, STOPPED):         -> T12：归档原因为 StoppedTimeout 时先复核 pinned：已固定且 pinned_by = owner → WorkspaceCommands.CancelArchive(SYSTEM, Pinned) 清回期望（PR-039；0.3.9 经命令入口，REL-064 (b)；0.4.0 只认 owner 本人的固定，用户裁决 1）；退避未到期则不动作；同一次写回中经 SnapshotOrchestrator.Create(tx, …) 插入 ARCHIVE 快照记录并写 phase=ARCHIVING（Agent 须 CONNECTED）；提交后 ExecSnapshot；归档失败（T14）后 archive_attempts+1，按 workspace.archive.retryBackoff 退避重试，达到 maxAttempts → WorkspaceCommands.CancelArchive(SYSTEM, RetryExhausted) 把期望清回 STOPPED 并告警（0.4.0，REL-067：不再经 Stop——Stop 对已停止者不改变状态）
    case (ARCHIVED, PROVISIONING|INITIALIZING|RUNNING): -> 0.4.0（用户裁决 2）：管理员的停止后归档（archive_reason=AdminRequested）；与 (STOPPED, RUNNING|…) 相同的停止序列（T8，condition AutoStopped/AdminArchive）；Agent UNREACHABLE 时不动作（排队）；到达 STOPPED 后按上一行推进 T12
    case (ARCHIVED, FAILED):          -> 0.4.0（T27，用户裁决 2）：仅 archive_reason=AdminRequested ∧ generation > observedGeneration ∧ volumeId 非空 ∧ Volume READY；先按 (RUNNING, STOPPED) 的卷守卫确认旧实例消失且卷已分离（VolumeDetaching/VolumeStillAttached）；之后与 T12 相同：同一次写回插入 ARCHIVE 快照记录并写 phase=ARCHIVING；失败按 T14 回到 STOPPED（卷保留）
    case (STOPPED|ARCHIVED, DELETED): -> T21（经 WorkspaceCommands.Restore 写入，0.3.8，ARCH-060）：volumeId 非空且 Volume READY → STOPPED；否则有 READY 归档快照 → ARCHIVED（volumeId 非空但 Volume 已 DELETING/DELETED 时一并清空 volumeId/shardId）；凡清空 shardId 的写回同时写 last_shard_id（0.4.0）
    case (STOPPED, RUNNING|INITIALIZING|PROVISIONING): -> 若所绑定 Shard 的 Agent UNREACHABLE: 不动作（排队的 stop，MS-02，FR-WS-021）; 否则 STOPPING: 撤路由 → StopInstance(grace)
    case (STOPPED, STOPPING):         -> 等待 STOPPED 事件; 优雅期满 → DeleteInstance（不使用 grace=0 强制删除）; Provider 确认实例对象消失 → STOPPED(ForcedStop); stopping 超时仍未确认 → 保持 STOPPING + condition StopUnconfirmed 并告警（state-machines §1.5）
    case (DELETED, *非终态*):          -> 若有 instance: 先 STOPPING 序列（所绑定 Shard 的 Agent UNREACHABLE 时不动作，等待重连，T19）; 然后 DELETING → DELETED；实例无法确认消失 → 保持 DELETING + DeleteUnconfirmed；PENDING 且 Volume CREATING → 等其 READY 或 FAILED 后再进入 DELETED（FAILED 时清空 volumeId/shardId，INV-WS-004）
    case (*, ARCHIVING/RESTORING):    -> 由 Archiver 子流程驱动, 失败回退（回退写回推进 observedGeneration，ARCH-056）；ARCHIVING 中快照 READY 后先 CAS 写 Volume DELETING 再 DeleteVolume，卷 DELETED 后写回 ARCHIVED（T13，先写意图，REL-053）；删卷在 timeouts.archiving 内无法确认 → 保持 ARCHIVING + DeleteUnconfirmed(ArchiveVolumeDelete) 并告警（0.3.9，REL-064）
  每次写回（0.4.0，REL-069 (3)，db spec §4.2 写回模式）: 先 SELECT … FROM workspaces WHERE id=? FOR UPDATE（SET LOCAL lock_timeout = db.session.writebackLockTimeout）；
           最后一条语句: UPDATE workspaces SET phase=?, observed_generation=generation, phase_deadline=? WHERE id=? AND phase=:readPhase AND generation=:readGeneration
           AND <db.ShardLeaseFence{ShardID: :s, Holder: :me, Epoch: :e}>
           （0.3.6 采纳，ARCH-024，ADR-0018 补充 §2；协调者为 global_lease 持有者时改为 AND <db.GlobalLeaseFence{Holder: :me}>，ADR-0018 补充 0.3.7 §1；0.3.8：谓词由 internal/core/db 构造，生成以 FOR SHARE 读取租约行的 EXISTS 片段，workspace 的 SQL 不直接写出租约表名，ARCH-054、REL-056；0 行 = 已失去所有权或状态已变，放弃本轮）
  副作用顺序（0.3.7，REL-042）：Provider 调用之前先以上述 CAS 写入幂等键与目标过渡态（T2 的 currentInstanceId+PROVISIONING、T12 的 snapshot+ARCHIVING 等），CAS 失败不发出调用；调用之后的写回（T10、T13 等）若 0 行，不重试写回，重读 (desiredState, phase, 实例/卷实际状态) 重新推导，副作用以同一幂等键重放或撤销
```

- 触发：outbox 事件（`workspace.*`、`runtime.instance.observed`、`runtime.volume.observed`、`runtime.shard.agent.changed`）、Agent 事件、`phase_deadline` 扫描（10 s）、周期全量（60 s/Shard）。
- 协调所有权：`shardId` 非空且该 Shard 非 `DECOMMISSIONED` → 该 Shard `shard_leases` 的持有者；否则 → `global_lease` 持有者（INV-WS-014、ADR-0018 §5 与补充 0.3.7 §1）。
- 幂等：Provider 调用使用 `instanceId`/`volumeId` 作为幂等键；重复调用 Provider 对已存在对象返回 `ALREADY_EXISTS` 视为成功。

### 5.2 Scheduler（FR-RT-004）

```
candidates := (cluster, shard) 对 WHERE cluster.status = ACTIVE AND shard.status = ACTIVE        // CORDONED/DRAINING 的 Cluster 与 Shard 从不入选，含恢复（T15/T25，0.3.9）
        AND shard.agentConnectivity = CONNECTED AND shard 无阻断 condition (ConfigDrift/IncompatibleAgent/ScopeConflict)
        AND shard.runningInstances < runtime.maxInstancesPerShard (NFR-SCA-006)      // 0.3.4：判定单元为 Shard（INV-RT-003）
filter: providerType 支持 class（class 的 providerExtensions 键 ⊆ 该 Provider 声明的 provider_extension_keys；0.3.7 更正原"providerHints 命名空间匹配"写法，PR-035）
        AND (team.boundClusterIds 空 OR cluster ∈ boundClusterIds) AND (cluster.boundTeamIds 空 OR team 或其祖先 ∈ cluster.boundTeamIds)     // INV-RT-004：只是调度范围（0.3.8 删除 dedicated-cluster 过滤，用户裁决）
        AND labels ⊇ team.clusterSelector ∪ request.clusterSelector
        AND snapshotStore 可访问 (若 source=SNAPSHOT 或 RESTORING)
已持有卷的工作空间: 不调度，沿用 ws.shardId（卷存续期间绑定不变）；该 Shard 不可用 → AGENT_UNAVAILABLE（start on STOPPED）
score (scheduler.scorer.v1 插件链, 默认; 对 (cluster, shard) 对打分):
        capacity: 按 ShardCapacity.source —— NODE_ALLOCATABLE/SCOPE_QUOTA: (allocatable - allocated)/allocatable * 50；
                  INSTANCE_COUNT_ONLY/UNKNOWN: (1 - running/maxInstancesPerShard) * 50；共享节点池的 Shard 不求和（ADR-0018 §9）
        pressure: 近期 Unschedulable 事件 → 短期降权 [Assumption]
        affinity: cluster == ws.lastClusterId ? +30 : 0
        region:   cluster.region == user.preferredRegion ? +20 : 0
        gateway:  shard.gatewayLastSeenAt 新鲜 +50（Gateway 离线不阻止绑定）
        spread:   该 Shard 绑定的非终态工作空间数越少越高
pick max; tie → 随机。
(class 的 providerExtensions 与 Shard 的放置提示 providerHints 按键合并为 CreateInstance/CreateVolume 的 provider_extensions，键冲突时以 Shard 为准；二者的键都限于 Provider 声明的白名单；OQ-028 decided，0.3.8，REL-055 (b))
同一事务：先 runtime.ClusterRegistry.LockForBinding(tx, shardID) 以 FOR SHARE 锁定并复核 Cluster 与 Shard（ACTIVE、Agent CONNECTED，否则换下一个候选；0.3.9，ARCH-064），再写 lastClusterId、shardId、INSERT volume(CREATING) 与 volumeId（ARCH-028）; 事件 workspace.scheduled{clusterId, shardId}
无候选 → FAILED(NoClusterAvailable) (PENDING 阶段)
```

`shardId` 与 `volumeId` 同时写入、同时清空（T3、T13 归档、T17 恢复失败、T22 清除、T23 解绑、T24 强制退役，SM-Workspace；INV-WS-014）；清空时把原值写入 `last_shard_id`，T15/T25 绑定到不同 Shard 时据此加 `EndpointChanged`（0.4.0）；卷仍为 `CREATING` 的 `PENDING` 在所绑定 Shard 失联超过 `pendingRebindAfter` 时解绑重调度（T23，Volume 记录置 `FAILED`，INV-STO-001 不阻止重建）；路由事件 `route.upsert/delete` 携带 `shardId`，只下发给该 Shard 的 Gateway（INV-WS-014）。

### 5.3 自动停止与超时（FR-WS-003/016/017）

- `inactivityTimeout` 取 Team 有效设置（平台默认 2 h，用户 2026-10-10 裁决 OQ-012，可配置并受平台上限约束）；测试一律注入超时值，不断言默认值。
- `last_activity_at` 由心跳更新（批量，每 Shard 每 10 s 一次 UPDATE，减少写放大）。
- 每 30 s 扫描 `RUNNING AND last_activity_at < now - timeout + 5m` → 由所绑定 Shard 的租约持有者经 `ProviderClient.SendToSupervisor` 直接发出 IDE 内倒计时提醒；`< now - timeout` → 经 `WorkspaceCommands.Stop(actor=SYSTEM, reason=Inactivity)` 写 `desiredState=STOPPED`（generation + 1，CAS）并加 condition；`phase` 由 reconcile 推进（ARCH-023）。`maxRunningDuration`、用户挂起与 Team 归档的系统停止走同一入口（0.3.9 起排空不再停止工作空间）。
- 固定（0.4.0，用户裁决 1）：`UpdateWorkspace` 把 `pinned` 置为 true 时记录 `pinned_by`；只有 `pinned_by = owner_user_id` 时才取消原因为 `StoppedTimeout` 的待定归档（同一事务经 `WorkspaceCommands.CancelArchive(actor, Pinned)`），T12 的 pinned 复核同样只认 owner 本人的固定；运维职能角色（经 `workspace.update`）或 Team 管理员固定只阻止此后的停止超时归档，不改变已写入的归档意图。
- 停止超时归档（0.3.7，ARCH-045；0.3.8，PR-039、REL-053）：协调者每 10 min 扫描 `STOPPED AND desired_state = STOPPED AND GREATEST(stopped_at, archive_timer_reset_at) < now - archiveAfterStoppedDays AND NOT pinned AND 无 ArchiveFailed(RetryExhausted)` → 经 `WorkspaceCommands.Archive(actor=SYSTEM, reason=StoppedTimeout)` 写 `desiredState=ARCHIVED`、`archive_attempts = 0` 与 condition `ArchivePending`（守卫 `phase = STOPPED ∧ desiredState = STOPPED`，且所绑定 Cluster 的 Provider 有 `snapshot` 能力、Cluster 配置了 SnapshotStore；不满足只加信息级 `ArchiveUnavailable`、不写期望），`ARCHIVING` 由 reconcile 推进（T12）。立即归档（`ArchiveWorkspace`）与管理员操作（`ArchiveShardWorkspaces`、`RetryArchive`）在 server 中经同一命令写入（0.3.9，FR-WS-006）。
- 排空（0.3.9 删除 0.3.8 的排空计时器，用户裁决）：所绑定 Shard 处于 `DRAINING` 时计时器不做任何特殊处理——不通知、不停止、不归档；读取工作空间时派生 `shard_retiring = true` 与 `archive_available`，控制台工作空间列表（状态标记）、详情页与 CLI（`idekube ws list/get` 的 `RETIRING` 标记与一行说明）显示"所在 Shard 即将退役"；文案按 `archive_available` 区分："可立即归档，之后启动会在其他 Shard 恢复，访问地址会改变"与"所在集群未启用归档，请联系平台管理员"（0.4.0，用户裁决 11，DQ-23，PR-053）；不发邮件、不发 IDE 内通知。
- 心跳缺失但 Agent 报告实例存在 → condition `Unreachable`，**暂停**无活动计时（避免误停）；缺失 > `unreachableForceStopAfter`（默认 30 min [Assumption]）→ 按策略强制停止。
- 控制面/Agent 断连期间：Agent 本地缓存最后心跳，重连后补报；controller 在某 Shard 的 Agent `UNREACHABLE` 期间暂停该 Shard 的不活动计时（恢复后以恢复时刻为基准），并把过渡态的 `phase_deadline` 按该 Shard 的累计失联时长顺延（`ProviderUnavailable` 的时长同样计入，REL-037），累计顺延超过 `runtime.maxDeadlineExtension` 后按 state-machines §1.5 的出边处理。会计字段 `workspaces.deadline_extended_total` 与 `shards.unreachable_since` 持久化，由协调者以条件更新写入，协调者易主后继续执行上限；截止扫描只要发现所绑定 Shard 的最近一次 Agent 心跳早于截止时间，就先顺延再判定（覆盖断连后 60 s 的判定窗口，REL-031）。
- 主备切换宽限：Shard 发生 Agent 切换（epoch 变化）后的 `failoverGracePeriod`（默认 2 min [Assumption]）内，Supervisor 心跳缺失不计入 `Unreachable`（FS-005），避免切换导致误停（NFR-AVL-008）。

### 5.4 Config Resolver（FR-WS-011）

合并顺序（后者覆盖前者）：平台默认 → Team 设置 → Project 覆盖 → `.idekube.yaml` → 工作空间自身的设置（`settings`：创建请求的显式参数，或之后在停止时经 `UpdateWorkspaceSettings` 写入的值，0.3.9）。0.4.0（PR-055）：解析结果记录每个字段的来源（`SETTINGS`、`PROJECT`、`TEAM_DEFAULT`、`PLATFORM_DEFAULT` 与来源 ID）——`GetWorkspace`/`ListWorkspaces` 以只读派生字段 `next_start_settings` 返回"下次启动将使用的 class 与 IDE 及其来源"（控制台显示如"class: large（继承自 Team 默认）"）；`WORKSPACE_CLASS_NOT_SUPPORTED` 与由有效 class 引起的 `QUOTA_EXCEEDED` 在 `details.source`/`details.sourceId` 中指明来源。内容初始化（0.4.0，REL-073）：只在 `content_initialized_at` 为空时按 `source` 初始化（克隆或从快照恢复），Supervisor 在初始化前清理上一次失败留下的平台创建目标目录（只限该目录，不触及其他内容），`Status.contentReady` 首次到达时写入 `content_initialized_at`；之后的每次启动（含 T18 以空卷重新开始）不再按 `source` 拉取代码。**每次启动时重新解析**（FR-WS-024，0.3.9 用户裁决）：class、IDE 在 `start` 命令写入时解析（配额按有效 class 预留，有效 class 不被所绑定 Cluster 的 Provider 支持 → `409 WORKSPACE_CLASS_NOT_SUPPORTED`），环境变量在下发 InstanceSpec 时合并，结果写入 WorkspaceInstance 的 `resolved_config` 与工作空间的 `workspace_class_id`/`ide_id`；Team 与 Project 侧的修改因此只在下次启动时生效，不影响运行中的实例。`source`（仓库与 ref）在创建时写入、只在第一次启动时用于克隆，之后不可更改。Team 级与 Project 级环境变量（含 Project 配置覆盖中的 env）在写入时按 `workspace.envPolicy.restrictedNamePatterns` 校验（不区分大小写，0.3.8），命中即 `400 ENV_VAR_NAME_RESTRICTED`（0.3.7，REL-044，FR-WS-008）；合并时再次过滤（防止受限名单扩展前写入的旧值生效），被过滤的变量在 `ResolvedConfig.warnings` 中注明；用户级变量与 `.idekube.yaml` 的 `env` 不受限。工作空间自身设置中的 `envOverrides`（0.4.0，PR-057 (3)、用户裁决 1）：由 owner 本人写入（创建请求或 `UpdateWorkspaceSettings`）时不受受限名单约束，与用户级变量同一信任级别；由其他持有 `workspace.settings.update` 的调用者（Team owner/admin）写入时受名单约束（`ENV_VAR_NAME_RESTRICTED`）；合并时的再次过滤只针对非 owner 写入的值（写入者记录在 settings 中）。`.idekube.yaml` 在 `INITIALIZING` 阶段由 Supervisor 读取并回传给控制面（因为需先克隆仓库）；控制面校验后下发 `ResolvedConfig`（含最终 tasks、ports、ide、env 引用）。`image` 字段若与 Team 允许的镜像仓库白名单不符 → `FAILED(ImageNotAllowed)`。`ports[].visibility` 只接受 `private`/`team`；`public` 按 `private` 处理并追加 `ConfigWarning`（C-016，ADR-0012）。

`.idekube.yaml` schema（v1）：

```yaml
# .idekube.yaml
version: 1
image: ghcr.io/acme/dev-base:1.4            # 或 { file: .idekube/Dockerfile }（NG-002: MVP 拒绝并给 ConfigWarning）
workspaceClass: large                        # 偏好，受 Team 限制
ide: vscode-web
tasks:
  - name: deps
    init: npm ci                             # 仅首次（创建/从快照恢复后不执行）
    command: npm run dev                     # 每次启动
    openMode: tab-after                      # IDE 终端布局提示
ports:
  - port: 3000
    name: web
    visibility: private                      # private | team（无 public：平台不提供匿名端口，C-016）
    onOpen: notify                           # notify | open-browser | ignore
env:
  NODE_ENV: development
vscode:
  extensions: [dbaeumer.vscode-eslint]
```

### 5.5 GC / Purger（FR-WS-004, FR-STO-005）

每 10 min：`DELETED AND (deleted_at < now - retentionDays OR purge_requested_at IS NOT NULL)` → `volumeId` 非空时 `DeleteVolume`（因强制退役已清空的不调用；所绑定 Shard 的 Agent 须 `CONNECTED`）→ 删除非 `retain` 快照 → `PURGED`；失败退避重试，condition `PurgeFailed`。`purge_requested_at` 只由管理员的 `PurgeShardDeletedWorkspaces` 经 `WorkspaceCommands.Purge` 写入（0.4.0，§5.7）。

### 5.6 Shard/Cluster 丢失后的处置与恢复来源（0.3.6，REL-026，用户裁决）

- workspace 实现 runtime 定义的回调接口 `ShardLossHandler.ApplyShardLoss(tx, shardID, reason)`：在强制退役的同一事务中，**只**为该 Shard 的全部绑定工作空间写期望状态（SMR-09；不写 `phase`）。逐个按当前期望选择命令（0.4.0，REL-067：不依赖对已停止者不改变状态的 `Stop`）：期望 `RUNNING` → `Stop(SYSTEM, ShardLost|ClusterLost)`；期望 `ARCHIVED`（任何 phase，含待定归档、`ARCHIVING` 与管理员的停止后归档）→ `CancelArchive(SYSTEM, ShardLost|ClusterLost)`；期望 `STOPPED` 或 `DELETED` → 不写；`phase ∈ {PENDING, RESTORING}` → 不写。结果：强制退役后不存在 `desiredState = ARCHIVED` 的 `FAILED` 工作空间。随后 `global_lease` 持有者的 reconcile 按 T24 在一次写回中设定 `phase`、清空 `volumeId`/`shardId`/`currentInstanceId`、经 `VolumeRegistry.MarkLost` 处置 Volume 记录（`CREATING` → `FAILED`，`READY`/`DELETING` → `DELETED`）、发布 `route.delete` 与 `workspace.phase.changed`；Notifier 据此经邮件通知 owner（FR-OBS-010）（0.3.7，用户裁决"管理操作只写期望状态"，ARCH-045）。
- 0.3.8 删除 `ShardDrainHandler` 的实现（ARCH-053）；0.3.9 起排空完全不涉及工作空间（§5.3）。
- `StartWorkspace` 对 `FAILED(ShardLost|ClusterLost)` 要求请求带 `recovery_source`：`{snapshot_id}`（该工作空间某个 `READY` 快照，T25 → `RESTORING`）或 `{empty: true}`（T18 → `PENDING`）；缺失时 `409 RECOVERY_SOURCE_REQUIRED`，`details` 列出可用快照及其 `createdAt`、是否早于最近一次停止。**不自动采用任何归档快照。** MS-01 没有快照能力（FR-WS-005 为 MS-02），可用快照列表恒为空，唯一可选的恢复来源是 `{empty: true}`；控制台的工作空间详情展示 `FAILED` 的原因、该说明与"以空卷重新开始"操作（0.3.7，PR-029）。

### 5.7 Shard 退役的管理员路径（0.4.0，用户裁决 2，FR-RT-015，REL-070、PR-054）

计划内退役必须能在不丢数据、不依赖每个 owner 行动的前提下完成。平台管理员（及持有相应权限的 `platform-workspace-operator`）对 `DRAINING` 的 Shard 依次：

1. `ListShardWorkspaces(shard)`（`cluster.read`）：列出仍绑定的全部工作空间与其 `RetirementBlocker`，`blocker_counts` 之和等于 `Shard.bound_workspaces`；`confined_team_ids` 提示需先调整调度范围的 Team。
2. `ArchiveShardWorkspaces(shard, stop_running)`（`workspace.archive.shard`）：每个工作空间一个短事务，子事务先经 runtime 的 `ClusterRegistry.LockShardStatus(tx, shardID)` 以 `FOR SHARE` 复核 Shard 仍为 `DRAINING`（与 `UncordonShard` 的 `FOR UPDATE` 串行化，ARCH-080；不再是 `DRAINING` 时停止，剩余项 `NOT_RUN`）；对 `STOPPED`、保留卷的 `FAILED`（T27）以及 `stop_running=true` 时的运行中工作空间写入 `AdminRequested` 归档意图。管理员归档意图不可被 owner 取消，owner 的 `start` 在其完成前返回 `ADMIN_ARCHIVE_PENDING`；owner 的 `delete` 照常接受。
3. `RetryArchive(shard)`：处理重试耗尽者；`ArchiveUnavailable` 的 Cluster 须先配置 SnapshotStore。
4. `PurgeShardDeletedWorkspaces(shard, confirm_shard_id, reason)`（`workspace.purge.shard`，只属于 platform-admin）：对保留期内仍持有卷的 `DELETED` 工作空间提前清除（显式确认、告警级审计；之后不能再 `RestoreDeletedWorkspace`）。
5. 余下 `TRANSITIONING` 者等待截止时间，`MANUAL_INTERVENTION` 者按 runbook 处置；`bound_workspaces = 0` 后 `DecommissionShard`。

**不受支持的做法**：人为断开或停止 Agent、等待失联超过 `forceDecommissionAfter` 后强制退役。强制退役会让其上全部卷数据丢失（T24），只用于 Shard/Cluster 真正丢失的场景（FR-RT-015，ADR-0018 补充 0.4.0，FS-057）。

### 5.8 所有权转移的发送与接收（0.4.0，用户裁决 6，FR-WS-013；SM-WorkspaceTransfer）

```
SendWorkspace(ws, toUser):          // perm: workspace.transfer.send
  守卫：ws 非 DELETED/PURGED；toUser ≠ owner；toUser 是 ws.team 的成员且在该 Team 持有 workspace.create（固定领域规则，WORKSPACE_TRANSFER_RECIPIENT_INVALID）；无 PENDING 转移（WORKSPACE_TRANSFER_PENDING）
  INSERT workspace_transfers(PENDING, from = owner, to = toUser, expires_at = now() + workspace.transfer.offerTtl)；审计 workspace.transfer_sent；outbox workspace.transfer.sent
ReceiveWorkspace(transfer):         // perm: workspace.transfer.receive；调用者 = transfer.to（固定领域规则，WORKSPACE_TRANSFER_NOT_RECIPIENT）
  SELECT … FROM workspace_transfers WHERE id = :t FOR UPDATE；非 PENDING / 过期 → WORKSPACE_TRANSFER_NOT_PENDING / WORKSPACE_TRANSFER_EXPIRED
  锁定 ws 行；ws.owner ≠ transfer.from → 置 CANCELLED(Stale)，WORKSPACE_TRANSFER_STALE
  phase ∈ {STOPPED, ARCHIVED} ∧ desired = phase，否则 WORKSPACE_NOT_STOPPED（运行中的实例持有原 owner 的凭据与用户级变量）
  tenancy.QuotaReserver.Reserve(tx, team, toUser, CREATE, …)（maxWorkspacesPerUser）
  WorkspaceCommands.Transfer：owner_user_id = toUser、清空 settings.envOverrides（原 owner 不受名单约束写入的变量不得在新 owner 的进程中生效）、generation+1；
  同一事务经 iam.RevocationWriter 写 WORKSPACE 撤销条目（原 owner 的工作空间访问 token 失效）；transfer → ACCEPTED；审计 workspace.transfer_received
Cancel（发送方，workspace.transfer.send）/ Decline（接收者，workspace.transfer.receive）：PENDING → CANCELLED / DECLINED
过期：global_lease 持有者每 10 min 把过期的 PENDING 置 EXPIRED
```

- 残余（已知并接受）：卷中的文件随工作空间一起转给接收者，可能含原 owner 放入的个人内容；接收前控制台提示接收者与发送者。
- `memberRemovalPolicy = TRANSFER_TO_OWNER` 的系统路径直接经 `WorkspaceCommands.Transfer`（actor `SYSTEM`），不经发送与接收；运行中的工作空间先按 `STOP` 停止，停止后再转移。

## 6. 配置项

```yaml
workspace:
  defaults:
    ide: vscode-web
    persistentDir: /workspace
    stopGracePeriod: 30s
  timeouts:
    pending: 5m
    provisioning: 10m
    initializing: 15m
    stopping: 2m
    archiving: 30m
    restoring: 15m
    deleting: 5m
    volumeDetach: 2m                        # 0.3.8（REL-050）：复用卷启动前等待卷分离的上限，超过即 VolumeStillAttached [Assumption]
  archive:                                  # 0.3.8（REL-053）
    retryBackoff: { initial: 10m, max: 6h } # T14 的指数退避 [Assumption]
    maxAttempts: 5                          # 达到后期望清回 STOPPED 并告警 [Assumption]
  transfer:
    offerTtl: 168h                          # 0.4.0：待接收所有权转移的有效期 [Assumption，A-012]
  heartbeat:
    interval: 30s
    missedThreshold: 6
    unreachableForceStopAfter: 30m
  reconcile:
    resyncInterval: 60s
    deadlineScanInterval: 10s
    maxConcurrentPerShard: 50
    failoverGracePeriod: 2m                 # NFR-AVL-008 [Assumption]
  gc:
    interval: 10m
  imageAllowList: ["^ghcr\\.io/acme/.*", "^registry\\.corp/.*"]   # 空 = 允许所有
  envPolicy:                                # 0.3.7（REL-044，FR-WS-008）：Team 级与 Project 级环境变量名的受限名单（glob）；0.3.8（REL-054）起不区分大小写匹配；平台配置可扩展
    restrictedNamePatterns:                 # 默认清单 [Assumption，A-012]：加载器、解释器启动与搜索路径类，shell 初始化与导出函数类，代理类，CA 信任类，包管理器源与配置类，配置目录与凭据代理类，以及平台保留前缀
      - "LD_*"            # LD_PRELOAD、LD_LIBRARY_PATH、LD_AUDIT 等
      - "DYLD_*"
      - "PATH"
      - "BASH_ENV"
      - "ENV"
      - "PROMPT_COMMAND"
      - "SHELLOPTS"
      - "PS4"
      - "PYTHONPATH"
      - "PYTHONSTARTUP"
      - "PYTHONHOME"
      - "NODE_OPTIONS"
      - "NODE_PATH"
      - "PERL5LIB"
      - "PERL5OPT"
      - "RUBYOPT"
      - "RUBYLIB"
      - "JAVA_TOOL_OPTIONS"
      - "_JAVA_OPTIONS"
      - "JDK_JAVA_OPTIONS"
      - "GIT_*"           # GIT_SSH_COMMAND、GIT_EXEC_PATH、GIT_CONFIG_* 等
      - "SSH_ASKPASS"
      - "BASH_FUNC_*"     # 0.3.8：导出的 shell 函数
      - "ZDOTDIR"
      - "INPUTRC"
      - "*_PROXY"         # 0.3.8：代理类（HTTP_PROXY、HTTPS_PROXY、ALL_PROXY、NO_PROXY、FTP_PROXY；匹配不区分大小写）
      - "SSL_CERT_FILE"   # 0.3.8：CA 信任类
      - "SSL_CERT_DIR"
      - "CURL_CA_BUNDLE"
      - "REQUESTS_CA_BUNDLE"
      - "NODE_EXTRA_CA_CERTS"
      - "PIP_*"           # 0.3.8：包管理器源与配置类
      - "UV_*"
      - "NPM_CONFIG_*"
      - "YARN_*"
      - "GOPROXY"
      - "GONOSUMDB"
      - "GONOSUMCHECK"
      - "GOSUMDB"
      - "GOPRIVATE"
      - "GOFLAGS"
      - "CARGO_*"
      - "RUSTUP_*"
      - "MAVEN_OPTS"
      - "GRADLE_OPTS"
      - "GEM_*"
      - "BUNDLE_*"
      - "COMPOSER_*"
      - "NUGET_*"
      - "CONDA_*"
      - "HOME"            # 0.3.8：配置目录与凭据代理类
      - "XDG_*"
      - "GNUPGHOME"
      - "SSH_AUTH_SOCK"
      - "DOCKER_CONFIG"
      - "KUBECONFIG"
      - "IDEKUBE_*"       # 平台保留
  configFileName: .idekube.yaml
  startupLogRetention: 720h
```

## 7. 依赖

| 依赖 | 用途 |
|---|---|
| tenancy | 授权、配额预留（含所有权接收时的接收者配额）、有效设置；workspace 实现 tenancy 定义的回调接口 `WorkspaceUsageCounter`、`ClassCatalogReader` 与 `WorkspaceImpactReader`（0.4.0，ADR-0020） |
| identity | `RevocationWriter`：所有权接收的同一事务写 `WORKSPACE` 撤销条目（0.4.0，用户裁决 3）；实例 token 签发（机制待 OQ-054 第 2 项） |
| runtime | `ProviderClient`（按 shardId 经 Agent 流）；Shard 生命周期、Agent 连通性与容量；绑定事务中的 `ClusterRegistry.LockForBinding`（0.3.9，ARCH-064）；批量退役操作子事务中的 `ClusterRegistry.LockShardStatus`（0.4.0，ARCH-080）；workspace 实现 runtime 定义的回调接口 `RuntimeEventSink`（实例、心跳、Shard 状态、Resync）与 `ShardLossHandler`（ADR-0020 与补充 0.3.7；0.3.8 删除 `ShardDrainHandler`） |
| db | `WorkspaceCommands` 的乐观锁、写回谓词 `db.ShardLeaseFence`/`db.GlobalLeaseFence`（0.3.8，ARCH-054） |
| storage | Volume/Snapshot 元数据与 Archiver 调用；workspace 实现 storage 定义的回调接口 `WorkspaceReader`（孤儿卷分类读取绑定与 `PURGED` 状态） |
| scm | StartContext 解析、git 凭据派生 |
| gateway | 路由发布接口 |
| observability | 审计（库部分）；workspace 写 `usage.workspace.*` outbox 事件供 Usage Meter 消费；observability 服务部分（L6）的 Notifier 调用 workspace 提供的 `IDENotificationQueue`（ADR-0020 补充 0.3.7） |
| plugin-framework | `scheduler.scorer.v1`、`ide.provider.v1` |

## 8. 生命周期

- server 启动：加载 Class/IDE 缓存；注册 NOTIFY 监听。
- controller 启动：获取 `shard_leases` 后对持有的 Shard 做全量 reconcile；全局 leader 启动 Scheduler/Archiver/GC/Timers，并协调 `shardId` 为空的工作空间。
- 关闭：停止接受新 reconcile；进行中的 Provider 调用由幂等性保证可被下一个持有者重放。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| Provider 调用超时/错误 | 记录 condition；指数退避重试（最多到 phase deadline）；超时 → FAILED |
| 某 Shard 的 Agent 断连 | 暂停该 Shard 的 reconcile 与不活动计时，过渡态截止时间按累计失联顺延（有上限）；工作空间 condition `AgentUnreachable`；同 Cluster 其他 Shard 不受影响（FS-034） |
| Shard 租约易主（epoch 变化） | 新持有者 Resync 后重新推导下一步，不盲目重放命令；旧持有者的写回因 DB 侧 epoch 条件影响 0 行（FS-037，ADR-0018 补充 §2） |
| 过渡态普通超时或累计失联超限 | 按 state-machines §1.5 的出边；`STOPPING`/`DELETING` 无法确认实例消失时停留并加 `StopUnconfirmed`/`DeleteUnconfirmed`，告警，按 runbook 处置 |
| 复用卷的启动时旧实例对象未确认消失或卷仍被挂载（任何 FAILED 原因或 `STOPPED`，0.3.7 扩展，REL-039），或 Provider 无法确认 | API 接受 `start`（只写期望）；协调器不推进，在 `timeouts.volumeDetach` 内加 `VolumeDetaching` 等待（不告警）；超时或无法确认 → `VolumeStillAttached` 并告警，按 runbook 处置；此后新的 `start` 被 API 以 `409 VOLUME_STILL_ATTACHED` 拒绝，直到该 condition 清除（0.3.8，REL-050） |
| 归档前提不满足（Provider 无快照能力或 Cluster 未配置 SnapshotStore） | 计时器不写归档意图，只加信息级 `ArchiveUnavailable`；立即归档与管理员操作返回 `409 ARCHIVE_UNAVAILABLE`（0.3.8，REL-053；0.3.9，PR-050） |
| 归档反复失败 | T14 退避重试；达到 `archive.maxAttempts` 后经 `CancelArchive(SYSTEM, RetryExhausted)` 把期望清回 `STOPPED`、`ArchiveFailed(RetryExhausted)` 并告警（不通知用户），停止超时计时器跳过它；管理员 `RetryArchive` 或用户 `start` 清除该 condition（0.3.8，REL-053；0.3.9，PR-046；0.4.0 改经 `CancelArchive`，REL-067） |
| 批量管理操作中途前提变化或部分失败 | 已提交的子项保留；响应逐项列出 `SUCCEEDED`/`SKIPPED`/`FAILED`/`NOT_RUN` 与原因；以同一 `Idempotency-Key` 重试时已完成的子项不重复写入（0.4.0，用户裁决 4） |
| owner 试图取消管理员归档或在其完成前启动 | `409 ADMIN_ARCHIVE_PENDING`；控制台说明"平台管理员正在迁移此工作空间，完成后启动会在新 Shard 恢复"（0.4.0，用户裁决 2） |
| 计划内退役中有人断开或停止 Agent | 不受支持；Shard 进入 `AgentUnreachable`，工作空间不可启停；恢复 Agent 后继续管理员路径（§5.7，FS-057） |
| 归档快照 READY 后删卷无法确认 | 保持 `ARCHIVING`，`timeouts.archiving` 后加 `DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）并告警，按 runbook 处置；Agent 可达后继续 T13（0.3.9，REL-064） |
| 失败或恢复失败后的工作空间 | 不自动重试；用户再次 `start`（`generation > observedGeneration`）才重新执行（0.3.8，ARCH-056） |
| `FAILED(ShardLost\|ClusterLost)` 的 `start` 未给出恢复来源 | `409 RECOVERY_SOURCE_REQUIRED`，列出可用快照（§5.6） |
| 配额预留失败 | API 返回 409，不创建任何记录 |
| `.idekube.yaml` 非法 | 默认配置 + `ConfigWarning` |
| init 任务失败 | 进入 RUNNING + `InitTaskFailed`（用户确认 OQ-017） |
| 所绑定 Shard 的 Agent `UNREACHABLE` 时收到用户 stop，或对有非终态实例者收到 delete | MS-01：`AGENT_UNAVAILABLE`，不写 desiredState；MS-02：写入 `desiredState` 排队，该 Shard 的 Agent 重连对账后执行（FR-WS-021）；系统发起的停止在任何里程碑都排队 |
| 所绑定 Shard 被排空 / 强制退役 | 排空：工作空间照常启停与访问，由用户或管理员显式归档后迁到其他 Shard（0.3.9，FR-RT-015；0.4.0 管理员路径见 §5.7）；强制退役：管理 RPC 只写期望状态，`global_lease` 持有者按 SMR-09/T24 推进，不自动采用归档（§5.6） |
| 实例对象存在但所有权标签不符 | 不判 `InstanceLost`；condition `OwnershipConflict`，告警（INV-RT-010） |
| 所绑定 Shard 的 Gateway 不可用 | 工作空间状态不变（SMR-06）；用户无法访问该 Shard 的工作空间；Scheduler 降低该 Shard 打分；告警（FS-028） |
| 镜像不在白名单 | FAILED(ImageNotAllowed) |
| 路由发布失败 | RUNNING 仍成立，但 condition `RouteUnpublished`；重试 |
| 控制器崩溃 | 下一次 reconcile 从 DB 状态继续（NFR-OPS-006） |

## 10. 并发规则

- **命令 × 当前状态矩阵**（0.4.0，REL-067；"无变化"指返回 200 且不改变任何状态）：

| 命令（调用者） | desired=RUNNING | desired=STOPPED，phase=STOPPED | desired=ARCHIVED，phase=STOPPED（待定归档） | desired=ARCHIVED，其他 phase（`ARCHIVING`、管理员停止后归档中的运行态、T27 前的 `FAILED`） | desired=STOPPED，phase=`FAILED` | phase=`ARCHIVED` |
|---|---|---|---|---|---|---|
| `Stop`（用户/系统） | 写 STOPPED | 无变化 | 无变化 | 无变化 | 无变化 | 无变化 |
| `Start`（用户） | 无变化（运行中）/ 新意图（FAILED、ARCHIVED，ARCH-056） | 写 RUNNING | 用户或计时器原因：写 RUNNING（取消归档）；管理员原因：`ADMIN_ARCHIVE_PENDING` | `ARCHIVING`：`WORKSPACE_BUSY`；管理员原因：`ADMIN_ARCHIVE_PENDING` | 写 RUNNING（T18） | 写 RUNNING（T15） |
| `Archive`（用户/计时器/管理员） | 管理员且 `stop_running`：写 ARCHIVED；否则 `WORKSPACE_NOT_STOPPED` | 写 ARCHIVED | 无变化 | 无变化 | 管理员且保留卷：写 ARCHIVED（T27）；否则 `WORKSPACE_NOT_STOPPED` | 无变化 |
| `CancelArchive(User\|Pinned)` | — | 无变化 | 写 STOPPED（管理员原因只接受 platform-admin） | `WORKSPACE_BUSY` / `ADMIN_ARCHIVE_PENDING` | 无变化 | `NO_PENDING_ARCHIVE` |
| `CancelArchive(RetryExhausted)`（SYSTEM） | — | — | 写 STOPPED，保留 `archiveAttempts` | — | — | — |
| `CancelArchive(ShardLost\|ClusterLost)`（SYSTEM） | — | — | 写 STOPPED | 写 STOPPED | — | — |
| `UpdateSettings` | `WORKSPACE_NOT_STOPPED` | 写入 | `WORKSPACE_NOT_STOPPED` | `WORKSPACE_NOT_STOPPED` | `WORKSPACE_NOT_STOPPED` | 写入 |

- 期望状态写入（API、系统与管理操作发起，0.3.6 统一经 `WorkspaceCommands`，ARCH-023；0.3.7 增加 `Archive` 与 `desiredState=ARCHIVED`，管理操作从不写 `phase`，ARCH-045）：`UPDATE workspaces SET desired_state=?, generation=generation+1 WHERE id=? AND generation=? AND phase IN (允许集合)`；0 行 → API 返回 `WORKSPACE_BUSY`/`CONFLICT`，系统写入重读后按新状态重新判定（例如用户已 `start` 则不活动停止作废）。用户 `stop`/`delete` 在同一事务内读取所绑定 Shard 的 Agent 连通性：`UNREACHABLE` 时 MS-01 拒绝（`AGENT_UNAVAILABLE`）、MS-02 照常写入；系统停止照常写入（FR-WS-021）。审计 actor：用户或 `SYSTEM`（带 reason）。
- 待定归档的取消（0.3.9，用户裁决，PR-045；0.4.0，用户裁决 1、2）：`CancelPendingArchive` 经 `WorkspaceCommands.CancelArchive` 在同一 CAS 中把期望改回 `STOPPED`、写 `archive_timer_reset_at = now`、`archive_attempts = 0` 并清除 `ArchivePending`（`ARCHIVING` 时 `WORKSPACE_BUSY`）；归档原因为 `AdminRequested`/`AdminRetry` 时只接受 platform-admin，其他调用者 `ADMIN_ARCHIVE_PENDING`。`stop` 对已停止的工作空间（含待定归档）不改变任何状态。`UpdateWorkspace` 由 owner 本人把 `pinned` 置为 true 时，若存在原因为 `StoppedTimeout` 的待定归档，同一事务经 `WorkspaceCommands.CancelArchive(actor, Pinned)` 取消（此时 `generation` 递增）。
- 批量操作（0.4.0，用户裁决 4，db spec §4.6）：`ArchiveShardWorkspaces`、`RetryArchive{shard_id}`、`PurgeShardDeletedWorkspaces`、`StopAllForTeam`、`StopAllForUser`、`ApplyMemberRemoval` 经 `db.BatchRunner` 为每个工作空间执行一个短事务（该事务写该工作空间的命令与它自己的审计），逐项返回结果；管理 RPC 的子事务以 `Idempotency-Key + "/" + workspaceId` 记录结果；Shard 前提在每个子事务中经 `LockShardStatus` 复核（ARCH-080）。
- 所有权转移（0.4.0）：`ReceiveWorkspace`、`CancelWorkspaceTransfer`、`DeclineWorkspaceTransfer` 与过期任务都先 `FOR UPDATE` 该 `workspace_transfers` 行，恰有一个生效；`ReceiveWorkspace` 另以 `generation` CAS 写工作空间，与 `start` 等命令串行化。
- 工作空间设置的修改（0.3.9，FR-WS-024）：`UpdateWorkspaceSettings` 经 `WorkspaceCommands.UpdateSettings`，条件 `phase IN ('STOPPED','ARCHIVED') AND desired_state = phase AND generation = :expected`，写入 `settings` 并 `generation + 1`；0 行 → `WORKSPACE_NOT_STOPPED` 或 `CONFLICT`。
- `start` 对 `phase ∈ {FAILED, ARCHIVED}` 的工作空间即使期望已是 `RUNNING` 也写一次（`generation + 1`），作为新的用户意图（0.3.8，ARCH-056）。
- `name`/`description` 不属于期望状态：更新不改变 `generation`、不触发 reconcile，以最后写入者为准（无运行时副作用，FR-WS-022）。
- 同一 Workspace 的 reconcile 单飞（per-workspace 互斥，内存锁 + DB 行条件更新双保险）。
- 每 Shard 并发 reconcile 上限 `maxConcurrentPerShard`。
- 只有协调所有者（`shardId` 对应 Shard 的租约持有者；`shardId` 为空或所绑定 Shard 已 `DECOMMISSIONED` 时为 `global_lease` 持有者）可对该工作空间执行 Provider 调用与 phase 写回；写回在 SQL 中以所持租约的条件强制（§5.1）。
- 心跳写入批量化，不与 reconcile 冲突（只更新 `last_activity_at`）。
- Scheduler 的绑定事务（T2、T15、T25）经 runtime 的 `ClusterRegistry.LockForBinding(ctx, tx, shardID)` 以 `FOR SHARE` 读取所选 Cluster 与 Shard 的行并复核其为 `ACTIVE`，与 cordon/drain/decommission/强制退役对这些行的 `FOR UPDATE` 串行化，保证 INV-WS-014 中"绑定的 Shard 非 `DECOMMISSIONED`"与 INV-RT-003 在并发下成立（0.3.8 序列化点；0.3.9 落到具名方法，ARCH-064）。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_workspace_phase_current` | gauge | team_id(可选高基数开关), phase |
| `idekube_workspace_phase_transitions_total` | counter | from, to, reason |
| `idekube_workspace_start_duration_seconds` | histogram | kind(cold/warm/restore), shard_id |
| `idekube_workspace_stop_duration_seconds` | histogram | forced |
| `idekube_workspace_failures_total` | counter | reason |
| `idekube_workspace_reconcile_duration_seconds` | histogram | shard_id, result |
| `idekube_workspace_reconcile_queue_depth` | gauge | shard_id |
| `idekube_workspace_phase_deadline_extended_seconds_total` | counter | shard_id |
| `idekube_workspace_reconcile_drift_total` | counter | kind(instance_lost/orphan) |
| `idekube_workspace_scheduler_decisions_total` | counter | outcome |
| `idekube_workspace_phase_deadline_exceeded_total` | counter | phase |
| `idekube_workspace_volume_detach_wait_seconds` | histogram | shard_id, outcome(detached/stuck)（0.3.8，REL-050） |
| `idekube_workspace_archive_pending` | gauge | reason（期望 `ARCHIVED` 而 `phase = STOPPED` 的工作空间数，0.3.8，REL-053） |
| `idekube_workspace_archive_pending_age_seconds` | gauge | reason（其中最长的等待时长） |
| `idekube_workspace_archive_attempts_total` | counter | outcome(succeeded/failed/exhausted) |
| `idekube_workspace_shard_retirement_blockers` | gauge | shard_id, blocker（0.4.0：`DRAINING` Shard 上按 `RetirementBlocker` 分类的工作空间数，REL-070） |
| `idekube_workspace_batch_items_total` | counter | operation, outcome（0.4.0：批量管理操作的逐项结果） |
| `idekube_workspace_archive_desired_mismatch` | gauge | —（0.4.0，REL-067 巡检项：`ArchiveFailed(RetryExhausted)` 而期望不是 `STOPPED`，或 `FAILED` 而期望为 `ARCHIVED` 且非管理员归档的工作空间数，应恒为 0） |

审计：`workspace.create|start|stop|delete|restore|snapshot|pin|unpin|update|settings_updated`、`workspace.transfer_sent|transfer_received|transfer_cancelled|transfer_declined|transfer_expired`（0.4.0，取代 `workspace.transfer`）、`workspace.purge_requested`（0.4.0，告警级，含 actor 与 reason）、`workspace.archive_requested`（0.3.9，立即归档与管理员操作，含 reason 与 actor）、`workspace.archive_cancelled`（0.3.8）、`workspace.archive_retried`（0.3.9）、`workspace.archive_retry_exhausted`（0.3.8）、`workspace.shard_archive_requested`（0.3.9，`ArchiveShardWorkspaces`，含 Shard 与写入/跳过的数量）、`workspace.port.exposed|visibility_changed`、`workspace.auto_stopped`、`workspace.archived|restored`、`workspace.purged`、`envvar.created|updated|deleted`、`workspace_class.created|updated|deprecated|deleted`（0.3.9 补 `deleted`，PR-049）。

## 12. 验收标准（指针）

AC-WS-*（含 0.3.9 的 AC-WS-027~029、0.4.0 的 AC-WS-030）、AC-INV-WS-*、AC-NET-011（Shard 绑定）、AC-RT-017/018/029、AC-TEN-023、FS-003 ~ FS-010、FS-028、FS-034、FS-044、FS-054、FS-057。

## 13. 开放问题

- OQ-017：**已裁决（decided, 2026-10-10）**——init 任务失败不阻止进入 RUNNING，附 `InitTaskFailed` condition。
- OQ-028：**已裁决（decided，用户 2026-10-10 批注"✅"，2026-10-15 确认）**——Shard 可选携带放置提示 `providerHints`，工作空间在持有卷期间绑定 Shard，退役以排空/强制退役处理（ADR-0018；0.3.9 起计划内退役为"排空 → 显式归档 → 退役"）。
- OQ-045：多 Shard 的交付里程碑（默认 MS-03）。
