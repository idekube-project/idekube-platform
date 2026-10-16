# 数据流与关键时序

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 关键流程数据流 |
| 状态 | Draft |
| 版本 | 0.3.8 |
| 最后更新 | 2026-10-17 |
| 上游依赖 | [architecture.md](architecture.md), [../02-domain/state-machines.md](../02-domain/state-machines.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 每个时序图对应一个用例；消息名与 04-subsystems 中的接口定义一致。
> 0.3.8 变更：§1 控制台会话 cookie 为 host-only 的 `__Host-` cookie（REL-049，ADR-0021），自动关联与停用经邮件通知、停用在授予事务内（PR-038、ARCH-057）；§3 Gateway 转发前剥离平台 cookie 与凭据头（REL-049）；§6 归档的前提、T13 先写意图再删卷与重试上限（REL-053）；§11 未送达只记投递记录、Notifier 的游标与去重（PR-042、REL-052）；新增 §12 Shard 排空由租约持有者的计时器推进（ARCH-053）。
> 0.3.7 变更：§1 增加授予平台角色时停用经邮箱自动关联的 Identity（REL-048）；§3 删除"cookie 作用域可防止工作空间之间泄漏"的过度宣称，如实写明当前没有工作空间之间的浏览器隔离（REL-040）；§6 归档拆为"写期望（`desiredState=ARCHIVED`）→ 协调器推进 `ARCHIVING`"（用户裁决"管理操作只写期望状态"，ARCH-045）；新增 §11 强制退役与通知（ARCH-045、PR-029、ARCH-044）。
> 0.3.6 变更：全部时序图的参与者统一为小写组件名（ARCH-039）；§1 增加 linkByEmail 守卫（REL-034）、组声明缺失与映射移除安全阀（REL-021）、IdP 重新启用后自动解封（OQ-029）；§2 删除 0.3.1 之前残留的 `supervisorToken`（ARCH-019），绑定 Shard 与写入 Volume 在同一事务（ARCH-028）；§3 增加工作空间访问 token 的 `scope`（PR-017）；§4 改为经单一命令入口写期望状态、由 reconcile 推进 `STOPPING`（ARCH-023）；§5 改为续约与获取两条语句（REL-005）；§6 改为辅助实例主动连接 Agent 并经预签名 URL 上传（ARCH-021 一致性清理，协议细节待 OQ-055）；§9 增加映射移除安全阀与自动解封。
> 0.3.5 变更：§1~§3 时序图的参与者改用不带前缀的组件名（`server`、`controller`、`gateway`、`agent`），不再使用不存在的二进制名（ADR-0019）；流程与消息不变。
> 0.3.3 变更：登录时与目录同步的映射步骤扩展到附加角色与平台角色绑定；补充授权判定要点；目录同步停用遵守"最后一个平台管理员"守卫（ADR-0017）。

## 1. 登录（OIDC，UC-002）

```mermaid
sequenceDiagram
  autonumber
  actor U as 用户浏览器
  participant S as server (iam)
  participant IdP as 企业 OIDC IdP
  participant DB as PostgreSQL

  U->>S: GET /auth/login/{providerId}
  S->>S: 生成 state, nonce, PKCE verifier；写短期 login_attempt（DB 或签名 cookie）
  S-->>U: 302 到 IdP /authorize?...state&nonce&code_challenge
  U->>IdP: 认证
  IdP-->>U: 302 /auth/callback/{providerId}?code&state
  U->>S: GET /auth/callback/{providerId}?code&state
  S->>S: 校验 state；取 verifier
  S->>IdP: POST /token (code, code_verifier)
  IdP-->>S: id_token, access_token
  S->>S: 验签 id_token (JWKS 缓存)，校验 nonce/aud/exp，提取 sub/email/groups
  S->>DB: BEGIN； SELECT identity WHERE (provider_id, subject)
  alt Identity 存在
    DB-->>S: identity → user
  else 不存在、email 匹配已有用户，且 email_verified ∧ linkByEmail ∧ emailAuthoritative ∧ 该用户无任何平台角色绑定
    S->>DB: INSERT identity(user_id=existing, link_method=AUTO_EMAIL)；告警级审计 auth.identity.linked{auto: true}；outbox iam.identity.linked{linkMethod: AUTO_EMAIL}（Notifier 据此经邮件通知该用户，FR-OBS-010）
  else 不存在、email 匹配已有用户，但上述条件不满足
    S-->>U: 403 IAM_LINK_REQUIRES_MANUAL（不自动关联，也不新建用户；审计 auth.login.denied）
  else 不存在，允许注册
    S->>DB: INSERT user, identity, personal team, membership(owner)
  else 不允许
    S-->>U: 403 IAM_SIGNUP_NOT_ALLOWED (审计 auth.login.denied)
  end
  alt User 为 SUSPENDED 且 suspensionSource = IDP_DEPROVISIONED（本次经该 IdP 认证成功）
    S->>DB: identity.status=ACTIVE；user.status=ACTIVE（System 自动解封，审计 user.unsuspended{reason: IdpReenabled}）
  else User 为 SUSPENDED（MANUAL）/ DEACTIVATED
    S-->>U: 403 IAM_USER_SUSPENDED / IAM_USER_DEACTIVATED (审计 auth.login.denied)
  end
  S->>DB: 更新 identity 属性与组快照（status=ACTIVE, last_synced_at）
  S->>DB: 应用本 IdP 的 groupMappings → 仅 upsert/delete membership(source=IDP_MAPPING, source_provider_id=本 IdP)；MANUAL 与其他 IdP 的行跳过并记冲突；附加角色绑定与平台角色绑定（allowPlatformRoles 开启时）按本 IdP 差集增删；IdP 未返回组声明（groups_present=false）时只增不删；登录时移除在窗口内超过 loginRemovalLimit 时暂停移除并告警（INV-TEN-018）；因映射移除而删除成员身份时 DELETE 策略按 STOP 执行
  S->>DB: INSERT session(refresh_hash, expires) ； INSERT audit outbox(auth.login.success)； COMMIT
  S-->>U: Set-Cookie: __Host-idk_session=<签名 JWT access(15m)> ； __Host-idk_refresh=<opaque>（host-only：不设 Domain；HttpOnly, Secure, Path=/, SameSite=Lax；ADR-0021）
  S-->>U: 302 /
```

要点：
- access JWT 由 server 用 KeyProvider 管理的签名密钥签发；Gateway 通过 `GET /.well-known/jwks.json` 缓存公钥，可离线验签（NFR-AVL-002）。
- 会话寿命：若该 IdP 配置了 `sessionMaxAge`（无目录同步能力时默认 24 h [Assumption，A-012]），refresh 的绝对过期取其与全局 `refreshAbsoluteTTL` 的较小者（FR-IAM-014）。
- 授权（ADR-0017）：每个 API 请求由中间件按 RPC 注解的权限判定——TEAM 类权限看"有效基础角色 ∪ 未阻断的附加角色 ∪ 平台角色中的 TEAM 类权限"，PLATFORM 类权限看平台角色并集，IMPLICIT 类（`self.manage`、`catalog.read`）对每个 `ACTIVE` 用户成立，`platform-admin` 直接允许但仍受资源门 `allowAdminAccess` 约束（ADR-0017 补充 0.3.6 §D）；结果按 `(userId, teamId)` 缓存 60 s；授权相关事件（闭集，ADR-0017 补充 0.3.6 §C）使缓存失效，并按粒度写工作空间访问令牌撤销（`USER`/`USER_TEAM`/`TEAM`/`WORKSPACE`，带 `issuedBefore`）。
- IdP 映射配置的写入（`CreateIdentityProvider`/`UpdateIdentityProvider`）按映射可能产生的角色执行授予上界校验；信任锚类权限（`idp.manage` 等）不可委派（ADR-0017 补充 0.3.6 §A）。
- 自动关联的 Identity 记 `linkMethod = AUTO_EMAIL`；此后该用户被授予任何平台角色绑定（`GrantPlatformRole` 或映射同步产生）时，tenancy 在授予绑定的同一事务中调用 iam 的 `IdentityLinkGuard.DisableAutoLinked`：这类 Identity 置 `DISABLED`（reason `RelinkRequired`）、经它建立的会话置为已撤销并写撤销条目；提交后 Notifier 经邮件通知用户，用户以其他身份登录后手动重新关联（0.3.7，REL-048；0.3.8 由事件消费改为授予事务内的向下调用，ARCH-057）。
- 撤销：Session 行 `revoked_at`；Gateway 经 `GatewayService.WatchRevocations` 接收撤销增量，对新请求与新连接 ≤ 60 s 生效（FR-IAM-008）；已建立连接的撤销待 Gateway 重审（OQ-054 第 1 项）。

## 2. 创建并启动工作空间（UC-005，核心）

```mermaid
sequenceDiagram
  autonumber
  actor U as 用户（控制台/CLI）
  participant S as server
  participant DB as PostgreSQL
  participant C as controller (持有所选 Shard 的 shard_leases)
  participant A as agent (该 Shard 的活跃 Agent，K8s Provider)
  participant K as Kubernetes API
  participant SUP as supervisor
  participant SCM as GitHub

  U->>S: POST /api/v1/workspaces {teamId, source: {repositoryUrl}, classId?, ideId?} (Idempotency-Key)
  S->>S: 认证 → 授权 workspace.create(teamId)
  S->>SCM: ParseContextURL / GetRepository (用用户 SCMAuthorization)
  SCM-->>S: {repo, ref, refType}
  S->>DB: BEGIN； SELECT team FOR UPDATE； 计数检查配额
  alt 超限
    S-->>U: 409 QUOTA_EXCEEDED{field}
  end
  S->>DB: INSERT workspace(phase=PENDING, desired=RUNNING, generation=1)； outbox(workspace.created, audit)； COMMIT
  S-->>U: 201 {workspaceId, phase: PENDING}
  U->>S: GET /api/v1/workspaces/{id}/events (SSE)
  DB-->>C: NOTIFY workspace_changed(id)
  C->>DB: 读取 workspace；Scheduler（global 持有者）选择 (Cluster, Shard) 对：Shard ACTIVE 且 Agent CONNECTED（FR-RT-004, FR-NET-011）
  C->>DB: 同一事务：INSERT volume(CREATING)； UPDATE workspace(lastClusterId, shardId, volumeId)（ARCH-028；此后由该 Shard 的租约持有者协调）
  C->>A: CreateVolume{volumeId, sizeGiB, teamId, shardId}（经该 Shard 的 Agent 流，Command 带 epoch）
  A->>K: 在 Shard namespace 内创建 PVC（带 cluster/shard/volume 标签；namespace 由部署方预建，Agent 不创建）
  A-->>C: VolumeEvent{READY}
  C->>DB: UPDATE volume READY； INSERT instance(PENDING, shardId)； UPDATE workspace(phase=PROVISIONING, currentInstanceId)（附加租约 epoch 条件）； outbox
  C->>A: CreateInstance{instanceId, image, class, volumeId, isolation, plainEnv(非机密), supervisor{agentEndpoint, agentCaBundle(公开)}}（不含任何 token；supervisor 镜像由 Agent 依自身版本推导）
  A->>K: 校验 PVC 的 team-id 与请求一致（INV-RT-011）→ 在 Shard namespace 内创建 Pod(initContainer 注入 supervisor； workspace 容器； PVC 挂载； 所有权标签)；镜像拉取 Secret idk-pull-<instanceId>（唯一允许的工作空间 Secret，NFR-SEC-010）
  K-->>A: Pod Running
  SUP->>A: SupervisorService.Register{instanceId, identityProof=投射 ServiceAccount token}（Supervisor 先校验 Agent 的 TLS 证书）
  A->>K: TokenReview{token, audiences=[idekube-agent]} → pod-name / pod-uid 与该实例 Pod 核对，且 Pod 位于本 Shard namespace、标签一致（VerifyInstancePeer，ADR-0016/0018）
  A-->>C: InstanceEvent{instanceId, phase=RUNNING, supervisorEndpoint}
  C->>DB: UPDATE instance RUNNING； workspace(phase=INITIALIZING)； outbox
  C->>A: 下发 InstanceSpec{resolvedConfig, gitCredentialToken(短期), secrets, ide(LaunchSpec，由 server 解析), instanceToken, workspaceToken}（仅经 TLS 流，Agent 与 Supervisor 只在内存持有；实例 token 的签发与轮换机制待 OQ-054）
  A->>SUP: Configure{spec}
  SUP->>SCM: git clone (credential helper → 短期 token)
  SUP->>SUP: 解析 .idekube.yaml；执行 init tasks；启动 IDE
  SUP->>A: Status{contentReady, ideReady, ports}
  A-->>C: InstanceEvent{ideReady=true}
  C->>DB: UPDATE workspace(phase=RUNNING, observedGeneration=1)； INSERT usage(start)； outbox(workspace.phase.changed, route.upsert{shardId})
  DB-->>S: NOTIFY
  S-->>U: SSE event {phase: RUNNING, ideUrl}
```

要点：
- 配额检查与 INSERT 在同一事务，Team 行锁保证 INV-TEN-007。
- Provider 调用全部在事务外；controller 崩溃后重启从 `phase=PENDING/PROVISIONING` 与 Agent 的对账继续（NFR-OPS-006）。
- 机密（secret 环境变量、git token、实例 token）**不写入任何 K8s Secret、Pod spec、`CreateInstance` 请求，也不落盘**：controller 从 DB 解密后经 TLS 流下发给 Agent，由 Agent 在 Supervisor `Register` 后经本地 gRPC 下发，只存在于 Agent 与 Supervisor 的内存中，再由 Supervisor 注入其启动的进程环境（NFR-SEC-010）。唯一例外是镜像拉取凭据（kubelet 必须读取 Secret），以 `ownerReferences` 指向 Pod 的 `idk-pull-<instanceId>` 存在，见 runtime spec §5.2。

## 3. 访问工作空间 IDE（UC-005 步骤 7）

```mermaid
sequenceDiagram
  autonumber
  actor B as 浏览器
  participant GW as gateway (该工作空间所绑定 Shard 的 Gateway)
  participant S as server
  participant SUP as supervisor (实例)

  B->>GW: GET https://{wsId}.{shardDomain}/
  GW->>GW: 查本地路由表(wsId，仅含本 Shard 路由) → {clusterId, endpoint, mode, ports}
  alt 无 idk_ws cookie
    GW-->>B: 302 https://console.example.com/auth/workspace-access?ws={wsId}&redirect=...
    B->>S: GET /auth/workspace-access (携带控制台会话 cookie)
    S->>S: 认证；授权：workspace.access(own) 或 workspace.access.any(+allowAdminAccess) → scope=full；否则 workspace.port.access.team → scope=team-ports；否则 403；校验 redirect 主机 = 该工作空间 Shard 的主机
    S->>S: 审计 workspace.access.token_issued{scope}（同事务 outbox）
    S-->>B: 302 https://{wsId}.{shardDomain}/_idk/callback#token=<ws-token JWT(aud=wsId, scope, exp=24h)>
    B->>GW: GET /_idk/callback#token
    GW-->>B: Set-Cookie idk_ws=<token>； Domain={wsId}.{shardDomain}； 302 /
  end
  B->>GW: GET / (Cookie idk_ws)
  GW->>GW: 本地验签 JWT(JWKS 缓存)；检查 aud==wsId；检查撤销缓存（iat < issuedBefore 即拒）；授权：IDE/private 端口要求 scope=full ∧ (own ∨ any)，team 端口要求 tid==route.teamId
  GW->>GW: 访问授予写本地审计文件（去重窗口内首次；失败 → 503 AUDIT_UNAVAILABLE，不转发）
  alt direct 模式
    GW->>SUP: 反代 HTTP/WS → endpoint:supervisorPort (Header: X-IDK-User, X-IDK-Instance-Token)
  else tunnel 模式
    GW->>SUP: 通过 Agent 建立的反向隧道多路复用流
  end
  SUP->>SUP: 校验实例 token；转发到 IDE 进程
  SUP-->>GW: 响应 / WebSocket
  GW-->>B: 响应
  SUP->>SUP: 记录 lastActivity
```

要点：
- 工作空间访问 cookie 的 `Domain` 只限该工作空间的 host；控制台会话 cookie 是控制台主机的 host-only `__Host-` cookie，控制台主机与任何工作空间入口不重叠（写入与启动时校验），Gateway 转发到 Supervisor 之前剥离平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）与携带平台凭据的 `Authorization` 头，因此工作空间无法读取或携带控制台会话，也拿不到访问者的工作空间 token 或 PAT（NFR-SEC-009、ADR-0021，0.3.8，REL-049）。**这不构成工作空间之间的隔离**（0.3.7 更正，REL-040）：path 模式下所有工作空间同源，subdomain 模式下所有工作空间同站点，当前基线也没有 WebSocket 握手的 `Origin` 校验，一个工作空间中运行的代码可能在浏览器里以访问者身份向另一个工作空间发起请求。工作空间之间的浏览器隔离是 Gateway 必须支持、尚待设计的要求（FR-NET-013，OQ-054 第 5 项）。
- 端口访问 `https://{port}-{wsId}.{shardDomain}`：同样流程，**始终要求认证**（不存在匿名可见性，C-016）；Gateway 按 PortExposure.visibility（`private`/`team`）与 token 的 `scope` 授权（INV-IAM-007）：同 Team 的 member 拿到的是 `team-ports` token，只能访问 `team` 端口；auditor 与 `workspace-operator` 签发即被拒（ADR-0017 补充 0.3.6 §B）。
- Gateway → Supervisor 的最后一跳以实例 token 认证（`X-IDK-Instance-Token`，SSH 为 `IDEKUBE-GW` 握手）；实例 token 的签发者、存储、校验方式与轮换属于 Gateway 整体重审（OQ-054 第 2 项），本时序只表示当前基线。
- `phase=INITIALIZING` 时，已认证用户看到启动进度页，进度来自 Gateway 本地路由表（`/_idk/status`，同样需要该工作空间的访问凭据），不调用 server 的匿名端点。
- 控制面不可用：路由查找、验签与转发均不依赖 server；仅首次获取 cookie 需要 server；访问审计写入本地审计文件，恢复后补传（§7）。

## 4. 停止 / 自动休眠（UC-006, UC-007）

```mermaid
sequenceDiagram
  autonumber
  participant SUP as supervisor
  participant A as agent
  participant C as controller (该 Shard 的租约持有者)
  participant DB as PostgreSQL
  participant S as server
  participant GW as gateway
  participant K as Kubernetes

  loop 每 30s
    SUP->>A: Heartbeat{instanceId, lastActivityAt, ports}
    A->>C: 批量 InstanceHeartbeat
    C->>DB: UPDATE workspace.last_activity_at (批量, 节流)
  end
  C->>C: Timer: now - lastActivity > inactivityTimeout - 5m
  C->>A: Notify{instanceId, "将在 5 分钟后自动停止"}
  A->>SUP: Notify → IDE 弹窗
  C->>C: Timer 到期仍无活动
  C->>DB: WorkspaceCommands.Stop(actor=SYSTEM, reason=Inactivity)：UPDATE workspace SET desired=STOPPED, generation=generation+1 WHERE generation=:g；condition AutoStopped/Inactivity；outbox(audit)
  DB-->>C: NOTIFY workspace_changed
  C->>DB: reconcile (STOPPED, RUNNING)：UPDATE workspace SET phase=STOPPING WHERE phase=RUNNING AND generation=:g（附加租约 epoch 条件）；outbox(route.delete)
  DB-->>S: NOTIFY
  S->>GW: WatchRoutes 推送路由移除
  C->>A: StopInstance{instanceId, gracePeriod=30s}（Command 带 epoch）
  A->>K: 删除 Pod（terminationGracePeriodSeconds=30；禁止 gracePeriodSeconds=0 的强制删除）
  K->>SUP: SIGTERM
  SUP->>SUP: 通知 IDE 保存；停止任务；sync
  K-->>A: Pod 已删除
  A-->>C: InstanceEvent{STOPPED}
  C->>DB: UPDATE instance STOPPED, workspace(phase=STOPPED, stoppedAt)（附加租约 epoch 条件）； usage(end)； outbox
```

要点：
- 期望状态与观察状态从不在同一语句中写入：系统停止与用户停止一样经 `WorkspaceCommands` 写 `desiredState`（generation + 1，CAS），`phase` 只由 reconcile 推进（ARCH-023，ADR-0006 补充 0.3.6）。
- Pod 在优雅期后仍未消失（如节点分区）时，工作空间留在 `STOPPING` 并加 condition `StopUnconfirmed`，不判 `STOPPED`（state-machines §1.5，REL-025）。

## 5. Agent 注册、主备切换与断连重连（UC-003, UC-014；ADR-0018）

```mermaid
sequenceDiagram
  autonumber
  participant L as Shard 内本地 Lease（K8s）
  participant A1 as agent 副本 1
  participant A2 as agent 副本 2（备用）
  participant C1 as controller 副本 1
  participant C2 as controller 副本 2
  participant DB as PostgreSQL

  A1->>L: 获取 Lease idk-agent-leader → leader（term=t1）
  A2->>L: 获取失败 → 备用（不连控制面、readiness=false）
  A1->>C1: Register{shard 注册令牌, agentVersion, capabilities, localTerm=t1}
  C1->>DB: 校验令牌（按 Shard）；INSERT service_identity(AGENT, subjectRef=shardId)
  C1-->>A1: {agentCredential, shardId, ShardConfig}
  A1->>A1: 以 create-only 写入 Secret idk-agent-credential（A2 只读）
  A1->>C1: Connect + Hello{shardId, agentInstanceId, localTerm, lastKnownEpoch, providerScope, clusterFingerprint}
  C1->>DB: 获取语句：epoch = GREATEST(epoch, lastKnownEpoch)+1，agent=A1, holder=C1（ADR-0018 补充 0.3.6 §1）；校验作用域与 Provider 类型（不一致 → ConfigDrift）
  C1->>C1: 启动该 Shard 的 Resync 与 reconcile loop；命令带 epoch
  loop 每 controllerRenewInterval，且 agentLivenessTimeout 内收到过 A1 的心跳或 ping 应答
    C1->>DB: 续约语句（不改 epoch；0 行即失去租约，TTL − margin 内关闭流）
  end
  Note over A1,C1: 情形一：C1 崩溃
  A1->>A1: 指数退避重连（最大 30s），仍为本地 leader，继续中继 Supervisor
  A1->>C2: Connect + Hello（同一 agentInstanceId）
  C2->>DB: 获取语句条件 (b)：同一 Agent 且原持有者已停止续约（renewed_at 过期）→ holder=C2, epoch+1，Supervisor 不迁移
  C2->>A1: Resync（ListInstances/ListVolumes，限本 Shard）
  C2->>DB: 对账（INV-RT-010）；清除 AgentUnreachable 条件
  Note over A1,A2: 情形二：A1 进程崩溃或失去 Lease
  A1->>A1: 失去 leadership → 停止变更调用 → 以 NOT_PRIMARY 关闭 Supervisor 流与隧道 → 退出
  A2->>L: 获取 Lease → leader（term=t2）
  A2->>C2: Connect + Hello{localTerm=t2}
  C2->>DB: 获取语句条件 (c)（local_term = Lease.leaseTransitions 更高）→ agent=A2, epoch+1；关闭 A1 的残留流
  C2->>A2: Resync；之后 A1 的迟到消息因 epoch 过低被丢弃
  Note over A1,DB: 若 > 60s 该 Shard 无持有者，派生连通性为 UNREACHABLE：工作空间加 AgentUnreachable，计时器按 state-machines §1.4 处理；其他 Shard 不受影响
```

要点：
- 只有本地 leader 连控制面、受理 Supervisor、建立隧道；旧主只与控制面分区时仍是唯一 leader，不会出现双 ready（INV-RT-009）。
- 控制面滚动升级只换 holder，不触发 Agent 切换（NFR-AVL-008）：controller 收到 SIGTERM 后先关闭其持有的流，再把租约 `expires_at` 置为当前时间，Agent 重连到其他副本后立即获取。
- 备用关闭时单个 Agent 也运行本地选主，滚动更新期间新旧 Pod 不会同时服务（ADR-0018 补充 0.3.6 §1）。
- `Hello.last_known_epoch` 大于 DB 中的 epoch 时告警 `runtime.shard.epoch_regression`（DB 回退迹象，INV-RT-012）。
- 时序预算与参数见 ADR-0018 §5、runtime spec §6。

## 6. 归档与恢复（UC-020）

```mermaid
sequenceDiagram
  autonumber
  participant C as controller (该 Shard 的租约持有者)
  participant DB as PostgreSQL
  participant A as agent
  participant K as Kubernetes
  participant H as supervisor snapshot (辅助实例)
  participant S3 as SnapshotStore

  C->>DB: Timer：扫描 STOPPED 且 max(stoppedAt, archiveTimerResetAt) < now − archiveAfterStoppedDays 且 !pinned 且无 ArchiveFailed(RetryExhausted)（Shard 排空时见 §12）
  C->>DB: WorkspaceCommands.Archive(actor=SYSTEM, reason)：守卫 phase=STOPPED 且 Provider 有快照能力、Cluster 配置了 SnapshotStore（否则只加 ArchiveUnavailable，不写期望）；UPDATE workspace SET desired=ARCHIVED, generation=generation+1, conditions+=ArchivePending WHERE generation=:g AND phase=STOPPED；outbox(audit)（只写期望状态）
  DB-->>C: NOTIFY workspace_changed
  C->>DB: reconcile (ARCHIVED, STOPPED)：同一事务 INSERT snapshot(kind=ARCHIVE, CREATING)；UPDATE workspace SET phase=ARCHIVING WHERE phase=STOPPED AND generation=:g（附加租约 epoch 条件）
  C->>A: ExecSnapshot{snapshotId, volumeId, storeRef, objectKey, shardId}
  A->>K: 创建辅助 Job idk-snap-<snapshotId>（运行 idekube-supervisor snapshot，挂载 PVC，带所有权标签）
  H->>A: Register{snapshotId, identityProof}（辅助实例主动连接 Agent，与 Supervisor 相同，ADR-0016）
  A->>A: VerifyInstancePeer(subject=snapshotId)
  A->>H: 推送短期预签名分片 URL（仅内存）
  H->>S3: tar+zstd 分片上传；计算 checksum
  H-->>A: 进度 / 完成{sizeBytes, checksum}
  A-->>C: SnapshotEvent{READY, sizeBytes, checksum}
  C->>DB: UPDATE snapshot READY；同一事务 UPDATE volume SET status=DELETING（先写意图，phase 仍为 ARCHIVING，附加租约条件）
  C->>A: DeleteVolume{volumeId}（幂等键 volumeId）
  A->>K: 删除 PVC
  A-->>C: VolumeEvent{DELETED}
  C->>DB: UPDATE workspace(phase=ARCHIVED, volumeId=null, shardId=null, archivedAt, ArchivePending 清除)（附加租约条件；0 行则重读重新推导：归档快照 READY 且卷已 DELETING/DELETED ⇒ 仍为 ARCHIVED）
  Note over C,S3: 恢复：start → RESTORING → 选 (Cluster, Shard)，同一事务写 shardId 与 Volume → CreateVolume → RestoreVolume{snapshotRef} → 辅助实例 Register 后下载解包 → PROVISIONING
```

要点：
- 打包上传由辅助实例（或 RUNNING 时由 Supervisor）执行，Agent 只编排并推送预签名 URL，不读取文件内容（system-context §3 TB2→TB3）；Store 不支持预签名时数据流经 Agent 中转。
- 辅助实例的注册主体、下行快照任务、预签名分片与上行进度的消息定义属于 Supervisor 身份复核（OQ-055 第 1 项）；本时序只确定连接方向与职责分工。
- 归档失败（T14）按退避重试，次数达到上限后期望清回 `STOPPED` 并告警；用户的 `stop` 或固定取消待定归档（0.3.8，PR-039、REL-053）。
- 期望状态与观察状态分开写（0.3.7，ARCH-045）：计时器与排空只经 `WorkspaceCommands.Archive` 写 `desiredState=ARCHIVED`；Snapshot 记录与 `phase=ARCHIVING` 由协调器在同一次写回中写入，写回成功后才发出 `ExecSnapshot`（副作用之前先以 CAS 写入幂等键，state-machines §1.4）。

## 7. 审计事件持久化与投递（ADR-0014）

```mermaid
sequenceDiagram
  autonumber
  participant S as server/controller（任一写事务）
  participant L0S as 本地审计文件（server/controller）
  participant DB as PostgreSQL
  participant D as Audit Dispatcher (controller, global_lease 持有者)
  participant SINK as 外部 AuditSink 插件
  participant GW as gateway
  participant L0G as 本地审计文件（gateway）

  S->>DB: BEGIN； 业务写； INSERT audit_outbox(event{id=ULID})； COMMIT
  Note over S,DB: outbox 是 DB 写路径的强制层：插入失败 → 事务失败、请求失败（fail-closed）
  S->>L0S: 提交后追加 JSONL（冗余副本；失败计指标，连续失败 → /readyz 失败）
  DB-->>D: NOTIFY audit_outbox
  D->>DB: SELECT ... FOR UPDATE SKIP LOCKED LIMIT 100
  D->>DB: INSERT INTO audit_events ... ON CONFLICT (id) DO NOTHING (持久审计表, 追加写)
  D->>SINK: Deliver(batch)（各 Sink 独立游标）
  alt 成功
    D->>DB: 推进该 Sink 游标 / delivered_at
  else 失败
    D->>DB: UPDATE attempts+1, next_attempt_at (退避)
  end
  GW->>L0G: 访问授予/拒绝在放行前追加（强制层；失败 → 拒绝访问 503 AUDIT_UNAVAILABLE）
  loop 控制面可达时
    GW->>S: GatewayService.ReportAuditEvents(batch from 游标)
    S->>DB: INSERT audit_outbox / audit_events ON CONFLICT (id) DO NOTHING
    S-->>GW: ack(lastId)
    GW->>L0G: 游标落盘
  end
```

要点：
- 事件 `id` 由生产者生成，L1 与外部 Sink 均可据此去重；L0 → L1、L1 → L2 均为 at-least-once。
- 控制面不可用期间 Gateway 事件累积在本地审计文件，恢复后按序补传；未补传的文件不被轮转或总量上限清理，未补传数据达到总量上限即 fail-closed（ADR-0014 补充 0.3.6）。
- 平台侧运维子命令（`idekube-platform migrate up`、`admin keys rotate`）在生效前写 L0，DB 可用时同时写 L1，actor 为 `OPERATOR`（FR-ADM-008）。

## 8. 数据分类与流向

| 数据 | 产生 | 存储 | 传输路径 | 敏感级 |
|---|---|---|---|---|
| 用户身份与会话 | server | PostgreSQL（哈希/加密） | 浏览器 ↔ server | 高 |
| OAuth / SCM token | server | PostgreSQL（加密） | server → controller → Agent → Supervisor（短期派生 token） | 高 |
| 工作空间元数据/状态 | server/controller | PostgreSQL | DB ↔ server/controller；SSE 到客户端 | 中 |
| 工作空间文件内容 | 用户 | 持久卷（集群内）；快照（对象存储） | Agent/辅助 Pod ↔ 对象存储 | 高（不经控制面） |
| IDE 流量 | 用户 | 不存储 | 浏览器 ↔ Gateway ↔ Supervisor | 高（不记录内容） |
| 审计事件 | 所有写路径与 Gateway 访问 | 本地审计文件（各控制面进程）+ PostgreSQL 追加表 + 外部 Sink | outbox → Dispatcher → Sink；Gateway 本地文件 → 补传 → outbox | 中（脱敏；本地文件 0600） |
| 指标/日志 | 所有组件 | 外部系统 | Prometheus 拉取 / stdout | 低（脱敏） |

## 9. IdP 目录同步（UC-023，ADR-0013）

```mermaid
sequenceDiagram
  autonumber
  participant C as controller (global_lease 持有者)
  participant IDP as identity.provider.v1 插件 (如 LDAP)
  participant DB as PostgreSQL
  participant T as tenancy MappingSyncer

  C->>DB: INSERT idp_sync_runs(providerId, RUNNING)
  C->>IDP: ListDirectory()（流式，插件内部分页）
  alt 拉取失败或不完整
    C->>DB: UPDATE idp_sync_runs(FAILED)；不做任何停用；告警
  else 完整成功
    loop 每个已关联 Identity（按批，每用户一个短事务）
      C->>DB: BEGIN； 更新 identity 属性/组快照；若用户 suspensionSource=IDP_DEPROVISIONED 且目录显示已启用 → 自动解封（OQ-029）
      C->>T: SyncMappedMemberships(tx, userId, providerId, groups, groupsPresent, 映射配置, removalAllowed)
      C->>DB: 审计 outbox； COMMIT
    end
    Note over C,T: 先计算全部用户拟移除的映射行；比例 > maxMappingRemovalRatio → removalAllowed=false，运行记 MAPPING_REMOVAL_HELD 并告警（INV-TEN-018）
    C->>C: 计算拟停用集合 = 已关联但目录中缺失或 disabled
    alt 比例 > maxDeprovisionRatio
      C->>DB: idp_sync_runs(DEPROVISION_HELD)；告警，等待持有 idp.sync 者确认
    else
      loop 每个拟停用 Identity
        C->>DB: BEGIN； identity.status=DISABLED； 若用户无 ACTIVE Identity → EnsureNotLastPlatformAdmin 通过则 user SUSPENDED(IdpDeprovisioned) + revocations，否则跳过并告警； outbox(iam.user.status.changed)； COMMIT
      end
    end
    C->>DB: UPDATE idp_sync_runs(SUCCEEDED, 计数)； 审计 idp.sync.completed
  end
```

## 10. 孤儿卷 GC（FR-STO-008，SM-OrphanVolume）

```mermaid
sequenceDiagram
  autonumber
  participant C as controller (该 Shard 租约持有者)
  participant A as agent
  participant DB as PostgreSQL
  participant S3 as SnapshotStore

  C->>A: Resync / 周期 ListVolumes（限本 Shard 作用域与 shard-id）
  A-->>C: 本 Shard 全部带管理标记的卷
  C->>DB: 与 volumes 比对 → 孤儿集合；按卷 ID 与 DB 卷 ID 高水位分类
  C->>DB: UPSERT orphan_volumes（UNKNOWN_NEW/CONFLICT → RETAINED + 高优先级告警；其余 → DETECTED）；审计
  loop 每 GC 周期：eligibleAt 已到的 DETECTED（该 Shard 的 Agent CONNECTED、未触发按 Shard 的批量阈值、GC 未暂停）
    C->>A: 复核 ListVolumes / 挂载状态
    C->>DB: 复核 volumes 无对应记录；状态 → DELETING
    opt snapshotBeforeDelete 且 Cluster 有 SnapshotStore
      C->>A: ExecSnapshot{volume, target=orphans/<clusterId>/<orphanId>.tar.zst}
      A->>S3: 打包上传
      A-->>C: 完成（checksum）
    end
    C->>A: DeleteVolume{providerVolumeRef}（幂等）
    A-->>C: 已删除
    C->>DB: 状态 → DELETED；审计 storage.orphan_volume.deleted{classification, preservedObjectKey}
  end
```

## 11. Cluster 强制退役与通知（FR-RT-016，SMR-09，0.3.7）

```mermaid
sequenceDiagram
  autonumber
  actor PA as 平台管理员
  participant S as server（runtime ClusterService）
  participant DB as PostgreSQL
  participant C as controller（global_lease 持有者）
  participant N as Notifier（observability 服务部分，global_lease 持有者）
  participant M as 邮件服务器（SMTP）

  PA->>S: ForceDecommissionCluster{clusterId, confirm_data_loss=true}
  S->>DB: BEGIN；校验全部非 DECOMMISSIONED Shard 的 Agent 连续失联 > forceDecommissionAfter
  loop 每个 Shard
    S->>DB: db.ShardLeaseStore.Invalidate(tx, shardId)：以 FOR UPDATE 锁住该 Shard 的租约行并确认无有效持有者，置失效（holder_id=NULL, expires_at=now(), epoch+1）（0.3.8 起语句归 internal/core/db，ARCH-054）
    S->>DB: UPDATE shards SET status=DECOMMISSIONED, forced_decommission_reason=ClusterLost；吊销 Gateway/Agent 凭据
    S->>DB: ShardLossHandler.ApplyShardLoss(tx, shardId, ClusterLost) → 经 WorkspaceCommands 写各工作空间的 desiredState（不写 phase）
  end
  S->>DB: UPDATE clusters SET status=DECOMMISSIONED；outbox(audit cluster.force_decommissioned)；COMMIT
  S-->>PA: 200 {cluster: DECOMMISSIONED}
  DB-->>C: NOTIFY workspace_changed
  loop 每个绑定已退役 Shard 的工作空间（协调所有权归 global_lease 持有者）
    C->>DB: reconcile T24：同一事务 UPDATE workspace(phase=FAILED(ClusterLost) | DELETED | ARCHIVED | 重新调度, volumeId=null, shardId=null, currentInstanceId=null) WHERE generation=:g AND phase=:p AND EXISTS(global_lease 持有者条件)；VolumeRegistry.MarkLost（CREATING→FAILED，READY/DELETING→DELETED）；outbox(workspace.phase.changed, route.delete)
  end
  DB-->>N: NOTIFY outbox
  N->>DB: 从自己的消费游标读取 outbox；按内置规则匹配 workspace.phase.changed{to=FAILED, reason=ClusterLost}；解析 owner 的已验证邮箱；INSERT notification_deliveries(event_id, recipient, channel) ON CONFLICT DO NOTHING（去重）
  N->>M: 发送通知邮件（强制 TLS；原因、下一步操作、可用恢复来源；不含机密）
  N->>DB: 投递记录置 SENT / FAILED{reason}；推进消费游标
```

要点：
- 管理 RPC 只写 Shard/Cluster 的管理生命周期与工作空间的期望状态；`phase` 只由协调器写（用户裁决"管理操作只写期望状态"，ARCH-045）。锁住租约行并置失效、在同一事务吊销凭据，保证 Agent 无法在 RPC 与协调之间重新取得租约，原持有者若仍在写回也会因租约条件影响 0 行。
- 绑定已 `DECOMMISSIONED` Shard 的工作空间由 `global_lease` 持有者协调，写回条件为 `holder = :me AND expires_at > now()`（ADR-0018 补充 0.3.7 §1）。RPC 返回到 T24 全部完成之间的窗口受 INV-WS-014 的有界例外约束。
- 邮件只发往 owner 本人的已验证邮箱；没有已验证邮箱时投递记录为 `FAILED`、reason `NO_VERIFIED_EMAIL`（投递记录不是审计事件，PR-042）。Notifier 是 outbox 的独立消费者：游标持久化，`global_lease` 易主后新持有者从游标续传，`notification_deliveries` 的唯一约束防止重复；Notifier 在独立的有界工作池中运行，SMTP 变慢不影响 T24 的推进（0.3.8，REL-052）。无论邮件是否送达，owner 都能在控制台的工作空间详情中看到 `FAILED(ClusterLost)` 与恢复选项（`start` 必须带恢复来源；MS-01 只有空卷）。
- IDE 内通知不经此路径：Notifier 把 IDE 内通知交给 workspace 的投递队列，由该工作空间所绑定 Shard 的租约持有者经 `ProviderClient.SendToSupervisor` 投递（ADR-0020 补充 0.3.7）。

## 12. Shard 排空（FR-RT-015、FR-WS-023，0.3.8）

```mermaid
sequenceDiagram
  autonumber
  actor PA as 平台管理员
  participant S as server（runtime ClusterService）
  participant DB as PostgreSQL
  participant C as controller（该 Shard 的租约持有者）
  participant A as agent
  participant N as Notifier（global_lease 持有者）

  PA->>S: DrainShard{shardId, notice_period?, pinned_notice_period?}
  S->>DB: UPDATE shards SET status=DRAINING, drain_started_at=now(), drain_notice_period, drain_pinned_notice_period；outbox(audit shard.drained, runtime.shard.status.changed)（不写任何工作空间）
  S-->>PA: 200 {shard: DRAINING}
  DB-->>C: NOTIFY
  loop 计时器周期（每个绑定该 Shard 的工作空间）
    alt 运行中且尚未通知
      C->>A: SendToSupervisor(Notify{倒计时 notice_period})；记录通知时刻
    else 运行中且通知已满 notice_period
      C->>DB: WorkspaceCommands.Stop(SYSTEM, ShardDrain)（只写期望；phase 由 reconcile 推进）
    else 已停止且尚未通知
      C->>DB: outbox workspace.drain.notified{workspaceId, ownerUserId, archiveAt}
    else 已停止（非 pinned，或 pinned 且 now ≥ drain_started_at + pinned_notice_period）
      C->>DB: WorkspaceCommands.Archive(SYSTEM, ShardDrain)（受 T12 归档前提约束）
    end
  end
  DB-->>N: outbox workspace.drain.notified → 邮件通知 owner（FR-OBS-010）
```

要点：
- 排空 RPC 只写 Shard（Cluster 排空时为 Cluster 与其全部非 `DECOMMISSIONED` Shard）的管理生命周期与通知期，不写任何工作空间的期望状态；"先通知、通知期满后停止"由租约持有者的计时器保证（ARCH-053，ADR-0018 补充 0.3.8 §1）。
- 不具备归档前提的工作空间（`ArchiveUnavailable`）与归档失败者保留在该 Shard 上并告警，Shard 停留在 `DRAINING`。

