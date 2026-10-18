# ADR-0026：Gateway 重设计——Envoy 数据面 + 自研身份认证插件

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增，Gateway 整体重审的结论）。"Envoy + 自研身份认证插件"为所有者已确认的决定（issue #4），关闭 OQ-016；取代 [ADR-0005](ADR-0005-workspace-network-access.md) 决策 4（I3 自研 Go 反代）、决策 5（SSH 由 Gateway 终止并转发到 Supervisor 内置 SSH）与决策 2 中"控制台经一次重定向颁发 cookie"之外的凭据转发细节；ADR-0005 的寻址（N1/N2）、凭据 A2 与 direct/tunnel 双模保持有效；[ADR-0011](ADR-0011-gateway-shards.md) 决策 3"每 Shard 一个逻辑 Gateway"保持（一个逻辑 Gateway = 一组 Envoy + 认证插件的副本），其 SSH 入口（`sshHost`/`sshPort`）由本 ADR 决策 5 取代。OQ-018 随决策 5 关闭；已建立连接的撤销机制的里程碑与最长连接时长取值待 OQ-072；path 模式与工作空间之间浏览器隔离的冲突待 OQ-073；会话守卫的实现方式待 OQ-075 的 PoC。**0.6.0 补充**（所有者 2026-10-21 裁决 2、5、6、9 与 ADR-0029）：决策 2 第 4 步与决策 5 的转发目标、决策 7 的"注入"行、决策 9 的会话守卫实现、CLI 隧道的插件中继与 8 h 默认值、决策 10 superseded（上游改为 Supervisor 入口，见 ADR-0029）；tunnel 模式的副本发现、隧道 token 的过期语义、最长连接时长 24 h、Envoy 侧的头剥离与上游校验、SSH host key，见文末。**0.6.1：全部 tunnel 相关决策 superseded by [ADR-0031](ADR-0031-remove-tunnel-mode.md)**（所有者裁决 10）——决策 1 的"Agent 隧道终结与隧道中继"、决策 2 第 4 步的 `tunnel` 上游、决策 4 表"Agent 隧道"行、决策 9 的"Agent 隧道"段、决策 10 中关于 tunnel 模式的半句、补充 0.6.0 §2、§3 与 §5 中的 `relay` 集群和"tunnel 模式的连接随插件重启中断"；CLI 隧道不受影响。**0.6.3**：决策 6 与补充中 path 模式须显式确认 `acknowledgeNoBrowserIsolation` 的门槛删除（OQ-073 decided，补充 0.6.3 §1）；Gateway 服务凭据、Gateway 到控制面的连接与出站、插件的撤销推送 superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md) |
| 日期 | 2026-10-20 |
| 关联需求 | G-007, C-006, C-007, C-016, FR-NET-001~015, FR-IAM-008, FR-WS-003, FR-WS-009, NFR-AVL-002, NFR-SCA-004, NFR-SEC-001, NFR-SEC-005, NFR-SEC-009, NFR-PERF-004, INV-WS-013, INV-WS-016, INV-IAM-003, INV-IAM-007, INV-OBS-005 |
| 相关 | [ADR-0012](ADR-0012-no-anonymous-workspace-access.md)（无匿名访问，不变）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（访问审计的强制审计层仍是本地审计文件）；[ADR-0021](ADR-0021-console-origin-isolation.md)（控制台与工作空间入口不重叠，不变）；[ADR-0023](ADR-0023-idekube-container-image-contract.md)、[ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（上游是主容器 nginx 与 sshd） |
| 上游 | 所有者 issue #4（2026-10-16）："Gateway 采用 Envoy 与自研身份认证插件。请据此重设计网络接入和配置分发"；用户 2026-10-15 对已建立连接撤销目标的裁决（与新请求一致 ≤ 60 s，控制面不可达期间保持连接但设最长时长，OQ-054 第 1 项） |

## 背景

0.4.0 的 Gateway 是自研 Go 反代（ADR-0005 I3），所有协议边角（HTTP/2、WebSocket、超时、缓冲、TLS、限流）都由平台实现；SSH 由 Gateway 终止并以实例 token 转发到 Supervisor 内置 SSH；已建立连接的撤销、实例 token 机制、隧道凭据、浏览器隔离、仅 80/443 的部署都悬而未决（OQ-033/034/035/047/054）。所有者裁决改用 Envoy 与自研身份认证插件。同时，上游从 Supervisor 变为 idekube-container 的 nginx 与 sshd（ADR-0023/0024）。

## 决策驱动因素

1. 数据面的协议边角交给成熟实现；平台代码只承担身份、授权、审计与路由决定。
2. 无匿名旁路、fail-closed（C-016、INV-WS-013、INV-OBS-005）。
3. 只开放 80/443 的环境可用全部能力（IDE、端口、SSH、CLI 隧道、Agent 隧道）。
4. 控制面不可达时已认证访问继续 ≤ `maxStaleness`（NFR-AVL-002）；Gateway 凭据只能获取本 Shard 的数据（INV-IAM-006）。
5. 撤销对新请求与新连接 ≤ 60 s；已建立的长连接最终也被撤销（用户 2026-10-15 裁决）。
6. 工作空间之间的浏览器隔离（FR-NET-013）有可验证的机制。

## 备选方案

### 认证插件的接入方式

| 方案 | 评估 |
|---|---|
| P1 Envoy `ext_authz`（gRPC），授权服务为同一 Pod 中的 Go 进程，经 Unix 域套接字通信 | 稳定 API；每个请求与每个连接建立时同步判定；可设置/删除请求头、返回自定义拒绝响应（302、401、403、503）；`failure_mode_allow: false` 即 fail-closed；本地套接字的往返开销在亚毫秒级 [Assumption：验证方式为 AC-NFR-PERF-004]；不能在连接建立之后主动关闭它 |
| P2 Envoy 动态模块（dynamic modules，官方提供 Go SDK） | 进程内执行、可在流的任意阶段重置流；但官方文档标注为实验性，ABI 只保证在 Envoy X.Y 与 X.(Y+1) 之间兼容 [Confirmed：Envoy v1.39 文档] |
| P3 WASM（proxy-wasm） | 沙箱内执行，可使用定时器；Go 需经 TinyGo，运行时能力受限；审计的同步落盘与控制面同步仍需要宿主外的进程 |
| P4 Envoy 只做 TLS 与 L4，HTTP 由自研进程处理 | 等于保留自研反代，与所有者裁决不符 |
| **（选定）P1 为主 + "会话守卫"作为插件的第二个接入点**：请求与连接建立时的全部判定走 `ext_authz`；已建立长连接的撤销由会话守卫完成，优先以 P2 实现（与 Envoy 版本固定），PoC 不通过时回退为"可撤销的长连接经插件进程中继"（OQ-075） | 稳定路径承担全部安全判定；实验性部分只承担"在撤销后关闭已建立的连接"，失效时退化为最长连接时长兜底 |

### 配置分发

| 方案 | 评估 |
|---|---|
| X1 控制面中心化的 xDS 服务器，向全部 Envoy 推送每个工作空间的路由与集群 | 新增一个控制面扇出；每个工作空间一组 cluster/route，启停即产生 xDS 变更；Gateway 凭据的 Shard 限定需要在 xDS 服务器中重做 |
| **X2（选定）每个 Gateway 副本内的插件进程作为本地 xDS（ADS）服务器**：Shard 级配置（监听、证书、静态集群、路由骨架、限流参数）经 xDS 下发给同 Pod 的 Envoy；**每个工作空间的路由不进入 xDS**：插件在 `ext_authz` 判定时给出上游地址，Envoy 以原始目的地址集群（`ORIGINAL_DST`，按插件写入的请求头）转发 | xDS 内容与工作空间数量无关、变化很少；控制面接口不变（`WatchRoutes` 仍按 Shard）；Envoy 在插件不可达时保留最后一次配置 |

## 决策

### 1. 组件与职责

一个 Shard 的**逻辑 Gateway**（ADR-0011 决策 3，不变）是一组无状态副本；每个副本是一个 Pod，包含：

| 进程 | 职责 | 不负责 |
|---|---|---|
| **Envoy**（上游官方镜像，版本由平台固定） | TLS 终止（证书经 SDS）、HTTP/1.1、HTTP/2、WebSocket、SSE、上游连接池与超时、限流、按插件给出的上游地址转发、运维访问日志（FR-NET-012） | 任何身份与授权判定 |
| **认证插件进程**（`idekube-platform gateway`，组件名仍为 `gateway`，ADR-0019） | `ext_authz` 授权服务；本地 xDS（ADS）服务器；与控制面的同步（`GetShardConfig`、`WatchRoutes`、`WatchRevocations`、JWKS）；访问审计（本地审计文件，强制审计层）与补传；会话守卫；平台保留路径（`/_idk/callback`、`/_idk/status`、`/_idk/healthz`）的处理；Agent 隧道终结与隧道中继；活动汇总上报 | TLS 与 HTTP 协议实现 |

平台身份与授权服务（server 中的 `GatewayService`、identity 的 token 签发与 JWKS、tenancy 的 `WorkspaceAccessScope`）与插件的分工不变：**签发与权限判定在 server 完成**（`/auth/workspace-access`、`ExchangeToken`、`AuthorizeWorkspaceAccess`），插件只做本地验签、撤销检查、按 token 声明的范围与端口可见性判定（INV-IAM-007），不持有权限目录。

### 2. 请求处理管线（每个请求与每个连接建立）

1. Envoy 按 SNI/Host 选择本 Shard 的虚拟主机（subdomain：`*.<workspaceDomain>`；path：`<pathHost>`），未知主机直接 404（不含工作空间信息）。
2. 平台保留路径路由到插件进程的本地集群（`/_idk/callback`、`/_idk/status`、`/_idk/healthz`、`/_idk/files/` 的授权仍经 `ext_authz`）。
3. 其余请求经 `ext_authz`（`failure_mode_allow: false`；插件不可达 → 503 `GATEWAY_DEGRADED`，fail-closed）。插件依次：解析 `wsId`/端口 → 查本地路由表（不存在 → 404 通用页，PR-053）→ 认证（`idk_ws` cookie、Bearer 工作空间访问 token，或 Bearer PAT 在线换取并缓存 5 min）→ 撤销检查（`iat < issuedBefore` 即拒）→ 授权（INV-IAM-007；平台入口端口不可作为用户端口，INV-WS-016）→ 浏览器隔离检查（决策 6）→ 访问审计写本地审计文件（去重窗口内首次与每个新长连接；写失败 → 503 `AUDIT_UNAVAILABLE`）→ 返回 OK 与请求头变更（决策 7）。
4. Envoy 按插件写入的上游地址（`direct`：实例 Pod IP 与端口；`tunnel`：插件的隧道中继套接字）转发；WebSocket 升级与 SSE 由 Envoy 原生处理。
5. 浏览器未认证 → 302 到控制台 `/auth/workspace-access`（不变）；非浏览器 → 401。

插件对每个请求的判定只读本地内存（路由、JWKS、撤销、端口策略），不在请求路径上调用控制面（PAT 换取除外，其结果缓存）。

### 3. xDS 配置的生成、分发与恢复

- **生成**：插件以 Shard 配置（`GetShardConfig` 与 `WatchRoutes` 中的 `shard_config` 事件）与本地配置（监听、证书、限额）生成一份 xDS 快照：LDS（443 监听与 80 重定向监听）、RDS（每个 Shard 一个虚拟主机骨架：保留路径路由、工作空间路由、隧道路由）、CDS（`ORIGINAL_DST` 上游集群、插件本地集群、`ext_authz` 集群）、SDS（证书与私钥，从本地文件读取后经 SDS 下发，证书轮换不重启 Envoy）、RTDS（限流与采样等运行时参数）。快照版本 = Shard 配置版本与本地配置摘要。
- **分发**：插件在 Pod 内的 Unix 域套接字上提供 ADS（SotW）；Envoy 的 bootstrap 只包含 ADS 集群与节点标识（`shardId` + 副本 ID）；Envoy 不连接任何控制面地址。
- **恢复**：Envoy 与插件之间的 ADS 断开时，Envoy 继续使用最后一次接受的配置；插件重启后从内存重建快照（需要先从控制面取得 Shard 配置；控制面不可达时插件不就绪，见决策 9）并推送全量；Envoy 重启后从插件取得全量。配置被 Envoy 拒绝（NACK）时插件保留上一版本、告警 `idekube_gateway_xds_nack_total`，不重试同一版本。
- **校验**：插件在生成快照时校验证书覆盖本 Shard 的入口主机（不变）与控制台主机不重叠（ADR-0021）；不满足即不就绪。

### 4. 只提供 80/443 入口的部署

全部入口经 443，80 只做到 443 的重定向（以及可选的 ACME HTTP-01 质询）：

| 入口 | 形式（subdomain 模式；path 模式以 `https://<pathHost>/ws/<wsId>/…` 替换主机部分） |
|---|---|
| IDE（主容器 `:80` 的落地页与服务路径） | `https://<wsId>.<workspaceDomain>/` |
| 用户端口 | `https://<port>-<wsId>.<workspaceDomain>/` |
| SSH over WebSocket | `wss://<wsId>.<workspaceDomain>/_idk/ssh` |
| CLI TCP 隧道 | `wss://<wsId>.<workspaceDomain>/_idk/tunnel?port=N` |
| 带外文件管理（P1） | `https://<wsId>.<workspaceDomain>/_idk/files/…` |
| Agent 隧道（tunnel 模式） | `https://<tunnelHost>/idekube.gateway.tunnel.v1.TunnelService/Open`（gRPC over HTTP/2；`tunnelHost` 为 Shard 配置项，默认 `tunnel.<workspaceDomain>`，path 模式为 `pathHost`） |

不再要求独立的 SSH 端口（原 `sshHost:sshPort` 与 Gateway 的 `:2222`）与独立的隧道端口（原 `:9444`）。控制台可与 Gateway 共用同一 443 入口：Envoy 可把控制台主机（`auth.consoleUrl` 的主机）路由到 server（不经 `ext_authz`，server 自行认证），ADR-0021 的不重叠规则不变。

### 5. SSH over WebSocket（关闭 OQ-018）

- 用户以 CLI `idekube ws ssh-proxy <wsId>` 作为 OpenSSH 的 `ProxyCommand`（`idekube ws ssh-config` 生成配置；VS Code Remote-SSH 与 JetBrains Gateway 均使用该配置）：CLI 以 PAT 换取 `scope=full` 的工作空间访问 token，打开 `wss://…/_idk/ssh`（`Authorization: Bearer`），把标准输入输出桥接到该 WebSocket。
- Gateway 在升级前完成认证、授权（要求 `scope=full`）与访问审计（`workspace.ssh.connected`），然后把 WebSocket 转发到主容器 `:2222`（websocat → sshd，ADR-0023 C9）。**Gateway 不终止 SSH 协议**：SSH 会话端到端加密，在容器 sshd 处以公钥认证。
- 被接受的公钥：主容器启动时的 `IDEKUBE_AUTHORIZED_KEYS` 为 owner 的公钥；运行中的增删由 Supervisor 更新（ADR-0024）。经 `workspace.access.any` 访问他人工作空间的 SSH 需要平台 SSH 用户证书（契约扩展提案，OQ-076）；在此之前只有 owner 的公钥可登录，平台管理员的 SSH 访问不受支持。
- 结果：Gateway 不持有工作空间 host key，不需要实例 token 握手；SSH 的授权仍统一在 Gateway（没有平台授权的连接到达不了 sshd），sshd 的公钥认证是第二道确认。

### 6. 工作空间之间的浏览器隔离（FR-NET-013 的机制）

- **subdomain 模式**：每个工作空间与每个端口各为独立的源（`<wsId>.<domain>`、`<port>-<wsId>.<domain>`）；`idk_ws` cookie 为 host-only（不设 `Domain`，只发往签发它的主机）、`Secure`、`HttpOnly`、`SameSite=Lax`；插件对每个请求检查 Fetch Metadata 与 `Origin`：
  - 非导航请求（`Sec-Fetch-Mode` 不是 `navigate`，含 `cors`、`no-cors`、`websocket`）在 `Sec-Fetch-Site` 不是 `same-origin` 时拒绝（403 `CROSS_ORIGIN_DENIED`）；WebSocket 握手另要求 `Origin` 等于请求主机的源；
  - 导航请求只允许 `GET`/`HEAD` 来自其他源（打开链接、控制台跳转）；其他方法的跨源导航拒绝；
  - 请求不带 Fetch Metadata 头（非浏览器客户端，或不支持它的旧浏览器）时：带 `Origin` 且不等于本源 → 拒绝；不带 `Origin` → 按非浏览器处理（只接受 Bearer，不接受 cookie）。
  - 由此，一个工作空间中运行的代码在浏览器里向另一个工作空间（或另一个端口）发起的读取、带凭据的请求与 WebSocket 连接都被拒绝；同站点（同一 `workspaceDomain`）不再意味着可以互访。NFR-PORT-005 所列浏览器均发送 Fetch Metadata [Assumption：验证方式为 AC-NET-013 的浏览器矩阵]。
- **path 模式**：所有工作空间共用 `pathHost` 一个源，浏览器无法区分，**无法满足 FR-NET-013**。处置待 OQ-073：默认保留 path 模式但作为已知限制，`UpdateShardEntry` 把 `routingMode` 设为 `path` 时要求显式确认 `acknowledgeNoBrowserIsolation`，控制台在该 Shard 的工作空间入口显示提示。
- 应用自身的跨源需求（如 IDE 中预览端口）：同一工作空间的 IDE 源访问其端口源属于跨源，按上述规则只允许导航；需要嵌入的预览经 IDE 的导航打开新标签页 [Assumption：code-server 的端口预览以新标签页打开不受影响，验证方式为 AC-NET-013 (4)]。

### 7. 凭据转发规则

| 方向 | 规则 |
|---|---|
| 删除 | 平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）从 `Cookie` 头中删除；携带平台凭据的 `Authorization` 头删除（识别规则不变，ADR-0021 补充 0.3.9）；客户端传来的 `X-IDK-*`、`X-Idekube-Container-Access-Token` 请求头、`idekube-container-access-token` 查询参数与 `idekube_container_access_token` cookie 一律删除 |
| 注入 | 只对 IDE 入口（主容器 `:80`）注入 `X-Idekube-Container-Access-Token: <上游访问令牌>`（ADR-0023 C8，ADR-0024 决策 5）；对用户端口与 SSH/隧道不注入；另注入 `X-IDK-User-Id`、`X-Forwarded-For/Proto/Host`（只在可信代理来源上沿用客户端的转发头，ADR-0021 补充 0.4.0） |
| 不暴露 | 上游访问令牌只在插件内存与主容器中；运维访问日志与访问审计不记录任何凭据头 |

### 8. 认证、授权与访问审计（与 0.4.0 的差异）

- 授权规则、token 声明、撤销种类与 `issuedBefore`、访问审计的单位与去重、补传与清理全部保持（gateway spec §5.2/§5.7），只是执行位置变为插件的 `ext_authz` 处理器。
- **活动上报**：插件按工作空间汇总活动——每个转发的请求，以及长连接（WebSocket、SSH over WebSocket、隧道）中**客户端发往上游的字节**：Envoy 以 gRPC 访问日志服务（ALS）把每个请求/连接的日志回送插件，并对长连接按 `access_log_flush_interval` 周期发送中间记录，插件据字节增量判定活动（每个间隔内客户端字节超过 `gateway.activity.minClientBytesPerInterval` 才算活动，避免空闲打开的 IDE 标签页的保活流量阻止自动停止 [Assumption：阈值经 dogfood 校准，验证方式为 AC-WS-003]）；每 `gateway.activity.reportInterval`（默认 30 s）经 `GatewayService.ReportActivity` 批量上报（控制面不可达时只保留每个工作空间的最近活动时间，恢复后上报）；不活动计时以此为准（FR-WS-003，取代 Supervisor 心跳）。ALS 的连接关闭记录同时用于维护会话登记表（决策 9）。
- **运维访问日志**（FR-NET-012）：由 Envoy 输出 JSON（字段名与平台日志一致，不含头、query 与 body），best-effort、可采样（运行时参数），不进入审计；0.4.0 中"允许以 zerolog 实现"的条款失效。

### 9. 已建立连接的撤销、控制面失联与恢复、Gateway 重启与 Agent 隧道

- **撤销（新请求与新连接）**：撤销条目经 `WatchRevocations` 到达插件后立即生效，≤ 60 s（不变，INV-IAM-003）。
- **撤销（已建立的长连接：WebSocket、SSH over WebSocket、CLI 隧道）**：插件为每个长连接登记会话键（`sid`、`sub`、`tid`、`aud`、`iat`）；撤销条目到达时，会话守卫关闭匹配的连接（目标 ≤ 60 s，用户 2026-10-15 裁决）。实现：会话守卫是一个 Envoy HTTP 过滤器（动态模块，Go SDK），对升级后的流在建立时向插件登记、在收到插件的关闭通知时重置该流；PoC 不通过时回退为把这三类长连接路由经插件进程中继（插件直接关闭）——SSH 与 CLI 隧道的流量小，IDE WebSocket 的中继开销以 AC-NFR-PERF-004 验证（OQ-075）。**兜底**：所有长连接受 `gateway.session.maxConnectionLifetime` 约束（默认 8 h [Assumption]，OQ-072），到期由 Envoy 关闭（`max_stream_duration`），客户端重连时重新认证。里程碑：MS-01 交付兜底与新连接的撤销，会话守卫在 MS-02（默认，OQ-072）。
- **控制面不可达**：插件以缓存的路由、JWKS 与撤销服务；新连接在缓存超过 `degradedMode.maxStaleness`（默认 15 min）后拒绝（503 `GATEWAY_DEGRADED`）；**已建立的连接保持**，但仍受 `maxConnectionLifetime` 约束（用户 2026-10-15 裁决"保持连接但设最长时长"）；访问审计照常写本地审计文件，恢复后补传；活动只保留最近值。
- **恢复**：插件重新订阅 `WatchRoutes`（过期续传标记 → 全量快照）与 `WatchRevocations`（首批全量 + 周期全量校正，不变），撤销在恢复后立即作用于新连接与（会话守卫可用时）已建立连接。
- **Gateway 重启**：Envoy 重启（或副本被替换）会断开该副本上的连接，客户端重连到其他副本（无会话粘性，NFR-SCA-004）；Envoy 的热重启不在默认部署中使用。插件进程单独重启时，Envoy 的 `ext_authz` 调用失败 → fail-closed（503），已建立的连接不受影响；插件在取得 Shard 配置、全量路由与 JWKS 后就绪。控制面不可达期间重启的副本不就绪（OQ-034 的默认，不变：不落盘路由，NFR-SEC-010）。
- **Agent 隧道**（tunnel 模式）：Agent 经 443 的 `TunnelService/Open`（HTTP/2，Envoy 路由到插件）对本 Gateway 的每个副本建立隧道（副本须可被 Agent 逐个寻址，如每个副本一个 DNS 名或 headless Service；只有一个负载均衡地址时的副本间转发为后续提案）；首帧以 **短期隧道 token** 取代 0.4.0 中转发 Agent 长期凭据的做法：Agent 以其长期凭据向控制面换取 `aud = tunnel:<shardId>`、`epoch = 当前持有的 epoch`、有效期 10 min 的 JWT（离线验签，JWKS 与工作空间 token 共用），插件校验 `shardId` 等于本 Shard、`epoch` 等于路由表中本 Shard 的当前 epoch（不再信任自报 epoch，OQ-054 第 3、6 项），过期前在同一隧道内续期；同一 Shard 存在多条隧道时只保留 epoch 最高者。Agent 换主后旧隧道因 epoch 过低被关闭；隧道中断期间 tunnel 模式的工作空间返回 503 `SHARD_TUNNEL_DOWN`（不变）。

### 10. direct 模式下 Gateway → 主容器的传输（OQ-033 的新默认）

主容器 nginx 只监听明文 HTTP `:80`（ADR-0023），无法在不改动镜像的前提下使用 TLS。默认：direct 模式下 Gateway → 主容器为集群内明文，以 NetworkPolicy（只允许本 Shard Gateway 与 Agent 的入站）与上游访问令牌保护；需要加密时由部署方启用 CNI 层的节点间加密（如 WireGuard 模式）或服务网格的 mTLS，tunnel 模式本身经 TLS 隧道。该默认待 OQ-033 确认。

## 后果

- 正面：协议边角交给 Envoy；安全判定仍集中在平台代码且 fail-closed；xDS 与工作空间数量无关；全部入口可只经 443；SSH 端到端加密且无需 Gateway 持有 host key；浏览器隔离在 subdomain 模式下有可测试的机制；隧道不再转发 Agent 长期凭据，epoch 不再自报。
- 负面：Gateway 每个副本多一个进程与一个外部镜像（Envoy，Apache-2.0；版本固定并随平台升级，NFR-PORT-002 的气隙清单多一项）；`all-in-one` 与 Compose 部署需要随附 Envoy；会话守卫依赖实验性的动态模块或插件中继（OQ-075）；SSH 只接受 owner 公钥，直到 SSH 用户证书落地（OQ-076）；path 模式不满足浏览器隔离（OQ-073）。
- 需同步的工件：FR-NET-001~013 改写、FR-NET-014/015（新增）、FR-IAM-008、FR-WS-003/017、NFR-AVL-002、NFR-OPS-001、NFR-SCA-004、NFR-SEC-001/009、INV-IAM-003、INV-WS-013/016、gateway spec 与 interfaces（重写）、runtime spec §5.1/§5.2（隧道与 NetworkPolicy）、data-flow §3（重写）、architecture §2/§3/§8/§10、system-context、AC-NET-001/005/008/010/012/013 改写、AC-NET-015~017（新增）、FS-013/014/025 改写、FS-063（新增）、T-NET-*、README OQ-016/018/033/034/035/047/054/072/073/075/076。

## 补充（0.6.0）：上游改为 Supervisor 入口、tunnel 副本发现、隧道 token、最长连接时长、Envoy 侧加固与 SSH host key

### 1. 被取代的部分（ADR-0029）

- 决策 2 第 4 步、决策 5 的转发目标（主容器 `:80`、用户端口、`:2222`）→ 一律转发到该实例 Supervisor 的工作空间入口 `:22998`（TLS），由 Supervisor 经 loopback 转发（ADR-0029 决策 1）。
- 决策 7 的"注入"行 → Gateway 注入 `X-Idekube-Upstream-Token`、`X-IDK-Target`、`X-IDK-Session`；`X-Idekube-Container-Access-Token` 由 Supervisor 注入给 nginx。删除规则不变，另删除客户端传来的上述三个头。
- 决策 9 的会话守卫实现（动态模块或插件中继）与 CLI 隧道的插件中继 → 会话守卫在 Supervisor（ADR-0029 决策 5），CLI 隧道由 Supervisor 终结；OQ-075 随之有了结论（待所有者确认，§7）。
- 决策 10（direct 模式 Gateway → 主容器明文）→ Gateway → Supervisor 默认 TLS 并校验实例身份（ADR-0029 决策 4），OQ-033 关闭。

### 2. tunnel 模式的副本发现（所有者裁决 2："Shard Agent 可以通过集群内部通讯控制 Gateway 副本"；ARCH-082、REL-080 (2)）

- **机制**：Agent 不经对外的 443 负载均衡地址，而是经集群内部网络发现并逐个连接 Gateway 的每个副本：`ShardConfig.tunnel_endpoints = {discovery: DNS | STATIC, name, port, serverName}`——`DNS` 时 `name` 是一个解析为全部副本地址的名字（如 Gateway 所在 namespace 的 headless Service `idk-gateway-tunnel.<ns>.svc`），Agent 每 30 s 重新解析，对每个地址各维持一条隧道（TLS 的 SNI 与证书校验使用 `serverName`，默认 `tunnelHost`）；`STATIC` 时为副本地址列表。该字段属于 Shard 入口字段（`UpdateShardEntry`，`cluster.trust.manage`）。
- **就绪**：tunnel 模式下，没有本 Shard 当前 epoch 隧道的副本 readiness 为 false，从用户入口的负载均衡中摘除，因此不存在按概率出现的 `SHARD_TUNNEL_DOWN`。
- **适用范围**：Agent 能直接到达每个副本的地址——Gateway 与 Agent 在同一 Kubernetes 集群（例如 Gateway 部署在 DMZ namespace，网络策略禁止它访问工作空间 Pod 网络，因此使用 tunnel 模式），或 Gateway 所在网络向 Agent 提供逐副本可达的地址（多集群 DNS、专线或 VPN 上的 headless Service）。**与"Gateway 在 Agent 无法逐个寻址的另一网络、只暴露一个 443 地址"的前提冲突**：这种拓扑下该机制不适用，tunnel 模式的 Gateway 只能运行 1 个副本（安装自检在解析结果只有 1 个地址而 Gateway 报告多于 1 个副本时告警，并使无隧道的副本不就绪）；Gateway 副本之间在其所在集群内转发拨号请求是后续提案（OQ-079）。
- Agent 侧的隧道只在 Agent 主动发起时建立（出站），不改变 C-006 "运行时集群不接受入站"的前提。

### 3. 隧道 token 的过期语义（REL-080 (1)(3)）

- 隧道 token（`aud = tunnel:<shardId>`、`epoch`，有效期 10 min）只用于**建立**隧道：插件在首帧校验它；隧道建立后，token 过期**不**关闭隧道。Agent 在控制面可达时于隧道内续期；控制面不可达时隧道照常运行，与 direct 模式一致：新连接在缓存超过 `maxStaleness` 后被拒，已建立的连接保持（受最长连接时长约束）。这与用户 2026-10-15 的裁决"控制面不可达期间保持连接"一致。
- 隧道只在以下情形被关闭：同一 Shard 出现 epoch 更高的隧道；插件从控制面收到的 `currentEpoch` 高于该隧道的 epoch；Agent 主动关闭；凭据吊销（控制面可达时经 Shard 配置事件到达）。
- 新隧道的 epoch 高于插件缓存的 `currentEpoch` 时，插件先刷新 Shard 配置再判定；控制面不可达时，接受签名有效、未过期且 epoch 更高的 token（它证明控制面已把租约授予该 epoch），并关闭旧隧道。

### 4. 最长连接时长（所有者裁决 9："连接最长应该要能够保持 24 小时"；取代决策 9 的 8 h 默认）

- `gateway.session.maxConnectionLifetime` 默认 **24 h**，每个连接加 `[0, +10%]` 的随机抖动（`maxConnectionLifetimeJitter: 0.1`），因此任何已建立连接至少可以保持 24 h，同一时刻建立的连接不会同时到期（REL-082 (4)）。抖动的执行者为 Supervisor（ADR-0029 决策 5）；Envoy 的 `max_stream_duration` 设为上限 26.4 h 作为第二道兜底。
- 只作用于用户的长连接（IDE WebSocket、SSE、SSH over WebSocket、CLI 隧道），不作用于 Agent 隧道。
- 撤销对已建立连接的目标仍为 ≤ 60 s（会话守卫，随 MS-01 交付，ADR-0029 决策 5）；24 h 只是控制面长时间不可达等情形下的兜底，OQ-072 的取值部分由所有者裁决。

### 5. Envoy 侧的头剥离、集群选择与上游限制（ARCH-089、REL-084 (b)）

- HCM 的第一个 HTTP 过滤器（header mutation）删除客户端传来的全部 `x-idk-*`、`X-Idekube-Upstream-Token` 与 `X-Idekube-Container-Access-Token`，早于 `ext_authz`；`ext_authz` 以覆盖方式写入自己的头。
- `ext_authz` 返回后重算路由（`clear_route_cache`），按插件写入的 `x-idk-route` 选择集群：`ingress`（`ORIGINAL_DST`，地址取 `x-idk-upstream`，端口恒为 `22998`）、`relay`（tunnel 模式的插件隧道中继）、`local`（插件的保留路径）。xDS 生成时校验：每条指向 `ORIGINAL_DST` 或 `relay` 的路由都启用了 `ext_authz`，否则不下发。
- `ORIGINAL_DST` 集群的上游 TLS：信任锚为 Shard 的工作负载 CA bundle，SNI 与 SAN 校验取插件写入的 `x-idk-upstream-sni`（`<instanceId>.instance.<shardId>.idekube.internal`），`auto_sni` + `auto_san_validation`（ADR-0029 决策 4）。
- 插件只输出路由表中的端点；Gateway Pod 的出站 NetworkPolicy 只允许：本 Shard namespace 中工作空间 Pod 的 `22998`、控制面端点、DNS。
- 插件进程重启时：direct 模式的已建立连接不受影响（Envoy 直连 Supervisor）；tunnel 模式的连接经插件的隧道终结与中继，**随插件重启而中断**（决策 9 中"已建立的连接不因插件进程重启被关闭"只对 direct 模式成立，FS-063 同步更正）。

### 6. SSH host key（所有者裁决 5："host key 可以被用户设置，supervisor sidecar 在容器启动前安装，不考虑轮换问题"；ARCH-090）

- 每个工作空间一把 host key：创建时由平台生成 Ed25519 密钥对（私钥在 DB 中信封加密，公钥明文），owner 可经 `UpdateWorkspaceSettings.ssh_host_key`（只写，`workspace.settings.update`）上传自己的私钥（OpenSSH 格式，类型 ed25519、ecdsa 或 ≥ 3072 位 rsa）；修改在下次启动生效；平台不做轮换。
- 投递：启动时由 Agent 写入 `idk-ws-<instanceId>` 的 `ssh-host-key` 键，只投射给 sidecar；sidecar（原生 sidecar，先于主容器启动）把它写入 `idk-run`，平台钩子在 sshd 启动前安装（ADR-0023 补充 0.6.0 §5）。主容器的用户（容器内 root）能读到它——它属于该用户自己的工作空间。
- 客户端：`idekube ws ssh-config` 写入 `HostKeyAlias <wsId>` 与 `UserKnownHostsFile ~/.idekube/known_hosts`，公钥由 `GetWorkspaceSSHHostKey` 从控制面取得；因此重启工作空间、换用模板都不会出现主机标识变化的警告，两个工作空间的 host key 不同。
- 经 IDE 入口的 nginx `/ssh` 被 Supervisor 拒绝（404），SSH 只有 `/_idk/ssh` 一条路径，审计统一为 `workspace.ssh.connected`。
- JetBrains Gateway 经同一 `ProxyCommand` 连接为 [Assumption：验证方式为 AC-WS-015 (3)]。

### 7. 开放问题的变化

- OQ-033：由 ADR-0029 关闭（默认加密）。OQ-072：最长连接时长 24 h 由所有者裁决；会话守卫随 MS-01 交付（ADR-0029，待所有者确认这一范围变化）。OQ-075：动态模块与插件中继都不再需要，会话守卫在 Supervisor（作者结论，待所有者确认）；所有者已批准的 Envoy 动态模块 Go SDK 因此不引入。新增 OQ-079（单一 443 地址后的多副本 tunnel 模式）。

## 补充（0.6.1）：tunnel 模式删除（ADR-0031）

- 所有者裁决 10（"整个隧道机制都是多余的"）：Gateway 部署在其服务的 Shard 所在集群内，只以 TLS 直连 Supervisor 入口（ADR-0031 决策 1、2）。本 ADR 中被取代的部分见状态栏。
- 决策 4 的入口表删除"Agent 隧道（tunnel 模式）"一行与 `tunnelHost`；"只经 443"对用户入口保持不变。
- 补充 0.6.0 §5：`x-idk-route` 只剩 `ingress` 与 `local`；xDS 生成时的校验改为"每条指向 `ORIGINAL_DST` 的路由都启用了 `ext_authz`"；插件进程重启不中断任何已建立连接。
- 补充 0.6.0 §4 的最长连接时长：删除"不作用于 Agent 隧道"一句（已无此对象）。
- 补充 0.6.0 §7：OQ-079 随 tunnel 模式删除而作废（closed，不再适用）。
- 保留：CLI 隧道（`/_idk/tunnel`）、SSH over WebSocket、会话守卫在 Supervisor（ADR-0029）、浏览器隔离、凭据转发规则。

## 补充（0.6.3）：path 模式无门槛；Gateway 改经 Agent

上游：所有者 2026-10-17 裁决 1（OQ-073："workspace 和 console 本来就不是一个域名；即使 workspace 在一个域名下使用 path 模式，也不会影响 console"）与裁决 3（ADR-0035）。

1. **path 模式**：保留，作为已知限制记录——path 模式下同一 `pathHost` 下的工作空间彼此同源，**不提供工作空间之间的浏览器隔离**（FR-NET-013 只在 subdomain 模式满足）；控制台始终在独立域名（ADR-0021），不受影响。决策 6 中"`UpdateShardEntry` 设为 path 时须显式确认 `acknowledgeNoBrowserIsolation`"与 Gateway 启动时的相应校验删除（字段 `Shard.acknowledge_no_browser_isolation`、`ShardConfig.acknowledge_no_browser_isolation` 与错误原因 `BROWSER_ISOLATION_NOT_ACKNOWLEDGED` 删除，字段号保留）；限制写入安装文档与 Shard 管理页的说明，不设确认步骤。
2. **Gateway 的控制面连接**：认证插件不再持有 Gateway 服务凭据、不再直连控制面，改为以 Shard CA 证书连接本 Shard Agent 的中继（ADR-0035 决策 1/2）；到 Supervisor 的上游改为 mTLS（ADR-0035 决策 3）；会话守卫的推送由 Agent leader 执行（ADR-0035 决策 4），插件只在新请求上执行撤销。

## 补充（0.6.4）：subdomain 模式的浏览器隔离提前到 MS-01

所有者 2026-10-18："subdomain模式提前到MS-01"（OQ-062 decided）。决策 6 的机制不变；FR-NET-013 在 subdomain 模式下的隔离（Fetch Metadata/`Origin` 检查、host-only `idk_ws`）随 team 端口在 MS-01 交付（P0，AC-NET-013 为 MS-01）。MS-01 只提供 subdomain 模式，因此 MS-01 中 team 端口的跨工作空间浏览器风险由该机制消除，不再需要 OQ-062 候选中的发布说明告知、平台开关或控制台提示。path 模式仍按补充 0.6.3 为 MS-02 的已知限制。
