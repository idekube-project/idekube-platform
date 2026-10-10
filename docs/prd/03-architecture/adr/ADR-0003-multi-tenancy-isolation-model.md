# ADR-0003：多租户隔离模型

| 项目 | 值 |
|---|---|
| 状态 | proposed；**§租户层级 与 决策第 5 条 superseded by [ADR-0010](ADR-0010-team-hierarchy.md)**（2026-10-10，用户裁决 OQ-003）；**决策第 3 条中"`shared` = R2 per-team namespace"与 `namespaceStrategy` superseded by [ADR-0018](ADR-0018-shard-unified-partition.md)**（2026-10-10，用户裁决 OQ-043：弱隔离，一个 Shard 一个 namespace）。其余部分仍有效 |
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
