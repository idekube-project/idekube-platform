# 系统不变量

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统不变量 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [domain-model.md](domain-model.md), [state-machines.md](state-machines.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md) |

> 0.4.0 变更：新增 INV-OBS-006（任何增量读取 DB 表的位置都基于提交水位，REL-065，用户裁决 3）；改写 INV-IAM-003（撤销条目与授权变更同一事务写入、读取方按提交水位增量读取并周期全量校正）、INV-WS-009（只有 owner 本人的固定取消已写入的停止超时归档意图，用户裁决 1）、INV-TEN-008（子树作用域由 tenancy 解析，ARCH-074）。
> 0.3.9 变更：新增 INV-IAM-009（自动关联与平台角色授予在 `users` 行上串行化，REL-059）；改写 INV-IAM-008（规范化比较与只在控制台主机上接受会话 cookie，REL-058）、INV-WS-008（归档删卷无法确认的人工处置态，REL-064）、INV-WS-009（删除排空归档，用户裁决）、INV-WS-011（创建与设置写入时判定，FR-WS-024）。
> 0.3.8 变更：改写 INV-RT-004（删除 `dedicated-cluster` 的承诺与变更时重新校验，绑定只是调度范围，用户裁决）、INV-WS-001（失败后的期望状态与卷分离等待，ARCH-056、REL-050）、INV-WS-004（T13 先写意图再删卷，REL-053）、INV-WS-009（固定即取消待定归档，PR-039）；新增 INV-IAM-008（控制台会话不可达工作空间入口，REL-049）。
> 0.3.7 变更：改写 INV-TEN-016（`cluster.trust.manage` 覆盖 Shard 入口字段，REL-038）、INV-IAM-006（删除 Supervisor 的控制面服务身份，ARCH-047）、INV-WS-001（`desiredState = ARCHIVED` 与 T26，ARCH-045/REL-042）、INV-WS-011（`allowedWorkspaceClassIds` 归 TeamSettings，PR-032）、INV-WS-014（绑定已强制退役 Shard 的工作空间由 `global_lease` 持有者协调，有界例外，ARCH-045）、INV-RT-004（删除 `dedicated-nodes`、`dedicated-cluster` 变更时重新校验，PR-032/REL-043）、INV-RT-011（Provider 中立表述，ARCH-050）、INV-RT-012（保证范围与 `last_known_epoch` 上界，REL-047）。
> 0.3.6 变更：改写 INV-TEN-016（信任锚权限与配置型授予，REL-018）、INV-IAM-003（只对新请求与新连接，REL-019）、INV-IAM-006（以实例的 `shardId` 校验，ARCH-027）、INV-WS-001/004/005/008/014、INV-RT-004/005/007/008/010（领域层改为 Provider 中立表述，K8s 映射以括注给出，ARCH-041）、INV-STO-001、INV-OBS-005；新增 INV-TEN-018（IdP 映射移除的安全性，REL-021）、INV-IAM-007（工作空间访问 token 的 scope，PR-017）、INV-RT-012（epoch 单调，REL-027）。
> 不变量是**在任何时刻都必须成立**的命题。每条标注：执行层（`DB` 数据库约束 / `TX` 应用事务 / `RC` 协调器周期校正 / `AuthZ` 授权层）、违反时的检测方式、关联需求。违反不变量属于缺陷，而非业务错误。

## 1. 租户与所有权

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-TEN-001 | 每个 `User` 在同一 `Team` 中最多有一条 `Membership`。 | DB（`UNIQUE(team_id, user_id)`） | 约束违反 | FR-TEN-005 |
| INV-TEN-002 | 每个 `kind: ORGANIZATIONAL` 的 `ACTIVE` Team 至少有一个 `owner`。 | TX（移除/降级最后一个 owner 被拒 `409 LAST_OWNER`） | 周期巡检 | FR-TEN-002 |
| INV-TEN-003 | 租户资源（Workspace、Project、Snapshot、Volume、Team-scope EnvVar、PortExposure、UsageRecord）的 `teamId` 非空且创建后不可变（平台级运维记录 OrphanVolume 不属于租户资源）。 | DB（`NOT NULL`）+ TX（禁止 UPDATE team_id） | 代码评审 + 触发器 | FR-TEN-010 |
| INV-TEN-004 | `Workspace.ownerUserId` 对应用户是该 Team 成员，或工作空间处于 `memberRemovalPolicy` 的处置过程中。 | TX + RC | 对账任务发现孤儿 owner → 执行策略 | OWN-02 |
| INV-TEN-005 | `kind: PERSONAL` 的 Team 恰有一条 Membership，角色为 `owner`，且 `userId == ownerUserId`。 | TX（拒绝邀请） | 巡检 | FR-TEN-007 |
| INV-TEN-006 | 每个 `ACTIVE` User 恰有一个 `PERSONAL` Team（若平台启用个人 Team）。 | TX（用户创建事务内创建） | 巡检 | FR-TEN-007 |
| INV-TEN-007 | Team 的实际用量 ≤ 配额，**对"新增"操作严格成立**：`count(workspaces where phase ∉ {DELETED, PURGED}) ≤ maxWorkspaces`；`count(phase ∈ {PENDING, PROVISIONING, INITIALIZING, RUNNING, STOPPING, RESTORING}) ≤ maxRunningWorkspaces`。配额下调可暂时导致用量 > 配额，此时仅禁止新增。 | TX（`SELECT ... FOR UPDATE` 对 Team 行加锁后计数，或计数器表） | 并发测试 | FR-TEN-006, NFR-ISO-002 |
| INV-TEN-008 | 任何读写租户资源的查询都带 `team_id` 条件，除显式标记为 `GlobalScope` 的平台路径（持有平台角色者的跨 Team 访问，例如 `platform-admin`、`platform-auditor`、`platform-workspace-operator`；带 reason 并在同一事务审计，审计失败则查询失败，0.4.0）。子树范围的条件是 `team_id = ANY(子树 ID)`，子树 ID 只由 tenancy 在调用方事务中解析（`TeamTree.SubtreeScope`，0.4.0，ARCH-074），db 的片段不引用任何其他表。 | 代码（Repository 层强制）+ 静态检查（含"db 包不出现非 db 拥有的表名"） | lint / 评审；AC-INV-TEN-001 | NFR-ISO-001 |
| INV-TEN-009 | Team 树无环且深度有界：`T ∉ ancestors(T)`；`path` 与 `parent_team_id` 一致（`path = parent.path \|\| '/' \|\| id`）；`depth = 路径长度 - 1 ≤ maxTeamDepth`。 | TX（创建/移动时在持有父行锁下计算 path 并校验；`CHECK(depth <= 32)` 作为硬上限）| 巡检：重算 path 比对 | FR-TEN-013/016, ADR-0010 |
| INV-TEN-010 | `kind: PERSONAL` 的 Team `parent_team_id IS NULL` 且无子 Team。 | DB（`CHECK(kind <> 'PERSONAL' OR parent_team_id IS NULL)`）+ TX（创建子 Team 时拒绝） | 约束 | FR-TEN-013 |
| INV-TEN-011 | 子 Team 的每个非空配额字段 ≤ 父 Team 的有效配额；且 subtree(T) 的聚合用量对"新增"操作不超过 T 的有效配额（配额下调同 INV-TEN-007 例外）。 | TX（设置时校验；预留时按 root → leaf 锁定祖先并校验聚合） | 并发测试 + 巡检 | FR-TEN-015, NFR-ISO-002 |
| INV-TEN-012 | 父 Team 非 `ACTIVE` ⇒ 其所有后代非 `ACTIVE`（即 `ACTIVE` 的 Team 的全部祖先都 `ACTIVE`）。 | TX（归档级联同事务；unarchive 守卫） | 巡检 | FR-TEN-018, SM-Team |
| INV-TEN-013 | 继承单调：(a) 有效**基础**角色 `effectiveBaseRole(u, child) ≥ effectiveBaseRole(u, parent)` 对 owner/admin 恒成立（祖先管理权不可被子 Team 收窄），对 member/auditor 仅在路径上无 `memberInheritance = none` 时成立；(b) 有效权限 `effectivePermissions(u, child) ⊇ effectivePermissions(u, parent)` 在路径上无 `memberInheritance = none` 时成立；有阻断时仍 ⊇ 祖先 owner/admin 基础角色的权限与平台角色中的 TEAM 类权限。 | AuthZ（有效基础角色与权限并集算法，ADR-0017 决策 3） | 矩阵测试 + 属性测试（AC-INV-TEN-004） | FR-TEN-005, FR-TEN-014, FR-TEN-021 |
| INV-TEN-014 | `source=IDP_MAPPING` 的 Membership 与 RoleBinding 只由组映射同步（登录时 / 目录同步）创建、修改与删除，且同步只作用于 `sourceProviderId` 等于本次同步 IdP 的行；`MANUAL` 行从不被同步修改。映射 Membership 的角色 ≠ `owner`；映射平台角色绑定的角色 ≠ `platform-admin`，且其中的 `role.assign` / `role.manage` 永不生效；静态配置 `identity.groupMapping.allowPlatformRoles = false` 时映射平台角色绑定不参与授权。 | TX（API 写入映射行被拒 `MEMBERSHIP_MANAGED_BY_IDP` / `ROLE_BINDING_MANAGED_BY_IDP`；映射配置校验拒绝 `owner`、`platform-admin` 与含角色管理权的角色）+ AuthZ（判定时忽略/剔除，ADR-0017 决策 7） | 单测 + 巡检 + 属性测试（AC-INV-TEN-003） | FR-IAM-009, ADR-0013, ADR-0017, OQ-030, OQ-039 |
| INV-TEN-015 | 每条附加角色绑定（`role_bindings.team_id` 非空）都对应同一 `(team_id, user_id)` 的直接 Membership，且其角色 `scope = TEAM`、非基础角色；每条平台角色绑定（`team_id` 为空）的角色 `scope = PLATFORM`。 | DB（复合外键 `(team_id, user_id) → memberships ON DELETE CASCADE`）+ TX（角色作用域校验 `ROLE_SCOPE_MISMATCH` / `ROLE_NOT_ASSIGNABLE`） | 约束 + 巡检 | FR-TEN-021, OWN-15 |
| INV-TEN-016 | 委派不可提权（0.3.6 扩展，REL-018）：除 `platform-admin` 外，(a) 任何成功的授予、撤销或角色定义操作，其涉及角色的权限集合 ⊆ 操作者在该作用域的有效权限（`own` 不覆盖"全部"）；(b) 任何成功的**配置型授予**——写入 IdP 的组映射或平台角色映射——其映射可能产生的全部角色权限 ⊆ 操作者在目标作用域的有效权限；(c) 任何成功的非 `platform-admin` 的 `user.*` 写操作，目标用户的平台权限 ⊆ 操作者的平台权限；(d) 不可委派权限（接管类、`team.transfer`/`team.delete`，以及信任锚类：`idp.manage`、`cluster.trust.manage`（0.3.7 起含 Shard 入口字段与 `gatewayMode`，REL-038）、`scm.manage`、`storage.manage`、`registry.platform.manage`、`notification.webhook.manage`，权威表 FR-TEN-020）只出现在内置角色中，且只由 `platform-admin` 持有，不能经 IdP 映射获得；每个可委派写权限覆盖的字段都不属于信任锚，由常设审查（traceability §6.1）逐字段核对。 | AuthZ + TX（`GRANT_EXCEEDS_GRANTOR`、`TARGET_PRIVILEGE_EXCEEDS_ACTOR`、`PERMISSION_NOT_DELEGABLE`、`IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`） | 属性测试（AC-INV-TEN-004，随机操作序列含配置型授予）+ AC-TEN-023 + 审计巡检 | FR-TEN-009, FR-TEN-020, FR-TEN-021, FR-IAM-009, ADR-0017 |
| INV-TEN-018 | IdP 映射移除的安全性（0.3.6，REL-021）：(a) IdP 未返回组声明（`groups_present = false`）时，同步不移除该用户的任何 `IDP_MAPPING` 行；(b) 单次目录同步拟移除的映射行比例超过 `maxMappingRemovalRatio`，或登录时移除在窗口内超过 `loginRemovalLimit` 时，不执行移除；(c) 因映射移除而删除成员身份时，`memberRemovalPolicy = DELETE` 按 `STOP` 执行。 | TX（同步算法）+ 配置校验 | 属性测试（AC-IAM-017）+ 同步运行记录 | FR-IAM-009, FR-IAM-014, ADR-0013（补充 0.3.6） |
| INV-TEN-017 | 任何时刻至少有一个 `ACTIVE` 用户持有 `platform-admin` 平台角色绑定。 | TX（撤销绑定、挂起/注销用户、目录同步停用前锁定全部 `platform-admin` 绑定行并计数；违反时拒绝 `LAST_PLATFORM_ADMIN` 或跳过并告警） | 巡检 + 并发测试 | FR-TEN-004, FR-ADM-006, ADR-0017 |

## 2. 身份与认证

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-IAM-001 | `(providerId, subject)` 在 Identity 中全局唯一。 | DB | 约束 | FR-IAM-003 |
| INV-IAM-002 | 非 `DEACTIVATED` 的 User 至少有一个 Identity。 | TX（解绑最后一个被拒） | 巡检 | FR-IAM-003 |
| INV-IAM-003 | `SUSPENDED` / `DEACTIVATED` 用户不存在未撤销的 Session 或 PAT；任何授权相关事件（ADR-0017 补充 0.3.6 §C 的闭集）发生后，受影响主体此前签发的工作空间访问 token 对**新请求与新连接**被拒绝（最终一致，≤ 60 s）。已建立的连接（WebSocket、SSH、隧道）不在本不变量范围内，其撤销机制待 Gateway 重审（OQ-054 第 1 项）。 | TX（0.4.0：撤销条目与授权变更在同一事务经 iam 的 `RevocationWriter` 写入，不经 outbox，用户裁决 3）+ 撤销条目（带 `issuedBefore`）+ Gateway 与 server 撤销缓存（按 `(txid, id)` 基于提交水位增量读取，周期全量校正，INV-OBS-006） | 集成测试（AC-IAM-008、AC-IAM-019、AC-TEN-024）；`idekube_gateway_revocation_resync_diff_total`、`idekube_iam_revocation_resync_diff_total` 恒为 0 | FR-IAM-008 |
| INV-IAM-004 | 数据库中不存在任何明文机密（密码、token、OAuth token、私钥），包括幂等响应缓存等派生表。 | 代码（加密字段类型；幂等缓存不保存一次性明文） | 评审 + 扫描（含 `idempotency_keys.response`） | NFR-SEC-002, NFR-SEC-010 |
| INV-IAM-005 | 每个有效 Session 对应一个 `ACTIVE` User。 | TX | 巡检 | FR-IAM-004 |
| INV-IAM-007 | 工作空间访问 token 的 `scope ∈ {full, team-ports}`（0.3.6，PR-017）：`team-ports` 只在签发者持有 `workspace.port.access.team` 而不持有 `workspace.access`/有效的 `workspace.access.any` 时签发；Gateway 对 IDE、`private` 端口、SSH 与 CLI 隧道只接受 `scope = full` 且 `own ∨ any`；对 `team` 端口只接受 `tid = route.teamId` 的 token。 | AuthZ（签发）+ 代码（Gateway 端口策略） | AC-WS-009 角色矩阵；AC-TEN-022 | FR-WS-009, FR-NET-003, ADR-0017（补充 0.3.6 §B） |
| INV-IAM-008 | 控制台会话 cookie 永远不会随发往任何工作空间入口的请求发送，也不会被转发给工作空间（0.3.8，REL-049，ADR-0021）：控制台主机 ≠ 任何非 `DECOMMISSIONED` Shard 的 `pathHost`，且控制台主机既不等于任何非 `DECOMMISSIONED` Shard 的 `workspaceDomain` 也不位于其下（比较前规范化：小写、去末尾点、IDNA A-label、忽略端口，0.3.9）；控制台会话 cookie 为 host-only（不设 `Domain`）并带 `__Host-` 前缀，server 只在控制台主机上签发与接受它（0.3.9）；Gateway 转发前剥离平台 cookie 与携带平台凭据的 `Authorization` 头。同源情形下只有不重叠规则是防线（0.3.9，REL-058）。 | TX（`CreateCluster`/`CreateShard`/`UpdateShardEntry` 校验）+ 启动校验（server、Gateway，与 `admin preflight` 共用同一实现）+ 代码（server 的主机检查、Gateway 转发管线） | AC-NET-014；ST | NFR-SEC-009, FR-NET-003, ADR-0021 |
| INV-IAM-009 | 不存在同时持有平台角色绑定、又有 `ACTIVE` 且 `linkMethod = AUTO_EMAIL` 的 Identity 的用户（0.3.9，REL-059、ARCH-067；把 FR-IAM-003 的授予时停用登记为不变量）：自动关联的判定（目标无平台角色绑定、本次映射不产生平台角色、目标邮箱已验证）与平台角色绑定的授予都先以 `FOR UPDATE` 锁定目标用户的 `users` 行再判定与写入，授予事务在同一事务内经 `IdentityLinkGuard.DisableAutoLinked` 停用这类 Identity。 | TX（`users` 行锁，READ COMMITTED） | 并发测试（AC-IAM-016 (7)）；巡检 | FR-IAM-003, ADR-0020（补充 0.3.9） |
| INV-IAM-006 | 服务身份（Agent/Gateway 凭据；Supervisor 不持有控制面服务身份，0.3.7，ARCH-047）的作用域仅限其 `subjectRef`：Agent 只向通过 `VerifyInstancePeer` 且 Shard 归属一致的实例下发该实例的数据（INV-RT-008）；Agent token（subjectRef = shardId，0.3.4）**只能上报、也只能接收** `instance.shardId = subjectRef` 的实例数据（以 WorkspaceInstance 不可变的 `shardId` 校验，强制退役后旧 Shard 的迟到事件因此被拒，0.3.6，ARCH-027），以及 `workspace.shardId = subjectRef` 的卷与快照数据（上行事件、Supervisor 上行；下行 InstanceSpec、RefreshCredential、预签名 URL），控制面固定实例的 `instance_incarnation` 并拒绝不一致者；Gateway 凭据只能获取其 `shardId` 的配置、路由与撤销流，只能补传本 Shard 产生的审计事件，且只接受本 Shard Agent 的隧道。 | AuthZ | 安全测试（AC-RT-019） | FR-IAM-012, NFR-SEC-005, FR-NET-011, ADR-0018 |

## 3. 工作空间与运行时

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-WS-001 | `Workspace.phase` 与 `desiredState` 的组合合法：`desiredState=DELETED` ⇒ `phase ∈ {DELETING, DELETED, PURGED}`，或仍有非终态实例且所绑定 Shard 的 Agent `UNREACHABLE`、删除已排队（MS-02，T19），**不会是 `FAILED`**（0.3.6，REL-024）；`phase ∈ {RUNNING, INITIALIZING, PROVISIONING}` ⇒ `desiredState=RUNNING`，或正处于 `STOPPING` 前的瞬间，或所绑定 Shard 的 Agent 为 `UNREACHABLE` 且停止已排队（用户 stop 于 MS-02；系统停止于任何里程碑，FR-WS-021），或所绑定 Shard 已强制退役、T24 待执行；`desiredState=ARCHIVED`（0.3.7）⇒ `phase ∈ {STOPPED, ARCHIVING, ARCHIVED}`（`STOPPED` 表示等待执行或归档失败后的退避重试）；`phase = PENDING ∧ desiredState ≠ RUNNING` 只在建卷完成前成立，随后按 T26 转 `STOPPED` 或按 T19 转 `DELETING`（0.3.7，REL-042）；`phase ∈ {FAILED, ARCHIVED} ∧ desiredState = RUNNING` 只在 `generation = observedGeneration`（失败或恢复失败后等待用户再次 `start`）或协调器正在推进 T15/T18/T25 时成立（0.3.8，ARCH-056）；`phase = STOPPED ∧ desiredState = RUNNING` 只在协调器等待卷分离（condition `VolumeDetaching`，有界）或已加 `VolumeStillAttached` 待人工处置时持续（0.3.8，REL-050）。 | RC | 状态机测试（AC-WS-024） | state-machines §1 |
| INV-WS-002 | 一个 Workspace 同时最多有一个非终态 WorkspaceInstance（`phase ∉ {STOPPED, FAILED}`）。 | DB（部分唯一索引 `UNIQUE(workspace_id) WHERE phase NOT IN (...)`） | 约束 | domain-model §2.2 |
| INV-WS-003 | `phase ∈ {PROVISIONING, INITIALIZING, RUNNING, STOPPING}` ⇒ `currentInstanceId` 非空且该实例非终态。 | RC | 巡检 | — |
| INV-WS-004 | 卷与阶段一致（0.3.6 按来源改写，ARCH-030）：`phase ∈ {PROVISIONING, INITIALIZING, RUNNING, STOPPING, STOPPED, ARCHIVING}` ⇒ `volumeId` 非空且 Volume `READY`（`ARCHIVING` 期间直到快照 READY；快照 READY 之后 Volume 可为 `DELETING`，T13 先写意图再删卷，0.3.8，REL-053）；`phase ∈ {ARCHIVED, PURGED}` ⇒ `volumeId` 为空；`phase ∈ {PENDING, RESTORING}` ⇒ `volumeId` 为空，或 Volume ∈ {`CREATING`, `READY`}；`phase ∈ {FAILED, DELETING, DELETED}` ⇒ `volumeId` 为空（由无卷状态进入、或因强制退役清空），或 Volume `READY`（保留卷）。 | RC | 巡检；对 SM-Workspace 全部可达路径做属性测试，同时断言 INV-WS-004/014（AC-INV-WS-001） | FR-STO-001 |
| INV-WS-005 | WorkspaceInstance 的 `clusterId` 与 `shardId` 在创建时写入、此后不可变，且等于创建时 Workspace 的 `lastClusterId` 与 `shardId`（卷与实例同集群、同 Shard，0.3.4；`shardId` 字段 0.3.6 新增，ARCH-027）；实例创建在该 Shard 的作用域内。 | TX（T2/T11 守卫）+ DB（不可变触发器） | 约束 | NG-010, FR-RT-004, ADR-0018 |
| INV-WS-006 | `ARCHIVED` 的 Workspace 恰有一个 `kind: ARCHIVE` 且 `READY` 的 Snapshot 作为最新归档。 | TX（T13 守卫） | 巡检 | NFR-AVL-006 |
| INV-WS-007 | 删除卷之前，若 Workspace 非 `PURGED`，必须存在 `READY` 的归档快照（归档原子性：**先快照成功，后删卷**）。 | TX（T13 顺序） | 巡检 | NFR-AVL-006 |
| INV-WS-008 | 不存在无人知晓的无限期过渡态：任何过渡态（`PENDING`、`PROVISIONING`、`INITIALIZING`、`STOPPING`、`ARCHIVING`、`RESTORING`、`DELETING`）持续时间 ≤ 配置超时 + 所绑定 Shard 的累计失联顺延（顺延上限 `runtime.maxDeadlineExtension`，0.3.4）；到期后按 state-machines §1.5 转移到 `FAILED` 或回退态，或（`STOPPING`/`DELETING` 无法确认实例消失时；`ARCHIVING` 在归档快照 `READY` 之后无法确认删卷时，0.3.9，REL-064）停留在带 condition `StopUnconfirmed`/`DeleteUnconfirmed` 的人工处置态并持续告警（0.3.6，REL-024）。 | RC（超时表） | 巡检：`age(phase) > timeout` 且无上述 condition 即告警 | NFR-AVL-007 |
| INV-WS-009 | `pinned = true` 的 Workspace 在固定之后不会被写入新的停止超时归档意图（原因 `StoppedTimeout` 的 T12），也不被 T22（GC）因保留期满触发；固定之前已写入的 `StoppedTimeout` 归档意图只在固定者为 owner 本人时取消（`UpdateWorkspace` 同一命令取消，协调器推进 T12 前按 `pinnedBy = owner` 再次复核；0.3.8，PR-039；0.4.0，用户裁决 1）。owner 的立即归档与管理员的显式归档不受 `pinned` 限制（0.3.9：删除排空归档，FR-WS-006）。 | TX（命令）+ RC（守卫） | 测试（AC-WS-027） | FR-WS-014 |
| INV-WS-010 | Gateway 路由表中的每条路由对应一个 `RUNNING`（或 `INITIALIZING`，用于启动页）实例；实例终止后 ≤ 5 s 路由移除。 | RC（路由由控制面推送）| 测试 | FR-NET-001, NFR-SEC-003 |
| INV-WS-011 | 新写入的 class 引用（创建工作空间时的有效 class、工作空间自身设置、Team 设置与 Project 覆盖中新引用的 class）必须在 Team 有效设置的 `allowedWorkspaceClassIds`（若设置）内，且 class 非 `DEPRECATED`；只在写入时判定，此后的允许列表变更与弃用不阻止已有工作空间启动（0.3.9，FR-WS-024、FR-ADM-002）。 | TX | 测试（AC-WS-007、AC-ADM-002） | FR-WS-007, FR-WS-024, FR-TEN-008, FR-ADM-002 |
| INV-WS-012 | 工作空间的 `generation` 单调递增；`observedGeneration ≤ generation`。 | DB（触发器）+ TX | 约束 | state-machines §1.4 |
| INV-WS-013 | 不存在匿名访问路径：Gateway 对工作空间实例的任何上游连接（HTTP/WS、SSH、CLI 隧道）都发生在凭据验证与授权成功之后；`PortExposure.visibility ∈ {private, team}`（token 的访问范围见 INV-IAM-007）。 | 代码（Gateway 管线无旁路分支）+ DB（`CHECK(visibility IN ('private','team'))`）+ API 校验 | ST：对所有入口与端口做无凭据探测，全部 302/401 且上游无连接 | C-016, FR-NET-004, ADR-0012 |
| INV-WS-014 | 工作空间的 Shard 绑定与卷双向一致（0.3.4 改为双向；0.3.6 因绑定与 Volume 同事务写入而收紧，ARCH-028）：`volumeId 非空 ⇔ shardId 非空`；`volumeId 非空 ⇒ Shard(shardId).clusterId = Volume.clusterId ∧ Shard 非 DECOMMISSIONED`，唯一的有界例外是 Shard 被强制退役后、`global_lease` 持有者对该工作空间执行 T24 之前（不超过 `workspace.reconcile.resyncInterval` 的若干倍，巡检超过即告警，0.3.7，ARCH-045）；路由只下发给该 Shard 的 Gateway；该工作空间的协调者是该 Shard 租约的持有者（`shardId` 为空或所绑定 Shard 已 `DECOMMISSIONED` 时为 `global_lease` 持有者）。 | TX（调度绑定守卫；T3/T13/T17/T22/T24 清空；Shard decommission 守卫）+ AuthZ（Gateway 凭据按 Shard 限定） | 巡检（invariant-checker 双向校验） | FR-NET-011, ADR-0011, ADR-0018 |

## 4. 运行时与集群

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-RT-001 | 控制面记录的非终态实例集合与 Runtime 报告的实例集合在对账周期（60 s）后一致；差异必须被标记（`InstanceLost` 或孤儿）而非静默。 | RC | 对账指标 `idekube_workspace_reconcile_drift_total` | FR-RT-008 |
| INV-RT-002 | Runtime 侧孤儿实例（控制面无记录）存活不超过 `orphanGracePeriod`（默认 10 min）。 | RC | 指标 | FR-RT-008 |
| INV-RT-003 | 调度器只把新卷/新绑定放到生命周期为 `ACTIVE` 的 Cluster 中、生命周期为 `ACTIVE` 且 Agent `CONNECTED`、能力满足的 Shard（0.3.4：判定单元由 Cluster 改为 Shard）。 | TX（T2/T15 守卫） | 测试 | FR-RT-004, ADR-0018 |
| INV-RT-004 | 调度满足 Team 与 Cluster 的绑定设置（0.3.6 改写，PR-024；0.3.8 改写，用户裁决删除 `dedicated-cluster`）：Team 有效 `boundClusterIds` 非空时，新的调度只选择其中的 Cluster；Cluster 的 `boundTeamIds` 非空时，只为其中的 Team（含后代）调度新的工作空间。两者只是调度范围：只约束调度决策发生的那一刻，修改不追溯已绑定 Shard 的工作空间，也不构成隔离承诺。Shard 不声明隔离能力。 | TX（调度事务读取有效设置与 Cluster 绑定） | 测试（AC-RT-004、AC-NFR-ISO-003） | FR-RT-004, FR-TEN-008, NFR-ISO-003 |
| INV-RT-005 | 同一 Cluster 内（含同一 Shard 作用域内，0.3.4），不同 Team 的实例之间、以及工作空间实例之间网络默认不可达（Provider 必须实现；K8s：按 Team 标签的 NetworkPolicy）。 | Provider | 一致性测试套件（含"同 namespace 不同 Team"变体） | C-010, NFR-SEC-004, ADR-0018 |
| INV-RT-006 | 控制面与任何 Cluster 的通信仅通过 Agent 的出站连接；控制面不持有集群凭据（kubeconfig）。 | 架构 | 评审 | C-006, ADR-0001 |
| INV-RT-007 | 工作空间机密（secret 环境变量、git/SCM 凭据、实例 token、工作空间 token、预签名 URL）从不出现在 Provider 创建的任何平台对象、实例定义、卷或节点文件中；Provider 在 Shard 作用域内创建的凭据对象只有两类：随实例回收的镜像拉取凭据，与 Agent 自身的平台组件凭据（Agent 与工作空间同处作用域时，OQ-046；仅 Agent 身份可读）。（K8s：实例定义即 Pod spec；凭据对象即 Secret——`idk-pull-<instanceId>`（`ownerReferences` 指向 Pod）与 `idk-agent-credential`。） | Provider（一致性测试 §12 第 9 项）+ 代码评审 | ST：扫描作用域内对象与存储备份（K8s：namespace 对象与 etcd 备份） | NFR-SEC-010 |
| INV-RT-008 | 下发机密前必须校验实例身份证明：Agent 只在 `VerifyInstancePeer` 通过（证明由 Provider 以密码学方式校验，且绑定该实例当前这一次运行；0.3.4 起还须该实例位于本 Shard 作用域且所有权标记一致，ADR-0018 §7）后才下发实例 token 与机密；实例身份证明不能访问底层平台管理 API。（K8s：TokenReview 认证成功、audience 为平台专用值、ServiceAccount 为 `idk-workspace`、Pod 名称与 UID 与该实例当前 Pod 一致；`idk-workspace` 不绑定任何 RBAC，Pod 不挂载 API token，投射 token 的 audience 不是 API server。）身份引导机制本身待复核（OQ-044、OQ-055）。 | Agent（Supervisor Relay）+ Provider（一致性测试 §12 第 10 项） | ST：冒用/过期 token Register 被拒；投射 token 访问 kube-apiserver 返回 401；`idk-workspace` 无 RoleBinding | NFR-SEC-010, ADR-0016 |
| INV-RT-009 | 每个 Shard 任一时刻至多一个 Agent 在服务：只有 Shard 内本地选主的 leader（备用关闭时为唯一 Agent）持有控制面流、受理 Supervisor `Register`、建立隧道与发起变更调用；控制面只在 `shard_leases` 当前持有者的流上、以当前 `epoch` 下发命令，Agent 拒收低 epoch 命令，控制面丢弃低 epoch 事件；失去本地 leadership 的 Agent 先停止变更调用并关闭 Supervisor 流与隧道，再让出 readiness。 | DB（`shard_leases` 条件更新）+ Agent（本地 Lease、epoch 校验）+ 控制面（epoch 校验） | FS-035/036/037 故障注入；指标 `idekube_runtime_agent_role{role=active}` 同 Shard > 1 告警 | FR-RT-013, NFR-AVL-008, ADR-0018 |
| INV-RT-010 | 删除与变更不越过 Shard：Agent 与控制面只变更所有权标记中 cluster 与 shard 均属于本 Shard、且对象版本与判定时一致的对象（删除带前置条件，禁止集合删除；K8s：`Preconditions{UID, ResourceVersion}`，无 DeleteCollection）；对象从过滤列表中缺失不能单独作为 `InstanceLost` 的证据；属于其他 Shard 的对象（`CONFLICT`）与无主对象（`UNLABELED`/`UNOWNED`）永不自动删除，只登记与告警；单轮待删孤儿超过按 Shard 的批量阈值时本轮不删。 | Provider（前置条件、过滤）+ 控制面（全局 ID 查找、批量阈值）+ RC | 一致性测试；AC-RT-015；指标 `idekube_runtime_ownership_conflicts`、`idekube_runtime_unowned_objects` | FR-RT-008, FR-RT-014, INV-RT-002, ADR-0018 |
| INV-RT-012 | fencing 令牌单调（0.3.6，REL-027 A；0.3.7 收窄表述，REL-047）：任何 Shard 新获取的 `epoch` 都大于 DB 中该 Shard 的当前值，且大于发起获取的 Agent 在 `Hello` 中上报的 `last_known_epoch`（获取语句取 `GREATEST(epoch, last_known_epoch) + 1`）——因此 DB 故障切换或从备份恢复导致 DB 中的值回退之后，发起获取的 Agent 仍会得到比它已知值更大的 epoch；其他曾得知更高 epoch 的 Agent 化身会以 `STALE_EPOCH` 拒收低 epoch 命令（失效安全，不会执行）。`last_known_epoch` 由 Agent 自报：超过 DB 值加 `runtime.maxEpochRegression` 时拒绝获取（`EPOCH_OUT_OF_RANGE`）并告警，防止持有凭据者把 epoch 推到上限；续约不改变 epoch。 | DB（获取语句）+ 控制面（回退告警 `runtime.shard.epoch_regression`） | CT：人为使 DB epoch 回退后，下一次获取的 epoch 大于 Agent 已知值且命令可执行（AC-RT-024） | FR-RT-013, ADR-0018（补充 0.3.6 §1） |
| INV-RT-011 | 同一 Shard 的 Provider 作用域内，跨 Team 引用被 Provider 拒绝：实例只能挂载 Team 所有权标记与其相同的卷，只能引用由其 instanceId 推导、且生命周期绑定到该实例的镜像拉取凭据对象；透传标签不得包含平台保留前缀。（K8s：作用域即 Shard namespace；所有权标记即 `idekube.io/team-id` 标签；镜像拉取凭据对象即 `idk-pull-<instanceId>` Secret，`ownerReferences` 指向该 Pod；保留前缀为 `idekube.io/`。0.3.7 改为 Provider 中立表述，ARCH-050。） | Provider（创建前校验）+ 一致性测试 | AC-RT-016；一致性测试"同 namespace 跨 Team 引用"项 | NFR-ISO-003, C-010, OQ-043, ADR-0018 |

## 5. 存储

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-STO-001 | 每个 Workspace 最多一个状态不属于 {`DELETED`, `FAILED`} 的 Volume（0.3.6，ARCH-028：`FAILED` 卷不阻止在其他 Shard 重建，其残留由孤儿卷 GC 按 `KNOWN_DELETED` 处置）。 | DB（部分唯一索引 `UNIQUE(workspace_id) WHERE status NOT IN ('DELETED','FAILED')`） | 约束 | FR-STO-001 |
| INV-STO-002 | `READY` 的 Snapshot 在 SnapshotStore 中存在且 `checksum` 匹配（最终一致，GC 周期校验采样）。 | RC | 采样校验 | FR-STO-002 |
| INV-STO-003 | SnapshotStore 中控制面无记录的对象（孤儿对象）存活不超过 `orphanGracePeriod`（24 h）后被删除；例外：对象键中的快照 ID 晚于 DB 快照 ID 高水位的孤儿对象（DB 回滚迹象）不自动删除，保留并告警；孤儿卷删除前保存的对象（`orphans/` 前缀）由 OrphanVolume 记录登记，不视为孤儿对象。 | RC（GC） | 指标 | FR-STO-005, FR-STO-008 |
| INV-STO-004 | 快照对象键包含 `teamId` 前缀，Store 级访问策略可按 Team 前缀隔离。 | 代码 | 评审 | NFR-ISO-001 |
| INV-STO-005 | 孤儿卷只有在分类为 `KNOWN_DELETED` 或 `UNKNOWN_OLD`、宽限期已满、删除前复核仍为孤儿且未被挂载、所在 Shard 未触发批量阈值且该 Shard 的 GC 未暂停（Agent 失联即暂停，复核只采信该 Shard 的完整列表，0.3.4）时才会被自动删除；`UNKNOWN_NEW`/`CONFLICT` 永不自动删除（仅 platform-admin 显式确认可删）；每次删除产生审计（含分类、操作者与保存对象键）。 | RC（GC 守卫） | GC 分类表驱动单测 + CT（DB 回滚到旧备份后无卷被自动删除） | FR-STO-008, NFR-AVL-006 |

## 6. 审计与可观测性

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-OBS-001 | 每个成功提交的写事务恰好产生 ≥ 1 条 AuditEvent，且在同一事务中写入 outbox。 | TX（中间件） | 覆盖率测试：所有写端点 | NFR-OBS-003 |
| INV-OBS-002 | AuditEvent 只能追加，不可 UPDATE/DELETE（除按保留策略整批归档）。 | DB（权限 / 触发器） | 约束 | C-008 |
| INV-OBS-003 | AuditEvent.details 不含任何机密字段（脱敏白名单）。 | 代码 | 扫描 | NFR-SEC-008 |
| INV-OBS-004 | 每个 `RUNNING` 时段都有对应的 UsageRecord（开始/结束配对），缺失由对账补齐。 | RC | 巡检 | FR-OBS-005 |
| INV-OBS-006 | 任何以"大于上次读到的位置"增量读取数据库表的读取者（outbox 的持久游标与广播读取者、`revocations` 的 `WatchRevocations` 与 server 撤销缓存，以及今后新增者），位置都是 `(txid, id)`，且只读取 `txid` 低于当前提交水位（`pg_snapshot_xmin(pg_current_snapshot())`）的行；序号、应用生成的 ID 与时间戳不能作为增量位置（0.4.0，REL-065，用户裁决 3）。 | 代码（db 的 `WatermarkPredicate` 与 `OutboxCursor` 是唯一实现）+ 常设检查"增量游标必须基于提交水位"（traceability §6） | 故障注入：多写入者乱序提交时读取者无漏读（AC-IAM-019、AC-OBS-011）；周期全量校正的差异计数恒为 0 | ADR-0004（补充 0.3.9/0.4.0）, FR-IAM-008, NFR-OBS-003 |
| INV-OBS-005 | Gateway 放行的每个访问授予（新 WebSocket/SSH/隧道连接、去重窗口内的首个 HTTP 访问）在放行前已追加写入本地审计文件；写入失败时不放行（fail-closed）。尚未补传到 L1 的本地审计文件不被轮转或总量上限清理；未补传数据达到总量上限即视为写入失败（0.3.6，ADR-0014 补充）。 | 代码（Gateway 授权管线中审计写在转发前，错误即拒绝） | 故障注入：只读文件系统 / 磁盘满 → 新访问 503 `AUDIT_UNAVAILABLE` | FR-OBS-009, ADR-0014, OQ-019 |

## 7. 插件

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-PLG-001 | 核心模块的编译期依赖图中不出现任何具体 Provider 包（如 `k8s.io/client-go` 只出现在 `plugins/runtime/kubernetes`）。 | 构建（依赖约束检查） | CI | FR-PLG-002, G-006 |
| INV-PLG-002 | 任何扩展点的插件调用（内置与外部一视同仁）都经生成的装饰器施加超时与熔断，业务代码只能获得包装后的实例；单个插件故障不阻塞其他扩展点。 | 代码（`Point` 只返回装饰后实例；生成器覆盖服务的全部方法；depguard 禁止 `internal/core/**` 导入 `plugins/**`） | 故障注入（阻塞的内置 fake 与外部插件，AC-PLG-007） | FR-PLG-002, FR-PLG-005, ADR-0015 |
| INV-PLG-003 | 启用的插件声明的接口版本与核心支持区间相交。 | 启动校验 | 启动失败 | FR-PLG-005 |

## 8. 不变量验证策略

| 层 | 手段 |
|---|---|
| DB | 唯一索引、部分唯一索引、`NOT NULL`、`CHECK`、触发器（仅用于 generation 单调与 teamId 不变） |
| TX | 应用层事务 + 行锁（Team 行用于配额），所有守卫在事务中评估 |
| RC | `invariant-checker` 后台任务每 5 min 扫描一次，违反时打指标 `idekube_observability_invariant_violation_total{inv="INV-WS-004"}` 并告警；可配置自动修复动作（如 INV-RT-002 清理孤儿） |
| 测试 | 每条 INV 至少一个单测或集成测试（见 05-verification/acceptance-criteria.md 中 AC-INV-*） |
