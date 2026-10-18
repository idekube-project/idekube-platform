# ADR-0010：Team 嵌套模型（Team 树）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**§2 中"有效角色 = max(直接, 继承)"作为最终授权依据的部分 superseded by [ADR-0017](ADR-0017-authorization-model-v2.md)**（2026-10-10）：max 仅用于计算有效**基础角色**，最终授权依据为权限并集。其余部分仍有效；**§后果中"每个 Team（含子 Team）仍各自一个 namespace（per-team 策略不变）"superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（一个 Shard 一个 namespace，OQ-043）；0.3.6 补充：SSH 用户名只用 `{wsId}`，slug 唯一的理由更新；**0.3.8：§后果与补充中关于隔离级别继承的语句由 [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) 补充 0.3.8 取代**（`isolationLevel` 删除，`boundClusterIds` 的继承与收窄仍有效，只作调度范围）；**0.6.6：§有效设置的继承规则精确为 [ADR-0034](ADR-0034-owner-oq-rulings-0-6-2.md) 补充 0.6.6 的组织层级策略继承模型**（上限类取 min、集合类求交、偏好类只继承，解析时钳制） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-TEN-013 ~ FR-TEN-019, INV-TEN-009 ~ INV-TEN-013, NFR-ISO-002, G-005, NG-008（改写）, UC-021, UC-022 |
| 取代 | [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) 的 §租户层级 与决策第 5 条 |
| 上游 | 用户 2026-10-10 对 OQ-003 的裁决："Team 需要嵌套支持" |

## 背景

0.1.0 基线假设租户层级为 平台 → Team（扁平），并把"Organization 层级"列为非目标（NG-008）。用户裁决需要 Team 嵌套。需要决定：以何种模型支持多级组织（独立 Organization 实体 vs Team 自引用树 vs 扁平 Team + 分组标签），以及角色、配额、设置、生命周期在层级间如何传递，同时不破坏 0.1.0 的核心不变量（单一 `teamId` 所有权 INV-TEN-003、配额原子性 NFR-ISO-002、默认拒绝 NFR-SEC-003）。

## 决策驱动因素

1. 用户原话是"Team 需要嵌套"，而非"需要 Organization"；应以最小概念数满足。
2. 所有租户资源仍必须恰好属于一个 Team（INV-TEN-003），避免双聚合带来的查询双轨。
3. 委派管理：上级能管理下级，下级不能反向影响上级。
4. 配额分层：上级配额约束下级总和，并发下不可突破。
5. 规模 C-015：≤ 1,000 Team，树深度有限，允许在事务内锁定祖先行。
6. 现有 RBAC（ADR-0009）与 K8s per-team namespace（ADR-0003）需平滑扩展。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| O1 独立 Organization 实体：平台 → Organization → Team（两级固定） | 新聚合，Org 持成员/配额/策略 | 只支持两级，不满足"嵌套"的一般性；Role/Quota/Settings 需为 Org 与 Team 各实现一套；所有资源查询需处理 orgId + teamId 双键；与 A-009 个人 Team 模型冲突（个人 Team 属于哪个 Org？） |
| O2 扁平 Team + 分组标签/标签继承 | Team 保持扁平，用 `labels`/`group` 做 UI 分组与报表聚合 | 实现最简；但无法表达委派管理（上级管理下级）与配额约束，仅是展示层分组，不满足裁决意图 |
| O3（选定）Team 自引用树：`parent_team_id` + 物化 `path`/`depth` | 一个聚合，任意深度（有上限），角色/配额/设置沿树继承，生命周期级联 | 概念最少；所有现有 Team 语义对根与子 Team 一致；代价：授权与配额计算需遍历祖先（深度 ≤ 5，开销可控）；树操作（移动）需防环 |

**为何不需要 Organization 实体**：Team 树中的根 Team 即承担 Organization 的角色（持有总配额、顶层管理员），无需再引入第二种聚合；若未来需要"跨根的联合体"，可通过增加一层根来表达。因此 NG-008 改写为"不引入独立 Organization 实体"。

## 决策

### 1. 模型
- `Team.parentTeamId?`、`Team.path`（`/rootId/childId/...`）、`Team.depth`（根 = 0）。
- 深度上限 `tenancy.maxTeamDepth`，默认 **5** [Assumption：验证——试点客户组织结构调研；可配置，硬上限 CHECK 32]。
- `slug` 保持**全局唯一** [Assumption，OQ-027]：原因是 K8s namespace `idk-team-<slug>` 与 SSH 用户名 `<wsId>#<teamSlug>` 需要全局可寻址；UI 展示 `displayName` 的面包屑路径。
- `kind: PERSONAL` 的 Team 永远是根且不可有子（INV-TEN-010）。
- 根 Team 与子 Team 在 API/权限/资源归属上语义相同；Workspace/Project/Snapshot 可归属任意层级（不限叶子）[Assumption：根 Team 本身也可能是工作团队；验证——试点反馈]。

### 2. 角色继承（详见 ADR-0009 补充、FR-TEN-014）
- 直接 Membership 只存于被授予的 Team；在后代 Team 中以继承成员出现。
- 有效角色 = max(直接, 继承)。`owner`/`admin` 的继承**不可阻断**；`member`/`auditor` 的继承可由子 Team 设置 `memberInheritance: none` 阻断（默认 `inherit`）。
- 不支持"对特定用户在子 Team 显式拒绝"（OQ-026，默认不做）。
- 平台角色不变。

### 3. 配额分层（FR-TEN-015）
- 子 Team 配额字段 ≤ 父 Team 有效配额（设置时校验）。
- 预留算法：`SELECT ... FOR UPDATE` 按 `path` 顺序锁定 `[root, ..., parent, self]` 的 Team 行 → 对每个被锁 Team 计算其 subtree 聚合用量（`WHERE path LIKE T.path || '%'`，`path` 前缀索引）→ 全部通过才插入。锁顺序全局一致（root 优先）→ 无死锁；根行成为同一棵树内创建/启动操作的串行化点，在 C-015 规模下可接受（单棵树创建频率 ≪ 10/s）。P2 可引入物化计数器表缓解。
- 用量归属不变：资源计入其直接 Team；祖先看到聚合。

### 4. 设置继承（FR-TEN-019）
- 有效设置 = child ?? parent ?? … ?? platform。
- 上限类字段子不得超过父有效值；集群绑定/选择器/隔离级别只能收窄。

### 5. 生命周期（FR-TEN-018, SM-Team）
- 归档**级联**到子树（同一事务）；子 Team 不能在父归档时单独恢复。
- 删除要求子 Team 全部已删除（自底向上，`TEAM_HAS_CHILDREN`）[Assumption，OQ-025：是否改为级联删除]。
- 移动（reparent）P2：需同时持有源与目标父的管理权，防环、深度、配额重校验。

### 6. 运行时映射
- 每个 Team（含子 Team）仍各自一个 namespace（per-team 策略不变）；`boundClusterIds`/隔离级别从祖先继承并只能收窄（INV-RT-004 的 Team 侧输入改为有效值）。

## 后果

- 正面：满足嵌套与委派管理；单聚合、单 `teamId` 所有权不变，下游子系统（workspace/runtime/storage/gateway）几乎不受影响——它们只消费"有效设置/有效角色"；审计可解释（`via`）。
- 负面：授权判定多一次祖先查询（缓存缓解）；配额预留需锁定祖先链（根行热点，受 C-015 约束可接受）；归档级联与删除顺序增加 UX 约束；K8s namespace 数 = Team 数（≤ 1,000，可接受）。
- 需要同步的工件：FR-TEN-013~019、INV-TEN-009~013、SM-Team、tenancy spec/interfaces、UC-021/022、AC-TEN-013~018、FS-026/027、traceability、MS-02 范围。

## 补充（0.3.0）：OQ 裁决确认

用户于 2026-10-10 确认以下默认假设，相应 `[Assumption]` 标注改为已决，决策内容不变：

- OQ-027：`slug` 全局唯一（§1）。
- OQ-026：不支持对特定用户在子 Team 显式拒绝（§2）。
- OQ-025：删除不级联，要求子 Team 先删除（`TEAM_HAS_CHILDREN`）；归档级联（§5）。

## 补充（0.3.4）：运行时 namespace 不再按 Team 划分

[ADR-0018](ADR-0018-shard-unified-partition.md)（用户裁决 OQ-043）改为一个 Shard 一个 namespace，同一 Shard 的各 Team 共用该 namespace 并按 Team 标签隔离；因此 §后果中"每个 Team（含子 Team）各自一个 namespace"不再成立，§1 中 `slug` 全局唯一的理由只剩 SSH 用户名 `<wsId>#<teamSlug>` 需要全局可寻址（OQ-027 的结论不变）。`boundClusterIds`/隔离级别从祖先继承并只能收窄的规则不变，INV-RT-004 改为按所选 Shard 的隔离能力判定。

## 补充（0.3.6）：SSH 用户名与 slug 全局唯一的理由；INV-RT-004

上游：评审发现 ARCH-038、PR-024。

- SSH 用户名统一为 `{wsId}`（ADR-0005 决策 5、FR-NET-005、仓库 AGENTS.md"SSH usernames parse it [ULID]"）；`<wsId>#<teamSlug>` 写法删除（工作空间 ID 全局唯一，Team slug 不提供额外寻址价值）。
- 因此 §1 中 `slug` 全局唯一的两条理由（namespace 名与 SSH 用户名）都已不再成立。OQ-027 的结论（全局唯一）不变，理由改为：控制台 URL、API 路径与 CLI 以 slug 寻址 Team 时无需父 Team 上下文，且 Team 移动（FR-TEN-016）不改变其寻址键。
- 0.3.4 补充中"INV-RT-004 改为按所选 Shard 的隔离能力判定"以 ADR-0018 补充 0.3.6 §6 为准：Shard 不声明隔离能力，`isolationLevel` 由专属 WorkspaceClass 与 Cluster 绑定执行。
