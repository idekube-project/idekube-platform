# ADR-0018：Shard 作为 Cluster 的统一分区单元（每个 Shard 一个 namespace、一组主备 Agent、一个 Gateway）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 追加补充（续约与获取两条语句、DB 侧 epoch fencing、supervisor 镜像跟随 Agent、无主对象经各 Shard Resync 发现、Cluster 强制退役与 SMR-09 改写、凭据轮换协议、残余风险 R7）；0.3.7 追加补充（管理操作只写期望状态、`global_lease` 写回条件、Volume 目标状态、凭据代在回执后提升、`last_known_epoch` 上界、删除 `dedicated-nodes`、排空经回调接口）；0.3.8 追加补充（排空由 Shard 租约持有者的计时器推进并删除 `ShardDrainHandler`、`shard_leases` 归 `internal/core/db` 与凭据代列移到 `shards`、删除 `dedicated-cluster`、`providerHints` 键白名单、卷挂载状态的可观察性与残余 R2、复用卷启动的有界等待），见文末。0.3.9 追加补充（排空只表示不再接受新放置、删除排空通知与排空归档、计划内退役经显式归档与管理员的 `ArchiveShardWorkspaces`、恢复不选 `CORDONED`/`DRAINING`、`LockForBinding` 与统一加锁顺序）。§11 最小权限与 §14 Gateway 耦合条款待重审（OQ-044、OQ-047、OQ-054、OQ-055）；0.4.0 追加补充（计划内退役由管理员路径保证可完成、强制退役不是退役手段、`LockShardStatus`、加锁顺序加入 `workspaces`/`volumes`）；**0.5.0**：§11 中集群级 `tokenreviews: create` 与 `idk-workspace` ServiceAccount 的权限 superseded by [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md) 决策 3（Agent 无集群级权限，OQ-044 新默认）；§14 与 Gateway 的耦合由 [ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 处理（隧道 token 与 epoch 校验），§11、§14 的"待重审"标注解除。**0.6.1：本地 leader "建立 tunnel"与失去 leadership 时"关闭 tunnel"的条款、§12 中 `TunnelService.Hello` 的校验与"隧道只接受本 Shard 当前 epoch 的 Agent"不变量、§14 中 tunnel 扇出的调整 superseded by [ADR-0031](ADR-0031-remove-tunnel-mode.md)**（所有者裁决 10：删除 tunnel 模式）。**0.6.3：§9 中 K8s 的只读 nodes 权限（`agent.rbac.readNodes`）与 `NODE_ALLOCATABLE` 的 K8s 来源 superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md) 决策 6**（Agent 只有 namespace 内的权限；K8s 容量来源只剩 `SCOPE_QUOTA`/`INSTANCE_COUNT_ONLY`）；多 Shard 的交付里程碑改为 MS-02（OQ-045 decided，0.6.2），§13 中"多 Shard 默认 MS-03"随之改为 MS-02，FS-034~045 是 MS-02 开启多 Shard 的前提 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-RT-001/003/004/005/008/011/012/013/014/015, FR-NET-008/011, FR-WS-006/021（FR-WS-023 于 0.3.9 删除）, FR-STO-008, NFR-SCA-006, NFR-AVL-003/008, NFR-SEC-011, NFR-ISO-003, INV-RT-002~005/009~011, INV-IAM-006, INV-WS-014, C-004, C-010, C-015, G-004, G-007 |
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

## 补充（0.3.6）：租约语句、DB 侧 fencing、supervisor 镜像、无主对象发现与 Cluster 级生命周期

上游：用户 2026-10-15 裁决（ARCH-024 采纳 DB 侧 epoch 条件；supervisor 镜像默认跟随 Agent 发布版本；Shard/Cluster 强制退役的守卫与恢复语义；DB RPO/RTO 推迟并与 CRD 决策一同处理，见 OQ-053）；评审发现 REL-005、REL-022、REL-026、REL-027（A 部分）、REL-028、REL-029、REL-030、REL-036、ARCH-022、ARCH-024、ARCH-025、ARCH-029、PR-018、PR-024。本补充只追加；与 §2、§3.7、§4、§5、§8、§10 冲突之处以本补充为准。

### 1. 续约与获取分为两条语句（REL-005；取代 §5 中的单条 UPDATE）

`shard_leases` 增加列 `renewed_at`。

- **续约**（不改 epoch）：只在持有者最近 `agentLivenessTimeout`（默认 20 s [Assumption，A-012]）内收到该 Agent 的心跳或应用层 ping 应答时执行：

  ```sql
  UPDATE shard_leases
     SET expires_at = now() + :ttl, renewed_at = now()
   WHERE shard_id = :s AND holder_id = :me AND agent_instance_id = :a
     AND epoch = :e AND expires_at > now()
  ```

  0 行即失去租约：该副本在 `shardLeaseTTL − shardLeaseMargin` 内关闭该 Shard 的流。
- **获取 / 易主**（唯一递增 epoch 的语句）：

  ```sql
  UPDATE shard_leases
     SET agent_instance_id = :a, local_term = :t, holder_id = :me,
         epoch = GREATEST(epoch, :lastKnownEpoch) + 1,
         expires_at = now() + :ttl, renewed_at = now()
   WHERE shard_id = :s
     AND (expires_at < now()                                                    -- (a) 已过期
          OR (agent_instance_id = :a AND renewed_at < now() - :holderStaleAfter) -- (b) 同一 Agent，原持有者已停止续约
          OR local_term < :t)                                                   -- (c) 本地任期更高
  RETURNING epoch
  ```

  `:lastKnownEpoch` 取 `Hello.last_known_epoch`；`holderStaleAfter` 默认 2 × `controllerRenewInterval` [Assumption，A-012]。(b) 使 controller 崩溃后同一 Agent 改连其他副本时无需等 TTL 过期（FS-039、NFR-AVL-008）。
- **epoch 单调**（REL-027 A；INV-RT-012）：`GREATEST` 保证 DB 故障切换或从备份恢复导致 epoch 回退后，新 epoch 仍大于任何 Agent 已知值。`Hello.last_known_epoch > DB 中的 epoch` 时，控制面告警 `runtime.shard.epoch_regression`（DB 回退迹象），并照常获取。
- **local_term 的定义**：Kubernetes 实现取本地 Lease 的 `leaseTransitions`，`holderIdentity = agent_instance_id`（Pod UID + 进程启动随机数，同一 Pod 内的进程重启也是新化身，任期加 1）。Lease 对象被删除重建会使任期回到 0：此时新 Agent 只能经 (a) 或 (b) 获取，最长等待一个 TTL。
- **备用关闭时也运行本地选主**（REL-022 第 2 项）：单副本同样持有本地 Lease，以 fence 住滚动更新期间新旧 Pod 并存的窗口（取代 §4 中"备用关闭时不选主"）。Provider 不支持 `localLeaderElection` 时 `local_term` 恒为 0，配置层禁止多于一个 Agent 副本；这类 Provider（如单机 Docker）没有滚动更新重叠窗口。
- **存活检测**：Agent ↔ 控制面 gRPC keepalive（默认 `time=10s`、`timeout=5s` [Assumption，A-012]）加应用层 ping；超过 `agentLivenessTimeout` 未收到应答即视为流已死，停止续约。因此节点掉电（无 RST）时，新 Agent 最迟在 `agentLivenessTimeout + leaseTTL` 后经 (a) 取得租约（REL-T34）。
- **controller 退出释放租约**：controller 收到 SIGTERM 后，先关闭其持有的 Agent 流，再以 `UPDATE shard_leases SET expires_at = now() WHERE holder_id = :me` 释放；Agent 重连到其他副本后经 (a) 立即获取，本地 leader 不变（FS-039）。
- **DB 不可用**（取代 FS-021 中"保持 Agent 连接"）：controller 无法续约，于 `shardLeaseTTL − shardLeaseMargin` 内关闭流；Agent 退避重连，继续中继 Supervisor；DB 恢复后经 (a) 或 (b) 重新获取并 Resync。
- 控制面除丢弃低 epoch 事件外，还丢弃 `instanceId ≠ 该工作空间 currentInstanceId` 的实例事件（REL-005 (g)）。

### 2. DB 侧 epoch fencing（ARCH-024，用户裁决采纳；取代 §5 中的 [Proposal]）

controller 对 `workspaces` 的 `phase` 写回附加租约条件：

```sql
UPDATE workspaces SET phase = :p, observed_generation = :g, phase_deadline = :d, ...
 WHERE id = :ws AND phase = :readPhase AND generation = :readGeneration
   AND EXISTS (SELECT 1 FROM shard_leases
                WHERE shard_id = :s AND holder_id = :me AND epoch = :e AND expires_at > now())
```

`shardId` 为空的工作空间改为对 `global_lease` 附加同样的持有者条件。已失去租约但尚未察觉的旧持有者（GC 停顿、与 DB 部分分区）的写回因此影响 0 行（FS-037）。代价是每次写回多一个子查询。

### 3. supervisor 镜像的版本权威与 Agent ↔ Supervisor 兼容（ARCH-022、REL-030；取代 §1 属性表中"supervisor 镜像"一项与 ADR-0019 决策 3 中的镜像来源）

- 默认 supervisor 镜像 = `ghcr.io/idekube-project/idekube-supervisor:<该 Agent 的发布版本>`，由 Agent 依自身版本推导（agent chart 的 values 可指定私有镜像仓库前缀，NFR-PORT-002）。工作空间实例的注入与快照辅助实例都使用这个镜像。升级 agent chart 即升级 supervisor，并天然按 Shard 逐个生效。
- `provider_config.supervisorImage` 只作**可选覆盖**（`cluster.trust.manage`，ADR-0017 补充 0.3.6）；为空时用默认值。
- **兼容窗口**（NFR-OPS-005）：Agent vN 接受 Supervisor vN 与 vN-1；`SupervisorRegisterRequest.supervisor_version` 超出窗口 → `FAILED_PRECONDITION/INCOMPATIBLE_SUPERVISOR`。Agent 升级后仍在运行的旧 Supervisor 在窗口内照常工作；超出窗口的（跨两个版本未重启）实例加 condition `SupervisorOutdated`，不强制停止，下次启动即用新镜像。
- **`ConfigDrift` 只比较 Agent 本地确实持有的配置**：Shard 作用域（Agent 配置的 namespace）与 Provider 类型。删除对控制面下发的 `provider_config` 做摘要比较的规则（`Hello.local_config_digest`、`ShardConfig.provider_config_digest` 删除，ADR-0008 补充 0.3.6）。
- `provider_config` 带单调递增的 `version`；变更经 `UpdateConfig` 按 Shard 逐个下发，Agent 应用后在 `Heartbeat` 中上报 `appliedProviderConfigVersion`，控制台按 Shard 显示；重连的 Agent 收到当前配置，而不是被判 `ConfigDrift`。回滚即写回旧值（新 version）。错误发布的影响与处置见 FS-046。

### 4. 无主对象由各 Shard 的 Resync 发现（ARCH-025；取代 §3 第 7 条中"由 global 任务发现"）

- 删除 global 任务对 `ListUnownedObjects` 的调用与 `live_shard_ids` 参数。各 Shard 的 Agent 在 Resync 时上报**本作用域内**带平台标记、`cluster-id` 匹配但 `shard-id` 缺失或不等于本 Shard 的对象；控制面分类：`shard-id` 缺失 → `UNLABELED`；属于同 Cluster 另一个存活 Shard → `CONFLICT`；不属于任何非 `DECOMMISSIONED` Shard → `UNOWNED`。三类都只登记与告警，永不自动删除（INV-RT-010 不变）。
- 残余：已退役 Shard 的 namespace 中不再有 Agent，其中的残留对象由部署方清理（runbook）。
- 作用域复用：新 Shard 使用曾被已退役 Shard 使用的作用域时，其首次 Resync 若上报 `UNOWNED`/`UNLABELED` 对象，该 Shard 置 condition `ScopeNotClean`，Scheduler 不选它，直到管理员处置。

### 5. Cluster 级生命周期闭合与强制退役（ARCH-029、PR-018、REL-026；扩展 §8、SMR-05/09）

- **Cluster drain**（FR-RT-009，P1/MS-02）= 对该 Cluster 全部非 `DECOMMISSIONED` Shard 执行 drain-shard（通知 → 停止 → 排空归档，含 `pinned` 在通知期满后归档，FR-WS-023）；全部 Shard 无绑定工作空间后 Cluster 回到 `CORDONED`。
- **Cluster decommission**：守卫 = `CORDONED` ∧ 全部 Shard 无绑定工作空间 ∧ 作用域内孤儿已登记或清理。
- **Cluster 强制退役**（FR-RT-016，P0/MS-01）：守卫 = 该 Cluster 全部非 `DECOMMISSIONED` Shard 的 Agent 连续 `UNREACHABLE` 超过 `runtime.forceDecommissionAfter`（默认 24 h [Assumption，A-012]）∧ 管理员显式确认数据丢失（`confirm_data_loss`）。同一事务内对每个 Shard 执行 SMR-09（reason `ClusterLost`），各 Shard 与 Cluster 置 `DECOMMISSIONED`，吊销全部 Gateway 与 Agent 凭据。
- **Shard 强制退役**（FR-RT-015）的守卫补上与 Cluster 相同的失联时长条件（取代 SM-Shard 中只要求"确认数据丢失"的守卫）；不提供"健康时强制退役"的覆盖开关。
- **`PENDING` 的 Cluster**（从未注册 Agent）可直接 decommission，守卫为无绑定工作空间。
- **SMR-09 的源集合与目标**（取代 §8 末项中"有归档快照的转为 `ARCHIVED`"）：该 Shard 的全部绑定工作空间（含 `FAILED` 保留卷者与 `DELETING`/`DELETED` 者）在同一事务内处置：
  - `PENDING` → 解绑（Volume 记录置 `FAILED`）并重新调度；
  - `RESTORING` → `ARCHIVED`（恢复源就是最新归档，不存在陈旧问题；Volume 记录置 `FAILED`）；
  - `DELETING`/`DELETED` → `DELETED`，清空 `volumeId`/`shardId`（保留期计时不变，purge 不再调用 `DeleteVolume`）；
  - 其余（`PROVISIONING`/`INITIALIZING`/`RUNNING`/`STOPPING`/`STOPPED`/`ARCHIVING`/保留卷的 `FAILED`）→ `FAILED(ShardLost|ClusterLost)`，`desiredState=STOPPED`，清空 `volumeId`/`shardId`/`currentInstanceId`，移除路由，通知 owner 并列出可用快照。**不自动采用任何归档快照**：之后 `start` 必须显式给出恢复来源（某个 `READY` 快照，或"空卷重新开始"），否则 `409 RECOVERY_SOURCE_REQUIRED`（SM-Workspace T18/T25）。
  - Volume 记录按丢失处理（`DELETED`，reason `ShardLost`），孤儿卷分类随之为 `KNOWN_DELETED`。
- 强制退役后，丢失 namespace 中可能仍有运行的 Supervisor 在内存中持有机密：runbook 要求确认 namespace 已被销毁或隔离；残留的 `UNOWNED` PVC 的导出/收养按 runbook 由平台管理员处理（无 API）。

### 6. 隔离级别不再按 Shard 能力判定（PR-024；取代 §10 末项中 INV-RT-004 的判定口径）

同一 Provider 的各 Shard 形态相同，Shard 不声明隔离能力。`isolationLevel` 的执行改为：`dedicated-nodes` 由专属 WorkspaceClass 约束（`WorkspaceClass.dedicatedTeamIds`），`dedicated-cluster` 由 Cluster 绑定约束（FR-TEN-008、NFR-ISO-003、INV-RT-004）。

### 7. Agent 部署与切换（REL-022 部分；其余见 OQ-055）

- 已定：单副本也运行本地选主（§1）；Helm 的 `terminationGracePeriodSeconds` ≥ 命令排空上限（默认 30 s）+ Supervisor 流关闭与 Lease/租约释放时间 + 余量；Helm 不生成要求备用 ready 的 PDB（使用 `maxUnavailable: 1`）；`helm upgrade`/`rollback` 的验收见 AC-RT-022（MS-02）。
- 待 Supervisor 身份复核（OQ-055 第 2 项）：readiness 的语义与 Supervisor 如何定位活跃 Agent。在此之前按默认假设实现：readiness 只表达进程健康；leader 给自身 Pod 打 `idekube.io/agent-role=active` 标签，Supervisor 使用的 Service 以该标签选择；Supervisor 收到 `NOT_PRIMARY` 后退避重连。

### 8. Agent 凭据轮换协议（REL-029）

1. 管理员执行 `RotateShardAgentCredential` → 控制面签发新凭据（新的凭据代 `generation`），经该 Shard 的流下发给 leader（命令 `RotateCredential`）。
2. leader 以 `resourceVersion` 条件更新 Secret `idk-agent-credential`（Role 授予该 Secret 的 update，仅 leader 执行；取代 §4 中的"只 create-only 写入"），然后改用新凭据重连并回执。
3. 备用检测到 Secret 变化后重新读取。
4. 回执后进入重叠期（默认 24 h [Assumption]）；重叠期内旧凭据仍可认证，但**不能用于获取租约**：控制面只接受当前凭据代的 Agent 经 (a)/(b)/(c) 获取。重叠期满吊销旧凭据。
5. 应急：`RotateShardAgentCredential{revokeImmediately: true}` 立即吊销旧凭据（Agent 若尚未完成更新会断连，按 runbook 重新注册）。
- 验收：AC-RT-025（REL-T29）。

### 9. 只与控制面分区的 leader（REL-028）

- 新增残余风险 **R7**：leader 所在节点的出口单独故障时，整个 Shard 被判 `UNREACHABLE`，而能访问控制面的备用无法上位；恢复靠人工让位。
- 本轮落实：告警"Shard `UNREACHABLE` 且 `standby_present=1`"；runbook"手动删除 leader Pod 或调用 Agent 的 `step-down` 管理端点"。
- 是否接受 R7，或采纳"备用探测控制面可达性并在 `T_yield` 后让主"的提案：由用户裁决（OQ-056），默认接受 R7。

### 10. Agent Pod 的入站策略（REL-036）

Agent 与工作空间同处 Shard namespace 时（OQ-046 默认），Agent Pod 只向工作空间 Pod 放行 Supervisor 端口；指标与健康端口只对监控所在 namespace 放行；生产构建不包含 debug/pprof 端点。一致性测试增加"从工作空间 Pod 探测 Agent 的非 Supervisor 端口全部被拒"（runtime spec §12 第 14 项，AC-RT-027）。这一条同时作为 OQ-046 的决策输入。

### 需同步的工件

FR-RT-009/014/015/016（新）、FR-WS-021、NFR-OPS-004/005、NFR-AVL-008、INV-RT-004/009/010/012（新）、INV-WS-008/014、SM-Workspace T18/T23/T24/T25（新）、SM-Cluster、SM-Shard、SMR-05/09、domain-model（Shard、Cluster、Volume、condition 表）、runtime spec §4/§5.1/§5.4/§5.5/§5.6/§6/§8/§9/§10/§12 与 interfaces §1/§2/§4、workspace spec §5.1/§9、storage spec §5.5、data-flow §5、AC-RT-014/018/020~027（新）、FS-021/022/035/044、FS-046/050/051（新）、milestones、implementation-plan T-RT-03b/09/14/16（新）、traceability。

## 补充（0.3.7）：管理操作只写期望状态、写回条件、凭据代与隔离级别

上游：用户 2026-10-16 裁决（"管理操作只写期望状态"；`dedicated-nodes`"没有这种设计，删除此类表达"）；评审发现 ARCH-045、ARCH-051、REL-041、REL-043、REL-047、PR-032、ARCH-043 (c)（`reviews/2026-10-16-*-v0.3.6.md`）。本补充只追加；与上文及 0.3.6 补充冲突之处以本补充为准，逐条注明。

### 1. 管理操作只写期望状态（ARCH-045；取代 0.3.6 补充 §5 中"同一事务内对每个 Shard 执行 SMR-09"的工作空间处置方式）

- 评审给出的两个选项是 (A) 把 SMR-09 登记为唯一的非协调器 `phase` 写入者，或 (B) 管理 RPC 只写 Shard 状态与工作空间期望状态、由协调器推进 `phase`。用户裁决选择 **(B)**：维持"`phase` 只由协调器写"的单一规则，代价是强制退役从同步变为最终一致（一个协调周期内完成）。
- 强制退役的管理 RPC（Shard 或 Cluster）在一个事务内：锁住该 Shard 的 `shard_leases` 行（`SELECT … FOR UPDATE`）并确认无有效持有者；把租约行置为失效（`holder_id = NULL`、`expires_at = now()`、`epoch = epoch + 1`）；Shard → `DECOMMISSIONED` 并写 `forced_decommission_reason ∈ {ShardLost, ClusterLost}`；吊销 Gateway 与 Agent 凭据；经回调接口 `ShardLossHandler.ApplyShardLoss(tx, shardID, reason)` 由 workspace 只写各工作空间的期望状态（SMR-09）。锁与凭据吊销在同一事务，Agent 无法在 RPC 与协调之间重新取得租约；租约置失效使任何尚未察觉的原持有者的写回影响 0 行。
- 协调所有权谓词改为：`shardId` 非空且该 Shard 非 `DECOMMISSIONED` → 该 Shard 租约的持有者；否则 → `global_lease` 持有者（取代 §5 中的谓词）。绑定已强制退役 Shard 的工作空间因此由 `global_lease` 持有者执行 T24，INV-WS-014 对 RPC 返回到 T24 完成之间的窗口给出有界例外。
- 归档同样拆开：计时器与 Shard 排空经 `WorkspaceCommands.Archive` 写 `desiredState = ARCHIVED`（期望状态新增取值），Snapshot 记录与 `phase = ARCHIVING` 由协调器写入（data-flow §6，SM-Workspace T12）。
- **`global_lease` 的写回条件**（取代 0.3.6 补充 §2 中"对 `global_lease` 附加同样的持有者条件"的模糊表述）：`EXISTS (SELECT 1 FROM leases WHERE name = 'global' AND holder = :me AND expires_at > now())`。`leases(name, holder, expires_at)`（ADR-0004 决策 3）不增加 epoch 列：global 任务没有需要以 epoch 拒收命令的远端执行者，写回条件在语句执行时以 DB 时间判定持有者，已过期或已易主的旧持有者的写回影响 0 行，效果与 Shard 租约的 epoch 条件相同。

### 2. 强制退役时 Volume 记录的目标状态（ARCH-051；统一 0.3.6 补充 §5 中的两种写法）

按来源状态确定：`CREATING` → `FAILED`（从未承载数据）；`READY`/`DELETING` → `DELETED`（`status_reason = ShardLost|ClusterLost`）。两者在孤儿卷 GC 中都归 `KNOWN_DELETED`。由协调器在 T24 的写回事务中经 `VolumeRegistry.MarkLost` 执行（SM-Volume）。

### 3. 凭据代在回执后才提升（REL-041；修正 0.3.6 补充 §8 第 1、4 步）

签发新凭据时不提升"可获取租约的凭据代"：在 leader 回执（已更新 Secret 并以新凭据重连）之前，新旧两代都可以经 (a)/(b)/(c) 获取租约；回执后只接受新代，旧代进入只可认证、不可获取的重叠期，期满吊销。leader 在更新 Secret 之前崩溃时，备用读到的仍是旧凭据，可以照常获取；该次轮换保持 `PENDING` 并告警，管理员可重新执行。`revokeImmediately = true` 的应急吊销不受此影响（Agent 若尚未完成更新会断连，按 runbook 重新注册）。

### 4. `last_known_epoch` 的上界与 INV-RT-012 的保证范围（REL-047；补充 0.3.6 补充 §1）

`Hello.last_known_epoch` 由 Agent 自报。获取语句之前先校验：`last_known_epoch ≤ db_epoch + runtime.maxEpochRegression`（默认 10,000 [Assumption，A-012]），超出则拒绝获取（`FAILED_PRECONDITION/EPOCH_OUT_OF_RANGE`）并告警，防止持有凭据者把 epoch 推到上限。INV-RT-012 只保证新 epoch 大于 DB 值与发起获取的 Agent 的自报值；其他曾得知更高 epoch 的化身以 `STALE_EPOCH` 拒收命令，失效安全。隧道上 `TunnelService.Hello` 的 epoch 同为自报，其校验列入 Gateway 重审（OQ-054 第 6 项）。

### 5. 删除 `dedicated-nodes`（用户裁决，PR-032、REL-043；取代 §10 末项与 0.3.6 补充 §6 中关于 `dedicated-nodes` 的部分）

`isolationLevel` 只保留 `shared` 与 `dedicated-cluster`。`dedicated-nodes` 只有"设置时按 class 的 `dedicatedTeamIds` 校验"这一处执行点，没有对节点池归属、兄弟 Team 共用与后续变更的设计支撑，按用户裁决删除，连同 `WorkspaceClass.dedicatedTeamIds`、Provider 能力中的隔离级别枚举值。`dedicated-cluster` 有 Cluster 侧 `boundTeamIds` 与 Team 侧 `boundClusterIds` 两处绑定作为执行依据，保留，并补"变更时重新校验"：只要存在有效 `isolationLevel = dedicated-cluster` 的 Team，破坏其条件的 Cluster `boundTeamIds` 修改、Team 设置修改与 Team 移动都被拒绝（`ISOLATION_COMMITMENT_VIOLATION`，NFR-ISO-003、INV-RT-004）；承诺范围写明：`boundTeamIds` 列出祖先 Team 时，同一祖先下的兄弟 Team 可共用这些 Cluster。

### 6. Cluster/Shard 排空经回调接口（ARCH-043 (c)；修正 runtime spec §5.4 中 runtime 直接调用 `WorkspaceCommands`）

runtime 新增回调接口 `ShardDrainHandler.RequestDrain(tx, shardID, reason)`，由 workspace 实现：在排空 RPC 的事务中把该 Shard 运行中的工作空间写为 `desiredState = STOPPED`（reason `ShardDrain`），并登记排空归档；已停止工作空间的 `desiredState = ARCHIVED` 由计时器在适当时机经命令入口写入（`pinned` 在通知期满后）。runtime 不再引用 workspace 的类型（ADR-0020 补充 0.3.7）。

### 需同步的工件

FR-RT-015/016、FR-WS-012、NFR-ISO-003、NFR-SEC-005、SM-Workspace T12/T14/T24/T26 与 §1.4、SM-Volume、SMR-01/09、INV-WS-001/014、INV-RT-004/012、domain-model（Workspace、Shard、WorkspaceClass、TeamSettings）、data-flow §6/§11、runtime spec §4/§5.1/§5.4/§10 与 interfaces §1/§2/§4/§5、workspace spec §5.1/§5.6 与 interfaces、storage interfaces、tenancy spec/interfaces、AC-RT-020/024/025、AC-NFR-ISO-003、AC-WS-024、FS-022/044、traceability。

## 补充（0.3.8）：排空的推进者、租约表归属、隔离级别删除与卷分离

上游：用户 2026-10-17 裁决（删除 `dedicated-cluster`）；评审发现 ARCH-053、ARCH-054、REL-050、REL-055 (b)、REL-056、REL-057（`reviews/2026-10-17-*-v0.3.7.md`）。本补充只追加；与上文、0.3.6 补充与 0.3.7 补充冲突之处以本补充为准，逐条注明。

### 1. 排空由 Shard 租约持有者的计时器推进（ARCH-053；取代 0.3.7 补充 §6）

- 0.3.7 让排空 RPC 在事务内经 `ShardDrainHandler` 为运行中的工作空间写 `desiredState=STOPPED`，Shard 持有者的下一次协调立即停止实例，"先 IDE 内倒计时通知、再停止"的顺序无法成立。
- **决策**：排空 RPC 只写 Shard（Cluster 排空时为 Cluster 与其全部非 `DECOMMISSIONED` Shard）的 `DRAINING`、`drainStartedAt`、通知期 `drainNoticePeriod` 与 `pinned` 通知期 `drainPinnedNoticePeriod`（请求未给出时取 `runtime.drainNoticePeriod`、`runtime.shardDrainNoticePeriod`）。该 Shard 租约持有者的 workspace 计时器读取 Shard 状态（L5 → L3 的向下读取），对每个绑定工作空间：运行中的先经 `ProviderClient.SendToSupervisor` 发出 IDE 内倒计时通知并记录通知时刻，通知期满后才经 `WorkspaceCommands.Stop(SYSTEM, ShardDrain)` 写期望；已停止的先发出 `workspace.drain.notified` outbox 事件（Notifier 据此给 owner 发邮件），再经 `WorkspaceCommands.Archive(SYSTEM, ShardDrain)` 写期望（受 SM-Workspace T12 的归档前提约束）；`pinned` 的在 `drainStartedAt + drainPinnedNoticePeriod` 之后才写归档期望。
- 删除回调接口 `ShardDrainHandler`：排空的唯一事实是 Shard 的 `DRAINING` 与时间字段，workspace 向下读取即可，不需要同事务，也不需要回调。这仍满足"管理操作只写期望状态"：RPC 只写 Shard/Cluster 自身的管理生命周期。

### 2. `shard_leases` 归 `internal/core/db`，凭据代移到 `shards`（ARCH-054；取代 §5、0.3.6 补充 §1 与 0.3.7 补充 §3 中的表归属）

- 写回 fencing 必须与 `phase` 写回在同一语句中，而 workspace 不得直接读取 runtime 的表。采纳评审推荐的选项 A：`shard_leases(shard_id, agent_instance_id, local_term, holder_id, epoch, expires_at, renewed_at)` 与 `leases` 一样归 `internal/core/db`，由 db 提供获取、续约、释放与置失效四条语句（仍只由 runtime 的 Agent Endpoint 与强制退役 RPC 调用）以及写回用的谓词构造（ADR-0020 补充 0.3.8 §1）。上文 0.3.6 补充 §1 的 SQL 语义不变。
- 凭据代是 runtime 的业务状态，移到 `shards` 表：`agent_credential_generation`、`pending_agent_credential_generation`。获取租约的事务先以 `FOR SHARE` 读取该 Shard 行并校验 `Hello.credential_generation ∈ {当前代, 待回执代}`，再执行 db 的获取语句；轮换回执以 `FOR UPDATE` 更新该行，二者串行化。
- 备选 B（登记为 ADR-0020 的唯一具名例外）被否决：它需要在 CI 的表访问规则中维持白名单，且 `leases` 已在 db，两类租约分处两个模块没有收益。

### 3. 删除 `dedicated-cluster`（用户裁决；取代 §10 末项、0.3.6 补充 §6 与 0.3.7 补充 §5 中关于 `dedicated-cluster` 的部分）

`isolationLevel` 整体删除，Cluster–Team 绑定只作调度范围，见 [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) 补充 0.3.8。

### 4. `providerHints` 的键白名单（REL-055 (b)；补充 §1 属性表与 OQ-028）

`CreateShard`/`UpdateShard` 写入 `providerHints` 时执行与 WorkspaceClass `providerExtensions` 相同的键白名单（Provider 声明的 `providerExtensionKeys`），白名单外的键 `400`；与 class 的扩展字段按键合并，冲突时以 Shard 为准（Shard 表达放置分区，class 表达资源偏好）。残余：白名单中的 `runtimeClassName` 等键会改变整个 Shard 的容器运行时隔离强度，记入 traceability §6.1。

### 5. 卷挂载状态的可观察性与残余 R2（REL-057；补充 §后果 R2 与 0.3.6 补充中 REL-025 的守卫）

- Provider 能力增加 `volumeAttachmentObservable`：Provider 能否以一致性读观察卷是否仍挂载在某个节点上。Kubernetes Provider：卷使用 `ReadWriteOncePod` 时，或 Cluster 级 Provider 配置声明所用 StorageClass 的 CSI 驱动需要 attach（`volumeAttachmentObservable: true`，由部署方确认）时为 true；否则为 false（不需要 attach 的 CSI 驱动与非 CSI 卷，`VolumeAttachment` 恒不存在）。
- 为 false 且不使用 RWOP 时，复用卷启动的守卫退化为"上一个实例对象已消失"；Agent 安装自检对这类配置告警，残余 R2 扩展为：节点对象被删除导致 Pod 对象被回收而节点上的进程仍在运行时，可能同卷双写。一致性测试第 8 项核对能力声明与实际一致。

### 6. 复用卷启动的有界等待（REL-050；补充 0.3.6 补充中 REL-025 的守卫）

守卫只在协调器中执行：API 接受 `start` 并写期望；协调器在确认上一个实例消失且卷已分离之前不推进，等待期间加 condition `VolumeDetaching`（不告警），超过 `workspace.timeouts.volumeDetach` 仍未确认或 Provider 无法确认时改为 `VolumeStillAttached` 并告警；API 只在 DB 中已有 `VolumeStillAttached` 时同步拒绝 `start`（SM-Workspace T11/T18）。server 不调用 Provider，与 controller 之间没有直接 RPC，同步守卫不可实现。

### 7. `global_lease` 的任期标识（REL-056；补充 0.3.7 补充 §1）

`leases.holder` 取"副本身份 + 本次获取生成的随机值"，每次获取都不同；写回谓词以 `FOR SHARE` 读取租约行，易主语句因此等待在途写回提交（ADR-0020 补充 0.3.8 §1）。

### 需同步的工件

FR-RT-009/015、FR-WS-023、SM-Workspace T11/T12/T18 与 §1.4、SM-Shard、SM-Cluster、domain-model（Shard、RuntimeProvider、condition 表）、runtime spec §4/§5.1/§5.2/§5.4/§5.6/§6/§10/§12 与 interfaces §1/§4/§5、workspace spec §5.1/§5.3/§5.6/§7/§9 与 interfaces、data-flow §6、AC-RT-018/021/024/028（新）、AC-WS-025、FS-048、implementation-plan T-RT-03/10、T-WS-04、traceability。

## 补充（0.3.9）：排空只表示不再放置、归档与 Shard 无关、绑定加锁与加锁顺序

上游：用户 2026-10-18 裁决（"归档和 shard 是无关的，卷、工作空间当然是要放到正确的 namespace 里"；补充"在 shard 生命周期的末尾，用户可以归档所有的工作空间并从新的 shard 恢复"）；评审发现 ARCH-063、ARCH-064、REL-061、REL-062、PR-051（`reviews/2026-10-18-*-v0.3.8.md`）。本补充只追加；与上文、0.3.6~0.3.8 补充冲突之处以本补充为准，逐条注明。

### 1. 排空只表示不再接受新放置（取代 §8 末项中 `DRAINING` 的"通知 → 停止 → 归档"、0.3.6 补充 §5 中 Cluster drain 的"排空归档"、0.3.7 补充 §6 与 0.3.8 补充 §1 的全部内容）

- `drain`（Shard 或 Cluster）只把管理生命周期置为 `DRAINING`：Scheduler 不再为新卷（含从归档恢复）选择该 Shard；控制台标示"即将退役"。它**不写任何工作空间的期望状态、不触发也不改变归档、不发通知**；已绑定的工作空间仍属于该 Shard，照常启动、停止与访问，卷与工作空间继续位于该 Shard 的 Provider 作用域（OQ-028、OQ-043 的裁决不变）。
- 删除：排空通知期（`drainNoticePeriod`、`drainPinnedNoticePeriod`、`runtime.drainNoticePeriod`、`runtime.shardDrainNoticePeriod`）、`drainStartedAt`、停止原因 `ShardDrain`/`ClusterDrain`、归档原因 `ShardDrain`、错误码 `SHARD_DRAINING`、领域事件 `workspace.drain.notified` 与对应的内置邮件事件、FR-WS-023。ARCH-063 所指的"排空进度未建模"、REL-061 的排空 × 重试耗尽组合与 REL-062 的重复排空邮件随之不再存在。
- `DRAINING` 是管理生命周期而不是过渡态，没有截止时间，也不再自动回到 `CORDONED`；`uncordon` 可回到 `ACTIVE`，`decommission` 可从 `CORDONED` 或 `DRAINING` 执行，守卫不变（无绑定工作空间、作用域内孤儿已登记或清理、非最后一个 Shard）。

### 2. 计划内退役：显式归档后在新 Shard 恢复

- 卷不跨 Shard 迁移（§8），工作空间离开一个 Shard 的唯一途径是归档：归档完成时 `volumeId`、`shardId` 清空，之后的 `start` 经 T15 在其他 Shard 恢复。用户经 `ArchiveWorkspace`（`workspace.archive`，默认 `own`）把自己已停止的工作空间立即归档；它与停止超时归档共用同一机制与重试规则（ADR-0006 补充 0.3.9）。
- **平台管理员的批量操作（本补充的决定）**：提供 `ArchiveShardWorkspaces(shardId)`（`workspace.archive.shard`，PLATFORM 类，只属于 `platform-admin`、可委派），为该 Shard 上全部 `phase = STOPPED ∧ desiredState = STOPPED` 的工作空间（含 `pinned`）逐个经 `WorkspaceCommands.Archive(actor, AdminRequested)` 写入归档意图；只接受 `DRAINING` 的 Shard（否则 `409 SHARD_NOT_DRAINING`），不处理运行中的工作空间，跳过不具备归档前提者，响应列出已写入与已跳过的工作空间。**理由**：没有它，退役能否完成取决于每个用户是否行动，唯一的兜底是强制退役（数据丢失）；它是管理员的显式操作而不是排空的自动后果，与"排空不触发归档"一致；限定 `DRAINING` 避免误对在用的 Shard 批量归档；只处理已停止者，不打断任何会话；owner 仍可在归档开始前取消。
- 恢复（T15、T25）从不选择 `CORDONED` 或 `DRAINING` 的 Cluster 与 Shard（Scheduler 的候选集只含 `ACTIVE`）。

### 3. 绑定事务的加锁接口（ARCH-064 (1)；补充 ADR-0020 补充 0.3.8 §11）

workspace 不能直接 `SELECT … FOR SHARE` runtime 的 `clusters`/`shards` 表。runtime 提供接收调用方事务的 `ClusterRegistry.LockForBinding(ctx, tx db.Tx, shardID string) (Shard, Cluster, error)`：以 `FOR SHARE` 依次读取 Cluster 行与 Shard 行并校验二者都为 `ACTIVE`、Shard 的 Agent `CONNECTED`，否则返回 `ErrShardNotSchedulable`。Scheduler 在 T2、T15、T25 的绑定事务中调用它，与生命周期变更（cordon/drain/decommission/强制退役）对这些行的 `FOR UPDATE` 串行化，INV-WS-014 中"绑定的 Shard 非 `DECOMMISSIONED`"与 INV-RT-003 因此有执行点。

### 4. 统一加锁顺序（ARCH-064 (2)；取代 0.3.7 补充 §1 与 0.3.8 补充 §2 中强制退役"先锁 `shard_leases`"的顺序）

凡同时涉及这些表的事务一律按 `clusters` → `shards` → `shard_leases` 的顺序加锁：租约获取事务先 `FOR SHARE` 读取 `shards` 行（校验凭据代与**非 `DECOMMISSIONED`**——这一校验发生在 runtime 读取的 Shard 行上，db 的获取语句不读取 `shards`），再调用 `db.ShardLeaseStore.Acquire`；强制退役先 `FOR UPDATE` 锁 Cluster 行（Cluster 强制退役时）与 `shards` 行，再调用 `db.ShardLeaseStore.Invalidate`。两者不再以相反顺序加锁，"失联 24 h 后 Agent 恰好重连"与强制退役并发时不会死锁；若仍出现 `40P01`（如未来新增的路径违反顺序），强制退役 RPC 返回 `ABORTED` 并可重试，不会部分生效。

需同步的工件：FR-RT-009/015、FR-WS-006、SM-Shard、SM-Cluster、SMR-05/09、SM-Workspace T2/T11/T15/T25、domain-model（Cluster、Shard）、runtime spec §4/§5.1/§5.4/§6/§9/§10 与 interfaces §4/§5、workspace spec §5.2/§5.3/§10 与 interfaces、data-flow §6/§12、UC-020/026、AC-RT-018/020/021、AC-WS-029、FS-044/054、milestones、implementation-plan T-RT-10、T-WS-04i、traceability §6。

## 补充（0.4.0）：计划内退役必须能完成、强制退役只用于真正丢失、加锁顺序扩展

上游：用户 2026-10-19 裁决 2（采纳 REL-070 方案 B："Shard 处于 `DRAINING` 时，platform-admin 可以强制迁出，owner 不能否决"）及其补充"Agent 失联不能走强制退役"、裁决 12（DQ-24）；评审发现 REL-070、PR-054、PR-056、ARCH-079、ARCH-080、REL-069、REL-071 (b)（`reviews/2026-10-19-*-v0.3.9.md`）。本补充只追加；与 0.3.9 补充 §2 冲突之处（"不处理运行中的工作空间""owner 仍可在归档开始前取消"）以本补充为准。

### 1. 管理员的迁出路径（取代 0.3.9 补充 §2 中 `ArchiveShardWorkspaces` 的范围与可取消性）

- `ArchiveShardWorkspaces(shardId, stopRunning)` 写入的归档意图（`AdminRequested`）**不可由 owner 取消**：owner 的 `CancelPendingArchive` 与 `start` 在归档完成前返回 `409 ADMIN_ARCHIVE_PENDING`（只有 platform-admin 可取消，用于误操作）；`RetryArchive` 写入的 `AdminRetry` 同样处理。owner 的 `delete` 照常接受。
- 处理范围扩展为：`STOPPED`（含 `pinned`）；保留卷的 `FAILED`（`InitTimeout`、`InstanceCrashed` 等；经新转换 T27 `FAILED → ARCHIVING`，前置与 T11 相同的卷守卫）；`stopRunning = true` 时的 `PROVISIONING`/`INITIALIZING`/`RUNNING`——先按 T8 停止（condition `AutoStopped`，reason `AdminArchive`，中断会话，审计记录 actor），到达 `STOPPED` 后按 T12 归档。
- 新增 `PurgeShardDeletedWorkspaces(shardId, confirmShardId, reason)`（`workspace.purge.shard`，只属于 platform-admin）：对保留期内仍持有卷的 `DELETED` 工作空间写入提前清除请求，GC 随即执行 T22；需显式确认、告警级审计，之后不能再恢复。
- 新增 `ListShardWorkspaces(shardId)`（`cluster.read`）：列出仍绑定的全部工作空间及其退役阻塞原因（运行中、可归档、待定归档、归档中、无归档前提、重试耗尽、持卷的 `FAILED`、持卷的 `DELETED`、过渡中、需人工处置），计数与 `Shard.bound_workspaces` 一致，并列出调度范围内没有其他 `ACTIVE` Cluster 的 Team（这些 Team 的工作空间归档后无处恢复，须先调整 `boundClusterIds`）。
- 批量操作每个工作空间一个短事务（ADR-0004 补充 0.4.0 第 4 条），子事务先经 `ClusterRegistry.LockShardStatus(tx, shardID)` 以 `FOR SHARE` 复核 Shard 为 `DRAINING`，与 `UncordonShard` 的 `FOR UPDATE` 串行化（ARCH-080）；不再是 `DRAINING` 时停止，剩余项不执行。
- 由此，计划内退役在任何 owner 不配合、工作空间处于 `FAILED` 或 `DELETED` 保留期时都有不丢数据的完成路径；唯一需要额外条件的是"所在 Cluster 不具备归档前提"（先配置 SnapshotStore）与"需人工处置"的工作空间（按 runbook）。

### 2. 强制退役不是退役手段（用户补充"Agent 失联不能走强制退役"）

- 计划内退役**不得**依赖"人为断开或停止 Agent、等待失联超过 `forceDecommissionAfter` 后强制退役"。这不是受支持的退役方式：强制退役按 SMR-09/T24 让其上全部卷数据丢失（不自动采用归档）。FR-RT-015、runtime spec §5.4/§9 与 runbook、FS-057 写明这一点。
- 强制退役只用于 Shard/Cluster **真正丢失**（namespace 被回收、集群被销毁或不可恢复）的场景；其现有守卫全部保留：Agent 连续失联超过阈值、显式确认数据丢失、非最后一个 Shard。本补充不新增守卫；为防误用只增加可见性：`DRAINING` Shard 的 Agent 失联告警附带"这不是退役手段"的说明，强制退役确认页在 Shard 为 `DRAINING` 时显示"计划内退役请使用管理员迁出路径，强制退役会丢失 N 个工作空间的卷数据"。

### 3. 里程碑（用户裁决 12，DQ-24，PR-056）

`ArchiveShardWorkspaces` 与 `UncordonShard` 提前为 P1，随 Cluster 退役（FR-RT-009）进入 MS-02：二者与 Shard 数量无关，对 `default` Shard 同样适用。本补充 §1 的其余管理员路径（`ListShardWorkspaces`、`stopRunning`、T27、`PurgeShardDeletedWorkspaces`、不可取消）与之同批（P1/MS-02），因为没有它们 MS-02 的 Cluster 退役同样不能保证完成。

### 4. 加锁顺序加入 `workspaces` 与 `volumes`（REL-069 (3)、ARCH-075 (5)、ARCH-079；扩展 0.3.9 补充 §4）

统一顺序扩展为 `clusters` → `shards` → `workspaces` → `volumes` → `shard_leases`（db spec §4.2）：强制退役在锁定 `clusters`/`shards` 之后先经 `ShardLossHandler` 写 `workspaces`，最后调用 `Invalidate`（同一事务提交，原子性不变）；协调写回先锁工作空间行，带租约谓词的 `UPDATE` 是最后一条语句；计划内 decommission 在锁定 Shard 行之后才计数绑定工作空间（REL-071 (b)）。data-flow §11 的时序图按此顺序改写，NOTIFY 通道统一为 db 定义的 `outbox`（ARCH-079）。

需同步的工件：FR-RT-009/015、FR-WS-006、SM-Workspace（T8、T12、T27、T22）、SM-Shard、workspace spec §5.1/§5.7/§10 与 interfaces、runtime spec §5.4/§9/§10 与 interfaces、db spec §4.2、data-flow §11/§12、UC-026、AC-RT-018/020/021/029、AC-WS-029、FS-057、milestones（MS-02）、implementation-plan T-RT-10、T-WS-16。

## 补充（0.5.0）：§11 与 §14 的复核结论

上游：所有者 issue #2、#4（2026-10-16），[ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)、[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)。本补充只追加。

1. **§11 最小权限**：Supervisor 改为 sidecar、Agent 主动连接并以实例身份证明确认对端之后，Agent 不再需要 `tokenreviews: create` 与 `idk-workspace` ServiceAccount 的权限；**Agent 没有任何集群级权限**，只读 nodes 仍为可选（§9）。Shard namespace 内的 Role 增加 `pods/log`（get）、configmaps（限 `idk-workspace-hook`）与 `idk-ws-*`/`idk-sup-*` Secret（ADR-0024 决策 3）。这是 OQ-044 的新默认，待所有者确认后关闭。
2. **§14 与 Gateway 的耦合**：隧道首帧改为短期隧道 token，Gateway 以路由表中本 Shard 的当前 epoch 校验，不再信任自报 epoch（ADR-0026 决策 9，原 OQ-054 第 3、6 项）；"每 Shard 一个 Gateway"保持（ADR-0011 补充 0.5.0）。
3. §7 中"实例身份与机密下行"按 ADR-0024 改写：Agent 在 `CreateInstance` 时生成实例身份证明并写入只挂载到该 Pod sidecar 的 Secret；工作空间机密按 ADR-0024 决策 5 的类型规则投递；控制面只把本 Shard 实例的机密下发给本 Shard 的 Agent（INV-IAM-006，不变）。
4. Agent 切换后不再有 Supervisor 的集中 `Register`（FS-038 不再适用）：新 leader 依 informer 缓存逐个重连 Supervisor 的 `WatchStatus`，有并发上限与抖动退避。

## 补充（0.6.1）：tunnel 模式删除

- 本地 leader 的职责改为：兑换注册令牌、持有控制面流、受理 Supervisor、发起变更、保持 readiness；失去 leadership 时依次停止变更、以 `NOT_PRIMARY` 关闭全部 Supervisor 流、readiness 置 false、退出。不再有隧道。
- `ShardConfig` 不再携带隧道端点（runtime interfaces §2，`tunnel_endpoints` 字段号保留为 `reserved`）。
- §12 的 Gateway 侧条目与 §14 第 2 条（隧道首帧与 epoch 校验）不再适用；Gateway 仍只获取并服务其 Shard 的路由（服务凭据按 Shard 限定，INV-IAM-006）。

## 补充（0.7.4）：租约先加锁，再按数据库实际时间判定

上游：MS-00 复审中已复现的过期写回；所有者 2026-11-02 选择“按建议修订设计并修复”，随后授权本 session 的架构取舍。本补充只追加，替代本 ADR 历次补充及 ADR-0004 决策 3 中以 `now()` 判定租约时间的写法，holder、epoch、同一 Agent 的停更接管规则与统一加锁顺序保持不变。

### 1. 已确认的问题

`now()` 固定为事务开始时间，不能表示写回时的租约有效性；`clock_timestamp()` 表示调用时的数据库实际时间。该区别见 [PostgreSQL 14 日期时间函数](https://www.postgresql.org/docs/14/functions-datetime.html#FUNCTIONS-DATETIME-CURRENT)。真实 PostgreSQL 14 测试已确认：事务开始时租约有效、事务跨过 TTL 后，旧 `now()` 谓词仍允许写回；进一步让另一事务仅以 `FOR UPDATE` 锁住租约行而不更新，写回在等锁期间跨过 TTL，即使换成单层 `clock_timestamp()` 过滤或普通锁定子查询也仍能通过。时间检查必须在取得锁之后执行，不能只更换函数名。

### 2. 决策

1. **统一时钟与边界**：租约过期、续约有效性、同一 Agent 的持有者停更判定与新到期时间都由数据库实际时间 `clock_timestamp()` 产生。有效为 `expires_at > clock_timestamp()`，过期为 `expires_at <= clock_timestamp()`；不使用事务开始时间、语句开始时间、应用时钟或锁等待之前计算的时间通过这些闸门。
2. **获取、续约与置失效分两步**：先按租约主键以一条 `SELECT … FOR UPDATE` 取得行锁，后一条语句才做时间判定与条件更新。global 的首次获取先建空 holder、已过期的占位行；`INSERT … ON CONFLICT DO NOTHING` 之后再锁行，不能在 `ON CONFLICT DO UPDATE` 中复用锁等待前计算的 `EXCLUDED.expires_at`。两类续约重新匹配 holder（Shard 还匹配 epoch）且只延长当前仍有效的租约，不能复活等锁期间已过期的租约；`Invalidate` 只使锁后检查已过期的 Shard 租约失效，仍有效则返回 `ErrLeaseHeld`。释放继续匹配本次 holder/epoch，时间使用实际数据库时间。
3. **写回谓词固定求值顺序**：`EXISTS` 内的 `WITH held AS MATERIALIZED (SELECT expires_at … FOR SHARE)` 先按 holder（Shard 还按 epoch）锁定租约行，再由 CTE 外的 `WHERE expires_at > clock_timestamp()` 判断有效。`MATERIALIZED` 是防止时间条件被下推至锁前的优化屏障，不能省略为普通子查询。具体 SQL 由 db spec §4.2 定义；业务模块仍只使用 `db.ShardLeaseFence` / `db.GlobalLeaseFence`。
4. **线性化点与锁寿命**：写回许可在取得共享锁后的实际时间检查处判定，检查前已过期则影响 0 行；通过后共享锁持有到事务结束，新的 holder/epoch 必须等待它。检查通过后的暂停可能使提交发生在 TTL 之后，但该提交仍与新任期串行；不把“提交时间必早于 TTL”作为保证。协调写回事务先锁工作空间行，带 fence 的 `UPDATE` 仍为最后一条语句，随后立即提交；既有 lock timeout 和续约失败的自我停止规则继续生效。

### 3. 备选方案与取舍

| 方案 | 结论与理由 |
|---|---|
| 继续 `now()` 或改为 `statement_timestamp()` | 拒绝；事务或语句在锁等待前开始，等锁跨 TTL 后仍可能通过 |
| 单层 `clock_timestamp()` 过滤，或普通锁定子查询 | 拒绝；真实锁等待回归仍允许过期写回，SQL 书写顺序不保证先锁后检查 |
| 获取/续约/置失效显式锁后再判定，写回使用 `MATERIALIZED` 锁定 CTE | 采用；保持现有接口、epoch 与统一锁顺序，可由真实数据库回归覆盖，代价是租约变更多一次数据库往返 |
| 在应用中先读时间与租约，或放宽 TTL 规避 | 拒绝；读后仍可等待或暂停，不能提供数据库写回的串行保证 |

### 4. 验收与影响

AC-RT-024 (11)~(14) 覆盖两类 fence 的事务跨 TTL、无更新的租约锁等待跨 TTL，以及 Acquire/Renew/Invalidate 的锁后时间行为；同一测试中先确认租约已过期，再断言拒绝写回/续约，获取以锁后时间生成新到期点，避免仅靠 sleep 或假时钟证明。MS-00 验证 `internal/core/db` 原语；既有 Agent、工作空间与故障演练仍在 MS-01。

受影响工件：ADR-0004 补充 0.7.4、db spec §4.2 与 interfaces、runtime spec §5.1、state-machines §1、data-flow §11、AC-RT-024、traceability §5.24/§6.K。无需 schema 迁移或依赖变更。
