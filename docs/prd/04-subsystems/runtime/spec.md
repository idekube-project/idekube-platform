# 子系统规格：运行时提供者（runtime）

| 项目 | 值 |
|---|---|
| 标题 | runtime 子系统规格（RuntimeProvider 抽象、Agent、Kubernetes Provider、Supervisor） |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [FR-RT-*](../../01-requirements/functional-requirements.md#rt-运行时提供者), [ADR-0001](../../03-architecture/adr/ADR-0001-runtime-provider-abstraction-and-agent-model.md), [ADR-0006](../../03-architecture/adr/ADR-0006-workspace-reconciliation-model.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0016](../../03-architecture/adr/ADR-0016-instance-identity-bootstrap.md)（superseded by ADR-0024）, [ADR-0023](../../03-architecture/adr/ADR-0023-idekube-container-image-contract.md), [ADR-0024](../../03-architecture/adr/ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（含补充 0.6.0）, [ADR-0028](../../03-architecture/adr/ADR-0028-shard-workload-identity-mtls.md), [ADR-0029](../../03-architecture/adr/ADR-0029-supervisor-workspace-ingress-proxy.md), [ADR-0030](../../03-architecture/adr/ADR-0030-database-generation-and-automatic-recovery.md), [ADR-0027](../../03-architecture/adr/ADR-0027-resource-gc-deletion-evidence.md), [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md), [ADR-0019](../../03-architecture/adr/ADR-0019-binaries-and-naming.md), [state-machines §5/§9](../../02-domain/state-machines.md), [invariants INV-RT-*](../../02-domain/invariants.md), C-004, C-006, C-010 |

> 0.7.4 变更（所有者 2026-11-02 批准租约时钟修复，并授权本 session 的架构取舍）：§5.1 获取与续约的时间判定按 db spec §4.2 使用锁后数据库实际时间；协议、epoch 与连通性规则不变。
## 1. 目的

把“在某个承载环境中运行一个工作空间实例”抽象为 `RuntimeProvider` 接口，并提供：Cluster 与 Shard 管理、按 Shard 的 Agent 连接与租约、Kubernetes Provider 参考实现、Supervisor 进程。实现 FR-RT-001 ~ FR-RT-016，以及 FR-NET-011 中的 Shard 模型部分。

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-100、OQ-101）：§6 `idekube-agent preflight` 与 `idekube-agent netprobe` decided，附加要求：T-OPS-03 发布 linux/darwin（amd64/arm64）二进制，此前安装文档写明以 `docker run` 挂载 kubeconfig 运行及 `exec` 认证插件的限制（ADR-0019 补充 0.7.3）；`RuntimeAgentService.Connect` 按 ADR-0039（accepted）的 `PER_MESSAGE` 注册。
> 0.7.2 变更（所有者 2026-10-31 裁决与已批准的 MS-00 审查修复）：`ShardLeaseStore.Release` 按 epoch 匹配（已批准的修复）；NetworkPolicy 生效探测的探测 Pod 使用平台自己的镜像加子命令，不用第三方镜像（所有者批准；子命令 `idekube-agent netprobe` 为 proposed，OQ-101）；安装自检中"检查其他主体的权限"改由安装者以自己的 kubeconfig 运行 `idekube-agent preflight`（所有者批准方向，子命令位置 proposed，OQ-101）；`RuntimeAgentService.Connect` 的写操作按 ADR-0039 的 `PER_MESSAGE` 模式注册（proposed，OQ-100；T-RT-03 之前裁决）。
> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准），无行为变化。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：§5.6 无记录实例处置的适用规则、判定标签与 `reconcile.strayStopTimeout`（ARCH-108、REL-102）；`shards.workload_ca_distrusted_fingerprints`、`workloadIdentity.trustProjectionBudget`（ARCH-109、REL-103）；§5.5 自我隔离触发条件与调用点检查（ARCH-110、REL-105）；快照 OOM 预算（REL-104）；新增指标与审计事件。
> 0.6.3 变更（所有者 2026-10-17 裁决 2/3/5/6 与 0.6.2 复审）：Agent 只有 namespace 内的权限（删除只读 nodes 与任何 ClusterRole）、Agent Pod 分为 `agent` 与 `issuer` 容器、`GatewayService` 中继与撤销推送、Gateway 证书（ADR-0035）；Supervisor 不保存 epoch，单一 Agent 会话（ARCH-104）；`:22998` mTLS 与 nginx 令牌由 Agent 生成（ARCH-103/REL-097）；Shard CA 不自动重新生成与只追加、`reset-shard-workload-ca`（REL-093）；命令日志脱敏（REL-092）；sidecar livenessProbe 与快照子进程（REL-098）；对账包含无记录实例的处置、对账前拒绝新建/启动/恢复（ADR-0036）；删除 `rotate-gateway-credential` 与 `acknowledge_no_browser_isolation`。
> 0.6.1 变更（所有者裁决 10，ADR-0031）：删除 tunnel 端点、隧道 token、leader 的隧道职责、`shards.gateway_mode`/`tunnel_host`/`tunnel_endpoints` 与 Agent 到 `22998` 的放行。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 1/4/7）：Agent 持有 Shard 工作负载 CA，sidecar 以只挂载到它的投射 ServiceAccount token 经 `WorkloadIdentityService` 取得短期证书，Provider 以 `VerifyWorkloadAttestation` 离线校验（JWKS + Pod UID），Agent ↔ Supervisor 为 mTLS 并带 epoch fencing；删除每实例 Secret `idk-sup-*`、Agent 访问令牌、证书固定与工作空间 token；新 leader 不读任何每实例 Secret，Agent 的 Secret 权限只剩 create/delete 与两个固定名字的 get/update（§5.1/§5.2，ADR-0028）；Supervisor 同时是工作空间入口代理（`:22998`，TLS，上游访问令牌，loopback 转发，会话守卫与最长连接时长），工作空间 Pod 只放行 Supervisor 的两个端口并周期探测 NetworkPolicy 是否生效，保留端口改为平台常量 ∪ `/health` ∪ 模板（§5.2/§5.3，ADR-0029）；快照辅助实例以 `baseline` 的最小能力集读取全部文件、RUNNING 快照遇不可读文件即失败、共享卷的符号链接规则、钩子 ConfigMap 版本化、实例 Secret 创建顺序、只读 git 凭据助手、etcd 加密声明（ADR-0024 补充 0.6.0）；完整 Resync 写入 `shards.reconciled_generation`，孤儿实例删除受按范围的世代对账约束（§5.6，ADR-0030）；`shards` 表与入口字段的残留更正（ARCH-091 C4）。
> 0.5.0 变更（所有者 issue #1/#2/#4/#6，2026-10-16）：工作空间镜像只适配 idekube-container，Provider 实现镜像契约 `idekube-container/v1`（§5.7，ADR-0023）；Supervisor 改为原生 sidecar，侧重带外数据操作，不再启动 IDE、不提供 SSH、不在 IDE 流量路径上（§5.3，ADR-0024）；实例身份证明改为 Agent 生成、只挂载到该实例 sidecar 的实例身份证明，Agent 主动连接 Supervisor，删除 `Register`、TokenReview、`idk-workspace` ServiceAccount 与投射 token，Agent 没有集群级权限（§5.2，ADR-0024 决策 3）；工作空间机密按类型以实例作用域的 Secret 投递（ADR-0024 决策 5）；主容器 PSS `baseline`、sidecar `restricted`；孤儿实例的删除只基于完整列表并受删除闸门约束，`ListInstances`/`ListVolumes` 返回完整标记（§5.6，ADR-0027）；Shard 入口字段删除 `sshHost`/`sshPort`、增加 `tunnelHost`（ADR-0026）；Agent 经 `IssueTunnelToken` 换取隧道 token；一致性测试第 9、10 项改写、新增第 15 项（镜像契约）。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：计划内退役由管理员路径保证可完成（workspace spec §5.7），强制退役只用于 Shard/Cluster 真正丢失，人为断开或停止 Agent 不是受支持的退役方式（用户裁决 2；§5.4、§9 与 runbook）；`UncordonShard` 提前为 P1（DQ-24）；`LockShardStatus` 与 `UncordonShard`/decommission 串行化（ARCH-080）；decommission 在锁定 Shard 行之后计数绑定（REL-071 (b)）；强制退役的加锁顺序改为 `clusters` → `shards` → `ShardLossHandler`（`workspaces`）→ `Invalidate`（`shard_leases`），与写回事务一致（REL-069、ARCH-079）；服务身份的服务级授权声明（用户裁决 5）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：排空只表示不再接受新放置——删除排空通知期、`drain_started_at` 与排空归档，`DRAINING` 可 `uncordon` 或直接 decommission（ADR-0018 补充 0.3.9 §1）；`ClusterRegistry.LockForBinding` 与统一加锁顺序 `clusters` → `shards` → `shard_leases`（ARCH-064）；`UpdateCluster`/`UpdateShard` 拆出 `UpdateClusterProviderConfig`/`UpdateShardEntry`、`ListClusterSummaries`、`RegistryCredentialService` 按作用域拆分（每个 RPC 一个权限，ARCH-068）；入口与控制台主机的比较前规范化（REL-058）；补齐 `RuntimeEventSink` 参数类型与 `SnapshotStoreRef`（ARCH-066）。
>
> 0.3.8 变更（ADR-0018/0020/0021 补充或新增，用户 2026-10-17 裁决）：排空 RPC 只写 Shard/Cluster 的 `DRAINING` 与通知期，删除 `ShardDrainHandler`（ARCH-053）；`shard_leases` 归 `internal/core/db`，凭据代两列移到 `shards`（ARCH-054）；Shard 入口不得与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`，REL-049）；`providerHints` 键白名单（REL-055 (b)）；`boundTeamIds` 只是调度范围，删除 `IsolationCommitments` 校验（用户裁决删除 `dedicated-cluster`）；复用卷启动守卫只在协调器中执行并区分"分离中"与"卡住"（REL-050）；Provider 能力 `volumeAttachmentObservable` 与残余 R2（REL-057）；`RegistryCredentialService` 各作用域的权限（REL-055 (a)）；`ProviderClient.StopInstance` 删除 `force` 参数（ARCH-059 (7)）。
>
> 0.3.7 变更（ADR-0018/0020 补充 0.3.7，用户 2026-10-16 裁决）：强制退役与排空的管理 RPC 只写 Shard/Cluster 生命周期与工作空间期望状态，排空经回调接口 `ShardDrainHandler`（ARCH-043/045）；协调所有权对已 `DECOMMISSIONED` 的 Shard 改归 `global_lease` 持有者；`UpdateShard` 的入口字段与 `gatewayMode` 归 `cluster.trust.manage` 并加 `SHARD_IN_USE` 守卫（REL-038）；凭据代在回执后提升（REL-041）；`last_known_epoch` 上界（REL-047）；复用卷的启动一律确认旧实例消失且卷未挂载（REL-039）；删除 `dedicated-nodes` 映射行，`providerExtensions` 键白名单（PR-032/REL-043）；快照辅助 Job 的镜像来源与配置注释更正（ARCH-050、REL-046）；`idekube_runtime_unowned_objects` 标签改为 `shard_id`（ARCH-049）；长期流保活（ARCH-046）。
>
> 0.3.6 变更（ADR-0018 补充 0.3.6，用户 2026-10-15 裁决）：
> - `shard_leases` 的续约与获取分为两条语句，`epoch = GREATEST(epoch, lastKnownEpoch) + 1`，`local_term` 取本地 Lease 的 `leaseTransitions`，备用关闭时也运行单副本本地选主，controller 退出时释放租约（REL-005、REL-027 A）。
> - supervisor 镜像默认跟随 Agent 发布版本，`provider_config.supervisorImage` 只作可选覆盖；Agent ↔ Supervisor 兼容窗口；`ConfigDrift` 只比较 Agent 本地持有的作用域与 Provider 类型；`provider_config` 带版本（ARCH-022、REL-030）。
> - 快照辅助实例与 Supervisor 一样主动连接 Agent 并 `Register`（ARCH-021 一致性清理；协议细节待 OQ-055）。
> - 无主对象由各 Shard 的 Resync 发现（ARCH-025）；Cluster 强制退役（FR-RT-016）；Shard 强制退役要求失联超过阈值（REL-026）。
> - Agent 部署：Helm 优雅期与 PDB；凭据轮换协议；Agent Pod 入站策略（REL-022、REL-029、REL-036）；禁止 `gracePeriodSeconds=0` 的强制删除，节点分区下以卷挂载状态守卫启动（REL-025）。
> - 待 Supervisor 身份复核（OQ-055）：Agent readiness 语义与 Supervisor 定位活跃 Agent 的方式、Register 洪泛与 TokenReview 缓存、kube-apiserver 不可达时的 Agent 行为、Agent CA 轮换。
>
> 0.3.5 变更（ADR-0019，用户 2026-10-10 裁决）：快照辅助实例并入 supervisor——辅助 Job 使用 Cluster 级 Provider 配置中的 supervisor 镜像、运行 `idekube-supervisor snapshot`，删除 Agent 配置中独立的快照辅助镜像项（只保留 `snapshot.concurrency`）；supervisor 拷进容器后保持原名 `/.idekube/bin/idekube-supervisor`。协议、身份流程与 `runtime/interfaces.md` 不变。
>
> 0.3.4 变更（ADR-0018，用户 2026-10-10 裁决 OQ-041/042/043）：
> - Shard 成为 Cluster 的统一分区单元：每个 Shard 有一个 Provider 作用域（K8s 为一个 namespace）、一组 Agent（1 活跃 + 可关闭的备用，Shard 内本地选主）和一个 Gateway。
> - `cluster_leases`、`agent_leases` 合并为带 epoch 的 `shard_leases`。
> - Agent 凭据按 Shard 签发。
> - 对账与删除按 Shard 限定（INV-RT-010）。
> - Cluster 健康改为派生视图。
> - K8s Provider 不再按 Team 建 namespace：同一 Shard 的工作空间共用该 Shard 的 namespace，按 Team 标签隔离（弱隔离）。
> - Agent 的集群级权限下限随 Supervisor 身份设计一并复核（OQ-044，deferred）。
>
> 0.3.2 变更：依用户 2026-10-10 对 OQ-032 的裁决，实例身份引导改为 Provider 提供的实例身份证明——Kubernetes 下为 kubelet 投射的 ServiceAccount token，Agent 以 TokenReview 校验（ADR-0016），不再核对 Pod IP；Agent 长期凭据存于 K8s Secret 经用户确认。
>
> 0.3.1 变更：依用户裁决（“不随意保存 secret”）明确机密落地规则（NFR-SEC-010）：机密环境变量与实例 token 不写入任何 K8s Secret，镜像拉取 Secret 是唯一例外；Supervisor 不再以文件挂载预置凭据，实例身份引导见 §5.3 与 OQ-032；快照辅助 Pod 不持有对象存储凭据；镜像改为 `ghcr.io/idekube-project/<image>`。
>
> 0.3.0 变更：新增 Shard 实体（每个 Cluster ≥ 1 个，`gatewayMode` 从 Cluster 移到 Shard，ADR-0011）；孤儿卷不再由 runtime 处置，改为上报给 storage 的定期 GC（FR-STO-008）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| `runtime.provider.v1` 接口定义与一致性测试 | 决定何时创建/停止实例（workspace Reconciler） |
| Cluster 实体（管理生命周期、Cluster 级 Provider 配置、派生健康）与 Cluster 管理 API | 选择哪个 (Cluster, Shard)（workspace Scheduler；runtime 只提供数据） |
| **Shard 实体**：`shards` 表、SM-Shard、Provider 作用域、Agent 上报字段、Shard 管理 API；创建时请求签发 Agent 注册令牌（0.6.3 删除 Gateway 服务凭据，ADR-0035）；记录 `gatewayLastSeenAt`；Shard CA bundle 的只追加维护与 `ResetShardWorkloadCA`（0.6.3） | Gateway 进程与路由下发（gateway 子系统）；DNS 记录（A-011）；Shard namespace 的创建（部署方） |
| `shard_leases` 的使用（Agent 主与协调者、epoch；0.3.8 起表与语句归 `internal/core/db`，runtime 是唯一调用方）、按 Shard 的 Agent 凭据代与注册令牌 | 凭据的签发与存储（identity）；租约表与写回谓词（`internal/core/db`） |
| 按 Shard 对账：孤儿实例的宽限删除（INV-RT-002）与所有权规则（INV-RT-010）；孤儿卷**只检测并上报**（`runtime.orphan.detected{kind=volume}`）；无主对象只登记 | 孤儿卷的分类、宽限与删除决策（storage，FR-STO-008） |
| 控制面侧 `RuntimeAgentService`（Agent 连接终结点、命令/事件流、epoch 校验）；Agent 侧的 `GatewayService` 中继与撤销推送（0.6.3，ADR-0035） | 路由转发（gateway；0.6.1 起 Gateway 与 Shard 同集群直连，runtime 不提供隧道，ADR-0031） |
| `idekube-agent` 进程：Provider 宿主、Shard 内本地选主、Supervisor 客户端、Shard 工作负载 CA 与证书签发（`WorkloadIdentityService`，主备都提供，0.6.0）、快照数据面执行 | 快照元数据与保留策略（storage） |
| Kubernetes Provider：在 Shard namespace 内编排 Pod/PVC/NetworkPolicy/实例 Secret，以原生 sidecar 运行 Supervisor，离线校验工作负载证据（`VerifyWorkloadAttestation`，0.6.0），执行本地选主 Lease | 镜像构建（NG-002）；ServiceAccount `idk-workload` 的创建（部署方的 Helm chart） |
| `idekube-supervisor`（工作空间 Pod 中的原生 sidecar，0.5.0）：**工作空间入口代理**（0.6.0，ADR-0029：`:22998` 的入口、loopback 转发、会话守卫与最长连接时长；0.6.3：`:22998` 为 mTLS，只接受本 Shard Gateway 证书，保留 Agent 推送的撤销条目，ADR-0035）、仓库克隆（内容初始化）、RUNNING 快照与数据备份、带外文件管理（P1）、端口发现、主服务健康观察、任务脚本投递与日志、`authorized_keys` 与 SSH host key 维护 | IDE、SSH 与服务的启动与托管（idekube-container 镜像自身，ADR-0023）；用户身份的认证与授权（Gateway 完成，ADR-0026） |

**宿主进程**：controller（Agent 终结点、Shard 租约、对账）；server（Cluster/Shard 管理 API）；idekube-agent（每个 Shard 一组）；idekube-supervisor。

## 3. 组件结构

```mermaid
flowchart TB
  subgraph controller
    AEP[Agent Endpoint<br/>RuntimeAgentService.Connect<br/>epoch 校验]
    CLUSTERSVC[Cluster/Shard Service<br/>注册/状态/容量/shard_leases]
    PC[ProviderClient<br/>按 shardId 写入对应 Agent 流, 关联响应]
    RESYNC[Resync Coordinator<br/>按 Shard 对账, 全局 ID 查找]
  end
  subgraph agent["idekube-agent (每 Shard 一组: 活跃 + 可选备用)"]
    LE[Local Leader Election<br/>Provider 能力, K8s Lease]
    CONN[Connection Manager<br/>重连/退避/版本协商/epoch]
    HOST[Provider Host<br/>builtin: kubernetes; external: gRPC]
    RELAY[Supervisor Client<br/>mTLS 连接各实例 SupervisorService]
    WID[WorkloadIdentityService<br/>Shard CA · 校验证据 · 签发证书]
    SNAP[Snapshot Executor<br/>辅助 Job/Pod 编排]
    CACHE[Heartbeat Buffer]
  end
  subgraph k8s["Kubernetes Provider (限 Shard namespace)"]
    POD[Instance → Pod]
    PVC[Volume → PVC]
    NP[NetworkPolicy 按 Team 标签]
    SEC[Registry Secret]
    WATCH[Informers → InstanceEvent<br/>namespace + shard-id 过滤]
  end
  subgraph ws[工作空间 Pod]
    SUP["supervisor（原生 sidecar，restricted）：入口代理 :22998 · 管理接口 :22999"]
    MAIN["workspace 主容器（idekube-container 镜像入口 → supervisord：nginx :80、sshd、websocat :2222、IDE 服务）"]
  end
  LE --> CONN & RELAY & TUN
  AEP <--> CONN
  PC --> AEP
  HOST --> k8s
  RELAY -->|Agent 主动连接，mTLS（Shard CA）| SUP
  SUP -->|CSR + 投射 ServiceAccount token| WID
  SUP -->|loopback 转发| MAIN
  SUP -.共享卷 / 网络命名空间 / 平台钩子.- MAIN
```

## 4. 拥有的数据

| 表 | 关键列 | 约束 / 唯一写入者 |
|---|---|---|
| `clusters` | id, name, provider_type, region, labels jsonb, status（管理生命周期：PENDING/ACTIVE/CORDONED/DRAINING/DECOMMISSIONED）, snapshot_store_id, provider_config jsonb（跨 Shard 一致的 Provider 配置）, provider_config_version（单调递增，0.3.6）, bound_team_ids[]（调度范围，0.3.8）, decommissioned_at（0.3.9 删除 drain_started_at） | `UNIQUE(name)`；写入者：API。健康与能力为派生视图，不存储 |
| `shards` | id, cluster_id, name, status（ACTIVE/CORDONED/DRAINING/DECOMMISSIONED）, provider_scope, routing_mode, workspace_domain, path_host（0.6.3 删除 acknowledge_no_browser_isolation，OQ-073）（0.5.0 删除 ssh_host、ssh_port，ARCH-091 C4；0.6.1 删除 gateway_mode、tunnel_host、tunnel_endpoints，ADR-0031）, workload_ca_bundle（0.6.0：Agent 在 `Hello` 中上报的 Shard 工作负载 CA 证书，公开信息，经 `ShardConfig` 下发给 Gateway，ADR-0028；0.6.3：只追加——取 Agent 上报与库内已有的并集，移除只经 `ResetShardWorkloadCA` 或其自动到期，ADR-0035 决策 7）, workload_ca_reset_requested_at、workload_ca_distrust_before（0.6.3：`ResetShardWorkloadCA` 写入）, workload_ca_distrusted_fingerprints（0.6.5：只追加的 distrust 指纹集，`distrust_previous=true` 写入并与 Agent 上报合并；生效信任集 = bundle − distrust 集，ADR-0035 补充 0.6.5）, reconciled_generation（0.6.0：本 Shard 在该数据库世代下完成了完整 Resync，ADR-0030 决策 5）, provider_hints jsonb, gateway_last_seen_at, agent_version, protocol_version, capabilities jsonb, agent_last_seen_at, unreachable_since（0.3.6，持久化的失联起点，REL-031）, applied_provider_config_version（0.3.6）, standby_present, conditions jsonb, cluster_fingerprint（0.3.9 删除 0.3.8 的 drain_started_at、drain_notice_period、drain_pinned_notice_period）, agent_credential_generation、pending_agent_credential_generation（0.3.8 由 `shard_leases` 移来，ARCH-054）, created_at, decommissioned_at, forced_decommission_reason（0.3.7：`ShardLost`/`ClusterLost`，强制退役时写入） | `UNIQUE(cluster_id, name)`；`UNIQUE(cluster_id, provider_scope) WHERE status <> 'DECOMMISSIONED'`（`SCOPE_TAKEN`）；`UNIQUE(workspace_domain) WHERE workspace_domain IS NOT NULL`；`UNIQUE(path_host) WHERE path_host IS NOT NULL`；每 Cluster 非 `DECOMMISSIONED` 行数 ≤ `maxShardsPerCluster` 且 ≥ 1（TX 守卫）；`scopedManagement=false` 的 Provider 每 Cluster 至多 1 行。写入者：管理列由 API 写，Agent 上报列由持流 controller 写 |
| `shard_capacity` | shard_id PK, source（NODE_ALLOCATABLE/SCOPE_QUOTA/INSTANCE_COUNT_ONLY/UNKNOWN）, allocatable_cpu, allocatable_memory_bytes, allocated_cpu, allocated_memory_bytes, running_instances, max_instances, observed_at | 写入者：持流 controller（Agent 上报） |
| `shard_registration_tokens` | id, shard_id, token_hash, expires_at, used_at | 一次性；写入者：API |
| （`shard_leases`） | — | 0.3.8 起归 `internal/core/db`（ADR-0020 补充 0.3.8 §1，ARCH-054）：列 shard_id、agent_instance_id、local_term、holder_id、epoch、expires_at、renewed_at；runtime 只经 `db.ShardLeaseStore` 的获取、续约、释放与置失效语句写入（持流 controller 与强制退役 RPC；0.7.2，已批准的修复：`Release(ctx, shardID, holderID, epoch)` 按 epoch 匹配，`holder_id` 按 controller 副本区分，旧流的清理不会释放同一副本以新 epoch 持有的租约），续约语句不改 epoch，获取语句是唯一递增点（ADR-0018 补充 0.3.6 §1）；凭据代两列移到 `shards` |
| `registry_credentials` | id, scope, owner_ref, registry, username_enc, password_enc | FR-RT-007 |
| `runtime_commands` | id, cluster_id, shard_id, epoch, kind, payload jsonb, idempotency_key, status, created_at, acked_at, result jsonb | 命令日志：审计与换主后的比对（不盲目重放）；**0.6.3（REL-092，INV-OBS-007）**：`payload`/`result` 写入前经生成的脱敏函数清除全部 `x-idekube-secret` 字段（`workspace_secrets`、`pull_credentials`、预签名 URL 等只保留"存在"与版本号）；发送给 Agent 的命令在发送时从加密列解密填入 |

Supervisor **无持久状态**（内容初始化与任务的完成标记写在工作空间的持久卷中，属于工作空间数据，0.5.0）。Agent 的业务状态不持久化（对账时从集群读取）。它持久化的只有两项平台组件凭据：(1) Shard 内的 leader 兑换注册令牌后，以 create-only 方式写入 Shard namespace 的 K8s Secret `idk-agent-credential`，备用只读；(2) Shard 工作负载 CA（0.6.0，ADR-0028）：首次启动的 leader 生成后以 create-only 写入 Secret `idk-shard-ca`（0.6.3：只有控制面下发的 `ShardConfig.workload_ca_bundle` 为空，或管理员执行了 `ResetShardWorkloadCA` 时才生成；已有 bundle 而 Secret 缺失 → 不生成，Shard condition `WorkloadCAMissing`，ADR-0035 决策 7），`issuer` 容器以只读卷挂载，公开的 CA 证书另写入 ConfigMap `idk-shard-ca-bundle`；凭据轮换时由 leader 以 `resourceVersion` 条件更新（0.3.6，ADR-0018 补充 §8）。这属于 NFR-SEC-010 第 (3) 类平台组件凭据，不是工作空间机密（用户 2026-10-10 裁决接受）。

## 5. 功能细节

### 5.1 Agent 连接与协议

- Agent 启动后先参与 Shard 内本地选主（§5.5；备用关闭时也以单副本运行选主）。只有 leader 继续以下流程：`Register`（首次，用该 Shard 的注册令牌）→ 获得 `agentCredential`（长期 token，subjectRef = shardId，可轮换）→ `Connect` 双向流 → `Hello{shardId, agentInstanceId, localTerm, lastKnownEpoch, providerScope, clusterFingerprint, credentialGeneration}` → 控制面以**获取语句**取得 `shard_leases` 并返回 `epoch`（ADR-0018 补充 0.3.6 §1）：
  - 获取：`epoch = GREATEST(epoch, :lastKnownEpoch) + 1`，条件为 (a) 已过期，或 (b) 同一 `agent_instance_id` 且原持有者已停止续约（`renewed_at <= clock_timestamp() − holderStaleAfter`，先按 db spec §4.2 锁定租约行，后一条语句再判定时间），或 (c) `local_term` 更高；且 `credentialGeneration ∈ {agent_credential_generation, pending_agent_credential_generation}`（轮换回执前新旧两代都可获取，回执后只接受新代，§5.4；0.3.7，REL-041；0.3.8 起两列在 `shards`，获取事务先以 `FOR SHARE` 读取该 Shard 行再调用 db 的获取语句，与轮换回执的 `FOR UPDATE` 串行化，ARCH-054）；且该 Shard 非 `DECOMMISSIONED`——这一校验在 runtime 以 `FOR SHARE` 读取的 Shard 行上进行，db 的获取语句不读取 `shards`（0.3.9 澄清，ARCH-064；加锁顺序 `shards` → `shard_leases`，§10）。`lastKnownEpoch > DB epoch` 时告警 `runtime.shard.epoch_regression`；`lastKnownEpoch > DB epoch + runtime.maxEpochRegression` 时拒绝获取（`EPOCH_OUT_OF_RANGE`）并告警（0.3.7，REL-047）。
  - 续约：每 `controllerRenewInterval`，且只在 `agentLivenessTimeout` 内收到过该 Agent 的心跳或 ping 应答时执行；不改 epoch；0 行即失去租约，于 `shardLeaseTTL − shardLeaseMargin` 内关闭流。
  - `local_term` = 本地 Lease 的 `leaseTransitions`（`holderIdentity = agent_instance_id`）。
- 流上消息：
  - 控制面 → Agent：`Command{id, epoch, kind, payload, deadline}`。
  - Agent → 控制面：`Ack{commandId}`、`Event{epoch, InstanceEvent|VolumeEvent|SnapshotEvent}`、`Heartbeat{capacity, health, standbyPresent}`、`SupervisorReport{instanceId, ...}`（0.6.0 更正名称，ARCH-091 C8）。
- epoch fencing（INV-RT-009）：Agent 拒收 `epoch` 低于已知值的命令（`STALE_EPOCH`），控制面丢弃低 epoch 的事件；`deadline` 已过的命令直接丢弃。
- 版本协商：`protocolVersion` 主版本必须相同，次版本取交集特性。不兼容 → 该 Shard condition `IncompatibleAgent`，拒绝命令。能力位 `shardScopedOwnership`、`epochFencing` 进入协商；Cluster 有多个非 `DECOMMISSIONED` Shard 时，拒绝缺少这些能力的 Agent。
- 配置一致性：Agent 校验 `ShardConfig.providerScope` 与 Provider 类型是否与本地配置（K8s：Agent 配置的 namespace 与 `provider.type`）一致，不一致 → Shard condition `ConfigDrift`，Agent 拒绝服务。Cluster 级 Provider 配置不做摘要比较（0.3.6，ARCH-022）：控制面按 `provider_config_version` 经 `UpdateConfig` 逐个 Shard 下发，Agent 应用后在 `Heartbeat` 中上报 `appliedProviderConfigVersion`；重连的 Agent 收到当前配置。
- 重连：指数退避 1 s → 30 s。同一 `agent_instance_id` 改连其他 controller 时，经获取条件 (b) 快速重新获取（只换 holder，epoch 加 1，Supervisor 不迁移）。
- 存活检测：gRPC keepalive（默认 `time=10s`、`timeout=5s` [Assumption]）加应用层 ping；超过 `agentLivenessTimeout` 未收到应答即停止续约，节点掉电时新 Agent 最迟在 `agentLivenessTimeout + shardLeaseTTL` 后取得租约。
- 控制面丢弃低 epoch 的事件，以及 `instanceId` 不等于该工作空间 `currentInstanceId` 的实例事件。重连后控制面先发 `Resync`，Agent 回本 Shard 的全量 `ListInstances/ListVolumes`。换主后不盲目重放 `runtime_commands`，在 Resync 之后由 reconcile 重新推导。
- 命令传递语义：at-least-once；Agent 以 `idempotencyKey` 去重（内存 LRU + Provider 自身幂等）。
- 心跳：Agent 每 15 s 一次；控制面 60 s 未收到 → 该 Shard 的 Agent 连通性为 `UNREACHABLE`。时序预算见 ADR-0018 §5（均为 A-012 可校准项）。
- Shard 配置下发：`RegisterResponse.config` 与 `UpdateConfig` 命令携带本 Shard 的 `ShardConfig`（作用域、Cluster 级 Provider 配置、工作负载 CA bundle、epoch）。0.6.1 起 Agent 不建立任何隧道（ADR-0031）。
- 切换后的 Supervisor 重连（0.6.0，ADR-0028 决策 5，取代 0.5.0 的"从 informer 缓存读取 `idk-sup-*`"）：新 leader 以自己的 Shard CA 证书，按 Pod informer 中的实例与 Pod IP 逐个 mTLS 连接 Supervisor 的 `WatchStatus`（校验对端证书的实例标识），并发上限 `agent.supervisorConnectConcurrency`、全抖动退避；**不读取任何每实例 Secret**，不经 kube-apiserver 校验身份，不存在 0.4.0 的 Register 洪泛。**0.6.3（ADR-0035 决策 5，取代 `idk-epoch`/`STALE_EPOCH`）**：Supervisor 每个实例只保留一个 Agent 会话（新会话建立即关闭旧会话，旧会话上的调用返回 `SESSION_SUPERSEDED`），不比较、不保存 epoch；leader 在本地 Lease 的 `renewDeadline` 内续约失败或失去控制面租约时立即停止全部 Supervisor 调用与中继（自我隔离）。
- 工作负载身份（0.6.0，ADR-0028 决策 1~4）：主备 Agent 都在 `:22990` 提供 `WorkloadIdentityService`（K8s：Service `idk-agent` 选择本 Shard 的全部 Agent Pod），以 Shard CA 签发 sidecar、快照辅助实例与（0.6.3）Gateway 的证书；证据由 `RuntimeProvider.VerifyWorkloadAttestation` 离线校验；Agent 在 `Hello.workload_ca_bundle` 中上报 CA 证书。**0.6.3（ADR-0035 决策 6）**：签发由 Agent Pod 中独立的 `issuer` 容器（`idekube-agent issuer`）执行——只挂载 `idk-shard-ca`，不挂载 ServiceAccount token、不持有 Agent 凭据；证据校验经 Pod 内 Unix 套接字调用 `agent` 容器；`:22990` 请求 ≤ 16 KiB、证据 ≤ 8 KiB、按来源 Pod IP 限流、先验签再解析。
- **`GatewayService` 中继**（0.6.3，ADR-0035 决策 1）：leader 在 `:22991`（Service `idk-agent-relay`）提供 `idekube.gateway.v1.GatewayService`，只接受本 Shard Gateway 证书；对每个调用以 Agent 凭据向控制面发起同名调用并原样转发（续传标记不透明、`ReportAuditEvents` 的确认只来自 server、`replica_id` 原样传递）；备用返回 `UNAVAILABLE/NOT_LEADER`。
- **撤销推送**（0.6.3，ADR-0035 决策 4）：leader 以 Agent 凭据订阅一份 `WatchRevocations`，按种类选择受影响实例（`workspace` → 该工作空间；`team`/`user_team` → Pod 标签 `idekube.io/team-id`；`session`/`user`/`pat` → 全部实例），每个 Supervisor 按 `agent.revocationPush.batchWindow` 合批调用 `SupervisorService.ApplyRevocations`，并发上限 `agent.revocationPush.concurrency`；与 Supervisor 建立会话时先补推保留期内全部条目；指标 `idekube_runtime_revocation_push_lag_seconds`。
- 隧道 token：0.6.1 随 tunnel 模式删除（ADR-0031）。

### 5.2 Kubernetes Provider 映射

| 抽象 | K8s 对象 | 说明 |
|---|---|---|
| Shard 作用域 | 一个 `Namespace`（名称 = `providerScope`），**由部署方预先创建**，Agent 不创建、不修改、不打标签 | Agent 默认部署在同一 namespace（OQ-046）。namespace 级对象：默认拒绝的 `NetworkPolicy`（0.6.0 按端口限定，ADR-0029 决策 2：工作空间 Pod 只允许本 Shard Gateway 到 TCP `22998`（0.6.3 起 mTLS）、本 Shard Agent 到 TCP `22999`（0.6.1 删除 Agent 到 `22998`，ADR-0031），放行来源同时用 namespaceSelector 与 podSelector；主容器的任何端口都不放行；工作空间之间互访一律拒绝，C-010；Agent 每 `runtime.networkPolicyProbeInterval` 以探针 Pod 验证策略生效，未生效 → Shard condition `NetworkPolicyNotEnforced`、Scheduler 不再放置、告警）；Agent Pod 的入站策略只向工作空间 Pod 与本 Shard Gateway Pod 放行证书签发端口 `22990`（0.6.0 更正方向，REL-090；只接受 CSR 与工作负载证据，按来源限流），只向本 Shard Gateway Pod 放行中继端口 `22991`（0.6.3）；Gateway Pod 部署在本 Shard namespace（ServiceAccount `idk-gateway`，无 RoleBinding，标签 `idekube.io/component=gateway`，0.6.3），指标与健康端口只对监控 namespace 放行，生产构建无 debug/pprof 端点（0.3.6，REL-036）；按 Team 生成的出站 `NetworkPolicy`（以 `idekube.io/team-id` 选择，按 Team 策略允许 DNS + 互联网 / 拒绝 / 白名单）；`LimitRange`；可选 `ResourceQuota`（按 Shard，OQ-049） |
| 所有权标签 | 所有 Provider 创建的对象 | `idekube.io/managed-by=idekube-agent`、`idekube.io/cluster-id`、`idekube.io/shard-id`，再加 `instance-id`/`volume-id`/`snapshot-id` 中适用的一个（INV-RT-010）；透传标签剥离 `idekube.io/` 前缀（INV-RT-011） |
| Instance | `Pod idk-ws-<instanceId>`（0.5.0，ADR-0024 决策 1） | 标签 `idekube.io/workspace-id`、`idekube.io/instance-id`、`idekube.io/team-id`、`idekube.io/owner-id`、`idekube.io/shard-id`；`restartPolicy: Never`；`terminationGracePeriodSeconds` = 停止优雅期；`serviceAccountName: idk-workload`（部署方创建，无任何 RoleBinding）且 `automountServiceAccountToken: false`；`initContainers[supervisor]`（`restartPolicy: Always`，原生 sidecar，`startupProbe`（取得证书且入口就绪），`livenessProbe`（0.6.3，REL-098：`httpGet :22997/livez`，只检查代理循环与会话守卫的心跳，`periodSeconds: 10`、`failureThreshold: 3`，不依赖 Agent 与证书），PSS `restricted`：`runAsNonRoot`、`runAsUser` = 模板 `userUID`、`readOnlyRootFilesystem`、`capabilities: drop ALL`、`allowPrivilegeEscalation: false`；资源 requests 50m/64Mi、limits 1/256Mi [Assumption，A-012]，计入 Pod 但不计入用户的 WorkspaceClass；只有它挂载投射卷 `serviceAccountToken{audience: idekube-workload:<shardId>, expirationSeconds: 3600}` 与 sidecar 专属的 `emptyDir{medium: Memory}` `idk-sup-run`）；`containers[workspace]`（模板版本的镜像，按 digest；**不设置 `command`/`args`**，保留镜像入口；PSS `baseline`：`runAsUser: 0`、`allowPrivilegeEscalation: true`、`capabilities: drop ALL, add [CHOWN, DAC_OVERRIDE, FOWNER, FSETID, KILL, SETGID, SETUID, SETPCAP, NET_BIND_SERVICE, SYS_CHROOT, AUDIT_WRITE]`、`seccompProfile RuntimeDefault`、`privileged: false`；`hostUsers: false` 视 `userNamespaces` 配置，OQ-071；存活探针 TCP `:80`）；Shard namespace 的 PSS 标签 `enforce=baseline`；创建前校验所挂 PVC 的 `team-id`/`workspace-id` 与请求一致（INV-RT-011） |
| 工作负载身份（0.6.0，ADR-0028，取代 0.5.0 的每实例身份 Secret） | sidecar 的投射 ServiceAccount token（证据）+ sidecar 内存生成的私钥 + Agent 以 Shard CA 签发的 24 h 证书（SAN URI `spiffe://idekube/shard/<shardId>/instance/<instanceId>`，SAN DNS `<instanceId>.instance.<shardId>.idekube.internal`），私钥与证书只在 `idk-sup-run`；Shard CA 私钥在 Secret `idk-shard-ca`，公开证书在 ConfigMap `idk-shard-ca-bundle`（挂载到 sidecar） | Agent 与 Gateway 以 Shard CA 校验对端证书的实例标识（INV-RT-008）；`VerifyWorkloadAttestation`：JWKS 离线验签（经集群默认的 issuer discovery 绑定读取 `/openid/v1/jwks`，或部署方提供的静态 JWKS）、`aud`、namespace、ServiceAccount 名称、Pod 名称与 UID 在 informer 中存在且未删除、带本 Shard 的所有权标签；不调用 TokenReview，不创建任何每实例身份 Secret |
| Supervisor sidecar | `initContainers[supervisor]` 使用该 Agent 发布版本对应的 `idekube-supervisor` 镜像（`provider_config.supervisorImage` 只作可选覆盖），命令 `idekube-supervisor run`；端口 `22999`（Agent 管理接口，mTLS）、`22998`（工作空间入口，0.6.3 起 mTLS：只接受本 Shard Gateway 证书，ADR-0035；带外文件管理也经此入口）与 `22997`（只供 kubelet 的 `livenessProbe`，0.6.3） | 不再拷入工作空间容器，不再替换镜像入口（ADR-0023 C1；A-007 已被取代） |
| Volume | `PersistentVolumeClaim idk-vol-<volumeId>`（CSI 驱动支持时为 `ReadWriteOncePod`，否则 `ReadWriteOnce` [Assumption，ADR-0018 §3]；StorageClass 来自 Cluster 级 Provider 配置），标签 `idekube.io/volume-id`、`idekube.io/workspace-id`、`idekube.io/team-id`、`idekube.io/owner-id`（0.6.0，供收养并重建，ADR-0030 决策 8）、`idekube.io/shard-id` | 挂载到模板的 `persistentDir`（idekube-container 为 `/home/idekube`，0.5.0），主容器与 sidecar 同路径；`fsGroup` = 模板 `userUID`、`fsGroupChangePolicy: OnRootMismatch`；标签用于所有权判定与孤儿卷分类（FR-STO-008） |
| 实例地址 | Pod IP + sidecar 的 `22998`（工作空间入口）与 `22999`（管理接口） | 不创建 Service（减少对象）；Gateway 在同一集群内直连 Pod IP 的 `22998`（0.6.0，ADR-0029：不再直达主容器；0.6.1 删除 tunnel 模式，ADR-0031）；Agent 经 Pod IP 连接 `22999` |
| 镜像凭据 | `Secret type kubernetes.io/dockerconfigjson idk-pull-<instanceId>`，`ownerReferences` 指向 Pod（随 Pod 回收） | 平台/Team/用户凭据合并（NFR-SEC-010 (2)）；名称由 instanceId 推导，Pod 只引用自己的拉取 Secret（INV-RT-011） |
| 工作空间机密（0.5.0，ADR-0024 决策 5；0.6.0 修订） | Secret `idk-ws-<instanceId>`：键 `env`（secret 环境变量文件）、`git-credentials`、`access-token`（容器访问令牌；0.6.3 起由 Agent 在创建 Secret 时随机生成，不来自控制面，只用于 Supervisor → nginx，ADR-0035 决策 3）、`ssh-host-key`（0.6.0，该工作空间的 SSH host key 私钥）；**先创建 Pod，再创建 Secret，Secret 在创建请求中即带指向 Pod 的 `ownerReferences`**（ADR-0024 补充 0.6.0 §5）；主容器以 tmpfs 卷挂载 `/run/idekube/secrets`（`env`、`git-credentials`），并以 `secretKeyRef` 注入 `IDEKUBE_ACCESS_TOKEN` 与需要进入进程环境的 secret 变量；sidecar 只投射 `git-credentials`、`access-token` 与 `ssh-host-key` | Pod spec 中只出现引用；不写入 ConfigMap、持久卷、日志与事件（NFR-SEC-010 (1)，INV-RT-007/INV-OBS-007）；git 凭据在到期前由 Agent 更新该 Secret；实例终态时 Agent 立即删除两类实例 Secret；0.5.0 的 `workspace-token` 删除（ADR-0028 决策 7） |
| 平台钩子与共享目录（0.5.0，ADR-0024 决策 4；0.6.0 修订） | ConfigMap `idk-workspace-hook-<agentVersion>`（0.6.0 版本化，ARCH-097：Pod 引用与其 sidecar 同版本的钩子，不再被引用的旧版本由 Agent 在 Resync 时删除）以子路径挂载为主容器的 `/etc/idekube/startup.bash/90-idekube-platform.sh`（0755）；`emptyDir{medium: Memory}` `idk-run` 挂载到两个容器的 `/run/idekube`；sidecar 另有只挂载到它的 `idk-sup-run`；模板要求时 `/dev/shm` 为 `emptyDir{medium: Memory, sizeLimit}` | 钩子在镜像契约 C4 的时点运行：配置系统级只读 git 凭据助手 `git-credential-idekube`（只实现 `get`，0.6.0）、登录 shell 的环境变量文件、安装 sidecar 写入 `idk-run` 的 SSH host key（`/etc/ssh/idekube_host_key` 与 `sshd_config.d/90-idekube.conf`，0.6.0）、写 `home-ready` 标记、启动任务执行器（不阻塞 supervisord）；工作空间设置要求时，为本次启动设置 `IDEKUBE_INIT_HOME=1`（一次性，ADR-0023 补充 0.6.0 §4） |
| 镜像契约环境变量（0.5.0，ADR-0023 决策 2） | 主容器 `env`：`IDEKUBE_USER_UID`（模板参数 `userUID`）、`IDEKUBE_PREFERED_SHELL`（参数 `shell`）、`IDEKUBE_AUTHORIZED_KEYS`（owner 公钥 base64，公开信息）、`IDEKUBE_ACCESS_TOKEN`（`secretKeyRef`）、模板与解析出的非机密环境变量 | 默认不设置 `IDEKUBE_INIT_HOME`（避免每次启动用 `/etc/skel` 覆盖用户文件；只在用户选择一次性重新初始化时设置，0.6.0）；契约扩展 C12 落地后设置 `IDEKUBE_BIND_ADDRESS=127.0.0.1`（OQ-080）；不设置 `I_AM_INIT_CONTAINER`、不挂载 `/rootfs`（持久根文件系统模式不受支持，OQ-070） |
| WorkspaceClass | `resources.requests/limits`；`providerExtensions["kubernetes.nodeSelector"]`、`tolerations`、`runtimeClassName`、`priorityClassName`（0.3.6 由 `providerHints` 改名；0.3.7：这四个键即 K8s Provider 声明的 `provider_extension_keys` 白名单，其余键在 class 写入时被拒；它们只表达放置偏好，不改变 `restricted` 安全上下文）；`extendedResources` → `limits["nvidia.com/gpu"]` | FR-RT-010 |
| 实例观察 | Pod Informer（限本 namespace，标签选择 `shard-id=本 Shard`）→ `InstanceEvent{phase, reason}`；判定 `InstanceLost`、卷是否仍被挂载前的"直读"一律为一致性读（不经 informer 缓存，`resourceVersion` 留空，REL-025）；能力 `volumeAttachmentObservable`（0.3.8，REL-057）：卷为 `ReadWriteOncePod`，或 Cluster 级 Provider 配置声明所用 StorageClass 的 CSI 驱动需要 attach 时为 true，否则为 false（`VolumeAttachment` 恒不存在，挂载状态不可观察）；`Waiting.Reason=ErrImagePull/ImagePullBackOff` → `FAILED(ImagePullFailed)`；`Failed/Succeeded` → `STOPPED/FAILED`；Pod `Ready=False` 且 reason 为节点失联 → `Unreachable` | FR-RT-008；不依赖 Node 读权限 |
| 快照执行 | `Job idk-snap-<snapshotId>`：使用该 Agent 发布版本对应的 supervisor 镜像（`provider_config.supervisorImage` 只作可选覆盖），运行 `idekube-supervisor snapshot`（快照辅助实例，ADR-0019）；挂载 PVC（RWO/RWOP 要求 Pod 已停止；RUNNING 快照由工作空间 Pod 的 sidecar 执行），带所有权标签；**0.6.0（REL-078，ADR-0024 补充 0.6.0 §2）**：容器以 root 运行，只加 `DAC_OVERRIDE`、`CHOWN`、`FOWNER`、`FSETID`（PSS `baseline` 允许的集合），`allowPrivilegeEscalation: false`、`readOnlyRootFilesystem`，能读取任何属主的文件，恢复时保留属主与权限位；打包不跟随符号链接 | 辅助实例与 sidecar 一样以投射 ServiceAccount token 取得 Shard CA 证书（SAN 中为 `snapshotId`，0.6.0）；Agent 以 mTLS 连接辅助实例后经 `Snapshot`/`Restore` 推送短期预签名上传/下载 URL（仅内存）；Store 不支持预签名时数据流经 Agent 上传（FR-STO-002, NFR-SEC-010） |
| 本地选主（§5.5） | `coordination.k8s.io/v1 Lease idk-agent-leader`（Shard namespace 内） | Role 可授权；leaseDuration 默认 15 s、renewDeadline 10 s [Assumption，A-012] |
| 容量 | （0.6.3 删除只读 nodes 选项：Agent 无任何集群级权限，ADR-0035 决策 6）namespace 有 ResourceQuota → `SCOPE_QUOTA`；否则 → `INSTANCE_COUNT_ONLY` | ADR-0018 §9 |

**Agent 所需 RBAC**（NFR-SEC-011；0.6.0 按 ADR-0028 决策 6 改写，如实表述 RBAC 的限制；0.6.3 按所有者裁决"Agent 只有 namespace 内的权限"，ADR-0035 决策 6）：
- Shard namespace 内的 **Role**：pods（create/get/list/watch/delete）、`pods/log`（get，启动日志 FR-WS-020）、persistentvolumeclaims（create/get/list/watch/delete）、**secrets：`create`、`delete`**（K8s RBAC 不能以名称前缀限定这两个动词，只用于 `idk-pull-*`、`idk-ws-*`，对象范围依赖 namespace 由平台独占，NFR-ISO-003）**与 `get`、`update` 限 `resourceNames: [idk-agent-credential, idk-shard-ca]`；不授予 Secret 的 `list`/`watch`，也不授予对其他 Secret 的 `get`**；configmaps（create/get/update/delete，用于 `idk-workspace-hook-<agentVersion>` 与 `idk-shard-ca-bundle`）、networkpolicies、jobs、events（read）、`coordination.k8s.io/leases`（`idk-agent-leader`）。不需要 serviceaccounts 的任何权限，不创建任何 RoleBinding。
- **集群级**：**无**（不生成任何 ClusterRole/ClusterRoleBinding；0.6.3 删除可选的只读 nodes）；明确不授予 `pods/exec`、`pods/attach`、`nodes/proxy`、`impersonate`、RBAC 写、CSR、`tokenreviews`、`serviceaccounts/token`；投射 token 离线校验所需的 `/.well-known/openid-configuration` 与 `/openid/v1/jwks` 由集群默认的 `system:service-account-issuer-discovery` 绑定（授予 `system:serviceaccounts`）覆盖，不新增授权；集群移除了该绑定时以 `providerConfig.kubernetes.workloadIdentity.jwks` 提供静态公钥。
- **Agent Pod 的两个容器**（0.6.3，ADR-0035 决策 6）：`agent`（挂载投射 ServiceAccount token 与 Agent 凭据，不挂载 CA 私钥）与 `issuer`（只读挂载 `idk-shard-ca`，不挂载 ServiceAccount token，Pod 级 `automountServiceAccountToken: false`）；Helm 提供 `agent.affinity`/`agent.tolerations`，建议把 Agent 与 Gateway 调度到不运行工作空间 Pod 的节点，`admin preflight --shard` 在同节点时告警。
- Agent **不**需要 namespaces 的任何权限。
- Helm Chart 生成上述 Role 与绑定（0.6.3：不生成任何 ClusterRole），创建 ServiceAccount `idk-workload` 与 `idk-gateway`（均无绑定），并在安装时自检（0.7.2：Agent 没有 SubjectAccessReview 权限，"检查其他主体的权限"改由安装者以自己的 kubeconfig 运行 Go 子命令 `idekube-agent preflight`（0.7.3 decided，OQ-101，所有者 2026-10-31 批准，ADR-0019 补充 0.7.2/0.7.3），不新增镜像；发布流水线 T-OPS-03 为它提供 linux/darwin（amd64/arm64）二进制，在此之前安装文档写明以 `docker run` 挂载 kubeconfig 运行，并写明限制：依赖外部认证插件（`exec`）的 kubeconfig（如 EKS、GKE）在容器中不可用；以下 `kubectl auth can-i --list` 的核对内容由该子命令以 SubjectAccessReview 执行）：用 `kubectl auth can-i --list`（Shard namespace 与 `--all-namespaces` 各一次）核对清单（含"Agent 不能 list secrets"、"Agent 在其他 namespace 与集群级无任何权限"）；核对"除 Agent 外无人能在该 namespace create pods、get/list secrets、exec"这一平台独占前提（NFR-ISO-003）、namespace 的 PSS 标签为 `baseline`、issuer discovery 可读；etcd 的 Secret 静态加密在集群内通常无法确认，输出 `Unknown` 并要求部署方声明 `security.etcdEncryptionAttested: true`，未声明时告警（A-017）；首次 NetworkPolicy 生效探测。

### 5.3 Supervisor sidecar 行为（0.5.0 改写，ADR-0024；0.6.0 按 ADR-0028/0029 与 ADR-0024 补充 0.6.0 修订）

```
supervisor run（原生 sidecar；先于主容器启动，晚于主容器终止）:
  1. 工作负载身份（ADR-0028）：idk-sup-run 中有未过半期的密钥与证书 → 直接使用；否则在内存生成私钥与 CSR，
     以 idk-shard-ca-bundle 校验 Agent，调用 WorkloadIdentityService.IssueCertificate{csr, 投射 ServiceAccount token}，
     证书写入 idk-sup-run（0600）；过半期（±10% 抖动）后以当时的投射 token 续签，失败按全抖动退避重试直到过期
  2. 在 :22999 以该证书提供 mTLS 服务（SupervisorService），只接受链到 Shard CA 的 Agent 客户端证书；
     每个实例只保留一个 Agent 会话：新会话建立即关闭旧会话，旧会话上的调用 → SESSION_SUPERSEDED（0.6.3，不比较、不保存 epoch，ADR-0035 决策 5）
  3. 在 :22998 以同一证书提供工作空间入口（ADR-0029；0.6.3 起 mTLS：只接受链到 Shard CA 且 SAN 为本 Shard Gateway 的客户端证书，ADR-0035 决策 3）；
     按 X-IDK-Target 经 loopback 转发：ide → 127.0.0.1:80（注入 X-Idekube-Container-Access-Token；/ssh → 404）、
     port:<n> / tunnel:<n> → 127.0.0.1:<n>（n 不在保留端口集合内）、ssh → 127.0.0.1:2222、files → 文件处理器（P1）；
     登记长连接的会话键 X-IDK-Session（先与保留的撤销条目比对，命中 → 401），施加 maxConnectionLifetime + [0, +10%] 抖动；
     ApplyRevocations（:22999，Agent leader 推送，0.6.3）→ 在内存中保留条目到 issuedBefore + auth.workspaceTokenTTL，关闭会话键匹配且 iat < issuedBefore 的连接；
     :22997/livez 只报告代理循环与会话守卫心跳（livenessProbe，0.6.3）；RUNNING 快照在子进程中执行（GOMEMLIMIT、nice 10、分片缓冲有界，ADR-0029 补充 0.6.3；0.6.5：不依赖"OOM 只杀子进程"，按内存预算与 OOM 后退让，ADR-0029 补充 0.6.5）
  4. 把 ssh-host-key 写入 /run/idekube/ssh/（0600），写入任务执行器脚本 /run/idekube/bin/task-runner；startupProbe 通过 → 主容器启动
  5. Agent 连接后建立 WatchStatus 流（Agent 发起；断开后由 Agent 退避重连）
  6. 内容初始化（Agent 调用 InitContent{source, workingDir, contentInitialized}）:
       - contentInitialized=true（content_initialized_at 已写入）: 跳过
       - source=REPOSITORY: 等待 /run/idekube/state/home-ready（平台钩子在镜像完成 /etc/skel 初始化后写入）→
         以 userUID 在 <persistentDir>/.idekube/tmp/clone-<instanceId> 克隆并检出 ref（git 凭据：sidecar 投射的 git-credentials）→
         原子改名为 workingDir（目标已存在且不是平台上次失败的残留 → 不覆盖，报告 ContentInitConflict）→
         写 <persistentDir>/.idekube/state/content-initialized → Status{contentReady}
       - source=SNAPSHOT 或 RESTORING: 已由 RestoreVolume 完成, 校验 marker 文件 → contentReady
       - source=EMPTY 或 NONE: 创建 workingDir（若缺）→ contentReady
  7. GetRepoConfig: 读取 <workingDir>/.idekube.yaml（只接受普通文件、≤ 256 KiB）原文返回（控制面校验、与模板合并后经 ApplyTasks 下发）
  8. ApplyTasks: 写 /run/idekube/tasks/<nn>-<name>.{init,command}.sh；主容器中的任务执行器（以 idekube 运行）依次执行 init（完成标记在
     <persistentDir>/.idekube/state/tasks/，每个工作空间只成功执行一次）后在后台运行 command；状态写 .status，日志写 /run/idekube/logs/
  9. 循环（经 WatchStatus 上报变化）: 主服务健康（每 5 s GET http://127.0.0.1:80/health，取模板 mainService 的 healthy，并记录其 services{port} 作为保留端口）、
     端口扫描（/proc/net/tcp 与 tcp6，5 s，含只监听 loopback 的端口；排除保留端口，INV-WS-016）、任务状态与日志尾部、入口与证书状态
  10. UpdateAuthorizedKeys: 以 userUID 原子改写 ~/.ssh/authorized_keys（0600）
  11. Snapshot{presigned parts}（RUNNING）: sync → tar（排除 excludePaths，不跟随符号链接）→ zstd → 分片上传；
      遇不可读文件 → 失败 UNREADABLE_FILES（列出前 100 个路径与总数），不得跳过后报告成功；元数据 consistency=CRASH_CONSISTENT
  12. Notify: 以 wall 广播到主容器中的登录终端（best-effort，FR-OBS-008）
  13. SIGTERM（主容器已退出）: sync → exit 0
```

- **没有** `Register`、上行心跳与 Supervisor 发起的长期流；Supervisor 不调用控制面，不知道活跃 Agent 是谁（Agent 主动连接；证书签发主备都可）。
- **共享卷与符号链接**（ADR-0024 补充 0.6.0 §3）：对持久卷与 `idk-run` 的一切路径访问都以 `openat2(RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS)` 的语义解析并限定在目标目录树内；Restore 拒绝绝对路径、`..`、设备文件与指向树外的硬链接；sidecar 的私钥、证书、投射 token 与 epoch 记录只在 sidecar 专属的 `idk-sup-run` 与投射卷中，主容器无法挂载或经共享卷读到它们。主容器进程抢先占用 `22998`/`22999` 时，Agent 因对端拿不出证书而报告 `SupervisorUnavailable{reason: IdentityMismatch | PortConflict}`（只影响该用户自己的工作空间）。
- **主容器与 sidecar 的交接**见 ADR-0023 决策 5；sidecar 的故障对主容器与入口的影响见 ADR-0029 决策 6：sidecar 崩溃时 kubelet 独立重启它，**期间该工作空间的入口不可用**、经它的连接断开，主容器进程与数据不受影响，工作空间加警告级 condition `SupervisorUnavailable`，持续超过 `unhealthyAfter` 时为 `Unreachable` 并暂停不活动计时。
- **其他 Provider**（如 Docker 主机）必须提供等价的工作负载证据与离线校验：证据只交付给该实例的 sidecar、绑定到这一次运行、可在不访问控制面的情况下校验，并通过一致性测试第 10 项（ADR-0028 决策 4）。
- **已接受的残余风险**：工作空间用户在主容器中拥有 root，能读取主容器中的全部工作空间机密（含 SSH host key，它们本来就属于该用户的工作空间）；sidecar 的私钥不在主容器可访问的任何卷中，但同一 Pod 的进程在 user namespace 未启用时可能经 `/proc` 等途径接触 sidecar [Assumption：PSS `baseline` 下容器之间的文件系统与进程隔离成立（未开启 `shareProcessNamespace`），验证方式为 AC-RT-032 (4)]。

### 5.4 Cluster 与 Shard 生命周期操作

| 操作 | 行为 |
|---|---|
| `create-cluster` | 权限 `cluster.trust.manage`（返回凭据）；校验名称；`default` Shard 的入口不得与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`，0.3.8，REL-049，ADR-0021）；创建 Cluster（`PENDING`）与 `default` Shard（作用域由请求指定，`SCOPE_TAKEN` 校验）；为 `default` Shard 签发 Agent 注册令牌（仅返回一次）与 Helm 命令（0.6.3 删除 Gateway 服务凭据，ADR-0035） |
| `cordon` / `uncordon`（Cluster） | Cluster `CORDONED`：Scheduler 不选该 Cluster 的任何 Shard（含恢复）；已有卷的工作空间仍可启动 [Assumption]；`uncordon` 把 `CORDONED` 或 `DRAINING` 的 Cluster 恢复为 `ACTIVE`，不改变其 Shard 的状态（0.3.9） |
| `drain`（Cluster） | `DRAINING`：管理 RPC 在同一事务内（先锁 Cluster 行，再锁各 Shard 行）把 Cluster 与其全部非 `DECOMMISSIONED` Shard 置为 `DRAINING`；只表示不再接受新放置、即将退役，**不写任何工作空间、不触发归档、不发通知**；已绑定的工作空间照常启停（0.3.9，用户裁决，ADR-0018 补充 0.3.9 §1；删除 0.3.8 的通知期与排空归档）；其上的工作空间由用户或管理员显式归档后迁出（FR-RT-009） |
| `decommission`（Cluster） | 要求 `CORDONED` 或 `DRAINING`（或从未注册 Agent 的 `PENDING`）且全部 Shard 无绑定工作空间、作用域内孤儿已登记或清理；吊销全部凭据 |
| `force-decommission`（Cluster，FR-RT-016） | 只用于 Cluster 真正丢失（集群已被销毁或不可恢复）；**不是计划内退役手段**——人为断开或停止 Agent、等待失联阈值后强制退役不受支持（0.4.0，用户裁决 2，FS-057）。守卫（保留）：全部非 `DECOMMISSIONED` Shard 的 Agent 连续 `UNREACHABLE` 超过 `runtime.forceDecommissionAfter` ∧ `confirm_data_loss`，否则 `FORCE_DECOMMISSION_NOT_ALLOWED` / `DATA_LOSS_NOT_CONFIRMED`；同一事务内按统一加锁顺序（0.4.0，db spec §4.2）：`FOR UPDATE` 锁 Cluster 行 → 对每个 Shard `FOR UPDATE` 锁 `shards` 行并复核失联时长 → 经回调接口 `ShardLossHandler` 只写各工作空间的期望状态（SMR-09）→ `db.ShardLeaseStore.Invalidate` 锁住并置失效 `shard_leases` 行 → Shard 置 `DECOMMISSIONED` 并写 `forced_decommission_reason = ClusterLost`、吊销凭据 → Cluster 置 `DECOMMISSIONED`。工作空间的 `phase` 由 `global_lease` 持有者的协调器按 T24 推进，owner 经邮件收到通知（FR-OBS-010）（0.3.7，用户裁决"管理操作只写期望状态"，ARCH-045；MS-01） |
| `create-shard` | 权限 `cluster.trust.manage`；校验 Shard 数上限、作用域唯一（`SCOPE_TAKEN`）、Provider 支持作用域（`SCOPE_UNSUPPORTED`）、域名/主机唯一、入口不与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`，0.3.8，ADR-0021）、`providerHints` 键 ⊆ Provider 声明的白名单（0.3.8）；创建 `ACTIVE` Shard（Agent 连通性 `PENDING`）；签发 Agent 注册令牌（仅返回一次；0.6.3 删除 Gateway 服务凭据），并返回 Helm 命令与逐 Shard 前置清单（P1：多 Shard，MS-02，OQ-045 decided） |
| `cordon-shard` / `uncordon-shard` | `CORDONED` 的 Shard 不再被 Scheduler 选为新绑定（含恢复）；已绑定工作空间不受影响；`uncordon-shard` 把 `CORDONED` 或 `DRAINING` 的 Shard 恢复为 `ACTIVE`（0.3.9；0.4.0 起 P1，随 Cluster 退役进入 MS-02，DQ-24）；以 `FOR UPDATE` 锁 Shard 行，与批量退役操作子事务的 `LockShardStatus`（`FOR SHARE`）串行化，已写入的管理员归档意图不撤销（ARCH-080） |
| `drain-shard` | `DRAINING`（FR-RT-015）：可从 `ACTIVE` 或 `CORDONED` 执行；管理 RPC 只写 Shard 的 `DRAINING`，不写任何工作空间、不触发归档、不发通知；Scheduler 不再选它（含恢复）；工作空间在控制台列表、详情与 CLI 中显示"所在 Shard 即将退役"（DQ-23）；平台管理员按 workspace spec §5.7 的管理员路径迁出（`ListShardWorkspaces`、`ArchiveShardWorkspaces`、`RetryArchive`、`PurgeShardDeletedWorkspaces`，data-flow §12）；`DRAINING` 无截止时间，停留到 decommission 或 uncordon（0.3.9） |
| `update-shard` / `update-shard-entry`（0.3.7，REL-038；0.3.9 拆为两个 RPC，ARCH-068） | `UpdateShard` 只改放置提示 `providerHints`，需 `cluster.manage`，键须 ⊆ Provider 声明的 `provider_extension_keys`，否则 `400`（0.3.8，REL-055 (b)）；`UpdateShardEntry` 只改入口字段（`routingMode`、`workspaceDomain`、`pathHost`；0.5.0 删除 `sshHost`/`sshPort`；0.6.1 删除 `tunnelHost` 与 `gatewayMode`，ADR-0031）（`routingMode=path` 时须带 `acknowledgeNoBrowserIsolation=true`，OQ-073），需 `cluster.trust.manage`（不可委派），该 Shard 有绑定工作空间时一律 `SHARD_IN_USE`，并校验不与控制台主机重叠（规范化比较，`SHARD_HOST_CONFLICTS_CONSOLE`，ADR-0021 补充 0.3.9）；变更经 `WatchRoutes` 的 `shard_config` 事件推送给该 Shard 的 Gateway |
| `decommission-shard` | 状态为 `CORDONED` 或 `DRAINING`；先以 `FOR UPDATE` 锁定 `shards` 行，**之后**才计数绑定工作空间（0.4.0，REL-071 (b)：与绑定事务的 `LockForBinding` 串行化，计数与状态写入之间不会有新绑定）；守卫：无绑定工作空间（`SHARD_IN_USE`，`details` 含按退役阻塞原因分类的计数）、作用域内本 Shard 的孤儿已登记或清理、不是该 Cluster 最后一个非 `DECOMMISSIONED` Shard；吊销其 Agent 凭据（0.6.3 起 Gateway 无独立凭据，随之无法经中继获取数据）；停止路由下发 |
| `force-decommission-shard` | 只用于 Shard 真正丢失（如 namespace 被回收）；**不是计划内退役手段**（0.4.0，用户裁决 2，FS-057）；Shard 为 `DRAINING` 时控制台确认页提示"计划内退役请使用管理员迁出路径，强制退役会丢失 N 个工作空间的卷数据"。守卫（保留）：该 Shard 的 Agent 连续 `UNREACHABLE` 超过 `runtime.forceDecommissionAfter` ∧ 显式确认数据丢失 ∧ 非最后一个 Shard（0.3.6，REL-026）；同一事务内按统一加锁顺序：`FOR UPDATE` 锁 `shards` 行并复核失联时长 → 经回调接口 `ShardLossHandler` 只写绑定工作空间的期望状态 → 锁住并置失效 `shard_leases` 行（0.4.0 调整顺序，db spec §4.2）→ Shard 置 `DECOMMISSIONED` 并写 `forced_decommission_reason = ShardLost`、吊销凭据；`phase` 由 `global_lease` 持有者按 T24 推进（SMR-09，不自动采用归档，0.3.7）；只影响该 Shard |
| `regenerate-shard-registration-token` | 作废旧令牌，签发新的一次性令牌（用于令牌过期或“兑换后、持久化前崩溃”） |
| `rotate-shard-agent-credential` | 权限 `cluster.trust.manage`。协议（0.3.6，REL-029，ADR-0018 补充 §8；0.3.7 更正，REL-041）：签发新凭据，写入 `shards.pending_agent_credential_generation`（不提升当前凭据代；0.3.8 由 `shard_leases` 移到 `shards`，ARCH-054）→ 经该 Shard 的流下发给 leader（命令 `RotateCredential`）→ leader 以 `resourceVersion` 条件更新 Secret 后改用新凭据重连并回执 → 回执后 `agent_credential_generation := pending_agent_credential_generation`，此后旧代只可认证、不能获取租约（重叠期默认 24 h [Assumption]），期满吊销 → 备用检测到 Secret 变化重新读取。回执前新旧两代都能获取租约：leader 在更新 Secret 之前崩溃时，备用以旧凭据照常获取，该次轮换保持 `PENDING` 并告警，管理员可重新执行。`revokeImmediately=true` 时立即吊销（应急） |
| `rotate-gateway-credential` | （0.6.3 删除：Gateway 证书由 Shard CA 签发、24 h 自动续签，ADR-0035 决策 2） |
| `reset-shard-workload-ca`（0.6.3，ADR-0035 决策 7） | 权限 `cluster.trust.manage`，审计；`distrust_previous=false`（误删）：允许 Agent 生成新 CA，控制面把新 CA 证书追加到 bundle，旧 CA 证书在 `certTTL + 1 h` 后自动移出；`distrust_previous=true`（疑似泄漏）：旧 CA 证书立即移出，旧证书立即失效，按 runbook 重启该 Shard 的工作空间；清除 `WorkloadCAMissing` |

### 5.5 Shard 内主备与本地选主（ADR-0018 §4）

- 开启备用（Helm `agent.standby.enabled`，默认 true [Assumption]）时，同一 Shard namespace 内运行 2 个 Agent 副本，经 Provider 能力 `localLeaderElection` 选主（K8s：Lease `idk-agent-leader`）。
- **只有 leader** 可以：兑换注册令牌并以 create-only 写入 `idk-agent-credential` 与首次生成 `idk-shard-ca`（备用轮询读取；0.6.3 起按 ADR-0035 决策 7 的条件）；建立控制面流；连接 Supervisor；受理 Gateway 的 `GatewayService` 中继与撤销推送（0.6.3）；保持 readiness=true。备用不连控制面、不 ready，但**提供 `WorkloadIdentityService`**（签发不依赖 leader，0.6.0）。
- 备用关闭时也运行单副本本地选主（0.3.6，REL-022），以 fence 住滚动更新期间新旧 Pod 并存的窗口；Provider 不支持 `localLeaderElection` 时配置层禁止多于一个 Agent 副本。
- Helm（T-RT-09）：`terminationGracePeriodSeconds` ≥ 命令排空上限（30 s）+ 关闭 Supervisor 流与释放 Lease/租约的时间 + 余量；不生成要求备用 ready 的 PDB（`maxUnavailable: 1`）；`helm upgrade`/`rollback` 必须在 progressDeadline 内完成且任一时刻至多一个 active（AC-RT-022）。readiness 语义：只表达进程健康；Service `idk-agent` 选择本 Shard 的全部 Agent Pod 的 `22990`（证书签发主备都可，0.6.0 起不再需要按角色打标签，OQ-055 第 2 项不再适用）。
- 自我隔离的触发（0.6.5，ADR-0035 补充 0.6.5 §C，ARCH-110/REL-105）：只有本地 Lease 续约未在 `renewDeadline` 内成功，或控制面明确返回 `NOT_PRIMARY`/`LEASE_HELD_BY_OTHER_AGENT`；控制面流断开或 DB 不可用不触发，leader 保持 Supervisor 会话。每次拨号 Supervisor 与每次变更类 Supervisor 调用前，以单调时钟检查"最近一次成功续约 + `renewDeadline` > 现在"，不满足即不发起并自我隔离。
- 失去 leadership（续约失败、被抢占）时立即依次执行：停止发起任何变更调用 → 以 `NOT_PRIMARY` 关闭全部 Supervisor 流 → readiness 置 false → 进程退出，由 Deployment 重启为备用。单次 K8s 调用的超时须小于 renewDeadline 的余量。
- 控制面整体不可达时，leader 不变，保持与各 Supervisor 的连接并缓冲上报（NFR-AVL-003）。
- 只有 leader 与控制面分区时，备用无法上位，该 Shard 被判 `UNREACHABLE`，计时器按 state-machines §1.4 处理。这是残余风险 R7（ADR-0018 补充 §9）：告警"Shard `UNREACHABLE` 且 `standby_present=1`"，runbook 为手动删除 leader Pod 或调用 Agent 的 `step-down` 管理端点；是否采纳自动让主由用户裁决（OQ-056）。
- 备用关闭，或 Provider 不支持 `localLeaderElection` 时，不选主，单个 Agent 由 Deployment 重启恢复。
- `agent_instance_id` = Pod UID + 进程启动随机数。
- 指标 `idekube_runtime_agent_role{shard_id, role}` 中，同一 Shard 自报 `active` 的实例数 > 1 → 告警。

### 5.6 按 Shard 的对账与所有权（INV-RT-010）

- Resync 只列出本作用域内 `shard-id = 本 Shard` 的对象。
- 控制面认为存在、列表中缺失的实例：先按确定性名称直读——不存在才判 `InstanceLost`（T9）；存在但标签不符则置 condition `OwnershipConflict`。
- 列表中出现、控制面不认识的实例：按 `instance-id` 全局查找。属于其他 Shard 的归 `CONFLICT`，告警且永不自动删除；确属孤儿的，在 `orphanGracePeriod` 后删除，并受按 Shard 的批量阈值约束（`orphanInstanceBatchThreshold`，默认为本 Shard 实例数的 20% [Assumption]）；判定只基于**完整列表**（`ListInstances` 全部分页成功、`complete=true`、列表期间 epoch 未变；K8s 为对 kube-apiserver 的分页一致性读，`continue` 令牌过期（`410`）或任一分页失败即整轮作废，不使用 informer 缓存，0.6.0，REL-091 (2)）；以上宽限、阈值与"本 Shard 在当前数据库世代下完成对账之前或平台 `hold_deletions` 期间只登记不删除"（0.6.0，ADR-0030 决策 5）只适用于已对账 Shard 的稳态孤儿；世代变更后对账中发现的无记录实例按下一条"对账完成标记"处置，不受宽限、阈值、删除暂停与 hold 约束（0.6.5，ADR-0036 补充 0.6.5，ARCH-108）；无记录且实例 ID 晚于实例 ID 高水位、且为首次登记时作为中等证据告警并列入恢复报告。
- **对账完成标记**（0.6.0，ADR-0030 决策 5；0.6.3，ADR-0036 决策 2）：一次完整 Resync（实例与卷都为完整列表）结束、且其中发现的无记录实例（同时带 `idekube.io/managed-by=idekube-agent` 与 `instance-id` 标签而 DB 无对应非终态实例记录；Gateway、Agent 等 Helm 部署的组件不带这两个标签，0.6.5，ARCH-108）已优雅停止并确认删除、或等待超过 `runtime.reconcile.strayStopTimeout` 后已把其所挂卷对应的工作空间置 `RecoveryReviewRequired`（卷无对应工作空间时登记为无记录卷，告警 `IdekubeShardStrayInstanceStopUnconfirmed`，0.6.5，REL-102）之后，Resync 协调者才把 `shards.reconciled_generation` 写为当前数据库世代（启动守卫随之解除）；storage 的孤儿卷 GC 与 workspace 的 T22/T28 经 `ClusterRegistry.ReconciledGeneration(shardID)` 读取它。
- 控制面中已是终态的实例，若仍有残留 Pod 与其附属 Secret，立即删除（不受世代对账与 `hold_deletions` 约束，INV-RT-002）。
- 删除一律先读后删，带 `Preconditions{UID, ResourceVersion}`；禁止 DeleteCollection 与按 selector 删除；**禁止** `gracePeriodSeconds=0` 的强制删除 Pod（0.3.6，REL-025）。实例对象在优雅期后仍未消失时上报 `StopUnconfirmed`，不判定已停止；复用卷的启动（任何 FAILED 原因或 `STOPPED`，0.3.7 由"只在 `ForcedStop`/`InstanceLost` 之后"扩展，REL-039）由协调器在推进前以一致性读确认旧 Pod 已消失且 PVC 已分离（`VolumeAttachment` 不存在）；未确认时先在 `workspace.timeouts.volumeDetach` 内等待（condition `VolumeDetaching`，不告警），超时或无法确认才置 `VolumeStillAttached` 并告警（0.3.8，REL-050；runbook：确认节点已关机后为节点打 out-of-service 污点 [Assumption，A-014]）。`volumeAttachmentObservable=false` 且不使用 RWOP 时，守卫只能确认旧 Pod 已消失：安装自检对这类配置告警，残余记入 ADR-0018 R2（节点对象被删除导致 Pod 对象回收而节点仍运行时可能同卷双写，0.3.8，REL-057）。
- 无主对象由**各 Shard 的 Resync** 发现（0.3.6，ARCH-025）：Agent 经 `ListUnownedObjects` 上报本作用域内带平台标记、`cluster-id` 匹配但 `shard-id` 缺失或不等于本 Shard 的对象；控制面分类为 `UNLABELED`（缺 shard-id）、`CONFLICT`（属于同 Cluster 另一个存活 Shard）或 `UNOWNED`（不属于任何非 `DECOMMISSIONED` Shard），只登记（`runtime.orphan.detected{kind, ownership}`）、计指标、告警。已退役 Shard 的 namespace 中的残留由部署方清理（runbook）。新 Shard 首次 Resync 上报 `UNOWNED`/`UNLABELED` → condition `ScopeNotClean`，Scheduler 不选它。
- 孤儿卷（K8s：PVC）一律只上报，交 storage 按 Shard 分类处置（FR-STO-008）。

### 5.7 镜像契约的平台侧实现（0.5.0，ADR-0023）

| 契约项（ADR-0023 决策 2） | Kubernetes Provider 的实现 | 一致性测试（§12 第 15 项） |
|---|---|---|
| C1 入口 | 不设置主容器的 `command`/`args` | 入口进程为 `/startup.sh` → tini |
| C2 运行用户 | `IDEKUBE_USER_UID` = 模板 `userUID`；sidecar `runAsUser` = `userUID`（快照辅助实例以 root + 最小能力集，0.6.0）；卷 `fsGroup` = `userUID` | `id -u idekube` 等于参数值；sidecar 写入的文件属主正确 |
| C3 持久目录 | PVC 挂载到 `persistentDir`；仓库克隆到 `workingDir` | 首次启动 home 含 `/etc/skel` 内容且含仓库；第二次启动不覆盖用户修改 |
| C4 启动钩子 | ConfigMap 子路径挂载 `90-idekube-platform.sh` | 钩子在 2 s 内返回，`home-ready` 已写入，supervisord 正常启动 |
| C5 进程托管 | `terminationGracePeriodSeconds` = 停止优雅期 | SIGTERM 后服务在优雅期内退出 |
| C6/C7 HTTP 入口与健康 | Supervisor 经 loopback 转发到 `:80`（0.6.0）；sidecar 轮询 `:80/health` | `main` 服务健康后 `ideReady` |
| C8 上游认证 | `IDEKUBE_ACCESS_TOKEN` 经 `secretKeyRef` | 无请求头访问 `/coder/` 被拒；带请求头通过；`/health` 与 `/ssh` 不受影响 |
| C9 SSH | `IDEKUBE_AUTHORIZED_KEYS` = owner 公钥；Supervisor 经 loopback 转发到 `:2222`；平台钩子安装该工作空间的 host key | 经 `wss://…/_idk/ssh` 登录成功；未注册公钥被拒；sshd 出示的 host key 等于控制面记录的公钥 |
| C10 shell | `IDEKUBE_PREFERED_SHELL` = 模板参数 `shell` | 登录 shell 等于参数值 |
| C11 服务表 | 保留端口 = `runtime.reservedPorts` ∪ `/health` 的服务端口 ∪ 模板 `services[]`（0.6.0，ADR-0029 决策 3） | 端口发现不报告这些端口；`3000-<wsId>` 返回 404；`health.json` 与模板 `services[]` 不一致的模板不能发布 |
| 一次性 home 重新初始化（0.6.0） | 设置要求时为该次启动设置 `IDEKUBE_INIT_HOME=1` | 设置后的那次启动 home 中出现 `/etc/skel` 的文件、已有的其他文件不被删除（A-015） |
| C12 服务只监听 loopback（契约扩展提案，OQ-080） | 落地后设置 `IDEKUBE_BIND_ADDRESS=127.0.0.1` | 从 Pod 外（含节点来源）连接主容器的任何端口失败 |
| 资源与安全 | 模板 `requirements` → `resources`、`/dev/shm`；PSS `baseline`；sidecar 的资源计入 Pod | `kubectl` 以 `baseline` 的 namespace 准入通过；`restricted` 准入下 sidecar 通过 |

镜像契约测试在 CI 中对每个受支持的镜像变体（ADR-0023 决策 1）运行；发布模板版本要求该镜像 digest 有通过记录（ADR-0025 决策 5）。

## 6. 配置项

控制面：
```yaml
runtime:
  agentEndpoint: controller.example.com:9443       # Agent 出站地址（TLS）
  heartbeatTimeout: 60s
  resyncInterval: 60s
  shardLeaseTTL: 30s                               # ADR-0018 §5 时序预算 [Assumption]
  shardLeaseMargin: 5s
  controllerRenewInterval: 10s                     # [Assumption]
  holderStaleAfter: 20s                            # 0.3.6：获取条件 (b)，默认 2 × controllerRenewInterval [Assumption]
  agentLivenessTimeout: 20s                        # 0.3.6：超过即停止续约 [Assumption]
  agentKeepalive: { time: 10s, timeout: 5s }       # 0.3.6 [Assumption]
  forceDecommissionAfter: 24h                      # 0.3.6：Shard/Cluster 强制退役要求的连续失联时长 [Assumption]
  pendingRebindAfter: 2m                           # 0.3.6：T23 [Assumption]
  agentCredentialOverlap: 24h                      # 0.3.6：凭据轮换回执后的重叠期 [Assumption]
  maxEpochRegression: 10000                        # 0.3.7：Hello.last_known_epoch 超过 DB epoch 的上界，超出即拒绝获取（REL-047）[Assumption]
  orphanGracePeriod: 10m                           # 孤儿实例；孤儿卷见 storage.orphanVolumeGC
  orphanInstanceBatchThreshold: 0.2                # 按 Shard，占本 Shard 实例数比例 [Assumption]
  reconcile:
    strayStopTimeout: 10m                          # 0.6.5（ADR-0036 补充 0.6.5，REL-102）：对账中无记录实例的停止确认上限，超时转为按工作空间阻塞 [Assumption，A-012]
  maxShardsPerCluster: 4                           # [Assumption]（ADR-0011）
  maxInstancesPerShard: 2000                       # NFR-SCA-006 [Assumption]
  maxDeadlineExtension: 2h                         # Shard 失联时过渡态截止时间的累计顺延上限 [Assumption]
  gatewayStaleAfter: 60s                           # 0.6.0 更正（REL-085 (b)）：某个 Gateway 副本超过该时长没有成功的 ReportActivity 即视为陈旧——影响打分与告警，并暂停该副本近期报告过的工作空间的不活动计时（workspace spec §5.3）
  reservedPorts: [22, 80, 2222, 3000, 5000, 5901, 6081, 7681, 8888, 9999, 18789, "22990-22999"]   # 0.6.0：保留端口的平台常量（ADR-0029 决策 3），随镜像契约版本维护
  networkPolicyProbeInterval: 10m                  # 0.6.0：NetworkPolicy 生效探测的周期 [Assumption，A-012]；0.7.2：探测 Pod 使用 Agent 自己的镜像与子命令 idekube-agent netprobe（不用 busybox 等第三方镜像，所有者批准；子命令名 0.7.3 decided，OQ-101）
  workloadIdentity:                                # 0.6.0（ADR-0028）
    certTTL: 24h                                   # [Assumption]，Istio 的默认值
    caValidity: 43800h                             # 5 年 [Assumption，A-012]
    maxCertsPerInstance: 4
    expiryWarnings: [12h, 6h]                      # 证书剩余有效期低于这些值时告警（FS-065）
    trustProjectionBudget: 2m                      # 0.6.5（ADR-0035 补充 0.6.5）：信任集从控制面提交到 ConfigMap 投影被各 Pod 看到的预算 [Assumption，A-012]
  registrationTokenTTL: 24h
  protocolVersion: "1.0"
  minAgentVersion: "0.1.0"
```

Cluster 级 Provider 配置（DB，经 `ShardConfig`/`UpdateConfig` 按 Shard 逐个下发，Agent 上报已应用的 `provider_config_version`；0.3.6 起不做摘要校验，ADR-0018 补充 0.3.6 §3）：
```yaml
providerConfig:
  kubernetes:
    storageClass: fast-ssd
    supervisorImage: ""                     # 0.3.6：可选覆盖（cluster.trust.manage）；为空时使用该 Agent 发布版本对应的 ghcr.io/idekube-project/idekube-supervisor:<agentVersion>（ARCH-022）
    podSecurityStandard: baseline           # 0.5.0：工作空间主容器的档位（ADR-0023）；sidecar 与辅助实例固定为 restricted
    userNamespaces: auto                    # 0.5.0：auto | required | disabled（OQ-071）[Assumption]
    defaultEgressPolicy: allow-internet    # allow-internet | deny | allow-list
    imagePullPolicy: IfNotPresent
    # 0.5.0 删除 workspaceUID（运行用户来自模板，ADR-0023 C2）与 instanceIdentity（ADR-0016 被 ADR-0024 取代）
    workloadIdentity:                       # 0.6.0（ADR-0028 决策 4）
      serviceAccount: idk-workload          # 部署方创建，无任何 RoleBinding
      jwksUrl: ""                           # 为空时经 issuer discovery 取得
      jwks: ""                              # 可选：静态公钥（集群移除了默认的 issuer discovery 绑定时）
    supervisorResources: { requests: { cpu: 50m, memory: 64Mi }, limits: { cpu: "1", memory: 256Mi } }   # 0.6.0 [Assumption，A-012]
    preferReadWriteOncePod: true           # CSI 支持时使用 RWOP [Assumption]
    volumeAttachmentObservable: false      # 0.3.8（REL-057）：所用 StorageClass 的 CSI 驱动需要 attach 时由部署方置 true；为 false 且不用 RWOP 时安装自检告警
```

Agent（Helm values / 文件；每个 Shard 一个 release）：
```yaml
agent:
  clusterName: prod-eu-1
  shardName: default
  namespace: idekube-ws-default            # = Shard 的 providerScope；Agent 与工作空间同处（OQ-046）
  controlPlane: { endpoint: controller.example.com:9443, registrationToken: ${env:IDEKUBE_REG_TOKEN}, caBundle: /etc/idekube/ca.crt }
  standby:
    enabled: true                          # 备用 Agent，可关闭（OQ-041）[Assumption：默认开启]
  leaderElection: { leaseDuration: 15s, renewDeadline: 10s, retryPeriod: 2s }   # [Assumption]
  # 0.6.3 删除 rbac.readNodes：Agent 无任何集群级权限（ADR-0035 决策 6）
  provider:
    type: kubernetes
  supervisor:
    imageRepository: ghcr.io/idekube-project/idekube-supervisor   # 0.3.6：tag 固定为本 Agent 的发布版本；气隙环境改为私有镜像仓库前缀
  # 0.3.4：namespaceStrategy/namespacePrefix 取消（一个 Shard 一个 namespace）；Cluster 级 Provider 配置改由控制面下发
  snapshot:
    concurrency: 4                         # 0.3.5：不再单独配置辅助镜像；辅助 Job 使用该 Agent 发布版本对应的 supervisor 镜像，providerConfig.supervisorImage 只作覆盖（ADR-0018 补充 0.3.6 §3）
  heartbeatInterval: 15s
  supervisorConnectConcurrency: 50         # 0.5.0：切换后重连 Supervisor 的并发上限 [Assumption]（取代 registerConcurrency）
  workloadIdentity:
    listen: ":22990"                       # 0.6.0：WorkloadIdentityService（主备都提供，ADR-0028；0.6.3 由 issuer 容器提供）
    maxRequestBytes: 16384                 # 0.6.3：预认证面加固（ADR-0035 决策 6）
  relay:
    listen: ":22991"                       # 0.6.3：GatewayService 中继（只有 leader 受理，ADR-0035 决策 1）
  revocationPush:
    batchWindow: 1s                        # 0.6.3：按 Supervisor 合批 [Assumption，A-012]
    concurrency: 64                        # 0.6.3 [Assumption，A-012]
    issueRatePerSourcePerMinute: 30        # [Assumption，A-012]
```

## 7. 依赖

workspace（事件消费者）、storage（SnapshotStore 配置下发到 Agent；孤儿卷）、identity（Agent 服务凭据签发；0.6.3 删除 Gateway 服务凭据；0.6.0 起工作负载证书由 Agent 的 Shard CA 签发，不经 identity）、db（`RecoveryState`：数据库世代，ADR-0030）、plugin-framework（外部 Provider）、observability。

## 8. 生命周期

- 控制面：启动后监听 Agent 连接；连接建立且 `Hello` 校验通过 → 以获取语句取得 `shard_leases`（带 epoch）→ 启动该 Shard 的 Resync 与 reconcile；续约失败须在 `shardLeaseTTL − shardLeaseMargin` 内关闭该 Shard 的流。收到 SIGTERM：先关闭持有的 Agent 流，再把自身持有的租约 `expires_at` 置为当前时间（0.3.6，REL-005），使 Agent 改连其他副本后立即获取。
- Agent：启动 → 本地选主（备用关闭时跳过）→ leader 注册/连接 → Resync → 服务。SIGTERM 时依次：停止接受命令 → 完成或放弃进行中的命令（≤ 30 s）→ 关闭 Supervisor 流 → 显式释放本地 Lease 与 Shard 租约（备用随即接管）。
- Supervisor：见 §5.3。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 某 Shard 的活跃 Agent 断连 | 控制面：60 s 后该 Shard 的 Agent 连通性为 `UNREACHABLE`，其工作空间 condition `AgentUnreachable`，Cluster 健康派生为 `DEGRADED`；Agent：本地缓存上报、保持与各 Supervisor 的连接；重连后 Resync（FR-RT-012）；同 Cluster 其他 Shard 不受影响（FS-034） |
| 活跃 Agent 进程崩溃或被驱逐（开启备用） | 备用在本地 Lease 过期后成为 leader，兑换已有凭据并连接控制面，epoch 加 1，Resync；Supervisor 收到断流后退避重连（NFR-AVL-008，FS-002） |
| 旧主与控制面分区但仍存活 | 旧主仍是本地 leader，备用不上位；该 Shard `UNREACHABLE`，计时器暂停；不会出现双 ready（FS-035） |
| 旧主迟到执行命令 | 低 epoch 命令被拒；已发出的 K8s 调用受单次超时约束；所产生的、控制面视为终态的实例的 Pod 立即删除，且不会收到 InstanceSpec；RWOP 阻止同节点双挂载（FS-036） |
| controller 停顿或与 DB 部分分区 | 续约失败的 controller 关闭流；Agent 改连其他副本，快速重新获取（只换 holder），旧 controller 的命令因 epoch 过低被 Agent 拒绝，其 `phase` 写回因 DB 侧 epoch 条件影响 0 行（FS-037，ADR-0018 补充 §2） |
| DB 不可用 | controller 无法续约，于 TTL − margin 内关闭流；Agent 退避重连并保持 Supervisor 会话（不触发自我隔离，0.6.5）；DB 恢复后重新获取并 Resync（FS-021） |
| DB 故障切换或从备份恢复后 epoch 回退 | 获取语句取 `GREATEST(epoch, lastKnownEpoch) + 1`，新 epoch 仍大于 Agent 已知值；告警 `runtime.shard.epoch_regression`（INV-RT-012，FS-051） |
| Provider 调用失败（K8s API 不可达） | Agent 回 `Event{error}`；控制面退避重试；连续失败 → Shard condition `ProviderUnavailable` |
| Pod 被人工删除 | Informer → `InstanceEvent{STOPPED, reason=Deleted}` → Workspace `FAILED(InstanceLost)`；若 desired=STOPPED → STOPPED |
| Pod 所有权标签被改或丢失 | 不判 `InstanceLost`、不删除；condition `OwnershipConflict` 或登记 `UNLABELED`，告警（FS-041） |
| 节点失联（网络分区） | `Unreachable` condition；Pod 可能长期停在 Terminating [Assumption，A-014]；平台不做 `gracePeriodSeconds=0` 的强制删除；停止超时 → `STOPPING` + `StopUnconfirmed`；之后的启动在卷仍被挂载时被拒（`VolumeStillAttached`），按 runbook 处置（FS-048） |
| Supervisor sidecar 崩溃 | kubelet 独立重启 sidecar；**该工作空间的入口（IDE、端口、SSH、CLI 隧道、文件）在重启期间不可用**，经它的已建立连接断开（0.6.0，ADR-0029 决策 6）；主容器进程与数据不受影响；工作空间带警告级 `SupervisorUnavailable`，超过 `unhealthyAfter` 为 `Unreachable` 并暂停不活动计时；sidecar 重启后复用 `idk-sup-run` 中的证书，不需要重新签发；进行中的克隆从临时目录重新开始，快照返回 `UNAVAILABLE` 由控制面重试（FS-062） |
| 本 Shard 全部 Agent 副本长时间不可达（0.6.0） | 已签发的证书在有效期内照常使用，入口不受影响；证书剩余 12 h 起告警；过期后该实例的入口与 Agent 连接都失败，直到 Agent 恢复并续签（FS-065） |
| `VerifyWorkloadAttestation` 失败（token 无效、Pod 不存在或标签不符、JWKS 不可得） | 拒绝签发并审计 `runtime.workload_identity.denied{reason}`；sidecar 退避重试；新实例停在 `PROVISIONING` 直到超时；JWKS 不可得时告警（issuer discovery 被移除且未配置静态 JWKS） |
| NetworkPolicy 未生效（CNI 不执行或策略被移除，0.6.0） | 探测发现后 Shard condition `NetworkPolicyNotEnforced`，Scheduler 不再向该 Shard 放置新工作空间，告警；已运行的工作空间不受影响（REL-T69） |
| Agent 在创建 Pod 与创建实例 Secret 之间崩溃（0.6.0） | Pod 停在等待 Secret 卷的状态，超过 `PROVISIONING` 截止时间后被删除；不会出现没有 owner 的实例 Secret（ADR-0024 补充 0.6.0 §5，REL-T77） |
| 数据库世代变更（0.6.0，ADR-0030） | 控制面在新世代下重新获取租约（epoch 取 `GREATEST`）并对每个 Shard 发起完整 Resync；对账 = 完整 Resync + 停止并删除其中的无记录实例（卷不动），全部确认消失后才写 `reconciled_generation`；完成前该 Shard 上的新建、启动与恢复返回 `UNAVAILABLE/SHARD_RECONCILING`（0.6.3，ADR-0036，取代 0.6.1 的"不受限制"）；运行中的有记录实例与 Supervisor 连接不受影响 |
| 主容器启动失败或镜像不符合契约（如缺少 `/startup.sh`、`/health` 不可用） | `PROVISIONING`/`INITIALIZING` 超时 → `FAILED(ProvisioningTimeout\|InitTimeout)`，启动日志含主容器输出；模板发布前的契约测试应阻止此类镜像（FS-064） |
| sidecar 启动失败（`startupProbe` 不通过） | 主容器不启动；超时 → `FAILED(ProvisioningTimeout)` |
| 外部 Provider 插件不可达 | Agent 上报 `health=UNHEALTHY` → Shard condition `ProviderUnavailable`；现有实例状态由上次观察保持 |
| 注册令牌被重用 | 第二次注册拒绝 `ALREADY_USED`；审计。leader 兑换后、持久化凭据前崩溃 → 管理员 `regenerate-shard-registration-token`（runbook） |
| 作用域或配置不一致 | Shard condition `ConfigDrift`，Agent 拒绝服务；两个 Cluster 上报相同集群指纹与作用域 → `fingerprint_conflict` 告警（FS-040） |
| `idk-shard-ca` 被误删或替换（0.6.3，REL-093，FS-068） | Agent 不自行生成新 CA（控制面已有 bundle），Shard condition `WorkloadCAMissing`、停止放置、告警；已运行实例的现有证书在剩余有效期内照常工作，续签失败按退避重试；管理员 `reset-shard-workload-ca` 后新旧 CA 并集信任，sidecar 与 Gateway 监视到信任集变化后在 `[0, 60 s]` 抖动内续签，入口不中断 |
| 本 Shard Agent leader 切换或全部 Agent 不可用（0.6.3，ADR-0035，FS-067） | Gateway 的中继断开并退避重连；Gateway 以缓存服务至 `maxStaleness`；撤销推送暂停，恢复后补推；新的 PAT 换取失败 |
| 某 Shard 的 Gateway 全部离线 | Shard `status` 不变；`gatewayLastSeenAt` 过期 → Scheduler 降低该 Shard 打分并告警（FS-028）；其他 Shard 不受影响 |
| 发现孤儿卷（K8s：PVC） | 不删除；发 `runtime.orphan.detected{kind=volume, shardId, labels}` 交 storage 登记与分类（FR-STO-008） |
| 切换后 Agent 重连全部 Supervisor | 并发上限 + 全抖动退避；新 leader 以自己的 Shard CA 证书 mTLS 连接，只读 Pod informer，不读取任何每实例 Secret、不经 kube-apiserver 校验身份（0.6.0，ADR-0028，FS-038）；旧 leader 已在 `renewDeadline` 自我隔离，其迟到调用因会话已被新 leader 取代而返回 `SESSION_SUPERSEDED`（0.6.3） |
| 对端证书的实例标识不符（Pod IP 被另一 Pod 复用、主容器进程占用 sidecar 端口） | Agent（及 Gateway）拒绝该连接并审计 `runtime.supervisor.connect_denied{reason}`；工作空间加 `SupervisorUnavailable{reason: IdentityMismatch|PortConflict}`；kube-apiserver 故障只影响新实例的创建与新证书的签发（JWKS 已缓存时签发可继续），不影响已运行实例与 Supervisor 连接（0.6.0，FS-031） |
| Shard 永久丢失 | Agent 连续失联超过 `forceDecommissionAfter` 后，管理员 `force-decommission-shard`（SMR-09，FS-044）；失联未超过阈值时被拒 |
| Cluster 永久丢失 | 全部 Shard 的 Agent 连续失联超过阈值后，管理员 Cluster `force-decommission`（FR-RT-016，FS-022） |
| Agent 凭据轮换后立即切换 | 备用读取已由 leader 条件更新的 Secret，以新凭据连接；回执后的重叠期内旧凭据不能获取租约；leader 在更新 Secret 之前崩溃时，备用以旧凭据照常获取，该次轮换保持 `PENDING` 并告警（0.3.7，REL-041；AC-RT-025） |
| 强制退役与 Agent 重连并发 | 管理 RPC 锁住租约行、置失效并吊销凭据；重连的 Agent 认证失败，无法获取；工作空间由 `global_lease` 持有者按 T24 推进（0.3.7，ARCH-045；AC-RT-020） |
| Agent 的 Helm 升级或回滚 | 单副本也运行本地选主；`terminationGracePeriodSeconds` 足够完成交接；升级在 progressDeadline 内完成，任一时刻至多一个 active（AC-RT-022，FS-050） |
| 错误的 `provider_config` 或 supervisor 镜像覆盖 | 按 Shard 逐个下发并上报已应用版本；回滚即写回旧值；默认镜像随 agent chart 逐 Shard 升级（FS-046） |
| 只有 leader 与控制面分区 | 残余风险 R7：Shard `UNREACHABLE`，告警并按 runbook 人工让主（OQ-056） |
| Shard 入口与控制台主机重叠 | 写入被拒（`SHARD_HOST_CONFLICTS_CONSOLE`）；控制台地址改动后与既有 Shard 重叠时 server 启动失败并列出冲突（ADR-0021，FS-052） |
| 排空中的 Shard 上仍有绑定工作空间 | Shard 停留在 `DRAINING`（管理生命周期，无截止时间），decommission 被拒（`SHARD_IN_USE`，带按阻塞原因分类的计数）；管理员按 workspace spec §5.7 的路径迁出：`ListShardWorkspaces` 查看名单 → `ArchiveShardWorkspaces`（可先停止运行中的、含保留卷的 `FAILED`，owner 不能取消）→ `RetryArchive` → `PurgeShardDeletedWorkspaces`；无归档前提时先配置 SnapshotStore（0.3.9，FR-RT-015；0.4.0，用户裁决 2） |
| 有人断开或停止 `DRAINING` Shard 的 Agent，意图等待失联阈值后强制退役 | 不受支持（0.4.0，用户裁决 2）：强制退役会让其上全部卷数据丢失；`AgentUnreachable` 告警在 `DRAINING` Shard 上附带说明"这不是退役手段"；恢复 Agent 后按管理员路径迁出（FS-057） |
| 强制退役与租约获取并发 | 两者按 `clusters` → `shards` → `workspaces` → `shard_leases` 的统一顺序加锁，不死锁；若出现 `40P01`，强制退役返回 `ABORTED` 并可重试（0.3.9，ARCH-064；0.4.0 加入 `workspaces`；AC-RT-020） |

## 10. 并发规则

- 每个 Shard 任一时刻至多一条持有 `shard_leases` 的 Agent 流（INV-RT-009）。控制面收到同 Shard 的第二条流时，执行获取语句：满足 (a)/(b)/(c) 之一则替换旧流（epoch 加 1，旧流被关闭）；否则拒绝，返回 `LEASE_HELD_BY_OTHER_AGENT`。续约语句不改变 epoch（INV-RT-012）。
- 命令以 `commandId` 顺序发出，允许 Agent 并行执行（不同实例）；同一实例的命令由 Agent 串行化；每条命令带 epoch 与 deadline。
- Resync 期间暂缓下发新命令（Stop/Delete 除外）。
- 协调所有权：`workspace.shardId` 非空且该 Shard 非 `DECOMMISSIONED` → 该 Shard 租约持有者；否则 → `global_lease` 持有者（ADR-0018 §5，0.3.7 补充 §1）。写回条件由 `internal/core/db` 的 `db.ShardLeaseFence`/`db.GlobalLeaseFence` 构造（以 `FOR SHARE` 读取租约行），runtime 与 workspace 的 SQL 都不直接写出租约表名（0.3.8，ARCH-054、REL-056）。
- 统一加锁顺序（0.3.9，ARCH-064，ADR-0018 补充 0.3.9 §4；0.4.0 扩展，ADR-0018 补充 0.4.0 §4、db spec §4.2）：凡同时涉及这些表的事务按 `clusters` → `shards` → `workspaces` → `volumes` → `shard_leases` 加锁——获取事务 `FOR SHARE` 读 `shards` 后调用 `db.ShardLeaseStore.Acquire`；强制退役 `FOR UPDATE` 锁 Cluster（Cluster 强制退役时）与 `shards` 行，经 `ShardLossHandler` 写 `workspaces`，最后调用 `Invalidate`；Scheduler 的 `LockForBinding` 以 `FOR SHARE` 依次读 Cluster 与 Shard 行；批量退役操作的 `LockShardStatus` 以 `FOR SHARE` 读 Shard 行；协调写回先锁 `workspaces` 行、最后以写回谓词读租约行。
- 强制退役的管理 RPC 与 Agent 重连并发：RPC 先锁 `shards` 行；获取事务在调用 db 的获取语句之前，于自己以 `FOR SHARE` 读取的 Shard 行上校验非 `DECOMMISSIONED`（db 的获取语句本身不读取 `shards`，0.4.0 更正措辞，ARCH-079）；同一事务置失效租约并吊销凭据，此后 Agent 无法认证、获取事务因 Shard 已 `DECOMMISSIONED` 而在 runtime 的校验处失败；原持有者的 `phase` 写回因租约条件影响 0 行（ADR-0018 补充 0.3.7 §1）。
- 批量退役操作与 `uncordon`/decommission 并发（0.4.0，ARCH-080）：`ArchiveShardWorkspaces`/`PurgeShardDeletedWorkspaces` 的每个子事务以 `LockShardStatus` 的 `FOR SHARE` 复核 `DRAINING`；`UncordonShard` 的 `FOR UPDATE` 提交之后开始的子事务读到 `ACTIVE` 即停止，不会在恢复为 `ACTIVE` 的 Shard 上写入新的管理员归档意图。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_runtime_cluster_health` | gauge(枚举→0/1，派生) | cluster_id, health |
| `idekube_runtime_shard_capacity_cpu_cores` / `_memory_bytes` | gauge | shard_id, kind(allocatable/allocated), source |
| `idekube_runtime_shard_running_instances` | gauge | shard_id |
| `idekube_runtime_agent_connected` | gauge | shard_id |
| `idekube_runtime_agent_role` | gauge | shard_id, role(active/standby) |
| `idekube_runtime_agent_standby_present` | gauge(0/1) | shard_id |
| `idekube_runtime_agent_lease_epoch` | gauge | shard_id |
| `idekube_runtime_agent_failovers_total` | counter | shard_id, reason |
| `idekube_runtime_agent_reconnects_total` | counter | shard_id |
| `idekube_runtime_agent_supervisor_streams` | gauge | shard_id, role |
| `idekube_runtime_stale_epoch_rejections_total` | counter | shard_id, side(agent/control_plane) |
| `idekube_runtime_command_duration_seconds` | histogram | shard_id, kind, outcome |
| `idekube_runtime_event_lag_seconds` | histogram | shard_id（NFR-SCA-006） |
| `idekube_runtime_orphans_total` | counter | shard_id, kind |
| `idekube_runtime_ownership_conflicts` | gauge | shard_id, kind |
| `idekube_runtime_unowned_objects` | gauge | shard_id（0.3.7：由所在 Shard 的 Resync 上报，ARCH-049）, kind, ownership(unlabeled/unowned/conflict) |
| `idekube_runtime_shards` | gauge | cluster_id, status |
| `idekube_runtime_shard_gateway_connected` | gauge(0/1) | shard_id |
| `idekube_runtime_supervisor_connections` | gauge | shard_id, state(connected/unavailable)（0.5.0，取代 `identity_verifications_total`） |
| `idekube_runtime_workload_certs_issued_total` | counter | shard_id, kind(instance/snapshot_helper), outcome（0.6.0） |
| `idekube_runtime_workload_cert_min_remaining_seconds` | gauge | shard_id（0.6.0：本 Shard 全部实例中证书剩余有效期的最小值，FS-065；Agent 产出，全部 Agent 不可达时以 Gateway 的 `idekube_gateway_upstream_cert_min_remaining_seconds` 补充） |
| `idekube_runtime_revocation_push_lag_seconds` | histogram | shard_id（0.6.3：撤销条目提交到最后一个受影响 Supervisor 确认的时延，ADR-0035 决策 4；p99 > 45 s 告警；0.6.5（INV-IAM-003）：leader 的 `WatchRevocations` 订阅中断超过 45 s 时同样告警，以 `idekube_runtime_revocation_watch_connected{shard_id}`（gauge）= 0 判定） |
| `idekube_runtime_revocation_watch_connected` | gauge | shard_id（0.6.5：Agent leader 的 `WatchRevocations` 订阅是否在接收，0 持续 45 s 告警，INV-IAM-003） |
| `idekube_runtime_shard_reconcile_pending_stray_instances` | gauge | shard_id（0.6.5，ADR-0036 补充 0.6.5：对账中等待停止确认的无记录实例数） |
| `idekube_runtime_shard_reconcile_duration_seconds` | histogram | shard_id（0.6.5：世代变更到写入 `reconciled_generation` 的时长） |
| `idekube_runtime_snapshot_subprocess_memory_peak_bytes` | histogram | shard_id（0.6.5，ADR-0029 补充 0.6.5：RUNNING 快照子进程内存峰值） |
| `idekube_runtime_sidecar_oomkill_total` | counter | shard_id（0.6.5：sidecar 因 OOMKilled 重启次数） |
| `idekube_runtime_revocation_push_failures_total` | counter | shard_id（0.6.3） |
| `idekube_runtime_workload_ca_fingerprints` | gauge | shard_id（0.6.3：bundle 中的 CA 证书数；指纹变化告警，REL-093） |
| `idekube_runtime_gateway_relay_streams` | gauge | shard_id（0.6.3：leader 当前中继的 Gateway 流数） |
| `idekube_runtime_network_policy_enforced` | gauge(0/1) | shard_id（0.6.0，ADR-0029 决策 2） |
| `idekube_runtime_instances` | gauge | shard_id, user_namespace(on/off)（0.6.0，REL-089：实例是否实际启用了 user namespace） |
| `idekube_runtime_shard_reconciled` | gauge(0/1) | shard_id（0.6.0：本 Shard 在当前数据库世代下已对账） |
| `idekube_runtime_supervisor_connect_duration_seconds` | histogram | shard_id, kind(first/recovery)（0.5.0） |
| `idekube_runtime_content_init_duration_seconds` | histogram | shard_id, source, outcome（0.5.0） |
| `idekube_runtime_k8s_pod_phase_total`（Agent 侧） | counter | phase, reason |

`shard_id` 的基数 ≤ 20 × `maxShardsPerCluster`，默认开启。日志与审计携带 `shard_id` 与 `epoch`。

审计：
- `cluster.registered|updated|cordoned|uncordoned|drained|decommissioned`、`cluster.health.changed`；
- `shard.created|updated|cordoned|uncordoned|drained|decommissioned|force_decommissioned|agent_credential_rotated|registration_token_regenerated|scope_conflict`；
- `runtime.agent.lease.acquired|released|lost{epoch}`、`runtime.shard.epoch_regression{dbEpoch, lastKnownEpoch}`（0.3.6）；`cluster.force_decommissioned`（0.3.6）；`shard.agent_credential_rotation_confirmed|old_revoked`（0.3.6）；
- `runtime.orphan.detected|deleted`（实例）、`runtime.cluster.fingerprint_conflict`；
- `runtime.supervisor.connect_denied{reason}`（0.5.0，取代 `register_denied`）；`runtime.workload_identity.issued|denied{reason}`、`runtime.shard.network_policy_not_enforced`、`runtime.shard.reconciled{generation}`（0.6.0）；`runtime.shard.workload_ca_reset{distrustPrevious}`、`runtime.shard.workload_ca_missing`、`runtime.shard.stray_instance_stopped{instanceId}`（0.6.3；删除 `shard.gateway_credential_rotated`；0.6.5 增加 `workspaceId`，供内置邮件通知 owner）；`runtime.shard.stray_instance_stop_unconfirmed{instanceId, nodeName, workspaceId}`、`runtime.snapshot.running_oom{workspaceId}`（0.6.5，ADR-0036/0029 补充 0.6.5）；
- `registry_credential.created|deleted`。

Runbook：主备切换与手动降级、只与控制面分区的 leader 的手动让主（R7）、作用域或配置冲突处置、所有权标签漂移与无主对象收养、**计划内退役**（0.4.0，用户裁决 2：drain → `ListShardWorkspaces` → `ArchiveShardWorkspaces`（必要时 `stop_running`）→ `RetryArchive` → `PurgeShardDeletedWorkspaces` → 处置 `MANUAL_INTERVENTION` 项 → decommission；**明确禁止**以人为断开或停止 Agent、等待失联阈值再强制退役的方式完成退役）、Shard/Cluster 永久丢失（只在 Shard/Cluster 真正丢失时使用强制退役：确认 namespace 或集群已销毁或不可恢复、残留 PVC 的导出与收养）、节点分区与 out-of-service 污点、Agent 的 Helm 升级与回滚、Agent 凭据轮换与应急吊销、DB 故障切换后的 epoch 回退告警处置。

## 12. 一致性测试套件（FR-PLG-006）

任何 `runtime.provider.v1` 实现必须通过：
1. CreateInstance → Watch 收到 RUNNING；DescribeInstance 一致。
2. 重复 CreateInstance（同 idempotencyKey）→ `ALREADY_EXISTS`/幂等成功，不创建第二实例。
3. StopInstance 在 gracePeriod 内终止；期满后删除实例对象并等待其确认消失，不使用绕过节点确认的强制删除。
4. CreateVolume/DeleteVolume 幂等；卷在实例重建后数据保留。
5. 两个不同 `teamId` 实例间 TCP 连接被拒（若声明 `networkIsolation=true`），**包括同一 Shard 作用域内**；同 Team 的两个工作空间实例之间同样被拒（C-010）。
6. ListInstances / ListVolumes 返回本作用域内、本 Shard 的全部带管理标记的实例与卷（含控制面未知的孤儿）；卷带 `volume_id`/`workspace_id`/`team_id`/`shard_id` 标签；**其他 Shard 或作用域外的对象不可见**；`ListUnownedObjects` 返回缺少或带有失效 shard-id 的对象。
7. 断开 Agent 期间实例继续运行；重连后状态一致。
8. GetCapabilities 声明与实际行为一致（如 `snapshot=false` 时 ExecSnapshot 返回 `UNIMPLEMENTED`；`scoped_management=false` 时拒绝非空作用域；`provider_extension_keys` 以外的键被拒；`volume_attachment_observable=true` 时，挂载中的卷经 `DescribeVolume` 一致性读报告 `attached=true`，分离后报告 `false`，0.3.8，REL-057）。
9. 机密只在实例作用域的凭据对象中（0.5.0 改写，INV-RT-007；0.6.0 修订）：Pod spec 中只有 `secretKeyRef`/卷引用与非机密值；ConfigMap、持久卷内容与快照对象中检索不到任何机密值；投射 ServiceAccount token 与 sidecar 的私钥只在 sidecar 中（主容器内读取不到）；实例 Secret 在创建时即带所有者引用；实例终态后其 `idk-pull-*`/`idk-ws-*` 被删除。
10. 工作负载身份（0.6.0 改写，ADR-0028）：`VerifyWorkloadAttestation` 只对该实例这一次运行的证据返回其标识（其他实例的证据、已删除 Pod 的证据、主容器中伪造的证据均被拒）；Agent 与 Gateway 只接受证书中实例标识与目标一致的对端；Pod IP 被另一 Pod 复用后的对端被拒；Supervisor 拒绝不链到 Shard CA 的客户端证书，非当前 Agent 会话上的调用返回 `SESSION_SUPERSEDED`（0.6.3）；Supervisor 的 `:22998` 拒绝非 Gateway 证书（含主容器以 容器访问令牌直连）；Gateway 证书只签发给 `idk-gateway` ServiceAccount 且带本 Shard 标签的 Pod；以外部 fake Provider 运行时，Agent 切换后能重新连接全部 Supervisor（ARCH-081）；证书与证据不能用于访问任何平台或集群 API。
11. 所有权（INV-RT-010）：对其他 Shard 的对象发起 Delete 被拒（Preconditions/标签不符）；不存在集合删除调用。
12. 跨 Team 引用（INV-RT-011）：`CreateInstance` 引用 team-id 不同的卷或他人的拉取 Secret 被拒；透传标签中的保留前缀被剥离。
13. 本地选主（声明 `local_leader_election=true` 时）：两个 Agent 实例并发启动，任一时刻至多一个 leader；leader 失去 Lease 后在 renewDeadline 内停止变更调用；变体：外部 Provider 进程被杀，`AcquireLeadership` 流断开即视为 `LOST`，旧主在 renewDeadline 内停止变更调用（ADR-0015 补充 0.3.6）；保活（0.3.7，ARCH-046）：保持 leadership 达空闲超时的 10 倍以上，期间按 `keepalive_interval` 收到 `HELD`、不出现 `LOST`；无工作空间变化时 `WatchInstances` 按间隔收到 `Keepalive`、不被判失效。
14. Agent 端口暴露（0.3.6，REL-036；0.6.0 修订）：从工作空间实例探测 Agent 的端口，只有证书签发端口 `22990` 可达（0.6.3：中继端口 `22991` 只对本 Gateway Pod 可达），且只接受带有效工作负载证据的 CSR；超大请求与畸形 JWT/CSR 被拒且不影响其他实例的签发（模糊测试）；不存在调试端点。
15. 镜像契约（0.5.0，ADR-0023，A-015）：对每个受支持的 idekube-container 镜像变体，以平台的 Pod 结构启动后：主容器入口未被替换；`/health` 中 `main` 服务健康；平台钩子写出 `home-ready` 且未阻塞 supervisord；home 为空时完成 `/etc/skel` 初始化、非空时不覆盖；`IDEKUBE_ACCESS_TOKEN` 生效（不带请求头访问 `:80` 的服务路径被拒，带则通过）；`:2222` 的 SSH over WebSocket 以 `IDEKUBE_AUTHORIZED_KEYS` 中的公钥登录成功；主容器的安全上下文通过 PSS `baseline`；镜像 `health.json` 的服务表与模板 `services[]` 一致；设置 `IDEKUBE_INIT_HOME=1` 的启动不删除 home 中已有文件；平台钩子安装的 host key 生效。
16. 工作空间入口（0.6.0，ADR-0029）：经 Supervisor 入口访问 IDE、用户端口（含只监听 loopback 的端口）、SSH 与 CLI 隧道成功；不带 Gateway 客户端证书或证书不是本 Shard Gateway 的连接被拒（0.6.3，取代上游令牌）；保留端口作为 `port:<n>`/`tunnel:<n>` 被拒；从非 Gateway 来源连接 `22998`、从非 Agent 来源连接 `22999`、从任何来源连接其他端口都失败；杀死 sidecar 后入口返回 503、kubelet 重启后恢复。

## 13. 验收标准（指针）

AC-RT-*（含 AC-RT-014~032）、AC-NET-011（Shard 模型）、FS-001/002/011/012/021/022/028/034~051、FS-057。
