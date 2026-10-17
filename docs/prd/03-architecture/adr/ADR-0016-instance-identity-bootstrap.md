# ADR-0016：工作空间实例身份引导（Provider 提供的实例身份证明；Kubernetes 为投射 ServiceAccount token + TokenReview）

| 项目 | 值 |
|---|---|
| 状态 | **superseded**（by [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)，0.5.0；0.6.0 勘误 ARCH-096：状态取值统一为 `superseded`。ADR-0024 决策 3 又由 [ADR-0028](ADR-0028-shard-workload-identity-mtls.md) 取代——后者重新采用本 ADR 的"投射 ServiceAccount token 作为证据"，但以离线 JWKS 校验取代 TokenReview）。历史：proposed；0.3.4 补充见文末（ADR-0018：namespace 改为 Shard namespace、追加 Shard 归属校验）；**用户认为本设计存疑，Agent 权限下限随本 ADR 复核（OQ-044，deferred）**；0.3.6：**待重审**（OQ-044、OQ-055），不在 MS-00 的 accepted 门禁之内，复核输入见文末补充。**0.5.0：superseded by [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)**（所有者 issue #2：Supervisor 改为 sidecar；实例身份证明改为 Agent 生成、只挂载到该实例 sidecar 的实例身份证明，Agent 主动连接 Supervisor，不再使用投射 ServiceAccount token 与 TokenReview）；正文保留作历史 |
| 日期 | 2026-10-10 |
| 关联需求 | NFR-SEC-010, FR-RT-006, FR-IAM-012, INV-RT-007, INV-RT-008, INV-IAM-006, AC-RT-013, FS-031 |
| 上游 | 用户 2026-10-10 对 OQ-032 的裁决：改用 K8s 投射的 ServiceAccount token，不用 Pod IP + UID 核对 |

## 背景

NFR-SEC-010 要求工作空间 Pod 中不预置任何凭据，机密只在 Agent 与 Supervisor 的内存中传递。于是 Supervisor（以及快照辅助 Pod）启动后向 Agent `Register` 时，Agent 必须用某种不依赖预置凭据的方式确认"连接对端就是这个实例"，之后才能在内存中下发实例 token 与机密。0.3.1 的默认方案是由 Provider 实时核对对端 Pod IP 与 Pod UID（OQ-032），用户裁决改为 Kubernetes 投射的 ServiceAccount token。

## 决策驱动因素

1. 不在 Pod spec、Secret、ConfigMap 或 etcd 中存放任何可用于获取机密的凭据（NFR-SEC-010）。
2. 身份依据应是密码学证明，而不是网络位置（Pod IP 可能被复用，经 NAT/代理/服务网格时不可靠）。
3. 证明应绑定实例的这一次运行、短期有效、自动轮换，且不能被用来访问集群 API。
4. 领域模型不出现 Pod、ServiceAccount 等 K8s 概念（C-004）；其他 Provider 需要有等价机制。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 核对对端 Pod IP + Pod UID（0.3.1 默认） | 无需凭据；但以网络位置为身份依据，IP 复用、NAT 或服务网格下会误判；用户否决 |
| B Pod spec 中放一次性、短 TTL、绑定 Pod UID 的引导随机数 | 简单；随机数留存在 etcd 与 Pod 对象中，违反"不随意保存 secret" |
| C Agent 主动连接 Supervisor 推送 InstanceSpec | Supervisor 可校验 Agent，但 Agent 仍要靠 Pod IP 确认对端，与 A 同样以网络位置为依据 |
| D（选定）Provider 提供实例身份证明；Kubernetes 实现为 kubelet 投射的 ServiceAccount token（平台专用 audience），Agent 用 TokenReview 校验并核对 Pod | token 由 kubelet 经 TokenRequest 签发，不入 etcd、不是 Secret 对象，绑定 Pod 且 Pod 删除即失效，短期并自动轮换；audience 不是 API server，拿它访问 kube-apiserver 会被拒绝 |

## 决策

1. **抽象**：Supervisor 在 `Register` 时出示 Provider 特定的**实例身份证明**（`identity_proof`，对核心不透明）；Agent 调用 `RuntimeProvider.VerifyInstancePeer` 校验，校验通过后才在内存中下发实例 token、工作空间 token 与机密。快照辅助 Pod 使用同一机制（subject 为对应的 snapshotId），校验通过后 Agent 才向它推送预签名 URL。领域模型与核心只看到"身份证明"与"校验结果"。
2. **Kubernetes 实现**（全部位于 `plugins/runtime/kubernetes`）：
   - 每个 Team namespace 创建一个专用 ServiceAccount `idk-workspace`，**不绑定任何 RBAC**；工作空间 Pod 与快照辅助 Pod 使用它，并保持 `automountServiceAccountToken: false`（不挂载 API token）。
   - 显式挂载一个 projected `serviceAccountToken` 卷：`audience` 为平台专用值（配置项 `instanceIdentity.audience`，默认 `idekube-agent`），`expirationSeconds: 600`（K8s 允许的最小值），由 kubelet 自动轮换；只读挂载到 `/var/run/idekube/identity/token`，路径经环境变量 `IDEKUBE_IDENTITY_PROOF_FILE` 告知 Supervisor（路径不是机密）。
   - Supervisor 在每次 `Register` 或重连时**重新读取**该文件（应对轮换），先以公开的 Agent CA（`agent_ca_bundle`）校验 Agent 的 TLS 证书，再出示 token。
   - Agent 以 `TokenReview`（`spec.audiences = [平台 audience]`）校验：要求 `authenticated=true`、返回的 audience 包含平台 audience、用户名为 `system:serviceaccount:<该实例的 Team namespace>:idk-workspace`；从 `user.extra` 取 `authentication.kubernetes.io/pod-name` 与 `pod-uid`，与 Provider 记录的该实例当前 Pod（`idk-ws-<instanceId>`，快照辅助则为 `idk-snap-<snapshotId>` Job 的 Pod）核对，一致才通过；返回 Pod UID 作为 `instance_incarnation`。
   - **不再核对 Pod IP**：身份只以 TokenReview 结果为准；Pod IP 在 NAT、代理或服务网格下不可靠，作为附加检查只会带来误拒而几乎不增加安全性。连接对端地址仅记入日志与拒绝审计。
   - Agent 的集群 RBAC 增加 `tokenreviews: create`，以及在 `idk-team-*` namespace 中创建/读取 ServiceAccount 的权限。
3. **其他 Provider**：必须提供等价机制——身份证明由 Provider（或其宿主平台）签发、绑定实例的这一次运行、短期有效、不进入持久存储（至多存在于实例内的内存文件系统）、可由 Provider 校验，且不能用于访问底层平台的管理 API。例如 Docker Provider 需在其设计补充中说明（可选思路：经绑定挂载的 Unix socket 以对端凭据映射到容器）。一致性测试对所有 Provider 生效（runtime spec §12 第 10 项）。
4. **已接受的残余风险**：工作空间内的用户代码能读取该 token（与 Supervisor 同一容器）。它只能证明"我是这个 Pod"，最多换到用户自己工作空间的实例 token 与机密，而这些用户本来就有权访问；它不能访问集群 API，不能冒充其他实例，Pod 删除后即失效。

## 后果

- 正面：不在任何集群对象中存放凭据；身份依据是可校验的签名令牌而非网络位置；轮换与失效由 kubelet 与 API server 负责。
- 负面：`Register` 依赖 kube-apiserver 的 TokenReview——API server 不可用时新实例无法完成注册、已运行实例的 Supervisor 无法重连（FS-031）；每个 Team namespace 多一个 ServiceAccount 对象；Agent 多一项集群权限。
- 需同步的工件：NFR-SEC-010、INV-RT-007、INV-RT-008（新）、runtime spec/interfaces（`VerifyInstancePeer` 改为基于 `identity_proof`）、data-flow §2、AC-RT-002、AC-RT-013（新）、AC-NFR-SEC-010、FS-031（新）、T-RT-04/05/06。

## 补充（0.3.4）：Shard namespace 与 Shard 归属校验

- 决策 2 中的"每个 Team namespace"改为"每个 Shard namespace"：每个 Shard namespace 一个 `idk-workspace` ServiceAccount；TokenReview 校验的用户名为 `system:serviceaccount:<该实例所在 Shard 的 namespace>:idk-workspace`（[ADR-0018](ADR-0018-shard-unified-partition.md) §10）。
- 身份证明校验通过后，Agent 追加 Shard 归属校验：Pod 位于本 Shard 作用域，且其 `idekube.io/cluster-id`、`shard-id`、`instance-id` 标签与请求一致；控制面在首次通过时固定 `instance_incarnation`，并只把本 Shard 实例的机密下发给本 Shard 的 Agent（INV-IAM-006，ADR-0018 §7）。
- 决策 2 中"在 `idk-team-*` namespace 中创建/读取 ServiceAccount 的权限"改为 Shard namespace 内的 Role；`tokenreviews: create` 仍需 ClusterRoleBinding（TokenReview 为集群级资源）。用户 2026-10-10 表示 Supervisor 身份引导设计存疑，是否能做到零集群级权限随本 ADR 一并复核（OQ-044，deferred）。

## 补充（0.3.6）：待复核范围的登记与一致性清理

上游：用户 2026-10-15 裁决（Supervisor 身份复核继续推迟，不设最晚决策点）；评审发现 ARCH-019、ARCH-021、REL-022、REL-023、REL-035。

- 本 ADR 标注为**待重审**：不在 MS-00"ADR accepted"门禁之内（milestones MS-00）。MS-01 按当前基线实现，复核后可能返工（milestones 风险栏）。
- 一致性清理：快照辅助实例与 Supervisor 一样由**辅助实例主动连接 Agent 并 `Register`**（决策 1）；runtime spec §5.2 与 storage spec §5.1 中"Agent 主动连接辅助 Pod"的写法已改为此方向，data-flow §6 中"Agent 上传对象"的写法已改为"辅助实例经预签名 URL 上传、Store 不支持预签名时经 Agent 中转"。
- 复核输入（OQ-055）：快照数据面协议（ARCH-021）；实例 token 的签发、存储、校验与轮换（ARCH-019，与 Gateway 重审 OQ-054 共同）；Agent 的 readiness 语义与 Supervisor 定位活跃 Agent 的方式（REL-022）；Register 洪泛、TokenReview 缓存与 APF 隔离、kube-apiserver 不可达时 Agent 是否进入"fenced 中继"（REL-023，可靠性 DQ-6）；Agent CA 轮换与 Supervisor 的信任更新（REL-035）；Agent 集群级权限下限（OQ-044）。

## 补充（0.3.7）：勘误

上游：评审发现 ARCH-050 (3)、ARCH-047。本补充只追加，不改变本 ADR"待重审"的状态。

- §后果中"每个 Team namespace 多一个 ServiceAccount 对象"按 0.3.4 补充改为"每个 Shard namespace 多一个 ServiceAccount 对象"。
- Supervisor 不持有控制面服务身份（ServiceIdentity 不再有 `SUPERVISOR` 种类）：它只以实例身份证明向本 Shard 的 Agent 注册；Gateway → Supervisor 最后一跳的实例 token 是否兼用于其他方向，留给 OQ-054 第 2 项。

## 补充（0.5.0）：被 ADR-0024 取代

上游：所有者 issue #2（2026-10-16）。本补充只追加，正文保留作历史。

- 本 ADR 全文 superseded by [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)：Supervisor 不再是工作空间容器的 PID 1，而是 K8s 原生 sidecar；不再 `Register`，改由 Agent 主动连接 Supervisor；实例身份证明改为 Agent 在创建实例时生成、只挂载到该实例 sidecar 的实例身份证明（TLS 私钥与证书 + Agent 访问令牌），不再使用投射 ServiceAccount token、TokenReview 与 `idk-workspace` ServiceAccount。
- 驱动因素 2（身份依据是密码学证明而不是网络位置）与 4（领域模型不出现 K8s 概念）保留在 ADR-0024 中；驱动因素 1（"不在任何集群对象中存放凭据"）按所有者对机密投递的放宽改写（ADR-0024 决策 5）。
- 复核输入 OQ-044 与 OQ-055 的处置见 README §5（0.5.0）。
