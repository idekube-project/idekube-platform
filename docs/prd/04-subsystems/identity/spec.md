# 子系统规格：身份与认证（identity）

| 项目 | 值 |
|---|---|
| 标题 | identity 子系统规格 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-IAM-*](../../01-requirements/functional-requirements.md#iam-身份与认证), [ADR-0002](../../03-architecture/adr/ADR-0002-identity-provider-abstraction.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0013](../../03-architecture/adr/ADR-0013-idp-one-way-sync.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md), [ADR-0019](../../03-architecture/adr/ADR-0019-binaries-and-naming.md), [domain-model §身份上下文](../../02-domain/domain-model.md), [state-machines §3](../../02-domain/state-machines.md) |

## 1. 目的

为平台提供统一的用户身份、认证（多 IdP）、会话与令牌、服务身份，并向其他子系统提供 `Principal` 解析；执行从 IdP 到平台的单向同步（ADR-0013）。实现 FR-IAM-001 ~ FR-IAM-014。

> 0.3.0 变更：依据 OQ-011 裁决加入 IdP 单向同步（登录时 + 周期目录同步）、Identity 停用状态、IdP 级 `sessionMaxAge`；Gateway 服务凭据按 Shard 签发（ADR-0011）。
> 0.3.3 变更：依 ADR-0017——用户管理按 `user.*` 权限委派（目标规则与最后一个平台管理员守卫经 tenancy `GrantGuard`），新增 `UpdateUser`，删除 `GrantPlatformRole` 门面；组映射扩展到附加角色与（静态 flag 开启时的）平台角色，映射配置随调用传给 tenancy；工作空间访问令牌使用 `AccessSnapshot`。
> 0.3.5 变更：宿主进程改用组件名；签名密钥泄露的应急操作改为平台侧运维子命令 `idekube-platform admin keys rotate --revoke-all`（ADR-0019）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| IdP 配置管理与 Identity Broker（state/nonce/PKCE、回调处理） | Team 成员与角色（tenancy） |
| User / Identity / Session / PAT / SSHPublicKey / ServiceIdentity 的所有权与存储 | 权限判定（tenancy 的 authz 服务；identity 只提供 Principal） |
| 本地账号（密码、锁定、重置、TOTP P2） | IdP 本身的实现（插件） |
| JWT 签名密钥管理与 JWKS 发布 | 工作空间访问 token 的**授权**（由 tenancy 判定后，identity 负责签发） |
| IdP 单向同步的**执行**：登录时与周期目录同步更新 Identity 属性/组快照、停用检测与处置（Identity `DISABLED` → 必要时 User `SUSPENDED`）、安全阀；组映射的应用委托 tenancy `SyncMappedMemberships` | Membership 的增删改与冲突规则（tenancy，INV-TEN-014） |
| 认证相关与同步相关审计事件 | 向 IdP 回写、SCIM 入站供应（NG-012） |

**宿主进程**：server（登录、会话、API）；controller（目录同步任务，仅在持有 `global_lease` 的副本上运行，ADR-0013）。

## 3. 内部组件

```mermaid
flowchart LR
  subgraph identity
    BROKER[Identity Broker<br/>登录流程编排]
    IDPREG[IdP Registry<br/>加载/健康检查 identity.provider.v1 插件]
    USERSVC[User Service<br/>User/Identity CRUD, 状态机]
    SESSION[Session Service<br/>签发/刷新/撤销, JWKS]
    PAT[Token Service<br/>PAT, 服务身份凭据]
    LOCAL["Local IdP (内置插件)<br/>Argon2id, 锁定"]
    OIDC["OIDC IdP (内置插件)"]
    SSHKEYS[SSH Key Service]
    PRINCIPAL[Principal Resolver<br/>中间件使用]
    DIRSYNC["Directory Sync（controller）<br/>周期全量拉取 · 停用检测 · 安全阀"]
  end
  BROKER --> IDPREG --> LOCAL & OIDC
  DIRSYNC --> IDPREG
  DIRSYNC --> USERSVC
  BROKER --> USERSVC --> SESSION
  PRINCIPAL --> SESSION & PAT
```

## 4. 拥有的数据

| 表 | 关键列 | 索引/约束 |
|---|---|---|
| `users` | id, username, primary_email, display_name, status, personal_team_id, last_login_at | `UNIQUE(username)`, `UNIQUE(lower(primary_email))` |
| `identities` | id, user_id, provider_id, subject, email, email_verified, raw_claims_enc, **status**（`ACTIVE`\|`DISABLED`）, **groups[]**, **last_synced_at**, last_used_at | `UNIQUE(provider_id, subject)` (INV-IAM-001)；`INDEX(provider_id, status)` |
| `identity_providers` | id, type, display_name, enabled, "order", config_enc, link_by_email, allow_signup, allowed_email_domains[], group_mappings jsonb（含 `additionalRoles`）, **platform_role_mappings jsonb**（0.3.3）, **directory_sync jsonb**（enabled, interval, maxDeprovisionRatio）, **session_max_age**, health | 映射校验：基础角色 ∈ {admin, member, auditor}；`additionalRoles` 为 TEAM 作用域非基础角色；平台映射仅当 `allowPlatformRoles=true` 时可写，角色为 PLATFORM 作用域、≠ `platform-admin`、不含 `role.assign`/`role.manage`（ADR-0017 决策 7） |
| `idp_sync_runs` | id, provider_id, trigger（`SCHEDULED`\|`MANUAL`）, status（`RUNNING`\|`SUCCEEDED`\|`FAILED`\|`DEPROVISION_HELD`）, started_at, finished_at, entries_seen, identities_updated, memberships_changed, conflicts, deprovision_candidates, deprovisioned, error | `INDEX(provider_id, started_at desc)`；保留 90 天 [Assumption] |
| `sessions` | id, user_id, identity_id, refresh_token_hash, created_at, last_seen_at, expires_at（绝对过期 = min(全局 `refreshAbsoluteTTL`, 该 IdP `sessionMaxAge`)）, ip, user_agent, revoked_at | `INDEX(user_id)`, `INDEX(expires_at)` |
| `personal_access_tokens` | id, user_id, name, token_hash, prefix, scopes[], expires_at, last_used_at, revoked_at | `UNIQUE(token_hash)` |
| `ssh_public_keys` | id, user_id, name, public_key, fingerprint | `UNIQUE(fingerprint)` |
| `service_identities` | id, kind, subject_ref, credential_hash, scopes[], expires_at, rotated_from | `INDEX(kind, subject_ref)` |
| `local_credentials` | user_id, password_hash, failed_attempts, locked_until, totp_secret_enc, password_changed_at | PK(user_id) |
| `login_attempts` | state, provider_id, pkce_verifier_enc, nonce, redirect_to, created_at, expires_at | TTL 10 min |
| `signing_keys` | kid, alg, public_key, private_key_enc, created_at, retired_at | 轮换：新 key 签发，旧 key 保留验签 7 天 |
| `revocations` | id(serial), kind(session/pat/user), ref_id, revoked_at | Gateway 增量拉取游标 |

## 5. 功能能力

| 能力 | 说明 | FR |
|---|---|---|
| 多 IdP 登录 | 重定向流（OIDC/SAML/GitHub/GitLab）与凭据流（local/LDAP）统一编排 | FR-IAM-001/002 |
| 身份关联 | `linkByEmail`、手动关联（需对第二 IdP 完成一次认证）、解绑（保留 ≥1，INV-IAM-002） | FR-IAM-003 |
| JIT 供应 | 创建 User + 调用 tenancy 创建个人 Team（同事务）；目录同步不预创建用户 [Assumption，OQ-030] | FR-IAM-007, FR-TEN-007 |
| 会话 | access JWT（ES256，15 min，claims: `sub`, `sid`, `typ=access`, `exp`）+ refresh（opaque, 32 B random, 哈希存储）；滑动过期 | FR-IAM-004 |
| PAT | `idk_pat_<prefix>_<random>`；scopes 为权限字符串子集；校验时更新 `last_used_at`（节流 1 min） | FR-IAM-005 |
| 本地账号 | Argon2id (m=64MiB, t=3, p=4)；5 次失败锁 15 min [Assumption]；管理员重置（`user.password.reset`，仅 platform-admin）生成一次性链接 | FR-IAM-006 |
| 用户状态 | `suspend`/`unsuspend`/`deactivate` → 写 revocations、发事件 `iam.user.status.changed`；挂起/注销前在同一事务调用 `GrantGuard.EnsureNotLastPlatformAdmin` | FR-IAM-008, INV-TEN-017 |
| 用户管理授权 | 每个 `UserAdminService` RPC 声明 `user.*` 权限（FR-TEN-020）；调用者非 platform-admin 时，写操作先经 `GrantGuard.CheckTarget`（目标平台权限 ⊆ 调用者平台权限）；`UpdateUser` 改 `primary_email` 需 `user.email.update` 且新值为该用户某个 `ACTIVE`、已验证 Identity 的邮箱 [Assumption，OQ-040] | FR-ADM-006, FR-TEN-021 |
| 登录时同步 | 登录成功后在同一事务内：以 `ExternalIdentity` 更新 Identity 属性与组快照（并置 `ACTIVE`）→ 调用 `tenancy.SyncMappedMemberships(tx, {userId, providerId, groups[], teamMappings, platformRoleMappings})`（`allowPlatformRoles=false` 时 `platformRoleMappings` 传空）；`User.primaryEmail` 不被改写 | FR-IAM-009 |
| 目录同步 | 仅对 `supports_directory_sync=true` 且 `directorySync.enabled` 的 IdP：controller 全局任务按周期/手动触发调用 `ListDirectory`；**只有完整拉取成功才进入停用步骤**；逐用户短事务更新 Identity 与映射；拟停用比例 > `maxDeprovisionRatio` → `DEPROVISION_HELD` 并告警，持有 `idp.sync` 者确认后执行；停用会使最后一个 `ACTIVE` platform-admin 归零时跳过该用户并告警（INV-TEN-017）；运行结果写 `idp_sync_runs` | FR-IAM-014, ADR-0013 |
| 停用处置 | Identity 在目录中缺失或 `disabled` → `DISABLED`（不可用于登录）；用户无 `ACTIVE` Identity → `SUSPENDED`（reason `IdpDeprovisioned`，复用"用户状态"能力的撤销与停止）；目录恢复 → Identity `ACTIVE`，User 不自动解除挂起 [Assumption，OQ-029] | FR-IAM-014 |
| IdP 会话最长存活 | IdP 级 `sessionMaxAge`：无目录同步能力的 IdP 默认 24 h [Assumption，OQ-029]，其签发的会话到期须经 IdP 重新登录 | FR-IAM-014 |
| SSH 公钥 | 校验格式（ed25519/rsa≥2048/ecdsa），计算 SHA256 指纹 | FR-IAM-011 |
| 服务身份 | Agent 注册凭据（按 Shard 签发，`subjectRef=shardId`，同一 Shard 的活跃与备用 Agent 共享，经 runtime 子系统调用签发，可轮换；0.3.4，ADR-0018）、Supervisor 实例 token（JWT, `aud=instance:<id>`, 与实例同寿）、Gateway 服务凭据（按 Shard 签发，`subjectRef=shardId`，由 runtime 在创建 Shard 时调用签发，可轮换，ADR-0011） | FR-IAM-012, FR-NET-011, FR-RT-013 |
| 工作空间访问 token 签发 | `IssueWorkspaceAccessToken(principal, wsId, teamId, accessSnapshot)` → JWT(`aud=ws:<id>`, 24 h, `roles[]`) | FR-NET-003 |
| Principal 解析 | Cookie/Bearer → `Principal{type: USER|SERVICE|ANONYMOUS, id, sessionId?, scopes?, status}`；检查 revocations（内存缓存 + 版本号） | — |

## 6. 配置项

```yaml
auth:
  issuer: https://console.example.com          # JWT iss
  accessTokenTTL: 15m
  refreshIdleTTL: 168h                          # 7d [Assumption]
  refreshAbsoluteTTL: 720h                      # 30d [Assumption]
  workspaceTokenTTL: 24h
  cookie:
    name: idk_session
    domain: console.example.com
    secure: true
    sameSite: lax
  signingKeyRotationInterval: 720h
  local:
    enabled: true
    allowSelfSignup: false
    passwordPolicy: { minLength: 12, requireMixedCase: true, requireDigit: true }
    lockout: { threshold: 5, duration: 15m }
  groupMapping:
    allowPlatformRoles: false                    # 静态：只能经配置文件/环境变量设置，API 不可改（ADR-0017 决策 7）
  bootstrapAdmin:                                # 仅首次启动生效；经 tenancy 授予 platform-admin 平台角色绑定
    username: admin
    email: admin@example.com
    passwordRef: ${env:IDEKUBE_BOOTSTRAP_PASSWORD}
  providers:                                     # 也可通过 API 动态管理
    - id: corp-oidc
      type: oidc
      displayName: "Corp SSO"
      enabled: true
      linkByEmail: true
      allowSignup: true
      allowedEmailDomains: [example.com]
      config:
        issuer: https://login.example.com
        clientId: idekube
        clientSecret: ${env:OIDC_CLIENT_SECRET}
        scopes: [openid, profile, email, groups]
        groupsClaim: groups
      sessionMaxAge: 24h                         # 无目录同步能力的 IdP 默认 24h [Assumption，OQ-029]
      groupMappings:
        - group: platform-devs
          team: platform-team
          role: member                           # 基础角色：admin | member | auditor（不可映射 owner）
          additionalRoles: [workspace-operator]  # P2：TEAM 作用域非基础角色
      platformRoleMappings:                      # P2：仅 groupMapping.allowPlatformRoles=true 时允许
        - group: hr-ops
          role: platform-user-admin              # 不可映射 platform-admin 及含 role.assign/role.manage 的角色
    - id: corp-ldap
      type: ldap                                 # 插件声明 supports_directory_sync
      displayName: "Corp LDAP"
      enabled: true
      linkByEmail: true
      config: { ... }
      directorySync:
        enabled: true
        interval: 1h                             # [Assumption]
        maxDeprovisionRatio: 0.1                 # [Assumption]
      groupMappings:
        - group: cn=backend,ou=groups,dc=example,dc=com
          team: platform-backend
          role: member
```

## 7. 依赖

| 依赖 | 用途 |
|---|---|
| tenancy | 创建个人 Team；应用组映射（`MappingSyncer`，登录时与目录同步）；获取 `AccessSnapshot`（签发 ws token）；`GrantGuard`（目标规则、最后一个平台管理员）；平台角色授予（bootstrap admin） |
| runtime | 创建/轮换 Shard 时请求签发 Gateway 服务凭据 |
| plugin-framework | 加载 `identity.provider.v1` 插件 |
| crypto/KeyProvider | 加密 `config_enc`、`raw_claims_enc`、签名私钥 |
| observability | 审计事件 `auth.*`、`user.*`、`token.*` |
| PostgreSQL | 存储 |

## 8. 生命周期

- 启动：加载签名密钥（无则生成）；加载 IdP 配置（文件 + DB 合并，DB 优先）；初始化插件；bootstrap admin（若 `users` 为空）。
- 运行：每 30 s 健康检查 IdP；每 1 h 清理过期 `login_attempts`/`sessions`；每 24 h 检查签名密钥轮换。
- 目录同步（controller）：获得 `global_lease` 后为每个启用目录同步的 IdP 调度运行；失去租约时中止进行中的运行（已提交的逐用户事务保留，运行记为 `FAILED`，下次全量重做——各步骤幂等）。
- 关闭：优雅完成进行中的请求；无需额外持久化。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| IdP 不可达 | 该 IdP `health=UNHEALTHY`，登录页隐藏；已有会话不受影响；审计 `auth.provider.unhealthy` |
| KeyProvider 不可用（启动） | fail-closed，进程退出 |
| DB 不可用 | 认证请求 503；Gateway 本地验签继续（NFR-AVL-002） |
| 签名密钥泄露 | 运维在可访问 DB 与 KEK 的环境中执行 `idekube-platform admin keys rotate --revoke-all`（平台侧运维子命令，不经公开 API，ADR-0019）：新 key + 全部 session 撤销 |
| 刷新 token 重放 | 检测到已轮换的 refresh 再次使用 → 撤销整条 session 链（refresh token rotation + reuse detection） |
| 目录同步时 IdP 不可达 / 分页中断 / 返回错误 | 本次运行 `FAILED`，**不做任何停用**（已完成的属性与映射更新保留）；指标与告警；下周期重试（FS-029） |
| 目录拉取完整但拟停用比例超阈值 | 停用步骤挂起（`DEPROVISION_HELD`），其余更新照常；告警；等待 platform-admin 确认或下次运行比例恢复正常 |
| 非 platform-admin 对权限更高的用户执行写操作 | `PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR` |
| 挂起/注销最后一个 `ACTIVE` platform-admin | `FAILED_PRECONDITION/LAST_PLATFORM_ADMIN`（目录同步：跳过并告警） |
| `allowPlatformRoles=false` 时写入平台映射 | `FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED`；已存在的映射配置在同步时被忽略（传空），其产生的绑定被删除 |
| 插件未实现 `ListDirectory` | `supports_directory_sync=false`，配置 `directorySync.enabled=true` 时校验失败（`IAM_DIRECTORY_SYNC_UNSUPPORTED`） |

## 10. 并发规则

- 同一 `login_attempt.state` 只能被消费一次（`DELETE ... RETURNING`）。
- JIT 创建用户使用 `INSERT ... ON CONFLICT (provider_id, subject) DO NOTHING` + 重读，避免并发首登重复建户。
- refresh token 旋转在事务中以 `sessions` 行锁执行。
- 目录同步与登录时同步可能并发作用于同一用户：两者都在短事务内以 `identities` 行锁更新属性，并由 tenancy 以幂等差集应用映射；后提交者以其时刻 IdP 返回的组为准（单向同步，最终一致）。
- 同一 IdP 同时只有一个目录同步运行（`global_lease` 持有者唯一）；手动触发在已有运行时返回 `IAM_DIRECTORY_SYNC_IN_PROGRESS`。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_auth_login_total` | counter | provider, outcome(success/denied/failed) |
| `idekube_auth_login_duration_seconds` | histogram | provider |
| `idekube_auth_sessions_active` | gauge | — |
| `idekube_auth_idp_health` | gauge(0/1) | provider |
| `idekube_auth_token_validations_total` | counter | kind(access/pat/service), outcome |
| `idekube_idp_sync_runs_total` | counter | provider, outcome(succeeded/failed/held) |
| `idekube_idp_sync_duration_seconds` | histogram | provider |
| `idekube_idp_sync_deprovisioned_total` | counter | provider |
| `idekube_idp_sync_last_success_timestamp_seconds` | gauge | provider |

审计事件：`auth.login.success|denied|failed`, `auth.logout`, `auth.session.revoked`, `auth.identity.linked|unlinked`, `auth.identity.disabled|enabled`, `token.pat.created|revoked`, `user.created|updated|suspended|unsuspended|deactivated`（`suspended` 含 reason `IdpDeprovisioned`；`updated` 含字段差异）, `user.password.reset`, `sshkey.added|removed`, `idp.created|updated|deleted`, `idp.sync.started|completed|failed|held|deprovision_confirmed|deprovision_skipped`, `gateway.credential.issued|rotated`.

## 12. 验收标准（指针）

见 [acceptance-criteria.md](../../05-verification/acceptance-criteria.md) 中 AC-IAM-*。

## 13. 开放问题

- OQ-029：IdP 停用的处置与传播延迟（默认：Identity `DISABLED`，无可用 Identity 时 User `SUSPENDED` 且不自动解除；无目录能力的 IdP `sessionMaxAge` 24 h）。
- OQ-030：目录同步是否预创建用户；组映射可否授予 `owner`（默认：不预创建；不可映射 owner）。
- OQ-040：`primaryEmail` 修改是否限于该用户已关联且已验证的 Identity 邮箱（默认：是）。
