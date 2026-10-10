# 子系统规格：租户、团队、RBAC 与配额（tenancy）

| 项目 | 值 |
|---|---|
| 标题 | tenancy 子系统规格 |
| 状态 | Draft |
| 版本 | 0.3.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-TEN-*](../../01-requirements/functional-requirements.md#ten-租户与团队), [ADR-0003](../../03-architecture/adr/ADR-0003-multi-tenancy-isolation-model.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0010](../../03-architecture/adr/ADR-0010-team-hierarchy.md), [invariants INV-TEN-*](../../02-domain/invariants.md), [state-machines SM-Team](../../02-domain/state-machines.md), [domain-model §7.1](../../02-domain/domain-model.md) |

> 0.2.0 变更：依据 OQ-003 裁决加入 Team 树（嵌套）、角色继承、配额分层、设置继承、归档级联。
> 0.3.0 变更：OQ-025/026/027 默认假设经用户确认；依 OQ-011 裁决细化 IdP 映射成员身份规则（`sourceProviderId`、只读、MANUAL 优先、不可映射 owner，INV-TEN-014）；依 OQ-010 删除 `allowPublicPorts`；依 OQ-012 `inactivityTimeout` 平台默认改为 2 h。

## 1. 目的

拥有 Team（含树结构）、Membership、Role、PlatformRoleBinding、Quota、TeamSettings、Invitation；提供授权判定（含继承）与配额预留（含祖先聚合）服务，供所有其他子系统调用。实现 FR-TEN-001 ~ FR-TEN-019。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| Team 生命周期（ACTIVE/ARCHIVED/DELETING/DELETED）与**树结构**（创建子 Team、移动、级联归档、自底向上删除） | 停止工作空间的具体执行（发事件，由 workspace 子系统响应） |
| 直接成员、邀请、角色、平台角色；**继承成员视图** | 用户身份（identity） |
| 授权判定 `Authorize(principal, permission, resource)`（含沿树继承的有效角色） | 各端点选择何种权限（各子系统在 proto 注解声明） |
| 配额定义、有效配额解析（继承）、**原子预留（自身 + 祖先聚合）** | 用量计量（observability 的 Usage Meter）；tenancy 做实时计数 |
| TeamSettings 与**有效设置解析（继承 + 上限约束）** | 设置的消费（如 inactivityTimeout 由 workspace 读取有效值） |
| `TenantScope` 类型与 Repository 基类（供全平台） | — |

**宿主进程**：idekube-server（API、authz）；controller 中以库形式使用配额/设置读取。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Team Service | CRUD、状态机、slug 校验（`^[a-z0-9]([a-z0-9-]{1,38}[a-z0-9])?$`，全局唯一，保留字 `admin`、`api`、`www`、`u-*` 等） |
| **Team Tree Service** | 创建子 Team（父行锁 → 计算 `path`/`depth` → 校验深度/PERSONAL/父 ACTIVE）；`GetTree`/`ListDescendants`/`ListAncestors`；`MoveTeam`（P2：锁定源父、目标父与被移子树根，防环 `target.path NOT LIKE self.path || '%'`，深度重算，配额重校验）；级联归档（按 path 顺序锁定并更新子树） |
| Membership Service | 直接成员增删改、`LAST_OWNER` 保护（INV-TEN-002）、`memberRemovalPolicy` 事件、组映射同步（`source=IDP_MAPPING`，规则见 §5.4）；对映射行的 API 写入返回 `MEMBERSHIP_MANAGED_BY_IDP`；`ListMembers(includeInherited)` 合并祖先直接成员并计算有效角色与 `inheritedFromTeamId` |
| Role Registry | 内置角色与权限矩阵（代码常量，与 FR-TEN-003 一致，测试比对）；角色序 `owner(4) > admin(3) > member(2) > auditor(1)`；自定义角色（P2） |
| Authorizer | ADR-0009（含 0.2.0 补充）判定算法；有效角色 = max(直接, 继承)；缓存 `(userId, teamId) → effectiveRole` 60 s；Membership 变更按子树 path 前缀失效 |
| Quota Service | 有效配额 = 自身覆盖 ?? 父有效 ?? 平台默认；`Reserve`（锁定祖先链 + 自身，校验每级子树聚合）；`ValidateQuotaUpdate`（子 ≤ 父有效） |
| Settings Service | 有效设置 = child ?? parent ?? … ?? platform；上限类字段校验子 ≤ 父有效；集合类字段（`boundClusterIds`、`allowedWorkspaceClassIds`）子 ⊆ 父 |
| Personal Team Provisioner | 订阅 `iam.user.created` 或由 identity 同事务调用；个人 Team 为根且 `kind=PERSONAL` |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `teams` | id, slug, display_name, kind, status, owner_user_id, **parent_team_id NULL**, **path TEXT NOT NULL**, **depth INT NOT NULL**, archived_at, **archived_reason**, deleted_at | `UNIQUE(slug)`；`FK(parent_team_id) → teams(id)`；`CHECK(depth BETWEEN 0 AND 32)`；`CHECK(kind <> 'PERSONAL' OR parent_team_id IS NULL)`；`INDEX(parent_team_id)`；`INDEX(path text_pattern_ops)`（子树前缀查询） |
| `memberships` | id, team_id, user_id, role, source, **source_provider_id**, invited_by, joined_at | `UNIQUE(team_id, user_id)`；仅直接成员（OWN-11）；`CHECK((source='MANUAL' AND source_provider_id IS NULL) OR (source='IDP_MAPPING' AND source_provider_id IS NOT NULL AND role <> 'owner'))`（INV-TEN-014）；`INDEX(source_provider_id, user_id)` |
| `roles` | id, team_id NULL, slug, permissions[], builtin, rank | `UNIQUE(team_id, slug)` |
| `platform_role_bindings` | user_id, role, granted_by, granted_at | `UNIQUE(user_id, role)` |
| `quotas` | team_id PK, max_workspaces, max_running_workspaces, max_workspaces_per_user, max_running_per_user, max_cpu_cores, max_memory_gib, max_storage_gib, max_snapshot_storage_gib, max_pinned_workspaces, allowed_workspace_class_ids[] | 列可 NULL = 继承父/平台 |
| `team_settings` | team_id PK, default_workspace_class_id, allowed_workspace_class_ids[], isolation_level, cluster_selector jsonb, bound_cluster_ids[], inactivity_timeout, max_running_duration, allow_admin_access, workspace_retention_days, archive_after_stopped_days, member_removal_policy, **member_inheritance** (`inherit`\|`none`, 默认 `inherit`) | 列可 NULL = 继承 |
| `invitations` | id, team_id, email, role, token_hash, expires_at, accepted_by_user_id, created_by | `INDEX(team_id)`, `INDEX(lower(email))` |
| `platform_policies` | key, value jsonb, updated_by, updated_at | 平台默认与上限（FR-ADM-003） |

## 5. 核心算法

### 5.1 有效角色（FR-TEN-014）

```
effectiveRole(userId, teamId):
  team := load(teamId)                                   // 含 path
  ancestorIds := split(team.path)[:-1]                  // root → parent
  rows := SELECT team_id, role FROM memberships WHERE user_id=:u AND team_id = ANY(ancestorIds ∪ {teamId})
  blocks := SELECT team_id FROM team_settings WHERE team_id = ANY(ancestorIds ∪ {teamId}) AND member_inheritance='none'
  best := NONE
  for (tid, role) in rows:
    if tid == teamId: best = max(best, role); continue
    if role ∈ {owner, admin}: best = max(best, role); continue
    // member/auditor: 路径 (tid, teamId] 上不得有 block
    if no b in blocks where b is strictly below tid on path and b ∈ path(tid → teamId]: best = max(best, role)
  return best, via
```
单次查询（两条 SQL），深度 ≤ `maxTeamDepth`。

### 5.2 配额预留（FR-TEN-015, NFR-ISO-002）

```
Reserve(tx, teamId, userId, kind, class):
  chain := split(team.path)                               // [root, ..., self]，root 优先
  SELECT * FROM teams WHERE id = ANY(chain) ORDER BY depth FOR UPDATE;   // 锁顺序全局一致 → 无死锁
  for T in chain (root → self):
     eff := effectiveQuota(T)                             // T.override ?? parentEff ?? platformDefault（沿链自顶向下已算出）
     usage := subtreeUsage(T)                             // SELECT counts FROM workspaces w JOIN teams t ON w.team_id=t.id WHERE t.path LIKE T.path || '%' AND w.phase ...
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

### 5.4 IdP 映射成员身份同步（FR-IAM-009，INV-TEN-014，ADR-0013）

```
SyncMappedMemberships(tx, userId, providerId, groups):
  mappings := identity_providers[providerId].groupMappings        // role ∈ {admin, member, auditor}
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
  for (teamId, _) in current - desired:  DELETE（仅本 IdP 的映射行；成员移除策略照常触发）
  每个变化写 outbox：tenancy.membership.changed{source=IDP_MAPPING, providerId}；冲突与跳过写审计 tenancy.mapping.conflict|skipped
```

- 因映射角色不含 `owner`，同步不会移除或降级任何 owner，INV-TEN-002 不受影响。
- 映射行被删除时按目标 Team 的 `memberRemovalPolicy` 处理其工作空间（与手动移除相同）。
- 幂等：重复执行同一输入不产生变化；登录时同步与目录同步可交错执行，最终状态取最后一次提交时 IdP 返回的组。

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
  defaultQuota:
    maxWorkspaces: 20
    maxRunningWorkspaces: 5
    maxWorkspacesPerUser: 10
    maxRunningPerUser: 2
    maxStorageGiB: 500
    maxSnapshotStorageGiB: 200
    maxPinnedWorkspaces: 3
  quotaCeiling:                        # 根 Team owner 自助设置不可超过；子 Team 受父有效配额约束
    maxRunningWorkspaces: 100
  defaultSettings:
    inactivityTimeout: 2h              # 用户 2026-10-10 裁决 OQ-012（可配置）
    maxInactivityTimeout: 4h
    archiveAfterStoppedDays: 14
    workspaceRetentionDays: 7
    allowAdminAccess: false
    isolationLevel: shared
    memberRemovalPolicy: stop
  authz:
    roleCacheTTL: 60s
```

## 7. 依赖

identity（Principal、用户状态事件）、workspace（订阅 tenancy 事件执行停止/转移；提供计数查询视图；读取有效设置）、observability（审计，含 `via`）、plugin-framework（`authz.hook.v1` P2）。

## 8. 生命周期

- 启动：加载内置角色；校验 DB 中内置角色权限集合与代码一致；校验 `teams.path` 完整性采样（invariant-checker 全量在后台）。
- 运行：事件订阅；缓存失效（按子树前缀）。
- Team 删除：`DELETING` 后由 controller GC 推进（依赖 workspace 全部 PURGED）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 配额查询超时 | 创建/启动失败 `UNAVAILABLE`，不放行（fail-closed） |
| 授权缓存不可用 | 直接查库；查库失败 → 拒绝（fail-closed） |
| 组映射引用不存在 / 非 ACTIVE / 个人 Team | 跳过并记录 `tenancy.mapping.skipped` 警告审计 |
| 组映射与 MANUAL 或其他 IdP 映射的成员身份冲突 | 不修改，记录 `tenancy.mapping.conflict` 审计并计入同步运行的冲突数 |
| 对映射行调用 UpdateMemberRole / RemoveMember | `FAILED_PRECONDITION/MEMBERSHIP_MANAGED_BY_IDP` |
| 删除最后 owner | `FAILED_PRECONDITION/LAST_OWNER` |
| 创建子 Team 时父被并发归档 | 父行锁串行化；创建返回 `PARENT_TEAM_NOT_ACTIVE` |
| 移动成环/超深 | `TEAM_CYCLE` / `TEAM_DEPTH_EXCEEDED`；树不变（事务回滚） |
| `path` 不一致（巡检发现） | 指标 `idekube_invariant_violation_total{inv="INV-TEN-009"}`；自动修复：由 `parent_team_id` 重算 path（需运维确认开关） |

## 10. 并发规则

- Membership 变更使用 `UNIQUE(team_id, user_id)` + upsert；角色变更带 `ifMatchVersion`（乐观锁）。
- 组映射同步在调用方（identity）的单用户事务中执行：对该用户本 IdP 的映射行 `FOR UPDATE` 后计算差集，仅操作 `source=IDP_MAPPING AND source_provider_id=:p` 的行（§5.4）。
- **树与配额锁协议**：任何需要锁定多个 Team 行的操作（预留、级联归档、移动、子 Team 创建）一律按 `depth ASC, id ASC` 顺序 `FOR UPDATE`，保证无死锁。
- 移动操作额外持有被移子树根的行锁，并在事务内重算子树 path（`UPDATE ... SET path = replace(path, oldPrefix, newPrefix)`）。

## 11. 可观测性

指标：`idekube_authz_decisions_total{permission, outcome, via(direct|inherited|platform)}`、`idekube_authz_latency_seconds`、`idekube_quota_reservations_total{field, outcome, scope(self|ancestor)}`、`idekube_quota_reservation_lock_wait_seconds`、`idekube_teams_total{kind, status, depth}`、`idekube_team_tree_depth_max`、`idekube_memberships_total{role}`。

审计：`team.created{parentTeamId}|updated|archived{cascade: n}|unarchived|deleted|moved{from, to}`、`team.member.added|removed|role_changed`（含 `source`、`sourceProviderId`）、`tenancy.mapping.conflict|skipped`、`team.invitation.created|accepted|revoked`、`team.quota.updated`、`team.settings.updated`、`platform.role.granted|revoked`、`authz.denied`（含 permission、resource、via）。

## 12. 验收标准（指针）

AC-TEN-001~019、AC-IAM-009（映射规则）、AC-INV-TEN-001/002、FS-007/023/026/027。

## 13. 开放问题

- OQ-025：**已裁决（decided, 2026-10-10）**——删除不级联，自底向上（`TEAM_HAS_CHILDREN`）；归档级联。
- OQ-026：**已裁决（decided, 2026-10-10）**——不支持对特定用户在子 Team 显式拒绝。
- OQ-027：**已裁决（decided, 2026-10-10）**——slug 全局唯一。
- OQ-030：组映射可否授予 `owner`（默认不可，INV-TEN-014）。
