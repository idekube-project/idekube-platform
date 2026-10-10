# 系统不变量

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统不变量 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [domain-model.md](domain-model.md), [state-machines.md](state-machines.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md) |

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
| INV-TEN-008 | 任何读写租户资源的查询都带 `team_id` 条件，除显式标记为 `GlobalScope` 的平台路径（持有平台角色者的跨 Team 访问，例如 `platform-admin`、`platform-auditor`、`platform-workspace-operator`；带 reason 并审计）。 | 代码（Repository 层强制）+ 静态检查 | lint / 评审 | NFR-ISO-001 |
| INV-TEN-009 | Team 树无环且深度有界：`T ∉ ancestors(T)`；`path` 与 `parent_team_id` 一致（`path = parent.path || '/' || id`）；`depth = 路径长度 - 1 ≤ maxTeamDepth`。 | TX（创建/移动时在持有父行锁下计算 path 并校验；`CHECK(depth <= 32)` 作为硬上限）| 巡检：重算 path 比对 | FR-TEN-013/016, ADR-0010 |
| INV-TEN-010 | `kind: PERSONAL` 的 Team `parent_team_id IS NULL` 且无子 Team。 | DB（`CHECK(kind <> 'PERSONAL' OR parent_team_id IS NULL)`）+ TX（创建子 Team 时拒绝） | 约束 | FR-TEN-013 |
| INV-TEN-011 | 子 Team 的每个非空配额字段 ≤ 父 Team 的有效配额；且 subtree(T) 的聚合用量对"新增"操作不超过 T 的有效配额（配额下调同 INV-TEN-007 例外）。 | TX（设置时校验；预留时按 root → leaf 锁定祖先并校验聚合） | 并发测试 + 巡检 | FR-TEN-015, NFR-ISO-002 |
| INV-TEN-012 | 父 Team 非 `ACTIVE` ⇒ 其所有后代非 `ACTIVE`（即 `ACTIVE` 的 Team 的全部祖先都 `ACTIVE`）。 | TX（归档级联同事务；unarchive 守卫） | 巡检 | FR-TEN-018, SM-Team |
| INV-TEN-013 | 继承单调：(a) 有效**基础**角色 `effectiveBaseRole(u, child) ≥ effectiveBaseRole(u, parent)` 对 owner/admin 恒成立（祖先管理权不可被子 Team 收窄），对 member/auditor 仅在路径上无 `memberInheritance = none` 时成立；(b) 有效权限 `effectivePermissions(u, child) ⊇ effectivePermissions(u, parent)` 在路径上无 `memberInheritance = none` 时成立；有阻断时仍 ⊇ 祖先 owner/admin 基础角色的权限与平台角色中的 TEAM 类权限。 | AuthZ（有效基础角色与权限并集算法，ADR-0017 决策 3） | 矩阵测试 + 属性测试（AC-INV-TEN-004） | FR-TEN-005, FR-TEN-014, FR-TEN-021 |
| INV-TEN-014 | `source=IDP_MAPPING` 的 Membership 与 RoleBinding 只由组映射同步（登录时 / 目录同步）创建、修改与删除，且同步只作用于 `sourceProviderId` 等于本次同步 IdP 的行；`MANUAL` 行从不被同步修改。映射 Membership 的角色 ≠ `owner`；映射平台角色绑定的角色 ≠ `platform-admin`，且其中的 `role.assign` / `role.manage` 永不生效；静态配置 `identity.groupMapping.allowPlatformRoles = false` 时映射平台角色绑定不参与授权。 | TX（API 写入映射行被拒 `MEMBERSHIP_MANAGED_BY_IDP` / `ROLE_BINDING_MANAGED_BY_IDP`；映射配置校验拒绝 `owner`、`platform-admin` 与含角色管理权的角色）+ AuthZ（判定时忽略/剔除，ADR-0017 决策 7） | 单测 + 巡检 + 属性测试（AC-INV-TEN-003） | FR-IAM-009, ADR-0013, ADR-0017, OQ-030, OQ-039 |
| INV-TEN-015 | 每条附加角色绑定（`role_bindings.team_id` 非空）都对应同一 `(team_id, user_id)` 的直接 Membership，且其角色 `scope = TEAM`、非基础角色；每条平台角色绑定（`team_id` 为空）的角色 `scope = PLATFORM`。 | DB（复合外键 `(team_id, user_id) → memberships ON DELETE CASCADE`）+ TX（角色作用域校验 `ROLE_SCOPE_MISMATCH` / `ROLE_NOT_ASSIGNABLE`） | 约束 + 巡检 | FR-TEN-021, OWN-15 |
| INV-TEN-016 | 授予上界：除 `platform-admin` 外，任何成功的授予、撤销或角色定义操作，其涉及角色的权限集合 ⊆ 操作者在该作用域的有效权限（`own` 不覆盖"全部"）；任何成功的非 `platform-admin` 的 `user.*` 写操作，目标用户的平台权限 ⊆ 操作者的平台权限；不可委派权限（`team.transfer`、`team.delete`、`user.password.reset`、`user.email.update`）只出现在内置角色中。 | AuthZ + TX（`GRANT_EXCEEDS_GRANTOR`、`TARGET_PRIVILEGE_EXCEEDS_ACTOR`、`PERMISSION_NOT_DELEGABLE`） | 属性测试（AC-INV-TEN-004）+ 审计巡检 | FR-TEN-009, FR-TEN-021, ADR-0017 |
| INV-TEN-017 | 任何时刻至少有一个 `ACTIVE` 用户持有 `platform-admin` 平台角色绑定。 | TX（撤销绑定、挂起/注销用户、目录同步停用前锁定全部 `platform-admin` 绑定行并计数；违反时拒绝 `LAST_PLATFORM_ADMIN` 或跳过并告警） | 巡检 + 并发测试 | FR-TEN-004, FR-ADM-006, ADR-0017 |

## 2. 身份与认证

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-IAM-001 | `(providerId, subject)` 在 Identity 中全局唯一。 | DB | 约束 | FR-IAM-003 |
| INV-IAM-002 | 非 `DEACTIVATED` 的 User 至少有一个 Identity。 | TX（解绑最后一个被拒） | 巡检 | FR-IAM-003 |
| INV-IAM-003 | `SUSPENDED` / `DEACTIVATED` 用户不存在未撤销的 Session 或 PAT（最终一致，≤ 60 s）。 | TX + Gateway 撤销列表 | 集成测试 | FR-IAM-008 |
| INV-IAM-004 | 数据库中不存在任何明文机密（密码、token、OAuth token、私钥），包括幂等响应缓存等派生表。 | 代码（加密字段类型；幂等缓存不保存一次性明文） | 评审 + 扫描（含 `idempotency_keys.response`） | NFR-SEC-002, NFR-SEC-010 |
| INV-IAM-005 | 每个有效 Session 对应一个 `ACTIVE` User。 | TX | 巡检 | FR-IAM-004 |
| INV-IAM-006 | 服务身份（Agent/Gateway/Supervisor 凭据）的作用域仅限其 `subjectRef`：Supervisor token 只能操作其 `instanceId`；Agent token（subjectRef = shardId，0.3.4）**只能上报、也只能接收** `workspace.shardId = subjectRef` 的实例、卷与快照数据（上行事件、Supervisor 上行；下行 InstanceSpec、RefreshCredential、预签名 URL），控制面固定实例的 `instance_incarnation` 并拒绝不一致者；Gateway 凭据只能获取其 `shardId` 的配置、路由与撤销流，只能补传本 Shard 产生的审计事件，且只接受本 Shard Agent 的隧道。 | AuthZ | 安全测试（AC-RT-019） | FR-IAM-012, NFR-SEC-005, FR-NET-011, ADR-0018 |

## 3. 工作空间与运行时

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-WS-001 | `Workspace.phase` 与 `desiredState` 的组合合法：`desiredState=DELETED` ⇒ `phase ∈ {DELETING, DELETED, PURGED}` 或正在走向之；`phase ∈ {RUNNING, INITIALIZING, PROVISIONING}` ⇒ `desiredState=RUNNING`，或正处于 `STOPPING` 前的瞬间，或所绑定 Shard 的 Agent 为 `UNREACHABLE` 且该 `stop` 已排队（MS-02，FR-WS-021）。 | RC | 状态机测试 | state-machines §1 |
| INV-WS-002 | 一个 Workspace 同时最多有一个非终态 WorkspaceInstance（`phase ∉ {STOPPED, FAILED}`）。 | DB（部分唯一索引 `UNIQUE(workspace_id) WHERE phase NOT IN (...)`） | 约束 | domain-model §2.2 |
| INV-WS-003 | `phase ∈ {PROVISIONING, INITIALIZING, RUNNING, STOPPING}` ⇒ `currentInstanceId` 非空且该实例非终态。 | RC | 巡检 | — |
| INV-WS-004 | `phase ∈ {STOPPED, RUNNING, INITIALIZING, PROVISIONING, STOPPING, ARCHIVING, DELETING}` ⇒ `volumeId` 非空且 Volume `READY`（`ARCHIVING` 期间直到快照 READY）；`phase = ARCHIVED` ⇒ `volumeId` 为空。 | RC | 巡检 | FR-STO-001 |
| INV-WS-005 | WorkspaceInstance 的 `clusterId` == 其 Workspace 的 Volume 的 `clusterId`，且实例创建在该 Workspace 所绑定 Shard 的作用域内（卷与实例同集群、同 Shard，0.3.4）。 | TX（T2/T11 守卫） | 约束 | NG-010, FR-RT-004, ADR-0018 |
| INV-WS-006 | `ARCHIVED` 的 Workspace 恰有一个 `kind: ARCHIVE` 且 `READY` 的 Snapshot 作为最新归档。 | TX（T13 守卫） | 巡检 | NFR-AVL-006 |
| INV-WS-007 | 删除卷之前，若 Workspace 非 `PURGED`，必须存在 `READY` 的归档快照（归档原子性：**先快照成功，后删卷**）。 | TX（T13 顺序） | 巡检 | NFR-AVL-006 |
| INV-WS-008 | 不存在无限期过渡态：任何过渡态（`PENDING`、`PROVISIONING`、`INITIALIZING`、`STOPPING`、`ARCHIVING`、`RESTORING`、`DELETING`）持续时间 ≤ 配置超时 + 所绑定 Shard 的累计失联顺延（顺延上限 `runtime.maxDeadlineExtension`，0.3.4），超时必然转移到 `FAILED` 或回退态。 | RC（超时表） | 巡检：`age(phase) > timeout` 告警 | NFR-AVL-007 |
| INV-WS-009 | `pinned = true` 的 Workspace 不会被 T12（自动归档）或 T22（GC）触发。 | RC（守卫） | 测试 | FR-WS-014 |
| INV-WS-010 | Gateway 路由表中的每条路由对应一个 `RUNNING`（或 `INITIALIZING`，用于启动页）实例；实例终止后 ≤ 5 s 路由移除。 | RC（路由由控制面推送）| 测试 | FR-NET-001, NFR-SEC-003 |
| INV-WS-011 | 工作空间的 `workspaceClassId` 必须在 Team `allowedWorkspaceClassIds`（若设置）内，且 class 非 `DEPRECATED`（创建时）。 | TX | 测试 | FR-WS-007 |
| INV-WS-012 | 工作空间的 `generation` 单调递增；`observedGeneration ≤ generation`。 | DB（触发器）+ TX | 约束 | state-machines §1.4 |
| INV-WS-013 | 不存在匿名访问路径：Gateway 对工作空间实例的任何上游连接（HTTP/WS、SSH、CLI 隧道）都发生在凭据验证与授权成功之后；`PortExposure.visibility ∈ {private, team}`。 | 代码（Gateway 管线无旁路分支）+ DB（`CHECK(visibility IN ('private','team'))`）+ API 校验 | ST：对所有入口与端口做无凭据探测，全部 302/401 且上游无连接 | C-016, FR-NET-004, ADR-0012 |
| INV-WS-014 | 工作空间的 Shard 绑定与卷双向一致（0.3.4 改为双向）：`volumeId 非空 ⇒ shardId 非空 ∧ Shard(shardId).clusterId = Volume.clusterId ∧ Shard 非 DECOMMISSIONED`；`shardId 非空 ⇒ volumeId 非空 ∨ phase = PENDING（已调度、卷 CREATING）∨ phase = RESTORING`；路由只下发给该 Shard 的 Gateway；该工作空间的协调者是该 Shard 租约的持有者（`shardId` 为空时为 `global_lease` 持有者）。 | TX（调度绑定守卫；T3/T13/T17/T22/T24 清空；Shard decommission 守卫）+ AuthZ（Gateway 凭据按 Shard 限定） | 巡检（invariant-checker 双向校验） | FR-NET-011, ADR-0011, ADR-0018 |

## 4. 运行时与集群

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-RT-001 | 控制面记录的非终态实例集合与 Runtime 报告的实例集合在对账周期（60 s）后一致；差异必须被标记（`InstanceLost` 或孤儿）而非静默。 | RC | 对账指标 `idekube_reconcile_drift_total` | FR-RT-008 |
| INV-RT-002 | Runtime 侧孤儿实例（控制面无记录）存活不超过 `orphanGracePeriod`（默认 10 min）。 | RC | 指标 | FR-RT-008 |
| INV-RT-003 | 调度器只把新卷/新绑定放到生命周期为 `ACTIVE` 的 Cluster 中、生命周期为 `ACTIVE` 且 Agent `CONNECTED`、能力满足的 Shard（0.3.4：判定单元由 Cluster 改为 Shard）。 | TX（T2/T15 守卫） | 测试 | FR-RT-004, ADR-0018 |
| INV-RT-004 | Team `isolationLevel` 要求 ≤ 所选 Shard 声明的隔离能力（`shared` / `dedicated-nodes`）或所选 Cluster 的绑定（`dedicated-cluster`）；`boundClusterIds` 非空时只能调度到其中。 | TX | 测试 | FR-RT-005, NFR-ISO-003 |
| INV-RT-005 | 同一 Cluster 内（含同一 Shard namespace 内，0.3.4），不同 Team 的实例之间、以及工作空间实例之间网络默认不可达（Provider 必须实现；K8s 下以按 Team 标签的 NetworkPolicy 实现）。 | Provider（NetworkPolicy 等） | 一致性测试套件（含"同 namespace 不同 Team"变体） | C-010, NFR-SEC-004, ADR-0018 |
| INV-RT-006 | 控制面与任何 Cluster 的通信仅通过 Agent 的出站连接；控制面不持有集群凭据（kubeconfig）。 | 架构 | 评审 | C-006, ADR-0001 |
| INV-RT-007 | 工作空间机密（secret 环境变量、git/SCM 凭据、实例 token、工作空间 token、预签名 URL）从不出现在 Provider 创建的任何集群对象（Pod spec、ConfigMap、Secret、卷）或节点文件中；平台在 Shard namespace 中创建的 Secret 只有镜像拉取 Secret `idk-pull-<instanceId>`（`ownerReferences` 指向对应实例）与 Agent 自身的平台组件凭据 Secret `idk-agent-credential`（Agent 与工作空间同处 Shard namespace 时，OQ-046；仅 Agent 的 ServiceAccount 可读）。 | Provider（一致性测试 §12 第 9 项）+ 代码评审 | ST：扫描命名空间对象与 etcd 备份 | NFR-SEC-010 |
| INV-RT-008 | 下发机密前必须校验实例身份证明：Agent 只在 `VerifyInstancePeer` 通过（K8s：TokenReview 认证成功、audience 为平台专用值、ServiceAccount 为 `idk-workspace`、Pod 名称与 UID 与该实例当前 Pod 一致；0.3.4 起还须该 Pod 位于本 Shard 作用域且所有权标签一致，ADR-0018 §7）后才下发实例 token 与机密；实例身份证明不能访问底层平台管理 API（K8s：`idk-workspace` 不绑定任何 RBAC，Pod 不挂载 API token，投射 token 的 audience 不是 API server）。 | Agent（Supervisor Relay）+ Provider（一致性测试 §12 第 10 项） | ST：冒用/过期 token Register 被拒；投射 token 访问 kube-apiserver 返回 401；`idk-workspace` 无 RoleBinding | NFR-SEC-010, ADR-0016 |
| INV-RT-009 | 每个 Shard 任一时刻至多一个 Agent 在服务：只有 Shard 内本地选主的 leader（备用关闭时为唯一 Agent）持有控制面流、受理 Supervisor `Register`、建立隧道与发起变更调用；控制面只在 `shard_leases` 当前持有者的流上、以当前 `epoch` 下发命令，Agent 拒收低 epoch 命令，控制面丢弃低 epoch 事件；失去本地 leadership 的 Agent 先停止变更调用并关闭 Supervisor 流与隧道，再让出 readiness。 | DB（`shard_leases` 条件更新）+ Agent（本地 Lease、epoch 校验）+ 控制面（epoch 校验） | FS-035/036/037 故障注入；指标 `idekube_agent_role{role=active}` 同 Shard > 1 告警 | FR-RT-013, NFR-AVL-008, ADR-0018 |
| INV-RT-010 | 删除与变更不越过 Shard：Agent 与控制面只变更 `cluster-id` 与 `shard-id` 均属于本 Shard、且 UID 与判定时一致的对象（删除带 `Preconditions{UID, ResourceVersion}`，禁止集合删除）；对象从过滤列表中缺失不能单独作为 `InstanceLost` 的证据；属于其他 Shard 的对象（`CONFLICT`）与无主对象（`UNLABELED`/`UNOWNED`）永不自动删除，只登记与告警；单轮待删孤儿超过按 Shard 的批量阈值时本轮不删。 | Provider（前置条件、过滤）+ 控制面（全局 ID 查找、批量阈值）+ RC | 一致性测试；AC-RT-015；指标 `idekube_runtime_ownership_conflicts`、`idekube_runtime_unowned_objects` | FR-RT-008, FR-RT-014, INV-RT-002, ADR-0018 |
| INV-RT-011 | 同一 Shard namespace 内的跨 Team 引用被 Provider 拒绝：实例只能挂载 `team-id` 与其相同的卷、只能引用由其 instanceId 推导且 `ownerReferences` 指向自身的镜像拉取 Secret；透传标签不得包含 `idekube.io/` 保留前缀。 | Provider（创建前校验）+ 一致性测试 | AC-RT-016；一致性测试"同 namespace 跨 Team 引用"项 | NFR-ISO-003, C-010, OQ-043, ADR-0018 |

## 5. 存储

| ID | 不变量 | 执行层 | 检测 | 关联 |
|---|---|---|---|---|
| INV-STO-001 | 每个 Workspace 最多一个非 `DELETED` 的 Volume。 | DB（部分唯一索引） | 约束 | FR-STO-001 |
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
| INV-OBS-005 | Gateway 放行的每个访问授予（新 WebSocket/SSH/隧道连接、去重窗口内的首个 HTTP 访问）在放行前已追加写入本地审计文件；写入失败时不放行（fail-closed）。尚未补传到 L1 的本地审计文件不被轮转清理。 | 代码（Gateway 授权管线中审计写在转发前，错误即拒绝） | 故障注入：只读文件系统 / 磁盘满 → 新访问 503 `AUDIT_UNAVAILABLE` | FR-OBS-009, ADR-0014, OQ-019 |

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
| RC | `invariant-checker` 后台任务每 5 min 扫描一次，违反时打指标 `idekube_invariant_violation_total{inv="INV-WS-004"}` 并告警；可配置自动修复动作（如 INV-RT-002 清理孤儿） |
| 测试 | 每条 INV 至少一个单测或集成测试（见 05-verification/acceptance-criteria.md 中 AC-INV-*） |
