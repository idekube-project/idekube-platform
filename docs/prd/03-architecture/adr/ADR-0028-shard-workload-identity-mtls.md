# ADR-0028：Shard 级工作负载身份——Agent 持有的 Shard CA、投射 ServiceAccount token 离线证明、短期证书与 mTLS

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.0 新增）。落实所有者 2026-10-21 裁决 1（"参考其他的微服务系统，控制面和 worker 是怎么互相认证身份的？也许是用 mTLS？"）。**取代 [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md) 决策 3**（Agent 生成并写入每实例 Secret `idk-sup-*` 的实例身份证明、Agent 访问令牌、证书固定、切换后从 informer 缓存读取 `idk-sup-*`、Agent Role 中对 Secret 的 get/list/watch）、**决策 1 卷表的"实例身份证明"行**与**决策 5 表的"实例身份证明"行与"工作空间 token"行**。**0.6.3：决策 1 中"首次启动的 Agent leader 生成"增加"已有 bundle 时不重新生成"与 bundle 只追加、决策 3 中签发由独立的 `issuer` 容器执行、决策 5 中 Supervisor 侧的 epoch fencing（`idk-epoch`、`STALE_EPOCH`、已见值持久化）、决策 6 中可选的只读 nodes superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md)**（决策 7/6/5/6）；Agent 只有 Shard namespace 内的权限（所有者裁决 0.6.3）。**0.6.5：决策 1 中"同一 bundle 由 Agent 写入 ConfigMap"精确为 DB 信任集（扣除 distrust 集）的投影，Gateway 与 Supervisor 都以该 ConfigMap 为信任锚（ADR-0035 补充 0.6.5）** |
| 日期 | 2026-10-21 |
| 关联需求 | FR-RT-006, FR-RT-011, NFR-SEC-005, NFR-SEC-010, NFR-SEC-011, INV-RT-008, INV-RT-009, AC-RT-013, AC-RT-031, AC-NFR-SEC-011, FS-031, FS-038, FS-065 |
| 相关 | [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（sidecar 的其余决策保持）；[ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md)（Gateway → Supervisor 的上游身份确认使用本 ADR 的证书）；[ADR-0016](ADR-0016-instance-identity-bootstrap.md)（已被取代；本 ADR 重新采用其"投射 ServiceAccount token 作为证据"，但以离线 JWKS 校验取代 TokenReview）；[ADR-0018](ADR-0018-shard-unified-partition.md) §11（Agent 无集群级权限，保持）；[ADR-0017](ADR-0017-authorization-model-v2.md) 补充 0.6.0（principal 取值） |
| 上游 | 所有者 2026-10-21 裁决 1；架构评审 ARCH-081/088/093/094、可靠性评审 REL-086/087（2026-10-20） |

## 背景

0.5.0（ADR-0024 决策 3）的实例身份证明由 Agent 在创建实例时生成（Supervisor 的 TLS 私钥与自签证书、Agent 访问令牌），写入每实例 Secret `idk-sup-<instanceId>`，Agent 以证书固定确认对端。评审指出：

1. Agent 切换后新 leader 要读回每个实例的 Secret 才能重连，因此需要对整个 Shard namespace 的 Secret 做 list/watch，informer 同时缓存了全部 `idk-ws-*` 工作空间机密（ARCH-081/088、REL-086）；Kubernetes RBAC 的 `resourceNames` 无法按前缀限定 `create`/`list`/`watch`，文档中"限 `idk-sup-*`"的承诺无法实现（Confirmed：K8s RBAC 语义）。
2. 读取路径是 Kubernetes 特有的，`RuntimeProvider` 没有契约途径取回实例身份证明，外部 Provider 在切换后无法重连（ARCH-081 (1)）。
3. 私钥以 Secret 进入 etcd 与集群备份；sidecar 以 `userUID` 运行而凭据经共享卷挂载，存在被主容器经符号链接读出的路径（ARCH-093、REL-087）。
4. 所有者裁决 7（ADR-0029）让 Supervisor 进入 IDE 流量路径，Gateway 也需要确认"对端就是该实例的 Supervisor"（REL-084），而 0.5.0 的证书固定只有 Agent 知道指纹。

所有者要求参考其他微服务系统的做法，目标为：新 leader 不需要读取每实例 Secret；Agent 不需要对 Secret 做 list/watch；不引入集群级权限。

### 业界做法调研（2026-10-21）

| 系统 | 做法 | 对本平台的启示 |
|---|---|---|
| kubelet TLS bootstrap | kubelet 以引导凭据（bootstrap token）提交 CSR，经 `certificates.k8s.io` 审批后获得客户端证书，`--rotate-certificates` 在到期前自动续签 [Confirmed：Kubernetes 文档] | "引导凭据 + CSR + 短期证书 + 自动续签"是标准模式；但 CSR 对象是集群级资源，审批需要集群级权限，不适合本平台 |
| SPIFFE/SPIRE `k8s_psat` | 节点上的 SPIRE Agent 读取投射 ServiceAccount token 发给 SPIRE Server；Server **经 TokenReview API** 校验，并查询 kube-apiserver 取得节点等信息，需要 ClusterRole：`tokenreviews create`、`pods`/`nodes` `get` [Confirmed：spiffe/spire 文档]；签发 SVID（X.509 证书，SAN 为 SPIFFE ID） | 投射 token 是合适的工作负载证据，SPIFFE ID 是合适的身份命名；但 TokenReview 正是 0.4.0 被否决的集群级权限（OQ-044），直接引入 SPIRE 也是一个新的有状态组件 |
| Istio | 工作负载侧的 istio-agent 生成私钥与 CSR，连同 ServiceAccount 凭据发给 istiod；istiod 校验凭据后签发证书，经 SDS 交给 Envoy，并在到期前重复该流程 [Confirmed：istio.io Security 概念文档]；默认证书有效期 24 h、约在一半时轮换 [二手资料：oneuptime 博客，与 Istio 默认值一致] | "私钥不离开工作负载、证书短期且自动轮换"；证书有效期与轮换点可直接借鉴 |
| Consul auto-encrypt | 客户端只需磁盘上的 CA 证书，启动时从服务器自动取得由内置 CA 签发的 TLS 证书，证书只在内存、自动轮换 [Confirmed：HashiCorp Consul 文档] | 信任锚（CA 证书）是公开信息，可以随配置分发；私钥与证书只在内存 |
| Nomad workload identity | 工作负载身份是 Nomad 签发的 JWT；Consul/Vault 以 Nomad 的 JWKS 地址离线校验这些 JWT（也可直接配置公钥），密钥按配置周期轮换并提前发布 [Confirmed：HashiCorp Nomad 文档] | JWT 可以只凭 JWKS 离线校验，不必回调签发者 |
| Kubernetes ServiceAccount issuer discovery | kube-apiserver 在 `/.well-known/openid-configuration` 与 `/openid/v1/jwks` 发布校验 ServiceAccount token 的公钥；**默认的 ClusterRoleBinding 把 `system:service-account-issuer-discovery` 授予 `system:serviceaccounts` 组**，集群内任何 Pod 都能读取 [Confirmed：Kubernetes 文档]；绑定到 Pod 的 token 含 namespace、Pod 名称与 UID、ServiceAccount 名称，kubelet 在到期前刷新 | 投射 token 可以**离线**校验，不需要 TokenReview，也不需要新增任何集群级授权 |

结论：采用"Istio 式 CSR 流程 + Nomad 式离线 JWKS 校验 + Consul 式公开信任锚分发"的组合，由每个 Shard 的 Agent 担任签发者，不引入 SPIRE 或服务网格。

## 决策驱动因素

1. 新 leader 不读取任何每实例 Secret；Agent 不对 Secret 做 list/watch；没有集群级权限（所有者裁决 1）。
2. 身份依据是"只有该实例这一次运行拿得到的证据"，不以网络位置为依据（ADR-0016 驱动 2、ADR-0024 驱动 4 保持）。
3. 私钥不离开持有它的进程所在的内存与 sidecar 专属的 tmpfs，不进入 etcd、DB、持久卷与备份。
4. 同一身份可以同时服务 Agent → Supervisor 与 Gateway → Supervisor（ADR-0029），不依赖只有 Agent 知道的指纹。
5. Kubernetes 特有的部分（投射 token、JWKS、Pod 对象）留在 Provider 内，Agent 核心组件只处理"证据 → 实例标识"的结果（ARCH-081 (1)）。
6. 控制面不可达时已运行实例的身份照常续签（NFR-AVL-002/003）。

## 备选方案

| 方案 | 新 leader 读每实例 Secret | Agent 的 Secret list/watch | 集群级权限 | 私钥进入 etcd | Gateway 能确认上游 | 评估 |
|---|---|---|---|---|---|---|
| A 0.5.0：Agent 生成每实例证书与令牌，写入 `idk-sup-*`，证书固定 | 是 | 是 | 无 | 是 | 否（只有 Agent 知道指纹） | 被评审否定（ARCH-081/088） |
| B Shard 密钥派生（ARCH-081 方案 B：`agent_token = HKDF(K_shard, instanceId)`，Ed25519 种子同样派生） | 否（重新计算） | 否 | 无 | 是（派生出的私钥仍需经 `idk-sup-*` 交给 sidecar） | 需把指纹放进路由表 | 对称共享秘密：`K_shard` 泄漏即可冒充该 Shard 过去与将来的全部实例，无法按实例吊销；轮换要保留上一代直到 `maxRunningDuration` 结束；私钥仍在 etcd 中 |
| C 引入 SPIRE（`k8s_psat` + workload API） | 否 | 否 | **是**（TokenReview、nodes/pods get） | 否 | 是 | 违反"不引入集群级权限"；新增有状态组件与运维面 |
| D Kubernetes CSR API（`certificates.k8s.io`）由 kube-controller-manager 或 Agent 审批 | 否 | 否 | **是**（CSR 为集群级资源，审批需集群级权限） | 否 | 是 | 违反"不引入集群级权限"；签发者固定为集群 CA |
| E 要求部署方安装服务网格（Istio/Linkerd） | 否 | 否 | 由网格承担 | 否 | 是 | 平台不能假设网格存在；与 C-003 的测试矩阵（kind、k3s）不符 |
| **F（选定）Agent 持有 Shard CA；sidecar 以投射 ServiceAccount token 作为证据提交 CSR；Agent 经 Provider 离线校验证据后签发短期证书；Agent ↔ Supervisor 为 mTLS，Gateway 以同一 CA 确认 Supervisor** | 否 | 否（只对两个固定名字的 Secret `get`/`update`） | 无（JWKS 读取由默认的 issuer discovery 绑定覆盖） | 否（只有 CA 私钥在一个固定 Secret 中，与 `idk-agent-credential` 同级） | 是 | 满足全部驱动因素；代价见"后果" |

## 决策

### 1. Shard CA（每个 Shard 一个，由 Agent 持有）

- 每个 Shard 一对 CA 密钥（ECDSA P-256 [Assumption：Envoy 与 Go 标准库均支持，验证方式为 AC-RT-031 (6)]），由该 Shard 首次启动的 Agent leader 生成，以 create-only 方式写入 Shard namespace 的 Secret `idk-shard-ca`（与 `idk-agent-credential` 同为平台组件凭据，NFR-SEC-010 第 (3) 类）；两个 Agent 副本（主与备）都读取它，因此**备用 Agent 也能签发**，签发不依赖 leader。
- CA 证书（公开信息）由 Agent 在 `Hello.workload_ca_bundle` 中上报，控制面写入 `shards.workload_ca_bundle`，经 `ShardConfig` 下发给本 Shard 的 Gateway（ADR-0029）；同一 bundle 由 Agent 写入 ConfigMap `idk-shard-ca-bundle`（只含公开证书），挂载到工作空间 Pod 的 sidecar 与快照辅助实例，供它们在签发请求时确认 Agent。
- CA 有效期 `runtime.workloadIdentity.caValidity`（默认 5 年 [Assumption，A-012]）；轮换（P2）经 bundle 同时包含新旧两张 CA 证书、重叠不短于证书有效期完成；CA 私钥泄漏的应急处置为重新生成 CA 并重启该 Shard 的工作空间（runbook）。

### 2. 证据：投射 ServiceAccount token，只挂载到 sidecar

- 工作空间 Pod 与快照辅助实例的 Pod 使用 ServiceAccount `idk-workload`（由部署方的 Helm chart 在 Shard namespace 中创建，**没有任何 RoleBinding**；Agent 不需要 serviceaccounts 权限）；Pod 级 `automountServiceAccountToken: false`；只在 sidecar（及辅助实例容器）上挂载一个投射卷：`serviceAccountToken{audience: "idekube-workload:<shardId>", expirationSeconds: 3600}`，由 kubelet 在到期前刷新（K8s 默认行为）。**主容器不挂载该卷**。
- token 绑定到 Pod：声明 `kubernetes.io.pod.{name, uid}`、`kubernetes.io.serviceaccount.name`、`kubernetes.io.namespace`；Pod 删除后 kube-apiserver 不再认可它（Confirmed：K8s 文档"Pod 删除后 60 s 吊销"），离线校验另以 Pod 对象的存在与 UID 补足这一点（决策 4）。

### 3. 签发流程（CSR）

```
sidecar 启动（idekube-supervisor run / snapshot）:
  1. 若 sidecar 专属 tmpfs（emptyDir{medium: Memory} idk-sup-run，只挂载到 sidecar）中已有未过半期的密钥与证书 → 直接使用（sidecar 重启不需要重新签发）
  2. 否则在内存生成 ECDSA P-256 私钥与 CSR
  3. 以 TLS 连接 Agent 的 WorkloadIdentityService（K8s：Service idk-agent，选择本 Shard 的全部 Agent 副本，端口 22990），
     以 idk-shard-ca-bundle 校验 Agent 的服务端证书（SAN = spiffe://idekube/shard/<shardId>/agent）
  4. IssueCertificate{csr, attestation{kind: K8S_PROJECTED_SA_TOKEN, token}}
  5. 收到证书链 → 写入 idk-sup-run（0600），在 :22999（Agent 管理接口）与 :22998（工作空间入口，ADR-0029）以该证书提供 TLS
  6. 证书过半期（含 ±10% 抖动）后以当时的投射 token 重复 2~5；失败按全抖动退避重试，直到证书过期
```

Agent 处理 `IssueCertificate`：

1. 调用 `RuntimeProvider.VerifyWorkloadAttestation(attestation) → WorkloadIdentity{kind: INSTANCE | SNAPSHOT_HELPER, id, providerRef}`（Provider 方法，决策 4）；失败 → `PERMISSION_DENIED` 并审计 `runtime.workload_identity.denied{reason}`。
2. 校验 CSR 的公钥类型与签名；忽略 CSR 中请求的任何名字，证书内容完全由 Agent 决定：
   - SAN URI：`spiffe://idekube/shard/<shardId>/instance/<instanceId>`（快照辅助实例为 `…/snapshot/<snapshotId>`）；
   - SAN DNS：`<instanceId>.instance.<shardId>.idekube.internal`（供 Envoy 按请求校验上游名字，ADR-0029 决策 4）；
   - 有效期 `runtime.workloadIdentity.certTTL`（默认 24 h [Assumption]，取 Istio 的默认值）；扩展用途 serverAuth + clientAuth。
3. 每个实例同时有效的证书数受限（`maxCertsPerInstance`，默认 4），超过即拒绝并告警（防止被盗用的 token 大量签发）。

Agent 自身：每个 Agent 副本以 Shard CA 为自己签发 SAN 为 `spiffe://idekube/shard/<shardId>/agent` 的证书（同一有效期与轮换规则），用于 `WorkloadIdentityService` 的服务端与连接 Supervisor 的客户端。

### 4. Provider 契约：离线校验证据（RuntimeProvider 抽象不漏出 K8s 概念）

- 新增 `RuntimeProvider.VerifyWorkloadAttestation(ctx, Attestation) (WorkloadIdentity, error)`；Agent 核心组件只消费返回的实例或辅助实例标识，不接触 token、JWKS 与 Pod 对象。`CreateInstanceRequest` 删除 0.5.0 的 `instance_identity_proof`；Provider 自己决定把什么证据交给 sidecar（K8s 为投射 token 卷）。
- **Kubernetes Provider 的实现**：
  1. 以 issuer discovery 取得 issuer 与 JWKS（`/.well-known/openid-configuration` → `jwks_uri`，默认 `/openid/v1/jwks`），以 Agent 自身的 ServiceAccount 凭据读取——由默认的 `system:service-account-issuer-discovery` 绑定覆盖，**不新增任何授权**；缓存 JWKS，遇未知 `kid` 立即刷新一次。集群移除了该默认绑定时，部署方以 `providerConfig.kubernetes.workloadIdentity.jwks`（静态公钥）或 `jwksUrl` 提供（与 Vault 的 `jwt_validation_pubkeys` 同理）。
  2. 校验签名、`iss`、`aud = idekube-workload:<shardId>`、`exp`/`nbf`（允许 60 s 时钟偏差）、`kubernetes.io.namespace` 等于本 Shard 作用域、ServiceAccount 名称为 `idk-workload`。
  3. 在 Pod informer（Agent 原本就对 pods 有 list/watch）中按 `kubernetes.io.pod.name` 找到 Pod，要求 UID 一致、未处于删除中、带本 Shard 的所有权标签与 `instance-id`（或 `snapshot-id`）标签；informer 缓存中找不到时以一致性读直读一次。
  4. 返回 `WorkloadIdentity{INSTANCE, instanceId}`（或 `SNAPSHOT_HELPER, snapshotId`）。
- **其他 Provider**（如 Docker，FR-RT-011）必须提供等价的证据与离线校验：证据只交付给该实例的 sidecar、绑定到该实例的这一次运行、可在不访问控制面的情况下校验 [Assumption：Docker Provider 以 `CreateInstance` 时生成的一次性引导令牌（只保存其哈希于容器标签）实现，验证方式为一致性测试第 10 项]。
- 一致性测试第 10 项改写为：以外部 fake Provider 运行时，Agent 切换后能重新连接全部 Supervisor（ARCH-081 的验证要求）。

### 5. Agent ↔ Supervisor：mTLS 与 epoch fencing

- Agent 连接 Supervisor 的 `:22999`（Pod IP 来自 Pod informer）：Agent 校验对端证书链到本 Shard CA、SAN URI 中的 `instanceId` 等于它要连接的实例；Supervisor 校验客户端证书链到同一 CA、SAN 为本 Shard 的 Agent 身份。0.5.0 的 Agent 访问令牌与证书固定删除。
- **切换后的重连**：新 leader 只需读取 `idk-shard-ca`（或使用自己已有的证书）与 Pod informer，即可逐个连接全部 Supervisor（并发上限与全抖动退避不变）；**不读取任何每实例 Secret**。
- **epoch fencing**（ARCH-087）：`SupervisorService` 与 `SnapshotHelperService` 的每个调用在元数据中携带 `idk-epoch`；Supervisor 拒绝低于已见最高值的调用（`STALE_EPOCH`），已见值写入 `idk-sup-run`（sidecar 重启后仍在，Pod 生命周期内有效）。只读的 `WatchStatus` 同样携带 epoch，低 epoch 的流被关闭。
- IP 被复用时，对端拿不出该实例的私钥与证书，连接失败（INV-RT-008 的语义不变，实现方式改变）。

### 6. Agent 的 Kubernetes 权限（取代 ADR-0024 决策 3 末段，OQ-044 的默认值更新）

Shard namespace 内的 Role：

| 资源 | 动词 | 说明 |
|---|---|---|
| pods | create, get, list, watch, delete | 不变 |
| `pods/log` | get | 不变（FR-WS-020） |
| persistentvolumeclaims | create, get, list, watch, delete | 不变 |
| secrets | **create, delete**（无法以 `resourceNames` 限定，如实说明） | 只用于 `idk-pull-*` 与 `idk-ws-*`；**不授予 list/watch**，也不授予对任意 Secret 的 get |
| secrets | get, update（`resourceNames: [idk-agent-credential, idk-shard-ca]`） | 自身凭据与 Shard CA |
| configmaps | create, get, update, delete | 只用于 `idk-workspace-hook-<agentVersion>` 与 `idk-shard-ca-bundle`（`create` 同样无法按名称限定，如实说明） |
| networkpolicies、jobs、events（read）、`coordination.k8s.io/leases` | 不变 | — |

- **集群级权限：无**；JWKS 的读取由集群默认的 issuer discovery 绑定覆盖；容量来源的只读 nodes 仍为可选（ADR-0018 §9）。
- 由于 `create`/`delete` 无法按名称限定，"Agent 只操作平台对象"的保证来自 Shard namespace 由平台独占（NFR-ISO-003）、所有权标签与删除前的标签复核（INV-RT-010），安装自检如实输出这一点（REL-086 (b)）。

### 7. 不再存在的对象与凭据

- 每实例 Secret `idk-sup-<instanceId>` 与 `idk-sup-snap-<snapshotId>`、Agent 访问令牌、证书固定：删除。
- **工作空间 token**（0.5.0 ADR-0024 决策 5 引入，供工作空间内 CLI 调用平台 API）：删除。没有需求依赖它（ARCH-092 的检索结果）；工作空间内需要平台 API 时，由用户像其他客户端一样使用自己的 PAT（属于用户自己的凭据管理）。

## 后果

- 正面：新 leader 不读每实例 Secret，Agent 不再 list/watch Secret，informer 不再缓存工作空间机密（REL-086 (b)、ARCH-088）；没有集群级权限；私钥不进入 etcd 与备份；Gateway 能以同一 CA 确认上游就是该实例（ADR-0029，REL-084）；外部 Provider 只需实现一个离线校验方法，切换后的重连与 K8s 无关（ARCH-081）；备用 Agent 也能签发，签发不依赖 leader 或控制面。
- 负面：平台多了一个由 Agent 运行的小型 CA（签发、轮换、bundle 分发）；sidecar 启动依赖本 Shard 至少一个 Agent 副本可达（与"Agent 创建实例"本来就同时成立）；证书 24 h 有效，**本 Shard 全部 Agent 副本连续不可达超过证书剩余有效期时，该 Supervisor 的证书过期，Gateway 与 Agent 都无法再连接它，工作空间入口不可用**（12 h 起告警，FS-065）；CA 私钥在一个固定 Secret 中，泄漏即可冒充本 Shard 的任何工作负载（与 `idk-agent-credential` 泄漏同级，依赖 NFR-ISO-003）。
- 残余风险：集群管理员移除了默认的 issuer discovery 绑定且部署方未提供静态 JWKS 时无法签发（安装自检报告）；kube-apiserver 长时间不可达时 JWKS 无法刷新，签名密钥轮换后新签的 token 无法校验（已签发的证书不受影响）。
- 需同步的工件：FR-RT-006/011、NFR-SEC-005/010/011、INV-RT-007/008、runtime spec §3/§4/§5.1~§5.3/§6/§9/§11/§12 与 interfaces §1~§3（`VerifyWorkloadAttestation`、`WorkloadIdentityService`、删除 `instance_identity_proof`、`WorkspaceSecrets.workspace_token`）、ADR-0017 补充 0.6.0（principal）、README §7"实例身份证明"、AC-RT-013/031、AC-NFR-SEC-011、FS-031/038、FS-065（新增）、T-RT-04/05/06、OQ-044。
