# 子系统规格：身份与认证（identity）

| 项目 | 值 |
|---|---|
| 标题 | identity 子系统规格 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [FR-IAM-*](../../01-requirements/functional-requirements.md#iam-身份与认证), [ADR-0002](../../03-architecture/adr/ADR-0002-identity-provider-abstraction.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0013](../../03-architecture/adr/ADR-0013-idp-one-way-sync.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md), [ADR-0019](../../03-architecture/adr/ADR-0019-binaries-and-naming.md), [ADR-0037](../../03-architecture/adr/ADR-0037-realm-isolated-identity.md), [domain-model §身份上下文](../../02-domain/domain-model.md), [state-machines §3](../../02-domain/state-machines.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096、OQ-098）：§5 服务身份 RPC 的声明式 subject 作用域 decided，附加实现要求为 subject 解析器按种类批量查询（ADR-0017 补充 0.7.3）；`revocations` 的外部位置规则 decided。
> 0.7.2 变更（所有者 2026-10-31 批准的新配置键与 MS-00 审查修复）：§6 新增 `auth.trustedProxyHeader`（只采用声明的一族转发头，ADR-0021 补充 0.7.2）；§5 Principal 增加 `Kind`（服务凭据种类，须与 service 声明的 principal 一致）与 `Unrestricted`（会话为 true；否则只有 `Scopes` 中的权限，`Scopes` 为空即无任何权限，连 IMPLICIT 权限也没有）；服务身份 RPC 的 subject 兜底与声明式方案（proposed，OQ-098，ADR-0017 补充 0.7.2）；`revocations` 的续传标记是外部位置时超前只回退全量（proposed，OQ-096）。
> 0.7.1 变更（MS-00 收尾）：§6 `auth.trustedProxies` 补记它同时决定客户端地址（所有者 2026-10-31 批准写入已实现的行为）；登录端点的错误仍为 HTTP 状态码，RPC 的错误 code 见 ADR-0008 补充 0.7.1。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"与用户名生成规则，ADR-0037）：每个身份源一个 realm（slug 即 IdP `id`，local 为 `local`）；`users.realm`，`username`/`primary_email` 改为 realm 内、非 `DEACTIVATED` 用户之间唯一；每个用户恰有一个 Identity（`UNIQUE(user_id)`）；删除 `link_by_email`、`email_authoritative`、自动关联、手动关联/解绑、`IdentityLinkGuard` 与 `PlatformRoleReader`；IdP 增加 `username_claim`（默认 `preferred_username`）与 JIT 用户名规范化与冲突规则；新增跨 realm 迁移 `MigrateUserRealm`（`user.realm.migrate`）；IdP 删除改为 realm 为空时的软删除；统一加锁顺序 `users` → `identities`。
> 0.6.7 变更（ADR-0017 补充 0.6.7）：管理员创建 local 账号（`CreateLocalUser`，`user.create`）；`local_credentials.password_hash` 可为空（设置密码前不能以密码登录）；配置 `identity.local.passwordLinkTTL`（创建与重置共用）；审计 `user.created` 增加 `method`。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：`users.primary_email_trust`、新表 `identity_settings`、`identity_providers` 删除 `email_verified_policy`，配置 `identity.settings`，审计 `user.primary_email.updated`、`identity.settings.updated`（ADR-0017 补充 0.6.6）。
> 0.6.3 变更（ADR-0035、REL-100）：删除 Gateway 服务凭据与上游访问令牌的描述；`revoke-sessions` 在写 `all` 条目的同一事务中把此前创建的会话置为已撤销，`all` 条目保留不短于 `refreshAbsoluteTTL`（ADR-0033 补充 0.6.3）。
> 0.6.1 变更（所有者裁决 13，ADR-0033）：撤销种类 `all` 不再在数据库世代变更时自动写入，只由平台管理员的 `admin recovery revoke-sessions`（或 `begin --revoke-sessions`）写入；iam 不再实现 `GenerationChangeHook`。
> 0.6.0 变更（所有者 2026-10-21 裁决 4，ADR-0030）：`revocations` 增加 `generation`，增量位置为 `(generation, txid, id)`；新增撤销种类 `all`（数据库世代变更时写入：此前签发的全部会话含刷新、工作空间访问 token 与隧道 token 失效，PAT 与服务凭据不受影响），由 db 的 `GenerationChangeHook` 在世代变更事务内经 `RevocationWriter` 写入；撤销回灌：server 在回灌窗口内接受 Gateway 与本进程撤销缓存提交的丢失条目并重新写入（`pat`/`session` 同时把 PAT 或会话置为已撤销），涉及用户与 Team 的条目列为需复核的主体；数据库恢复不再需要 `admin keys rotate --revoke-all` 与收紧事件重放（ADR-0022 决策 6 被取代）。
> 0.5.0 变更（所有者 issue #2/#4）：Gateway → 工作空间的最后一跳改为 workspace 生成的上游访问令牌（取代"Supervisor 实例 token"，ADR-0024/0026），本子系统不签发它；隧道 token（`aud=tunnel:<shardId>`）由本子系统的 `TokenIssuer` 签发（ADR-0026 决策 9）；数据库恢复时 `admin keys rotate --revoke-all` 与收紧事件重放见 ADR-0022。
## 1. 目的

为平台提供统一的用户身份、认证（多 IdP）、会话与令牌、服务身份，并向其他子系统提供 `Principal` 解析；执行从 IdP 到平台的单向同步（ADR-0013）。0.7.0 起身份按 realm 隔离：每个身份源（内置 local 与每个外部 IdP）是一个 realm，用户属于且只属于一个 realm，跨 realm 只经管理员迁移（ADR-0037）。实现 FR-IAM-001 ~ FR-IAM-016。

> 0.3.0 变更：依据 OQ-011 裁决加入 IdP 单向同步（登录时 + 周期目录同步）、Identity 停用状态、IdP 级 `sessionMaxAge`；Gateway 服务凭据按 Shard 签发（ADR-0011）。
> 0.3.3 变更：依 ADR-0017——用户管理按 `user.*` 权限委派（目标规则与最后一个平台管理员守卫经 tenancy `GrantGuard`），新增 `UpdateUser`，删除 `GrantPlatformRole` 门面；组映射扩展到附加角色与（静态 flag 开启时的）平台角色，映射配置随调用传给 tenancy；工作空间访问令牌使用 `AccessSnapshot`。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：撤销条目改由 tenancy 在授权相关事件的同一事务中经 iam 的 `RevocationWriter` 同步写入，删除 identity 对 `tenancy.authz.changed` 的消费（用户裁决 3，ARCH-073）；`revocations` 增加 `txid`，Gateway 与 server 的撤销读取以 `(txid, id)` 为位置、基于提交水位并周期全量校正（REL-065）；IdP 配置增加 `emailVerifiedPolicy`，由 platform-admin 决定对 `email_verified=false` 与不返回该声明的处理，默认显式 false 视为未验证（用户裁决 10，OQ-064 decided）；平台角色授予先锁 `users` 行再写绑定（REL-071 (a)）；每个 RPC 在定义行声明权限（ARCH-076）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：邮箱的已验证状态按 FR-IAM-015 确定（外部 IdP 一律为已验证；local 只有 platform-admin 或部署配置写入时为已验证），关闭 OQ-063；自动关联要求目标用户的 `primaryEmail` 已验证（REL-060），对映射之后的平台角色求值（ARCH-067），与平台角色授予在 `users` 行上串行化（REL-059，INV-IAM-009）；用户列表与详情返回 `primaryEmailVerified`；server 只在 `auth.consoleUrl` 的主机上签发与接受会话 cookie（REL-058）；`UpdateUser` 拆出 `UpdateUserPrimaryEmail`（ARCH-068）。
> 0.3.8 变更：授予平台角色时的 Identity 停用改为 tenancy 在授予事务内调用 iam 的 `IdentityLinkGuard`（ARCH-057、REL-048）；自动关联与停用经邮件通知（PR-038，FR-OBS-010）；会话 cookie 改为 host-only 的 `__Host-` cookie，删除 `auth.cookie.domain`，新增 `auth.consoleUrl` 并在启动时校验与 Shard 入口不重叠（REL-049，ADR-0021）；local 账号的 `email_verified` 语义（[Assumption，OQ-063]）；工作空间访问 token 的签发编排移到 gateway 模块的 `WorkspaceAccessIssuer`（ARCH-062 (c)）。
> 0.3.7 变更：Identity 记录 `linkMethod`，用户被授予平台角色时停用其经邮箱自动关联的 Identity（REL-048）；工作空间访问 token 的签发处理器位于组装层 `internal/server`（ADR-0020 补充 0.3.7，ARCH-043 (d)）；撤销条目只由 identity 消费 `tenancy.authz.changed` 写入（ARCH-048）；Supervisor 不持有控制面服务身份（ARCH-047）；KMS 中断期间的升级保护改为 `maxUnavailable=0` 加启动中进程 fail-closed（REL-045）；已验证邮箱供邮件通知使用（FR-OBS-010）。
> 0.3.6 变更：linkByEmail 自动关联增加守卫（`email_verified`、`emailAuthoritative`、目标用户无平台角色，REL-018/034）；IdP 重新启用后自动解封 `IDP_DEPROVISIONED` 挂起（OQ-029 decided）；映射移除安全阀与组声明缺失（REL-021）；IdP 映射配置写入经 tenancy 校验授予上界；撤销条目按粒度并带 `issuedBefore`（REL-020）；工作空间访问 token 带 `scope`（PR-017）；实例 token 的生命周期描述改为"待 Gateway 重审"（ARCH-019）；与 tenancy 的依赖改为 iam 定义的回调接口（ADR-0020）；平台侧运维子命令写 L0 审计（FR-ADM-008）。
> 0.3.5 变更：宿主进程改用组件名；签名密钥泄露的应急操作改为平台侧运维子命令 `idekube-platform admin keys rotate --revoke-all`（ADR-0019）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| IdP 配置管理（每个 IdP 即一个 realm）与 Identity Broker（state/nonce/PKCE、回调处理、JIT 用户名生成） | Team 成员与角色（tenancy） |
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
| `users` | id, realm（0.7.0：IdP `id`，local 为 `local`；只经跨 realm 迁移修改，ADR-0037）, username（0.7.0：DNS label 1~32 字符，创建后不可改，迁移可改）, primary_email, primary_email_trust（0.6.6：`UNSET`\|`TRUSTED`\|`UNTRUSTED`，默认 `UNSET`，FR-IAM-015）, display_name, status, suspension_source（`MANUAL`\|`IDP_DEPROVISIONED`，0.3.6）, suspend_reason, personal_team_id, last_login_at | 0.7.0（INV-IAM-010）：`UNIQUE(realm, username) WHERE status <> 'DEACTIVATED'`，`UNIQUE(realm, lower(primary_email)) WHERE status <> 'DEACTIVATED' AND primary_email <> ''`（取代全局 `UNIQUE(username)`、`UNIQUE(lower(primary_email))`）；`realm` 必须是已登记 IdP 的 `id` 或 `local`（写入时校验） |
| `identities` | id, user_id, provider_id, subject, email, email_verified（0.6.6 起不存储：外部 Identity 在读取时由 email_verified_claim 与 `identity_settings.email_verified_policy` 派生，local Identity 恒为 false，FR-IAM-015）, email_verified_claim（0.6.4：`TRUE`\|`FALSE`\|`ABSENT`，外部 IdP 最近一次登录或同步写入）, raw_claims_enc, **status**（`ACTIVE`\|`DISABLED`）, status_reason（如 `IdpDeprovisioned`；0.7.0 删除 `RelinkRequired`）, link_method（0.7.0：`JIT`\|`ADMIN`\|`REALM_MIGRATION`；`MANUAL`、`AUTO_EMAIL` 删除，ADR-0037）, **groups[]**, **last_synced_at**, last_used_at | `UNIQUE(provider_id, subject)` (INV-IAM-001)；`UNIQUE(user_id)`（0.7.0：每个用户恰有一个 Identity，且 `provider_id = users.realm`，INV-IAM-002）；`INDEX(provider_id, status)`；用户注销时删除其 Identity 行（审计保留 subject） |
| `identity_settings` | id（恒为 1）, email_verified_policy（0.6.6：`FOLLOW_IDP_CLAIM`（默认）\|`ALWAYS_VERIFIED`\|`NEVER_VERIFIED`，全局"是否信任 OIDC"，FR-IAM-015，ADR-0017 补充 0.6.6）, updated_at | 单行；首次启动以静态配置 `identity.settings.emailVerifiedPolicy` 初始化，此后以 DB 为准 |
| `identity_providers` | id（0.7.0：即 realm slug，DNS label 1~32 字符，不可变；`local` 保留给内置本地账号源）, type, display_name, enabled, "order", config_enc（0.7.0 删除 link_by_email、email_authoritative，ADR-0037）（0.6.6 删除 email_verified_policy：移到 `identity_settings`）, username_claim（0.7.0：默认 `preferred_username`，外部 IdP 适用）, deleted_at（0.7.0：软删除，slug 不复用）, allow_signup, allowed_email_domains[], group_mappings jsonb（含 `additionalRoles`）, **platform_role_mappings jsonb**（0.3.3）, **directory_sync jsonb**（enabled, interval, maxDeprovisionRatio, maxMappingRemovalRatio（0.3.6））, **session_max_age**, health | 映射校验：基础角色 ∈ {admin, member, auditor}；`additionalRoles` 为 TEAM 作用域非基础角色；平台映射仅当 `allowPlatformRoles=true` 时可写，角色为 PLATFORM 作用域、≠ `platform-admin`、不含 `role.assign`/`role.manage` 与任何不可委派权限（ADR-0017 决策 7 与补充 0.3.6）；写入时经 tenancy `CheckMappingGrant` 执行授予上界 |
| `idp_sync_runs` | id, provider_id, trigger（`SCHEDULED`\|`MANUAL`）, status（`RUNNING`\|`SUCCEEDED`\|`FAILED`\|`DEPROVISION_HELD`\|`MAPPING_REMOVAL_HELD`）, started_at, finished_at, entries_seen, identities_updated, memberships_changed, mapping_removal_candidates, conflicts, deprovision_candidates, deprovisioned, error | `INDEX(provider_id, started_at desc)`；保留 90 天 [Assumption] |
| `sessions` | id, user_id, identity_id, refresh_token_hash, created_at, last_seen_at, expires_at（绝对过期 = min(全局 `refreshAbsoluteTTL`, 该 IdP `sessionMaxAge`)）, ip, user_agent, revoked_at | `INDEX(user_id)`, `INDEX(expires_at)` |
| `personal_access_tokens` | id, user_id, name, token_hash, prefix, scopes[], expires_at, last_used_at, revoked_at | `UNIQUE(token_hash)` |
| `ssh_public_keys` | id, user_id, name, public_key, fingerprint | `UNIQUE(fingerprint)` |
| `service_identities` | id, kind, subject_ref, credential_hash, scopes[], expires_at, rotated_from | `INDEX(kind, subject_ref)` |
| `local_credentials` | user_id, password_hash（0.6.7：可为空——管理员创建后、经一次性链接设置密码前为空，此时不能以密码登录）, failed_attempts, locked_until, totp_secret_enc, password_changed_at | PK(user_id) |
| `login_attempts` | state, provider_id, pkce_verifier_enc, nonce, redirect_to, created_at, expires_at | TTL 10 min |
| `signing_keys` | kid, alg, public_key, private_key_enc, created_at, retired_at | 轮换：新 key 签发，旧 key 保留验签 7 天 |
| `revocations` | id（ULID）, generation（`bigint DEFAULT idk_db_generation()`，0.6.0）, txid（`xid8 DEFAULT pg_current_xact_id()`，0.4.0）, kind（`session`/`pat`/`user`/`user_team`/`team`/`workspace`，0.3.6 扩展，REL-020；`all`，0.6.0；0.6.1 起只由 `admin recovery revoke-sessions` 写入，ADR-0033）, reapplied（0.6.0：由回灌写入）, ref_id, ref_id2（`user_team` 时为 teamId）, issued_before, revoked_at | `INDEX(generation, txid, id)`（0.7.1 随三元组位置更正）；只经 `RevocationWriter` 写入（iam 的代码；tenancy 在授权相关事件的事务内调用，其余写入者为 iam 自身的会话撤销、挂起/注销与跨 realm 迁移；0.7.0 删除 `DisableAutoLinked`）；增量读取的位置为 `(generation, txid, id)`（0.6.0 起带世代），只读旧世代或提交水位以下的行（db `WatermarkPredicate`，0.4.0，REL-065；0.3.9 及之前以 `serial` 为游标，晚提交的较小序号会被永久漏读）；保留 `gateway.revocationRetention`（48 h）后清理，`all` 种类保留不短于 `auth.refreshAbsoluteTTL`（0.6.3，REL-100）；Gateway 拒绝匹配且 `iat < issued_before` 的工作空间访问 token |
| `idp_mapping_removals` | provider_id, user_id, removed_count, at | 登录时映射移除的滑动窗口计数（0.3.6，ADR-0013 补充）；保留 `loginRemovalWindow` |

## 5. 功能能力

| 能力 | 说明 | FR |
|---|---|---|
| 多 IdP 登录 | 重定向流（OIDC/SAML/GitHub/GitLab）与凭据流（local/LDAP）统一编排 | FR-IAM-001/002 |
| realm 隔离（0.7.0，ADR-0037，取代下方 0.3.6~0.6.6 的"身份关联"规则） | 每个 User 属于一个 realm、恰有一个 Identity（来自其 realm）；没有自动关联、手动关联与解绑；同一个人经两个身份源登录得到两个 User；限定用户名 `username@realm` 为全局用户标识，`User.qualified_username` 派生返回；已验证邮箱按 FR-IAM-015 判定（`UNSET` 时看该用户唯一的 Identity）；外部 Identity 的 `email_verified` 按全局 `emailVerifiedPolicy` 与 IdP 声明派生，local Identity 恒为 false | FR-IAM-003, FR-IAM-015 |
| JIT 供应 | 创建 User（`realm` = 本 IdP）+ Identity（`link_method = JIT`）+ 调用 tenancy 创建个人 Team（同事务）；目录同步不预创建用户（用户确认 OQ-030）。**用户名生成**（0.7.0，ADR-0037 决策 5）：取 `ExternalIdentity.raw_claims[username_claim]` 的字符串值 → 规范化（含 `@` 取其前部分；NFKD 后丢弃非 ASCII；小写；`[a-z0-9]` 以外替换为 `-` 并合并；去首尾 `-`；截断到 32 字符）→ realm 内（非 `DEACTIVATED`）冲突时依次加 `-2`…`-<identity.jit.usernameSuffixLimit>` 并截断前缀；声明缺失、非字符串、结果为空或后缀用尽 → `IAM_USERNAME_UNRESOLVABLE`；首登邮箱在本 realm 已被占用 → `IAM_PRIMARY_EMAIL_TAKEN`；均不创建 User；用户名此后不随声明变化 | FR-IAM-007, FR-TEN-007 |
| 会话 | access JWT（ES256，15 min，claims: `sub`, `sid`, `typ=access`, `exp`）+ refresh（opaque, 32 B random, 哈希存储）；滑动过期 | FR-IAM-004 |
| PAT | `idk_pat_<prefix>_<random>`；scopes 为权限字符串子集；校验时更新 `last_used_at`（节流 1 min）；0.7.2（已批准的修复，ADR-0017 补充 0.7.2 第 2 条）：解析出的 Principal 只持有 scopes 中的权限，scopes 为空（含漏加载）即没有任何权限（IMPLICIT 权限也不例外），中间件拒绝（`PERMISSION_DENIED/IAM_SCOPE_INSUFFICIENT`）；只有会话的 Principal 为 `Unrestricted` | FR-IAM-005 |
| 本地账号 | local realm（0.7.0）：用户名与邮箱只在 local realm 内唯一，登录表单的 `username` 按用户名或邮箱在 local realm 内解析；Argon2id (m=64MiB, t=3, p=4)；5 次失败锁 15 min [Assumption]；管理员重置（`user.password.reset`，仅 platform-admin）生成一次性链接；管理员创建（`CreateLocalUser`，`user.create`，仅 platform-admin，0.6.7）：同一事务写 User（`primaryEmailTrust` 按请求，未给出为 `UNSET`）（`realm = local`）、local Identity（`email = primaryEmail`，`emailVerified` 恒为 false，`link_method = ADMIN`）、空 `password_hash`、个人 Team（`PersonalTeamProvisioner`）与 outbox `iam.user.created`，不接受初始密码，返回与重置同一机制的一次性设置密码链接（单次有效，有效期 `identity.local.passwordLinkTTL`）；`password_hash` 为空时登录返回 `IAM_INVALID_CREDENTIALS`（与错误密码相同，不暴露账号状态）；无"首次登录强制改密"状态（ADR-0017 补充 0.6.7） | FR-IAM-006 |
| 用户状态 | `suspend`/`unsuspend`/`deactivate` → 写 revocations、发事件 `iam.user.status.changed`；挂起记录 `suspensionSource`（管理员为 `MANUAL`）与必填 reason；挂起/注销前在同一事务调用回调接口 `PlatformAdminGuard.EnsureNotLastPlatformAdmin`；注销前检查该用户是否为任何 `ACTIVE` 组织 Team 的唯一 owner，是则 `LAST_OWNER` 并返回 `teamIds`（0.3.6，PR-021） | FR-IAM-008, FR-ADM-006, INV-TEN-002, INV-TEN-017 |
| 用户管理授权 | 每个 `UserAdminService` RPC 声明 `user.*` 权限（FR-TEN-020）；调用者非 platform-admin 时，写操作先经 `GrantGuard.CheckTarget`（目标平台权限 ⊆ 调用者平台权限）；`UpdateUserPrimaryEmail` 需 `user.email.update`，可写入任意邮箱与信任设置 `primaryEmailTrust`（`TRUSTED`/`UNTRUSTED`/`UNSET`；只改邮箱而不给出信任时重置为 `UNSET`），只改 User、不改 Identity，已验证与否按 FR-IAM-015 的三级判定派生，审计 `user.primary_email.updated`（含新旧地址与新旧信任）（0.6.3，OQ-040 decided，PR-075；0.6.6，ADR-0017 补充 0.6.6；0.3.9 自 `UpdateUser` 拆出）；`UpdateIdentitySettings`（`idp.manage`）修改全局 `emailVerifiedPolicy`，审计 `identity.settings.updated`（含新旧值）；`MigrateUserRealm` 需 `user.realm.migrate`（0.7.0，见下一行） | FR-ADM-006, FR-TEN-021 |
| 跨 realm 迁移（0.7.0，ADR-0037 决策 7） | `MigrateUserRealm{user_id, target_realm, target_subject?, target_username?, reason}`：**前置**——非本人（`IAM_REALM_MIGRATION_SELF`）、用户非 `DEACTIVATED`、目标 realm 存在且未删除（`IAM_REALM_NOT_FOUND`；`local` 需 `identity.local.enabled`）、目标规则（`TargetGuard.CheckTarget`）、`target_username`（缺省为当前值）在目标 realm 未被占用（`IAM_USERNAME_TAKEN`）、`primary_email` 在目标 realm 未被占用（`IAM_PRIMARY_EMAIL_TAKEN`）、外部目标必须给 `target_subject` 且 `(target_realm, target_subject)` 未被任何 Identity 占用（`IAM_REALM_MIGRATION_IDENTITY_TAKEN`，`details.userId`），`local` 目标不得给 `target_subject`；**同一事务**（锁顺序 `users` → `identities`）——删除源 Identity（源为 local 时删除 `local_credentials`）、写目标 Identity（`link_method = REALM_MIGRATION`，属性与组快照为空；`local` 目标另写空 `password_hash` 并生成一次性设置密码链接）、更新 `users.realm`/`username`、`suspension_source = IDP_DEPROVISIONED` 改为 `MANUAL`、全部会话与 PAT 置 `revoked_at` 并经 `RevocationWriter` 写 `user` 撤销条目、经回调接口 `MappingApplier.RemoveProviderMappings(tx, userID, sourceRealm)` 删除源 realm 的映射行、outbox `iam.user.realm_migrated`、告警级审计 `user.realm.migrated`；**幂等**——已在目标 realm 且 Identity 与用户名一致 → 返回 `already_migrated = true`、无写入；已在目标 realm 但不一致 → `IAM_REALM_MIGRATION_SAME_REALM`；不调用任何外部系统，失败整体回滚 | FR-IAM-016, INV-IAM-011 |
| 登录时同步 | 登录成功后在同一事务内：以 `ExternalIdentity` 更新 Identity 属性与组快照（并置 `ACTIVE`）；若用户 `suspensionSource = IDP_DEPROVISIONED`，自动解封（OQ-029）→ 经回调接口 `MappingApplier` 调用 tenancy `SyncMappedMemberships(tx, {userId, providerId, groups[], groupsPresent, removalAllowed, teamMappings, platformRoleMappings})`：`groupsPresent` 取插件返回的 `groups_present`；`removalAllowed` 为 false 当且仅当 `idp_mapping_removals` 在 `loginRemovalWindow` 内的累计已超过 `loginRemovalLimit`（此时告警并等待持有 `idp.sync` 者确认）；`allowPlatformRoles=false` 时 `platformRoleMappings` 传空；`User.primaryEmail` 不被改写 | FR-IAM-009, INV-TEN-018 |
| 目录同步 | 仅对 `supports_directory_sync=true` 且 `directorySync.enabled` 的 IdP：controller 全局任务按周期/手动触发调用 `ListDirectory`；**只有完整拉取成功才进入停用步骤**；先计算全部用户拟移除的映射行，比例 > `maxMappingRemovalRatio` → 本次 `removalAllowed=false`、运行记 `MAPPING_REMOVAL_HELD` 并告警（0.3.6）；逐用户短事务更新 Identity 与映射；拟停用比例 > `maxDeprovisionRatio` → `DEPROVISION_HELD` 并告警，持有 `idp.sync` 者确认后执行；停用会使最后一个 `ACTIVE` platform-admin 归零时跳过该用户并告警（INV-TEN-017）；运行结果写 `idp_sync_runs` | FR-IAM-014, ADR-0013 |
| 停用处置 | Identity 在目录中缺失或 `disabled` → `DISABLED`（不可用于登录）；该用户（只有这一个 Identity，0.7.0）→ `SUSPENDED`（reason `IdpDeprovisioned`，`suspensionSource = IDP_DEPROVISIONED`，复用"用户状态"能力的撤销与停止）；目录恢复或用户经该 IdP 成功认证 → Identity `ACTIVE`，`IDP_DEPROVISIONED` 挂起由系统自动解除（不恢复工作空间；人工挂起不受影响；用户裁决 OQ-029，ADR-0013 补充 0.3.6） | FR-IAM-014 |
| IdP 会话最长存活 | IdP 级 `sessionMaxAge`：无目录同步能力的 IdP 默认 24 h [Assumption，A-012]，其签发的会话到期须经 IdP 重新登录 | FR-IAM-014 |
| SSH 公钥 | 校验格式（ed25519/rsa≥2048/ecdsa），计算 SHA256 指纹 | FR-IAM-011 |
| 服务身份 | Agent 注册凭据（按 Shard 签发，`subjectRef=shardId`，同一 Shard 的活跃与备用 Agent 共享，经 runtime 子系统调用签发，可轮换；0.3.4，ADR-0018）（0.6.3 删除上游访问令牌与 Gateway 服务凭据：Gateway 以 Shard CA 签发的证书经 Agent 中继访问控制面，容器访问令牌由 Agent 生成，均不经本子系统，ADR-0035） | FR-IAM-012, FR-NET-011, FR-RT-013 |
| 工作空间访问 token 签发 | 签发编排是 gateway 模块（L6）的应用服务 `WorkspaceAccessIssuer`（0.3.8，ADR-0020 补充 0.3.8 §9，ARCH-062 (c)；处理器只解码、授权与映射错误）：先调用 tenancy `WorkspaceAccessScope`（tenancy spec §5.9），校验 `redirect` 主机是该工作空间所绑定 Shard 的主机，再以 iam 的 `IssueWorkspaceAccessToken(principal, ws, WorkspaceAccessClaims{roles, own, any, scope})` → JWT(`aud=ws:<id>`, 24 h, `roles[]`, `scope ∈ {full, team-ports}`)；`ErrWorkspaceAccessDenied` 时 403；iam 自身不调用 tenancy | FR-NET-003, FR-WS-009, INV-IAM-007 |
| Principal 解析 | Cookie/Bearer → `Principal{type: USER\|SERVICE\|ANONYMOUS, kind?, id, sessionId?, unrestricted, scopes?, status, subjectRef?}`（0.7.2，已批准的修复：`kind` 为服务凭据的种类（`idekube.Principal`，由解析器设置，用户为空），中间件要求它等于 service 声明的 `principal`，否则 `PERMISSION_DENIED`——同一个解析器服务多个种类时注册令牌也不能调用 `AGENT` 的服务；`unrestricted` 只对会话为 true，否则只有 `scopes` 中的权限，`scopes` 为空即无权限；服务身份 RPC 的处理器必须成功调用 `apiserver.RequireSubject` 或显式调用 `apiserver.SubjectNotRequired`，否则写 RPC 在提交前以 `INTERNAL` 失败并回滚，读 RPC 与流的每次 `Send` 都被拒绝——这是运行时兜底，声明式方案见 ADR-0017 补充 0.7.2 第 3 条（0.7.3 decided，OQ-098，所有者 2026-10-31 批准；T-BASE-15a 实现后取代运行时兜底；附加实现要求：subject 解析器对一条消息中同一种类的全部值批量查询，每条消息每个种类一次查询，不得逐字段查库，ADR-0017 补充 0.7.3））；检查撤销缓存：每个 server 副本经 `RevocationReader` 按 `(generation, txid, id)` 增量读取 `revocations`（0.6.0：世代低于当前世代 → 全量重载并按 ADR-0030 决策 4 回灌本地持有的丢失条目；`all` 条目使 `iat`（会话为创建时间）早于其 `issued_before` 的会话、刷新与工作空间访问 token 一律无效）（提交水位以下；每 `identity.revocations.pollInterval` 一次，并由 `NOTIFY` 提前唤醒），每 `identity.revocations.fullResyncInterval` 全量重载一次，并以 `idekube_iam_revocation_resync_diff_total` 计"全量发现而增量漏掉"的条目数（应恒为 0，0.4.0，REL-065；取代 0.3.9 的"内存缓存 + 版本号"） | FR-IAM-008, INV-IAM-003 |
| 撤销写入 | `RevocationWriter.Write(ctx, tx, entries)`：iam 的服务接口（非回调，L2 → L1 向下调用）；tenancy 在授权相关事件（ADR-0017 补充 0.3.6 §C）的**同一事务**中调用，iam 自身的会话撤销、挂起/注销与跨 realm 迁移也经它写入（0.7.0 删除 `DisableAutoLinked`）；`revocations` 的写入代码只在 iam 中（0.4.0，用户裁决 3，取代 0.3.7 的"identity 消费 `tenancy.authz.changed`"；ARCH-048 的单一写入者约束仍成立） | FR-IAM-008, INV-IAM-003 |

## 6. 配置项

```yaml
auth:
  issuer: https://console.example.com          # JWT iss
  consoleUrl: https://console.example.com      # 0.3.8（REL-049，ADR-0021）：控制台的外部地址；会话 cookie 的主机；server 启动时校验它不等于任何非 DECOMMISSIONED Shard 的 pathHost、不等于也不位于其 workspaceDomain 之下（0.3.9：比较前规范化——小写、去末尾点、IDNA、忽略端口），否则启动失败；0.3.9：server 只在此主机上签发与接受会话与 refresh cookie，其他主机名的请求不签发 cookie、不认会话；邮件中的控制台链接取此值
  trustedProxies: []                            # 0.4.0（REL-072，ADR-0021 补充 0.4.0）：只在来自这些 CIDR 的连接上采用转发头判定请求主机与客户端地址（0.7.2：只采用 trustedProxyHeader 声明的一族）（0.7.1 补记：客户端地址也由它决定，用于审计的 actor.ip）；为空（默认）时只认 Host/:authority 与连接的对端地址
  trustedProxyHeader: x-forwarded               # 0.7.2（所有者 2026-10-31 批准，ADR-0021 补充 0.7.2）：可信代理设置的转发头族，x-forwarded（X-Forwarded-Host 与 X-Forwarded-For）或 forwarded（Forwarded）；来自 trustedProxies 的请求只读这一族，另一族即使格式错误也完全忽略、不回退；env IDEKUBE_AUTH_TRUSTED_PROXY_HEADER
  accessTokenTTL: 15m
  refreshIdleTTL: 168h                          # 7d [Assumption]
  refreshAbsoluteTTL: 720h                      # 30d [Assumption]
  workspaceTokenTTL: 24h
  cookie:                                       # 0.3.8：host-only（不设 Domain）、__Host- 前缀、Secure、Path=/；删除 domain 配置项（ADR-0021）
    name: __Host-idk_session                    # refresh cookie 为 __Host-idk_refresh
    sameSite: lax
  signingKeyRotationInterval: 720h
  local:
    enabled: true
    allowSelfSignup: false
    passwordPolicy: { minLength: 12, requireMixedCase: true, requireDigit: true }
    passwordLinkTTL: 24h                         # 0.6.7：CreateLocalUser、ResetLocalPassword 与迁移到 local realm 的一次性设置密码链接有效期 [Assumption]，验证：MS-01 试点管理员反馈
    lockout: { threshold: 5, duration: 15m }
  jit:                                           # 0.7.0（ADR-0037 决策 5）
    usernameSuffixLimit: 99                      # realm 内用户名冲突时尝试的最大数字后缀 [Assumption，A-012]
  groupMapping:
    allowPlatformRoles: false                    # 静态：只能经配置文件/环境变量设置，API 不可改（ADR-0017 决策 7）
    loginRemovalWindow: 1h                       # 0.3.6：登录时映射移除的安全阀窗口 [Assumption]
    loginRemovalLimit: 50                        # 0.3.6：窗口内累计移除上限 [Assumption]（ADR-0013 补充）
  settings:                                      # 0.6.6（ADR-0017 补充 0.6.6）：只用于首次启动初始化 identity_settings，此后以 DB 为准，经 UpdateIdentitySettings（idp.manage）运行时修改
    emailVerifiedPolicy: FOLLOW_IDP_CLAIM        # FOLLOW_IDP_CLAIM（默认）| ALWAYS_VERIFIED | NEVER_VERIFIED（FR-IAM-015）
  bootstrapAdmin:                                # 仅首次启动生效；经 tenancy 授予 platform-admin 平台角色绑定；email 的 primaryEmailTrust = TRUSTED（0.6.6）
    username: admin
    email: admin@example.com
    passwordRef: ${env:IDEKUBE_BOOTSTRAP_PASSWORD}
  revocations:                                   # 0.4.0（REL-065）
    pollInterval: 5s                             # server 撤销缓存的增量读取间隔（另由 NOTIFY 提前唤醒）[Assumption，A-012]
    fullResyncInterval: 5m                       # 全量校正 [Assumption，A-012]
  providers:                                     # 也可通过 API 动态管理
    - id: corp-oidc
      type: oidc
      displayName: "Corp SSO"
      enabled: true                              # 0.7.0：id 即 realm slug（DNS label，不可变，`local` 保留）；linkByEmail/emailAuthoritative 删除（ADR-0037）
      usernameClaim: preferred_username          # 0.7.0：JIT 用户名来源声明（默认值，可省略）
      allowSignup: true
      allowedEmailDomains: [example.com]
      config:
        issuer: https://login.example.com
        clientId: idekube
        clientSecret: ${env:OIDC_CLIENT_SECRET}
        scopes: [openid, profile, email, groups]
        groupsClaim: groups
      sessionMaxAge: 24h                         # 无目录同步能力的 IdP 默认 24h [Assumption，A-012]
      groupMappings:
        - group: platform-devs
          team: platform-team
          role: member                           # 基础角色：admin | member | auditor（不可映射 owner）
          additionalRoles: [workspace-operator]  # P2：TEAM 作用域非基础角色
      platformRoleMappings:                      # P2：仅 groupMapping.allowPlatformRoles=true 时允许
        - group: hr-ops
          role: platform-user-admin              # 不可映射 platform-admin 及含 role.assign/role.manage 的角色；0.7.0：映射绑定中剔除 user.realm.migrate（ADR-0037 决策 8.3）
    - id: corp-ldap
      type: ldap                                 # 插件声明 supports_directory_sync
      displayName: "Corp LDAP"
      enabled: true
      usernameClaim: uid                         # 0.7.0：LDAP 条目的用户名属性
      config: { ... }
      directorySync:
        enabled: true
        interval: 1h                             # [Assumption]
        maxDeprovisionRatio: 0.1                 # [Assumption]
        maxMappingRemovalRatio: 0.1              # 0.3.6 [Assumption]
      groupMappings:
        - group: cn=backend,ou=groups,dc=example,dc=com
          team: platform-backend
          role: member
```

## 7. 依赖

| 依赖 | 用途 |
|---|---|
| tenancy | 依赖方向：tenancy 依赖 iam，iam 不引用任何 tenancy 类型（ADR-0020）。iam 定义并调用以下回调接口，由 tenancy 实现、组装层注入：`PersonalTeamProvisioner`（创建个人 Team）、`MappingApplier`（应用组映射）、`TargetGuard`（目标规则、映射配置的授予上界）、`PlatformAdminGuard`（最后一个平台管理员）、`BootstrapAdminGranter`（bootstrap admin）；`MappingApplier` 0.7.0 增加 `RemoveProviderMappings`（跨 realm 迁移删除源 realm 的映射行）；0.7.0 删除 `PlatformRoleReader` 与 `IdentityLinkGuard`（ADR-0037）；iam 对 tenancy 提供只读服务接口与 `RevocationWriter`（tenancy 在授权相关事件的事务内向下调用，0.4.0）；签发 ws token 时由 gateway 模块的 `WorkspaceAccessIssuer` 调用 tenancy `WorkspaceAccessScope` 后把结果传给 iam（0.3.8） |
| runtime | 创建 Shard 时请求签发 Agent 注册令牌（0.6.3 删除 Gateway 服务凭据，ADR-0035） |
| plugin-framework | 加载 `identity.provider.v1` 插件 |
| crypto/KeyProvider | 加密 `config_enc`、`raw_claims_enc`、签名私钥 |
| observability | 审计事件 `auth.*`、`user.*`、`token.*` |
| PostgreSQL | 存储 |

## 8. 生命周期

- 启动：加载签名密钥（无则生成）；加载 IdP 配置（文件 + DB 合并，DB 优先；配置中的外部 IdP `id` 不是合法 realm slug 或为保留的 `local` 时启动失败，0.7.0）；初始化插件；bootstrap admin（若 `users` 为空；在 local realm，0.7.0）。
- 运行：每 30 s 健康检查 IdP；每 1 h 清理过期 `login_attempts`/`sessions`；每 24 h 检查签名密钥轮换。
- 目录同步（controller）：获得 `global_lease` 后为每个启用目录同步的 IdP 调度运行；失去租约时中止进行中的运行（已提交的逐用户事务保留，运行记为 `FAILED`，下次全量重做——各步骤幂等）。
- 关闭：优雅完成进行中的请求；无需额外持久化。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| IdP 不可达 | 该 IdP `health=UNHEALTHY`，登录页隐藏；已有会话不受影响；审计 `auth.provider.unhealthy` |
| KeyProvider 不可用（启动） | fail-closed，进程退出 |
| KeyProvider 不可用（运行中） | 使用内存中的 DEK 缓存（`crypto.dekCacheTTL`）与启动时解密的签名私钥继续服务；缓存过期的数据解密失败 → 对应请求 503；`/readyz` 只报告 KeyProvider 状态、不摘除已就绪副本；启动中尚未完成密钥加载的进程不就绪；配合 Helm 的 `maxUnavailable: 0`，升级、回滚与 rollout restart 只会停滞而不减少可用副本；`admin preflight` 只是可选检查（0.3.7 更正，REL-045；NFR-SEC-002，FS-047） |
| DB 不可用 | 认证请求 503；Gateway 本地验签继续（NFR-AVL-002） |
| 签名密钥泄露 | 运维在可访问 DB 与 KEK 的环境中执行 `idekube-platform admin keys rotate --revoke-all`（平台侧运维子命令，不经公开 API，ADR-0019）：执行前把审计事件写入 L0 本地审计文件（actor `OPERATOR`，含主机与 OS 用户），写失败则不执行；新 key + 全部 session 撤销；DB 可用时同时写 L1（FR-ADM-008） |
| 刷新 token 重放 | 检测到已轮换的 refresh 再次使用 → 撤销整条 session 链（refresh token rotation + reuse detection） |
| 目录同步时 IdP 不可达 / 分页中断 / 返回错误 | 本次运行 `FAILED`，**不做任何停用**（已完成的属性与映射更新保留）；指标与告警；下周期重试（FS-029） |
| 目录拉取完整但拟停用比例超阈值 | 停用步骤挂起（`DEPROVISION_HELD`），其余更新照常；告警；等待 platform-admin 确认或下次运行比例恢复正常 |
| 非 platform-admin 对权限更高的用户执行写操作 | `PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR` |
| 挂起/注销最后一个 `ACTIVE` platform-admin | `FAILED_PRECONDITION/LAST_PLATFORM_ADMIN`（目录同步：跳过并告警） |
| `allowPlatformRoles=false` 时写入平台映射 | `FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED`；已存在的映射配置在同步时被忽略（传空），其产生的绑定被删除 |
| JIT 用户名无法生成（声明缺失、非字符串、规范化为空或后缀用尽）（0.7.0） | `403 IAM_USERNAME_UNRESOLVABLE`，不新建用户，审计 `auth.login.denied{reason: username_unresolvable, claim}`；指标 `idekube_iam_auth_login_total{outcome=denied}`；由管理员修正 `usernameClaim` |
| JIT 首登邮箱在本 realm 已被占用（0.7.0） | `409 IAM_PRIMARY_EMAIL_TAKEN`，不新建用户，审计 `auth.login.denied{reason: primary_email_taken}` |
| 跨 realm 迁移的任一前置不满足或事务失败（0.7.0） | 整体回滚，用户保持原 realm、原 Identity、原会话；返回对应错误码；审计记 `user.realm.migrated` 的 `outcome = DENIED/FAILED` |
| 删除仍有非 `DEACTIVATED` 用户的 IdP（0.7.0） | `FAILED_PRECONDITION/IAM_REALM_NOT_EMPTY`（`details.userCount`），不删除 |
| 映射移除超过安全阀（目录同步或登录时） | 不删除映射行；`MAPPING_REMOVAL_HELD` 或登录时暂停移除，告警；持有 `idp.sync` 者确认后恢复 |
| 插件未实现 `ListDirectory` | `supports_directory_sync=false`，配置 `directorySync.enabled=true` 时校验失败（`IAM_DIRECTORY_SYNC_UNSUPPORTED`） |

## 10. 并发规则

- 同一 `login_attempt.state` 只能被消费一次（`DELETE ... RETURNING`）。
- JIT 创建用户（0.7.0）：同一事务内按候选 `username` 依次 `INSERT users ... ON CONFLICT DO NOTHING`，再 `INSERT identities ... ON CONFLICT (provider_id, subject) DO NOTHING`；Identity 冲突说明同一 subject 的并发首登已成功 → 回滚本次插入并重读；用户名冲突 → 下一个候选；邮箱冲突 → `IAM_PRIMARY_EMAIL_TAKEN`。
- **统一加锁顺序 `users` → `identities`**（0.7.0，ADR-0037 决策 7.7）：登录（找到 Identity 后先 `FOR UPDATE` 锁 `users` 行，再锁 Identity 行并重读：Identity 已被迁移删除则按"不存在"处理）、目录同步的逐用户事务、挂起/注销与跨 realm 迁移都按此顺序取锁；迁移与登录因此串行，先提交的登录所建会话由迁移的撤销覆盖。
- refresh token 旋转在事务中以 `sessions` 行锁执行。
- 目录同步与登录时同步可能并发作用于同一用户：两者都在短事务内以 `identities` 行锁更新属性，并由 tenancy 以幂等差集应用映射；后提交者以其时刻 IdP 返回的组为准（单向同步，最终一致）。
- 同一 IdP 同时只有一个目录同步运行（`global_lease` 持有者唯一）；手动触发在已有运行时返回 `IAM_DIRECTORY_SYNC_IN_PROGRESS`。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_iam_auth_login_total` | counter | provider, outcome(success/denied/failed) |
| `idekube_iam_auth_login_duration_seconds` | histogram | provider |
| `idekube_iam_auth_sessions_active` | gauge | — |
| `idekube_iam_auth_idp_health` | gauge(0/1) | provider |
| `idekube_iam_auth_token_validations_total` | counter | kind(access/pat/service), outcome |
| `idekube_iam_idp_sync_runs_total` | counter | provider, outcome(succeeded/failed/held) |
| `idekube_iam_idp_sync_duration_seconds` | histogram | provider |
| `idekube_iam_idp_sync_deprovisioned_total` | counter | provider |
| `idekube_iam_idp_sync_last_success_timestamp_seconds` | gauge | provider |
| `idekube_iam_idp_sync_mapping_removals_held_total` | counter | provider, path(directory/login) |
| `idekube_iam_auth_groups_claim_missing_total` | counter | provider |
| `idekube_iam_revocation_resync_diff_total` | counter | —（0.4.0：server 撤销缓存全量校正时发现、增量读取漏掉的条目数，应恒为 0，REL-065） |
| `idekube_iam_revocation_apply_lag_seconds` | histogram | —（0.4.0：撤销条目提交到 server 撤销缓存应用的时延，对照 60 s 目标） |
| `idekube_iam_realm_migrations_total` | counter | from_realm, to_realm, outcome(succeeded/denied/failed/noop)（0.7.0） |
| `idekube_iam_jit_username_suffixed_total` | counter | provider（0.7.0：JIT 用户名因 realm 内冲突加后缀的次数） |

审计事件：`auth.login.success|denied|failed`, `auth.logout`, `auth.session.revoked`, `auth.identity.disabled|enabled`（0.7.0 删除 `auth.identity.linked|unlinked` 与 `auth.identity.linked{auto}`）, `user.realm.migrated`（0.7.0，告警级：源/目标限定用户名与 subject、reason、撤销计数、删除的映射行计数）, `token.pat.created|revoked`, `user.created|updated|suspended|unsuspended|deactivated`（`created` 含 `method`：`JIT`\|`ADMIN_LOCAL`\|`SELF_SIGNUP`\|`BOOTSTRAP`、`primaryEmailTrust`（0.6.7）与 `realm`（0.7.0）；`suspended` 含 reason 与 `suspensionSource`；`unsuspended` 由系统自动解封时 reason 为 `IdpReenabled`；`updated` 含字段差异）, `idp.sync.mapping_removal_held|mapping_removal_confirmed`, `user.password.reset`, `sshkey.added|removed`, `idp.created|updated|deleted`, `idp.sync.started|completed|failed|held|deprovision_confirmed|deprovision_skipped`, `gateway.credential.issued|rotated`.

## 12. 验收标准（指针）

见 [acceptance-criteria.md](../../05-verification/acceptance-criteria.md) 中 AC-IAM-*。

## 13. 开放问题

- OQ-029：**已裁决（decided，用户批注 2026-10-10，2026-10-15 确认）**——IdP 停用导致的挂起在 IdP 重新启用后自动解除；人工挂起不受影响。
- OQ-030：**已裁决（decided）**——目录同步不预创建用户；不可映射 owner。
- OQ-040（decided，0.6.2；0.6.3 规则）：`UpdateUserPrimaryEmail` 可写入任意邮箱，只改 `primaryEmail`、不改任何 Identity 的邮箱；`primaryEmailVerified` 按 FR-IAM-015 派生（等于某个 `ACTIVE` 且已验证 Identity 的邮箱）；未验证的 `primaryEmail` 不收邮件（PR-075；0.7.0 起没有自动关联，ADR-0037）。OQ-083（decided，0.6.4，所有者 2026-10-17："不提供，将OIDC视为验证；未来可能提供"）：不提供邮箱验证流程，已验证状态只来自身份源（FR-IAM-015），未来可能提供。
- OQ-063：**已裁决（decided，用户 2026-10-18）**——见 FR-IAM-015。
- OQ-085（decided，0.7.0，所有者 2026-10-18 按默认口径）：ADR-0037 中未经所有者逐条确认的默认取舍（local realm slug、realm slug 与用户名格式、唯一性不含已注销用户、只支持单一声明名不支持模板、JIT 邮箱冲突拒绝、迁移保留 SSH 公钥等、FR-IAM-016 的优先级）。OQ-086（decided，0.7.0，所有者 2026-10-18："用默认做法"）：经 IdP 映射获得的 `platform-user-admin` 不含 `user.realm.migrate`。
- OQ-064：**已裁决（decided，用户 2026-10-19）**——IdP 配置 `emailVerifiedPolicy`，见 FR-IAM-015。0.6.4（所有者 2026-10-18："emailVerifiedPolicy是动态配置项目可以被管理员运行时更改"）：运行时动态配置项，修改即时生效（按当前策略在读取时派生）。0.6.6（所有者 2026-10-18）：改为全局 `IdentitySettings.emailVerifiedPolicy`（`FOLLOW_IDP_CLAIM`/`ALWAYS_VERIFIED`/`NEVER_VERIFIED`），优先级低于管理员对用户的 `primaryEmailTrust`（ADR-0017 补充 0.6.6）。
