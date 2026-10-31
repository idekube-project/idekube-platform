# 子系统接口：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [spec.md](spec.md), [ADR-0026](../../03-architecture/adr/ADR-0026-gateway-envoy-and-authn-plugin.md), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md), [ADR-0023](../../03-architecture/adr/ADR-0023-idekube-container-image-contract.md), [ADR-0024](../../03-architecture/adr/ADR-0024-supervisor-sidecar-and-workspace-secrets.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：`WatchRoutes`/`WatchRevocations` 的 `resume_token` 是外部位置、超前只回退全量快照，proto 注释由 proposed 改为 decided。
> 0.7.2 变更（所有者 2026-10-31 裁决）：OQ-087 decided——§2 的 `ListRoutes`、`ExchangeToken` 协议帧按 0.7.1 的定义接受；OQ-088 采用选项 B——`ReportUpstreamHealth` 与 `AuthorizeWorkspaceAccess` 都删除，连同 `AuthorizeRequest`/`AuthorizeResponse` 与事件 `gateway.upstream.unhealthy`（ADR-0035 补充 0.7.2；`WorkspaceAccessScope` 仍被 `ExchangeTokenResponse` 使用，保留）；OQ-089 decided——`RevocationKind` 移入 `RevocationEvent.Kind`，取值名不变；`WatchRoutes`/`WatchRevocations` 的 `resume_token` 是外部位置，超前时只回退全量快照、不触发世代变更（proposed，OQ-096，ADR-0030 补充 0.7.2）。
> 0.7.1 变更（MS-00 收尾，变更请求 C1、A7）：§2 补齐 `ListRoutes`、`AuthorizeWorkspaceAccess`、`ExchangeToken` 的协议帧与 `WorkspaceAccessScope`（proposed，OQ-087）；删除没有消费方的 `ReportUpstreamHealth` 与事件 `gateway.upstream.unhealthy`（proposed，OQ-088，ADR-0035 补充 0.7.1）；service 级授权写作 `(idekube.service_authz).principal`（所有者 2026-10-31 批准，ADR-0008 补充 0.7.1）；`PortVisibility.TEAM` 与 `RevocationKind.TEAM` 在同一包内重名，见 OQ-089。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：`ShardConfig.workload_ca_bundle`（字段 14）降为只读诊断（ARCH-109）。
> 0.6.3 变更（所有者 2026-10-17 裁决 1/3，ADR-0035）：§2 `GatewayService` 经本 Shard Agent leader 中继，server 侧 principal 改为 `AGENT`；`ShardConfig.acknowledge_no_browser_isolation`（OQ-073）与 `Route.upstream_token` 删除（字段号保留）；§7 改为 mTLS（principal `GATEWAY` 为 Gateway 证书），删除上游令牌与 `/_idk/v1/revocations` 控制端点；§5 删除 `gateway.session.revocation_pushed`。
> 0.6.1 变更（所有者裁决 10、11）：§3 `TunnelService` 与隧道 token 删除（ADR-0031）；`ShardConfig` 的 `gateway_mode`、`tunnel_host`、`current_epoch`、`tunnel_endpoints` 与 `Route.mode`（`ConnectMode`）删除，字段号保留；`RevocationKind.ALL` 只由管理员命令写入（ADR-0033）。
> 0.6.0 变更（ADR-0026 补充 0.6.0、ADR-0029、ADR-0030）：§1 全部入口的上游改为 Supervisor 工作空间入口（`:22998`，TLS + 实例身份 + 上游访问令牌），IDE 入口的 `/ssh` 返回 404；`ShardConfig` 增加 `tunnel_endpoints`、`workload_ca_bundle`；`Route.upstream_token` 不经 outbox，由 `WatchRoutes` 处理器发送时解密填入（ARCH-083）；`RouteEndpoint` 改为 Supervisor 入口端口；续传标记编码 `(generation, txid, id)`；`RevocationKind` 增加 `ALL`；新增 `ReportLostRevocations`；`ReportActivity` 的新鲜度按副本；`TunnelService` 的 principal 改为 `AGENT_TUNNEL`（ARCH-094），`DialRequest` 只含 `instance_id`，`OpenResponse` 返回副本 ID；删除会话守卫的动态模块接口；新增 §7 Supervisor 入口的请求契约。
> 0.5.0 变更（Gateway 整体重审，ADR-0026）：入口全部经 443，SSH 改为 `wss://…/_idk/ssh`、删除 `ssh -p {sshPort} {wsId}@{sshHost}`（§1）；`ShardConfig` 删除 `ssh_host`/`ssh_port`（字段号保留），增加 `tunnel_host`、`acknowledge_no_browser_isolation`、`current_epoch`；`Route` 删除 `instance_token`（字段号保留），增加 `upstream_token`、`entry_path`、`reserved_ports`；新增 `GatewayService.ReportActivity`；`TunnelService.Hello` 以短期隧道 token 取代 `agent_credential` 与自报 `epoch`；新增 §3.1 认证插件与 Envoy 之间的本地接口（`ext_authz`、ADS、会话守卫）；`idk_ws` cookie 改为 host-only；错误码增加 `CROSS_ORIGIN_DENIED`、`GATEWAY_DEGRADED`（插件不可达）。
> 0.4.0 变更：服务级授权声明 `(idekube.authz).principal`（`GatewayService` 为 `GATEWAY`，`TunnelService` 为 `AGENT`，用户裁决 5）；`WatchRevocations` 的续传标记为提交水位位置、首批全量（`snapshot_end`）（REL-065）；`WatchRoutes` 的续传标记为 outbox 位置、过期时先发全量（ARCH-072）；404 文案（PR-053）。0.3.9 及更早的变更见历史版本。

## 1. 面向用户的入口（非 API，行为契约）

`{workspaceDomain}`、`{pathHost}` 均为工作空间所绑定 Shard 的配置（ADR-0011；0.6.1 删除 `{tunnelHost}`，ADR-0031）。用户到这些入口的网络路径由部署方提供（ADR-0031 决策 3）。所有入口都需要认证，不存在匿名入口（C-016，ADR-0012）；全部只经 443（FR-NET-014），80 只重定向。

| 入口 | 行为 |
|---|---|
| `https://{wsId}.{workspaceDomain}/**` | IDE 入口：经该实例 Supervisor 的工作空间入口（`X-IDK-Target: ide`）转发到主容器 `:80`（镜像的 nginx 落地页与服务路径，如 `/coder/`）；`/ssh` 路径 → 404（0.6.0）；需 `idk_ws` cookie 或 Bearer，`scope=full` |
| `https://{port}-{wsId}.{workspaceDomain}/**` | 用户端口：按 visibility（`private`/`team`）与 token 的 `scope` 授权（INV-IAM-007）；保留端口 → 404（INV-WS-016）；经 Supervisor 入口（`X-IDK-Target: port:<n>`）转发到 Pod 内 loopback 的该端口 |
| `https://{pathHost}/ws/{wsId}/**`、`.../port/{port}/**` | path 模式（Shard `routingMode=path`），同上；不提供工作空间之间的浏览器隔离（OQ-073） |
| `https://{wsId}.{workspaceDomain}/_idk/callback#token=` | 设置 host-only cookie 后 302 到 `redirect`（仅允许同 host） |
| `https://{wsId}.{workspaceDomain}/_idk/status` | 启动进度（需该工作空间访问凭据，读本地路由表） |
| `wss://{wsId}.{workspaceDomain}/_idk/ssh` | SSH over WebSocket（CLI `idekube ws ssh-proxy` 作为 OpenSSH `ProxyCommand`）；Bearer，`scope=full`；经 Supervisor 入口（`X-IDK-Target: ssh`）透明转发到主容器 `:2222` |
| `wss://{wsId}.{workspaceDomain}/_idk/tunnel?port=N` | CLI TCP 隧道；Bearer PAT（换取的 token 须为 `scope=full`）；`N` 不能是保留端口；由 Supervisor 终结并桥接到 loopback 的 `N`（`X-IDK-Target: tunnel:N`） |
| `https://{wsId}.{workspaceDomain}/_idk/files/**` | 带外文件管理（P1）；`scope=full`；经 Supervisor 入口（`X-IDK-Target: files`） |
| `https://{wsId}.{workspaceDomain}/_idk/healthz` | Gateway 自身健康（不透传、不含工作空间信息） |

转发规则（ADR-0026 决策 7；0.3.8/0.3.9 的剥离规则保留）：转发到实例之前，从 `Cookie` 头中删除平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）与 `idekube_container_access_token`，删除携带平台凭据的 `Authorization` 头（本请求用于认证的那个，以及值为 `idk_pat_` 前缀的 PAT 或平台签发的 JWT 的 Bearer token；其余原样转发），删除查询参数 `idekube-container-access-token`，并剥离客户端传来的 `X-IDK-*`、`x-idk-*`、`X-Idekube-Upstream-Token` 与 `X-Idekube-Container-Access-Token`（HCM 的第一个过滤器，0.6.0）；对全部入口注入 `X-IDK-Target` 与 `X-IDK-Session`（§7；0.6.3 删除 `X-Idekube-Upstream-Token`，来源由 mTLS 证明），`X-Idekube-Container-Access-Token` 由 Supervisor 注入给 nginx（0.6.0，ADR-0029）。

浏览器隔离（subdomain 模式，FR-NET-013，spec §5.10）：非导航请求要求 `Sec-Fetch-Site: same-origin`；WebSocket 握手要求 `Origin` 等于本源；跨源导航只允许 `GET`/`HEAD`；不带 Fetch Metadata 而带不同 `Origin` 的请求拒绝；不带 `Origin` 的请求不接受 cookie 凭据。

HTTP 响应头（所有工作空间响应）：`Strict-Transport-Security`；`Content-Security-Policy` 不覆盖上游；`Cross-Origin-Resource-Policy: same-origin`（0.5.0）。

## 2. 控制面提供给 Gateway 的服务 `idekube.gateway.v1`（server 实现；0.6.3 起 Gateway 经本 Shard Agent leader 的中继调用，ADR-0035）

中继（0.6.3，ADR-0035 决策 1）：Agent 在 `:22991` 提供同一 proto（K8s Service `idk-agent-relay`），只接受本 Shard CA 签发、SAN 为 `spiffe://idekube/shard/<shardId>/gateway` 的客户端证书（principal `GATEWAY`，传输层校验）；只有 leader 受理，备用返回 `UNAVAILABLE/NOT_LEADER`；leader 以 Agent 凭据发起同名调用并原样转发请求、响应、流与续传标记，元数据附加 `idk-relayed-for: gateway/<replicaId>`（只用于审计）；`ReportAuditEvents` 的 `last_persisted_id` 只来自 server。

```protobuf
package idekube.gateway.v1;

service GatewayService {   // option (idekube.service_authz).principal = AGENT（0.6.3：由 GATEWAY 改为 AGENT——server 只接受 Agent 凭据（subjectRef=shardId），即本 Shard Agent leader 代 Gateway 的中继调用，ADR-0035 决策 2）；所有方法只返回/接受本 Shard 的数据 (INV-IAM-006)；代表用户作出的访问决定（ExchangeToken；0.7.2 删除 AuthorizeWorkspaceAccess，OQ-088）由领域服务 WorkspaceAccessIssuer → tenancy WorkspaceAccessScope 判定（固定领域授权规则）
  rpc GetShardConfig(google.protobuf.Empty) returns (ShardConfig);           // 启动时获取本 Shard 配置; Shard 已 DECOMMISSIONED → UNAUTHENTICATED
  rpc WatchRoutes(WatchRoutesRequest) returns (stream RouteEvent);            // 仅本 Shard; 首批: 全量快照 + 之后增量; resume_token = outbox 位置 (generation, txid, id)（outbox 广播读取者，位置早于清理边界、为空或世代低于当前世代时先发全量快照；0.7.2 提出、0.7.3 decided（OQ-096）：resume_token 是外部位置，超前时同样先发全量快照，不触发世代变更）；0.6.3：路由不含任何凭据（upstream_token 删除，ADR-0035）
  rpc ListRoutes(ListRoutesRequest) returns (ListRoutesResponse);            // 全量对账
  rpc WatchRevocations(WatchRevocationsRequest) returns (stream RevocationEvent); // 首批为保留期内全量（最后一条 snapshot_end=true），之后按 (generation, txid, id) 只推送提交水位以下的新条目；续传位置的世代低于当前世代 → 全量快照，首批带 generation_change（0.6.0）；0.7.2 提出、0.7.3 decided（OQ-096）：resume_token 是外部位置，超前时同样回退全量快照、不触发世代变更；Gateway 周期以空 resume_token 重新订阅做全量校正
  rpc ExchangeToken(ExchangeTokenRequest) returns (ExchangeTokenResponse);   // PAT/access → workspace access JWT (Bearer 用户)；scope 由 tenancy WorkspaceAccessScope 决定；处理器只调用 gateway 模块的 WorkspaceAccessIssuer
  // 0.7.2（OQ-088 选项 B，所有者 2026-10-31 批准，ADR-0035 补充 0.7.2）：ReportUpstreamHealth 与 AuthorizeWorkspaceAccess 都已删除——前者没有消费方，后者在 ext_authz 管线中没有调用方；日后需要时以新 RPC 加回（ADR-0008 补充 0.3.6）
  rpc ReportActivity(ReportActivityRequest) returns (google.protobuf.Empty); // 0.5.0：按工作空间的活动汇总（spec §5.12）；server 取最大值合并多副本并批量更新 last_activity_at；0.6.0：按 replica_id 记录每个副本最近一次成功上报的时间与它报告过的工作空间（REL-085）
  rpc ReportLostRevocations(ReportLostRevocationsRequest) returns (ReportLostRevocationsResponse); // 0.6.0（ADR-0030 决策 4）：世代变更后提交本地持有、快照中缺失的撤销条目；只在回灌窗口内接受，否则 FAILED_PRECONDITION/REAPPLY_WINDOW_CLOSED
  rpc ReportAuditEvents(ReportAuditEventsRequest) returns (ReportAuditEventsResponse);   // 补传本地审计文件中的事件 (ADR-0014); server 以 event.id 去重写入 L1; 返回已持久的最大 id
}
message ShardConfig {
  string shard_id = 1; string cluster_id = 2; string routing_mode = 3; /* subdomain | path */
  string workspace_domain = 4; string path_host = 5; reserved 6, 7; /* 0.5.0 删除 ssh_host/ssh_port（SSH over WebSocket，ADR-0026 决策 5） */
  reserved 8; /* 0.6.1 删除 gateway_mode（ADR-0031） */ string console_url = 9; /* server 的 auth.consoleUrl；Gateway 启动时校验本 Shard 入口不与其主机重叠、且与本地 consoleUrl 一致（ADR-0021） */
  reserved 10;                              // 0.6.1 删除 tunnel_host（ADR-0031）
  reserved 11;                              // 0.6.3 删除 acknowledge_no_browser_isolation（path 模式无确认门槛，OQ-073）
  reserved 12;                              // 0.6.1 删除 current_epoch（只用于隧道 token 校验，ADR-0031）
  int64 version = 13;                       // 0.5.0：Shard 配置版本（xDS 快照版本的组成部分）
  bytes workload_ca_bundle = 14;            // 0.6.0：Shard 工作负载 CA 证书；0.6.5 起只读诊断，Gateway 的信任锚改为挂载的 ConfigMap idk-shard-ca-bundle（ADR-0035 补充 0.6.5）
  reserved 15;                              // 0.6.1 删除 tunnel_endpoints（ADR-0031）
}
// 0.7.1 补齐，0.7.2 decided（OQ-087，所有者 2026-10-31 批准）：协议帧。本 Shard 由凭据的 subjectRef 决定（INV-IAM-006），请求不带 shard_id
message ListRoutesRequest {}
message ListRoutesResponse {
  repeated Route routes = 1;               // 本 Shard 全部路由；一个 Shard 至多 runtime.maxInstancesPerShard 条，不分页 [Assumption：路由消息约数百字节，验证方法为 AC-NFR-SCA-006 的 Shard 规模测试]
  string resume_token = 2;                 // 与本次全量对应的 outbox 位置：server 先取 CurrentPosition、再读路由（db spec §4.1），Gateway 可从它续订 WatchRoutes
}
message ExchangeTokenRequest {
  string credential = 1 [(idekube.secret) = true];   // 用户以 Bearer 出示的 PAT（idk_pat_ 前缀）或平台签发的 access token；只用于本次判定，不记录
  string workspace_id = 2;
}
message ExchangeTokenResponse {
  string token = 1 [(idekube.secret) = true];        // 工作空间访问 JWT（claims 见 §4，aud = ws:<workspace_id>）
  WorkspaceAccessScope scope = 2;
  google.protobuf.Timestamp expires_at = 3;          // Gateway 缓存换取结果至多 5 min，且不晚于此时刻（spec §4）
}
// 错误：credential 无效、过期或已撤销 → UNAUTHENTICATED；用户无访问权 → PERMISSION_DENIED；工作空间不属于本 Shard → PERMISSION_DENIED
enum WorkspaceAccessScope { WORKSPACE_ACCESS_SCOPE_UNSPECIFIED = 0; FULL = 1; TEAM_PORTS = 2; }   // 与 iam.AccessScope、JWT claim scope（full | team-ports）一一对应
message ReportLostRevocationsRequest { repeated RevocationEvent entries = 1; string replica_id = 2; int64 previous_generation = 3; }
message ReportLostRevocationsResponse { int32 accepted = 1; int32 duplicates = 2; int32 rejected = 3; }
message ReportAuditEventsRequest { repeated idekube.audit.v1.AuditEvent events = 1; }   // 每批 ≤ shipBatchSize; 事件 resource 必须属于本 Shard 的工作空间
message ReportAuditEventsResponse { string last_persisted_id = 1; }
message ReportActivityRequest { repeated WorkspaceActivity items = 1; string replica_id = 2; }
message WorkspaceActivity { string workspace_id = 1; google.protobuf.Timestamp last_activity_at = 2; int32 active_ide = 3; int32 active_ssh = 4; int32 active_tunnel = 5; int32 active_other = 6; }

message Route {
  string workspace_id = 1; string team_id = 2; string owner_user_id = 3; string cluster_id = 4; string shard_id = 11;
  RouteEndpoint endpoint = 5;            // 0.6.0：host（Pod IP）与 ingress_port（22998，Supervisor 工作空间入口）
  reserved 6;                            // 0.6.1 删除 mode（ConnectMode），只有直连（ADR-0031）
  reserved 7;                            // 0.5.0 删除 instance_token（Supervisor 不再在 IDE 流量路径上）
  repeated PortPolicy ports = 8;         // port, visibility (PRIVATE | TEAM)
  RoutePhase phase = 9;                  // INITIALIZING | RUNNING
  int64 version = 10;
  reserved 12;                           // 0.6.3 删除 upstream_token：Gateway → Supervisor 改为 mTLS（ADR-0035 决策 3）
  string entry_path = 13;                // 0.5.0：模板默认入口的路径（如 "/coder/"），控制台据此生成"打开"链接
  repeated int32 reserved_ports = 14;    // 0.6.0：该实例生效的保留端口（模板 services[] ∪ Supervisor 上报的 /health 端口；平台常量另由 Gateway 本地配置并入，INV-WS-016）
  string instance_id = 15;               // 0.6.0：上游 SNI/SAN 校验名 <instanceId>.instance.<shardId>.idekube.internal
}
message RouteEvent { oneof body { Route upsert = 1; string delete_workspace_id = 2; RouteSnapshot snapshot = 3; ShardConfig shard_config = 5; } string resume_token = 4; }
message RouteSnapshot { repeated Route routes = 1; }
message RouteEndpoint { string host = 1; reserved 2, 3; /* 0.6.0 删除 http_port、ssh_port：上游一律为 Supervisor 入口 */ int32 ingress_port = 4; /* 0.6.0：由 files_port 改名，= 22998 */ }
enum RoutePhase { ROUTE_PHASE_UNSPECIFIED = 0; ROUTE_INITIALIZING = 1; ROUTE_RUNNING = 2; }
message PortPolicy { int32 port = 1; PortVisibility visibility = 2; }
enum PortVisibility { PORT_VISIBILITY_UNSPECIFIED = 0; PRIVATE = 1; TEAM = 2; }
message RevocationEvent {
  // 0.7.2（OQ-089，所有者 2026-10-31 批准）：由顶层 RevocationKind 移入本消息（TEAM 与 PortVisibility 重名），取值名不变
  enum Kind { REVOCATION_KIND_UNSPECIFIED = 0; SESSION = 1; PAT = 2; USER = 3; USER_TEAM = 4; TEAM = 5; WORKSPACE = 6; ALL = 7; /* 0.6.0：全局撤销（issued_before 之前签发的会话与工作空间访问 token；0.6.1 起只由管理员的 admin recovery revoke-sessions 写入，ADR-0033），只作用于新请求，不推送给 Supervisor */ }
  Kind kind = 1; string ref = 2; google.protobuf.Timestamp at = 3; string resume_token = 4; string ref2 = 5; google.protobuf.Timestamp issued_before = 6; bool snapshot_end = 7; string id = 8; /* 0.6.0：条目 ID，回灌去重 */ GenerationChange generation_change = 9; /* 0.6.0：仅新世代全量快照的首条 */ }
message GenerationChange { int64 previous_generation = 1; int64 generation = 2; google.protobuf.Timestamp restore_point_estimate = 3; }
message WatchRevocationsRequest { string resume_token = 1; }
message WatchRoutesRequest { string resume_token = 1; }
```

`LookupSSHKey` 于 0.5.0 删除（Gateway 不再终止 SSH，公钥认证在主容器 sshd，ADR-0008 补充 0.3.6：首个发布之前直接删除被取代的契约）。

## 3. （0.6.1 删除）Agent ↔ Gateway 隧道 `idekube.gateway.tunnel.v1`

tunnel 模式随所有者裁决 10 删除（ADR-0031）：`TunnelService`（`Open`、`TunnelFrame`、`Hello`、`RefreshToken`、`OpenAccepted`、`DialRequest`/`DialResponse`）、principal `AGENT_TUNNEL` 与隧道 token 的签发（`RuntimeAgentService.IssueTunnelToken`）全部删除；尚未发布，包 `idekube.gateway.tunnel.v1` 整体不再生成。Gateway 只以 §7 的契约直连 Supervisor 入口。

## 3.1 认证插件与 Envoy 之间的本地接口（Pod 内，非平台 API）

| 接口 | 形式 | 约定 |
|---|---|---|
| 授权 | Envoy `envoy.service.auth.v3.Authorization/Check`（gRPC，Unix 域套接字） | `failure_mode_allow: false`；`with_request_body` 不启用；OK 响应携带 `headers_to_set`（以覆盖方式写入 `x-idk-route`、`x-idk-upstream`、`x-idk-upstream-sni`、`X-IDK-Target`、`X-IDK-Session`、`X-IDK-User-Id`）、`headers_to_remove`（§1 的剥离清单）、`dynamic_metadata`（`workspace_id`、`user_id`、`kind`，供运维访问日志）；`clear_route_cache: true`（0.6.0）；拒绝响应携带状态码与平台错误页 |
| 配置 | Envoy ADS（SotW，`envoy.service.discovery.v3.AggregatedDiscoveryService`，Unix 域套接字） | LDS/RDS/CDS/SDS/RTDS（spec §5.8）；节点 ID = `<shardId>/<replicaId>` |
| 访问日志回送 | Envoy gRPC 访问日志服务（`envoy.service.accesslog.v3.AccessLogService/StreamAccessLogs`，Unix 域套接字；best-effort） | 每个请求/连接的日志与长连接的周期中间记录（`access_log_flush_interval`）；插件据此计算活动；同一记录另以 JSON 输出到 stdout 作为运维访问日志 |
| 保留路径 | 插件的本地 HTTP 服务（Unix 域套接字） | `/_idk/callback`、`/_idk/status`、`/_idk/healthz` |

## 4. 令牌 claims

工作空间访问 JWT（不变，0.3.6 起含 `scope`）：

```json
{
  "iss": "https://console.example.com",
  "aud": "ws:01J9X...",
  "sub": "user:01J9A...",
  "sid": "sess:...",
  "tid": "team:01J9B...",
  "roles": ["member", "workspace-operator"],
  "own": true,
  "any": false,
  "scope": "full",
  "iat": 1760000000, "exp": 1760086400
}
```

隧道 token：0.6.1 随 tunnel 模式删除（ADR-0031）。

## 4.1 控制面侧的签发编排（Go，gateway 模块 L6，不变）

```go
type WorkspaceAccessIssuer interface {
    Issue(ctx context.Context, p iam.Principal, req WorkspaceAccessRequest) (WorkspaceAccessGrant, error)   // tenancy.ErrWorkspaceAccessDenied → 403
}
type WorkspaceAccessRequest struct {
    WorkspaceID, TeamID, OwnerUserID, ShardID string
    RedirectURL                                string
}
type WorkspaceAccessGrant struct {
    Token     string
    Scope     iam.AccessScope
    ExpiresAt time.Time
}
```

## 5. 领域事件（Gateway 产生，经 server 入 outbox）

（`gateway.upstream.unhealthy` 已删除：0.7.1 提出，0.7.2 所有者批准，OQ-088）访问审计事件 `workspace.access.granted|denied`、`workspace.ssh.connected|denied`、`workspace.tunnel.opened`、`workspace.files.accessed`（P1）（0.6.3 删除 `gateway.session.revocation_pushed`）先写认证插件的本地审计文件，再经 `ReportAuditEvents` 进入 L1（ADR-0014）。

## 6. 错误页/码

| 情况 | HTTP |
|---|---|
| 路由不存在（含不属于本 Shard、平台入口端口） | 404 `WORKSPACE_NOT_RUNNING`；通用提示，不含任何工作空间信息 |
| 启动中（已认证） | 200 启动页（带 `Retry-After`） |
| 未认证（浏览器） | 302 控制台 |
| 未认证（API） | 401 `UNAUTHENTICATED` |
| 无权限（含 `team-ports` token 访问 IDE、`private` 端口、SSH、隧道或文件管理） | 403 `WORKSPACE_ACCESS_DENIED` |
| 跨源请求（浏览器隔离，0.5.0） | 403 `CROSS_ORIGIN_DENIED` |
| 撤销 | 401 `TOKEN_REVOKED` |
| 上游失败（含上游身份确认失败，0.6.0） | 502 `UPSTREAM_UNAVAILABLE` |
| 工作空间入口不可用（Supervisor 重启或证书过期，0.6.0） | 503 `WORKSPACE_ENTRY_UNAVAILABLE` |
| 控制面或本 Shard Agent 中继过期，或认证插件不可达（0.5.0；0.6.3 含中继） | 503 `GATEWAY_DEGRADED` |
| 超限 | 429 `RATE_LIMITED` |
| 本地审计文件不可写 | 503 `AUDIT_UNAVAILABLE`（fail-closed，INV-OBS-005） |

## 7. Gateway → Supervisor 工作空间入口的请求契约（0.6.0，ADR-0029；Supervisor 实现，非 gRPC）

| 项 | 契约 |
|---|---|
| 传输 | TLS 到 `<Pod IP>:22998`（0.6.1 起唯一方式，ADR-0031）；0.6.3 起为 mTLS：服务端证书由 Shard 工作负载 CA 签发，SAN DNS = `<instanceId>.instance.<shardId>.idekube.internal`，客户端证书为同一 CA 签发的 Gateway 证书（SAN URI `spiffe://idekube/shard/<shardId>/gateway`）；HTTP/1.1 与 HTTP/2，支持 WebSocket 升级与 SSE |
| 认证（principal `GATEWAY`，0.6.3） | TLS 握手校验客户端证书链到本 Shard CA 且 SAN 为本 Shard 的 Gateway 身份，否则握手失败（Supervisor 审计 `runtime.ingress.denied`）；0.6.3 删除 `X-Idekube-Upstream-Token` 与 principal `GATEWAY_UPSTREAM`（ADR-0035 决策 3） |
| 目标 | `X-IDK-Target`：`ide`（→ `127.0.0.1:80`，注入 `X-Idekube-Container-Access-Token`，`/ssh` → 404）、`port:<n>`、`tunnel:<n>`（终结 WebSocket，桥接 TCP）、`ssh`（→ `127.0.0.1:2222`）、`files`（文件处理器，P1）；`n` 属于保留端口 → 404 |
| 会话 | `X-IDK-Session: {sid, sub, tid, iat, exp}`（JSON，base64url）；Supervisor 为长连接登记，并施加最长连接时长加抖动 |
| 控制端点 | （0.6.3 删除：撤销改由 Agent leader 经 `:22999` 的 `SupervisorService.ApplyRevocations` 推送，runtime interfaces §3；`:22998` 上不再有 `/_idk/v1/*` 控制端点，用户请求中的同名路径按普通目标路径转发，ADR-0035 决策 3/4） |
| 失效安全 | 缺少 `X-IDK-Target` 或 `X-IDK-Session` 中任一个、或格式不合法 → 400，不转发；`X-IDK-Session` 命中 Supervisor 保留的撤销条目 → 401 `TOKEN_REVOKED`（0.6.3，REL-095）（没有会话键的长连接不会被建立，REL-082 (b)） |
| 剥离 | Supervisor 删除 `X-IDK-Target`、`X-IDK-Session`（以及任何客户端伪造的 `X-Idekube-Upstream-Token`）后再转发；不转发任何平台凭据 |

