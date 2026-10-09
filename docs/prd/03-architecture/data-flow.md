# 数据流与关键时序

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 关键流程数据流 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [architecture.md](architecture.md), [../02-domain/state-machines.md](../02-domain/state-machines.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 每个时序图对应一个用例；消息名与 04-subsystems 中的接口定义一致。

## 1. 登录（OIDC，UC-002）

```mermaid
sequenceDiagram
  autonumber
  actor U as 用户浏览器
  participant S as idekube-server (iam)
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
  S->>DB: BEGIN; SELECT identity WHERE (provider_id, subject)
  alt Identity 存在
    DB-->>S: identity → user
  else 不存在且 linkByEmail 且 email 匹配已有用户
    S->>DB: INSERT identity(user_id=existing)
  else 不存在，允许注册
    S->>DB: INSERT user, identity, personal team, membership(owner)
  else 不允许
    S-->>U: 403 IAM_SIGNUP_NOT_ALLOWED (审计 auth.login.denied)
  end
  S->>DB: 应用 groupMappings → upsert/delete membership(source=IDP_MAPPING)
  S->>DB: INSERT session(refresh_hash, expires) ; INSERT audit outbox(auth.login.success); COMMIT
  S-->>U: Set-Cookie: idk_session=<签名 JWT access(15m)> ; idk_refresh=<opaque>（HttpOnly, Secure, SameSite=Lax, Domain=控制台域）
  S-->>U: 302 /
```

要点：
- access JWT 由 server 用 KeyProvider 管理的签名密钥签发；Gateway 通过 `GET /.well-known/jwks.json` 缓存公钥，可离线验签（NFR-AVL-002）。
- 撤销：Session 行 `revoked_at`；Gateway 定期（10 s）拉取撤销列表增量（`GatewayService.WatchRevocations`），access ≤ 15 min 保证最终失效 ≤ 60 s 的目标需配合撤销推送（FR-IAM-008）。

## 2. 创建并启动工作空间（UC-005，核心）

```mermaid
sequenceDiagram
  autonumber
  actor U as 用户（控制台/CLI）
  participant S as idekube-server
  participant DB as PostgreSQL
  participant C as idekube-controller (持有该 Cluster 租约)
  participant A as idekube-agent (K8s Provider)
  participant K as Kubernetes API
  participant SUP as Supervisor
  participant SCM as GitHub

  U->>S: POST /api/v1/workspaces {teamId, source: {repositoryUrl}, classId?, ideId?} (Idempotency-Key)
  S->>S: 认证 → 授权 workspace.create(teamId)
  S->>SCM: ParseContextURL / GetRepository (用用户 SCMAuthorization)
  SCM-->>S: {repo, ref, refType}
  S->>DB: BEGIN; SELECT team FOR UPDATE; 计数检查配额
  alt 超限
    S-->>U: 409 QUOTA_EXCEEDED{field}
  end
  S->>DB: INSERT workspace(phase=PENDING, desired=RUNNING, generation=1); outbox(workspace.created, audit); COMMIT
  S-->>U: 201 {workspaceId, phase: PENDING}
  U->>S: GET /api/v1/workspaces/{id}/events (SSE)
  DB-->>C: NOTIFY workspace_changed(id)
  C->>DB: 读取 workspace；Scheduler 选择 Cluster（过滤/打分）
  C->>DB: INSERT volume(CREATING); UPDATE workspace(lastClusterId)
  C->>A: CreateVolume{volumeId, sizeGiB, teamId}（经 Agent gRPC 流）
  A->>K: 创建 Namespace(per-team, 若无)/PVC
  A-->>C: VolumeEvent{READY}
  C->>DB: UPDATE volume READY; INSERT instance(PENDING); UPDATE workspace(phase=PROVISIONING, currentInstanceId); outbox
  C->>A: CreateInstance{instanceId, image, class, volumeId, isolation, env(非 secret 引用), supervisorToken, agentEndpoint}
  A->>K: 创建 Pod(initContainer 注入 supervisor; workspace 容器; PVC 挂载; NetworkPolicy; Secret for registry)
  K-->>A: Pod Running
  SUP->>A: SupervisorService.Register{instanceId, token}
  A-->>C: InstanceEvent{instanceId, phase=RUNNING, supervisorEndpoint}
  C->>DB: UPDATE instance RUNNING; workspace(phase=INITIALIZING); outbox
  C->>A: 下发 InstanceSpec{resolvedConfig, gitCredentialToken(短期), secrets, ide}
  A->>SUP: Configure{spec}
  SUP->>SCM: git clone (credential helper → 短期 token)
  SUP->>SUP: 解析 .idekube.yaml；执行 init tasks；启动 IDE
  SUP->>A: Status{contentReady, ideReady, ports}
  A-->>C: InstanceEvent{ideReady=true}
  C->>DB: UPDATE workspace(phase=RUNNING, observedGeneration=1); INSERT usage(start); outbox(workspace.phase.changed, route.upsert)
  DB-->>S: NOTIFY
  S-->>U: SSE event {phase: RUNNING, ideUrl}
```

要点：
- 配额检查与 INSERT 在同一事务，Team 行锁保证 INV-TEN-007。
- Provider 调用全部在事务外；controller 崩溃后重启从 `phase=PENDING/PROVISIONING` 与 Agent 的对账继续（NFR-OPS-006）。
- 机密（secret env、git token）**不经过 DB → Agent 的明文落盘**：controller 解密后经 TLS 流下发给 Agent，Agent 直接传给 Supervisor（K8s 中不写 Secret 对象，或写入短期 Secret 并在 Supervisor 读取后删除 [假设，待 K8s Provider 细化]）。

## 3. 访问工作空间 IDE（UC-005 步骤 7）

```mermaid
sequenceDiagram
  autonumber
  actor B as 浏览器
  participant GW as idekube-gateway
  participant S as idekube-server
  participant SUP as Supervisor (实例)

  B->>GW: GET https://{wsId}.ws.example.com/
  GW->>GW: 查本地路由表(wsId) → {clusterId, endpoint, mode, visibility(IDE=private)}
  alt 无 idk_ws cookie
    GW-->>B: 302 https://console.example.com/auth/workspace-access?ws={wsId}&redirect=...
    B->>S: GET /auth/workspace-access (携带控制台会话 cookie)
    S->>S: 认证；授权 workspace.access(wsId)
    S-->>B: 302 https://{wsId}.ws.example.com/_idk/callback#token=<ws-token JWT(aud=wsId, exp=24h)>
    B->>GW: GET /_idk/callback#token
    GW-->>B: Set-Cookie idk_ws=<token>; Domain={wsId}.ws.example.com; 302 /
  end
  B->>GW: GET / (Cookie idk_ws)
  GW->>GW: 本地验签 JWT(JWKS 缓存)；检查 aud==wsId；检查撤销缓存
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
- 工作空间 cookie 作用域仅限该工作空间子域（防止工作空间间以及工作空间→控制台的 cookie 泄漏，NFR-SEC-009）。
- 端口访问 `https://{port}-{wsId}.ws.example.com`：同样流程，但 Gateway 根据 PortExposure.visibility 决定是否要求认证（`public` 跳过），授权 `team` 时 ws-token 中携带 `teamId` 与角色快照。
- 控制面不可用：步骤 2/8 均不依赖 server；仅首次获取 cookie 需要 server。

## 4. 停止 / 自动休眠（UC-006, UC-007）

```mermaid
sequenceDiagram
  autonumber
  participant SUP as Supervisor
  participant A as Agent
  participant C as Controller
  participant DB as PostgreSQL
  participant GW as Gateway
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
  C->>DB: UPDATE workspace(desired=STOPPED, phase=STOPPING, condition AutoStopped/Inactivity); outbox(route.delete)
  C->>GW: (经 server 推送) 路由移除
  C->>A: StopInstance{instanceId, gracePeriod=30s}
  A->>K: 删除 Pod (terminationGracePeriodSeconds=30)
  K->>SUP: SIGTERM
  SUP->>SUP: 通知 IDE 保存；停止任务；sync
  K-->>A: Pod 已删除
  A-->>C: InstanceEvent{STOPPED}
  C->>DB: UPDATE instance STOPPED, workspace(phase=STOPPED, stoppedAt); usage(end); outbox
```

## 5. Agent 注册与断连重连（UC-003, UC-014）

```mermaid
sequenceDiagram
  autonumber
  participant A as Agent
  participant C1 as Controller 副本 1
  participant C2 as Controller 副本 2
  participant DB as PostgreSQL

  A->>C1: Register{registrationToken, agentVersion, capabilities}
  C1->>DB: 校验 token；UPDATE cluster(READY, capabilities); INSERT service_identity(agent)
  C1-->>A: {agentCredential, clusterId, protocolVersion}
  A->>C1: Connect (双向流) + 周期 Heartbeat{capacity}
  C1->>DB: acquire cluster_leases(clusterId, holder=C1, ttl=30s) 并续约
  C1->>C1: 启动该 Cluster 的 reconcile loop
  Note over A,C1: 连接中断（C1 崩溃）
  A->>A: 指数退避重连（最大 30s）
  A->>C2: Connect
  C2->>DB: 等待租约过期或 holder 不再续约 → acquire
  C2->>A: ListInstances / ListVolumes（全量）
  A-->>C2: 实际状态
  C2->>DB: 对账：差异标记（InstanceLost / 孤儿）；清除 ClusterUnreachable 条件；UPDATE cluster READY
  Note over A,DB: 若 > 60s 无任何副本持有租约，全局 leader 将 cluster 置 UNREACHABLE 并给工作空间添加条件
```

## 6. 归档与恢复（UC-020）

```mermaid
sequenceDiagram
  autonumber
  participant C as Controller
  participant DB as PostgreSQL
  participant A as Agent
  participant K as Kubernetes
  participant S3 as SnapshotStore

  C->>DB: 扫描 STOPPED 且 stoppedAt < now-14d 且 !pinned
  C->>DB: INSERT snapshot(kind=ARCHIVE, CREATING); UPDATE workspace(phase=ARCHIVING)
  C->>A: ExecSnapshot{snapshotId, volumeId, storeRef, objectKey}
  A->>K: 创建辅助 Job Pod 挂载 PVC
  A->>S3: tar+zstd 流式上传 (multipart)；计算 checksum
  A-->>C: SnapshotEvent{READY, sizeBytes, checksum}
  C->>DB: UPDATE snapshot READY
  C->>A: DeleteVolume{volumeId}
  A->>K: 删除 PVC
  A-->>C: VolumeEvent{DELETED}
  C->>DB: UPDATE workspace(phase=ARCHIVED, volumeId=null, archivedAt)
  Note over C,S3: 恢复：start → RESTORING → 选 Cluster → CreateVolume → RestoreVolume{snapshotRef} → 辅助 Pod 下载解包 → PROVISIONING
```

## 7. 审计事件投递

```mermaid
sequenceDiagram
  autonumber
  participant S as server/controller（任一写事务）
  participant DB as PostgreSQL
  participant D as Audit Dispatcher (controller leader)
  participant SINK as AuditSink 插件

  S->>DB: BEGIN; 业务写; INSERT audit_outbox(event); COMMIT
  DB-->>D: NOTIFY audit_outbox
  D->>DB: SELECT ... FOR UPDATE SKIP LOCKED LIMIT 100
  D->>SINK: Deliver(batch)
  alt 成功
    D->>DB: UPDATE delivered_at
  else 失败
    D->>DB: UPDATE attempts+1, next_attempt_at (退避)
  end
  D->>DB: INSERT INTO audit_events (持久审计表, 追加写)
```

## 8. 数据分类与流向

| 数据 | 产生 | 存储 | 传输路径 | 敏感级 |
|---|---|---|---|---|
| 用户身份与会话 | server | PostgreSQL（哈希/加密） | 浏览器 ↔ server | 高 |
| OAuth / SCM token | server | PostgreSQL（加密） | server → controller → Agent → Supervisor（短期派生 token） | 高 |
| 工作空间元数据/状态 | server/controller | PostgreSQL | DB ↔ server/controller；SSE 到客户端 | 中 |
| 工作空间文件内容 | 用户 | 持久卷（集群内）；快照（对象存储） | Agent/辅助 Pod ↔ 对象存储 | 高（不经控制面） |
| IDE 流量 | 用户 | 不存储 | 浏览器 ↔ Gateway ↔ Supervisor | 高（不记录内容） |
| 审计事件 | 所有写路径 | PostgreSQL 追加表 + 外部 Sink | outbox → Dispatcher → Sink | 中（脱敏） |
| 指标/日志 | 所有组件 | 外部系统 | Prometheus 拉取 / stdout | 低（脱敏） |
