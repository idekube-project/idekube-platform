# ADR-0006：工作空间协调模型

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**决策第 2 条中以 Cluster 为单元的 `cluster_leases` superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（租约单元改为 Shard，`shard_leases` 合并 Agent 主与协调者并带 epoch）。连接亲和分片（P3）的思路与其余决策仍有效；0.3.6 补充：超时扫描执行者按协调谓词划分、期望状态单一入口、写回 fencing、计时会计持久化；0.3.7 补充：管理操作只写期望状态、`desiredState = ARCHIVED`、决策 2 的勘误；0.3.8 补充：失败回退后的重入条件、决策 5 的勘误；0.3.9 补充：归档意图的来源、取消与重新归档为独立命令、工作空间设置只在停止时写入；0.4.0 补充：系统路径改经 `CancelArchive`、管理员的不可取消归档与停止后归档、T27、提前清除、内容初始化标记、写回先锁工作空间行 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-WS-012, FR-WS-017, FR-WS-018, FR-RT-008, FR-RT-012, NFR-AVL-005, NFR-AVL-007, NFR-OPS-006, INV-WS-*, INV-RT-001 |
| 依赖 | ADR-0001, ADR-0004 |

## 背景

工作空间生命周期涉及多步异步操作（选集群、建卷、建实例、等 Supervisor、等 IDE），跨越控制面与 Agent，并要在控制面崩溃、Agent 断连、Provider 失败时保持正确。需决定：命令式工作流（saga/状态机引擎）还是声明式协调；多个 controller 副本如何分工。

## 决策驱动因素

1. 崩溃后无需人工即可继续（NFR-OPS-006）。
2. 幂等与串行化（FR-WS-012）。
3. 对账纠偏（FR-RT-008、INV-RT-001）。
4. 水平扩展：多 Cluster × 多工作空间（NFR-SCA-001）。
5. Agent 长连接落在某个副本上（ADR-0001）。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| W1 命令式工作流引擎（Temporal / 自研 saga） | 每个操作是一条工作流，步骤与补偿显式 | 可读性好；但引入 Temporal 是重依赖；自研 saga 在"外部状态漂移"（Pod 被人删了）时需额外对账逻辑 |
| W2（选定）声明式协调（K8s controller 模式）：`desiredState` + 观察 + 周期/事件触发的 reconcile | 单一函数 `reconcile(ws)` 计算下一步；天然幂等；对账与正常推进是同一代码路径 | 需要仔细设计超时与 condition；"进行中"的操作需要在 Provider 侧幂等（以 instanceId 为键） |
| W3 混合：声明式外壳 + 每步命令式子流程 | — | 复杂度叠加，无明显收益 |

### 副本分工

| 方案 | 评估 |
|---|---|
| P1 单 leader 协调全部 | 简单；单副本处理 5k 工作空间的事件与心跳可能成为瓶颈；Agent 连接必须被转发到 leader |
| P2 按 workspaceId 哈希分片 | 均衡；但 Agent 连接落在某副本，命令需跨副本转发 → 需副本间 RPC |
| P3（选定）**连接亲和分片**：持有某 Cluster Agent 连接的副本获得该 Cluster 租约，协调其上全部工作空间；无集群归属的工作（PENDING 调度、GC、归档扫描、审计投递）由全局 leader 执行 | 无副本间 RPC；命令直接写入本地持有的流；崩溃时 Agent 重连自动迁移租约 |

## 决策

1. **W2 声明式协调**。Workspace 聚合有 `desiredState`（API 写）与 `phase/conditions/observedGeneration`（controller 写）。`reconcile(workspaceId)` 读取 Workspace、当前 Instance、Volume、Cluster 状态，依据 state-machines.md 转换表决定动作，调用 Provider（幂等键 = instanceId/volumeId），写回状态。触发源：outbox 事件（NOTIFY）、Agent 事件、超时定时器、周期全量（每 60 s 对该 Cluster 全部非终态工作空间）。
2. **P3 连接亲和分片**：
   - `cluster_leases(cluster_id, holder_id, expires_at)`；持有 Agent 流的副本每 10 s 续约（TTL 30 s）。
   - 只有租约持有者可对该 Cluster 的工作空间执行 Provider 调用；其他副本对该 Cluster 的事件只做"忽略并记录"。
   - `global_lease` 的持有者运行：Scheduler（`PENDING` → 选 Cluster → 将工作空间"交给"该 Cluster 的持有者，通过写 `lastClusterId` 并 NOTIFY）、Archiver 扫描、GC、Audit Dispatcher、Invariant Checker、Usage Meter 聚合。
3. **超时**：每个过渡态在进入时写 `phase_deadline`；全局 leader 扫描超期 → 置 `FAILED`/回退并清理（NFR-AVL-007）。
4. **对账**：Agent 连接建立/重连后先全量 `ListInstances/ListVolumes`；周期 60 s 增量比对；差异按 FR-RT-008 处理。
5. **并发**：API 对 Workspace 的写用 `generation` 乐观锁；controller 写 `phase` 用 `observedGeneration` 与 `phase` 的 `WHERE` 条件避免覆盖。

## 后果

- 正面：崩溃恢复 = 重新 reconcile；无外部工作流引擎；控制面副本随 Cluster 数扩展；对账与推进同路径减少状态分叉。
- 负面：reconcile 函数需要穷举状态组合（通过状态机表驱动 + 覆盖测试缓解）；单 Cluster 热点在 P2 需 Agent 分片（ADR-0001 后果）；全局 leader 仍是单点（但只做低频任务）。

## 补充（0.3.4）：连接亲和分片的单元改为 Shard

[ADR-0018](ADR-0018-shard-unified-partition.md) §5：持有某 Shard 本地 leader Agent 流的 controller 副本，以 `shard_leases(shard_id, agent_instance_id, local_term, holder_id, epoch, expires_at)` 同时声明 Agent 主与协调者，协调 `shardId` 等于该 Shard 的全部工作空间；`shardId` 为空的工作空间与 Cluster 级动作由 `global_lease` 持有者执行。epoch 写入命令与事件，作为 fencing 令牌。同一 Cluster 的不同 Shard 可由不同副本协调，§后果中"单 Cluster 热点在 P2 需 Agent 分片"由此落地。决策 3 的超时扫描补充：`phase_deadline` 按所绑定 Shard 的累计失联时长顺延并设绝对上限（ADR-0018 §8）。

## 补充（0.3.6）：超时扫描的执行者、期望状态的单一入口与写回 fencing

上游：评审发现 ARCH-023、ARCH-024、REL-031；用户 2026-10-15 裁决采纳 DB 侧 epoch 条件。

- **决策 3 的执行者**：超时扫描不再由全局 leader 统一执行，而按协调所有权谓词划分——`shardId` 非空的工作空间由该 Shard 租约的持有者扫描与处置，`shardId` 为空的由 `global_lease` 持有者处置（与 INV-WS-014、ADR-0018 §5 一致）。"全局 leader 扫描超期 → 置 FAILED/回退"一句以此为准。
- **期望状态的单一入口**（ARCH-023）：`desiredState` 的全部写入者——API、不活动计时器、`maxRunningDuration`、Cluster/Shard drain、用户挂起与 Team 归档的事件处理——都只经 workspace 的领域命令入口 `WorkspaceCommands` 写入：每次写入 `generation + 1` 并以 `WHERE generation = :expected` CAS；0 行则重读后按规则重试或返回 409；系统发起的写入审计 actor 为 `SYSTEM` 并带 reason。`phase` 只由 reconcile 写入；任何流程都不在同一语句中同时写 `desiredState` 与 `phase`（data-flow §4 已改写）。
- **写回 fencing**（ARCH-024）：决策 5 的 `phase` 写回在 `observedGeneration`/`phase` 条件之外，附加"本副本仍持有该工作空间所属租约且 epoch 未变"的条件（ADR-0018 补充 0.3.6 §2）。
- **计时会计持久化**（REL-031）：`workspaces.deadline_extended_total`（该工作空间累计顺延量）与 `shards.unreachable_since`（失联起点）由协调者以条件更新写入并持久化，协调者易主后可继续执行上限；截止扫描以 `agentLastSeenAt` 判断是否顺延——只要该 Shard 的最近一次 Agent 心跳早于截止时间，就先顺延，再判断是否超限，从而覆盖"断连后 60 s 判定窗口内到期"的情形。Shard 带 condition `ProviderUnavailable` 的时长同样计入顺延会计（REL-037）。

## 补充（0.3.7）：管理操作只写期望状态与勘误

上游：用户 2026-10-16 裁决"管理操作只写期望状态"；评审发现 ARCH-045、ARCH-050 (4)。本补充只追加。

- **管理操作只写期望状态**：0.3.6 补充的"期望状态的单一入口"扩展到全部管理操作——Shard/Cluster 的强制退役、排空与自动归档都只写期望状态（及 Shard/Cluster 自身的管理生命周期），`phase` 一律由 reconcile 写（ADR-0018 补充 0.3.7 §1）。为表达归档意图，`desiredState` 增加取值 `ARCHIVED`：计时器与排空经 `WorkspaceCommands.Archive` 写入，reconcile 推进 `STOPPED → ARCHIVING → ARCHIVED`（SM-Workspace T12）。
- **协调所有权**：`shardId` 非空且该 Shard 非 `DECOMMISSIONED` → 该 Shard 租约的持有者；否则 → `global_lease` 持有者（ADR-0018 补充 0.3.7 §1）。
- **副作用之后的写回失败**：reconcile 在发出 Provider 调用之前先以 CAS 写入幂等键与目标过渡态；调用之后的写回若影响 0 行，不重试写回，重读后重新推导，副作用以同一幂等键重放或撤销（state-machines §1.4，REL-042）。
- **勘误：决策 2**：global 持有者的 Scheduler"将工作空间交给该 Cluster 的持有者，通过写 `lastClusterId` 并 NOTIFY"一句已由 ADR-0018 §5 取代：Scheduler 在同一事务中写入 `lastClusterId`、`shardId`、Volume 记录与 `volumeId`，此后该工作空间的协调者是所选 Shard 租约的持有者（ARCH-028、ARCH-050）。

## 补充（0.3.8）：失败回退后的重入条件与决策 5 的勘误

上游：评审发现 ARCH-056、ARCH-059 (2)、REL-053（`reviews/2026-10-17-*-v0.3.7.md`）。本补充只追加。

- **问题**：0.3.7 把全部转换改为由期望状态驱动后，"失败后回退到稳定态"的转换（T3/T5/T7/T9 进入 `FAILED`，T17 与 T24 的 `RESTORING` 回到 `ARCHIVED`）都保留了 `desiredState = RUNNING`，声明式协调会在下一轮立即按 `(RUNNING, FAILED)` 或 `(RUNNING, ARCHIVED)` 再次执行，形成无退避的自动重试环。
- **决策**：协调器以 `generation > observedGeneration` 判定"有尚未处理的新用户意图"。从 `FAILED` 与失败回退形成的 `ARCHIVED` 出发的转换（T15、T18、T25）只在这一条件成立时执行；进入 `FAILED` 与上述回退的写回把 `observedGeneration` 推进到当前 `generation`。用户 `start` 对这类工作空间即使期望已是 `RUNNING` 也写一次 `generation + 1`。平台不对失败的启动与恢复做自动重试；需要自动重试的场景（若将来出现）须单独写明退避与次数上限（state-machines §1.4）。
- **归档重试**是唯一保留的自动重试：T14 按退避重试，次数达到上限后把期望清回 `STOPPED` 并告警（state-machines T14）。
- **备选**：(a) 为每类失败分别写"是否自动重试"的规则——规则分散、易漏；(b) 在 `desiredState` 中增加"已失败"取值——混淆意图与观察。选择以 `generation` 判定，规则单一、与 `WorkspaceCommands` 的乐观锁一致。
- **勘误：决策 5 与 0.3.6 补充"写回 fencing"**："controller 写 `phase` 用 `observedGeneration` 与 `phase` 的 `WHERE` 条件"已由 ADR-0018 补充 0.3.6 §2 与 0.3.7 §1 取代：写回条件为读到的 `generation`、当前 `phase` 与所持租约；`observedGeneration` 是写回的输出，不是条件。租约条件的构造见 ADR-0020 补充 0.3.8 §1。

需同步的工件：state-machines §1.4、T14/T17/T18/T24、INV-WS-001、FR-WS-018、workspace spec §5.1、domain-model §4、AC-WS-024。

## 补充（0.3.9）：归档意图的来源、取消与重新归档，工作空间设置的写入

上游：用户 2026-10-18 裁决（取消待定归档为独立操作；归档与 Shard 无关并增加用户的立即归档；重试耗尽后的处理按评审建议；工作空间设置只能在停止时修改）；评审发现 PR-045、PR-046、PR-047、REL-061、REL-064 (b)（`reviews/2026-10-18-*-v0.3.8.md`）。本补充只追加；与 0.3.7、0.3.8 补充冲突之处以本补充为准。

1. **归档意图的来源**（取代 0.3.7 补充第 1 条中"计时器与排空经 `WorkspaceCommands.Archive` 写入"）：`desiredState = ARCHIVED` 只由 (a) 停止超时计时器（`StoppedTimeout`）、(b) owner 的 `ArchiveWorkspace`（`UserRequested`）、(c) 平台管理员的 `ArchiveShardWorkspaces`（`AdminRequested`，Shard 须为 `DRAINING`）与 `RetryArchive`（`AdminRetry`）经 `WorkspaceCommands.Archive` 写入，只作用于 `phase = STOPPED ∧ desiredState = STOPPED` 的工作空间。Shard/Cluster 的排空不写任何工作空间（ADR-0018 补充 0.3.9）。
2. **取消是独立命令**（取代 0.3.8 中"`stop` 取消原因为 `StoppedTimeout` 的待定归档"）：`WorkspaceCommands.CancelArchive` 由 `CancelPendingArchive`（`workspace.archive.cancel`，默认 `own`）调用，对任何原因的待定归档有效；`pinned=true` 与 T12 的 `pinned` 复核以 actor `SYSTEM`、reason `Pinned` 调用同一命令（REL-064 (b)：协调器不直接写期望状态）。`stop` 对已停止的工作空间（含待定归档）纯幂等。**理由**：`stop` 的调用者包括运维角色与系统停止路径，挂在它上面的取消会被批量停止意外触发（PR-045）。
3. **重试耗尽与重新归档**：T14 的上限后期望清回 `STOPPED` 并带 `ArchiveFailed(RetryExhausted)`，只告警、不通知用户；停止超时计时器跳过它。`archiveAttempts` 在写入新的归档意图、归档成功、`start` 与取消时清零。管理员经 `RetryArchive`（单个或按 Shard，`workspace.archive.retry`）清除该 condition 并重新写入归档意图（PR-046、REL-061 (c)）。
4. **工作空间设置的写入**（FR-WS-024）：`WorkspaceCommands.UpdateSettings` 只在 `phase ∈ {STOPPED, ARCHIVED} ∧ desiredState = phase` 时接受，以 `generation` CAS 写入并 `generation + 1`（期望状态不变），从而与 `start` 等命令串行化；有效配置在每次启动时由协调器解析（工作空间自身的设置优先于 Project、Team 与平台默认）。

**备选**：取消待定归档保留在 `stop` 上、只限 owner 调用（DQ-14 的选项 ②）——仍要求处理器按调用者区分 `stop` 的语义，与"每个 RPC 一个权限、处理器不选择权限"冲突；否决。

需同步的工件：FR-WS-006/014/024、SM-Workspace T12/T14 与 §1.4、domain-model §4、workspace spec §5.1/§5.3/§10 与 interfaces、UC-020、AC-WS-027/028。

## 补充（0.4.0）：系统路径的命令、管理员迁出与写回加锁

上游：用户 2026-10-19 裁决 1、2、4；评审发现 REL-067、REL-069、REL-070、REL-073、PR-052（`reviews/2026-10-19-*-v0.3.9.md`）。本补充只追加；与 0.3.9 补充冲突之处以本补充为准。

1. **系统路径不得依赖幂等命令改变状态**（REL-067）：0.3.9 起 `Stop` 对已停止的工作空间不改变任何状态，因此 T14 重试耗尽改经 `WorkspaceCommands.CancelArchive(SYSTEM, RetryExhausted)`（保留 `archiveAttempts` 作诊断值）；强制退役的 `ShardLossHandler` 按当前期望选择命令——期望 `RUNNING` 用 `Stop(SYSTEM, ShardLost|ClusterLost)`，期望 `ARCHIVED`（任何 phase）用 `CancelArchive(SYSTEM, ShardLost|ClusterLost)`。`CancelReason` 增加 `RetryExhausted`、`ShardLost`、`ClusterLost`；命令 × 当前状态的完整矩阵写在 workspace spec §10，常设检查"期望/观察状态写入规则"增加"系统路径不得依赖幂等命令改变状态"。
2. **管理员发起的归档**（用户裁决 2）：`archive_reason ∈ {AdminRequested, AdminRetry}` 的归档意图不可由 owner 取消，owner 的 `start` 在其完成前被拒（`ADMIN_ARCHIVE_PENDING`）；`AdminRequested` 可写入运行中的工作空间（期望 `ARCHIVED`，协调器先按 T8 停止再按 T12 归档）与保留卷的 `FAILED` 工作空间（新转换 T27 `FAILED → ARCHIVING`）。管理员对 `DELETED` 且持卷的工作空间写入 `purgeRequestedAt`，GC 随即按 T22 清除。这些都只写意图，`phase` 仍由协调器推进（0.3.7 补充不变）。
3. **固定只在 owner 本人设置时取消归档**（用户裁决 1）：`pinnedBy` 记录固定者；`UpdateWorkspace` 与 T12 的 pinned 复核只在 `pinnedBy = owner` 时取消原因为 `StoppedTimeout` 的待定归档。
4. **内容初始化以持久标记判定**（REL-073）：`contentInitializedAt` 在 Supervisor 首次报告 `contentReady` 的写回中写入；为空时每次启动按 `source` 初始化（初始化前清理上一次失败留下的平台创建目标目录），写入后不再按 `source` 拉取代码，T18 以空卷重新开始同样不拉取。
5. **写回先锁工作空间行**（REL-069 (3)）：写回事务先 `FOR UPDATE` 锁定工作空间行（`writebackLockTimeout`），带租约谓词的 `UPDATE` 是最后一条语句；租约行的共享锁只在最后一步持有（db spec §4.2）。
6. **批量命令**（用户裁决 4）：`StopAllForTeam`、`StopAllForUser`、`ApplyMemberRemoval` 与管理员的批量归档/清除每个工作空间一个短事务（ADR-0004 补充 0.4.0 第 4 条）。

需同步的工件：SM-Workspace（T8、T12、T14、T22、T27，§1.4）、workspace spec §5.1/§5.3/§5.4/§5.5/§5.6/§10 与 interfaces、domain-model、AC-WS-024/027/028/029、AC-RT-018/029、FS-054、traceability §6。
