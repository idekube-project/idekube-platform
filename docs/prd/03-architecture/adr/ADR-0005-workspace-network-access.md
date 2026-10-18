# ADR-0005：工作空间网络接入方式

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**决策第 2 条中"`public` 端口不要求凭据"superseded by [ADR-0012](ADR-0012-no-anonymous-workspace-access.md)**（OQ-010）；**决策第 3 条中"G3 区域 Gateway 为 P1"及按 Cluster 配置连接方式 superseded by [ADR-0011](ADR-0011-gateway-shards.md)**（OQ-015）（均为 2026-10-10 用户裁决）。其余部分仍有效。**待重审**：Gateway 整体重审已由用户推迟且不设最晚决策点（OQ-033/034/035/047/054），本 ADR 不在 MS-00 的 accepted 门禁之内。**0.6.0 勘误（ARCH-096）**：0.5.0 的写法"决策 2 中……之外的凭据转发细节"指决策 2 的以下三项被 ADR-0026 决策 7 取代：(i) 转发前剥离的头与 cookie 清单，(ii) 向上游注入的请求头，(iii) 实例 token 的转发；决策 2 中"控制台经一次重定向颁发 per-workspace cookie"（A2）保持有效。**0.5.0**：Gateway 整体重审完成（所有者 issue #4）——**决策 4（I3 自研 Go 反代）与决策 5（SSH 由 Gateway 终止并转发到 Supervisor 内置 SSH）superseded by [ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)**，决策 2 的凭据转发细节以 ADR-0026 决策 7 为准；寻址 N1/N2、凭据 A2、direct/tunnel 双模仍有效；"待重审"标注解除。**0.6.1：备选 G2 与决策 3 中的"G2 tunnel" superseded by [ADR-0031](ADR-0031-remove-tunnel-mode.md)**（所有者裁决 10：删除 tunnel 模式，Gateway 部署在 Shard 所在集群并直连） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-NET-001~010, FR-WS-009, NFR-AVL-002, NFR-SEC-009, NFR-PERF-004, C-006, C-007, G-007 |

## 背景

浏览器 IDE、暴露端口、SSH 都需要从用户到达工作空间实例，并在途中完成认证与授权。需决定：路由寻址（子域名 vs 路径 vs 端口）、认证凭据的作用域、Gateway 如何到达位于不同网络的实例、Gateway 的实现形式。

## 决策驱动因素

1. 工作空间之间、工作空间与控制台之间 cookie/origin 必须隔离（NFR-SEC-009）。
2. 控制面不可用时已认证会话继续工作（NFR-AVL-002）。
3. 集群可能不可被 Gateway 直接访问（C-006）；可能没有通配符 DNS/证书（C-007）。
4. 需要 SSH（含 VS Code Remote-SSH、JetBrains Gateway）与本地端口转发。
5. 延迟开销小（NFR-PERF-004）。

## 备选方案

### 寻址

| 方案 | 评估 |
|---|---|
| N1（默认）子域名 `{wsId}.ws.domain` / `{port}-{wsId}.ws.domain` | 每工作空间独立 origin，安全最佳；IDE 无需 base path；需通配 DNS + 通配证书 |
| N2（备用）路径前缀 `/ws/{wsId}/` | 无通配需求；同 origin → 需 Gateway 做 cookie 路径隔离且 IDE 需支持 base path；某些 Web 应用在子路径下工作不佳 |
| N3 每工作空间独立端口 | 端口耗尽、防火墙不友好 |
| N4 每工作空间一个 K8s Ingress | 绑定 K8s；非 K8s Provider 无法实现；Ingress 对象数量大 |

### 凭据

| 方案 | 评估 |
|---|---|
| A1 控制台会话 cookie 放在父域 `.domain` | 工作空间 JS 可向控制台 API 发带凭据请求 → 不可接受 |
| A2（选定）per-workspace 短期 JWT cookie，`Domain` 仅限 `{wsId}.ws.domain`，`aud = wsId` | 隔离好；由控制台通过一次重定向颁发；Gateway 本地验签 |
| A3 Gateway 每次请求回查控制面 | 延迟高；控制面不可用则全部中断 |

### Gateway → 实例

| 方案 | 评估 |
|---|---|
| G1（默认 direct） Gateway 直连实例 IP:port（Gateway 与工作空间在同网络/同集群） | 最低延迟；要求网络可达 |
| G2（tunnel） Agent 向每个 Gateway 副本建立反向多路复用隧道（yamux/HTTP2），Gateway 通过隧道 dial 实例 | 穿越 NAT；额外一跳 ≤ 20 ms |
| G3 每 Cluster 一个区域 Gateway，DNS 按集群分流 | 延迟最优的多区域方案；需要区域 DNS 规划；P1（OQ-015） |

### Gateway 实现

| 方案 | 评估 |
|---|---|
| I1 Envoy + ext_authz + 自研控制面 xDS | 成熟的数据面；但 SSH 代理、tunnel、动态路由、cookie 颁发都需旁路服务，复杂度高 |
| I2 Nginx/OpenResty + Lua | 脚本化难维护 |
| I3（选定）Go 自研（`httputil.ReverseProxy` + WebSocket 透传 + `gliderlabs/ssh` + yamux） | 逻辑内聚；单二进制；性能足够（NFR-SCA-004）；代价是自己承担反代边角（HTTP/2、WebSocket、超时、缓冲） |

## 决策

1. 寻址：**N1 默认**，**N2 可配置备用**（`gateway.routing.mode: subdomain | path`）。
2. 凭据：**A2**。流程见 data-flow §3。~~`public` 端口不要求凭据；~~ **superseded by ADR-0012**：不存在匿名访问路径。`team` 可见性在 JWT 中携带 `teamId` 与角色快照（有效期内角色变更以撤销列表处理）。
3. 连接：**G1 direct 默认，G2 tunnel** ~~按 Cluster 配置；G3 区域 Gateway 为 P1。~~ **superseded by ADR-0011**：连接方式按 Shard 配置；每个 Cluster 可有多个 Shard，每个 Shard 一个 Gateway。
4. 实现：**I3**。
5. SSH：Gateway 监听 `:2222`，用户名 `{wsId}`，公钥认证映射到 User（FR-IAM-011）→ 授权 `workspace.access` → 转发到 Supervisor 内置 SSH（Supervisor 以实例 token 信任来自 Gateway 的连接；Gateway 与 Supervisor 之间走 direct/tunnel）。
6. 路由表：server 提供 `GatewayService.WatchRoutes`（增量流 + 周期全量），Gateway 本地缓存；JWKS 与撤销列表同理。

## 后果

- 正面：工作空间间 origin 隔离；控制面停机 15 min 内 IDE 继续可用；非 K8s Provider 同样适用；tunnel 模式满足 C-006。
- 负面：需要通配证书（默认模式）与文档化的 DNS 要求（A-011）；自研反代需要充分的协议测试（WebSocket、SSE、大文件、HTTP/2）；tunnel 模式下 Agent 需连接每个 Gateway 副本（副本数应小）。
- 风险：path 模式下第三方 Web 应用在子路径下的兼容性 → 文档明示限制。

## 补充（0.5.0）：Gateway 整体重审的结论

上游：所有者 issue #4（2026-10-16）。本补充只追加。

- 决策 4（I3：Go 自研反代）superseded by [ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)：数据面为 Envoy，身份、授权、审计与路由决定由自研认证插件以 `ext_authz` 与本地 xDS 提供（OQ-016 decided）。本 ADR 备选方案表中 I1 的评估（"SSH 代理、tunnel、动态路由、cookie 颁发都需旁路服务"）由 ADR-0026 以 SSH over WebSocket、插件终结隧道、`ORIGINAL_DST` 上游与插件保留路径解决。
- 决策 5（SSH 由 Gateway 终止并转发到 Supervisor 内置 SSH）superseded by ADR-0026 决策 5：SSH over WebSocket 经 443 转发到工作空间主容器的 sshd，Gateway 不终止 SSH（OQ-018 decided）。
- 驱动因素 1（"工作空间之间 cookie/origin 必须隔离"）的机制见 ADR-0026 决策 6（subdomain 模式下的 Fetch Metadata 与 `Origin` 校验、host-only cookie）；path 模式的冲突登记为 OQ-073。
- 寻址（N1 默认、N2 备用）、凭据 A2 与连接方式 G1/G2 保持有效。

## 补充（0.6.1）：tunnel 模式删除

- 决策 3 的连接方式只剩 G1 direct，且 Gateway 必须部署在其 Shard 所在的集群（同一网络）中（ADR-0031 决策 2）；用户到 Gateway 的入站路径由部署方提供（ADR-0031 决策 3）。
- 决策 5 中"Gateway 与 Supervisor 之间走 direct/tunnel"与后果中"tunnel 模式满足 C-006""tunnel 模式下 Agent 需连接每个 Gateway 副本"不再适用；C-006 的推论见 constraints（0.6.1）。
