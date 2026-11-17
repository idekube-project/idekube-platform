# 状态机

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 状态机 |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [domain-model.md](domain-model.md), [../01-requirements/functional-requirements.md](../01-requirements/functional-requirements.md) |

> 0.7.4 变更（所有者 2026-11-02 批准租约时钟修复，并授权本 session 的架构取舍）：协调写回的租约有效性改为取得共享行锁之后按实际数据库时间判定，谓词由 db 构造并保留锁至事务结束（ADR-0018 补充 0.7.4）。
> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：SM-PlatformRecovery 的 `POSITION_AHEAD` 只来自平台自持的位置，由 proposed 改为 decided。
> 0.7.2 变更（proposed，OQ-096）：SM-PlatformRecovery 的强证据 `POSITION_AHEAD` 只来自平台自持的位置（ADR-0030 补充 0.7.2）。
> 0.7.1 变更（MS-00 收尾）：命令的错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准）；`generation` CAS 失败为 `ABORTED`，过渡态中的冲突命令为 `UNAVAILABLE/WORKSPACE_BUSY`，`FAILED_PRECONDITION` 映射为 HTTP 400。
> 0.7.0 变更（ADR-0037，身份按 realm 隔离）：SM-User 的注销动作写明删除 Identity；新增"跨 realm 迁移"行（不改变用户状态，`IDP_DEPROVISIONED` 改记为 `MANUAL`）。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：SM-PlatformRecovery `RECONCILING → NORMAL` 的无记录实例处置含 `strayStopTimeout` 超时转为按工作空间阻塞（ADR-0036 补充 0.6.5，REL-102）。
> 0.6.3 变更（所有者 2026-10-17 裁决）：启动命令的通用守卫 (2) 恢复 `SHARD_RECONCILING`（OQ-067 decided，ADR-0036），SM-PlatformRecovery 的 `RECONCILING` 拒绝未对账 Shard 上的新建/启动/恢复，Shard 对账包含无记录实例的处置；SM-Template 标题注明 WorkspaceTemplate 与 LATEST。
> 0.6.1 变更（所有者裁决 11）：SM-PlatformRecovery 的 `RECONCILING` 不再要求重新登录（§13，ADR-0033）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 1/4/7/8）：SM-PlatformRecovery 改写为 `NORMAL`/`RECONCILING` 两状态与 `hold` 标记，由数据库世代变更自动进入、按范围对账后自动退出（§13，ADR-0030；`SUSPECTED`/`RECOVERING`/`RECONCILED` deprecated）；T4 的确认改为 Shard CA 证书的 mTLS（ADR-0028）；T2/T15/T18/T25 的启动守卫增加 `SHARD_RECONCILING`；T22 增加 `deletion_not_before`；T28 要求当前世代的完整列表；SM-Template 的版本改为语义化版本、撤回需先有更高的修复版本、工作空间不降级（§14，ADR-0025 补充 0.6.0）；SMR-10 逐项列出受约束的执行者。
> 0.5.0 变更（所有者 issue #1~#6，2026-10-16）：SM-Workspace 的 T4/T6 改为以 Supervisor sidecar 与主容器的健康为依据（ADR-0024），启动命令增加模板组合校验与 `RecoveryReviewRequired` 守卫（ADR-0025、ADR-0022），新增 T28（恢复后对账确认卷丢失 → `FAILED(VolumeLost)`），T18/T25 的恢复来源要求扩展到 `VolumeLost`；SM-OrphanVolume 改写（只有 `KNOWN_DELETED` 可自动删除、删除闸门、完整列表，ADR-0027）；新增 SM-PlatformRecovery（§13，ADR-0022）与 SM-Template（§14，ADR-0025）；新增 SMR-10。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：管理员的迁出路径——`AdminRequested` 的归档意图可写入运行中的工作空间（T8 先停止、T12 再归档）与保留卷的 `FAILED` 工作空间（新增 T27），不可由 owner 取消；`DELETED` 且持卷者可由管理员请求提前清除（T22）（用户裁决 2，REL-070）；系统路径改经 `CancelArchive`（T14、SMR-09，REL-067）；只有 owner 本人的固定取消待定归档（T12，用户裁决 1）；`EndpointChanged`（T15/T25）与内容初始化标记（T18，REL-073）；写回先锁工作空间行、强制退役的加锁顺序加入 `workspaces`（SMR-09，REL-069）；新增 SM-TeamMove 与 SM-WorkspaceTransfer（用户裁决 6）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：归档与 Shard 无关——T12 的归档意图只来自停止超时、owner 的立即归档与管理员的 `ArchiveShardWorkspaces`/`RetryArchive`，删除 reason `ShardDrain` 与排空停止（T8）；取消待定归档改为独立命令，`stop` 对已停止的工作空间纯幂等（§1.4）；T14 写明 `archiveAttempts` 的清零时机与重试耗尽后的恢复路径；T13 删卷无法确认时停留在带 `DeleteUnconfirmed` 的人工处置态（§1.5，REL-064）；T12 的 `pinned` 复核经 `WorkspaceCommands` 写入（REL-064 (b)）；T11 允许所绑定 Shard/Cluster 为 `DRAINING`，T2/T15/T25 只选 `ACTIVE` 的 Shard 并经 runtime 的 `ClusterRegistry.LockForBinding` 在绑定事务中加锁（ARCH-064）；新增工作空间设置的修改命令（FR-WS-024）；SM-Shard/SM-Cluster 的 `DRAINING` 只表示不再放置，可 `uncordon` 回 `ACTIVE` 或直接 decommission，删除"无绑定后自动回 `CORDONED`"；强制退役与获取的加锁顺序统一为先 `shards` 后 `shard_leases`（SMR-09）。
> 0.3.8 变更：§1.4 增加"从失败回退的状态出发只在 `generation > observedGeneration` 时转换"（ARCH-056）、`global_lease` 持有者标识每次获取唯一且写回时共享锁定租约行（REL-056）、写回条件由 `internal/core/db` 的谓词构造（ARCH-054）、`stop` 可取消待定的自动归档（PR-039）；T11/T18 的卷守卫改为协调器中的有界等待（`VolumeDetaching`）与超时后的人工处置（`VolumeStillAttached`，REL-050）；T12 增加快照能力与 SnapshotStore 前提、`pinned` 复核（REL-053、PR-039）；T13 先写意图再删卷（REL-053）；T14 规定退避与上限（REL-053）；T17、T24 的回退写回推进 `observedGeneration`（ARCH-056）；T21 改经 `WorkspaceCommands.Restore`（ARCH-060）；T24 删除"`desiredState=STOPPED`"的残留（ARCH-059 (1)）；SM-Shard/SM-Cluster 的 `DRAINING` 由 Shard 租约持有者的计时器推进（ARCH-053）。
> 0.3.7 变更（用户裁决"管理操作只写期望状态"，ARCH-045；REL-039/042/046、ARCH-051）：`desiredState` 增加 `ARCHIVED`，T12 改为由期望状态驱动；T24 改为由 `global_lease` 持有者的协调器推进，强制退役的管理 RPC 只写期望状态（SMR-09 改写）；T19 与 SMR-01 写明 `DELETING` 也由协调器推进；T11/T18 对所有复用卷的启动统一要求确认旧实例消失且卷未挂载；T21 增加卷存在守卫；新增 T26（`PENDING` 且期望为非运行状态）；§1.4 增加副作用后写回失败时的收敛规则与 `global_lease` 写回条件；SM-WorkspaceInstance 删除"强制删除超时"；SM-Volume 写明强制退役时按来源状态的目标状态。
> 0.3.6 变更：SM-Workspace 改写 T4/T8/T10/T11/T18/T19/T23/T24，新增 T25 与 §1.5（过渡态 × 超时/失联超限的完整出边表，REL-024）；`desiredState` 只经单一命令入口写入（ARCH-023）；Volume 与 `volumeId` 在绑定 Shard 的同一事务中写入（ARCH-028）；强制退役不再自动采用归档（REL-026）；SM-User 新增 IdP 重新启用后的自动解封（OQ-029）；SM-Cluster 新增 `PENDING → DECOMMISSIONED`、强制退役改为对全部 Shard 执行 SMR-09（ARCH-029、PR-018）；SM-Shard 强制退役要求失联超过阈值（REL-026）。
> 约定：每个状态机有 ID `SM-<Entity>`；状态名为 UPPER_SNAKE；转换标注 `触发者: 事件 [守卫] / 动作`。触发者 ∈ {User, Controller, Runtime, Timer, Admin}。所有转换都必须产生 `*.phase.changed` 事件与审计记录（FR-WS-019）。

## 1. SM-Workspace：Workspace 生命周期状态机（核心）

### 1.1 状态枚举 `WorkspacePhase`

| 状态 | 含义 | 占用计算 | 占用卷 | 计入 `maxWorkspaces` | 计入 `maxRunning` |
|---|---|---|---|---|---|
| `PENDING` | 已创建，等待调度（选择 Cluster 与 Shard、创建卷） | 否 | 无或创建中 | ✓ | ✓ |
| `PROVISIONING` | Provider 正在创建实例（镜像拉取、容器启动） | ✓ | ✓ | ✓ | ✓ |
| `INITIALIZING` | Supervisor 已连接，正在克隆/恢复内容、执行 init 任务、启动 IDE | ✓ | ✓ | ✓ | ✓ |
| `RUNNING` | IDE 就绪，可访问 | ✓ | ✓ | ✓ | ✓ |
| `STOPPING` | 正在优雅停止实例 | ✓ | ✓ | ✓ | ✓ |
| `STOPPED` | 实例已销毁，卷保留 | 否 | ✓ | ✓ | 否 |
| `ARCHIVING` | 正在创建归档快照并释放卷 | 否（辅助实例） | ✓ | ✓ | 否 |
| `ARCHIVED` | 卷已释放，内容在归档快照 | 否 | 否 | ✓ | 否 |
| `RESTORING` | 正在从归档快照（或 T25 中用户选定的快照）恢复卷 | 否 | 创建中 | ✓ | ✓ |
| `FAILED` | 启动失败或所绑定 Shard/Cluster 被强制退役；卷（若有）保留 | 否 | 可能 | ✓ | 否 |
| `DELETING` | 正在停止实例并软删除 | 可能 | 若进入前持有则 ✓ | ✓ | 否 |
| `DELETED` | 软删除，保留期内可恢复（P1） | 否 | 若进入前持有则 ✓（直到 purge） | 否 | 否 |
| `PURGED` | 硬删除完成（仅审计可见） | 否 | 否 | 否 | 否 |

### 1.2 状态图

```mermaid
stateDiagram-v2
  [*] --> PENDING : User: create / 配额原子扣减
  PENDING --> PROVISIONING : Controller: cluster selected, volume READY / Provider.CreateInstance
  PENDING --> FAILED : Controller: no cluster / volume failed / timeout(5m)
  PENDING --> STOPPED : Controller: desiredState ≠ RUNNING ∧ volume READY (T26)
  PROVISIONING --> INITIALIZING : Runtime: 主容器已启动且 Agent 已连接 sidecar (T4)
  PROVISIONING --> FAILED : Runtime: image pull failed / crash / Controller: timeout(10m)
  PROVISIONING --> STOPPING : User: stop
  INITIALIZING --> RUNNING : Runtime: 主服务健康且内容就绪 (T6)
  INITIALIZING --> FAILED : Runtime: content init failed (repo access denied) / timeout(15m)
  INITIALIZING --> STOPPING : User: stop
  RUNNING --> STOPPING : User: stop / Timer: inactivity / Timer: maxDuration / System: user suspended / Admin: 停止后归档（desiredState=ARCHIVED，0.4.0）
  RUNNING --> FAILED : Runtime: instance lost (对账发现) / crash
  STOPPED --> FAILED : Controller: 恢复后对账确认卷丢失 (T28，0.5.0)
  STOPPING --> STOPPED : Runtime: instance terminated (含优雅期满后经 Provider 删除并确认消失)
  STOPPED --> PROVISIONING : User: start [volume cluster READY]
  STOPPED --> ARCHIVING : Controller: desiredState=ARCHIVED（停止超时 / 立即归档 / 管理员操作，经命令入口写入）(T12)
  STOPPED --> DELETING : User: delete
  ARCHIVING --> ARCHIVED : Controller: snapshot READY & volume deleted
  ARCHIVING --> STOPPED : Controller: snapshot failed (卷保留, condition ArchiveFailed)
  ARCHIVED --> RESTORING : User: start
  ARCHIVED --> DELETING : User: delete
  RESTORING --> PROVISIONING : Controller: volume restored
  RESTORING --> ARCHIVED : Controller: restore failed (condition RestoreFailed)
  FAILED --> PROVISIONING : User: start (retry) [volume exists or recreate]
  FAILED --> PENDING : User: start (retry) [no volume; ShardLost/ClusterLost 时须选择空卷]
  FAILED --> RESTORING : User: start [ShardLost/ClusterLost, 显式选定快照] (T25)
  FAILED --> DELETING : User: delete
  FAILED --> ARCHIVING : Controller: desiredState=ARCHIVED（管理员迁出，保留卷）(T27，0.4.0)
  RUNNING --> DELETING : User: delete / 先执行 stop 序列
  DELETING --> DELETED : Controller: instance gone (卷保留)
  DELETED --> STOPPED : Admin/Owner: restore [within retention ∧ volume READY] (P1, T21)
  DELETED --> ARCHIVED : Admin/Owner: restore [within retention ∧ 无卷 ∧ 有 READY 归档快照] (P1, T21)
  DELETED --> PURGED : Timer: retention expired / GC: volume & snapshots deleted
  PURGED --> [*]
```

### 1.3 转换表（含守卫与动作）

| # | 从 | 到 | 触发 | 守卫 | 动作 | 关联 |
|---|---|---|---|---|---|---|
| T1 | — | `PENDING` | User `create` | 权限 `workspace.create`；配额（事务内） | 创建 Workspace(`desiredState=RUNNING`, generation=1)；事件 `workspace.created` | FR-WS-001, NFR-ISO-002 |
| T2 | `PENDING` | `PROVISIONING` | Controller | 已绑定 Shard 且 Volume `READY`（或 source=SNAPSHOT 时恢复完成）。绑定发生在同一 `PENDING` 内：Scheduler 选中 `ACTIVE` 的 Cluster 与其一个 `ACTIVE` 且 Agent `CONNECTED` 的 Shard 后，在**同一事务**中先经 runtime 的 `ClusterRegistry.LockForBinding(tx, shardID)` 以 `FOR SHARE` 锁定并复核 Cluster 与 Shard 行（0.3.9，ARCH-064），再写入 `lastClusterId`、`shardId`、`INSERT volume(CREATING)` 与 `volumeId`（ARCH-028），之后才发出 `CreateVolume` | 创建 WorkspaceInstance(`PENDING`，`shardId` = 工作空间的 `shardId`，不可变)；`Provider.CreateInstance` | FR-RT-004, FR-STO-001, FR-NET-011 |
| T3 | `PENDING` | `FAILED` | Controller | 无 Cluster / Volume 失败 / 超时 5 min | reason ∈ {`NoClusterAvailable`, `VolumeCreateFailed`, `SchedulingTimeout`}；Volume 记录（若有）置 `FAILED`；`volumeId=null`、`shardId=null`（INV-WS-014） | FR-WS-018 |
| T4 | `PROVISIONING` | `INITIALIZING` | Runtime | 0.6.0 改写（ADR-0028）：Provider 报告主容器已启动（原生 sidecar 已先就绪并已取得 Shard 工作负载 CA 签发的证书），且本 Shard 的活跃 Agent 已经 mTLS 连接该实例的 Supervisor（`WatchStatus` 建立，对端证书的实例标识与该实例一致） | 记录 `supervisorEndpoint{host, port}`；Agent 经 `InitContent`/`ApplyTasks` 下发内容初始化与任务；工作空间机密已在 `CreateInstance` 时按 ADR-0024 决策 5 写入实例作用域的 Secret | FR-RT-006 |
| T5 | `PROVISIONING` | `FAILED` | Runtime / Timer | 镜像拉取失败 / 容器崩溃 / 超时 10 min | `Provider.DeleteInstance`；reason ∈ {`ImagePullFailed`, `InstanceCrashed`, `ProvisioningTimeout`} | NFR-AVL-007 |
| T6 | `INITIALIZING` | `RUNNING` | Runtime | 0.5.0 改写（ADR-0023 C7、ADR-0024）：Supervisor 报告主容器 `/health` 中模板 `mainService` 为 healthy，且内容已就绪（`contentReady`；`contentInitializedAt` 已写入或来源为 `NONE`）；0.6.0：Supervisor 的工作空间入口已就绪（ADR-0029） | 写 `ideUrl`（模板默认入口的路径）；Gateway 路由表加入（路由事件不含任何凭据，Gateway 经 Agent 中继的 `WatchRoutes` 取得，INV-OBS-007）；开始计量；事件 | FR-WS-010 |
| T7 | `INITIALIZING` | `FAILED` | Runtime / Timer | 内容初始化失败（仓库拒绝、快照损坏）/ 超时 15 min | 删除实例；reason ∈ {`RepositoryAccessDenied`, `SnapshotRestoreFailed`, `InitTimeout`} | FR-WS-018 |
| T8 | `RUNNING` / `PROVISIONING` / `INITIALIZING` | `STOPPING` | User `stop` / Timer / Admin / System | `desiredState=STOPPED`，或 `desiredState=ARCHIVED` 且归档原因为 `AdminRequested`（管理员的停止后归档，0.4.0，用户裁决 2；condition `AutoStopped` 的 reason `AdminArchive`，到达 `STOPPED` 后按 T12 归档）；非 `DELETING`；所绑定 Shard 的 Agent 非 `UNREACHABLE`。Agent `UNREACHABLE` 时：**用户**的 `stop` 在 MS-01 被拒（`AGENT_UNAVAILABLE`），在 MS-02 被接受并先写 `desiredState`；**系统**发起的停止（不活动、`maxRunningDuration`、用户挂起、Team 归档；0.3.9 起排空不再停止工作空间）在任何里程碑都先写 `desiredState`（排队），本转换在该 Shard 的 Agent 重连对账后执行（FR-WS-021，REL-024） | `Provider.StopInstance`（优雅期 30 s）；condition `AutoStopped` 若非用户触发 | FR-WS-002/003/016/021 |
| T9 | `RUNNING` | `FAILED` | Runtime 对账 | Provider 报告实例崩溃；或实例不在本 Shard 列表中**且**按确定性名称直读确认不存在（存在但所有权标签不符 → condition `OwnershipConflict`，不走本转换，INV-RT-010） | reason `InstanceLost`；卷保留；Gateway 路由移除 | FR-RT-008, FR-RT-014 |
| T10 | `STOPPING` | `STOPPED` | Runtime / Controller | Provider 确认实例对象已消失。优雅期满仍未退出时，controller 请求 Provider 删除实例对象（K8s：带优雅期的删除，**禁止** `gracePeriodSeconds=0` 的强制删除，REL-025），对象消失后才转入 | 结束计量；`stoppedAt=now`；Gateway 路由移除；超过优雅期才消失的加 condition `ForcedStop`；`stopping` 超时仍未确认消失 → 不转换，见 §1.5 | NFR-PERF-005 |
| T11 | `STOPPED` | `PROVISIONING` | Controller（`desiredState=RUNNING`，由用户 `start` 经命令入口写入） | 命令写入时：期望不是原因为 `AdminRequested`/`AdminRetry` 的 `ARCHIVED`（否则 `FAILED_PRECONDITION/ADMIN_ARCHIVE_PENDING`，0.4.0）；清除 condition `EndpointChanged`；所绑定 Shard 生命周期 ∈ {`ACTIVE`, `CORDONED`, `DRAINING`}（0.3.9：排空中的 Shard 上已绑定的工作空间照常启动）且 Agent `CONNECTED`（否则 `AGENT_UNAVAILABLE`）；Cluster 生命周期 ∈ {`ACTIVE`, `CORDONED`, `DRAINING`}；配额 `maxRunning`（事务内，按本次启动解析出的有效 class，FR-WS-024）；有效 class 不被所绑定 Cluster 的 Provider 支持 → `FAILED_PRECONDITION/WORKSPACE_CLASS_NOT_SUPPORTED`。协调器推进前：**复用卷的启动一律**先由 Provider 以一致性读确认上一个实例对象已消失且卷已分离（`DescribeInstance` 不存在、`DescribeVolume.attached=false`）；尚未确认时不推进，在 `workspace.timeouts.volumeDetach`（默认 2 min [Assumption，A-012]）内加 condition `VolumeDetaching` 并继续等待（正常的停止后立即启动走这条路径，不告警）；超过该时限仍未确认，或 Provider 无法确认，则改为 condition `VolumeStillAttached` 并告警，按 runbook 人工处置（REL-025、REL-039；0.3.8 统一为协调器守卫，REL-050）。API 只在 DB 中已有 `VolumeStillAttached` 时以 `FAILED_PRECONDITION/VOLUME_STILL_ATTACHED` 拒绝新的 `start` | 复用 Volume；新 WorkspaceInstance | FR-RT-004, UC-006 |
| T12 | `STOPPED` | `ARCHIVING` | Controller | `desiredState=ARCHIVED`。归档意图只由以下来源经 `WorkspaceCommands.Archive` 写入，**与 Shard 生命周期无关**（0.3.9，用户裁决）：(a) 计时器在 `now - max(stoppedAt, archiveTimerResetAt) > archiveAfterStoppedDays`、`!pinned` 且无 `ArchiveFailed(RetryExhausted)` 时写入（actor `SYSTEM`，reason `StoppedTimeout`）；(b) owner 的 `ArchiveWorkspace`（reason `UserRequested`）；(c) 管理员的 `ArchiveShardWorkspaces`（reason `AdminRequested`，所绑定 Shard 须为 `DRAINING`；0.4.0 起也可写入运行中的工作空间（经 T8）与保留卷的 `FAILED` 工作空间（经 T27），owner 不能取消）与 `RetryArchive`（reason `AdminRetry`）。写入守卫：`phase = STOPPED ∧ desiredState = STOPPED`，且所绑定 Cluster 的 Provider 声明 `snapshot` 能力、Cluster 配置了 `snapshotStoreId`——不满足时计时器不写入、只加信息级 condition `ArchiveUnavailable`，(b)(c) 返回 `FAILED_PRECONDITION/ARCHIVE_UNAVAILABLE`（0.3.8，REL-053）；写入同时加 condition `ArchivePending`、`archiveAttempts = 0`。推进时：所绑定 Shard 的 Agent `CONNECTED`；reason 为 `StoppedTimeout` 时协调器在推进前再次确认固定状态：已固定且固定者为 owner 本人（`pinnedBy = ownerUserId`）则不推进，并经 `WorkspaceCommands.CancelArchive(actor=SYSTEM, reason=Pinned)` 清回期望（0.3.8，PR-039；0.3.9 写明经命令入口，REL-064 (b)；0.4.0 只认 owner 本人的固定，用户裁决 1） | 协调器在 `phase` 写回的同一事务中创建 Snapshot(kind=ARCHIVE)；提交后 `Provider.ExecSnapshot`（辅助实例） | FR-WS-006 |
| T13 | `ARCHIVING` | `ARCHIVED` | Controller | Snapshot `READY`（校验 checksum） | 先写意图再执行副作用（§1.4，0.3.8，REL-053）：(1) CAS 写入 Volume 记录 `DELETING`（`phase` 仍为 `ARCHIVING`）；(2) `Provider.DeleteVolume`（幂等键 `volumeId`）；(3) Volume `DELETED` 后的写回：`phase=ARCHIVED`、`volumeId=null`、`shardId=null`、`archivedAt=now`、`archiveAttempts=0`、`ArchivePending` 清除。(3) 的 CAS 失败时重读后重新推导：归档快照 `READY` 且 Volume 已 `DELETING`/`DELETED` ⇒ 仍推进到 `ARCHIVED`。(2) 在 `workspace.timeouts.archiving` 内仍无法确认卷已删除 → 不回退，加 condition `DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）并告警，按 runbook 人工处置，Agent 可达后继续 (2)(3)（0.3.9，REL-064，INV-WS-008） | NFR-AVL-006 |
| T14 | `ARCHIVING` | `STOPPED` | Controller | Snapshot `FAILED` | 卷保留；condition `ArchiveFailed`（含 `archiveAttempts`）；`desiredState` 仍为 `ARCHIVED`，在 `workspace.archive.retryBackoff`（初始与上限均为配置项 [Assumption，A-012]）的指数退避后重试，每次重试新建一条 ARCHIVE Snapshot 记录（FAILED 记录由快照 GC 清理）；`archiveAttempts` 达到 `workspace.archive.maxAttempts`（默认 5 [Assumption，A-012]）后经 `WorkspaceCommands.CancelArchive(actor=SYSTEM, reason=RetryExhausted)` 把期望清回 `STOPPED`（0.4.0，REL-067：`Stop` 对已停止者不改变状态，系统路径不得依赖它；`archiveAttempts` 保留作诊断值），`ArchiveFailed` 的 reason 置 `RetryExhausted` 并告警（只告警平台管理员，不通知用户，0.3.9，PR-046）；停止超时计时器此后跳过它，直到用户 `start` 或管理员 `RetryArchive` 清除该 condition（0.3.9）。`archiveAttempts` 的清零时机（0.3.9，REL-061）：写入新的归档意图、T13 成功、`start`、取消待定归档。其间用户 `start` 把期望改回 `RUNNING`，`CancelPendingArchive` 或 owner 本人的固定（原因为 `StoppedTimeout` 时）取消归档；归档原因为管理员操作时二者都被拒（`ADMIN_ARCHIVE_PENDING`，0.4.0）；源自 T27 的归档失败同样回到 `STOPPED`（卷保留） | NFR-AVL-006, FR-WS-006 |
| T15 | `ARCHIVED` | `RESTORING` | User `start` | 任一 Cluster 可访问该 SnapshotStore；配额 | 选 `ACTIVE` 的 Cluster 与其一个 `ACTIVE` 且 Agent `CONNECTED` 的 Shard（从不选 `CORDONED` 或 `DRAINING` 的 Cluster 与 Shard，0.3.9 用户裁决），在同一事务中经 `ClusterRegistry.LockForBinding` 锁定并复核后写入 `shardId`、`INSERT volume(CREATING)` 与 `volumeId`；新 `shardId ≠ lastShardId` 时加 condition `EndpointChanged`（reason `RestoredToNewShard`，0.4.0，DQ-23）；卷大小 = max(归档快照记录的原卷大小, 当时有效 class 的存储)（0.4.0，PR-055）；`CreateVolume` + `RestoreVolume` | FR-STO-003, FR-NET-011, FR-WS-006 |
| T16 | `RESTORING` | `PROVISIONING` | Controller | 卷恢复完成 | 同 T2 | — |
| T17 | `RESTORING` | `ARCHIVED` | Controller | 恢复失败 / 超时 15 min / 累计失联超限（§1.5） | Volume 记录置 `FAILED`（半成品卷由 Agent 可达时删除，否则交孤儿卷 GC 按 `KNOWN_DELETED` 处置）；`volumeId=null`；`shardId=null`（INV-WS-014）；condition `RestoreFailed`；写回把 `observedGeneration` 推进到当前 `generation`，此后在用户再次 `start` 之前不再恢复（0.3.8，ARCH-056） | — |
| T18 | `FAILED` | `PROVISIONING` / `PENDING` | Controller（用户 `start` 经命令入口写入，`generation > observedGeneration`，0.3.8，ARCH-056） | 命令写入时：配额；reason ∈ {`ShardLost`, `ClusterLost`, `VolumeLost`（0.5.0）} 时请求必须显式给出恢复来源 `EMPTY`（空卷重新开始），否则 `FAILED_PRECONDITION/RECOVERY_SOURCE_REQUIRED`，响应列出该工作空间的 `READY` 快照及其时间（REL-026）；协调器推进前：`volumeId` 存在时，无论 FAILED 的原因（含 `InitTimeout`、`ProvisioningTimeout`、`ShardUnreachableTimeout`、`InstanceCrashed` 等），卷守卫同 T11（`VolumeDetaching` 有界等待，超时或无法确认 → `VolumeStillAttached` 并告警，0.3.7 REL-039，0.3.8 REL-050） | 若 `volumeId` 存在 → PROVISIONING，否则 PENDING；清除 FAILED 相关 condition；`EMPTY` 恢复不按 `source` 重新拉取代码（`contentInitializedAt` 已写入，0.4.0，REL-073） | FR-WS-018, FR-RT-015/016 |
| T19 | 任意非终态 | `DELETING` | Controller（`desiredState=DELETED`，由用户 `delete` 经命令入口写入；0.3.7 写明 `DELETING` 也由协调器推进） | 权限（命令写入时）；存在非终态实例且所绑定 Shard 的 Agent `UNREACHABLE` 时，与 `stop` 同语义：MS-01 拒绝（`AGENT_UNAVAILABLE`），MS-02 接受并先写 `desiredState=DELETED`，Agent 重连对账后执行（REL-024）；无非终态实例（如 `STOPPED`、`ARCHIVED`）不需要 Agent | `desiredState=DELETED`；若有实例先 Stop；`deletedAt` 预置 | FR-WS-004, FR-WS-021 |
| T20 | `DELETING` | `DELETED` | Controller | 实例已销毁 | 卷与快照保留；Gateway 移除；配额释放（`maxWorkspaces` 不再计数） | FR-WS-004 |
| T21 | `DELETED` | `STOPPED` / `ARCHIVED` | Owner/Admin `restore`（经 `WorkspaceCommands.Restore` 写期望状态并清除 `deletedAt`，协调器推进；0.3.8，ARCH-060） | 保留期内且无提前清除请求（`purgeRequestedAt` 为空，否则 `FAILED_PRECONDITION/RESTORE_WINDOW_EXPIRED`，0.4.0）；配额；**卷存在守卫**（0.3.7，REL-042；0.3.8 优先认归档，REL-053）：`volumeId` 非空且 Volume `READY` → 期望 `STOPPED`；该工作空间有 `READY` 的最新归档快照且 `volumeId` 为空或 Volume 已 `DELETING`/`DELETED`（T13 写回失败后的残留）→ 期望 `ARCHIVED`；否则（如卷因强制退役而丢失且无归档）拒绝 `FAILED_PRECONDITION/RESTORE_SOURCE_UNAVAILABLE`，用户可从其快照新建工作空间（FR-WS-001d） | 清除 `deletedAt` | FR-WS-004（P1）, INV-WS-004 |
| T22 | `DELETED` | `PURGED` | Timer/GC | (`now - deletedAt > retentionDays` ∧ `now ≥ deletion_not_before`（0.6.0，ADR-0030 决策 3 (d)）∧ 所绑定 Shard 已在当前世代下对账），或管理员经 `PurgeShardDeletedWorkspaces` 写入了 `purgeRequestedAt`（所绑定 Shard 为 `DRAINING`，显式确认，0.4.0，用户裁决 2） | `volumeId` 非空时 `DeleteVolume`（已因强制退役清空的不调用；调用前按 INV-STO-007 检查）；删除非 retain 快照；`shardId=null`；记录 | FR-STO-005 |
| T23 | `PENDING` | `PENDING` | Controller | 已绑定 Shard 且 Volume 仍为 `CREATING`，且该 Shard 的 Agent `UNREACHABLE` 超过 `runtime.pendingRebindAfter`（默认 2 min [Assumption，A-012]）或 Shard 非 `ACTIVE`（ARCH-028） | 同一事务内：Volume 记录置 `FAILED`（只改记录；旧 Shard 中若已创建 PVC，之后按 `KNOWN_DELETED` 孤儿卷处置）、清空 `volumeId`/`shardId`/`lastClusterId`，重新调度（ADR-0018 §8） | FR-RT-004 |
| T24 | 绑定该 Shard 的任意状态（含保留卷的 `FAILED` 与 `DELETING`/`DELETED`） | 见右 | Controller（`global_lease` 持有者；0.3.7 由 Admin 改为协调器，ARCH-045） | 所绑定 Shard 为 `DECOMMISSIONED` 且带 `forcedDecommissionReason`（由强制退役的管理 RPC 写入，SMR-09；该 RPC 同时经命令入口写好期望状态） | `PENDING` → 解绑后重新调度；`RESTORING` → `ARCHIVED`；`DELETING`/`DELETED` → `DELETED`；其余 → `FAILED`（reason `ShardLost`，Cluster 强制退役时为 `ClusterLost`；期望状态已由强制退役 RPC 写好，本转换不写）。一律在同一次 `phase` 写回事务中（写回把 `observedGeneration` 推进到当前 `generation`，`RESTORING` 回到 `ARCHIVED` 后不会自动再次恢复，0.3.8，ARCH-056）：Volume 记录按来源状态处置（`CREATING` → `FAILED`，`READY`/`DELETING` → `DELETED`，reason `ShardLost\|ClusterLost`，ARCH-051）、`volumeId=null`、`shardId=null`、`currentInstanceId=null`、Gateway 路由移除；发出 `workspace.phase.changed` 事件，由通知渠道告知 owner（邮件，FR-OBS-010）并在控制台列出可用快照；**不自动采用任何归档快照**（REL-026） | FR-RT-015, FR-RT-016 |
| T25 | `FAILED`（reason ∈ {`ShardLost`, `ClusterLost`, `VolumeLost`（0.5.0）}） | `RESTORING` | User `start` | 请求显式给出恢复来源 `snapshotId`（该工作空间某个 `READY` 的 USER 或 ARCHIVE 快照，用户在看到其创建时间后选定）；配额 | 同 T15：只选 `ACTIVE` 的 (Cluster, Shard)，同一事务经 `LockForBinding` 锁定后写入 `shardId`、Volume 与 `volumeId`；`CreateVolume` + `RestoreVolume{snapshotId}` | FR-RT-015, FR-RT-016 |
| T27 | `FAILED`（保留卷：`volumeId` 非空且 Volume `READY`；reason ∉ {`ShardLost`, `ClusterLost`}） | `ARCHIVING` | Controller（0.4.0，用户裁决 2） | `desiredState=ARCHIVED` 且归档原因为 `AdminRequested`（由 `ArchiveShardWorkspaces` 经命令入口写入，所绑定 Shard 为 `DRAINING`）；`generation > observedGeneration`；所绑定 Shard 的 Agent `CONNECTED`；推进前卷守卫同 T11（确认旧实例消失且卷已分离，`VolumeDetaching` 有界等待，超时 `VolumeStillAttached`）；归档前提同 T12 | 同 T12：在 `phase` 写回的同一事务中创建 Snapshot(kind=ARCHIVE)，提交后 `Provider.ExecSnapshot`；成功按 T13，失败按 T14 回到 `STOPPED`（卷保留） | FR-WS-006, FR-RT-015 |
| T26 | `PENDING` | `STOPPED` | Controller | `desiredState ≠ RUNNING`（0.3.7，REL-042：如创建后被用户停止，或用户挂起、Team 归档的系统停止）；`desiredState = DELETED` 时改走 T19。未绑定 Shard 时照常调度与建卷（不创建实例）；Volume `READY` 后转入；建卷失败或超时按 T3 | 不调用 `CreateInstance`；`stoppedAt=now` | FR-WS-012, INV-WS-001 |
| T28 | `STOPPED` / `FAILED`（保留卷） | `FAILED` | Controller（0.5.0；0.6.0 按 ADR-0030 修订） | 所绑定 Shard 在**当前数据库世代**下的完整列表中不存在该工作空间的卷，且一致性直读确认不存在（ADR-0027 决策 3）；Volume 记录为 `READY` | reason `VolumeLost`；Volume 记录置 `DELETED`（`statusReason = VolumeLost`）；清空 `volumeId`/`shardId`（写 `lastShardId`）；写回推进 `observedGeneration`；之后的 `start` 须显式选择恢复来源（T18 空卷或 T25 快照）；告警 | NFR-OPS-004, FR-ADM-009 |

### 1.4 并发与幂等规则

- 同一 Workspace 的命令通过 `generation` 乐观锁串行化：API 写 `desiredState` 时 `UPDATE ... WHERE generation = :expected`；失败返回 `UNAVAILABLE/WORKSPACE_BUSY`（过渡态中，等待其完成后重试）或 `ABORTED`（`generation` 已变化，重读后重试；无领域原因，reason 即 `ABORTED`，0.7.1，ADR-0008 补充 0.7.1）（FR-WS-012）。
- **期望状态的单一入口**（0.3.6，ARCH-023，ADR-0006 补充）：`desiredState` 的全部写入者（API、不活动计时器、`maxRunningDuration`、停止超时归档计时器、管理员的归档操作、用户挂起与 Team 归档的事件处理、强制退役）都经 workspace 的 `WorkspaceCommands` 写入，每次 `generation + 1` 并 CAS；系统写入的审计 actor 为 `SYSTEM` 并带 reason。`phase` 只由 reconcile 写入，并附加租约 epoch 条件（ADR-0018 补充 0.3.6 §2）。用户 `start` 与系统停止并发时恰有一方成功，另一方得到 `ABORTED`（API）或在重读后按新状态处理（系统写入）。
- **管理操作只写期望状态**（0.3.7，用户裁决，ARCH-045）：Shard/Cluster 的强制退役等管理 RPC 只写 Shard/Cluster 的管理生命周期与工作空间的 `desiredState`（经 `WorkspaceCommands`），从不直接设置 `phase`；排空只写 Shard/Cluster 自身的管理生命周期，不写任何工作空间（0.3.9）；`phase` 一律由协调器在下一次协调中推进。协调所有权：`shardId` 非空且该 Shard 非 `DECOMMISSIONED` → 该 Shard 租约的持有者；否则（`shardId` 为空，或所绑定 Shard 已 `DECOMMISSIONED`、T24 待执行）→ `global_lease` 持有者。`phase` 写回条件：读到的 `generation` 与当前 `phase`，加所持租约——Shard 租约附加 `holder` 与 `epoch`；`global_lease` 附加 holder 匹配且租约未过期的条件（`leases` 表无 epoch 列，ADR-0018 补充 0.7.4：以 `MATERIALIZED` CTE 先取得共享行锁，再按 `expires_at > clock_timestamp()` 判定；Shard 写回同样先锁后判定）。0.3.8（REL-056、ARCH-054）：`global_lease` 的 `holder` 取"副本身份 + 本次获取生成的随机值"，每次获取都不同，同一副本失而复得后旧任期内计算的写回也不会通过；两类租约条件都由 `internal/core/db` 提供的谓词构造（`db.ShardLeaseFence`、`db.GlobalLeaseFence`），谓词以 `FOR SHARE` 读取租约行，易主语句因此等待在途写回提交（ADR-0020 补充 0.3.8）。
- **从失败回退的状态出发**（0.3.8，ARCH-056）：从 `FAILED`，以及由 T17、T24（`RESTORING` 回退）形成的 `ARCHIVED` 出发的转换（T15、T18、T25），只在 `generation > observedGeneration`（存在尚未处理的新用户意图）时执行；进入 `FAILED` 与上述回退的写回把 `observedGeneration` 推进到当前 `generation`。因此 T3/T5/T7/T9/T17/T24 之后，即使 `desiredState` 仍为 `RUNNING`，协调器也不会自动重新调度、重建卷或重新恢复，用户 `start` 是唯一的重试入口（`start` 对 `phase ∈ {FAILED, ARCHIVED}` 的工作空间即使期望已是 `RUNNING` 也写一次 `generation + 1`）。T23（`PENDING` 解绑重调度）与 T24 中 `PENDING` 的重新调度不属于失败回退，不受此限。
- **副作用之后的写回失败**（0.3.7，REL-042）：协调器在发出 Provider 调用之前，先以 CAS 写入将要使用的幂等键与目标过渡态（如 T2 的 `currentInstanceId` 与 `PROVISIONING`，T12 的 Snapshot 记录与 `ARCHIVING`）；CAS 失败则不发出调用。Provider 调用之后的写回（如 T10、T13）若因 CAS 失败影响 0 行，协调器不重试该写回，而是重读 `(desiredState, phase, 实例/卷实际状态)` 重新推导：副作用以同一幂等键（`instanceId`/`volumeId`/`snapshotId`）重放或撤销（如期望已改为 `STOPPED` 而实例已创建，则下一轮发出 `StopInstance`），不会产生第二个资源。
- 所绑定 Shard 的 Agent `UNREACHABLE` 期间（FR-WS-021，0.3.4 由 Cluster 粒度改为 Shard 粒度，ADR-0018 §8）：`start` 返回 `UNAVAILABLE/AGENT_UNAVAILABLE`；`stop` 在 MS-01 返回 `UNAVAILABLE/AGENT_UNAVAILABLE` 且不写 `desiredState`，在 MS-02 写入 `desiredState=STOPPED`（generation +1）并返回成功（响应中 `desiredState=STOPPED`、`phase` 未变），该 Shard 的 Agent 重连对账后执行 T8；同 Cluster 其他 Shard 的工作空间不受影响。
- 计时器（FS-001）：Shard 失联期间，该 Shard 工作空间的不活动计时暂停，恢复后以恢复时刻为基准；过渡态的 `phase_deadline` 按该 Shard 的**累计**失联时长顺延（Shard 带 condition `ProviderUnavailable` 的时长同样计入，REL-037），累计顺延超过 `runtime.maxDeadlineExtension`（默认 2 h [Assumption，A-012]）后的出边见 §1.5，保证过渡态有界或进入带 condition 的人工处置态（INV-WS-008）。会计字段 `workspaces.deadline_extended_total` 与 `shards.unreachable_since` 持久化，由协调者以条件更新写入；截止扫描只要发现所绑定 Shard 的最近一次 Agent 心跳早于截止时间就先顺延（覆盖断连后 60 s 判定窗口，REL-031）。
- 命令幂等：`stop` 对 `STOPPED`（含待定归档：`desiredState = ARCHIVED ∧ phase = STOPPED`）/`STOPPING`/`ARCHIVED`，以及期望为 `ARCHIVED` 的任何 phase（含管理员停止后归档中的运行态，0.4.0）返回 200 且不改变任何状态；**系统路径不得依赖幂等命令改变状态**——需要把期望从 `ARCHIVED` 清回的系统路径一律经 `CancelArchive`（T14、SMR-09，0.4.0，REL-067）；命令 × 状态的完整矩阵见 workspace spec §10（0.3.9，用户裁决，删除 0.3.8 "`stop` 取消待定归档"的例外与 `SHARD_DRAINING`）；`start` 对 `RUNNING`/`PROVISIONING`/`INITIALIZING` 返回 200；`delete` 对 `DELETING`/`DELETED` 返回 200；`archive`（立即归档与管理员操作）对待定归档与 `ARCHIVED` 返回 200 无副作用，对其他未停止状态 `FAILED_PRECONDITION/WORKSPACE_NOT_STOPPED`。
- **取消待定归档**（0.3.9，用户裁决，PR-045）：`CancelPendingArchive`（`workspace.archive.cancel`）在 `desiredState = ARCHIVED ∧ phase = STOPPED` 时，以同一 CAS 把期望改回 `STOPPED`、写 `archiveTimerResetAt = now`、`archiveAttempts = 0`、清除 `ArchivePending`（归档原因为 `AdminRequested`/`AdminRetry` 时只接受 platform-admin，否则 `FAILED_PRECONDITION/ADMIN_ARCHIVE_PENDING`，0.4.0，用户裁决 2）；`phase = ARCHIVING` 时 `UNAVAILABLE/WORKSPACE_BUSY`；没有待定归档的 `STOPPED` 返回 200 无副作用；`ARCHIVED` 返回 `FAILED_PRECONDITION/NO_PENDING_ARCHIVE`。
- **工作空间设置的修改**（0.3.9，FR-WS-024）：`UpdateWorkspaceSettings` 只在 `phase ∈ {STOPPED, ARCHIVED} ∧ desiredState = phase` 时接受，以 `generation` CAS 写入（`generation + 1`，期望状态不变），与 `start` 等命令串行化；否则 `FAILED_PRECONDITION/WORKSPACE_NOT_STOPPED`。
- 过渡态（`PROVISIONING`、`INITIALIZING`、`STOPPING`、`ARCHIVING`、`RESTORING`、`DELETING`）中仅允许 `stop`（对前三者与 `ARCHIVING`，后者为幂等的 200）与 `delete`；其他命令 `UNAVAILABLE/WORKSPACE_BUSY`。
- **写回加锁**（0.4.0，REL-069）：协调器的写回事务先 `FOR UPDATE` 锁定工作空间行（`db.session.writebackLockTimeout`），带租约谓词的 `UPDATE` 是最后一条语句；统一加锁顺序 `clusters` → `shards` → `workspaces` → `volumes` → `shard_leases`（db spec §4.2）。
- **批量命令**（0.4.0，用户裁决 4）：管理员的批量归档、重新归档与提前清除，以及系统的 `StopAllForTeam`/`StopAllForUser`/成员移除处理，每个工作空间一个短事务，逐项结果，可部分成功并以幂等键重放（db spec §4.6）。
- **启动命令的通用守卫**（0.5.0，ADR-0022、ADR-0025）：适用于 T1 的立即启动、T11、T15、T18、T25：(1) 工作空间不带 `RecoveryReviewRequired`（否则 `FAILED_PRECONDITION/RECOVERY_REVIEW_REQUIRED`）；(2) 数据库世代变更后，所绑定 Shard（T15/T18/T25 的恢复另含目标 Shard 与所用 SnapshotStore）已在当前世代下对账，否则 `UNAVAILABLE/SHARD_RECONCILING`（0.6.3 恢复，OQ-067 decided，ADR-0036；0.6.1 曾删除）；T1 的新建不放置到未对账的 Shard；(3) 模板引用可解析（满足引用、`ACTIVE`、不低于 `workspaceTemplateVersionFloor`，否则 `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_UNAVAILABLE`；精确固定到已撤回版本 → `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`，ADR-0025 补充 0.6.0）；(4) 模板与 class 的组合通过能力校验 (1)~(4)（`FAILED_PRECONDITION/WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE`，不因模板或 class 此后被弃用而拒绝，INV-WS-011/015）。

### 1.5 过渡态 × 超时 / 累计失联超限的出边（0.3.6，REL-024）

普通超时取 `workspace.timeouts`；累计失联超限指所绑定 Shard 的累计顺延超过 `runtime.maxDeadlineExtension`。每个组合都有定义的出边，`desiredState` 永不因此丢失。

| 过渡态 | 普通超时 | 累计失联超限 |
|---|---|---|
| `PENDING` | `FAILED(SchedulingTimeout)`（T3） | 已绑定且 Volume `CREATING` → T23 解绑重新调度（不计为失败） |
| `PROVISIONING` | `FAILED(ProvisioningTimeout)`，`DeleteInstance`（T5） | `FAILED(ShardUnreachableTimeout)`；`DeleteInstance` 排队，待该 Shard 的 Agent 恢复后执行 |
| `INITIALIZING` | `FAILED(InitTimeout)`，删除实例（T7） | 同上 |
| `STOPPING` | 优雅期满后请求删除实例对象；对象消失 → `STOPPED(ForcedStop)`（T10）；`stopping` 超时仍未消失（如节点分区）→ 保持 `STOPPING`，加 condition `StopUnconfirmed` 并告警，按 runbook 人工处置；`start` 被拒 | 保持 `STOPPING`，加 condition `StopUnconfirmed`；Agent 恢复后继续 T10 |
| `ARCHIVING` | 快照未 `READY`：`STOPPED`，condition `ArchiveFailed`，卷保留（T14）；按退避重试，达到 `maxAttempts` 后期望清回 `STOPPED` 并告警（0.3.8，REL-053）。快照已 `READY`、删卷尚未确认：不回退，保持 `ARCHIVING` 并加 condition `DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）告警，按 runbook 人工处置，确认后按 T13 继续（0.3.9，REL-064） | 同左 |
| `RESTORING` | `ARCHIVED`，condition `RestoreFailed`（T17） | 同左；半成品卷交孤儿卷 GC |
| `DELETING` | 实例未确认消失 → 保持 `DELETING`，加 condition `DeleteUnconfirmed` 并告警 | 保持 `DELETING`，加 condition `DeleteUnconfirmed`；Agent 恢复后继续 |

带 `StopUnconfirmed`/`DeleteUnconfirmed` 的工作空间计入告警 `idekube_workspace_phase_deadline_exceeded_total`，INV-WS-008 将其视为有界的人工处置态。
- Controller 的每次 reconcile 必须是幂等的：以 `(desiredState, phase, 实例实际状态)` 为输入计算下一步，Provider 调用使用 `idempotencyKey = instanceId`。

## 2. SM-WorkspaceInstance：WorkspaceInstance 状态机

```mermaid
stateDiagram-v2
  [*] --> PENDING : Controller 创建记录
  PENDING --> CREATING : Provider.CreateInstance 接受
  CREATING --> RUNNING : Runtime 报告容器运行且 Agent 已经 mTLS 连上 Supervisor（0.6.0，ADR-0028；0.4.0 的"已注册"不再适用，REL-090）
  CREATING --> FAILED : Runtime 报告失败 / 超时
  RUNNING --> STOPPING : Provider.StopInstance
  RUNNING --> FAILED : 实例丢失 / 崩溃
  STOPPING --> STOPPED : Runtime 确认终止
  STOPPING --> STOPPED : 优雅期满后经 Provider 删除并确认对象消失 (ForcedStop)
  STOPPED --> [*]
  FAILED --> [*]
```

实例终态 `STOPPED` / `FAILED` 不可逆；Workspace 重新启动产生新实例。平台从不使用绕过节点确认的强制删除（K8s：`gracePeriodSeconds=0`）；对象未确认消失时实例保持 `STOPPING`，工作空间带 `StopUnconfirmed`（§1.5，0.3.7 删除原"强制删除超时"写法，REL-046）。

## 3. SM-User：User 状态机

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : JIT 供应 / 管理员创建
  ACTIVE --> SUSPENDED : Admin: suspend / System: 安全策略 / System: IdP 停用 [无可用 Identity]
  SUSPENDED --> ACTIVE : Admin: unsuspend
  SUSPENDED --> ACTIVE : System: IdP 重新启用 [suspensionSource = IDP_DEPROVISIONED]
  ACTIVE --> DEACTIVATED : Admin: deactivate / User: 自助注销 (P2)
  SUSPENDED --> DEACTIVATED : Admin: deactivate
  DEACTIVATED --> [*]
```

| 转换 | 动作 |
|---|---|
| → `SUSPENDED` | 撤销全部 Session/PAT（对新请求与新连接 ≤ 60 s，已建立连接见 OQ-054）；各 Team 中运行工作空间按策略停止（condition `AutoStopped/UserSuspended`，系统停止先写 `desiredState`）；IdP 登录被拒 `IAM_USER_SUSPENDED`（`suspensionSource = IDP_DEPROVISIONED` 时例外，见下）；记录 `suspensionSource`：管理员挂起为 `MANUAL`，目录同步停用为 `IDP_DEPROVISIONED`（reason `IdpDeprovisioned`，FR-IAM-014）；管理员挂起一个已因 IdP 停用而挂起的用户时改为 `MANUAL` |
| `SUSPENDED` → `ACTIVE`（System，0.3.6，OQ-029 decided） | 守卫：`suspensionSource = IDP_DEPROVISIONED`，且目录同步完整成功并显示该用户在该 IdP 中存在且已启用，或用户经该 IdP 成功认证。动作：Identity 回到 `ACTIVE`、User 回到 `ACTIVE`、审计 `user.unsuspended{actor: SYSTEM, reason: IdpReenabled}`；不自动恢复工作空间（ADR-0013 补充 0.3.6） |
| → `DEACTIVATED` | 守卫：该用户不是任何 `ACTIVE` 组织 Team 的唯一 owner，否则 `FAILED_PRECONDITION/LAST_OWNER`，`details.teamIds` 列出受影响 Team，由 platform-admin 先转移所有权（INV-TEN-002，PR-021）；不是最后一个 `ACTIVE` platform-admin（INV-TEN-017）。动作：同上；个人 Team `ARCHIVED`；删除该用户的 Identity（审计保留 `subject`，其 `(providerId, subject)` 可再次绑定，0.7.0，ADR-0037）；在其他 Team 的 Membership 删除，工作空间按 `memberRemovalPolicy` |
| `SUSPENDED` → `ACTIVE` | 不自动恢复工作空间 |
| 跨 realm 迁移（0.7.0，FR-IAM-016，ADR-0037 决策 7） | 不是状态转换：`ACTIVE` 与 `SUSPENDED` 的用户可被迁移，状态保持不变；`DEACTIVATED` 不可迁移（`IAM_USER_DEACTIVATED`）。动作：撤销全部 Session/PAT（同 → `SUSPENDED` 的撤销路径）；`suspensionSource = IDP_DEPROVISIONED` 改记为 `MANUAL`，此后只能由管理员 `unsuspend` 解除（源 IdP 已不是该用户的身份源） |

关联：FR-IAM-008, FR-IAM-014, FR-IAM-016, FR-ADM-006, UC-013, UC-015, UC-023, UC-024, ADR-0013（补充 0.3.6）, ADR-0037。

## 4. SM-Team：Team 状态机

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : create [parent ACTIVE, depth ≤ max, !PERSONAL parent]
  ACTIVE --> ARCHIVED : Owner/Admin: archive / 级联到全部后代
  ACTIVE --> ARCHIVED : System: parent archived (cascade)
  ARCHIVED --> ACTIVE : Owner: unarchive [parent ACTIVE 或为根]
  ARCHIVED --> DELETING : Owner: delete [无非 DELETED 子 Team]
  DELETING --> DELETED : 所有工作空间 PURGED, 项目/快照清理完成
  DELETED --> [*]
```

| 转换 | 守卫 / 动作 |
|---|---|
| → `ARCHIVED` | 停止全部工作空间（`AutoStopped/TeamArchived`）；禁止 `workspace.create`/`start`/`project.*` 写；成员只读；**级联**：全部后代 Team 同步 `ARCHIVED`（`archivedReason=PARENT_ARCHIVED`），在同一事务中按 path 顺序执行（FR-TEN-018） |
| `ARCHIVED` → `ACTIVE` | 守卫：父 Team `ACTIVE`（或自身为根）；`archivedReason=PARENT_ARCHIVED` 的子 Team 不单独取消归档，随父恢复时**不**自动恢复（需显式 unarchive）[Assumption] |
| → `DELETING` | 仅 `ARCHIVED` 可删；`kind: PERSONAL` 不可由用户删除；**守卫：所有子 Team 已 `DELETED`**（否则 `TEAM_HAS_CHILDREN`；删除不级联，用户确认 OQ-025）；所有工作空间置 `DELETING` |
| → `DELETED` | 所有子资源 `PURGED`；Membership 删除；`slug` 释放（可配置保留以防重用混淆） |

关联：FR-TEN-011, FR-TEN-018, UC-019, UC-021, INV-TEN-012。

## 5. SM-Cluster：Cluster 状态机

> 0.3.4（ADR-0018）：Cluster 只存储**管理生命周期**；`READY/DEGRADED/UNREACHABLE` 改为由各 Shard 计算的**派生健康视图**，只用于展示、告警与调度过滤，不作为任何工作空间守卫的输入（SMR-08）。原 `PENDING → DEGRADED`（版本不兼容）改为 Shard condition `IncompatibleAgent`。

```mermaid
stateDiagram-v2
  [*] --> PENDING : Admin 创建 (同时创建 default Shard), 等待 Agent 注册
  PENDING --> ACTIVE : default Shard 的 Agent 首次注册成功
  ACTIVE --> CORDONED : Admin: cordon
  CORDONED --> ACTIVE : Admin: uncordon
  CORDONED --> DRAINING : Admin: drain
  ACTIVE --> DRAINING : Admin: drain（0.3.9）
  DRAINING --> ACTIVE : Admin: uncordon（0.3.9）
  CORDONED --> DECOMMISSIONED : Admin: decommission [全部 Shard 无绑定工作空间 ∧ 孤儿已登记或清理]
  DRAINING --> DECOMMISSIONED : Admin: decommission [同上]（0.3.9）
  PENDING --> DECOMMISSIONED : Admin: decommission [无绑定工作空间]
  ACTIVE --> DECOMMISSIONED : Admin: force-decommission [全部 Shard 的 Agent 连续失联 > forceDecommissionAfter ∧ 确认数据丢失] (对每个 Shard 执行 SMR-09)
  CORDONED --> DECOMMISSIONED : Admin: force-decommission [同上]
  DRAINING --> DECOMMISSIONED : Admin: force-decommission [同上]
  DECOMMISSIONED --> [*]
```

| 生命周期 | 可调度新实例 | 可启动已有卷的工作空间 | 现有实例 |
|---|---|---|---|
| `PENDING` | ✗ | — | —（从未注册 Agent 的 Cluster 可直接 decommission） |
| `ACTIVE` | ✓（再按 Shard 过滤） | ✓（再按所绑定 Shard 判定，T11） | 正常 |
| `CORDONED` | ✗ | ✓（已有卷允许 [Assumption]） | 正常 |
| `DRAINING` | ✗ | ✓（0.3.9：已绑定的工作空间照常启动） | 正常；排空 RPC 只把 Cluster 与其全部非 `DECOMMISSIONED` Shard 置为 `DRAINING`，表示不再接受新放置、即将退役，不写任何工作空间、不触发归档；其上的工作空间由用户或管理员显式归档后迁到其他 Cluster（FR-RT-009、FR-RT-015，用户裁决 2026-10-18） |
| `DECOMMISSIONED` | ✗ | ✗ | 正常退役时不允许存在绑定工作空间；强制退役时按 SMR-09 处置（reason `ClusterLost`），不自动采用归档 |

派生健康视图（不存储）：

| 健康 | 条件 |
|---|---|
| `READY` | 全部非 `DECOMMISSIONED` Shard 的 Agent `CONNECTED` 且无 Shard condition |
| `DEGRADED` | 部分 Shard 的 Agent 为 `PENDING`/`UNREACHABLE`，或带 condition（`IncompatibleAgent`、`ProviderUnavailable`、`ConfigDrift`、`ScopeConflict`、SnapshotStore 不可达等）；conditions 列出 Shard 与原因 |
| `UNREACHABLE` | 全部非 `DECOMMISSIONED` Shard 的 Agent `UNREACHABLE` |

关联：FR-RT-003/009/012/013/016, UC-003, UC-014, ADR-0018（含补充 0.3.6 §5）。

## 6. SM-Snapshot：Snapshot 状态机

```mermaid
stateDiagram-v2
  [*] --> CREATING : User/Controller 请求 [配额]
  CREATING --> READY : 上传完成, checksum 校验通过
  CREATING --> FAILED : 上传失败 / 超时(30m) / 实例不可用
  READY --> DELETING : User 删除 / GC 过期 / Workspace PURGED [!retain]
  FAILED --> DELETING : GC 清理
  DELETING --> DELETED : Store.Delete 成功
  DELETED --> [*]
```

关联：FR-WS-005, FR-STO-002/005。

## 7. SM-Volume：Volume 状态机

```mermaid
stateDiagram-v2
  [*] --> CREATING : Controller: CreateVolume
  CREATING --> READY : Provider 确认
  CREATING --> FAILED : Provider 失败 / 超时(5m) / Controller: 所绑定 Shard 失联解绑 (T23，只改记录)
  READY --> DELETING : 归档完成 / 工作空间 PURGED
  READY --> DELETED : Controller: 所绑定 Shard 强制退役后的 T24（记录按丢失处理，reason ShardLost 或 ClusterLost，SMR-09）
  DELETING --> DELETED : Controller: 同上（T24）
  CREATING --> FAILED : Controller: 同上（T24；从未承载数据）
  FAILED --> DELETING : 清理
  DELETING --> DELETED : Provider 确认
  DELETED --> [*]
```

## 8. 状态机之间的耦合规则

| 规则 | 说明 |
|---|---|
| SMR-01 | Workspace `phase` 由 Controller 根据 `desiredState`、WorkspaceInstance 与 Volume 的状态推导，而非由 API 或管理操作直接设置；唯一例外是创建时插入行的初始 `PENDING`（T1）。`DELETING` 同样由协调器推进（0.3.7 更正，ARCH-045）。 |
| SMR-02 | Shard 的 Agent → `UNREACHABLE` 不改变该 Shard 上 Workspace 的 `phase`，只添加 condition `AgentUnreachable` 并按 §1.4 处理计时器；同 Cluster 其他 Shard 不受影响。Cluster → `DECOMMISSIONED`（或 Shard 强制退役，SMR-09）才将 `RUNNING/STOPPED` 转为 `FAILED`。（0.3.4 由 Cluster 粒度改为 Shard 粒度，ADR-0018） |
| SMR-03 | User → `SUSPENDED/DEACTIVATED` 与 Team → `ARCHIVED` 通过领域事件触发 Workspace 的 T8（stop），而非直接修改 Workspace。 |
| SMR-04 | Snapshot `READY` 是 Workspace T13（`ARCHIVING → ARCHIVED`）的前置守卫，顺序不可颠倒（NFR-AVL-006）。 |
| SMR-05 | Cluster → `DECOMMISSIONED` ⇒ 其全部 Shard → `DECOMMISSIONED`（同一事务；强制退役时对每个 Shard 执行 SMR-09，reason `ClusterLost`）；Cluster `DRAINING` ⇒ 其全部非 `DECOMMISSIONED` Shard 执行 drain-shard（0.3.6，ARCH-029）；Shard `CORDONED`/`DRAINING` 使 Scheduler 不再为新卷（含恢复）选择该 Shard；二者都不改变已绑定工作空间的 `phase` 与期望状态（0.3.9：删除"`DRAINING` 停止并归档其工作空间"）。 |
| SMR-06 | Shard 的 Gateway 失联（`gatewayLastSeenAt` 过期）不改变 Shard `status` 与其工作空间 `phase`；只影响 Scheduler 打分并触发告警（FS-028）。 |
| SMR-07 | 孤儿卷（SM-OrphanVolume）不是 Volume 实体，不进入 SM-Volume；一旦控制面出现与之对应的非 `DELETED` Volume 记录，孤儿卷记录转 `RESOLVED`。 |
| SMR-08 | （0.3.4）Cluster 的健康是派生视图，不作为任何工作空间转换的守卫输入；工作空间守卫只读取所绑定 Shard 的生命周期与 Agent 连通性，以及 Cluster 的**管理生命周期**。`shardId` 为空的工作空间（未调度的 `PENDING`、`ARCHIVED`）不受任何 Shard 状态影响。 |
| SMR-10 | （0.5.0；0.6.0 按 ADR-0030 决策 5 与 ADR-0027 补充 0.6.0 §2 改写）数据库世代变更后，一个范围（Shard 或 SnapshotStore）在当前世代下完成完整列举之前，以及 `hold_deletions` 期间：SM-OrphanVolume 不发生 `DETECTED → DELETING`、`DELETING → DELETED` 与 `RESOLVED`（管理员的显式 `delete-now` 除外）；runtime 不删除无记录的孤儿实例；快照对象、保存对象与未完成上传的 GC 不删除；SM-Workspace 的 T22 与 T28 不发生；终态实例的残留对象与其附属 Secret 不受约束。基于时间的删除与墓碑生成（T22、快照过期、`FAILED` 快照清理、孤儿宽限、保存对象到期、未完成上传中止）另要求 `now ≥ deletion_not_before`。SM-PlatformRecovery 不改变任何工作空间的 `phase` 或期望状态；对账产生的 T28 与 `RecoveryReviewRequired` 经协调器与命令入口写入（SMR-01）。 |
| SMR-09 | （0.3.4；0.3.6 改写，REL-026；0.3.7 改写，用户裁决"管理操作只写期望状态"，ARCH-045）Shard 强制退役（SM-Shard），或 Cluster 强制退役（对其每个 Shard）的管理 RPC 在一个事务内：先以 `FOR UPDATE` 锁住 Cluster 行（Cluster 强制退役时）与该 Shard 的 `shards` 行，再经 `internal/core/db` 的 `db.ShardLeaseStore.Invalidate`（0.3.8 起租约表与语句归 db，ARCH-054）以 `FOR UPDATE` 锁住该 Shard 的租约行（统一加锁顺序 `clusters` → `shards` → `shard_leases`，与获取事务一致，0.3.9，ARCH-064）并确认无有效持有者（`expires_at < now()`），把租约行置为失效（`holder_id = NULL`、`expires_at = now()`、`epoch = epoch + 1`）；Shard → `DECOMMISSIONED` 并写 `forcedDecommissionReason ∈ {ShardLost, ClusterLost}`；吊销 Gateway 与 Agent 凭据（此后 Agent 无法认证，也就无法再获取租约）；经 runtime 定义、workspace 实现的回调接口 `ShardLossHandler.ApplyShardLoss(tx, shardID, reason)` 为该 Shard 的全部绑定工作空间写期望状态（`phase ∉ {PENDING, RESTORING}` 者；0.4.0 按当前期望选择命令，REL-067）——期望 `RUNNING` 经 `WorkspaceCommands.Stop(SYSTEM, reason)` 写 `STOPPED`，期望 `ARCHIVED`（任何 phase）经 `WorkspaceCommands.CancelArchive(SYSTEM, reason)` 写 `STOPPED`，期望 `STOPPED` 与 `DELETED` 保持，`PENDING`/`RESTORING` 不改期望；**不写任何 `phase`**；强制退役后不存在 `desiredState = ARCHIVED` 的 `FAILED` 工作空间。0.4.0 加锁顺序（REL-069、ARCH-079）：`clusters` → `shards` → `ApplyShardLoss`（`workspaces`）→ `Invalidate`（`shard_leases`），同一事务提交。随后 `global_lease` 持有者的协调器对每个工作空间执行 T24（`PENDING` 解绑重调度、`RESTORING` 回 `ARCHIVED`、`DELETING`/`DELETED` 为 `DELETED`、其余为 `FAILED(ShardLost\|ClusterLost)`，清空 `volumeId`/`shardId`/`currentInstanceId`，Volume 记录按来源状态处置）；不自动采用归档快照，之后的 `start` 须显式选择恢复来源（T18/T25）；同 Cluster 其他 Shard 不受影响。RPC 返回到全部 T24 完成之间的窗口受 INV-WS-014 的有界例外约束。 |

## 9. SM-Shard：Shard 状态机（0.3.0 新增，ADR-0011；0.3.4 扩展，ADR-0018）

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : Admin 创建 / Cluster 注册时自动创建 default
  ACTIVE --> CORDONED : Admin: cordon
  CORDONED --> ACTIVE : Admin: uncordon
  CORDONED --> DRAINING : Admin: drain
  ACTIVE --> DRAINING : Admin: drain（0.3.9）
  DRAINING --> ACTIVE : Admin: uncordon（0.3.9）
  CORDONED --> DECOMMISSIONED : Admin: decommission [无绑定工作空间 ∧ 作用域内本 Shard 的孤儿已登记或清理 ∧ 非最后一个 Shard]
  DRAINING --> DECOMMISSIONED : Admin: decommission [同上]（0.3.9）
  ACTIVE --> DECOMMISSIONED : Admin: force-decommission [Agent 连续失联 > forceDecommissionAfter ∧ 确认数据丢失 ∧ 非最后一个 Shard] (SMR-09)
  CORDONED --> DECOMMISSIONED : Admin: force-decommission [同上] (SMR-09)
  DRAINING --> DECOMMISSIONED : Admin: force-decommission [同上] (SMR-09)
  ACTIVE --> DECOMMISSIONED : System: Cluster DECOMMISSIONED (SMR-05)
  CORDONED --> DECOMMISSIONED : System: Cluster DECOMMISSIONED (SMR-05)
  DRAINING --> DECOMMISSIONED : System: Cluster DECOMMISSIONED (SMR-05)
  DECOMMISSIONED --> [*]
```

| 状态 | 可绑定新工作空间 | 已绑定工作空间 | Gateway 路由 | Agent |
|---|---|---|---|---|
| `ACTIVE` | ✓（且 Agent `CONNECTED`） | 正常 | 下发 | 服务 |
| `CORDONED` | ✗ | 正常（可启停） | 下发 | 服务 |
| `DRAINING` | ✗（恢复 T15 也不选它） | 正常（可启停与访问）；排空 RPC 只写 `DRAINING`，不写任何工作空间、不触发归档、不发通知（0.3.9，用户裁决删除 0.3.8 的排空通知、停止与排空归档）；用户经 `ArchiveWorkspace`、平台管理员经管理员迁出路径（`ListShardWorkspaces`、不可由 owner 取消的 `ArchiveShardWorkspaces`（含停止后归档与 T27）、`RetryArchive`、`PurgeShardDeletedWorkspaces`，0.4.0，用户裁决 2）显式迁出，归档完成即解绑（FR-WS-006、FR-RT-015）；`DRAINING` 是管理生命周期而不是过渡态，没有截止时间，停留到 decommission 或 uncordon | 下发 | 服务 |
| `DECOMMISSIONED` | ✗ | 不允许存在（正常退役的守卫）；强制退役时按 SMR-09 处理 | 停止下发（0.6.3 起 Gateway 无独立凭据） | Agent 凭据吊销 |

- Agent 连通性 `agentConnectivity ∈ {PENDING, CONNECTED, UNREACHABLE}` 是派生属性（由 `shard_leases` 与 `agentLastSeenAt` 计算，心跳超时 60 s），不是本状态机的状态；它影响调度（T2/T15）与工作空间守卫（SMR-02/08），不改变 Shard 生命周期。
- 守卫：Cluster 的最后一个非 `DECOMMISSIONED` Shard 不可被单独 decommission 或 force-decommission（应退役整个 Cluster，FR-RT-016）。强制退役的管理 RPC 只写 Shard 生命周期、`forcedDecommissionReason` 与工作空间期望状态，工作空间 `phase` 由 `global_lease` 持有者推进（SMR-09，0.3.7）。force-decommission 要求该 Shard 的 Agent 连续 `UNREACHABLE` 超过 `runtime.forceDecommissionAfter`（默认 24 h [Assumption，A-012]），不提供在健康状态下强制退役的覆盖开关（0.3.6，REL-026）。强制退役只用于 Shard 真正丢失；人为断开或停止 Agent、等待失联阈值后强制退役不是受支持的退役方式（0.4.0，用户裁决 2，FS-057）。
- 作用域复用：新 Shard 首次 Resync 上报 `UNOWNED`/`UNLABELED` 对象时置 condition `ScopeNotClean`，Scheduler 不选它（ADR-0018 补充 0.3.6 §4）。不支持把已绑定工作空间在线迁移到另一个 Shard：卷位于 Shard 作用域内（ADR-0018 §8）。

关联：FR-NET-011, FR-RT-013/015/016, FR-WS-006, INV-WS-014, ADR-0011, ADR-0018（0.3.9 删除 FR-WS-023）。

## 10. SM-OrphanVolume：孤儿卷状态机（0.3.0 新增，FR-STO-008；0.5.0 改写，ADR-0027）

```mermaid
stateDiagram-v2
  [*] --> DETECTED : 完整列表发现孤儿卷, 分类为 KNOWN_DELETED（有墓碑记录）
  [*] --> RETAINED : 完整列表发现孤儿卷, 分类为 UNKNOWN_OLD / UNKNOWN_NEW（无 DB 记录）或 CONFLICT
  DETECTED --> DELETING : GC: 宽限期满 ∧ 完整列表与一致性直读复核仍为孤儿 ∧ 未挂载 ∧ 无进行中的恢复/快照引用 ∧ 本 Shard 已在当前世代下对账 ∧ 无 hold_deletions ∧ now ≥ deletion_not_before ∧ Shard GC 未暂停 ∧ 未触发批量阈值
  DETECTED --> RETAINED : Admin: retain / 分类变为 UNKNOWN_* 或 CONFLICT
  RETAINED --> DETECTED : Admin: unretain [分类为 KNOWN_DELETED]
  RETAINED --> DELETING : Admin: delete-now [显式确认；默认先保存]
  DETECTED --> DELETING : Admin: delete-now [显式确认]
  DELETING --> DELETED : 一致性直读或完整列表确认卷已不存在 (含删除成功但响应丢失)
  DELETING --> DETECTED : 保存或删除失败 / 截止时间到仍无法确认 (退避重试)
  DETECTED --> RESOLVED : 出现对应非 DELETED 记录 / 所属 Shard 的完整列表中卷已消失
  RETAINED --> RESOLVED : 同上 / Admin: 收养为工作空间的卷 (FR-STO-009)
  DELETED --> [*]
  RESOLVED --> [*]
```

- 分类在每次**完整** Resync 时重算；分页失败、截断或列表期间 epoch 变化的 Resync 不重算、不推进任何转换（ADR-0027 决策 3）。
- 只有 `KNOWN_DELETED` 能进入 `DETECTED`；没有 DB 记录的卷（`UNKNOWN_OLD`/`UNKNOWN_NEW`）与 `CONFLICT` 从首次登记起即为 `RETAINED`，永不自动删除；`UNKNOWN_NEW`（卷 ID 晚于卷 ID 高水位）另作为中等证据告警并列入恢复报告（只对首次登记的记录产生，ADR-0030 决策 2）。
- `eligibleAt = firstSeenAt + orphanVolumeGracePeriod`；世代变更后另受 `deletion_not_before` 约束（SMR-10，取代 0.5.0 的放行时宽限重算）。
- `DELETING` 以条件更新进入（`WHERE status = 'DETECTED'`），带截止时间（默认 30 min [Assumption]）；`DeleteVolume` 的幂等键为 Provider 卷引用；"已不存在"只基于一致性读或完整列表，不基于一次错误响应。
- 所有转换产生审计事件（`storage.orphan_volume.*`，含分类、操作者与保存对象键）。

关联：FR-STO-008, FR-STO-009, INV-STO-005, INV-STO-006, INV-STO-007, FS-012, FS-058~061, ADR-0027。

## 11. SM-TeamMove：待接收的 Team 移动（0.4.0 新增，FR-TEN-016，用户裁决 6）

```mermaid
stateDiagram-v2
  [*] --> PENDING : User: SendTeam（team.move.send）[不成环 ∧ 深度可容纳 ∧ 目标 ACTIVE 非 PERSONAL ∧ 无其他 PENDING]
  PENDING --> ACCEPTED : User: ReceiveTeam（team.move.receive）[未过期 ∧ 父 Team 仍为发送时的源 ∧ 重新校验通过] / 重写子树 path、授权相关事件
  PENDING --> DECLINED : User: DeclineTeamMove（team.move.receive）
  PENDING --> CANCELLED : User: CancelTeamMove（team.move.send）/ System: 接收时发现源已变化（reason Stale）
  PENDING --> EXPIRED : Timer: expiresAt 已过（global_lease 持有者，或接收时惰性判定）
  ACCEPTED --> [*]
  DECLINED --> [*]
  CANCELLED --> [*]
  EXPIRED --> [*]
```

- 所有转换先 `FOR UPDATE` 该 `team_moves` 行，恰有一个生效；`ACCEPTED` 的写回与树重写、配额重校验在同一事务中，按树锁协议（`depth ASC, id ASC`）锁定源与目标祖先链及被移子树根（tenancy spec §5.10）。`PENDING` 有截止时间（`tenancy.tree.moveOfferTtl`），符合"每个过渡态有截止时间"。

## 12. SM-WorkspaceTransfer：待接收的工作空间所有权转移（0.4.0 新增，FR-WS-013，用户裁决 6）

```mermaid
stateDiagram-v2
  [*] --> PENDING : User: SendWorkspace（workspace.transfer.send）[接收人为本 Team 成员且持有 workspace.create ∧ 无其他 PENDING]
  PENDING --> ACCEPTED : 接收人: ReceiveWorkspace（workspace.transfer.receive）[未过期 ∧ owner 未变 ∧ 工作空间已停止 ∧ 接收人配额] / owner 改为接收人、清空 envOverrides、写 WORKSPACE 撤销条目
  PENDING --> DECLINED : 接收人: DeclineWorkspaceTransfer
  PENDING --> CANCELLED : User: CancelWorkspaceTransfer / System: owner 已变化（reason Stale）或工作空间被删除
  PENDING --> EXPIRED : Timer: expiresAt 已过
  ACCEPTED --> [*]
  DECLINED --> [*]
  CANCELLED --> [*]
  EXPIRED --> [*]
```

- 所有转换先 `FOR UPDATE` 该 `workspace_transfers` 行；`ACCEPTED` 另以工作空间的 `generation` CAS 写 owner，与 `start` 等命令串行化（workspace spec §5.8）。`PENDING` 有截止时间（`workspace.transfer.offerTtl`）。

## 13. SM-PlatformRecovery：平台恢复状态（0.5.0 新增；0.6.0 按 ADR-0030 改写；0.6.1 世代变更不自动作废会话，ADR-0033）

```mermaid
stateDiagram-v2
  [*] --> NORMAL
  NORMAL --> RECONCILING : System: 数据库世代变更（身份变化 / 强证据 POSITION_AHEAD（0.7.3 decided：只限平台自持的位置）、EPOCH_REGRESSION / Operator: admin recovery begin）
  RECONCILING --> RECONCILING : System: 又一次世代变更（重新计算未对账范围）
  RECONCILING --> NORMAL : System: 全部非 DECOMMISSIONED 的 Shard（含无记录实例的处置：确认消失，或超过 strayStopTimeout 后转为按工作空间的 RecoveryReviewRequired，0.6.5）与全部 SnapshotStore 已在当前世代下完成完整列举
```

| 状态 / 标记 | 含义 | 删除 | 启动 / 恢复 | 登录 | 已运行的工作空间 |
|---|---|---|---|---|---|
| `NORMAL` | 全部范围已在当前世代下对账 | 按 ADR-0027 照常（基于时间者另受 `deletion_not_before` 约束） | 允许 | 允许 | 不受影响 |
| `RECONCILING` | 发生了世代变更，仍有范围未对账 | 未对账范围暂停（INV-STO-007）；已对账范围照常 | 未对账的 Shard 上拒绝新建、启动与恢复（`UNAVAILABLE/SHARD_RECONCILING`，0.6.3，ADR-0036）；已对账的照常 | 允许（会话不自动失效；管理员执行 `admin recovery revoke-sessions` 时需重新登录，ADR-0033） | 不受影响 |
| `hold_deletions`（标记，任一状态） | 运维以 `admin recovery hold` 设置 | 全部范围暂停 | 不影响 | 不影响 | 不影响 |

- 状态由 `db_identity`（db spec §4.7）与各范围的已对账世代派生：`generation` 的递增是唯一的进入点，由连接建立时的身份检测、强证据或运维显式声明触发，条件更新保证并发检测只生效一次；`RECONCILING → NORMAL` 不需要任何人工步骤。
- 世代变更事务内的处置（`deletion_not_before`；0.6.1 起不写全局撤销条目、不让租约过期，ADR-0033）见 ADR-0030 决策 3；带 `RecoveryReviewRequired` 的工作空间不因回到 `NORMAL` 而解除，须管理员处置（FR-STO-009）。
- 0.5.0 的 `SUSPECTED`、`RECOVERING`、`RECONCILED` 与 `admin recovery dismiss`/`replay`/`complete` 已删除（deprecated，ID 不复用）；中等证据 `UNRECORDED_AFTER_HWM` 不改变本状态，只告警并列入报告。
- 所有转换产生告警级审计（`platform.db.generation_changed`、`platform.recovery.reconciled`、`platform.recovery.hold|released`）；管理员的全员重新登录产生 `platform.recovery.sessions_revoked`。

- Shard 的对账（0.6.3，ADR-0036 决策 2）= 完整 Resync + 停止并删除其中的无记录实例（卷不动）；全部无记录实例确认消失后才写入 `reconciled_generation`，因此对账完成时同一工作空间不会有第二个活动实例。

关联：FR-ADM-009, NFR-OPS-004, INV-STO-007, INV-OBS-006, SMR-10, FS-051, FS-058, ADR-0030, ADR-0033, ADR-0036。

## 14. SM-Template：模板（WorkspaceTemplate）与模板版本（0.5.0 新增，ADR-0025；0.6.0 按补充 0.6.0 改写版本规则；0.6.3：英文正式名 WorkspaceTemplate，ID `SM-Template` 保留，只写 slug 的引用为 LATEST，ADR-0025 补充 0.6.3）

```mermaid
stateDiagram-v2
  [*] --> T_ACTIVE : Admin: create（workspacetemplate.manage）
  T_ACTIVE --> T_DEPRECATED : Admin: deprecate
  T_DEPRECATED --> T_ACTIVE : Admin: undeprecate
  T_DEPRECATED --> [*] : Admin: delete [无任何引用，含保留期内已删除的工作空间]
```

```mermaid
stateDiagram-v2
  [*] --> V_ACTIVE : Admin: publish [版本号 > 该模板已发布的全部版本 ∧ 镜像以固定版本标签或不可变标签 + digest 引用 ∧ 契约测试记录存在 ∧ health.json 与 services[] 一致 ∧ 安全档位受支持 ∧ 影响已确认（若有不兼容的工作空间）]
  V_ACTIVE --> V_WITHDRAWN : Admin: withdraw [同一主版本内存在更高的 ACTIVE 版本]
```

- 模板状态名 `ACTIVE`/`DEPRECATED` 与版本状态名 `ACTIVE`/`WITHDRAWN`（图中以 `T_`/`V_` 前缀区分两张图，不是状态名的一部分）。
- 版本号为语义化版本 `MAJOR.MINOR.PATCH`，只增不减、不复用；内容发布后不可变。
- 工作空间以模板引用（`<slug>@<MAJOR>`、`@<MAJOR>.<MINOR>` 浮动，`@<MAJOR>.<MINOR>.<PATCH>` 固定）在每次启动时解析为"满足引用、`ACTIVE`、不低于 `workspaceTemplateVersionFloor` 的最高版本"；解析不到 → `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_UNAVAILABLE`；固定到 `WITHDRAWN` 版本 → `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`，自助出口为改用浮动引用或修复版本（ADR-0025 补充 0.6.0 §4）；`DEPRECATED` 只阻止新的引用，不阻止已有工作空间启动（INV-WS-015）。
- 所有转换产生审计（`workspace_template.*`，ADR-0025 补充 0.6.0 §7）。

关联：FR-WS-025, INV-WS-015, UC-031, ADR-0025。
