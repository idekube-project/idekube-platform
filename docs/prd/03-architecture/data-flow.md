# 数据流与关键时序

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 关键流程数据流 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [architecture.md](architecture.md), [../02-domain/state-machines.md](../02-domain/state-machines.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 每个时序图对应一个用例；消息名与 04-subsystems 中的接口定义一致。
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
  else 不存在且 linkByEmail 且 email 匹配已有用户
    S->>DB: INSERT identity(user_id=existing)
  else 不存在，允许注册
    S->>DB: INSERT user, identity, personal team, membership(owner)
  else 不允许
    S-->>U: 403 IAM_SIGNUP_NOT_ALLOWED (审计 auth.login.denied)
  end
  alt User 为 SUSPENDED / DEACTIVATED
    S-->>U: 403 IAM_USER_SUSPENDED / IAM_USER_DEACTIVATED (审计 auth.login.denied)
  end
  S->>DB: 更新 identity 属性与组快照（status=ACTIVE, last_synced_at）
  S->>DB: 应用本 IdP 的 groupMappings → 仅 upsert/delete membership(source=IDP_MAPPING, source_provider_id=本 IdP)；MANUAL 与其他 IdP 的行跳过并记冲突；附加角色绑定与平台角色绑定（allowPlatformRoles 开启时）按本 IdP 差集增删
  S->>DB: INSERT session(refresh_hash, expires) ； INSERT audit outbox(auth.login.success)； COMMIT
  S-->>U: Set-Cookie: idk_session=<签名 JWT access(15m)> ； idk_refresh=<opaque>（HttpOnly, Secure, SameSite=Lax, Domain=控制台域）
  S-->>U: 302 /
```

要点：
- access JWT 由 server 用 KeyProvider 管理的签名密钥签发；Gateway 通过 `GET /.well-known/jwks.json` 缓存公钥，可离线验签（NFR-AVL-002）。
- 会话寿命：若该 IdP 配置了 `sessionMaxAge`（无目录同步能力时默认 24 h [Assumption，OQ-029]），refresh 的绝对过期取其与全局 `refreshAbsoluteTTL` 的较小者（FR-IAM-014）。
- 授权（ADR-0017）：每个 API 请求由中间件按 RPC 注解的权限判定——TEAM 类权限看"有效基础角色 ∪ 未阻断的附加角色 ∪ 平台角色中的 TEAM 类权限"，PLATFORM 类权限看平台角色并集，`platform-admin` 直接允许；结果按 `(userId, teamId)` 缓存 60 s，Membership、角色绑定或角色定义变更时失效，并为受影响用户写工作空间访问令牌撤销。
- 撤销：Session 行 `revoked_at`；Gateway 定期（10 s）拉取撤销列表增量（`GatewayService.WatchRevocations`），access ≤ 15 min 保证最终失效 ≤ 60 s 的目标需配合撤销推送（FR-IAM-008）。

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
  participant SUP as Supervisor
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
  C->>DB: INSERT volume(CREATING)； UPDATE workspace(lastClusterId, shardId)（此后由该 Shard 的租约持有者协调）
  C->>A: CreateVolume{volumeId, sizeGiB, teamId, shardId}（经该 Shard 的 Agent 流，Command 带 epoch）
  A->>K: 在 Shard namespace 内创建 PVC（带 cluster/shard/volume 标签；namespace 由部署方预建，Agent 不创建）
  A-->>C: VolumeEvent{READY}
  C->>DB: UPDATE volume READY； INSERT instance(PENDING)； UPDATE workspace(phase=PROVISIONING, currentInstanceId)； outbox
  C->>A: CreateInstance{instanceId, image, class, volumeId, isolation, env(非 secret 引用), supervisorToken, agentEndpoint}
  A->>K: 校验 PVC 的 team-id 与请求一致（INV-RT-011）→ 在 Shard namespace 内创建 Pod(initContainer 注入 supervisor； workspace 容器； PVC 挂载； 所有权标签)；镜像拉取 Secret idk-pull-<instanceId>（唯一允许的工作空间 Secret，NFR-SEC-010）
  K-->>A: Pod Running
  SUP->>A: SupervisorService.Register{instanceId, identityProof=投射 ServiceAccount token}（Supervisor 先校验 Agent 的 TLS 证书）
  A->>K: TokenReview{token, audiences=[idekube-agent]} → pod-name / pod-uid 与该实例 Pod 核对，且 Pod 位于本 Shard namespace、标签一致（VerifyInstancePeer，ADR-0016/0018）
  A-->>C: InstanceEvent{instanceId, phase=RUNNING, supervisorEndpoint}
  C->>DB: UPDATE instance RUNNING； workspace(phase=INITIALIZING)； outbox
  C->>A: 下发 InstanceSpec{resolvedConfig, gitCredentialToken(短期), secrets, ide}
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
- 机密（secret 环境变量、git token、实例 token）**不写入任何 K8s Secret，也不落盘**：controller 从 DB 解密后经 TLS 流下发给 Agent，由 Agent 在 Supervisor `Register` 后经本地 gRPC 下发，只存在于 Agent 与 Supervisor 的内存中，再由 Supervisor 注入其启动的进程环境（NFR-SEC-010）。唯一例外是镜像拉取凭据（kubelet 必须读取 Secret），以 `ownerReferences` 指向 Pod 的 `idk-pull-<instanceId>` 存在，见 runtime spec §5.2。

## 3. 访问工作空间 IDE（UC-005 步骤 7）

```mermaid
sequenceDiagram
  autonumber
  actor B as 浏览器
  participant GW as gateway (该工作空间所绑定 Shard 的 Gateway)
  participant S as server
  participant SUP as Supervisor (实例)

  B->>GW: GET https://{wsId}.{shardDomain}/
  GW->>GW: 查本地路由表(wsId，仅含本 Shard 路由) → {clusterId, endpoint, mode, ports}
  alt 无 idk_ws cookie
    GW-->>B: 302 https://console.example.com/auth/workspace-access?ws={wsId}&redirect=...
    B->>S: GET /auth/workspace-access (携带控制台会话 cookie)
    S->>S: 认证；授权 workspace.access(wsId)；校验 redirect 主机 = 该工作空间 Shard 的主机
    S->>S: 审计 workspace.access.token_issued（同事务 outbox）
    S-->>B: 302 https://{wsId}.{shardDomain}/_idk/callback#token=<ws-token JWT(aud=wsId, exp=24h)>
    B->>GW: GET /_idk/callback#token
    GW-->>B: Set-Cookie idk_ws=<token>； Domain={wsId}.{shardDomain}； 302 /
  end
  B->>GW: GET / (Cookie idk_ws)
  GW->>GW: 本地验签 JWT(JWKS 缓存)；检查 aud==wsId；检查撤销缓存；按端口可见性授权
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
- 工作空间 cookie 作用域仅限该工作空间子域（防止工作空间间以及工作空间→控制台的 cookie 泄漏，NFR-SEC-009）。
- 端口访问 `https://{port}-{wsId}.{shardDomain}`：同样流程，**始终要求认证**（不存在匿名可见性，C-016）；Gateway 按 PortExposure.visibility（`private`/`team`）授权，`team` 时依据 ws-token 中的 `teamId` 与签发时的授权快照（`roles[]`，ADR-0017）。
- `phase=INITIALIZING` 时，已认证用户看到启动进度页，进度来自 Gateway 本地路由表（`/_idk/status`，同样需要该工作空间的访问凭据），不调用 server 的匿名端点。
- 控制面不可用：路由查找、验签与转发均不依赖 server；仅首次获取 cookie 需要 server；访问审计写入本地审计文件，恢复后补传（§7）。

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
  C->>DB: UPDATE workspace(desired=STOPPED, phase=STOPPING, condition AutoStopped/Inactivity)； outbox(route.delete)
  C->>GW: (经 server 推送) 路由移除
  C->>A: StopInstance{instanceId, gracePeriod=30s}
  A->>K: 删除 Pod (terminationGracePeriodSeconds=30)
  K->>SUP: SIGTERM
  SUP->>SUP: 通知 IDE 保存；停止任务；sync
  K-->>A: Pod 已删除
  A-->>C: InstanceEvent{STOPPED}
  C->>DB: UPDATE instance STOPPED, workspace(phase=STOPPED, stoppedAt)； usage(end)； outbox
```

## 5. Agent 注册、主备切换与断连重连（UC-003, UC-014；ADR-0018）

```mermaid
sequenceDiagram
  autonumber
  participant L as Shard 内本地 Lease（K8s）
  participant A1 as Agent 副本 1
  participant A2 as Agent 副本 2（备用）
  participant C1 as Controller 副本 1
  participant C2 as Controller 副本 2
  participant DB as PostgreSQL

  A1->>L: 获取 Lease idk-agent-leader → leader（term=t1）
  A2->>L: 获取失败 → 备用（不连控制面、readiness=false）
  A1->>C1: Register{shard 注册令牌, agentVersion, capabilities, localTerm=t1}
  C1->>DB: 校验令牌（按 Shard）；INSERT service_identity(AGENT, subjectRef=shardId)
  C1-->>A1: {agentCredential, shardId, ShardConfig}
  A1->>A1: 以 create-only 写入 Secret idk-agent-credential（A2 只读）
  A1->>C1: Connect + Hello{shardId, agentInstanceId, localTerm, configDigest, clusterFingerprint}
  C1->>DB: 条件 UPDATE shard_leases(shard_id, agent=A1, holder=C1, epoch=e+1)；校验配置摘要（不一致 → ConfigDrift）
  C1->>C1: 启动该 Shard 的 Resync 与 reconcile loop；命令带 epoch
  Note over A1,C1: 情形一：C1 崩溃
  A1->>A1: 指数退避重连（最大 30s），仍为本地 leader，继续中继 Supervisor
  A1->>C2: Connect + Hello（同一 agentInstanceId）
  C2->>DB: 条件 UPDATE：同一 Agent 快速重新获取（holder=C2, epoch+1），Supervisor 不迁移
  C2->>A1: Resync（ListInstances/ListVolumes，限本 Shard）
  C2->>DB: 对账（INV-RT-010）；清除 AgentUnreachable 条件
  Note over A1,A2: 情形二：A1 进程崩溃或失去 Lease
  A1->>A1: 失去 leadership → 停止变更调用 → 以 NOT_PRIMARY 关闭 Supervisor 流与隧道 → 退出
  A2->>L: 获取 Lease → leader（term=t2）
  A2->>C2: Connect + Hello{localTerm=t2}
  C2->>DB: 条件 UPDATE（local_term 更高）→ agent=A2, epoch+1；关闭 A1 的残留流
  C2->>A2: Resync；之后 A1 的迟到消息因 epoch 过低被丢弃
  Note over A1,DB: 若 > 60s 该 Shard 无持有者，派生连通性为 UNREACHABLE：工作空间加 AgentUnreachable，计时器按 state-machines §1.4 处理；其他 Shard 不受影响
```

要点：
- 只有本地 leader 连控制面、受理 Supervisor、建立隧道；旧主只与控制面分区时仍是唯一 leader，不会出现双 ready（INV-RT-009）。
- 控制面滚动升级只换 holder，不触发 Agent 切换（NFR-AVL-008）。
- 时序预算与参数见 ADR-0018 §5、runtime spec §6。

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
  C->>DB: INSERT snapshot(kind=ARCHIVE, CREATING)； UPDATE workspace(phase=ARCHIVING)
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

## 7. 审计事件持久化与投递（ADR-0014）

```mermaid
sequenceDiagram
  autonumber
  participant S as server/controller（任一写事务）
  participant L0S as 本地审计文件（server/controller）
  participant DB as PostgreSQL
  participant D as Audit Dispatcher (controller leader)
  participant SINK as 外部 AuditSink 插件
  participant GW as Gateway
  participant L0G as 本地审计文件（Gateway）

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
- 控制面不可用期间 Gateway 事件累积在本地审计文件，恢复后按序补传；未补传的文件不被轮转清理。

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
      C->>DB: BEGIN； 更新 identity 属性/组快照
      C->>T: SyncMappedMemberships(tx, userId, providerId, groups, 映射配置)
      C->>DB: 审计 outbox； COMMIT
    end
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
  participant A as Agent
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
