# ADR-0003：多租户隔离模型

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**§租户层级 与 决策第 5 条 superseded by [ADR-0010](ADR-0010-team-hierarchy.md)**（2026-10-10，用户裁决 OQ-003）；**决策第 3 条中"`shared` = R2 per-team namespace"与 `namespaceStrategy` superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（2026-10-10，用户裁决 OQ-043：弱隔离，一个 Shard 一个 namespace）。其余部分仍有效；**0.3.7：`dedicated-nodes` 隔离级别删除**（用户 2026-10-16 裁决，见文末补充与 ADR-0018 补充 0.3.7 §5）；**0.3.8：决策 3 的分级运行时隔离（`isolationLevel`，含 `dedicated-cluster`/R4）整体删除**（用户 2026-10-17 裁决，见文末补充） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-TEN-001~012, FR-RT-005, NFR-ISO-001~004, NFR-SEC-004, C-010, G-005, A-009, NG-008 |

## 背景

用户要求多 Team 并存，用户在不同 Team 有不同角色。需决定：租户单元是什么；数据层如何隔离；运行时如何隔离；个人工作空间如何归属；是否需要 Team 之上的 Organization。

## 决策驱动因素

1. 用户在多个 Team 中角色独立（FR-TEN-005）。
2. 配额与审计以 Team 为单位。
3. 数据层既要隔离又要让 platform-admin 全局管理。
4. 运行时隔离强度需要分级：共享集群成本低，专属集群合规强（NFR-ISO-003）。
5. 简单性：避免"个人 vs 团队"双轨模型（A-009）。

## 备选方案

### 数据层

| 方案 | 说明 | 评估 |
|---|---|---|
| D1 每 Team 一个数据库/schema | 物理隔离 | 运维成本随 Team 数线性增长；跨 Team 查询困难；1,000 Team 不可行 |
| D2（选定）共享表 + `team_id` 列 + Repository 层强制作用域 | 逻辑隔离 | 简单、可扩展；风险是漏加条件 → 用 Repository 层统一注入 + 静态检查 + 测试（INV-TEN-008） |
| D3 PostgreSQL Row Level Security | 数据库强制 | 与连接池/应用角色切换的配合复杂；可作为 D2 的纵深防御（P2 评估） |

### 运行时层

| 方案 | 说明 | 评估 |
|---|---|---|
| R1 所有工作空间同一 namespace | 最简 | 无 Team 级 NetworkPolicy/ResourceQuota 边界；不满足 C-010 的清晰边界 |
| R2（默认）per-team namespace | 每 Team 一个 namespace，NetworkPolicy 默认拒绝跨 namespace 与同 namespace 工作空间互访 | 平衡；可叠加 K8s ResourceQuota 做第二道配额 |
| R3 per-workspace namespace | 最强 K8s 内隔离 | namespace 数量 = 工作空间数（5 万）压力大；作为可选策略 |
| R4 Team 专属节点池 / 专属集群 | 物理隔离 | 合规场景；通过 `isolationLevel` + `boundClusterIds` 支持 |

### 租户层级

| 方案 | 评估 |
|---|---|
| 平台 → Team（选定，NG-008） | 满足用户描述；简单 |
| 平台 → Organization → Team | 更贴近大企业，但模型与 RBAC 复杂度翻倍；留 OQ-003，模型中 Team 预留 `parentId?` 字段以便未来加入 |

### 个人工作空间归属

| 方案 | 评估 |
|---|---|
| 个人 Team（选定，A-009） | 所有资源统一有 `teamId`；配额/审计一致；代价是每用户多一个 Team 行 |
| Workspace 可无 Team（ownerUserId 直属） | 双轨，所有查询需处理 `teamId IS NULL`，容易出错 |

## 决策

1. **租户单元 = Team**；平台级角色独立于 Team 角色（FR-TEN-004）。
2. 数据层 **D2**：所有租户表带 `team_id`；Repository 层 API 签名强制传入 `TenantScope`（`TeamScope(teamId)` 或审计过的 `GlobalScope`）；CI 静态检查禁止裸 SQL 访问租户表。
3. 运行时隔离分级 `isolationLevel`：`shared`（R2，默认）/ `dedicated-nodes`（R2 + 节点选择与污点）/ `dedicated-cluster`（R4）。Provider 通过 `GetCapabilities` 声明支持级别，调度器校验（INV-RT-004）。`namespaceStrategy` 作为 Provider 参数（`per-team` 默认、`per-workspace` 可选）。
4. 个人 Team（`kind: PERSONAL`）；平台策略可关闭。
5. ~~不引入 Organization；Team 表预留 `parent_team_id NULL` 列但不实现任何语义。~~ **superseded by ADR-0010**：Team 可嵌套成树，`parent_team_id` 具备完整语义（继承、配额分层、级联归档）。

## 后果

- 正面：单一所有权模型（INV-TEN-003）；配额与审计实现简单；隔离可按 Team 付费/合规需要升级。
- 负面：`team_id` 遗漏是最大的风险 → 必须有静态检查 + 跨租户越权测试套件（AC 覆盖）；per-team namespace 需要 Agent 有 namespace 创建权限（集群 RBAC 文档化）。
- 若未来需要 Organization，影响：Role/Quota/Settings 的继承、slug 命名空间、UI；预留列降低迁移成本但不消除。

## 补充（0.3.4）：运行时隔离改为 Shard namespace + 标签隔离

用户 2026-10-10 裁决（OQ-043）接受弱隔离：一个 Shard 对应一个 namespace，同一 Shard 的所有 Team 共用该 namespace（[ADR-0018](ADR-0018-shard-unified-partition.md) §10）。这在 Shard 粒度上采用了本 ADR 曾否决的 R1，否决理由（缺少 Team 级 namespace 边界、ResourceQuota 二道防线与 K8s 强制的引用边界）作为已接受的降级记入 ADR-0018 §后果。`isolationLevel` 改为：`shared`（Shard namespace + 按 Team 标签的 NetworkPolicy + Provider 层引用校验 INV-RT-011，默认）/ `dedicated-nodes` / `dedicated-cluster`；`per-workspace` namespace 选项取消。C-010 的"工作空间之间默认拒绝互访"仍由 NetworkPolicy 保证；"per-team namespace 需要 Agent 有 namespace 创建权限"这一负面后果随之消失（Agent 不再创建 namespace）。

## 补充（0.3.7）：删除 `dedicated-nodes`

用户 2026-10-16 裁决（评审 PR-032、REL-043）："没有这种设计，删除此类表达"。决策 3 与 0.3.4 补充中的 `dedicated-nodes`（R2 + 节点选择与污点）删除：它没有节点池归属、兄弟 Team 共用与后续变更的设计支撑。`isolationLevel` 只保留 `shared` 与 `dedicated-cluster`（R4，以 Cluster 绑定执行，变更时重新校验，NFR-ISO-003）。决策 3 中"Provider 通过 `GetCapabilities` 声明支持级别"一句同时作废：隔离级别由控制面的调度与设置校验执行，Provider 与 Shard 不声明隔离能力（ADR-0018 补充 0.3.6 §6）。

## 补充（0.3.8）：删除 `dedicated-cluster` 与 `isolationLevel`

上游：用户 2026-10-17 裁决（针对评审 REL-043、ARCH-055、PR-040）："问题不成立，dedicated-cluster 概念需要整体删除"。本补充只追加；与决策 3、0.3.4 补充与 0.3.7 补充冲突之处以本补充为准。

1. **删除**：决策 3 的"运行时隔离分级 `isolationLevel`"整体删除。0.3.7 删除 `dedicated-nodes` 后它只剩 `shared` 与 `dedicated-cluster`；本次删除 `dedicated-cluster`（R4 作为可选策略）后只剩 `shared`，字段 `TeamSettings.isolationLevel`、其序关系与继承规则、`SETTING_ISOLATION_CLUSTER_MISMATCH`、`ISOLATION_COMMITMENT_VIOLATION`、tenancy 的 `IsolationCommitments` 一并删除。平台对所有 Team 只提供一种运行时隔离：Shard 作用域内按 Team 标签的弱隔离（0.3.4 补充、ADR-0018 §10，OQ-043）。
2. **保留 Cluster–Team 绑定，但只作调度范围**：Cluster 侧 `boundTeamIds` 与 Team 侧 `boundClusterIds` 来自独立的用户裁决 OQ-008（"支持 Team 级 BYO Cluster"，2026-10-10），早于并独立于 `dedicated-cluster`，因此保留。它们只决定调度器为新的工作空间选择哪些 Cluster：修改只影响此后的调度，不追溯已绑定 Shard 的工作空间，平台不据此作任何隔离承诺，也不在修改时做承诺校验。需要物理隔离的部署方可以自行把某个 Cluster 只绑定给某些 Team，但这一用法的隔离效果由部署方负责、平台不对外宣称。
3. **备选与理由**：评审给出的修复（扩大承诺校验到追加无关 Team、为两条写路径加跨模块锁、向 Team 管理员展示共用范围、定义 Cluster 退役后的处理）都在加固一个用户判定为不需要的承诺；删除概念使这些问题不再适用，并去掉一个跨 runtime 与 tenancy 的不变量及其序列化点。代价：平台不再提供"专属集群"这一可选卖点，合规场景只能依赖部署方的绑定配置与审计。
4. **后果**：OQ-057（是否展示实际生效的隔离级别）不再适用；ADR-0010 中"隔离级别从祖先继承并只能收窄"与补充 0.3.6 中关于隔离级别执行口径的语句、ADR-0018 §10 末项与补充 0.3.6 §6、0.3.7 §5 中关于 `dedicated-cluster` 的部分，均由本补充取代。

需同步的工件：G-005 取舍原则、FR-TEN-008/019、FR-RT-004/005、NFR-ISO-003、INV-RT-004、domain-model（TeamSettings、Cluster、OWN-07、§7）、tenancy spec/interfaces、runtime interfaces（`UpdateCluster`）、workspace spec §5.2、ADR-0020 §3、AC-NFR-ISO-003、traceability §6.1、T-TEN-04、README（OQ-057、OQ-048）。
