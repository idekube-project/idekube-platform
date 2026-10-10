# 子系统规格：运行时提供者（runtime）

| 项目 | 值 |
|---|---|
| 标题 | runtime 子系统规格（RuntimeProvider 抽象、Agent、Kubernetes Provider、Supervisor） |
| 状态 | Draft |
| 版本 | 0.3.2 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-RT-*](../../01-requirements/functional-requirements.md#rt-运行时提供者), [ADR-0001](../../03-architecture/adr/ADR-0001-runtime-provider-abstraction-and-agent-model.md), [ADR-0006](../../03-architecture/adr/ADR-0006-workspace-reconciliation-model.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0016](../../03-architecture/adr/ADR-0016-instance-identity-bootstrap.md), [state-machines §5/§9](../../02-domain/state-machines.md), [invariants INV-RT-*](../../02-domain/invariants.md), C-004, C-006, C-010 |

## 1. 目的

把"在某个承载环境中运行一个工作空间实例"抽象为 `RuntimeProvider` 接口；提供 Cluster 与 Shard 管理、Agent 连接管理、Kubernetes Provider 参考实现、Supervisor 进程。实现 FR-RT-001 ~ FR-RT-012 与 FR-NET-011 的 Shard 模型部分。

> 0.3.2 变更：依用户 2026-10-10 对 OQ-032 的裁决，实例身份引导改为 Provider 提供的实例身份证明——Kubernetes 下为 kubelet 投射的 ServiceAccount token，Agent 以 TokenReview 校验（ADR-0016），不再核对 Pod IP；Agent 长期凭据存于 K8s Secret 经用户确认。
> 0.3.1 变更：依用户裁决（"不随意保存 secret"）明确机密落地规则（NFR-SEC-010）：机密环境变量与实例 token 不写入任何 K8s Secret，镜像拉取 Secret 是唯一例外；Supervisor 不再以文件挂载预置凭据，实例身份引导见 §5.3 与 OQ-032；快照辅助 Pod 不持有对象存储凭据；镜像改为 `ghcr.io/idekube-project/<image>`。
> 0.3.0 变更：新增 Shard 实体（每个 Cluster ≥ 1 个，`gatewayMode` 从 Cluster 移到 Shard，ADR-0011）；孤儿卷不再由 runtime 处置，改为上报给 storage 的定期 GC（FR-STO-008）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| `runtime.provider.v1` 接口定义与一致性测试 | 决定何时创建/停止实例（workspace Reconciler） |
| Cluster 实体、注册令牌、Agent 凭据、心跳、容量、状态机 | 选择哪个 Cluster / Shard（workspace Scheduler，runtime 只提供数据） |
| **Shard 实体**（`shards` 表、SM-Shard、Shard 管理 API、创建/轮换时请求签发 Gateway 服务凭据、记录 `gatewayLastSeenAt`） | Gateway 进程与路由下发（gateway 子系统）；DNS 记录（A-011） |
| 对账：孤儿实例的宽限删除（INV-RT-002）；孤儿卷**只检测并上报**（`runtime.orphan.detected{kind=volume}`） | 孤儿卷的分类、宽限与删除决策（storage，FR-STO-008） |
| 控制面侧 `RuntimeAgentService`（Agent 连接终结点、命令/事件流、对账） | 路由转发（gateway），但提供 tunnel 端点 |
| `idekube-agent` 进程：Provider 宿主、Supervisor 中继、tunnel 端点、快照数据面执行 | 快照元数据与保留策略（storage） |
| Kubernetes Provider：Pod/PVC/NetworkPolicy/Namespace 编排、Supervisor 注入 | 镜像构建（NG-002） |
| `idekube-supervisor`：内容初始化、任务、IDE 启动、心跳、端口发现、SSH 服务 | IDE 本身（插件/镜像） |

**宿主进程**：controller（Agent 终结点、Cluster 管理）；server（Cluster 管理 API）；idekube-agent；idekube-supervisor。

## 3. 组件结构

```mermaid
flowchart TB
  subgraph controller
    AEP[Agent Endpoint<br/>RuntimeAgentService.Connect]
    CLUSTERSVC[Cluster Service<br/>注册/状态/容量/租约]
    PC[ProviderClient<br/>把命令写入对应 Agent 流, 关联响应]
    RESYNC[Resync Coordinator]
  end
  subgraph agent["idekube-agent (每 Cluster)"]
    CONN[Connection Manager<br/>重连/退避/版本协商]
    HOST[Provider Host<br/>builtin: kubernetes; external: gRPC]
    RELAY[Supervisor Relay<br/>SupervisorService 服务端]
    TUN[Tunnel Endpoint<br/>yamux 到每个 Gateway]
    SNAP[Snapshot Executor<br/>辅助 Job/Pod 编排]
    CACHE[Heartbeat Buffer]
  end
  subgraph k8s[Kubernetes Provider]
    NS[Namespace Manager]
    POD[Instance → Pod]
    PVC[Volume → PVC]
    NP[NetworkPolicy]
    SEC[Registry Secret]
    WATCH[Informers → InstanceEvent]
  end
  subgraph ws[工作空间 Pod]
    INIT[initContainer: 拷贝 supervisor]
    SUP["supervisor (PID 1)"]
    IDEP[IDE 进程]
    SSHD[内置 SSH 服务]
  end
  AEP <--> CONN
  PC --> AEP
  HOST --> k8s
  RELAY <--> SUP
  SUP --> IDEP & SSHD
```

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `clusters` | id, name, provider_type, region, labels jsonb, status, snapshot_store_id, agent_version, protocol_version, last_heartbeat_at, capabilities jsonb, bound_team_ids[], cordoned, drain_started_at, decommissioned_at | `UNIQUE(name)` |
| `cluster_capacity` | cluster_id PK, allocatable_cpu, allocatable_memory_bytes, allocated_cpu, allocated_memory_bytes, running_instances, max_instances, observed_at | — |
| `cluster_registration_tokens` | id, cluster_id, token_hash, expires_at, used_at | — |
| `shards` | id, cluster_id, name, status, gateway_mode, routing_mode, workspace_domain, path_host, ssh_host, ssh_port, provider_hints jsonb, gateway_last_seen_at, created_at, decommissioned_at | `UNIQUE(cluster_id, name)`；`UNIQUE(workspace_domain) WHERE workspace_domain IS NOT NULL`；`UNIQUE(path_host) WHERE path_host IS NOT NULL`；每 Cluster 非 `DECOMMISSIONED` 行数 ≤ `maxShardsPerCluster` 且 ≥ 1（TX 守卫） |
| `cluster_leases` | cluster_id PK, holder_id, expires_at | ADR-0006 |
| `agent_leases` | cluster_id PK, agent_instance_id, expires_at | Agent 主备 |
| `registry_credentials` | id, scope, owner_ref, registry, username_enc, password_enc | FR-RT-007 |
| `runtime_commands` | id, cluster_id, kind, payload jsonb, idempotency_key, status, created_at, acked_at, result jsonb | 命令日志：断连重放与审计 |

Supervisor **无持久状态**。Agent 的业务状态不持久化（对账时从集群读取）；它唯一持久化的是自身的平台组件凭据（注册换得的长期 agent 凭据），保存在 Agent 所在命名空间的 K8s Secret 中——这属于 NFR-SEC-010 第 (3) 类平台组件凭据，不是工作空间机密（用户 2026-10-10 裁决接受）。

## 5. 功能细节

### 5.1 Agent 连接与协议

- Agent 启动 → `Register`（首次，用注册令牌）→ 获得 `agentCredential`（长期 token，可轮换）→ `Connect` 双向流。
- 流上消息：控制面 → Agent：`Command{id, kind, payload}`；Agent → 控制面：`Ack{commandId}`、`Event{InstanceEvent|VolumeEvent|SnapshotEvent}`、`Heartbeat{capacity, health}`、`SupervisorMessage{instanceId, ...}`。
- 版本协商：`protocolVersion` 主版本必须相同；次版本取交集特性。不兼容 → Cluster `DEGRADED/IncompatibleAgent`，拒绝命令。
- 重连：指数退避 1 s → 30 s；重连后控制面先发 `Resync` 命令，Agent 回全量 `ListInstances/ListVolumes`。
- 命令传递语义：at-least-once；Agent 以 `idempotencyKey` 去重（内存 LRU + Provider 自身幂等）。
- 心跳：Agent 每 15 s；控制面 60 s 未收到 → `UNREACHABLE`。
- Shard 配置下发：`RegisterResponse.config` 与 `UpdateConfig` 命令携带本 Cluster 各 Shard 的 `gatewayMode` 与（tunnel 模式时）Gateway 隧道端点；Agent 对每个 tunnel Shard 的每个 Gateway 副本建立隧道（ADR-0011 决策 7）。

### 5.2 Kubernetes Provider 映射

| 抽象 | K8s 对象 | 说明 |
|---|---|---|
| Team（`per-team` namespace） | `Namespace idk-team-<teamSlug>`，标签 `idekube.io/team-id` | 创建时附带默认 `NetworkPolicy`（deny all ingress except from gateway/agent；允许 egress DNS + 互联网，按 Team 策略）、`ResourceQuota`（可选，与平台配额二道防线）、`LimitRange` |
| Instance | `Pod idk-ws-<instanceId>` | 标签 `idekube.io/workspace-id`、`idekube.io/instance-id`、`idekube.io/team-id`、`idekube.io/owner-id`、`idekube.io/shard-id`；`restartPolicy: Never`；`terminationGracePeriodSeconds: 30`；`securityContext: runAsNonRoot, seccompProfile RuntimeDefault, allowPrivilegeEscalation false, capabilities drop ALL`（`restricted` PSS）；`serviceAccountName: idk-workspace`；`automountServiceAccountToken: false` |
| 实例身份证明（ADR-0016） | 每个 Team namespace 一个 `ServiceAccount idk-workspace`（**不绑定任何 RBAC**）；Pod 显式挂载 projected `serviceAccountToken` 卷：`audience` = `instanceIdentity.audience`（默认 `idekube-agent`），`expirationSeconds: 600`，只读挂载到 `/var/run/idekube/identity/token`；环境变量 `IDEKUBE_IDENTITY_PROOF_FILE` 指向该路径 | token 由 kubelet 经 TokenRequest 签发并自动轮换，不入 etcd、不是 Secret 对象，绑定 Pod、Pod 删除即失效；audience 不是 API server，无法访问 kube-apiserver（INV-RT-008）；Agent 以 TokenReview 校验（§5.3） |
| Supervisor 注入 | `initContainer` 从 `idekube-supervisor` 镜像复制二进制到 `emptyDir /.idekube/bin` | 工作空间容器 `command: ["/.idekube/bin/supervisor", "run"]`（A-007） |
| Volume | `PersistentVolumeClaim idk-vol-<volumeId>`（`ReadWriteOnce`，StorageClass 来自 Cluster 配置），标签 `idekube.io/volume-id`、`idekube.io/workspace-id`、`idekube.io/team-id` | 挂载到 `/workspace`（`persistentDir`）；标签用于孤儿卷分类（FR-STO-008） |
| 实例地址 | Pod IP + Supervisor 端口 `22999`（HTTP/WS）、`22998`（SSH） | 不创建 Service（减少对象）；`direct` 模式 Gateway 直连 Pod IP；`tunnel` 模式经 Agent |
| 镜像凭据（**唯一例外**） | `Secret type kubernetes.io/dockerconfigjson idk-pull-<instanceId>`，`ownerReferences` 指向 Pod（随 Pod 回收） | 平台/Team/用户凭据合并。这是平台在工作空间命名空间中创建的**唯一** Secret：kubelet 拉取镜像只能读取 Secret；它不属于工作空间机密环境变量（NFR-SEC-010 (2)） |
| 机密 env、git 凭据、实例 token、工作空间 token | **不**写入任何 Secret、ConfigMap、Pod spec 或卷；由 Agent 在 Supervisor `Register` 后经本地 gRPC 下发，只存在于 Agent 与 Supervisor 内存，由 Supervisor 注入其启动的进程环境 | 避免 etcd、节点磁盘与 Pod 对象中留存（NFR-SEC-010 (1)，INV-RT-007） |
| WorkspaceClass | `resources.requests/limits`；`providerHints["kubernetes.nodeSelector"]`、`tolerations`、`runtimeClassName`、`priorityClassName`；`extendedResources` → `limits["nvidia.com/gpu"]` | FR-RT-010 |
| 隔离 `dedicated-nodes` | class 的 nodeSelector + tolerations 指向 Team 专属节点池 | NFR-ISO-003 |
| 实例观察 | Pod Informer → `InstanceEvent{phase, reason}`；`Waiting.Reason=ErrImagePull/ImagePullBackOff` → `FAILED(ImagePullFailed)`；`Failed/Succeeded` → `STOPPED/FAILED`；节点失联 `Unknown` → `Unreachable` | FR-RT-008 |
| 快照执行 | `Job idk-snap-<snapshotId>` 挂载 PVC（RWO 要求 Pod 已停止；RUNNING 快照由 Supervisor 执行）；辅助 Pod 不持有任何凭据：它与工作空间 Pod 一样使用 `idk-workspace` ServiceAccount 与投射 token；Agent 连接辅助 Pod（NetworkPolicy 仅允许 Agent 访问）后，辅助 Pod 出示 token，Agent 经 `VerifyInstancePeer`（subject = snapshotId）校验对端为该 Job 的 Pod，再推送短期预签名上传/下载 URL（仅内存）；Store 不支持预签名时数据流经 Agent 上传 | FR-STO-002, NFR-SEC-010, ADR-0016 |
| 孤儿检测 | 所有对象带 `idekube.io/managed-by=idekube-agent` 与 `idekube.io/cluster-id`；Resync 时列出并比对；孤儿 Pod 按宽限删除，孤儿 PVC 只上报 | INV-RT-002, FR-STO-008 |

Agent 所需集群 RBAC：namespaces（create/get/list）、pods（全部，限 `idk-team-*` namespace 通过 ClusterRole + 标签）、persistentvolumeclaims、secrets（仅用于创建/删除镜像拉取 Secret `idk-pull-*`，限 `idk-team-*` namespace）、serviceaccounts（create/get，仅 `idk-workspace`，限 `idk-team-*` namespace；不创建任何 RoleBinding）、tokenreviews（create，ADR-0016）、networkpolicies、jobs、events（read）、nodes（list/watch 容量）。文档化为 Helm Chart 的 `ClusterRole`。

### 5.3 Supervisor 行为

```
supervisor run:
  1. 读取环境: IDEKUBE_INSTANCE_ID, IDEKUBE_AGENT_ENDPOINT, IDEKUBE_AGENT_CA（Agent 的 CA 证书，公开信息）, IDEKUBE_IDENTITY_PROOF_FILE（身份证明文件路径，路径本身不是机密）；Pod spec 中不含任何凭据
  2. 连接 Agent（以 IDEKUBE_AGENT_CA 校验 Agent 的 TLS 证书）→ 重新读取身份证明文件（应对 kubelet 轮换）→ Register{instanceId, identityProof} → Agent 经 Provider `VerifyInstancePeer` 校验（K8s：TokenReview，见下）→ 收到 InstanceSpec{persistentDir, source, gitCredential(短期), snapshotRef?, ide, env(含 secret), instanceToken, workspaceToken, tasks?}，全部只存在于内存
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
```

- 内置 SSH 服务：监听 `:22998`，仅信任携带有效实例 token 的 Gateway 连接（Gateway 完成用户认证后以 `IDEKUBE-GW` 协议头 + token 建立连接 [假设实现方式]）；用户 shell 以工作空间用户运行。
- Supervisor 自身 API 仅对 Agent（已建立的本地 gRPC 流）与 Gateway（实例 token）开放；工作空间内进程可访问 `localhost:22999/_idk/` 的有限端点（端口暴露、通知）需 `IDEKUBE_WORKSPACE_TOKEN`（CLI 在工作空间内使用）——该令牌由 Supervisor 注入其启动的进程环境，不出现在 Pod spec、Secret 或磁盘上（NFR-SEC-010）。
- Supervisor 重启（容器内）或与 Agent 重连时，以同样方式重新读取身份证明并 `Register`；同一 Pod UID 允许重复 Register，其他 Pod 冒用该 instanceId 被拒（`VerifyInstancePeer` 失败），并审计 `runtime.supervisor.register_denied`（含连接对端地址，仅供排查）。
- **Kubernetes 的校验步骤**（`VerifyInstancePeer`，ADR-0016）：以 `TokenReview{spec.token = identityProof, spec.audiences = [instanceIdentity.audience]}` 校验 → 要求 `status.authenticated=true`、`status.audiences` 含平台 audience、`status.user.username = system:serviceaccount:<该实例的 Team namespace>:idk-workspace` → 从 `status.user.extra` 取 `authentication.kubernetes.io/pod-name` 与 `authentication.kubernetes.io/pod-uid` → 与 Provider 记录的该实例当前 Pod（`idk-ws-<instanceId>`；快照辅助为 `idk-snap-<snapshotId>` Job 的 Pod）比对，名称与 UID 都一致才通过，返回 Pod UID 作为 `instance_incarnation`。**不以 Pod IP 作为身份依据，也不做 IP 附加检查**（NAT、代理、服务网格下 IP 不可靠，附加检查只会带来误拒）。
- **其他 Provider**（如 Docker 主机）必须提供等价的实例身份证明：由 Provider 或其宿主平台签发、绑定实例的这一次运行、短期有效、不进入持久存储（至多存在于实例内的内存文件系统）、可由 Provider 校验、不能访问底层平台管理 API；在各自的设计补充中说明，并通过一致性测试第 10 项。
- **已接受的残余风险**（用户 2026-10-10 裁决）：工作空间内的用户代码能读取投射 token（与 Supervisor 同一容器）。它只能证明"我是这个 Pod"，最多换到该用户自己工作空间的实例 token 与机密，而这些用户本来就有权访问；它不能访问集群 API，不能冒充其他实例，Pod 删除后即失效。

### 5.4 Cluster 生命周期操作

| 操作 | 行为 |
|---|---|
| `cordon` | `cordoned=true`；Scheduler 不选；已有卷工作空间仍可启动 [Assumption] |
| `uncordon` | 恢复 |
| `drain` | `DRAINING`；对该 Cluster 所有 `RUNNING` 工作空间：Notify（10 min 倒计时）→ `desiredState=STOPPED`（`AutoStopped/ClusterDrain`）；完成后回 `CORDONED` |
| `decommission` | 要求 `CORDONED` 且无运行实例且无 `READY` 卷（或 `--force` 承认丢失）；`UNREACHABLE` 超过阈值可 `--force` |
| `rotate-credential` | 签发新 agent token，旧 token 24 h 后失效 |
| `create-shard` | 校验 Shard 数上限与域名/主机唯一；创建 `ACTIVE` Shard；请求 identity 签发该 Shard 的 Gateway 服务凭据（仅返回一次）；下发 `UpdateConfig` 给 Agent（P1：多 Shard） |
| `cordon-shard` / `uncordon-shard` | `CORDONED` 的 Shard 不再被 Scheduler 选为新绑定；已绑定工作空间不受影响 |
| `decommission-shard` | 守卫：无绑定工作空间，且不是该 Cluster 最后一个非 `DECOMMISSIONED` Shard；吊销其 Gateway 凭据；停止路由下发 |
| `rotate-gateway-credential` | 为 Shard 签发新 Gateway 凭据，旧凭据 24 h 后失效 |

## 6. 配置项

控制面：
```yaml
runtime:
  agentEndpoint: controller.example.com:9443       # Agent 出站地址（TLS）
  heartbeatTimeout: 60s
  resyncInterval: 60s
  orphanGracePeriod: 10m                           # 孤儿实例；孤儿卷见 storage.orphanVolumeGC
  maxShardsPerCluster: 4                           # [Assumption]（ADR-0011）
  gatewayStaleAfter: 60s                           # Shard 的 Gateway 超过该时长未连接视为离线（仅影响打分与告警）
  registrationTokenTTL: 24h
  protocolVersion: "1.0"
  minAgentVersion: "0.1.0"
```

Agent（Helm values / 文件）：
```yaml
agent:
  clusterName: prod-eu-1
  controlPlane: { endpoint: controller.example.com:9443, registrationToken: ${env:IDEKUBE_REG_TOKEN}, caBundle: /etc/idekube/ca.crt }
  provider:
    type: kubernetes
    kubernetes:
      namespaceStrategy: per-team            # per-team | per-workspace | shared
      namespacePrefix: idk-team-
      storageClass: fast-ssd
      supervisorImage: ghcr.io/idekube-project/idekube-supervisor:0.1.0      # 每个二进制一个镜像仓库；tag 固定
      podSecurityStandard: restricted
      defaultEgressPolicy: allow-internet    # allow-internet | deny | allow-list
      nodeCapacitySource: metrics            # metrics | allocatable
      imagePullPolicy: IfNotPresent
      workspaceUID: 33333
      instanceIdentity:                      # ADR-0016
        serviceAccountName: idk-workspace    # 每 Team namespace 一个，不绑定任何 RBAC
        audience: idekube-agent              # 平台专用 audience；同一集群接入多个平台安装时须不同
        expirationSeconds: 600               # K8s 允许的最小值，kubelet 自动轮换
  # 0.3.0：gatewayMode 与隧道端点改由控制面按 Shard 下发（ClusterConfig），Agent 本地不再配置
  snapshot:
    helperImage: ghcr.io/idekube-project/idekube-snapshot-helper:0.1.0
    concurrency: 4
  heartbeatInterval: 15s
```

## 7. 依赖

workspace（事件消费者）、storage（SnapshotStore 配置下发到 Agent）、identity（Agent/实例凭据签发）、gateway（tunnel）、plugin-framework（外部 Provider）、observability。

## 8. 生命周期

- 控制面：启动后监听 Agent 连接；连接建立 → 争取 `cluster_leases` → 启动该 Cluster 的 Resync 与 reconcile。
- Agent：启动 → 注册/连接 → Resync → 服务；SIGTERM → 停止接受命令、完成进行中命令（≤ 30 s）→ 断开（备用 Agent 接管租约）。
- Supervisor：见 §5.3。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| Agent 断连 | 控制面：60 s 后 Cluster `UNREACHABLE`；Agent：本地缓存心跳、继续中继 Supervisor；重连后 Resync（FR-RT-012） |
| Provider 调用失败（K8s API 不可达） | Agent 回 `Event{error}`；控制面退避重试；Cluster `DEGRADED/ProviderUnavailable` 若连续失败 |
| Pod 被人工删除 | Informer → `InstanceEvent{STOPPED, reason=Deleted}` → Workspace `FAILED(InstanceLost)` 或若 desired=STOPPED → STOPPED |
| 节点失联（Pod Unknown） | `Unreachable` condition；K8s 自身 5 min 后驱逐 → 按上条处理 |
| Supervisor 崩溃 | 容器退出 → Pod Failed → 实例 FAILED |
| 外部 Provider 插件不可达 | Agent 上报 `health=UNHEALTHY` → Cluster `DEGRADED`；现有实例状态由上次观察保持 |
| 注册令牌被重用 | 第二次注册拒绝 `ALREADY_USED`；审计 |
| Agent 主备切换 | 备用 Agent 在 `agent_leases` 过期后接管；重新 Connect + Resync |
| 某 Shard 的 Gateway 全部离线 | Shard `status` 不变；`gatewayLastSeenAt` 过期 → Scheduler 降低该 Shard 打分、告警（FS-028）；其他 Shard 不受影响 |
| 发现孤儿 PVC | 不删除；发 `runtime.orphan.detected{kind=volume, labels}` 交 storage 登记与分类（FR-STO-008） |
| TokenReview 不可用（kube-apiserver 故障）/ 身份证明过期或不匹配 | `Register` 被拒，Supervisor 指数退避重试；新实例停在 `PROVISIONING` 直到恢复或超时 `FAILED(ProvisioningTimeout)`；已建立流的实例不受影响，但期间断开重连的实例无心跳 → `Unreachable`（FS-005 路径）；冒用 → 拒绝并审计（FS-031） |

## 10. 并发规则

- 单 Cluster 单活跃 Agent 流；控制面若收到同 Cluster 第二条流，校验 `agent_leases`，拒绝非持有者。
- 命令以 `commandId` 顺序发出但允许 Agent 并行执行（不同实例）；同一实例的命令由 Agent 串行化。
- Resync 期间暂缓下发新命令（除 Stop/Delete）。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_cluster_status` | gauge(枚举→0/1) | cluster_id, status |
| `idekube_cluster_capacity_cpu_cores` / `_memory_bytes` | gauge | cluster_id, kind(allocatable/allocated) |
| `idekube_cluster_running_instances` | gauge | cluster_id |
| `idekube_agent_connected` | gauge | cluster_id |
| `idekube_agent_reconnects_total` | counter | cluster_id |
| `idekube_runtime_command_duration_seconds` | histogram | cluster_id, kind, outcome |
| `idekube_runtime_orphans_total` | counter | cluster_id, kind |
| `idekube_shards` | gauge | cluster_id, status |
| `idekube_shard_gateway_connected` | gauge(0/1) | shard_id |
| `idekube_runtime_identity_verifications_total` | counter | cluster_id, subject(instance/snapshot_helper), outcome |
| `idekube_supervisor_heartbeats_total` | counter | cluster_id |
| `idekube_k8s_pod_phase_total`（Agent 侧） | counter | phase, reason |

审计：`cluster.registered|updated|cordoned|uncordoned|drained|decommissioned|credential_rotated`、`cluster.status.changed`、`shard.created|updated|cordoned|uncordoned|decommissioned|gateway_credential_rotated`、`runtime.orphan.detected|deleted`（实例）、`runtime.supervisor.register_denied`、`registry_credential.created|deleted`。

## 12. 一致性测试套件（FR-PLG-006）

任何 `runtime.provider.v1` 实现必须通过：
1. CreateInstance → Watch 收到 RUNNING；DescribeInstance 一致。
2. 重复 CreateInstance（同 idempotencyKey）→ `ALREADY_EXISTS`/幂等成功，不创建第二实例。
3. StopInstance 在 gracePeriod 内终止；超时 force。
4. CreateVolume/DeleteVolume 幂等；卷在实例重建后数据保留。
5. 两个不同 `teamId` 实例间 TCP 连接被拒（若声明 `networkIsolation=true`）。
6. ListInstances / ListVolumes 返回带 `managed-by` 标记的全部实例与卷（含控制面未知的孤儿），卷带 `volume_id`/`workspace_id`/`team_id` 标签。
7. 断开 Agent 期间实例继续运行；重连后状态一致。
8. GetCapabilities 声明与实际行为一致（如 `snapshot=false` 时 ExecSnapshot 返回 `UNIMPLEMENTED`）。
9. 实例与快照辅助对象中不含任何凭据：除镜像拉取 Secret 外，Provider 创建的集群对象（Pod spec、ConfigMap、Secret、卷内容）中检索不到 `CreateInstanceRequest` 之外下发的任何机密（INV-RT-007）。
10. `VerifyInstancePeer`：该实例当前运行出示的身份证明通过；其他实例的证明、伪造或过期的证明、已删除实例的证明均失败；身份证明不能用于访问底层平台的管理 API（K8s：投射 token 访问 kube-apiserver 返回 401）。

## 13. 验收标准（指针）

AC-RT-*、AC-NET-011（Shard 模型）、FS-001/002/011/012/028。
