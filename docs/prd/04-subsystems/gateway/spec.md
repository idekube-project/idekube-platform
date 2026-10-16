# 子系统规格：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统规格 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [FR-NET-*](../../01-requirements/functional-requirements.md#net-网络接入), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md), [NFR-AVL-002](../../01-requirements/non-functional-requirements.md), [NFR-SEC-009](../../01-requirements/non-functional-requirements.md), [data-flow §3](../../03-architecture/data-flow.md) |

## 1. 目的

作为其所服务 Shard 内所有工作空间流量（HTTP/WebSocket、SSH、CLI 隧道）的唯一入口，完成认证、授权、审计、路由与转发，并在控制面不可用时降级运行。实现 FR-NET-001 ~ FR-NET-012（Shard 模型由 runtime 拥有，本子系统实现"每 Shard 一个 Gateway"的数据面）。

> 0.3.0 变更：每个 Gateway 只服务一个 Shard（ADR-0011）；取消 `public` 端口与匿名旁路，所有入口统一认证（ADR-0012）；访问审计以本地审计文件为强制层并补传控制面（ADR-0014）。
> 0.3.5 变更：宿主进程改用组件名并注明子命令 `idekube-platform gateway`（ADR-0019）；Gateway 设计不变。
> 0.4.0 变更（不属于 Gateway 整体重审）：撤销列表按 `(txid, id)` 基于提交水位增量接收，并以空续传标记周期重新订阅做全量校正、计差异（用户裁决 3，REL-065）；`WatchRoutes` 的服务端是 outbox 的广播读取者，续传标记早于清理边界时先发全量快照（ARCH-072、REL-068）；转发头只在可信代理来源上采用（REL-072，ADR-0021 补充 0.4.0）；404 页对已迁移的工作空间给出通用提示（PR-053）；服务级授权声明 `principal = GATEWAY`（用户裁决 5）。
> 0.3.9 变更（不属于 Gateway 整体重审）：`Authorization` 头剥离的识别规则（§5.3）、主机名规范化比较与 `DRAINING` Shard 照常服务（§5.8）（REL-058、ARCH-070，ADR-0021 补充 0.3.9）。
> 0.3.8 变更（REL-049，ADR-0021；不属于 Gateway 整体重审）：转发前剥离平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）与携带平台凭据的 `Authorization` 头（§5.3）；启动时校验本 Shard 入口不与控制台主机重叠、本地 `consoleUrl` 与 server 一致（§5.8）；控制面侧的签发编排 `WorkspaceAccessIssuer` 归本模块（ADR-0020 补充 0.3.8 §9）。
> 0.3.7 变更（一致性同步，不改 Gateway 设计）：新增 §5.10 如实写明当前没有工作空间之间的浏览器隔离，该要求（FR-NET-013）的机制列入重审（OQ-054 第 5 项，REL-040）；Shard 入口字段（路由模式、域名、`pathHost`、SSH 入口）与 `gatewayMode` 在有绑定工作空间时一律不可修改（REL-038）；Gateway 的本地审计写失败计数改用 observability 库的统一指标（ARCH-049）；隧道 epoch 为自报，列入重审（OQ-054 第 6 项，REL-047）。
> 0.3.6 变更（一致性同步，不改 Gateway 设计；Gateway 整体重审继续推迟，用户 2026-10-15 裁决）：端口策略按 token 的 `scope` 判定（PR-017）；撤销条目按粒度并带 `issuedBefore`（REL-020）；SSH 用户名只用 `<wsId>`（ARCH-038）；`tunnel.maxSessionsPerShard` 与错误 `SHARD_TUNNEL_DOWN`（ARCH-026）。以下问题登记为重审输入（OQ-054）：已建立连接的撤销（REL-019）、实例 token 机制（ARCH-019）、隧道凭据（ARCH-034）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 子域名/路径路由解析 → 工作空间 + 端口（仅本 Shard 的路由） | 决定路由存在与否（workspace 子系统发布路由）；Shard 的定义与生命周期（runtime） |
| 工作空间访问 token（JWT）验签、撤销检查、端口可见性（`private`/`team`）判定；**无匿名旁路**（INV-WS-013） | 签发 token（identity）与权限判定（tenancy，签发时完成） |
| HTTP/1.1、HTTP/2、WebSocket、SSE 反向代理 | 控制台 API 的路由（server 自身对外） |
| SSH 代理：公钥认证 → 用户 → 工作空间授权 → 转发到 Supervisor SSH | 工作空间内 shell（Supervisor） |
| CLI 端口转发隧道（WebSocket 承载 TCP） | — |
| direct / tunnel 两种到实例的连接方式 | 隧道的 Agent 侧（runtime） |
| TLS 终止（可选）、限流、连接上限 | 证书签发自动化（ACME 插件，P2） |
| 访问审计：放行前写本地审计文件（强制层，fail-closed），并补传到控制面（ADR-0014）；指标 | 审计查询与外部 Sink 投递（observability） |
| 运维访问日志：按请求/连接输出 JSON，best-effort（§5.9，FR-NET-012） | 日志采集与保留（部署方的日志管道） |
| 启动时获取本 Shard 配置（路由模式、域名、SSH 入口、`gatewayMode`）并校验证书 | DNS 记录与证书签发（A-011） |

**宿主进程**：gateway（`idekube-platform gateway`；每个 Shard 一个逻辑 Gateway，多副本；除本地审计文件外无状态）。

## 3. 内部组件

```mermaid
flowchart LR
  L[Listeners<br/>:443 HTTPS · :2222 SSH · :8080 health/metrics]
  RT["Router<br/>Host/Path → (wsId, port)"]
  AUTHN[Authenticator<br/>JWT 验签 · 撤销缓存 · 无匿名旁路]
  AUTHZ[Port Policy<br/>visibility × token claims]
  CB[Callback Handler<br/>/_idk/callback 设置 cookie]
  UP[Upstream Dialer<br/>direct TCP / tunnel yamux]
  PROXY[Reverse Proxy<br/>HTTP · WS · SSE]
  SSHP[SSH Proxy]
  TUNS[CLI Tunnel Server<br/>/_idk/tunnel]
  SYNC[Control Sync<br/>ShardConfig · WatchRoutes · JWKS · Revocations]
  CACHE[(本地缓存<br/>shard · routes · jwks · revocations)]
  AUDIT[Access Audit<br/>本地审计文件 · 补传]
  L --> RT --> AUTHN --> AUTHZ --> AUDIT --> UP --> PROXY
  L --> SSHP --> AUDIT
  L --> TUNS --> AUDIT
  SYNC --> CACHE
  RT & AUTHN --> CACHE
```

## 4. 数据（内存缓存 + 本地审计文件）

| 缓存 | 来源 | 刷新 |
|---|---|---|
| Shard 配置 `{shardId, clusterId, routingMode, workspaceDomain/pathHost, sshHost, sshPort, gatewayMode}` | `GatewayService.GetShardConfig`（启动时；变更经 WatchRoutes 的 `shard_config` 事件） | 实时 |
| 路由表 `wsId → Route{clusterId, shardId, endpoint, mode, teamId, ownerUserId, ports[{port, visibility}], phase}`（仅本 Shard） | `GatewayService.WatchRoutes`（增量流）+ 启动/每 5 min 全量；server 侧以 outbox 广播读取者实现（db spec §4.3），`resume_token` 为 outbox 位置，早于清理边界时先发全量快照（0.4.0） | 实时 |
| JWKS | `/.well-known/jwks.json` | 每 5 min + 遇未知 kid 立即 |
| 撤销列表（`SESSION`/`PAT`/`USER`/`USER_TEAM`/`TEAM`/`WORKSPACE`，各带 `issuedBefore`；0.3.6，REL-020） | `GatewayService.WatchRevocations`：首批为保留期内的全量（最后一条带 `snapshot_end`），之后按 `(txid, id)` 只推送提交水位以下的新条目，`resume_token` 为该位置（0.4.0，REL-065；0.3.9 以 `serial` 为游标会永久漏读晚提交的条目）；每 `cache.revocationFullResyncInterval` 以空 `resume_token` 重新订阅一次做全量校正，"全量中有而本地没有"的条目数计入 `idekube_gateway_revocation_resync_diff_total`（应恒为 0） | 实时；缓存最近 48 h |
| SSH 公钥 → userId 映射 | `GatewayService.LookupSSHKey(fingerprint)`（在线查询，结果缓存 60 s） | 按需 |
| 限流计数 | 本地令牌桶 | — |
| **本地审计文件**（唯一持久化数据）与补传游标 | 本进程产生的访问审计（ADR-0014） | 追加写；补传后推进游标 |

控制面不可用时：路由表与 JWKS 以缓存服务；撤销列表停止更新（风险窗口 = 不可用时长，可接受，NFR-AVL-002 的明示权衡）；访问审计照常写本地审计文件，恢复后补传。

## 5. 功能细节

### 5.1 路由解析

| 模式 | 规则 |
|---|---|
| `subdomain` | Host `^(?:(?P<port>\d{2,5})-)?(?P<ws>[a-z0-9]{26})\.(?P<base>…)$`，`base` 必须等于本 Shard 的 `workspaceDomain`；无 port → IDE（Supervisor HTTP 端口）；有 port → 工作空间内该端口 |
| `path` | Host 必须等于本 Shard 的 `pathHost`；`^/ws/(?P<ws>[a-z0-9]{26})(?:/port/(?P<port>\d+))?(?P<rest>/.*)?$`；重写 `rest` 为上游路径；为 IDE 注入 `X-Forwarded-Prefix` |
| 保留路径 | `/_idk/callback`、`/_idk/tunnel`、`/_idk/status`（需该工作空间访问凭据）、`/_idk/healthz`（Gateway 自身健康，不转发、不含工作空间信息）在任何工作空间 host 下由 Gateway 自身处理 |

路由不存在（含不属于本 Shard 的 wsId）→ 404 页面（"工作空间不存在或未运行"，含控制台链接，不包含任何工作空间信息）；`phase=INITIALIZING` → **认证通过后**返回启动进度页，进度轮询本 Gateway 的 `/_idk/status`（读本地路由表 `phase`，需同一工作空间访问凭据），不调用 server 的匿名端点（ADR-0012）。

### 5.2 认证与端口策略

```
任何入口（IDE、任意端口、SSH、CLI 隧道）—— 不存在匿名分支（C-016, INV-WS-013）:
  token 来源: Cookie idk_ws (浏览器) | Authorization: Bearer (PAT → 在线换取: 调用 server ExchangeToken, 缓存 5 min)
  无/无效 token:
    浏览器 (Accept: text/html) → 302 {console}/auth/workspace-access?ws=&redirect=<原 URL>
    其他 → 401
  撤销: 按 claims.sid / sub / (sub, tid) / tid / aud 匹配撤销缓存，且 claims.iat < issuedBefore → 401 TOKEN_REVOKED（只作用于新请求与新连接；已建立连接见 OQ-054 第 1 项）
  授权 (aud == ws:<wsId> 必须成立):
    IDE (无 port) / PRIVATE 端口 / SSH / CLI 隧道 → claims.scope == full && (claims.own || claims.any)
    TEAM 端口                                   → claims.tid == route.teamId && claims.scope ∈ {full, team-ports}   // INV-IAM-007
    有效但无权 → 403 (审计 workspace.access.denied)
  审计: 访问授予写本地审计文件 (§5.7)；写失败 → 503 AUDIT_UNAVAILABLE，不转发
  转发 (§5.3)
```

Cookie：`idk_ws=<jwt>; Domain=<wsId>.<workspaceDomain>; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=86400`（path 模式：`Path=/ws/<wsId>/`）。

### 5.3 上游连接

| 模式 | 实现 |
|---|---|
| `direct` | `net.Dial(endpoint.host:http_port)`；连接池按 wsId；可选 TLS（Supervisor 自签 + Agent 分发 CA，P1） |
| `tunnel` | 本 Shard 为 tunnel 模式时，本 Shard 的活跃 Agent 对本 Gateway 的每个副本发起 `TunnelService.Open`（0.3.4，ADR-0018：只接受本 Shard 凭据，换主时保留 epoch 最高的隧道）（gRPC 流或 WebSocket）→ yamux 会话；Gateway 以 `session.Open()` 打开逻辑流并发送 `DialRequest{instanceId, port}`；Agent 侧连接到实例并桥接 |

Gateway → Supervisor 请求头：`X-IDK-Instance-Token`（从路由表获得，Supervisor 校验；实例 token 的签发、存储、校验与轮换待重审，OQ-054 第 2 项）、`X-IDK-User-Id`、`X-IDK-Port`、`X-Forwarded-For/Proto/Host`；剥离客户端传来的 `X-IDK-*`。转发前同时从 `Cookie` 头中删除平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`），并删除携带平台凭据（PAT 或工作空间访问 token）的 `Authorization` 头：Gateway 已在认证阶段消费这些凭据，工作空间中的代码（包括 team 端口上的应用）看不到访问者的任何平台凭据（0.3.8，REL-049，ADR-0021）。

`Authorization` 头的剥离规则（0.3.9，ADR-0021 补充 0.3.9 §4，ARCH-070 (3)、REL-058 (d)）：删除 (a) Gateway 在本请求中用于认证的那个凭据头，以及 (b) 任何值为平台 PAT（前缀 `idk_pat_`）或由平台签名密钥签发（`iss` 等于平台 issuer）的 Bearer token 的 `Authorization` 头；其余 `Authorization` 头（如 team 端口上应用自己的 Basic 认证）原样转发。控制台与工作空间同源时，剥离不提供隔离，防线是启动与写入时的不重叠校验（§5.8）。

### 5.4 SSH 代理

```
ssh <wsId>@<本 Shard 的 sshHost> -p <sshPort>          # 0.3.6：用户名只能是工作空间 ID（ADR-0010 补充）
1. 解析用户名 → wsId；查路由表（仅本 Shard；无 → banner + 断开）
2. PublicKeyCallback: fingerprint → LookupSSHKey → userId；或 password = 一次性 SSH token (CLI 生成)
3. 授权: 调用 server AuthorizeWorkspaceAccess(user, ws) (缓存 60s)，要求结果 scope == FULL；否则断开 + 审计
3a. 审计: 会话建立写本地审计文件 (§5.7)；失败 → 断开（fail-closed）
4. 上游: Dial(endpoint.host:ssh_port) (direct/tunnel)；以 IDEKUBE-GW 握手发送实例 token；之后透明转发 SSH 字节流 (Gateway 不解密用户会话: 对上游重新建立 SSH 连接会导致 Gateway 需要持有工作空间 host key; 选定方案: Gateway 终止客户端 SSH, 对 Supervisor 以实例 token 建立内部 SSH, 转发 channel/request。[决策待细化 OQ-018])
5. 会话活动 → Supervisor 记为 activity
```

### 5.5 CLI 隧道（FR-NET-006）

`GET wss://<wsId>.<本 Shard workspaceDomain>/_idk/tunnel?port=5432`，Bearer PAT；要求换取的 token `scope = full`（`workspace.access` 或经资源门的 `workspace.access.any`）；隧道建立写本地审计文件（失败即拒绝）；每个 WebSocket 承载一条 TCP 连接（简单可靠）；CLI 本地监听并对每个入站连接新建 WebSocket。

### 5.6 限流与上限（FR-NET-009）

- 每工作空间并发连接 ≤ `maxConnsPerWorkspace`（默认 500）；每用户 ≤ 2000；超出 → 429/断开。
- 认证回调端点每 IP 60 次/分钟。
- 带宽限制（P2）：每工作空间令牌桶。

### 5.7 访问审计（ADR-0014）

- **单位**：新 WebSocket 连接、新 SSH 会话、新 CLI 隧道各一条 `workspace.access.granted`；普通 HTTP 请求按（userId、workspaceId、port）在 `audit.accessAuditWindow`（默认 5 min [Assumption]）内的首个请求记一条。拒绝（401/403）按（来源 IP、workspaceId、原因）在同一窗口内聚合为一条带计数的 `workspace.access.denied`，防止洪泛写满磁盘。
- **强制层**：授予事件在转发前同步追加到本地审计文件（组提交 fsync）；追加失败 → 503 `AUDIT_UNAVAILABLE`（SSH/隧道直接断开），不转发（INV-OBS-005）。已建立的连接不因后续写失败被中断。
- **补传**：后台 shipper 从游标处读取本地审计文件，经 `GatewayService.ReportAuditEvents` 批量提交（按 Shard 凭据鉴权），收到 `ack(lastId)` 后把游标落盘；控制面不可用时累积，恢复后按序补传；server 以事件 `id` 去重（at-least-once）。
- **清理**：已补传且超过 `observability.audit.localFile.retention` 的文件才可删除；磁盘使用率 ≥ 告警阈值（默认 80% [Assumption]）告警。

### 5.8 Shard 配置与凭据（ADR-0011）

- Gateway 本地配置只有 `shardId`、服务凭据、TLS 证书/SSH host key、监听与限额；路由模式、工作空间域/pathHost、SSH 入口与 `gatewayMode` 以 DB 中的 Shard 记录为准，启动时经 `GetShardConfig` 获取。
- 启动校验：TLS 证书须覆盖 `*.<workspaceDomain>`（subdomain）或 `pathHost`（path），否则启动失败；凭据所属 Shard 非 `ACTIVE`/`CORDONED`/`DRAINING` → 启动失败（0.3.9：`DRAINING` 的 Shard 上的工作空间照常访问，FR-RT-015）；`ShardConfig.console_url` 的主机等于 `pathHost`、等于 `workspaceDomain` 或位于其下（比较前规范化：小写、去末尾点、IDNA、忽略端口，0.3.9，ADR-0021 补充 0.3.9），或与本地配置的 `consoleUrl` 不一致 → 启动失败并输出冲突项（0.3.8，REL-049，ADR-0021）。
- 运行中 Shard 配置变更经 `WatchRoutes` 的 `shard_config` 事件推送；入口字段（`routingMode`、`workspaceDomain`、`pathHost`、`sshHost`、`sshPort`）与 `gatewayMode` 的变更只在 Shard 无绑定工作空间时允许（runtime `SHARD_IN_USE` 守卫，0.3.7 由"只有域名"扩展到全部入口字段），且只有持有不可委派的 `cluster.trust.manage` 者能修改（REL-038，FR-TEN-020）。

### 5.9 运维访问日志（FR-NET-012）

- **目的**：运维排障与流量分析（谁在何时访问了哪个工作空间的哪个端口、状态码、时延、字节数）。它**不是审计**。
- **单位**：每个 HTTP 请求完成时一条；WebSocket 在连接关闭时一条（含时长与字节数）；每个 SSH 会话、CLI 隧道在关闭时一条。
- **字段**（与平台 slog 日志同名、同脱敏规则，observability interfaces §4）：`ts`、`level`、`msg="access"`、`component="gateway.access"`、`request_id`、`trace_id`、`shard_id`、`workspace_id`、`user_id`（已认证时）、`kind`（ide / port / callback / status / tunnel / ssh）、`port`、`method`、`host`、`path`（不含 query 与 fragment）、`status`、`upgrade`、`bytes_in`、`bytes_out`、`duration_ms`、`upstream_duration_ms`、`remote_ip`、`user_agent`、`outcome`（ok / unauthenticated / denied / upstream_error / rate_limited / audit_unavailable）。不记录任何请求/响应头（含 `Cookie`、`Authorization`）、query 与 body；`path` 等自由文本经与 slog 相同的脱敏函数（JWT 形态值 → `[REDACTED]`）。
- **语义**：best-effort。记录经有界队列异步写到 stdout（与其他日志同一采集管道）或文件；队列满即丢弃并计 `idekube_gateway_access_log_dropped_total`；从不阻塞请求路径，从不 fail-closed；不进入审计层、不补传、可采样。
- **配置**：`accessLog.enabled`（默认 true [Assumption]）、`sampleRatio`（默认 1.0 [Assumption]）、`alwaysLogErrors`（5xx 与拒绝不受采样影响，默认 true）、`bufferSize`、`output: stdout | file`。
- **实现**：默认使用 `log/slog` 的 JSON 输出（字段名常量与脱敏函数来自 observability 库）。该热路径**允许**改用 `github.com/rs/zerolog`（MIT，用户 2026-10-10 已批准，仅限此处），前提是基准测试（每条记录的 CPU 时间与内存分配，基准用例纳入仓库）证明相对 slog 有显著收益；采用时必须复用同一字段名常量与脱敏函数，并有一致性测试（同一记录经两种编码器输出等价 JSON）。depguard 只允许 Gateway 访问日志包导入 zerolog，其余代码只用 `log/slog`。

### 5.10 工作空间之间的浏览器隔离（0.3.7，FR-NET-013，REL-040）

- **当前基线不提供工作空间之间的浏览器隔离**：path 模式下所有工作空间共用 `pathHost` 一个源；subdomain 模式下所有工作空间位于同一 `workspaceDomain` 之下（同站点），`SameSite=Lax` 的工作空间 cookie 会随同站点请求发送；WebSocket 握手不校验 `Origin`。因此在浏览器中打开的一个工作空间（IDE 或端口上的用户代码）可能以访问者身份向另一个工作空间发起请求或建立 WebSocket 连接。
- 工作空间访问 cookie 的 `Domain` 只限该工作空间 host，控制台会话 cookie 不发送到工作空间域：这只保护控制台会话，不构成工作空间之间的隔离（NFR-SEC-009）。
- 隔离机制（按工作空间区分的源、`Origin` 校验、cookie 命名与作用域或其组合）属于 Gateway 整体重审（OQ-054 第 5 项），本轮不设临时机制；在此之前平台不对外宣称工作空间之间的浏览器隔离。

与访问审计（§5.7）的区别：

| 维度 | 访问审计（§5.7） | 运维访问日志（§5.9） |
|---|---|---|
| 目的 | 合规、可归因（C-008） | 运维排障、流量分析 |
| 单位 | 访问授予（新连接、去重窗口内首个 HTTP 访问）与聚合的拒绝 | 每个请求 / 每个连接 |
| 持久化 | 本地审计文件，组提交 fsync，补传到 `audit_events` | 异步写 stdout/文件，交给部署方日志管道 |
| 失败语义 | fail-closed（写不进去就拒绝访问） | best-effort（满了丢弃并计数） |
| 采样 | 从不采样 | 可配置采样（错误不采样） |
| 保留与查询 | 审计保留策略；审计查询 API | 由部署方日志系统决定 |
| 内容 | actor、resource、action、outcome | HTTP 级状态码、时延、字节数（无头、无 query、无 body） |

## 6. 配置项

```yaml
gateway:
  shardId: 01J9SHARD...                   # 本 Gateway 服务的 Shard（ADR-0011）
  listen: { https: ":443", ssh: ":2222", admin: ":8080" }
  routing:
    pathBase: /ws                         # path 模式前缀；路由模式与域名来自 Shard 配置
  consoleUrl: https://console.example.com
  controlPlane: { endpoint: server.idekube.svc:9443, credential: ${env:IDEKUBE_GW_CREDENTIAL} }   # 按 Shard 签发的服务凭据
  tls:
    mode: terminate                       # terminate | passthrough(上游 LB 终止)；两种模式下对外入口都只能是 HTTPS（NFR-SEC-001）
    certFile: /etc/idekube/tls/tls.crt   # 须覆盖本 Shard 的 *.<workspaceDomain> 或 pathHost
    keyFile: /etc/idekube/tls/tls.key
    trustedProxies: ["10.0.0.0/8"]        # passthrough 模式信任 X-Forwarded-*
  upstream:
    dialTimeout: 5s
    idleConnTimeout: 90s
    maxIdleConnsPerWorkspace: 32
    responseHeaderTimeout: 60s            # IDE 长轮询友好
  tunnel:
    listen: ":9444"
    maxSessionsPerShard: 2                # 0.3.6 改名（ARCH-026）
  ssh:
    hostKeyFile: /etc/idekube/ssh/host_key
    banner: "IDEKube"
    idleTimeout: 2h                       # 已建立连接的最长时长与撤销属于重审范围（OQ-054 第 1 项）
  limits:
    maxConnsPerWorkspace: 500
    maxConnsPerUser: 2000
    authCallbackPerIpPerMinute: 60
  cache:
    routesFullResyncInterval: 5m
    jwksRefreshInterval: 5m
    revocationRetention: 48h
    revocationFullResyncInterval: 5m      # 0.4.0（REL-065）：与路由全量同频 [Assumption，A-012]
  trustedProxies: []                      # 0.4.0（REL-072，ADR-0021 补充 0.4.0）：只在来自这些 CIDR 的连接上采用 X-Forwarded-*；为空时只认 Host/:authority
  degradedMode:
    allowStaleRoutes: true
    maxStaleness: 15m                     # 超过后新连接拒绝 (已建立连接不断；控制面不可达期间已建立连接的最长时长待 OQ-054 第 1 项)
  accessLog:                              # 运维访问日志（§5.9），best-effort，非审计
    enabled: true                         # [Assumption]
    sampleRatio: 1.0                      # [Assumption]
    alwaysLogErrors: true
    bufferSize: 10000
    output: stdout                        # stdout | file
  audit:
    accessAuditWindow: 5m                 # [Assumption] HTTP 访问去重窗口（§5.7）
    shipBatchSize: 500
    shipInterval: 2s
    # 本地审计文件目录、轮转与保留在 observability.audit.localFile（全进程共用，ADR-0014）
```

## 7. 依赖

server（`GatewayService`：GetShardConfig、WatchRoutes、WatchRevocations、LookupSSHKey、AuthorizeWorkspaceAccess、ExchangeToken、ReportAuditEvents）、identity（JWKS、按 Shard 签发的服务凭据）、runtime（Shard 记录与 Agent tunnel）、observability（本地审计文件库）。

## 8. 生命周期

- 启动：加载 TLS/host key → `GetShardConfig` 并校验证书 → 打开本地审计文件并启动 shipper → 拉本 Shard 全量路由 + JWKS → 就绪（`/readyz` 在首次全量成功后为 200）。路由表含实例 token，**不写本地快照文件**（NFR-SEC-010；0.3.1 删除原"P2 可选本地快照降级就绪"）：控制面不可用期间重启的 Gateway 副本不会就绪，由仍在运行的副本继续服务。
- 运行：维持 Watch 流（断线重连 + 全量对账）。
- 关闭：停止接受新连接；等待进行中连接 ≤ `drainTimeout`（30 s）；WebSocket 发送 Close 帧；在 `drainTimeout` 内尽力完成审计补传（未补传部分留在本地审计文件，卷类型见 OQ-031）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| server 不可达 | 使用缓存路由与 JWKS；新 cookie 颁发失败 → 用户看到"控制面暂不可用"页；已有 cookie 用户不受影响 ≤ `maxStaleness` |
| 上游实例不可达 | 502 + 重试 1 次（幂等 GET）；连续失败 → 路由标记 `unhealthy` 并上报（供 workspace 子系统 condition） |
| JWT kid 未知 | 立即刷新 JWKS 一次；仍未知 → 401 |
| tunnel 断开 | 本 Shard 的 tunnel 路由返回 503 `SHARD_TUNNEL_DOWN`，直到该 Shard 的活跃 Agent（或接管的备用）重建隧道（NFR-AVL-008） |
| 证书过期 | 启动拒绝；运行中记录告警指标 `idekube_gateway_cert_expiry_seconds` |
| 路由表与实际不一致（实例已停） | 上游连接拒绝 → 502 → 触发 server 侧对账 |
| 本地审计文件写失败（磁盘满 / 只读） | 新访问 503 `AUDIT_UNAVAILABLE`、SSH/隧道新连接断开（fail-closed）；已建立连接不中断；`idekube_observability_audit_local_write_failures_total{component="gateway"}` 告警（FS-030；0.3.7 统一指标名，ARCH-049） |
| 审计补传失败（server 不可达） | 事件留在本地审计文件，游标不前进；恢复后按序补传；`idekube_gateway_audit_unshipped_events` 告警阈值 |
| 凭据所属 Shard 被 decommission / 凭据被吊销 | server 返回 401 → Gateway 停止服务该 Shard（不就绪）并告警 |
| 撤销增量漏读（任何原因） | 周期全量校正补上缺失条目，`idekube_gateway_revocation_resync_diff_total` 增加并告警（FS-055）；补上之前的窗口 ≤ `revocationFullResyncInterval` |
| 工作空间已从本 Shard 迁出（归档后在其他 Shard 恢复）而用户仍访问旧地址 | 404，页面只给出通用提示"该工作空间不在此入口，可能已迁移；请在控制台查看最新访问地址"，不包含任何工作空间信息（FR-NET-004；0.4.0，PR-053） |
| 本 Shard 入口与控制台主机重叠，或本地 `consoleUrl` 与 server 不一致 | 启动失败，输出冲突的主机（0.3.8，ADR-0021，FS-052） |
| 本 Gateway 全部副本不可用 | 仅影响本 Shard 的工作空间访问；其他 Shard 不受影响（FS-028） |
| 运维访问日志队列满 / 输出阻塞 | 丢弃记录并计 `idekube_gateway_access_log_dropped_total`；请求照常处理（best-effort，§5.9） |

## 10. 并发规则

- 路由表为 copy-on-write 原子指针替换，读无锁。
- 每连接独立 goroutine；WebSocket 双向拷贝；无共享可变状态除计数器。
- 本地审计文件由单一写入 goroutine 拥有（有界队列 + 组提交）；请求 goroutine 等待其 fsync 确认后才转发；队列满即视为写失败（fail-closed）。补传 shipper 为单 goroutine，游标只由它推进。
- 运维访问日志由单一写出 goroutine 拥有有界队列；请求 goroutine 以非阻塞方式入队，失败即丢弃计数。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_gateway_requests_total` | counter | kind(ide/port/callback/tunnel), status_class |
| `idekube_gateway_request_duration_seconds` | histogram | kind |
| `idekube_gateway_upstream_latency_seconds` | histogram | mode(direct/tunnel) |
| `idekube_gateway_active_connections` | gauge | kind(http/ws/ssh/tunnel) |
| `idekube_gateway_auth_results_total` | counter | result(ok/redirect/denied/revoked) |
| `idekube_gateway_routes` | gauge | —（0.3.8 由 `_total` 更正：gauge 不以 `_total` 结尾，常设指标检查发现） |
| `idekube_gateway_control_sync_lag_seconds` | gauge | — |
| `idekube_gateway_degraded` | gauge | — |
| `idekube_gateway_ssh_sessions_total` | counter | result |
| `idekube_gateway_audit_unshipped_events` | gauge | — |
| `idekube_gateway_audit_ship_lag_seconds` | gauge | — |
| `idekube_gateway_access_log_dropped_total` | counter | — |
| `idekube_gateway_revocation_resync_diff_total` | counter | —（0.4.0，REL-065：全量校正发现、增量漏掉的撤销条目数，应恒为 0） |
| `idekube_gateway_revocation_apply_lag_seconds` | histogram | —（0.4.0：撤销条目提交到本 Gateway 应用的时延，对照 FR-IAM-008 的 60 s） |

审计（全量，按 §5.7 的单位与去重）：`workspace.access.granted|denied`、`workspace.ssh.connected|denied`、`workspace.tunnel.opened`；均先写本地审计文件再补传。

## 12. 验收标准（指针）

AC-NET-*（含 AC-NET-004 无匿名访问、AC-NET-011 Shard、AC-NET-012 运维访问日志）、AC-OBS-009、FS-013/014/028/030。

## 13. 开放问题

- OQ-018：SSH 代理采用"终止并重建"还是"透明转发 + Supervisor 公钥认证"。前者 Gateway 可审计命令级别但更复杂；后者需把用户公钥下发到 Supervisor。当前倾向：终止并重建（授权在 Gateway 统一执行）。
- OQ-028：Shard 的放置语义与退役迁移（影响 Gateway 部署位置与 DNS 规划）。
- OQ-031：**已裁决（decided）**——默认 `emptyDir`，Helm 提供 PVC/hostPath 选项；本地审计文件有总量上限（ADR-0014 补充 0.3.6）。
- OQ-054（deferred）：Gateway 整体重审的输入清单（0.3.6 登记）：已建立连接的撤销、实例 token 机制、隧道凭据，以及 OQ-033/034/035/047 原有项；0.3.7 增加：工作空间之间的浏览器隔离（FR-NET-013，§5.10）、隧道 `Hello` 中自报 epoch 的校验（REL-047）。
