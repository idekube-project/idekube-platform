# ADR-0011：Gateway 分 Shard 部署（每个 Cluster 可有多个 Shard，每个 Shard 一个 Gateway）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**决策 1 的 Shard 定义由 [ADR-0018](ADR-0018-shard-unified-partition.md) 扩展为 Cluster 的统一分区单元；决策 2 中"多 Shard 为 P1（MS-02）"与决策 7（tunnel 扇出）superseded by ADR-0018**（2026-10-10，用户裁决 OQ-041/042）。决策 3"每 Shard 一个 Gateway"的部署形态待 Gateway 整体重审确认（OQ-047）。其余部分仍有效。**待重审**（OQ-047、OQ-054），不在 MS-00 的 accepted 门禁之内。**0.5.0**：Gateway 整体重审完成——决策 3"每 Shard 一个逻辑 Gateway"由 [ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 确认（一个逻辑 Gateway = 一组 Envoy + 认证插件副本）；决策 1 与决策 6 中的 SSH 入口（`sshHost`/`sshPort`）superseded by ADR-0026 决策 5（SSH over WebSocket 经 443）；"待重审"标注解除（OQ-047 中"一个 Gateway 部署服务多个 Shard"仍 open）。**0.6.1：决策 1 中的 `gatewayMode`、决策 3 末句"也可部署在任何能接收该 Shard tunnel 的位置"、驱动因素 5 与决策 7（tunnel）及其各补充 superseded by [ADR-0031](ADR-0031-remove-tunnel-mode.md)**（所有者裁决 10） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-NET-001/002/005/008/011, FR-RT-003, NFR-SCA-001/004, NFR-AVL-002, NFR-SEC-005, INV-WS-014, INV-IAM-006, C-006, C-007, C-015, A-011, G-007 |
| 取代 | [ADR-0005](ADR-0005-workspace-network-access.md) 决策第 3 条中"G3 区域 Gateway 为 P1"的表述，以及 architecture.md 0.2.0 中"Gateway 作为控制面组件集中部署"的隐含假设 |
| 上游 | 用户 2026-10-10 对 OQ-015 的裁决："每个Cluster可能需要多个Shard，每个Shard一个Gateway" |

## 背景

0.2.0 基线把 Gateway 当作控制面内集中部署、无状态多副本的组件；到实例的连接按 Cluster 选择 direct/tunnel（ADR-0005 G1/G2），"每 Cluster 一个区域 Gateway"（G3）留待 MS-02 评估（OQ-015）。用户裁决比 G3 更进一步：一个 Cluster 可能需要多个 Shard，每个 Shard 由一个 Gateway 服务。需要决定：Shard 是什么、归谁所有、工作空间如何与 Shard 关联、URL/DNS/证书如何规划、Gateway 如何只服务自己的 Shard，以及与 C-015 规模上限的关系。

## 决策驱动因素

1. 延迟：Gateway 应靠近其服务的实例（NFR-PERF-004）；跨区域集中转发不可接受。
2. 网络可达性：大 Cluster 可能跨可用区/网段；direct 模式要求 Gateway 与实例网络可达（C-006）。
3. 故障域：一个 Gateway 故障只应影响其服务的那部分工作空间。
4. DNS 与证书规划：不同网段/区域可能需要不同的通配域名与证书；无通配时需 path 模式（C-007）；平台不自动创建 DNS（A-011）。
5. tunnel 扇出：tunnel 模式下 Agent 需连接其 Gateway 的每个副本（ADR-0005 后果），扇出应有界。
6. 规模：C-015（≤ 5,000 并发、≤ 20 Cluster）不变；Shard 不是为突破规模上限而设计。
7. 最小权限：Gateway 凭据应只能获取其所服务工作空间的路由（NFR-SEC-005）。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| K1 集中 Gateway（0.2.0 现状） | 控制面侧一组 Gateway 服务全部 Cluster | 最简单；跨区域延迟高；单一故障域；tunnel 模式下所有 Agent 连接所有 Gateway 副本 |
| K2 每 Cluster 一个区域 Gateway（原 G3） | 每个 Cluster 一个 Gateway，DNS 按 Cluster 分流 | 解决跨区域延迟；但跨可用区/网段的大 Cluster 仍只有一个接入域与故障域，不满足裁决 |
| K3（选定）Shard：每个 Cluster 有 ≥ 1 个 Shard，每个 Shard 由一个 Gateway 服务；工作空间持有卷期间绑定一个 Shard；每个 Shard 有自己的工作空间域 | 满足裁决；单 Cluster 单 Shard 时退化为 K2；故障域、DNS、证书按 Shard 独立 |
| K4 全局前置代理 / anycast 统一入口，再按 wsId 转发到 Shard Gateway | 多一跳；全局入口本身成为单点与延迟来源；需要全局负载均衡能力（与 C-003 异构环境冲突） | 否决 |

## 决策

1. **Shard 实体**归运行时上下文（runtime 子系统拥有，表 `shards`），是 Cluster 的网络接入分区：`id`、`clusterId`、`name`、`status`（SM-Shard）、`gatewayMode: direct|tunnel`、`routingMode: subdomain|path`、`workspaceDomain`（subdomain 模式，全局唯一）或 `pathHost`（path 模式）、`sshHost`/`sshPort`、可选 `providerHints`（放置提示，语义见 OQ-028）、`gatewayLastSeenAt`。`gatewayMode` 从 Cluster 移到 Shard。
2. **默认 Shard**：Cluster 创建时自动创建 `default` Shard。单 Cluster 单 Shard 是 MS-01 的唯一形态（等价于 K2）；多 Shard 为 P1（MS-02）。每 Cluster 的 Shard 数上限 `runtime.maxShardsPerCluster`（默认 4 [Assumption]）。
3. **每 Shard 一个 Gateway**：一个 Gateway（逻辑网关，可多副本、无会话粘性）恰服务一个 Shard。Gateway 本地配置只包含 `shardId`、服务凭据、TLS 证书/SSH host key、监听与限额；Shard 的路由模式、域名、SSH 入口等以 DB 中的 Shard 记录为唯一真相，由 Gateway 启动时经 `GatewayService.GetShardConfig` 获取（启动时校验证书覆盖该域名）。Gateway 通常部署在其 Shard 所在 Cluster 内（direct），也可部署在任何能接收该 Shard tunnel 的位置。
4. **凭据与路由按 Shard 限定**：Gateway 服务身份 `kind=GATEWAY, subjectRef=shardId`（INV-IAM-006）；`WatchRoutes`/`ListRoutes`/`WatchRevocations` 只返回本 Shard 的数据；凭据可轮换。
5. **绑定**：Scheduler 在为工作空间选择 Cluster 时同时选择该 Cluster 的一个 `ACTIVE` Shard（优先 Gateway 在线、绑定数少者；Gateway 离线不阻止绑定），写入 `Workspace.shardId`；绑定在卷存续期间不变（URL 稳定），卷释放（归档 T13、清除 T22）时清空；从归档恢复（T15）时随新 Cluster 重新选择。不支持把已绑定工作空间在线迁移到另一个 Shard。
6. **URL 与 DNS**：IDE `https://<wsId>.<workspaceDomain>`、端口 `https://<port>-<wsId>.<workspaceDomain>`；path 模式 `https://<pathHost>/ws/<wsId>/...`；SSH `ssh -p <sshPort> <wsId>@<sshHost>`。管理员为每个 Shard 配置通配 DNS（`*.<workspaceDomain>` → 该 Shard Gateway 的入口）与证书（A-011）。控制面在 `GetWorkspace` 中返回 `ideUrl` 与 `sshEndpoint`；控制台的 `/auth/workspace-access` 只允许重定向到该工作空间所绑定 Shard 的主机。
7. **tunnel**：tunnel 模式的 Shard，其 Cluster 的 Agent 对该 Shard Gateway 的每个副本建立隧道；Agent 的 `ClusterConfig` 按 Shard 下发隧道端点。扇出 = 本 Cluster tunnel Shard 的 Gateway 副本总数。
8. **规模一致性**：在 C-015 下，Gateway 总数 ≤ 20 × `maxShardsPerCluster`（默认 ≤ 80）；server 侧 `WatchRoutes`/`WatchRevocations` 流数 ≤ Gateway 总数 × 每 Gateway 副本数，均在单副本可承载范围内；路由总数仍 ≤ 5,000。Shard 不改变 ADR-0004 的 Revisit Trigger。

## 后果

- 正面：Gateway 靠近实例、延迟低；故障域按 Shard 隔离（一个 Shard 的 Gateway 不可用不影响其他 Shard，FS-028）；每个 Shard 可独立选择 subdomain/path 与 direct/tunnel，适配异构网络（C-003/C-006/C-007）；Gateway 凭据最小化；tunnel 扇出有界。
- 负面：需要运维的 Gateway 部署数量增加（每 Shard 一套）；工作空间 URL 依赖其 Shard（同一卷存续期内稳定，跨 Cluster 恢复后改变）；管理员需要按 Shard 规划 DNS 与证书；Shard 退役要求无绑定工作空间（无在线迁移）。
- 中性：Gateway 仍是平台运营的组件（信任域同控制面），但物理上可能运行在运行时 Cluster 中；须与工作空间网络隔离（工作空间 NetworkPolicy 只允许来自 Gateway/Agent 的入站，Gateway 的管理/隧道端口不对工作空间开放）。
- 需同步的工件：FR-NET-001/002/005/008/011、FR-RT-003、Shard 实体与 OWN-13、SM-Shard、INV-WS-014、INV-IAM-006、runtime/gateway/workspace/identity spec 与 interfaces、AC-NET-011、FS-028、MS-01/02 范围、T-RT-02、T-NET-10/11、T-WS-05。
- 开放：Shard 是否携带放置约束及退役迁移语义（OQ-028）。

## 补充（0.3.4）：Shard 成为统一分区单元

- 决策 1：Shard 不再只是网络接入分区，而是 Cluster 的统一分区单元——每个 Shard 有 1 个 Provider 作用域（K8s namespace）、1 组主备 Agent 与 1 个逻辑 Gateway（[ADR-0018](ADR-0018-shard-unified-partition.md) §1）。`shards` 表增加 `provider_scope` 与 Agent 上报字段。
- 决策 2：多 Shard 默认移至 MS-03（P2），与规模验证同批（OQ-045）；MS-01/02 只有 `default` Shard，但数据模型与协议以 Shard 为键。
- 决策 5：工作空间绑定 Shard 期间，其实例与卷位于该 Shard 的作用域内，"不支持在线迁移"由此成为物理约束（PVC 位于 namespace 内）；Shard 退役改为 drain + 强制退役（ADR-0018 §8）。
- 决策 7：tunnel 模式下，Shard S 的 Agent 只对 S 的 Gateway 副本建立隧道；Gateway 校验隧道的 `shard_id`、凭据 subjectRef 与 epoch（ADR-0018 §12）。
- 决策 8：推导扩展到 Agent——活跃 Agent 流 ≤ Shard 总数，备用不连控制面；切换时的重新注册突发见 ADR-0018 §6。
- 决策 3 中"一个 Gateway 恰服务一个 Shard"与每 Shard 一套 DNS/证书的运维代价，待 Gateway 整体重审确认（OQ-047）。

## 补充（0.3.7）：勘误

上游：评审发现 ARCH-050 (3)。本补充只追加，不改变本 ADR"待重审"的状态。

- 决策 7 中"Agent 的 `ClusterConfig` 按 Shard 下发隧道端点"：`ClusterConfig` 已于 0.3.6 删除（ADR-0008 补充），隧道端点由 `ShardConfig.tunnel_endpoints` 按 Shard 下发（runtime interfaces §2）。

## 补充（0.5.0）：Gateway 整体重审对本 ADR 的影响

上游：所有者 issue #4（2026-10-16），[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)。本补充只追加。

- 决策 3"每 Shard 一个 Gateway"保持：一个逻辑 Gateway 是一组无状态副本，每个副本由 Envoy 与认证插件进程组成；Gateway 凭据、路由与撤销仍按 Shard 限定（决策 4 不变）。
- 决策 1 与决策 6 中的 SSH 入口（`sshHost`、`sshPort`，`ssh -p <sshPort> <wsId>@<sshHost>`）由 ADR-0026 决策 5 取代：SSH 经 `wss://<wsId>.<workspaceDomain>/_idk/ssh`（或 path 模式的对应路径）进入，不再需要独立的 SSH 主机与端口；Shard 的这两个字段在首个发布前删除（ADR-0008 补充 0.3.6）。
- 决策 7 的 tunnel 扇出（已由 ADR-0018 取代）进一步改为：Agent 经 443 的 HTTP/2 连接每个 Gateway 副本，首帧使用短期隧道 token（ADR-0026 决策 9）。
- OQ-047 的"每 Shard 一套 Gateway + 通配 DNS + 证书"的运维代价不变，"SSH 入口"一项不再需要；是否允许一个 Gateway 部署服务多个 Shard 仍 open。

## 补充（0.6.1）：tunnel 模式删除

- Shard 不再有 `gatewayMode` 与 `tunnelHost`；每个 Shard 的 Gateway 部署在该 Shard 所在的集群中，直连工作空间实例的 Supervisor 入口（ADR-0031）。
- 后果中"每个 Shard 可独立选择……direct/tunnel""tunnel 扇出有界"与"Gateway 的管理/隧道端口不对工作空间开放"中的隧道部分不再适用；"每 Shard 一个逻辑 Gateway"不变（OQ-047 仍 open）。
