# 子系统接口：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md) |

## 1. 面向用户的入口（非 API，行为契约）

`{workspaceDomain}`、`{pathHost}`、`{sshHost}`、`{sshPort}` 均为工作空间所绑定 Shard 的配置（ADR-0011）。所有入口都需要认证，不存在匿名入口（C-016，ADR-0012）。

| 入口 | 行为 |
|---|---|
| `https://{wsId}.{workspaceDomain}/**` | IDE；需 `idk_ws` cookie 或 Bearer |
| `https://{port}-{wsId}.{workspaceDomain}/**` | 工作空间端口；需认证，按 visibility（`private`/`team`）授权 |
| `https://{pathHost}/ws/{wsId}/**`、`.../port/{port}/**` | path 模式（Shard `routingMode=path`），同上 |
| `https://{wsId}.{workspaceDomain}/_idk/callback#token=` | 设置 cookie 后 302 到 `redirect`（仅允许同 host） |
| `https://{wsId}.{workspaceDomain}/_idk/status` | 启动进度（需该工作空间访问凭据，读本地路由表） |
| `wss://{wsId}.{workspaceDomain}/_idk/tunnel?port=N` | CLI TCP 隧道；Bearer PAT |
| `ssh -p {sshPort} {wsId}@{sshHost}` | SSH |
| `https://{wsId}.{workspaceDomain}/_idk/healthz` | Gateway 自身健康（不透传、不含工作空间信息） |

HTTP 响应头（所有工作空间响应）：`Strict-Transport-Security`、`X-Frame-Options: SAMEORIGIN`（IDE 需 iframe 预览端口 → 对 port 子域不设或用 CSP `frame-ancestors` 允许同 wsId 的子域）、`Content-Security-Policy` 不覆盖上游（IDE 自带）。

## 2. 控制面提供给 Gateway 的服务 `idekube.gateway.v1`（server 实现）

```protobuf
package idekube.gateway.v1;

service GatewayService {   // 需按 Shard 签发的 Gateway 服务凭据 (subjectRef=shardId)；所有方法只返回/接受本 Shard 的数据 (INV-IAM-006)
  rpc GetShardConfig(google.protobuf.Empty) returns (ShardConfig);           // 启动时获取本 Shard 配置; Shard 已 DECOMMISSIONED → UNAUTHENTICATED
  rpc WatchRoutes(WatchRoutesRequest) returns (stream RouteEvent);            // 仅本 Shard; 首批: 全量快照 + 之后增量; request.resume_token 支持断点
  rpc ListRoutes(ListRoutesRequest) returns (ListRoutesResponse);            // 全量对账
  rpc WatchRevocations(WatchRevocationsRequest) returns (stream RevocationEvent);
  rpc LookupSSHKey(LookupSSHKeyRequest) returns (LookupSSHKeyResponse);      // fingerprint → user_id, status
  rpc AuthorizeWorkspaceAccess(AuthorizeRequest) returns (AuthorizeResponse); // user_id, workspace_id → allowed, roles[] / own / any (SSH 用，与 JWT claims 同义，ADR-0017); 工作空间不属于本 Shard → PERMISSION_DENIED
  rpc ExchangeToken(ExchangeTokenRequest) returns (ExchangeTokenResponse);   // PAT/access → workspace access JWT (Bearer 用户)
  rpc ReportUpstreamHealth(ReportUpstreamHealthRequest) returns (google.protobuf.Empty); // 上游连续失败上报
  rpc ReportAuditEvents(ReportAuditEventsRequest) returns (ReportAuditEventsResponse);   // 补传本地审计文件中的事件 (ADR-0014); server 以 event.id 去重写入 L1; 返回已持久的最大 id
}
message ShardConfig {
  string shard_id = 1; string cluster_id = 2; string routing_mode = 3; /* subdomain | path */
  string workspace_domain = 4; string path_host = 5; string ssh_host = 6; int32 ssh_port = 7;
  string gateway_mode = 8; /* direct | tunnel */ string console_url = 9;
}
message ReportAuditEventsRequest { repeated idekube.audit.v1.AuditEvent events = 1; }   // 每批 ≤ shipBatchSize; 事件 resource 必须属于本 Shard 的工作空间
message ReportAuditEventsResponse { string last_persisted_id = 1; }

message Route {
  string workspace_id = 1; string team_id = 2; string owner_user_id = 3; string cluster_id = 4; string shard_id = 11;
  Endpoint endpoint = 5;                 // host, http_port, ssh_port
  ConnectMode mode = 6;                  // DIRECT | TUNNEL
  string instance_token = 7;             // 发往 Supervisor 的头 (加密传输)
  repeated PortPolicy ports = 8;         // port, visibility (PRIVATE | TEAM)
  RoutePhase phase = 9;                  // INITIALIZING | RUNNING
  int64 version = 10;
}
message RouteEvent { oneof body { Route upsert = 1; string delete_workspace_id = 2; Snapshot snapshot = 3; ShardConfig shard_config = 5; /* 本 Shard 配置变更 */ } string resume_token = 4; }
message RevocationEvent { RevocationKind kind = 1; string ref = 2; google.protobuf.Timestamp at = 3; string resume_token = 4; }  // SESSION | PAT | USER | WORKSPACE_TOKEN_VERSION | TEAM_MEMBERSHIP(user_id+team_id)
```

## 3. Agent ↔ Gateway 隧道 `idekube.gateway.tunnel.v1`（tunnel 模式）

```protobuf
service TunnelService {   // Gateway 实现; Agent 调用 (出站)
  rpc Open(stream TunnelFrame) returns (stream TunnelFrame);   // 承载 yamux 会话; 首帧 Hello{cluster_id, shard_id, agent_credential, epoch}; 0.3.4（ADR-0018）：Gateway 校验 shard_id = 本 Shard、凭据 subjectRef = 本 Shard（INV-IAM-006），其他 Shard 的凭据一律拒绝；同时存在多条隧道时只保留 epoch 最高者并关闭旧隧道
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
  "roles": ["member", "workspace-operator"], // 0.3.3：取代 "role"；有效基础角色 + 命中的附加/平台角色 slug，仅用于审计与展示（ADR-0017 决策 9）
  "own": true,                          // ownerMatch
  "any": false,                         // 具备 workspace.access.any
  "wsv": 3,                             // workspace token version (工作空间所有权变化时递增)
  "iat": 1760000000, "exp": 1760086400
}
```

## 5. 领域事件（Gateway 产生，经 server 入 outbox）

`gateway.upstream.unhealthy{workspaceId, clusterId, shardId, failures}`；访问审计事件 `workspace.access.granted|denied`、`workspace.ssh.connected|denied`、`workspace.tunnel.opened` 先写 Gateway 本地审计文件，再经 `ReportAuditEvents` 进入 L1（ADR-0014）。

## 6. 错误页/码

| 情况 | HTTP |
|---|---|
| 路由不存在（含不属于本 Shard） | 404 `WORKSPACE_NOT_RUNNING` |
| 启动中（已认证） | 200 启动页（带 `Retry-After`） |
| 未认证（浏览器） | 302 控制台 |
| 未认证（API） | 401 `UNAUTHENTICATED` |
| 无权限 | 403 `WORKSPACE_ACCESS_DENIED` |
| 撤销 | 401 `TOKEN_REVOKED` |
| 上游失败 | 502 `UPSTREAM_UNAVAILABLE` |
| tunnel 断 | 503 `CLUSTER_TUNNEL_DOWN` |
| 控制面过期 | 503 `GATEWAY_DEGRADED` |
| 超限 | 429 `RATE_LIMITED` |
| 本地审计文件不可写 | 503 `AUDIT_UNAVAILABLE`（fail-closed，INV-OBS-005） |
