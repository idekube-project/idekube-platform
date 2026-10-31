# 子系统规格：租户、团队、RBAC 与配额（tenancy）

| 项目 | 值 |
|---|---|
| 标题 | tenancy 子系统规格 |
| 状态 | Review |
| 版本 | 0.7.2 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [FR-TEN-*](../../01-requirements/functional-requirements.md#ten-租户与团队), [ADR-0003](../../03-architecture/adr/ADR-0003-multi-tenancy-isolation-model.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0010](../../03-architecture/adr/ADR-0010-team-hierarchy.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md), [invariants INV-TEN-*](../../02-domain/invariants.md), [state-machines SM-Team](../../02-domain/state-machines.md), [domain-model §7.1](../../02-domain/domain-model.md) |

> 0.7.2 变更（所有者 2026-10-31 裁决）：§5.9 的调用方删除 `AuthorizeWorkspaceAccess`（OQ-088 选项 B）；授权中间件的资源 Team 只对创建与列表类 RPC 取自请求，操作已有资源的 RPC 从存储解析（所有者已批准的修复，ADR-0017 补充 0.7.2 第 1 条）。
> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准；tenancy 各 reason 的 code 见其对照表，其中 `PERSONAL_TEAM_NO_CHILDREN` 由 403 改为 `FAILED_PRECONDITION`，proposed，OQ-095）。
> 0.7.0 变更（ADR-0037，身份按 realm 隔离）：RoleBinding Service 授予平台角色时不再调用 iam 的 `IdentityLinkGuard`；删除 `PlatformRoleReader` 的实现；MappingSyncer 增加 `RemoveProviderMappings`（跨 realm 迁移）；判定时 `IDP_MAPPING` 平台绑定的剔除集合增加 `user.realm.migrate`，平台映射写入校验对内置 `platform-user-admin` 例外；Team、成员身份、角色绑定与配额仍为平台级，成员可来自任意 realm。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：Quota Service 与 Settings Service 共用 ADR-0034 补充 0.6.6 的继承模型。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：Quota Service 有效配额按上限逐级钳制（ARCH-111、PR-081）。
> 0.6.0 变更：设置校验经 `CatalogReader`（取代 `ClassCatalogReader`，含模板状态与参数，ARCH-086）；Team 默认模板改为模板引用；修改模板设置时经 `WorkspaceImpactReader.TemplateImpact` 返回影响并要求确认。
> 0.5.0 变更（所有者 issue #3）：TeamSettings 增加 `defaultTemplateId`、`allowedTemplateIds`（ADR-0025，FR-TEN-008/019）；PLATFORM 类权限目录增加不可委派的 `template.manage`（ADR-0017 补充 0.5.0）。
> 0.2.0 变更：依据 OQ-003 裁决加入 Team 树（嵌套）、角色继承、配额分层、设置继承、归档级联。
> 0.3.0 变更：OQ-025/026/027 默认假设经用户确认；依 OQ-011 裁决细化 IdP 映射成员身份规则（`sourceProviderId`、只读、MANUAL 优先、不可映射 owner，INV-TEN-014）；依 OQ-010 删除 `allowPublicPorts`；依 OQ-012 `inactivityTimeout` 平台默认改为 2 h。
> 0.3.3 变更：依 ADR-0017（权限模型 v2）——Membership 只记录基础角色；新增 RoleBinding（附加角色与平台角色绑定，取代 `platform_role_bindings`）；角色目录（内置 + 平台目录中的自定义角色，`scope`）；判定改为有效基础角色 + 权限并集（§5.1）；新增授予上界（§5.5）、角色目录变更失效（§5.6）、最后一个平台管理员守卫（§5.7）；组映射同步扩展到附加角色与平台角色，映射规则改由调用方传入（§5.4）。
> 0.3.5 变更：宿主进程改用组件名（ADR-0019），内容不变。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：授权相关事件的撤销条目在同一事务中经 iam 的 `RevocationWriter` 同步写入，`tenancy.authz.changed` 只用于授权缓存失效（用户裁决 3，ARCH-073）；Team 移动拆为发送与接收两步（`SendTeam`/`ReceiveTeam`，`team.move.send`/`team.move.receive`，§5.10，用户裁决 6，OQ-065 decided），删除 `team.move`；子树范围由 tenancy 解析后交给 db 的 `SubtreeScope`，配额计数改收 Team ID 列表（ARCH-074）；平台角色授予先锁 `users` 行再写绑定（REL-071 (a)）；Team 设置修改默认 class 时返回对已有工作空间的影响并要求确认（§5.11，PR-055、REL-074）；RPC 按 `<Verb><My|Team|Platform><Noun>` 改名（用户裁决 7，ARCH-078）。
> 0.3.9 变更：实现 iam 的回调接口 `PlatformRoleReader`，授予与自动关联在 `users` 行上串行化（ARCH-067、REL-059）；Team 设置的 class 校验只针对本次改动的字段（PR-044）；补齐 `Permission`、`PermissionSet`、`ClassStatus`、`ReservationKind`、`EffectiveSettings` 定义并删除 0.3.8 残留的 `IsolationCommitments` 片段（ARCH-066）；新权限 `workspace.archive`、`workspace.archive.cancel`、`workspace.archive.retry`、`workspace.archive.shard` 进入权限目录（FR-TEN-003/020）。
> 0.3.8 变更：用户裁决删除 `dedicated-cluster`——删除 `isolationLevel`、`IsolationCommitments`、`SETTING_ISOLATION_CLUSTER_MISMATCH` 与 `ISOLATION_COMMITMENT_VIOLATION`，`boundClusterIds` 只作调度范围，写入时经 `ClusterBindingReader` 校验所列 Cluster 可用（`SETTING_CLUSTER_NOT_AVAILABLE`）；授予平台角色绑定的事务内经 iam 的 `IdentityLinkGuard` 停用经邮箱自动关联的 Identity（ARCH-057、REL-048）；`WorkspaceAccessScope` 由 gateway 模块的 `WorkspaceAccessIssuer` 调用（ARCH-062 (c)）；`QuotaReserver` 改收 `ClassResources`（ARCH-058）。
> 0.3.7 变更：删除 `dedicated-nodes` 及其设置校验，`allowedWorkspaceClassIds` 只在 TeamSettings 中定义（`quotas` 删除同名列），`dedicated-cluster` 在相关绑定变更时重新校验并对外提供 `IsolationCommitments`（PR-032/REL-043）；`WorkspaceAccessScope` 拒绝改为返回 error、取值类型改用 `iam.AccessScope`，签发处理器位于组装层（ADR-0020 补充 0.3.7，ARCH-043）。
> 0.3.6 变更：`TenantScope` 与 Repository 基类改由 `internal/core/db` 提供，配额计数改经 workspace 实现的回调接口 `WorkspaceUsageCounter`，iam 所需的守卫与映射应用以 iam 定义的回调接口实现（ADR-0020，ARCH-020/031）；信任锚类权限不可委派、IdP 映射配置写入纳入授予上界（§5.5，REL-018）；映射同步区分组声明缺失并受移除安全阀约束（§5.4，REL-021）；新增授权相关事件闭集与撤销粒度（§5.8，REL-020）与工作空间访问 scope 判定（§5.9，PR-017）；隔离设置校验（PR-024）。

## 1. 目的

拥有 Team（含树结构）、Membership（基础角色）、Role（角色目录）、RoleBinding（附加角色与平台角色绑定）、Quota、TeamSettings、Invitation；提供授权判定（有效基础角色 + 权限并集，含继承）、授予上界校验与配额预留（含祖先聚合）服务，供所有其他子系统调用。实现 FR-TEN-001 ~ FR-TEN-022。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| Team 生命周期（ACTIVE/ARCHIVED/DELETING/DELETED）与**树结构**（创建子 Team、移动的发送与接收、级联归档、自底向上删除）；子树范围的解析（`TeamTree.SubtreeScope`，0.4.0） | 停止工作空间的具体执行（发事件，由 workspace 子系统响应） |
| 直接成员、邀请、基础角色、附加角色绑定、平台角色绑定、角色目录（内置 + 自定义）；**继承成员视图** | 用户身份（identity） |
| 授权判定 `Authorize(principal, permission, resource)`（有效基础角色 + 附加/平台角色权限并集，含沿树继承，ADR-0017）与授予上界校验 | 各端点选择何种权限（各子系统在 proto 注解声明） |
| 配额定义、有效配额解析（继承）、**原子预留（自身 + 祖先聚合）** | 用量计量（observability 的 Usage Meter）；tenancy 做实时计数 |
| TeamSettings 与**有效设置解析（继承 + 上限约束）** | 设置的消费（如 inactivityTimeout 由 workspace 读取有效值） |
| 使用 `internal/core/db` 提供的 `TenantScope` 与 Repository 基类（0.3.6 起不再由 tenancy 拥有，ADR-0020） | `TenantScope` 类型、Repository 基类与幂等键（`internal/core/db`） |

**宿主进程**：server（API、authz）；controller 中以库形式使用配额/设置读取。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Team Service | CRUD、状态机、slug 校验（`^[a-z0-9]([a-z0-9-]{1,38}[a-z0-9])?$`，全局唯一，保留字 `admin`、`api`、`www`、`u-*` 等） |
| **Team Tree Service** | 创建子 Team（父行锁 → 计算 `path`/`depth` → 校验深度/PERSONAL/父 ACTIVE）；`GetTree`/`ListDescendants`/`ListAncestors`；Team 移动的发送与接收（P2，§5.10：`SendTeam` 登记待接收的移动，`ReceiveTeam` 锁定源与目标祖先链及被移子树根，防环 `target.path NOT LIKE self.path \|\| '%'`，深度重算，配额重校验）；级联归档（按 path 顺序锁定并更新子树）；`SubtreeScope(tx, rootTeamID)`：在调用方事务中 `FOR SHARE` 根行并读取子树 Team ID，返回 `db.SubtreeScope(ids)`，与移动的 `FOR UPDATE` 串行化（0.4.0，ARCH-074） |
| Membership Service | 直接成员增删改（修改基础角色时执行授予上界 §5.5）、`LAST_OWNER` 保护（INV-TEN-002）、`memberRemovalPolicy` 事件、组映射同步（`source=IDP_MAPPING`，规则见 §5.4）；对映射行的 API 写入返回 `MEMBERSHIP_MANAGED_BY_IDP`；`ListMembers(includeInherited)` 合并祖先直接成员并计算有效角色与 `inheritedFromTeamId` |
| Role Registry | 权限目录与内置角色（代码常量：FR-TEN-003 TEAM 矩阵、FR-TEN-020 平台目录（含不可委派标记与 IMPLICIT 类）、FR-TEN-022 职能角色；启动时与 `roles` 表比对，测试比对 FR 表）；基础角色序 `owner(4) > admin(3) > member(2) > auditor(1)`；自定义角色 CRUD（P2：平台目录、`maxCustomRoles`、不可委派权限校验、`ROLE_IN_USE`）；角色目录内存快照 + epoch（§5.6） |
| RoleBinding Service | 附加角色与平台角色绑定的授予/撤销（平台角色的唯一写入口，取代 identity 中的 `GrantPlatformRole` 门面）；（0.7.0 删除 0.3.8~0.4.0 的"授予平台角色时调用 iam 的 `IdentityLinkGuard.DisableAutoLinked`"，ADR-0037）；授予上界（§5.5）；附加角色要求直接成员身份（INV-TEN-015）；映射行只读（`ROLE_BINDING_MANAGED_BY_IDP`）；`LAST_PLATFORM_ADMIN` 守卫（§5.7） |
| Authorizer | ADR-0017 判定算法（§5.1）：有效基础角色 = max(直接, 继承)；有效权限 = 基础角色 ∪ 未阻断的附加角色 ∪ 平台角色中的 TEAM 类权限；PLATFORM 类权限看平台角色并集；缓存 `(userId, teamId) → AccessSnapshot` 60 s；Membership / 附加绑定变更按子树 path 前缀失效，平台绑定变更失效该用户全部条目，角色目录变更清空（§5.6）；组装时注入 `identity.groupMapping.allowPlatformRoles` 的值（决定映射平台绑定是否参与判定） |
| Quota Service | 有效配额（逐字段）：根 = min(自身覆盖 ?? 平台默认, 平台上限)，子 = min(自身覆盖 ?? 父有效, 父有效)；布尔能力项（`allowBackgroundActivity`）按 false < true 取 min，即解析时逐级钳制而不只在写入时校验（0.6.5，ARCH-111/PR-081，FR-TEN-015；0.6.6 与 Settings Service 共用 ADR-0034 补充 0.6.6 的继承模型）；`Reserve`（锁定祖先链 + 自身，校验每级子树聚合）；`ValidateQuotaUpdate`（子 ≤ 父有效） |
| Settings Service | 有效设置按 ADR-0034 补充 0.6.6 的组织层级策略继承模型（0.6.6，与 Quota Service 同一算法）：未设置继承父有效值（根继承平台默认）；上限类字段（`inactivityTimeout`、`maxRunningDuration`）有效值 = min(本级 ?? 父有效, 父有效)、写入校验子 ≤ 父有效；集合类字段（`boundClusterIds`、`clusterSelector`、`allowedWorkspaceClassIds`、`allowedWorkspaceTemplateIds`（0.5.0））有效值 = (本级 ?? 父有效) ∩ 父有效、写入校验子 ⊆ 父；偏好类字段只继承不钳制；`boundClusterIds` 写入时所列 Cluster 须存在、未退役，且其 `boundTeamIds` 为空或包含本 Team 或其祖先（调度范围的写入校验，`SETTING_CLUSTER_NOT_AVAILABLE`；之后 Cluster 侧的修改不回头校验，0.3.8）；`allowedWorkspaceClassIds`/`defaultWorkspaceClassId` 中本次**新写入**的 class 必须存在且非 `DEPRECATED`——校验只针对本次改动的字段与新增的引用，已有的对弃用 class 的引用不阻止修改其他字段（0.3.9，PR-044，FR-ADM-002）；class 与 Cluster 的数据经 workspace/runtime 实现的回调接口 `ClassCatalogReader`/`ClusterBindingReader` 获取。0.3.7 删除 `dedicated-nodes` 的校验（PR-032）；0.3.8 删除 `isolationLevel` 及其校验（用户裁决删除 `dedicated-cluster`） |
| Personal Team Provisioner | 订阅 `iam.user.created` 或由 identity 同事务调用；个人 Team 为根且 `kind=PERSONAL` |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `teams` | id, slug, display_name, kind, status, owner_user_id, **parent_team_id NULL**, **path TEXT NOT NULL**, **depth INT NOT NULL**, archived_at, **archived_reason**, deleted_at | `UNIQUE(slug)`；`FK(parent_team_id) → teams(id)`；`CHECK(depth BETWEEN 0 AND 32)`；`CHECK(kind <> 'PERSONAL' OR parent_team_id IS NULL)`；`INDEX(parent_team_id)`；`INDEX(path text_pattern_ops)`（子树前缀查询） |
| `memberships` | id, team_id, user_id, role（基础角色）, source, **source_provider_id**, invited_by, joined_at | `UNIQUE(team_id, user_id)`；`CHECK(role IN ('owner','admin','member','auditor'))`；仅直接成员（OWN-11）；`CHECK((source='MANUAL' AND source_provider_id IS NULL) OR (source='IDP_MAPPING' AND source_provider_id IS NOT NULL AND role <> 'owner'))`（INV-TEN-014）；`INDEX(source_provider_id, user_id)` |
| `roles` | id, slug, scope (`TEAM`\|`PLATFORM`), permissions jsonb（`[{permission, own}]`）, builtin, rank NULL, description, updated_at | `UNIQUE(slug)`；`CHECK(rank IS NULL OR (builtin AND scope = 'TEAM'))`；内置行由迁移写入、不可经 API 修改 |
| `role_bindings` | id, user_id, role_id, team_id NULL, source, source_provider_id, granted_by, granted_at | `FK(role_id) → roles`；`FK(team_id, user_id) → memberships(team_id, user_id) ON DELETE CASCADE`（`team_id` 为空时不检查，INV-TEN-015）；唯一索引 `(user_id, role_id, COALESCE(team_id, ''), source, COALESCE(source_provider_id, ''))`；`CHECK((source='MANUAL' AND source_provider_id IS NULL) OR (source='IDP_MAPPING' AND source_provider_id IS NOT NULL))`；`INDEX(team_id)`、`INDEX(role_id)`。取代 0.3.x 的 `platform_role_bindings`（不再创建） |
| `role_catalog_epoch` | id（单行）, epoch BIGINT | 角色目录每次变更 +1（§5.6） |
| `quotas` | team_id PK, max_workspaces, max_running_workspaces, max_workspaces_per_user, max_running_per_user, max_cpu_cores, max_memory_gib, max_storage_gib, max_snapshot_storage_gib, max_pinned_workspaces（0.3.7 删除 `allowed_workspace_class_ids`，允许的 class 只在 `team_settings` 中定义，PR-032） | 列可 NULL = 继承父/平台 |
| `team_settings` | team_id PK, default_workspace_class_id, allowed_workspace_class_ids[], default_workspace_template_ref（0.6.0；0.5.0 为 default_workspace_template_id）、allowed_workspace_template_ids[]（0.5.0，ADR-0025）, cluster_selector jsonb, bound_cluster_ids[], inactivity_timeout, max_running_duration, allow_admin_access, workspace_retention_days, archive_after_stopped_days, member_removal_policy, **member_inheritance** (`inherit`\|`none`, 默认 `inherit`) | 列可 NULL = 继承 |
| `invitations` | id, team_id, email, role, token_hash, expires_at, accepted_by_user_id, created_by | `INDEX(team_id)`, `INDEX(lower(email))` |
| `team_moves`（0.4.0，P2，§5.10） | id, team_id, source_parent_team_id, target_parent_team_id, status（`PENDING`\|`ACCEPTED`\|`DECLINED`\|`CANCELLED`\|`EXPIRED`）, status_reason, requested_by, requested_at, expires_at, decided_by, decided_at | `UNIQUE(team_id) WHERE status = 'PENDING'`（每个 Team 至多一个待接收的移动）；`INDEX(target_parent_team_id) WHERE status = 'PENDING'`；SM-TeamMove |
| `platform_policies` | key, value jsonb, updated_by, updated_at | 平台默认与上限（FR-ADM-003） |

## 5. 核心算法

### 5.1 有效基础角色与有效权限（FR-TEN-005/014/021，ADR-0017 决策 3）

```
access(userId, teamId) -> AccessSnapshot:
  team    := load(teamId)                                    // 含 path
  pathIds := split(team.path)                                // root → self
  rows     := SELECT team_id, role FROM memberships WHERE user_id=:u AND team_id = ANY(:pathIds)
  bindings := SELECT id, team_id, role_id, source FROM role_bindings
              WHERE user_id=:u AND (team_id IS NULL OR team_id = ANY(:pathIds))
  blocks   := SELECT team_id FROM team_settings WHERE team_id = ANY(:pathIds) AND member_inheritance='none'
  catalog  := roleCatalog()                                  // 内存快照，§5.6
  blocked(a) := ∃ b ∈ blocks : b ∈ path(a → teamId]          // a 之下（不含 a）直到 teamId（含）
  // 1) 有效基础角色（0.2.0 规则不变）
  base := NONE
  for (tid, role) in rows:
    if tid == teamId or role ∈ {owner, admin} or not blocked(tid): base = max(base, role)
  // 2) 授予来源
  grants := base ≠ NONE ? [{kind: base, role: base, inherited: base 仅来自祖先}] : []
  for b in bindings:
    if b.team_id IS NULL:                                    // 平台角色绑定
      if b.source = IDP_MAPPING and (not allowPlatformRoleMapping or catalog[b.role_id].slug = 'platform-admin'): continue
      grants += {kind: platform, role: b.role_id, source: b.source, bindingId: b.id}
    elif b.team_id == teamId or not blocked(b.team_id):     // 附加角色：继承规则同 member/auditor
      grants += {kind: binding, role: b.role_id, teamId: b.team_id, inherited: b.team_id ≠ teamId, source: b.source, bindingId: b.id}
  // 3) 权限并集
  if ∃ g ∈ grants : g.role = platform-admin (且 g.source = MANUAL): perms := ALL
  else perms := ⋃ items(g.role) for g in grants
       // 平台角色只取其 TEAM 类项；IDP_MAPPING 平台绑定剔除 role.assign / role.manage / user.realm.migrate（0.7.0，ADR-0037 决策 8.3）；同一权限 all 覆盖 own
  return {teamId, baseRole: base, grants, perms}

platformAccess(userId) -> {grants, perms}:                  // PLATFORM 类权限：只看平台角色绑定（同上过滤），取 PLATFORM 类项并集
```

- 单次判定三条 SQL（深度 ≤ `maxTeamDepth`）；角色定义来自内存快照，不入查询。
- `Authorize` 按 ADR-0017 决策 3 使用 `access` / `platformAccess`；`own` 项再校验 `resource.ownerUserId`；`workspace.access.any` 另需 Team 设置 `allowAdminAccess`。
- **`resource` 的来源**（0.7.2，所有者已批准的修复，ADR-0017 补充 0.7.2 第 1 条）：`Authorize` 收到的 `resource.teamId` 与 `resource.ownerUserId` 由中间件的资源解析器给出——操作已有资源的 RPC 用 `StoredResource`（请求中只取资源 ID，Team、owner 与名称从存储查出），只有创建与列表类 RPC 用 `TeamResource`（只取请求中的 Team）；注册时检查。tenancy 不再信任请求中与资源 ID 同时出现的 `team_id`。
- 审计 `details.via` 取命中所需权限的第一个授予来源（顺序：base → 本 Team 绑定 → 祖先绑定（近到远）→ 平台），保证同输入同输出。

### 5.2 配额预留（FR-TEN-015, NFR-ISO-002）

```
Reserve(tx, teamId, userId, kind, res ClassResources):   // 0.3.8：只收资源量值类型（ARCH-058）
  chain := split(team.path)                               // [root, ..., self]，root 优先
  SELECT * FROM teams WHERE id = ANY(chain) ORDER BY depth FOR UPDATE;   // 锁顺序全局一致 → 无死锁
  for T in chain (root → self):
     eff := effectiveQuota(T)                             // T.override ?? parentEff ?? platformDefault（沿链自顶向下已算出）
     usage := counter.CountForReservation(tx, subtreeIDs(T), userId)   // 回调接口 WorkspaceUsageCounter，由 workspace 实现，在同一 tx 中计数（ADR-0020；tenancy 不直接查询 workspaces）；0.4.0（ARCH-074）：传入 tenancy 在已锁定祖先链的同一事务中读出的子树 Team ID 列表，workspace 以 team_id = ANY($1) 计数，不读 teams
     if T == self: 另加 per-user 检查 (owner_user_id = userId)
     for field in affected(kind): if usage[field] + delta > eff[field]:
         RAISE QUOTA_EXCEEDED{field, limit, current, scope: T==self ? 'self' : 'ancestor', teamId: T.id}
  // 调用方在同一事务内 INSERT/UPDATE 资源
```

- 根行成为同一棵树内"新增"操作的串行化点；C-015 规模下可接受；P2 可选物化计数器表（`team_usage_counters`）以减少聚合查询成本。
- 配额下调不触发强制停止（UC-011 假设）；超额期间仅禁止新增（INV-TEN-007/011）。

### 5.3 级联归档（FR-TEN-018）

```
ArchiveTeam(tx, teamId):
  SELECT id FROM teams WHERE path LIKE :path || '%' ORDER BY depth FOR UPDATE;   // 锁整棵子树
  UPDATE teams SET status='ARCHIVED', archived_at=now(), archived_reason=CASE WHEN id=:teamId THEN 'USER' ELSE 'PARENT_ARCHIVED' END WHERE path LIKE :path || '%' AND status='ACTIVE';
  outbox: tenancy.team.status.changed for each（workspace 子系统据此停止工作空间）
Unarchive(teamId): 守卫 parent.status='ACTIVE' 或 parent IS NULL；仅恢复自身（子 Team 需显式恢复 [Assumption]）
Delete(teamId): 守卫 status='ARCHIVED' AND NOT EXISTS(children WHERE status<>'DELETED') ELSE TEAM_HAS_CHILDREN   // 删除不级联（用户确认 OQ-025）
```

### 5.4 IdP 映射成员身份与角色绑定同步（FR-IAM-009，INV-TEN-014，ADR-0013，ADR-0017 决策 7）

```
SyncMappedMemberships(tx, in):        // in = {userId, providerId, groups, groupsPresent, removalAllowed, teamMappings, platformRoleMappings}；映射配置由 identity 传入，tenancy 不读取 identity 的表；实现 iam 定义的回调接口 MappingApplier（ADR-0020）
  mappings := in.teamMappings                                       // role ∈ {admin, member, auditor}；additionalRoles ⊆ TEAM 作用域非基础角色
  desired  := {}                                                   // teamId → role
  for m in mappings where m.group ∈ groups:
     t := team by slug m.teamSlug
     if t 不存在 / t.status ≠ ACTIVE / t.kind = PERSONAL: record skip(reason); continue
     desired[t.id] = max(desired[t.id], m.role)
  current := SELECT team_id, role FROM memberships WHERE user_id=:u AND source='IDP_MAPPING' AND source_provider_id=:p FOR UPDATE
  for (teamId, role) in desired:
     row := memberships(teamId, userId)
     if row 不存在:                  INSERT (source=IDP_MAPPING, source_provider_id=:p, role)
     elif row 属于本 IdP 映射且 role 不同: UPDATE role
     elif row 为 MANUAL 或其他 IdP 映射: record conflict（不修改）
  if not in.groupsPresent or not in.removalAllowed: 跳过下面所有 DELETE（只增与改），record held（0.3.6，INV-TEN-018）
  for (teamId, _) in current - desired:  DELETE（仅本 IdP 的映射行；成员移除策略照常触发，但 DELETE 策略按 STOP 执行）
  每个变化写 outbox：tenancy.membership.changed{source=IDP_MAPPING, providerId}；冲突与跳过写审计 tenancy.mapping.conflict|skipped
  // 0.3.3：附加角色（P2）
  desiredExtra := {(t.id, r) | m ∈ mappings, m.group ∈ groups, t 有效, r ∈ m.additionalRoles}
  for (teamId, r) in desiredExtra where 本事务结束时 memberships(teamId, userId) 不存在: 移出 desiredExtra，record skip(reason=NO_MEMBERSHIP)
  diff 本 IdP 的 IDP_MAPPING 附加绑定行（team_id 非空）与 desiredExtra：INSERT 缺少的、DELETE 多余的   // 已有 MANUAL 同角色绑定不冲突（并集）
  // 0.3.3：平台角色（P2；identity 仅在 identity.groupMapping.allowPlatformRoles = true 时传入非空 platformRoleMappings）
  desiredPlat := {pm.role | pm ∈ in.platformRoleMappings, pm.group ∈ groups}      // 映射配置写入时已拒绝 platform-admin 与含 role.assign/role.manage 的角色
  diff 本 IdP 的 IDP_MAPPING 平台绑定行（team_id 为空）与 desiredPlat：INSERT / DELETE   // flag 关闭 ⇒ desiredPlat = ∅ ⇒ 删除全部
  每个绑定变化写 outbox：tenancy.role_binding.changed{source=IDP_MAPPING, providerId, scope}；平台绑定变化另写告警级审计 role.binding.granted|revoked

RemoveProviderMappings(tx, userId, providerId):   // 0.7.0（ADR-0037 决策 7.4）：跨 realm 迁移在 iam 的事务内调用；不受 removalAllowed 安全阀约束（管理员显式操作）
  DELETE memberships WHERE user_id=:u AND source='IDP_MAPPING' AND source_provider_id=:p   // 成员移除策略照常触发，DELETE 策略按 STOP 执行；随成员身份删除其在该 Team 的附加绑定
  DELETE role_bindings WHERE user_id=:u AND source='IDP_MAPPING' AND source_provider_id=:p
  每个变化写 outbox 与审计（同 SyncMappedMemberships）；授权相关事件的撤销条目经 RevocationWriter 同事务写入（ADR-0017 补充 0.3.6 §C）
```

- 因映射角色不含 `owner`，同步不会移除或降级任何 owner，INV-TEN-002 不受影响。
- 映射行被删除时按目标 Team 的 `memberRemovalPolicy` 处理其工作空间，但 `DELETE` 按 `STOP` 执行（0.3.6，用户要求，REL-021）；`TRANSFER_TO_OWNER` 不变。
- `groupsPresent=false`（IdP 未返回组声明）或 `removalAllowed=false`（identity 判定移除超过安全阀，ADR-0013 补充 0.3.6）时，本次同步不删除任何映射行，只做新增与修改。
- 幂等：重复执行同一输入不产生变化；登录时同步与目录同步可交错执行，最终状态取最后一次提交时 IdP 返回的组。
- 映射 Membership 被删除时，挂在其上的附加角色绑定（无论来源）随复合外键一并删除（INV-TEN-015）。
- 级联删除不单独产生 `tenancy.role_binding.changed`：授权缓存失效与工作空间访问令牌撤销由同一事务的 `tenancy.membership.changed` 覆盖（按子树）；`team.member.removed` 审计事件附带被级联删除的附加角色列表。

### 5.5 授予上界（FR-TEN-009/021，INV-TEN-016）

```
covers(have, item) := have 含 (item.permission, all) 或 (item.own 且 have 含 item.permission 的任一形式)
checkGrant(actor, scope, roles[]):                       // scope = team(teamId) | platform；roles 为本次操作涉及的全部角色（旧值与新值）
  if platformAccess(actor) 含 platform-admin: return ok
  have := scope = team ? access(actor, teamId).perms : platformPermsIncludingTeamClass(actor)
  for r in roles, item in r.permissions:
    if not covers(have, item): raise PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR{permission}
checkTarget(actor, targetUserId):                        // identity 的 user.* 写操作调用
  if platformAccess(actor) 含 platform-admin or actor = target: return ok
  if not platformPermsIncludingTeamClass(target) ⊆ platformPermsIncludingTeamClass(actor): raise PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR
```

| 操作 | 作用域 | 涉及角色 |
|---|---|---|
| `UpdateMemberRole` | team | 旧基础角色与新基础角色（因此 admin 不能授予或移除 owner） |
| `AddMember` / `InviteMember` | team | 新基础角色 |
| `RemoveMember` | team | 被移除者在该 Team 的基础角色与全部附加角色（因此 admin 不能移除 owner，也不能移除持有其不具备权限的附加角色的成员） |
| `GrantTeamRole` / `RevokeTeamRole` | team | 被授予/撤销的附加角色 |
| `GrantPlatformRole` / `RevokePlatformRole` | platform | 被授予/撤销的平台角色（因此只有 platform-admin 能授予 platform-admin） |
| `CreateRole` / `UpdateRole` / `DeleteRole` | platform | 新定义；`UpdateRole` 同时检查旧定义 |
| IdP 映射配置写入（identity 的 `CreateIdentityProvider`/`UpdateIdentityProvider` 经端口 `CheckMappingGrant` 调用；0.3.6，REL-018） | 每条 Team 映射：目标 Team；每条平台映射：platform | Team 映射的 `{role} ∪ additionalRoles`；平台映射的角色（另须不含任何不可委派权限与 `role.assign`/`role.manage`，否则 `IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`；0.7.0 唯一例外：内置 `platform-user-admin`，其不可委派权限 `user.realm.migrate` 在映射绑定中被剔除，ADR-0037 决策 8.3） |

- 自定义角色定义含不可委派权限（`team.transfer`、`team.delete`，以及 FR-TEN-020 中标为"否"的全部权限：接管类与信任锚类，0.3.6）→ `INVALID_ARGUMENT/PERMISSION_NOT_DELEGABLE`，与操作者无关。IMPLICIT 类权限不能出现在任何角色中。
- 附加角色只能是 `scope = TEAM` 且无 `rank` 的角色（`ROLE_NOT_ASSIGNABLE`）；平台绑定只能是 `scope = PLATFORM` 的角色（`ROLE_SCOPE_MISMATCH`）；附加角色的目标必须是该 Team 的直接成员（`FAILED_PRECONDITION/MEMBERSHIP_REQUIRED`）。

### 5.6 角色目录变更与失效（ADR-0017 决策 9）

```
CreateRole / UpdateRole / DeleteRole(tx):
  SELECT * FROM roles WHERE id = :id FOR UPDATE           // 与并发的授予（FOR SHARE 读取角色）串行化
  校验（§5.5、ROLE_IN_USE、CUSTOM_ROLE_LIMIT_EXCEEDED、内置不可改 ROLE_BUILTIN_IMMUTABLE）→ 写 roles
  UPDATE role_catalog_epoch SET epoch = epoch + 1
  outbox: tenancy.role.changed{roleId, epoch, removedPermissions[]}
  removedPermissions 非空 → 同一事务经 iam.RevocationWriter 为每个持有者写 USER 撤销条目（0.4.0，用户裁决 3）
消费者（每个 server/controller 副本，outbox 广播读取者，db spec §4.3）：重载角色目录快照、清空授权缓存
兜底：角色目录快照与授权缓存 TTL 均为 60 s；invariant-checker 比对各副本上报的 epoch
```

### 5.7 最后一个平台管理员（INV-TEN-017）

```
EnsureNotLastPlatformAdmin(tx, affectedUserId):          // RevokePlatformRole(platform-admin)、identity 的 SuspendUser / DeactivateUser 与目录同步停用在同一事务中调用
  ids := SELECT user_id FROM role_bindings WHERE role_id = :platformAdmin AND team_id IS NULL ORDER BY id FOR UPDATE
  others := ActiveUsers(tx, ids \ {affectedUserId})       // identity.UserStatusReader（只读）
  if others = ∅: raise FAILED_PRECONDITION/LAST_PLATFORM_ADMIN
```

- 锁住全部 `platform-admin` 绑定行后再计数，并发的两次撤销/挂起被串行化，不会把数量降到 0。
- 目录同步遇到该错误时跳过对该用户的停用、记录 `idp.sync.deprovision_skipped{reason: LAST_PLATFORM_ADMIN}` 并告警（ADR-0013 决策 4 的例外）。

### 5.8 授权相关事件与撤销（0.3.6，ADR-0017 补充 §C，REL-020）

```
授权相关事件（闭集）→ 同一事务：(1) 经 iam.RevocationWriter.Write(tx, entries) 写撤销条目（0.4.0，用户裁决 3：同步写入，不经 outbox，ARCH-073）；
                       (2) 写 outbox tenancy.authz.changed{scope, userId?, teamIds[], workspaceId?, issuedBefore=now()}（只用于各副本的授权缓存失效）：
  Membership 增删 / 基础角色变更       → scope=USER_TEAM，teamIds = 该 Team 及其子树
  附加角色绑定授予/撤销                 → scope=USER_TEAM，teamIds = 绑定 Team 及其子树
  平台角色绑定授予/撤销                 → scope=USER
  Role 定义移除权限                     → 对每个持有者 scope=USER
  allowAdminAccess: true → false        → scope=TEAM，teamIds = [该 Team]（使 any=true 的 token 失效；其他成员重新获取即可）
  memberInheritance: inherit → none     → scope=TEAM，teamIds = 该 Team 及其子树
  Team 移动（ReceiveTeam 提交时）/ 归档   → scope=TEAM，teamIds = 子树
  工作空间所有权转移（ReceiveWorkspace） → scope=WORKSPACE（由 workspace 在同一事务经 RevocationWriter 写入）
撤销条目：USER_TEAM / USER / TEAM / WORKSPACE 与上表一一对应，子树展开为逐个 teamId；Gateway 经 WatchRevocations、server 撤销缓存经 RevocationReader 读取（提交水位，identity spec §5）。
tenancy.authz.changed 的消费者：各副本清空相应授权缓存（广播读取者）。0.3.7~0.3.9 的"identity 消费该事件写 revocations"删除。
```

- 子树在写入时展开为逐个 `teamId`，Gateway 只按 `claims.tid` 匹配，不需要 Team 树知识。
- 对新请求与新连接 ≤ 60 s 生效；已建立连接的撤销待 Gateway 重审（OQ-054 第 1 项）。撤销条目与授权变更同一事务提交，因此不存在"授权已变而撤销条目丢失"的窗口；时延只剩读取一跳（Gateway 的增量与周期全量校正，gateway spec §4）。

### 5.10 Team 移动的发送与接收（0.4.0，用户裁决 6，FR-TEN-016，OQ-065 decided；SM-TeamMove）

```
SendTeam(team, targetParent):                      // perm: team.move.send（资源：被移动的 Team；沿树继承，因此源侧祖先的 owner 也持有）
  守卫：team.kind ≠ PERSONAL、team ACTIVE；targetParent 存在、ACTIVE、≠ PERSONAL；targetParent ∉ subtree(team)（TEAM_CYCLE）；
        深度可容纳（TEAM_DEPTH_EXCEEDED）；team 无 PENDING 移动（TEAM_MOVE_PENDING）；targetParent ≠ team.parent
  INSERT team_moves(PENDING, source_parent = team.parent, target_parent, expires_at = now() + tenancy.tree.moveOfferTtl)
  审计 team.move_sent；outbox tenancy.team.move.sent{moveId, teamId, targetParentTeamId}
ReceiveTeam(move):                                 // perm: team.move.receive（资源：move.targetParentTeamId）
  SELECT … FROM team_moves WHERE id = :m FOR UPDATE；status ≠ PENDING → TEAM_MOVE_NOT_PENDING；expires_at < now() → 置 EXPIRED，TEAM_MOVE_EXPIRED
  按 depth ASC, id ASC 锁定 源祖先链 ∪ 目标祖先链 ∪ {team} 的 teams 行（§10 树与配额锁协议）
  team.parent ≠ move.source_parent → 置 CANCELLED(reason=Stale)，TEAM_MOVE_STALE（发送之后树已变化）
  重新校验：环、深度、目标 ACTIVE、非 PERSONAL；子树用量 ≤ 新祖先链每级有效配额（QUOTA_EXCEEDED）
  重写子树 path/depth；move → ACCEPTED（decided_by）；授权相关事件 scope=TEAM（子树，§5.8，同一事务写撤销条目）
  outbox tenancy.team.moved；审计 team.move_received 与 team.moved{from, to}
CancelTeamMove(move):   perm team.move.send（资源：move.teamId）  → PENDING → CANCELLED；审计 team.move_cancelled
DeclineTeamMove(move):  perm team.move.receive（资源：move.targetParentTeamId）→ PENDING → DECLINED；审计 team.move_declined
ListIncomingTeamMoves(targetParent): perm team.move.receive；GetTeam 返回被移动 Team 的 pending_move（team.read）
过期：global_lease 持有者每 10 min 把 expires_at < now() 的 PENDING 置 EXPIRED（审计 team.move_expired）；ReceiveTeam 亦惰性判定
```

- 每个 RPC 恰好一个权限，两侧的管理者各自在自己的资源上表达同意，不再需要服务内对第二个资源的授权检查（取代 0.3.9 OQ-065 的默认写法）。
- 并发：同一移动的 `ReceiveTeam`、`CancelTeamMove`、`DeclineTeamMove` 与过期任务都先 `FOR UPDATE` 该 `team_moves` 行，恰有一个生效；两个方向相反的移动（A 移到 B 之下、B 移到 A 之下）可以同时待接收，但接收时按树锁协议串行，后者在重新校验时得到 `TEAM_CYCLE`（FS-026）；发送之后源侧树变化（被移动 Team 已被别的移动改变父 Team）使旧移动失效（`TEAM_MOVE_STALE`）。
- 移为根 Team 不在本能力范围内（0.3.9 及之前 `MoveTeamRequest` 的"空 = 变为根"删除）。

### 5.11 修改默认 class 或 Project 覆盖时对已有工作空间的影响（0.4.0，PR-055、REL-074）

- `UpdateSettings`（`team.update`）在 update_mask 含 `defaultWorkspaceClassId` 或 `allowedWorkspaceClassIds` 时，经回调接口 `WorkspaceImpactReader`（tenancy 定义、workspace 实现）在同一事务中计算：继承该设置的已有工作空间数（`affected`，含子 Team 中继承的）与其中所绑定 Cluster 的 Provider 不支持新的有效 class 的数量（`unsupported`）。`unsupported > 0` 且请求未带 `confirm_unsupported = true` → `FAILED_PRECONDITION/SETTING_CONFIRMATION_REQUIRED`（`details` 含两个计数与前 20 个工作空间 ID）；带确认时照常写入，响应的 `TeamSettingsView.class_impact` 返回两个计数，审计 `team.settings.updated` 记录它们。scm 的 `UpdateProject` 对 Project 覆盖的 class 使用同一回调接口与同一规则（scm spec）。
- 这些工作空间下次启动时得到 `FAILED_PRECONDITION/WORKSPACE_CLASS_NOT_SUPPORTED`，`details.source` 指明有效 class 的来源（workspace interfaces §5），控制台提示联系对应的管理员。

### 5.9 工作空间访问 scope 判定（0.3.6，ADR-0017 补充 §B，PR-017）

```
WorkspaceAccessScope(user, ws) -> iam.AccessScope (FULL | TEAM_PORTS) | ErrWorkspaceAccessDenied:   // 0.3.7：拒绝以 error 表示，类型归 iam（ADR-0020 补充 0.3.7）
  snap := access(user, ws.teamId)
  if (workspace.access ∈ snap.perms 且（全部项 或 own 且 ws.ownerUserId = user）)
     or (workspace.access.any ∈ snap.perms 且 effectiveSettings(ws.teamId).allowAdminAccess):   return FULL
  if workspace.port.access.team ∈ snap.perms:                                                  return TEAM_PORTS
  return ErrWorkspaceAccessDenied
```

- gateway 模块的应用服务 `WorkspaceAccessIssuer`（L6）调用本函数，再把结果填入 iam 的 `WorkspaceAccessClaims` 调用 `TokenIssuer`；`/auth/workspace-access` 与 `GatewayService.ExchangeToken` 的处理器只调用 `WorkspaceAccessIssuer`（0.7.2：`AuthorizeWorkspaceAccess` 已删除，OQ-088 选项 B，ADR-0035 补充 0.7.2）（iam 不调用 tenancy；0.3.8 由组装层处理器移入 gateway 模块，ADR-0020 补充 0.3.8 §9）；结果写入 token 的 `scope` claim；`platform-admin` 同样受 `allowAdminAccess` 约束（ADR-0017 补充 §D）。

## 6. 配置项

```yaml
tenancy:
  allowUserTeamCreation: true          # 创建根 Team；子 Team 由 owner/admin 创建不受此项限制
  personalTeams: { enabled: true }
  slugReserved: [admin, api, www, auth, system]
  tree:
    maxTeamDepth: 5                    # 根 = 0 [Assumption]
    defaultMemberInheritance: inherit  # inherit | none
    allowMove: false                   # FR-TEN-016 (P2)
    moveOfferTtl: 168h                 # 0.4.0：待接收移动的有效期 [Assumption，A-012]
  defaultQuota:
    maxWorkspaces: 20
    maxRunningWorkspaces: 5
    maxWorkspacesPerUser: 10
    maxRunningPerUser: 2
    maxStorageGiB: 500
    maxSnapshotStorageGiB: 200
    maxPinnedWorkspaces: 3
    allowBackgroundActivity: false     # 0.6.4（FR-WS-026，OQ-084）
  quotaCeiling:                        # 根 Team owner 自助设置不可超过；子 Team 受父有效配额约束
    maxRunningWorkspaces: 100
    allowBackgroundActivity: true      # 0.6.4：false 时任何 Team 都不能开启后台活动
  defaultSettings:
    inactivityTimeout: 2h              # 用户 2026-10-10 裁决 OQ-012（可配置）
    maxInactivityTimeout: 4h
    archiveAfterStoppedDays: 14
    workspaceRetentionDays: 7
    allowAdminAccess: false
    memberRemovalPolicy: stop          # 0.3.8 删除 isolationLevel
  authz:
    roleCacheTTL: 60s                  # 授权缓存与角色目录快照的 TTL（兜底，§5.6）
    maxCustomRoles: 20                 # 平台目录中的自定义角色上限 [Assumption]（FR-TEN-009）
```

`identity.groupMapping.allowPlatformRoles`（默认 `false`，静态配置，归 identity 配置段）在组装时注入 Authorizer 与 MappingSyncer 的调用方（ADR-0017 决策 7）。

## 7. 依赖

依赖方向见 ADR-0020：tenancy 依赖 iam（`Principal`、用户状态事件、`UserStatusReader`（§5.7，只读）、`RevocationWriter`（§5.8，授权相关事件的同一事务内，0.4.0））与 `internal/core/db`；tenancy 定义回调接口 `WorkspaceImpactReader`（workspace 实现，§5.11，0.4.0）；tenancy 实现 iam 定义的回调接口 `MappingApplier`、`TargetGuard`、`PlatformAdminGuard`、`PersonalTeamProvisioner`（0.7.0 删除 `PlatformRoleReader`；`MappingApplier` 增加 `RemoveProviderMappings`，ADR-0037）；tenancy 定义回调接口 `WorkspaceUsageCounter`（workspace 实现，§5.2）与只读回调接口 `ClassCatalogReader`/`ClusterBindingReader`（workspace/runtime 实现，Settings 校验用，定义见 interfaces §2）；（0.7.0 删除 tenancy 对 iam `IdentityLinkGuard` 的向下调用，ADR-0037；0.3.8 删除对外提供的 `IsolationCommitments`）；workspace 订阅 tenancy 事件执行停止/转移并读取有效设置；observability（审计，含 `via`）；plugin-framework（`authz.hook.v1` P2）。

## 8. 生命周期

- 启动：加载权限目录与内置角色；校验 DB 中内置角色（含 `scope`、`rank`）与代码一致；加载角色目录快照与 epoch；校验 `teams.path` 完整性采样（invariant-checker 全量在后台）。
- 运行：事件订阅；缓存失效（Membership / 附加绑定按子树前缀；平台绑定按用户；角色目录按 epoch，§5.6）。
- Team 删除：`DELETING` 后由 controller GC 推进（依赖 workspace 全部 PURGED）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 配额查询超时 | 创建/启动失败 `UNAVAILABLE`，不放行（fail-closed） |
| 授权缓存不可用 | 直接查库；查库失败 → 拒绝（fail-closed） |
| 组映射引用不存在 / 非 ACTIVE / 个人 Team | 跳过并记录 `tenancy.mapping.skipped` 警告审计 |
| 组声明缺失或移除超过安全阀 | 不删除任何映射行；记录 `tenancy.mapping.removal_held` 审计（INV-TEN-018） |
| `boundClusterIds` 所列 Cluster 不存在、已退役或其 `boundTeamIds` 不允许本 Team | `INVALID_ARGUMENT/SETTING_CLUSTER_NOT_AVAILABLE`（0.3.8；删除 `SETTING_ISOLATION_CLUSTER_MISMATCH` 与 `ISOLATION_COMMITMENT_VIOLATION`，随 `dedicated-cluster` 删除） |
| 组映射与 MANUAL 或其他 IdP 映射的成员身份冲突 | 不修改，记录 `tenancy.mapping.conflict` 审计并计入同步运行的冲突数 |
| 对映射行调用 UpdateMemberRole / RemoveMember | `FAILED_PRECONDITION/MEMBERSHIP_MANAGED_BY_IDP` |
| 删除最后 owner | `FAILED_PRECONDITION/LAST_OWNER` |
| 授予/撤销/定义的角色超出操作者权限 | `PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR`（含首个不覆盖的权限） |
| 为非直接成员授予附加角色 | `FAILED_PRECONDITION/MEMBERSHIP_REQUIRED` |
| 角色作用域与绑定不匹配 / 把基础角色作为附加角色 | `INVALID_ARGUMENT/ROLE_SCOPE_MISMATCH` / `ROLE_NOT_ASSIGNABLE` |
| 自定义角色含不可委派权限 / 超出数量上限 / 修改内置角色 | `INVALID_ARGUMENT/PERMISSION_NOT_DELEGABLE` / `FAILED_PRECONDITION/CUSTOM_ROLE_LIMIT_EXCEEDED` / `FAILED_PRECONDITION/ROLE_BUILTIN_IMMUTABLE` |
| 删除仍有绑定或被 IdP 映射引用的角色 | `FAILED_PRECONDITION/ROLE_IN_USE` |
| 对映射绑定调用 Grant/Revoke | `FAILED_PRECONDITION/ROLE_BINDING_MANAGED_BY_IDP` |
| 撤销/挂起/注销最后一个 `ACTIVE` 的 platform-admin | `FAILED_PRECONDITION/LAST_PLATFORM_ADMIN`；目录同步跳过该用户的停用并告警 |
| 角色目录变更的 NOTIFY 丢失 | 其他副本最迟在 TTL（60 s）后重载；期间可能按旧定义判定（FS-033） |
| `allowPlatformRoles=false` 时库中仍有映射平台绑定（flag 由开改关） | 判定忽略；下次该用户登录或目录同步时删除；启动时记 warning 与指标 `idekube_tenancy_authz_ignored_bindings_total` |
| 创建子 Team 时父被并发归档 | 父行锁串行化；创建返回 `PARENT_TEAM_NOT_ACTIVE` |
| 移动成环/超深 | `TEAM_CYCLE` / `TEAM_DEPTH_EXCEEDED`；树不变（事务回滚） |
| 接收已过期、已取消/拒绝或已失效的移动 | `TEAM_MOVE_EXPIRED` / `TEAM_MOVE_NOT_PENDING` / `TEAM_MOVE_STALE`；树不变（0.4.0） |
| 修改默认 class 会使已有工作空间无法启动而未确认 | `FAILED_PRECONDITION/SETTING_CONFIRMATION_REQUIRED`（0.4.0，§5.11） |
| `path` 不一致（巡检发现） | 指标 `idekube_observability_invariant_violation_total{inv="INV-TEN-009"}`；自动修复：由 `parent_team_id` 重算 path（需运维确认开关） |

## 10. 并发规则

- Membership 变更使用 `UNIQUE(team_id, user_id)` + upsert；角色变更带 `ifMatchVersion`（乐观锁）。
- （0.7.0，ADR-0037）平台角色绑定的授予不再调用 iam：跨身份源自动关联、`IdentityLinkGuard` 与 `PlatformRoleReader` 随之删除（INV-IAM-009 deprecated）。涉及同一用户的跨模块事务统一按 `users` → `identities` → `memberships`/`role_bindings` 取锁：登录事务（锁 `users`、Identity 后应用映射）、目录同步的逐用户事务与跨 realm 迁移（锁 `users`、Identity 后经 `RemoveProviderMappings` 删除映射行）；`GrantPlatformRole` 只锁 `role_bindings`（与 `LAST_PLATFORM_ADMIN` 守卫锁定的 `platform-admin` 绑定行），不与上述事务形成环。
- 角色绑定授予使用唯一索引 + upsert（重复授予幂等）；授予事务以 `FOR SHARE` 读取所授角色，与 `UpdateRole`/`DeleteRole` 的 `FOR UPDATE` 串行化，避免"按旧定义通过上界校验、按新定义生效"。
- 平台管理员计数守卫锁住全部 `platform-admin` 绑定行（§5.7）；该锁只在撤销 platform-admin、挂起/注销用户与目录同步停用时获取，不在普通授权路径上。
- 组映射同步在调用方（identity）的单用户事务中执行：对该用户本 IdP 的映射行 `FOR UPDATE` 后计算差集，仅操作 `source=IDP_MAPPING AND source_provider_id=:p` 的行（§5.4）。
- **树与配额锁协议**：任何需要锁定多个 Team 行的操作（预留、级联归档、移动的接收、子 Team 创建）一律按 `depth ASC, id ASC` 顺序 `FOR UPDATE`，保证无死锁。
- 移动的接收额外持有被移子树根的行锁，并在事务内重算子树 path（`UPDATE ... SET path = replace(path, oldPrefix, newPrefix)`）；`SubtreeScope` 以 `FOR SHARE` 读取子树根行后再读子树 ID，与接收的 `FOR UPDATE` 串行化，查询结果不会包含已移出子树的 Team（0.4.0，ARCH-074）。
- 待接收移动的状态变化（接收、取消、拒绝、过期）都先 `FOR UPDATE` 该 `team_moves` 行（§5.10）。

## 11. 可观测性

指标：`idekube_tenancy_authz_decisions_total{permission, outcome, via(base|binding|platform), inherited}`、`idekube_tenancy_role_bindings{scope, source}`（gauge）、`idekube_tenancy_custom_roles{scope}`（gauge）、`idekube_tenancy_role_catalog_epoch`、`idekube_tenancy_authz_ignored_bindings_total{reason}`、`idekube_tenancy_authz_latency_seconds`、`idekube_tenancy_quota_reservations_total{field, outcome, scope(self|ancestor)}`、`idekube_tenancy_quota_reservation_lock_wait_seconds`、`idekube_tenancy_teams{kind, status, depth}`（gauge）、`idekube_tenancy_team_tree_depth_max`、`idekube_tenancy_memberships{role}`（gauge）。0.3.7：按语义为 gauge 的指标不再以 `_total` 结尾（ARCH-049）。

审计：`team.created{parentTeamId}|updated|archived{cascade: n}|unarchived|deleted|moved{from, to}`、`team.move_sent|move_received|move_cancelled|move_declined|move_expired`（0.4.0）、`team.member.added|removed|role_changed`（含 `source`、`sourceProviderId`）、`tenancy.mapping.conflict|skipped`、`team.invitation.created|accepted|revoked`、`team.quota.updated`、`team.settings.updated`、`role.created|updated|deleted`（含权限差异）、`role.binding.granted|revoked`（含 `scope`、`teamId`、`roleSlug`、`source`、`sourceProviderId`；平台作用域为告警级）、`authz.denied`（含 permission、resource、via）。0.3.3：`platform.role.granted|revoked` 并入 `role.binding.granted|revoked{scope: platform}`。

## 12. 验收标准（指针）

AC-TEN-001~024（含 AC-TEN-009；0.4.0 AC-TEN-016 改为发送与接收）、AC-IAM-009（映射规则）、AC-IAM-015（附加/平台角色映射）、AC-IAM-019（撤销同事务写入）、AC-ADM-006、AC-INV-TEN-001~004、FS-007/023/026/027/032/033/055。

## 13. 开放问题

- OQ-025：**已裁决（decided, 2026-10-10）**——删除不级联，自底向上（`TEAM_HAS_CHILDREN`）；归档级联。
- OQ-026：**已裁决（decided, 2026-10-10）**——不支持对特定用户在子 Team 显式拒绝。
- OQ-027：**已裁决（decided, 2026-10-10）**——slug 全局唯一。
- OQ-030：**已裁决（decided，用户 2026-10-10 批注确认）**——组映射不可授予 `owner`；不预创建用户。
- OQ-036 ~ OQ-039：**已裁决（decided, 2026-10-10，用户认可默认）**——自定义角色只在平台目录定义；预定义职能角色名称与权限按 FR-TEN-022；接管类操作不可委派；含角色管理权的角色不可经 IdP 映射。
- OQ-040（decided）：`primaryEmail` 可改为任意邮箱，已验证与否按 FR-IAM-015 派生（影响 identity，tenancy 无直接影响）。
- OQ-065：**已裁决（decided，用户 2026-10-19）**——Team 移动拆为发送与接收两个 RPC（§5.10）。
