# ADR-0036：数据库世代变更后，受影响 Shard 完成对账前拒绝新建、启动与恢复工作空间

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.3 新增）。落实所有者 2026-10-17 对 OQ-067 的裁决（"拒绝新建/启动/恢复工作空间的操作"），关闭 OQ-067。**取代** [ADR-0033](ADR-0033-admin-initiated-global-relogin.md) 补充（0.6.1 二）中"Shard/Store 对账照常进行但不拒绝启动与恢复"一句；**恢复** [ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md) 决策 5 中的 `503 SHARD_RECONCILING`（范围按本 ADR 决策 1 重新限定）；ADR-0030 决策 6 中"新建：允许（调度优先选择已对账的 Shard）"由本 ADR 决策 1 取代。ADR-0033 的其余决策（不自动作废会话、不让租约过期、管理员 `revoke-sessions`）不变。补充 0.6.5：无记录实例处置不受删除暂停约束、判定标签、`strayStopTimeout` 等待上限与按工作空间阻塞（ARCH-108、REL-102），见文末 |
| 日期 | 2026-10-17 |
| 关联需求 | FR-ADM-009, NFR-OPS-004, INV-WS-001, INV-STO-006/007, SM-Workspace, SM-PlatformRecovery, AC-ADM-010, FS-051 |
| 上游 | 所有者 2026-10-17 裁决 2（0.6.3）；架构评审 ARCH-105、可靠性评审 REL-099（2026-10-23） |

## 背景

0.6.1 的所有者裁决（"Shard 对账也不要 503"）删除了对账前的启动守卫。复审给出两条由此产生的失效路径：

- **同一卷被两个实例挂载**（ARCH-105）：丢失窗口内启动过的工作空间在 DB 回退后显示为 `STOPPED`，而它的实例 Pod 仍在运行（无记录实例，未对账范围内暂停删除）；用户再次启动会为同一个卷创建第二个实例。RWO 卷在同一节点上可被两个 Pod 同时挂载，两个实例并发写同一个 home，破坏持久数据（违反 INV-WS-001）。
- **数据在用户不知情时分叉**（REL-099）：回退把已解档的工作空间恢复为 `ARCHIVED`，丢失窗口内的卷 V2 无记录；对账前用户启动会从旧快照解档到新卷 V3，之后对账才发现 V2。

所有者此前不清楚对账与数据卷的关系；在得知"对账前允许启动会导致同一卷被两个实例挂载"后，裁决恢复拒绝。

## 决策驱动因素

1. 不让同一个卷被两个实例同时挂载（INV-WS-001）。
2. 不在用户不知情时分叉数据。
3. 影响面最小：只拒绝会创建实例或卷的操作，其余操作、已建立的连接与登录不受影响；不强制重新登录，不让租约过期（ADR-0033 不变）。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A 对账前拒绝新建/启动/恢复（**选定**） | 按 Shard 的守卫，返回可重试的 `503 SHARD_RECONCILING` | 所有者裁决；同时消除 ARCH-105 与 REL-099 的主要路径；通常为分钟级 |
| B 不拒绝，只在 Provider 层按工作空间检查同标签实例（ARCH-105 的建议） | `CreateInstance` 前一致性读同一 `workspace-id` 的非终态实例 | 不覆盖 REL-099 的解档分叉；与所有者裁决相反 |
| C 全平台 503 | 0.5.0 的 `PLATFORM_RECOVERING` | 影响面过大，一个失联 Shard 会阻塞全部 Shard |

## 决策

### 1. 守卫的范围

世代变更后，在 Shard S 的 `reconciled_generation` 等于当前世代之前：

| 操作 | 行为 |
|---|---|
| 新建工作空间 | Scheduler 不把新工作空间放置到 S；没有其他满足约束的已对账 Shard 时 `503 SHARD_RECONCILING` |
| 启动（T1 的立即启动、T11、T15、T18、T25）绑定在 S 上的工作空间 | `503 SHARD_RECONCILING`（`Retry-After`），不改变状态 |
| 恢复（解档）到 S，或从 S 所用的 SnapshotStore 恢复 | 目标 Shard 与该 SnapshotStore 均须已对账，否则 `503 SHARD_RECONCILING` |
| 停止、删除、归档、设置修改、查询、登录、已建立的连接 | 不受影响（删除与归档引起的 Provider 删除调用仍受 ADR-0030 决策 5 的删除暂停约束） |

- 已在运行的工作空间不受影响。
- 未对账期间收到的自动启动类请求（如设置了"随创建立即启动"）同样返回该错误，控制台显示"该集群正在完成数据库恢复后的核对，通常需要几分钟"。
- `SHARD_RECONCILING` 沿用 0.6.0 的错误原因名称（`503`，可重试）。

### 2. 对账包含无记录实例的处置（ARCH-105）

Shard 的对账 = 完整 Resync **加上**处置其中发现的无记录实例：

1. Agent 在当前世代下完成完整 Resync（`ListInstances`/`ListVolumes` 的完整列表）。
2. 带平台标签、但 DB 中没有对应实例记录（或记录为终态）的实例对象，按"无记录实例"执行优雅停止并删除实例对象（不删除卷；这类实例不承载持久数据，数据在卷上）；被停止的实例列入 `admin recovery report` 与控制台恢复页（"恢复点之后启动、已在对账时停止的实例"，数据保留在卷上），审计 `runtime.shard.stray_instance_stopped`。
3. 全部无记录实例确认消失后，才写入 `reconciled_generation`；启动守卫随之解除。

因此，对账完成时同一工作空间不再有其他活动实例，此后的启动只会创建唯一的实例。

### 3. 对账后发现无记录卷的工作空间（REL-099 的残余）

- 对账发现指向仍存在的工作空间的无记录卷或快照对象时，按 ADR-0030 决策 8 加 `RecoveryReviewRequired`（阻止启动），由管理员处置。
- 守卫只检查目标 Shard 与所用 SnapshotStore：一个 `ARCHIVED` 工作空间在恢复点之后被解档到另一个 Shard 上的卷，若该 Shard 仍未对账（例如长时间失联），在本 Shard 解档仍会被允许。为此，工作空间在运行中被加上 `RecoveryReviewRequired` 时，立即通知 owner 与平台管理员（邮件，FR-OBS-010），控制台说明"发现该工作空间在数据库恢复点之后的另一份数据"。这一残余作为已知限制记录，不另设跨 Shard 的检查。

## 后果

- 正面：消除"同一卷两个实例"与对账前解档分叉的主要路径；规则简单，与 ADR-0030 决策 5 的"未对账范围"一致。
- 负面：世代变更后，用户在每个 Shard 对账完成前（通常为分钟级）无法启动该 Shard 上的工作空间；失联的 Shard 在恢复连接并完成对账前一直拒绝启动（与它此时本来就无法启动实例一致）；对账会停止恢复点之后启动、仍在运行的实例（数据保留在卷上）。
- 需同步的工件：OQ-067、FR-ADM-009、NFR-OPS-004、SM-Workspace 启动通用守卫与 SM-PlatformRecovery、workspace spec/interfaces（`SHARD_RECONCILING`）、runtime spec（对账步骤）、data-flow §13、UC-032、AC-ADM-010、AC-NFR-OPS-004、FS-051、milestones MS-01 依赖表。

## 补充 0.6.5：无记录实例处置的适用规则与等待上限（ARCH-108、REL-102）

本补充不改变决策 1~3 的方向，只补全决策 2 与 ADR-0030 决策 5 之间的适用规则，并给对账完成条件加上限。

1. **对账步骤不受删除暂停约束**（ARCH-108 (1)(2)）：决策 2 第 2 步"停止并删除无记录**实例对象**"是对账步骤本身，不受 ADR-0030 决策 5 的未对账范围删除暂停、`hold_deletions`、`orphanGracePeriod` 与 `orphanInstanceBatchThreshold` 约束，也不经 db spec §4.7 的删除检查。理由：实例对象（Pod 及其附属 Secret、NetworkPolicy）不承载持久数据；卷、快照对象、保存对象、未完成上传的中止仍受删除暂停与 hold 约束，不变。删除仍是先读后删、带 `Preconditions{UID, ResourceVersion}` 的优雅删除，禁止 `gracePeriodSeconds=0`（runtime spec §5.6 不变）。Shard 已对账之后（稳态）发现的孤儿实例仍按 `orphanGracePeriod`、批量阈值与 hold 处理。记录为终态而 Pod 仍在运行的实例沿用"终态残留立即删除"（INV-RT-002），等同于本步骤。
2. **判定规则**（ARCH-108 (3)）：只有同时带 `idekube.io/managed-by=idekube-agent` 与 `idekube.io/instance-id` 标签、且按 `instance-id` 全局查找没有非终态实例记录的对象才是无记录实例；属于其他 Shard 的仍归 `CONFLICT`（永不自动删除）。Gateway、Agent（含 `issuer` 容器）等由 Helm 部署的平台组件不带 `idekube.io/managed-by=idekube-agent` 与 `instance-id`，因此永远不进入判定；Helm chart 与安装自检校验这一点（带 `idekube.io/managed-by=idekube-agent` 而无 `instance-id`/`volume-id`/`snapshot-id` 之一的对象只告警，不处置）。
3. **等待上限**（REL-102）：无记录实例发起优雅停止后，至多等待 `runtime.reconcile.strayStopTimeout`（默认 10 min [Assumption，A-012：覆盖默认优雅期与 kubelet 正常回收；验证方式为 AC-ADM-010 (4) 演练记录]）。超时仍未消失（典型为节点失联，Pod 停在 Terminating）时，不再阻塞整个 Shard：
   - 经该实例 Pod 挂载的 PVC 的 `volume-id` 找到卷记录，对应工作空间加 `RecoveryReviewRequired`（原因"恢复点之后启动的实例未能确认停止"，启动通用守卫 (1) 因此以 `409 RECOVERY_REVIEW_REQUIRED` 拒绝该工作空间的启动），卷没有对应工作空间时按无记录卷登记保留；
   - 然后写入 `reconciled_generation`，其他工作空间的启动守卫解除；
   - 该实例继续按普通优雅删除重试；条件由管理员在恢复报告显示该实例已消失后按 ADR-0030 决策 8 解除，不自动解除（实例可能在节点恢复后短暂复活并写卷）。
   - 告警 `IdekubeShardStrayInstanceStopUnconfirmed`，指标 `idekube_runtime_shard_reconcile_pending_stray_instances{shard_id}`（等待停止确认的无记录实例数）与对账时长 `idekube_runtime_shard_reconcile_duration_seconds{shard_id}`，审计 `runtime.shard.stray_instance_stop_unconfirmed`；`admin recovery report` 列出实例、所在节点、卷与工作空间。
   - runbook（FS-051）：确认节点已关机后为节点打 out-of-service 污点（与 runtime spec §5.6 的 `VolumeStillAttached` 处置相同 [Assumption，A-014]），由 Kubernetes 回收 Pod；平台不做静默强删。
4. **通知使用者**（REL-102 (3)）：对账停止的无记录实例若能经卷记录确定工作空间 owner，停止发起时向 owner 发送内置邮件通知（FR-OBS-010 内置事件 (5)：事件 `runtime.shard.stray_instance_stopped`，`details` 带经卷记录解析出的 `workspace_id`，优先级 `NORMAL`；best-effort：投递失败只记录，不影响对账；内容为"数据库恢复后，恢复点之后启动的实例已被停止，数据保留在卷上"）。
5. 同步：ADR-0030 状态行；runtime spec §5.6 与 §6 配置；db spec §4.7；data-flow §13；SM-PlatformRecovery；FS-051；AC-ADM-010 (4)；observability spec 告警表；traceability §6 常设检查。
