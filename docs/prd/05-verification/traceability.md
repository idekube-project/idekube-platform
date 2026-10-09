# 追溯矩阵

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 追溯矩阵 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | 全部上游文档（00 → 05） |

> 追溯链：用户目标 UG → 目标 G → 功能/非功能需求 FR/NFR → 用例 UC → 领域（实体/SM/INV）→ 架构 ADR → 子系统 → 接口 → 验收 AC / 失败场景 FS → 里程碑 MS。
> 本文档由人工维护，每次需求变更后重跑一致性检查（§6）。

## 1. 目标 → 需求

| 目标 | UG | 主要 FR | 主要 NFR |
|---|---|---|---|
| G-001 水平可扩展控制面 | UG-06 | FR-ADM-007 | NFR-SCA-001~005, NFR-AVL-004/005 |
| G-002 可插拔身份源 | UG-03 | FR-IAM-001~003, 007, 009 | NFR-SEC-007 |
| G-003 完整生命周期 | UG-01, 02 | FR-WS-001~006, 012, 014, 016~018 | NFR-PERF-001/002/005/006, NFR-AVL-006/007 |
| G-004 RuntimeProvider 抽象 | UG-03, 07 | FR-RT-001~012 | NFR-PORT-001/004 |
| G-005 多 Team RBAC | UG-04 | FR-TEN-001~012 | NFR-ISO-001~004, NFR-SEC-003 |
| G-006 模块化可插拔 | UG-07 | FR-PLG-001~006, FR-IAM-002, FR-RT-001, FR-STO-004, FR-SCM-001, FR-OBS-001 | NFR-PORT-001 |
| G-007 安全接入 | UG-01 | FR-NET-001~010, FR-WS-009 | NFR-SEC-001/004/005/009, NFR-AVL-002 |
| G-008 可审计 | UG-05 | FR-OBS-001, 006, FR-IAM-013, FR-TEN-012, FR-WS-019 | NFR-OBS-003 |
| G-009 一键本地 | 社区 | FR-RT-011, FR-ADM-001 | NFR-OPS-001 |
| G-010 声明式项目配置 | UG-01 | FR-WS-011, FR-SCM-003/004 | — |
| G-011 气隙友好 | UG-03 | FR-ADM-001, FR-RT-007, FR-STO-004 | NFR-PORT-002 |

## 2. 功能需求 → 用例 → 子系统 → ADR → 验收 → 里程碑

| FR | UC | 子系统 | 领域 | ADR | AC | MS |
|---|---|---|---|---|---|---|
| FR-IAM-001 | UC-001, 013 | identity | IdentityProvider | ADR-0002 | AC-IAM-001 | MS-01 |
| FR-IAM-002 | UC-013, 017 | identity, plugin-framework | — | ADR-0002, 0007 | AC-IAM-002 | MS-01 |
| FR-IAM-003 | UC-002, 013 | identity | Identity, INV-IAM-001/002 | ADR-0002 | AC-IAM-003 | MS-01 |
| FR-IAM-004 | UC-002 | identity | Session, INV-IAM-005 | ADR-0004 | AC-IAM-004 | MS-01 |
| FR-IAM-005 | UC-010 | identity | PAT | ADR-0009 | AC-IAM-005 | MS-01 |
| FR-IAM-006 | UC-001 | identity | — | ADR-0002 | AC-IAM-006 | MS-01 |
| FR-IAM-007 | UC-002 | identity | User | ADR-0002 | AC-IAM-007 | MS-01 |
| FR-IAM-008 | UC-015 | identity, tenancy, workspace, gateway | SM-User, INV-IAM-003 | — | AC-IAM-008, FS-014 | MS-01 |
| FR-IAM-009 | UC-002 | identity, tenancy | Membership(source) | ADR-0002 | AC-IAM-009 | MS-02 |
| FR-IAM-010 | — | identity | — | — | **缺 AC（P2）** | MS-03 |
| FR-IAM-011 | UC-010 | identity, gateway | SSHPublicKey | ADR-0005 | AC-IAM-011 | MS-01 |
| FR-IAM-012 | UC-003 | identity, runtime | ServiceIdentity, INV-IAM-006 | ADR-0001 | AC-IAM-012 | MS-01 |
| FR-IAM-013 | UC-002 | identity, observability | AuditEvent | — | AC-IAM-013 | MS-01 |
| FR-TEN-001 | UC-004 | tenancy | Team, SM-Team | ADR-0003 | AC-TEN-001 | MS-01 |
| FR-TEN-002 | UC-004 | tenancy, workspace | Membership, INV-TEN-002 | ADR-0003 | AC-TEN-002 | MS-01 |
| FR-TEN-003 | UC-004, 005, 009, 012 | tenancy | Role | ADR-0009 | AC-TEN-003 | MS-01 |
| FR-TEN-004 | UC-001, 012 | tenancy | PlatformRoleBinding | ADR-0009 | AC-TEN-004 | MS-01 |
| FR-TEN-005 | UC-004 | tenancy | INV-TEN-001 | ADR-0003 | AC-TEN-005 | MS-01 |
| FR-TEN-006 | UC-011 | tenancy, workspace | Quota, INV-TEN-007 | ADR-0003, 0004 | AC-TEN-006, FS-007 | MS-01 |
| FR-TEN-007 | UC-002 | tenancy, identity | INV-TEN-005/006 | ADR-0003 | AC-TEN-007 | MS-01 |
| FR-TEN-008 | UC-004, 007, 009 | tenancy | TeamSettings | ADR-0003 | AC-TEN-008 | MS-01 |
| FR-TEN-009 | — | tenancy | Role | ADR-0009 | **缺 AC（P2）** | MS-03 |
| FR-TEN-010 | 全部 | tenancy | INV-TEN-003 | ADR-0003 | AC-TEN-010 | MS-01 |
| FR-TEN-011 | UC-019 | tenancy, workspace | SM-Team | — | AC-TEN-011 | MS-02 |
| FR-TEN-012 | UC-004 | tenancy, observability | — | — | AC-TEN-012 | MS-01 |
| FR-TEN-013 | UC-021 | tenancy | Team(parent/path/depth), INV-TEN-009/010, SM-Team | ADR-0010 | AC-TEN-013 | MS-01(schema)/MS-02 |
| FR-TEN-014 | UC-021 | tenancy | INV-TEN-013 | ADR-0009(补充), ADR-0010 | AC-TEN-014 | MS-02 |
| FR-TEN-015 | UC-022 | tenancy, workspace | INV-TEN-011 | ADR-0010 | AC-TEN-015, FS-026 | MS-02 |
| FR-TEN-016 | — | tenancy | INV-TEN-009 | ADR-0010 | AC-TEN-016, FS-026 | MS-03 |
| FR-TEN-017 | UC-021 | tenancy, observability | OWN-11 | ADR-0010 | AC-TEN-017 | MS-02 |
| FR-TEN-018 | UC-019, 021 | tenancy, workspace | INV-TEN-012, SM-Team | ADR-0010 | AC-TEN-018, FS-027 | MS-02 |
| FR-TEN-019 | UC-021 | tenancy, workspace(scheduler) | OWN-12 | ADR-0010 | AC-TEN-019 | MS-02 |
| FR-WS-001 | UC-005, 008 | workspace, scm, tenancy | Workspace, SM-Workspace T1 | ADR-0006, 0008 | AC-WS-001 | MS-01 |
| FR-WS-002 | UC-006 | workspace, runtime | T8/T10/T11 | ADR-0006 | AC-WS-002 | MS-01 |
| FR-WS-003 | UC-007 | workspace | T8, FR-WS-017 | ADR-0006 | AC-WS-003 | MS-01 |
| FR-WS-004 | UC-016 | workspace, storage | T19–T22 | — | AC-WS-004 | MS-01 |
| FR-WS-005 | UC-008 | workspace, storage, runtime | Snapshot, SM-Snapshot | — | AC-WS-005 | MS-02 |
| FR-WS-006 | UC-020 | workspace, storage | T12–T17, INV-WS-006/007 | — | AC-WS-006, FS-010 | MS-02 |
| FR-WS-007 | UC-005 | workspace, tenancy | WorkspaceClass, INV-WS-011 | — | AC-WS-007 | MS-01 |
| FR-WS-008 | UC-005 | workspace | EnvVar | — | AC-WS-008 | MS-01 |
| FR-WS-009 | UC-009 | workspace, gateway | PortExposure | ADR-0005 | AC-WS-009 | MS-01/02 |
| FR-WS-010 | UC-005 | workspace | — | ADR-0004, 0008 | AC-WS-010 | MS-01 |
| FR-WS-011 | UC-005 | workspace, runtime(supervisor) | WorkspaceConfig | — | AC-WS-011 | MS-01 |
| FR-WS-012 | UC-006 | workspace | INV-WS-002/012 | ADR-0006 | AC-WS-012 | MS-01 |
| FR-WS-013 | — | workspace | — | — | **缺 AC（P2）** | MS-03 |
| FR-WS-014 | UC-020 | workspace | INV-WS-009 | — | AC-WS-014 | MS-02 |
| FR-WS-015 | UC-005 | workspace, plugin-framework | IDE | ADR-0007 | AC-WS-015 | MS-01 |
| FR-WS-016 | — | workspace | T8 | — | AC-WS-016 | MS-02 |
| FR-WS-017 | UC-007 | workspace, runtime | Condition Unreachable | ADR-0001 | AC-WS-017, FS-005 | MS-01 |
| FR-WS-018 | UC-005 | workspace | FAILED, T3/T5/T7 | — | AC-WS-018, FS-003 | MS-01 |
| FR-WS-019 | 全部 | workspace, observability | 领域事件 | ADR-0004 | AC-WS-019 | MS-01 |
| FR-WS-020 | UC-005 | workspace, runtime | workspace_events | — | AC-WS-020 | MS-01 |
| FR-RT-001 | UC-017 | runtime | RuntimeProvider | ADR-0001 | AC-RT-001 | MS-01 |
| FR-RT-002 | UC-005 | runtime | — | ADR-0001 | AC-RT-002 | MS-01 |
| FR-RT-003 | UC-003 | runtime | Cluster, SM-Cluster | ADR-0001 | AC-RT-003 | MS-01 |
| FR-RT-004 | UC-005, 006 | workspace(scheduler), runtime | INV-RT-003/004, INV-WS-005 | ADR-0003 | AC-RT-004 | MS-01/02 |
| FR-RT-005 | UC-005 | runtime | INV-RT-005 | ADR-0003 | AC-RT-005 | MS-01 |
| FR-RT-006 | UC-005 | runtime | — | ADR-0001 | AC-RT-006 | MS-01 |
| FR-RT-007 | UC-005 | runtime | RegistryCredential | — | AC-RT-007 | MS-01 |
| FR-RT-008 | UC-014 | runtime, workspace | INV-RT-001/002 | ADR-0006 | AC-RT-008, FS-006, FS-012 | MS-01 |
| FR-RT-009 | UC-014 | runtime | SM-Cluster | — | AC-RT-009 | MS-02 |
| FR-RT-010 | — | runtime | WorkspaceClass.extendedResources | — | **缺 AC（P2）** | MS-03 |
| FR-RT-011 | — | runtime | — | ADR-0001 | AC-RT-011 | MS-02 |
| FR-RT-012 | UC-003, 014 | runtime | SM-Cluster | ADR-0001 | AC-RT-012, FS-001 | MS-01 |
| FR-NET-001 | UC-005 | gateway | — | ADR-0005 | AC-NET-001 | MS-01 |
| FR-NET-002 | — | gateway | — | ADR-0005 | AC-NET-002 | MS-02 |
| FR-NET-003 | UC-005, 009 | gateway, identity, tenancy | INV-WS-010 | ADR-0005, 0009 | AC-NET-003 | MS-01 |
| FR-NET-004 | UC-009 | gateway | — | ADR-0005 | AC-NET-004 | MS-02 |
| FR-NET-005 | UC-010 | gateway, runtime(supervisor) | — | ADR-0005 | AC-NET-005 | MS-01 |
| FR-NET-006 | UC-010 | gateway, CLI | — | ADR-0005 | AC-NET-006 | MS-02 |
| FR-NET-007 | UC-001 | gateway | — | ADR-0005 | AC-NET-007 | MS-01 |
| FR-NET-008 | UC-003 | gateway, runtime | Cluster.gatewayMode | ADR-0001, 0005 | AC-NET-008, FS-025 | MS-01/02 |
| FR-NET-009 | — | gateway | — | — | AC-NET-009 | MS-02 |
| FR-NET-010 | UC-014 | gateway | — | ADR-0005 | AC-NET-010, FS-013 | MS-01 |
| FR-STO-001 | UC-005 | storage, runtime | Volume, INV-STO-001 | ADR-0001 | AC-STO-001 | MS-01 |
| FR-STO-002 | UC-008 | storage, runtime | Snapshot | — | AC-STO-002 | MS-02 |
| FR-STO-003 | UC-020 | storage, workspace | INV-WS-007 | — | AC-STO-003 | MS-02 |
| FR-STO-004 | UC-017 | storage, plugin-framework | SnapshotStore | ADR-0007 | AC-STO-004 | MS-02 |
| FR-STO-005 | UC-016 | storage | INV-STO-003 | — | AC-STO-005 | MS-02 |
| FR-STO-006 | UC-011 | storage, observability | UsageRecord | — | AC-STO-006 | MS-02 |
| FR-STO-007 | — | storage | — | — | AC-STO-007（含归档原子性） | MS-02 |
| FR-SCM-001 | UC-005 | scm | SCMConnection | ADR-0007 | AC-SCM-001 | MS-01 |
| FR-SCM-002 | UC-005 | scm, runtime(supervisor) | SCMAuthorization | — | AC-SCM-002, FS-017 | MS-01 |
| FR-SCM-003 | UC-005 | scm | Project | — | AC-SCM-003 | MS-01 |
| FR-SCM-004 | UC-005 | scm | StartContext | — | AC-SCM-004 | MS-01 |
| FR-SCM-005 | — | scm | — | — | AC-SCM-005 | MS-02 |
| FR-SCM-006 | — | scm | DeployKey | — | AC-SCM-006 | MS-02 |
| FR-OBS-001 | UC-012 | observability | AuditEvent, INV-OBS-001/002 | ADR-0004 | AC-OBS-001, FS-018 | MS-01 |
| FR-OBS-002 | UC-014 | 全部 | — | — | AC-OBS-002 | MS-01 |
| FR-OBS-003 | — | 全部 | — | — | AC-OBS-003 | MS-01 |
| FR-OBS-004 | — | 全部 | — | ADR-0001 | AC-OBS-004 | MS-02 |
| FR-OBS-005 | UC-011 | observability | UsageRecord, INV-OBS-004 | — | AC-OBS-005 | MS-02 |
| FR-OBS-006 | UC-012 | observability | — | ADR-0009 | AC-OBS-006 | MS-02 |
| FR-OBS-007 | UC-001, 018 | 全部 | — | — | AC-OBS-007 | MS-01 |
| FR-OBS-008 | UC-007 | observability, workspace | — | ADR-0007 | AC-OBS-008 | MS-01/02 |
| FR-PLG-001 | UC-017 | plugin-framework | ExtensionPoint | ADR-0007 | AC-PLG-001 | MS-01 |
| FR-PLG-002 | UC-017 | plugin-framework | INV-PLG-001 | ADR-0007 | AC-PLG-002 | MS-01 |
| FR-PLG-003 | UC-013, 017 | plugin-framework | SM-Plugin | ADR-0007 | AC-PLG-003 | MS-02 |
| FR-PLG-004 | UC-001 | plugin-framework | — | ADR-0007 | AC-PLG-004 | MS-01 |
| FR-PLG-005 | UC-013 | plugin-framework | INV-PLG-002/003 | ADR-0007 | AC-PLG-005, FS-019 | MS-02 |
| FR-PLG-006 | UC-017 | plugin-framework | — | ADR-0007 | AC-PLG-006 | MS-02 |
| FR-ADM-001 | UC-001 | 全部 | — | — | AC-ADM-001 | MS-01 |
| FR-ADM-002 | UC-001 | workspace | WorkspaceClass | — | AC-ADM-002 | MS-01 |
| FR-ADM-003 | UC-004, 011 | tenancy | platform_policies | — | AC-ADM-003 | MS-01 |
| FR-ADM-004 | 全部 | console | — | ADR-0008 | AC-ADM-004 | MS-01/02 |
| FR-ADM-005 | UC-010 | CLI | — | ADR-0008 | AC-ADM-005 | MS-01 |
| FR-ADM-006 | UC-015 | identity | SM-User | — | AC-ADM-006 | MS-01 |
| FR-ADM-007 | UC-018 | 全部 | — | ADR-0004 | AC-ADM-007 | MS-02 |

## 3. 非功能需求 → 架构 → 验收/失败场景

| NFR | ADR / 机制 | AC / FS |
|---|---|---|
| NFR-SCA-001 | ADR-0004（无状态）, ADR-0006（分片） | AC-NFR-SCA-001 |
| NFR-SCA-002 | ADR-0006 | AC-NFR-SCA-002 |
| NFR-SCA-003/004 | ADR-0005, 0008 | AC-NFR-PERF-003/004 |
| NFR-SCA-005 | ADR-0003（team_id 前导索引） | RV |
| NFR-AVL-001 | 部署文档 | 监控 |
| NFR-AVL-002 | ADR-0005（缓存） | AC-NET-010, FS-013 |
| NFR-AVL-003 | ADR-0001 | AC-RT-012, FS-001 |
| NFR-AVL-004 | ADR-0004, 0006 | AC-NFR-AVL-004 |
| NFR-AVL-005 | ADR-0006（幂等） | AC-NFR-AVL-005, FS-008 |
| NFR-AVL-006 | INV-WS-007 | AC-STO-007, FS-010 |
| NFR-AVL-007 | INV-WS-008 | AC-NFR-AVL-007, FS-004 |
| NFR-SEC-001 | 架构 §3 信任边界 | ST |
| NFR-SEC-002 | 信封加密, KeyProvider | AC-NFR-SEC-002 |
| NFR-SEC-003 | ADR-0009 | AC-TEN-003, AC-NET-003 |
| NFR-SEC-004 | ADR-0003, runtime §5.2 | AC-NFR-SEC-004, AC-RT-005 |
| NFR-SEC-005 | identity spec | AC-IAM-012 |
| NFR-SEC-006 | 发布流程 | RV（MS-03） |
| NFR-SEC-007 | identity/gateway 限流 | AC-NFR-SEC-007 |
| NFR-SEC-008 | observability 脱敏 | AC-OBS-003 |
| NFR-SEC-009 | ADR-0005（cookie 作用域） | AC-NFR-SEC-009, AC-NET-003 |
| NFR-OBS-001~004 | observability | AC-OBS-001/002, AC-WS-010 |
| NFR-ISO-001 | ADR-0003 | AC-NFR-ISO-001 |
| NFR-ISO-002 | tenancy §5 | AC-TEN-006, FS-007 |
| NFR-ISO-003 | ADR-0003 | AC-RT-004（部分）, **缺专门 AC（dedicated-cluster）** |
| NFR-ISO-004 | gateway 限流, class limits | AC-NET-009 |
| NFR-PERF-001~006 | — | AC-NFR-PERF-*, AC-STO-002 |
| NFR-OPS-001~007 | — | AC-NFR-OPS-001/006, AC-ADM-001/007, **NFR-OPS-004 备份恢复缺 AC（MT, MS-02）** |
| NFR-PORT-001~005 | ADR-0001, 0007 | AC-NFR-PORT-001/002, AC-RT-002 |

## 4. 不变量 → 执行位置 → 验收

| INV 组 | 执行位置（子系统） | AC |
|---|---|---|
| INV-TEN-* | tenancy（DB 约束 + Reserve 事务 + 树操作事务） | AC-INV-TEN-001, AC-INV-TEN-002, AC-TEN-006/010/013/015/018 |
| INV-IAM-* | identity | AC-INV-IAM-001, AC-IAM-012 |
| INV-WS-* | workspace（Reconciler 守卫 + DB 部分唯一索引） | AC-INV-WS-001, AC-WS-012 |
| INV-RT-* | runtime（Resync）+ workspace Scheduler | AC-INV-RT-001, AC-RT-005/008 |
| INV-STO-* | storage | AC-INV-STO-001 |
| INV-OBS-* | observability | AC-INV-OBS-001 |
| INV-PLG-* | plugin-framework + CI | AC-INV-PLG-001 |

## 5. 用例 → 失败场景覆盖

| UC | 相关 FS |
|---|---|
| UC-003 | FS-002 |
| UC-005 | FS-003, 004, 007, 008, 017 |
| UC-006 | FS-009 |
| UC-007 | FS-005 |
| UC-008 | FS-015, 016 |
| UC-011 | FS-007, 023 |
| UC-013 | FS-019, 020 |
| UC-014 | FS-001, 011, 022, 024, 025 |
| UC-015 | FS-014 |
| UC-016 | FS-012 |
| UC-018 | FS-008, 021 |
| UC-020 | FS-010 |
| UC-021 | FS-027 |
| UC-022 | FS-026 |

## 5.1 0.2.0 变更影响（OQ-003 / OQ-006 / OQ-022 裁决）

| 变更 | 受影响 ID |
|---|---|
| Team 嵌套（OQ-003） | G-005, NG-008, FR-TEN-013~019, UC-021/022, Team 实体/OWN-10~12, SM-Team, INV-TEN-009~013, ADR-0003(部分 superseded), ADR-0009(补充), ADR-0010(新), tenancy spec/interfaces, AC-TEN-013~019, AC-INV-TEN-002, FS-026/027, MS-01/02/03 范围, T-TEN-07~10 |
| 规模确认（OQ-006） | A-002 → C-015, NFR-SCA-002 来源, ADR-0004 Revisit Trigger |
| 实施方式为 AI 代理（OQ-022） | milestones.md（移除时长/人力）, implementation-plan.md（粒度等级、代理约定、任务卡要素） |

## 6. 一致性检查结果（本轮）

| 检查 | 结果 |
|---|---|
| 每条 P0 FR 有 ≥ 1 UC | 通过（FR-OBS-003、FR-ADM-001 等横切需求以"全部"标注） |
| 每条 P0 FR 有 ≥ 1 AC | 通过 |
| 每条 P1/P2 FR 有 AC | **4 条 P2 缺 AC**：FR-IAM-010, FR-TEN-009, FR-WS-013, FR-RT-010（计划 MS-03 补齐） |
| 每条 NFR 有 AC/FS 或 RV | **2 处缺口**：NFR-ISO-003（dedicated-cluster 专门 AC）、NFR-OPS-004（备份恢复 MT） |
| 每个 ADR 被 ≥ 1 FR/NFR 引用 | 通过 |
| 每个子系统被 ≥ 1 FR 覆盖且无所有权重叠 | 通过；注意：Snapshot API 门面在 workspace，元数据所有权在 storage（已在两份 spec 中声明） |
| 每条 INV 有执行层与 AC | 通过 |
| 状态机转换 ↔ FR | 通过（T1–T22 均有 FR 引用） |
| 矛盾检查 | 见 domain-model §7；本轮新增：FS-001 中 `stop` 在 UNREACHABLE 时拒绝 vs UC-014 步骤 2 的 P1 排队 → 已以 OQ-020 记录 |

## 7. 待补齐清单

| 项 | 负责层 | 目标里程碑 |
|---|---|---|
| AC for FR-IAM-010 / FR-TEN-009 / FR-WS-013 / FR-RT-010 | 05 | MS-03 规划时 |
| AC for NFR-ISO-003 dedicated-cluster | 05 | MS-02 |
| AC for NFR-OPS-004 备份/恢复演练 | 05 | MS-02 |
| OQ-003（Organization）决策后对 02/03 的影响分析 | 02/03 | 评审后 |
