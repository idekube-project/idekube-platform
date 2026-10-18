# 系统级 PRD

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统级产品需求文档 |
| 状态 | Review |
| 版本 | 0.7.0 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [../00-vision/vision.md](../00-vision/vision.md), [../00-vision/goals.md](../00-vision/goals.md), [../00-vision/constraints.md](../00-vision/constraints.md) |

> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：R-PUA 增加跨 realm 迁移（`user.realm.migrate`，只在 `MANUAL` 来源的绑定中生效）；用户按 realm 隔离（FR-IAM-003）。
> 0.6.1 变更（所有者裁决 10~12）：内容不变；NET 中的"隧道"只指用户侧的 CLI 隧道（tunnel 模式删除，ADR-0031）；数据库灾备目标见 NFR-OPS-004（档 A，ADR-0022 补充 0.6.1）与 ADR-0033。
> 0.6.0 变更（所有者 2026-10-21 裁决）：RT 模块的 Supervisor 同时是工作空间入口代理（ADR-0029），Agent 与 Supervisor 以 Shard CA 的 mTLS 相互确认（ADR-0028）；ADM 模块的数据库恢复改为自动的世代变更与恢复工具（ADR-0030）。
> 0.5.0 变更（所有者 issue #1~#5）：WS 模块增加模板（暂定名，FR-WS-025）；RT 模块的 Supervisor 改为带外数据操作的 sidecar、镜像只适配 idekube-container；NET 模块的 Gateway 改为 Envoy + 自研认证插件、全部入口经 443；ADM 模块增加数据库恢复模式（FR-ADM-009）；本层新增 OQ-066~077 中与范围相关的条目见 README §5。
> 0.4.0 变更：R-PWO 与 R-TWO 的职责按用户 2026-10-19 裁决更新——两者不能修改工作空间设置（`workspace.settings.update`），R-PWO 可执行 Shard 退役的批量归档与重新归档（FR-TEN-022，DQ-19）。

## 1. 范围

本文档定义 IDEKube Platform 的系统级范围、角色、模块划分与需求组织方式。具体需求条目在：
- [functional-requirements.md](functional-requirements.md)（FR）
- [non-functional-requirements.md](non-functional-requirements.md)（NFR）
- [use-cases.md](use-cases.md)（UC）

### 1.1 系统内（In Scope）

| 模块代号 | 模块 | 对应目标 | 简述 |
|---|---|---|---|
| IAM | 身份与认证 | G-002 | 多身份源、用户、会话、令牌、SSH 公钥 |
| TEN | 租户与团队 | G-005 | Team、成员、角色、权限、配额 |
| WS | 工作空间生命周期 | G-003, G-010 | Workspace 创建/启动/停止/休眠/快照/归档/删除；配置文件；模板（暂定名）与 WorkspaceClass 的组合（0.5.0，ADR-0025） |
| RT | 运行时提供者 | G-004 | RuntimeProvider 接口、Cluster 与 Shard（统一分区单元，ADR-0018）注册、K8s Provider、Runtime Agent（每 Shard 一组，主备）、Supervisor（工作空间入口代理与带外数据操作的 sidecar，ADR-0024/0029）、idekube-container 镜像契约（ADR-0023） |
| NET | 网络接入 | G-007 | Shard 与 Gateway（每 Shard 一个；Envoy + 自研认证插件，ADR-0026）：HTTP/WS、SSH over WebSocket、隧道的认证与路由，全部入口可只经 443，端口暴露（无匿名访问，C-016） |
| STO | 存储与快照 | G-003 | 持久卷编排、快照、归档、SnapshotStore 抽象 |
| SCM | 项目与代码仓库 | G-010 | Project、SCM Provider、仓库授权、上下文解析 |
| OBS | 可观测性与审计 | G-008 | 审计事件、指标、日志、追踪、用量计量 |
| PLG | 插件框架 | G-006 | 扩展点、内置/外部插件、SDK |
| ADM | 平台管理 | G-001, G-011 | 配置、WorkspaceClass、全局策略、控制台、CLI |

### 1.2 系统外（Out of Scope）

见 [goals.md 非目标](../00-vision/goals.md#2-非目标non-goals)：IDE 本身、镜像构建（MVP）、Prebuild（MVP）、计费、SCM 托管、通用 PaaS、独立 Organization 实体（NG-008，多级组织由 Team 树覆盖）、FIPS/国密合规构建（NG-011）、SCIM 服务端（NG-012）。另：匿名公开端口被约束 C-016 排除；OpenShift 不在 MS-01/MS-02 范围（C-003，OQ-023）。

## 2. 角色（Actors）

| 角色 ID | 角色 | 作用域 | 说明 |
|---|---|---|---|
| R-PA | 平台管理员 `platform-admin` | 平台 | 部署、配置 IdP/Cluster/WorkspaceClass、管理所有 Team（owner 等价，用户 2026-10-10 确认）与用户、全局策略、授予平台角色；持有全部权限（含不可委派权限与信任锚类权限，FR-TEN-020）。**兼任部署者/运维**（0.3.6，用户裁决，PR-022）：在可访问 DB、KEK 与平台配置文件的部署环境中执行平台侧运维子命令（`idekube-platform migrate`、`config validate`、`admin keys rotate`、`admin preflight`，FR-ADM-008）；这些操作不经公开 API 的授权，以 L0 本地审计文件记录执行主机与 OS 用户 |
| R-PAU | 平台审计员 `platform-auditor` | 平台 | 只读访问全平台审计日志、用量、配置（不含密钥） |
| R-PUA | 平台用户管理员 `platform-user-admin`（如 HR） | 平台 | 列出/查看用户、修改资料（不含 `primaryEmail`）、挂起/恢复/注销用户、撤销会话、跨 realm 迁移用户（0.7.0，FR-IAM-016；只在 `MANUAL` 来源的绑定中生效，经 IdP 映射获得时不含）；不能重置密码、不能授予角色、不能操作权限高于自己的用户、无任何 Team 内权限（FR-TEN-022） |
| R-PWO | 平台工作空间运维 `platform-workspace-operator` | 平台（作用于所有 Team） | 在所有 Team 中查看、启停、改名与固定、快照工作空间，查看 Cluster 与 Shard 上剩余的工作空间，执行 Shard 退役的批量归档与重新归档（0.4.0，DQ-19）；不能进入工作空间（IDE/SSH）、不能修改工作空间设置（class、IDE、环境变量覆盖，0.4.0）、不能删除或提前清除工作空间（FR-TEN-022） |
| R-TO | Team 所有者 `owner` | Team | 拥有 Team 的一切权限，可删除/归档 Team、转移所有权 |
| R-TA | Team 管理员 `admin` | Team（含子树） | 管理成员、角色（只能授予不超出自身权限的角色，因此不可提升为 owner，FR-TEN-021）、项目、配额内分配、Team 设置、创建子 Team；角色沿 Team 树向下继承且不可被子 Team 收窄（FR-TEN-014） |
| R-TM | Team 成员 `member` | Team | 创建/管理自己的工作空间、查看团队项目 |
| R-TAU | Team 审计员 `auditor` | Team | 只读访问本 Team 的审计日志与资源列表 |
| R-TWO | Team 工作空间运维 `workspace-operator`（附加角色） | Team（含子树，可被阻断） | 与某个基础角色叠加持有；在本 Team 中查看、启停、改名与固定、快照他人的工作空间；不能进入工作空间、不能修改工作空间设置（0.4.0）、不能删除、不能管理成员（FR-TEN-021/022） |
| R-DEV | 开发者 | — | 泛称，通常为某 Team 的 `member`；在"个人 Team"中为 `owner` |
| R-SYS | 系统内部组件 | — | Runtime Agent、Gateway 等以服务身份调用 API；Supervisor 不调用控制面，只接受本 Shard Agent 的连接（ADR-0024） |
| R-PLG | 插件开发者 | — | 非运行时角色，使用 SDK 开发扩展 |

角色与权限的精确矩阵在 [functional-requirements.md](functional-requirements.md#ten-租户与团队)：FR-TEN-003（Team 基础角色）、FR-TEN-020（PLATFORM 类权限与平台角色）、FR-TEN-022（预定义职能角色）。一个用户在每个 Team 有一个基础角色，可叠加附加角色，并可持有平台角色；有效权限取并集（FR-TEN-005，ADR-0017）。

## 3. 关键用户旅程（高层）

```mermaid
flowchart LR
  A[平台管理员部署平台] --> B[配置 IdP]
  B --> C[注册 Cluster]
  C --> D[定义 WorkspaceClass]
  D --> E[Team Owner 创建 Team 并邀请成员]
  E --> F[开发者登录]
  F --> G[从仓库 URL 创建 Workspace]
  G --> H[在浏览器 IDE / SSH 中开发]
  H --> I[停止 / 自动休眠]
  I --> J[恢复 / 快照 / 归档 / 删除]
  H --> K[审计员查询操作记录]
```

## 4. 需求优先级定义

| 优先级 | 含义 | 里程碑 |
|---|---|---|
| P0 | MVP 必须；缺失则产品不可用 | MS-01 |
| P1 | Beta 必须；企业试点需要 | MS-02 |
| P2 | GA 期望；可延后 | MS-03 |
| P3 | 远期 | 未排期 |

## 5. 需求条目格式

每条 FR/NFR 均包含：**ID、描述、理由（Rationale）、优先级、来源/假设状态、验证方法**。来源取值：`用户`（用户原话）、`推导`（从目标/约束推导）、`假设 A-xxx`、`同类产品惯例`。

## 6. 系统级需求总览（摘要，详见各文档）

| 类别 | 数量 | 核心条目 |
|---|---|---|
| 功能需求 FR | 数量以 README §3 状态表为准（0.3.6 起本文档不再维护第二份计数，PR-027） | FR-WS-001（创建）、FR-RT-001（Provider 接口）、FR-IAM-001（多 IdP）、FR-TEN-003（RBAC）、FR-NET-001（网关路由） |
| 非功能需求 NFR | 同上 | NFR-SCA-001（水平扩展）、NFR-AVL-002（控制面降级）、NFR-SEC-004（工作空间隔离）、NFR-PERF-001（冷启动） |
| 用例 UC | 同上 | UC-005（从仓库创建工作空间）、UC-014（Shard/Cluster 失联与丢失）、UC-023（IdP 停用传播） |

## 7. 系统级验收门（Definition of Done for MVP）

MVP（MS-01）视为达成退出条件当且仅当：
1. 所有 P0 FR **与 P0 NFR** 对应的 AC 通过（见 [05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md)；0.3.6 扩展到 NFR，PR-023）。
2. [failure-scenarios.md](../05-verification/failure-scenarios.md) 中标记为 P0 的失败场景均有自动化或手动验证通过。
3. 追溯矩阵中没有"孤儿需求"（无 UC 或无 AC 的 P0 FR；无 AC 或评审记录的 P0 NFR）。
4. 对抗性评审中无未关闭的 BLOCKER / HIGH 级发现。

## 8. 开放问题（Open Questions）

开放问题的**唯一权威登记表**位于 [../README.md §5 Open Questions](../README.md#5-open-questions)（列：OQ-xxx、问题、影响、默认假设、决策者、状态）。本层产生的 OQ：OQ-001 ~ OQ-012；0.3.0 新增 OQ-029、OQ-030（IdP 单向同步细节）；0.3.3 新增 OQ-036 ~ OQ-040（权限模型 v2，其中 OQ-036 ~ OQ-039 已裁决）；0.3.6 新增 OQ-053（CRD 决策与 DB RPO/RTO，deferred）、OQ-057（0.3.8 不再适用）、OQ-058、OQ-059；0.3.8 新增 OQ-062（team 端口与浏览器隔离的告知或控制）、OQ-063（local 账号的邮箱验证语义）（见 README）。
