# 功能需求

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 功能需求 |
| 状态 | Draft |
| 版本 | 0.2.0 |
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
| FR-IAM-004 | 系统提供会话管理：登录签发会话（HttpOnly Cookie，承载短期 access token + 可刷新 refresh），可配置空闲超时（默认 7 天 [Assumption]）与绝对超时（默认 30 天 [Assumption]）；用户可查看并撤销自己的会话；管理员可撤销任意用户的全部会话。 | 安全基线 | P0 | 推导 | AT, IT |
| FR-IAM-005 | 用户可创建**个人访问令牌（PAT）**用于 CLI/API，令牌具有名称、过期时间、作用域（scope 列表）；令牌明文只展示一次；可撤销。 | CLI、CI 集成 | P0 | 同类产品惯例 | AT |
| FR-IAM-006 | `local` 身份源支持用户名/邮箱 + 密码登录，密码以 Argon2id 哈希存储，支持密码策略（最小长度、复杂度）与管理员重置、用户自助修改。[Assumption] 不支持自助注册（除非显式开启）。 | 无外部 IdP 的小团队与紧急后门账号 | P0 | 用户 | AT |
| FR-IAM-007 | 首次通过外部 IdP 登录的用户按 JIT（Just-In-Time）方式自动创建 User；IdP 可配置 `allowedEmailDomains` 白名单、`allowSignup` 开关；拒绝时给出明确错误码 `IAM_SIGNUP_NOT_ALLOWED`。 | 企业需控制谁能进入平台 | P0 | 推导 | AT |
| FR-IAM-008 | User 具有状态 `ACTIVE` / `SUSPENDED` / `DEACTIVATED`（见 02-domain/state-machines.md）；`SUSPENDED` 或 `DEACTIVATED` 后，其所有会话与 PAT 在 ≤ 60 s 内失效，其运行中的工作空间按 Team 策略停止（默认停止）。 | 离职/安全事件处置 | P0 | 推导 | AT, IT |
| FR-IAM-009 | 可配置 IdP 的 claim/组 → Team 成员身份与角色的映射规则（如 OIDC `groups` claim 中 `dev-team-a` → Team `team-a` 的 `member`）；每次登录时同步（增加/移除由映射产生的成员身份，不影响手动添加的成员身份）。 | 企业希望以 IdP 组为准 | P1 | 推导 + A-008 | AT, IT |
| FR-IAM-010 | 本地账号支持 TOTP 多因素认证；外部 IdP 的 MFA 由 IdP 负责，平台可要求 IdP 返回 `amr`/`acr` 表明已 MFA（可配置强制）。 | 企业安全 | P2 | 推导 | AT |
| FR-IAM-011 | 用户可管理 SSH 公钥（添加/删除/列出），用于 SSH 接入工作空间（FR-NET-005）。 | 开发者体验 | P0 | 推导 | AT |
| FR-IAM-012 | 系统内部组件（Runtime Agent、Gateway、Supervisor）使用**服务身份**（长期 agent token 或 mTLS 证书）认证，与用户身份体系分离，拥有最小权限作用域。 | 安全与可审计 | P0 | 推导 | RV, AT |
| FR-IAM-013 | 所有认证相关事件（登录成功/失败、登出、令牌创建/撤销、身份关联）产生审计事件（见 FR-OBS-001）。 | C-008 | P0 | 推导 | AT |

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
| `workspace.start` / `workspace.stop` / `workspace.delete` / `workspace.snapshot` | ✓ | ✓ | own | |
| `workspace.access`（打开 IDE / SSH / 私有端口） | own | own | own | |
| `workspace.access.any`（访问他人工作空间，需 Team 设置 `allowAdminAccess: true`） | ✓* | ✓* | | |
| `snapshot.read` / `snapshot.delete` | ✓ | ✓ | own | ✓（read） |
| `envvar.team.manage` | ✓ | ✓ | | |
| `envvar.own.manage` | ✓ | ✓ | ✓ | |
| `audit.team.read` | ✓ | ✓ | | ✓ |
| `usage.team.read` | ✓ | ✓ | | ✓ |

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-TEN-004 | 平台级角色：`platform-admin`（全部权限，包括所有 Team 的 owner 等价权限、IdP/Cluster/WorkspaceClass/全局策略管理、用户管理）与 `platform-auditor`（全平台只读 + 审计日志）。平台角色通过配置文件引导（bootstrap admin）或由现有 platform-admin 授予。 | 平台治理 | P0 | 用户 | AT |
| FR-TEN-005 | 一个用户可以是任意多个 Team 的成员，在每个 Team 中有且仅有一个角色；角色之间相互独立。 | 用户原话 | P0 | 用户 | AT |
| FR-TEN-006 | 每个 Team 有配额 `Quota`：`maxWorkspaces`（总数，含已停止）、`maxRunningWorkspaces`、`maxWorkspacesPerUser`、`maxRunningPerUser`、`maxCpuCores`、`maxMemoryGiB`、`maxStorageGiB`、`maxSnapshotStorageGiB`、`allowedWorkspaceClasses[]`；平台有全局默认与上限；配额检查在创建/启动时**原子**执行，超限返回 `QUOTA_EXCEEDED` 并指明哪一项。 | 资源治理 | P0（总数/运行数）P1（其余） | 用户 | AT, IT |
| FR-TEN-007 | 每个用户在创建时自动获得一个**个人 Team**（`slug` = `u-<userId>`，`kind: PERSONAL`，仅自己为 owner，不可邀请成员、不可删除直到用户注销）。[假设 A-009] 平台策略可禁用个人 Team。 | 统一所有权模型 | P0 | A-009 | AT |
| FR-TEN-008 | Team 设置（`TeamSettings`）：`defaultWorkspaceClass`、`allowedWorkspaceClasses`、`defaultClusterSelector`、`inactivityTimeout`（默认 30 min [Assumption]）、`maxRunningDuration`、`allowPublicPorts`（默认 false）、`allowAdminAccess`（默认 false）、`workspaceRetentionDays`（删除后保留，默认 7 [Assumption]）、`archiveAfterStoppedDays`（默认 14 [Assumption]）、`memberRemovalPolicy`。 | 团队自治 | P0（核心项）P1（全部） | 推导 | AT |
| FR-TEN-009 | 支持自定义 Team 角色（权限字符串组合），内置角色不可修改。 | 大企业精细化 | P2 | 推导 | AT |
| FR-TEN-010 | 所有 Workspace、Project、Snapshot、Team 级环境变量都归属于且仅归属于一个 Team（`teamId` 非空且不可变）。 | INV 基础 | P0 | 推导 | AT, RV |
| FR-TEN-011 | Team 归档（`ARCHIVED`）后：停止全部工作空间、禁止新建、保留数据直至删除；可恢复为 `ACTIVE`。Team 删除需先归档，删除时按保留期清理所有资源。 | 团队生命周期 | P1 | 推导 | AT |
| FR-TEN-012 | 所有 Team/成员/角色/配额变更产生审计事件。 | C-008 | P0 | 推导 | AT |
| FR-TEN-013 | **Team 嵌套**：Team 可拥有 `parentTeamId` 形成树；根 Team 无父；`owner`/`admin` 可在其 Team 下创建子 Team（`team.create_child`）；树深度 ≤ `tenancy.maxTeamDepth`（默认 5，根为 0 [Assumption]）；`slug` 仍全局唯一 [Assumption]；`kind: PERSONAL` 的 Team 不可有父也不可有子；提供子树列表/树查询 API。数据模型（`parent_team_id`、`path`、`depth`）在 MS-01 落库，API 在 MS-02 开放。 | 用户 2026-10-10 裁决 OQ-003 | P1（schema P0） | 用户 | AT |
| FR-TEN-014 | **角色沿树向下继承**：用户在 Team T 的角色自动适用于 T 的全部后代（继承成员）；有效角色 = max(直接角色, 继承角色)（角色序 owner > admin > member > auditor）；子 Team 可设置 `memberInheritance: inherit\|none`（默认 inherit [Assumption]）阻断 `member`/`auditor` 的继承，但**不能**阻断 `owner`/`admin` 的继承（祖先管理权不可收窄）；不能用直接成员身份降低某人的继承角色（OQ-026）。 | 委派管理与简单可解释 | P1 | 推导 + 用户裁决 | AT |
| FR-TEN-015 | **配额分层**：每个 Team 有自己的 Quota（可为空=继承父/平台默认）；子 Team 的每个非空配额字段 ≤ 父 Team 的有效配额（否则 `QUOTA_EXCEEDS_PARENT_LIMIT`）；父 Team 的用量 = 其子树所有 Team 直接资源之和；在任一 Team 预留资源时，必须同时满足该 Team 自身配额与**所有祖先**的子树聚合配额，且检查与写入在同一事务中（按 root → leaf 顺序锁定祖先行以避免死锁，保持 NFR-ISO-002）。 | 分层治理 | P1 | 推导 + 用户裁决 | AT |
| FR-TEN-016 | **Team 移动（reparent）**：root 或子 Team 可被 `owner`（需同时为目标父 Team 的 `owner`/`admin`）移动到新父 Team；守卫：不成环、深度不超限、目标父 `ACTIVE`、非 PERSONAL；移动后继承关系与配额校验重新计算，用量超出新祖先配额时拒绝（`QUOTA_EXCEEDED`）。 | 组织重组 | P2 | 推导 | AT |
| FR-TEN-017 | **继承成员可见性与审计**：成员列表默认仅直接成员，`includeInherited=true` 时返回继承成员并标注 `inheritedFromTeamId`；审计事件中由继承角色获得的授权记录 `details.via = {teamId, role}`；仅直接成员身份变化产生 `tenancy.membership.changed`，但授权缓存失效传播到整棵子树。 | 可解释、可审计 | P1 | 推导 | AT |
| FR-TEN-018 | **归档/删除级联**：归档 Team 级联归档全部后代（`AutoArchived/ParentArchived`）；子 Team 不可在父 `ARCHIVED` 时取消归档；删除 Team 要求其所有子 Team 已 `DELETED`（`TEAM_HAS_CHILDREN`，自底向上删除）[Assumption，OQ-025]。 | 一致性 | P1 | 推导 | AT |
| FR-TEN-019 | **设置继承**：TeamSettings 的空值字段沿树向上取父 Team 的有效值，最终回落到平台默认；受上限约束的字段（`inactivityTimeout`、`maxRunningDuration`）子 Team 不得超过父 Team 的有效值；`boundClusterIds`/`clusterSelector`/`isolationLevel` 子 Team 继承且只能收窄（子集）。 | 分层治理 | P1 | 推导 | AT |

## WS 工作空间生命周期

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-WS-001 | 用户可创建 Workspace，来源为：(a) Team 内 Project；(b) 任意仓库 URL（含分支/commit/PR 上下文，FR-SCM-004）；(c) 空工作空间；(d) 已有 Snapshot。创建请求指定 `teamId`、`workspaceClassId`（可选，用 Team 默认）、`ideId`（可选）、`clusterSelector`（可选）。创建返回 `workspaceId` 并立即（默认）启动。创建支持 `Idempotency-Key` 头。 | G-003, UG-01 | P0 | 用户 | AT, IT |
| FR-WS-002 | 用户可显式启动（`start`）与停止（`stop`）工作空间。停止时持久目录（`/workspace`，可配置）保留；非持久部分丢弃。停止需在 Supervisor 收到信号后给工作空间内进程 ≤ 30 s 优雅退出时间（可配置）。 | G-003 | P0 | 用户 | AT, IT |
| FR-WS-003 | 工作空间在 `inactivityTimeout` 内无活动（无 IDE 心跳、无 SSH 会话、无 CLI tunnel，Supervisor 上报）时自动停止（"休眠"）；用户可在 IDE/控制台看到倒计时；平台/Team 可设置上限。 | 成本控制 | P0 | 用户 | AT, IT |
| FR-WS-004 | 删除工作空间为软删除（状态 `DELETING` → `DELETED`，数据保留 `workspaceRetentionDays`），保留期内 platform-admin/Team owner 可恢复（P1）；保留期满由 GC 硬删除持久卷与相关快照（除非快照被标记 `retain`）。 | 防误删 | P0（软删 + GC）P1（恢复） | 推导 + OQ-009 | AT |
| FR-WS-005 | 用户可对 `RUNNING` 或 `STOPPED` 的工作空间创建快照（Snapshot）；快照包含持久目录内容与工作空间元数据（镜像、class、env 引用）；快照可用于创建新工作空间（FR-WS-001d）与跨 Cluster 恢复。`RUNNING` 时快照采用文件系统级一致性（先 `sync`，不保证应用级一致） | G-003 | P1 | 用户 | AT, IT |
| FR-WS-006 | `STOPPED` 超过 `archiveAfterStoppedDays` 的工作空间自动归档（`ARCHIVED`）：持久卷内容上传为归档快照，释放卷；用户启动已归档工作空间时自动恢复（`RESTORING`）。被 `pinned` 的工作空间不归档。 | 成本；Ona 同类做法 | P1 | 用户 | AT, IT |
| FR-WS-007 | 工作空间创建时选择 `WorkspaceClass`（由 platform-admin 定义：`cpu`、`memory`、`storage`、可选 `gpu`、`nodeSelector`/`tolerations` 等 Provider 特定扩展字段、`priceHint`）；Team 可限制允许的 class；创建后 class 不可更改（P2：停止状态下允许变更）。 | 资源规格化 | P0 | 推导 | AT |
| FR-WS-008 | 环境变量分三级作用域：用户级（跨 Team，可限定 repo pattern）、Team 级（owner/admin 管理）、Project 级；支持 `secret: true`（加密存储、不回显）；启动时合并注入，优先级 Project > Team > User [Assumption]。 | 开发体验 | P0（用户级/Team 级）P1（Project 级） | 同类产品惯例 | AT |
| FR-WS-009 | 工作空间内监听的端口可被暴露，可见性 `private`（仅 owner 与有 `workspace.access.any` 者）/ `team`（Team 所有成员）/ `public`（匿名，需 `allowPublicPorts`）；端口可在配置文件预声明或运行时由 Supervisor 自动发现并由用户设置可见性；默认 `private`。 | 预览、协作 | P0（private）P1（team/public） | 用户 | AT, IT |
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

## RT 运行时提供者

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-RT-001 | 定义 `RuntimeProvider` 插件接口（gRPC，见 04-subsystems/runtime/interfaces.md），最小方法集：`GetCapabilities`、`CreateInstance`、`StopInstance`、`DeleteInstance`、`DescribeInstance`、`WatchInstances`、`ListInstances`、`CreateVolume`/`DeleteVolume`、`ExecSnapshot`、`RestoreVolume`、`GetHealth`；接口不出现 Kubernetes 专有概念。 | G-004, C-004 | P0 | 用户 | RV, AT |
| FR-RT-002 | 提供 Kubernetes Provider 实现：以 Pod（workspace 容器 + Supervisor 注入）+ PVC + Service/Endpoint + NetworkPolicy 承载实例；支持 K8s 1.27+ [Assumption]；通过 `WorkspaceClass` 扩展字段映射 `nodeSelector`、`tolerations`、`runtimeClassName`、`priorityClassName`。 | 默认承载 | P0 | 用户 | IT |
| FR-RT-003 | platform-admin 可注册 Cluster：生成一次性注册令牌 → 在集群内部署 `idekube-agent`（Helm）→ agent 出站连接控制面并完成注册；Cluster 有 `name`、`providerType`、`region`、`labels`、状态（`PENDING` / `READY` / `DEGRADED` / `UNREACHABLE` / `CORDONED` / `DRAINING` / `DECOMMISSIONED`）、容量与用量（可调度 CPU/内存、运行实例数）。 | C-006，多集群 | P0（单集群）P1（多集群） | 用户 | IT |
| FR-RT-004 | 创建/启动工作空间时按策略选择 Cluster：过滤（`READY`、支持所需 class、满足 Team 的 `clusterSelector` 标签、Team 绑定/BYO Cluster（OQ-008））→ 打分（剩余容量、region 亲和、工作空间上次所在集群优先）→ 选择；无可用集群返回 `NO_CLUSTER_AVAILABLE`。已存在持久卷的工作空间**必须**在卷所在 Cluster 启动（NG-010），除非已归档。 | 多集群调度 | P0（单集群退化）P1 | 推导 | AT |
| FR-RT-005 | 隔离策略由控制面以参数下发，Provider 必须实现：`namespaceStrategy`（`per-team` 默认 / `per-workspace` / `shared`）、网络默认拒绝工作空间间互访（C-010）、禁止特权容器与 hostPath（默认），`seccomp`/`AppArmor` 默认 profile；Provider 通过 `GetCapabilities` 声明支持的隔离级别，控制面拒绝将需要更高隔离的 Team 调度到不支持的 Cluster。 | C-010 | P0 | 推导 | AT, IT |
| FR-RT-006 | Supervisor 二进制通过 Provider 注入（K8s：init container 拷贝到共享 `emptyDir`），用户镜像无需预装；Supervisor 以 PID 1 或 `tini` 子进程方式启动 IDE 与任务。 | A-007 | P0 | A-007 | IT |
| FR-RT-007 | 支持私有镜像仓库凭据：平台级、Team 级、用户级 registry credentials（加密存储），Provider 在创建实例时注入拉取密钥。 | 企业私有镜像 | P0 | 推导 | IT |
| FR-RT-008 | Runtime Agent 持续向控制面流式上报实例状态；控制面周期性（默认 60 s）全量对账：控制面认为存在而 Runtime 不存在 → 标记 `FAILED/reason=InstanceLost`；Runtime 存在而控制面不认识 → 标记孤儿并按策略（默认 10 min 后删除）清理。 | 僵尸/孤儿治理 | P0 | 推导 | AT, IT |
| FR-RT-009 | platform-admin 可 `cordon`（不再调度新实例）与 `drain`（停止全部实例并通知用户）Cluster；`decommission` 需先 drain 且无残留卷。 | 运维 | P1 | 推导 | AT |
| FR-RT-010 | 支持扩展资源（GPU 等）通过 `WorkspaceClass.extendedResources` 透传。 | AI 开发场景 | P2 | 推导 | IT |
| FR-RT-011 | 提供 Docker（单机）Provider 参考实现以验证接口非 K8s 绑定并支撑本地开发（G-009）。 | G-004, G-009 | P1 | 推导 | IT |
| FR-RT-012 | Runtime Agent 与控制面之间的连接断开后，Agent 自动重连（指数退避，上限 30 s）；重连后执行全量状态同步；断连期间已运行实例不受影响。 | C-006, NFR-AVL-003 | P0 | 推导 | IT |

## NET 网络接入

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-NET-001 | Gateway 以通配子域名路由工作空间 HTTP/WebSocket 流量：IDE 为 `https://<wsId>.<wsDomain>`，端口为 `https://<port>-<wsId>.<wsDomain>`；Gateway 根据路由表（控制面下发，含 Cluster 与实例地址）转发到实例的 Supervisor 端口。 | G-007 | P0 | 推导 | IT |
| FR-NET-002 | 无通配符 DNS/证书时，可配置路径前缀路由：`https://<host>/ws/<wsId>/` 与 `https://<host>/ws/<wsId>/port/<port>/`；此模式下 IDE 需支持 base path；Gateway 提供 cookie 作用域隔离。 | C-007 | P1 | C-007 | IT |
| FR-NET-003 | 所有非 `public` 端口访问必须认证：浏览器通过平台会话 Cookie（作用域 `.<wsDomain>` 或由 Gateway 颁发的 per-workspace 短期 cookie）；非浏览器通过 `Authorization: Bearer <PAT>`；授权规则遵循 FR-TEN-003（`workspace.access`）。未认证重定向到登录并回跳；无权限返回 403。 | 安全 | P0 | 推导 | AT, IT |
| FR-NET-004 | `public` 端口允许匿名访问，但 Gateway 仍记录访问审计（采样）并可被 Team 关闭（OQ-010）。 | 分享预览 | P1 | 用户 | IT |
| FR-NET-005 | SSH 接入：Gateway 暴露 SSH 端口（默认 2222），用户名为 `<wsId>`（或 `<wsId>#<teamSlug>`），用户公钥（FR-IAM-011）或一次性 SSH token 认证；Gateway 将连接转发到实例内 Supervisor 的 SSH 服务；支持 `scp`/`rsync`/VS Code Remote-SSH/JetBrains Gateway。 | 开发者体验 | P0 | 推导 | IT |
| FR-NET-006 | CLI 提供 `idekube port-forward <wsId> <local>:<remote>`，通过 Gateway WebSocket 隧道转发 TCP 端口，无需在平台上暴露端口。 | 本地工具联调 | P1 | 推导 | IT |
| FR-NET-007 | Gateway 终止 TLS：支持静态证书、ACME（可选插件）、或由上游 Ingress/负载均衡终止（Gateway 处理明文 + `X-Forwarded-*`）。 | 异构部署 | P0 | 推导 | IT |
| FR-NET-008 | Gateway 与工作空间实例之间的连接方式可按 Cluster 配置：`direct`（Gateway 可直接访问实例 IP，同网络）或 `tunnel`（经 Runtime Agent 建立的反向隧道，用于 C-006 场景）。 | C-006 | P0（direct）P1（tunnel） | 推导 | IT |
| FR-NET-009 | Gateway 对每工作空间与每用户施加连接数与带宽的可配置上限，并对认证端点限流。 | 噪声邻居 | P1 | 推导 | PT |
| FR-NET-010 | Gateway 本地缓存路由表与认证密钥（JWKS），控制面短暂不可用时现有已认证会话继续工作（见 NFR-AVL-002）。 | 降级 | P0 | 推导 | IT |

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
| FR-OBS-001 | 所有写操作与访问事件生成结构化审计事件（schema：`id`、`time`、`actor{type,id,ip,userAgent}`、`action`、`resource{type,id,teamId}`、`outcome`、`details`、`requestId`）；先写入本地追加表（outbox），再异步投递到 `AuditSink` 插件（内置：`database`、`stdout`、`webhook`、`s3`，P1：`syslog`、`kafka`）；投递失败重试不丢。 | C-008, G-008 | P0（database/stdout）P1（其余） | 用户 | AT |
| FR-OBS-002 | 所有组件暴露 Prometheus `/metrics`，关键指标见 04-subsystems/observability/spec.md（如 `idekube_workspace_phase_total`、`idekube_workspace_start_duration_seconds`、`idekube_cluster_capacity`）。 | 运维 | P0 | 推导 | AT |
| FR-OBS-003 | 结构化 JSON 日志，含 `requestId`、`traceId`、`workspaceId`、`teamId`、`userId` 字段；日志级别可运行时调整。 | 排障 | P0 | 推导 | RV |
| FR-OBS-004 | OpenTelemetry 分布式追踪，跨 API → 控制器 → Agent → Supervisor 传播 `traceparent`。 | 排障 | P1 | 推导 | IT |
| FR-OBS-005 | 用量计量：按 Team/用户/WorkspaceClass 记录工作空间运行时长（workspace-seconds）、存储 GiB-小时；提供查询 API 与导出（CSV）。不做计费（NG-004）。 | 成本透明 | P1 | 推导 | AT |
| FR-OBS-006 | 审计查询 API：按时间、actor、action、resource、teamId 过滤；`platform-auditor` 可查全平台，Team `auditor` 可查本 Team；支持导出（JSONL）。 | UG-05 | P1 | 用户 | AT |
| FR-OBS-007 | 每个组件提供 `/healthz`（存活）与 `/readyz`（就绪，含依赖检查）。 | K8s 部署 | P0 | 推导 | AT |
| FR-OBS-008 | 通知：工作空间即将自动停止、启动失败、配额接近上限等事件可通过 `Notifier` 插件（IDE 内通知 P0、Webhook P1、Email P2）送达。 | UX | P0（IDE 内）P1 | 推导 | IT |

## PLG 插件框架

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| FR-PLG-001 | 定义扩展点（Extension Point）注册表，首批扩展点：`IdentityProvider`、`RuntimeProvider`、`SnapshotStore`、`SCMProvider`、`AuditSink`、`Notifier`、`IDEProvider`、`ClusterScheduler`（打分策略）、`AuthorizationHook`（P2）。每个扩展点有版本化的 gRPC/Go 接口定义。 | G-006 | P0 | 用户 | RV |
| FR-PLG-002 | 内置插件（in-process）：编译进主二进制，通过注册表按配置启用；核心模块对插件只有接口依赖（编译期依赖倒置由构建约束保证）。 | 简单性 | P0 | 推导 | RV, AT |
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
| FR-ADM-006 | 用户管理：platform-admin 可列出/搜索用户、查看其身份与 Team、挂起/恢复/注销用户、撤销会话、授予平台角色。 | FR-IAM-008 | P0 | 推导 | AT |
| FR-ADM-007 | 数据库 schema 迁移随版本自动执行（可禁用自动执行，提供 `idekube migrate` 命令）；向后兼容 N-1 版本的滚动升级（NFR-OPS-005）。 | 升级 | P0 | 推导 | IT |

## 需求数量统计

| 模块 | P0 | P1 | P2 | 合计 |
|---|---|---|---|---|
| IAM | 9 | 2 | 1 | 13（部分条目含多优先级） |
| TEN | 9 | 8 | 2 | 19 |
| WS | 14 | 5 | 1 | 20 |
| RT | 8 | 3 | 1 | 12 |
| NET | 6 | 4 | 0 | 10 |
| STO | 1 | 6 | 0 | 7 |
| SCM | 4 | 2 | 0 | 6 |
| OBS | 5 | 3 | 0 | 8 |
| PLG | 3 | 3 | 0 | 6 |
| ADM | 6 | 1 | 0 | 7 |
