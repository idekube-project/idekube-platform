# IDEKube Platform — PRD 文档体系

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform PRD 文档体系导航 |
| 状态 | Draft（初稿待评审；0.2.0 已纳入三条 HIGH OQ 裁决；0.3.0 已纳入用户对 §5 的批注裁决；0.3.1 已纳入用户对 PRD 与 AGENTS.md 冲突的裁决；0.3.2 已纳入 OQ-032 等裁决；0.3.3 已纳入权限模型 v2（ADR-0017）；0.3.4 已纳入 Shard 统一分区（ADR-0018，OQ-041~043）；0.3.5 已纳入二进制、子命令、镜像与组件命名统一（ADR-0019），尚未发起评审） |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | 无（根文档） |

## 1. 这是什么

IDEKube Platform 是一个面向企业与团队的**开源云端开发环境平台**（Cloud Development Environment, CDE），对标 Ona（原 Gitpod）、Coder、Eclipse Che。本目录是该系统的**分层 PRD 与设计文档体系**，从愿景一路下推到实施计划，每一层以上一层为输入，并通过稳定标识符（G / C / UC / FR / NFR / INV / SM / ADR / AC / FS / MS / OQ）保持可追溯。

当前所有文档为**初稿待评审**：将由 product-reviewer、principal-architect、reliability-engineer 三位独立审查者评审（见 [reviews/README.md](reviews/README.md)）。

## 2. 阅读顺序

```
00-vision  →  01-requirements  →  02-domain  →  03-architecture  →  04-subsystems  →  05-verification  →  06-execution
 (WHY)          (WHAT)            (WHAT, 精确化)     (HOW, 全局)         (HOW, 局部)        (验证)              (何时/谁)
```

- **第一次阅读**：00 → 01/system-prd → 02/domain-model → 03/architecture → 05/traceability。
- **实现某子系统**：01/functional-requirements（对应模块）→ 02（相关实体与状态机）→ 03/adr（相关 ADR）→ 04/<subsystem>/spec.md 与 interfaces.md → 05/acceptance-criteria。
- **做架构评审**：03 全部 + 05/failure-scenarios + 02/invariants。
- **做可靠性评审**：02/state-machines + 02/invariants + 03/data-flow + 05/failure-scenarios + 01/non-functional-requirements（AVL/OPS）。

## 3. 目录与文档状态表

状态定义：`Draft`（初稿，可大幅变更）/ `Review`（评审中，结构稳定）/ `Stable`（已批准，变更需走变更流程）。

| 层级 | 文档 | 内容摘要 | 状态 | 版本 | 更新日期 |
|---|---|---|---|---|---|
| — | [README.md](README.md) | 导航、状态表、标识符约定、Open Questions | Draft | 0.3.5 | 2026-10-10 |
| 00 | [00-vision/vision.md](00-vision/vision.md) | 产品愿景、问题陈述、利益相关者、用户目标 UG | Draft | 0.3.0 | 2026-10-10 |
| 00 | [00-vision/goals.md](00-vision/goals.md) | 目标 G-xxx 与非目标 NG-xxx | Draft | 0.3.4 | 2026-10-10 |
| 00 | [00-vision/constraints.md](00-vision/constraints.md) | 约束 C-xxx 与假设 A-xxx（含验证方法） | Draft | 0.3.4 | 2026-10-10 |
| 01 | [01-requirements/system-prd.md](01-requirements/system-prd.md) | 系统级 PRD、范围、角色、模块划分、MVP 退出条件 | Draft | 0.3.4 | 2026-10-10 |
| 01 | [01-requirements/functional-requirements.md](01-requirements/functional-requirements.md) | 功能需求 FR-<MOD>-xxx（122 条） | Draft | 0.3.5 | 2026-10-10 |
| 01 | [01-requirements/non-functional-requirements.md](01-requirements/non-functional-requirements.md) | 非功能需求 NFR-<CAT>-xxx（约 48 条） | Draft | 0.3.5 | 2026-10-10 |
| 01 | [01-requirements/use-cases.md](01-requirements/use-cases.md) | 用例 UC-001 ~ UC-026 | Draft | 0.3.4 | 2026-10-10 |
| 02 | [02-domain/domain-model.md](02-domain/domain-model.md) | 限界上下文、实体、关系、所有权、领域事件 | Draft | 0.3.4 | 2026-10-10 |
| 02 | [02-domain/state-machines.md](02-domain/state-machines.md) | SM-Workspace / SM-WorkspaceInstance / SM-User / SM-Team / SM-Cluster / SM-Snapshot / SM-Volume / SM-Shard / SM-OrphanVolume | Draft | 0.3.4 | 2026-10-10 |
| 02 | [02-domain/invariants.md](02-domain/invariants.md) | 不变量 INV-<CTX>-xxx | Draft | 0.3.4 | 2026-10-10 |
| 03 | [03-architecture/system-context.md](03-architecture/system-context.md) | C4 L1 系统上下文、信任边界、部署变体 | Draft | 0.3.5 | 2026-10-10 |
| 03 | [03-architecture/architecture.md](03-architecture/architecture.md) | C4 L2 容器图、组件与二进制/子命令、控制面/数据面、扩展策略、插件机制 | Draft | 0.3.5 | 2026-10-10 |
| 03 | [03-architecture/data-flow.md](03-architecture/data-flow.md) | 登录、创建工作空间、访问 IDE、停止、Agent 注册/主备切换/重连、归档、审计分层、IdP 目录同步、孤儿卷 GC 时序 | Draft | 0.3.5 | 2026-10-10 |
| 03 | [03-architecture/adr/README.md](03-architecture/adr/README.md) | ADR-0001 ~ ADR-0019 索引（均为 proposed；ADR-0001/0002/0003/0005/0006/0009/0010/0011 部分 superseded） | Draft | 0.3.5 | 2026-10-10 |
| 04 | [04-subsystems/identity/](04-subsystems/identity/spec.md) | 身份与认证、IdP 单向同步、用户管理委派（spec + interfaces） | Draft | 0.3.5（spec）/ 0.3.4（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/tenancy/](04-subsystems/tenancy/spec.md) | 租户、Team 树（嵌套）、RBAC（基础角色 + 附加/平台角色绑定、权限并集、授予上界）、配额（分层）、IdP 映射规则 | Draft | 0.3.5（spec）/ 0.3.3（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/workspace/](04-subsystems/workspace/spec.md) | 工作空间生命周期（API + 按 Shard 协调的 Reconciler + Scheduler/Shard 绑定） | Draft | 0.3.4 | 2026-10-10 |
| 04 | [04-subsystems/runtime/](04-subsystems/runtime/spec.md) | RuntimeProvider 抽象、Cluster 与 Shard（统一分区单元）、每 Shard 主备 Agent 与 `shard_leases`、Kubernetes Provider、Supervisor（`run`/`snapshot`） | Draft | 0.3.5（spec）/ 0.3.4（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/gateway/](04-subsystems/gateway/spec.md) | 网络接入网关（每 Shard 一个；HTTP/WS/SSH/tunnel；无匿名访问；运维访问日志） | Draft | 0.3.5（spec）/ 0.3.4（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/storage/](04-subsystems/storage/spec.md) | 卷、快照、归档、SnapshotStore、孤儿卷 GC（按 Shard） | Draft | 0.3.4 | 2026-10-10 |
| 04 | [04-subsystems/scm/](04-subsystems/scm/spec.md) | 项目与代码仓库集成 | Draft | 0.2.0（spec）/ 0.3.3（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/observability/](04-subsystems/observability/spec.md) | 审计（分层持久化）、指标、日志、追踪、用量、通知 | Draft | 0.3.4（spec）/ 0.3.3（interfaces） | 2026-10-10 |
| 04 | [04-subsystems/plugin-framework/](04-subsystems/plugin-framework/spec.md) | 扩展点、`Point[S, T]` 注册表与生成式包装、内置/外部插件、SDK | Draft | 0.3.5（spec）/ 0.3.3（interfaces） | 2026-10-10 |
| 05 | [05-verification/acceptance-criteria.md](05-verification/acceptance-criteria.md) | 验收标准 AC-<MOD>-xxx、AC-NFR-*、AC-INV-* | Draft | 0.3.5 | 2026-10-10 |
| 05 | [05-verification/failure-scenarios.md](05-verification/failure-scenarios.md) | 失败场景 FS-001 ~ FS-045 | Draft | 0.3.4 | 2026-10-10 |
| 05 | [05-verification/traceability.md](05-verification/traceability.md) | 追溯矩阵与一致性检查结果 | Draft | 0.3.5 | 2026-10-10 |
| 06 | [06-execution/milestones.md](06-execution/milestones.md) | 里程碑 MS-00 ~ MS-03 与远期项（无时长/人力，按依赖与退出条件组织） | Draft | 0.3.4 | 2026-10-10 |
| 06 | [06-execution/implementation-plan.md](06-execution/implementation-plan.md) | 粒度等级、面向 AI 代理的实施约定、任务拆解 T-<SUB>-nn、关键路径、风险 | Draft | 0.3.5 | 2026-10-10 |
| — | [reviews/README.md](reviews/README.md) | 评审报告目录说明与格式 | Stable | 0.2.0 | 2026-10-10 |

## 4. 标识符与术语约定

### 4.1 标识符

| 前缀 | 含义 | 权威来源 | 规则 |
|---|---|---|---|
| `UG-xx` | 用户目标 | 00-vision/vision.md | — |
| `G-xxx` / `NG-xxx` | 目标 / 非目标 | 00-vision/goals.md | — |
| `C-xxx` / `A-xxx` | 约束 / 假设 | 00-vision/constraints.md | 每条 A 带验证方法 |
| `R-xx` | 角色 | 01-requirements/system-prd.md | — |
| `FR-<MOD>-xxx` | 功能需求，MOD ∈ {IAM, TEN, WS, RT, NET, STO, SCM, OBS, PLG, ADM} | 01-requirements/functional-requirements.md | 含 ID、描述、理由、优先级、来源、验证方法 |
| `NFR-<CAT>-xxx` | 非功能需求，CAT ∈ {SCA, AVL, SEC, OBS, ISO, PERF, OPS, PORT} | 01-requirements/non-functional-requirements.md | 数值均为 `[Assumption]` |
| `UC-xxx` | 用例 | 01-requirements/use-cases.md | — |
| `OWN-xx` | 所有权规则 | 02-domain/domain-model.md | — |
| `SM-<Entity>` | 状态机（如 SM-Workspace），状态名 UPPER_SNAKE，转换 T<n> | 02-domain/state-machines.md | `SMR-xx` 为状态机间耦合规则 |
| `INV-<CTX>-xxx` | 不变量 | 02-domain/invariants.md | 含执行层与检测 |
| `AP-x` | 架构原则 | 03-architecture/architecture.md | — |
| `ADR-xxxx` | 架构决策记录，状态 ∈ proposed / accepted / superseded / deprecated | 03-architecture/adr/ | 只追加 |
| `AC-<MOD>-xxx`、`AC-NFR-*`、`AC-INV-*` | 验收标准 | 05-verification/acceptance-criteria.md | Given/When/Then |
| `FS-xxx` | 失败场景 | 05-verification/failure-scenarios.md | 含严重度 |
| `MS-xx` | 里程碑 | 06-execution/milestones.md | — |
| `T-<SUB>-nn` | 实施任务 | 06-execution/implementation-plan.md | — |
| `OQ-xxx` | 开放问题 | **本文档 §5**（唯一权威登记表） | 各文档末尾只列出本文档产生的 OQ 编号 |
| `PR-xxx` / `ARCH-xxx` / `REL-xxx` | 评审发现（product / architecture / reliability） | reviews/ | 由审查者分配 |

ID 稳定、只增不改；废弃的 ID 标注 `deprecated` 而不复用。

### 4.2 严重度

所有评审发现与失败场景后果统一使用：**BLOCKER / HIGH / MEDIUM / LOW**（定义见 [reviews/README.md](reviews/README.md)）。

### 4.3 假设标注

- 凡是未经用户确认的推测内容，文中以 `[Assumption]` 标注。
- 每个 `[Assumption]` 必须可追溯到 constraints.md 的 `A-xxx`（含验证方法）或本文档 §5 的 `OQ-xxx`；可配置默认值类假设统一归入 A-012（验证：dogfood 后校准）。

## 5. Open Questions

状态 ∈ `open` / `decided` / `deferred`。决策者：PO = 产品负责人（用户），ARCH = 架构负责人，SRE = 运维负责人。

| ID | 问题 | 影响 | 默认假设 | 决策者 | 状态 | 出处 |
|---|---|---|---|---|---|---|
| OQ-001 | 产品正式名称是否为 "IDEKube Platform"？品牌/商标约束？ | LOW | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 正式名称为 IDEKube Platform | PO | decided | vision.md |
| OQ-002 | 是否兼容 `.gitpod.yml` 配置格式？ | MEDIUM（影响 WS 配置解析、SCM） | 不兼容；MS-03 提供迁移工具 | PO | open | vision.md |
| OQ-003 | 是否需要 Organization（多 Team 的上层）？ | HIGH（影响领域模型、RBAC、配额继承） | **裁决（2026-10-10，用户）："Team 需要嵌套支持"** → 以 Team 树实现，不引入 Organization 实体；落实于 ADR-0010、FR-TEN-013~019、INV-TEN-009~013、NG-008 改写 | PO + ARCH | decided | goals.md, ADR-0010 |
| OQ-004 | JetBrains IDE 是否为 P0？ | MEDIUM | P1（VS Code Web 为 P0） | PO | open | goals.md |
| OQ-005 | 开源许可证？ | LOW | **裁决（2026-10-10，用户）："是"** → Apache-2.0；A-001 并入约束 C-001 | PO | decided | constraints.md C-001 |
| OQ-006 | 目标规模是否 > 5,000 并发工作空间 / > 20 Cluster？ | HIGH（触发 ADR-0004 重评估与分片设计） | **裁决（2026-10-10，用户）："不超过"** → A-002 升级为约束 C-015；ADR-0004 Revisit Trigger 保留为安全阀 | PO | decided | constraints.md C-015 |
| OQ-007 | 是否要求 FIPS / 国密等密码学合规？ | MEDIUM（TLS 与加密库选型） | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 不要求；新增非目标 NG-011 | PO | decided | goals.md NG-011 |
| OQ-008 | 是否需要 Team 级 BYO Cluster（Cluster 绑定特定 Team）？ | MEDIUM | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 支持（`boundTeamIds`）；FR-RT-004、OWN-07 去除假设标注 | PO | decided | system-prd.md, FR-RT-004 |
| OQ-009 | 工作空间删除后的软删保留期默认值？ | LOW | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 默认 7 天（可配置）；FR-TEN-008、FR-WS-004 | PO | decided | FR-WS-004 |
| OQ-010 | 公开端口是否允许匿名访问？ | MEDIUM（安全） | **裁决（2026-10-10，用户）："workspace不允许公开端口，一定要通过auth访问"** → 取消 `public` 可见性与 `allowPublicPorts`，IDE/端口/SSH/隧道统一认证；新增 C-016、ADR-0012（ADR-0005 决策 2 部分 superseded）、INV-WS-013，改写 G-007、FR-WS-009、FR-NET-003、FR-NET-004（P1 → P0）。残余风险：工作空间内用户自行运行的出站隧道不经 Gateway，需要时以 Team 出站策略约束（ADR-0012 后果） | PO + SRE | decided | C-016, ADR-0012, FR-NET-004 |
| OQ-011 | 是否需要 SCIM 用户供应？ | MEDIUM | **裁决（2026-10-10，用户）："不需要，直接从IdP单向同步"** → 不提供 SCIM（NG-012）；IdP 单向同步 = 登录时同步 + 周期目录同步（插件能力 `directorySync`），映射成员身份只读；新增 ADR-0013（ADR-0002 末句 superseded）、FR-IAM-014、INV-TEN-014、UC-023，改写 FR-IAM-009；同步细节中需拍板的项见 OQ-029、OQ-030 | PO | decided | FR-IAM-009/014, ADR-0013 |
| OQ-012 | 自动停止超时默认值？ | LOW | **裁决（2026-10-10，用户）："可配置，2hr"** → 平台默认 `inactivityTimeout` = 2 h，平台与 Team 可配置（受平台上限约束）；测试一律注入值、不钉死默认值 | PO | decided | FR-WS-003, FR-TEN-008 |
| OQ-013 | `Workspace.name` 是否用户可编辑且 Team 内唯一？ | LOW | **裁决（2026-10-10，用户）："name无所谓可以任意编辑，workspace用ULID"** → `name` 可任意编辑、不要求唯一；工作空间一律以 ULID `id` 标识与寻址；新增 FR-WS-022，删除唯一约束与 `WORKSPACE_NAME_TAKEN`，FR-TEN-003 补 `workspace.update` | PO | decided | domain-model.md, FR-WS-022 |
| OQ-014 | WorkspaceInstance 历史是否需要保留上限？ | LOW | 不限（P2 冷表归档） | ARCH | open | domain-model.md |
| OQ-015 | 是否需要"每 Cluster 一个区域 Gateway"部署形态？ | MEDIUM（延迟、DNS 规划） | **裁决（2026-10-10，用户）："每个Cluster可能需要多个Shard，每个Shard一个Gateway"** → 新增 Shard 实体与 ADR-0011（ADR-0005 决策 3 部分 superseded）、FR-NET-011、SM-Shard、INV-WS-014；MS-01 每 Cluster 一个 `default` Shard，MS-02 多 Shard；每 Cluster Shard 上限默认 4，与 C-015 一致；Shard 语义细节见 OQ-028 | ARCH + SRE | decided | ADR-0011, FR-NET-011 |
| OQ-016 | 是否接受自研 Go Gateway 而非 Envoy？ | MEDIUM（运维熟悉度、协议边角） | 自研（ADR-0005 I3） | ARCH + SRE | open | architecture.md |
| OQ-017 | `init` 任务失败是否应阻止进入 RUNNING？ | LOW | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 不阻止，附 `InitTaskFailed` condition | PO | decided | workspace/spec.md |
| OQ-018 | SSH 代理采用"终止并重建"还是"透明转发 + Supervisor 公钥认证"？ | MEDIUM（安全/审计/复杂度） | 终止并重建 | ARCH | open | gateway/spec.md |
| OQ-019 | 审计 outbox 写失败时业务请求是否 fail-closed？ | MEDIUM（可用性 vs 合规） | **裁决（2026-10-10，用户）：确认 fail-closed（"✅"），并要求"需要配合多种审计日志源，低级审计日志源包括本地audit文件，几乎不可能失败"** → 审计三层：本地审计文件（L0，恒开）/ 同事务 outbox → `audit_events`（L1）/ 外部 Sink（L2）；DB 写路径以 outbox 为强制层，Gateway 以本地审计文件为强制层并补传；新增 ADR-0014、FR-OBS-009、INV-OBS-005、FS-030；卷类型见 OQ-031 | PO + SRE | decided | ADR-0014, FR-OBS-001/009 |
| OQ-020 | Cluster UNREACHABLE 时的 `stop` 请求：拒绝（MS-01）还是排队（MS-02）？ | LOW | **裁决（2026-10-10，用户）：同意默认（"✅"）** → MS-01 拒绝，MS-02 排队；新增 FR-WS-021、AC-WS-021，INV-WS-001 相应放宽 | ARCH | decided | FR-WS-021, FS-001 |
| OQ-021 | 孤儿卷（Provider 有、控制面无）是否自动删除？ | MEDIUM（数据丢失风险） | **裁决（2026-10-10，用户）："设置定期的垃圾回收"** → 孤儿卷定期 GC：按卷 ID 高水位分类、宽限期（默认 7 天）、删除前复核、批量阈值、可选删除前保存；DB 回滚迹象（`UNKNOWN_NEW`）与 `CONFLICT` 永不自动删除；新增 FR-STO-008、SM-OrphanVolume、INV-STO-005，改写 FS-012 | SRE | decided | FR-STO-008, FS-012 |
| OQ-022 | 团队规模与可投入时间？ | HIGH（全部估算） | **裁决（2026-10-10，用户）："不适用，因为是 Agent 开发"** → 实施由 AI 编码代理完成；06 层已移除时长/人力估算，改为粒度等级 + 依赖 + 验收条件 + 代理实施约定 | PO | closed (not applicable) | milestones.md, implementation-plan.md §1–2 |
| OQ-023 | 是否需要在 MS-01 就支持 OpenShift（SCC）？ | MEDIUM | **裁决（2026-10-10，用户）："不支持，MS-02也不，这是相当远期的工作"** → OpenShift 移出 C-003 当前目标与 MS-01/MS-02，列为远期 P3（未排期）；NFR-PORT-004 相应改写 | PO | decided | constraints.md C-003, milestones.md |
| OQ-024 | 前端技术栈（React/TS 假设）是否适合代理实施与用户维护？ | LOW | **裁决（2026-10-10，用户）：Vue 3 + Vue Router + Vite + TypeScript**（以仓库 AGENTS.md 技术栈为准）→ architecture.md §8、implementation-plan §3/T-UI-01 已改。注：README.md 批注原文是对默认 "React + TypeScript" 的 "✅"，与 AGENTS.md 不一致；本轮依 AGENTS.md 与任务说明定为 Vue，请用户复核 | PO | decided | architecture.md §8, implementation-plan.md |
| OQ-025 | Team 删除是否级联到子树？ | MEDIUM（误删风险 vs 便利） | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 不级联：要求子 Team 先删除（`TEAM_HAS_CHILDREN`），归档则级联 | PO | decided | FR-TEN-018, ADR-0010 §5 |
| OQ-026 | 是否需要"对特定用户在子 Team 显式拒绝"以收窄其继承角色？ | MEDIUM（RBAC 表达力） | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 不支持；只能通过 `memberInheritance: none` 整体阻断 member/auditor 继承，owner/admin 不可收窄 | PO + ARCH | decided | FR-TEN-014, ADR-0009 补充 |
| OQ-027 | Team `slug` 全局唯一还是父 Team 内唯一？ | LOW（namespace 命名、URL 寻址） | **裁决（2026-10-10，用户）：同意默认（"✅"）** → 全局唯一（K8s namespace 与 SSH 用户名需全局可寻址） | ARCH | decided | FR-TEN-013, ADR-0010 §1 |
| OQ-028 | Shard 的划分依据与绑定语义：Shard 是否携带实例放置约束（如可用区/节点池，使工作空间粘滞于 Shard），还是仅作网络接入分区？Shard 退役时是否需要把已绑定工作空间迁移到同 Cluster 其他 Shard？ | MEDIUM（调度、URL 稳定性、DNS/证书规划） | Shard 可选携带 `providerHints`（为空即与放置无关）；工作空间在获得卷时绑定 Shard，卷存续期间不变；Shard 退役要求无绑定工作空间，不提供在线迁移。**0.3.4 备注**：ADR-0018 已分离放置提示（`providerHints`）与所有权边界（`providerScope`），并以排空/强制退役取代"退役迁移"（卷位于 Shard namespace 内，迁移在物理上不可行）；建议以 ADR-0018 关闭，待决策者确认 | ARCH + SRE | open | ADR-0011, ADR-0018, FR-NET-011 |
| OQ-029 | IdP 中用户被删除/禁用后，平台如何处置、传播延迟上限是多少？ | MEDIUM（安全：离职人员访问窗口 vs 误停用） | 目录同步发现后对应 Identity 置 `DISABLED`；用户无其他可用 Identity 时 User `SUSPENDED`（`IdpDeprovisioned`），IdP 恢复后不自动解除；仍有本地账号等其他 Identity 的用户保持 `ACTIVE`；不支持目录同步的 IdP 以 `sessionMaxAge` 默认 24 h 限定延迟 | PO + SRE | open | FR-IAM-014, ADR-0013 |
| OQ-030 | 目录同步是否预创建从未登录的用户（以便首次登录前即按组映射加入 Team）？组映射是否允许授予 `owner`？ | MEDIUM（供应体验 vs 用户数与个人 Team 膨胀；经 IdP 组提权风险） | 不预创建（仅 JIT）；映射角色 ∈ {admin, member, auditor}，不可映射 owner | PO | open | FR-IAM-009/014, INV-TEN-014 |
| OQ-031 | 本地审计文件是否要求持久卷（PVC/hostPath），以覆盖"控制面不可用期间 Gateway Pod 被删除导致未补传审计事件丢失"的窗口？ | MEDIUM（审计完整性 vs 部署复杂度） | 默认 `emptyDir`（容器重启不丢），优雅退出时尽力补传；Helm 提供 PVC/hostPath 选项；残余风险写入运维手册 | PO + SRE | open | ADR-0014, FR-OBS-009 |
| OQ-032 | 工作空间实例（Supervisor）与快照辅助 Pod 的身份引导方式：在"Pod 中不预置任何凭据"（NFR-SEC-010）的前提下，Agent 如何确认连接对端就是该实例？ | MEDIUM（安全：冒用实例身份获取机密 vs 实现复杂度） | **裁决（2026-10-10，用户）：改用 K8s 投射的 ServiceAccount token，不用 Pod IP + UID 核对** → 每个 Team namespace（0.3.4 起为每个 Shard namespace，ADR-0018）一个无 RBAC 的 ServiceAccount `idk-workspace`；Pod 不挂 API token，另挂 projected token 卷（audience 默认 `idekube-agent`，`expirationSeconds: 600`，kubelet 轮换）；Supervisor 每次 Register/重连重新读取并出示，Agent 以 TokenReview 校验并核对 Pod 名称与 UID 后才在内存下发机密；不做 Pod IP 附加检查；其他 Provider 须提供等价机制；接受"用户代码可读该 token、但只能换到自己工作空间机密"的残余风险。新增 ADR-0016、INV-RT-008、AC-RT-013、FS-031 | ARCH + SRE | decided | ADR-0016, runtime spec §5.3, NFR-SEC-010 |
| OQ-033 | direct 模式下 Gateway ↔ Supervisor 是否强制 TLS？（目前实例 token 与 IDE 全部流量在集群内网可能走明文，NFR-SEC-001 写的是"可选"） | MEDIUM（安全：集群内网嗅探 vs 证书分发复杂度） | 维持现状：direct 模式 TLS 可选（P1：Supervisor 自签 + Agent 分发 CA），tunnel 模式加密。**备注：待 Gateway 整体重审时一并处理**（用户 2026-10-10："Gateway 后续再说，可能有大改动"） | ARCH + SRE | deferred | NFR-SEC-001, gateway spec §5.3 |
| OQ-034 | 删除 Gateway 本地路由快照（0.3.1，NFR-SEC-010）后，控制面不可用期间新重启的 Gateway 副本无法就绪——这一可用性影响是否可接受？是否需要不含凭据的替代方案？ | MEDIUM（NFR-AVL-002 降级能力 vs 不落盘机密） | 接受：仍在运行的副本继续服务，重启的副本等控制面恢复后就绪。**备注：待 Gateway 整体重审时一并处理** | ARCH + SRE | deferred | gateway spec §8, NFR-AVL-002 |
| OQ-035 | Gateway 运维访问日志（FR-NET-012）的优先级（P0/P1）与默认开关、采样率？ | LOW（MVP 范围 vs 排障能力） | P0，默认开启，`sampleRatio: 1.0`，错误不受采样影响。**备注：待 Gateway 整体重审时一并处理** | PO + SRE | deferred | FR-NET-012, gateway spec §5.9 |
| OQ-036 | 自定义角色是否允许在 Team 内定义 Team 本地角色，还是只在平台目录中定义？ | MEDIUM（委派粒度 vs 角色目录治理） | **裁决（2026-10-10，用户认可默认）** → 只在平台目录中定义（持有 `role.manage`），`scope` 为 TEAM 或 PLATFORM；Team owner/admin 只能分配 | PO + ARCH | decided | ADR-0017 决策 5, FR-TEN-009 |
| OQ-037 | 预定义职能角色的名称与权限集合 | MEDIUM（对外契约与术语） | **裁决（2026-10-10，用户认可默认）** → `workspace-operator`（TEAM 附加）、`platform-user-admin`、`platform-workspace-operator`，权限集合见 FR-TEN-022 | PO | decided | ADR-0017 决策 6, FR-TEN-022 |
| OQ-038 | 接管类操作（重置本地密码并返回一次性链接、修改 `primaryEmail`）可否委派给非 platform-admin？ | HIGH（委派即可接管他人账号） | **裁决（2026-10-10，用户认可默认）** → 不可委派，只属于 platform-admin（`user.password.reset`、`user.email.update`） | PO + SRE | decided | ADR-0017 决策 4/8, FR-TEN-020 |
| OQ-039 | 含 `role.assign` / `role.manage` 的平台角色可否经 IdP 映射获得？ | HIGH（经 IdP 组提权） | **裁决（2026-10-10，用户认可默认）** → 不可；映射配置校验拒绝，且判定时剔除 | PO + SRE | decided | ADR-0017 决策 7, FR-IAM-009, INV-TEN-014 |
| OQ-040 | platform-admin 修改用户 `primaryEmail` 时，是否只能改为该用户已关联且已验证的 Identity 的邮箱？ | MEDIUM（`primaryEmail` 是 `linkByEmail` 的关联键，随意修改可能导致账号接管） | 是：新值须为该用户某个 `ACTIVE` 且 `email_verified=true` 的 Identity 的邮箱，否则 `IAM_PRIMARY_EMAIL_NOT_LINKED` | PO + SRE | open | FR-ADM-006, ADR-0017 决策 8 |
| OQ-041 | Agent 是否需要分片？Agent 分片与 ADR-0011 的 Shard 是什么关系？"1 组主备 Agent（可关掉）"中可关掉的是什么？ | HIGH（领域模型、租约、凭据、故障域） | **裁决（2026-10-10，用户）："把 ADR-0011 的 Shard 扩展成 Cluster 的统一分区单元：每个 Shard 有 1 个 Gateway、1 组主备 Agent（可关掉），再加一个 Provider 作用域"；"可关掉"指"关掉备用"** → ADR-0018、FR-RT-013/014、INV-RT-009/010 | PO | decided | ADR-0018 |
| OQ-042 | Agent 分区要解决的主要问题是什么？ | HIGH（隔离形态与里程碑的判据） | **裁决（2026-10-10，用户）："解决 API Server 负载问题，太多的 K8S 对象存在会拖慢事件处理"** → NFR-SCA-006、A-013；多 Shard 默认移至 MS-03（OQ-045） | PO | decided | ADR-0018 §6 |
| OQ-043 | Shard 内的 Team 隔离形态：单 namespace（弱隔离）还是 per-team namespace？ | HIGH（Team 隔离承诺） | **裁决（2026-10-10，用户）："弱隔离，一个 Shard 一个 namespace"** → ADR-0003 决策 3 部分 superseded、NFR-ISO-003 改写、INV-RT-011（新）、FR-RT-005 | PO | decided | ADR-0018 §10 |
| OQ-044 | Shard namespace 部署下 Agent 的集群级权限下限：严格 Role-only（需替换 TokenReview）/ Role + 唯一一条 `tokenreviews: create` / 不支持仅授予 namespace 的部署？ | HIGH（最小权限；与 ADR-0016 耦合） | 当前基线：Shard namespace 内 Role + `tokenreviews: create`（+ 可选只读 nodes）。**用户 2026-10-10："Supervisor 这个设计比较可疑，先 defer 这个问题"**——随 Supervisor 身份引导设计（ADR-0016）一并复核 | PO | deferred | NFR-SEC-011, ADR-0016, ADR-0018 §11 |
| OQ-045 | 多 Shard（多个 Gateway + 多组 Agent）在哪个里程碑交付？ | MEDIUM（MS-02 范围与风险） | MS-03（P2）：驱动为规模（OQ-042），与 NFR-SCA-006 规模验证同批；MS-01 起数据模型与协议已按 Shard 建模，备用与本地选主在 MS-02；可由用户拉回 MS-02 | PO | open | milestones, ADR-0018 §13 |
| OQ-046 | Agent 是否与工作空间同处 Shard namespace？ | MEDIUM（Secret 边界、INV-RT-007 与 AC-NFR-SEC-010 的口径） | 同处（用户原述"一个 namespace 里有一主一备 Agent"）：namespace 中平台创建的 Secret 为 `idk-pull-*` 与 Agent 自身凭据 `idk-agent-credential`（仅 Agent ServiceAccount 可读）；备选：Agent 独立 namespace、经 RoleBinding 管理 Shard namespace（Round 1 REL-009 建议） | PO + SRE | open | ADR-0018 §10, INV-RT-007 |
| OQ-047 | 是否接受"每个 Shard 一套 Gateway + 通配 DNS + 证书 + SSH 入口"的运维代价？与 Gateway 耦合的条款是否待 Gateway 整体重审时确定？是否允许一个 Gateway 部署服务多个 Shard？ | MEDIUM（企业部署负担；返工风险） | 接受并记为残余风险；"每 Shard 一个 Gateway"的部署形态与 tunnel 扇出调整列入 Gateway 整体重审输入；"隧道只接受本 Shard 当前 epoch 的 Agent"作为安全不变量先行 | PO + SRE | open | ADR-0018 §14, ADR-0011 |
| OQ-048 | 新术语确认：condition `AgentUnreachable`（取代 `ClusterUnreachable`）、错误原因 `AGENT_UNAVAILABLE`（取代 `CLUSTER_UNAVAILABLE`）、`ShardLost`、`ShardUnreachableTimeout`、`OwnershipConflict`、`ConfigDrift`、Provider 作用域、本地选主等 | LOW（对外契约命名） | 按 ADR-0018 与 §7 使用；写入 proto 与 UI 字符串前确认 | PO + ARCH | open | §7, ADR-0018 §8 |
| OQ-049 | Shard namespace 是否必须配置 ResourceQuota？ | LOW（容量可见性 vs 安装门槛） | 不强制；未配置时容量来源为节点（只读 nodes 开启时）或 `INSTANCE_COUNT_ONLY` | PO | open | ADR-0018 §9 |
| OQ-050 | C-015 影响列的措辞 | LOW | 已改写为"不为超出本约束的全局规模分片；Cluster 内的 Shard 不提高本约束的任何上限" | PO | open | C-015 |
| OQ-051 | 是否新增"K8s 集群所有者"角色（为平台授予 namespace 与权限、提供 DNS/证书的企业团队）？ | MEDIUM（UC-003 的前置条件与交接） | 暂不新增角色；CreateShard 输出与安装文档给出逐 Shard 前置清单（namespace、权限清单、DNS、证书 SAN、SSH 入口） | PO | open | UC-003, Round 1 PR-006 |
| OQ-052 | `boundTeamIds` 是否下放到 Shard 级（如"每个部门一个 namespace"）？ | LOW | 不下放，保留 Cluster 级 | PO + ARCH | open | ADR-0018 §1 |

### 5.1 变更记录

| 版本 | 日期 | 变更 |
|---|---|---|
| 0.1.0 | 2026-10-10 | 初稿，全部层级 |
| 0.2.0 | 2026-10-10 | 纳入用户对 OQ-003（Team 嵌套）、OQ-006（规模不超过）、OQ-022（AI 代理实施）的裁决：新增 ADR-0010、FR-TEN-013~019、UC-021/022、INV-TEN-009~013、AC-TEN-013~019、AC-INV-TEN-002、FS-026/027、C-015、OQ-025~027；改写 NG-008、G-005、SM-Team、tenancy spec/interfaces、milestones、implementation-plan；ADR-0003 部分 superseded，ADR-0009 追加继承补充 |
| 0.3.0 | 2026-10-10 | 纳入用户对 §5 Open Questions 的批注裁决（`reviews/comments/README.json`）：OQ-001/005/007/008/009/017/020/025/026/027 按默认假设定稿；OQ-010（无匿名公开端口）、OQ-011（IdP 单向同步、不做 SCIM）、OQ-012（自动停止默认 2 h）、OQ-013（name 可任意编辑、ULID 寻址）、OQ-015（每 Cluster 多 Shard、每 Shard 一个 Gateway）、OQ-019（fail-closed + 多层审计、本地审计文件）、OQ-021（孤儿卷定期 GC）、OQ-023（OpenShift 远期）、OQ-024（Vue 3 前端）按裁决修订。新增 ADR-0011~0014、C-016、NG-011/012、FR-IAM-014、FR-WS-021/022、FR-NET-011、FR-STO-008、FR-OBS-009、UC-023、INV-TEN-014、INV-WS-013/014、INV-STO-005、INV-OBS-005、SM-Shard、SM-OrphanVolume、AC-IAM-014、AC-WS-021/022、AC-NET-011、AC-STO-008、AC-OBS-009、AC-INV-TEN-003、FS-028~030、T-TEN-12、T-IAM-11、T-WS-15、T-RT-13、T-NET-10~12、T-STO-06/07、OQ-028~031；改写 G-007、C-001/003/008、A-001/008/011/012、FR-IAM-009、FR-TEN-003/008、FR-WS-003/009、FR-RT-008、FR-NET-001~005/008、FR-OBS-001、NFR-SCA-001/004、NFR-AVL-002、NFR-SEC-005、NFR-OBS-003、NFR-PORT-004、INV-WS-001、INV-IAM-006、INV-STO-003、SM-Workspace/SM-User、FS-001/012/013/018 及相关 spec/interfaces、milestones、implementation-plan；ADR-0002/0005 部分 superseded，ADR-0004/0007/0009/0010 追加补充。OQ-004 按用户要求保持 open；OQ-002/014/016/018 无批注保持 open。另修复 mermaid 渲染问题（domain-model 子图与节点重名、data-flow 时序图分号、identity/runtime/gateway 括号标签），不改变语义 |
| 0.3.1 | 2026-10-10 | 纳入用户对 0.3.0 汇报中"PRD 与 AGENTS.md 冲突"6 条的裁决：(1) 路径路由兜底与"对外仅 HTTPS"保持不变，NFR-SEC-001 补充 TLS 终止位置说明；(2) Go 固定 1.27，A-003 并入 C-012；(3) 模块路径与镜像统一为 `idekube-project`（`ghcr.io/idekube-project/<image>`，每个二进制一个仓库）；(4) 插件在各进程组装层显式注册，包装对内置与外部插件一视同仁——新增 ADR-0015、AC-PLG-007，改写 FR-PLG-002、INV-PLG-002、plugin-framework spec/interfaces，ADR-0007 追加补充；(5) 日志统一 `log/slog`，新增 Gateway 运维访问日志 FR-NET-012、AC-NET-012、T-NET-13（热路径经基准证明收益后允许 zerolog）；(6) 机密不随意保存——新增 NFR-SEC-010、INV-RT-007、AC-NFR-SEC-010、OQ-032，删除 data-flow 中"短期 Secret"假设、Supervisor 预置凭据（`instance_token_ref`、Register 中的 token）与 Gateway 本地路由快照，新增 `VerifyInstancePeer`，插件令牌改经 stdin 传递，幂等缓存不保存一次性明文 |
| 0.3.2 | 2026-10-10 | 纳入用户对 0.3.1 待定项的裁决：OQ-032 decided——实例身份改用 K8s 投射 ServiceAccount token + TokenReview（新增 ADR-0016、INV-RT-008、AC-RT-013、FS-031，NFR-SEC-010 补第 (5) 条，改写 runtime spec/interfaces 中的 `VerifyInstancePeer` 与 Register、data-flow §2、AC-RT-002、AC-NFR-SEC-010、FR-RT-011、T-RT-04/05/06，删除 Pod IP 核对与 `peer_address`）；Agent 长期凭据存于 K8s Secret 经用户确认（去除假设标注）；Gateway 待定项按用户要求不改设计，登记为 deferred 的 OQ-033（direct 模式强制 TLS）、OQ-034（无本地路由快照的可用性影响）、OQ-035（运维访问日志优先级与默认值），NFR-SEC-001 与 FR-NET-012 只加引用；暂定名称 `Point[S, T]`、`protoc-gen-idekube-plugin`、`idempotent_read`、`default_deadline` 保持不变 |
| 0.3.3 | 2026-10-10 | 纳入用户对权限模型的裁决（Q1：platform-admin 保留所有 Team 的 owner 等价权限；Q2：GitHub 式基础角色 + 附加角色绑定、权限并集；Q3：现在定数据模型、MS-03 实现；Q4：IdP 组可映射平台角色，静态 flag 默认关闭、不可映射 platform-admin）与 OQ-036~039 的认可：新增 ADR-0017、FR-TEN-020~022、UC-024/025、R-PUA/R-PWO/R-TWO、RoleBinding 实体、OWN-15、INV-TEN-015~017、AC-TEN-009/020/021/022、AC-IAM-015、AC-INV-TEN-004、FS-032/033、T-TEN-13~15、T-IAM-12/13、OQ-036~040；改写 G-005、A-012、FR-TEN-003（说明）/004/005/009/014、FR-IAM-004/006/009、FR-ADM-006、NFR-SEC-003、NFR-ISO-001、R-PA/R-TA、UC-015、Role/Membership/IdentityProvider/User 实体、INV-TEN-008/013/014、AC-TEN-003/004/005/014、AC-ADM-006、AC-INV-TEN-002、MS-00/01/03、T-TEN-01/03/12、T-IAM-08，以及 tenancy/identity spec 与 interfaces、gateway/runtime/storage/scm/plugin-framework/workspace/observability 的权限注解、architecture 授权行、data-flow §1/§9；PlatformRoleBinding deprecated；ADR-0009/0010 部分 superseded by ADR-0017，ADR-0013 决策 3 由 ADR-0017 扩展 |
| 0.3.4 | 2026-10-10 | 纳入用户对 Agent 分片的裁决（OQ-041：Shard 扩展为 Cluster 的统一分区单元，每 Shard 1 个 Gateway + 1 组主备 Agent（备用可关闭）+ 1 个 Provider 作用域；OQ-042：驱动为 API Server 负载与事件处理；OQ-043：弱隔离、一个 Shard 一个 namespace；OQ-044 deferred：Agent 权限下限随 Supervisor 身份设计复核）。经 Round 1 计划草稿评审（`reviews/2026-10-10-{product,reliability,architecture}-adr0016-draft.md`，文件名中的 adr0016 为草稿拟用编号，即 ADR-0018）修订后落地：新增 ADR-0018、FR-RT-013~015、FR-WS-023、NFR-SCA-006、NFR-AVL-008、NFR-SEC-011、A-013、UC-026、ShardCapacity（原 ClusterCapacity）、INV-RT-009~011、SMR-08/09、SM-Workspace T23/T24、AC-RT-014~019、AC-NFR-SCA-006、AC-NFR-AVL-008、AC-NFR-SEC-011、AC-NFR-ISO-003、AC-INV-RT-002、FS-034~045、T-RT-14/15、OQ-041~052；改写 C-015（影响列）、G-004/G-005（取舍原则）/G-007、FR-RT-003/004/005/008/009/011/012、FR-NET-008/011（多 Shard 改为 P2）、FR-WS-021、FR-STO-008、NFR-AVL-003、NFR-SEC-005/010、NFR-ISO-003、UC-003/006/014/017/018、Cluster/Shard/Volume/OrphanVolume/ServiceIdentity 实体、OWN-13、SM-Cluster（管理生命周期与派生健康分离）、SM-Shard（DRAINING、强制退役）、SMR-02/05、INV-IAM-006、INV-WS-001/005/008/014（双向）、INV-RT-003/004/005/007/008、INV-STO-005、runtime/workspace/storage/identity/gateway/observability/plugin-framework spec 与 interfaces、architecture、data-flow §2/§5/§10、system-context、AC-WS-021、AC-RT-003/004/005/008/012/013、AC-NET-011、AC-STO-008、AC-NFR-SEC-010、AC-INV-WS-001、FS-001/002/012/022、milestones（多 Shard 移至 MS-03，OQ-045）、implementation-plan、traceability；condition/错误原因改为 `AgentUnreachable`/`AGENT_UNAVAILABLE`（待 OQ-048 确认）；ADR-0001/0003/0006/0011 部分 superseded，ADR-0010/0016 追加补充 |
| 0.3.5 | 2026-10-10 | 纳入用户对二进制、子命令、镜像与组件命名统一方案的审阅批准与裁决：(1) 快照辅助程序并入 supervisor，不再保留独立的快照辅助二进制与镜像；(2) 运维命令按凭据划分；(3) 以新增 ADR + 同步修订落地。新增 ADR-0019（二进制 `idekube-platform`/`idekube-agent`/`idekube-supervisor`/`idekube` 及其子命令、运维子命令按凭据划分、组件名不带前缀、3 个镜像、容器内路径、chart 名、官方外部插件命名、短前缀登记）与术语“组件”（§7）；改写 architecture AP-5（控制面单一二进制、agent 与 supervisor 为独立二进制）/§2/§3（“组件”与“二进制 / 子命令”列，supervisor `run`/`snapshot`，镜像减为 3 个）/§5、data-flow §1~§3 参与者、system-context §4（`idekube-platform all-in-one`）、identity/tenancy/gateway spec 的宿主进程、identity spec §9（`idekube-platform admin keys rotate --revoke-all`）、runtime spec §5.2/§6（辅助 Job 使用 Cluster 级 supervisor 镜像运行 `idekube-supervisor snapshot`、删除 Agent 侧独立辅助镜像配置、容器内路径 `/.idekube/bin/idekube-supervisor`）、plugin-framework spec §5/§7/§10（`idekube-plugin-<point>-<impl>`、`idekube-platform config validate`）、FR-ADM-007（`idekube-platform migrate`）、NFR-OPS-002（`idekube-platform config validate`）、AC-RT-011、AC-ADM-001、AC-PLG-002、implementation-plan §3/T-RT-05e/T-RT-06/T-STO-03c、traceability §2/§3/§5.7/§6；runtime interfaces、ADR-0016、storage spec 不变；NFR-OPS-001 与 UC-003 的 Gateway chart 描述依赖 OQ-047，未改；本次裁决直接针对方案作出，按 0.3.1/0.3.3 惯例记入本行与 ADR-0019“上游”，未新增 OQ |

## 6. 文档变更规则

1. 每条需求/决策只有一个权威来源文档，其他文档只能引用，不得复制定义。
2. ADR 只追加，不删除；被替代时标记 `superseded by ADR-xxxx`。
3. 需求变更须：识别受影响工件 → 影响分析 → 更新下游规格 → 重跑 05/traceability §6 一致性检查 → 更新本状态表版本。
4. 评审发现的处理在 reviews/ 对应报告末尾 `## Author Response (Round N)` 中记录，并同步更新本文档的状态表与 OQ 表。

## 7. 术语表

| 术语 | 定义 |
|---|---|
| CDE | Cloud Development Environment，云端开发环境 |
| Workspace | 一个开发者的、可启动/停止的隔离开发环境（代码 + 工具链 + IDE） |
| WorkspaceInstance | Workspace 的一次具体运行（每次启动产生一个实例） |
| WorkspaceClass | 工作空间的资源规格模板（CPU/内存/磁盘/GPU 等） |
| RuntimeProvider | 承载工作空间的底层运行时抽象（Kubernetes、Docker、VM 等），以插件实现 |
| Cluster | RuntimeProvider 的一个具体实例/目标（例如一个 K8s 集群）；划分为 ≥ 1 个 Shard，每个 Shard 由一组 Runtime Agent 服务（0.3.4，ADR-0018）；Cluster 只存储管理生命周期，健康由各 Shard 派生 |
| Runtime Agent | 部署在每个 Shard 的 Provider 作用域内、出站连接控制面的进程，宿主 RuntimeProvider 插件；每个 Shard 一组：1 个活跃 Agent 与可关闭的备用 Agent（0.3.4，ADR-0018） |
| IdentityProvider (IdP) | 身份认证源（OIDC、LDAP、SAML、GitHub、本地账号等），以插件实现 |
| Team | 多租户的基本租户单元，拥有成员、项目、工作空间与配额；每个用户另有一个个人 Team |
| Supervisor | 运行在工作空间容器内的代理进程，负责内容初始化、IDE 启动、心跳、端口暴露、SSH |
| Gateway | 工作空间网络接入层，负责 HTTP/WebSocket/SSH 流量的认证与路由 |
| 组件 | 平台的运行角色：`server`、`controller`、`gateway`、`agent`、`supervisor`。与二进制区分：`server`/`controller`/`gateway` 是控制面二进制 `idekube-platform` 的子命令（`all-in-one` 在单进程内合并运行三者），`agent` 与 `supervisor` 分别由独立二进制 `idekube-agent`、`idekube-supervisor` 运行（supervisor 另有 `snapshot` 子命令运行快照辅助实例）；散文、架构图与时序图、日志 `component` 字段、`internal/<component>/` 使用不带前缀的组件名，只有指可执行文件、镜像或 Helm chart 时才写完整二进制名（0.3.5，ADR-0019） |
| Snapshot | 工作空间持久内容的一个时间点副本（USER 或 ARCHIVE） |
| 期望状态 / 观察状态 | `desiredState`（用户意图）与 `phase`（控制器观察并推进的实际状态） |
| 控制面 / 数据面 | 控制面 = 管理 API 与协调逻辑；数据面 = 工作空间本身及其流量 |
| Shard | Cluster 的统一分区单元（0.3.0 由 OQ-015 引入为网络接入分区，ADR-0011；0.3.4 依 OQ-041 扩展，ADR-0018）：调度绑定、Agent 连接、协调租约、网络接入与故障域都以 Shard 为单元；每个 Shard 恰有 1 个 Provider 作用域（K8s 为一个 namespace）、1 组 Agent 与 1 个 Gateway，并拥有自己的工作空间域；工作空间持有卷期间绑定一个 Shard。controller 的"连接亲和分片"（ADR-0006）自 0.3.4 起以 Shard 为租约单元，但它是协调机制而非 Shard 本身；数据库"按 Team 分片"（NFR-SCA-005）是不同概念；二者都不单独使用 Shard 一词 |
| 本地审计文件 | 每个控制面进程同步追加写入本地磁盘的 JSONL 审计日志（`file` sink，审计 L0，0.3.0，ADR-0014）；Gateway 访问审计的强制层，也是企业日志采集器的审计日志源（0.3.0 提议术语，待用户确认） |
| 强制审计层 | 某类操作的审计事件必须先成功写入、操作才可生效的那一层：DB 写路径为同事务 outbox，Gateway 访问为本地审计文件；写失败即 fail-closed（0.3.0 提议术语，待用户确认） |
| 目录同步 | 平台按周期从 IdP 全量拉取用户与组并单向更新平台数据（0.3.0，ADR-0013）；与"登录时同步"合称 IdP 单向同步；平台不提供 SCIM（0.3.0 提议术语，待用户确认） |
| 孤儿卷 | Provider 中带平台管理标记、但控制面无对应非 `DELETED` Volume 记录的卷，由定期 GC 处理（0.3.0，FR-STO-008；0.3.0 提议术语，待用户确认） |
| 卷 ID 高水位 | DB 中最大的 Volume ULID；晚于它的孤儿卷视为 DB 回滚迹象，永不自动删除（0.3.0，FR-STO-008；0.3.0 提议术语，待用户确认） |
| 实例身份证明 | Provider 在工作空间实例（及快照辅助实例）内提供、Supervisor 在 Register 时出示给 Agent 的短期身份凭据，用于确认"连接对端就是这个实例"；K8s 下为 kubelet 投射的 ServiceAccount token（audience 默认 `idekube-agent`），不是工作空间机密（0.3.2，ADR-0016；提议术语，待用户确认） |
| 运维访问日志 | Gateway 按请求/连接输出的 JSON 日志，用于运维排障，best-effort、可采样、可丢弃，**不是审计**；与"访问审计"（gateway spec §5.7，fail-closed、不采样）区分（0.3.1，FR-NET-012；提议术语，待用户确认） |
| 基础角色 | 用户在某 Team 的 Membership 上的唯一内置角色：`owner` / `admin` / `member` / `auditor`，有序（rank），沿 Team 树继承取最高（0.3.3，ADR-0017；提议术语，待用户确认） |
| 附加角色 | 在基础角色之外叠加给某 Team 直接成员的 TEAM 作用域角色（预定义或自定义），无序，可被 `memberInheritance: none` 阻断（0.3.3，ADR-0017；提议术语，待用户确认） |
| 平台角色 | `scope = PLATFORM` 的角色，经平台角色绑定授予；其中的 TEAM 类权限对所有 Team 生效（0.3.3，ADR-0017；提议术语，待用户确认） |
| 角色绑定（RoleBinding） | 把一个角色授予一个用户的记录：`teamId` 非空为附加角色绑定，为空为平台角色绑定；取代 PlatformRoleBinding（0.3.3，ADR-0017；提议术语，待用户确认） |
| 权限目录 | 全部权限字符串的权威清单，分 TEAM 类（FR-TEN-003）与 PLATFORM 类（FR-TEN-020），每个 RPC 的权限注解必须取自其中（0.3.3，ADR-0017；提议术语，待用户确认） |
| 有效权限 | 用户在某 Team 的有效基础角色权限 ∪ 未阻断的附加角色权限 ∪ 平台角色中的 TEAM 类权限；授权的最终依据（0.3.3，ADR-0017；提议术语，待用户确认） |
| 授予上界 | 授予、撤销或定义角色时，涉及角色的权限必须是操作者在该作用域有效权限的子集（platform-admin 除外）（0.3.3，INV-TEN-016；提议术语，待用户确认） |
| 不可委派权限 | 只属于内置角色、不得出现在自定义角色中或经 IdP 映射获得的权限：`team.transfer`、`team.delete`、`user.password.reset`、`user.email.update`（0.3.3，OQ-038；提议术语，待用户确认） |
| Provider 作用域（providerScope） | Shard 的所有权与权限边界：对控制面不透明的非空字符串，由 Provider 解释（K8s 为一个 namespace），同一 Cluster 内唯一，有绑定工作空间时不可修改；与放置提示 `providerHints` 区分（0.3.4，ADR-0018；提议术语，待 OQ-048 确认） |
| 活跃 Agent / 备用 Agent | 同一 Shard 内经本地选主产生的唯一服务者 / 等待接管、不连控制面也不受理 Supervisor 的副本；备用可关闭（0.3.4，ADR-0018；提议术语，待 OQ-048 确认） |
| 本地选主 | Shard 内 Agent 之间的选主，由 Provider 能力 `localLeaderElection` 实现（K8s 为 Shard namespace 内的 Lease）；控制面不可达时仍能保证单一服务者（0.3.4，ADR-0018；提议术语，待 OQ-048 确认） |
| Shard 租约 / epoch | `shard_leases` 中同时记录 Agent 主与协调 controller 的一行；每次易主 epoch 加 1，epoch 随命令与事件传递，作为 fencing 令牌（0.3.4，ADR-0018；提议术语，待 OQ-048 确认） |
| Agent 连通性 | Shard 的派生属性 `PENDING/CONNECTED/UNREACHABLE`，由 Shard 租约与 Agent 心跳计算，不存储；工作空间守卫与计时器以它为准（0.3.4，ADR-0018；提议术语，待 OQ-048 确认） |
| 无主对象 | 带平台管理标记、但缺少 shard-id（`UNLABELED`）或 shard-id 不属于任何存活 Shard（`UNOWNED`）的集群对象；只登记与告警，永不自动删除（0.3.4，INV-RT-010；提议术语，待 OQ-048 确认） |
| 预定义职能角色 | 按职能而非管理权大小划分的内置角色：`workspace-operator`（TEAM 附加）、`platform-user-admin`、`platform-workspace-operator`（平台）（0.3.3，FR-TEN-022；名称经 OQ-037 由用户认可） |
