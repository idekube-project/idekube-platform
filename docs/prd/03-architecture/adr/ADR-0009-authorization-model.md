# ADR-0009：授权模型

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**决策第 5 条，以及"补充（0.2.0）"中 `effective := max(roles)` 作为最终授权依据的部分，superseded by [ADR-0017](ADR-0017-authorization-model-v2.md)**（2026-10-10，用户对权限模型 Q1–Q4 的裁决）。决策第 4 条（工作空间访问 JWT 中快照单一 `role`）superseded by ADR-0017 决策 9.4（`roles[]`，0.3.6 再增加 `scope`）。其余部分（Z1 + Z4、权限字符串、默认拒绝、PAT 上界、基础角色的继承与阻断）仍有效 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-TEN-003, FR-TEN-004, FR-TEN-009, FR-NET-003, NFR-SEC-003, INV-TEN-008 |
| 依赖 | ADR-0003, ADR-0008 |

## 背景

用户在不同 Team 中角色不同，需要 RBAC；企业可能有更复杂需求（自定义角色、按资源属性的策略）。需决定授权模型的表达力与实现位置。

## 备选方案

| 方案 | 评估 |
|---|---|
| Z1（选定）内置 RBAC：角色 → 权限字符串集合；资源归属 Team；判定 = `permissions(role(user, team)) ∋ required` + 所有权修饰（`own`） | 满足 FR-TEN-003 矩阵；实现简单、可审计、可解释；自定义角色 = 自定义权限集合（P2） |
| Z2 ReBAC（SpiceDB/OpenFGA） | 表达力强（共享、继承）；引入重依赖与新运维面；当前需求（Team 内角色 + own）不需要 |
| Z3 策略引擎（OPA/Cedar）内嵌 | 灵活；策略语言对管理员门槛高；判定性能与缓存需额外设计 |
| Z4 Z1 + `authz.hook.v1` 扩展点（P2） | 内置 RBAC 处理默认判定，钩子可"额外拒绝"（不能额外允许）以满足企业策略（如工作时间、IP 段） |

## 决策

1. **Z1 + Z4 预留**。权限字符串格式 `<resource>.<action>[.<qualifier>]`，完整集合以 FR-TEN-003 为权威。
2. 判定算法（API 中间件）：
   1. 解析 Principal（用户 / 服务 / 匿名）。
   2. 从 RPC 注解取 `permission`；从请求解析资源 → `teamId`（Repository 保证资源属于该 Team）。
   3. 若 Principal 有 `platform-admin` → 允许（审计标记 `global`）；`platform-auditor` → 仅只读权限集合。
   4. 查 Membership(user, team) → 角色 → 权限集合；若权限带 `own` 修饰，再校验 `resource.ownerUserId == principal.id`。
   5. 服务身份：按 `scopes` 判定且限制 `subjectRef`（INV-IAM-006）。
   6. P2：调用 `authz.hook` 链，任一返回 `DENY` 则拒绝。
   7. 默认拒绝；拒绝产生审计 `*.denied`。
3. PAT `scopes` 作为权限的**上界**（交集）。
4. 工作空间访问 JWT（Gateway）在签发时执行同一判定，并把 `teamId`、`role`、`ownerMatch` 快照进 token；撤销靠撤销列表。
5. 内置角色不可修改；自定义角色（P2）只能在 Team 内定义，且不能包含平台级权限。

## 后果

- 正面：判定 O(1) 且可解释（审计中记录 `permission`、`role`）；无新外部依赖；矩阵即文档即测试用例。
- 负面：细粒度共享（如把单个工作空间分享给某人）需要未来扩展（ACL 表或 ReBAC）；跨 Team 资源引用（如 Project 引用他 Team 的 Cluster）不在模型内——Cluster 为平台资源规避了该问题。

## 补充（0.2.0）：角色沿 Team 树继承

依据 ADR-0010 与 FR-TEN-014，判定算法第 4 步改为：

```
roles := { m.role | m ∈ direct_memberships(user, team) }
for A in ancestors(team) (从近到远):
    r := direct_role(user, A)
    if r ∈ {owner, admin}: roles += r                       # 管理权不可阻断
    elif r ∈ {member, auditor} and not blocked(A → team): roles += r   # 路径上任一 Team memberInheritance=none 则 blocked
effective := max(roles)   # owner > admin > member > auditor
```

- `ancestors(team)` 来自物化 `path`，单次查询 `WHERE id = ANY(path_ids)`；缓存键 `(userId, teamId)`，Membership 变更时按子树前缀失效。
- 审计记录 `details.via = {teamId: A, role: r}` 当有效角色来自继承（FR-TEN-017）。
- 工作空间访问 JWT 的 `role` 为有效角色，新增 `inh: true` 标记。
- 备选"按用户在子 Team 显式拒绝"未采纳（OQ-026）。

## 补充（0.3.0）：OQ 裁决确认与矩阵补项

- OQ-026 已裁决（2026-10-10，用户确认默认）：不支持"对特定用户在子 Team 显式拒绝"；0.2.0 补充中的判定算法不变。
- FR-TEN-003 权限矩阵补入 `workspace.update`（owner/admin ✓，member own），对应 `UpdateWorkspace`、端口可见性等已在接口中声明的 RPC；判定算法不变。
- 由 IdP 映射产生的 Membership（`source=IDP_MAPPING`）参与有效角色计算的方式与直接成员身份相同；其只读性由 tenancy 的写路径保证（INV-TEN-014），不在授权判定中处理。

## 补充（0.3.3）：被 ADR-0017 部分取代

- 决策第 5 条（自定义角色只能在 Team 内定义、不能包含平台级权限）由 [ADR-0017](ADR-0017-authorization-model-v2.md) 决策 5 取代：自定义角色在平台目录中定义，`scope` 为 TEAM 或 PLATFORM（OQ-036）。
- "补充（0.2.0）"的 `effective := max(roles)` 只保留为**有效基础角色**的计算；最终授权依据改为"有效基础角色 ∪ 附加角色绑定 ∪ 平台角色绑定"的权限并集（ADR-0017 决策 3）。`platform-admin` 直接允许、`platform-auditor` 只读的语义不变，但二者改为经 `RoleBinding` 授予的内置平台角色（取代 PlatformRoleBinding）。
- 判定算法第 3 步"`platform-auditor` → 仅只读权限集合"改为一般规则：平台绑定的权限并集决定 PLATFORM 类权限，其中的 TEAM 类权限对所有 Team 生效。
