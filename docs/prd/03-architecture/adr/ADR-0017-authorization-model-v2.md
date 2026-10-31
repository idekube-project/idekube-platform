# ADR-0017：授权模型 v2（权限并集、附加角色绑定与平台级委派）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 追加补充（信任锚权限不可委派、team 端口权限与 token scope、授权事件闭集、决策 3 第 3 步更正、隐含权限）；0.3.7 追加补充（Shard 入口字段归 `cluster.trust.manage`、邮件收件人范围、可委派写权限的常设审查）；0.3.8 追加补充（`notification.manage` 只含 IDE 内规则与投递时的读权限过滤、镜像仓库凭据各作用域的权限、`providerHints` 键白名单），见文末；0.3.9 追加补充（每个 RPC 恰好一个权限并拆分按字段或作用域取权限的 RPC、归档相关权限）；0.4.0 追加补充（每个 RPC 恰好一个授权声明与服务身份的 `principal`、工作空间设置的独立权限、发送与接收两步的 Team 移动与所有权转移、退役相关权限与 `platform-workspace-operator`、IdP 的 `emailVerifiedPolicy`）；0.5.0 补充：新增不可委派的信任锚类权限 `template.manage`（[ADR-0025](ADR-0025-template-and-workspace-class-composition.md) 决策 7）；**0.6.0 补充**：服务身份的 `principal` 取值按凭据种类区分（ARCH-094），删除 `INSTANCE`。**0.6.1：补充 0.6.0 中的 principal `AGENT_TUNNEL` 随 tunnel 模式删除（[ADR-0031](ADR-0031-remove-tunnel-mode.md)）；补充 0.3.7 第 1 条的入口字段中 `gatewayMode` 与 `tunnelHost` 删除**。**0.6.3：补充 0.6.0 的 principal 表中 `GATEWAY` 的凭据与校验方、`GatewayService` 的 principal（改为 `AGENT`）与 `GATEWAY_UPSTREAM`（删除）superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md) 决策 2**；`template.manage` 改名为 `workspacetemplate.manage`（ADR-0025 补充 0.6.3）；**0.6.6：补充 0.6.4 中"`emailVerifiedPolicy` 属于每个 IdP 的配置"由补充 0.6.6 取代**（全局配置与三级判定，见文末）；**0.6.7 补充**：管理员创建 local 账号的 RPC `CreateLocalUser` 与不可委派权限 `user.create`（见文末，不改变已有决策）；**0.7.0：以下条款 superseded by [ADR-0037](ADR-0037-realm-isolated-identity.md)（身份按 realm 隔离）——决策 8 的理由句（`linkByEmail` 接管）、补充 0.3.6 §A.7（linkByEmail 自动关联守卫）全部、补充 0.3.8 第 4 条（授予时停用经邮箱自动关联的 Identity）全部、补充 0.6.6 第 1 条中"某个外部 Identity"（改为该用户唯一的 Identity）与第 3 条"可作为 `linkByEmail` 自动关联的目标"、补充 0.6.7 第 1 条的接管理由与第 2 条唯一性的范围（改为 realm 内、非 `DEACTIVATED` 用户之间）；决策 1.3、决策 4.5 与补充 0.3.6 §A.1 的"不可委派权限只由 platform-admin 持有"增加唯一例外 `user.realm.migrate`（另由内置 `platform-user-admin` 持有，ADR-0037 决策 8），决策 6 的 `platform-user-admin` 权限增加该项，决策 7.2 与补充 0.3.6 §A.6 的剔除集合扩展到 `user.realm.migrate`**；其余决策不变；**0.7.1 补充**：service 级授权声明写作 `(idekube.service_authz).principal`（所有者 2026-10-31 批准，只更正写法）；**0.7.2 补充**：资源的 Team 只能从存储解析（创建与列表类除外）、PAT scope 显式表示不受限（所有者已批准的修复）；服务身份的 subject 作用域改为声明式字段注解 `(idekube.subject)`（0.7.3 decided，OQ-098，所有者 2026-10-31 批准；附加实现要求见补充 0.7.3）；`AuthorizeWorkspaceAccess` 已删除（ADR-0035 补充 0.7.2），补充 0.4.0 第 1 条中的该名按此读取 |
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

## 补充（0.3.6）：信任锚权限、team 端口访问、授权事件闭集与更正

上游：用户 2026-10-15 裁决（信任锚类权限不可委派；team 端口访问采用独立权限）；评审发现 REL-018（BLOCKER）、REL-020、REL-034、PR-017、ARCH-032、ARCH-035、ARCH-042（`reviews/2026-10-15-*-v0.3.5.md`）。本补充只追加，不改写上文已有决策的正文；与上文冲突之处以本补充为准，并逐条注明。

### A. 信任锚类权限不可委派（扩展决策 1.3、决策 4、决策 7；REL-018）

1. **定义**：能改变平台的认证来源、组件凭据、在工作空间内执行的代码，或把数据发往平台外部的权限，称为**信任锚类权限**。持有其中任一项，实际上等价于 `platform-admin`（REL-018 (a)~(e) 的推演），因此一律**不可委派**：只由内置 `platform-admin` 持有，不得出现在自定义角色中，也不得经 IdP 映射获得。
2. **清单**（权威表为 FR-TEN-020 的"可委派"列）：
   - `idp.manage`（IdP 的创建、修改、删除、测试，含组映射与 `linkByEmail` 配置）；
   - `cluster.trust.manage`（新增，自 `cluster.manage` 拆出）：创建 Cluster 与 Shard（响应中返回 Agent 注册令牌与 Gateway 凭据）、签发与轮换 Gateway/Agent 凭据、重发注册令牌、修改 Cluster 级 Provider 配置（`providerConfig`，含 supervisor 镜像覆盖，ADR-0018 补充 0.3.6）。最后一项超出用户裁决原文所列的"凭据与注册令牌签发"，理由是覆盖 supervisor 镜像即可在全部工作空间内执行任意代码、收割机密，与凭据签发同属信任锚；
   - `scm.manage`、`storage.manage`、`registry.platform.manage`；
   - `notification.webhook.manage`（新增，自 `notification.manage` 拆出）：创建或修改把事件发往平台外部端点的通知规则（webhook 型渠道）。`notification.manage` 保留，只管理不外发的渠道（如 IDE 内通知、邮件）。
3. `cluster.manage` 保留为可委派权限，覆盖：更新 Cluster 的标签、区域、`boundTeamIds`、`snapshotStoreId`（只能选择已登记的 Store）；更新 Shard 的路由、域名、SSH 入口、`gatewayMode` 与放置提示；cordon/uncordon/drain/decommission；Shard 与 Cluster 的强制退役（受失联时长守卫与数据丢失确认约束，ADR-0018 补充 0.3.6）。
4. 不可委派权限的完整集合 = 决策 1.3 的 4 项（接管类与 Team 转移/删除）∪ 上述信任锚类权限。所有引用"不可委派权限"的规则（FR-TEN-009、INV-TEN-016、`PERMISSION_NOT_DELEGABLE`）都按这个并集判定。
5. **IdP 映射配置写入纳入授予上界**：`CreateIdentityProvider`、`UpdateIdentityProvider` 以及任何修改 `groupMappings` / `platformRoleMappings` 的写操作，按映射可能产生的角色执行 `checkGrant`——对每条 Team 映射，在目标 Team 作用域检查 `{role} ∪ additionalRoles`；对每条平台映射，在平台作用域检查其角色（tenancy spec §5.5 新增两行）。由于 `idp.manage` 已不可委派，当前只有 `platform-admin` 能通过；这条规则保证日后放宽委派时仍不能借映射提权（INV-TEN-016）。
6. **映射不能产生信任锚权限**（扩展决策 7.2）：平台角色映射的角色不得包含任何不可委派权限，也不得包含 `role.assign`/`role.manage`（写入时 `IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`）；判定时 `IDP_MAPPING` 来源的平台绑定剔除这两类权限（即使角色定义事后被修改）。附加角色映射只能是 TEAM 作用域角色，不涉及平台权限。
7. **linkByEmail 的自动关联守卫**（REL-034，同批）：首次登录时按邮箱自动关联到已有用户，必须同时满足：IdP 返回 `email_verified=true`；该 IdP 配置 `emailAuthoritative: true`（管理员声明该 IdP 的邮箱声明不能由用户自行修改；`linkByEmail: true` 要求它为 true）；目标用户**不持有任何平台角色绑定**（任何来源）。不满足时不自动关联、也不新建用户（`primary_email` 唯一），返回 `403 IAM_LINK_REQUIRES_MANUAL`，用户需先以已有身份登录后手动关联（FR-IAM-003）。每次自动关联写告警级审计 `auth.identity.linked{auto: true}` 并通知该用户。评审建议把"任一 Team 的 owner"也排除在自动关联之外，用户裁决只提到平台角色，本补充按用户裁决执行，Team owner 的扩展留待用户确认。

### B. team 端口访问与端口可见性修改（扩展决策 9.4；PR-017、ARCH-032）

1. 新增两个 TEAM 类权限（FR-TEN-003）：
   - `workspace.port.access.team`：访问同 Team 工作空间中可见性为 `team` 的端口。基础角色 owner/admin/member 持有，auditor 不持有；预定义职能角色 `workspace-operator`、`platform-workspace-operator` 不持有；`platform-admin` 因 Q1（所有 Team 的 owner 等价）而持有；`platform-auditor` 不持有（它只含只读项）。
   - `workspace.port.update`：暴露端口、修改端口可见性、关闭端口（`ExposePort`、`UpdatePortVisibility`、`ClosePort`）。基础角色 owner/admin/member 均为 `own`；`workspace-operator` 与 `platform-workspace-operator` 不持有。`workspace.update` 不再覆盖端口可见性（只覆盖 name、description、pinned）。
2. **工作空间访问 token 的 scope**：claims 新增 `scope ∈ {full, team-ports}`。签发规则（`/auth/workspace-access` 与 `ExchangeToken`）：
   - 调用者持有 `workspace.access`（`own` 且为所有者）或 `workspace.access.any`（且通过资源门 `allowAdminAccess`）→ `scope=full`；
   - 否则持有该工作空间所在 Team 的 `workspace.port.access.team` → `scope=team-ports`；
   - 否则 403。
3. Gateway 判定（gateway spec §5.2）：IDE、`private` 端口、SSH、CLI 隧道要求 `scope=full` 且 `own ∨ any`；`team` 端口要求 `claims.tid = route.teamId` 且 `scope ∈ {full, team-ports}`。`team-ports` token 不能打开 IDE、SSH 与隧道（INV-IAM-007）。
4. 结果：`workspace-operator` 既不能访问 team 端口，也不能把他人的端口改成 `team`；UC-025 的"运维不进入内容"成立。

### C. 授权相关事件的闭集与撤销粒度（扩展决策 9.2/9.3；REL-020）

1. 以下事件会使某些主体的有效权限变小，统称**授权相关事件**（闭集）：Membership 的增删与基础角色变更；RoleBinding 的授予与撤销；Role 定义变更；Team 设置 `allowAdminAccess` 由 true 改 false；`memberInheritance` 由 `inherit` 改 `none`；Team 移动、归档；工作空间所有权转移；用户状态变化（挂起、注销）。tenancy 对每个这类事件在同一事务写 outbox 事件 `tenancy.authz.changed{scope, userId?, teamIds[], workspaceId?, issuedBefore}`（用户状态变化由 identity 发出 `iam.user.status.changed`，语义相同）。
2. 撤销条目种类（identity 的 `revocations` 与 `GatewayService.WatchRevocations`）：`SESSION`、`PAT`、`USER`、`USER_TEAM(userId, teamId)`、`TEAM(teamId)`、`WORKSPACE(workspaceId)`，均带 `issuedBefore`：Gateway 拒绝匹配且 `iat < issuedBefore` 的工作空间访问 token。子树范围由 server 在写入时展开为逐个 `teamId`，Gateway 不需要 Team 树知识。
3. 事件到撤销的映射：Membership/RoleBinding 变化 → 对受影响用户写 `USER_TEAM`（子树展开）；平台绑定变化 → `USER`；Role 定义移除权限 → 对持有者写 `USER`；`allowAdminAccess` 关闭 → 对该 Team 写 `TEAM`（使 `any=true` 的 token 失效，被误伤的成员经一次重定向重新获取）；`memberInheritance` 改为 `none`、Team 移动或归档 → 对子树写 `TEAM`；工作空间所有权转移 → `WORKSPACE`。
4. 时延目标：撤销对**新请求与新连接**在 ≤ 60 s 内生效（FR-IAM-008）。对**已建立的连接**（WebSocket、SSH、隧道）的撤销属于 Gateway 整体重审范围（OQ-054 第 1 项）：用户已裁决目标与新请求一致、控制面不可达期间保持连接但设最长时长，机制待重审；在此之前，基线只保证新请求与新连接。

### D. 更正：决策 3 第 3 步与资源门（ARCH-035）

决策 3 伪代码第 3 步"若 platform-admin ∈ P → 允许，转 7"跳过了第 6 步的资源门，与 FR-TEN-003 说明、tenancy spec §5.1 及本 ADR §后果不一致。以下列更正为准：

```
  3. 若 platform-admin ∈ P → allowed := true（审计 via = platform），转 6。   // 更正（0.3.6）：资源门对任何来源都生效
  6. 资源门：若 perm = workspace.access.any 且 Team 设置 allowAdminAccess ≠ true → allowed := false。
```

即：`allowAdminAccess=false` 时，`platform-admin` 同样不能经 `workspace.access.any` 访问他人工作空间（AC-TEN-004 增加该变体）。

### E. 隐含权限（ARCH-042）

为使"每个 RPC 都声明权限"（ADR-0008 决策 7、AGENTS.md）对"仅需登录"的 RPC 同样成立，权限目录新增 **IMPLICIT 类**，由每个 `ACTIVE` 用户隐式持有、不可授予、不可撤销、不出现在角色中：

- `self.manage`：管理本人的资料、会话、PAT、SSH 公钥、身份关联与接受邀请（`UserService`、`TokenService`、`SSHKeyService`、`AcceptInvitation`）；
- `catalog.read`：读取平台目录类信息（`ListWorkspaceClasses`、`ListIDEs`、`ListRoles`、`GetRole`、`GetPermissionMatrix`、`ListClusters` 的摘要视图、`SCMAuthorizationService.ListConnections`、`ResolveContext`）。

PAT 的 `scopes` 上界规则对 IMPLICIT 类同样适用（未列入 scopes 的 PAT 不能调用这些 RPC）。注解静态检查（AC-TEN-020）覆盖 100% RPC。

### 后果与同步

- 正面：解除 REL-018 的提权路径；"运维不进入内容"对端口同样成立；撤销粒度明确；授权伪代码与需求一致。
- 负面：`cluster.manage` 与 `notification.manage` 各拆出一个权限，平台权限目录增加 4 项（`cluster.trust.manage`、`notification.webhook.manage`、`self.manage`、`catalog.read`）与 TEAM 类 2 项；`allowAdminAccess` 关闭会撤销该 Team 全部 `any=true` 的 token，并误伤部分成员 token（重新获取即可）。
- 需同步的工件：FR-TEN-003/009/020/022、FR-IAM-003/008/009、FR-WS-009、FR-NET-003、NFR-SEC-005、INV-TEN-014/016、INV-IAM-003/007（新）、domain-model（IdentityProvider、Role）、tenancy spec §5.1/§5.5/§9 与 interfaces、identity spec §5/§9 与 interfaces、gateway spec §4/§5.2 与 interfaces §2/§4、workspace interfaces（端口 RPC 权限）、data-flow §1/§3、AC-TEN-003/004/020/022/023（新）/024（新）、AC-WS-009、AC-IAM-016（新）、AC-INV-TEN-004、FS-032、UC-009/025、traceability。

## 补充（0.3.7）：Shard 入口字段、邮件收件人与可委派写权限的常设审查

上游：评审发现 REL-038（BLOCKER，`reviews/2026-10-16-reliability-v0.3.6.md`）；用户 2026-10-16 裁决"增加基本的邮件通知"（FR-OBS-010）。本补充只追加；与 0.3.6 补充 §A.2、§A.3 冲突之处以本补充为准，0.3.6 补充正文不改写。

1. **扩展 §A.2 的 `cluster.trust.manage`**：增加 `UpdateShard` 中的入口字段（`routingMode`、`workspaceDomain`、`pathHost`、`sshHost`、`sshPort`）与 `gatewayMode`。理由：入口字段决定用户浏览器把工作空间访问 token、SSH 客户端把会话发往哪个主机，能修改它们即能把凭据与会话引向自己控制的端点，符合 §A.1 的信任锚定义（"改变……数据外发路径"）；`gatewayMode` 决定 Gateway ↔ Supervisor 的流量（含实例 token 与 IDE 流量）是经 Agent 加密隧道还是集群内直连（direct 模式 TLS 可选，OQ-033），同样能改变数据路径。
2. **收窄 §A.3 的 `cluster.manage`**：`UpdateShard` 中只保留放置提示 `providerHints`；其余条目不变（Cluster 的标签、区域、`boundTeamIds`、`snapshotStoreId`，cordon/uncordon/drain/decommission 与强制退役）。
3. **入口字段的守卫**：Shard 有绑定工作空间时，入口字段与 `gatewayMode` 一律不可修改（`FAILED_PRECONDITION/SHARD_IN_USE`）；此前只有域名受此守卫，SSH 入口与路由模式没有（REL-038 第 2 项）。
4. **`notification.manage` 的邮件收件人**：邮件渠道的规则只能以平台用户（按事件推导的 owner、或按 userId 指定的平台用户）为收件人，实际地址取该用户的已验证邮箱；规则中不能填写任意地址。向任意外部地址发送属于外发，仍归不可委派的 `notification.webhook.manage` 所在的信任锚范畴；本补充不新增发往任意地址的邮件能力。
5. **常设审查**：每个可委派的写权限（PLATFORM 类与 TEAM 类）逐字段说明为何不属于信任锚，审查表放在 traceability §6.1，每次权限目录或相关 RPC 字段变更后重跑；AC-TEN-023 以静态检查核对 RPC 注解与该表一致。新增可委派写权限或在其覆盖的 RPC 中新增字段时，必须先在该表中给出理由，否则按信任锚处理。

需同步的工件：FR-TEN-020、INV-TEN-016、FS-032、AC-TEN-023、AC-INV-TEN-004、AC-NET-011、runtime interfaces §4（`UpdateShard` 注解）、gateway spec §5.8、domain-model（Shard）、observability spec/interfaces（邮件渠道）、traceability §6.1。

## 补充（0.3.8）：通知规则的范围、镜像仓库凭据与放置提示

上游：用户 2026-10-17 裁决（邮件通知"仅限内置事件"）；评审发现 REL-051、REL-055、ARCH-057（`reviews/2026-10-17-*-v0.3.7.md`）。本补充只追加；与 0.3.7 补充第 4 条冲突之处以本补充为准。

1. **`notification.manage` 只含 IDE 内通知的规则**：邮件渠道只发送 FR-OBS-010 列出的平台内置事件，管理员规则不能选择 email（取代 0.3.7 补充第 4 条中"邮件渠道的规则"）。IDE 内规则的收件人仍只能是平台用户；投递时按每个收件人对事件所涉资源的读权限判定（工作空间事件需对该工作空间所在 Team 持有 `workspace.read`，其他事件按其资源类型的读权限），不满足即记 `DROPPED`（reason `RECIPIENT_NOT_AUTHORIZED`）；Team 作用域规则的 `event_pattern` 只匹配该 Team 子树的事件。理由：0.3.7 的审查只论证了"不外发"，没有论证读取范围，可委派者能把其他 Team 的事件元数据路由给无权读取的用户（REL-051）。
2. **`RegistryCredentialService` 的 TEAM 与 USER 作用域**：TEAM 作用域由 TEAM 类权限 `team.update` 控制，USER 作用域由 IMPLICIT 的 `self.manage` 控制（只作用于本人）；PLATFORM 作用域仍为不可委派的 `registry.platform.manage`。二者只影响本 Team 或本人工作空间的镜像拉取，不改变平台的认证来源、组件凭据或平台范围执行的代码，不属于信任锚（REL-055 (a)）。共享节点上已缓存镜像跨 Team 可用的问题按用户 2026-10-17 裁决忽略（REL-055 (c)），不改变镜像拉取策略。
3. **`UpdateShard` 的 `providerHints`**：写入时执行与 WorkspaceClass `providerExtensions` 相同的键白名单（Provider 声明的 `providerExtensionKeys`），与 class 的扩展字段按键合并、冲突时以 Shard 为准；残余：白名单中的 `runtimeClassName` 等键可以改变整个 Shard 的工作空间所用容器运行时的隔离强度，记为隔离强度风险而非信任锚（REL-055 (b)）。
4. **授予平台角色时停用经邮箱自动关联的 Identity**（扩展 0.3.6 补充 §A.7）：停用在授予绑定的同一事务内经 iam 的服务接口 `IdentityLinkGuard` 完成（ADR-0020 补充 0.3.8 §5），不再依赖事件消费，因此授予提交之后不存在可以携带新平台权限登录的窗口（ARCH-057、REL-048）。

需同步的工件：FR-TEN-020、FR-RT-007、FR-IAM-003、FR-OBS-010、observability spec/interfaces（`notification_rules`、`NotificationAdminService`）、runtime interfaces §4（`UpdateShard`、`RegistryCredentialService`）、identity spec/interfaces、tenancy spec/interfaces、AC-TEN-023、AC-OBS-010、AC-IAM-016、AC-RT-028、traceability §6.1。

## 补充（0.3.9）：每个 RPC 恰好一个权限、归档相关权限

上游：用户 2026-10-18 裁决（拆分按字段或作用域取不同权限的 RPC；仓库 AGENTS.md 已写明"Every RPC carries exactly one `(idekube.authz).permission` … split the RPC; handlers never choose a permission"；取消待定归档与立即归档各有独立权限）；评审发现 ARCH-068、PR-045（`reviews/2026-10-18-*-v0.3.8.md`）。本补充只追加；与 0.3.6~0.3.8 补充中"按字段或作用域判定权限"的写法冲突之处以本补充为准。

1. **一个 RPC 一个权限**：每个 RPC 恰好声明一个 `(idekube.authz).permission`，中间件据此判定；不同字段或作用域需要不同权限时拆成不同 RPC，处理器从不选择权限。备选"注解声明式扩展（`field_permissions`/`scope_permissions`）"需要中间件理解 `FieldMask` 与枚举取值、静态检查更复杂，用户选择拆分。
2. **据此拆分的 RPC**（权威清单见 FR-TEN-020 与各 interfaces）：`UpdateUser`（`user.update`：显示名、头像）/ `UpdateUserPrimaryEmail`（`user.email.update`）；`UpdateCluster`（`cluster.manage`）/ `UpdateClusterProviderConfig`（`cluster.trust.manage`）；`UpdateShard`（`cluster.manage`，只含 `providerHints`）/ `UpdateShardEntry`（`cluster.trust.manage`，入口字段与 `gatewayMode`）；`RegistryCredentialService` 按作用域拆为 `…PlatformRegistryCredential…`（`registry.platform.manage`）、`…TeamRegistryCredential…`（`team.update`）、`…MyRegistryCredential…`（`self.manage`）；`ListClusters`（`cluster.read`）/ `ListClusterSummaries`（`catalog.read`）；审计查询与导出、投递记录的 Team 级（`audit.team.read`）/ 平台级（`audit.platform.read`）；通知规则的 IDE 内（`notification.manage`）/ webhook（`notification.webhook.manage`）；环境变量的用户级（`envvar.own.manage`）/ Team 级（`envvar.team.manage`）/ Project 级（`project.update`）。其中前四项为评审列出，其余为本轮按同一规则检索出的同类 RPC。
3. **新增权限**：TEAM 类 `workspace.archive`（`ArchiveWorkspace`）与 `workspace.archive.cancel`（`CancelPendingArchive`），基础角色均为 `own`，`workspace-operator` 不持有；PLATFORM 类 `workspace.archive.retry`（`RetryArchive`）与 `workspace.archive.shard`（`ArchiveShardWorkspaces`），只属于 `platform-admin`，可委派（理由见 traceability §6.1：只把已停止工作空间的数据移入归档快照，恢复路径不变，不改变认证来源、凭据、执行的代码或外发路径）。预定义职能角色的权限集合（OQ-037 已裁决）不变。
4. **残留的双资源判定**：`MoveTeam`（P2）需要源 Team 的 `team.move` 与目标父 Team 的 `team.create_child`。注解只声明 `team.move`；目标父 Team 的检查是同一业务规则对第二个资源的授权（FR-TEN-016），由 tenancy 服务经 `Authorizer` 执行，不是处理器在权限之间选择。该写法是否与 AGENTS.md 的规则一致，交用户确认。

需同步的工件：FR-TEN-003/020、identity/runtime/observability/workspace/storage interfaces、traceability §6.1、AC-TEN-023 (1)(5)(7)(8)、AC-OBS-010、AC-WS-027/029。

## 补充（0.4.0）：恰好一个授权声明、工作空间设置权限、两步转移与退役权限

上游：用户 2026-10-19 裁决 1（工作空间设置权限）、2（退役权限）、5（授权声明）、6（`MoveTeam` 拆分）、9（DQ-19）、10（OQ-064）；评审发现 PR-052、REL-066、ARCH-076、PR-054、REL-070，以及架构评审任务 5 的 (a)(b)（`reviews/2026-10-19-*-v0.3.9.md`）。本补充只追加；与 0.3.9 补充第 4 条冲突之处以本补充为准，0.3.9 补充正文不改写。

1. **每个 RPC 恰好一个授权声明**（用户裁决 5；取代 0.3.9 补充第 1 条中"恰好一个权限"作为唯一形式的表述）：两种声明形式互斥。
   - 面向用户主体的 RPC：在 RPC 上声明恰好一个 `(idekube.authz).permission`（规则同 0.3.9 补充第 1 条）。
   - 以服务身份调用的服务：在 **service 级**声明恰好一个 `(idekube.authz).principal`，取值 ∈ {`GATEWAY`, `AGENT`, `AGENT_REGISTRATION`, `INSTANCE`}；中间件只接受该类主体，并把请求限定在凭据的 `subjectRef`（本 Shard 或本实例）范围内（INV-IAM-006）。同一 service 不得混用两种主体：`RuntimeAgentService` 因此拆为 `AgentRegistrationService.Register`（`AGENT_REGISTRATION`）与 `RuntimeAgentService.Connect`（`AGENT`）；`GatewayService` 为 `GATEWAY`；`SupervisorService` 为 `INSTANCE`（Agent 进程的中间件以 `VerifyInstancePeer` 为准）；`TunnelService` 为 `AGENT`（Gateway 进程的中间件执行；隧道凭据的形式待 Gateway 重审，此声明为 [Assumption，OQ-054 第 3 项]）。
   - 两种声明都没有，或同时出现，都是失败：生成代码或 CI 拒绝（默认拒绝的机检形式）；插件 gRPC 接口（`idekube.plugin.*`）不属于本规则，以插件传输层鉴权。
   - **处理器从不选择权限**。PRD 中已声明的固定领域授权规则——授予上界（`GRANT_EXCEEDS_GRANTOR`）、目标规则（`TARGET_PRIVILEGE_EXCEEDS_ACTOR`）、工作空间访问范围（tenancy `WorkspaceAccessScope`，由 `AuthorizeWorkspaceAccess`、`ExchangeToken`、`LookupSSHKey` 等服务身份 RPC 代表用户判定时调用）、第二资源与接收者检查（如所有权转移的接收者必须是本次转移的接收人、管理员归档只有 platform-admin 可取消）——在拥有该规则的领域服务内执行，不是处理器在权限之间选择。
   - 常设检查（traceability §6）按此口径统计：RPC 级 `perm:` 只计 RPC 定义行（或紧随的续行注释）中的声明，service 注释中的 `perm:` 不计入；服务身份的服务以 service 级 `principal` 计；枚举口径（纳入与排除的 service 名单）与计数写入检查结果（ARCH-076）。
2. **工作空间设置的独立权限**（用户裁决 1，PR-052、REL-066）：新增 TEAM 类 `workspace.settings.update`（`UpdateWorkspaceSettings`：class、IDE、`envOverrides`），基础角色默认 owner ✓、admin ✓、member `own`、auditor ✗；`workspace-operator`、`platform-workspace-operator` 及其他运维与职能角色**不持有**，并列入两者的"明确不含"。`workspace.update` 回到 0.3.6 补充 §B 的范围（`name`、`description`、`pinned`）。非 owner 写入的 `envOverrides` 受受限名单约束，owner 本人写入不受限（与用户级变量同一信任级别）。`pinned`：只有 owner 本人把它置为 true 才取消原因为 `StoppedTimeout` 的待定归档；其他持有 `workspace.update` 者固定只阻止此后的停止超时归档。这是 0.3.6 拆出 `workspace.port.update` 同一规则的再次应用：运维职能角色"不进入内容"（UC-025），而 `envOverrides` 会进入目标工作空间的进程环境。
3. **两步转移**（用户裁决 6，取代 0.3.9 补充第 4 条与 OQ-065 的默认写法）：需要两侧同意的操作拆为发送与接收两个 RPC，每个 RPC 恰好一个权限、各在自己的资源上判定：
   - Team 移动：`SendTeam`（`team.move.send`，资源为被移动的 Team；基础角色 owner ✓）、`ReceiveTeam`（`team.move.receive`，资源为目标父 Team；owner ✓、admin ✓），另有 `CancelTeamMove`（`team.move.send`）、`DeclineTeamMove` 与 `ListIncomingTeamMoves`（`team.move.receive`）；`team.move` 删除（已删除（0.4.0），字符串不复用）。待接收移动有有效期、可取消或拒绝，接收时在树锁协议下重新校验（tenancy spec §5.10，SM-TeamMove）。
   - 工作空间所有权转移（FR-WS-013）采用同一模式：`SendWorkspace`（`workspace.transfer.send`；owner ✓、admin ✓、member `own`）、`ReceiveWorkspace`（`workspace.transfer.receive`；owner ✓、admin ✓、member ✓；调用者必须是该转移的接收人——固定领域规则）、`CancelWorkspaceTransfer`、`DeclineWorkspaceTransfer`、`ListMyWorkspaceTransfers`（`self.manage`）。接收要求工作空间已停止并清空 `envOverrides`，同一事务写 `WORKSPACE` 撤销条目（workspace spec §5.8，SM-WorkspaceTransfer）。
   - 两类转移的四个新权限均为 TEAM 类、可委派，职能角色不持有。
4. **退役相关权限**（用户裁决 2、9，DQ-19）：`workspace.archive.retry` 与 `workspace.archive.shard` 加入 `platform-workspace-operator`（理由同 0.3.9 补充第 3 条；该角色本来就是跨 Team 的工作空间运维，已持有对所有 Team 的 `workspace.stop`，与"先停止再归档"的退役流程配套）；`ArchiveShardWorkspaces` 的 `stop_running` 与对保留卷的 `FAILED` 的归档在同一权限下（同一 RPC，不按字段取权限）。新增 PLATFORM 类 `workspace.purge.shard`（`PurgeShardDeletedWorkspaces`：提前清除 `DRAINING` Shard 上保留期内仍持卷的 `DELETED` 工作空间），只属于 `platform-admin`，可委派（只删除 owner 已删除的数据，需显式确认与告警级审计；不改变认证来源、凭据、执行的代码或外发路径），不加入任何预定义职能角色。`ListShardWorkspaces` 复用 `cluster.read`。管理员发起的归档意图（`AdminRequested`/`AdminRetry`）不可被 owner 取消，只有 platform-admin 可取消（固定领域规则）。`drain`/`decommission` 仍归 `cluster.manage`，职能角色不能自行发起退役。
5. **IdP 的 `emailVerifiedPolicy`**（用户裁决 10，OQ-064）：属于 IdP 配置，只能经 `idp.manage` 写入，因此随 `idp.manage` 归信任锚、不可委派（它决定哪些邮箱能参与自动关联与收件，即认证来源的一部分）。
6. **基础角色矩阵的增量**（FR-TEN-003 为权威）：`workspace.settings.update`（✓/✓/own/—）、`workspace.transfer.send`（✓/✓/own/—）、`workspace.transfer.receive`（✓/✓/✓/—）、`team.move.send`（✓/—/—/—）、`team.move.receive`（✓/✓/—/—）；删除 `team.move`。

**备选**：
- 服务身份 RPC 不声明（现状）：中间件只能默认拒绝或交给处理器自行鉴权，违背"授权声明式"；否决。
- 注解扩展为资源-权限对列表以表达双资源授权（架构评审方案 B）：为少数 P2 RPC 扩展中间件与生成器；用户选择两步拆分；否决。
- `envOverrides` 单独拆成一个 RPC（REL-066 方案）：与 class、IDE 同为"停止时的工作空间设置"，用户选择整个 `UpdateWorkspaceSettings` 改用独立权限；按裁决执行。

需同步的工件：FR-TEN-003/016/020/022、FR-WS-006/013/014/024、FR-IAM-015、FR-RT-015、ADR-0008（补充 0.4.0）、全部 interfaces 的授权声明、tenancy spec §5.10、workspace spec §5.7/§5.8、domain-model、state-machines（SM-TeamMove、SM-WorkspaceTransfer）、AC-TEN-016/023、AC-WS-027/030、traceability §6/§6.1。

## 补充（0.5.0）：模板管理权限归信任锚

上游：所有者 issue #3（2026-10-16），[ADR-0025](ADR-0025-template-and-workspace-class-composition.md) 决策 7。本补充只追加。

- 新增 PLATFORM 类权限 `template.manage`（创建模板、发布与撤回模板版本、弃用与删除），**不可委派，属信任锚类**：修改模板等于在使用它的全部工作空间中运行任意代码，理由与 `cluster.trust.manage` 覆盖 supervisor 镜像相同（补充 0.3.6 §A）。它只属于 `platform-admin`，不得出现在自定义角色中，也不得经 IdP 映射获得（INV-TEN-016 (d)）。
- `catalog.read`（IMPLICIT）增加 `ListTemplates`、`GetTemplate`、`ListTemplateVersions`。
- Team 设置中的 `defaultTemplateId`/`allowedTemplateIds` 随 `team.update`，Project 的模板覆盖随 `project.update`：它们只能在平台已发布的模板中选择，不改变任何模板的内容（traceability §6.1 的逐字段审查已同步）。

## 补充（0.6.0）：`principal` 按凭据种类区分

0.4.0 补充第 1 条规定每个 RPC 恰好一个授权声明；0.5.0 之后同一个 `AGENT` 取值对应了三种签发者与校验点不同的凭据（ARCH-094）。决策：`principal` 的每个取值对应**唯一一种凭据与校验方**，生成的拦截器据此选择校验逻辑：

| 取值 | 凭据 | 校验方 | 适用的服务 |
|---|---|---|---|
| `GATEWAY` | 按 Shard 签发的 Gateway 服务凭据 | server | `GatewayService` |
| `AGENT` | Agent 长期凭据 | controller | `RuntimeAgentService` |
| `AGENT_REGISTRATION` | 一次性注册令牌 | controller | `AgentRegistrationService` |
| `AGENT_TUNNEL`（0.6.0） | 控制面签发的短期隧道 token | Gateway 认证插件 | `TunnelService` |
| `SHARD_AGENT`（0.6.0） | Shard CA 签发的 Agent 证书（mTLS 客户端证书） | Supervisor | `SupervisorService`、`SnapshotHelperService` |
| `WORKLOAD`（0.6.0） | Provider 特定的工作负载证据（K8s：投射 ServiceAccount token） | Agent（经 `RuntimeProvider.VerifyWorkloadAttestation`） | `WorkloadIdentityService` |
| `GATEWAY_UPSTREAM`（0.6.0） | 实例作用域的上游访问令牌 | Supervisor | Supervisor 工作空间入口的控制端点（`/_idk/v1/revocations` 等，ADR-0029） |

`INSTANCE`（0.4.0）删除：0.5.0 起 Supervisor 不再以实例身份调用任何服务。规则：新增服务身份时先在本表增加取值，不得复用已有取值表达不同的凭据。

## 补充（0.6.1）：随 tunnel 模式删除的 principal 与入口字段

- 补充 0.6.0 的 principal 表删除 `AGENT_TUNNEL` 一行与 `TunnelService`（ADR-0031）；当前 principal 集合为 `GATEWAY`、`AGENT`、`AGENT_REGISTRATION`、`SHARD_AGENT`、`WORKLOAD`、`GATEWAY_UPSTREAM`。
- 补充 0.3.7 第 1 条：`cluster.trust.manage` 覆盖的 Shard 入口字段为 `routingMode`、`workspaceDomain`、`pathHost`（`sshHost`/`sshPort` 已于 0.5.0 删除，`tunnelHost` 与 `gatewayMode` 于 0.6.1 删除）；理由不变。

## 补充（0.6.3）：Gateway 改经 Agent 后的 principal

| principal | 凭据 | 校验方 | 使用者 |
|---|---|---|---|
| `GATEWAY` | Shard CA 签发的 Gateway 证书（mTLS 客户端证书，SAN `…/shard/<shardId>/gateway`） | Agent 中继监听器（`:22991`）与 Supervisor 工作空间入口（`:22998`），传输层校验 | Gateway → Agent 中继；Gateway → Supervisor 入口 |
| `AGENT` | Agent 长期凭据（`subjectRef = shardId`） | server | `RuntimeAgentService`、**`GatewayService`**（Agent leader 代 Gateway 调用，INV-IAM-006 在该凭据上执行） |

`GATEWAY_UPSTREAM` 删除。当前 principal 集合为 `GATEWAY`、`AGENT`、`AGENT_REGISTRATION`、`SHARD_AGENT`、`WORKLOAD`（ADR-0035 决策 2）。

## 补充（0.6.4）：`emailVerifiedPolicy` 为运行时动态配置项

所有者 2026-10-18："emailVerifiedPolicy是动态配置项目可以被管理员运行时更改"。补充 0.4.0 第 5 条的权限归属不变（`idp.manage`，信任锚、不可委派）；新增：该策略存于数据库，platform-admin 经 `UpdateIdentityProvider` 在运行时修改，不需重启，记审计 `idp.updated`（含新旧值）。生效规则取最简一致者——外部 IdP 的 Identity 保存最近一次登录或同步返回的声明 `emailVerifiedClaim`，`emailVerified` 在读取时按当前策略派生，修改提交即对全部已有用户生效。备选"修改后下一次登录或同步时重算"（0.4.0 的写法）被放弃：它让同一策略下的用户在一段不定时间内处于新旧两种状态，且放宽或收紧都无法立刻作用于邮件收件与自动关联。

## 补充（0.6.6）：邮箱已验证状态的判定优先级、管理员信任设置与备用邮箱预留（所有者 2026-10-18 裁决，PR-080 定论）

所有者原话："在目前的roadmap覆盖的范围内，邮箱都从OIDC同步，管理员可以更改全局配置叫是否信任OIDC，也可以给没有同步到邮箱的用户手动设置邮箱并且勾选信任；管理员也可以撤销这种邮箱信任；优先级是先看管理员的设置，再看系统默认全局配置，再看OIDC的设置；OIDC用户不能自己修改邮箱，未来其他的认证源也许可以，用户应该可以在主邮箱的基础上设置备用邮箱，但是备用邮箱必须要经过邮件验证才能用（预留这个机制，不实现）"。本补充取代补充 0.6.4 中"`emailVerifiedPolicy` 属于每个 IdP 的配置"与 FR-IAM-015 (2) 的 local 规则；"运行时可改、即时生效、读取时派生"不变。

1. **三级判定**（`primaryEmailVerified`，自上而下，第一个给出结论的一级生效）：
   - (a) **管理员设置** `User.primaryEmailTrust ∈ {UNSET（默认）, TRUSTED, UNTRUSTED}`：`TRUSTED` → 已验证；`UNTRUSTED` → 未验证；`UNSET` → 看 (b)。
   - (b) **全局配置** `emailVerifiedPolicy`（平台唯一一项，"是否信任 OIDC"，存于 DB 的运行时配置 `IdentitySettings`）：`ALWAYS_VERIFIED`（信任外部 IdP 的邮箱）→ 已验证；`NEVER_VERIFIED`（不信任）→ 未验证；`FOLLOW_IDP_CLAIM`（默认）→ 看 (c)。
   - (c) **IdP 的声明** `emailVerifiedClaim`：`TRUE` → 已验证；`FALSE` → 未验证；`ABSENT`（未返回或该源没有此概念，如 LDAP、SAML）→ 已验证（沿用 0.4.0 默认 `EXPLICIT_FALSE_UNVERIFIED` 的行为）。
   - (b)(c) 作用于 Identity：外部 Identity 的 `emailVerified` 由 (b)(c) 派生；`primaryEmailTrust = UNSET` 时，`primaryEmailVerified` = `primaryEmail` 等于该用户某个 `ACTIVE` 且 `emailVerified = true` 的外部 Identity 的邮箱。
2. **一个概念一个名字**：保留名称 `emailVerifiedPolicy`，由每个 IdP 的字段改为平台全局的唯一一项（不再有按 IdP 的覆盖）；取值改为 `FOLLOW_IDP_CLAIM`（默认，等价于原 `EXPLICIT_FALSE_UNVERIFIED`）/ `ALWAYS_VERIFIED` / `NEVER_VERIFIED`；原 `REQUIRE_VERIFIED_CLAIM` 删除（需要更严格时用 `NEVER_VERIFIED` 加按用户的 `TRUSTED`）。写入经 `IdentityProviderAdminService.UpdateIdentitySettings`（`idp.manage`，信任锚、不可委派），审计 `identity.settings.updated`（含新旧值），提交即生效。
3. **管理员设置**：`UpdateUserPrimaryEmail{user_id, primary_email?, primary_email_trust}`（`user.email.update`，仅 platform-admin）可 (i) 为没有同步到邮箱的用户手动设置邮箱并勾选信任（`TRUSTED`）；(ii) 撤销信任（`UNTRUSTED`，或 `UNSET` 回到 (b)(c)）。信任绑定到地址：`primaryEmail` 改变时，若请求未同时给出 `primary_email_trust`，信任重置为 `UNSET`。审计 `user.primary_email.updated`（含新旧地址与新旧信任）。设为 `TRUSTED` 的邮箱可作为邮件收件地址与 `linkByEmail` 自动关联的目标（FR-IAM-003 的其余条件不变）。
4. **local 账号与 bootstrap admin（取最简一致）**：local Identity 没有 IdP 声明，(b)(c) 不适用于它，local Identity 的 `emailVerified` 恒为 `false`；它的邮箱是否可信只由 (a) 决定。platform-admin 创建 local 账号时同时设置 `primaryEmail` 与 `primaryEmailTrust`（控制台"信任此邮箱"复选框默认勾选，即 `TRUSTED`）；部署配置写入的 bootstrap admin 为 `TRUSTED`；自助注册（`allowSignup` 显式开启时）为 `UNSET`，因此未验证。这样只有一条规则：local 邮箱的信任全部来自管理员的显式设置。
5. **用户不能修改邮箱**：外部 IdP（OIDC 等）用户与 local 用户都没有自助修改 `primaryEmail` 的入口；未来其他身份源是否允许，另立 ADR。
6. **备用邮箱（预留，不实现）**：数据模型预留 `User.backupEmails[]`（每项 `{address, verifiedAt?}`），只有经平台发送的验证邮件确认后（`verifiedAt` 非空）才可用于通知；不参与自动关联。MS-01~MS-03 不实现，不定义 RPC，不建表；实现时另立 ADR（含验证流程，与 OQ-083"未来可能提供"一致）。
7. 备选（未采用）：保留按 IdP 的 `emailVerifiedPolicy` 再加全局默认——两处同名配置违反"一个概念一个名字"，且所有者原话为全局配置；以 `UpdateUser` 承载信任设置——违反"每个 RPC 一个权限"（`user.email.update` 不可委派）。
8. 同步：FR-IAM-003/015、FR-ADM-006、UC-002、domain-model（User、Identity、IdentityProvider）、identity spec/interfaces、AC-IAM-018、AC-ADM-006、traceability、README §7。

## 补充（0.6.7）：管理员创建 local 账号（所有者 2026-10-18 批准补齐缺口）

背景：补充 0.6.6 第 4 条写明"platform-admin 创建 local 账号时同时设置 `primaryEmail` 与 `primaryEmailTrust`"，但 `UserAdminService` 没有创建用户的 RPC，权限目录也没有对应权限（0.6.6 作者自查发现的缺口）。本补充只补齐入口，不改变补充 0.6.6 的判定规则。

1. **RPC 与权限**：`UserAdminService.CreateLocalUser{username, primary_email, primary_email_trust, display_name?}`，声明权限 `user.create`（PLATFORM 类，只由 platform-admin 持有，**不可委派**，属接管类：它能写入受信邮箱，使新账号成为 `linkByEmail` 自动关联的目标，与 `user.email.update` 同类，OQ-038）。`primary_email_trust` 未给出（`UNSPECIFIED`）时按 `UNSET` 处理；控制台"信任此邮箱"复选框默认勾选并显式发送 `TRUSTED`（所有者 2026-10-18）。
2. **前置与冲突**：`identity.local.enabled=false` → `FAILED_PRECONDITION/IAM_LOCAL_PROVIDER_DISABLED`；`username` 已存在 → `ALREADY_EXISTS/IAM_USERNAME_TAKEN`；`primaryEmail`（不区分大小写）已被其他 User 使用 → `ALREADY_EXISTS/IAM_PRIMARY_EMAIL_TAKEN`（与 `users` 表的两个唯一约束一致）。
3. **同一事务**：写 `users`（`primary_email_trust` 按请求）、local Identity（`email = primaryEmail`，`emailVerified` 恒为 false，补充 0.6.6 第 4 条）、`local_credentials`（`password_hash` 为空）、经 `PersonalTeamProvisioner` 创建个人 Team、outbox `iam.user.created`、审计 `user.created`（`details.method = ADMIN_LOCAL`、`primaryEmailTrust`）。
4. **初始密码与首次登录（取最简一致）**：不接受管理员给出的初始密码，也不引入"首次登录强制改密"状态。响应返回一次性设置密码链接，与 `ResetLocalPassword` 同一机制（单次有效，有效期 `identity.local.passwordLinkTTL`，二者共用）；`password_hash` 为空的账号不能以密码登录（返回与错误密码相同的 `IAM_INVALID_CREDENTIALS`，不暴露账号状态）；用户经链接按 `passwordPolicy` 设置密码后即可登录。链接过期或丢失时管理员调用 `ResetLocalPassword` 重新生成；重试 `CreateLocalUser` 得到 `IAM_USERNAME_TAKEN`，不会产生第二个账号。
5. 备选（未采用）：(a) 管理员设置初始密码并标记首次登录必须修改——需要新增账号状态与登录分支，且管理员知道用户的密码；(b) 由 `UpdateUser` 或通用 `CreateUser` 承载——前者违反"每个 RPC 一个权限"，后者在 MS-01~MS-03 只有 local 一种可由管理员创建的身份源，名称应表达这一点。
6. 同步：FR-IAM-006、FR-ADM-006、FR-TEN-020 权限表与 `platform-user-admin` 不含项、domain-model（User）、identity spec/interfaces、AC-IAM-020、T-IAM-08、traceability（FR-IAM-006 行、§5.19、§6.F）。

## 补充（0.7.1）：授权声明的注解写法

上游：所有者 2026-10-31 裁决（变更请求 A7）。本补充只追加，只更正写法，不改变决策。

- 补充 0.4.0 第 1 条与此后补充中 service 级声明写作 `(idekube.authz).principal`；protobuf 不允许两个扩展同名 `idekube.authz`，实际写法为 `option (idekube.service_authz).principal = <PRINCIPAL>;`（扩展号 51103）。方法级仍为 `(idekube.authz).permission`（51101），审计动作为 `(idekube.audit_action)`（51102），定义见 `proto/idekube/annotations.proto` 与 ADR-0008 补充 0.7.1 第 8 条。
- 当前 principal 集合为 `GATEWAY`、`AGENT`、`AGENT_REGISTRATION`、`SHARD_AGENT`、`WORKLOAD`（补充 0.6.3）；补充 0.4.0 第 1 条中的 `INSTANCE` 与补充 0.6.0 表中的 `GATEWAY_UPSTREAM` 均已删除。

## 补充（0.7.2）：资源的 Team 从存储解析、PAT scope 显式表示不受限、服务身份的 subject 作用域改为声明式

上游：MS-00 代码审查与所有者 2026-10-31 批准的修复计划（变更请求 0.7.2 B3、C）。本补充只追加：第 1、2、2a 条为所有者已批准的修复（中间件的实现规则，修复任务 F2 已实现，不改变决策），第 3 条为作者补的设计（proposed，OQ-098，第一个 Agent RPC（T-RT-03）与 T-NET-01 之前裁决并实现）。

1. **资源的 Team 只能从存储解析**（所有者已批准的修复）：中间件授权所用的资源 Team（`Resource.TeamID`，同时写入审计事件）只有创建类与列表类 RPC（请求中没有已有资源的 ID）可以取客户端提供的 `team_id`；操作已有资源的 RPC 必须经资源解析器从存储的数据解析其 Team。实现只提供两种解析器，在注册时检查请求字段：`apiserver.StoredResource(type, idField, lookup)`——请求中只取资源 ID，Team、owner 与名称都由 `lookup` 从存储查出；`apiserver.TeamResource(type, teamIDField)`——只用于创建与列表类 RPC，只取 Team。0.3.x 起的 `FieldResource`（同时从请求取 ID 与 Team）已删除。否则 Team X 的 admin 可以发送 `example_id=<Team Y 的资源>, team_id=X`，按 X 授权、对 Y 的资源生效，审计也归到错误的 Team。决策 3 的判定算法不变。
2. **PAT scope 显式表示"不受限"**（所有者已批准的修复）：主体的 scope 为空集（nil）不再表示不受限。`iam.Principal.Unrestricted` 只对会话为 true；其余凭据只有 `Scopes` 中的权限，`Scopes` 为空即没有任何权限，IMPLICIT 权限也不例外，中间件拒绝（`PERMISSION_DENIED/IAM_SCOPE_INSUFFICIENT`）；同时设置 `Unrestricted` 与非空 `Scopes` 的 Principal 被视为解析器缺陷。否则一个漏设 scope 的 PAT 解析器会授予用户的全部权限。
2a. **服务凭据的种类**（所有者已批准的修复；细化补充 0.6.0 的 principal 表）：`iam.Principal.Kind`（取值即 `idekube.Principal`）由主体解析器设置，用户主体为空；中间件要求它等于 service 声明的 `(idekube.service_authz).principal`，否则 `PERMISSION_DENIED`。补充 0.6.0"每个取值对应唯一一种凭据与校验方"因此在运行时强制：一个同时服务 `AGENT` 与 `AGENT_REGISTRATION` 的解析器也不能让注册令牌调用 `AGENT` 的服务。
3. **服务身份的 subject 作用域改为声明式**（0.7.2 proposed；0.7.3 decided，OQ-098）：
   - **问题**：补充 0.4.0 第 1 条规定中间件"把请求限定在凭据的 `subjectRef` 范围内"（INV-IAM-006）。MS-00 的实现只在处理器自己调用 `apiserver.RequireSubject` 时生效，漏写一次，Shard A 的 Agent 凭据就能操作 Shard B 的数据。修复任务 F2 加了运行时兜底（已实现）：服务身份 RPC 的处理器必须成功调用 `RequireSubject`，或显式调用 `apiserver.SubjectNotRequired(ctx)` 声明不需要；否则写 RPC 在提交前以 `INTERNAL` 失败并回滚，读 RPC 与流的每次 `Send` 都被拒绝。兜底只在运行时、只在走到该路径时发现遗漏，而且 `SubjectNotRequired` 本身也可能被误用。
   - **决策**：在 `proto/idekube/annotations.proto` 新增字段选项 `SubjectKind subject = 51106;`（写作 `[(idekube.subject) = WORKSPACE]`），`enum SubjectKind { SUBJECT_KIND_UNSPECIFIED = 0; SHARD = 1; WORKSPACE = 2; INSTANCE = 3; VOLUME = 4; }`（取值名与包 `idekube` 中已有的 `Principal` 取值不重名，OQ-089 的教训）。
     - 标注：服务身份的 service 的请求消息（及流式方法的每条客户端消息）中，凡是指向某个 Shard 内对象的字段都标注其种类：`shard_id` 为 `SHARD`，工作空间 ID 为 `WORKSPACE`，实例 ID 为 `INSTANCE`，卷 ID 为 `VOLUME`；任意深度、`repeated` 与嵌套消息中的字段同样标注（如 `ReportActivityRequest.items[].workspace_id`）。
     - 检查：中间件在调用处理器之前（流式方法在每条客户端消息交给处理器之前）遍历请求中全部带标注的字段，经组装层按种类注册的解析器得到每个值所属的 Shard，要求全部等于凭据的 `subjectRef`；任一不符或对象不存在 → `PERMISSION_DENIED/SHARD_MISMATCH`（不区分"不存在"与"属于其他 Shard"，不提供跨 Shard 的存在性探测），并记 DENIED 审计。没有带标注字段的请求只作用于凭据自身的 Shard：处理器经 `apiserver.SubjectFrom(ctx)` 取得 `subjectRef`，没有其他途径指定 Shard。
     - 注册时强制：服务身份的 service 注册时，(a) 其请求消息中名为 `shard_id`、`workspace_id`、`instance_id`、`volume_id` 或以它们结尾的字符串字段都必须带 `(idekube.subject)`；(b) 消息中用到的每个种类都已注册解析器。任一不满足，注册失败（与"恰好一个授权声明"同样在启动与 CI 中失败）。同一检查以常设检查运行于 04 层 proto 块（traceability §6）。无法静态标注的字段（种类随另一个字段变化，如 `ReportAuditEventsRequest.events[].resource` 的类型与 ID）由处理器检查，并逐项列入常设检查的例外清单（今天只有这一项）。
     - `apiserver.RequireSubject`、`apiserver.SubjectNotRequired` 与运行时兜底随本机制删除；处理器内不再有作用域检查。输出侧的作用域（如 `WatchRoutes` 只返回本 Shard 的路由）仍由处理器以 `SubjectFrom(ctx)` 参数化查询，由 INV-IAM-006 的验收测试覆盖。
   - **备选**：(a) 每个方法注册时必须提供 Go 的 subject 解析函数：同样能在注册时强制"有解析器"，但解析逻辑不在 proto 中可见，评审与常设检查无法从接口文档判断哪个字段被检查；(b) 保留处理器调用 `RequireSubject` 加运行时兜底：遗漏只在运行时、只在该路径被执行时暴露。
   - 适用范围：控制面的 `AGENT` 与 `AGENT_REGISTRATION`（`subjectRef = shardId`）。Agent 进程内的 `WORKLOAD` 与 Supervisor 内的 `SHARD_AGENT` 服务在其宿主实现时采用同一注解，解析器按各自凭据的 `subjectRef` 定义。

需同步的工件：architecture §9 认证与授权行、identity spec（PAT scope）、tenancy spec（资源解析）、gateway 与 runtime interfaces 的请求字段标注（T-NET-01、T-RT-01 写入 proto 时添加）、AC-TEN-025、implementation-plan T-BASE-15a、traceability §6、README §5（OQ-098）。

## 补充（0.7.3）：声明式 subject 作用域 decided（OQ-098，所有者 2026-10-31 批准）

上游：所有者 2026-10-31 裁决。本补充只追加。

1. 补充 0.7.2 第 3 条按原文接受，由 proposed 改为 decided；T-BASE-15a 实现后删除 `RequireSubject`、`SubjectNotRequired` 与运行时兜底。
2. **附加实现要求**：subject 解析器对一条消息（一元请求，或流式方法的一条客户端消息）中同一种类（`SubjectKind`）的全部值批量查询——每条消息每个种类一次查询，不得逐字段查库。理由：Agent 流上的心跳与状态上报频繁，一条消息可能带几十个 ID。组装层按种类注册的解析器因此以该种类的一组 ID 为输入。

需同步的工件：identity spec §5、architecture §9、AC-TEN-025、implementation-plan T-BASE-15a、README §5（OQ-098）。
