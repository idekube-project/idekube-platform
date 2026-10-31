# ADR-0035：Gateway 经本 Shard Agent 连接控制面——Agent leader 透明中继、Shard CA 签发 Gateway 身份、Agent 只有 namespace 内权限

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.3 新增）。落实所有者 2026-10-17 裁决（"Gateway 连接 Agent 鉴权；Agent 只有 namespace 内的权限"）。**取代** [ADR-0034](ADR-0034-owner-oq-rulings-0-6-2.md) 决策 2（"过渡基线"与"允许授予 Agent 必要的集群级权限"）；**修改** [ADR-0028](ADR-0028-shard-workload-identity-mtls.md) 决策 1（CA 缺失时不自动重新生成，决策 7）、决策 3（签发职能移入独立容器，决策 6）、决策 5（Supervisor 侧的 epoch fencing 由单一 Agent 会话取代，决策 5）、决策 6（Agent 权限清单，决策 4；`readNodes` 删除）；[ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md) 决策 1（上游令牌改为 mTLS，决策 3）与决策 5（撤销推送移到 Agent leader，决策 4）；[ADR-0031](ADR-0031-remove-tunnel-mode.md) 决策 3 中"Gateway 向外拨号连接控制面"的推论（决策 1）；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 中 Gateway 服务凭据与 Gateway 出站到控制面的条款；[ADR-0017](ADR-0017-authorization-model-v2.md) 补充 0.6.0 的 principal 表（决策 2）；[ADR-0018](ADR-0018-shard-unified-partition.md) §9 的只读 nodes 选项。补充 0.6.5：信任集以 DB 为唯一权威、ConfigMap 投影为 Gateway 与 Supervisor 的信任锚、distrust 集、自我隔离只由本地 Lease 或控制面明确拒绝触发（ARCH-109/110、REL-103/105），见文末；**0.7.1 补充（proposed，OQ-088）**：删除没有消费方的 `ReportUpstreamHealth`，`AuthorizeWorkspaceAccess` 暂留；**0.7.2 补充**：所有者 2026-10-31 采用 OQ-088 选项 B，两者都删除（decided） |
| 日期 | 2026-10-17 |
| 关联需求 | C-006, FR-NET-001/011/015, FR-RT-006/013, NFR-AVL-002/008, NFR-SEC-005/010/011, NFR-ISO-003, INV-IAM-003, INV-IAM-006, INV-RT-008/009/012, AC-NET-016/019, AC-RT-013/019/031, AC-NFR-SEC-011, FS-028/062/063/065/067/068 |
| 相关 | [ADR-0028](ADR-0028-shard-workload-identity-mtls.md)（Shard CA 与工作负载证书，沿用）；[ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md)（Supervisor 入口，沿用其转发与会话守卫）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（本地审计文件与补传） |
| 上游 | 所有者 2026-10-17 裁决 3（0.6.3）；OQ-034/044；架构评审 ARCH-101/103/104/106、可靠性评审 REL-093/094/095/096/097（2026-10-23） |

## 背景

ADR-0034 决策 2 只定了方向："Gateway 与本 Shard 的 Agent 通讯并接受其操控，由 Agent 与控制面联系"，同时允许授予 Agent 必要的集群级权限；现有"Gateway 以按 Shard 签发的服务凭据直连控制面 `GatewayService`"作为过渡基线保留。复审指出：

- 过渡基线位于 MS-01 关键路径（T-NET-01），实现方会先实现、再拆掉一套 Gateway 凭据、principal 与出站策略（ARCH-101）；NFR-SEC-011 同一条目里既"允许集群级权限"又"没有任何集群级权限"（ARCH-101、REL-094）。
- 这一方向改变了最关键的信任边界：Agent 已持有 Shard CA 私钥、可创建与删除 namespace 内的 Secret 与 Pod，工作空间 Pod 能在认证之前访问 Agent 的签发端口；再加上集群级权限，一次容器逃逸或预认证接口缺陷可能越出 Shard（REL-094）。
- 相关缺口：上游访问令牌同时对主容器可见，主容器可冒充 Gateway（ARCH-103、REL-097）；Supervisor 持久化观察到的 epoch，数据库回退后会永久拒绝新 leader（ARCH-104）；撤销推送按"副本数 × 路由数 × 条目数"放大（ARCH-106、REL-096），且与新连接登记交错时会遗漏（REL-095）；Shard CA 被误删后 Agent 会生成新 CA，整个 Shard 的入口同时中断（REL-093）。

所有者 2026-10-17 的裁决把方向收窄为：**Gateway 连接 Agent 并经 Agent 鉴权；Agent 只有 namespace 内的权限**，不授予任何集群级权限。

### 业界做法调研（2026-10-17）

| 来源 | 做法 | 对本平台的启示 |
|---|---|---|
| client-go `leaderelection` | 文档明确"不保证同一时刻只有一个客户端在扮演 leader（fencing）"；leader 在 `RenewDeadline` 内续约失败即调用 `OnStoppedLeading` 停止工作，`LeaseDuration > RenewDeadline` 留出间隙，使新 leader 获取租约时旧 leader 已停止；对时钟偏差率有要求 [Confirmed：pkg.go.dev `k8s.io/client-go/tools/leaderelection` 文档] | Supervisor 不需要记住任何来自 DB 的值：leader 自我隔离（到 `RenewDeadline` 即停止调用）+ 被调用方只接受最新会话，足以作为第二道防线；第一道防线仍是控制面按 DB 中的 epoch 只向当前 leader 下发命令 |
| Istio 插入式 CA 与根轮换 | 轮换根证书时先让信任集同时包含新旧根，工作负载全部换成新链之后再移除旧根，避免多轮滚动重启 [Confirmed：Tetrate 根证书轮换指南；Istio Plug in CA Certificates 文档] | CA 的任何替换都应"先并集、后收缩"；信任集只追加，移除需要显式操作 |
| Envoy 上游 TLS | 上游集群的 `UpstreamTlsContext` 可配置客户端证书（静态或经 SDS 下发），并以 `validation_context` 校验上游 [Confirmed：Envoy Secret discovery service 文档] | Gateway 到 Supervisor 可以用 mTLS 认证来源，不需要一个对主容器可见的共享令牌；证书由认证插件经本地 SDS 交给 Envoy |
| Kubernetes 原生 sidecar | `restartPolicy: Always` 的 init 容器支持 liveness/readiness/startup 探针，kubelet 会重启探测失败的 sidecar [Confirmed：kubernetes.io Sidecar Containers 文档] | Supervisor 卡死可由 kubelet 自愈（REL-098，见 ADR-0029 补充 0.6.3） |
| OWASP Logging Cheat Sheet | 访问令牌、会话标识、口令、加密密钥等不得直接记入日志，应删除、掩码或哈希 [二手资料：CodeQL cleartext-logging 文档对该清单的引用] | 命令日志属于持久化日志，同样不得含机密（REL-092，见 ADR-0030 补充 0.6.3） |

## 决策驱动因素

1. 所有者裁决：Gateway 只与本 Shard Agent 连接并经它鉴权；Agent 只有 Shard namespace 内的权限。
2. MS-01 只实现一套 Gateway 契约，不出现"先实现后拆除"的过渡凭据（ARCH-101）。
3. 一次 Agent 或工作空间失陷的影响不越出本 Shard（NFR-ISO-003，REL-094）。
4. 不新增有状态组件；Agent 不缓存路由与撤销以外的业务状态。
5. 撤销仍满足 INV-IAM-003 的 ≤ 60 s（Agent leader 可用时），且推送量不随 Gateway 副本数放大。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A 透明中继（**选定**） | Agent leader 在 Shard 内提供与 `GatewayService` 相同的 proto，逐个调用转发到控制面；续传标记、审计确认、`replica_id` 原样透传；Gateway 以 Shard CA 证书认证 | proto 语义与 server 实现不变；删除 Gateway 服务凭据与 Gateway → 控制面出站；Agent 无状态。代价：多一跳；Agent 与 Gateway 的控制链路合为一个故障域 |
| B 中继 + Shard 内汇聚缓存 | A 加上 Agent 只订阅一份路由与撤销并扇出给 N 个副本 | 控制面流数量降为 1，可附带解决 OQ-034；但 Agent 变成有状态缓存，世代变更、回灌与换主后的冷缓存都要重新设计。作为演进：单 Shard 的 Gateway 副本数或流数量超出预算时再评估 |
| C Agent 直接驱动 Envoy（xDS 与认证并入 Agent） | — | Agent 进入每个用户请求的认证路径，权限面与故障域过大；推翻 ADR-0026 的插件边界。不采用 |
| D 维持直连控制面 | 0.6.2 的过渡基线 | 与所有者裁决相反 |

## 决策

### 1. 连接拓扑：Gateway 只连接本 Shard 的 Agent

- Agent 在 `:22991` 提供 `idekube.gateway.v1.GatewayService` 的**中继**（K8s：Service `idk-agent-relay`，选择本 Shard 的 Agent Pod）。只有 leader 受理；备用以 `UNAVAILABLE`（原因 `NOT_LEADER`）拒绝，Gateway 按全抖动退避重连（两个副本时期望一次多一跳重试）。
- leader 为 Gateway 的每个调用在自己的控制面连接上发起同名调用（以 Agent 凭据认证，principal `AGENT`，决策 2），并原样转发请求与响应：
  - 流（`WatchRoutes`、`WatchRevocations`）：续传标记 `(generation, txid, id)` 端到端不透明，Agent 不解释、不改写；世代变更后的全量快照与 `generation_change` 原样转发。
  - 同步调用（`AuthorizeWorkspaceAccess`、`ExchangeToken`、`GetShardConfig`、`ListRoutes`）：原样转发；Agent 不缓存结果。
  - 上报（`ReportActivity`、`ReportAuditEvents`、`ReportLostRevocations`、`ReportUpstreamHealth`）：原样转发；`ReportAuditEvents` 的 `last_persisted_id` 只来自 server，Gateway 的本地审计游标只在收到它之后推进（强制审计层的端到端确认，ADR-0014 不变）；`replica_id` 原样传递（按副本的活动新鲜度不变）。
- Agent 在转发的元数据中附加 `idk-relayed-for: gateway/<replicaId>`，server 只把它写入审计与日志，不据此授权。
- **C-006 与出站**：Gateway 不再有任何到控制面的连接；它的出站只剩本 Shard Agent（`22990` 签发、`22991` 中继）、本 Shard 工作空间 Pod 的 `22998` 与 DNS。控制面仍永不主动连接运行时集群（ADR-0031 决策 3 的推论中"Gateway 向外拨号连接控制面"一句由本决策取代）。
- **Gateway 部署位置**：Gateway Pod 部署在**本 Shard 的 namespace**（取代 ADR-0031 决策 2 中的"任意 namespace"），使用 ServiceAccount `idk-gateway`（无任何 RoleBinding），带所有权标签 `idekube.io/shard-id` 与 `idekube.io/component=gateway`。这是 Agent 能以 namespace 内的 Pod informer 确认 Gateway 身份（决策 2）的前提。

### 2. 身份：Shard CA 签发 Gateway 证书；删除 Gateway 服务凭据

- Gateway 的认证插件容器挂载投射 ServiceAccount token（`audience: idekube-workload:<shardId>`），像 sidecar 一样经 `WorkloadIdentityService.IssueCertificate` 取得 Shard CA 签发的 24 h 证书，SAN URI `spiffe://idekube/shard/<shardId>/gateway`，过半期续签（ADR-0028 决策 3 的流程）。`WorkloadKind` 增加 `GATEWAY`；Kubernetes Provider 的 `VerifyWorkloadAttestation` 对 ServiceAccount `idk-gateway`、带本 Shard 标签与 `component=gateway` 的 Pod 返回 `WorkloadIdentity{GATEWAY, podName}`。
- 该证书用于：(a) 连接 Agent 中继 `:22991` 的 mTLS 客户端证书；(b) 连接 Supervisor 工作空间入口 `:22998` 的 mTLS 客户端证书（决策 3），由插件经本地 SDS 交给 Envoy。
- **删除**：identity 签发的 Gateway 服务凭据、`RotateShardGatewayCredential`（`rotate-gateway-credential`）、`CreateCluster`/`CreateShard` 响应中的 Gateway 凭据、principal `GATEWAY_UPSTREAM`、Gateway 到控制面的出站 NetworkPolicy。尚未发布，proto 字段号保留为 `reserved`。
- **principal**（ADR-0017 补充 0.6.0 表的修订）：
  - `GATEWAY`：凭据改为"Shard CA 签发的 Gateway 证书（mTLS 客户端证书）"，校验方为 Agent 中继监听器与 Supervisor 工作空间入口（传输层校验，非生成的拦截器）。
  - server 侧 `GatewayService` 的 service 级 principal 改为 `AGENT`（principal 按凭据种类取值，中继使用的是 Agent 凭据）；INV-IAM-006 的按 Shard 过滤因此执行在 Agent 凭据的 `subjectRef` 上，规则不变。
  - 当前 principal 集合：`GATEWAY`、`AGENT`、`AGENT_REGISTRATION`、`SHARD_AGENT`、`WORKLOAD`。

### 3. Gateway → Supervisor：mTLS 取代上游访问令牌（ARCH-103、REL-097）

- Supervisor 的 `:22998` 改为 mTLS：只接受链到本 Shard CA 且 SAN URI 为本 Shard Gateway 身份的客户端证书；`X-IDK-Target` 与 `X-IDK-Session` 因此只能由 Gateway 设置。`X-Idekube-Upstream-Token` 删除。
- 容器访问令牌（nginx 的认证令牌，镜像契约 C8，纵深防御）不再由控制面生成：Agent 在创建 `idk-ws-<instanceId>` 时随机生成 `access-token` 键（32 字节），主容器经 `IDEKUBE_ACCESS_TOKEN` 获得，sidecar 投射同一键并在转发给 nginx 时注入 `X-Idekube-Container-Access-Token`。它只用于 Supervisor → nginx 这一段，主容器持有它不构成任何越权。
- 随之删除：`workspace_instances.upstream_token_enc`、`Route.upstream_token`（字段号保留）、`WorkspaceSecrets.access_token`（字段号保留）、`WatchRoutes` 处理器的解密填充（ADR-0030 决策 9 的"首个实例"随之不再存在，INV-OBS-007 规则不变）。
- 控制端点：Supervisor `:22998` 上不再有 `/_idk/v1/*` 控制端点（撤销推送改经 `:22999`，决策 4）；用户请求中的 `/_idk/v1/*` 按普通目标路径转发给主容器，Supervisor 不解释。

### 4. 撤销推送移到 Agent leader（ARCH-106、REL-095、REL-096）

- Agent leader 以自己的 Agent 凭据订阅一份 `WatchRevocations`（与中继给 Gateway 的流相互独立），把条目经已有的 mTLS 会话推送给 Supervisor：`SupervisorService.ApplyRevocations{entries[]}`（`:22999`，principal `SHARD_AGENT`）。
- **推送范围**：`workspace` 种类只推送给该工作空间的实例；`team`/`user_team` 推送给 Pod 标签 `idekube.io/team-id` 匹配的实例；`session`/`user`/`pat` 推送给本 Shard 全部实例。`ALL` 不推送（只作用于新请求，ADR-0033 不变）。
- **合批**：每个 Supervisor 在 `agent.revocationPush.batchWindow`（默认 1 s [Assumption，A-012]）内到达的条目合为一次调用；并发上限 `agent.revocationPush.concurrency`（默认 64）。请求数因此约为"每批窗口 × 受影响实例数"，与 Gateway 副本数和条目数无关。
- **Supervisor 保留条目**：Supervisor 在内存中保留收到的条目到 `issuedBefore + auth.workspaceTokenTTL`（默认 24 h；之后不存在能出示更早签发 token 的新连接），登记新的长连接时先与保留的条目比对，命中即拒绝（401 `TOKEN_REVOKED`）。这样"Gateway 判定放行 → 撤销推送 → 连接登记"的交错不会遗漏（REL-095）。
- **补推**：Agent leader 与某个 Supervisor 建立会话时（sidecar 重启、leader 切换），先推送当前保留期内的全部条目（48 h 内，数量小，单次调用）；Supervisor 重启后内存为空，由这一补推重建。
- **时延预算**（INV-IAM-003 的 ≤ 60 s，leader 可用时）：提交 → leader 的撤销流 ≤ 5 s；合批 ≤ 1 s；推送到 C-015 单 Shard 规模的全部受影响 Supervisor ≤ 30 s；leader 切换时另加 ≤ 20 s（本地 Lease 15 s + 重连）。指标 `idekube_runtime_revocation_push_lag_seconds`（从条目提交到最后一个受影响 Supervisor 确认）；超过 45 s 告警。
- **Agent 不可用时**：新请求由 Gateway 以内存中的撤销缓存判定，直到 `gateway.maxStaleness`（15 min）后降级为 `GATEWAY_DEGRADED`；已建立连接在 Agent 恢复后的补推中关闭，最迟受最长连接时长约束——与 0.6.2 中"Gateway 推送失败"的兜底相同。Gateway 的会话守卫推送职责（ADR-0029 决策 5 的推送部分、`gateway.sessionGuard.pushConcurrency`、审计事件 `gateway.session.revocation_pushed`）删除。

### 5. Supervisor 不保存任何依赖数据库的观察值（ARCH-104）

- Supervisor 只是被动接受入站连接的 sidecar：删除元数据 `idk-epoch`、Supervisor 侧的 `STALE_EPOCH` 与 `idk-sup-run` 中的已见 epoch；Supervisor 不比较 epoch。
- **fencing 改为三层，均不依赖 Supervisor 的持久状态**：
  1. 控制面只向持有 DB 中当前 epoch 的 Agent 流下发命令，丢弃低 epoch 的事件（INV-RT-009，不变）；旧 leader 因此拿不到新命令。
  2. Agent leader 自我隔离：本地 Lease 在 `renewDeadline`（10 s）内续约失败或失去控制面租约时，立即停止全部 Supervisor 调用并关闭会话；新 leader 只能在 Lease 过期（`leaseDuration` 15 s）后产生，两者之间留有间隙（client-go 的语义）。
  3. Supervisor 每个实例只保留**一个** Agent 会话：最近一次完成 mTLS 握手并发起 `WatchStatus` 的 Agent 连接为当前会话，建立时关闭此前的会话；非当前会话上的调用返回 `FAILED_PRECONDITION/SESSION_SUPERSEDED`。会话状态只在内存中，sidecar 重启后由 Agent 重新建立。
- INV-RT-012（epoch 单调）的范围只剩控制面与 Agent，ARCH-104 的"Supervisor 已见值高于回退后的 epoch"不再可能发生。

### 6. Agent 的权限与职能分离（REL-094）

- **Kubernetes 权限：只有 Shard namespace 内的 Role**，不授予任何集群级权限（ClusterRole/ClusterRoleBinding 一律不生成）。Role 的清单与 ADR-0028 决策 6 相同；删除可选的只读 nodes（`agent.rbac.readNodes`）——K8s Provider 的容量来源只剩 `SCOPE_QUOTA`（namespace 有 ResourceQuota）与 `INSTANCE_COUNT_ONLY`。明确禁止：跨 namespace 的任何权限、`pods/exec`、`pods/attach`、`nodes/proxy`、`impersonate`、RBAC 对象的任何写权限、`certificatesigningrequests`、`tokenreviews`、`serviceaccounts/token`。JWKS 仍由集群默认的 issuer discovery 绑定覆盖（不属于新增授权）。安装自检以 `kubectl auth can-i --list`（Shard namespace 与 `--all-namespaces` 各一次）核对清单。
- Agent 对 Gateway 的"操控"限于**配置与身份**：Gateway 的配置来源是 Agent 中继，Gateway 的证书由本 Shard CA 签发。Gateway 的部署、扩缩与升级仍由部署方的 Helm chart 负责（Agent 不需要 deployments 等权限）。
- **签发与控制职能分离**：Agent Pod 由两个容器组成，同一镜像的两个子命令：
  - `agent`（`idekube-agent run`）：选主、控制面连接、Provider、中继与撤销推送；持有 Agent 凭据与 Kubernetes ServiceAccount token；**不挂载** CA 私钥。
  - `issuer`（`idekube-agent issuer`）：只提供 `:22990` 的 `WorkloadIdentityService`，是唯一对工作空间 Pod 与 Gateway Pod 开放的预认证端口；以只读卷挂载 `idk-shard-ca`（`optional: true`）；**不挂载** ServiceAccount token（Pod 级 `automountServiceAccountToken: false`，只给 `agent` 容器挂载投射 token 卷），不持有 Agent 凭据。证据校验经 Pod 内 Unix 套接字调用 `agent` 容器的 `RuntimeProvider.VerifyWorkloadAttestation`，`agent` 容器只收到大小受限的证据字节，不接触 CSR。`agent` 容器自己的证书经同一 Unix 套接字签发（只对该套接字签发 Agent 身份）。
- **预认证面加固**（`:22990`）：请求 ≤ 16 KiB、证据 ≤ 8 KiB、只接受 ECDSA P-256 CSR；按来源 Pod IP 限流（默认 1 次/s，突发 5）；证据先验签再解析声明；CSR 与证据解析纳入模糊测试（T-QA）；不提供任何其他 RPC 与调试端点。
- **节点隔离（建议）**：Helm 提供 `agent.affinity`/`agent.tolerations`，安装文档建议把 Agent 与 Gateway 调度到不运行工作空间 Pod 的节点；`admin preflight --shard` 在二者与工作空间 Pod 同节点时告警（不作为强制前提：小规模集群可能只有一个节点池）。
- **爆炸半径**（如实记录，NFR-ISO-003）：
  - `agent` 容器失陷：本 Shard namespace 内的全部工作空间（可创建挂载任意本 namespace Secret 的 Pod、删除卷）与以本 Shard 身份调用控制面（按 INV-IAM-006 只能读写本 Shard 的数据）；**不能**到达其他 Shard 或集群级资源（无集群级权限、namespace 由平台独占）。
  - `issuer` 容器失陷：取得 Shard CA 私钥，可冒充本 Shard 的任何工作负载身份（含 Gateway，从而能直接访问本 Shard 任何工作空间入口）；同样不越出本 Shard。处置为 CA 重建（决策 7）并重启本 Shard 的工作空间。
  - 同一集群中的多个 Shard 彼此之间的隔离依赖 namespace 与 NetworkPolicy（工作空间 Pod 只放行本 Shard 的 Gateway 与 Agent），不依赖 Agent 的正确性。

### 7. Shard CA 的保护（REL-093）

- **不自动重新生成**：Agent leader 发现 `idk-shard-ca` 不存在时，只有在控制面下发的 `ShardConfig.workload_ca_bundle` 为空（首次安装）时才生成 CA；bundle 非空表示该 Shard 已有 CA，Agent 不生成，Shard 带 condition `WorkloadCAMissing`，Scheduler 不再向该 Shard 放置，告警。已运行实例的现有证书在其剩余有效期内照常工作。
- **显式重建**：`ResetShardWorkloadCA{shard_id, distrust_previous}`（perm `cluster.trust.manage`，审计）允许 Agent 生成新 CA。控制面把新 CA 证书**追加**到 `shards.workload_ca_bundle`（信任集为新旧并集）；`distrust_previous=false`（误删）时旧 CA 证书在 `certTTL + 1 h` 后自动移出；`distrust_previous=true`（私钥疑似泄漏）时立即移出，旧证书立即失效，按 runbook 重启该 Shard 的工作空间。
- **只追加**：控制面对 bundle 只做并集（Agent 在 `Hello` 中上报的证书与库内已有的取并集），移除只经上述两种途径；数据库回退因此不会让信任集变窄。
- **信任集变化即续签**：sidecar 与 Gateway 监视 bundle（sidecar：ConfigMap `idk-shard-ca-bundle` 卷的更新；Gateway：`ShardConfig` 事件）并热重载信任集；签发者不在新信任集内或信任集新增了 CA 时，在 `[0, 60 s]` 抖动后立即续签，不等过半期。
- 指标 `idekube_runtime_workload_ca_fingerprints{shard_id}`（bundle 中证书数）与 CA 指纹变化告警；Gateway 另产出 `idekube_gateway_upstream_cert_min_remaining_seconds`（依据上游证书观察；全部 Agent 不可达时 `idekube_runtime_workload_cert_min_remaining_seconds` 缺失而它仍有数据，REL 评审的观测缺口）。新增 FS-068。

## 后果

- 正面：MS-01 只有一套 Gateway 契约；删除一类服务凭据、一个 principal、Gateway 到控制面的出站与上游访问令牌的 DB 存储与路由分发；Gateway → Supervisor 改为 mTLS，主容器无法冒充 Gateway；撤销推送量不随副本数放大并消除交错遗漏；Supervisor 不再持有任何依赖 DB 的状态；Agent 没有任何集群级权限，爆炸半径以 Shard 为界。
- 负面：Agent leader 成为 Gateway 控制链路的单点：leader 切换期间（≤ 20 s）新的 `ExchangeToken` 失败、路由与撤销暂停更新（Gateway 以缓存服务，`maxStaleness` 内不受影响）；全部 Agent 不可用超过 `maxStaleness` 时该 Shard 的 Gateway 降级（新增 FS-067 与 NFR-AVL-002/008 的修订）。同步调用多一跳（Shard 内，毫秒级）。Agent Pod 多一个容器。
- 残余风险：`issuer` 容器失陷即 Shard CA 失陷（以 Shard 为界）；节点隔离为建议而非强制前提；Kubernetes 不提供阻止误删 Secret 的内置手段，误删的影响由决策 7 限定为"停止放置 + 显式重建"。
- 重新评估的触发条件：单 Shard 的 Gateway 副本数或控制面流数量超出预算（转向方案 B）；`idekube_runtime_revocation_push_lag_seconds` 的 p99 超过 45 s。
- 需同步的工件：C-006（影响列）、NFR-SEC-005/010/011、NFR-AVL-002/008、FR-NET-011/015、FR-RT-013、INV-RT-008/009/012、system-context（TB1→TB2、TB3）、architecture、data-flow、gateway spec/interfaces（§2 principal、`upstream_token`、§7）、runtime spec/interfaces（中继、`issuer`、`ApplyRevocations`、`WorkloadKind.GATEWAY`、`ResetShardWorkloadCA`、删除 `RotateShardGatewayCredential`、`idk-epoch`）、identity spec（删除 Gateway 服务凭据签发）、workspace（`upstream_token_enc` 删除）、ADR-0017/0018/0026/0028/0029/0031/0034 状态行、AC-NET-016/019、AC-RT-013/019/031、AC-NFR-SEC-011、FS-028/063/065/067/068、T-NET-01、T-RT（新增 T-RT-17/18）、README §7。

## 补充 0.6.5：信任集的唯一权威与投影、distrust 集、自我隔离的触发条件（ARCH-109、REL-103、ARCH-110、REL-105）

本补充不改变决策 1~7 的方向，只补全决策 7 的信任集来源与决策 5 第 2 层的触发条件。

### A. 信任集：DB 为唯一权威，ConfigMap 为投影（ARCH-109）

1. **唯一权威**：Shard 信任集只以 DB 的 `shards.workload_ca_bundle` 为准；distrust 集为新增列 `shards.workload_ca_distrusted_fingerprints`（只追加的 SHA-256 指纹列表，`ResetShardWorkloadCA(distrust_previous=true)` 写入）。生效信任集 = bundle − distrust 集。
2. **投影**：Agent leader 只依据控制面下发的 `ShardConfig`（`workload_ca_bundle` 与新增的 `distrusted_ca_fingerprints`）写 ConfigMap `idk-shard-ca-bundle`：键 `ca.crt`（生效信任集）与 `distrusted-fingerprints`（distrust 集）。写入前 Agent 再从 bundle 中扣除"ShardConfig 的 distrust 集 ∪ ConfigMap 中已有的 distrust 集"（见 B），投影只会扣除、不会让已 distrust 的 CA 复活。首次安装（bundle 为空）时写入自己刚生成的 CA，并在 `Hello` 中上报。ShardConfig 变化后 Agent 在 10 s 内完成写入 [Assumption，A-012]。
3. **Gateway 的启动信任锚**：Gateway 以卷（不使用 `subPath`，以便 kubelet 更新）挂载同一 ConfigMap，用作连接 `:22990`（签发）与 `:22991`（中继）时校验 Agent 服务端证书的信任锚，也用作 Envoy 上游（`:22998`）的信任锚；ConfigMap 不存在时 Gateway Pod 停在创建阶段（卷非 optional），不以未校验的连接启动。这消除了"`ShardConfig` 要经中继才能拿到"的启动循环。`ShardConfig.workload_ca_bundle`（gateway interfaces 字段 14）降为只读诊断，Gateway 不以它为信任锚；Gateway 一侧只保留 ConfigMap 一种来源。
4. **Supervisor 的校验依据**：Supervisor 在 `:22998`（对端为 Gateway 证书）与 `:22999`（对端为 Agent 证书）都以挂载的 ConfigMap `ca.crt` 的当前内容校验客户端证书，并在卷更新时热重载。
5. **投影时延预算**：从控制面提交到各 Pod 看到新内容 ≤ `runtime.workloadIdentity.trustProjectionBudget`（默认 2 min：Agent 写入 10 s + kubelet 同步 ConfigMap 卷的周期与缓存 [Assumption，A-012；验证方式为 AC-RT-013 (11) 实测]）。
6. **`ResetShardWorkloadCA` 两种模式在 Supervisor 侧的生效保证**：
   - `distrust_previous=false`（误删）：投影在 `certTTL + 1 h` 内同时包含新旧 CA，Supervisor 接受旧 CA 签发的 Gateway 与 Agent 证书；新 CA 加入即触发各方在 `[0, 60 s]` 抖动后续签（决策 7），重叠期结束、旧 CA 移出投影时各方已持有新证书，入口不中断。
   - `distrust_previous=true`（疑似泄漏）：投影不再包含旧 CA，Supervisor 在热重载后拒绝以旧 CA 签发的证书发起的新握手，并关闭已建立的、对端证书链不在新信任集内的连接；保证范围为"控制面提交后 `trustProjectionBudget` 内"。Supervisor 自身的服务端证书同样因签发者不在新信任集内而立即续签。按 runbook 重启工作空间（决策 7 不变）。
7. **已知限制**（FS-068）：Agent 不可达时 ConfigMap 不更新，信任集停在最后一次投影；`ResetShardWorkloadCA` 本身需要 Agent 生成新 CA，因此 distrust 要等 Agent 恢复后才生效。

### B. distrust 集不随数据库回退丢失（REL-103）

1. distrust 集除 DB 外还保存在 ConfigMap `idk-shard-ca-bundle` 的 `distrusted-fingerprints`（K8s 对象，不随 DB 回退）；Agent 在 `Hello` 中上报（新增 `Hello.distrusted_ca_fingerprints`），并且不在 `Hello.workload_ca_bundle` 中上报已 distrust 的证书。
2. 控制面的合并规则改为：distrust 集 = 库内 ∪ Agent 上报（只追加）；bundle = (库内 ∪ Agent 上报) − distrust 集。决策 7 的"只追加"随之精确为"bundle 只做并集，但始终扣除 distrust 集"；生效信任集单调的是"并集减 distrust 集"的结果。
3. 世代变更后，若某 Shard 的指纹集合与回退前上报的不一致（扩大或 distrust 集被补回），`admin recovery report` 列出指纹差异并告警；runbook 要求管理员复核（FS-068）。
4. 残余：ConfigMap 与 DB 同时丢失 distrust 信息（例如重装 Helm 删除 ConfigMap 后又发生数据库回退）时，distrust 决定丢失；由指纹变化告警提示，管理员重新执行 `reset-shard-workload-ca --distrust-previous`。

### C. 自我隔离的触发条件（ARCH-110、REL-105）

1. 决策 5 第 2 层的触发条件收窄为：**本地 Lease 续约未在 `renewDeadline` 内成功**，或**控制面明确返回 `NOT_PRIMARY`/`LEASE_HELD_BY_OTHER_AGENT`**。控制面流断开或 DB 不可用**不触发**自我隔离：此时 leader 保持全部 Supervisor 会话（及会话上已有的状态观察），不发起需要控制面命令的变更；`GatewayService` 中继调用自然失败（中继依赖控制面，FS-067）；撤销推送暂停到恢复。这样 controller 滚动发布、崩溃或 DB 短暂不可用不会让每个 Shard 重建全部 Supervisor 会话与补推撤销。
2. **调用点检查**：每次拨号 Supervisor 与每次变更类 Supervisor 调用之前，以单调时钟检查"最近一次成功续约时刻 + `renewDeadline` > 现在"，不满足即不发起并进入自我隔离（把检查从选主回调前移到调用点）。进程暂停（GC、CPU 节流、SIGSTOP）恢复后，第一次检查即失败，旧 leader 不会重新拨号取代新 leader 的会话 [Assumption：Go 的单调时钟在进程暂停期间继续前进；VM 冻结时依赖虚拟化时钟的行为，验证方式为 REL-T91 的 SIGSTOP 注入]。
3. **已知窗口**（INV-RT-009）：检查通过与调用送达之间若再暂停超过 `leaseDuration − renewDeadline`（5 s），旧 leader 的一次调用可能在新 leader 取得 Lease 后送达；影响以单次调用为界，Supervisor 调用均为幂等，且旧 leader 不会因此取代新会话之后继续工作（下一次检查即失败）。
4. 备选（未采用）：Supervisor 在内存中记录已见的最大 `leaseTransitions`（K8s Lease，DB 回退不影响）并拒绝更小者——可完全关闭上述窗口，但需新增握手字段与错误原因；当前窗口有界且调用幂等，取最简方案。重新评估的触发条件：REL-T91 或生产中出现旧 leader 取代新会话的计数（`SESSION_SUPERSEDED` 中 A/B 交替）> 0。
5. 措辞：NFR-AVL-003、FR-RT-012、AC-RT-012、FS-021、runtime spec 中"继续中继 Supervisor"改为"保持 Supervisor 会话"；"中继"专指 `GatewayService` 中继。

### 同步

ADR-0028 决策 1 的"同一 bundle 由 Agent 写入 ConfigMap"按 A.2 解释为投影；INV-RT-009；NFR-AVL-003；FR-RT-012；runtime spec §3/§5.5/§6/失败表与 interfaces（`Hello`、`ShardConfig`）；gateway spec 配置与 interfaces（字段 14 注释）；AC-RT-012/013/024/033；FS-021/068；traceability §6 常设检查。

## 补充（0.7.1，proposed）：中继列表中没有消费方的两个 RPC

上游：变更请求 C1（MS-01 的 T-NET 任务开始前补齐 `GatewayService` 的协议帧时发现）。本补充为 proposed，登记为 OQ-088，所有者裁决前按默认执行。

- **`ReportUpstreamHealth`**：它是 0.6.0 之前 Gateway 直连实例时的设计（"上游连续失败 → 路由标记 `unhealthy` 并上报，供 workspace condition"）。0.6.1 所有者裁决 14 撤回了 Gateway 的上游可达性探测；本 ADR 之后，Agent leader 经 mTLS 直接观察每个 Supervisor（`WatchStatus`），工作空间入口不可用已由 `SupervisorUnavailable`/`Unreachable` 表达；事件 `gateway.upstream.unhealthy` 在 db spec §4.3 的登记表中没有平台内消费者，也没有任何 condition 由它产生。Gateway 到 Supervisor 这一段的失败已由 `idekube_gateway_requests_total{status_class="5xx"}`、`idekube_gateway_upstream_identity_failures_total` 与运维访问日志观察。**默认：删除 `ReportUpstreamHealth`、`ReportUpstreamHealthRequest` 与事件 `gateway.upstream.unhealthy`**，决策 1 的中继列表随之去掉它；上游失败按普通上游错误处理（502，gateway spec §9）。所有者若保留，请求帧为 `ReportUpstreamHealthRequest { string replica_id = 1; repeated UpstreamFailure failures = 2; }`、`UpstreamFailure { string workspace_id = 1; string instance_id = 2; int32 consecutive_failures = 3; string kind = 4; /* CONNECT | TLS_IDENTITY */ google.protobuf.Timestamp last_failure_at = 5; }`，并须另定一个消费方。
- **`AuthorizeWorkspaceAccess`**：0.5.0 起"只用于非 JWT 的回退路径"，而 gateway spec §5.2 的 `ext_authz` 管线中没有这条回退路径（Cookie 与 Bearer 为工作空间访问 token，PAT 经 `ExchangeToken` 换取），当前没有调用方。默认：保留（0.7.1 补齐其协议帧），MS-01 的 Gateway 不调用；是否删除由所有者决定。

需同步的工件（默认被采纳时）：gateway interfaces §2/§5、gateway spec §7/§9、db spec §4.3 登记表、traceability §5.21。

## 补充（0.7.2）：两个没有消费方的 RPC 都删除（OQ-088 选项 B，decided）

上游：所有者 2026-10-31 裁决（变更请求 0.7.2 A2）。本补充只追加；补充 0.7.1 的 proposed 部分按此改为 decided，其中 `AuthorizeWorkspaceAccess`"暂留"的默认被取代。

- **`ReportUpstreamHealth` 与 `AuthorizeWorkspaceAccess` 都删除**（所有者 2026-10-31 批准），连同 `ReportUpstreamHealthRequest`、`AuthorizeRequest`/`AuthorizeResponse` 与事件 `gateway.upstream.unhealthy`。`WorkspaceAccessScope` 仍被 `ExchangeTokenResponse.scope` 使用，保留。
- 依据：ADR-0008 补充 0.3.6"首个发布之前直接删除被取代的契约"。保留一个没有调用方的 RPC 仍需实现、授权与测试；日后需要时以新 RPC 加回的成本很低。
- 决策 1 的中继列表随之为：同步调用 `ExchangeToken`、`GetShardConfig`、`ListRoutes`；流 `WatchRoutes`、`WatchRevocations`；上报 `ReportActivity`、`ReportAuditEvents`、`ReportLostRevocations`。决策 1 正文中的两个 RPC 名按此读取，不改写。
- 上游失败按普通上游错误处理（502，gateway spec §9），由 `idekube_gateway_requests_total{status_class="5xx"}`、`idekube_gateway_upstream_identity_failures_total` 与运维访问日志观察。

需同步的工件：gateway interfaces §2/§5、gateway spec §7/§9、tenancy spec §5.9、db spec §4.3 登记表、ADR-0017/0020/0026 中引用这两个 RPC 之处（按本补充读取）、T-NET-01/07、milestones MS-01 依赖表、traceability。
