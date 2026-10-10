# 子系统规格：运行时提供者（runtime）

| 项目 | 值 |
|---|---|
| 标题 | runtime 子系统规格（RuntimeProvider 抽象、Agent、Kubernetes Provider、Supervisor） |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-RT-*](../../01-requirements/functional-requirements.md#rt-运行时提供者), [ADR-0001](../../03-architecture/adr/ADR-0001-runtime-provider-abstraction-and-agent-model.md), [ADR-0006](../../03-architecture/adr/ADR-0006-workspace-reconciliation-model.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0016](../../03-architecture/adr/ADR-0016-instance-identity-bootstrap.md), [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md), [ADR-0019](../../03-architecture/adr/ADR-0019-binaries-and-naming.md), [state-machines §5/§9](../../02-domain/state-machines.md), [invariants INV-RT-*](../../02-domain/invariants.md), C-004, C-006, C-010 |

## 1. 目的

把“在某个承载环境中运行一个工作空间实例”抽象为 `RuntimeProvider` 接口，并提供：Cluster 与 Shard 管理、按 Shard 的 Agent 连接与租约、Kubernetes Provider 参考实现、Supervisor 进程。实现 FR-RT-001 ~ FR-RT-015，以及 FR-NET-011 中的 Shard 模型部分。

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
| **Shard 实体**：`shards` 表、SM-Shard、Provider 作用域、Agent 上报字段、Shard 管理 API；创建或轮换时请求签发 Gateway 服务凭据与 Agent 注册令牌；记录 `gatewayLastSeenAt` | Gateway 进程与路由下发（gateway 子系统）；DNS 记录（A-011）；Shard namespace 的创建（部署方） |
| `shard_leases`（Agent 主与协调者、epoch）、按 Shard 的 Agent 凭据与注册令牌 | 凭据的签发与存储（identity） |
| 按 Shard 对账：孤儿实例的宽限删除（INV-RT-002）与所有权规则（INV-RT-010）；孤儿卷**只检测并上报**（`runtime.orphan.detected{kind=volume}`）；无主对象只登记 | 孤儿卷的分类、宽限与删除决策（storage，FR-STO-008） |
| 控制面侧 `RuntimeAgentService`（Agent 连接终结点、命令/事件流、epoch 校验） | 路由转发（gateway），但提供 tunnel 端点 |
| `idekube-agent` 进程：Provider 宿主、Shard 内本地选主、Supervisor 中继、tunnel 端点、快照数据面执行 | 快照元数据与保留策略（storage） |
| Kubernetes Provider：在 Shard namespace 内编排 Pod/PVC/NetworkPolicy/拉取 Secret/ServiceAccount，注入 Supervisor，执行本地选主 Lease | 镜像构建（NG-002） |
| `idekube-supervisor`：内容初始化、任务、IDE 启动、心跳、端口发现、SSH 服务 | IDE 本身（插件/镜像） |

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
    RELAY[Supervisor Relay<br/>SupervisorService 服务端]
    TUN[Tunnel Endpoint<br/>yamux 到本 Shard 的 Gateway]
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
    INIT[initContainer: 拷贝 supervisor]
    SUP["supervisor (PID 1)"]
    IDEP[IDE 进程]
    SSHD[内置 SSH 服务]
  end
  LE --> CONN & RELAY & TUN
  AEP <--> CONN
  PC --> AEP
  HOST --> k8s
  RELAY <--> SUP
  SUP --> IDEP & SSHD
```

## 4. 拥有的数据

| 表 | 关键列 | 约束 / 唯一写入者 |
|---|---|---|
| `clusters` | id, name, provider_type, region, labels jsonb, status（管理生命周期：PENDING/ACTIVE/CORDONED/DRAINING/DECOMMISSIONED）, snapshot_store_id, provider_config jsonb（跨 Shard 一致的 Provider 配置）, bound_team_ids[], drain_started_at, decommissioned_at | `UNIQUE(name)`；写入者：API。健康与能力为派生视图，不存储 |
| `shards` | id, cluster_id, name, status（ACTIVE/CORDONED/DRAINING/DECOMMISSIONED）, provider_scope, gateway_mode, routing_mode, workspace_domain, path_host, ssh_host, ssh_port, provider_hints jsonb, gateway_last_seen_at, agent_version, protocol_version, capabilities jsonb, agent_last_seen_at, standby_present, conditions jsonb, cluster_fingerprint, drain_started_at, created_at, decommissioned_at | `UNIQUE(cluster_id, name)`；`UNIQUE(cluster_id, provider_scope) WHERE status <> 'DECOMMISSIONED'`（`SCOPE_TAKEN`）；`UNIQUE(workspace_domain) WHERE workspace_domain IS NOT NULL`；`UNIQUE(path_host) WHERE path_host IS NOT NULL`；每 Cluster 非 `DECOMMISSIONED` 行数 ≤ `maxShardsPerCluster` 且 ≥ 1（TX 守卫）；`scopedManagement=false` 的 Provider 每 Cluster 至多 1 行。写入者：管理列由 API 写，Agent 上报列由持流 controller 写 |
| `shard_capacity` | shard_id PK, source（NODE_ALLOCATABLE/SCOPE_QUOTA/INSTANCE_COUNT_ONLY/UNKNOWN）, allocatable_cpu, allocatable_memory_bytes, allocated_cpu, allocated_memory_bytes, running_instances, max_instances, observed_at | 写入者：持流 controller（Agent 上报） |
| `shard_registration_tokens` | id, shard_id, token_hash, expires_at, used_at | 一次性；写入者：API |
| `shard_leases` | shard_id PK, agent_instance_id, local_term, holder_id, epoch, expires_at | ADR-0018 §5；写入者：持流 controller（条件 UPDATE） |
| `registry_credentials` | id, scope, owner_ref, registry, username_enc, password_enc | FR-RT-007 |
| `runtime_commands` | id, cluster_id, shard_id, epoch, kind, payload jsonb, idempotency_key, status, created_at, acked_at, result jsonb | 命令日志：审计与换主后的比对（不盲目重放） |

Supervisor **无持久状态**。Agent 的业务状态不持久化（对账时从集群读取）。它唯一持久化的是自身的平台组件凭据：Shard 内的 leader 兑换注册令牌后，以 create-only 方式写入 Shard namespace 的 K8s Secret `idk-agent-credential`，备用只读。这属于 NFR-SEC-010 第 (3) 类平台组件凭据，不是工作空间机密（用户 2026-10-10 裁决接受）。

## 5. 功能细节

### 5.1 Agent 连接与协议

- Agent 启动后先参与 Shard 内本地选主（§5.5）。只有 leader 继续以下流程：`Register`（首次，用该 Shard 的注册令牌）→ 获得 `agentCredential`（长期 token，subjectRef = shardId，可轮换）→ `Connect` 双向流 → `Hello{shardId, agentInstanceId, localTerm, configDigest, clusterFingerprint}` → 控制面以条件 UPDATE 获取 `shard_leases` 并返回 `epoch`。
- 流上消息：
  - 控制面 → Agent：`Command{id, epoch, kind, payload, deadline}`。
  - Agent → 控制面：`Ack{commandId}`、`Event{epoch, InstanceEvent|VolumeEvent|SnapshotEvent}`、`Heartbeat{capacity, health, standbyPresent}`、`SupervisorMessage{instanceId, ...}`。
- epoch fencing（INV-RT-009）：Agent 拒收 `epoch` 低于已知值的命令（`STALE_EPOCH`），控制面丢弃低 epoch 的事件；`deadline` 已过的命令直接丢弃。
- 版本协商：`protocolVersion` 主版本必须相同，次版本取交集特性。不兼容 → 该 Shard condition `IncompatibleAgent`，拒绝命令。能力位 `shardScopedOwnership`、`epochFencing` 进入协商；Cluster 有多个非 `DECOMMISSIONED` Shard 时，拒绝缺少这些能力的 Agent。
- 配置一致性：Agent 校验 `ShardConfig.providerScope` 与本地配置（K8s：Agent 配置的 namespace）一致，并上报 Cluster 级 Provider 配置的摘要。任一不一致 → Shard condition `ConfigDrift`，Agent 拒绝服务。
- 重连：指数退避 1 s → 30 s。同一 `agent_instance_id` 改连其他 controller 时，可在租约有效期内快速重新获取（只换 holder，epoch 加 1，Supervisor 不迁移）。重连后控制面先发 `Resync`，Agent 回本 Shard 的全量 `ListInstances/ListVolumes`。换主后不盲目重放 `runtime_commands`，在 Resync 之后由 reconcile 重新推导。
- 命令传递语义：at-least-once；Agent 以 `idempotencyKey` 去重（内存 LRU + Provider 自身幂等）。
- 心跳：Agent 每 15 s 一次；控制面 60 s 未收到 → 该 Shard 的 Agent 连通性为 `UNREACHABLE`。时序预算见 ADR-0018 §5（均为 A-012 可校准项）。
- Shard 配置下发：`RegisterResponse.config` 与 `UpdateConfig` 命令携带本 Shard 的 `ShardConfig`（作用域、`gatewayMode`、tunnel 模式时本 Shard Gateway 的隧道端点、Cluster 级 Provider 配置）。Agent 只对本 Shard Gateway 的每个副本建立隧道（ADR-0018 §12）。
- 实例身份校验突发（切换后全部 Supervisor 重连）：Agent 侧有 Register 并发上限，首次注册优先于恢复；incarnation 未变的恢复只重建流，不重发机密。

### 5.2 Kubernetes Provider 映射

| 抽象 | K8s 对象 | 说明 |
|---|---|---|
| Shard 作用域 | 一个 `Namespace`（名称 = `providerScope`），**由部署方预先创建**，Agent 不创建、不修改、不打标签 | Agent 默认部署在同一 namespace（OQ-046）。namespace 级对象：默认拒绝的 `NetworkPolicy`（只允许来自本 Shard Gateway/Agent 的入站，放行来源同时用 namespaceSelector 与 podSelector；工作空间之间互访一律拒绝，C-010）；按 Team 生成的出站 `NetworkPolicy`（以 `idekube.io/team-id` 选择，按 Team 策略允许 DNS + 互联网 / 拒绝 / 白名单）；`LimitRange`；可选 `ResourceQuota`（按 Shard，OQ-049） |
| 所有权标签 | 所有 Provider 创建的对象 | `idekube.io/managed-by=idekube-agent`、`idekube.io/cluster-id`、`idekube.io/shard-id`，再加 `instance-id`/`volume-id`/`snapshot-id` 中适用的一个（INV-RT-010）；透传标签剥离 `idekube.io/` 前缀（INV-RT-011） |
| Instance | `Pod idk-ws-<instanceId>` | 标签 `idekube.io/workspace-id`、`idekube.io/instance-id`、`idekube.io/team-id`、`idekube.io/owner-id`、`idekube.io/shard-id`；`restartPolicy: Never`；`terminationGracePeriodSeconds: 30`；`securityContext: runAsNonRoot, seccompProfile RuntimeDefault, allowPrivilegeEscalation false, capabilities drop ALL`（`restricted` PSS）；`serviceAccountName: idk-workspace`；`automountServiceAccountToken: false`；创建前校验所挂 PVC 的 `team-id`/`workspace-id` 与请求一致（INV-RT-011） |
| 实例身份证明（ADR-0016） | 每个 Shard namespace 一个 `ServiceAccount idk-workspace`（**不绑定任何 RBAC**）；Pod 显式挂载 projected `serviceAccountToken` 卷：`audience` = `instanceIdentity.audience`（默认 `idekube-agent`），`expirationSeconds: 600`，只读挂载到 `/var/run/idekube/identity/token`；环境变量 `IDEKUBE_IDENTITY_PROOF_FILE` 指向该路径 | token 由 kubelet 经 TokenRequest 签发并自动轮换，不入 etcd、不是 Secret 对象、绑定 Pod，Pod 删除即失效；audience 不是 API server，无法访问 kube-apiserver（INV-RT-008）；Agent 以 TokenReview 校验（§5.3） |
| Supervisor 注入 | `initContainer` 从 `idekube-supervisor` 镜像（Cluster 级 Provider 配置 `supervisorImage`）复制二进制到 `emptyDir /.idekube/bin`，保持原名 `idekube-supervisor` | 工作空间容器 `command: ["/.idekube/bin/idekube-supervisor", "run"]`（A-007，ADR-0019） |
| Volume | `PersistentVolumeClaim idk-vol-<volumeId>`（CSI 驱动支持时为 `ReadWriteOncePod`，否则 `ReadWriteOnce` [Assumption，ADR-0018 §3]；StorageClass 来自 Cluster 级 Provider 配置），标签 `idekube.io/volume-id`、`idekube.io/workspace-id`、`idekube.io/team-id`、`idekube.io/shard-id` | 挂载到 `/workspace`（`persistentDir`）；标签用于所有权判定与孤儿卷分类（FR-STO-008） |
| 实例地址 | Pod IP + Supervisor 端口 `22999`（HTTP/WS）、`22998`（SSH） | 不创建 Service（减少对象）；`direct` 模式 Gateway 直连 Pod IP；`tunnel` 模式经本 Shard 的活跃 Agent |
| 镜像凭据 | `Secret type kubernetes.io/dockerconfigjson idk-pull-<instanceId>`，`ownerReferences` 指向 Pod（随 Pod 回收） | 平台/Team/用户凭据合并。这是平台在 Shard namespace 中为工作空间创建的**唯一**一类 Secret（kubelet 拉取镜像只能读取 Secret），不属于工作空间机密环境变量（NFR-SEC-010 (2)）；名称由 instanceId 推导，Pod 只引用自己的拉取 Secret（INV-RT-011）。namespace 中另有 Agent 自身凭据 Secret `idk-agent-credential`（§4，INV-RT-007） |
| 机密 env、git 凭据、实例 token、工作空间 token | **不**写入任何 Secret、ConfigMap、Pod spec 或卷；由 Agent 在 Supervisor `Register` 后经本地 gRPC 下发，只存在于 Agent 与 Supervisor 内存，由 Supervisor 注入其启动的进程环境 | 避免 etcd、节点磁盘与 Pod 对象中留存（NFR-SEC-010 (1)，INV-RT-007） |
| WorkspaceClass | `resources.requests/limits`；`providerHints["kubernetes.nodeSelector"]`、`tolerations`、`runtimeClassName`、`priorityClassName`；`extendedResources` → `limits["nvidia.com/gpu"]` | FR-RT-010 |
| 隔离 `dedicated-nodes` | class 的 nodeSelector + tolerations 指向 Team 专属节点池 | NFR-ISO-003 |
| 实例观察 | Pod Informer（限本 namespace，标签选择 `shard-id=本 Shard`）→ `InstanceEvent{phase, reason}`；`Waiting.Reason=ErrImagePull/ImagePullBackOff` → `FAILED(ImagePullFailed)`；`Failed/Succeeded` → `STOPPED/FAILED`；Pod `Ready=False` 且 reason 为节点失联 → `Unreachable` | FR-RT-008；不依赖 Node 读权限 |
| 快照执行 | `Job idk-snap-<snapshotId>`：使用 Cluster 级 Provider 配置中的 supervisor 镜像（`supervisorImage`），运行 `idekube-supervisor snapshot`（快照辅助实例，ADR-0019）；挂载 PVC（RWO/RWOP 要求 Pod 已停止；RUNNING 快照由 Supervisor 执行），带所有权标签。辅助 Pod 不持有任何凭据：它与工作空间 Pod 一样使用 `idk-workspace` ServiceAccount 与投射 token；Agent 连接辅助 Pod（NetworkPolicy 仅允许 Agent 访问）后，辅助 Pod 出示 token，Agent 经 `VerifyInstancePeer`（subject = snapshotId）校验对端为该 Job 的 Pod，再推送短期预签名上传/下载 URL（仅内存）；Store 不支持预签名时数据流经 Agent 上传 | FR-STO-002, NFR-SEC-010, ADR-0016, ADR-0019 |
| 本地选主（§5.5） | `coordination.k8s.io/v1 Lease idk-agent-leader`（Shard namespace 内） | Role 可授权；leaseDuration 默认 15 s、renewDeadline 10 s [Assumption，A-012] |
| 容量 | 有只读 nodes 权限（`agent.rbac.readNodes`，默认开启 [Assumption]）→ `NODE_ALLOCATABLE`；否则 namespace 有 ResourceQuota → `SCOPE_QUOTA`；否则 → `INSTANCE_COUNT_ONLY` | ADR-0018 §9 |

**Agent 所需 RBAC**（NFR-SEC-011；下限随 OQ-044 复核）：
- Shard namespace 内的 **Role**：pods（全部）、persistentvolumeclaims、secrets（创建/删除 `idk-pull-*`；读写自身凭据 `idk-agent-credential`）、serviceaccounts（create/get，仅 `idk-workspace`；不创建任何 RoleBinding）、networkpolicies、jobs、events（read）、`coordination.k8s.io/leases`（`idk-agent-leader`）。
- **集群级**：`tokenreviews: create`（ADR-0016；TokenReview 是集群级资源，只能经 ClusterRoleBinding 授予）；可选的 nodes get/list/watch（容量）。
- Agent **不**需要 namespaces 的任何权限。
- Helm Chart 生成上述 Role、ClusterRole 与绑定，并在安装时自检：用 `kubectl auth can-i` 核对清单，并核对“除 Agent 外无人能在该 namespace create pods、get/list secrets、exec”这一平台独占前提（NFR-ISO-003）。

### 5.3 Supervisor 行为

```
supervisor run:
  1. 读取环境: IDEKUBE_INSTANCE_ID, IDEKUBE_AGENT_ENDPOINT（本 Shard 的 Agent Service，只指向活跃 Agent）, IDEKUBE_AGENT_CA（Agent 的 CA 证书，公开信息）, IDEKUBE_IDENTITY_PROOF_FILE（身份证明文件路径，路径本身不是机密）；Pod spec 中不含任何凭据
  2. 连接 Agent（以 IDEKUBE_AGENT_CA 校验 Agent 的 TLS 证书）→ 重新读取身份证明文件（应对 kubelet 轮换）→ Register{instanceId, identityProof} → Agent 经 Provider `VerifyInstancePeer` 校验（K8s：TokenReview，见下）并核对 Shard 归属 → 收到 InstanceSpec{persistentDir, source, gitCredential(短期), snapshotRef?, ide, env(含 secret), instanceToken, workspaceToken, tasks?}，全部只存在于内存
  3. 内容初始化 (contentInit):
       - source=REPOSITORY & 卷为空: git clone (credential helper 从内存提供 token) → checkout ref
       - source=SNAPSHOT 或 RESTORING: 已由 RestoreVolume 完成, 校验 marker 文件
       - 卷非空 (热启动): 跳过
  4. 读取 <repo>/.idekube.yaml → ReportConfig → 收到 ResolvedConfig
  5. 启动 IDE (ide.provider 定义的 launchCommand, 监听 127.0.0.1:<idePort>), 反代到 :22999 并附加认证 (校验 Gateway 带来的实例 token/用户头)
  6. 执行 tasks: init (首次) 然后 command (每次), 输出写入 /workspace/.idekube/logs 并流式 Log 到 Agent
  7. 就绪探针通过 → Status{ideReady=true}
  8. 循环: Heartbeat 30s (活动来源: IDE WebSocket 活动、SSH 会话、tunnel、终端输出)；端口扫描 (/proc/net/tcp) 5s → Status{ports}
  9. SIGTERM / Shutdown: 通知 IDE 保存 → 停止 tasks → sync → exit 0 (gracePeriod 内)
  10. Agent 以 NOT_PRIMARY 关闭流或连接断开: 全抖动指数退避后重新 Register（incarnation 未变时只重建流, 不重新下发机密）
```

- 内置 SSH 服务：监听 `:22998`，仅信任携带有效实例 token 的 Gateway 连接（Gateway 完成用户认证后以 `IDEKUBE-GW` 协议头 + token 建立连接 [假设实现方式]）；用户 shell 以工作空间用户运行。
- Supervisor 自身 API 仅对 Agent（已建立的本地 gRPC 流）与 Gateway（实例 token）开放。工作空间内进程可访问 `localhost:22999/_idk/` 的有限端点（端口暴露、通知），需 `IDEKUBE_WORKSPACE_TOKEN`（CLI 在工作空间内使用）；该令牌由 Supervisor 注入其启动的进程环境，不出现在 Pod spec、Secret 或磁盘上（NFR-SEC-010）。
- Supervisor 在容器内重启或与 Agent 重连时，以同样方式重新读取身份证明并 `Register`。同一 Pod UID 允许重复 Register；其他 Pod 冒用该 instanceId 会被拒（`VerifyInstancePeer` 失败），并审计 `runtime.supervisor.register_denied`（含连接对端地址，仅供排查）。
- **Kubernetes 的校验步骤**（`VerifyInstancePeer`，ADR-0016；0.3.4 补充 Shard 归属）：
  1. 以 `TokenReview{spec.token = identityProof, spec.audiences = [instanceIdentity.audience]}` 校验。
  2. 要求 `status.authenticated=true`、`status.audiences` 含平台 audience、`status.user.username = system:serviceaccount:<本 Shard 的 namespace>:idk-workspace`。
  3. 从 `status.user.extra` 取 `authentication.kubernetes.io/pod-name` 与 `authentication.kubernetes.io/pod-uid`，与 Provider 在本 Shard namespace 内读到的该实例当前 Pod（`idk-ws-<instanceId>`；快照辅助为 `idk-snap-<snapshotId>` Job 的 Pod）比对：名称、UID 一致，且该 Pod 的 `cluster-id`/`shard-id`/`instance-id` 标签与请求一致，才通过。
  4. 返回 Pod UID 作为 `instance_incarnation`；控制面在首次通过时固定该值，此后不一致即拒绝下发（INV-IAM-006）。
  5. **不以 Pod IP 作为身份依据，也不做 IP 附加检查**（NAT、代理、服务网格下 IP 不可靠，附加检查只会带来误拒）。
- **其他 Provider**（如 Docker 主机）必须提供等价的实例身份证明：由 Provider 或其宿主平台签发、绑定实例的这一次运行、短期有效、不进入持久存储（至多存在于实例内的内存文件系统）、可由 Provider 校验、不能访问底层平台管理 API。具体机制在各自的设计补充中说明，并须通过一致性测试第 10 项。
- **已接受的残余风险**（用户 2026-10-10 裁决）：工作空间内的用户代码能读取投射 token（与 Supervisor 同一容器）。它只能证明“我是这个 Pod”，最多换到该用户自己工作空间的实例 token 与机密，而这些用户本来就有权访问；它不能访问集群 API，不能冒充其他实例，Pod 删除后即失效。用户认为 Supervisor 身份引导设计存疑，随 OQ-044 复核。

### 5.4 Cluster 与 Shard 生命周期操作

| 操作 | 行为 |
|---|---|
| `create-cluster` | 校验名称；创建 Cluster（`PENDING`）与 `default` Shard（作用域由请求指定，`SCOPE_TAKEN` 校验）；为 `default` Shard 签发 Agent 注册令牌与 Gateway 服务凭据（仅返回一次）与 Helm 命令 |
| `cordon` / `uncordon`（Cluster） | Cluster `CORDONED`：Scheduler 不选该 Cluster 的任何 Shard；已有卷的工作空间仍可启动 [Assumption] |
| `drain`（Cluster） | `DRAINING`：global 持有者写各工作空间的 `desiredState=STOPPED`（`AutoStopped/ClusterDrain`）与通知标记，Notify（10 min 倒计时）与 Provider 调用由各 Shard 租约持有者执行；全部 Shard 的实例停止后回 `CORDONED` |
| `decommission`（Cluster） | 要求 `CORDONED` 且全部 Shard 无运行实例、无 `READY` 卷（或 `--force` 并确认数据丢失）；全部 Shard 的 Agent 失联超过阈值时可 `--force` |
| `create-shard` | 校验 Shard 数上限、作用域唯一（`SCOPE_TAKEN`）、Provider 支持作用域（`SCOPE_UNSUPPORTED`）、域名/主机唯一；创建 `ACTIVE` Shard（Agent 连通性 `PENDING`）；签发 Agent 注册令牌与 Gateway 服务凭据（仅返回一次），并返回 Helm 命令与逐 Shard 前置清单（P2：多 Shard，OQ-045） |
| `cordon-shard` / `uncordon-shard` | `CORDONED` 的 Shard 不再被 Scheduler 选为新绑定；已绑定工作空间不受影响 |
| `drain-shard` | `DRAINING`（FR-RT-015）：通知 → 停止（`AutoStopped/ShardDrain`）→ 排空归档（FR-WS-023）；无绑定工作空间后回 `CORDONED` |
| `decommission-shard` | 守卫：无绑定工作空间、作用域内本 Shard 的孤儿已登记或清理、不是该 Cluster 最后一个非 `DECOMMISSIONED` Shard；吊销其 Gateway 与 Agent 凭据；停止路由下发 |
| `force-decommission-shard` | 需显式确认数据丢失；同一事务内按 SMR-09 处置其工作空间（`ARCHIVED` 或 `FAILED(ShardLost)`）；吊销凭据；只影响该 Shard |
| `regenerate-shard-registration-token` | 作废旧令牌，签发新的一次性令牌（用于令牌过期或“兑换后、持久化前崩溃”） |
| `rotate-shard-agent-credential` / `rotate-gateway-credential` | 为 Shard 签发新的 Agent / Gateway 凭据，旧凭据 24 h 后失效 |

### 5.5 Shard 内主备与本地选主（ADR-0018 §4）

- 开启备用（Helm `agent.standby.enabled`，默认 true [Assumption]）时，同一 Shard namespace 内运行 2 个 Agent 副本，经 Provider 能力 `localLeaderElection` 选主（K8s：Lease `idk-agent-leader`）。
- **只有 leader** 可以：兑换注册令牌并以 create-only 写入 `idk-agent-credential`（备用轮询读取）；建立控制面流；受理 Supervisor `Register`；建立隧道；保持 readiness=true。备用不连控制面、不 ready。
- 失去 leadership（续约失败、被抢占）时立即依次执行：停止发起任何变更调用 → 以 `NOT_PRIMARY` 关闭全部 Supervisor 流与隧道 → readiness 置 false → 进程退出，由 Deployment 重启为备用。单次 K8s 调用的超时须小于 renewDeadline 的余量。
- 控制面整体不可达时，leader 不变，继续中继 Supervisor 并缓冲心跳（NFR-AVL-003）。
- 只有 leader 与控制面分区时，备用无法上位，该 Shard 被判 `UNREACHABLE`，计时器按 state-machines §1.4 处理。
- 备用关闭，或 Provider 不支持 `localLeaderElection` 时，不选主，单个 Agent 由 Deployment 重启恢复。
- `agent_instance_id` = Pod UID + 进程启动随机数。
- 指标 `idekube_agent_role{shard_id, role}` 中，同一 Shard 自报 `active` 的实例数 > 1 → 告警。

### 5.6 按 Shard 的对账与所有权（INV-RT-010）

- Resync 只列出本作用域内 `shard-id = 本 Shard` 的对象。
- 控制面认为存在、列表中缺失的实例：先按确定性名称直读——不存在才判 `InstanceLost`（T9）；存在但标签不符则置 condition `OwnershipConflict`。
- 列表中出现、控制面不认识的实例：按 `instance-id` 全局查找。属于其他 Shard 的归 `CONFLICT`，告警且永不自动删除；确属孤儿的，在 `orphanGracePeriod` 后删除，并受按 Shard 的批量阈值约束（`orphanInstanceBatchThreshold`，默认为本 Shard 实例数的 20% [Assumption]）。
- 控制面中已是终态的实例，若仍有残留 Pod，立即删除。
- 删除一律先读后删，带 `Preconditions{UID, ResourceVersion}`；禁止 DeleteCollection 与按 selector 删除。
- 无主对象（`UNLABELED`：缺 shard-id；`UNOWNED`：shard-id 不属于任何非 `DECOMMISSIONED` Shard）由 global 任务经 `ListUnownedObjects` 发现，只登记（`runtime.orphan.detected{kind, ownership=unlabeled|unowned}`）、计指标、告警。
- 孤儿 PVC 一律只上报，交 storage 按 Shard 分类处置（FR-STO-008）。

## 6. 配置项

控制面：
```yaml
runtime:
  agentEndpoint: controller.example.com:9443       # Agent 出站地址（TLS）
  heartbeatTimeout: 60s
  resyncInterval: 60s
  shardLeaseTTL: 30s                               # ADR-0018 §5 时序预算 [Assumption]
  shardLeaseMargin: 5s
  orphanGracePeriod: 10m                           # 孤儿实例；孤儿卷见 storage.orphanVolumeGC
  orphanInstanceBatchThreshold: 0.2                # 按 Shard，占本 Shard 实例数比例 [Assumption]
  maxShardsPerCluster: 4                           # [Assumption]（ADR-0011）
  maxInstancesPerShard: 2000                       # NFR-SCA-006 [Assumption]
  maxDeadlineExtension: 2h                         # Shard 失联时过渡态截止时间的累计顺延上限 [Assumption]
  shardDrainNoticePeriod: 72h                      # pinned 工作空间的排空通知期 [Assumption]
  gatewayStaleAfter: 60s                           # Shard 的 Gateway 超过该时长未连接视为离线（仅影响打分与告警）
  registrationTokenTTL: 24h
  protocolVersion: "1.0"
  minAgentVersion: "0.1.0"
```

Cluster 级 Provider 配置（DB，经 `ShardConfig` 下发；Agent 上报摘要校验，ADR-0018 §1）：
```yaml
providerConfig:
  kubernetes:
    storageClass: fast-ssd
    supervisorImage: ghcr.io/idekube-project/idekube-supervisor:0.1.0      # 每个二进制一个镜像仓库；tag 固定
    podSecurityStandard: restricted
    defaultEgressPolicy: allow-internet    # allow-internet | deny | allow-list
    imagePullPolicy: IfNotPresent
    workspaceUID: 33333
    instanceIdentity:                      # ADR-0016
      serviceAccountName: idk-workspace    # 每 Shard namespace 一个，不绑定任何 RBAC
      audience: idekube-agent              # 平台专用 audience；同一集群接入多个平台安装时须不同
      expirationSeconds: 600               # K8s 允许的最小值，kubelet 自动轮换
    preferReadWriteOncePod: true           # CSI 支持时使用 RWOP [Assumption]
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
  rbac:
    readNodes: true                        # 只读 nodes（容量来源），可关闭 [Assumption]
  provider:
    type: kubernetes
  # 0.3.4：namespaceStrategy/namespacePrefix 取消（一个 Shard 一个 namespace）；Cluster 级 Provider 配置改由控制面下发
  snapshot:
    concurrency: 4                         # 0.3.5：不再单独配置辅助镜像，辅助 Job 使用 Cluster 级 supervisorImage（ADR-0019）
  heartbeatInterval: 15s
  registerConcurrency: 50                  # Supervisor Register 并发上限 [Assumption]
```

## 7. 依赖

workspace（事件消费者）、storage（SnapshotStore 配置下发到 Agent；孤儿卷）、identity（Agent/Gateway/实例凭据签发）、gateway（tunnel）、plugin-framework（外部 Provider）、observability。

## 8. 生命周期

- 控制面：启动后监听 Agent 连接；连接建立且 `Hello` 校验通过 → 以条件 UPDATE 获取 `shard_leases`（带 epoch）→ 启动该 Shard 的 Resync 与 reconcile；续约失败须在 `shardLeaseTTL − shardLeaseMargin` 内关闭该 Shard 的流。
- Agent：启动 → 本地选主（备用关闭时跳过）→ leader 注册/连接 → Resync → 服务。SIGTERM 时依次：停止接受命令 → 完成或放弃进行中的命令（≤ 30 s）→ 关闭 Supervisor 流与隧道 → 显式释放本地 Lease 与 Shard 租约（备用随即接管）。
- Supervisor：见 §5.3。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 某 Shard 的活跃 Agent 断连 | 控制面：60 s 后该 Shard 的 Agent 连通性为 `UNREACHABLE`，其工作空间 condition `AgentUnreachable`，Cluster 健康派生为 `DEGRADED`；Agent：本地缓存心跳、继续中继 Supervisor；重连后 Resync（FR-RT-012）；同 Cluster 其他 Shard 不受影响（FS-034） |
| 活跃 Agent 进程崩溃或被驱逐（开启备用） | 备用在本地 Lease 过期后成为 leader，兑换已有凭据并连接控制面，epoch 加 1，Resync；Supervisor 收到断流后退避重连（NFR-AVL-008，FS-002） |
| 旧主与控制面分区但仍存活 | 旧主仍是本地 leader，备用不上位；该 Shard `UNREACHABLE`，计时器暂停；不会出现双 ready（FS-035） |
| 旧主迟到执行命令 | 低 epoch 命令被拒；已发出的 K8s 调用受单次超时约束；所产生的、控制面视为终态的实例的 Pod 立即删除，且不会收到 InstanceSpec；RWOP 阻止同节点双挂载（FS-036） |
| controller 停顿或与 DB 部分分区 | 续约失败的 controller 关闭流；Agent 改连其他副本，快速重新获取（只换 holder），旧 controller 的命令因 epoch 过低被拒（FS-037） |
| Provider 调用失败（K8s API 不可达） | Agent 回 `Event{error}`；控制面退避重试；连续失败 → Shard condition `ProviderUnavailable` |
| Pod 被人工删除 | Informer → `InstanceEvent{STOPPED, reason=Deleted}` → Workspace `FAILED(InstanceLost)`；若 desired=STOPPED → STOPPED |
| Pod 所有权标签被改或丢失 | 不判 `InstanceLost`、不删除；condition `OwnershipConflict` 或登记 `UNLABELED`，告警（FS-041） |
| 节点失联 | `Unreachable` condition；K8s 自身 5 min 后驱逐 → 按“Pod 被人工删除”处理 |
| Supervisor 崩溃 | 容器退出 → Pod Failed → 实例 FAILED |
| 外部 Provider 插件不可达 | Agent 上报 `health=UNHEALTHY` → Shard condition `ProviderUnavailable`；现有实例状态由上次观察保持 |
| 注册令牌被重用 | 第二次注册拒绝 `ALREADY_USED`；审计。leader 兑换后、持久化凭据前崩溃 → 管理员 `regenerate-shard-registration-token`（runbook） |
| 作用域或配置不一致 | Shard condition `ConfigDrift`，Agent 拒绝服务；两个 Cluster 上报相同集群指纹与作用域 → `fingerprint_conflict` 告警（FS-040） |
| 某 Shard 的 Gateway 全部离线 | Shard `status` 不变；`gatewayLastSeenAt` 过期 → Scheduler 降低该 Shard 打分并告警（FS-028）；其他 Shard 不受影响 |
| 发现孤儿 PVC | 不删除；发 `runtime.orphan.detected{kind=volume, shardId, labels}` 交 storage 登记与分类（FR-STO-008） |
| 切换后 Supervisor 集中重新注册 | Register 并发上限 + 全抖动退避；首次注册优先；TokenReview 返回 429 时退避（FS-038） |
| TokenReview 不可用（kube-apiserver 故障）/ 身份证明过期或不匹配 | `Register` 被拒，Supervisor 指数退避重试；新实例停在 `PROVISIONING`，直到恢复或超时 `FAILED(ProvisioningTimeout)`；已建立流的实例不受影响，但期间断开重连的实例无心跳 → `Unreachable`（FS-005 路径）；冒用 → 拒绝并审计（FS-031） |
| Shard 永久丢失 | 管理员 `force-decommission-shard`（SMR-09，FS-044） |

## 10. 并发规则

- 每个 Shard 任一时刻至多一条持有 `shard_leases` 的 Agent 流（INV-RT-009）。控制面收到同 Shard 的第二条流时，按 `local_term` 与租约判断：任期更高者替换旧流（epoch 加 1，旧流被关闭）；否则拒绝，返回 `LEASE_HELD_BY_OTHER_AGENT`。
- 命令以 `commandId` 顺序发出，允许 Agent 并行执行（不同实例）；同一实例的命令由 Agent 串行化；每条命令带 epoch 与 deadline。
- Resync 期间暂缓下发新命令（Stop/Delete 除外）。
- 协调所有权：`workspace.shardId` 非空 → 该 Shard 租约持有者；否则 → `global_lease` 持有者（ADR-0018 §5）。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_cluster_health` | gauge(枚举→0/1，派生) | cluster_id, health |
| `idekube_shard_capacity_cpu_cores` / `_memory_bytes` | gauge | shard_id, kind(allocatable/allocated), source |
| `idekube_shard_running_instances` | gauge | shard_id |
| `idekube_agent_connected` | gauge | shard_id |
| `idekube_agent_role` | gauge | shard_id, role(active/standby) |
| `idekube_agent_standby_present` | gauge(0/1) | shard_id |
| `idekube_agent_lease_epoch` | gauge | shard_id |
| `idekube_agent_failovers_total` | counter | shard_id, reason |
| `idekube_agent_reconnects_total` | counter | shard_id |
| `idekube_agent_supervisor_streams` | gauge | shard_id, role |
| `idekube_runtime_stale_epoch_rejections_total` | counter | shard_id, side(agent/control_plane) |
| `idekube_runtime_command_duration_seconds` | histogram | shard_id, kind, outcome |
| `idekube_runtime_event_lag_seconds` | histogram | shard_id（NFR-SCA-006） |
| `idekube_runtime_orphans_total` | counter | shard_id, kind |
| `idekube_runtime_ownership_conflicts` | gauge | shard_id, kind |
| `idekube_runtime_unowned_objects` | gauge | cluster_id, kind, ownership(unlabeled/unowned) |
| `idekube_shards` | gauge | cluster_id, status |
| `idekube_shard_gateway_connected` | gauge(0/1) | shard_id |
| `idekube_runtime_identity_verifications_total` | counter | shard_id, subject(instance/snapshot_helper), outcome |
| `idekube_supervisor_register_duration_seconds` | histogram | shard_id, kind(first/recovery) |
| `idekube_supervisor_heartbeats_total` | counter | shard_id |
| `idekube_k8s_pod_phase_total`（Agent 侧） | counter | phase, reason |

`shard_id` 的基数 ≤ 20 × `maxShardsPerCluster`，默认开启。日志与审计携带 `shard_id` 与 `epoch`。

审计：
- `cluster.registered|updated|cordoned|uncordoned|drained|decommissioned`、`cluster.health.changed`；
- `shard.created|updated|cordoned|uncordoned|drained|decommissioned|force_decommissioned|gateway_credential_rotated|agent_credential_rotated|registration_token_regenerated|scope_conflict`；
- `runtime.agent.lease.acquired|released|lost{epoch}`；
- `runtime.orphan.detected|deleted`（实例）、`runtime.cluster.fingerprint_conflict`；
- `runtime.supervisor.register_denied{reason}`；
- `registry_credential.created|deleted`。

Runbook：主备切换与手动降级、作用域或配置冲突处置、所有权标签漂移与无主对象收养、Shard 永久丢失。

## 12. 一致性测试套件（FR-PLG-006）

任何 `runtime.provider.v1` 实现必须通过：
1. CreateInstance → Watch 收到 RUNNING；DescribeInstance 一致。
2. 重复 CreateInstance（同 idempotencyKey）→ `ALREADY_EXISTS`/幂等成功，不创建第二实例。
3. StopInstance 在 gracePeriod 内终止；超时 force。
4. CreateVolume/DeleteVolume 幂等；卷在实例重建后数据保留。
5. 两个不同 `teamId` 实例间 TCP 连接被拒（若声明 `networkIsolation=true`），**包括同一 Shard 作用域内**；同 Team 的两个工作空间实例之间同样被拒（C-010）。
6. ListInstances / ListVolumes 返回本作用域内、本 Shard 的全部带管理标记的实例与卷（含控制面未知的孤儿）；卷带 `volume_id`/`workspace_id`/`team_id`/`shard_id` 标签；**其他 Shard 或作用域外的对象不可见**；`ListUnownedObjects` 返回缺少或带有失效 shard-id 的对象。
7. 断开 Agent 期间实例继续运行；重连后状态一致。
8. GetCapabilities 声明与实际行为一致（如 `snapshot=false` 时 ExecSnapshot 返回 `UNIMPLEMENTED`；`scoped_management=false` 时拒绝非空作用域）。
9. 实例与快照辅助对象中不含任何凭据：除镜像拉取 Secret 外，Provider 创建的集群对象（Pod spec、ConfigMap、Secret、卷内容）中检索不到 `CreateInstanceRequest` 之外下发的任何机密（INV-RT-007）。
10. `VerifyInstancePeer`：该实例当前运行出示的身份证明通过；其他实例的证明、伪造或过期的证明、已删除实例的证明、其他 Shard 实例的证明均失败；身份证明不能用于访问底层平台的管理 API（K8s：投射 token 访问 kube-apiserver 返回 401）。
11. 所有权（INV-RT-010）：对其他 Shard 的对象发起 Delete 被拒（Preconditions/标签不符）；不存在集合删除调用。
12. 跨 Team 引用（INV-RT-011）：`CreateInstance` 引用 team-id 不同的卷或他人的拉取 Secret 被拒；透传标签中的保留前缀被剥离。
13. 本地选主（声明 `local_leader_election=true` 时）：两个 Agent 实例并发启动，任一时刻至多一个 leader；leader 失去 Lease 后在 renewDeadline 内停止变更调用。

## 13. 验收标准（指针）

AC-RT-*（含 AC-RT-014~019）、AC-NET-011（Shard 模型）、FS-001/002/011/012/028/034~045。
