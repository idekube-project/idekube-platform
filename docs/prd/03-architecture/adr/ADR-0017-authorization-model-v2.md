# ADR-0017：授权模型 v2（权限并集、附加角色绑定与平台级委派）

| 项目 | 值 |
|---|---|
| 状态 | proposed |
| 日期 | 2026-10-10 |
| 关联需求 | FR-TEN-003, FR-TEN-004, FR-TEN-005, FR-TEN-009, FR-TEN-014, FR-TEN-020, FR-TEN-021, FR-TEN-022, FR-IAM-004, FR-IAM-006, FR-IAM-009, FR-ADM-006, NFR-SEC-003, INV-TEN-013, INV-TEN-014, INV-TEN-015, INV-TEN-016, INV-TEN-017, UC-015, UC-024, UC-025 |
| 取代 | [ADR-0009](ADR-0009-authorization-model.md) 决策第 5 条，以及其"补充（0.2.0）"中 `effective := max(roles)` 作为**最终授权依据**的部分；[ADR-0010](ADR-0010-team-hierarchy.md) §2 中"有效角色 = max(直接, 继承)"作为最终授权依据的部分 |
| 补充 | [ADR-0009](ADR-0009-authorization-model.md)：Z1（内置 RBAC、权限字符串、默认拒绝）与 Z4（`authz.hook` 只能额外拒绝）不变；[ADR-0013](ADR-0013-idp-one-way-sync.md) 决策第 3 条：映射目标扩展到附加角色与（可选开启的）平台角色 |
| 上游 | 用户 2026-10-10 提出的权限模型问题与裁决（见"背景"）；OQ-036 ~ OQ-039（用户 2026-10-10 认可默认决策） |

## 背景

0.3.2 的授权模型（ADR-0009 + 0.2.0 继承补充）在企业场景下有 6 个结构性缺陷（用户 2026-10-10 提出）：

1. **平台级权限全有或全无**。用户管理（列出、挂起、注销、重置密码、撤销会话）全部要求 `platform-admin`，没有 `user.*` 权限字符串。要让 HR 管用户，只能给 `platform-admin`，他就同时拿到所有 Team 的 owner 等价权限以及 IdP、Cluster、全局策略的管理权。`GrantPlatformRole` 与用户管理同在 `UserAdminService`，拆分权限时若不分开，管用户的人可以给自己升权。管理员也没有修改用户资料的 RPC。
2. **Team 的 4 个内置角色按管理权大小划分，不按职能划分**。`admin` 能管工作空间，同时也能管成员、改角色、管项目、改 Team 设置与环境变量、建子 Team；要跨所有 Team 管工作空间只能用 `platform-admin`。
3. **自定义角色排得太晚且被限死**。FR-TEN-009 是 P2（MS-03）且无 AC；ADR-0009 决策 5 规定自定义角色"只能在 Team 内定义，且不能包含平台级权限"，直接排除了平台级 HR 或运维角色。
4. **有效角色算法与自定义角色冲突**。`effective := max(roles)` 依赖 `owner > admin > member > auditor` 的全序（`roles.rank`）；自定义角色的权限集合之间没有高低之分，只能取并集。
5. **每个用户在一个 Team 中只能有一个角色**（FR-TEN-005），不能叠加（如 `member` + "工作空间运维"）。
6. **IdP 组只能映射到 Team 角色**（`GroupMapping{group, team_slug, role}`），企业常见的"AD 组直接对应 HR 或运维职能"做不到。

参考：GitHub 与 GitLab 都把**资源访问**（仓库/项目内容，线性角色）与**管理职能**（设置、用户、CI、安全）拆成两条轴；自定义角色只做加法；多来源授予取权限并集（GitHub："Roles and permissions are additive"）；角色可授给组；"定义角色""分配角色""使用权限"是不同权限且分配有上界；平台/企业级职能角色两家都是后补且范围保守（GitLab 自定义 admin 角色至今只有只读权限）。

用户 2026-10-10 裁决：

- Q1：`platform-admin` 继续拥有所有 Team 的 owner 等价权限（GitLab 式），不做"管理平台 ≠ 访问 Team 内容"的分离。
- Q2：采用 GitHub 式——每个 Team 一个基础角色 + 0..n 个附加角色绑定，有效权限取并集。
- Q3：现在定好数据模型，功能在 MS-03 实现。
- Q4：IdP 组可映射到平台角色，由可选 flag 开启（默认关闭）；`platform-admin` 不允许映射。
- OQ-036 ~ OQ-039：认可默认决策（OQ-036 → 决策 5；OQ-037 → 决策 6；OQ-038 → 决策 4.5；OQ-039 → 决策 7）。

## 决策驱动因素

1. 职能委派：HR（用户生命周期）与运维（跨 Team 启停工作空间）可以被授予**刚好够用**的权限，而不必拿 `platform-admin` 或 Team `admin`。
2. 不可提权：任何委派路径都不能让被委派者把自己或他人提升到超过委派者的权限。
3. 不破坏既有不变量：单 `teamId` 所有权（INV-TEN-003）、每 Team 一条 Membership（INV-TEN-001）、最后一个 owner（INV-TEN-002）、管理权继承不可收窄（INV-TEN-013 的基础角色部分）、IdP 映射行只读（INV-TEN-014）。
4. 可解释：每次授权都能说明"来自哪个角色、哪条绑定、是否继承"（审计 `details.via`、解释 API）。
5. 判定成本有界：C-015 规模下单次判定仍为常数次查询 + 缓存。
6. 演进不迁移：MS-01 落库的 schema 与判定算法即最终形态，MS-03 只叠加功能（Q3）。
7. 无新外部依赖（继续不用 ReBAC/策略引擎）。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 保留 `max(roles)` 与 `rank`；自定义角色仿 GitLab 必须锚定一个基础角色（权限 = 基础角色 ∪ 追加权限），每 Team 仍只有一个角色 | 改动最小；但"member + 运维"必须为每种组合各建一个自定义角色（角色膨胀）；基础角色不可更改、跨来源比较规则复杂（GitLab 邀请组取较小者）；仍无法表达平台级职能 |
| **B（选定）** 每 Team 一个**基础角色**（内置、有序，留在 Membership）+ 0..n 个**附加角色绑定**（RoleBinding，无序）+ **平台角色绑定**；有效权限 = 并集；`rank` 只用于基础角色的继承与比较 | 与 GitHub 一致；基础角色相关的既有规则（继承、阻断、LAST_OWNER、IdP 映射取最高）原样保留；附加/平台角色是纯权限集合，自然支持职能角色与自定义；代价是需要"来源解释"能力与授予上界规则 |
| C 取消 `Membership.role`，所有角色（含基础角色）都是 RoleBinding | 模型最统一；但 LAST_OWNER、个人 Team、IdP 映射冲突、成员列表等大量既有规则要改写，且"是否为成员"变成派生概念；改动面远大于收益 |
| D ReBAC（SpiceDB/OpenFGA） | 表达力最强；引入新依赖与运维面；ADR-0009 已否决，当前需求不需要 |

## 决策

### 1. 权限目录

1. 权限字符串格式不变：`<resource>.<action>[.<qualifier>]`。每个权限属于两类之一：
   - **TEAM 类**：作用于某个 Team 内的资源，判定时需要 `teamId`。权威清单为 FR-TEN-003 矩阵。
   - **PLATFORM 类**：作用于平台级资源（用户、IdP、Cluster、WorkspaceClass、策略、平台审计等）。权威清单为 FR-TEN-020（由各子系统 `interfaces.md` 中原注释为 `platform-admin` / `platform-auditor` 的 RPC 逐一枚举得出）。
2. 角色中的每个权限项可带 `own` 限定（仅本人拥有的资源，沿用 FR-TEN-003 的 `own`）；并集时同一权限的"全部"覆盖 `own`。
3. **不可委派权限**只能由内置角色持有，不得出现在自定义角色或附加/平台绑定可授予的非内置角色中：TEAM 类 `team.transfer`、`team.delete`；PLATFORM 类 `user.password.reset`、`user.email.update`（接管类操作，OQ-038）。
4. 自 MS-01 起，每个 RPC 的 `(idekube.authz).permission` 注解都是目录中的具体权限字符串；不再以 `platform-admin` 作为注解值。

### 2. 角色与绑定

1. **Role**：`{id, slug, scope: PLATFORM | TEAM, permissions[], builtin, rank?, description}`；`slug` 全局唯一。
   - `scope = TEAM`：只能包含 TEAM 类权限；只能被绑定到某个 Team。
   - `scope = PLATFORM`：可同时包含 PLATFORM 类与 TEAM 类权限；其中 TEAM 类权限对**所有 Team** 生效（等同 GitHub 的 All-repository 角色）；只能被绑定到平台。
   - **基础角色** = 内置 TEAM 角色 `owner(4) > admin(3) > member(2) > auditor(1)`，唯一带 `rank` 的角色。
2. **Membership.role 只取基础角色**；每个用户在每个 Team 仍最多一条 Membership（INV-TEN-001 不变）。
3. **RoleBinding**（新实体，取代 PlatformRoleBinding）：`{id, userId, roleId, teamId?, source: MANUAL | IDP_MAPPING, sourceProviderId?, grantedBy, grantedAt}`。
   - `teamId` 非空 = **附加角色绑定**（Team 作用域）：角色必须 `scope = TEAM` 且非基础角色；该用户必须在该 Team 有**直接** Membership（INV-TEN-015，DB 以复合外键 `(team_id, user_id) → memberships ON DELETE CASCADE` 保证——成员身份被移除时其附加绑定一并删除）。
   - `teamId` 为空 = **平台角色绑定**：角色必须 `scope = PLATFORM`。
   - 同一 `(user, role, team)` 允许 `MANUAL` 行与 `IDP_MAPPING` 行并存（并集无冲突，各自由各自的来源维护）。
4. **内置角色**：
   - TEAM 基础：`owner`、`admin`、`member`、`auditor`（FR-TEN-003）。
   - TEAM 附加：`workspace-operator`（FR-TEN-022）。
   - PLATFORM：`platform-admin`（全部权限）、`platform-auditor`（全部只读）、`platform-user-admin`、`platform-workspace-operator`（FR-TEN-020/022）。
   - 内置角色不可修改、不可删除。

### 3. 判定算法（取代 ADR-0009 补充 0.2.0 第 4 步的 `max`）

```
authorize(principal, perm, resource):
  1. 服务身份：按 scopes 与 subjectRef 判定（INV-IAM-006），结束。
  2. P := platformBindings(user)                       // 平台绑定；IDP_MAPPING 行仅在 flag 开启时计入，且剔除 role.assign/role.manage（决策 7）
  3. 若 platform-admin ∈ P → 允许（审计 via = platform），转 7。     // Q1
  4. 若 perm 为 PLATFORM 类：allowed := perm ∈ ⋃ permissions(P)。转 7。
  5. 若 perm 为 TEAM 类（resource → teamId）：
       base  := effectiveBaseRole(user, team)          // 0.2.0 算法不变：直接与祖先 Membership 取 max；member/auditor 可被 memberInheritance=none 阻断，owner/admin 不可
       extra := { b ∈ teamBindings(user, ancestors(team) ∪ {team}) :
                    b.teamId = team 或 路径 (b.teamId → team] 上无 memberInheritance=none }   // 附加绑定的继承与 member/auditor 相同，可被阻断
       S := permissions(base) ∪ ⋃ permissions(extra) ∪ ⋃ teamClassPermissions(P)
       allowed := perm ∈ S（带 own 的项再校验 resource.ownerUserId == user）
  6. 资源门：workspace.access.any 仍要求 Team 设置 allowAdminAccess = true（与授予来源无关）。
  7. PAT：allowed ∧ perm ∈ pat.scopes（上界，ADR-0009 决策 3）。
  8. authz.hook 链（P2）：任一 DENY → 拒绝。
  9. 默认拒绝；拒绝产生审计 *.denied。允许时审计 details.via 记录命中 perm 的授予来源：{kind: base|binding|platform, role, teamId?, bindingId?, inherited}。
```

- `rank` 只用于：基础角色的 `max`、IdP 映射对基础角色"多映射取最高"、"不能用直接成员身份降低继承角色"的校验。所有"能否授予"的判断改用决策 4 的子集规则。
- 查询成本：在 0.2.0 的两条 SQL 之外增加一条（`role_bindings WHERE user_id = :u AND (team_id IS NULL OR team_id = ANY(:pathIds))`）；角色定义常驻内存（`roles` 为小表，带 epoch 失效，决策 9）。

### 4. 防提权

1. **授予上界（子集规则）**：任何授予、撤销或定义角色的操作，涉及角色的权限集合必须 ⊆ 操作者在该作用域的有效权限（INV-TEN-016）：
   - Team 作用域（`member.role.update`，含修改基础角色与授予/撤销附加角色）：⊆ 操作者在该 Team 的有效权限 S；操作者持有某权限的 `own` 项不覆盖被授予角色中该权限的"全部"项。由此自然推出"admin 不能授予或移除 owner"（owner 含 admin 没有的 `team.transfer` 等），取代原先基于 `rank` 的规则。
   - 平台作用域（`role.assign`）：⊆ 操作者的平台绑定权限并集（含其中的 TEAM 类权限）；因此只有 `platform-admin` 能授予 `platform-admin`。
   - 定义自定义角色（`role.manage`）：角色权限 ⊆ 操作者的平台绑定权限并集。
   - 违反 → `PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR`。`platform-admin` 不受此限（其权限为全集）。
2. **目标规则**：非 `platform-admin` 执行 `user.*` 写操作（`user.update`、`user.suspend`、`user.deactivate`、`user.session.revoke`）时，目标用户的平台权限并集必须 ⊆ 操作者的平台权限并集，否则 `PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR`（防止 HR 挂起或撤销管理员会话）。
3. **最后一个平台管理员**：任何时刻至少有一个 `ACTIVE` 用户持有 `platform-admin` 绑定（INV-TEN-017）。撤销该绑定、挂起或注销该用户（含目录同步触发的停用）若会使其归零，则拒绝（`FAILED_PRECONDITION/LAST_PLATFORM_ADMIN`；目录同步记为跳过并告警）。检查时锁定全部 `platform-admin` 绑定行后计数，避免并发撤销把数量降到 0。
4. **单一入口**：删除 `UserAdminService.GrantPlatformRole` 门面；平台角色的授予与撤销只在 tenancy `RoleBindingService`（权限 `role.assign`）。
5. **接管类操作不可委派**（OQ-038）：`user.password.reset`（返回一次性链接）与 `user.email.update`（修改 `primaryEmail`）只属于 `platform-admin`。

### 5. 自定义角色（FR-TEN-009 改写；OQ-036）

1. 自定义角色只在**平台目录**中定义（持有 `role.manage`），`scope` 为 TEAM 或 PLATFORM；不支持在 Team 内定义 Team 本地角色。
2. Team 的 owner/admin（或任何持有 `member.role.update` 者）把 TEAM 作用域角色（预定义或自定义）作为附加角色授予本 Team 的直接成员，受决策 4.1 约束；平台角色由持有 `role.assign` 者授予。
3. 自定义角色只做加法（纯权限集合），不能包含不可委派权限（`PERMISSION_NOT_DELEGABLE`），数量上限 `tenancy.authz.maxCustomRoles`（默认 20 [Assumption]，A-012）。
4. 仍有绑定或被 IdP 映射引用的角色不可删除（`ROLE_IN_USE`）。修改角色权限立即对全部绑定生效（决策 9）。

### 6. 预定义职能角色（FR-TEN-022；OQ-037）

| 角色 | scope | 权限 | 不含 |
|---|---|---|---|
| `workspace-operator` | TEAM（附加） | `team.read`、`project.read`、`quota.read`、`workspace.read`、`workspace.update`、`workspace.start`、`workspace.stop`、`workspace.snapshot`、`snapshot.read` | `workspace.access*`、`workspace.delete`、`member.*`、`envvar.*`、`team.update` |
| `platform-user-admin` | PLATFORM | `user.read`、`user.update`、`user.suspend`、`user.deactivate`、`user.session.revoke`、`team.read.all` | `user.password.reset`、`user.email.update`、`role.*`、全部 TEAM 类权限 |
| `platform-workspace-operator` | PLATFORM | `workspace-operator` 的全部 TEAM 类权限（对所有 Team）+ `team.read.all`、`cluster.read` | 同 `workspace-operator`；全部用户与平台配置写权限 |

### 7. IdP 组映射（扩展 ADR-0013 决策 3；Q4；OQ-039）

1. Team 映射扩展为 `GroupMapping{group, teamSlug, role, additionalRoles[]}`：`role` 仍为基础角色（∈ {admin, member, auditor}，规则不变）；`additionalRoles` 为 TEAM 作用域的非基础角色，产生 `source=IDP_MAPPING` 的附加绑定（成员身份已存在时——无论其来源——直接附加，并集无冲突）。
2. 平台映射 `IdentityProvider.platformRoleMappings[]{group, role}`，仅当静态配置 `identity.groupMapping.allowPlatformRoles = true`（默认 `false`；只能经配置文件或环境变量设置，不能经 API 修改）时可写入并生效：
   - `role` 必须为 PLATFORM 作用域；`platform-admin` 与含 `role.assign` / `role.manage` 的角色不可映射（`INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`）。
   - 映射产生 `source=IDP_MAPPING`、`sourceProviderId` 为该 IdP 的平台绑定；同步语义与 FR-IAM-009 相同（登录时 + 目录同步，按本 IdP 的差集增删）。
   - 深度防御：判定时忽略 `IDP_MAPPING` 来源的 `platform-admin` 绑定，并剔除 `IDP_MAPPING` 平台绑定中的 `role.assign` / `role.manage`（即使角色定义事后被修改）。
   - flag 关闭时：写入平台映射返回 `FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED`；判定忽略已有 `IDP_MAPPING` 平台绑定；下次同步删除它们。
3. 映射产生的绑定在平台内只读（`FAILED_PRECONDITION/ROLE_BINDING_MANAGED_BY_IDP`），与 INV-TEN-014 对映射成员身份的规则一致。

### 8. 用户资料（FR-ADM-006；OQ-040）

`UserAdminService.UpdateUser`：`display_name`、`avatar_url` 需 `user.update`；`primary_email` 需 `user.email.update`（仅 `platform-admin`），且新值必须是该用户某个 `ACTIVE`、`email_verified=true` 的 Identity 的邮箱 [Assumption，OQ-040]——防止把 `primaryEmail` 改成攻击者控制的邮箱后经 `linkByEmail` 接管账号。IdP 管理的 Identity 属性不受影响（ADR-0013 决策 2）。

### 9. 缓存、撤销与令牌

1. 授权缓存键 `(userId, teamId)` → `AccessSnapshot{baseRole, grants[], permissions}`（TTL 60 s 不变）。
2. Membership 或 Team 绑定变更：按子树前缀失效，并为该用户在子树内的工作空间写撤销（沿用 `tenancy.membership.changed` 路径，新增 `tenancy.role_binding.changed`）。平台绑定变更：失效该用户全部缓存并撤销其全部工作空间访问令牌。
3. 角色定义变更（`tenancy.role.changed`，经 outbox + `LISTEN/NOTIFY` 广播）：所有副本递增角色目录 epoch 并清空授权缓存；若有权限被**移除**，为持有该角色的用户写工作空间令牌撤销；仅新增权限不撤销。NOTIFY 丢失时以 60 s TTL 兜底。
4. 工作空间访问 JWT：`role` claim 改为 `roles`（字符串数组：有效基础角色与命中的附加/平台角色 slug，仅用于审计与展示）；Gateway 放行仍只依据 `aud`、`own`、`any` 与撤销列表，语义不变。v1 开发期允许该契约变更（AGENTS.md）。

### 10. 里程碑切分（Q3）

| 里程碑 | 内容 |
|---|---|
| MS-01 | `roles`（含 `scope`、`rank`）与 `role_bindings` 表；`platform-admin` / `platform-auditor` 经 `role_bindings` 授予（不再有 `platform_role_bindings`）；完整权限目录与全部 RPC 注解；决策 3 的并集判定（此时只有内置角色）；决策 4.1（基础角色）、4.3、4.4；`UpdateUser`（仅 `platform-admin`）；JWT `roles` |
| MS-02 | 无新增（IdP 的 Team 基础角色映射按 FR-IAM-009 原计划） |
| MS-03 | 自定义角色（决策 5）；附加角色绑定 API；预定义职能角色（决策 6）；平台角色的委派授予；目标规则（4.2）；IdP 附加角色与平台角色映射（决策 7）；解释 API 的来源明细 |

## 后果

- 正面：HR 与运维职能可以被精确委派；Team 与平台两级的自定义角色共用一套模型；基础角色的继承、阻断、LAST_OWNER、IdP 映射规则原样保留；授权可解释（来源）；MS-03 不需要数据迁移或算法重写。
- 负面：有效权限不再由单一角色表达，排查"为什么能/不能"依赖解释 API 与审计 `via`；角色定义变更需要全局失效与令牌撤销；Q1 意味着 `platform-admin` 仍可访问所有 Team（受 `allowAdminAccess` 约束的 `workspace.access.any` 除外），平台管理与内容访问不分离——这是用户的明确选择，残余风险由审计 `global` 标记承担。
- 残余风险：IdP 组成员关系错误会直接导致平台角色授予（flag 默认关闭、`platform-admin` 与角色管理权不可映射、每次授予均审计并告警，见 FS-032）；角色定义修改与缓存/令牌的短暂不一致窗口（≤ 60 s，见 FS-033）。
- 需同步的工件：FR-TEN-003/004/005/009/014/020/021/022、FR-IAM-004/006/009、FR-ADM-006、NFR-SEC-003、A-012、R-xx、UC-015/024/025、Role/RoleBinding/Membership/IdentityProvider/User 实体、INV-TEN-013/014/015/016/017、tenancy/identity/gateway 及各子系统 interfaces 的权限注解、data-flow、AC-TEN-004/005/009/014/020/021/022、AC-IAM-015、AC-ADM-006、AC-INV-TEN-004、FS-032/033、traceability、MS-01/03、T-TEN-01/03/12/13/14/15、T-IAM-08/12/13。
- 开放：OQ-040（`primaryEmail` 修改约束）。
