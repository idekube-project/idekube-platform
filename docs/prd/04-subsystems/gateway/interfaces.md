# 子系统接口：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统接口 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [spec.md](spec.md), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md) |

> 0.4.0 变更：服务级授权声明 `(idekube.authz).principal`（`GatewayService` 为 `GATEWAY`，`TunnelService` 为 `AGENT` [Assumption，OQ-054]，用户裁决 5）；`WatchRevocations` 的续传标记为提交水位位置、首批全量（`snapshot_end`）（REL-065）；`WatchRoutes` 的续传标记为 outbox 位置、过期时先发全量（ARCH-072）；404 文案（PR-053）。
> 0.3.9 变更：`Authorization` 剥离的识别规则（REL-058）；新增 §7 的 Go 签名 `WorkspaceAccessIssuer`（ARCH-066）。
> 0.3.8 变更：`ShardConfig.console_url` 为 server 的 `auth.consoleUrl`，Gateway 启动时以它校验本 Shard 入口不与控制台主机重叠、与本地 `consoleUrl` 一致；所有入口转发前剥离平台 cookie 与携带平台凭据的 `Authorization` 头（REL-049，ADR-0021）；`ExchangeToken`/`AuthorizeWorkspaceAccess` 的处理器调用 gateway 模块的 `WorkspaceAccessIssuer`（ARCH-062 (c)）。
> 0.3.7 变更（一致性同步）：§1 注明当前没有工作空间之间的浏览器隔离（FR-NET-013，OQ-054 第 5 项）；`ShardConfig` 的入口字段在有绑定工作空间时不会变化（REL-038）；`TunnelService.Hello.epoch` 为 Agent 自报，校验列入重审（OQ-054 第 6 项）。
> 0.3.6 变更（一致性同步）：JWT 增加 `scope`；`AuthorizeWorkspaceAccess` 返回 `scope`；`RevocationEvent` 的种类与 `issued_before`；错误 `SHARD_TUNNEL_DOWN`（原 `CLUSTER_TUNNEL_DOWN`）。`Route.instance_token` 与 `TunnelService.Hello.agent_credential` 维持当前基线，其设计待 Gateway 重审（OQ-054 第 2、3 项）。

## 1. 面向用户的入口（非 API，行为契约）

`{workspaceDomain}`、`{pathHost}`、`{sshHost}`、`{sshPort}` 均为工作空间所绑定 Shard 的配置（ADR-0011）。所有入口都需要认证，不存在匿名入口（C-016，ADR-0012）。当前基线不提供工作空间之间的浏览器隔离（path 模式同源、subdomain 模式同站点、WebSocket 不校验 `Origin`），该要求见 FR-NET-013，机制待 OQ-054 第 5 项（0.3.7，REL-040）。

| 入口 | 行为 |
|---|---|
| `https://{wsId}.{workspaceDomain}/**` | IDE；需 `idk_ws` cookie 或 Bearer |
| `https://{port}-{wsId}.{workspaceDomain}/**` | 工作空间端口；需认证，按 visibility（`private`/`team`）与 token 的 `scope` 授权（INV-IAM-007） |
| `https://{pathHost}/ws/{wsId}/**`、`.../port/{port}/**` | path 模式（Shard `routingMode=path`），同上 |
| `https://{wsId}.{workspaceDomain}/_idk/callback#token=` | 设置 cookie 后 302 到 `redirect`（仅允许同 host） |
| `https://{wsId}.{workspaceDomain}/_idk/status` | 启动进度（需该工作空间访问凭据，读本地路由表） |
| `wss://{wsId}.{workspaceDomain}/_idk/tunnel?port=N` | CLI TCP 隧道；Bearer PAT（换取的 token 须为 `scope=full`） |
| `ssh -p {sshPort} {wsId}@{sshHost}` | SSH（用户名只能是工作空间 ID；需 `scope=full` 等价授权） |
| `https://{wsId}.{workspaceDomain}/_idk/healthz` | Gateway 自身健康（不透传、不含工作空间信息） |

转发规则（0.3.8，REL-049，ADR-0021）：所有入口在转发到实例之前，从 `Cookie` 头中删除平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`），删除携带平台凭据的 `Authorization` 头（识别规则：本请求用于认证的那个，以及值为 `idk_pat_` 前缀的 PAT 或平台签发的 JWT 的 Bearer token；其余原样转发，0.3.9，ADR-0021 补充 0.3.9），并剥离客户端传来的 `X-IDK-*`；工作空间中的代码看不到访问者的任何平台凭据。

HTTP 响应头（所有工作空间响应）：`Strict-Transport-Security`、`X-Frame-Options: SAMEORIGIN`（IDE 需 iframe 预览端口 → 对 port 子域不设或用 CSP `frame-ancestors` 允许同 wsId 的子域）、`Content-Security-Policy` 不覆盖上游（IDE 自带）。

## 2. 控制面提供给 Gateway 的服务 `idekube.gateway.v1`（server 实现）

```protobuf
package idekube.gateway.v1;

service GatewayService {   // 0.4.0（用户裁决 5，ADR-0017 补充 0.4.0 §1）：option (idekube.authz).principal = GATEWAY；按 Shard 签发的 Gateway 服务凭据 (subjectRef=shardId)，所有方法只返回/接受本 Shard 的数据 (INV-IAM-006)；代表用户作出的访问决定（AuthorizeWorkspaceAccess、ExchangeToken、LookupSSHKey）由领域服务 WorkspaceAccessIssuer → tenancy WorkspaceAccessScope 判定（固定领域授权规则）
  rpc GetShardConfig(google.protobuf.Empty) returns (ShardConfig);           // 启动时获取本 Shard 配置; Shard 已 DECOMMISSIONED → UNAUTHENTICATED
  rpc WatchRoutes(WatchRoutesRequest) returns (stream RouteEvent);            // 仅本 Shard; 首批: 全量快照 + 之后增量; resume_token = outbox 位置（0.4.0：server 为 outbox 广播读取者，位置早于清理边界或为空时先发全量快照）
  rpc ListRoutes(ListRoutesRequest) returns (ListRoutesResponse);            // 全量对账
  rpc WatchRevocations(WatchRevocationsRequest) returns (stream RevocationEvent); // 0.4.0（REL-065）：首批为保留期内全量（最后一条 snapshot_end=true），之后按 (txid, id) 只推送提交水位以下的新条目；resume_token 为该位置，早于保留期或为空 → 全量；Gateway 周期以空 resume_token 重新订阅做全量校正
  rpc LookupSSHKey(LookupSSHKeyRequest) returns (LookupSSHKeyResponse);      // fingerprint → user_id, status
  rpc AuthorizeWorkspaceAccess(AuthorizeRequest) returns (AuthorizeResponse); // user_id, workspace_id → allowed, scope (FULL|TEAM_PORTS), roles[] / own / any (SSH 用，与 JWT claims 同义，ADR-0017 含补充 0.3.6); 工作空间不属于本 Shard → PERMISSION_DENIED
  rpc ExchangeToken(ExchangeTokenRequest) returns (ExchangeTokenResponse);   // PAT/access → workspace access JWT (Bearer 用户)；scope 由 tenancy WorkspaceAccessScope 决定；处理器只调用 gateway 模块的 WorkspaceAccessIssuer（0.3.8）
  rpc ReportUpstreamHealth(ReportUpstreamHealthRequest) returns (google.protobuf.Empty); // 上游连续失败上报
  rpc ReportAuditEvents(ReportAuditEventsRequest) returns (ReportAuditEventsResponse);   // 补传本地审计文件中的事件 (ADR-0014); server 以 event.id 去重写入 L1; 返回已持久的最大 id
}
message ShardConfig {
  string shard_id = 1; string cluster_id = 2; string routing_mode = 3; /* subdomain | path */
  string workspace_domain = 4; string path_host = 5; string ssh_host = 6; int32 ssh_port = 7;
  string gateway_mode = 8; /* direct | tunnel */ string console_url = 9; /* server 的 auth.consoleUrl；0.3.8：Gateway 启动时校验本 Shard 入口不与其主机重叠、且与本地 consoleUrl 一致，否则启动失败（ADR-0021） */
}
message ReportAuditEventsRequest { repeated idekube.audit.v1.AuditEvent events = 1; }   // 每批 ≤ shipBatchSize; 事件 resource 必须属于本 Shard 的工作空间
message ReportAuditEventsResponse { string last_persisted_id = 1; }

message Route {
  string workspace_id = 1; string team_id = 2; string owner_user_id = 3; string cluster_id = 4; string shard_id = 11;
  RouteEndpoint endpoint = 5;            // host, http_port, ssh_port（0.4.0：本包消息，ARCH-077）
  ConnectMode mode = 6;                  // DIRECT | TUNNEL
  string instance_token = 7;             // 发往 Supervisor 的头 (加密传输)；机制待 Gateway 重审（OQ-054 第 2 项）
  repeated PortPolicy ports = 8;         // port, visibility (PRIVATE | TEAM)
  RoutePhase phase = 9;                  // INITIALIZING | RUNNING
  int64 version = 10;
}
message RouteEvent { oneof body { Route upsert = 1; string delete_workspace_id = 2; RouteSnapshot snapshot = 3; /* 0.4.0：全量路由（原写作 Snapshot，与 storage 的快照同名，ARCH-077） */ ShardConfig shard_config = 5; /* 本 Shard 配置变更 */ } string resume_token = 4; }
message RouteSnapshot { repeated Route routes = 1; }
message RouteEndpoint { string host = 1; int32 http_port = 2; int32 ssh_port = 3; }
enum ConnectMode { CONNECT_MODE_UNSPECIFIED = 0; DIRECT = 1; TUNNEL = 2; }
enum RoutePhase { ROUTE_PHASE_UNSPECIFIED = 0; ROUTE_INITIALIZING = 1; ROUTE_RUNNING = 2; }
message PortPolicy { int32 port = 1; PortVisibility visibility = 2; }
enum PortVisibility { PORT_VISIBILITY_UNSPECIFIED = 0; PRIVATE = 1; TEAM = 2; }
message RevocationEvent { RevocationKind kind = 1; string ref = 2; google.protobuf.Timestamp at = 3; string resume_token = 4; /* 0.4.0：db.OutboxPosition 编码的 (txid, id)，不再是序号 */ string ref2 = 5; google.protobuf.Timestamp issued_before = 6; bool snapshot_end = 7; /* 0.4.0：首批全量的最后一条 */ }
message WatchRevocationsRequest { string resume_token = 1; }
message WatchRoutesRequest { string resume_token = 1; }
enum RevocationKind { REVOCATION_KIND_UNSPECIFIED = 0; SESSION = 1; PAT = 2; USER = 3; USER_TEAM = 4; /* ref=user_id, ref2=team_id */ TEAM = 5; /* ref=team_id */ WORKSPACE = 6; /* ref=workspace_id */ }   // 0.3.6（REL-020）：取代 WORKSPACE_TOKEN_VERSION 与 TEAM_MEMBERSHIP；Gateway 拒绝匹配且 iat < issued_before 的 token
```

## 3. Agent ↔ Gateway 隧道 `idekube.gateway.tunnel.v1`（tunnel 模式）

```protobuf
package idekube.gateway.tunnel.v1;

service TunnelService {   // Gateway 实现; Agent 调用 (出站)；0.4.0：option (idekube.authz).principal = AGENT（由 Gateway 进程的中间件按同一注解执行；隧道凭据的形式待重审，此声明为 [Assumption，OQ-054 第 3 项]）
  rpc Open(stream TunnelFrame) returns (stream TunnelFrame);   // 承载 yamux 会话; 首帧 Hello{cluster_id, shard_id, agent_credential, epoch}（转发 Agent 长期凭据的做法待重审，OQ-054 第 3 项；epoch 为 Agent 自报，Gateway 侧的校验待重审，OQ-054 第 6 项）; 0.3.4（ADR-0018）：Gateway 校验 shard_id = 本 Shard、凭据 subjectRef = 本 Shard（INV-IAM-006），其他 Shard 的凭据一律拒绝；同时存在多条隧道时只保留 epoch 最高者并关闭旧隧道
}
message TunnelFrame { bytes data = 1; }   // 0.4.0（ARCH-077）：承载 yamux 字节流；首帧语义见上（Hello 的形式待重审）
// 逻辑流协议 (yamux stream 首消息):
// DialRequest{instance_id, port, kind: HTTP|SSH}  →  DialResponse{ok, error}  →  原始字节
```

## 4. 工作空间访问 JWT claims

```json
{
  "iss": "https://console.example.com",
  "aud": "ws:01J9X...",                 // 工作空间 ID
  "sub": "user:01J9A...",
  "sid": "sess:...",                    // 会话 (撤销用) 或 "pat:..."
  "tid": "team:01J9B...",
  "roles": ["member", "workspace-operator"], // 0.3.3：取代 "role"；有效基础角色 + 命中的附加/平台角色 slug，仅用于审计与展示（ADR-0017 决策 9）
  "own": true,                          // ownerMatch
  "any": false,                         // 具备 workspace.access.any（且通过资源门）
  "scope": "full",                      // 0.3.6：full | team-ports（INV-IAM-007）；team-ports 只能访问 team 端口
  "iat": 1760000000, "exp": 1760086400
}
```

## 4.1 控制面侧的签发编排（Go，gateway 模块 L6；0.3.9 补签名，ARCH-066）

```go
// 应用服务（ADR-0020 补充 0.3.8 §9）：/auth/workspace-access、GatewayService.ExchangeToken 与 AuthorizeWorkspaceAccess 的处理器只解码、授权与映射错误，然后调用它
type WorkspaceAccessIssuer interface {
    // 依次：tenancy.WorkspaceAccessDecider.WorkspaceAccessScope → runtime.ClusterRegistry.Shard（校验 redirect 主机属于该工作空间所绑定 Shard 的入口）→ iam.TokenIssuer.IssueWorkspaceAccessToken
    Issue(ctx context.Context, p iam.Principal, req WorkspaceAccessRequest) (WorkspaceAccessGrant, error)   // tenancy.ErrWorkspaceAccessDenied → 403
}
type WorkspaceAccessRequest struct {
    WorkspaceID, TeamID, OwnerUserID, ShardID string
    RedirectURL                                string   // 浏览器流程；ExchangeToken 时为空
}
type WorkspaceAccessGrant struct {
    Token     string
    Scope     iam.AccessScope
    ExpiresAt time.Time
}
```

## 5. 领域事件（Gateway 产生，经 server 入 outbox）

`gateway.upstream.unhealthy{workspaceId, clusterId, shardId, failures}`；访问审计事件 `workspace.access.granted|denied`、`workspace.ssh.connected|denied`、`workspace.tunnel.opened` 先写 Gateway 本地审计文件，再经 `ReportAuditEvents` 进入 L1（ADR-0014）。

## 6. 错误页/码

| 情况 | HTTP |
|---|---|
| 路由不存在（含不属于本 Shard） | 404 `WORKSPACE_NOT_RUNNING`；页面文案为通用提示"工作空间未运行或不在此入口（可能已迁移到其他 Shard），请在控制台查看最新访问地址"，不含任何工作空间信息（0.4.0，PR-053） |
| 启动中（已认证） | 200 启动页（带 `Retry-After`） |
| 未认证（浏览器） | 302 控制台 |
| 未认证（API） | 401 `UNAUTHENTICATED` |
| 无权限（含 `team-ports` token 访问 IDE、`private` 端口、SSH 或隧道） | 403 `WORKSPACE_ACCESS_DENIED` |
| 撤销 | 401 `TOKEN_REVOKED` |
| 上游失败 | 502 `UPSTREAM_UNAVAILABLE` |
| tunnel 断 | 503 `SHARD_TUNNEL_DOWN`（0.3.6 由 `CLUSTER_TUNNEL_DOWN` 改名，术语待 OQ-048 确认） |
| 控制面过期 | 503 `GATEWAY_DEGRADED` |
| 超限 | 429 `RATE_LIMITED` |
| 本地审计文件不可写 | 503 `AUDIT_UNAVAILABLE`（fail-closed，INV-OBS-005） |
