# 实施计划

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 实施计划 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [milestones.md](milestones.md), [../04-subsystems/](../04-subsystems/identity/spec.md), [../03-architecture/adr/README.md](../03-architecture/adr/README.md), [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md) |

> 任务 ID：`T-<SUB>-<nn>`。**0.2.0 变更**：依据 OQ-022 裁决（实施由 AI 编码代理完成），移除全部人日/人周/人月估算；改用**粒度等级**（§1）、依赖顺序、可并行轨道与验收条件组织任务，并新增 §2 "面向 AI 代理的实施约定"。**0.3.0 变更**：依 OQ 批注裁决新增/调整任务——T-TEN-12、T-IAM-11、T-WS-15、T-RT-13、T-NET-10~12、T-STO-06/07；T-NET-09 移除 public 端口；前端确定为 Vue 3 + Vue Router + Vite + TypeScript（OQ-024）。**0.3.1 变更**：T-BASE-07 改为组装层显式注册 + 生成式装饰器（ADR-0015）；新增 T-NET-13（Gateway 运维访问日志）；T-RT-04/05/06 按 NFR-SEC-010 去除预置凭据；T-PLG-02 包装复用 T-BASE-07。**0.3.3 变更**（ADR-0017）：改写 T-TEN-01（`roles`/`role_bindings`）、T-TEN-03（并集判定与 `AccessSnapshot`）、T-TEN-12（映射扩展）、T-IAM-08（权限注解、`UpdateUser`、删除门面）；新增 T-TEN-13~15、T-IAM-12/13（MS-03）。**0.3.4 变更**（ADR-0018）：T-RT-01/02/03/04/05/08/09/13、T-IAM-06、T-WS-04/05、T-STO-06、T-NET-08/11 改为以 Shard 为键（`shard_leases` + epoch、所有权标签与删除前置条件、Shard namespace 内按 Team 隔离）；新增 T-RT-14（Shard 内主备与本地选主，MS-02）、T-RT-15（多 Shard 与 Shard 排空/强制退役，MS-03，C 级）；T-RT-13、T-NET-11 移至 MS-03。**0.3.5 变更**（ADR-0019）：§3 注明 `idekube-platform` 的运维子命令与 `idekube-supervisor` 的 `run`/`snapshot` 子命令；快照辅助实例并入 supervisor，`snapshot` 子命令落在 T-STO-03c（T-RT-05e、T-RT-06 同步注明），不新增任务。

## 1. 任务粒度等级

| 等级 | 定义 | 代理执行方式 |
|---|---|---|
| **A** | 单个代理一次会话可独立完成：边界清晰、单一子系统/模块、有明确输入文档与可自动验证的测试；典型变更面 ≤ 一个包 + 其测试 | 直接执行 |
| **B** | 需先拆为 2–5 个 A 级子任务（本文档已给出拆分或要求执行前拆分并登记为 `T-xxx-nna/b/c`） | 先拆分，再逐个执行 |
| **C** | 史诗：跨子系统、需要先做设计补充或接口冻结 | 先产出设计补充（更新 04 文档）→ 拆为 B/A |

## 2. 面向 AI 代理的实施约定

每个任务在执行前必须具备（缺失则先补齐再执行）：

| 要素 | 要求 |
|---|---|
| **输入文档** | 列出必须阅读的文档与章节（spec/interfaces/ADR/状态机/不变量），以及上游任务产出的代码路径 |
| **输出产物** | 代码路径（包/文件）、proto、迁移脚本、配置 schema、文档更新（若接口变化必须同步 04 interfaces.md） |
| **验收 AC** | 至少一条 05/acceptance-criteria.md 中的 AC-ID；若为基础设施任务，给出等价的可验证条件 |
| **独立可验证测试** | 任务自带单测/集成测试，`make test-<sub>` 或指定命令可单独运行并在 CI 通过；不得依赖未实现的其他任务（用 mock/fake 替代，mock 接口来自 04 interfaces.md） |
| **不变量守卫** | 若任务触及某 INV，必须新增或扩展对应的 AC-INV 测试 |
| **完成定义** | 测试通过 + lint/depguard 通过 + 文档同步 + 在 PR 描述中引用 FR/AC/ADR ID |
| **禁止事项** | 不得修改 `internal/core` 对具体插件的依赖方向（INV-PLG-001）；不得绕过 `TenantScope`（INV-TEN-008）；不得在未更新 ADR 的情况下改变架构决策；不得用 `init()` 或空白 import 注册插件、不得绕过 `Point` 调用插件（ADR-0015）；不得把工作空间机密写入任何集群对象、文件或日志（NFR-SEC-010）；日志只用 `log/slog`（唯一例外见 T-NET-13） |

任务卡模板（代理执行前填写并附在 PR 中）：

```
Task: T-WS-04a
Inputs: 04-subsystems/workspace/spec.md §5.1; 02-domain/state-machines.md §1 (T1–T7); 04-subsystems/runtime/interfaces.md §5 ProviderClient; ADR-0006
Outputs: internal/core/workspace/reconcile_start.go (+ _test.go); 无 proto 变更
Acceptance: AC-WS-001, AC-WS-018, AC-NFR-AVL-007 (PENDING/PROVISIONING 子集)
Verify: go test ./internal/core/workspace/... -run TestReconcile_StartPath ; 使用 fake ProviderClient
Invariants: INV-WS-002, INV-WS-003, INV-WS-012
```

## 3. 仓库结构（建议）

```
idekube-platform/
├── cmd/
│   ├── idekube-platform/      # server | controller | gateway | all-in-one；运维：migrate | config validate | admin keys rotate
│   ├── idekube-agent/
│   ├── idekube-supervisor/    # run | snapshot
│   └── idekube/              # CLI
├── proto/idekube/**/v1/*.proto
├── internal/
│   ├── core/                 # 禁止依赖 plugins/** (depguard)
│   │   ├── iam/ tenancy/ workspace/ runtime/ gateway/ storage/ scm/ observability/ plugin/
│   │   ├── db/ (migrations, repository base, outbox, leases)
│   │   └── crypto/
│   ├── server/ controller/ gateway/ agent/ supervisor/   # 进程装配
│   └── gen/                  # protoc 生成
├── plugins/
│   ├── identity/{local,oidc,ldap,saml,github,gitlab}/
│   ├── runtime/{kubernetes,docker}/
│   ├── snapshotstore/s3/
│   ├── scm/{github,gitlab,generic}/
│   ├── audit/{database,stdout,webhook,s3}/   # L0 本地审计文件在 internal/core/observability（核心内建，ADR-0014）
│   ├── notify/{ide,webhook}/
│   ├── ide/vscode-web/
│   ├── scheduler/{capacity,affinity,region}/
│   └── crypto/file/
├── pkg/plugin/sdk/           # 对外 SDK
├── conformance/
├── web/                      # 控制台 SPA：Vue 3 + Vue Router + Vite + TypeScript（pnpm，Node 24；OQ-024）
├── deploy/helm/{idekube-platform,idekube-agent}/  deploy/compose/
└── docs/
```

## 4. 任务拆解（按子系统）

列：ID | 任务 | 粒度 | 依赖 | 输入文档 | 验收。输入文档以子系统 spec/interfaces 为默认，仅列出额外项。

### 4.1 跨切面 / 基线（MS-00）

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-BASE-01 | 仓库骨架、Go module、Makefile、CI（lint/test/build/image） | A | — | §3 | CI 绿；`make test` 可运行 |
| T-BASE-02 | proto 工程：buf、Connect 代码生成、OpenAPI 生成、TS 客户端生成 | A | T-BASE-01 | ADR-0008 | 一个示例 RPC 端到端（gRPC + JSON） |
| T-BASE-03 | 配置加载（文件/env/flag）、JSON Schema、`config validate` | A | T-BASE-01 | FR-ADM-001 | AC-ADM-001 |
| T-BASE-04 | DB 层：连接、迁移框架、`TenantScope`/`SubtreeScope` Repository 基类、outbox 表与消费者、`leases` 表与选主 | B → 04a 迁移框架+连接；04b Repository 基类+静态检查；04c outbox+NOTIFY 消费者；04d leases | T-BASE-01 | ADR-0004, ADR-0003, ADR-0010 §3 | 单测；AC-NFR-ISO-001 静态检查接入 |
| T-BASE-05 | 加密：信封加密库、KeyProvider 接口与 `file` 实现 | A | T-BASE-04 | plugin-framework/interfaces.md §5 | AC-NFR-SEC-002 基础 |
| T-BASE-06 | observability 库：指标注册、日志（脱敏）、OTel、健康端点、审计中间件 + 本地审计文件库（L0）+ Dispatcher + database/stdout sink | B → 06a 指标/日志/健康；06b OTel；06c 审计中间件+outbox（fail-closed）；06d 本地审计文件库（单写者、组提交、轮转、游标）；06e Dispatcher+sinks（`id` 去重） | T-BASE-04 | observability/spec.md, ADR-0014 | AC-OBS-002/003/007, AC-OBS-001（部分）, AC-OBS-009（server/controller 部分） |
| T-BASE-07 | 插件框架核心：`Point[S, T]`（Register/Build/Get/All/One，无包级状态）、Invoker（截止时间/熔断/指标/traceparent/只读重试）、proto 代码生成器（直连适配器、装饰器、外部客户端，含流式桥接）、静态检查 | B → 07a `Point` 与配置 schema 校验；07b 代码生成器与 Invoker；07c depguard、`gochecknoinits`、禁止对 `plugins/**` 空白导入 | T-BASE-01, T-BASE-02 | ADR-0007, ADR-0015, plugin-framework spec §6 | AC-PLG-001/002/004/007 |
| T-BASE-08 | HTTP/Connect 服务器、认证/授权/审计/幂等中间件链、错误模型 | B → 08a 服务器+错误模型；08b 中间件链（以 fake Principal/Authorizer） | T-BASE-02, 06 | architecture.md §9 | 中间件单测 |
| T-BASE-09 | Helm Chart 骨架（platform/agent）、`all-in-one`、kind 开发脚本 | A | T-BASE-01 | system-context.md §4 | `make dev-up` 空壳 |
| T-BASE-10 | 集成测试框架（kind + 真实 Agent 占位 + mock IdP/SCM + 测试数据构造器） | B → 10a 框架与 fixtures；10b mock IdP/SCM；10c CI 接入 | T-BASE-09 | 05/acceptance-criteria.md 方法定义 | 一个端到端空测试在 CI 运行 |

### 4.2 identity

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-IAM-01 | 数据模型与迁移 | A | T-BASE-04 | identity/spec.md §4 | 迁移单测 |
| T-IAM-02 | Identity Broker：登录流程编排、state/nonce/PKCE、JIT、linkByEmail、域白名单 | B → 02a 流程与 state 存储；02b JIT/关联/白名单 | T-IAM-01, T-BASE-07 | ADR-0002, data-flow §1 | AC-IAM-003/007 |
| T-IAM-03 | 内置 `oidc` 插件 | A | T-IAM-02 | identity/interfaces.md §4 | AC-IAM-001 |
| T-IAM-04 | 内置 `local` 插件（Argon2id、锁定、重置） | A | T-IAM-02 | — | AC-IAM-006 |
| T-IAM-05 | Session Service（JWT 签发/刷新/撤销/轮换、JWKS） | A | T-IAM-01, T-BASE-05 | — | AC-IAM-004 |
| T-IAM-06 | PAT、SSH Key、服务身份签发（含按 Shard 签发/轮换 Gateway 凭据与 Agent 凭据，AGENT 的 subjectRef = shardId） | A | T-IAM-05 | ADR-0011, ADR-0018 §7 | AC-IAM-005/011/012, AC-RT-019 |
| T-IAM-07 | 用户状态机与撤销传播（事件 → tenancy/workspace/gateway） | A | T-IAM-05 | SM-User | AC-IAM-008 |
| T-IAM-08 | 用户/IdP 管理 API：每个 RPC 声明 `user.*` / `idp.*` 权限；`UpdateUser`（`primaryEmail` 约束，OQ-040）；挂起/注销调用 `GrantGuard.EnsureNotLastPlatformAdmin`；不含授予平台角色 | A | T-IAM-02, T-TEN-03 | FR-ADM-006, FR-TEN-020, ADR-0017 | AC-ADM-006 |
| T-IAM-09 | 登录时单向同步：Identity 属性/组快照更新 + 调用 tenancy `MappingSyncer`（MS-02） | A | T-TEN-12 | FR-IAM-009, ADR-0013 | AC-IAM-009 |
| T-IAM-10 | `ldap` / `saml` / `github` / `gitlab` IdP 插件（MS-02）；每个为一个 A 级任务，saml 为 B；`ldap` 须实现 `ListDirectory`（interface 1.1） | A×3 + B | T-IAM-02 | identity/interfaces.md §4 | AC-IAM-001, AC-IAM-014（ldap 部分） |
| T-IAM-11 | IdP 目录同步（controller 全局任务）：`ListDirectory` 宿主调用、逐用户短事务、停用处置、安全阀 `DEPROVISION_HELD`、`idp_sync_runs`、管理 API、IdP 级 `sessionMaxAge`（MS-02） | B → 11a 宿主调用与运行记录；11b 停用处置与安全阀；11c 管理 API 与 `sessionMaxAge` | T-IAM-09, T-BASE-04d | FR-IAM-014, ADR-0013, data-flow §9 | AC-IAM-014, FS-029 |
| T-IAM-12 | 用户管理委派（MS-03）：非 platform-admin 调用者的 `GrantGuard.CheckTarget` 目标规则；`platform-user-admin` 端到端（UC-024） | A | T-IAM-08, T-TEN-14 | FR-ADM-006, FR-TEN-021, INV-TEN-016 | AC-TEN-021(6), AC-TEN-022 |
| T-IAM-13 | IdP 附加角色与平台角色映射（MS-03）：静态 flag `identity.groupMapping.allowPlatformRoles`、`platformRoleMappings`/`additionalRoles` 配置与校验、登录时与目录同步传入映射配置 | A | T-IAM-09, T-IAM-11, T-TEN-12 | FR-IAM-009, ADR-0017 决策 7 | AC-IAM-015, FS-032 |

### 4.3 tenancy

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-TEN-01 | 数据模型（含 `parent_team_id`/`path`/`depth`/`archived_reason`、`member_inheritance`、`memberships.source_provider_id` 与映射行 CHECK、`memberships.role` 基础角色 CHECK、`roles`（`scope`/`rank`）与内置角色种子、`role_bindings`（复合外键与唯一索引）、`role_catalog_epoch`；不含 `allow_public_ports` 与 `platform_role_bindings`） | A | T-BASE-04 | tenancy/spec.md §4, ADR-0010, ADR-0017 | 迁移单测；INV-TEN-010/014/015 约束测试 |
| T-TEN-02 | Team/Membership Service + 状态机 + LAST_OWNER + 个人 Team（根 Team 场景） | A | T-TEN-01 | SM-Team | AC-TEN-001/002/005/007 |
| T-TEN-03 | Authorizer（ADR-0017）：权限目录常量（TEAM/PLATFORM 类）与 RPC 注解静态检查、`AccessSnapshot`/`PlatformAccess`（有效基础角色 + 权限并集，含祖先遍历，MS-01 时深度 0）、矩阵测试生成器、缓存与失效、基础/平台角色授予上界、`RoleBindingService` 的平台角色部分、`LAST_PLATFORM_ADMIN` 守卫 | B → 03a 目录、注解检查与判定；03b 有效基础角色（继承）、并集与缓存；03c 平台角色绑定、授予上界与守卫 | T-TEN-01 | tenancy/spec.md §5.1/§5.5/§5.7 | AC-TEN-003/004/020（MS-01）、AC-TEN-014（MS-02）、AC-INV-TEN-004（MS-01 部分） |
| T-TEN-04 | Quota Reserve（祖先链锁 + 子树聚合）与 Settings 有效值（继承 + 上限） | B → 04a 有效配额/设置解析；04b Reserve 事务与锁协议；04c 并发测试 | T-TEN-01 | tenancy/spec.md §5.2, INV-TEN-007/011 | AC-TEN-006/008（MS-01）、AC-TEN-015/019（MS-02）、FS-007/026 |
| T-TEN-05 | 平台策略存储与 API（FR-ADM-003） | A | T-TEN-01 | — | AC-ADM-003 |
| T-TEN-06 | 邀请流程、Team 归档/删除（MS-02） | A | T-TEN-02 | — | AC-TEN-011 |
| T-TEN-07 | Team Tree Service：创建子 Team、GetTeamTree/ListAncestors、深度/PERSONAL/父状态守卫（MS-02） | A | T-TEN-02 | ADR-0010 §1, INV-TEN-009/010 | AC-TEN-013 |
| T-TEN-08 | 级联归档与自底向上删除、`PARENT_ARCHIVED` 语义、事件扇出（MS-02） | A | T-TEN-07 | tenancy/spec.md §5.3, SM-Team | AC-TEN-018, FS-027 |
| T-TEN-09 | 继承成员视图（`ListMembers includeInherited`、`GetEffectiveRole`）、审计 `via`（MS-02） | A | T-TEN-03b | FR-TEN-017 | AC-TEN-017 |
| T-TEN-10 | `MoveTeam`（防环、深度、配额重校验、path 重写）（MS-03） | A | T-TEN-07, T-TEN-04 | FR-TEN-016 | AC-TEN-016, FS-026 |
| T-TEN-11 | 树不变量 property test + invariant-checker 规则（INV-TEN-009~013）（MS-02） | A | T-TEN-07/08 | invariants.md | AC-INV-TEN-002 |
| T-TEN-12 | `MappingSyncer`（映射配置由调用方传入；单 IdP 差集、MANUAL/他 IdP 冲突、不可映射 owner）与映射行只读（`MEMBERSHIP_MANAGED_BY_IDP`）（MS-02；附加/平台角色绑定的差集在 MS-03 由 T-IAM-13 驱动扩展） | A | T-TEN-02 | tenancy/spec.md §5.4, INV-TEN-014 | AC-IAM-009, AC-INV-TEN-003 |
| T-TEN-13 | 自定义角色（MS-03）：`RoleService` CRUD、不可委派校验、`maxCustomRoles`、`ROLE_IN_USE`、角色目录 epoch 与 `tenancy.role.changed` 失效/令牌撤销 | A | T-TEN-03 | tenancy/spec.md §5.5/§5.6, FR-TEN-009 | AC-TEN-009, FS-033 |
| T-TEN-14 | 附加角色绑定（MS-03）：`RoleBindingService` 的 Team 部分、直接成员要求与级联删除、继承与阻断、授予上界、`GrantGuard.CheckTarget`、`GetEffectiveRole` 来源明细与审计 `via` | B → 14a 绑定 API 与上界；14b 判定集成、继承与解释 | T-TEN-03, T-TEN-09 | tenancy/spec.md §5.1/§5.5, FR-TEN-021 | AC-TEN-021, AC-INV-TEN-004 |
| T-TEN-15 | 预定义职能角色（MS-03）：`workspace-operator`、`platform-user-admin`、`platform-workspace-operator` 种子与矩阵测试 | A | T-TEN-14 | FR-TEN-022 | AC-TEN-022 |

### 4.4 workspace

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-WS-01 | 数据模型（`name` 无唯一约束；`shard_id`；`port_exposures.visibility` CHECK 仅 private/team） | A | T-BASE-04 | workspace/spec.md §4 | 迁移单测；INV-WS-002 部分唯一索引测试；INV-WS-013 CHECK 测试 |
| T-WS-02 | Workspace API（create/start/stop/delete/get/list/update）+ generation 乐观锁 + 幂等 | B → 02a create（含配额预留、SCM 上下文）；02b start/stop/delete 命令与乐观锁（含 Cluster `UNREACHABLE` 时 MS-01 拒绝 stop）；02c list/get/update（name 可重名、不改 generation） | T-WS-01, T-TEN-03/04, T-SCM-02 | state-machines §1.4 | AC-WS-001/002/012/022, AC-WS-021（MS-01 部分） |
| T-WS-03 | 状态订阅（NOTIFY → SSE/stream） | A | T-WS-02 | ADR-0008 | AC-WS-010 |
| T-WS-04 | Reconciler 核心（按 Shard 租约持有者协调；`shardId` 为空时 global） | C → 04a 创建/启动路径（T1–T7）；04b 停止/删除路径（T8–T10, T19–T20）；04c deadline 与 FAILED（NFR-AVL-007，含按 Shard 累计失联顺延与上限）；04d Resync 处理（FR-RT-008，含确定性名称直读与 `OwnershipConflict`）；04e 表驱动状态机测试套件（含 T23/T24 与 Shard 失联守卫） | T-WS-01, T-RT-03 | ADR-0006, ADR-0018, state-machines §1 | AC-WS-018, AC-WS-021, AC-NFR-AVL-005/007, AC-RT-017（单 Shard）, FS-004/006/008 |
| T-WS-05 | Scheduler（对 (Cluster, Shard) 对 filter/score，单集群退化；读取有效设置；只选 Agent `CONNECTED` 的 Shard；容量按来源打分；Shard 绑定与解绑） | A | T-RT-02, T-TEN-04a | workspace/spec.md §5.2, ADR-0011, ADR-0018 §9 | AC-RT-004, AC-NET-011（绑定部分） |
| T-WS-06 | 心跳/活动/自动停止/Unreachable | A | T-WS-04b | FR-WS-003/017 | AC-WS-003/017, FS-005 |
| T-WS-07 | Config Resolver + `.idekube.yaml` schema（`visibility: public` → private + `ConfigWarning`） | A | T-WS-02 | workspace/spec.md §5.4 | AC-WS-011, AC-WS-009（配置部分） |
| T-WS-08 | EnvVar 三级作用域与注入 | A | T-WS-01, T-BASE-05 | — | AC-WS-008 |
| T-WS-09 | Port Service + Route Publisher | A | T-WS-04a | gateway/interfaces.md §2 | AC-WS-009 |
| T-WS-10 | WorkspaceClass / IDE 管理 API，`vscode-web` IDE 插件 | A | T-WS-01 | plugin-framework/interfaces.md §3 | AC-WS-007/015, AC-ADM-002 |
| T-WS-11 | 启动日志（workspace_events）与 Logs API | A | T-WS-04a | — | AC-WS-020 |
| T-WS-12 | GC/Purger（软删 → 硬删） | A | T-WS-04b, T-STO-01 | — | AC-WS-004 |
| T-WS-13 | 快照 API 门面、Archiver/Restorer、pinned、maxRunningDuration（MS-02） | B → 13a 快照门面；13b Archiver（T12–T14）；13c Restorer（T15–T17）；13d pinned/maxDuration | T-STO-02/03 | INV-WS-006/007 | AC-WS-005/006/014/016 |
| T-WS-14 | 多集群调度打分插件链（MS-02） | A | T-WS-05 | plugin-framework/interfaces.md §4 | AC-RT-004 |
| T-WS-15 | Cluster `UNREACHABLE` 时排队的 stop：API 写入、Reconciler 等待对账后执行、计时器暂停（MS-02） | A | T-WS-04b, T-RT-03c | FR-WS-021, INV-WS-001 | AC-WS-021（MS-02 部分） |

### 4.5 runtime

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-RT-01 | proto：`runtime.provider.v1`（含 `Configure`、`ListUnownedObjects`、能力位）、`runtime.agent.v1`（`ShardConfig`、`Hello`/`Command`/`AgentMessage` 的 epoch）、`runtime.supervisor.v1` | A | T-BASE-02 | runtime/interfaces.md | buf lint；生成代码编译 |
| T-RT-02 | Cluster 与 Shard 模型（Cluster 管理生命周期 + 派生健康；Shard 的 `provider_scope` 唯一约束与 Agent 上报字段）、按 Shard 的注册令牌、Cluster API、状态机（SM-Cluster、SM-Shard）、`shard_capacity`；Cluster 创建时以请求的作用域自动创建 `default` Shard 并签发其 Gateway 凭据与 Agent 注册令牌 | A | T-BASE-04, T-IAM-06 | SM-Cluster, SM-Shard, ADR-0011, ADR-0018 | AC-RT-003, AC-NET-011（default 部分） |
| T-RT-03 | 控制面 Agent Endpoint：Connect 流、命令/事件、`shard_leases` 与 epoch fencing（ADR-0018 §5）、按 shardId 路由的 ProviderClient、Resync Coordinator（全局 ID 查找、批量阈值、`UNLABELED`/`UNOWNED` 登记） | B → 03a 流与命令/事件关联（含 epoch 校验）；03b `shard_leases` 条件更新与时序预算；03c 按 Shard 的 Resync 与所有权规则 | T-RT-02 | ADR-0001, ADR-0018, data-flow §5 | AC-RT-012, AC-RT-015（fake）, AC-RT-019, FS-001/037 |
| T-RT-04 | idekube-agent：Connection Manager（`Hello` 带 localTerm/epoch/配置摘要，拒收低 epoch 命令）、Provider Host（内置，启动时 `Configure`）、Heartbeat Buffer、Supervisor Relay（Register 时以 `VerifyInstancePeer` 校验身份证明并核对 Shard 归属，通过后 instance/workspace token 与机密只在内存下发，ADR-0016/0018；Register 并发上限） | B → 04a 连接/重连/握手（单 Agent，备用见 T-RT-14）；04b Provider Host；04c Supervisor Relay | T-RT-01 | runtime/spec.md §5.1/§5.3, NFR-SEC-010 | 与 fake 控制面的集成测试；AC-NFR-SEC-010（Agent 部分） |
| T-RT-05 | Kubernetes Provider | C → 05a 实例与卷 CRUD；05b Informer 观察与事件；05c 隔离（Namespace/NetworkPolicy/PSS）；05d 镜像凭据；05e 快照 Job（supervisor 镜像，运行 `idekube-supervisor snapshot`，ADR-0019）；05f ListInstances/ListVolumes（限 Shard namespace 与 shard-id；卷标签 volume/workspace/team/shard id、`attached`）/`ListUnownedObjects`/删除带 Preconditions、无集合删除（INV-RT-010）；05h 同 namespace 跨 Team 引用校验与保留标签剥离、按 Team 标签的 NetworkPolicy（INV-RT-011）；05g 实例身份：`idk-workspace` ServiceAccount（无 RBAC）、投射 token 卷、TokenReview 版 `VerifyInstancePeer`（ADR-0016，INV-RT-008），以及"除镜像拉取 Secret 外不创建凭据对象"（INV-RT-007） | T-RT-04b | runtime/spec.md §5.2 | AC-RT-002/005/006/007/008/013 |
| T-RT-06 | idekube-supervisor（`run` 子命令；`snapshot` 子命令见 T-STO-03c） | B → 06a Register（校验 Agent TLS 证书；每次 Register/重连重新读取 `IDEKUBE_IDENTITY_PROOF_FILE` 出示身份证明）/InstanceSpec/contentInit；06b config 上报与 tasks；06c IDE 启动与反代；06d 心跳/端口发现/SIGTERM | T-RT-01 | runtime/spec.md §5.3, NFR-SEC-010, ADR-0016 | AC-WS-001/011, AC-RT-006, AC-RT-013, AC-NFR-SEC-010 |
| T-RT-07 | Supervisor 内置 SSH 服务 | A | T-RT-06 | gateway/spec.md §5.4 | AC-NET-005 |
| T-RT-08 | 一致性测试套件（runtime，含 §12 第 11~13 项） | A | T-RT-05 | runtime/spec.md §12 | AC-RT-001, AC-RT-016 |
| T-RT-09 | Agent Helm Chart（每个 Shard 一个 release，安装到 Shard namespace）：Shard namespace 内的 Role + 最小集群级授权（`tokenreviews`，可选只读 nodes；下限待 OQ-044）、备用开关、安装自检（权限清单与 namespace 平台独占） | A | T-RT-04 | runtime/spec.md §5.2, NFR-SEC-011 | AC-RT-003, AC-RT-019（权限清单） |
| T-RT-10 | cordon/drain/decommission（MS-02） | A | T-RT-02 | — | AC-RT-009 |
| T-RT-11 | Docker Provider（MS-02） | B → 11a 实例/卷；11b 观察；11c 一致性通过 | T-RT-01, 08 | — | AC-RT-011 |
| T-RT-12 | 外部 Provider 宿主模式（MS-02） | A | T-PLG-02 | — | UC-017 |
| T-RT-13 | Shard 管理 API（create/update/cordon/decommission、Gateway/Agent 凭据轮换、注册令牌重发、作用域唯一）、`maxShardsPerCluster`、按 Shard 下发 `ShardConfig`（MS-03，OQ-045） | A | T-RT-02, T-NET-08 | runtime/interfaces.md §4, ADR-0011, ADR-0018 | AC-NET-011 |
| T-RT-14 | Shard 内主备：Provider 能力 `localLeaderElection`（K8s Lease）、只有 leader 兑换令牌/连控制面/受理 Supervisor/建隧道、失去 leadership 的停止顺序、SIGTERM 显式交接、同一 Agent 快速重新获取（MS-02） | B → 14a K8s Lease 选主与 `AcquireLeadership`；14b Agent 角色切换与 NOT_PRIMARY；14c 冷启动凭据（create-only）与切换宽限 | T-RT-04, T-RT-05 | ADR-0018 §4, runtime/spec.md §5.5 | AC-RT-014, AC-NFR-AVL-008, FS-002/035/038/039 |
| T-RT-15 | 多 Shard 启用：多组 Agent 共存、Shard 排空（FR-WS-023 联动）与强制退役、Cluster 健康派生、能力位协商拒绝旧 Agent（MS-03） | C（先在 04-subsystems/runtime 补设计，再拆 A 级任务） | T-RT-13, T-RT-14, T-WS-04 | ADR-0018 §8/§13, UC-026 | AC-RT-015/017（真实多 Shard）, AC-RT-018, FS-034/040/044/045 |

### 4.6 gateway

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-NET-01 | `gateway.v1` proto 与 server 侧 GatewayService（按 Shard 凭据鉴权；`GetShardConfig`、按 Shard 过滤的 WatchRoutes/WatchRevocations、`ReportAuditEvents` 接收） | A | T-WS-09, T-IAM-05 | gateway/interfaces.md §2 | 单测；INV-IAM-006（Gateway 部分） |
| T-NET-02 | Gateway 进程骨架：Listeners、Router（subdomain）、本地缓存与 Control Sync | A | T-NET-01 | gateway/spec.md §5.1 | AC-NET-001（路由部分） |
| T-NET-03 | 认证（JWT/撤销/端口策略，无匿名旁路）、Callback、cookie 作用域、认证后的启动进度页（`/_idk/status`） | A | T-NET-02 | ADR-0005, ADR-0012, data-flow §3 | AC-NET-003/004, AC-NFR-SEC-009 |
| T-NET-04 | 反代（HTTP/1.1、HTTP/2、WebSocket、SSE）、上游 direct dialer、连接池 | B → 04a HTTP/WS 反代；04b 连接池与超时；04c 真实 VS Code Web 回归 | T-NET-02 | — | AC-NET-001（IDE 终端交互） |
| T-NET-05 | SSH 代理 | B → 05a 公钥认证与授权；05b 上游转发 | T-NET-03, T-RT-07 | OQ-018 | AC-NET-005 |
| T-NET-06 | TLS 模式、`X-Forwarded-*` 信任、降级模式 | A | T-NET-02 | — | AC-NET-007/010, FS-013 |
| T-NET-07 | 工作空间访问 token 签发端点（server 侧） | A | T-IAM-05, T-TEN-03 | — | AC-NET-003 |
| T-NET-08 | tunnel 模式（Gateway 端 + Agent 端；Hello 校验 shard_id/凭据/epoch，只保留 epoch 最高的隧道）（MS-02） | B → 08a Gateway TunnelService；08b Agent 端；08c 故障恢复 | T-NET-04, T-RT-04 | gateway/interfaces.md §3 | AC-NET-008 |
| T-NET-09 | path 路由模式、CLI 隧道、限流（MS-02）（0.3.0 删除 public 端口） | A×3 | T-NET-04 | — | AC-NET-002/006/009 |
| T-NET-10 | Gateway 的 Shard 绑定：启动时 `GetShardConfig`、证书覆盖校验、只加载本 Shard 路由、`shard_config` 事件（MS-01，单 `default` Shard） | A | T-NET-01, T-NET-02 | gateway/spec.md §5.8, ADR-0011 | AC-NET-011（default 部分） |
| T-NET-11 | 多 Shard 端到端：多个 Gateway 并存、故障隔离、tunnel 按 Shard（MS-03，OQ-045） | A | T-NET-10, T-RT-13 | ADR-0011 | AC-NET-011, FS-028 |
| T-NET-12 | Gateway 访问审计：放行前写本地审计文件（fail-closed）、去重窗口与拒绝聚合、补传 shipper 与游标（MS-01） | A | T-BASE-06, T-NET-03 | gateway/spec.md §5.7, ADR-0014 | AC-OBS-009（gateway 部分）, FS-030 |
| T-NET-13 | Gateway 运维访问日志：按请求/连接 JSON、复用 observability 字段常量与脱敏函数、异步有界队列与丢弃计数、开关与采样；基准测试比较 slog 与 zerolog 编码，仅当收益显著时引入 zerolog（depguard 限定在该包） | A | T-NET-04, T-BASE-06 | gateway/spec.md §5.9 | AC-NET-012 |

### 4.7 storage

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-STO-01 | Volume 模型与 Registry（MS-01） | A | T-BASE-04, T-RT-03 | SM-Volume | AC-STO-001 |
| T-STO-02 | Snapshot 模型、SnapshotStore 接口、`s3` 插件（MS-02） | A | T-BASE-07 | storage/interfaces.md §1 | AC-STO-004 |
| T-STO-03 | Snapshot Orchestrator（两路径）、校验、Agent/Supervisor 执行端（MS-02） | B → 03a 编排与状态机；03b Supervisor 执行；03c Job 执行（`idekube-supervisor snapshot` 子命令：快照的打包上传与恢复时的下载解包，复用 03b 的打包/上传代码与 T-RT-06a 的身份出示） | T-STO-02, T-RT-05e, T-RT-06 | storage/spec.md §5.1, ADR-0019 | AC-WS-005, AC-STO-002 |
| T-STO-04 | 归档/恢复编排、原子性守卫（MS-02） | A | T-STO-03 | INV-WS-007 | AC-STO-003/007, FS-010 |
| T-STO-05 | 保留策略/GC/孤儿对象清理（含快照 ID 高水位保护）、用量聚合（MS-02） | A | T-STO-02 | INV-STO-003 | AC-STO-005/006 |
| T-STO-06 | 孤儿卷定期 GC（按 Shard：在 Shard 租约持有者上运行、Agent 失联即暂停、按 Shard 计阈值）：登记、分类（高水位、shard-id 不符即 CONFLICT）、宽限、复核、批量阈值、暂停、管理 API（MS-01，不含删除前保存） | B → 06a 分类与登记（表驱动）；06b GC 运行与复核/阈值；06c 管理 API | T-STO-01, T-RT-03, T-RT-05 | storage/spec.md §5.5, SM-OrphanVolume, INV-STO-005 | AC-STO-008（MS-01 部分）, FS-012 |
| T-STO-07 | 孤儿卷删除前保存（`snapshotBeforeDelete`，`orphans/` 前缀与保留）（MS-02） | A | T-STO-06, T-STO-03 | storage/spec.md §5.5 | AC-STO-008（保存部分） |

### 4.8 scm

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-SCM-01 | 模型、`scm.provider.v1` proto | A | T-BASE-04 | scm/interfaces.md §1 | — |
| T-SCM-02 | Context Parser + `github`/`gitlab`/`generic-git` 插件 | A | T-SCM-01 | scm/spec.md §5 | AC-SCM-004 |
| T-SCM-03 | OAuth 授权流程、token 加密与刷新、Credential Broker | A | T-SCM-01, T-BASE-05 | — | AC-SCM-002 |
| T-SCM-04 | Project Service 与 API | A | T-SCM-01 | — | AC-SCM-003 |
| T-SCM-05 | Webhook、Deploy Key（MS-02） | A | T-SCM-01 | — | AC-SCM-005/006 |

### 4.9 observability

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-OBS-02 | IDE Notifier（经 Supervisor） | A | T-RT-06 | — | AC-OBS-008 |
| T-OBS-03 | 审计查询/导出 API（MS-02） | A | T-BASE-06 | — | AC-OBS-006 |
| T-OBS-04 | `webhook`/`s3` Sink、webhook Notifier（MS-02） | A | T-BASE-06 | — | — |
| T-OBS-05 | Usage Meter 与 API（MS-02） | A | T-WS-04 | INV-OBS-004 | AC-OBS-005 |
| T-OBS-06 | 跨进程 trace 传播（MS-02） | A | T-RT-03 | — | AC-OBS-004 |
| T-OBS-07 | Grafana 仪表盘与告警规则样例、invariant-checker 任务框架 | A | — | invariants.md §8 | NFR-OBS-001, AC-INV-* |

### 4.10 plugin-framework

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-PLG-02 | 外部插件：`plugin.core.v1`、握手（插件令牌经 stdin 首行传递）、拉起/连接、健康与重启（MS-02）；超时/熔断包装复用 T-BASE-07 的生成装饰器 | B → 02a 握手与连接；02b 健康检查与重启 | T-BASE-07 | plugin-framework interfaces.md §1 | AC-PLG-003/005 |
| T-PLG-03 | Go SDK、脚手架 CLI、conformance 运行器（MS-02） | A | T-PLG-02, T-RT-08 | — | AC-PLG-006 |
| T-PLG-04 | 插件管理 API（MS-02） | A | T-PLG-02 | — | — |

### 4.11 控制台与 CLI

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-UI-01 | SPA 骨架（Vue 3 + Vue Router + Vite + TypeScript，pnpm；生成的 API 客户端；路由守卫；anti-CSRF 头）、登录、工作空间列表/详情/创建/操作、状态订阅 | B → 01a 骨架与登录；01b 工作空间页 | T-WS-03, T-BASE-02 | architecture.md §8 | AC-ADM-004 |
| T-UI-02 | Team 管理（含树导航/面包屑、继承成员标识）、设置页 | B → 02a Team 与成员（MS-01 扁平）；02b 树导航与继承展示（MS-02）；02c 个人设置 | T-TEN-02, T-IAM-06, T-SCM-03 | — | AC-ADM-004 |
| T-UI-03 | 管理员区：IdP、Cluster、Class、策略、用户 | B → 每页一个 A | 各 Admin API | — | AC-ADM-004 |
| T-UI-04 | 审计页、用量页、插件页（MS-02） | A×3 | T-OBS-03/05 | — | — |
| T-CLI-01 | `idekube` CLI：login、ws 子命令、`--json` | A | T-BASE-02 | — | AC-ADM-005 |
| T-CLI-02 | `ws ssh`（SSH 入口取自 API 的 `sshEndpoint`）、`port-forward`、admin/team 子命令 | A | T-NET-05/09 | — | AC-NET-006 |

### 4.12 质量与运维

| ID | 任务 | 粒度 | MS | 验收 |
|---|---|---|---|---|
| T-QA-02 | 混沌测试集（FS-001/005/006/008/012/013/021/026/027/028/029/030） | B → 每个 FS 一个 A | MS-01/02 | 对应 FS |
| T-QA-03 | 性能测试集（PERF/SCA AC） | A | MS-02 | AC-NFR-PERF-*, AC-NFR-SCA-* |
| T-QA-04 | 安全测试集（跨租户/跨树越权、cookie、隔离、机密扫描） | A | MS-01 | AC-NFR-ISO-001, AC-NFR-SEC-* |
| T-OPS-01 | 运维手册（部署变体、备份/恢复、升级、FS 处置手册） | A | MS-02 | NFR-OPS-004 |
| T-OPS-02 | 气隙安装清单与验证 | A | MS-03 | AC-NFR-PORT-002 |

## 5. 关键路径与并行轨道（MS-01）

```mermaid
flowchart LR
  BASE[T-BASE-01..10] --> IAM[T-IAM-01..05]
  BASE --> TEN[T-TEN-01..04]
  BASE --> RT1[T-RT-01..02]
  RT1 --> RT3[T-RT-03 Agent Endpoint]
  RT1 --> RT4[T-RT-04 Agent] --> RT5[T-RT-05 K8s Provider]
  RT1 --> RT6[T-RT-06 Supervisor]
  TEN --> WS2[T-WS-02 API]
  IAM --> WS2
  SCM[T-SCM-01..03] --> WS2
  RT3 --> WS4[T-WS-04 Reconciler]
  WS2 --> WS4
  RT5 --> E2E[首个端到端: UC-005]
  RT6 --> E2E
  WS4 --> E2E
  WS4 --> WS9[T-WS-09 Routes] --> NET[T-NET-01..04] --> E2E
  E2E --> WS6[T-WS-06 自动停止] & NET5[T-NET-05 SSH] & UI[T-UI-01..03] & QA[T-QA-02/04]
```

关键路径：`T-BASE-04 → T-RT-03 → T-WS-04 → E2E`，与 `T-RT-04 → T-RT-05` 并行。建议最早启动 K8s Provider 与 Reconciler，以尽早暴露接口问题。

| 并行轨道 | 任务序列 | 轨道间接口（冻结点） |
|---|---|---|
| 轨 A 控制面核心 | T-BASE → T-TEN/T-IAM → T-WS-02 → T-WS-04 | `ProviderClient`（runtime/interfaces.md §5）在 T-RT-01 后冻结，轨 A 用 fake 实现 |
| 轨 B 运行时 | T-RT-01 → T-RT-04 → T-RT-05 → T-RT-06 | `runtime.agent.v1` proto 冻结后轨 B 用 fake 控制面 |
| 轨 C 接入与前端 | T-NET-01 → T-NET-02/03/04 → T-CLI-01 → T-UI-01 | `gateway.v1` 与公共 API proto 冻结 |
| 轨 D 质量 | T-BASE-10 → T-QA-04 → T-QA-02 | 以 AC/FS 为输入，独立于实现 |

轨道可由多个代理并行执行；跨轨道依赖只通过 04 interfaces.md 中定义的接口与 fake 实现解耦。

## 6. 风险登记

| 风险 | 影响 | 缓解 | 关联 |
|---|---|---|---|
| Reconciler 状态组合爆炸 | 缺陷/僵尸 | 表驱动 + 穷举测试（T-WS-04e）+ invariant-checker | ADR-0006 |
| 自研 Gateway 协议边角 | IDE 功能异常 | T-NET-04c 用真实 VS Code Web 回归；评估回退到 Envoy 数据面（OQ-016） | ADR-0005 |
| K8s 发行版差异（托管 K8s、k3s 的 PSS 差异） | 部署失败 | MS-01/02 测试矩阵覆盖 kind/k3s 与至少一个托管 K8s [Assumption]；OpenShift 为远期（OQ-023），不在矩阵内 | NFR-PORT-004 |
| 孤儿卷误删 | 用户数据永久丢失 | 分类 + 宽限 + 复核 + 批量阈值 + 删除前保存（T-STO-06/07）；DB 回滚 CT 用例；备份恢复手册先暂停 GC | FR-STO-008, INV-STO-005 |
| IdP 目录同步误停用 | 大批用户失去访问 | 仅完整拉取才停用；`maxDeprovisionRatio` 安全阀；运行记录可审阅 | FR-IAM-014, FS-029 |
| 本地审计文件磁盘写满 | Gateway fail-closed，Shard 不可访问 | 轮转与保留、80% 告警、补传积压告警；运维手册含容量规划 | ADR-0014, FS-030 |
| 委派授权的提权路径（授予上界、目标规则、IdP 平台映射实现缺陷） | 平台级越权 | 授予上界与目标规则集中在 tenancy `GrantGuard`；属性测试 AC-INV-TEN-004；IdP 平台映射默认关闭且不可映射 platform-admin 与角色管理权；MS-03 渗透测试覆盖 | ADR-0017, FS-032 |
| 插件包装生成器的流式桥接缺陷 | 内置插件流式调用（快照数据、目录同步）异常 | 生成器自带针对每种流式形态的测试；一致性测试经 `Point` 调用 | ADR-0015 |
| 多 Agent 共存时的跨 Shard 误删 / 双主 | 误删正在使用的工作空间；同卷双写 | 所有权标签 + 全局 ID 查找 + 删除前置条件 + 批量阈值（INV-RT-010）；本地选主 + epoch fencing（INV-RT-009）；RWOP；多 Shard 开启前 FS-034~045 故障注入 | ADR-0018, FS-035/036/041 |
| 共享 Shard namespace 的弱隔离（用户接受，OQ-043） | 跨 Team 引用缺陷导致数据暴露 | Provider 层引用校验 INV-RT-011；namespace 平台独占自检；一致性测试同 namespace 变体；可选 ValidatingAdmissionPolicy | ADR-0018 §10, FS-043 |
| 实例身份引导依赖 kube-apiserver（TokenReview） | API server 故障期间新实例无法注册、断连实例无法重连 | 已运行流不受影响；Supervisor 退避重试；FS-031 演练 | ADR-0016, FS-031 |
| PostgreSQL 单点与 NOTIFY 连接池限制 | 扩展瓶颈 | 专用直连；读副本；MS-03 按 C-015 规模测试 | ADR-0004 |
| 配额预留根行锁热点（Team 树） | 大树内创建/启动串行化 | 观察 `idekube_quota_reservation_lock_wait_seconds`；P2 物化计数器 | ADR-0010 |
| SAML 复杂度 | 延期 | 用成熟库；放 MS-02 末 | FR-IAM-001 |
| 机密经 Agent → Supervisor 传递的实现细节 | 安全缺陷 | 安全评审 + ST | NFR-SEC-002 |
| 代理实施的接口漂移（实现偏离 04 文档） | 子系统集成失败 | 任务卡强制引用接口文档；proto 为单一真相；CI 比对 OpenAPI 快照 | §2 |

## 7. 开放问题

- OQ-022：closed (not applicable)，见 milestones.md。
- OQ-024：**已裁决（decided, 2026-10-10）**——前端技术栈为 Vue 3 + Vue Router + Vite + TypeScript（与仓库 AGENTS.md 一致），见 architecture.md §8。
- OQ-028 / OQ-029 / OQ-030 / OQ-031：0.3.0 新增，分别影响 T-WS-05/T-RT-13（Shard 语义）、T-IAM-11（停用处置）、T-IAM-11/T-TEN-12（预创建与映射角色）、T-NET-12/T-BASE-06（审计卷类型）；实施前须先确认。
- OQ-040：`primaryEmail` 修改约束，影响 T-IAM-08；实施前须先确认（默认：限于已关联且已验证 Identity 的邮箱）。
- OQ-044（deferred）：Agent 集群级权限下限，影响 T-RT-09；实施按当前基线（`tokenreviews` + 可选只读 nodes）。OQ-045：多 Shard 里程碑，影响 T-RT-13/15、T-NET-11。OQ-046：Agent 是否与工作空间同处 Shard namespace，影响 T-RT-09 与 AC-NFR-SEC-010 口径。OQ-048：新术语（`AgentUnreachable`、`AGENT_UNAVAILABLE` 等）确认后再写入 proto 与 UI 字符串。
