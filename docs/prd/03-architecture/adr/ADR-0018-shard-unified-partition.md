# ADR-0018：Shard 作为 Cluster 的统一分区单元（每个 Shard 一个 namespace、一组主备 Agent、一个 Gateway）

| 项目 | 值 |
|---|---|
| 状态 | proposed |
| 日期 | 2026-10-10 |
| 关联需求 | FR-RT-001/003/004/005/008/011/012/013/014/015, FR-NET-008/011, FR-WS-021/023, FR-STO-008, NFR-SCA-006, NFR-AVL-003/008, NFR-SEC-011, NFR-ISO-003, INV-RT-002~005/009~011, INV-IAM-006, INV-WS-014, C-004, C-010, C-015, G-004, G-007 |
| 取代 | [ADR-0001](ADR-0001-runtime-provider-abstraction-and-agent-model.md) 决策 4（每 Cluster 1 活跃 + 可选备用 Agent）与决策 5 中“`per-team` namespace 默认”；[ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) 决策 3 中“`shared` = R2 per-team namespace”与 `namespaceStrategy`；[ADR-0006](ADR-0006-workspace-reconciliation-model.md) 决策 2 中以 Cluster 为单元的 `cluster_leases`；[ADR-0011](ADR-0011-gateway-shards.md) 决策 1 的 Shard 定义（扩展）、决策 2 的多 Shard 里程碑、决策 7 的 tunnel 扇出 |
| 补充 | [ADR-0016](ADR-0016-instance-identity-bootstrap.md)：ServiceAccount 与 username 中的 namespace 改为 Shard namespace；身份证明通过后追加 Shard 归属校验 |
| 上游 | 用户 2026-10-10 裁决：OQ-041（统一分区；“可关掉”指备用）、OQ-042（驱动为 API Server 负载与事件处理）、OQ-043（弱隔离，一个 Shard 一个 namespace）；OQ-044 deferred（权限下限随 Supervisor 身份设计复核） |
| 评审 | Round 1 计划草稿评审：`reviews/2026-10-10-{product,reliability,architecture}-adr0016-draft.md`（文件名中的 "adr0016" 指草稿阶段的拟用编号，即本 ADR） |

## 背景

0.3.3 基线中，每个 Cluster 由一组 Agent（1 活跃 + 可选备用）代表，Agent 以 ClusterRole 在 `idk-team-*` namespace 中管理全部工作空间对象；controller 以 Cluster 为单元持有协调租约（ADR-0006 P3）；Shard 只是 Gateway 的网络接入分区（ADR-0011）。

用户 2026-10-10 提出：超大 Cluster 下 Agent 几乎必然需要分片，例如一个 Shard 负责一个 namespace，每个 namespace 内一主一备 Agent。随后裁决：

- **OQ-041**：把 ADR-0011 的 Shard 扩展成 Cluster 的统一分区单元：每个 Shard 有 1 个 Gateway、1 组主备 Agent，再加一个 Provider 作用域。“可关掉”指的是备用 Agent 可以关闭。
- **OQ-042**：要解决的问题是 API Server 负载——K8s 对象太多会拖慢事件处理。
- **OQ-043**：接受弱隔离，一个 Shard 对应一个 namespace。

需要决定：Shard 的边界与属性归属；Agent 如何在 Shard 内主备选主、如何防止旧主越权；controller 的协调租约单元；对账与删除如何不越过 Shard；Team 隔离在共享 namespace 下如何保持；健康与故障域如何按 Shard 表达；与 Gateway、身份引导、规模约束的关系。

## 决策驱动因素

1. **单个 Agent 的 list/watch 规模与事件处理积压**（OQ-042，Confirmed）：一个 Agent 看全集群的工作空间对象，事件处理会被对象数量拖慢；重连或切换时的全量 relist 冲击 API Server。按 namespace 切分后，每个 Agent 只 list/watch 本 namespace，积压与 relist 规模随之缩小。具体收益是 [Assumption]（A-013），在 MS-03 压测中验证。
2. **故障域**：一个 Shard 的 Agent 或 Gateway 失效只影响该 Shard 的工作空间。
3. **最小权限**：Agent 的 namespaced 权限只在本 Shard namespace 内授予，集群级权限压到最少（下限见 OQ-044）。
4. **C-004**：领域模型不出现 namespace；作用域对控制面是不透明字符串。
5. **C-015 不变**：Shard 不是突破全局规模上限的手段。
6. **不越权的删除**：多个 Agent 共存于一个 Cluster 后，任何对账或删除都不能越过 Shard（Round 1：REL-003、ARCH-012）。
7. **单执行者**：每个 Shard 任一时刻至多一个 Agent 在服务（Round 1：REL-004/005/006、ARCH-003/004）。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A1 维持每 Cluster 一组 Agent，纵向扩容 | 0.3.3 现状 | 不解决驱动 1：单 Agent 仍 list/watch 全集群对象；故障域为整个 Cluster；Agent 需 ClusterRole |
| A2 Agent 分片独立于 Gateway Shard | Cluster × 网络 Shard × Agent 分片两个维度，工作空间双绑定 | 两套绑定与一致性规则；用户裁决选择统一 |
| **A3（选定）统一 Shard** | 每 Shard = 1 namespace + 1 组 Agent + 1 个 Gateway；工作空间持有卷期间绑定一个 Shard | 满足驱动 1~7；代价：每个 Shard 都要有 Gateway、工作空间域、证书与 SSH 入口（D14、OQ-047） |
| A4 单个 Agent 组内部按哈希分片 | 对控制面透明 | 每个副本仍需全集群权限与全量对象可见性；对账、故障域、最小权限无改善 |
| A5 每个 namespace 注册为一个独立 Cluster | 复用现有多 Cluster 能力 | 受 C-015 的 20 Cluster 上限约束；SnapshotStore、标签、Provider 配置按 namespace 重复配置；Cluster 失去“一套物理集群”的语义，调度与运维视图割裂 |

驱动因素比较（定性）：

| 方案 | 单 Agent 负载（驱动 1） | 故障域 | 最小权限 | 运维成本 | 复杂度 | 迁移 |
|---|---|---|---|---|---|---|
| A1 | 差 | Cluster | 差 | 低 | 低 | — |
| A2 | 好 | 好 | 好 | 中 | 高 | 中 |
| A3 | 好 | 好 | 好 | 中（每 Shard 一套 Gateway） | 中 | MS-01 起按 Shard 建模，零迁移 |
| A4 | 中 | Cluster | 差 | 低 | 中 | 低 |
| A5 | 好 | 好 | 好 | 高 | 低 | 低，但受 C-015 约束 |

## 决策

### 1. Shard 定义与属性归属

Shard 是 Cluster 的分区，同时是**调度绑定、Agent 连接、协调租约、网络接入与故障域**的单元。每个 Shard 恰有：

- 1 个 **Provider 作用域**（`providerScope`）：Kubernetes 下为 1 个 namespace（OQ-043）；
- 1 组 **Agent**：1 个活跃，加 0..1 个备用；备用可关闭（OQ-041），Helm 默认开启 [Assumption，A-012]；
- 1 个逻辑 **Gateway**（ADR-0011 决策 3；部署形态待 Gateway 整体重审，见 §14）。

属性归属（每列恰有一个写入者，ARCH-002）：

| 属性 | 归属 | 写入者 |
|---|---|---|
| providerType、region、labels、snapshotStoreId、boundTeamIds、生命周期（`PENDING/ACTIVE/CORDONED/DRAINING/DECOMMISSIONED`） | Cluster | API（platform-admin） |
| 必须跨 Shard 一致的 Provider 配置（storageClass、Pod Security 基线、实例身份 audience、supervisor 镜像、工作空间 UID 等） | Cluster（DB，`provider_config`） | API；经 `ShardConfig` 下发。Agent 在 `Hello` 中上报本地配置摘要，与 DB 不一致 → 该 Shard 置 condition `ConfigDrift` 并拒绝服务 |
| providerScope、名称、gatewayMode、路由与域名、SSH 入口、生命周期（`ACTIVE/CORDONED/DRAINING/DECOMMISSIONED`） | Shard | API |
| agentVersion、protocolVersion、capabilities、agentLastSeenAt、容量、`standbyPresent` | Shard | 该 Shard 活跃 Agent 的流（经持流 controller 写入） |
| Cluster 健康（`READY/DEGRADED/UNREACHABLE`）、Cluster 能力 | **派生视图，不存储**：由各 Shard 计算；能力取各 Shard 交集 | — |

0.3.3 中挂在 Cluster 上的 `IncompatibleAgent`、`ProviderUnavailable` 改为 Shard 的 condition。

### 2. Provider 作用域

- `providerScope` 是不透明的非空字符串，由 Provider 解释（Kubernetes：namespace 名）；控制面只存储并做相等比较（C-004）。
- 同一 Cluster 内非 `DECOMMISSIONED` 的 Shard，作用域唯一：`UNIQUE(cluster_id, provider_scope) WHERE status <> 'DECOMMISSIONED'`。一个 Shard 恰好一个 namespace，重叠只可能是相等，因此 DB 约束即可同步拒绝（`SCOPE_TAKEN`）。
- 注册 Cluster 时，管理员为 `default` Shard 指定作用域（Helm 默认 namespace 为 `idekube-ws-default` [Assumption，A-012]）。
- Shard 有绑定工作空间时，作用域不可修改（`SHARD_IN_USE`）。
- `providerScope`（所有权与权限边界）与 `providerHints`（放置偏好，OQ-028）分离：前者绑定期间不可改，由 Agent 在启动时消费；后者可随时修改，由控制面并入 `CreateInstance`。
- 作用域由部署方预先创建（K8s：namespace 随 Agent 的 Helm release 创建，或由集群所有者预建），**Agent 不创建、不修改 namespace 对象**。Agent 启动时校验 `ShardConfig.providerScope` 与其本地配置一致，不一致则拒绝服务（`ConfigDrift`）。
- 不支持作用域的 Provider（`Capabilities.scopedManagement=false`，如 Docker 单机）只能有一个 Shard。为这类 Cluster 创建第二个 Shard 返回 `SCOPE_UNSUPPORTED`。
- 重复注册检测：Agent 在 `Hello` 中上报物理集群指纹（K8s：`kube-system` namespace 的 UID）。两个 Cluster 报告相同指纹且作用域相同 → 告警 `runtime.cluster.fingerprint_conflict` [Proposal]。

### 3. 所有权与删除安全（INV-RT-010）

1. Provider 创建的每个对象都打 `idekube.io/managed-by`、`idekube.io/cluster-id`、`idekube.io/shard-id` 标签，再加 `instance-id`/`volume-id`/`snapshot-id` 中适用的一个。覆盖范围：Pod、PVC、镜像拉取 Secret、NetworkPolicy、快照/恢复 Job 及其 Pod。`CreateVolume`、`ExecSnapshot`、`RestoreVolume` 请求都携带 `shard_id`。
2. List/Watch 只作用于本作用域内、`shard-id = 本 Shard` 的对象。
3. 判定孤儿实例时，按 `instance-id` 在全局查找；该实例属于另一个 Shard → 归入 `CONFLICT`，**永不自动删除**，告警。
4. 判 `InstanceLost` 之前，先在作用域内按确定性名称（`idk-ws-<instanceId>`）直接读取，不经 shard 过滤。对象存在但标签不符 → condition `OwnershipConflict`，不走 SM-Workspace T9。
5. 删除一律“先读后删”，带 `Preconditions{UID, ResourceVersion}`；读取时核对 cluster-id、shard-id 与实体 ID。**禁止** DeleteCollection 和按 selector 批量删除。
6. 孤儿实例按 Shard 设批量阈值：单轮待删孤儿超过阈值时，本轮不删并告警（与 FR-STO-008 一致，阈值 [Assumption，A-012]）。
7. 两类无主对象只登记、永不自动删除，计入指标并告警；由 global 任务发现：带平台标记、cluster-id 匹配但缺少 shard-id 的，记为 `UNLABELED`；shard-id 不属于任何非 `DECOMMISSIONED` Shard 的，记为 `UNOWNED`。`decommission-shard` 的守卫增加一条：作用域内本 Shard 的孤儿均已登记或清理完毕。
8. 终态实例（控制面已认为 `STOPPED/FAILED`）对应的 Pod 一经发现**立即删除**，不走孤儿宽限期。InstanceSpec 只下发给 `currentInstanceId`、处于非终态且 incarnation 已固定的实例（§7）。
9. 卷在 CSI 驱动支持时默认使用 `ReadWriteOncePod`，作为同节点双挂载的 K8s 侧兜底；不支持时退回 `ReadWriteOnce` 加控制面守卫，并记入残余风险 [Assumption：K8s ≥ 1.29 且为 CSI 卷；按 C-003 目标矩阵核实]。

### 4. 活跃 Agent 的权威：Shard 内本地选主（INV-RT-009）

- 开启备用时，活跃 Agent 由 Provider 能力 `localLeaderElection` 在作用域内选出。Kubernetes 实现为 Shard namespace 内的 `coordination.k8s.io/Lease`，可用 Role 授权。
- **只有本地 leader** 可以：兑换注册令牌并以 create-only 方式把凭据写入 Secret（备用只读），从而消除冷启动并发兑换；持有控制面流（`Hello` 携带本地任期 `local_term`）；受理 Supervisor `Register`；建立 tunnel；保持 readiness=true。
- 备用不连控制面、不 ready，只等待本地 Lease。
- 失去本地 leadership 时立即依次执行：停止发起任何变更调用 → 以 `NOT_PRIMARY` 关闭全部 Supervisor 流与 tunnel → readiness 置 false → 进程退出。单次 K8s 调用的超时必须小于 Lease 的 renewDeadline 余量。
- **控制面整体不可达时**：本地 leader 不变，继续中继 Supervisor（NFR-AVL-003）；它收不到命令，也就不发起变更。
- **旧主只与控制面分区时**：旧主仍是唯一的本地 leader，备用无法上位，该 Shard 被判 `UNREACHABLE`、计时器暂停（§8）。不会出现双 ready，也不会因为心跳困在旧主上而批量强停（Round 1：REL-006）。
- **备用关闭时**：不选主，由单个 Agent 加 Deployment 重启恢复。Provider 不支持 `localLeaderElection` 时，配置层禁止开启备用。
- `agent_instance_id` = Pod UID + 进程启动随机数，同一 Pod 内重启视为新化身。
- SIGTERM 处理顺序：停止接收命令 → 完成或放弃进行中的命令（≤ 30 s）→ 关闭 Supervisor 流 → 显式释放本地 Lease 与 Shard 租约（不等 TTL 过期）。

### 5. 单一 Shard 流租约与协调所有权

- `shard_leases(shard_id PK, agent_instance_id, local_term, holder_id, epoch, expires_at)` 取代 `cluster_leases` 与 `agent_leases`。持有该 Shard 本地 leader 流的 controller 副本，用一条条件 UPDATE 同时声明协调者与 Agent 主：

  ```sql
  UPDATE shard_leases
     SET ..., epoch = epoch + 1
   WHERE shard_id = ?
     AND (expires_at < now()
          OR (agent_instance_id = ? AND holder_id = ?)
          OR local_term < ?)
  ```

  agent 或 holder 任一侧发生变化，`epoch` 都加 1。
- **epoch 是 fencing 令牌**：它写入 `Hello`、每条 `Command` 与 `AgentMessage`；Agent 拒收低于已知值的命令（`STALE_EPOCH`），控制面丢弃低 epoch 的事件。controller 写 `workspaces.phase` 时附加 epoch 条件 [Proposal]。
- 续约失败的 controller，必须在 `leaseTTL − margin` 内关闭该 Shard 的流。同一个 `agent_instance_id` 改连其他 controller 时可以快速重新获取：只换 holder，epoch 加 1，本地 leader 不变，Supervisor 不迁移。
- 时序预算（归入 A-012 可校准项，测试不钉默认值），须同时满足：
  - `heartbeatInterval < leaseTTL / 2`
  - `controllerRenewInterval < leaseTTL / 3`
  - Agent 重连退避上限 + 一次续约 < `leaseTTL`
  - `leaseTTL + margin ≤ heartbeatTimeout`（60 s）
  - 单次 K8s 调用超时 < Lease 的 renewDeadline 余量

  默认 `leaseTTL = 30 s`、`margin = 5 s` [Assumption]。
- 协调所有权用单一谓词判定：`workspace.shardId 非空 → 该 Shard 租约的持有者；否则 → global_lease 持有者`（ARCH-010）。
- drain/decommission 的分工：global 持有者只写 `desiredState` 与标记；Notify 与 Provider 调用由各 Shard 的持有者执行。
- 换主后不盲目重放 `runtime_commands`：先 Resync，再由 reconcile 重新推导。`runtime_commands` 以 `shard_id` 为键。

### 6. 规模与驱动

- 驱动 1 的机制：每个 Agent 只 list/watch 本 Shard namespace 内的对象；切换或重连时的 relist 只涉及一个 Shard；事件处理积压按 Shard 隔离。namespace 切分**不减少** etcd 中的对象总量，只降低单 Agent 的处理规模与 relist 冲击（A-013）。
- C-015 不变。Shard 数上限仍为 `runtime.maxShardsPerCluster`（默认 4 [Assumption]）；ADR-0011 决策 8 的推导扩展到 Agent：活跃 Agent 流 ≤ Shard 总数（≤ 80），备用不连控制面。
- 切换突发：一个 Shard 切换时，其全部 Supervisor 重新 `Register`，带来同等数量的实例身份校验。缓解手段：
  - Supervisor 全抖动退避；
  - Agent 侧设 Register 并发上限，首次注册优先于恢复；
  - incarnation 未变时，恢复路径不重发机密，只重建流；
  - 身份校验结果按证明哈希短期缓存（≤ min(证明过期时间, 60 s)）[Proposal]。
- 每 Shard 规模口径见 NFR-SCA-006。
- Revisit Trigger：单个 Shard 的事件处理延迟在 NFR-SCA-006 口径内仍不达标；Shard 或 Gateway 总数接近 ADR-0011 决策 8 的上界。

### 7. 凭据、实例身份与机密下行

- 注册令牌与 Agent 凭据按 Shard 签发：`ServiceIdentity{kind=AGENT, subjectRef=shardId}`。主备共享同一凭据，由本地 leader 兑换后写入 Secret。新增 `RegenerateShardRegistrationToken` 与 `RotateShardAgentCredential`。
- INV-IAM-006 改写：Agent 凭据**只能上报、也只能接收** `workspace.shardId = subjectRef` 的实例、卷与快照数据。下行内容包括 InstanceSpec、RefreshCredential、预签名 URL。
- 实例身份证明（ADR-0016）校验通过后，Agent 还须确认该实例属于本 Shard：K8s 下 ServiceAccount 所在 namespace = 本 Shard 作用域，且 Pod 的 cluster-id/shard-id/instance-id 标签与请求一致。这项校验与具体的身份证明机制无关；该机制本身随 OQ-044 复核。
- 控制面在首次校验通过时固定 `instance_incarnation`，此后不一致即拒绝下发，并审计 `runtime.supervisor.register_denied{reason=shard_mismatch|incarnation_mismatch}`。

### 8. 健康模型、守卫与计时器

- Cluster 只存储管理生命周期。`READY/DEGRADED/UNREACHABLE` 是派生视图：全部非 `DECOMMISSIONED` Shard 均为 CONNECTED → `READY`；部分为 `PENDING/UNREACHABLE` 或带 condition → `DEGRADED`，conditions 列明 Shard 与原因；全部 UNREACHABLE → `UNREACHABLE`。派生视图只用于展示、告警与调度过滤，**不作为任何工作空间守卫的输入**。
- Shard 的 `agentConnectivity ∈ {PENDING, CONNECTED, UNREACHABLE}` 由 `shard_leases` 与 `agentLastSeenAt` 派生，不存储。
- 工作空间守卫一律读取**所绑定 Shard** 的连通性（SM-Workspace T8/T11/T12/T15、FR-WS-021、workspace spec §5）。
- 新术语（OQ-048 确认）：condition `AgentUnreachable` 与错误原因 `AGENT_UNAVAILABLE`，分别取代 `ClusterUnreachable` 与 `CLUSTER_UNAVAILABLE`。v1 开发期允许破坏性变更，一次改全。Gateway 失联仍按 SMR-06 处理，不加 condition。
- 计时器：`phase_deadline` 按该 Shard 的**累计**失联时长顺延，并设绝对上限 `runtime.maxDeadlineExtension`（默认 2 h [Assumption，A-012]），超限 → `FAILED`（`ShardUnreachableTimeout`）。不活动计时在 Shard 失联期间暂停，恢复后以恢复时刻为基准（FS-001 语义不变）。
- 已绑定 Shard 但尚未建卷（`volumeId` 为空）的 `PENDING`，在 Shard 失联时解绑并重新调度。
- 孤儿卷 GC（FR-STO-008）改为按 Shard 执行、按 Shard 暂停、按 Shard 计阈值；“卷消失 → `RESOLVED`”只采信所属 Shard 的完整列表。
- SM-Shard 新增两项：
  - `DRAINING`：通知 → 停止 → `pinned` 工作空间由用户处理或由管理员归档（FR-WS-023）。
  - 强制退役（需确认，用于 Shard 永久丢失，例如 namespace 被回收）：该 Shard 的工作空间转为 `FAILED(ShardLost)`，有归档快照的转为 `ARCHIVED`；只影响本 Shard（SMR-09）。

### 9. 容量

- Scheduler 对 (Cluster, Shard) 对整体过滤和打分。
- `Capacity` 增加 Provider 中立的来源字段：`NODE_ALLOCATABLE | SCOPE_QUOTA | INSTANCE_COUNT_ONLY | UNKNOWN`。Cluster 容量不对各 Shard 求和，控制台标明“容量未知/数据来源”。
- K8s 下，Agent 只有在获得只读 nodes 权限时（Helm `agent.rbac.readNodes`，默认开启 [Assumption]）才报 `NODE_ALLOCATABLE`；否则若 namespace 配有 ResourceQuota，报 `SCOPE_QUOTA`，再否则报 `INSTANCE_COUNT_ONLY`。
- 共享节点池的多个 Shard，容量会重叠：允许超订，由 `ProvisioningTimeout`（FS-004）兜底；`Unschedulable` 事件作为该 Shard 的短期压力信号用于降权 [Assumption，MS-03 压测校准]。
- Shard namespace 是否必须配置 ResourceQuota：OQ-049（默认不强制）。

### 10. Team 隔离（OQ-043：弱隔离）

- 同一 Shard 的所有 Team 的工作空间共用该 Shard 的 namespace。Team 隔离由 API server 的 namespace 边界，降为 **Provider 正确性 + 按 Team 标签的 NetworkPolicy**。用户接受这一降级。
- 由此失去：per-team `ResourceQuota` 这道第二防线（平台配额 INV 仍是主防线）；以及 K8s 强制的“只能引用本 namespace 的 PVC/Secret”跨租户边界。
- 必备前提（写入 NFR-ISO-003、INV-RT-011 与 system-context §3）：
  1. Shard namespace 由平台独占：除 Agent 外，无人可以 create pods、get/list secrets、exec；安装时自检（`kubectl auth can-i` 清单）并写入运维手册。
  2. Provider 层不变量 **INV-RT-011**：实例只能引用 team-id 与其相同的 PVC 和拉取 Secret；创建 Pod 前校验卷标签（`team-id`/`workspace-id`）与请求一致；拉取 Secret 的名称由 instanceId 推导，并校验 `ownerReferences`。
  3. 透传标签剥离 `idekube.io/` 保留前缀。
  4. NetworkPolicy：namespace 级默认拒绝；只允许来自本 Shard Gateway/Agent 的入站，放行来源同时使用 namespaceSelector 与 podSelector；工作空间之间（含同 Team）互访默认拒绝（C-010）；出站策略按 Team 用 `team-id` 选择器生成。
  5. INV-RT-005 的一致性测试增加“同 namespace 不同 Team”变体。
  6. 可选：ValidatingAdmissionPolicy 作为纵深防御 [Assumption：K8s ≥ 1.30]。
- Agent 默认与工作空间同处 Shard namespace（用户原述“一个 namespace 里有一主一备 Agent”；是否拆分见 OQ-046）。同处时，该 namespace 中平台创建的 Secret 是镜像拉取 Secret `idk-pull-*` 与 Agent 自身凭据 Secret `idk-agent-credential`（NFR-SEC-010 第 (3) 类平台组件凭据）；INV-RT-007 相应改写。
- `isolationLevel` 仍分级：`shared`（Shard namespace + 标签隔离，默认）、`dedicated-nodes`（再加 class 的 nodeSelector/taints）、`dedicated-cluster`（`boundTeamIds`）。`per-workspace namespace` 选项取消。

### 11. 最小权限（OQ-044 deferred）

- Agent 在 Shard namespace 内通过 Role 获得：pods、persistentvolumeclaims、secrets（仅 `idk-pull-*` 的创建/删除与自身凭据）、serviceaccounts（仅 `idk-workspace`）、networkpolicies、jobs、events（读）、`coordination.k8s.io/leases`（本地选主）。
- 集群级权限的当前基线：实例身份校验所需的 `tokenreviews: create`（ADR-0016；TokenReview 是集群级资源，只能经 ClusterRoleBinding 授予）；可选的只读 `nodes`（容量，§9）。
- **用户认为 Supervisor 身份引导设计存疑，权限下限暂缓裁决（OQ-044，deferred）**；复核 ADR-0016 时一并决定是否能做到零集群级权限。
- Agent 不创建、不修改 Namespace 对象，也不给它打标签。

### 12. Provider 契约与接口（增量，ADR-0008）

- **RuntimeProvider**：
  - 新增 `Configure{shard_id, provider_scope, epoch, provider_config}`；
  - `Capabilities` 增加 `scoped_management`、`local_leader_election`、`capacity_source`；
  - 一致性测试新增：其他 Shard 的对象不可见、不可删；作用域外的对象不可见。
- **List/Watch 契约**改为“本作用域内且 `shard-id` = 本 Shard”；另外通过 `ListUnownedObjects` 上报 `UNLABELED`/`UNOWNED` 对象。
- **请求字段**：`CreateVolumeRequest`、`ExecSnapshotRequest`、`RestoreVolumeRequest` 增加 `shard_id`。
- **Agent 协议**：
  - `RegisterResponse` 增加 `shard_id`；
  - `ClusterConfig` 改为 `ShardConfig`，携带本 Shard 的作用域、隧道端点、epoch 与 Cluster 级 Provider 配置；
  - `Hello` 增加 `local_term`、`epoch`、`config_digest`、`cluster_fingerprint`；
  - `Command`/`AgentMessage` 增加 `epoch`；
  - 新错误 `NOT_PRIMARY`、`STALE_EPOCH`、`SCOPE_TAKEN`、`SCOPE_UNSUPPORTED`。
- **ClusterService**：
  - `CreateClusterRequest` 携带 `default` Shard 的作用域；
  - `CreateShardRequest.provider_scope`；
  - `CreateShardResponse` 增加 Agent 注册令牌与 Helm 命令；
  - 新增 `DrainShard`、`ForceDecommissionShard`、`RegenerateShardRegistrationToken`、`RotateShardAgentCredential`；
  - `Shard` 消息增加 §1 中归 Shard 的字段。
- **路由键**：`ProviderClient`、`ClusterRegistry` 与领域事件改以 `shardId` 为路由键，事件同时携带 `clusterId`。
- **Gateway**：`TunnelService.Hello` 校验 `shard_id = 本 Shard`、凭据 `subjectRef = shardId`，并携带 epoch；Gateway 只保留 epoch 最高的隧道，拒绝其他 Shard 的凭据。
- **identity**：`SubjectRef` 的 AGENT 取值改为 shardId。

### 13. 演进与里程碑

- **MS-01**：协议 1.0 起即以 Shard 为键：`shard_leases`、epoch fencing、所有权标签与过滤、删除前置条件、按 Shard 签发凭据。只有一个 `default` Shard，用户可见行为与 0.3.3 相同。能力位 `shardScopedOwnership`、`epochFencing` 进入版本协商；Cluster 有多于一个非 `DECOMMISSIONED` Shard 时，拒绝缺少这些能力的 Agent。
- **多 Shard**（多个 Gateway + 多组 Agent）：因驱动为规模（OQ-042），默认放到 **MS-03**（P2），与规模验证（AC-NFR-SCA-002、NFR-SCA-006）同批（OQ-045）。原 ADR-0011 决策 2“多 Shard 为 P1（MS-02）”相应调整。开启多 Shard 的退出条件：FS-034~045 对应的故障注入通过。

### 14. 与 Gateway 的耦合（OQ-047）

用户在 0.3.2 表示“Gateway 后续再说，可能有大改动”。因此：

- 本 ADR 中“每个 Shard 1 个 Gateway”的部署形态（ADR-0011 决策 3）以及 tunnel 扇出的调整，标注为**待 Gateway 整体重审确认**，并列入重审输入。“一个 Gateway 部署能否服务多个 Shard”同样列入。
- “隧道只接受本 Shard、当前 epoch 的 Agent”（§12）是安全不变量，不随重审推迟。
- 每增加一个 Shard，就要多一套 Gateway、通配 DNS、证书与 SSH 入口，这是 A3 的主要运维代价；它记为残余风险（OQ-047），CreateShard 的输出与安装文档提供逐 Shard 的前置清单。

## 后果

- **正面**：
  - 单个 Agent 的 list/watch 与事件处理规模按 Shard 收敛；
  - 故障域、凭据、租约、对账、Gateway 都按 Shard 隔离；
  - Agent 的 namespaced 权限限定在一个 namespace 内；
  - controller 的协调负载随 Shard 分散到多个副本，消除 ADR-0006 §后果中的单 Cluster 热点；
  - 只有一个 Shard 时退化为 0.3.3 的行为。
- **负面**：
  - Team 隔离降为标签级（OQ-043），失去 namespace 级 ResourceQuota 与引用边界，租户边界依赖平台代码正确性；
  - 每个 Shard 一套 Gateway 与 DNS/证书（OQ-047）；
  - Provider 契约新增作用域与本地选主两项能力；
  - Supervisor 切换时出现重新注册突发（§6）；
  - 共享节点池时容量失真（§9）。
- **残余风险**（负责人显式接受）：
  - R1：Agent 失去 leadership 之前已发出的 K8s 调用无法撤回，这一窗口受单次调用超时约束；
  - R2：不支持 RWOP 的存储上，同节点 RWO 双挂载只能靠控制面守卫防止；
  - R3：实例身份校验依赖 kube-apiserver（ADR-0016），Shard 化不缩小 apiserver 故障的影响面；
  - R4：不支持跨 Shard 在线迁移，热点 Shard 只能把新工作空间分流到其他 Shard；
  - R5：共享 namespace 下的租户边界依赖平台代码正确性，ValidatingAdmissionPolicy 只是纵深防御；
  - R6：工作空间内的用户代码可读取投射 token（ADR-0016 已接受）。
- **需同步的工件**：
  - 00：C-015、G-004、G-007、goals §3、A-013；
  - 01：FR-RT-001/003/004/005/008/011/012/013/014/015、FR-NET-008/011、FR-WS-021/023、FR-STO-008、NFR-SCA-006、NFR-AVL-003/008、NFR-SEC-011、NFR-ISO-003、UC-003/014/017/018/026；
  - 02：domain-model（Cluster、Shard、ShardCapacity（原 ClusterCapacity）、ServiceIdentity、OrphanVolume、OWN-13、condition 表）、SM-Cluster、SM-Shard、SM-Workspace、SMR-02/08/09、INV-RT-002~005/007/009~011、INV-IAM-006、INV-WS-014；
  - 03：ADR-0001/0003/0006/0011/0016；architecture、data-flow §2/§5/§10、system-context；
  - 04：runtime、workspace、storage、identity、gateway、observability 的 spec 与 interfaces；
  - 05：AC-RT-014~019、FS-034~045、traceability；
  - 06：milestones、implementation-plan（T-RT-14 等）。
