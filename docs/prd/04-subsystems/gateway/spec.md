# 子系统规格：网络接入网关（gateway）

| 项目 | 值 |
|---|---|
| 标题 | gateway 子系统规格 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [FR-NET-*](../../01-requirements/functional-requirements.md#net-网络接入), [ADR-0026](../../03-architecture/adr/ADR-0026-gateway-envoy-and-authn-plugin.md)（本版的设计依据，含补充 0.6.0）, [ADR-0029](../../03-architecture/adr/ADR-0029-supervisor-workspace-ingress-proxy.md)（上游为 Supervisor 入口）, [ADR-0028](../../03-architecture/adr/ADR-0028-shard-workload-identity-mtls.md), [ADR-0030](../../03-architecture/adr/ADR-0030-database-generation-and-automatic-recovery.md), [ADR-0005](../../03-architecture/adr/ADR-0005-workspace-network-access.md)（寻址与凭据 A2）, [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md), [ADR-0021](../../03-architecture/adr/ADR-0021-console-origin-isolation.md), [ADR-0023](../../03-architecture/adr/ADR-0023-idekube-container-image-contract.md), [ADR-0024](../../03-architecture/adr/ADR-0024-supervisor-sidecar-and-workspace-secrets.md), [NFR-AVL-002](../../01-requirements/non-functional-requirements.md), [NFR-SEC-009](../../01-requirements/non-functional-requirements.md), [data-flow §3](../../03-architecture/data-flow.md) |

## 1. 目的

作为其所服务 Shard 内所有工作空间流量（HTTP/WebSocket、SSH over WebSocket、CLI 隧道、带外文件管理）的唯一入口，完成认证、授权、浏览器隔离、审计、路由与转发，并在控制面不可用时降级运行。实现 FR-NET-001 ~ FR-NET-015（Shard 模型由 runtime 拥有，本子系统实现"每 Shard 一个 Gateway"的数据面）。

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：`resume_token` 是外部位置、超前只回退全量快照，由 proposed 改为 decided。
> 0.7.2 变更（所有者 2026-10-31 裁决）：OQ-088 采用选项 B——`ReportUpstreamHealth` 与 `AuthorizeWorkspaceAccess` 都删除（ADR-0035 补充 0.7.2）；可信代理只采用 `X-Forwarded-*` 一族，与 server 的 `auth.trustedProxyHeader` 同一规则（ADR-0021 补充 0.7.2，不新增配置键）；Envoy 镜像为 `envoyproxy/envoy-distroless`，按 digest 固定，从 docker.io 拉取，T-OPS-03 开始后再镜像到 ghcr（§7）；proposed（OQ-096）：`WatchRoutes`/`WatchRevocations` 的 `resume_token` 是外部位置，超前时只回退全量快照、不触发世代变更（ADR-0030 补充 0.7.2）。
> 0.7.1 变更（MS-00 收尾）：本地审计卷删除 hostPath（OQ-031 修订，所有者 2026-10-31 批准）；撤销增量位置写作 `(generation, txid, id)`；proposed（OQ-088）：删除没有消费方的 `ReportUpstreamHealth`，上游失败只在本地标记路由并按普通上游错误处理（ADR-0035 补充 0.7.1）。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：配置 `trustBundle`：ConfigMap `idk-shard-ca-bundle` 为启动与上游信任锚，`ShardConfig.workloadCaBundle` 只作诊断（ARCH-109）；OQ-035/047 的 "(open)" 残留改为 decided（ARCH-112）。
> 0.6.1 变更（所有者裁决 10，ADR-0031）：删除 tunnel 模式——Agent 隧道终结与中继、`relay` 集群、隧道主机、`tunnelHost`/`tunnelEndpoints`/`gatewayMode`、隧道 token 校验、`SHARD_TUNNEL_DOWN`、相关配置与指标；§5.13 删除（上游可达性探测按所有者裁决 14 撤回）；插件重启不再中断任何已建立连接。
> 0.6.3 变更（所有者 2026-10-17 裁决 1/3，ADR-0035）：认证插件不再持有服务凭据、不再连接控制面，经本 Shard Agent leader 的中继访问 `GatewayService`，以 Shard CA 签发的 Gateway 证书认证（§2/§5.6/§5.8/§7/§8）；Gateway → Supervisor 改为 mTLS，删除上游访问令牌与 `upstreamToken`（§5.3）；撤销推送移到 Agent leader，删除 `sessionGuard.pushConcurrency` 与 `gateway.session.revocation_pushed`（§5.11）；path 模式确认门槛删除（§5.10，OQ-073）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 2/3/5/7/9，ADR-0026 补充 0.6.0、ADR-0029、ADR-0030）：上游一律为该实例 Supervisor 的工作空间入口 `:22998`（TLS），Envoy 以 Shard 工作负载 CA 按请求校验对端证书的实例标识，Gateway 注入上游访问令牌、目标与会话头，不再直达主容器、不再注入 `X-Idekube-Container-Access-Token`（§5.3）；会话守卫移入 Supervisor，插件把撤销条目推送给受影响的 Supervisor，重启后补推（§5.11）；最长连接时长 24 h 加 `[0, +10%]` 抖动（§5.11）；CLI 隧道由 Supervisor 终结（§5.5）；HCM 入口剥离客户端的 `x-idk-*`、集群选择经 `clear_route_cache`、出站 NetworkPolicy（§5.3，ARCH-089、REL-084）；tunnel 模式经集群内部网络发现副本、无当前隧道的副本不就绪、隧道 token 只用于建立（§5.13，REL-080、ARCH-082）；活动的新鲜度按副本判定（§5.12，REL-085）；数据库世代变更后的撤销回灌（§5.15）；`route.upsert` 事件不含上游访问令牌（§4，ARCH-083）；SSH host key 与 IDE 入口 `/ssh` 的拒绝（§5.4，ARCH-090）。
> 0.5.0 变更（Gateway 整体重审的结论，所有者 issue #4，ADR-0026）：数据面改为 Envoy，身份、授权、浏览器隔离、审计与路由决定由自研认证插件（`idekube-platform gateway`，与 Envoy 同 Pod）以 `ext_authz` 提供，Shard 级配置经插件的本地 xDS 下发，每个工作空间的上游地址由插件在判定时给出（`ORIGINAL_DST`）；上游从 Supervisor 改为工作空间主容器的 nginx `:80`、用户端口与 sshd（ADR-0023/0024），IDE 入口注入实例作用域的上游访问令牌；SSH 改为 SSH over WebSocket 透明转发（取消 Gateway 终止 SSH、独立 SSH 端口与 `IDEKUBE-GW` 握手，OQ-018 decided）；全部入口只经 443（FR-NET-014）；工作空间之间的浏览器隔离以 Fetch Metadata 与 `Origin` 校验实现（subdomain 模式，FR-NET-013；path 模式见 OQ-073）；已建立连接的撤销由会话守卫完成并以最长连接时长兜底（FR-NET-015，OQ-072/075）；活动由 Gateway 汇总上报（取代 Supervisor 心跳）；运维访问日志改由 Envoy 输出；隧道首帧改为短期隧道 token，不再转发 Agent 长期凭据、不再信任自报 epoch。0.4.0 之前的变更记录见 0.4.0 版本。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 子域名/路径路由解析 → 工作空间 + 端口（仅本 Shard 的路由） | 决定路由存在与否（workspace 子系统发布路由）；Shard 的定义与生命周期（runtime） |
| 工作空间访问 token（JWT）验签、撤销检查、端口可见性判定（INV-IAM-007）、平台入口端口保护（INV-WS-016）；**无匿名旁路**（INV-WS-013） | 签发 token（identity）与权限判定（tenancy，签发时完成） |
| 工作空间之间的浏览器隔离检查（§5.10） | 工作空间内应用自身的安全 |
| HTTP/1.1、HTTP/2、WebSocket、SSE 反向代理（Envoy） | 控制台 API 的认证（server 自身；控制台主机可共用 Envoy 入口，但不经 `ext_authz`） |
| SSH over WebSocket 的认证、授权、审计与透明转发（§5.4） | SSH 协议的终止与用户认证（工作空间主容器的 sshd）；SSH host key（工作空间设置，Supervisor 安装） |
| CLI 端口转发隧道与带外文件管理的认证、授权与转发（§5.5、§5.14） | 隧道的终结与文件操作本身（Supervisor 工作空间入口，0.6.0） |
| 到实例的唯一连接方式：同一集群内以 TLS 直连 Supervisor 入口，并以 Shard 工作负载 CA 确认上游的实例身份（§5.3；0.6.1 删除 tunnel 模式，ADR-0031） | 工作负载证书的签发（Agent，ADR-0028）；用户到 Gateway 443 入口的网络路径（部署方，ADR-0031 决策 3） |
| TLS 终止（Envoy，证书经 SDS）、限流、连接上限 | 证书签发自动化（ACME 插件，P2） |
| 访问审计：放行前写本地审计文件（强制审计层，fail-closed），并补传到控制面（ADR-0014）；指标 | 审计查询与外部 Sink 投递（observability） |
| 数据库世代变更后的撤销回灌（§5.15）（0.6.3：撤销推送移到 Agent leader，ADR-0035 决策 4） | 撤销条目的写入（identity）；撤销条目推送给 Supervisor（Agent leader，0.6.3）；关闭已建立连接与最长连接时长的执行（Supervisor 会话守卫，ADR-0029） |
| 按工作空间汇总活动并上报（§5.12） | 不活动停止的判定（workspace） |
| 运维访问日志（由 Envoy 输出，best-effort，§5.9） | 日志采集与保留（部署方的日志管道） |
| 启动时获取本 Shard 配置并生成 xDS 快照、校验证书与入口（§5.8） | DNS 记录与证书签发（A-011） |

**宿主进程**：每个 Gateway 副本是一个 Pod，包含 **Envoy**（上游官方镜像，版本由平台固定）与**认证插件进程** `idekube-platform gateway`（组件名 `gateway`，ADR-0019 补充 0.5.0）；每个 Shard 一个逻辑 Gateway，多副本，除插件的本地审计文件外无状态。`all-in-one` 与 Compose 部署随附一个 Envoy 进程。

## 3. 组件结构

```mermaid
flowchart LR
  subgraph pod["Gateway 副本（Pod）"]
    subgraph envoy["Envoy"]
      L[Listeners<br/>:443 TLS（SDS）· :80 重定向 · :9901 admin（仅本机）]
      VH[虚拟主机<br/>*.workspaceDomain / pathHost]
      EA[ext_authz 过滤器<br/>failure_mode_allow=false]
      HM[header mutation（首个过滤器）<br/>剥离客户端 x-idk-*]
      OD[ORIGINAL_DST 上游集群<br/>TLS：Shard CA · 按请求 SNI/SAN]
      AL[运维访问日志（JSON）]
    end
    subgraph plugin["认证插件进程 idekube-platform gateway"]
      AUTHZ[ext_authz 服务<br/>路由 · 认证 · 撤销 · 端口策略 · 浏览器隔离]
      ADS[本地 xDS（ADS）服务器]
      SYNC[Control Sync<br/>ShardConfig · WatchRoutes · JWKS · Revocations]
      CACHE[(内存缓存<br/>shard · routes · jwks · revocations)]
      AUDIT[Access Audit<br/>本地审计文件 · 补传]
      ACT[活动汇总]
      LOCAL[保留路径 HTTP<br/>/_idk/callback · status · healthz]
    end
  end
  L --> HM --> VH --> EA -->|UDS gRPC| AUTHZ
  EA --> OD
  VH --> LOCAL
  ADS -->|UDS| envoy
  SYNC --> CACHE
  AUTHZ --> CACHE & AUDIT & ACT
  OD -->|Pod IP:22998（同一集群）| SUP[(实例的 Supervisor 入口 → loopback → 主容器)]
  SYNC -->|mTLS :22991（Gateway 证书）| AGT[(本 Shard Agent leader：GatewayService 中继 → 控制面)]
```

## 4. 数据（插件内存缓存 + 本地审计文件）

| 缓存 | 来源 | 刷新 |
|---|---|---|
| Shard 配置 `{shardId, clusterId, routingMode, workspaceDomain/pathHost, workloadCaBundle（0.6.5 起只读诊断，信任锚为 ConfigMap `idk-shard-ca-bundle`）}`（0.6.3 删除 `acknowledgeNoBrowserIsolation`，OQ-073）（0.6.0 增加 `workloadCaBundle`；0.6.1 删除 `tunnelHost`、`tunnelEndpoints`、`gatewayMode`、`currentEpoch`，ADR-0031） | `GatewayService.GetShardConfig`（启动时；变更经 `WatchRoutes` 的 `shard_config` 事件） | 实时 |
| 路由表 `wsId → Route{clusterId, shardId, instanceId, endpoint, mode, teamId, ownerUserId, ports[{port, visibility}], reservedPorts[], entryPath, phase}`（0.6.3 删除 `upstreamToken`，ADR-0035 决策 3）（仅本 Shard） | `GatewayService.WatchRoutes`（增量流）+ 启动/每 5 min 全量；server 侧为 outbox 广播读取者，`resume_token` 为 `(generation, txid, id)` 位置，早于清理边界或世代低于当前世代时先发全量快照；`resume_token` 是外部位置，超前时同样先发全量快照，不触发世代变更（0.7.2 提出、0.7.3 decided，OQ-096）；**outbox 中的 `route.upsert` 不含任何凭据**（0.6.0，ARCH-083，INV-OBS-007；0.6.3 起路由没有上游访问令牌） | 实时 |
| JWKS | `/.well-known/jwks.json` | 每 5 min + 遇未知 kid 立即 |
| 撤销列表（`SESSION`/`PAT`/`USER`/`USER_TEAM`/`TEAM`/`WORKSPACE`，各带 `issuedBefore`） | `GatewayService.WatchRevocations`：首批全量（`snapshot_end`），之后按 `(generation, txid, id)` 增量；每 `cache.revocationFullResyncInterval` 以空 `resume_token` 重新订阅做全量校正，差异计入 `idekube_gateway_revocation_resync_diff_total`（不变） | 实时；缓存最近 48 h |
| PAT 换取结果 | `GatewayService.ExchangeToken` | 缓存 5 min |
| 活动汇总 `wsId → {lastActivityAt, activeConns{ide, ssh, tunnel, other}}` | 本副本的请求与连接（§5.12） | 每 `activity.reportInterval` 上报（带副本 ID，0.6.0） |
| 世代变更前持有的撤销条目（0.6.0，§5.15） | 世代变更时的本地撤销缓存 | 回灌完成或条目过期后丢弃 |
| xDS 快照 | 由 Shard 配置与本地配置生成（§5.8） | 配置变化时 |
| 限流计数 | Envoy 本地限流 + 插件令牌桶（认证回调） | — |
| **本地审计文件**（唯一持久化数据）与补传游标 | 本进程产生的访问审计（ADR-0014） | 追加写；补传后推进游标 |

路由表**不写本地快照文件**（OQ-034 decided：控制面或 Agent leader 不可用期间重启的副本不就绪，所有者接受；0.6.3 起路由已不含任何凭据）。全部控制面数据经本 Shard Agent leader 的 `GatewayService` 中继获取（0.6.3，ADR-0035 决策 1）。控制面不可用时：路由、JWKS 与撤销以缓存服务（风险窗口 = 不可用时长，受 `maxStaleness` 约束，NFR-AVL-002）；访问审计照常写本地审计文件，恢复后补传。

## 5. 功能细节

### 5.1 路由解析

| 模式 | 规则 |
|---|---|
| `subdomain` | Host `^(?:(?P<port>\d{2,5})-)?(?P<ws>[a-z0-9]{26})\.(?P<base>…)$`，`base` 必须等于本 Shard 的 `workspaceDomain`；无 port → IDE 入口（`X-IDK-Target: ide`）；有 port → 用户端口（`X-IDK-Target: port:<n>`；保留端口 → 404，INV-WS-016）；上游一律为该实例 Supervisor 的工作空间入口（0.6.0，§5.3） |
| `path` | Host 必须等于本 Shard 的 `pathHost`；`^/ws/(?P<ws>[a-z0-9]{26})(?:/port/(?P<port>\d+))?(?P<rest>/.*)?$`；重写 `rest` 为上游路径；注入 `X-Forwarded-Prefix`。idekube-container 的服务以绝对路径（`/coder/` 等）反代，在路径前缀下是否可用 [Assumption：验证方式为 AC-NET-002 对每个受支持镜像族的回归]；path 模式不提供浏览器隔离（§5.10） |
| 保留路径 | `/_idk/callback`、`/_idk/status`（需该工作空间访问凭据）、`/_idk/healthz`（Gateway 自身健康，不转发、不含工作空间信息）由插件本地处理；`/_idk/ssh`（§5.4）、`/_idk/tunnel`（§5.5）、`/_idk/files/`（§5.14）经 `ext_authz` 后按各自规则转发；任何工作空间 host 下的保留路径都不转发到工作空间 |

路由不存在（含不属于本 Shard 的 wsId、已迁移的工作空间）→ 404 通用页（"工作空间未运行或不在此入口（可能已迁移到其他 Shard），请在控制台查看最新访问地址"，不含任何工作空间信息）；`phase=INITIALIZING` → **认证通过后**返回启动进度页，进度轮询本 Gateway 的 `/_idk/status`（读本地路由表 `phase`，需同一工作空间访问凭据），不调用 server 的匿名端点（ADR-0012）。

### 5.2 认证与授权管线（`ext_authz`）

```
任何工作空间入口（IDE、任意端口、SSH over WebSocket、CLI 隧道、文件管理）—— 不存在匿名分支（C-016, INV-WS-013）:
  0. ext_authz 不可达或出错 → Envoy 返回 503 GATEWAY_DEGRADED（failure_mode_allow=false）
  1. 解析 wsId/端口（§5.1）；查本地路由表；不存在 → 404 通用页
  2. 端口为保留端口（runtime.reservedPorts ∪ route.reservedPorts，后者含实例运行时 /health 报告的端口，0.6.0）→ 404（INV-WS-016）
  3. token 来源: Cookie idk_ws (浏览器) | Authorization: Bearer <工作空间访问 token> | Bearer <PAT> (在线换取: ExchangeToken, 缓存 5 min)
     无/无效 token:
       浏览器 (Sec-Fetch-Mode: navigate 或 Accept: text/html) → 302 {console}/auth/workspace-access?ws=&redirect=<原 URL>
       其他 → 401
  4. 撤销: 按 claims.sid / sub / (sub, tid) / tid / aud 匹配撤销缓存，且 claims.iat < issuedBefore → 401 TOKEN_REVOKED
  5. 授权 (aud == ws:<wsId> 必须成立):
       IDE (无 port) / PRIVATE 端口 / SSH / CLI 隧道 / 文件管理 → claims.scope == full && (claims.own || claims.any)
       TEAM 端口                                             → claims.tid == route.teamId && claims.scope ∈ {full, team-ports}   // INV-IAM-007
       有效但无权 → 403 (审计 workspace.access.denied)
  6. 浏览器隔离 (§5.10；仅 subdomain 模式)：不满足 → 403 CROSS_ORIGIN_DENIED
  7. 审计: 访问授予写本地审计文件 (§5.7)；写失败 → 503 AUDIT_UNAVAILABLE，不转发
  8. 记录活动 (§5.12)
  9. 返回 OK + 上游地址、上游 SNI、目标、会话键与请求头变更 (§5.3)；长连接的会话登记由 Supervisor 完成 (§5.11)
```

Cookie：`idk_ws=<jwt>; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=86400`，**host-only**（不设 `Domain`，只发往签发它的工作空间主机；0.5.0 由 `Domain=<wsId>.<workspaceDomain>` 收紧，ADR-0026 决策 6）；path 模式：`Path=/ws/<wsId>/`。

### 5.3 上游连接与凭据转发（0.6.0 按 ADR-0029 与 ADR-0026 补充 0.6.0 §5 改写）

| 连接 | 实现 |
|---|---|
| 直连（0.6.1 起唯一方式，ADR-0031） | 插件在 `ext_authz` 响应中以覆盖方式写入 `x-idk-route: ingress`、`x-idk-upstream: <podIP>:22998`（端口恒为 Supervisor 入口端口）与 `x-idk-upstream-sni: <instanceId>.instance.<shardId>.idekube.internal`；`clear_route_cache` 后 Envoy 选择 `ORIGINAL_DST` 集群按 `x-idk-upstream` 连接，上游 TLS 以 Shard 配置中的 `workloadCaBundle` 为信任锚，SNI 取 `x-idk-upstream-sni` 并校验对端证书的 SAN（`auto_sni` + `auto_san_validation`，A-019）；对端拿不出该实例的证书（如 Pod IP 已被其他 Pod 复用）→ 连接失败 → 502 并标记该路由 `unhealthy`（REL-084） |

**Envoy 侧加固**（ARCH-089、REL-084 (b)）：HCM 的第一个 HTTP 过滤器（header mutation）删除客户端传来的全部 `x-idk-*`、`X-Idekube-Upstream-Token`（0.6.3 起不再使用，仍剥离）与 `X-Idekube-Container-Access-Token`（早于 `ext_authz`）；xDS 生成时校验每条指向 `ORIGINAL_DST` 集群的路由都启用了 `ext_authz`（0.6.1 删除 `relay` 集群），否则不下发；插件只输出路由表中的端点；Gateway Pod 的出站 NetworkPolicy 只允许本 Shard namespace 中工作空间 Pod 的 `22998`、控制面端点与 DNS。

请求头变更（ADR-0026 决策 7 与补充 0.6.0 §1，0.3.8/0.3.9 的剥离规则保留）：

- **删除**：`Cookie` 中的 `__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`；携带平台凭据的 `Authorization`（本请求用于认证的那个，以及值为 `idk_pat_` 前缀的 PAT 或 `iss` 为平台 issuer 的 JWT 的 Bearer token；其余原样转发）；客户端传来的 `X-IDK-*`、`x-idk-*`、`X-Idekube-Upstream-Token`、`X-Idekube-Container-Access-Token`；查询参数 `idekube-container-access-token`；cookie `idekube_container_access_token`。
- **注入**（全部入口）：（0.6.3 删除 `X-Idekube-Upstream-Token`：Gateway 以 Shard CA 签发的 Gateway 证书与 Supervisor 建立 mTLS，Supervisor 以此确认来源，ADR-0035 决策 3；证书由插件经本地 SDS 交给 Envoy）`X-IDK-Target`（`ide` / `port:<n>` / `ssh` / `tunnel:<n>` / `files`）、`X-IDK-Session: {sid, sub, tid, iat, exp}`（会话守卫，§5.11）、`X-IDK-User-Id`、`X-Forwarded-For/Proto/Host`（只在 `trustedProxies` 来源上沿用客户端的转发头，ADR-0021 补充 0.4.0；0.7.2：只沿用 `X-Forwarded-*` 一族，`Forwarded` 不参与判定，ADR-0021 补充 0.7.2）。`X-Idekube-Container-Access-Token` 由 Supervisor 在转发给 nginx 时注入（Gateway 不再注入）。
- 控制台与工作空间同源时剥离不提供隔离，防线是启动与写入时的不重叠校验（§5.8，ADR-0021）。

### 5.4 SSH over WebSocket（FR-NET-005）

```
客户端: ~/.ssh/config 由 `idekube ws ssh-config` 生成:
  Host <wsId>
    ProxyCommand idekube ws ssh-proxy %h
    User idekube
    HostKeyAlias <wsId>                                   # 0.6.0（ADR-0026 补充 0.6.0 §6）
    UserKnownHostsFile ~/.idekube/known_hosts             # 写入 GetWorkspaceSSHHostKey 返回的公钥
1. ssh-proxy 以 PAT 换取 scope=full 的工作空间访问 token（或复用缓存），GET wss://<wsId>.<workspaceDomain>/_idk/ssh（path 模式为 /ws/<wsId>/_idk/ssh），Authorization: Bearer
2. ext_authz: §5.2 的 1~8，要求 scope == full；审计 workspace.ssh.connected（失败 → 断开，fail-closed）
3. Envoy 把 WebSocket 升级以 TLS 转发到该实例 Supervisor 的入口（X-IDK-Target: ssh），Supervisor 经 loopback 透传到 :2222（websocat → sshd，镜像契约 C9）；Gateway 与 Supervisor 都不解析 SSH 字节流
4. sshd 出示该工作空间固定的 host key（创建时生成或由 owner 设置，Supervisor 在主容器启动前安装，不轮换，0.6.0）；以 authorized_keys 认证（owner 的公钥：启动时 IDEKUBE_AUTHORIZED_KEYS，运行中由 Supervisor 同步）
5. 连接计入活动；撤销与最长时长按 §5.11
```

- 用户名为镜像用户（`idekube`）；工作空间以主机别名（工作空间 ID）区分。0.4.0 的 `ssh -p <sshPort> <wsId>@<sshHost>` 入口删除。
- IDE 入口下 nginx 的 `/ssh` 路径不可用：插件对 IDE 入口的 `/ssh` 返回 404，Supervisor 同样拒绝，SSH 只有 `/_idk/ssh` 一条路径，审计统一为 `workspace.ssh.connected`（ARCH-090）。
- 经 `workspace.access.any` 的 SSH（非 owner）需要平台 SSH 用户证书（OQ-076），在此之前 sshd 只接受 owner 的公钥。

### 5.5 CLI 隧道（FR-NET-006）

`GET wss://<wsId>.<本 Shard workspaceDomain>/_idk/tunnel?port=5432`，Bearer PAT；要求 `scope = full`；目标端口不能是平台入口端口；隧道建立写本地审计文件（失败即拒绝）；每个 WebSocket 承载一条 TCP 连接；Envoy 把升级后的流按 §5.3 转发到该实例 Supervisor 的入口（`X-IDK-Target: tunnel:<port>`），由 Supervisor 终结 WebSocket 并桥接到 `127.0.0.1:<port>`（0.6.0，ADR-0029，取代插件中继；插件重启不中断 CLI 隧道）；撤销由 Supervisor 的会话守卫关闭（§5.11）。

### 5.6 限流与上限（FR-NET-009）

- 每工作空间并发连接 ≤ `maxConnsPerWorkspace`（默认 500）；每用户 ≤ 2000；超出 → 429/断开（插件在 `ext_authz` 中以本副本计数判定，计数随会话登记表维护）。
- 认证回调端点每 IP 60 次/分钟（Envoy 本地限流）。
- 带宽限制（P2）：Envoy 的带宽限制过滤器，按工作空间。

### 5.7 访问审计（ADR-0014，不变的语义）

- **单位**：新 WebSocket 连接、新 SSH over WebSocket 会话、新 CLI 隧道、新文件管理操作各一条 `workspace.access.granted`（SSH 为 `workspace.ssh.connected`，隧道为 `workspace.tunnel.opened`）；普通 HTTP 请求按（userId、workspaceId、port）在 `audit.accessAuditWindow`（默认 5 min [Assumption]）内的首个请求记一条。拒绝（401/403）按（来源 IP、workspaceId、原因）在同一窗口内聚合为一条带计数的 `workspace.access.denied`。
- **强制审计层**：授予事件在 `ext_authz` 返回 OK 之前同步追加到插件的本地审计文件（组提交 fsync）；追加失败 → 503 `AUDIT_UNAVAILABLE`（WebSocket 类直接拒绝升级），不转发（INV-OBS-005）。已建立的连接不因后续写失败被中断。
- **补传**：后台 shipper 从游标处读取本地审计文件，经 `GatewayService.ReportAuditEvents` 批量提交（0.6.3 经本 Shard Agent leader 中继，ADR-0035），收到 server 返回的 `ack(lastId)` 后把游标落盘（中继不生成确认）；server 以事件 `id` 去重（at-least-once）。
- **清理**：已补传且超过 `observability.audit.localFile.retention` 的文件才可删除；未补传数据达到总量上限即 fail-closed（ADR-0014 补充 0.3.6）；磁盘使用率 ≥ 告警阈值（默认 80% [Assumption]）告警。

### 5.8 Shard 配置、xDS 生成与分发（ADR-0026 决策 3）

- 插件本地配置只有 `shardId`、Agent 中继地址、TLS 证书与私钥文件、监听与限额（0.6.3 删除服务凭据：插件以投射 ServiceAccount token 向本 Shard 的 `issuer` 申请 Gateway 证书，ADR-0035 决策 2）；路由模式、工作空间域/`pathHost` 以 DB 中的 Shard 记录为准，启动时经 `GetShardConfig` 获取。
- **xDS 快照**：LDS（`:443` TLS 监听：按 SNI 选择本 Shard 证书；`:80` 只做重定向与可选的 ACME HTTP-01）、RDS（虚拟主机：工作空间主机、可选的控制台主机——控制台主机路由到 server，不经 `ext_authz`；保留路径路由到插件本地集群）、CDS（`ORIGINAL_DST`、插件本地集群、`ext_authz` 集群）、SDS（证书与私钥，文件变化即推送）、RTDS（运维访问日志采样、限流参数）。快照版本 = Shard 配置版本 + 本地配置摘要。
- **分发**：插件在 Pod 内的 Unix 域套接字上提供 ADS（SotW）；Envoy bootstrap 只含 ADS 集群与节点标识（`shardId` + 副本 ID）。Envoy 拒绝（NACK）时插件保留上一版本并告警 `idekube_gateway_xds_nack_total`。
- **启动校验**：TLS 证书须覆盖 `*.<workspaceDomain>`（subdomain）或 `pathHost`（path），否则不就绪；所属 Shard 非 `ACTIVE`/`CORDONED`/`DRAINING` → 不就绪（`DRAINING` 的 Shard 上的工作空间照常访问）；`ShardConfig.console_url` 的主机等于 `pathHost`、等于 `workspaceDomain` 或位于其下（比较前规范化：小写、去末尾点、IDNA、忽略端口），或与本地配置的 `consoleUrl` 不一致 → 不就绪并输出冲突项（ADR-0021）（0.6.3 删除 path 模式的确认校验，OQ-073）。
- 运行中 Shard 配置变更经 `WatchRoutes` 的 `shard_config` 事件推送并重建 xDS 快照；入口字段（`routingMode`、`workspaceDomain`、`pathHost`）的变更只在 Shard 无绑定工作空间时允许（runtime `SHARD_IN_USE`），且只有持有不可委派的 `cluster.trust.manage` 者能修改。

### 5.9 运维访问日志（FR-NET-012）

- 运维访问日志由 Envoy 输出 JSON 到 stdout：每个 HTTP 请求完成时一条，WebSocket（含 SSH over WebSocket、CLI 隧道）在连接关闭时一条。
- **字段**（与平台 slog 日志同名，observability interfaces §4；由插件生成的格式模板下发）：`ts`、`level`、`msg="access"`、`component="gateway.access"`、`request_id`、`trace_id`、`shard_id`、`workspace_id`、`user_id`（由 `ext_authz` 写入的动态元数据）、`kind`（ide / port / callback / status / tunnel / ssh / files）、`port`、`method`、`host`、`path`（不含 query 与 fragment）、`status`、`upgrade`、`bytes_in`、`bytes_out`、`duration_ms`、`upstream_duration_ms`、`remote_ip`、`user_agent`、`outcome`。不记录任何请求/响应头、query 与 body。
- **语义**：best-effort，不阻塞请求、不 fail-closed、不进入审计；采样由 RTDS 参数控制（`accessLog.sampleRatio`，错误不受采样影响）。0.3.1 的 zerolog 条款失效。
- 与访问审计（§5.7）的区别：审计是合规记录（fail-closed、不采样、补传到 `audit_events`）；运维访问日志是运维记录（best-effort、可采样、交部署方日志管道）。

### 5.10 工作空间之间的浏览器隔离（FR-NET-013，ADR-0026 决策 6）

subdomain 模式下由插件在 `ext_authz` 中检查（`origin(req)` 为请求主机的源 `https://<host>`）：

| 请求 | 规则 |
|---|---|
| 带 `Sec-Fetch-Mode` 且不是 `navigate`（`cors`、`no-cors`、`same-origin`、`websocket`） | `Sec-Fetch-Site` 必须为 `same-origin`；否则 403 `CROSS_ORIGIN_DENIED` |
| WebSocket 握手 | `Origin` 必须等于 `origin(req)`（浏览器总会发送 `Origin`）；非浏览器客户端（不带 `Origin`）只接受 Bearer，不接受 cookie |
| 导航（`Sec-Fetch-Mode: navigate`） | 跨源时只允许 `GET`/`HEAD`；其他方法 403 |
| 不带 Fetch Metadata 的请求 | 带 `Origin` 且不等于 `origin(req)` → 403；不带 `Origin` → 不接受 cookie 凭据（只接受 Bearer） |

- 每个工作空间与每个端口各为独立的源；`idk_ws` 为 host-only cookie。由此，一个工作空间（或端口）中的代码在浏览器里向另一个工作空间（或同一工作空间的另一个端口）发起的读取、带凭据的请求与 WebSocket 连接都被拒绝。
- **path 模式**：所有工作空间共用 `pathHost` 一个源，浏览器无法区分，本节规则不适用，**不提供工作空间之间的浏览器隔离**；作为已知限制写入安装文档与 Shard 管理页，不设确认门槛；控制台在独立域名，不受影响（0.6.3，OQ-073 decided，ADR-0026 补充 0.6.3）。
- 工作空间访问 cookie 的作用域与控制台会话 cookie 不发送到工作空间域，保护的是控制台会话（NFR-SEC-009、ADR-0021），与本节互补。

### 5.11 已建立连接的撤销与最长连接时长（FR-NET-015；0.6.0 按 ADR-0029 决策 5 与 ADR-0026 补充 0.6.0 §4 改写）

- **会话登记**：由 Supervisor 完成——Gateway 在每个请求中注入 `X-IDK-Session: {sid, sub, tid, iat, exp}`，Supervisor 为每个经它的长连接（IDE WebSocket、SSE、SSH over WebSocket、CLI 隧道）记录会话键与开始时间。插件不再维护会话登记表。
- **撤销**（0.6.3 改写，ADR-0035 决策 4）：撤销条目经（中继的）`WatchRevocations` 到达后，插件立即对新请求与新连接生效。把条目推送给受影响实例的 Supervisor 由本 Shard 的 Agent leader 执行（合批、按工作空间/Team 标签选择实例、与 Supervisor 建立会话时补推保留期内全部条目），插件不再推送；Supervisor 保留收到的条目并据此拒绝随后登记的连接（REL-095）。目标 ≤ 60 s（INV-IAM-003，Agent leader 可用时），随 MS-01 交付。管理员 `revoke-sessions` 产生的全局撤销条目（种类 `ALL`）不推送：它只作用于新请求，已建立的连接不关闭（ADR-0033）。
- **最长连接时长**：Supervisor 对每个长连接施加 `gateway.session.maxConnectionLifetime`（默认 **24 h**，所有者裁决 9）加 `[0, +maxConnectionLifetimeJitter]`（默认 10%）的随机抖动，到期关闭并要求客户端重新认证；Envoy 对升级流设置 `max_stream_duration` 为上限值（26.4 h）作为第二道兜底。控制面不可达期间同样适用（用户 2026-10-15 裁决"保持连接但设最长时长"）。
- 已建立的连接不因本地审计文件后续写失败或控制面失联而被关闭（只受撤销与最长时长约束）；也不因插件进程重启而关闭（Envoy 直连 Supervisor）。

### 5.12 活动上报（FR-WS-003，取代 Supervisor 心跳）

- 插件按工作空间记录最近活动时间与活跃连接数：每个转发的请求计一次活动；长连接（WebSocket、SSH over WebSocket、CLI 隧道）按 Envoy 经 gRPC 访问日志服务（ALS）回送的周期中间记录（`access_log_flush_interval` = `activity.connectionTick`，默认 60 s [Assumption]）计算客户端发往上游的字节增量，超过 `activity.minClientBytesPerInterval`（默认 256 B [Assumption]）才计为活动，避免空闲打开的 IDE 标签页的保活流量阻止自动停止；ALS 的关闭记录用于清除会话登记表与活跃连接计数。
- 每 `activity.reportInterval`（默认 30 s [Assumption]）经 `GatewayService.ReportActivity` 批量上报本副本观察到的 `{wsId, lastActivityAt, activeConns}`；server 以"取最大值"合并多副本的上报，批量更新 `last_activity_at`（workspace spec §5.3）；上报带副本 ID，server 记录每个副本最近一次**成功**上报的时间与它近期报告过的工作空间（0.6.0，REL-085）。
- 控制面不可达时只保留每个工作空间的最近值，恢复后上报；workspace 在所绑定 Shard 的 Agent 失联期间（不变）、**任一近期报告过该工作空间活动的副本**超过 `runtime.gatewayStaleAfter` 没有成功上报期间（0.6.0 按副本判定：其他副本照常上报不能证明该副本上的用户不活跃，REL-085 (a)(b)），以及该工作空间的 Supervisor 入口不可用期间暂停不活动计时，避免误停正在使用的工作空间；上报失败计 `idekube_gateway_activity_report_failures_total`。插件重启时未送达的 ALS 记录丢失只会低估活动，由上述暂停规则兜底（REL-085 (e)）。

### 5.13 （0.6.1 删除）

0.6.0 的 tunnel 模式 Agent 隧道随 tunnel 模式删除（ADR-0031）；0.6.1 一度加入的上游可达性探测按所有者裁决 14 撤回。Gateway 连不上 Supervisor 入口时按普通上游错误处理（§9）。

### 5.14 带外文件管理入口（P1，ADR-0024 决策 8）

`https://<wsId>.<workspaceDomain>/_idk/files/<path>`：经 `ext_authz`（`scope = full` 且 `own ∨ any`，审计每个写操作），按 §5.3 转发到该实例 Supervisor 的入口（`X-IDK-Target: files`，与其他入口相同的 mTLS 与实例身份确认，0.6.0/0.6.3）；路径解析规则见 ADR-0024 补充 0.6.0 §3。

### 5.15 数据库世代变更后的撤销回灌（0.6.0，ADR-0030 决策 4）

- `WatchRevocations` 的续传位置世代低于当前世代时，server 返回全量快照（首批 + `snapshot_end`）。插件把本地持有、但不在快照中、`revoked_at ≥ restore_point_estimate − 2 × heartbeatInterval`（快照中带 `generation_change` 元数据）的条目视为丢失的撤销：继续在本地执行它们直到自然过期，并经 `GatewayService.ReportLostRevocations` 批量提交（以条目 ID 去重，at-least-once）。
- 回灌窗口（`db.recovery.reapplyWindow`，默认 1 h）之外 server 拒绝提交（`FAILED_PRECONDITION/REAPPLY_WINDOW_CLOSED`），插件在条目过期后丢弃。
- 插件重启后本地缓存为空，不参与回灌（由其他仍在运行的副本、其他 Shard 的 Gateway 与 server 的撤销缓存提交）。

## 6. 配置项

```yaml
gateway:
  shardId: 01J9SHARD...                   # 本 Gateway 服务的 Shard（ADR-0011）
  listen: { https: ":443", http: ":80", admin: "127.0.0.1:8080" }   # 0.5.0：Envoy 的监听；插件的 ext_authz/ADS/本地 HTTP 均为 Pod 内 Unix 域套接字
  envoy:
    image: docker.io/envoyproxy/envoy-distroless:v<固定版本>@sha256:<digest>   # 0.7.2（所有者 2026-10-31 批准）：distroless 变体，按 digest 固定；T-OPS-03 开始后改为镜像到 ghcr 的副本；气隙环境改为私有仓库前缀
  routing:
    pathBase: /ws                         # path 模式前缀；路由模式与域名来自 Shard 配置
  consoleUrl: https://console.example.com
  agentRelay: { endpoint: idk-agent-relay:22991 }   # 0.6.3（ADR-0035）：本 Shard Agent leader 的 GatewayService 中继；删除 controlPlane.endpoint 与服务凭据
  workloadIdentity: { issuer: idk-agent:22990, tokenFile: /var/run/secrets/idekube/token }   # 0.6.3：以投射 ServiceAccount token 申请 Gateway 证书（24 h，过半期续签）
  trustBundle: { configMap: idk-shard-ca-bundle, mountPath: /etc/idekube/shard-ca }   # 0.6.5（ADR-0035 补充 0.6.5，ARCH-109）：启动信任锚，校验 :22990/:22991 的 Agent 与 :22998 的 Supervisor；卷挂载不用 subPath，热重载
  tls:
    mode: terminate                       # terminate | passthrough(上游 LB 终止)；两种模式下对外入口都只能是 HTTPS（NFR-SEC-001）
    certFile: /etc/idekube/tls/tls.crt   # 须覆盖本 Shard 的 *.<workspaceDomain> 或 pathHost
    keyFile: /etc/idekube/tls/tls.key
  upstream:                               # 0.6.0：上游一律为 Supervisor 入口 :22998（0.6.3 起 mTLS，客户端证书为 Gateway 证书；0.6.5 起信任锚为 trustBundle 挂载的 ConfigMap，ShardConfig.workloadCaBundle 只作诊断）
    port: 22998
    dialTimeout: 5s
    idleConnTimeout: 90s
    responseHeaderTimeout: 60s            # IDE 长轮询友好
  session:
    maxConnectionLifetime: 24h            # 0.6.0：所有者裁决 9（"连接最长应该要能够保持 24 小时"）；由 Supervisor 执行
    maxConnectionLifetimeJitter: 0.1      # 0.6.0：每个连接另加 [0, +10%] 的随机抖动；Envoy max_stream_duration 设为上限值兜底
  activity:
    reportInterval: 30s                   # [Assumption，A-012]
    connectionTick: 60s                   # [Assumption，A-012]：长连接中间记录的间隔（Envoy access_log_flush_interval）
    minClientBytesPerInterval: 256        # [Assumption，A-012]：一个间隔内客户端字节超过该值才算活动
  limits:
    maxConnsPerWorkspace: 500
    maxConnsPerUser: 2000
    authCallbackPerIpPerMinute: 60
  cache:
    routesFullResyncInterval: 5m
    jwksRefreshInterval: 5m
    revocationRetention: 48h
    revocationFullResyncInterval: 5m
    patExchangeTtl: 5m
  trustedProxies: []                      # 只在来自这些 CIDR 的连接上采用 X-Forwarded-*；为空时只认 Host/:authority；0.7.2（ADR-0021 补充 0.7.2）：只采用 X-Forwarded 一族，Forwarded 从不用于判定请求主机与客户端地址，不另设 trustedProxyHeader
  degradedMode:
    allowStaleRoutes: true
    maxStaleness: 15m                     # 超过后新连接拒绝；已建立连接保持，受 session.maxConnectionLifetime 约束
  accessLog:                              # 运维访问日志（§5.9），由 Envoy 输出，best-effort，非审计
    enabled: true                         # [Assumption，OQ-035]
    sampleRatio: 1.0                      # [Assumption，OQ-035]
    alwaysLogErrors: true
  audit:
    accessAuditWindow: 5m                 # [Assumption] HTTP 访问去重窗口（§5.7）
    shipBatchSize: 500
    shipInterval: 2s
    # 本地审计文件目录、轮转与保留在 observability.audit.localFile（全进程共用，ADR-0014）
```

0.6.1 删除：`tunnel.maxSessionsPerShard`、`tunnel.tokenRefreshBefore`（tunnel 模式删除，ADR-0031）。0.6.0 删除：`envoy.sessionGuardModule`（会话守卫移入 Supervisor）。0.5.0 删除：`listen.ssh`、`ssh.hostKeyFile`、`ssh.banner`、`ssh.idleTimeout`（Gateway 不再终止 SSH）、`tunnel.listen`（隧道经 443）、`upstream.maxIdleConnsPerWorkspace`（连接池由 Envoy 管理）。

## 7. 依赖

server（`GatewayService`：GetShardConfig、WatchRoutes、ListRoutes、WatchRevocations、ExchangeToken、ReportActivity、ReportAuditEvents、ReportLostRevocations（0.6.0）；0.7.2 删除 ReportUpstreamHealth 与 AuthorizeWorkspaceAccess，OQ-088 选项 B，所有者 2026-10-31 批准）（0.6.3 起全部经本 Shard Agent leader 的中继）、identity（JWKS；0.6.3 删除服务凭据）、runtime（Shard 记录、工作负载 CA bundle 与 Gateway 证书签发、Agent 中继；Supervisor 工作空间入口，ADR-0029/0035）、observability（本地审计文件库、字段名常量）、Envoy（数据面，外部镜像）。

## 8. 生命周期

- **启动**：插件加载 TLS 与本地配置 → `GetShardConfig` 并校验（§5.8）→ 打开本地审计文件并启动 shipper → 取得 Gateway 证书（`issuer`）→ 经 Agent 中继拉本 Shard 全量路由、JWKS 与撤销首批（0.6.3：插件不再向 Supervisor 推送撤销）→ 生成 xDS 快照并开始提供 ADS → Envoy 连接 ADS、取得配置 → 插件 `/readyz` 为 200（Envoy 的就绪以插件为准，Pod 的 readiness 同时检查两者）。控制面或本 Shard 全部 Agent 不可用期间重启的插件不就绪（不落盘路由，OQ-034 decided）。
- **运行**：维持 Watch 流（断线重连 + 全量对账）；配置变化时重建并推送 xDS。
- **关闭**：Envoy 进入 drain（停止接受新连接，`drainTimeout` 30 s）→ 已建立连接在期满时关闭（WebSocket 发送 Close 帧）→ 插件在 `drainTimeout` 内尽力完成审计补传（未补传部分留在本地审计文件；卷默认 `emptyDir`，可选 PVC，不提供 hostPath，OQ-031 于 0.7.1 修订，ADR-0014 补充 0.7.1）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| server 不可达 | 使用缓存路由、JWKS 与撤销；新 cookie 颁发失败 → 用户看到"控制面暂不可用"页；已有 cookie 用户不受影响 ≤ `maxStaleness`；已建立连接保持（受最长时长约束）；活动只保留最近值 |
| 认证插件进程崩溃或不可达 | Envoy 的 `ext_authz` 失败 → 503 `GATEWAY_DEGRADED`（fail-closed）；已建立的连接不受影响（Envoy 直连 Supervisor；0.6.1 删除 tunnel 模式后不再有例外）；插件重启后重新取得配置与路由、补推撤销才就绪（FS-063） |
| 上游身份确认失败（对端证书不链到 Shard CA 或 SAN 不是该实例；Pod IP 被复用） | TLS 失败 → 502，路由标记 `unhealthy`（不经任何 RPC 上报：`ReportUpstreamHealth` 已删除，0.7.2，OQ-088）；不向该地址发送任何请求内容；计 `idekube_gateway_upstream_identity_failures_total`（0.6.0，REL-084） |
| Supervisor 入口不可用（sidecar 重启或证书过期） | 503 `WORKSPACE_ENTRY_UNAVAILABLE`（不含工作空间信息之外的细节）；经它的已建立连接断开（ADR-0029 决策 6） |
| 向 Supervisor 推送撤销失败 | （0.6.3 移到 Agent leader，runtime spec §9 与 `idekube_runtime_revocation_push_failures_total`） |
| 数据库世代变更（0.6.0） | `WatchRoutes`/`WatchRevocations` 收到全量快照；按 §5.15 回灌丢失的撤销；会话与工作空间访问 token 不自动失效（ADR-0033） |
| Envoy 崩溃或副本被替换 | 该副本上的连接断开，客户端重连到其他副本（无会话粘性）；Envoy 重启后从插件的 ADS 取得全量配置 |
| xDS 被 Envoy 拒绝（NACK） | 保留上一版本，告警 `idekube_gateway_xds_nack_total`，不重试同一版本 |
| 上游实例不可达 | 502（Envoy 对幂等 GET 重试 1 次）；连续失败 → 路由标记 `unhealthy`（0.7.1 提出、0.7.2 所有者批准，OQ-088：删除"并上报，供 workspace condition"——没有任何 condition 由它产生，入口不可用由 Agent 观察 Supervisor 得到的 `SupervisorUnavailable`/`Unreachable` 表达；Gateway 侧以 5xx 计数与访问日志观察） |
| JWT kid 未知 | 立即刷新 JWKS 一次；仍未知 → 401 |
| 无法连到本 Shard 的 Supervisor 入口（Gateway 未部署在 Shard 所在集群、网络策略错误） | 请求 502，按普通上游错误处理并标记路由 `unhealthy`（§5.3） |
| 证书过期 | 不就绪；运行中告警 `idekube_gateway_cert_expiry_seconds` |
| 路由表与实际不一致（实例已停） | 上游连接拒绝 → 502 → 触发 server 侧对账 |
| 本地审计文件写失败（磁盘满 / 只读） | 新访问 503 `AUDIT_UNAVAILABLE`、WebSocket 类新连接拒绝（fail-closed）；已建立连接不中断；`idekube_observability_audit_local_write_failures_total{component="gateway"}` 告警（FS-030） |
| 审计补传失败（server 不可达） | 事件留在本地审计文件，游标不前进；恢复后按序补传；`idekube_gateway_audit_unshipped_events` 告警阈值 |
| 所属 Shard 被 decommission | 中继返回 401 → 插件不就绪并告警 |
| 本 Shard Agent leader 切换或全部 Agent 不可用（0.6.3，ADR-0035） | 中继断开，插件按全抖动退避重连（备用返回 `NOT_LEADER`）；期间以缓存服务，新的 PAT 换取失败（503 `GATEWAY_DEGRADED`）；超过 `maxStaleness` 后新连接拒绝；审计在本地文件中累积，恢复后补传；FS-067 |
| 撤销增量漏读 | 周期全量校正补上缺失条目，`idekube_gateway_revocation_resync_diff_total` 增加并告警（FS-055） |
| 撤销条目到达而无法送达 Supervisor | 新请求与新连接照常被拒；已建立连接至迟在最长连接时长到期时关闭；推送失败告警（FS-014） |
| 浏览器跨源请求 | 403 `CROSS_ORIGIN_DENIED`，聚合审计 `workspace.access.denied{reason=CrossOrigin}` |
| 工作空间已从本 Shard 迁出而用户仍访问旧地址 | 404 通用提示，不含任何工作空间信息 |
| 本 Shard 入口与控制台主机重叠，或本地 `consoleUrl` 与 server 不一致 | 不就绪，输出冲突的主机（ADR-0021，FS-052） |
| 本 Gateway 全部副本不可用 | 仅影响本 Shard 的工作空间访问；其他 Shard 不受影响（FS-028） |
| 运维访问日志输出阻塞 | 由 Envoy 的日志缓冲处理并丢弃，不影响请求（best-effort） |

## 10. 并发规则

- 插件的路由表、撤销与 JWKS 为 copy-on-write 原子指针替换，`ext_authz` 读无锁。
- xDS 快照只由一个 goroutine 生成与推送；版本单调。
- 本地审计文件由单一写入 goroutine 拥有（有界队列 + 组提交）；`ext_authz` 处理器等待其 fsync 确认后才返回 OK；队列满即视为写失败（fail-closed）。补传 shipper 为单 goroutine，游标只由它推进。
- 撤销推送由单独的工作池执行（并发上限），按路由串行、条目幂等；插件不维护会话登记表（0.6.0）。
- 活动汇总按工作空间原子更新，上报 goroutine 每周期取快照后清零增量。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_gateway_requests_total` | counter | kind(ide/port/callback/tunnel/ssh/files), status_class（由 Envoy 统计经插件统一导出） |
| `idekube_gateway_request_duration_seconds` | histogram | kind |
| `idekube_gateway_upstream_latency_seconds` | histogram | —（0.6.1 删除 `mode` 标签） |
| `idekube_gateway_active_connections` | gauge | kind(http/ws/ssh/tunnel) |
| `idekube_gateway_auth_results_total` | counter | result(ok/redirect/denied/revoked/cross_origin) |
| `idekube_gateway_authz_duration_seconds` | histogram | —（0.5.0：`ext_authz` 判定耗时） |
| `idekube_gateway_routes` | gauge | — |
| `idekube_gateway_control_sync_lag_seconds` | gauge | — |
| `idekube_gateway_degraded` | gauge | — |
| `idekube_gateway_xds_nack_total` | counter | type（0.5.0） |
| `idekube_gateway_xds_version` | gauge | —（0.5.0） |
| `idekube_gateway_upstream_cert_min_remaining_seconds` | gauge | —（0.6.3：本副本观察到的上游 Supervisor 证书剩余有效期最小值；全部 Agent 不可达时仍有数据，FS-065）（0.6.3 删除 `idekube_gateway_revocation_pushes_total`、`idekube_gateway_revocation_push_failures_total`：推送移到 Agent leader） |
| `idekube_gateway_upstream_identity_failures_total` | counter | mode（0.6.0：上游证书校验失败） |
| `idekube_gateway_lost_revocations_reported_total` | counter | outcome（0.6.0，§5.15） |
| `idekube_gateway_activity_report_failures_total` | counter | —（0.6.0，REL-085） |
| `idekube_gateway_ssh_sessions_total` | counter | result |
| `idekube_gateway_audit_unshipped_events` | gauge | — |
| `idekube_gateway_audit_ship_lag_seconds` | gauge | — |
| `idekube_gateway_revocation_resync_diff_total` | counter | — |
| `idekube_gateway_revocation_apply_lag_seconds` | histogram | — |
| `idekube_gateway_activity_reports_total` | counter | outcome（0.5.0） |

0.5.0 删除 `idekube_gateway_access_log_dropped_total`（运维访问日志由 Envoy 输出，丢弃计数以 Envoy 自身统计为准）。

审计（全量，按 §5.7 的单位与去重）：`workspace.access.granted|denied`、`workspace.ssh.connected|denied`、`workspace.tunnel.opened`、`workspace.files.accessed`（P1）（0.6.3 删除 `gateway.session.revocation_pushed`：推送由 Agent leader 执行，以指标 `idekube_runtime_revocation_push_lag_seconds` 观测；连接的实际关闭由 Supervisor 审计为 `runtime.ingress.session_closed{reason}`）（0.6.1 删除 `gateway.tunnel.rejected`）；均先写本地审计文件再补传。

## 12. 验收标准（指针）

AC-NET-*（含 AC-NET-004 无匿名访问、AC-NET-005 SSH over WebSocket、AC-NET-011 Shard、AC-NET-012 运维访问日志、AC-NET-013 浏览器隔离、AC-NET-015~018）、AC-OBS-009、FS-013/014/028/030/052/055/063（FS-025 于 0.6.1 删除）。

## 13. 开放问题

- OQ-016：**已裁决（decided，所有者 issue #4，0.5.0）**——Envoy + 自研认证插件（ADR-0026）。
- OQ-018：**已裁决（0.5.0，随 ADR-0026 决策 5）**——SSH over WebSocket 透明转发到主容器 sshd，Gateway 不终止 SSH；非 owner 的 SSH 见 OQ-076。
- OQ-033：**已关闭（0.6.0，ADR-0029 决策 4）**——Gateway → Supervisor 入口在两种模式下都为 TLS 并确认实例身份。
- OQ-034（decided）：控制面或 Agent 不可用期间重启的副本不就绪（不落盘路由），所有者接受；Gateway 经 Agent 中继（ADR-0035）。
- OQ-035（decided，见 README §5）：运维访问日志 P0、默认开启、`sampleRatio: 1.0`（Envoy 输出）。
- OQ-047（decided，0.6.2："接受"）：每 Shard 一套 Gateway 的运维代价；是否允许一个 Gateway 部署服务多个 Shard。
- OQ-072：最长连接时长 24 h 已由所有者裁决；会话守卫随 MS-01（ADR-0029，待确认范围变化）。OQ-073（decided，0.6.3）：path 模式不提供浏览器隔离，作为已知限制、无确认门槛。OQ-075：会话守卫在 Supervisor（作者结论，待确认）。OQ-076：非 owner 的 SSH 访问（SSH 用户证书）。OQ-079：随 tunnel 模式删除而作废（0.6.1，ADR-0031）。
