# ADR-0006：工作空间协调模型

| 项目 | 值 |
|---|---|
| 状态 | proposed；**决策第 2 条中以 Cluster 为单元的 `cluster_leases` superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（租约单元改为 Shard，`shard_leases` 合并 Agent 主与协调者并带 epoch）。连接亲和分片（P3）的思路与其余决策仍有效 |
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
