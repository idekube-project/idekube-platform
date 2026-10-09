# 子系统接口：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统接口 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md) |

## 1. 面向用户的入口（非 API，行为契约）

| 入口 | 行为 |
|---|---|
| `https://{wsId}.ws.{domain}/**` | IDE；需 `idk_ws` cookie |
| `https://{port}-{wsId}.ws.{domain}/**` | 工作空间端口；按 visibility |
| `https://{wsId}.ws.{domain}/_idk/callback#token=` | 设置 cookie 后 302 到 `redirect`（仅允许同 host） |
| `wss://{wsId}.ws.{domain}/_idk/tunnel?port=N` | CLI TCP 隧道；Bearer PAT |
| `ssh -p 2222 {wsId}@ssh.{domain}` | SSH |
| `https://{wsId}.ws.{domain}/_idk/healthz` | Gateway 健康（不透传） |

HTTP 响应头（所有工作空间响应）：`Strict-Transport-Security`、`X-Frame-Options: SAMEORIGIN`（IDE 需 iframe 预览端口 → 对 port 子域不设或用 CSP `frame-ancestors` 允许同 wsId 的子域）、`Content-Security-Policy` 不覆盖上游（IDE 自带）。

## 2. 控制面提供给 Gateway 的服务 `idekube.gateway.v1`（server 实现）

```protobuf
package idekube.gateway.v1;

service GatewayService {   // 需 Gateway 服务凭据
  rpc WatchRoutes(WatchRoutesRequest) returns (stream RouteEvent);            // 首批: 全量快照 + 之后增量; request.resume_token 支持断点
  rpc ListRoutes(ListRoutesRequest) returns (ListRoutesResponse);            // 全量对账
  rpc WatchRevocations(WatchRevocationsRequest) returns (stream RevocationEvent);
  rpc LookupSSHKey(LookupSSHKeyRequest) returns (LookupSSHKeyResponse);      // fingerprint → user_id, status
  rpc AuthorizeWorkspaceAccess(AuthorizeRequest) returns (AuthorizeResponse); // user_id, workspace_id → allowed, role_snapshot (SSH 用)
  rpc ExchangeToken(ExchangeTokenRequest) returns (ExchangeTokenResponse);   // PAT/access → workspace access JWT (Bearer 用户)
  rpc ReportUpstreamHealth(ReportUpstreamHealthRequest) returns (google.protobuf.Empty); // 上游连续失败上报
}

message Route {
  string workspace_id = 1; string team_id = 2; string owner_user_id = 3; string cluster_id = 4;
  Endpoint endpoint = 5;                 // host, http_port, ssh_port
  ConnectMode mode = 6;                  // DIRECT | TUNNEL
  string instance_token = 7;             // 发往 Supervisor 的头 (加密传输)
  repeated PortPolicy ports = 8;         // port, visibility
  RoutePhase phase = 9;                  // INITIALIZING | RUNNING
  int64 version = 10;
}
message RouteEvent { oneof body { Route upsert = 1; string delete_workspace_id = 2; Snapshot snapshot = 3; } string resume_token = 4; }
message RevocationEvent { RevocationKind kind = 1; string ref = 2; google.protobuf.Timestamp at = 3; string resume_token = 4; }  // SESSION | PAT | USER | WORKSPACE_TOKEN_VERSION | TEAM_MEMBERSHIP(user_id+team_id)
```

## 3. Agent ↔ Gateway 隧道 `idekube.gateway.tunnel.v1`（tunnel 模式）

```protobuf
service TunnelService {   // Gateway 实现; Agent 调用 (出站)
  rpc Open(stream TunnelFrame) returns (stream TunnelFrame);   // 承载 yamux 会话; 首帧 Hello{cluster_id, agent_credential}
}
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
  "role": "member",
  "own": true,                          // ownerMatch
  "any": false,                         // 具备 workspace.access.any
  "wsv": 3,                             // workspace token version (工作空间所有权变化时递增)
  "iat": 1760000000, "exp": 1760086400
}
```

## 5. 领域事件（Gateway 产生，经 server 入 outbox）

`gateway.upstream.unhealthy{workspaceId, clusterId, failures}`、`gateway.access.denied{workspaceId, userId?, reason}`（审计）。

## 6. 错误页/码

| 情况 | HTTP |
|---|---|
| 路由不存在 | 404 `WORKSPACE_NOT_RUNNING` |
| 启动中 | 200 启动页（带 `Retry-After`） |
| 未认证（浏览器） | 302 控制台 |
| 未认证（API） | 401 `UNAUTHENTICATED` |
| 无权限 | 403 `WORKSPACE_ACCESS_DENIED` |
| 撤销 | 401 `TOKEN_REVOKED` |
| 上游失败 | 502 `UPSTREAM_UNAVAILABLE` |
| tunnel 断 | 503 `CLUSTER_TUNNEL_DOWN` |
| 控制面过期 | 503 `GATEWAY_DEGRADED` |
| 超限 | 429 `RATE_LIMITED` |
