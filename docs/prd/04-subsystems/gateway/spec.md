# 子系统规格：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统规格 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-NET-*](../../01-requirements/functional-requirements.md#net-网络接入), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md), [NFR-AVL-002](../../01-requirements/non-functional-requirements.md), [NFR-SEC-009](../../01-requirements/non-functional-requirements.md), [data-flow §3](../../03-architecture/data-flow.md) |

## 1. 目的

作为所有工作空间流量（HTTP/WebSocket、SSH、CLI 隧道）的唯一入口，完成认证、授权、路由与转发，并在控制面不可用时降级运行。实现 FR-NET-001 ~ FR-NET-010。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 子域名/路径路由解析 → 工作空间 + 端口 | 决定路由存在与否（workspace 子系统发布路由） |
| 工作空间访问 token（JWT）验签、撤销检查、端口可见性判定 | 签发 token（identity）与权限判定（tenancy，签发时完成） |
| HTTP/1.1、HTTP/2、WebSocket、SSE 反向代理 | 控制台 API 的路由（server 自身对外） |
| SSH 代理：公钥认证 → 用户 → 工作空间授权 → 转发到 Supervisor SSH | 工作空间内 shell（Supervisor） |
| CLI 端口转发隧道（WebSocket 承载 TCP） | — |
| direct / tunnel 两种到实例的连接方式 | 隧道的 Agent 侧（runtime） |
| TLS 终止（可选）、限流、连接上限 | 证书签发自动化（ACME 插件，P2） |
| 访问审计（采样）与指标 | — |

**宿主进程**：idekube-gateway（无状态，多副本）。

## 3. 内部组件

```mermaid
flowchart LR
  L[Listeners<br/>:443 HTTPS · :2222 SSH · :8080 health/metrics]
  RT[Router<br/>Host/Path → (wsId, port)]
  AUTHN[Authenticator<br/>JWT 验签 · 撤销缓存 · public 绕过]
  AUTHZ[Port Policy<br/>visibility × token claims]
  CB[Callback Handler<br/>/_idk/callback 设置 cookie]
  UP[Upstream Dialer<br/>direct TCP / tunnel yamux]
  PROXY[Reverse Proxy<br/>HTTP · WS · SSE]
  SSHP[SSH Proxy]
  TUNS[CLI Tunnel Server<br/>/_idk/tunnel]
  SYNC[Control Sync<br/>WatchRoutes · JWKS · Revocations]
  CACHE[(本地缓存<br/>routes · jwks · revocations)]
  L --> RT --> AUTHN --> AUTHZ --> UP --> PROXY
  L --> SSHP --> UP
  L --> TUNS --> UP
  SYNC --> CACHE
  RT & AUTHN --> CACHE
```

## 4. 数据（仅内存缓存，无持久化）

| 缓存 | 来源 | 刷新 |
|---|---|---|
| 路由表 `wsId → Route{clusterId, endpoint, mode, teamId, ownerUserId, ports[{port, visibility}], phase}` | `GatewayService.WatchRoutes`（增量流）+ 启动/每 5 min 全量 | 实时 |
| JWKS | `/.well-known/jwks.json` | 每 5 min + 遇未知 kid 立即 |
| 撤销列表（session/pat/user/workspace token 版本） | `GatewayService.WatchRevocations` | 实时；缓存最近 48 h |
| SSH 公钥 → userId 映射 | `GatewayService.LookupSSHKey(fingerprint)`（在线查询，结果缓存 60 s） | 按需 |
| 限流计数 | 本地令牌桶 | — |

控制面不可用时：路由表与 JWKS 以缓存服务；撤销列表停止更新（风险窗口 = 不可用时长，可接受，NFR-AVL-002 的明示权衡）。

## 5. 功能细节

### 5.1 路由解析

| 模式 | 规则 |
|---|---|
| `subdomain` | Host `^(?:(?P<port>\d{2,5})-)?(?P<ws>[a-z0-9]{26})\.(?P<base>ws\.example\.com)$`；无 port → IDE（Supervisor HTTP 端口）；有 port → 工作空间内该端口 |
| `path` | `^/ws/(?P<ws>[a-z0-9]{26})(?:/port/(?P<port>\d+))?(?P<rest>/.*)?$`；重写 `rest` 为上游路径；为 IDE 注入 `X-Forwarded-Prefix` |
| 保留路径 | `/_idk/callback`、`/_idk/tunnel`、`/_idk/healthz` 在任何工作空间 host 下由 Gateway 自身处理 |

路由不存在 → 404 页面（"工作空间不存在或未运行"，含控制台链接）；`phase=INITIALIZING` → 返回启动进度页（轮询 server 的公开状态端点 [Assumption]）。

### 5.2 认证与端口策略

```
visibility(port):
  IDE (无 port) → 视为 PRIVATE
  PUBLIC   → 放行 (记录采样审计)
  TEAM     → 需 token: aud == ws:<wsId> && claims.teamId == route.teamId
  PRIVATE  → 需 token: aud == ws:<wsId> && (claims.ownerMatch || claims.accessAny)
token 来源: Cookie idk_ws (浏览器) | Authorization: Bearer (PAT → 在线换取: 调用 server IssueWorkspaceAccessToken, 缓存 5 min) 
无/无效 token:
  浏览器 (Accept: text/html) → 302 {console}/auth/workspace-access?ws=&redirect=<原 URL>
  其他 → 401
有效但无权 → 403 (审计 workspace.access.denied)
撤销: 检查 claims.sid / claims.sub / claims.wsv (workspace token 版本) 是否在撤销缓存
```

Cookie：`idk_ws=<jwt>; Domain=<wsId>.ws.example.com; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=86400`（path 模式：`Path=/ws/<wsId>/`）。

### 5.3 上游连接

| 模式 | 实现 |
|---|---|
| `direct` | `net.Dial(endpoint.host:http_port)`；连接池按 wsId；可选 TLS（Supervisor 自签 + Agent 分发 CA，P1） |
| `tunnel` | Agent 对每个 Gateway 副本发起 `TunnelService.Open`（gRPC 流或 WebSocket）→ yamux 会话；Gateway 以 `session.Open()` 打开逻辑流并发送 `DialRequest{instanceId, port}`；Agent 侧连接到实例并桥接 |

Gateway → Supervisor 请求头：`X-IDK-Instance-Token`（从路由表获得，Supervisor 校验）、`X-IDK-User-Id`、`X-IDK-Port`、`X-Forwarded-For/Proto/Host`；剥离客户端传来的 `X-IDK-*`。

### 5.4 SSH 代理

```
ssh <wsId>[#<teamSlug>]@ssh.example.com -p 2222
1. 解析用户名 → wsId；查路由表 (无 → banner + 断开)
2. PublicKeyCallback: fingerprint → LookupSSHKey → userId；或 password = 一次性 SSH token (CLI 生成)
3. 授权: 调用 server Authorize(user, workspace.access, ws) (缓存 60s)；拒绝 → 断开 + 审计
4. 上游: Dial(endpoint.host:ssh_port) (direct/tunnel)；以 IDEKUBE-GW 握手发送实例 token；之后透明转发 SSH 字节流 (Gateway 不解密用户会话: 对上游重新建立 SSH 连接会导致 Gateway 需要持有工作空间 host key; 选定方案: Gateway 终止客户端 SSH, 对 Supervisor 以实例 token 建立内部 SSH, 转发 channel/request。[决策待细化 OQ-018])
5. 会话活动 → Supervisor 记为 activity
```

### 5.5 CLI 隧道（FR-NET-006）

`GET wss://<wsId>.ws.example.com/_idk/tunnel?port=5432`，Bearer PAT；验证 `workspace.access`；每个 WebSocket 承载一条 TCP 连接（简单可靠）；CLI 本地监听并对每个入站连接新建 WebSocket。

### 5.6 限流与上限（FR-NET-009）

- 每工作空间并发连接 ≤ `maxConnsPerWorkspace`（默认 500）；每用户 ≤ 2000；超出 → 429/断开。
- 认证回调端点每 IP 60 次/分钟。
- 带宽限制（P2）：每工作空间令牌桶。

## 6. 配置项

```yaml
gateway:
  listen: { https: ":443", ssh: ":2222", admin: ":8080" }
  routing:
    mode: subdomain                       # subdomain | path
    workspaceDomain: ws.example.com
    pathBase: /ws                         # path 模式
  consoleUrl: https://console.example.com
  controlPlane: { endpoint: server.idekube.svc:9443, credential: ${env:IDEKUBE_GW_CREDENTIAL} }
  tls:
    mode: terminate                       # terminate | passthrough(上游 LB 终止)
    certFile: /etc/idekube/tls/tls.crt   # 通配证书
    keyFile: /etc/idekube/tls/tls.key
    trustedProxies: ["10.0.0.0/8"]        # passthrough 模式信任 X-Forwarded-*
  upstream:
    dialTimeout: 5s
    idleConnTimeout: 90s
    maxIdleConnsPerWorkspace: 32
    responseHeaderTimeout: 60s            # IDE 长轮询友好
  tunnel:
    listen: ":9444"
    maxSessionsPerCluster: 2
  ssh:
    hostKeyFile: /etc/idekube/ssh/host_key
    banner: "IDEKube"
    idleTimeout: 2h
  limits:
    maxConnsPerWorkspace: 500
    maxConnsPerUser: 2000
    authCallbackPerIpPerMinute: 60
  cache:
    routesFullResyncInterval: 5m
    jwksRefreshInterval: 5m
    revocationRetention: 48h
  degradedMode:
    allowStaleRoutes: true
    maxStaleness: 15m                     # 超过后新连接拒绝 (已建立连接不断)
  audit:
    sampleRate: 0.01                      # public 端口访问采样
```

## 7. 依赖

server（`GatewayService`：WatchRoutes、WatchRevocations、LookupSSHKey、Authorize、ExchangePAT）、identity（JWKS）、runtime Agent（tunnel）、observability。

## 8. 生命周期

- 启动：加载 TLS/host key → 连接 server 拉全量路由 + JWKS → 就绪（`/readyz` 在首次全量成功后为 200；若 server 不可达但存在本地快照文件 [P2 可选] 则降级就绪）。
- 运行：维持 Watch 流（断线重连 + 全量对账）。
- 关闭：停止接受新连接；等待进行中连接 ≤ `drainTimeout`（30 s）；WebSocket 发送 Close 帧。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| server 不可达 | 使用缓存路由与 JWKS；新 cookie 颁发失败 → 用户看到"控制面暂不可用"页；已有 cookie 用户不受影响 ≤ `maxStaleness` |
| 上游实例不可达 | 502 + 重试 1 次（幂等 GET）；连续失败 → 路由标记 `unhealthy` 并上报（供 workspace 子系统 condition） |
| JWT kid 未知 | 立即刷新 JWKS 一次；仍未知 → 401 |
| tunnel 断开 | 该 Cluster 路由返回 503 直到 Agent 重连 |
| 证书过期 | 启动拒绝；运行中记录告警指标 `idekube_gateway_cert_expiry_seconds` |
| 路由表与实际不一致（实例已停） | 上游连接拒绝 → 502 → 触发 server 侧对账 |

## 10. 并发规则

- 路由表为 copy-on-write 原子指针替换，读无锁。
- 每连接独立 goroutine；WebSocket 双向拷贝；无共享可变状态除计数器。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_gateway_requests_total` | counter | kind(ide/port/public/callback), status_class |
| `idekube_gateway_request_duration_seconds` | histogram | kind |
| `idekube_gateway_upstream_latency_seconds` | histogram | mode(direct/tunnel) |
| `idekube_gateway_active_connections` | gauge | kind(http/ws/ssh/tunnel) |
| `idekube_gateway_auth_results_total` | counter | result(ok/redirect/denied/revoked) |
| `idekube_gateway_routes_total` | gauge | — |
| `idekube_gateway_control_sync_lag_seconds` | gauge | — |
| `idekube_gateway_degraded` | gauge | — |
| `idekube_gateway_ssh_sessions_total` | counter | result |

审计（采样/全量）：`workspace.access.granted|denied`（IDE 与 private/team 端口全量；public 采样）、`workspace.ssh.connected|denied`、`workspace.tunnel.opened`。

## 12. 验收标准（指针）

AC-NET-*、FS-013/014。

## 13. 开放问题

- OQ-018：SSH 代理采用"终止并重建"还是"透明转发 + Supervisor 公钥认证"。前者 Gateway 可审计命令级别但更复杂；后者需把用户公钥下发到 Supervisor。当前倾向：终止并重建（授权在 Gateway 统一执行）。
