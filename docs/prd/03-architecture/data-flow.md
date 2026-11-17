# 数据流与关键时序

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 关键流程数据流 |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [architecture.md](architecture.md), [../02-domain/state-machines.md](../02-domain/state-machines.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 0.7.4 变更（所有者 2026-11-02 批准租约时钟修复，并授权本 session 的架构取舍）：§11 强制退役与 global 写回的租约检查按 db spec §4.2 使用锁后实际数据库时间（ADR-0018 补充 0.7.4）。
> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：§13 的世代变更规则由 proposed 改为 decided。
> 0.7.2 变更（proposed，OQ-096，ADR-0030 补充 0.7.2）：§13 世代变更事务先等待带世代的表上的在途写事务、世代号跨时间线唯一；外部提交的续传位置超前不是强证据。
> 每个时序图对应一个用例；消息名与 04-subsystems 中的接口定义一致。
> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准；§1 登录端点仍是 HTTP 状态码）；§7 增量位置写作 `(generation, txid, id)`，`audit_events` 以 `(id, time)` 去重（ADR-0014 补充 0.7.1）。
> 0.7.0 变更（ADR-0037，身份按 realm 隔离）：§1 删除按邮箱的自动关联分支，改为 realm 内查找、JIT 用户名生成与冲突处理、统一加锁顺序 `users` → `identities`；新增 §14 跨 realm 迁移。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：§13 对账中无记录实例的停止与删除不受删除暂停约束、有等待上限（ADR-0036 补充 0.6.5，ARCH-108/REL-102）。
> 0.6.3 变更（所有者 2026-10-17 裁决与 0.6.2 复审）：§2 删除上游访问令牌（`upstreamTokenEnc`、`accessToken`），命令日志只存脱敏副本（REL-092）；§3 Gateway → Supervisor 改为 mTLS，撤销推送移到 Agent leader（ADR-0035）；§7 审计补传经 Agent 中继；§3 path 模式无门槛（OQ-073）；§13 对账前拒绝新建/启动/恢复（ADR-0036）。
> 0.6.1 变更（所有者裁决 10、11）：§3 删除 tunnel 模式分支，§6 删除 leader 的隧道职责（ADR-0031）；§13 世代变更不再自动写全局撤销，改为管理员的 `revoke-sessions`（ADR-0033）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决，ADR-0028~0030）：§2 的 sidecar 以投射 ServiceAccount token 向 Agent 取得 Shard CA 证书、删除每实例身份 Secret 与工作空间 token、`route.upsert` 不再携带上游访问令牌（ARCH-083，INV-OBS-007）；§3 改为 Gateway → Supervisor 入口（TLS + 实例身份 + 上游令牌）→ loopback → 主容器；§10 的删除约束改为按范围的世代对账；§13 按数据库世代与自动处置重写。
> 0.5.0 变更（所有者 issue #1~#6，ADR-0022~0027）：§2 改为 Supervisor 原生 sidecar + idekube-container 主容器、Agent 主动连接 Supervisor、机密经实例作用域的 Secret、两阶段配置解析；§3 改为 Envoy + 认证插件（`ext_authz`、上游访问令牌、浏览器隔离）并新增 SSH over WebSocket 时序；§4 活动改由 Gateway 上报；§6 快照辅助实例改由 Agent 主动连接；§10 孤儿卷 GC 改为只删除有墓碑记录者、完整列表与删除闸门；新增 §13 数据库恢复与恢复后对账。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：§1 撤销条目与授权变更同一事务写入、Gateway 与 server 按提交水位增量读取并周期全量校正（用户裁决 3，REL-065、ARCH-073）；§7 outbox 消费者三类与广播读取者的回退（ARCH-072）；§11 强制退役按统一加锁顺序 `clusters` → `shards` → `workspaces` → `shard_leases` 改写，NOTIFY 通道统一为 db 定义的 `outbox`（ARCH-079）；§12 计划内退役的管理员迁出路径（用户裁决 2，REL-070、PR-054）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：§1 自动关联对映射之后的状态求值、目标邮箱须已验证、与授予在 `users` 行上串行化（ARCH-067、REL-059/060），会话 cookie 只在控制台主机签发（REL-058）；§2/§6 绑定事务经 `LockForBinding`（ARCH-064）；§3 剥离规则与同源说明（REL-058）；§6 归档来源改为停止超时、立即归档与管理员操作，取消与重新归档，删卷无法确认的处置（PR-045/046、REL-064）；§7 outbox 改为提交水位游标、领域与审计事件同表（ARCH-065）；§11 Notifier 游标表示"已登记"、重试由投递记录驱动（REL-063）；§12 改写为"排空只表示不再放置 → 显式归档 → 退役"，删除排空通知与排空归档（用户裁决）。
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
  S->>S: 验签 id_token (JWKS 缓存)，校验 nonce/aud/exp，提取 sub/email/groups 与 raw_claims（邮箱是否已验证按 FR-IAM-015 的三级判定在读取时派生）
  S->>DB: BEGIN； SELECT identity WHERE (provider_id = 本 IdP（即 realm）, subject)（0.7.0：只在本 realm 内查找，邮箱相同的其他 realm 用户不被考虑，ADR-0037）
  alt Identity 存在
    S->>DB: SELECT … FROM users WHERE id=identity.user_id FOR UPDATE；再 FOR UPDATE 锁定该 Identity 行并重读（统一加锁顺序 users → identities，0.7.0；Identity 已被跨 realm 迁移删除 → 按"不存在"处理）
  else 不存在，允许注册（allowSignup ∧ allowedEmailDomains）
    S->>S: 用户名 := normalize(raw_claims[usernameClaim])（默认 preferred_username；取 @ 前、去非 ASCII、小写、非 [a-z0-9] → -、截断 32，ADR-0037 决策 5）
    S-->>U: 声明缺失或规范化为空 → 403 IAM_USERNAME_UNRESOLVABLE（审计 auth.login.denied；ROLLBACK）
    S->>DB: INSERT user(realm=本 IdP, username=候选) ON CONFLICT DO NOTHING；realm 内用户名已占用 → 依次试 <base>-2、-3…（上限 identity.jit.usernameSuffixLimit，用尽 → 403 IAM_USERNAME_UNRESOLVABLE）；邮箱在本 realm 已被占用 → 409 IAM_PRIMARY_EMAIL_TAKEN（ROLLBACK）
    S->>DB: INSERT identity(link_method=JIT) ON CONFLICT (provider_id, subject) DO NOTHING（冲突 = 同一 subject 并发首登已成功 → 回滚本次插入并重读）；personal team, membership(owner)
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
  S-->>U: Set-Cookie: __Host-idk_session=<签名 JWT access(15m)> ； __Host-idk_refresh=<opaque>（host-only：不设 Domain；HttpOnly, Secure, Path=/, SameSite=Lax；ADR-0021；server 只在 auth.consoleUrl 的主机上签发与接受，0.3.9）
  S-->>U: 302 /
```

要点：
- access JWT 由 server 用 KeyProvider 管理的签名密钥签发；Gateway 通过 `GET /.well-known/jwks.json` 缓存公钥，可离线验签（NFR-AVL-002）。
- 会话寿命：若该 IdP 配置了 `sessionMaxAge`（无目录同步能力时默认 24 h [Assumption，A-012]），refresh 的绝对过期取其与全局 `refreshAbsoluteTTL` 的较小者（FR-IAM-014）。
- 授权（ADR-0017）：每个 API 请求由中间件按 RPC 注解的权限判定——TEAM 类权限看"有效基础角色 ∪ 未阻断的附加角色 ∪ 平台角色中的 TEAM 类权限"，PLATFORM 类权限看平台角色并集，IMPLICIT 类（`self.manage`、`catalog.read`）对每个 `ACTIVE` 用户成立，`platform-admin` 直接允许但仍受资源门 `allowAdminAccess` 约束（ADR-0017 补充 0.3.6 §D）；结果按 `(userId, teamId)` 缓存 60 s；授权相关事件（闭集，ADR-0017 补充 0.3.6 §C）使缓存失效，并按粒度写工作空间访问令牌撤销（`USER`/`USER_TEAM`/`TEAM`/`WORKSPACE`，带 `issuedBefore`）。
- IdP 映射配置的写入（`CreateIdentityProvider`/`UpdateIdentityProvider`）按映射可能产生的角色执行授予上界校验；信任锚类权限（`idp.manage` 等）不可委派（ADR-0017 补充 0.3.6 §A）。
- realm 隔离（0.7.0，所有者裁决，ADR-0037）：登录只在本 IdP 的 realm 内按 `(providerId, subject)` 查找 Identity；不存在按邮箱的自动关联、手动关联或解绑，0.3.6~0.4.0 的自动关联守卫、`IdentityLinkGuard` 与 INV-IAM-009 的串行化点随之删除；同一个人经另一个身份源登录得到另一个 User，需要合并时由管理员跨 realm 迁移（§14）。
- 撤销：Session 行 `revoked_at`；撤销条目由产生它的事务（会话撤销、挂起/注销、授权相关事件、跨 realm 迁移）经 iam 的 `RevocationWriter` 同步写入 `revocations`，不经 outbox（0.4.0，用户裁决 3）；Gateway 经 `GatewayService.WatchRevocations` 按 `(generation, txid, id)` 接收提交水位以下的撤销增量，server 的撤销缓存同样增量读取，二者每 5 min 全量校正一次并计差异（0.4.0，REL-065），对新请求与新连接 ≤ 60 s 生效（FR-IAM-008）；已建立连接的撤销待 Gateway 重审（OQ-054 第 1 项）。

## 2. 创建并启动工作空间（UC-005，核心；0.5.0 改写）

```mermaid
sequenceDiagram
  autonumber
  actor U as 用户（控制台/CLI）
  participant S as server
  participant DB as PostgreSQL
  participant C as controller (持有所选 Shard 的 shard_leases)
  participant A as agent (该 Shard 的活跃 Agent，K8s Provider)
  participant K as Kubernetes API
  participant SUP as supervisor（原生 sidecar）
  participant M as workspace 主容器（idekube-container）
  participant SCM as GitHub

  U->>S: POST /api/v1/workspaces {teamId, source: {repositoryUrl}, workspaceTemplateRef?, classId?, ideId?} (Idempotency-Key)
  S->>S: 认证 → 授权 workspace.create(teamId)
  S->>SCM: ParseContextURL / GetRepository（P1：GetFile 预读 .idekube.yaml 偏好）
  SCM-->>S: {repo, ref, refType}
  S->>S: 阶段 1：按模板引用解析版本（镜像 digest、用户、目录、服务、要求）、class、IDE；能力校验（FR-WS-025）
  S->>DB: BEGIN； SELECT team FOR UPDATE； 计数检查配额
  alt 超限或组合不兼容
    S-->>U: FAILED_PRECONDITION/QUOTA_EXCEEDED / WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE
  end
  S->>DB: INSERT workspace(phase=PENDING, desired=RUNNING, generation=1)； outbox(workspace.created, audit)； COMMIT
  S-->>U: 201 {workspaceId, phase: PENDING}
  DB-->>C: NOTIFY outbox(id)
  C->>DB: 绑定事务：ClusterRegistry.LockForBinding(tx, shardId)，写 shardId、INSERT volume(CREATING)、volumeId
  C->>A: CreateVolume{volumeId, sizeGiB, teamId, shardId}（Command 带 epoch）
  A->>K: 在 Shard namespace 内创建 PVC（所有权标签）
  A-->>C: VolumeEvent{READY}
  C->>DB: UPDATE volume READY； INSERT instance(PENDING, shardId, workspaceTemplateVersion, imageDigest)； workspace(phase=PROVISIONING)（租约条件）
  C->>A: CreateInstance{instanceId, image@digest, resources, volumeId, mainContainer{userUID, shell, authorizedKeys, persistentDir, workingDir}, workspaceSecrets{secretEnv, gitCredentials, sshHostKey}（宿主解密后经 TLS 流；命令日志只存脱敏后的副本，INV-OBS-007，0.6.3）}
  A->>K: 创建 Pod（sidecar supervisor：投射 ServiceAccount token 卷只挂载到 sidecar；主容器保留镜像入口；PSS baseline/restricted）
  A->>K: 创建 Secret idk-pull-* / idk-ws-*（创建时即带 ownerReferences → Pod；Pod 先于 Secret 创建；0.6.3：access-token 由 Agent 随机生成，只用于 Supervisor → nginx）
  K->>SUP: 启动 sidecar（先于主容器）
  SUP->>A: WorkloadIdentityService.IssueCertificate{CSR, 投射 token}（以 Shard CA bundle 校验 Agent）
  A->>A: Provider.VerifyWorkloadAttestation：JWKS 离线验签 + Pod UID/标签核对 → 以 Shard CA 签发 24 h 证书
  A-->>SUP: 证书链 → sidecar 在 :22999 / :22998 提供 TLS，安装 SSH host key 到 idk-run → startupProbe 通过
  K->>M: 启动主容器：/startup.sh（UID、home 初始化、authorized_keys、nginx 认证）→ 平台钩子（git 凭据助手、环境变量文件、home-ready、任务执行器）→ supervisord（nginx :80、sshd、websocat :2222、IDE 服务）
  A->>SUP: mTLS 连接 :22999（校验对端证书的实例标识；调用带 epoch）→ WatchStatus
  A-->>C: InstanceEvent{RUNNING} + SupervisorReport{CONNECTED}
  C->>DB: workspace(phase=INITIALIZING)（T4）
  C->>A: InitContent{source=REPOSITORY, workingDir}（content_initialized_at 为空时）
  A->>SUP: InitContent
  SUP->>SUP: 等待 home-ready
  SUP->>SCM: git clone 到临时目录（git 凭据来自 idk-ws Secret 的文件）→ 原子改名为 /home/idekube/workspace
  SUP-->>A: Status{contentReady}
  C->>A: GetRepoConfig → 阶段 2：合并模板与 .idekube.yaml 的任务、端口、环境变量 → ApplyTasks
  SUP->>M: 写任务脚本（共享 /run/idekube），任务执行器以 idekube 运行
  SUP-->>A: Status{mainHealthy=true（/health 的 main 服务）, ports}
  A-->>C: SupervisorReport{contentReady, mainHealthy}
  C->>DB: UPDATE workspace(phase=RUNNING, content_initialized_at, observedGeneration=1)； usage(start)； outbox(workspace.phase.changed, route.upsert{shardId, instanceId, entryPath})（0.6.0：事件不含任何凭据，INV-OBS-007；0.6.3：路由不再有上游访问令牌）
  DB-->>S: NOTIFY
  S-->>U: SSE event {phase: RUNNING, ideUrl = https://<wsId>.<workspaceDomain><entryPath>}
```

要点：
- 配额检查与 INSERT 在同一事务，Team 行锁保证 INV-TEN-007；模板与 class 的组合校验在同一请求内完成（INV-WS-015）。
- Provider 调用全部在事务外；controller 崩溃后重启从 `phase=PENDING/PROVISIONING` 与 Agent 的对账继续（NFR-OPS-006）。
- 机密（0.5.0，ADR-0024 决策 5）：controller 从 DB 解密后经 TLS 流交给 Agent，Agent 只把它们写入实例作用域的 Secret（`ownerReferences` 指向 Pod）；Pod spec 中只有 `secretKeyRef` 与卷引用；Supervisor 的私钥在 sidecar 内存生成、证书经 CSR 由 Agent 签发，不进入任何 Secret（0.6.0，ADR-0028）；不写入 ConfigMap、持久卷、日志与事件（NFR-SEC-010、INV-OBS-007）。
- 主容器保留 idekube-container 的入口，平台只经契约中的扩展点（环境变量、启动钩子、共享卷）影响它（ADR-0023）。

## 3. 访问工作空间 IDE 与 SSH（UC-005 步骤 7、UC-010；0.5.0 改写，ADR-0026；0.6.0 按 ADR-0029 改写）

```mermaid
sequenceDiagram
  autonumber
  actor B as 浏览器
  participant E as gateway：Envoy
  participant P as gateway：认证插件
  participant S as server
  participant SUP as supervisor（工作空间入口 :22998）
  participant M as workspace 主容器（nginx :80，loopback）

  B->>E: GET https://{wsId}.{workspaceDomain}/coder/
  E->>E: 第一个过滤器删除客户端传来的 x-idk-* / X-Idekube-Upstream-Token / X-Idekube-Container-Access-Token
  E->>P: ext_authz Check（UDS gRPC）
  P->>P: 查本地路由表（仅本 Shard）
  alt 无 idk_ws cookie
    P-->>E: 拒绝：302 https://console.example.com/auth/workspace-access?ws={wsId}&redirect=...
    E-->>B: 302
    B->>S: GET /auth/workspace-access（控制台会话 cookie）
    S->>S: 认证；授权 → scope=full / team-ports / 403；校验 redirect 主机属于该工作空间 Shard 的入口；审计 token_issued
    S-->>B: 302 https://{wsId}.{workspaceDomain}/_idk/callback#token=<ws-token JWT>
    B->>E: GET /_idk/callback#token
    E->>P: 保留路径（插件本地 HTTP）
    P-->>B: Set-Cookie idk_ws=<token>（host-only, Secure, HttpOnly, SameSite=Lax）； 302 /coder/
  end
  B->>E: GET /coder/（Cookie idk_ws）
  E->>P: ext_authz Check
  P->>P: 验签（JWKS 缓存）；aud==wsId；撤销检查；授权（IDE 要求 scope=full ∧ (own ∨ any)）；浏览器隔离（Sec-Fetch-Site / Origin）；保留端口检查
  P->>P: 访问授予写本地审计文件（去重窗口内首次；失败 → 503 AUDIT_UNAVAILABLE）；记录活动
  P-->>E: OK + x-idk-route=ingress + x-idk-upstream=<podIP>:22998 + x-idk-upstream-sni=<instanceId>.instance.<shardId>.idekube.internal<br/>+ X-IDK-Target=ide + X-IDK-Session{sid,sub,tid,iat} + 删除平台 cookie / 凭据头
  E->>SUP: mTLS（ORIGINAL_DST；校验证书链到 Shard CA 且 SAN = 该实例；客户端证书为本 Shard 的 Gateway 证书，0.6.3，ADR-0035）
  SUP->>SUP: 校验客户端证书为本 Shard Gateway；与保留的撤销条目比对后登记长连接会话；剥离 X-IDK-*
  SUP->>M: loopback 127.0.0.1:80，注入 X-Idekube-Container-Access-Token
  M->>M: nginx 校验 → 反代 code-server :3000
  M-->>SUP: 响应 / WebSocket
  SUP-->>E: 响应
  E-->>B: 响应
```

SSH over WebSocket（UC-010）：

```mermaid
sequenceDiagram
  autonumber
  actor D as 开发者（ssh / VS Code Remote-SSH / JetBrains Gateway）
  participant CLI as idekube ws ssh-proxy（ProxyCommand）
  participant S as server
  participant E as gateway：Envoy
  participant P as gateway：认证插件
  participant SUP as supervisor（:22998）
  participant M as workspace 主容器（websocat :2222 → sshd）

  D->>CLI: ssh <wsId>（~/.ssh/config 由 idekube ws ssh-config 生成：HostKeyAlias <wsId> + 该工作空间的 host key 公钥）
  CLI->>S: ExchangeToken(PAT) → 工作空间访问 token（scope=full）
  CLI->>E: GET wss://{wsId}.{workspaceDomain}/_idk/ssh（Authorization: Bearer）
  E->>P: ext_authz Check
  P->>P: 认证、撤销、授权（scope=full）、审计 workspace.ssh.connected
  P-->>E: OK + x-idk-upstream=<podIP>:22998 + X-IDK-Target=ssh + 会话头
  E->>SUP: mTLS，WebSocket 升级
  SUP->>M: loopback 127.0.0.1:2222（WebSocket 透传）
  D-->>M: SSH 协议端到端（Gateway 与 Supervisor 都不解析）；sshd 出示该工作空间固定的 host key，以 authorized_keys 认证 owner 的公钥
```

撤销已建立的连接（会话守卫，ADR-0029 决策 5；0.6.3 推送移到 Agent leader，ADR-0035 决策 4）：

```mermaid
sequenceDiagram
  autonumber
  participant S as server
  participant A as agent leader（中继 + 撤销推送）
  participant P as gateway：认证插件
  participant SUP as 受影响实例的 supervisor
  participant E as gateway：Envoy
  actor B as 被撤销用户的连接

  S-->>A: WatchRevocations（Agent 自己的订阅）：撤销条目 {kind, ref, issuedBefore}
  A-->>P: 中继的 WatchRevocations（每个 Gateway 副本一条，原样转发）
  P->>P: 新请求立即按条目拒绝
  A->>SUP: SupervisorService.ApplyRevocations（:22999 mTLS；按工作空间/Team 标签选择受影响实例；每 1 s 合批）
  SUP->>SUP: 保留条目到 issuedBefore + workspaceTokenTTL；关闭会话键匹配且 iat < issuedBefore 的长连接；此后登记的新连接先比对
  SUP-->>E: 关闭上游连接
  E-->>B: 关闭下游连接（≤ 60 s）
```

要点：
- `idk_ws` cookie 为 host-only（0.5.0）；控制台会话 cookie 是控制台主机的 host-only `__Host-` cookie，控制台主机与任何工作空间入口不重叠（写入与启动时校验），转发前剥离平台 cookie 与携带平台凭据的 `Authorization` 头（NFR-SEC-009、ADR-0021）。
- **工作空间之间的浏览器隔离**（0.5.0，FR-NET-013）：subdomain 模式下每个工作空间与端口是独立的源，插件拒绝跨源的非导航请求、`Origin` 不符的 WebSocket 握手与跨源的非 GET 导航；path 模式下所有工作空间同源，不提供该隔离，作为已知限制、不设确认门槛（OQ-073 decided，0.6.3）。
- 端口访问 `https://{port}-{wsId}.{workspaceDomain}`：同样流程，**始终要求认证**；按 PortExposure.visibility 与 token 的 `scope` 授权（INV-IAM-007）；`X-IDK-Target=port:<n>`，Supervisor 经 loopback 转发到该端口（只监听 `localhost` 的开发服务器也可访问），保留端口在 Gateway 与 Supervisor 两处都返回 404（INV-WS-016）。
- **上游身份**（0.6.0）：Gateway 以 Shard 工作负载 CA 按请求校验 Supervisor 证书中的实例标识，Pod IP 被复用时 TLS 失败，用户流量不会送到陌生 Pod；Gateway → Supervisor 在两种模式下都加密（OQ-033 关闭）。
- **sidecar 故障**：该工作空间的入口返回 503 `WORKSPACE_ENTRY_UNAVAILABLE`，经它的连接断开，kubelet 重启 sidecar 后恢复（ADR-0029 决策 6）。
- `phase=INITIALIZING` 时，已认证用户看到启动进度页（`/_idk/status`，读插件本地路由表）。
- 控制面不可用：路由查找、验签与转发均不依赖 server；仅首次获取 cookie 需要 server；已建立连接保持（受最长连接时长 24 h 加抖动约束）；访问审计写入本地审计文件，恢复后补传（§7）。

## 4. 停止 / 自动休眠（UC-006, UC-007）

```mermaid
sequenceDiagram
  autonumber
  participant M as workspace 主容器
  participant SUP as supervisor（sidecar）
  participant A as agent
  participant C as controller (该 Shard 的租约持有者)
  participant DB as PostgreSQL
  participant S as server
  participant GW as gateway
  participant K as Kubernetes

  loop 每 30s（0.5.0：活动由 Gateway 汇总上报）
    GW->>S: ReportActivity{wsId, lastActivityAt, activeConns}
    S->>DB: UPDATE workspace.last_activity_at (批量, 节流, 多副本取最大值)
  end
  C->>C: Timer: now - lastActivity > inactivityTimeout - 5m
  C->>A: Notify{instanceId, "将在 5 分钟后自动停止"}
  A->>SUP: Notify → 主容器终端会话广播（best-effort；控制台同时显示）
  C->>C: Timer 到期仍无活动
  C->>DB: WorkspaceCommands.Stop(actor=SYSTEM, reason=Inactivity)：UPDATE workspace SET desired=STOPPED, generation=generation+1 WHERE generation=:g；condition AutoStopped/Inactivity；outbox(audit)
  DB-->>C: NOTIFY outbox
  C->>DB: reconcile (STOPPED, RUNNING)：UPDATE workspace SET phase=STOPPING WHERE phase=RUNNING AND generation=:g（附加租约 epoch 条件）；outbox(route.delete)
  DB-->>S: NOTIFY
  S->>GW: WatchRoutes 推送路由移除
  C->>A: StopInstance{instanceId, gracePeriod=30s}（Command 带 epoch）
  A->>K: 删除 Pod（terminationGracePeriodSeconds=30；禁止 gracePeriodSeconds=0 的强制删除）
  K->>M: SIGTERM → tini → supervisord 停止服务（优雅期内）
  K->>SUP: 主容器退出后 SIGTERM → sync → 退出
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
  A1->>A1: 指数退避重连（最大 30s），仍为本地 leader，保持与各 Supervisor 的连接
  A1->>C2: Connect + Hello（同一 agentInstanceId）
  C2->>DB: 获取语句条件 (b)：同一 Agent 且原持有者已停止续约（renewed_at 过期）→ holder=C2, epoch+1，Supervisor 不迁移
  C2->>A1: Resync（ListInstances/ListVolumes，限本 Shard）
  C2->>DB: 对账（INV-RT-010）；清除 AgentUnreachable 条件
  Note over A1,A2: 情形二：A1 进程崩溃或失去 Lease
  A1->>A1: 失去 leadership → 停止变更调用 → 关闭与各 Supervisor 的连接 → 退出
  A2->>L: 获取 Lease → leader（term=t2）
  A2->>C2: Connect + Hello{localTerm=t2}
  C2->>DB: 获取语句条件 (c)（local_term = Lease.leaseTransitions 更高）→ agent=A2, epoch+1；关闭 A1 的残留流
  C2->>A2: Resync；之后 A1 的迟到消息因 epoch 过低被丢弃
  Note over A1,DB: 若 > 60s 该 Shard 无持有者，派生连通性为 UNREACHABLE：工作空间加 AgentUnreachable，计时器按 state-machines §1.4 处理；其他 Shard 不受影响
```

要点：
- 只有本地 leader 连控制面、连接各 Supervisor（0.5.0：Agent 主动连接，无 Register；0.6.0：新 leader 以自己的 Shard CA 证书经 mTLS 连接，只需 Pod informer 与 `idk-shard-ca`，不读取任何每实例 Secret，ADR-0028；主备都能签发 sidecar 的证书）；旧主只与控制面分区时仍是唯一 leader，不会出现双 ready（INV-RT-009）。
- 控制面滚动升级只换 holder，不触发 Agent 切换（NFR-AVL-008）：controller 收到 SIGTERM 后先关闭其持有的流，再把租约 `expires_at` 置为当前时间，Agent 重连到其他副本后立即获取。
- 备用关闭时单个 Agent 也运行本地选主，滚动更新期间新旧 Pod 不会同时服务（ADR-0018 补充 0.3.6 §1）。
- `Hello.last_known_epoch` 大于 DB 中的 epoch 时告警 `runtime.shard.epoch_regression`，并作为强证据触发数据库世代变更（INV-RT-012，ADR-0030 决策 2）。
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

  alt 停止超时（计时器）
    C->>DB: Timer：扫描 STOPPED 且 max(stoppedAt, archiveTimerResetAt) < now − archiveAfterStoppedDays 且 !pinned 且无 ArchiveFailed(RetryExhausted)
    C->>DB: WorkspaceCommands.Archive(actor=SYSTEM, StoppedTimeout)
  else 立即归档 / 管理员操作（server，0.3.9）
    Note over C,DB: ArchiveWorkspace（owner，UserRequested）/ ArchiveShardWorkspaces（DRAINING 的 Shard，AdminRequested）/ RetryArchive（AdminRetry）都经 WorkspaceCommands.Archive
  end
  Note over C,DB: Archive 守卫 phase=STOPPED ∧ desiredState=STOPPED，且 Provider 有快照能力、Cluster 配置了 SnapshotStore（否则计时器只加 ArchiveUnavailable，显式操作 FAILED_PRECONDITION/ARCHIVE_UNAVAILABLE）；UPDATE workspace SET desired=ARCHIVED, archive_attempts=0, generation=generation+1, conditions+=ArchivePending WHERE generation=:g AND phase=STOPPED；outbox(audit)（只写期望状态）
  DB-->>C: NOTIFY outbox
  C->>DB: reconcile (ARCHIVED, STOPPED)：同一事务 INSERT snapshot(kind=ARCHIVE, CREATING)；UPDATE workspace SET phase=ARCHIVING WHERE phase=STOPPED AND generation=:g（附加租约 epoch 条件）
  C->>A: ExecSnapshot{snapshotId, volumeId, storeRef, objectKey, shardId}
  A->>K: 创建辅助 Job idk-snap-<snapshotId>（运行 idekube-supervisor snapshot，挂载 PVC，带所有权标签）
  H->>A: IssueCertificate{CSR, 投射 token}（辅助实例同样以投射 ServiceAccount token 取得 Shard CA 证书，0.6.0，ADR-0028）
  A->>H: mTLS 连接辅助实例（校验证书中的 snapshotId）
  A->>H: SnapshotHelperService.Snapshot{presigned parts}（预签名 URL 仅在内存）
  H->>S3: tar+zstd 分片上传；计算 checksum
  H-->>A: 进度 / 完成{sizeBytes, checksum}
  A-->>C: SnapshotEvent{READY, sizeBytes, checksum}
  C->>DB: UPDATE snapshot READY；同一事务 UPDATE volume SET status=DELETING（先写意图，phase 仍为 ARCHIVING，附加租约条件）
  C->>A: DeleteVolume{volumeId}（幂等键 volumeId）
  A->>K: 删除 PVC
  A-->>C: VolumeEvent{DELETED}
  C->>DB: UPDATE workspace(phase=ARCHIVED, volumeId=null, shardId=null, archivedAt, ArchivePending 清除)（附加租约条件；0 行则重读重新推导：归档快照 READY 且卷已 DELETING/DELETED ⇒ 仍为 ARCHIVED）
  Note over C,S3: 恢复：start → RESTORING → 选 (Cluster, Shard)，同一事务写 shardId 与 Volume → CreateVolume → RestoreVolume{snapshotRef} → Agent 连接辅助实例并调用 Restore（下载解包）→ PROVISIONING
```

要点：
- 打包上传由辅助实例（或 RUNNING 时由工作空间 Pod 的 Supervisor sidecar）执行，Agent 只编排并推送预签名 URL，不读取文件内容（system-context §3 TB2→TB3）；Store 不支持预签名时数据流经 Agent 中转。
- 快照数据面协议（原 OQ-055 第 1 项）由 runtime interfaces §3 的 `SnapshotHelperService` 定义（0.5.0）；上传时写入对象元数据，供恢复后收养校验（FR-STO-009）。
- 归档失败（T14）按退避重试，次数达到上限后期望清回 `STOPPED`、`ArchiveFailed(RetryExhausted)` 并告警（不通知用户）；平台管理员修复存储后经 `RetryArchive` 重新写入归档意图，用户 `start` 也清除该 condition（0.3.9，PR-046）。owner 经 `CancelPendingArchive` 取消待定归档，固定取消原因为 `StoppedTimeout` 的待定归档；`stop` 对已停止的工作空间不改变任何状态（0.3.9，用户裁决）。
- 快照 `READY` 后删卷在 `timeouts.archiving` 内无法确认时不回退，工作空间保持 `ARCHIVING` 并带 `DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）告警（0.3.9，REL-064）。
- 归档与 Shard 无关：恢复只选 `ACTIVE` 的 Cluster 与 Shard，绑定事务经 runtime 的 `ClusterRegistry.LockForBinding` 以 `FOR SHARE` 锁定所选行（0.3.9，ARCH-064）；Shard 退役前的迁移就是"归档 → 在其他 Shard 恢复"（FR-RT-015）。
- 期望状态与观察状态分开写（0.3.7，ARCH-045）：计时器、立即归档与管理员操作只经 `WorkspaceCommands.Archive` 写 `desiredState=ARCHIVED`；Snapshot 记录与 `phase=ARCHIVING` 由协调器在同一次写回中写入，写回成功后才发出 `ExecSnapshot`（副作用之前先以 CAS 写入幂等键，state-machines §1.4）。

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

  S->>DB: BEGIN； 业务写； INSERT outbox(category=AUDIT, id=ULID, txid=pg_current_xact_id(), payload)； COMMIT
  Note over S,DB: outbox（db 所有，0.3.9 起领域事件与审计事件同表，ADR-0004 补充 0.3.9）是 DB 写路径的强制审计层：插入失败 → 事务失败、请求失败（fail-closed）
  S->>L0S: 提交后追加 JSONL（冗余副本；失败计指标，连续失败 → /readyz 失败）
  DB-->>D: NOTIFY outbox（载荷只含 ID，唤醒用）
  D->>DB: db.OutboxCursor.Next(consumer=audit.dispatcher)：WHERE category=AUDIT AND (generation, txid, id) > 游标 AND (generation < 当前世代 OR txid < pg_snapshot_xmin(pg_current_snapshot())) ORDER BY generation, txid, id LIMIT batchSize（只读提交水位以下的行，0.3.9，ARCH-065；0.6.0 位置带世代）
  D->>DB: 建该批事件所在月份的分区；INSERT INTO audit_events ... ON CONFLICT (id, time) DO NOTHING (持久审计表, 追加写，0.7.1 主键为 (id, time))；同一事务推进 audit.dispatcher 游标
  D->>SINK: Deliver(batch)（每个 Sink 是独立的游标消费者 audit.sink.<name>）
  alt 成功
    D->>DB: 推进该 Sink 的游标
  else 失败
    D->>D: 该 Sink 游标不动，退避后重试（其他 Sink 不受影响）
  end
  GW->>L0G: 访问授予/拒绝在放行前追加（强制审计层；失败 → 拒绝访问 503 AUDIT_UNAVAILABLE）
  loop 控制面可达时
    GW->>S: GatewayService.ReportAuditEvents(batch from 游标)（0.6.3 经本 Shard Agent leader 中继；游标只在收到 server 返回的 last_persisted_id 后推进）
    S->>DB: INSERT outbox(category=AUDIT) ON CONFLICT (id) DO NOTHING / audit_events ON CONFLICT (id, time) DO NOTHING
    S-->>GW: ack(lastId)
    GW->>L0G: 游标落盘
  end
```

要点：
- 事件 `id` 由生产者生成，L1 与外部 Sink 均可据此去重；L0 → L1、L1 → L2 均为 at-least-once。
- 游标消费者只读取旧世代或事务号低于提交水位（`pg_snapshot_xmin`）的行并按 `(generation, txid, id)` 推进（0.6.0 起位置带世代），晚提交的长事务不会被已越过的游标漏掉；outbox 的清理只删除全部已注册消费者游标都已越过、且早于保留下限的行，按批短事务执行（0.3.9，ARCH-065、REL-063；0.4.0，REL-068，db spec §4.1）。
- 消费者分三类（0.4.0，ARCH-072，db spec §4.3 登记表）：持久游标（Dispatcher、各 Sink、Notifier、Usage Meter、`workspace.lifecycle`，`global_lease` 持有者运行）、广播读取者（授权缓存失效、SSE、`WatchRoutes`，每副本内存持有位置，位置过期时回退到源表全量快照）、唤醒型（协调器与计时器，只收 NOTIFY）。
- 控制面不可用期间 Gateway 事件累积在本地审计文件，恢复后按序补传；未补传的文件不被轮转或总量上限清理，未补传数据达到总量上限即 fail-closed（ADR-0014 补充 0.3.6）。
- 平台侧运维子命令（`idekube-platform migrate up`、`admin keys rotate`）在生效前写 L0，DB 可用时同时写 L1，actor 为 `OPERATOR`（FR-ADM-008）。

## 8. 数据分类与流向

| 数据 | 产生 | 存储 | 传输路径 | 敏感级 |
|---|---|---|---|---|
| 用户身份与会话 | server | PostgreSQL（哈希/加密） | 浏览器 ↔ server | 高 |
| OAuth / SCM token | server | PostgreSQL（加密） | server → controller → Agent → 实例作用域 Secret（主容器与 sidecar 的 tmpfs 文件，短期派生 token，0.5.0） | 高 |
| 工作空间元数据/状态 | server/controller | PostgreSQL | DB ↔ server/controller；SSE 到客户端 | 中 |
| 工作空间文件内容 | 用户 | 持久卷（集群内）；快照（对象存储） | Agent/辅助 Pod ↔ 对象存储 | 高（不经控制面） |
| IDE 流量 | 用户 | 不存储 | 浏览器 ↔ Gateway（Envoy）↔ 工作空间主容器（0.5.0：不经 Supervisor） | 高（不记录内容） |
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

## 10. 孤儿卷 GC（FR-STO-008，SM-OrphanVolume；0.5.0 改写，ADR-0027）

```mermaid
sequenceDiagram
  autonumber
  participant C as controller (该 Shard 租约持有者)
  participant A as agent
  participant DB as PostgreSQL
  participant S3 as SnapshotStore

  C->>A: Resync / 周期 ListVolumes（限本 Shard 作用域与 shard-id，分页）
  A-->>C: 全部分页 + ListPageMeta{complete=true, listStartedAt}（任一分页失败或 epoch 变化 → 本轮作废）
  C->>DB: 与 volumes 比对 → 分类：有墓碑 → KNOWN_DELETED；无记录 → UNKNOWN_OLD / UNKNOWN_NEW（按卷 ID 高水位，只用于告警分级）；标签异常 → CONFLICT
  C->>DB: UPSERT orphan_volumes（KNOWN_DELETED → DETECTED；其余 → RETAINED + 高优先级告警）；审计
  opt UNKNOWN_NEW 且首次登记
    C->>DB: RecoveryState.ReportEvidence(UNRECORDED_AFTER_HWM)（中等证据：最高优先级告警并列入恢复报告，不触发世代变更）
  end
  loop 每 GC 周期：eligibleAt 已到的 DETECTED
    C->>DB: 短事务：RecoveryState.Snapshot（世代、hold、deletion_not_before）与本 Shard 的 reconciled_generation 一致；复核墓碑记录与分类；Shard GC 未暂停、未触发阈值
    C->>A: DescribeVolume（一致性直读）：仍存在、UID/引用一致、attached=false；无进行中的恢复或快照引用
    C->>DB: 条件更新 DETECTED → DELETING（截止时间）；COMMIT
    opt snapshotBeforeDelete 且 Cluster 有 SnapshotStore
      C->>A: ExecSnapshot{volume, target=orphans/<clusterId>/<orphanId>.tar.zst}
      A->>S3: 打包上传
      A-->>C: 完成（checksum）
    end
    C->>DB: 调用前再次以短事务检查（含重试）；不满足 → DELETING → DETECTED，不发调用
    C->>A: DeleteVolume{providerVolumeRef}（幂等）
    alt 响应正常
      A-->>C: 已删除
    else 响应丢失 / 超时
      Note over C,A: 下一轮以一致性直读确认：不存在 → DELETED；存在 → 同一幂等键重试
    end
    C->>DB: 状态 → DELETED；审计 storage.orphan_volume.deleted{classification, preservedObjectKey}
  end
```

要点：
- 自动删除只依据墓碑记录（INV-STO-006）；无记录的卷在任何时刻都不会被自动删除，即使数据库回退之后平台已经继续创建了新卷、卷 ID 高水位已前移（issue #6，FS-058）。
- 数据库世代变更后（§13），本 Shard 在当前世代下完成完整 Resync 之前、以及 `hold_deletions` 期间不发生任何自动删除；基于时间的宽限另受 `deletion_not_before` 约束（INV-STO-007）。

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

  PA->>S: ForceDecommissionCluster{clusterId, confirm_data_loss=true}（只用于 Cluster 真正丢失，不是计划内退役手段，0.4.0）
  S->>DB: BEGIN；SELECT … FROM clusters WHERE id=:c FOR UPDATE
  loop 每个非 DECOMMISSIONED 的 Shard（统一加锁顺序 clusters → shards → workspaces → shard_leases，0.4.0，db spec §4.2）
    S->>DB: SELECT … FROM shards WHERE id=:s FOR UPDATE；校验 Agent 连续失联 > forceDecommissionAfter（否则回滚，FORCE_DECOMMISSION_NOT_ALLOWED）
    S->>DB: ShardLossHandler.ApplyShardLoss(tx, shardId, ClusterLost) → 按当前期望经 WorkspaceCommands.Stop / CancelArchive 写各工作空间的 desiredState（不写 phase，REL-067）
    S->>DB: db.ShardLeaseStore.Invalidate(tx, shardId)：先 FOR UPDATE 锁租约行，后一语句按实际时间确认已过期，再置失效（holder_id=NULL, expires_at=clock_timestamp(), epoch+1）
    S->>DB: UPDATE shards SET status=DECOMMISSIONED, forced_decommission_reason=ClusterLost；吊销 Gateway/Agent 凭据
  end
  S->>DB: UPDATE clusters SET status=DECOMMISSIONED；outbox(audit cluster.force_decommissioned)；COMMIT
  S-->>PA: 200 {cluster: DECOMMISSIONED}
  DB-->>C: NOTIFY outbox（载荷只含 ID）
  loop 每个绑定已退役 Shard 的工作空间（协调所有权归 global_lease 持有者）
    C->>DB: reconcile T24：SELECT … FROM workspaces WHERE id=:w FOR UPDATE；同一事务 VolumeRegistry.MarkLost（CREATING→FAILED，READY/DELETING→DELETED）；最后一条语句 UPDATE workspace(phase=FAILED(ClusterLost) | DELETED | ARCHIVED | 重新调度, volumeId=null, shardId=null, currentInstanceId=null) WHERE generation=:g AND phase=:p AND <GlobalLeaseFence>；outbox(workspace.phase.changed, route.delete)
  end
  DB-->>N: NOTIFY outbox
  N->>DB: db.OutboxCursor.Next(consumer=notifier)（持久游标，FOR UPDATE 游标行）；按内置规则匹配 workspace.phase.changed{to=FAILED, reason=ClusterLost}；解析 owner 的已验证邮箱；同一事务 INSERT notification_deliveries(event_id, recipient, channel, priority, PENDING) ON CONFLICT DO NOTHING（去重）并推进 notifier 游标（游标表示"已登记"，0.3.9，REL-063）
  loop 投递工作池：按 priority、next_attempt_at 认领 PENDING 记录（FOR UPDATE SKIP LOCKED）
    N->>DB: attempts = attempts + 1（先持久化，再调用插件）
    N->>M: 发送通知邮件（强制 TLS；Message-ID 由投递记录 ID 确定；原因、下一步操作、可用恢复来源；不含机密）
    N->>DB: SENT，或失败时 next_attempt_at 退避 / attempts 达 maxAttempts 置 FAILED{reason}
  end
```

要点：
- 管理 RPC 只写 Shard/Cluster 的管理生命周期与工作空间的期望状态；`phase` 只由协调器写（用户裁决"管理操作只写期望状态"，ARCH-045）。锁住租约行并置失效、在同一事务吊销凭据，保证 Agent 无法在 RPC 与协调之间重新取得租约，原持有者若仍在写回也会因租约条件影响 0 行。
- 绑定已 `DECOMMISSIONED` Shard 的工作空间由 `global_lease` 持有者协调，写回经 `db.GlobalLeaseFence` 的 `MATERIALIZED` CTE 先锁定 holder 匹配的租约行，再按 `expires_at > clock_timestamp()` 检查有效性（ADR-0018 补充 0.7.4）。RPC 返回到 T24 全部完成之间的窗口受 INV-WS-014 的有界例外约束。
- 邮件只发往 owner 本人的已验证邮箱；没有已验证邮箱时投递记录为 `FAILED`、reason `NO_VERIFIED_EMAIL`（投递记录不是审计事件，PR-042）。Notifier 是 outbox 的独立游标消费者：游标持久化并在投递记录写入的同一事务中推进，重试由投递记录的 `next_attempt_at` 驱动、不阻塞游标与 outbox 清理，`global_lease` 易主后新持有者从游标续传，`notification_deliveries` 的唯一约束防止重复登记，每封邮件的实际发送次数不超过 `maxAttempts`（0.3.9，REL-063）；Notifier 在独立的有界工作池中运行，SMTP 变慢不影响 T24 的推进（0.3.8，REL-052）。无论邮件是否送达，owner 都能在控制台的工作空间详情中看到 `FAILED(ClusterLost)` 与恢复选项（`start` 必须带恢复来源；MS-01 只有空卷）。
- IDE 内通知不经此路径：Notifier 把 IDE 内通知交给 workspace 的投递队列，由该工作空间所绑定 Shard 的租约持有者经 `ProviderClient.SendToSupervisor` 投递（ADR-0020 补充 0.3.7）。

## 12. Shard 排空与计划内退役（FR-RT-015，0.3.9 改写；0.4.0 管理员迁出路径）

```mermaid
sequenceDiagram
  autonumber
  actor PA as 平台管理员
  actor DEV as 开发者（owner）
  participant S as server
  participant DB as PostgreSQL
  participant C as controller（各 Shard 的租约持有者）

  PA->>S: DrainShard{shardId}
  S->>DB: SELECT … FROM shards WHERE id=:s FOR UPDATE；UPDATE shards SET status=DRAINING；outbox(audit shard.drained, runtime.shard.status.changed)（不写任何工作空间、不发通知）
  S-->>PA: 200 {shard: DRAINING}
  Note over DEV,DB: B 上的工作空间照常启动、停止与访问；控制台列表、详情与 CLI 显示"所在 Shard 即将退役"（读取时派生，DQ-23）
  DEV->>S: ArchiveWorkspace{workspaceId}（已停止）
  S->>DB: WorkspaceCommands.Archive(actor=DEV, UserRequested)
  PA->>S: ListShardWorkspaces{shardId}
  S-->>PA: 剩余绑定工作空间、owner、阻塞原因计数、confined_team_ids
  PA->>S: ArchiveShardWorkspaces{shardId, stop_running=true}（Idempotency-Key）
  loop 每个工作空间一个短事务（db BatchRunner，0.4.0）
    S->>DB: ClusterRegistry.LockShardStatus(tx, shardId)（FOR SHARE，须为 DRAINING，否则停止，ARCH-080）；WorkspaceCommands.Archive(actor=PA, AdminRequested, stopRunning)（STOPPED、保留卷的 FAILED、运行中）；审计 workspace.archive_requested
  end
  S-->>PA: 逐项结果（SUCCEEDED / SKIPPED{reason} / FAILED / NOT_RUN）
  C->>DB: reconcile：运行中的先 T8 停止，再 T12/T13；FAILED 经 T27；归档完成后 volumeId=null、shardId=null、lastShardId=B（与该 Shard 解绑）
  PA->>S: RetryArchive{shardId}；PurgeShardDeletedWorkspaces{shardId, confirm_shard_id, reason}（如需要）
  PA->>S: DecommissionShard{shardId}
  S->>DB: SELECT … FROM shards WHERE id=:s FOR UPDATE；之后计数绑定工作空间（REL-071 (b)）；守卫：无绑定工作空间、孤儿已登记或清理、非最后一个 Shard；吊销凭据
  DEV->>S: StartWorkspace（已归档）
  S->>DB: T15：Scheduler 只选 ACTIVE 的 (Cluster, Shard)，LockForBinding 后在新 Shard 恢复；新 Shard ≠ lastShardId → condition EndpointChanged
```

要点：
- 排空只写 Shard（Cluster 排空时为 Cluster 与其全部非 `DECOMMISSIONED` Shard）的管理生命周期，表示不再接受新放置；它不写任何工作空间的期望状态、不触发也不改变归档（用户 2026-10-18 裁决，取代 0.3.8 的排空通知与排空归档）。
- 卷与工作空间继续位于该 Shard 的 Provider 作用域（OQ-028、OQ-043 的裁决不变）；Shard 退役前的迁移是"显式归档 → 在其他 Shard 恢复"。管理员写入的归档意图 owner 不能取消，运行中的先停止再归档，保留卷的 `FAILED` 经 T27 归档，保留期内持卷的已删除工作空间可提前清除（0.4.0，用户裁决 2）。
- 人为断开或停止 Agent、等待失联阈值后强制退役不是受支持的退役方式（§11 只用于真正丢失，FS-057）。
- `DRAINING` 是管理生命周期而不是过渡态，没有截止时间；`uncordon` 可回到 `ACTIVE`（与批量操作经 Shard 行锁串行化）。

## 13. 数据库回退的自动处置（FR-ADM-009，SM-PlatformRecovery；0.5.0 新增，0.6.0 按 ADR-0030 重写，0.6.1 不再自动作废会话，ADR-0033）

```mermaid
sequenceDiagram
  autonumber
  participant DB as PostgreSQL（副本提升 / PITR / 从备份或 pg_dump 恢复）
  participant C as server / controller（任一副本）
  participant G as gateway：认证插件（各 Shard）
  participant A as agent（各 Shard）
  participant S3 as SnapshotStore
  actor PA as 平台管理员
  actor O as 运维（仅回退到旧状态时）

  C->>DB: 新连接建立钩子：读 pg_control_system / pg_control_checkpoint / pg_database.oid
  alt 身份与 db_identity 记录不同（或强证据：同一世代内平台自持的位置超前、Agent epoch 大于 DB；0.7.3 decided：Gateway 提交的续传标记超前只回退全量，OQ-096）
    C->>DB: 世代变更事务（条件更新，只有一个副本生效）：0.7.3 decided（OQ-096）先以 SHARE 锁等待带世代的表上的在途写事务；<br/>generation = GREATEST(generation+1, 数据库时钟毫秒数)；<br/>deletion_not_before = now + 丢失窗口估计 + deletionGrace；审计（0.6.1 起不写全局撤销条目，ADR-0033）
  end
  C-->>PA: 告警、控制台横幅、邮件（platform.db.generation_changed）
  C->>C: 对声明 directorySync 的 IdP 立即完整同步
  G->>C: WatchRevocations(旧世代位置) → ErrPositionExpired → 新世代全量快照
  G->>G: 本地持有、快照中没有的撤销条目 = 丢失的撤销：继续执行
  G->>C: ReportLostRevocations（回灌窗口内）
  C->>DB: RevocationWriter 重新写入（PAT/会话同时置为已撤销）；需复核的主体列入报告
  A->>C: 重连；获取租约（epoch = GREATEST(epoch, last_known_epoch) + 1）
  C->>A: Resync（完整列表）
  C->>A: 无记录实例（managed-by=idekube-agent 且带 instance-id）：优雅停止并删除实例对象（不受删除暂停与 hold 约束，卷保留；至多等待 strayStopTimeout，0.6.5 ADR-0036 补充）
  C->>DB: 对账：InstanceLost / VolumeLost（T28）/ 无记录卷登记保留 / RecoveryReviewRequired（含停止超时的无记录实例所挂卷的工作空间）；之后该 Shard reconciled_generation = 当前世代
  C->>S3: 完整列举 snapshots/ 与 orphans/：无记录快照对象登记保留；该 Store reconciled_generation = 当前世代
  C->>DB: 全部范围已对账 → SM-PlatformRecovery 回到 NORMAL（platform.recovery.reconciled）
  opt 回退到旧状态（或原地恢复，身份未变）
    O->>C: admin recovery begin --restore-point T0 --reason [--revoke-all-pats | --keep-pats] [--revoke-sessions]（写 L0；原地恢复时由它触发世代变更）
  end
  opt 管理员决定让所有人重新登录（ADR-0033）
    PA->>C: admin recovery revoke-sessions --reason（或控制台恢复页按钮）→ 全局撤销条目 ALL(issued_before=now)
  end
  PA->>C: admin recovery report / 控制台恢复页 → 复核主体；收养、收养并重建或保留无记录对象；处置 RecoveryReviewRequired
```

要点：
- 会话与 token 不自动作废（0.6.1，所有者裁决 13，ADR-0033）：恢复点之后被撤销的会话与短期 token 在管理员执行 `revoke-sessions` 之前可能复活（所有者接受）；计划内切换因此对用户透明。
- 不需要任何人工步骤就能保证：读取方不会带着旧位置续传（旧世代位置一律回退到全量快照）、无记录的卷与快照对象不会被删除（ADR-0027）、基于时间的策略不会立即在回退后的状态上生成新墓碑（`deletion_not_before`）。
- 恢复期间：已建立的连接不中断；用户不需要重新登录；Shard 对账完成前（含停止并删除无记录实例）拒绝该 Shard 上的新建、启动与恢复（`UNAVAILABLE/SHARD_RECONCILING`，0.6.3，ADR-0036）；不需要重新部署任何 Gateway 或 Agent（个别 Shard 的凭据在恢复点之后被轮换过时，只处置该 Shard）。
- 回灌只会多拒绝、不会放宽；超过撤销保留期或读取方都已重启时回灌不完整，告警提示执行 `begin --revoke-all-pats`；平台内的收紧变更本身（用户状态、成员、角色绑定）在报告中列为需复核的主体，IdP 管理的用户由目录同步纠正。
- 恢复点之后的审计事件可能丢失，按所有者 2026-10-21 裁决作为已接受风险（ADR-0030 决策 11）。

## 14. 跨 realm 迁移（FR-IAM-016，UC-013；0.7.0 新增，ADR-0037 决策 7）

```mermaid
sequenceDiagram
  autonumber
  actor A as 管理员（platform-admin 或 MANUAL 的 platform-user-admin）
  participant S as server (iam)
  participant T as tenancy（同进程）
  participant DB as PostgreSQL
  participant N as Notifier（controller）

  A->>S: MigrateUserRealm{user_id, target_realm, target_subject?, target_username?, reason}
  S->>S: 授权 user.realm.migrate（IDP_MAPPING 平台绑定中已剔除）；非 platform-admin → TargetGuard.CheckTarget
  S->>DB: BEGIN；SELECT … FROM users WHERE id=:u FOR UPDATE；SELECT … FROM identities WHERE user_id=:u FOR UPDATE
  S->>S: 前置：非本人；非 DEACTIVATED；目标 realm 存在且未删除；外部目标有 target_subject、local 目标无；已在目标 realm 且一致 → already_migrated（COMMIT，无写入）
  S->>DB: 冲突检查：目标 realm 中 username / primary_email（非 DEACTIVATED）与 (target_realm, target_subject) 的 Identity
  alt 任一冲突或前置失败
    S-->>A: 对应错误码；ROLLBACK（无任何写入）
  else 通过
    S->>DB: DELETE 源 Identity（源为 local 时 DELETE local_credentials）；INSERT 目标 Identity(link_method=REALM_MIGRATION)；目标为 local 时 INSERT local_credentials(password_hash=NULL) 并生成一次性设置密码链接
    S->>DB: UPDATE users SET realm, username[, suspension_source=MANUAL 若原为 IDP_DEPROVISIONED]
    S->>DB: UPDATE sessions / personal_access_tokens SET revoked_at；RevocationWriter.Write(kind=user, issued_before=now)
    S->>T: MappingApplier.RemoveProviderMappings(tx, u, 源 realm)
    T->>DB: DELETE memberships / role_bindings WHERE source=IDP_MAPPING AND source_provider_id=源 realm；撤销条目同事务写入；outbox tenancy.membership.changed / role_binding.changed
    S->>DB: outbox iam.user.realm_migrated；审计 user.realm.migrated（告警级）；COMMIT
    S-->>A: User（realm、username、qualified_username 已更新）、撤销与删除计数[、password_setup_url]
    N->>N: 消费 iam.user.realm_migrated → 发往该用户已验证邮箱（FR-OBS-010 (6)；无则记 NO_VERIFIED_EMAIL）
  end
```

要点：
- 原地改挂：User ID 不变，工作空间、个人 Team、`MANUAL` 成员身份与角色绑定、SSH 公钥不受影响；目标 Identity 由管理员显式给出，平台不按用户名或邮箱推断（ADR-0037 备选 D 不采用）。
- 全部写入在一个事务内，不调用 IdP 或其他外部系统；失败即回滚，用户保持原状（INV-IAM-011）。
- 与登录并发：二者按 `users` → `identities` 串行；先提交的登录所建会话被迁移撤销，后到的登录看到源 Identity 已删除而按"不存在"处理（JIT 新建或拒绝）。
- 已建立的 IDE/SSH 连接由 Supervisor 会话守卫在撤销条目到达后 ≤ 60 s 内关闭（INV-IAM-003）；运行中的工作空间不停止。
