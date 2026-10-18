# ADR-0031：删除 tunnel 模式——Gateway 部署在其服务的 Shard 所在集群内并直连 Supervisor 入口

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.1 新增）。落实所有者裁决 10（0.6.1）："我说的是 (a)，整个隧道机制都是多余的"——所有者确认裁决 2 的本意是 Gateway 与 Shard 同处一个集群，此时 direct 连接即可，tunnel 机制多余。**取代**：[ADR-0005](ADR-0005-workspace-network-access.md) 备选 G2 与决策 3 中的"G2 tunnel"；[ADR-0011](ADR-0011-gateway-shards.md) 决策 1 中的 `gatewayMode` 字段、决策 3 末句"也可部署在任何能接收该 Shard tunnel 的位置"、决策 7（tunnel）及其补充；[ADR-0018](ADR-0018-shard-unified-partition.md) 中 leader 建立/关闭 tunnel 的条款、§12 的 `TunnelService.Hello` 校验与"隧道只接受本 Shard 当前 epoch 的 Agent"不变量；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 决策 1 中"Agent 隧道终结与隧道中继"、决策 2 第 4 步的 `tunnel` 上游、决策 4 表"Agent 隧道"行、决策 9 的"Agent 隧道"段、决策 10 中关于 tunnel 模式的半句，以及补充 0.6.0 §2、§3、§5 中的 `relay` 集群与"tunnel 模式的连接随插件重启中断"；[ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md) 决策 2 (b) 中 Agent 到 `22998` 的放行与决策 8；[ADR-0017](ADR-0017-authorization-model-v2.md) 补充 0.6.0 中的 principal `AGENT_TUNNEL`；ADR-0019 补充第 2 条与 ADR-0020 补充 0.4.0 第 5 条中的"隧道终结"与 `TunnelService`。**0.6.1（二）：决策 2 的"自检（上游可达性探测）"与 condition `GatewayUpstreamUnreachable` 撤回（所有者裁决 14）**；决策 3（运行时集群必须接受用户网络到 Gateway 的入站）为所有者已确认的部署前提。**0.6.3：决策 2 中 Gateway 部署在"任意 namespace"改为本 Shard namespace，决策 3 推论中"Gateway 向外拨号连接控制面（`GatewayService`）"superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md)**（Gateway 只连接本 Shard Agent，运行时侧只有 Agent 向外拨号） |
| 日期 | 2026-10-22 |
| 关联需求 | C-006, C-007, FR-NET-008, FR-NET-011, FR-NET-014, FR-NET-015, NFR-AVL-002, NFR-AVL-008, NFR-PERF-004, NFR-SEC-001, NFR-SEC-005, INV-IAM-006 |
| 相关 | [ADR-0028](ADR-0028-shard-workload-identity-mtls.md)（Gateway 校验 Supervisor 证书，不变）；[ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md)（工作空间入口，不变）；[ADR-0021](ADR-0021-console-origin-isolation.md)（控制台主机与工作空间入口不重叠，不变） |
| 上游 | 所有者裁决 10（0.6.1）；0.6.0 对裁决 2 的落实（ADR-0026 补充 0.6.0 §2）与 OQ-079 |

## 背景

tunnel 模式（ADR-0005 G2）服务于 C-006 的一种场景：Gateway 无法主动访问运行时集群中的工作空间 Pod 网络，由该 Shard 的 Agent 向每个 Gateway 副本建立反向隧道，Gateway 经隧道拨号。0.6.0 按所有者裁决 2（"Shard Agent 可以通过集群内部通讯控制 Gateway 副本"）把它改为 Agent 经集群内部网络逐个连接 Gateway 副本，并把"只能经单一 443 地址到达 Gateway"的拓扑登记为 OQ-079。

协调者向所有者指出：Agent 能经集群内部网络逐个连到 Gateway 副本，意味着 Gateway 与 Agent 处在同一集群或网络中，此时 Gateway 同样能直接访问工作空间 Pod 的 Supervisor 入口，direct 模式就够了。所有者确认裁决 2 的本意就是 Gateway 与 Shard 同集群，tunnel 机制多余。

tunnel 模式为平台带来的复杂度：`TunnelService` 与隧道 token（`IssueTunnelToken`、principal `AGENT_TUNNEL`、epoch 校验与换主时的隧道替换）、`tunnelHost` 与 `tunnel_endpoints`、Envoy 的 `relay` 集群与插件的隧道终结和中继、无隧道副本的就绪耦合、`SHARD_TUNNEL_DOWN`、插件重启中断 tunnel 模式连接、Agent Pod 到 `22998` 的放行、tunnel 模式的性能预算（P95 ≤ 30 ms）与 Agent 换主期间的 IDE 中断，以及 OQ-079。

## 决策驱动因素

1. 所有者裁决 10：删除整个隧道机制。
2. C-006 仍然成立：控制面可能无法主动访问运行时集群，运行时侧组件必须向外拨号连接控制面。
3. 删除后不能留下"用户如何到达 Gateway"的空白：要明确它是部署方的责任，以及平台对它的要求。
4. 不影响用户侧的 CLI 隧道（`idekube port-forward`，FR-NET-006）。它是用户经 Gateway 的端口转发，不属于 tunnel 模式。

## 备选方案

| 方案 | 说明 | 结论 |
|---|---|---|
| A 删除 tunnel 模式（选定） | Gateway 部署在其 Shard 所在集群，只有 direct 一种连接方式 | 所有者裁决 10；删除一整套组件、凭据与故障模式 |
| B 保留 tunnel 模式，用于 Gateway 与运行时集群分处不同网络的部署 | 0.6.0 的形态 | 所有者裁决为多余；它的唯一价值是"运行时集群不接受任何入站"，而用户到 Gateway 的入站路径在该场景下本来就要由部署方提供（见决策 3） |
| C 只为 OQ-079 的单一 443 地址拓扑保留 | 副本间转发拨号 | 同 B，并额外引入副本间转发 |

## 决策

### 1. 只有一种连接方式：Gateway 直连 Supervisor 入口

- Shard 不再有 `gatewayMode` 字段；Gateway 对工作空间的全部流量都以 TLS 直连该实例的 `<Pod IP>:22998`（ADR-0029 决策 4 的实例身份校验不变）。"direct 模式"不再是一个可选模式的名字，只描述这条唯一的连接路径。
- 对外契约变化：`Shard.gateway_mode`、`Shard.tunnel_host`、`ShardConfig.tunnel_endpoints`、`UpdateShardEntry` 中的同名字段、`TunnelService`（`Open`、`Hello`、`DialRequest`）、`GatewayService`/`RuntimeAgentService` 中签发隧道 token 的 RPC（`IssueTunnelToken`）、principal `AGENT_TUNNEL`、错误原因 `SHARD_TUNNEL_DOWN`、Envoy 的 `relay` 集群、隧道相关指标（`idekube_gateway_tunnels`、`idekube_runtime_tunnel_*` 等）与审计事件 `gateway.tunnel.*` 全部删除。proto 字段号按惯例保留为 `reserved`，名称不再使用。尚未发布任何版本，因此不需要数据迁移。

### 2. 部署规则：Gateway 与其 Shard 处于同一集群（同一网络）

- Kubernetes Provider：Shard 的 Gateway 部署在该 Shard 所在的 Kubernetes 集群中（任意 namespace），由 Agent 的 Helm chart 一并部署（`gateway.enabled`，默认开启）。工作空间 Pod 的 NetworkPolicy 以 namespace 与 Pod 标签选择本 Shard 的 Gateway Pod 放行 `22998`。这条规则本身就要求 Gateway 与工作空间同集群。
- 其他 Provider（如单机 Docker）：Gateway 与该 Shard 的工作空间实例处于同一主机或同一容器网络。
- 自检（上游可达性探测）：Gateway 认证插件每 `gateway.upstreamProbe.interval`（默认 60 s [Assumption，A-012]）对一个已就绪实例的 Supervisor 入口做 TLS 握手探测（没有运行中的实例时跳过），结果经 `GatewayService.ReportUpstreamHealth` 上报；控制面（runtime）汇总本 Shard 各副本的结果，连续 `failureThreshold`（默认 5）次失败时 Shard 带 condition `GatewayUpstreamUnreachable`，告警 `idekube_gateway_upstream_reachable{shard_id} = 0`。Scheduler 不受影响：这时工作空间只是无法访问，数据不受影响（gateway spec §5.13）。
- 一个 Gateway 部署能否服务多个 Shard 仍待 OQ-047；本 ADR 不改变"每 Shard 一个逻辑 Gateway"。

### 3. 用户如何到达 Gateway：部署方的责任

- 用户（浏览器、CLI、SSH 客户端）到 Gateway 443 入口的网络路径由**部署方**提供，平台不提供、不代管。可选做法包括：集群的 `LoadBalancer` Service、带 TLS passthrough 的 Ingress 或 L4 负载均衡、NodePort 加企业负载均衡、位于 DMZ 的 TCP 反向代理（把 443 转发到集群内的 Gateway）、VPN 或专线。平台的 Helm chart 提供 `LoadBalancer`/`NodePort` 两种 Service 模板，以及上游终止 TLS 时的 `trustedProxies` 配置（FR-NET-007），不提供 DMZ 代理。
- 平台对这条路径的要求（写入安装文档与 `admin preflight --shard` 的检查项）：(a) 该 Shard 的 `workspaceDomain` 通配名（subdomain 模式）或 `pathHost`（path 模式）解析到这条路径的入口（A-011）；(b) 只需 TCP 443，80 可选（FR-NET-014）；(c) 能透传 WebSocket 与 HTTP/2（L4 转发或支持 WebSocket 的 L7 代理）；(d) 在 Gateway 之前终止 TLS 时，只有 `trustedProxies` 中的来源可以设置 `X-Forwarded-*`（ADR-0021 补充 0.4.0）。
- **C-006 的推论**（更新）：控制面无法主动访问运行时集群时，运行时侧的 Agent 与 Gateway 都只向外拨号连接控制面（Agent：`RuntimeAgentService`；Gateway：`GatewayService`，两者原本就是出站连接）；控制面永不向运行时集群发起连接。用户到 Gateway 的入站路径不属于控制面与运行时集群之间的连接，由部署方按上面的要求提供。如果一个运行时集群不能接受任何来自用户网络的入站连接，在它上面运行的工作空间就无法访问；平台不为这种部署提供绕行机制（所有者裁决 10）。

### 4. 连带的简化

- Agent：不再建立或关闭隧道；本地 leader 的职责只剩持有控制面流、受理 Supervisor、发起变更（ADR-0018 补充 0.3.6 §12 的隧道条款作废）；Agent 换主不再中断任何 IDE 会话（NFR-AVL-008 中 tunnel 模式的中断上限删除）。
- 认证插件：不再终结隧道、不再中继；插件进程重启不中断任何已建立连接，因为 Envoy 直连 Supervisor（FS-063 与 AC-NET-017 同步）。
- NetworkPolicy：工作空间 Pod 只放行本 Shard Gateway Pod 到 `22998`、本 Shard Agent Pod 到 `22999`（ADR-0029 决策 2 (b) 中的 `22998` 删除）。
- 性能：只保留一个额外延迟目标（P95 ≤ 10 ms，NFR-PERF-004）。
- 控制面不可达时的行为只剩一种（FR-NET-015 (4)、NFR-AVL-002）。
- 安全：攻击面减少一类凭据（隧道 token）与一个对外入口（`TunnelService/Open`）。

### 5. 保留的部分

- 用户侧的 CLI 隧道：`idekube port-forward`、`wss://…/_idk/tunnel?port=N`、Supervisor 入口的 `X-IDK-Target: tunnel:<n>`（ADR-0029 决策 1）与"CLI 隧道"这一术语保持不变，与 tunnel 模式无关。
- ADR-0026 决策 4 的"只经 443"（不含 Agent 隧道一行）、ADR-0026 补充 0.6.0 §4 的最长连接时长、§5 的头剥离与出站策略（`x-idk-route` 只剩 `ingress` 与 `local`）、§6 的 SSH host key 保持。

## 后果

- 正面：删除一整套组件（`TunnelService`、隧道 token 签发与校验、插件中继、`relay` 集群、端点发现与副本就绪耦合）、一类服务凭据与一个对外入口；故障模式减少（FS-025 删除，FS-063 简化）；Agent 换主与插件重启都不再影响已建立的 IDE 连接；OQ-079 不再存在。
- 负面（所有者已接受）：Gateway 与运行时集群分处不同网络、且运行时集群不接受来自用户网络的任何入站连接的部署不再受支持；这类部署需要由部署方提供到集群内 Gateway 的入站 TCP 路径（例如 DMZ 中的 TCP 转发），否则无法访问工作空间。
- 需同步的工件：C-006 推论与部署形态、C-007 推论；FR-NET-008（改写为部署规则）、FR-NET-011/014/015、FR-RT-013、FR-IAM 权限表中的入口字段；NFR-AVL-002/008、NFR-PERF-004、NFR-SEC-001/005；INV-IAM-006；domain-model（Shard 字段、principal）；architecture、system-context、data-flow；runtime spec/interfaces（`ShardConfig`、`Shard`、NetworkPolicy、leader 职责、指标）、gateway spec/interfaces（`TunnelService` 删除、§5.13 删除、配置与指标）、identity（隧道 token 的签发与撤销种类）；AC-NET-008（删除）、AC-NET-015/017、AC-NFR-AVL-008、AC-NFR-SEC-001、AC-NFR-PERF-004；FS-025（删除）、FS-001/063；traceability；milestones 与 implementation-plan 中的 tunnel 任务；README OQ-047/054/079 与 §7 术语"Shard 入口字段""认证插件""授权声明"。

## 补充（0.6.1 二）

- 所有者裁决 14：不保留 Gateway 上游可达性探测；决策 2 中的自检、`GatewayUpstreamUnreachable`、`idekube_gateway_upstream_reachable` 与相关配置删除。Gateway 连不上 Supervisor 入口时按普通上游错误处理（502）。
- 所有者对决策 3 的复核（"复核，当然要支持用户网络入站"）：运行时集群必须接受用户网络到 Gateway 的入站，这是部署前提；本 ADR 的写法不变。
