# IDEKube Platform — PRD 文档体系

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform PRD 文档体系导航 |
| 状态 | Draft（初稿待评审，0.2.0 已纳入三条 HIGH OQ 裁决） |
| 版本 | 0.2.0 |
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
| — | [README.md](README.md) | 导航、状态表、标识符约定、Open Questions | Draft | 0.2.0 | 2026-10-10 |
| 00 | [00-vision/vision.md](00-vision/vision.md) | 产品愿景、问题陈述、利益相关者、用户目标 UG | Draft | 0.2.0 | 2026-10-10 |
| 00 | [00-vision/goals.md](00-vision/goals.md) | 目标 G-xxx 与非目标 NG-xxx | Draft | 0.2.0 | 2026-10-10 |
| 00 | [00-vision/constraints.md](00-vision/constraints.md) | 约束 C-xxx 与假设 A-xxx（含验证方法） | Draft | 0.2.0 | 2026-10-10 |
| 01 | [01-requirements/system-prd.md](01-requirements/system-prd.md) | 系统级 PRD、范围、角色、模块划分、MVP 退出条件 | Draft | 0.2.0 | 2026-10-10 |
| 01 | [01-requirements/functional-requirements.md](01-requirements/functional-requirements.md) | 功能需求 FR-<MOD>-xxx（约 100 条） | Draft | 0.2.0 | 2026-10-10 |
| 01 | [01-requirements/non-functional-requirements.md](01-requirements/non-functional-requirements.md) | 非功能需求 NFR-<CAT>-xxx（约 45 条） | Draft | 0.2.0 | 2026-10-10 |
| 01 | [01-requirements/use-cases.md](01-requirements/use-cases.md) | 用例 UC-001 ~ UC-020 | Draft | 0.2.0 | 2026-10-10 |
| 02 | [02-domain/domain-model.md](02-domain/domain-model.md) | 限界上下文、实体、关系、所有权、领域事件 | Draft | 0.2.0 | 2026-10-10 |
| 02 | [02-domain/state-machines.md](02-domain/state-machines.md) | SM-Workspace / SM-WorkspaceInstance / SM-User / SM-Team / SM-Cluster / SM-Snapshot / SM-Volume | Draft | 0.2.0 | 2026-10-10 |
| 02 | [02-domain/invariants.md](02-domain/invariants.md) | 不变量 INV-<CTX>-xxx | Draft | 0.2.0 | 2026-10-10 |
| 03 | [03-architecture/system-context.md](03-architecture/system-context.md) | C4 L1 系统上下文、信任边界、部署变体 | Draft | 0.2.0 | 2026-10-10 |
| 03 | [03-architecture/architecture.md](03-architecture/architecture.md) | C4 L2 容器图、控制面/数据面、扩展策略、插件机制 | Draft | 0.2.0 | 2026-10-10 |
| 03 | [03-architecture/data-flow.md](03-architecture/data-flow.md) | 登录、创建工作空间、访问 IDE、停止、Agent 重连、归档、审计时序 | Draft | 0.2.0 | 2026-10-10 |
| 03 | [03-architecture/adr/README.md](03-architecture/adr/README.md) | ADR-0001 ~ ADR-0010 索引（均为 proposed；ADR-0003 部分 superseded by ADR-0010） | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/identity/](04-subsystems/identity/spec.md) | 身份与认证（spec + interfaces） | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/tenancy/](04-subsystems/tenancy/spec.md) | 租户、Team 树（嵌套）、RBAC（继承）、配额（分层） | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/workspace/](04-subsystems/workspace/spec.md) | 工作空间生命周期（API + Reconciler + Scheduler） | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/runtime/](04-subsystems/runtime/spec.md) | RuntimeProvider 抽象、Agent、Kubernetes Provider、Supervisor | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/gateway/](04-subsystems/gateway/spec.md) | 网络接入网关（HTTP/WS/SSH/tunnel） | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/storage/](04-subsystems/storage/spec.md) | 卷、快照、归档、SnapshotStore | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/scm/](04-subsystems/scm/spec.md) | 项目与代码仓库集成 | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/observability/](04-subsystems/observability/spec.md) | 审计、指标、日志、追踪、用量、通知 | Draft | 0.2.0 | 2026-10-10 |
| 04 | [04-subsystems/plugin-framework/](04-subsystems/plugin-framework/spec.md) | 扩展点、内置/外部插件、SDK | Draft | 0.2.0 | 2026-10-10 |
| 05 | [05-verification/acceptance-criteria.md](05-verification/acceptance-criteria.md) | 验收标准 AC-<MOD>-xxx、AC-NFR-*、AC-INV-* | Draft | 0.2.0 | 2026-10-10 |
| 05 | [05-verification/failure-scenarios.md](05-verification/failure-scenarios.md) | 失败场景 FS-001 ~ FS-025 | Draft | 0.2.0 | 2026-10-10 |
| 05 | [05-verification/traceability.md](05-verification/traceability.md) | 追溯矩阵与一致性检查结果 | Draft | 0.2.0 | 2026-10-10 |
| 06 | [06-execution/milestones.md](06-execution/milestones.md) | 里程碑 MS-00 ~ MS-03（无时长/人力，按依赖与退出条件组织） | Draft | 0.2.0 | 2026-10-10 |
| 06 | [06-execution/implementation-plan.md](06-execution/implementation-plan.md) | 粒度等级、面向 AI 代理的实施约定、任务拆解 T-<SUB>-nn、关键路径、风险 | Draft | 0.2.0 | 2026-10-10 |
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
| OQ-001 | 产品正式名称是否为 "IDEKube Platform"？品牌/商标约束？ | LOW | 使用 IDEKube Platform | PO | open | vision.md |
| OQ-002 | 是否兼容 `.gitpod.yml` 配置格式？ | MEDIUM（影响 WS 配置解析、SCM） | 不兼容；MS-03 提供迁移工具 | PO | open | vision.md |
| OQ-003 | 是否需要 Organization（多 Team 的上层）？ | HIGH（影响领域模型、RBAC、配额继承） | **裁决（2026-10-10，用户）："Team 需要嵌套支持"** → 以 Team 树实现，不引入 Organization 实体；落实于 ADR-0010、FR-TEN-013~019、INV-TEN-009~013、NG-008 改写 | PO + ARCH | decided | goals.md, ADR-0010 |
| OQ-004 | JetBrains IDE 是否为 P0？ | MEDIUM | P1（VS Code Web 为 P0） | PO | open | goals.md |
| OQ-005 | 开源许可证？ | LOW | Apache-2.0（A-001） | PO | open | constraints.md |
| OQ-006 | 目标规模是否 > 5,000 并发工作空间 / > 20 Cluster？ | HIGH（触发 ADR-0004 重评估与分片设计） | **裁决（2026-10-10，用户）："不超过"** → A-002 升级为约束 C-015；ADR-0004 Revisit Trigger 保留为安全阀 | PO | decided | constraints.md C-015 |
| OQ-007 | 是否要求 FIPS / 国密等密码学合规？ | MEDIUM（TLS 与加密库选型） | 不要求 | PO | open | constraints.md |
| OQ-008 | 是否需要 Team 级 BYO Cluster（Cluster 绑定特定 Team）？ | MEDIUM | 支持（`boundTeamIds`） | PO | open | system-prd.md, FR-RT-004 |
| OQ-009 | 工作空间删除后的软删保留期默认值？ | LOW | 7 天 | PO | open | FR-WS-004 |
| OQ-010 | 公开端口是否允许匿名访问？ | MEDIUM（安全） | 允许但默认关闭，Team 设置开启 | PO + SRE | open | FR-NET-004 |
| OQ-011 | 是否需要 SCIM 用户供应？ | MEDIUM | P2 | PO | open | FR-IAM-009 |
| OQ-012 | 自动停止超时默认值？ | LOW | 30 分钟无活动 | PO | open | FR-WS-003 |
| OQ-013 | `Workspace.name` 是否用户可编辑且 Team 内唯一？ | LOW | 是 | PO | open | domain-model.md |
| OQ-014 | WorkspaceInstance 历史是否需要保留上限？ | LOW | 不限（P2 冷表归档） | ARCH | open | domain-model.md |
| OQ-015 | 是否需要"每 Cluster 一个区域 Gateway"部署形态？ | MEDIUM（延迟、DNS 规划） | MS-02 评估（G3 方案） | ARCH + SRE | open | architecture.md, ADR-0005 |
| OQ-016 | 是否接受自研 Go Gateway 而非 Envoy？ | MEDIUM（运维熟悉度、协议边角） | 自研（ADR-0005 I3） | ARCH + SRE | open | architecture.md |
| OQ-017 | `init` 任务失败是否应阻止进入 RUNNING？ | LOW | 不阻止，附 `InitTaskFailed` condition | PO | open | workspace/spec.md |
| OQ-018 | SSH 代理采用"终止并重建"还是"透明转发 + Supervisor 公钥认证"？ | MEDIUM（安全/审计/复杂度） | 终止并重建 | ARCH | open | gateway/spec.md |
| OQ-019 | 审计 outbox 写失败时业务请求是否 fail-closed？ | MEDIUM（可用性 vs 合规） | fail-closed | PO + SRE | open | observability/spec.md |
| OQ-020 | Cluster UNREACHABLE 时的 `stop` 请求：拒绝（MS-01）还是排队（MS-02）？ | LOW | MS-01 拒绝，MS-02 排队 | ARCH | open | failure-scenarios.md FS-001 |
| OQ-021 | 孤儿卷（Provider 有、控制面无）是否自动删除？ | MEDIUM（数据丢失风险） | 不自动删除，仅告警 | SRE | open | failure-scenarios.md FS-012 |
| OQ-022 | 团队规模与可投入时间？ | HIGH（全部估算） | **裁决（2026-10-10，用户）："不适用，因为是 Agent 开发"** → 实施由 AI 编码代理完成；06 层已移除时长/人力估算，改为粒度等级 + 依赖 + 验收条件 + 代理实施约定 | PO | closed (not applicable) | milestones.md, implementation-plan.md §1–2 |
| OQ-023 | 是否需要在 MS-01 就支持 OpenShift（SCC）？ | MEDIUM | MS-02 | PO | open | milestones.md |
| OQ-024 | 前端技术栈（React/TS 假设）是否适合代理实施与用户维护？ | LOW | React + TypeScript | PO | open | implementation-plan.md |
| OQ-025 | Team 删除是否级联到子树？ | MEDIUM（误删风险 vs 便利） | 不级联：要求子 Team 先删除（`TEAM_HAS_CHILDREN`），归档则级联 | PO | open | FR-TEN-018, ADR-0010 §5 |
| OQ-026 | 是否需要"对特定用户在子 Team 显式拒绝"以收窄其继承角色？ | MEDIUM（RBAC 表达力） | 不支持；只能通过 `memberInheritance: none` 整体阻断 member/auditor 继承，owner/admin 不可收窄 | PO + ARCH | open | FR-TEN-014, ADR-0009 补充 |
| OQ-027 | Team `slug` 全局唯一还是父 Team 内唯一？ | LOW（namespace 命名、URL 寻址） | 全局唯一（K8s namespace 与 SSH 用户名需全局可寻址） | ARCH | open | FR-TEN-013, ADR-0010 §1 |

### 5.1 变更记录

| 版本 | 日期 | 变更 |
|---|---|---|
| 0.1.0 | 2026-10-10 | 初稿，全部层级 |
| 0.2.0 | 2026-10-10 | 纳入用户对 OQ-003（Team 嵌套）、OQ-006（规模不超过）、OQ-022（AI 代理实施）的裁决：新增 ADR-0010、FR-TEN-013~019、UC-021/022、INV-TEN-009~013、AC-TEN-013~019、AC-INV-TEN-002、FS-026/027、C-015、OQ-025~027；改写 NG-008、G-005、SM-Team、tenancy spec/interfaces、milestones、implementation-plan；ADR-0003 部分 superseded，ADR-0009 追加继承补充 |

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
| Cluster | RuntimeProvider 的一个具体实例/目标（例如一个 K8s 集群），由一个 Runtime Agent 代表 |
| Runtime Agent | 部署在每个 Cluster 内、出站连接控制面的进程，宿主 RuntimeProvider 插件 |
| IdentityProvider (IdP) | 身份认证源（OIDC、LDAP、SAML、GitHub、本地账号等），以插件实现 |
| Team | 多租户的基本租户单元，拥有成员、项目、工作空间与配额；每个用户另有一个个人 Team |
| Supervisor | 运行在工作空间容器内的代理进程，负责内容初始化、IDE 启动、心跳、端口暴露、SSH |
| Gateway | 工作空间网络接入层，负责 HTTP/WebSocket/SSH 流量的认证与路由 |
| Snapshot | 工作空间持久内容的一个时间点副本（USER 或 ARCHIVE） |
| 期望状态 / 观察状态 | `desiredState`（用户意图）与 `phase`（控制器观察并推进的实际状态） |
| 控制面 / 数据面 | 控制面 = 管理 API 与协调逻辑；数据面 = 工作空间本身及其流量 |
