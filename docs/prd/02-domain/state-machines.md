# 状态机

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 状态机 |
| 状态 | Draft |
| 版本 | 0.3.4 |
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
| T2 | `PENDING` | `PROVISIONING` | Controller | 选中 Cluster 与其一个 `ACTIVE` 且 Agent `CONNECTED` 的 Shard（调度时写入 `lastClusterId`、`shardId`；ADR-0018）；Volume `READY`（或 source=SNAPSHOT 时恢复完成） | 创建 WorkspaceInstance(`PENDING`)；`Provider.CreateInstance` | FR-RT-004, FR-STO-001, FR-NET-011 |
| T3 | `PENDING` | `FAILED` | Controller | 无 Cluster / Volume 失败 / 超时 5 min | reason ∈ {`NoClusterAvailable`, `VolumeCreateFailed`, `SchedulingTimeout`}；`shardId=null`（INV-WS-014） | FR-WS-018 |
| T4 | `PROVISIONING` | `INITIALIZING` | Runtime | Supervisor 以实例 token 注册 | 记录 `supervisorEndpoint`；下发 resolvedConfig、env、git 凭据 | FR-RT-006 |
| T5 | `PROVISIONING` | `FAILED` | Runtime / Timer | 镜像拉取失败 / 容器崩溃 / 超时 10 min | `Provider.DeleteInstance`；reason ∈ {`ImagePullFailed`, `InstanceCrashed`, `ProvisioningTimeout`} | NFR-AVL-007 |
| T6 | `INITIALIZING` | `RUNNING` | Runtime | IDE 就绪探针通过 | 写 `ideUrl`；Gateway 路由表加入；开始计量；事件 | FR-WS-010 |
| T7 | `INITIALIZING` | `FAILED` | Runtime / Timer | 内容初始化失败（仓库拒绝、快照损坏）/ 超时 15 min | 删除实例；reason ∈ {`RepositoryAccessDenied`, `SnapshotRestoreFailed`, `InitTimeout`} | FR-WS-018 |
| T8 | `RUNNING` / `PROVISIONING` / `INITIALIZING` | `STOPPING` | User `stop` / Timer / Admin / System | `desiredState=STOPPED`；非 `DELETING`；所绑定 Shard 的 Agent 非 `UNREACHABLE`（否则 MS-01 的 `stop` 命令被拒绝 `AGENT_UNAVAILABLE`；MS-02 命令被接受、`desiredState` 先行写入，本转换在该 Shard 的 Agent 重连对账后执行，FR-WS-021） | `Provider.StopInstance`（优雅期 30 s）；condition `AutoStopped` 若非用户触发 | FR-WS-002/003/016/021 |
| T9 | `RUNNING` | `FAILED` | Runtime 对账 | Provider 报告实例崩溃；或实例不在本 Shard 列表中**且**按确定性名称直读确认不存在（存在但所有权标签不符 → condition `OwnershipConflict`，不走本转换，INV-RT-010） | reason `InstanceLost`；卷保留；Gateway 路由移除 | FR-RT-008, FR-RT-014 |
| T10 | `STOPPING` | `STOPPED` | Runtime / Controller | 实例终止确认；或 2 min 后强制 | 结束计量；`stoppedAt=now`；Gateway 路由移除；condition `ForcedStop` 若强制 | NFR-PERF-005 |
| T11 | `STOPPED` | `PROVISIONING` | User `start` | 所绑定 Shard 生命周期 ∈ {`ACTIVE`, `CORDONED`} 且 Agent `CONNECTED`（否则 `AGENT_UNAVAILABLE`）；Cluster 生命周期 ∈ {`ACTIVE`, `CORDONED`}；配额 `maxRunning`（事务内） | 复用 Volume；新 WorkspaceInstance | FR-RT-004, UC-006 |
| T12 | `STOPPED` | `ARCHIVING` | Timer / System | Timer：`now - stoppedAt > archiveAfterStoppedDays` 且 `!pinned`；System：所绑定 Shard 处于 `DRAINING`（FR-WS-023，不受 `pinned` 限制，`pinned` 者在通知期满后）；所绑定 Shard 的 Agent `CONNECTED` | 创建 Snapshot(kind=ARCHIVE)；`Provider.ExecSnapshot`（辅助实例） | FR-WS-006 |
| T13 | `ARCHIVING` | `ARCHIVED` | Controller | Snapshot `READY`（校验 checksum） | `Provider.DeleteVolume`；`volumeId=null`；`shardId=null`；`archivedAt=now` | NFR-AVL-006 |
| T14 | `ARCHIVING` | `STOPPED` | Controller | Snapshot `FAILED` | 卷保留；condition `ArchiveFailed`；下轮重试（退避） | NFR-AVL-006 |
| T15 | `ARCHIVED` | `RESTORING` | User `start` | 任一 Cluster 可访问该 SnapshotStore；配额 | 选 Cluster 与其一个 `ACTIVE` 且 Agent `CONNECTED` 的 Shard（写入 `shardId`）；`CreateVolume` + `RestoreVolume` | FR-STO-003, FR-NET-011 |
| T16 | `RESTORING` | `PROVISIONING` | Controller | 卷恢复完成 | 同 T2 | — |
| T17 | `RESTORING` | `ARCHIVED` | Controller | 恢复失败 / 超时 15 min | 删除半成品卷；`volumeId=null`；`shardId=null`（INV-WS-014）；condition `RestoreFailed` | — |
| T18 | `FAILED` | `PROVISIONING` / `PENDING` | User `start` | 配额 | 若 `volumeId` 存在 → PROVISIONING，否则 PENDING；清除 FAILED 相关 condition | FR-WS-018 |
| T19 | 任意非终态 | `DELETING` | User `delete` | 权限 | `desiredState=DELETED`；若有实例先 Stop；`deletedAt` 预置 | FR-WS-004 |
| T20 | `DELETING` | `DELETED` | Controller | 实例已销毁 | 卷与快照保留；Gateway 移除；配额释放（`maxWorkspaces` 不再计数） | FR-WS-004 |
| T21 | `DELETED` | `STOPPED` | Owner/Admin `restore` | 保留期内；配额 | 清除 `deletedAt` | FR-WS-004（P1） |
| T22 | `DELETED` | `PURGED` | Timer/GC | `now - deletedAt > retentionDays` | `DeleteVolume`；删除非 retain 快照；`shardId=null`；记录 | FR-STO-005 |
| T23 | `PENDING` | `PENDING` | Controller | 已绑定 Shard 但 `volumeId` 为空，且该 Shard 的 Agent `UNREACHABLE` 或 Shard 非 `ACTIVE` | 清空 `shardId`/`lastClusterId`，重新调度（ADR-0018 §8） | FR-RT-004 |
| T24 | `RUNNING` / `STOPPED` / `ARCHIVING` / 过渡态 | `FAILED` / `ARCHIVED` | Admin（Shard 强制退役，SMR-09） | 所绑定 Shard 被强制退役（确认数据丢失） | 有 `READY` 的 ARCHIVE 快照 → `ARCHIVED`；否则 `FAILED`（reason `ShardLost`）；`volumeId=null`；`shardId=null`；Gateway 路由移除 | FR-RT-015 |

### 1.4 并发与幂等规则

- 同一 Workspace 的命令通过 `generation` 乐观锁串行化：API 写 `desiredState` 时 `UPDATE ... WHERE generation = :expected`；失败返回 `409 WORKSPACE_BUSY` 或 `409 CONFLICT`（FR-WS-012）。
- 所绑定 Shard 的 Agent `UNREACHABLE` 期间（FR-WS-021，0.3.4 由 Cluster 粒度改为 Shard 粒度，ADR-0018 §8）：`start` 返回 `409 AGENT_UNAVAILABLE`；`stop` 在 MS-01 返回 `409 AGENT_UNAVAILABLE` 且不写 `desiredState`，在 MS-02 写入 `desiredState=STOPPED`（generation +1）并返回成功（响应中 `desiredState=STOPPED`、`phase` 未变），该 Shard 的 Agent 重连对账后执行 T8；同 Cluster 其他 Shard 的工作空间不受影响。
- 计时器（FS-001）：Shard 失联期间，该 Shard 工作空间的不活动计时暂停，恢复后以恢复时刻为基准；过渡态的 `phase_deadline` 按该 Shard 的**累计**失联时长顺延，累计顺延超过 `runtime.maxDeadlineExtension`（默认 2 h [Assumption，A-012]）→ `FAILED`（reason `ShardUnreachableTimeout`），保证过渡态有界（INV-WS-008）。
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

> 0.3.4（ADR-0018）：Cluster 只存储**管理生命周期**；`READY/DEGRADED/UNREACHABLE` 改为由各 Shard 计算的**派生健康视图**，只用于展示、告警与调度过滤，不作为任何工作空间守卫的输入（SMR-08）。原 `PENDING → DEGRADED`（版本不兼容）改为 Shard condition `IncompatibleAgent`。

```mermaid
stateDiagram-v2
  [*] --> PENDING : Admin 创建 (同时创建 default Shard), 等待 Agent 注册
  PENDING --> ACTIVE : default Shard 的 Agent 首次注册成功
  ACTIVE --> CORDONED : Admin: cordon
  CORDONED --> ACTIVE : Admin: uncordon
  CORDONED --> DRAINING : Admin: drain
  DRAINING --> CORDONED : 全部 Shard 的实例已停止
  CORDONED --> DECOMMISSIONED : Admin: decommission [全部 Shard 无运行实例且无卷]
  ACTIVE --> DECOMMISSIONED : Admin: decommission --force [全部 Shard 的 Agent 失联 > 阈值, 确认数据丢失]
  CORDONED --> DECOMMISSIONED : Admin: decommission --force [同上]
  DECOMMISSIONED --> [*]
```

| 生命周期 | 可调度新实例 | 可启动已有卷的工作空间 | 现有实例 |
|---|---|---|---|
| `PENDING` | ✗ | — | — |
| `ACTIVE` | ✓（再按 Shard 过滤） | ✓（再按所绑定 Shard 判定，T11） | 正常 |
| `CORDONED` | ✗ | ✓（已有卷允许 [Assumption]） | 正常 |
| `DRAINING` | ✗ | ✗ | 逐个停止，通知用户 |
| `DECOMMISSIONED` | ✗ | ✗ | 实例/卷视为丢失 → 工作空间 `FAILED/ClusterLost` 或（有归档）`ARCHIVED` |

派生健康视图（不存储）：

| 健康 | 条件 |
|---|---|
| `READY` | 全部非 `DECOMMISSIONED` Shard 的 Agent `CONNECTED` 且无 Shard condition |
| `DEGRADED` | 部分 Shard 的 Agent 为 `PENDING`/`UNREACHABLE`，或带 condition（`IncompatibleAgent`、`ProviderUnavailable`、`ConfigDrift`、`ScopeConflict`、SnapshotStore 不可达等）；conditions 列出 Shard 与原因 |
| `UNREACHABLE` | 全部非 `DECOMMISSIONED` Shard 的 Agent `UNREACHABLE` |

关联：FR-RT-003/009/012/013, UC-003, UC-014, ADR-0018。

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
| SMR-02 | Shard 的 Agent → `UNREACHABLE` 不改变该 Shard 上 Workspace 的 `phase`，只添加 condition `AgentUnreachable` 并按 §1.4 处理计时器；同 Cluster 其他 Shard 不受影响。Cluster → `DECOMMISSIONED`（或 Shard 强制退役，SMR-09）才将 `RUNNING/STOPPED` 转为 `FAILED`。（0.3.4 由 Cluster 粒度改为 Shard 粒度，ADR-0018） |
| SMR-03 | User → `SUSPENDED/DEACTIVATED` 与 Team → `ARCHIVED` 通过领域事件触发 Workspace 的 T8（stop），而非直接修改 Workspace。 |
| SMR-04 | Snapshot `READY` 是 Workspace T13（`ARCHIVING → ARCHIVED`）的前置守卫，顺序不可颠倒（NFR-AVL-006）。 |
| SMR-05 | Cluster → `DECOMMISSIONED` ⇒ 其全部 Shard → `DECOMMISSIONED`（同一事务）；Shard `CORDONED`/`DRAINING` 使 Scheduler 不再为新卷选择该 Shard；`CORDONED` 不改变已绑定工作空间的 `phase`，`DRAINING` 按 SM-Shard 停止并归档其工作空间。 |
| SMR-06 | Shard 的 Gateway 失联（`gatewayLastSeenAt` 过期）不改变 Shard `status` 与其工作空间 `phase`；只影响 Scheduler 打分并触发告警（FS-028）。 |
| SMR-07 | 孤儿卷（SM-OrphanVolume）不是 Volume 实体，不进入 SM-Volume；一旦控制面出现与之对应的非 `DELETED` Volume 记录，孤儿卷记录转 `RESOLVED`。 |
| SMR-08 | （0.3.4）Cluster 的健康是派生视图，不作为任何工作空间转换的守卫输入；工作空间守卫只读取所绑定 Shard 的生命周期与 Agent 连通性，以及 Cluster 的**管理生命周期**。`shardId` 为空的工作空间（未调度的 `PENDING`、`ARCHIVED`）不受任何 Shard 状态影响。 |
| SMR-09 | （0.3.4）Shard 强制退役（SM-Shard）⇒ 同一事务内：该 Shard 的全部工作空间按 T24 转为 `ARCHIVED`（有 `READY` 的 ARCHIVE 快照）或 `FAILED(ShardLost)`，清空 `volumeId`/`shardId`；Shard → `DECOMMISSIONED`；同 Cluster 其他 Shard 不受影响。 |

## 9. SM-Shard：Shard 状态机（0.3.0 新增，ADR-0011；0.3.4 扩展，ADR-0018）

```mermaid
stateDiagram-v2
  [*] --> ACTIVE : Admin 创建 / Cluster 注册时自动创建 default
  ACTIVE --> CORDONED : Admin: cordon
  CORDONED --> ACTIVE : Admin: uncordon
  CORDONED --> DRAINING : Admin: drain
  DRAINING --> CORDONED : 无绑定工作空间
  CORDONED --> DECOMMISSIONED : Admin: decommission [无绑定工作空间 ∧ 作用域内本 Shard 的孤儿已登记或清理 ∧ 非最后一个 Shard]
  ACTIVE --> DECOMMISSIONED : Admin: force-decommission [确认数据丢失 ∧ 非最后一个 Shard] (SMR-09)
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
| `DRAINING` | ✗ | 通知（默认 10 min 倒计时）→ 停止（`AutoStopped/ShardDrain`）→ 管理员归档（FR-WS-023）；`pinned` 工作空间在 `shardDrainNoticePeriod`（默认 72 h [Assumption]）后同样归档；归档失败的保留在 Shard 上并告警 | 下发 | 服务 |
| `DECOMMISSIONED` | ✗ | 不允许存在（正常退役的守卫）；强制退役时按 SMR-09 处理 | 停止下发；Gateway 凭据吊销 | Agent 凭据吊销 |

- Agent 连通性 `agentConnectivity ∈ {PENDING, CONNECTED, UNREACHABLE}` 是派生属性（由 `shard_leases` 与 `agentLastSeenAt` 计算，心跳超时 60 s），不是本状态机的状态；它影响调度（T2/T15）与工作空间守卫（SMR-02/08），不改变 Shard 生命周期。
- 守卫：Cluster 的最后一个非 `DECOMMISSIONED` Shard 不可被单独 decommission 或 force-decommission（应退役整个 Cluster）。不支持把已绑定工作空间在线迁移到另一个 Shard：卷位于 Shard 作用域内（ADR-0018 §8）。

关联：FR-NET-011, FR-RT-013/015, FR-WS-023, INV-WS-014, ADR-0011, ADR-0018。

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
