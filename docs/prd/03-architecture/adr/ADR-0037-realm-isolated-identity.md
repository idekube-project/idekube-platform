# ADR-0037：身份按 realm 隔离与跨 realm 迁移

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.7.0；OQ-085 按默认口径 decided，OQ-086 裁决"用默认做法" decided）；原 proposed（0.7.0 新增；落实所有者 2026-10-18 的裁决："改成按照realm隔离吧，不同realm之间只能有平台管理员或者有相关HR角色的管理员迁移"；2026-10-18 补充裁决用户名生成规则："平台在配置OIDC的时候，可以指定用户名生成规则，默认是preferred_username"）。本 ADR 中未经所有者逐条确认的取舍标为 `[Assumption]`，汇总为 OQ-085（README §5），平台角色映射的后果单列为 OQ-086；二者已于 2026-10-18 decided。"取代"一栏按 0.6.1 起的惯例（ADR-0033）自本 ADR 提出即在被取代 ADR 的状态栏标注 |
| 日期 | 2026-10-18 |
| 关联需求 | FR-IAM-001, FR-IAM-003, FR-IAM-006, FR-IAM-007, FR-IAM-014, FR-IAM-015, FR-IAM-016（新）, FR-IAM-009, FR-TEN-020, FR-TEN-022, FR-ADM-006, FR-OBS-010, INV-IAM-001, INV-IAM-002, INV-IAM-009（deprecated）, INV-IAM-010（新）, INV-IAM-011（新）, INV-TEN-014, INV-TEN-016, UC-001, UC-002, UC-013, UC-024 |
| 取代 | [ADR-0002](ADR-0002-identity-provider-abstraction.md) 决策中 Identity Broker 职责里的 `linkByEmail`；[ADR-0013](ADR-0013-idp-one-way-sync.md) 决策 2 中"`User.primaryEmail` 是 `linkByEmail` 的关联键"的理由（"同步不改写 `primaryEmail`"的规则不变）；[ADR-0017](ADR-0017-authorization-model-v2.md) 决策 8 的理由句、补充 0.3.6 §A.7（linkByEmail 守卫）全部、补充 0.3.8 第 4 条全部、补充 0.6.6 第 1 条"某个外部 Identity"的表述与第 3 条"可作为 `linkByEmail` 自动关联的目标"、补充 0.6.7 第 1 条的接管理由与第 2 条唯一性的范围（全局 → realm 内）；ADR-0017 决策 1.3、决策 4.5、补充 0.3.6 §A.1/§A.6 中"不可委派权限只由 platform-admin 持有"由本 ADR 决策 8.2 增加一个例外；[ADR-0020](ADR-0020-module-dependency-direction.md) 补充 0.3.8 §5（`IdentityLinkGuard`）、补充 0.3.9 §5（`PlatformRoleReader`）与 §6 (a)（自动关联与授予的序列化点） |
| 上游 | 所有者 2026-10-18 的问题（"本地用户和OIDC的realm应该不一样吧，不同的OIDC的realm应该也不一样吧"）与上述两条裁决 |

## 背景

0.6.7 之前的身份模型是**单一用户池**：`username` 与 `primaryEmail` 全局唯一；一个 User 可以绑定多个 Identity（`(providerId, subject)` 唯一）；跨 IdP 可经 `linkByEmail` 按邮箱自动关联到已有用户，或由用户手动关联第二个身份。围绕自动关联，基线先后加入了 `emailAuthoritative`、"目标无平台角色、本次映射不产生平台角色"、"目标邮箱已验证"三项守卫，授予平台角色时停用经邮箱关联的 Identity（`IdentityLinkGuard`、`RelinkRequired`），以及登录事务与授予事务在 `users` 行上的串行化（INV-IAM-009）。这些机制都在防同一件事：**邮箱成为跨身份源的接管键**。

所有者裁决改为按 realm 隔离：不同身份源的用户互不相通，跨 realm 只能由平台管理员或相关 HR 角色的管理员显式迁移。外部调研不在本轮范围；"realm"一词取 Keycloak 等产品的通常含义——一个独立的用户命名空间，用户名与邮箱只在 realm 内唯一，realm 之间没有隐式关联。

另一个随之暴露的缺口：外部 IdP 首次登录（JIT）时 `username` 如何生成、realm 内冲突如何处理，此前没有定义。所有者补充裁决：用户名生成规则在配置 IdP 时指定，默认取 `preferred_username`。

## 决策驱动因素

1. 落实所有者裁决：realm 隔离，跨 realm 只经授权管理员显式迁移。
2. 删除"邮箱是跨源接管键"这一整类风险，而不是再加守卫；删除随之失去意义的机制。
3. 最小化新概念：不引入与 IdentityProvider 平行的新实体。
4. 平台级资源（Team、角色绑定、配额）不受影响；以 `wsId` 路由与寻址的部分不受影响。
5. 迁移是接管类操作，必须原子、可审计、可幂等重试，且不能经 IdP 组获得。

## 备选方案

| 方案 | 说明 | 结论 |
|---|---|---|
| A. 每个身份源一个 realm，realm 标识即 IdentityProvider 的 `id`（slug）；User 恰属于一个 realm；迁移为"原地改挂"：同一个 User 改到目标 realm 并绑定目标 Identity | 不新增实体；User ID 不变，工作空间、Team 成员身份、角色绑定、个人 Team、SSH 公钥等全部归属天然保留 | **采用** |
| B. 独立的 Realm 实体，一个 realm 可含多个 IdP | 更接近 Keycloak 的"realm 内多个 identity broker"；但多一层实体与配置，realm 内多 IdP 又会重新引入同 realm 内的身份关联问题 | 不采用；需要时另立 ADR |
| C. 迁移为"合并"：把源 User 的全部归属搬到目标 realm 中已存在的 User 上 | 要合并个人 Team、处理两边的成员身份与角色冲突、转移工作空间的 Team 归属与配额；状态面大、失败面多 | 不采用 |
| D. 迁移时按目标 realm 的用户名或邮箱，在用户下次登录时自动绑定 | 等于在 realm 内重新引入自动关联；`preferred_username` 与邮箱在很多 IdP 中可由用户自改 | 不采用：目标 Identity 一律由管理员显式给出 |
| E. 保留单一用户池，只把 `linkByEmail` 默认关闭 | 与裁决不符；`username` 仍全局唯一，JIT 冲突仍需处理 | 不采用 |

## 决策

### 1. realm 的定义

1. **realm** 是一个身份源定义的用户命名空间。每个 IdentityProvider（OIDC、LDAP、SAML、GitHub、GitLab、插件自定义）各是一个 realm；内置本地账号源是一个 realm，slug 固定为 `local`。[Assumption，OQ-085 (1)]
2. realm 的标识即 IdentityProvider 的 `id`（已是 slug），本文称 **realm slug**：DNS label 格式 `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`（1~32 字符）[Assumption，OQ-085 (2)]；创建后不可变；`local` 保留，外部 IdP 不能使用；已删除 IdP 的 slug 不可再用（决策 9）。
3. 不新增 Realm 实体：`User.realm` 引用 IdentityProvider 的 `id`；realm 的显示名即 IdP 的 `displayName`。

### 2. User 与 Identity

1. 每个 User 属于且只属于一个 realm（`User.realm`），只有跨 realm 迁移（决策 7）能改变它。
2. `username` 在 realm 内唯一，`primaryEmail`（不区分大小写，非空时）在 realm 内唯一；唯一性只在非 `DEACTIVATED` 的用户之间成立（部分唯一索引），使注销后的同名账号不阻塞迁移与新建 [Assumption，OQ-085 (3)]。同一个人在两个 realm 中是两个 User，可以有相同的 `username` 与 `primaryEmail`。
3. `username` 格式为 DNS label（同 realm slug 的正则，1~32 字符）；创建后不可修改，只有迁移可以改为目标 realm 中的新值。IdP 侧用户名或声明的后续变化不改写它。
4. 每个非 `DEACTIVATED` 的 User **恰有一个** Identity，且 `Identity.providerId = User.realm`（INV-IAM-002 改写）。`(providerId, subject)` 唯一不变（INV-IAM-001）。注销时删除该用户的 Identity 行（SM-User "Identity 解绑"的确切含义，审计保留 `subject`），其 `(providerId, subject)` 因此可以再次绑定。
5. **全局用户标识**的唯一写法是**限定用户名** `username@realm`（例如 `alice@local`、`alice@corp-oidc`）：用于控制台显示、用户搜索、CLI 输出、审计展示与邮件正文。机器引用（API 字段、审计 `actor_id`、外键）一律用 User 的 ULID。`@` 之后是 realm slug 而不是邮箱域名；`username` 与 realm slug 都不含 `@`，因此写法无歧义。API 的 `User` 消息返回派生字段 `qualified_username`。

### 3. 删除跨 realm 关联

删除下列机制及其规则、配置、错误码、事件与验收：

- IdP 配置 `linkByEmail`、`emailAuthoritative`；Identity 的 `linkMethod = AUTO_EMAIL` 与 `MANUAL`（不再写入）；错误码 `IAM_LINK_REQUIRES_MANUAL`；Identity 停用原因 `RelinkRequired`；
- 用户自助的手动关联与解绑（`UserService.BeginLinkIdentity`、`UnlinkIdentity`，错误码 `IAM_LAST_IDENTITY`）——一个 User 只有一个 Identity；
- iam 的服务接口 `IdentityLinkGuard`（`DisableAutoLinked`）与回调接口 `PlatformRoleReader`；tenancy 授予平台角色时不再调用 iam；
- INV-IAM-009（deprecated）与对应的串行化点；
- FR-OBS-010 内置邮件事件 (3)（经邮箱自动关联）与 (4)（`RelinkRequired`）。

`Identity.linkMethod` 保留，取值改为 `JIT`（首次登录或自助注册创建）、`ADMIN`（`CreateLocalUser` 与 bootstrap admin 创建）、`REALM_MIGRATION`（决策 7）。

### 4. 邮箱已验证状态在 realm 内的含义（取最简）

FR-IAM-015 的三级判定（`primaryEmailTrust` > 全局 `emailVerifiedPolicy` > IdP 声明）不变；`emailVerifiedPolicy` 仍是平台唯一一项全局配置，只作用于外部 realm 的 Identity。改动只有两处：

1. `primaryEmailTrust = UNSET` 时，`primaryEmailVerified` 为真当且仅当用户的（唯一）Identity 为 `ACTIVE`、其 `emailVerified = true` 且其邮箱等于 `primaryEmail`；local realm 的 Identity `emailVerified` 恒为 false，因此 local 用户只由管理员信任设置决定（不变）。
2. 已验证邮箱的用途只剩邮件通知收件地址；不再是任何关联的目标条件。`user.create` 与 `user.email.update` 仍不可委派、仅 platform-admin（所有者 0.6.7 与 OQ-038 的裁决不变），其理由改为"能把通知与一次性链接的收件地址改到任意邮箱"。

### 5. 外部 IdP 首次登录的用户名生成（所有者 2026-10-18 补充裁决）

1. **配置**：每个外部 IdP 增加字段 `usernameClaim`（字符串，默认 `preferred_username`）：从该 IdP 返回的声明（插件的 `raw_claims`）中取该名称的字符串值作为用户名来源。OIDC 默认即可；LDAP 等源由管理员设为相应属性（如 `uid`），GitHub/GitLab 插件设为 `login`/`username` [Assumption，OQ-085 (4)]。只支持"一个声明名"，不提供模板语法 [Assumption，OQ-085 (4)]。修改 `usernameClaim` 只影响之后新建的用户。local realm 不适用（用户名由管理员或自助注册给出）。
2. **规范化**（结果必须是 DNS label）：(a) 取值含 `@` 时取第一个 `@` 之前的部分（使 `usernameClaim: email` 或 UPN 形式可用）；(b) Unicode NFKD 分解后丢弃非 ASCII 字符；(c) 转小写；(d) `[a-z0-9]` 以外的字符替换为 `-`，连续 `-` 合并为一个，去掉首尾 `-`；(e) 截断到 32 字符后再去掉末尾 `-`。
3. **无法生成**：声明缺失、不是字符串，或规范化结果为空 → 拒绝登录 `403 IAM_USERNAME_UNRESOLVABLE`，审计 `auth.login.denied{reason: username_unresolvable, claim}`，不创建 User（fail fast：由管理员修正 `usernameClaim`，不静默生成随机名）。
4. **realm 内冲突**：规范化结果已被本 realm 的非 `DEACTIVATED` 用户占用时，依次尝试 `<base>-2`、`<base>-3`……直到 `<base>-<identity.jit.usernameSuffixLimit>`（默认 99 [Assumption，A-012]），必要时截断 `<base>` 使总长不超过 32；全部被占用 → `IAM_USERNAME_UNRESOLVABLE`。冲突只可能来自同 realm 的另一个 `subject`（IdP 回收了用户名、规范化后相同，或迁移进来的用户已占用）。
5. **邮箱冲突**：首登用户的邮箱已被本 realm 的另一个非 `DEACTIVATED` 用户使用 → 拒绝登录 `409 IAM_PRIMARY_EMAIL_TAKEN`，审计，不创建 User（同一 IdP 中两个 subject 共用一个邮箱是需要管理员处置的信号）[Assumption，OQ-085 (5)]。
6. **并发首登**：同一事务内按候选 `username` 依次 `INSERT … ON CONFLICT DO NOTHING`，再按 `(providerId, subject)` 插入 Identity；Identity 冲突说明并发的同一 subject 首登已成功 → 回滚本次插入并重读；用户名冲突 → 下一个候选。

### 6. 平台级资源与依赖用户名的位置

1. Team、成员身份、角色绑定、配额仍是平台级；Team 成员可来自任意 realm；平台角色可授予任意 realm 的用户；邀请按邮箱发出、由持有邀请 token 的任意 realm 的已登录用户接受（不变）。bootstrap admin 在 local realm。
2. IdP 组映射只作用于该 IdP 所在 realm 的用户（一个用户只经其 realm 的 IdP 登录与同步，天然如此）；映射行的 `sourceProviderId` 即 realm slug。
3. 逐一核对依赖全局唯一 `username` 的位置：
   - 个人 Team 的 slug 为 `u-<userId>`（FR-TEN-007），不含 `username`，不受影响；
   - 工作空间的子域名/路径路由、SSH 用户名（`{wsId}`）、CLI 参数与审计 `resource.id` 只用 `wsId`（FR-WS-022、ADR-0010 补充 0.3.6），不受影响；
   - 审计以 `actor_id`（User ULID）记录，展示时解析为限定用户名；迁移不改变历史事件的 `actor_id`；
   - local 登录表单的 `username` 只在 local realm 内解析（`/auth/login/local`），LDAP 等凭据流的用户名由插件按其源解释；
   - `ListUsers` 的 `query` 匹配 `username`、限定用户名与邮箱，新增过滤条件 `realm`；
   - `iam.user.created` 载荷增加 `realm`；控制台、CLI 与邮件中凡展示用户名处一律展示限定用户名。

### 7. 跨 realm 迁移（所有者裁决）

1. **入口**：`UserAdminService.MigrateUserRealm{user_id, target_realm, target_subject?, target_username?, reason}`，权限 `user.realm.migrate`（决策 8）。语义为**原地改挂**：同一个 User（ID 不变）改属目标 realm 并绑定目标 Identity。
2. **目标 Identity 一律显式给出**：目标为外部 realm 时 `target_subject` 必填（该 IdP 报告的 subject，如 OIDC `sub`、目录条目的 subject）；目标为 `local` 时 `target_subject` 必须为空，平台创建 local Identity 与空 `password_hash`，响应返回一次性设置密码链接（与 `CreateLocalUser` 同一机制，`identity.local.passwordLinkTTL`）。管理员通常从目标 realm 中该人已登录产生的重复账号的 Identity 读取 subject，先注销该重复账号（释放其 Identity、用户名与邮箱），再迁移（UC-013）。
3. **前置与冲突**（任何一项失败即整个请求无写入）：
   - 目标用户为本人 → `FAILED_PRECONDITION/IAM_REALM_MIGRATION_SELF`（防止管理员把自己迁到无法登录的 realm）；
   - 用户为 `DEACTIVATED` → `FAILED_PRECONDITION/IAM_USER_DEACTIVATED`；
   - `target_realm` 不存在或已删除 → `NOT_FOUND/IAM_REALM_NOT_FOUND`；为 `local` 且 `identity.local.enabled=false` → `FAILED_PRECONDITION/IAM_LOCAL_PROVIDER_DISABLED`；
   - 非 platform-admin 的操作者受目标规则约束（`TARGET_PRIVILEGE_EXCEEDS_ACTOR`，FR-TEN-021 (4)）；
   - `target_username`（缺省为当前 `username`）格式不合法 → `INVALID_ARGUMENT`；已被目标 realm 的非 `DEACTIVATED` 用户占用 → `ALREADY_EXISTS/IAM_USERNAME_TAKEN`；
   - `primaryEmail` 已被目标 realm 的非 `DEACTIVATED` 用户占用 → `ALREADY_EXISTS/IAM_PRIMARY_EMAIL_TAKEN`；
   - `(target_realm, target_subject)` 已绑定到某个 Identity → `ALREADY_EXISTS/IAM_REALM_MIGRATION_IDENTITY_TAKEN`，`details.userId` 给出占用者。
4. **同一事务**（按 `users` → `identities` 的统一加锁顺序：先 `FOR UPDATE` 锁定该用户的 `users` 行，再锁定其 Identity 行）：
   - 删除源 Identity（源为 `local` 时一并删除 `local_credentials`）；写入目标 Identity（`linkMethod = REALM_MIGRATION`，`status = ACTIVE`，邮箱与组快照为空，首次登录或目录同步时填充）；
   - 更新 `users.realm` 与 `username`；`primaryEmail` 与 `primaryEmailTrust` 不变（`UNSET` 时迁移后到首次登录前为未验证）；
   - 用户状态不变；`suspensionSource = IDP_DEPROVISIONED` 改记为 `MANUAL`（源 IdP 已不再是该用户的身份源，自动解封的前提消失；只能由管理员 `UnsuspendUser` 解除）；
   - 撤销凭据：该用户全部会话置 `revoked_at`、全部 PAT 置 `revoked_at`，并经 `RevocationWriter` 写 `user` 种类撤销条目（`issued_before = now`），使工作空间访问 token 与已建立连接按 INV-IAM-003 失效；SSH 公钥、SCM 授权、镜像仓库凭据与环境变量属于用户本人且不是登录凭据，保留 [Assumption，OQ-085 (6)]；
   - 经回调接口 `MappingApplier.RemoveProviderMappings(tx, userID, sourceRealm)` 删除源 realm 映射产生的成员身份与附加/平台角色绑定（`source=IDP_MAPPING ∧ sourceProviderId = 源 realm`；因映射移除而删除成员身份时 `memberRemovalPolicy = DELETE` 按 `STOP` 执行，与 FR-IAM-009 一致；这是授权相关事件，撤销条目同事务写入）；目标 realm 的映射在首次登录或目录同步时应用；`MANUAL` 成员身份与绑定保留；
   - 工作空间、个人 Team、Team 所有权保持不变（User ID 不变）；
   - outbox `iam.user.realm_migrated{userId, fromRealm, toRealm, fromUsername, toUsername}`；告警级审计 `user.realm.migrated`（`details`：源/目标限定用户名、源/目标 subject、`reason`、撤销的会话数与 PAT 数、删除的映射成员身份数与绑定数）。
5. **通知**：Notifier 把 `iam.user.realm_migrated` 作为 FR-OBS-010 的内置账号类事件发给该用户的已验证邮箱（迁移后的判定；无已验证邮箱则记 `NO_VERIFIED_EMAIL`）。
6. **幂等**：用户已属 `target_realm`、其 Identity 正是 `(target_realm, target_subject)`（目标为 `local` 时为 local Identity）且 `username = target_username` → 返回当前 User 与 `already_migrated = true`，不写入、不再撤销、不重复审计与通知；用户已属 `target_realm` 但 Identity 或用户名不同 → `FAILED_PRECONDITION/IAM_REALM_MIGRATION_SAME_REALM`。迁移到 `local` 的响应丢失后不能重新取得设置密码链接（一次性明文不进入幂等缓存，INV-IAM-004），由 platform-admin 经 `ResetLocalPassword` 重新生成。
7. **并发**：迁移、登录、目录同步、挂起与注销都按 `users` → `identities` 取锁。登录事务在锁定后重读 Identity：若已被迁移删除则按"Identity 不存在"处理（JIT 新建或拒绝）；若登录先提交，其会话由迁移的撤销覆盖。并发的两次迁移在 `users` 行上串行，后者按第 6 条判定幂等或 `SAME_REALM`。目标用户名或邮箱与并发的 JIT/`CreateLocalUser` 冲突时由唯一索引裁决，迁移整体回滚并返回对应错误。
8. **失败**：全部写入在一个数据库事务内，不调用 IdP 或任何外部系统；任何失败即回滚，用户保持迁移前的状态。邮件在提交后经 outbox 投递，失败不影响迁移结果。

### 8. 权限：`user.realm.migrate`

1. 新增 PLATFORM 类权限 `user.realm.migrate`，覆盖 `UserAdminService.MigrateUserRealm`。持有者：内置 `platform-admin` 与内置 `platform-user-admin`（所有者所称"相关 HR 角色"，FR-TEN-022 中唯一的用户管理职能角色）。
2. **不可委派**（接管类：把一个账号的全部资源改挂到操作者指定的身份上）：不得出现在自定义角色中（`PERMISSION_NOT_DELEGABLE`），也不得经 IdP 映射获得。这是"不可委派权限只由 platform-admin 持有"（ADR-0017 决策 1.3、决策 4.5、补充 0.3.6 §A.1）的**唯一例外**：它另由内置 `platform-user-admin` 持有。
3. **与 IdP 平台角色映射的关系**：经 IdP 映射获得的平台角色绑定永远不授予 `user.realm.migrate`——判定时与 `role.assign`/`role.manage` 一样被剔除（扩展 ADR-0017 决策 7.2 的深度防御）。写入映射时"含不可委派权限的角色不可映射"的规则保留，内置 `platform-user-admin` 是唯一例外（它唯一的不可委派权限在映射绑定中被剔除）。因此 UC-024 的"HR 经 IdP 组获得 `platform-user-admin`"仍成立，但这样获得的 HR 不能迁移；需要迁移能力的 HR 由 platform-admin 经 `GrantPlatformRole` 授予 `MANUAL` 来源的 `platform-user-admin`（OQ-086）。理由：能控制某个 IdP 组成员的人，若可经映射获得迁移权，就能把任意非管理员账号改挂到自己控制的 subject 上。
4. 目标规则不变：非 platform-admin 迁移的目标用户的平台权限必须 ⊆ 操作者的平台权限，因此 HR 不能迁移 platform-admin。

### 9. IdP（realm）的删除

`DeleteIdentityProvider` 只在该 realm 没有非 `DEACTIVATED` 用户时成功（否则 `FAILED_PRECONDITION/IAM_REALM_NOT_EMPTY`，`details.userCount`），取代此前"存在 identities 时需 force 并指定迁移策略"的未定义写法：管理员先迁移或注销其中的用户。删除为软删除：IdP 记录保留为已删除（`deletedAt`），不再出现在登录页与列表中，slug 不可再用于新 IdP（`ALREADY_EXISTS/IAM_REALM_SLUG_TAKEN`），使已注销用户的限定用户名仍可解析。`local` realm 不可删除。

## 后果

- **正面**：邮箱不再是跨源接管键，删除了一整组守卫、一个服务接口、一个回调接口、一个不变量与一条跨模块序列化点；tenancy 授予平台角色时不再向下调用 iam；User 与 Identity 变为 1:1，登录、目录同步与停用处置的分支变少；JIT 用户名有了确定规则。
- **负面**：同一个人经两个身份源登录会得到两个账号，需要管理员迁移才能合并为一个（合并语义不提供，只能改挂）；IdP 回收用户名时新用户得到带数字后缀的用户名；`platform-user-admin` 经 IdP 映射获得时没有迁移能力。
- **兼容**：基线尚未实现，没有数据迁移；proto 中删除的字段与 RPC 以 `reserved` 保留编号。
- **残余风险**：管理员给错 `target_subject` 会把账号交给错误的人——迁移是告警级审计并通知用户本人，且只能由 platform-admin 或 `MANUAL` 的 HR 执行；迁移到当前不可用的外部 realm 会让用户暂时无法登录，可再迁移回来。

## 需同步的工件

FR-IAM-001/003/006/007/013/014/015、FR-IAM-016（新）、FR-IAM-009（映射作用域说明）、FR-TEN-020 权限表与不可委派说明、FR-TEN-022、FR-ADM-006、FR-OBS-010；UC-001、UC-002、UC-013（改写）、UC-024；domain-model（User、Identity、IdentityProvider、ER、事件、OWN 规则）；INV-IAM-001/002 改写、INV-IAM-009 deprecated、INV-IAM-010/011 新增、INV-TEN-014/016；SM-User（注销动作、迁移不改变状态）；data-flow §1 改写、§14 新增；architecture §5 回调接口示例；identity spec/interfaces、tenancy spec/interfaces、observability spec、db spec §事务；AC-IAM-003（改写）、AC-IAM-015、AC-IAM-016（删除）、AC-IAM-018、AC-IAM-020、AC-IAM-021/022（新）、AC-OBS-010、AC-ADM-006、AC-TEN-023；FS-032、FS-069（新）；T-IAM-15（新）及受影响任务；traceability；milestones；README（版本、§5 OQ-085/086、§5.1、§7 术语）。
