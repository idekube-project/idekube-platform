# 子系统规格：身份与认证（identity）

| 项目 | 值 |
|---|---|
| 标题 | identity 子系统规格 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-IAM-*](../../01-requirements/functional-requirements.md#iam-身份与认证), [ADR-0002](../../03-architecture/adr/ADR-0002-identity-provider-abstraction.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [domain-model §身份上下文](../../02-domain/domain-model.md), [state-machines §3](../../02-domain/state-machines.md) |

## 1. 目的

为平台提供统一的用户身份、认证（多 IdP）、会话与令牌、服务身份，并向其他子系统提供 `Principal` 解析。实现 FR-IAM-001 ~ FR-IAM-013。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| IdP 配置管理与 Identity Broker（state/nonce/PKCE、回调处理） | Team 成员与角色（tenancy） |
| User / Identity / Session / PAT / SSHPublicKey / ServiceIdentity 的所有权与存储 | 权限判定（tenancy 的 authz 服务；identity 只提供 Principal） |
| 本地账号（密码、锁定、重置、TOTP P2） | IdP 本身的实现（插件） |
| JWT 签名密钥管理与 JWKS 发布 | 工作空间访问 token 的**授权**（由 tenancy 判定后，identity 负责签发） |
| IdP 组映射的**执行**（调用 tenancy 的 `SyncMappedMemberships`） | — |
| 认证相关审计事件 | — |

**宿主进程**：idekube-server。

## 3. 内部组件

```mermaid
flowchart LR
  subgraph identity
    BROKER[Identity Broker<br/>登录流程编排]
    IDPREG[IdP Registry<br/>加载/健康检查 identity.provider.v1 插件]
    USERSVC[User Service<br/>User/Identity CRUD, 状态机]
    SESSION[Session Service<br/>签发/刷新/撤销, JWKS]
    PAT[Token Service<br/>PAT, 服务身份凭据]
    LOCAL[Local IdP (内置插件)<br/>Argon2id, 锁定]
    OIDC[OIDC IdP (内置插件)]
    SSHKEYS[SSH Key Service]
    PRINCIPAL[Principal Resolver<br/>中间件使用]
  end
  BROKER --> IDPREG --> LOCAL & OIDC
  BROKER --> USERSVC --> SESSION
  PRINCIPAL --> SESSION & PAT
```

## 4. 拥有的数据

| 表 | 关键列 | 索引/约束 |
|---|---|---|
| `users` | id, username, primary_email, display_name, status, personal_team_id, last_login_at | `UNIQUE(username)`, `UNIQUE(lower(primary_email))` |
| `identities` | id, user_id, provider_id, subject, email, email_verified, raw_claims_enc, last_used_at | `UNIQUE(provider_id, subject)` (INV-IAM-001) |
| `identity_providers` | id, type, display_name, enabled, "order", config_enc, link_by_email, allow_signup, allowed_email_domains[], group_mappings jsonb, health | — |
| `sessions` | id, user_id, identity_id, refresh_token_hash, created_at, last_seen_at, expires_at, ip, user_agent, revoked_at | `INDEX(user_id)`, `INDEX(expires_at)` |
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
| JIT 供应 | 创建 User + 调用 tenancy 创建个人 Team（同事务） | FR-IAM-007, FR-TEN-007 |
| 会话 | access JWT（ES256，15 min，claims: `sub`, `sid`, `typ=access`, `exp`）+ refresh（opaque, 32 B random, 哈希存储）；滑动过期 | FR-IAM-004 |
| PAT | `idk_pat_<prefix>_<random>`；scopes 为权限字符串子集；校验时更新 `last_used_at`（节流 1 min） | FR-IAM-005 |
| 本地账号 | Argon2id (m=64MiB, t=3, p=4)；5 次失败锁 15 min [Assumption]；管理员重置生成一次性链接 | FR-IAM-006 |
| 用户状态 | `suspend`/`unsuspend`/`deactivate` → 写 revocations、发事件 `iam.user.status.changed` | FR-IAM-008 |
| 组映射 | 登录后调用 `tenancy.SyncMappedMemberships(userId, groups[])` | FR-IAM-009 |
| SSH 公钥 | 校验格式（ed25519/rsa≥2048/ecdsa），计算 SHA256 指纹 | FR-IAM-011 |
| 服务身份 | Agent 注册凭据（经 runtime 子系统调用签发）、Supervisor 实例 token（JWT, `aud=instance:<id>`, 与实例同寿）、Gateway 服务凭据 | FR-IAM-012 |
| 工作空间访问 token 签发 | `IssueWorkspaceAccessToken(principal, wsId, teamId, roleSnapshot)` → JWT(`aud=ws:<id>`, 24 h) | FR-NET-003 |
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
  bootstrapAdmin:                                # 仅首次启动生效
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
      groupMappings:
        - group: platform-devs
          team: platform-team
          role: member
```

## 7. 依赖

| 依赖 | 用途 |
|---|---|
| tenancy | 创建个人 Team；同步组映射；获取 Team 角色快照（签发 ws token） |
| plugin-framework | 加载 `identity.provider.v1` 插件 |
| crypto/KeyProvider | 加密 `config_enc`、`raw_claims_enc`、签名私钥 |
| observability | 审计事件 `auth.*`、`user.*`、`token.*` |
| PostgreSQL | 存储 |

## 8. 生命周期

- 启动：加载签名密钥（无则生成）；加载 IdP 配置（文件 + DB 合并，DB 优先）；初始化插件；bootstrap admin（若 `users` 为空）。
- 运行：每 30 s 健康检查 IdP；每 1 h 清理过期 `login_attempts`/`sessions`；每 24 h 检查签名密钥轮换。
- 关闭：优雅完成进行中的请求；无需额外持久化。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| IdP 不可达 | 该 IdP `health=UNHEALTHY`，登录页隐藏；已有会话不受影响；审计 `auth.provider.unhealthy` |
| KeyProvider 不可用（启动） | fail-closed，进程退出 |
| DB 不可用 | 认证请求 503；Gateway 本地验签继续（NFR-AVL-002） |
| 签名密钥泄露 | 运维执行 `idekube admin keys rotate --revoke-all`：新 key + 全部 session 撤销 |
| 刷新 token 重放 | 检测到已轮换的 refresh 再次使用 → 撤销整条 session 链（refresh token rotation + reuse detection） |

## 10. 并发规则

- 同一 `login_attempt.state` 只能被消费一次（`DELETE ... RETURNING`）。
- JIT 创建用户使用 `INSERT ... ON CONFLICT (provider_id, subject) DO NOTHING` + 重读，避免并发首登重复建户。
- refresh token 旋转在事务中以 `sessions` 行锁执行。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_auth_login_total` | counter | provider, outcome(success/denied/failed) |
| `idekube_auth_login_duration_seconds` | histogram | provider |
| `idekube_auth_sessions_active` | gauge | — |
| `idekube_auth_idp_health` | gauge(0/1) | provider |
| `idekube_auth_token_validations_total` | counter | kind(access/pat/service), outcome |

审计事件：`auth.login.success|denied|failed`, `auth.logout`, `auth.session.revoked`, `auth.identity.linked|unlinked`, `token.pat.created|revoked`, `user.created|suspended|unsuspended|deactivated`, `sshkey.added|removed`, `idp.created|updated|deleted`.

## 12. 验收标准（指针）

见 [acceptance-criteria.md](../../05-verification/acceptance-criteria.md) 中 AC-IAM-*。
