# ADR-0001：插件化 RuntimeProvider 抽象与 Agent 出站连接模式

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**决策第 4 条（每 Cluster 1 活跃 + 可选备用 Agent）与决策第 5 条中"`per-team` namespace（默认）"superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（2026-10-10，用户裁决 OQ-041/043）。其余部分仍有效。**0.6.0**：决策 3 中"将配置/机密下发给 Supervisor"已不适用——机密按类型经实例作用域的 Secret 投递（ADR-0024 决策 5），Agent 与 Supervisor 的身份见 [ADR-0028](ADR-0028-shard-workload-identity-mtls.md)，见文末补充 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-RT-001, FR-RT-002, FR-RT-003, FR-RT-005, FR-RT-008, FR-RT-012, C-004, C-006, G-004, INV-RT-006 |
| 上游 | [../architecture.md](../architecture.md) |

## 背景

工作空间需要由底层集群承载。用户要求 Kubernetes 为首选但不绑定，未来可接 Docker、VM、裸机、多集群（C-004）。目标部署环境中，运行时集群可能位于控制面无法主动访问的网络（C-006）。同时需要决定：承载抽象的粒度（抽象到什么层级）、抽象放在哪个进程、控制面与运行时如何通信。

## 决策驱动因素

1. 核心领域模型不得出现 Pod/Namespace 等 K8s 概念（C-004）。
2. 不要求控制面持有任何集群凭据；集群可以在 NAT/防火墙后（C-006）。
3. 接口由真实实现驱动，宁窄勿宽（goals.md 张力原则）。
4. 多集群是 P1，接口从一开始就要支持 N 个 Cluster。
5. 工作空间内 Supervisor 需要与平台通信，但工作空间不可信（信任边界 TB3）。

## 备选方案

### 方案 A：控制面直接持有各集群 kubeconfig，用 client-go 操作（Coder v1 / 早期 Gitpod 风格的一部分）

- 优点：实现最简单；无额外组件。
- 缺点：控制面集中持有高权限凭据；无法穿越 NAT；K8s 概念不可避免渗入控制面；接其他 Provider 时每种 Provider 的 SDK 都进控制面进程（INV-PLG-001 违反）。

### 方案 B：每个集群部署 Operator，控制面通过写 CRD 下发期望状态（Gitpod ws-manager-mk2 风格）

- 优点：K8s 原生、声明式、利用 controller-runtime 生态。
- 缺点：控制面仍需访问集群 API（或需额外同步机制）；真相源分裂（DB vs CRD）；对非 K8s Provider 无意义；C-005 要求控制面可不依赖 K8s 运行。

### 方案 C（选定）：每个 Cluster 部署 `idekube-agent`，Agent 出站连接控制面并建立 gRPC 双向流；Agent 内部托管 `RuntimeProvider` 插件（K8s Provider 内置，其他 Provider 可为外部 gRPC 进程）

- 优点：满足 C-004/C-006；控制面零集群凭据；Provider 实现与集群同居，可用集群本地 API/网络；Supervisor 只需访问同集群的 Agent，不需出站到控制面；接口是 gRPC，语言无关。
- 缺点：多一个组件需要部署与升级；Agent 成为每个集群的单点（通过主备租约缓解）；控制面需要处理长连接与分片（ADR-0006）。

### 方案 D：Provider 抽象在控制面进程内（Go 接口），Agent 只是"瘦代理"转发 K8s API

- 优点：Provider 逻辑集中，易测试。
- 缺点：等价于方案 A 加一层隧道；仍把 Provider SDK 拉进控制面；不同 Provider 的"瘦代理"形态差异大。

## 决策

采用 **方案 C**：

1. 定义 `runtime.provider.v1` gRPC 接口（见 [../../04-subsystems/runtime/interfaces.md](../../04-subsystems/runtime/interfaces.md)），以**实例（Instance）**与**卷（Volume）**为核心抽象，附加 `ExecSnapshot`/`RestoreVolume`、`GetCapabilities`、`WatchInstances`。接口中不出现 Provider 特定术语；Provider 特定参数通过 `WorkspaceClass.providerHints`（命名空间化键，如 `kubernetes.nodeSelector`）透传。
2. `idekube-agent` 是 Provider 的宿主进程，向控制面发起 `RuntimeAgentService.Connect` 双向流：控制面在流上下发命令（`CreateInstance` 等），Agent 回传事件（`InstanceEvent`、`VolumeEvent`、`Heartbeat{capacity}`）。
3. Supervisor 只与同集群 Agent 通信（`SupervisorService`），Agent 负责将心跳/状态中继到控制面并将配置/机密下发给 Supervisor。
4. 每个 Cluster 的 Agent 以 1 活跃 + 可选备用的方式运行，通过 DB 租约（经控制面）选主。
5. K8s Provider 的隔离实现：`per-team` namespace（默认）、NetworkPolicy 默认拒绝、Pod Security `restricted` 基线、PVC 持久卷；详见 runtime/spec.md。

## 后果

- 正面：核心代码对 `k8s.io/*` 零依赖（构建时检查）；新 Provider = 实现 gRPC 服务 + 通过一致性测试；多集群天然支持；控制面不可达时 Agent 自治运行（NFR-AVL-003）。
- 负面：需实现 Agent 的连接管理、协议版本协商（NFR-OPS-005）、对账逻辑（FR-RT-008）；调试链路变长（需 trace 贯通，FR-OBS-004）。
- 需要配套决策：ADR-0006（控制面如何分片处理 Agent 连接）、ADR-0005（Gateway 如何到达实例）。

## 关联

- 替代/影响：无。
- 实现子系统：[runtime](../../04-subsystems/runtime/spec.md)。

## 补充（0.3.4）：Agent 按 Shard 部署

[ADR-0018](ADR-0018-shard-unified-partition.md) 把 Shard 扩展为 Cluster 的统一分区单元：每个 Shard 对应一个 Provider 作用域（K8s 为一个 namespace），由一组 Agent（1 活跃 + 可关闭的备用，Shard 内本地选主）服务；Agent 凭据按 Shard 签发；K8s Provider 不再按 Team 创建 namespace，同一 Shard 的工作空间共用该 Shard 的 namespace（弱隔离，OQ-043）。方案 C 的其余决策（出站流、Provider 托管于 Agent、Supervisor 只连同集群 Agent）不变。

## 补充（0.6.0）：决策 3 的机密下发方式已被取代

- 决策 3 中"Agent 将配置/机密下发给 Supervisor"自 0.5.0 起不再成立：工作空间机密由 Agent 写入实例作用域的 Secret、以文件或 `secretKeyRef` 交给指定容器（ADR-0024 决策 5）；Agent 与 Supervisor 之间以 Shard CA 签发的短期证书做 mTLS（ADR-0028）。本 ADR 的其余部分（Provider 插件化、Agent 出站连接）不变。
