# 状态机

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 状态机 |
| 状态 | Draft |
| 版本 | 0.3.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [domain-model.md](domain-model.md), [../01-requirements/functional-requirements.md](../01-requirements/functional-requirements.md) |

> 约定：每个状态机有 ID `SM-<Entity>`；状态名为 UPPER_SNAKE；转换标注 `触发者: 事件 [守卫] / 动作`。触发者 ∈ {User, Controller, Runtime, Timer, Admin}。所有转换都必须产生 `*.phase.changed` 事件与审计记录（FR-WS-019）。

## 1. SM-Workspace：Workspace 生命周期状态机（核心）

### 1.1 状态枚举 `WorkspacePhase`

| 状态 | 含义 | 占用计算 | 占用卷 | 计入 `maxWorkspaces` | 计入 `maxRunning` |
|---|---|---|---|---|---|
| `PENDING` | 已创建，等待调度（选择 Cluster、创建卷） | 否 | 创建中 | ✓ | ✓ |
| `PROVISIONING` | Provider 正在创建实例（镜像拉取、容器启动） | ✓ | ✓ | ✓ | ✓ |
| `INITIALIZING` | Supervisor 已连接，正在克隆/恢复内容、执行 init 任务、启动 IDE | ✓ | ✓ | ✓ | ✓ |
| `RUNNING` | IDE 就绪，可访问 | ✓ | ✓ | ✓ | ✓ |
| `STOPPING` | 正在优雅停止实例 | ✓ | ✓ | ✓ | ✓ |
| `STOPPED` | 实例已销毁，卷保留 | 否 | ✓ | ✓ | 否 |
| `ARCHIVING` | 正在创建归档快照并释放卷 | 否（辅助实例） | ✓ | ✓ | 否 |
| `ARCHIVED` | 卷已释放，内容在归档快照 | 否 | 否 | ✓ | 否 |
| `RESTORING` | 正在从归档快照恢复卷 | 否 | 创建中 | ✓ | ✓ |
| `FAILED` | 启动/恢复失败，卷（若有）保留 | 否 | 可能 | ✓ | 否 |
| `DELETING` | 正在停止实例并软删除 | 可能 | ✓ | ✓ | 否 |
| `DELETED` | 软删除，保留期内可恢复（P1） | 否 | ✓（直到 purge） | 否 | 否 |
| `PURGED` | 硬删除完成（仅审计可见） | 否 | 否 | 否 | 否 |

### 1.2 状态图

```mermaid
stateDiagram-v2
  [*] --> PENDING : User: create / 配额原子扣减
  PENDING --> PROVISIONING : Controller: cluster selected, volume READY / Provider.CreateInstance
  PENDING --> FAILED : Controller: no cluster / volume failed / timeout(5m)
  PROVISIONING --> INITIALIZING : Runtime: supervisor registered
  PROVISIONING --> FAILED : Runtime: image pull failed / crash / Controller: timeout(10m)
  PROVISIONING --> STOPPING : User: stop
  INITIALIZING --> RUNNING : Runtime: IDE ready
  INITIALIZING --> FAILED : Runtime: content init failed (repo access denied) / timeout(15m)
  INITIALIZING --> STOPPING : User: stop
  RUNNING --> STOPPING : User: stop / Timer: inactivity / Timer: maxDuration / Admin: drain / System: user suspended
  RUNNING --> FAILED : Runtime: instance lost (对账发现) / crash
  STOPPING --> STOPPED : Runtime: instance terminated / Controller: force after 2m
  STOPPED --> PROVISIONING : User: start [volume cluster READY]
  STOPPED --> ARCHIVING : Timer: stopped > archiveAfterStoppedDays [not pinned]
  STOPPED --> DELETING : User: delete
  ARCHIVING --> ARCHIVED : Controller: snapshot READY & volume deleted
  ARCHIVING --> STOPPED : Controller: snapshot failed (卷保留, condition ArchiveFailed)
  ARCHIVED --> RESTORING : User: start
  ARCHIVED --> DELETING : User: delete
  RESTORING --> PROVISIONING : Controller: volume restored
  RESTORING --> ARCHIVED : Controller: restore failed (condition RestoreFailed)
  FAILED --> PROVISIONING : User: start (retry) [volume exists or recreate]
  FAILED --> PENDING : User: start (retry) [no volume]
  FAILED --> DELETING : User: delete
  RUNNING --> DELETING : User: delete / 先执行 stop 序列
  DELETING --> DELETED : Controller: instance gone (卷保留)
  DELETED --> STOPPED : Admin/Owner: restore [within retention] (P1)
  DELETED --> PURGED : Timer: retention expired / GC: volume & snapshots deleted
  PURGED --> [*]
```

### 1.3 转换表（含守卫与动作）

| # | 从 | 到 | 触发 | 守卫 | 动作 | 关联 |
|---|---|---|---|---|---|---|
| T1 | — | `PENDING` | User `create` | 权限 `workspace.create`；配额（事务内） | 创建 Workspace(`desiredState=RUNNING`, generation=1)；事件 `workspace.created` | FR-WS-001, NFR-ISO-002 |
| T2 | `PENDING` | `PROVISIONING` | Controller | 选中 Cluster 与其一个 `ACTIVE` Shard（调度时写入 `lastClusterId`、`shardId`）；Volume `READY`（或 source=SNAPSHOT 时恢复完成） | 创建 WorkspaceInstance(`PENDING`)；`Provider.CreateInstance` | FR-RT-004, FR-STO-001, FR-NET-011 |
| T3 | `PENDING` | `FAILED` | Controller | 无 Cluster / Volume 失败 / 超时 5 min | reason ∈ {`NoClusterAvailable`, `VolumeCreateFailed`, `SchedulingTimeout`} | FR-WS-018 |
| T4 | `PROVISIONING` | `INITIALIZING` | Runtime | Supervisor 以实例 token 注册 | 记录 `supervisorEndpoint`；下发 resolvedConfig、env、git 凭据 | FR-RT-006 |
| T5 | `PROVISIONING` | `FAILED` | Runtime / Timer | 镜像拉取失败 / 容器崩溃 / 超时 10 min | `Provider.DeleteInstance`；reason ∈ {`ImagePullFailed`, `InstanceCrashed`, `ProvisioningTimeout`} | NFR-AVL-007 |
| T6 | `INITIALIZING` | `RUNNING` | Runtime | IDE 就绪探针通过 | 写 `ideUrl`；Gateway 路由表加入；开始计量；事件 | FR-WS-010 |
| T7 | `INITIALIZING` | `FAILED` | Runtime / Timer | 内容初始化失败（仓库拒绝、快照损坏）/ 超时 15 min | 删除实例；reason ∈ {`RepositoryAccessDenied`, `SnapshotRestoreFailed`, `InitTimeout`} | FR-WS-018 |
| T8 | `RUNNING` / `PROVISIONING` / `INITIALIZING` | `STOPPING` | User `stop` / Timer / Admin / System | `desiredState=STOPPED`；非 `DELETING`；所在 Cluster 非 `UNREACHABLE`（否则 MS-01 的 `stop` 命令被拒绝 `CLUSTER_UNAVAILABLE`；MS-02 命令被接受、`desiredState` 先行写入，本转换在 Agent 重连对账后执行，FR-WS-021） | `Provider.StopInstance`（优雅期 30 s）；condition `AutoStopped` 若非用户触发 | FR-WS-002/003/016/021 |
| T9 | `RUNNING` | `FAILED` | Runtime 对账 | Provider 报告实例不存在 / 崩溃 | reason `InstanceLost`；卷保留；Gateway 路由移除 | FR-RT-008 |
| T10 | `STOPPING` | `STOPPED` | Runtime / Controller | 实例终止确认；或 2 min 后强制 | 结束计量；`stoppedAt=now`；Gateway 路由移除；condition `ForcedStop` 若强制 | NFR-PERF-005 |
| T11 | `STOPPED` | `PROVISIONING` | User `start` | 卷所在 Cluster `READY` 且未 cordon；配额 `maxRunning`（事务内） | 复用 Volume；新 WorkspaceInstance | FR-RT-004, UC-006 |
| T12 | `STOPPED` | `ARCHIVING` | Timer | `now - stoppedAt > archiveAfterStoppedDays`；`!pinned`；Cluster READY | 创建 Snapshot(kind=ARCHIVE)；`Provider.ExecSnapshot`（辅助实例） | FR-WS-006 |
| T13 | `ARCHIVING` | `ARCHIVED` | Controller | Snapshot `READY`（校验 checksum） | `Provider.DeleteVolume`；`volumeId=null`；`shardId=null`；`archivedAt=now` | NFR-AVL-006 |
| T14 | `ARCHIVING` | `STOPPED` | Controller | Snapshot `FAILED` | 卷保留；condition `ArchiveFailed`；下轮重试（退避） | NFR-AVL-006 |
| T15 | `ARCHIVED` | `RESTORING` | User `start` | 任一 Cluster 可访问该 SnapshotStore；配额 | 选 Cluster 与 Shard（写入 `shardId`）；`CreateVolume` + `RestoreVolume` | FR-STO-003, FR-NET-011 |
| T16 | `RESTORING` | `PROVISIONING` | Controller | 卷恢复完成 | 同 T2 | — |
| T17 | `RESTORING` | `ARCHIVED` | Controller | 恢复失败 / 超时 15 min | 删除半成品卷；condition `RestoreFailed` | — |
| T18 | `FAILED` | `PROVISIONING` / `PENDING` | User `start` | 配额 | 若 `volumeId` 存在 → PROVISIONING，否则 PENDING；清除 FAILED 相关 condition | FR-WS-018 |
| T19 | 任意非终态 | `DELETING` | User `delete` | 权限 | `desiredState=DELETED`；若有实例先 Stop；`deletedAt` 预置 | FR-WS-004 |
| T20 | `DELETING` | `DELETED` | Controller | 实例已销毁 | 卷与快照保留；Gateway 移除；配额释放（`maxWorkspaces` 不再计数） | FR-WS-004 |
| T21 | `DELETED` | `STOPPED` | Owner/Admin `restore` | 保留期内；配额 | 清除 `deletedAt` | FR-WS-004（P1） |
| T22 | `DELETED` | `PURGED` | Timer/GC | `now - deletedAt > retentionDays` | `DeleteVolume`；删除非 retain 快照；`shardId=null`；记录 | FR-STO-005 |

### 1.4 并发与幂等规则

- 同一 Workspace 的命令通过 `generation` 乐观锁串行化：API 写 `desiredState` 时 `UPDATE ... WHERE generation = :expected`；失败返回 `409 WORKSPACE_BUSY` 或 `409 CONFLICT`（FR-WS-012）。
- Cluster `UNREACHABLE` 期间（FR-WS-021）：`start` 返回 `409 CLUSTER_UNAVAILABLE`；`stop` 在 MS-01 返回 `409 CLUSTER_UNAVAILABLE` 且不写 `desiredState`，在 MS-02 写入 `desiredState=STOPPED`（generation +1）并返回成功（响应中 `desiredState=STOPPED`、`phase` 未变），Agent 重连对账后执行 T8；排队期间所有计时器暂停（同 FS-001）。
- 命令幂等：`stop` 对 `STOPPED`/`STOPPING`/`ARCHIVED` 返回 200 无副作用；`start` 对 `RUNNING`/`PROVISIONING`/`INITIALIZING` 返回 200；`delete` 对 `DELETING`/`DELETED` 返回 200。
- 过渡态（`PROVISIONING`、`INITIALIZING`、`STOPPING`、`ARCHIVING`、`RESTORING`、`DELETING`）中仅允许 `stop`（对前三者）与 `delete`；其他命令 `409 WORKSPACE_BUSY`。
- Controller 的每次 reconcile 必须是幂等的：以 `(desiredState, phase, 实例实际状态)` 为输入计算下一步，Provider 调用使用 `idempotencyKey = instanceId`。

## 2. SM-WorkspaceInstance：WorkspaceInstance 状态机

```mermaid
stateDiagram-v2
  [*] --> PENDING : Controller 创建记录
  PENDING --> CREATING : Provider.CreateInstance 接受
  CREATING --> RUNNING : Runtime 报告容器运行且 Supervisor 已注册
  CREATING --> FAILED : Runtime 报告失败 / 超时
  RUNNING --> STOPPING : Provider.StopInstance
  RUNNING --> FAILED : 实例丢失 / 崩溃
  STOPPING --> STOPPED : Runtime 确认终止
  STOPPING --> STOPPED : 强制删除超时
  STOPPED --> [*]
  FAILED --> [*]
```

实例终态 `STOPPED` / `FAILED` 不可逆；Workspace 重新启动产生新实例。

## 3. SM-User：User 状态机

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : JIT 供应 / 管理员创建
  ACTIVE --> SUSPENDED : Admin: suspend / System: 安全策略 / System: IdP 停用 [无可用 Identity]
  SUSPENDED --> ACTIVE : Admin: unsuspend
  ACTIVE --> DEACTIVATED : Admin: deactivate / User: 自助注销 (P2)
  SUSPENDED --> DEACTIVATED : Admin: deactivate
  DEACTIVATED --> [*]
```

| 转换 | 动作 |
|---|---|
| → `SUSPENDED` | 撤销全部 Session/PAT（≤ 60 s）；各 Team 中运行工作空间按策略停止（condition `AutoStopped/UserSuspended`）；IdP 登录被拒 `IAM_USER_SUSPENDED`；由目录同步触发时 reason 为 `IdpDeprovisioned`（FR-IAM-014），IdP 恢复后不自动解除（需 Admin unsuspend，OQ-029） |
| → `DEACTIVATED` | 同上；个人 Team `ARCHIVED`；Identity 解绑（保留审计）；在其他 Team 的 Membership 删除，工作空间按 `memberRemovalPolicy` |
| `SUSPENDED` → `ACTIVE` | 不自动恢复工作空间 |

关联：FR-IAM-008, FR-IAM-014, FR-ADM-006, UC-015, UC-023。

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

```mermaid
stateDiagram-v2
  [*] --> PENDING : Admin 创建, 等待 Agent 注册
  PENDING --> READY : Agent: Register 成功, capabilities 兼容
  PENDING --> DEGRADED : Agent: 版本不兼容
  READY --> UNREACHABLE : Timer: heartbeat 丢失 > 60s
  UNREACHABLE --> READY : Agent 重连并完成对账
  READY --> DEGRADED : Agent 上报部分能力不可用 (如 SnapshotStore 不可达)
  DEGRADED --> READY : 恢复
  READY --> CORDONED : Admin: cordon
  DEGRADED --> CORDONED : Admin: cordon
  CORDONED --> READY : Admin: uncordon
  CORDONED --> DRAINING : Admin: drain
  DRAINING --> CORDONED : 所有实例已停止
  UNREACHABLE --> DECOMMISSIONED : Admin: decommission [失联 > 阈值, 确认数据丢失]
  CORDONED --> DECOMMISSIONED : Admin: decommission [无运行实例且无卷]
  DECOMMISSIONED --> [*]
```

| 状态 | 可调度新实例 | 可启动已有卷的工作空间 | 现有实例 |
|---|---|---|---|
| `READY` | ✓ | ✓ | 正常 |
| `DEGRADED` | 视能力（如仅快照不可用则可调度） | ✓ | 正常 |
| `UNREACHABLE` | ✗ | ✗（`CLUSTER_UNAVAILABLE`） | condition `ClusterUnreachable` |
| `CORDONED` | ✗ | ✓（已有卷允许 [Assumption]） | 正常 |
| `DRAINING` | ✗ | ✗ | 逐个停止，通知用户 |
| `DECOMMISSIONED` | ✗ | ✗ | 实例/卷视为丢失 → 工作空间 `FAILED/ClusterLost` 或（有归档）`ARCHIVED` |

关联：FR-RT-003/009/012, UC-003, UC-014。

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
  CREATING --> FAILED : Provider 失败 / 超时(5m)
  READY --> DELETING : 归档完成 / 工作空间 PURGED
  FAILED --> DELETING : 清理
  DELETING --> DELETED : Provider 确认
  DELETED --> [*]
```

## 8. 状态机之间的耦合规则

| 规则 | 说明 |
|---|---|
| SMR-01 | Workspace `phase` 由 Controller 根据 WorkspaceInstance 与 Volume 的状态推导，而非由 API 直接设置（除 `PENDING` 与 `DELETING` 由命令直接触发）。 |
| SMR-02 | Cluster → `UNREACHABLE` 不改变其上 Workspace 的 `phase`，只添加 condition；→ `DECOMMISSIONED` 才将 `RUNNING/STOPPED` 转为 `FAILED`。 |
| SMR-03 | User → `SUSPENDED/DEACTIVATED` 与 Team → `ARCHIVED` 通过领域事件触发 Workspace 的 T8（stop），而非直接修改 Workspace。 |
| SMR-04 | Snapshot `READY` 是 Workspace T13（`ARCHIVING → ARCHIVED`）的前置守卫，顺序不可颠倒（NFR-AVL-006）。 |
| SMR-05 | Cluster → `DECOMMISSIONED` ⇒ 其全部 Shard → `DECOMMISSIONED`（同一事务）；Shard `CORDONED` 不改变已绑定工作空间的 `phase`，只使 Scheduler 不再为新卷选择该 Shard。 |
| SMR-06 | Shard 的 Gateway 失联（`gatewayLastSeenAt` 过期）不改变 Shard `status` 与其工作空间 `phase`；只影响 Scheduler 打分并触发告警（FS-028）。 |
| SMR-07 | 孤儿卷（SM-OrphanVolume）不是 Volume 实体，不进入 SM-Volume；一旦控制面出现与之对应的非 `DELETED` Volume 记录，孤儿卷记录转 `RESOLVED`。 |

## 9. SM-Shard：Shard 状态机（0.3.0 新增，ADR-0011）

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : Admin 创建 / Cluster 注册时自动创建 default
  ACTIVE --> CORDONED : Admin: cordon
  CORDONED --> ACTIVE : Admin: uncordon
  CORDONED --> DECOMMISSIONED : Admin: decommission [无绑定工作空间]
  ACTIVE --> DECOMMISSIONED : System: Cluster DECOMMISSIONED (SMR-05)
  CORDONED --> DECOMMISSIONED : System: Cluster DECOMMISSIONED (SMR-05)
  DECOMMISSIONED --> [*]
```

| 状态 | 可绑定新工作空间 | 已绑定工作空间 | Gateway 路由 |
|---|---|---|---|
| `ACTIVE` | ✓ | 正常 | 下发 |
| `CORDONED` | ✗ | 正常（可启停） | 下发 |
| `DECOMMISSIONED` | ✗ | 不允许存在（守卫）；随 Cluster 退役时其工作空间按 SM-Cluster 处理 | 停止下发；Gateway 凭据吊销 |

守卫：Cluster 的最后一个非 `DECOMMISSIONED` Shard 不可被单独 decommission（Cluster 至少保留一个 Shard，直到 Cluster 自身退役）。不支持把已绑定工作空间在线迁移到另一个 Shard（OQ-028）。

关联：FR-NET-011, INV-WS-014, ADR-0011。

## 10. SM-OrphanVolume：孤儿卷状态机（0.3.0 新增，FR-STO-008）

```mermaid
stateDiagram-v2
  [*] --> DETECTED : Resync 发现孤儿卷, 分类为 KNOWN_DELETED 或 UNKNOWN_OLD
  [*] --> RETAINED : Resync 发现孤儿卷, 分类为 UNKNOWN_NEW 或 CONFLICT
  DETECTED --> DELETING : GC: 宽限期满 ∧ 复核仍为孤儿 ∧ 未挂载 ∧ 未触发批量阈值 ∧ GC 未暂停
  DETECTED --> RETAINED : Admin: retain
  RETAINED --> DETECTED : Admin: unretain [分类为 KNOWN_DELETED 或 UNKNOWN_OLD]
  RETAINED --> DELETING : Admin: delete-now [显式确认]
  DETECTED --> DELETING : Admin: delete-now [显式确认]
  DELETING --> DELETED : (可选保存成功后) Provider 确认删除
  DELETING --> DETECTED : 保存或删除失败 (退避重试)
  DETECTED --> RESOLVED : 控制面出现对应 Volume 记录 / Provider 中卷已消失
  RETAINED --> RESOLVED : 同上
  DELETED --> [*]
  RESOLVED --> [*]
```

- 分类在每次 Resync 时重算；分类变为 `UNKNOWN_NEW`/`CONFLICT` 的 `DETECTED` 记录立即转 `RETAINED`。
- `eligibleAt = firstSeenAt + orphanVolumeGracePeriod`；`DELETING` 有截止时间（默认 30 min [Assumption]），超时回到 `DETECTED` 并退避。
- 所有转换产生审计事件（`storage.orphan_volume.*`，含分类、操作者与保存对象键）。

关联：FR-STO-008, INV-STO-005, FS-012。
