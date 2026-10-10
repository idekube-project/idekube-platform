# 功能需求

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 功能需求 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [system-prd.md](system-prd.md), [../00-vision/goals.md](../00-vision/goals.md), [../00-vision/constraints.md](../00-vision/constraints.md) |

> 格式：每条需求包含 ID、描述、理由、优先级、来源、验证方法。验证方法缩写：`AT` 自动化测试、`IT` 集成测试、`MT` 手动测试、`RV` 文档/代码评审、`PT` 性能测试。
> 本文档是 FR 的唯一权威来源；验收标准在 [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md)。

---

## IAM 身份与认证

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-IAM-001 | 平台管理员可通过配置同时启用多个身份源（IdP），每个 IdP 有唯一 `id`、`type`（`local` / `oidc` / `ldap` / `saml` / `github` / `gitlab` / 插件自定义）、`displayName`、`enabled`，以及类型特定配置。登录页按启用顺序展示。 | G-002；企业常有多套身份系统并存 | P0（local/oidc）P1（ldap/saml/github/gitlab） | 用户 | IT |
| FR-IAM-002 | 所有 IdP 实现统一的 `IdentityProvider` 插件接口（见 04-subsystems/identity/interfaces.md），核心只依赖接口；新增 IdP 类型不需修改核心代码。 | G-006 | P0 | 用户 | RV, AT |
| FR-IAM-003 | 一个 `User` 可绑定多个 `Identity`（`providerId` + `subject` 唯一）。首次登录时，若 IdP 返回的已验证邮箱与现有 User 的邮箱一致且该 IdP 配置 `linkByEmail: true`，自动关联；否则创建新 User 或（若 `allowSignup: false`）拒绝。用户也可在设置中手动关联/解绑身份（至少保留一个）。 | 多 IdP 并存时同一人需被识别为同一用户 | P0 | 推导 | AT, IT |
| FR-IAM-004 | 系统提供会话管理：登录签发会话（HttpOnly Cookie，承载短期 access token + 可刷新 refresh），可配置空闲超时（默认 7 天 [Assumption]）与绝对超时（默认 30 天 [Assumption]）；用户可查看并撤销自己的会话；持有 `user.session.revoke` 者可撤销其他用户的全部会话（FR-TEN-020/021）。 | 安全基线 | P0 | 推导 | AT, IT |
| FR-IAM-005 | 用户可创建**个人访问令牌（PAT）**用于 CLI/API，令牌具有名称、过期时间、作用域（scope 列表）；令牌明文只展示一次；可撤销。 | CLI、CI 集成 | P0 | 同类产品惯例 | AT |
| FR-IAM-006 | `local` 身份源支持用户名/邮箱 + 密码登录，密码以 Argon2id 哈希存储，支持密码策略（最小长度、复杂度）与管理员重置（`user.password.reset`，仅 `platform-admin`，不可委派，FR-TEN-020）、用户自助修改。[Assumption] 不支持自助注册（除非显式开启）。 | 无外部 IdP 的小团队与紧急后门账号 | P0 | 用户 | AT |
| FR-IAM-007 | 首次通过外部 IdP 登录的用户按 JIT（Just-In-Time）方式自动创建 User；IdP 可配置 `allowedEmailDomains` 白名单、`allowSignup` 开关；拒绝时给出明确错误码 `IAM_SIGNUP_NOT_ALLOWED`。 | 企业需控制谁能进入平台 | P0 | 推导 | AT |
| FR-IAM-008 | User 具有状态 `ACTIVE` / `SUSPENDED` / `DEACTIVATED`（见 02-domain/state-machines.md）；`SUSPENDED` 或 `DEACTIVATED` 后，其所有会话与 PAT 在 ≤ 60 s 内失效，其运行中的工作空间按 Team 策略停止（默认停止）。 | 离职/安全事件处置 | P0 | 推导 | AT, IT |
| FR-IAM-009 | **IdP → 平台单向组映射**：platform-admin 可为 IdP 配置组 → Team 成员身份与角色的映射规则（如 OIDC `groups` claim 或 LDAP 组中的 `dev-team-a` → Team `team-a` 的 `member`；可映射角色 ∈ {`admin`, `member`, `auditor`}，不可映射 `owner` [Assumption，OQ-030]）；映射在每次登录与每次目录同步（FR-IAM-014）时按该 IdP 报告的当前组成员重新计算并应用：只增、删、改 `source=IDP_MAPPING` 且 `sourceProviderId` 等于该 IdP 的成员身份；同一用户在同一 Team 已有 `MANUAL` 成员身份或由其他 IdP 映射的成员身份时不覆盖并记录冲突；多条映射命中同一 Team 时取最高角色；目标 Team 不存在、非 `ACTIVE` 或为个人 Team 时跳过并记录。由映射产生的成员身份在平台内只读（修改角色/移除返回 `MEMBERSHIP_MANAGED_BY_IDP`）；平台从不向 IdP 回写。**附加角色与平台角色映射（ADR-0017 决策 7）**：映射规则可另带 `additionalRoles[]`（TEAM 作用域的非基础角色），产生 `source=IDP_MAPPING` 的附加角色绑定（FR-TEN-021；成员身份已存在时无论其来源均直接附加，并集无冲突）；当静态配置 `identity.groupMapping.allowPlatformRoles = true`（默认 `false`，只能经配置文件或环境变量设置）时，可另配置"组 → 平台角色"映射，`platform-admin` 与含 `role.assign` / `role.manage` 的角色不可映射（`IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`，OQ-039）；flag 关闭时拒绝写入平台映射（`IAM_PLATFORM_ROLE_MAPPING_DISABLED`），已有的映射平台绑定不参与授权并在下次同步时删除；映射产生的绑定在平台内只读（`ROLE_BINDING_MANAGED_BY_IDP`）。 | 企业希望以 IdP 组为准；用户 2026-10-10 裁决 OQ-011："不需要，直接从IdP单向同步"；用户 2026-10-10 裁决权限模型 Q4（IdP 组可映射到平台角色，可选开启，`platform-admin` 不可映射） | P1（Team 基础角色映射）P2（附加角色与平台角色映射） | 用户 + 推导 | AT, IT |
| FR-IAM-010 | 本地账号支持 TOTP 多因素认证；外部 IdP 的 MFA 由 IdP 负责，平台可要求 IdP 返回 `amr`/`acr` 表明已 MFA（可配置强制）。 | 企业安全 | P2 | 推导 | AT |
| FR-IAM-011 | 用户可管理 SSH 公钥（添加/删除/列出），用于 SSH 接入工作空间（FR-NET-005）。 | 开发者体验 | P0 | 推导 | AT |
| FR-IAM-012 | 系统内部组件（Runtime Agent、Gateway、Supervisor）使用**服务身份**（长期 agent token 或 mTLS 证书）认证，与用户身份体系分离，拥有最小权限作用域。 | 安全与可审计 | P0 | 推导 | RV, AT |
| FR-IAM-013 | 所有认证相关事件（登录成功/失败、登出、令牌创建/撤销、身份关联）产生审计事件（见 FR-OBS-001）。 | C-008 | P0 | 推导 | AT |
| FR-IAM-014 | **IdP 目录同步（单向、拉取）**：对声明 `directorySync` 能力的 IdP（内置 LDAP 插件为首个实现；OIDC 无标准目录接口，需厂商专用插件），平台按 `directorySync.interval`（默认 1 h [Assumption]）周期及管理员手动触发，从 IdP 全量拉取用户（含组成员与启用状态），并：(a) 更新已关联 Identity 的属性（email、emailVerified、显示名、组快照），不改写 `User.primaryEmail`；(b) 重新应用组映射（FR-IAM-009）；(c) 停用检测——仅当本次拉取**完整成功**时，把 IdP 中已删除或已禁用用户对应的 Identity 置 `DISABLED`，若该用户已无可用 Identity 则置 `SUSPENDED`（reason `IdpDeprovisioned`，FR-IAM-008 的撤销与停止随之生效），IdP 恢复后不自动解除挂起 [Assumption，OQ-029]；单次同步拟停用的 Identity 比例超过 `maxDeprovisionRatio`（默认 10% [Assumption]）时中止停用步骤并告警，须管理员确认后执行；(d) 不预创建从未登录的用户（用户仍由 JIT 创建，FR-IAM-007）[Assumption，OQ-030]。对不具备目录同步能力的 IdP，以该 IdP 签发会话的最长存活 `sessionMaxAge`（默认 24 h [Assumption，OQ-029]）限定停用传播延迟。每次同步产生运行记录与审计事件。平台不提供 SCIM 服务端（NG-012）。 | 用户 2026-10-10 裁决 OQ-011；离职/停用需及时传播到平台 | P1 | 用户 + 推导 | AT, IT |

## TEN 租户与团队

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-TEN-001 | 任何 `ACTIVE` 用户可创建 Team（可被平台策略限制为仅 platform-admin 可创建）；Team 有唯一 `slug`（DNS-safe，全局唯一）、`displayName`、状态 `ACTIVE` / `ARCHIVED`；创建者自动成为 `owner`。 | G-005 | P0 | 用户 | AT |
| FR-TEN-002 | Team 的 `owner`/`admin` 可邀请用户（按邮箱或用户名）、直接添加已存在用户、移除成员、修改成员角色；邀请可通过链接接受（P1）。移除成员时，其在该 Team 中的工作空间按策略处理：`stop`（默认）/ `delete` / `transfer-to-owner`。 | 团队管理 | P0 | 用户 | AT |
| FR-TEN-003 | 内置 Team 角色及权限矩阵如下；授权为**默认拒绝**，任一操作必须显式映射到权限。 | RBAC | P0 | 用户 | AT, RV |

**FR-TEN-003 权限矩阵**（`✓` 允许；`own` 仅限自己拥有的资源）：

| 权限（permission 字符串） | owner | admin | member | auditor |
|---|---|---|---|---|
| `team.read` | ✓ | ✓ | ✓ | ✓ |
| `team.update` | ✓ | ✓ | | |
| `team.archive` / `team.delete` | ✓ | | | |
| `team.transfer` | ✓ | | | |
| `team.create_child`（创建子 Team） | ✓ | ✓ | | |
| `team.move`（变更父 Team，P2） | ✓ | | | |
| `team.read.subtree`（列出子树） | ✓ | ✓ | ✓ | ✓ |
| `member.list` | ✓ | ✓ | ✓ | ✓ |
| `member.invite` / `member.remove` / `member.role.update` | ✓ | ✓（不可授予/移除 owner） | | |
| `quota.read` | ✓ | ✓ | ✓ | ✓ |
| `quota.update` | ✓（在平台上限内） | | | |
| `project.create` / `project.update` / `project.delete` | ✓ | ✓ | | |
| `project.read` | ✓ | ✓ | ✓ | ✓ |
| `workspace.create` | ✓ | ✓ | ✓ | |
| `workspace.read` | ✓ | ✓ | own | ✓（元数据，不含内容访问） |
| `workspace.update`（name、description、pinned、端口可见性；0.3.0 补入矩阵） | ✓ | ✓ | own | |
| `workspace.start` / `workspace.stop` / `workspace.delete` / `workspace.snapshot` | ✓ | ✓ | own | |
| `workspace.access`（打开 IDE / SSH / 私有端口） | own | own | own | |
| `workspace.access.any`（访问他人工作空间，需 Team 设置 `allowAdminAccess: true`） | ✓* | ✓* | | |
| `snapshot.read` / `snapshot.delete` | ✓ | ✓ | own | ✓（read） |
| `envvar.team.manage` | ✓ | ✓ | | |
| `envvar.own.manage` | ✓ | ✓ | ✓ | |
| `audit.team.read` | ✓ | ✓ | | ✓ |
| `usage.team.read` | ✓ | ✓ | | ✓ |

> 0.3.3：本矩阵定义 TEAM 类权限与 4 个**基础角色**；附加角色与预定义职能角色见 FR-TEN-021/022，PLATFORM 类权限与平台角色见 FR-TEN-020。`member.role.update` 同时用于修改基础角色与授予/撤销附加角色，授予上界为子集规则（FR-TEN-021），"admin 不可授予/移除 owner"是其推论。`team.transfer`、`team.delete` 不可委派（只属于内置角色，不得出现在自定义角色中）。

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-TEN-004 | 平台级角色：平台角色是 `scope = PLATFORM` 的角色，经平台角色绑定（RoleBinding，`teamId` 为空）授予用户；其中的 PLATFORM 类权限作用于平台资源，TEAM 类权限对所有 Team 生效。内置 `platform-admin`：全部权限，包括所有 Team 的 owner 等价权限（用户 2026-10-10 确认，ADR-0017 Q1）；内置 `platform-auditor`：全部 PLATFORM 类只读权限 + 所有 Team 的只读权限与审计日志。PLATFORM 类权限的完整目录与内置平台角色矩阵见 FR-TEN-020。`platform-admin` 通过配置文件引导（bootstrap admin）或由持有 `role.assign` 者授予（授予上界见 FR-TEN-021，因此只有 `platform-admin` 能授予 `platform-admin`）；任何时刻至少有一个 `ACTIVE` 用户持有 `platform-admin`（INV-TEN-017）。 | 平台治理 | P0 | 用户 + 用户裁决 Q1 | AT |
| FR-TEN-005 | 一个用户可以是任意多个 Team 的成员；在每个 Team 中有且仅有一个**基础角色**（`owner` / `admin` / `member` / `auditor`，记录在 Membership），并可另持有 0..n 个**附加角色**（FR-TEN-021）；用户在某 Team 的有效权限 = 有效基础角色的权限 ∪ 附加角色的权限 ∪ 其平台角色中的 TEAM 类权限（ADR-0017）；不同 Team 中的角色相互独立。 | 用户原话；用户 2026-10-10 裁决 Q2（GitHub 式叠加，权限取并集） | P0（基础角色）P2（附加角色） | 用户 | AT |
| FR-TEN-006 | 每个 Team 有配额 `Quota`：`maxWorkspaces`（总数，含已停止）、`maxRunningWorkspaces`、`maxWorkspacesPerUser`、`maxRunningPerUser`、`maxCpuCores`、`maxMemoryGiB`、`maxStorageGiB`、`maxSnapshotStorageGiB`、`allowedWorkspaceClasses[]`；平台有全局默认与上限；配额检查在创建/启动时**原子**执行，超限返回 `QUOTA_EXCEEDED` 并指明哪一项。 | 资源治理 | P0（总数/运行数）P1（其余） | 用户 | AT, IT |
| FR-TEN-007 | 每个用户在创建时自动获得一个**个人 Team**（`slug` = `u-<userId>`，`kind: PERSONAL`，仅自己为 owner，不可邀请成员、不可删除直到用户注销）。[假设 A-009] 平台策略可禁用个人 Team。 | 统一所有权模型 | P0 | A-009 | AT |
| FR-TEN-008 | Team 设置（`TeamSettings`）：`defaultWorkspaceClass`、`allowedWorkspaceClasses`、`defaultClusterSelector`、`inactivityTimeout`（平台默认 2 h，平台与 Team 均可配置，受平台上限约束；用户 2026-10-10 裁决 OQ-012）、`maxRunningDuration`、`allowAdminAccess`（默认 false）、`workspaceRetentionDays`（删除后保留，默认 7 天；用户确认 OQ-009）、`archiveAfterStoppedDays`（默认 14 [Assumption]）、`memberRemovalPolicy`。0.3.0 删除 `allowPublicPorts`（平台不提供匿名公开端口，C-016）。 | 团队自治 | P0（核心项）P1（全部） | 推导 + 用户（OQ-009/012） | AT |
| FR-TEN-009 | **自定义角色**：持有 `role.manage` 者可在**平台目录**中定义自定义角色（`slug` 全局唯一、`description`、`scope: TEAM \| PLATFORM`、权限项列表，权限项可带 `own` 限定）；TEAM 作用域只能包含 TEAM 类权限，PLATFORM 作用域可包含两类（其中 TEAM 类对所有 Team 生效）；不能包含不可委派权限（`team.transfer`、`team.delete`、`user.password.reset`、`user.email.update`，否则 `PERMISSION_NOT_DELEGABLE`）；定义者只能放入自己在平台作用域持有的权限（FR-TEN-021 授予上界）；不支持在 Team 内定义 Team 本地角色（OQ-036）；数量上限 `tenancy.authz.maxCustomRoles`（默认 20 [Assumption]）；内置角色不可修改或删除；仍有绑定或被 IdP 映射引用的角色不可删除（`ROLE_IN_USE`）；修改权限对全部绑定立即生效，权限被移除时撤销相关工作空间访问令牌。 | 大企业精细化；用户 2026-10-10 裁决 Q2/Q3 与 OQ-036 | P2 | 用户 + 推导 | AT |
| FR-TEN-010 | 所有 Workspace、Project、Snapshot、Team 级环境变量都归属于且仅归属于一个 Team（`teamId` 非空且不可变）。 | INV 基础 | P0 | 推导 | AT, RV |
| FR-TEN-011 | Team 归档（`ARCHIVED`）后：停止全部工作空间、禁止新建、保留数据直至删除；可恢复为 `ACTIVE`。Team 删除需先归档，删除时按保留期清理所有资源。 | 团队生命周期 | P1 | 推导 | AT |
| FR-TEN-012 | 所有 Team/成员/角色/配额变更产生审计事件。 | C-008 | P0 | 推导 | AT |
| FR-TEN-013 | **Team 嵌套**：Team 可拥有 `parentTeamId` 形成树；根 Team 无父；`owner`/`admin` 可在其 Team 下创建子 Team（`team.create_child`）；树深度 ≤ `tenancy.maxTeamDepth`（默认 5，根为 0 [Assumption]）；`slug` 仍全局唯一（用户确认 OQ-027）；`kind: PERSONAL` 的 Team 不可有父也不可有子；提供子树列表/树查询 API。数据模型（`parent_team_id`、`path`、`depth`）在 MS-01 落库，API 在 MS-02 开放。 | 用户 2026-10-10 裁决 OQ-003 | P1（schema P0） | 用户 | AT |
| FR-TEN-014 | **角色沿树向下继承**：用户在 Team T 的角色自动适用于 T 的全部后代（继承成员）；有效**基础**角色 = max(直接角色, 继承角色)（角色序 owner > admin > member > auditor）；附加角色绑定（FR-TEN-021）同样沿树向下适用，其继承规则与 `member`/`auditor` 相同（可被 `memberInheritance: none` 阻断）；最终授权依据为有效权限并集（FR-TEN-005，ADR-0017）；子 Team 可设置 `memberInheritance: inherit\|none`（默认 inherit [Assumption]）阻断 `member`/`auditor` 的继承，但**不能**阻断 `owner`/`admin` 的继承（祖先管理权不可收窄）；不能用直接成员身份降低某人的继承角色；不支持对特定用户在子 Team 显式拒绝（用户确认 OQ-026）。 | 委派管理与简单可解释 | P1 | 推导 + 用户裁决 | AT |
| FR-TEN-015 | **配额分层**：每个 Team 有自己的 Quota（可为空=继承父/平台默认）；子 Team 的每个非空配额字段 ≤ 父 Team 的有效配额（否则 `QUOTA_EXCEEDS_PARENT_LIMIT`）；父 Team 的用量 = 其子树所有 Team 直接资源之和；在任一 Team 预留资源时，必须同时满足该 Team 自身配额与**所有祖先**的子树聚合配额，且检查与写入在同一事务中（按 root → leaf 顺序锁定祖先行以避免死锁，保持 NFR-ISO-002）。 | 分层治理 | P1 | 推导 + 用户裁决 | AT |
| FR-TEN-016 | **Team 移动（reparent）**：root 或子 Team 可被 `owner`（需同时为目标父 Team 的 `owner`/`admin`）移动到新父 Team；守卫：不成环、深度不超限、目标父 `ACTIVE`、非 PERSONAL；移动后继承关系与配额校验重新计算，用量超出新祖先配额时拒绝（`QUOTA_EXCEEDED`）。 | 组织重组 | P2 | 推导 | AT |
| FR-TEN-017 | **继承成员可见性与审计**：成员列表默认仅直接成员，`includeInherited=true` 时返回继承成员并标注 `inheritedFromTeamId`；审计事件中由继承角色获得的授权记录 `details.via = {teamId, role}`；仅直接成员身份变化产生 `tenancy.membership.changed`，但授权缓存失效传播到整棵子树。 | 可解释、可审计 | P1 | 推导 | AT |
| FR-TEN-018 | **归档/删除级联**：归档 Team 级联归档全部后代（`AutoArchived/ParentArchived`）；子 Team 不可在父 `ARCHIVED` 时取消归档；删除 Team 要求其所有子 Team 已 `DELETED`（`TEAM_HAS_CHILDREN`，自底向上删除；删除不级联，用户确认 OQ-025）。 | 一致性 | P1 | 推导 | AT |
| FR-TEN-019 | **设置继承**：TeamSettings 的空值字段沿树向上取父 Team 的有效值，最终回落到平台默认；受上限约束的字段（`inactivityTimeout`、`maxRunningDuration`）子 Team 不得超过父 Team 的有效值；`boundClusterIds`/`clusterSelector`/`isolationLevel` 子 Team 继承且只能收窄（子集）。 | 分层治理 | P1 | 推导 | AT |
| FR-TEN-020 | **平台权限目录与内置平台角色**：PLATFORM 类权限的完整目录与内置平台角色（`platform-admin`、`platform-auditor`、`platform-user-admin`、`platform-workspace-operator`）的权限矩阵如下表；每个平台管理 RPC 必须以目录中的具体权限声明 `(idekube.authz).permission`，不得以角色名声明；标为"不可委派"的权限只由 `platform-admin` 持有。 | 平台职能委派（用户 2026-10-10 提出的 HR/运维场景）；NFR-SEC-003 | P0（目录、RPC 注解、`platform-admin` / `platform-auditor`）P2（`platform-user-admin` / `platform-workspace-operator`，FR-TEN-022） | 用户 + 推导 | AT, RV |
| FR-TEN-021 | **附加角色绑定与授予上界**：(1) 持有 `member.role.update` 者可为本 Team 的**直接**成员授予/撤销 TEAM 作用域的非基础角色（预定义或自定义）作为附加角色；成员身份被移除时其在该 Team 的附加角色一并删除；附加角色沿树继承，规则同 `member`/`auditor`。(2) 持有 `role.assign` 者可授予/撤销平台角色。(3) **授予上界**：任何授予、撤销（含修改基础角色）或定义角色的操作，涉及角色的权限集合必须是操作者在该作用域有效权限的子集（操作者持有的 `own` 项不覆盖"全部"项），否则 `GRANT_EXCEEDS_GRANTOR`；`platform-admin` 不受此限。(4) **目标规则**：非 `platform-admin` 对其他用户执行 `user.*` 写操作时，目标用户的平台权限必须是操作者平台权限的子集（`TARGET_PRIVILEGE_EXCEEDS_ACTOR`）。(5) **可解释**：`GetEffectiveRole` 返回有效基础角色、全部授予来源（角色、作用域、绑定、是否继承、`MANUAL`/`IDP_MAPPING`）与有效权限集合；审计 `details.via` 记录命中所需权限的授予来源。 | 职能叠加（用户问题 5）；防提权（用户问题 1）；用户 2026-10-10 裁决 Q2 | P0（(3) 用于基础角色与平台角色的授予）P2（其余） | 用户 + 推导 | AT |
| FR-TEN-022 | **预定义职能角色**：内置以下职能角色（不可修改、不可删除），权限集合见下表：TEAM 附加角色 `workspace-operator`；平台角色 `platform-user-admin`、`platform-workspace-operator`。 | HR 与运维场景（用户 2026-10-10）；OQ-037 | P2 | 用户 + 推导 | AT |

**FR-TEN-020 PLATFORM 类权限目录与内置平台角色矩阵**（`✓` 持有；"不可委派"的权限不得出现在自定义角色中，也不得经 IdP 映射获得）：

| 权限 | 覆盖的 RPC | platform-admin | platform-auditor | platform-user-admin | platform-workspace-operator | 可委派 |
|---|---|---|---|---|---|---|
| `user.read` | `UserAdminService.ListUsers` / `GetUser` | ✓ | ✓ | ✓ | | 是 |
| `user.update` | `UserAdminService.UpdateUser`（`display_name`、`avatar_url`） | ✓ | | ✓ | | 是 |
| `user.email.update` | `UserAdminService.UpdateUser`（`primary_email`，OQ-040） | ✓ | | | | **否**（接管类，OQ-038） |
| `user.suspend` | `SuspendUser` / `UnsuspendUser` | ✓ | | ✓ | | 是 |
| `user.deactivate` | `DeactivateUser` | ✓ | | ✓ | | 是 |
| `user.session.revoke` | `RevokeAllSessions` | ✓ | | ✓ | | 是 |
| `user.password.reset` | `ResetLocalPassword` | ✓ | | | | **否**（接管类，OQ-038） |
| `role.read` | `RoleBindingService.ListPlatformRoleBindings` | ✓ | ✓ | | | 是 |
| `role.manage` | `RoleService.CreateRole` / `UpdateRole` / `DeleteRole` | ✓ | | | | 是（不可经 IdP 映射，OQ-039） |
| `role.assign` | `RoleBindingService.GrantPlatformRole` / `RevokePlatformRole` | ✓ | | | | 是（不可经 IdP 映射，OQ-039） |
| `idp.read` | `IdentityProviderAdminService.ListIdentityProviders` / `ListDirectorySyncRuns` | ✓ | ✓ | | | 是 |
| `idp.manage` | `CreateIdentityProvider` / `UpdateIdentityProvider` / `DeleteIdentityProvider` / `TestIdentityProvider` | ✓ | | | | 是 |
| `idp.sync` | `TriggerDirectorySync` / `ConfirmDirectoryDeprovision` | ✓ | | | | 是 |
| `cluster.read` | `ClusterService.ListClusters`（完整视图）/ `GetCluster` / `ListShards` | ✓ | ✓ | | ✓ | 是 |
| `cluster.manage` | `ClusterService` 其余 RPC（Cluster 与 Shard 的创建、更新、cordon/drain/decommission，Shard 强制退役，Gateway/Agent 凭据与 Shard 注册令牌的签发与轮换） | ✓ | | | | 是 |
| `workspaceclass.manage` | `WorkspaceClassService.CreateWorkspaceClass` / `UpdateWorkspaceClass` / `DeprecateWorkspaceClass` / `DeleteWorkspaceClass` | ✓ | | | | 是 |
| `policy.read` | `PlatformAdminService.GetPlatformPolicies` | ✓ | ✓ | | | 是 |
| `policy.update` | `PlatformAdminService.UpdatePlatformPolicies` | ✓ | | | | 是 |
| `team.read.all` | `TeamService.ListTeams(all=true)` | ✓ | ✓ | ✓ | ✓ | 是 |
| `team.create.root` | `TeamService.CreateTeam`（根 Team，平台策略不允许用户自建时） | ✓ | | | | 是 |
| `audit.platform.read` | `AuditService.QueryAuditEvents` / `ExportAuditEvents` / `GetAuditEvent`（不限 Team） | ✓ | ✓ | | | 是 |
| `usage.platform.read` | `UsageService.GetPlatformUsage` | ✓ | ✓ | | | 是 |
| `storage.read` | `SnapshotStoreAdminService.ListSnapshotStores`、`OrphanVolumeAdminService.ListOrphanVolumes` | ✓ | ✓ | | | 是 |
| `storage.manage` | `SnapshotStoreAdminService` 与 `OrphanVolumeAdminService` 的其余 RPC | ✓ | | | | 是 |
| `scm.read` | `SCMAdminService.ListConnections` | ✓ | ✓ | | | 是 |
| `scm.manage` | `SCMAdminService.CreateConnection` / `UpdateConnection` / `DeleteConnection` | ✓ | | | | 是 |
| `plugin.read` | `PluginAdminService.ListPlugins` / `GetPlugin` | ✓ | ✓ | | | 是 |
| `notification.manage` | `NotificationAdminService` | ✓ | | | | 是 |
| `registry.platform.manage` | `RegistryCredentialService`（`scope = PLATFORM`） | ✓ | | | | 是 |
| （TEAM 类，对所有 Team） | FR-TEN-003 矩阵 | 全部（owner 等价，Q1） | 只读项：`team.read`、`team.read.subtree`、`member.list`、`quota.read`、`project.read`、`workspace.read`、`snapshot.read`、`audit.team.read`、`usage.team.read` | — | `workspace-operator` 的全部权限（FR-TEN-022） | — |

- 新增平台管理 RPC 时，必须在本目录中新增或复用权限并同步本表（NFR-SEC-003）。
- `workspace.access.any` 对任何来源（含 `platform-admin`）都仍要求 Team 设置 `allowAdminAccess: true`。

**FR-TEN-022 预定义职能角色**：

| 角色 | scope | 权限 | 明确不含 |
|---|---|---|---|
| `workspace-operator` | TEAM（附加角色） | `team.read`、`project.read`、`quota.read`、`workspace.read`、`workspace.update`、`workspace.start`、`workspace.stop`、`workspace.snapshot`、`snapshot.read` | `workspace.access`、`workspace.access.any`、`workspace.delete`、`member.*`、`envvar.*`、`team.update` |
| `platform-user-admin` | PLATFORM | `user.read`、`user.update`、`user.suspend`、`user.deactivate`、`user.session.revoke`、`team.read.all` | `user.password.reset`、`user.email.update`、`role.*`、全部 TEAM 类权限 |
| `platform-workspace-operator` | PLATFORM | `workspace-operator` 的全部 TEAM 类权限（对所有 Team）、`team.read.all`、`cluster.read` | 同 `workspace-operator`；全部用户与平台配置写权限 |

## WS 工作空间生命周期

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-WS-001 | 用户可创建 Workspace，来源为：(a) Team 内 Project；(b) 任意仓库 URL（含分支/commit/PR 上下文，FR-SCM-004）；(c) 空工作空间；(d) 已有 Snapshot。创建请求指定 `teamId`、`workspaceClassId`（可选，用 Team 默认）、`ideId`（可选）、`clusterSelector`（可选）。创建返回 `workspaceId` 并立即（默认）启动。创建支持 `Idempotency-Key` 头。 | G-003, UG-01 | P0 | 用户 | AT, IT |
| FR-WS-002 | 用户可显式启动（`start`）与停止（`stop`）工作空间。停止时持久目录（`/workspace`，可配置）保留；非持久部分丢弃。停止需在 Supervisor 收到信号后给工作空间内进程 ≤ 30 s 优雅退出时间（可配置）。 | G-003 | P0 | 用户 | AT, IT |
| FR-WS-003 | 工作空间在 `inactivityTimeout`（有效值按平台默认 → Team 设置解析；平台默认 2 h，可配置；用户 2026-10-10 裁决 OQ-012："可配置，2hr"）内无活动（无 IDE 心跳、无 SSH 会话、无 CLI tunnel，Supervisor 上报）时自动停止（"休眠"）；用户可在 IDE/控制台看到倒计时；平台/Team 可设置上限。 | 成本控制 | P0 | 用户 | AT, IT |
| FR-WS-004 | 删除工作空间为软删除（状态 `DELETING` → `DELETED`，数据保留 `workspaceRetentionDays`，默认 7 天），保留期内 platform-admin/Team owner 可恢复（P1）；保留期满由 GC 硬删除持久卷与相关快照（除非快照被标记 `retain`）。 | 防误删 | P0（软删 + GC）P1（恢复） | 推导 + 用户（OQ-009 裁决：默认 7 天） | AT |
| FR-WS-005 | 用户可对 `RUNNING` 或 `STOPPED` 的工作空间创建快照（Snapshot）；快照包含持久目录内容与工作空间元数据（镜像、class、env 引用）；快照可用于创建新工作空间（FR-WS-001d）与跨 Cluster 恢复。`RUNNING` 时快照采用文件系统级一致性（先 `sync`，不保证应用级一致） | G-003 | P1 | 用户 | AT, IT |
| FR-WS-006 | `STOPPED` 超过 `archiveAfterStoppedDays` 的工作空间自动归档（`ARCHIVED`）：持久卷内容上传为归档快照，释放卷；用户启动已归档工作空间时自动恢复（`RESTORING`）。被 `pinned` 的工作空间不归档。 | 成本；Ona 同类做法 | P1 | 用户 | AT, IT |
| FR-WS-007 | 工作空间创建时选择 `WorkspaceClass`（由 platform-admin 定义：`cpu`、`memory`、`storage`、可选 `gpu`、`nodeSelector`/`tolerations` 等 Provider 特定扩展字段、`priceHint`）；Team 可限制允许的 class；创建后 class 不可更改（P2：停止状态下允许变更）。 | 资源规格化 | P0 | 推导 | AT |
| FR-WS-008 | 环境变量分三级作用域：用户级（跨 Team，可限定 repo pattern）、Team 级（owner/admin 管理）、Project 级；支持 `secret: true`（加密存储、不回显；不写入任何 K8s Secret、Pod spec 或文件，只经 Agent → Supervisor 内存通道注入进程环境，NFR-SEC-010）；启动时合并注入，优先级 Project > Team > User [Assumption]。 | 开发体验 | P0（用户级/Team 级）P1（Project 级） | 同类产品惯例 | AT |
| FR-WS-009 | 工作空间内监听的端口可被暴露，可见性仅 `private`（仅 owner 与有 `workspace.access.any` 者）/ `team`（Team 成员）两种，任何访问都需认证（C-016、FR-NET-004）；平台不提供 `public`（匿名）可见性：API 的可见性枚举不含 `public`（非法取值返回 `INVALID_ARGUMENT`），`.idekube.yaml` 中声明 `public` 按 `private` 处理并产生 `ConfigWarning`；端口可在配置文件预声明或运行时由 Supervisor 自动发现并由用户设置可见性；默认 `private`。 | 预览、团队协作 | P0（private）P1（team） | 用户（0.3.0 依 OQ-010 裁决改写） | AT, IT |
| FR-WS-010 | 用户可查询工作空间当前状态（`phase`、`conditions`、`message`、`instance` 信息、IDE URL）并可通过 SSE/WebSocket **订阅状态变化**；控制台与 CLI 都基于该订阅。 | UX 与自动化 | P0 | 推导 | AT |
| FR-WS-011 | 仓库根目录的 `.idekube.yaml`（名称 [Assumption]，OQ-002）定义：`image`（镜像或 `file: Dockerfile` 占位，Dockerfile 构建为 NG-002）、`tasks[]`（`init`/`command` 阶段）、`ports[]`（端口、可见性、`onOpen`）、`ide`、`workspaceClass` 偏好、`env`、`vscode.extensions[]`。文件有 JSON Schema，解析错误产生 `WARNING` condition 并以默认值启动。 | G-010 | P0 | 用户 | AT |
| FR-WS-012 | 同一 Workspace 的生命周期操作**串行化**：进行中的转换未完成前，冲突操作返回 `409 WORKSPACE_BUSY`（如 `STOPPING` 时 `start`）；所有写操作幂等（重复的 `stop` 对 `STOPPED` 返回成功无副作用）。 | 并发正确性 | P0 | 推导 | AT |
| FR-WS-013 | 工作空间可在同一 Team 内转移所有者（owner/admin 操作）。 | 人员变动 | P2 | 推导 | AT |
| FR-WS-014 | 用户可将工作空间 `pinned`，固定工作空间不自动归档、不被 GC；Team 可限制固定数量。 | 长期环境 | P1 | 同类产品惯例 | AT |
| FR-WS-015 | 工作空间启动时可选择 IDE（`ideId`，由平台注册的 IDE 列表：`vscode-web`（P0）、`jetbrains-*`（P1）、`none`/仅终端）；IDE 以插件形式注册，包含镜像/启动命令/就绪探针。 | NG-001 + A-006 | P0 | 推导 | AT |
| FR-WS-016 | 工作空间有最长运行时长 `maxRunningDuration`（Team 设置，默认无限 [Assumption]），到期自动停止并提前 10 分钟通知 IDE。 | 成本与安全 | P1 | 推导 | AT |
| FR-WS-017 | Supervisor 定期（默认 30 s）向控制面上报心跳与活动信号；控制面在连续 N 次（默认 6 次 = 3 min [Assumption]）未收到心跳且 Runtime 报告实例仍存在时标记 `condition: Unreachable`，并由运维策略决定是否强制停止。 | 僵尸检测 | P0 | 推导 | AT, IT |
| FR-WS-018 | 工作空间启动失败（镜像拉取失败、初始化任务失败、Cluster 无容量）时进入 `FAILED`，附带机器可读 `reason` 与人类可读 `message`；用户可重试（`start`）或删除。 | 失败一等公民 | P0 | 推导 | AT |
| FR-WS-019 | 所有生命周期状态转换产生领域事件（`workspace.phase.changed` 等，见 04-subsystems/workspace/interfaces.md）与审计事件。 | 可观测 | P0 | 推导 | AT |
| FR-WS-020 | 用户可查看工作空间的启动日志（Supervisor 初始化日志、任务输出）用于排障。 | UX | P0 | 推导 | MT, AT |
| FR-WS-021 | **所绑定 Shard 的 Agent 失联期间的命令语义**（0.3.4 由 Cluster 粒度改为 Shard 粒度，ADR-0018）：`start` 返回 `AGENT_UNAVAILABLE`；`stop`：P0（MS-01）返回 `AGENT_UNAVAILABLE` 且不改变 `desiredState`；P1（MS-02）接受并写入 `desiredState=STOPPED`（排队），`phase` 保持不变、condition `AgentUnreachable` 保留，该 Shard 的 Agent 重连并完成对账后由 Reconciler 执行停止（T8）；同 Cluster 其他 Shard 的工作空间不受影响。 | 用户 2026-10-10 裁决 OQ-020 | P0（拒绝）P1（排队） | 用户 | AT, CT |
| FR-WS-023 | **Shard 排空归档**：Shard 进入 `DRAINING`（FR-RT-015）时，系统对其上已停止的工作空间发起归档（SM-Workspace T12 的系统触发），不受 `pinned` 限制；`pinned` 的工作空间先通知 owner，在 `shardDrainNoticePeriod`（默认 72 h [Assumption]）后归档；归档失败的保留在该 Shard 上并告警，由 platform-admin 处置。 | Shard 退役需要释放卷（Round 1 PR-005）；卷不能跨 Shard 迁移 | P2 | 推导（ADR-0018） | AT |
| FR-WS-022 | **工作空间以 ID 标识与寻址**：工作空间 `id`（ULID，全局唯一、不可变）是 API 路径、Gateway 子域名/路径路由、SSH 用户名、CLI 参数与审计 `resource.id` 中唯一使用的标识；`name` 为展示名，创建时可指定或由系统生成，持有 `workspace.update` 权限者可随时任意修改，**不要求唯一**（同一 Team 内允许重名），修改不影响 URL、路由与 SSH；`description` 同样可编辑。 | 用户 2026-10-10 裁决 OQ-013："name无所谓可以任意编辑，workspace用ULID" | P0 | 用户 | AT |

## RT 运行时提供者

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-RT-001 | 定义 `RuntimeProvider` 插件接口（gRPC，见 04-subsystems/runtime/interfaces.md），最小方法集：`GetCapabilities`、`CreateInstance`、`StopInstance`、`DeleteInstance`、`DescribeInstance`、`WatchInstances`、`ListInstances`、`CreateVolume`/`DeleteVolume`、`ExecSnapshot`、`RestoreVolume`、`GetHealth`；接口不出现 Kubernetes 专有概念。 | G-004, C-004 | P0 | 用户 | RV, AT |
| FR-RT-002 | 提供 Kubernetes Provider 实现：以 Pod（workspace 容器 + Supervisor 注入）+ PVC + Service/Endpoint + NetworkPolicy 承载实例；支持 K8s 1.27+ [Assumption]；通过 `WorkspaceClass` 扩展字段映射 `nodeSelector`、`tolerations`、`runtimeClassName`、`priorityClassName`。 | 默认承载 | P0 | 用户 | IT |
| FR-RT-003 | platform-admin 可注册 Cluster：填写 Cluster 信息与 `default` Shard 的 Provider 作用域（K8s：namespace）→ 生成该 Shard 的一次性注册令牌 → 在该作用域内部署 `idekube-agent`（Helm）→ Agent 出站连接控制面并完成注册；Cluster 有 `name`、`providerType`、`region`、`labels`、管理生命周期（`PENDING` / `ACTIVE` / `CORDONED` / `DRAINING` / `DECOMMISSIONED`）与派生健康（`READY` / `DEGRADED` / `UNREACHABLE`，由各 Shard 计算，0.3.4）；容量与用量按 Shard 上报并标明数据来源；注册时自动创建 `default` Shard（FR-NET-011）。 | C-006，多集群 | P0（单集群）P1（多集群） | 用户 | IT |
| FR-RT-004 | 创建/启动工作空间时按策略选择 (Cluster, Shard)：过滤（Cluster 生命周期 `ACTIVE`、Shard 生命周期 `ACTIVE` 且 Agent `CONNECTED`（0.3.4）、支持所需 class、满足 Team 的 `clusterSelector` 标签、Team 绑定/BYO Cluster（`boundTeamIds`，用户确认 OQ-008））→ 打分（剩余容量、region 亲和、工作空间上次所在集群优先）→ 选择；无可用集群返回 `NO_CLUSTER_AVAILABLE`。已存在持久卷的工作空间**必须**在卷所在 Cluster 启动（NG-010），除非已归档。 | 多集群调度 | P0（单集群退化）P1 | 推导 | AT |
| FR-RT-005 | 隔离策略由控制面以参数下发，Provider 必须实现：同一 Shard 作用域内按 Team 隔离（0.3.4，用户裁决 OQ-043 弱隔离：K8s 下一个 Shard 一个 namespace，所有 Team 共用，以按 Team 标签的 NetworkPolicy 与 Provider 层引用校验隔离，INV-RT-011；取代 `namespaceStrategy`）、网络默认拒绝工作空间间互访（C-010）、禁止特权容器与 hostPath（默认），`seccomp`/`AppArmor` 默认 profile；Provider 通过 `GetCapabilities` 声明支持的隔离级别，控制面拒绝将需要更高隔离的 Team 调度到不支持的 Shard。 | C-010 | P0 | 推导 | AT, IT |
| FR-RT-006 | Supervisor 二进制通过 Provider 注入（K8s：init container 拷贝到共享 `emptyDir`），用户镜像无需预装；Supervisor 以 PID 1 或 `tini` 子进程方式启动 IDE 与任务。 | A-007 | P0 | A-007 | IT |
| FR-RT-007 | 支持私有镜像仓库凭据：平台级、Team 级、用户级 registry credentials（加密存储），Provider 在创建实例时注入拉取密钥。 | 企业私有镜像 | P0 | 推导 | IT |
| FR-RT-008 | Runtime Agent 持续向控制面流式上报本 Shard 的实例状态；控制面按 Shard 周期性（默认 60 s）全量对账：控制面认为存在而 Runtime 不存在（且按确定性名称直读确认不存在）→ 标记 `FAILED/reason=InstanceLost`，存在但所有权标签不符 → condition `OwnershipConflict`；Runtime 存在而控制面不认识 → 按实例 ID 全局查找，属于其他 Shard 的归 `CONFLICT`（不删除），确为孤儿的按策略（默认 10 min 后、按 Shard 批量阈值）清理；终态实例的残留实例立即删除；孤儿卷按 FR-STO-008 的定期 GC 处理（0.3.0，OQ-021）；删除规则见 INV-RT-010（0.3.4）。 | 僵尸/孤儿治理 | P0 | 推导 | AT, IT |
| FR-RT-009 | platform-admin 可 `cordon`（不再调度新实例）与 `drain`（停止全部实例并通知用户）Cluster；`decommission` 需先 drain 且无残留卷。Shard 级的 drain 与强制退役见 FR-RT-015。 | 运维 | P1 | 推导 | AT |
| FR-RT-010 | 支持扩展资源（GPU 等）通过 `WorkspaceClass.extendedResources` 透传。 | AI 开发场景 | P2 | 推导 | IT |
| FR-RT-011 | 提供 Docker（单机）Provider 参考实现以验证接口非 K8s 绑定并支撑本地开发（G-009）；须提供与 K8s 投射 token 等价的实例身份证明机制（ADR-0016）；声明 `scopedManagement=false`、`localLeaderElection=false`（每个 Docker Cluster 只有一个 Shard、不开启备用，ADR-0018）。 | G-004, G-009 | P1 | 推导 | IT |
| FR-RT-012 | Runtime Agent 与控制面之间的连接断开后，Agent 自动重连（指数退避，上限 30 s）；重连后执行本 Shard 的全量状态同步；断连期间已运行实例不受影响，活跃 Agent 继续中继 Supervisor。 | C-006, NFR-AVL-003 | P0 | 推导 | IT |
| FR-RT-013 | **每个 Shard 一组 Agent（活跃 + 可关闭的备用）**：Agent 按 Shard 注册，注册令牌与 Agent 凭据按 Shard 签发（主备共享）；开启备用时（Helm 默认开启 [Assumption]，可关闭），Agent 在 Shard 作用域内本地选主，只有 leader 持有控制面流、受理 Supervisor、建立隧道与发起变更；失去 leadership 时先停止变更并关闭 Supervisor 流与隧道；控制面以 `shard_leases` 的 `epoch` 作为 fencing 令牌（INV-RT-009）；Shard 显示备用是否在位（`standbyPresent`）；platform-admin 可按 Shard 重发注册令牌与轮换 Agent 凭据。 | 用户 2026-10-10 裁决 OQ-041（"可关掉"指备用）；单执行者（Round 1 REL-004/005、ARCH-003/004） | P0（按 Shard 注册、凭据与租约，单 Agent）P1（备用与本地选主）P2（多 Shard，OQ-045） | 用户 | AT, CT, IT |
| FR-RT-014 | **Shard 的 Provider 作用域与所有权**：每个 Shard 恰有一个 Provider 作用域（K8s：一个 namespace，用户裁决 OQ-043），同一 Cluster 内唯一（`SCOPE_TAKEN`），由部署方预先创建（Agent 不创建 namespace），有绑定工作空间时不可修改；Provider 在作用域内创建的全部对象带 cluster/shard/实体 ID 标签；Agent 只 list/watch/变更本作用域内、本 Shard 的对象；无主对象（`UNLABELED`/`UNOWNED`）只登记与告警（INV-RT-010）；Agent 校验本地配置与控制面下发的作用域及 Cluster 级 Provider 配置一致，不一致时拒绝服务（`ConfigDrift`）；不支持作用域的 Provider 每个 Cluster 只能有一个 Shard（`SCOPE_UNSUPPORTED`）。 | 用户 2026-10-10 裁决 OQ-042（API Server 负载、对象过多拖慢事件处理）与 OQ-043（一个 Shard 一个 namespace）；不越权删除（Round 1 REL-003、ARCH-012） | P0 | 用户 | AT, CT |
| FR-RT-015 | **Shard 排空与强制退役**：platform-admin 可 `drain` Shard（通知 → 停止 → 排空归档，FR-WS-023；完成后回 `CORDONED`）与 `decommission`（守卫：无绑定工作空间、作用域内孤儿已登记或清理、非最后一个 Shard）；Shard 永久丢失（如 namespace 被回收）时可 `force-decommission`（需显式确认数据丢失）：其工作空间转为 `ARCHIVED`（有归档快照）或 `FAILED(ShardLost)`，只影响该 Shard（SMR-09）。 | Shard 是独立故障域，管理员需要退役与丢失处置路径（Round 1 PR-005、REL-008） | P2 | 推导（ADR-0018） | AT |

## NET 网络接入

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-NET-001 | Gateway 以通配子域名路由工作空间 HTTP/WebSocket 流量：IDE 为 `https://<wsId>.<wsDomain>`，端口为 `https://<port>-<wsId>.<wsDomain>`，其中 `<wsId>` 为工作空间 ULID（FR-WS-022），`<wsDomain>` 为工作空间所绑定 Shard 的工作空间域（FR-NET-011）；Gateway 根据路由表（控制面按 Shard 下发，含 Cluster 与实例地址）转发到实例的 Supervisor 端口。 | G-007 | P0 | 推导 | IT |
| FR-NET-002 | 无通配符 DNS/证书时，Shard 可配置为路径前缀路由：`https://<shardHost>/ws/<wsId>/` 与 `https://<shardHost>/ws/<wsId>/port/<port>/`（`<shardHost>` 为该 Shard 的固定主机名，FR-NET-011）；此模式下 IDE 需支持 base path；Gateway 提供 cookie 作用域隔离。 | C-007 | P1 | C-007 | IT |
| FR-NET-003 | 所有工作空间流量都必须认证，无例外（C-016）：浏览器通过由控制台经一次重定向颁发的 per-workspace 短期 cookie（`Domain` 仅限该工作空间 host，ADR-0005 A2；控制台会话 cookie 永不作用于工作空间域）；非浏览器通过 `Authorization: Bearer <PAT>`（Gateway 换取工作空间访问 token）；授权规则遵循 FR-TEN-003（`workspace.access`）与端口可见性（FR-WS-009）。未认证的浏览器请求重定向到控制台登录并回跳，非浏览器返回 401；无权限返回 403。 | 安全 | P0 | 推导 + 用户（OQ-010） | AT, IT |
| FR-NET-004 | **无匿名访问**（C-016，0.3.0 依 OQ-010 裁决改写）：Gateway 对 IDE、任意端口（`private`/`team`）、SSH 与 CLI 隧道的每个访问，在转发到实例之前都必须完成认证（FR-NET-003）与授权；平台不提供 `public` 可见性，也不存在由 Team 或平台设置开启匿名访问的开关；工作空间启动进度页同样需要认证，错误页（404/502/503）不包含工作空间信息；Gateway 自身健康端点不转发到实例。原"public 端口匿名访问 + Team 开关"能力取消。 | 用户 2026-10-10 裁决 OQ-010："workspace不允许公开端口，一定要通过auth访问" | P0 | 用户 | ST, IT |
| FR-NET-005 | SSH 接入：每个 Shard 的 Gateway 暴露 SSH 端口（默认 2222）与该 Shard 的 SSH 入口主机（FR-NET-011），用户名为 `<wsId>`（或 `<wsId>#<teamSlug>`），用户公钥（FR-IAM-011）或一次性 SSH token 认证；Gateway 将连接转发到实例内 Supervisor 的 SSH 服务；支持 `scp`/`rsync`/VS Code Remote-SSH/JetBrains Gateway；CLI 与控制台从 API 获取工作空间的 SSH 入口。 | 开发者体验 | P0 | 推导 | IT |
| FR-NET-006 | CLI 提供 `idekube port-forward <wsId> <local>:<remote>`，通过 Gateway WebSocket 隧道转发 TCP 端口，无需在平台上暴露端口。 | 本地工具联调 | P1 | 推导 | IT |
| FR-NET-007 | Gateway 终止 TLS：支持静态证书、ACME（可选插件）、或由上游 Ingress/负载均衡终止（Gateway 处理明文 + `X-Forwarded-*`）。 | 异构部署 | P0 | 推导 | IT |
| FR-NET-008 | Gateway 与工作空间实例之间的连接方式按 Shard 配置（`Shard.gatewayMode`，0.3.0 起由 Cluster 移至 Shard，FR-NET-011）：`direct`（Gateway 可直接访问实例 IP，同网络）或 `tunnel`（由该 Shard 的活跃 Agent 建立到该 Shard Gateway 的反向隧道，用于 C-006 场景；Gateway 只接受本 Shard 凭据与当前 epoch 的隧道，0.3.4）。 | C-006 | P0（direct）P1（tunnel） | 推导 | IT |
| FR-NET-009 | Gateway 对每工作空间与每用户施加连接数与带宽的可配置上限，并对认证端点限流。 | 噪声邻居 | P1 | 推导 | PT |
| FR-NET-010 | Gateway 本地缓存路由表与认证密钥（JWKS），控制面短暂不可用时现有已认证会话继续工作（见 NFR-AVL-002）。 | 降级 | P0 | 推导 | IT |
| FR-NET-011 | **Shard 与每 Shard 一个 Gateway**：每个 Cluster 有 ≥ 1 个 Shard（Cluster 注册时自动创建 `default` Shard）；0.3.4 起 Shard 是 Cluster 的统一分区单元（Provider 作用域 + 一组 Agent + 一个 Gateway，ADR-0018；"每 Shard 一个 Gateway"的部署形态待 Gateway 整体重审确认，OQ-047）；platform-admin 可为 Cluster 增加、cordon、drain、decommission Shard；每个 Shard 恰由一个 Gateway（逻辑网关，可多副本）服务，具有独立的工作空间域（或 path 模式主机）、SSH 入口与 `gatewayMode`；工作空间在获得卷时由 Scheduler 绑定到其 Cluster 的一个 `ACTIVE` Shard，并在卷存续期间保持绑定（URL 稳定）；Gateway 只能获取并服务其 Shard 的路由（服务凭据按 Shard 限定）。每 Cluster 的 Shard 数上限 `runtime.maxShardsPerCluster`（默认 4 [Assumption]），以使 Gateway 总数在 C-015 规模下有界。Shard 是否携带放置约束等语义见 OQ-028。 | 用户 2026-10-10 裁决 OQ-015："每个Cluster可能需要多个Shard，每个Shard一个Gateway"；延迟、DNS 规划、故障域隔离 | P0（每 Cluster 单个 `default` Shard）P2（多 Shard，0.3.4 由 P1 调整，OQ-045） | 用户 | IT |
| FR-NET-012 | **Gateway 运维访问日志**：Gateway 为每个 HTTP 请求（WebSocket 在连接关闭时）以及每个 SSH 会话、CLI 隧道输出一条 JSON 访问日志，字段命名与脱敏规则与平台结构化日志一致（FR-OBS-003），不记录请求/响应头、query 与 body；best-effort：异步有界缓冲，满则丢弃并计指标，不阻塞请求、不 fail-closed；可配置开关与采样（错误不受采样影响）。它不是审计——访问审计由 FR-OBS-009 与 gateway spec §5.7 负责。实现默认用 `log/slog`；该热路径经基准测试证明收益后允许使用 zerolog（仅限此处）。 | 运维排障与流量分析；用户 2026-10-10 附加裁决："Gateway 访问日志如果能够用 zerolog 优化是件好事" | P0 [Assumption，优先级与默认开关/采样待 OQ-035（deferred）] | 推导 + 用户 | AT, PT |

## STO 存储与快照

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-STO-001 | 每个工作空间有且仅有一个持久卷（Volume，大小来自 WorkspaceClass），挂载于持久目录；由 Provider 创建（K8s：PVC，StorageClass 可按 Cluster 配置）；卷生命周期与工作空间一致（删除工作空间硬删时删除）。 | 数据不丢 | P0 | 推导 | IT |
| FR-STO-002 | 快照通过 Provider `ExecSnapshot` 执行：在实例内（或临时辅助 Pod 中）将持久目录打包（tar + zstd [Assumption]）并上传到 `SnapshotStore`；快照对象键结构 `snapshots/<teamId>/<workspaceId>/<snapshotId>.tar.zst`。 | FR-WS-005 | P1 | 推导 | IT |
| FR-STO-003 | 归档 = 系统自动创建的 `kind: ARCHIVE` 快照 + 删除卷；恢复 = 新建卷 + `RestoreVolume` 从快照下载解包；恢复可发生在任意具备该 SnapshotStore 访问权限的 Cluster。 | FR-WS-006 | P1 | 推导 | IT |
| FR-STO-004 | `SnapshotStore` 为插件接口（`Put`/`Get`/`Delete`/`Stat`/`PresignUpload`/`PresignDownload`），默认实现 S3 兼容；可按 Cluster/Region 配置不同 Store（C-011）。 | A-005, C-011 | P1 | 推导 | AT |
| FR-STO-005 | 快照保留策略：用户快照默认保留 90 天 [Assumption]、归档快照直至工作空间删除；超出 Team `maxSnapshotStorageGiB` 时拒绝新快照；GC 任务定期清理过期快照与孤儿对象。 | 成本 | P1 | 推导 | AT |
| FR-STO-006 | 平台计量每 Team 的卷总量与快照总量，并暴露为用量指标（FR-OBS-005）。 | 配额 | P1 | 推导 | AT |
| FR-STO-007 | 快照上传支持服务端加密（SSE-S3/SSE-KMS 可配置）；传输使用 TLS。 | C-009 | P1 | 推导 | RV |
| FR-STO-008 | **孤儿卷定期 GC**：Provider 中带平台管理标记、但控制面无对应非 `DELETED` Volume 记录的卷（孤儿卷）由周期 GC（默认每 1 h [Assumption]）按"标记 → 宽限 → 复核 → 清除"处理：首次发现即登记、告警并审计；按分类决定能否自动删除——`KNOWN_DELETED`（DB 记录该卷已删除/失败或其工作空间已 `PURGED`）与 `UNKNOWN_OLD`（无记录且卷 ID 早于 DB 中卷 ID 高水位）在宽限期 `orphanVolumeGracePeriod`（默认 7 天 [Assumption]）满、删除前复核仍为孤儿且未被挂载时删除；`UNKNOWN_NEW`（无记录且卷 ID 晚于高水位，典型原因是 DB 从旧备份恢复）与 `CONFLICT`（记录与实际不一致）**永不自动删除**，转为 `RETAINED` 并高优先级告警；单个 Shard 待删孤儿卷超过批量阈值时暂停该 Shard 的自动删除并告警（0.3.4 由 Cluster 粒度改为 Shard 粒度；GC 按 Shard 执行，该 Shard 的 Agent 失联时暂停，复核只采信该 Shard 的完整列表）；platform-admin 可列出、保留、取消保留或立即删除（需显式确认并审计）孤儿卷，可暂停 GC；删除前可将卷内容打包保存到 SnapshotStore（`snapshotBeforeDelete`，默认开启，需 Cluster 配置 SnapshotStore）。 | 用户 2026-10-10 裁决 OQ-021："设置定期的垃圾回收"；成本与数据安全平衡 | P0（登记/分类/宽限/删除）P1（删除前保存） | 用户 | AT, CT |

## SCM 项目与代码仓库

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-SCM-001 | `SCMProvider` 插件接口：`ParseContextURL`、`GetRepository`、`GetAuthorizationURL`/`ExchangeToken`（OAuth）、`GetUserToken`、`ListBranches`（可选）、`RegisterWebhook`（P1）；内置实现：`github`（含 GHE）、`gitlab`（含自托管）、`generic-git`（仅 URL + 凭据），`bitbucket` P2。 | G-006 | P0（github/gitlab/generic）P2（bitbucket） | 推导 | AT |
| FR-SCM-002 | 用户可对 SCM 连接做 OAuth 授权，token 加密存储；启动工作空间时以 `git credential helper` 方式注入（不落盘明文），token 过期自动刷新。 | 私有仓库 | P0 | 推导 | IT |
| FR-SCM-003 | `Project`：归属 Team，包含 `name`、`repositoryUrl`、`defaultBranch`、`scmConnectionId`、配置覆盖（class、IDE、env）；从 Project 创建的工作空间继承其配置。 | 团队标准化 | P0 | 推导 | AT |
| FR-SCM-004 | 从上下文 URL 解析启动上下文：仓库 URL、`/tree/<branch>`、`/commit/<sha>`、`/pull/<n>`（GitHub）、`/-/merge_requests/<n>`（GitLab），输出 `{repo, ref, refType, checkoutStrategy}`。 | Gitpod 式体验 | P0 | 用户/同类产品惯例 | AT |
| FR-SCM-005 | Project 可注册 SCM Webhook 以接收 push 事件（为 Prebuild 预留，NG-003）。 | 预留 | P1 | 推导 | IT |
| FR-SCM-006 | 支持 Team 级 Deploy Key / SSH 凭据用于无 OAuth 的 `generic-git`。 | 气隙/自托管 Git | P1 | 推导 | IT |

## OBS 可观测性与审计

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-OBS-001 | 所有写操作与访问事件生成结构化审计事件（schema：`id`（生产者生成的 ULID，跨层去重键）、`time`、`actor{type,id,ip,userAgent}`、`action`、`resource{type,id,teamId}`、`outcome`、`details`、`requestId`）；审计采用**分层持久化**（ADR-0014）：L0 本地审计文件（每个控制面进程同步追加写，恒开，FR-OBS-009）、L1 数据库（与业务写同事务的 outbox → `audit_events` 追加表，即 `database` sink）、L2 外部 `AuditSink` 插件（内置：`stdout`、`webhook`、`s3`，P1：`syslog`、`kafka`；由 Dispatcher 异步 at-least-once 投递，投递失败重试不丢）。**fail-closed**（用户 2026-10-10 确认 OQ-019）：操作的审计事件未能写入其强制层（DB 写路径 = 同事务 outbox；Gateway 访问 = L0 本地审计文件）时，该操作失败或被拒绝。 | C-008, G-008；OQ-019 裁决 | P0（L0、L1、stdout）P1（其余 Sink） | 用户 | AT |
| FR-OBS-002 | 所有组件暴露 Prometheus `/metrics`，关键指标见 04-subsystems/observability/spec.md（如 `idekube_workspace_phase_total`、`idekube_workspace_start_duration_seconds`、`idekube_shard_capacity_cpu_cores`，0.3.4 由 Cluster 级改为 Shard 级）。 | 运维 | P0 | 推导 | AT |
| FR-OBS-003 | 结构化 JSON 日志（`log/slog`），含 `request_id`、`trace_id`、`workspace_id`、`team_id`、`user_id` 等字段（命名见 observability interfaces §4）；机密键与 JWT 形态值自动脱敏；日志级别可运行时调整。唯一例外的编码实现见 FR-NET-012。 | 排障 | P0 | 推导 + 用户（2026-10-10 裁决：统一使用 log/slog） | RV |
| FR-OBS-004 | OpenTelemetry 分布式追踪，跨 API → 控制器 → Agent → Supervisor 传播 `traceparent`。 | 排障 | P1 | 推导 | IT |
| FR-OBS-005 | 用量计量：按 Team/用户/WorkspaceClass 记录工作空间运行时长（workspace-seconds）、存储 GiB-小时；提供查询 API 与导出（CSV）。不做计费（NG-004）。 | 成本透明 | P1 | 推导 | AT |
| FR-OBS-006 | 审计查询 API：按时间、actor、action、resource、teamId 过滤；`platform-auditor` 可查全平台，Team `auditor` 可查本 Team；支持导出（JSONL）。 | UG-05 | P1 | 用户 | AT |
| FR-OBS-007 | 每个组件提供 `/healthz`（存活）与 `/readyz`（就绪，含依赖检查）。 | K8s 部署 | P0 | 推导 | AT |
| FR-OBS-008 | 通知：工作空间即将自动停止、启动失败、配额接近上限等事件可通过 `Notifier` 插件（IDE 内通知 P0、Webhook P1、Email P2）送达。 | UX | P0（IDE 内）P1 | 推导 | IT |
| FR-OBS-009 | **本地审计文件（L0，`file` sink）**：server、controller、gateway 每个进程把自身产生的每条审计事件以 JSONL 同步追加写入本地审计文件（组提交 fsync，窗口默认 10 ms [Assumption]）；文件仅追加、权限 0600、按大小/时间轮转并按保留策略清理，尚未补传到控制面的 Gateway 文件不得清理；该 sink 恒开、不可禁用，同时作为企业日志采集器（如节点日志代理）可直接采集的审计日志源。DB 写路径上 L0 在事务提交后写入（冗余副本；写失败计指标与告警，连续失败使进程 `/readyz` 失败，不回滚已提交事务）；Gateway 上 L0 是强制层，在放行访问前写入，写失败即拒绝访问（503 `AUDIT_UNAVAILABLE`），并在控制面可达时把 L0 中的事件按游标补传到控制面写入 L1（at-least-once，以事件 `id` 去重）。本地审计文件所用卷类型见 OQ-031。 | C-008；用户 2026-10-10 对 OQ-019 的补充裁决："需要配合多种审计日志源，低级审计日志源包括本地audit文件，几乎不可能失败" | P0 | 用户 + 推导 | AT, CT |

## PLG 插件框架

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-PLG-001 | 定义扩展点（Extension Point）注册表，首批扩展点：`IdentityProvider`、`RuntimeProvider`、`SnapshotStore`、`SCMProvider`、`AuditSink`、`Notifier`、`IDEProvider`、`ClusterScheduler`（打分策略）、`AuthorizationHook`（P2）。每个扩展点有版本化的 gRPC/Go 接口定义。 | G-006 | P0 | 用户 | RV |
| FR-PLG-002 | 内置插件（in-process）：编译进宿主进程的二进制，由该进程的组装层显式注册（不使用 `init()` 自注册或空白 import），按配置启用；核心模块对插件只有接口依赖（depguard 保证）；内置插件的调用与外部插件经同一包装（超时、熔断、指标、trace，INV-PLG-002），业务代码只能获得包装后的实例（ADR-0015）。 | 简单性；可测试性 | P0 | 推导 + 用户（2026-10-10 裁决：在进程组装层显式注册） | RV, AT |
| FR-PLG-003 | 外部插件（out-of-process）：独立进程/容器，通过 gRPC（Unix socket 或 TCP + mTLS）与核心通信，采用 handshake 协议协商扩展点类型与版本；核心对外部插件做健康检查与超时隔离。 | 异构环境、语言无关 | P1 | 推导 | IT |
| FR-PLG-004 | 插件配置在主配置文件 `plugins:` 段声明（`name`、`type`、`extensionPoint`、`mode: builtin|external`、`endpoint`、`config`），启动时按插件提供的 JSON Schema 校验，不合法则启动失败并指明路径。 | 可运维 | P0 | 推导 | AT |
| FR-PLG-005 | 插件版本协商：插件声明支持的接口版本区间，核心拒绝不兼容插件；插件故障（不可达、超时）产生指标与告警，且不影响其他扩展点。 | 稳定性 | P1 | 推导 | IT |
| FR-PLG-006 | 提供插件 SDK（Go，P1；protobuf 定义语言无关）与脚手架模板、一致性测试套件（conformance tests），任何 RuntimeProvider/IdentityProvider 实现都必须通过。 | 生态 | P1 | 推导 | AT |

## ADM 平台管理

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-ADM-001 | 平台配置来源优先级：命令行参数 > 环境变量 > 配置文件（YAML）> 默认值；配置有 JSON Schema 并在启动时校验；敏感项支持 `${env:VAR}` 与 `${file:/path}` 引用；部分运行时可变项（IdP、Cluster、WorkspaceClass、策略）存储于数据库并可通过 API/控制台修改。 | 可运维 | P0 | 推导 | AT |
| FR-ADM-002 | platform-admin 可通过 API/控制台 CRUD `WorkspaceClass`（删除需无工作空间引用，或先 `deprecated`）。 | FR-WS-007 | P0 | 推导 | AT |
| FR-ADM-003 | 全局策略：默认/上限 `inactivityTimeout`、允许的镜像仓库白名单（正则）、是否允许用户创建 Team、是否启用个人 Team、默认配额、`maintenanceMode`（拒绝新建/启动，运行中不受影响，返回 `MAINTENANCE_MODE`）。 | 治理 | P0 | 推导 | AT |
| FR-ADM-004 | Web 控制台（SPA）：登录、工作空间列表/详情/操作、Team 管理、Project、设置（SSH key、PAT、env、SCM 授权）、管理员区（IdP、Cluster、Class、策略、用户、审计）。 | UX | P0（核心页）P1（管理员区全量） | 推导 | MT |
| FR-ADM-005 | CLI `idekube`：`login`、`ws list/create/start/stop/delete/ssh/port-forward/logs`、`team`、`admin cluster/class/idp`；输出支持 `--json`。 | 自动化 | P0（核心命令）P1 | 推导 | AT |
| FR-ADM-006 | 用户管理：持有相应 PLATFORM 类权限者（FR-TEN-020）可列出/搜索用户、查看其身份与 Team（`user.read`）；修改资料（`user.update`：显示名、头像；`user.email.update`：`primaryEmail`，仅 `platform-admin`，新值须为该用户某个 `ACTIVE` 且已验证的 Identity 的邮箱 [Assumption，OQ-040]）；挂起/恢复（`user.suspend`）、注销（`user.deactivate`）、撤销会话（`user.session.revoke`）；重置本地密码（`user.password.reset`，仅 `platform-admin`）。平台角色的授予与撤销不属于用户管理，经 tenancy 的 `role.assign`（FR-TEN-021）。非 `platform-admin` 的写操作受目标规则约束（FR-TEN-021）；不得挂起或注销最后一个 `platform-admin`（INV-TEN-017）。 | FR-IAM-008；用户 2026-10-10 提出的 HR 场景与"缺少修改用户资料 RPC" | P0（由 `platform-admin` 执行，含修改资料）P2（委派给 `platform-user-admin` 等） | 用户 + 推导 | AT |
| FR-ADM-007 | 数据库 schema 迁移随版本自动执行（可禁用自动执行，提供平台侧运维子命令 `idekube-platform migrate`，ADR-0019）；向后兼容 N-1 版本的滚动升级（NFR-OPS-005）。 | 升级 | P0 | 推导 | IT |

## 需求数量统计

| 模块 | P0 | P1 | P2 | 合计 |
|---|---|---|---|---|
| IAM | 9 | 3 | 1 | 14（部分条目含多优先级） |
| TEN | 10 | 8 | 4 | 22（部分条目含多优先级） |
| WS | 16 | 5 | 2 | 23 |
| RT | 10 | 4 | 3 | 15（部分条目含多优先级） |
| NET | 9 | 3 | 0 | 12 |
| STO | 2 | 6 | 0 | 8 |
| SCM | 4 | 2 | 0 | 6 |
| OBS | 6 | 3 | 0 | 9 |
| PLG | 3 | 3 | 0 | 6 |
| ADM | 6 | 1 | 0 | 7 |

> 0.3.0：新增 FR-IAM-014、FR-WS-021、FR-WS-022、FR-NET-011、FR-STO-008、FR-OBS-009；FR-NET-004 由 P1（public 端口）改写为 P0（无匿名访问）。0.3.1：新增 FR-NET-012；改写 FR-PLG-002、FR-OBS-003、FR-WS-008。0.3.3：新增 FR-TEN-020~022；改写 FR-TEN-004/005/009/014、FR-IAM-004/006/009、FR-ADM-006，FR-TEN-003 增加说明（ADR-0017）。0.3.4：新增 FR-RT-013~015、FR-WS-023；改写 FR-RT-003/004/005/008/009/011/012、FR-NET-008/011（多 Shard 由 P1 调整为 P2）、FR-WS-021、FR-STO-008（ADR-0018）。0.3.5：FR-ADM-007 的迁移命令改为 `idekube-platform migrate`（ADR-0019），需求本身不变。
