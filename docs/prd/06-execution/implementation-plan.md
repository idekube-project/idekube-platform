# 实施计划

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 实施计划 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [milestones.md](milestones.md), [../04-subsystems/](../04-subsystems/identity/spec.md), [../03-architecture/adr/README.md](../03-architecture/adr/README.md), [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md) |

> 任务 ID：`T-<SUB>-<nn>`。**0.4.0 变更**（2026-10-19 Round 5 复审与用户裁决）：T-BASE-04 增加消费者三类、广播读取、分批清理、`WatermarkPredicate`、`BatchRunner` 与会话超时（04e）；T-BASE-08 改为"恰好一个授权声明"的中间件与检查；新增 T-BASE-12（proto 实体消息与协议帧的补齐与常设检查，ARCH-077）；T-IAM-07 改为撤销同事务写入与提交水位读取；T-TEN-10 改为发送与接收；新增 T-TEN-17（`TeamTree.SubtreeScope`、class 影响确认）；T-WS-02/08/13 同步设置权限、内容初始化、系统路径的命令；新增 T-WS-16（MS-02 管理员迁出路径）与 T-WS-17（MS-03 所有权转移）；T-RT-10 吸收 `UncordonShard` 与管理员路径的 runtime 部分，T-RT-15 不再包含 `ArchiveShardWorkspaces`（DQ-24）；T-NET-03/06 同步撤销续传与可信代理。**0.3.9 变更**（用户 2026-10-18 裁决与 Round 4 复审）：删除排空计时器与排空归档（T-WS-04i、T-RT-10、T-RT-15、T-OBS-09a 同步），T-WS-13 增加立即归档、取消待定归档与 `RetryArchive`，T-RT-15 增加 `ArchiveShardWorkspaces`；T-WS-02 增加 `UpdateWorkspaceSettings` 与启动时的设置解析（FR-WS-024）；T-IAM-02 的自动关联按 FR-IAM-015 与映射之后的状态、`users` 行锁（REL-059/060、ARCH-067）；T-BASE-04 以 db 的 04 层规格为准，outbox 改为提交水位游标（ARCH-065/066）；T-RT-02/03 的 `LockForBinding` 与加锁顺序（ARCH-064）；T-IAM-05、T-NET-14 的规范化比较、会话 cookie 主机约束与剥离识别规则（REL-058）；T-IAM-08、T-RT-02、T-WS-08、T-OBS-09c 按"每个 RPC 一个权限"拆分 RPC（ARCH-068）；T-OBS-09 的优先级、发送次数上限与 `Message-ID`（REL-062/063、ARCH-069）。**0.2.0 变更**：依据 OQ-022 裁决（实施由 AI 编码代理完成），移除全部人日/人周/人月估算；改用**粒度等级**（§1）、依赖顺序、可并行轨道与验收条件组织任务，并新增 §2 "面向 AI 代理的实施约定"。**0.3.0 变更**：依 OQ 批注裁决新增/调整任务——T-TEN-12、T-IAM-11、T-WS-15、T-RT-13、T-NET-10~12、T-STO-06/07；T-NET-09 移除 public 端口；前端确定为 Vue 3 + Vue Router + Vite + TypeScript（OQ-024）。**0.3.1 变更**：T-BASE-07 改为组装层显式注册 + 生成式装饰器（ADR-0015）；新增 T-NET-13（Gateway 运维访问日志）；T-RT-04/05/06 按 NFR-SEC-010 去除预置凭据；T-PLG-02 包装复用 T-BASE-07。**0.3.3 变更**（ADR-0017）：改写 T-TEN-01（`roles`/`role_bindings`）、T-TEN-03（并集判定与 `AccessSnapshot`）、T-TEN-12（映射扩展）、T-IAM-08（权限注解、`UpdateUser`、删除门面）；新增 T-TEN-13~15、T-IAM-12/13（MS-03）。**0.3.4 变更**（ADR-0018）：T-RT-01/02/03/04/05/08/09/13、T-IAM-06、T-WS-04/05、T-STO-06、T-NET-08/11 改为以 Shard 为键（`shard_leases` + epoch、所有权标签与删除前置条件、Shard namespace 内按 Team 隔离）；新增 T-RT-14（Shard 内主备与本地选主，MS-02）、T-RT-15（多 Shard 与 Shard 排空/强制退役，MS-03，C 级）；T-RT-13、T-NET-11 移至 MS-03。**0.3.5 变更**（ADR-0019）：§3 注明 `idekube-platform` 的运维子命令与 `idekube-supervisor` 的 `run`/`snapshot` 子命令；快照辅助实例并入 supervisor，`snapshot` 子命令落在 T-STO-03c（T-RT-05e、T-RT-06 同步注明），不新增任务。**0.3.6 变更**（三份 2026-10-15 评审与用户裁决）：新增 T-BASE-11（平台侧运维子命令与 L0 审计，FR-ADM-008）、T-TEN-16（授权相关事件闭集与撤销粒度）、T-RT-16（Cluster 强制退役与 Shard 强制退役守卫，MS-01）、T-OBS-08（数据面 SLI 与合成探测，MS-02）；改写 T-BASE-04/07/08（ADR-0020：`TenantScope`、幂等键归 `internal/core/db`，导入环检查）、T-IAM-02/07/09/11、T-TEN-03/04/12、T-WS-02/04/05/09/15、T-RT-01/03/04/05/09/10/14、T-NET-01/03/05、T-STO-03/06；依赖未决 OQ 默认值的任务见 milestones §MS-01 依赖表。**0.3.7 变更**（2026-10-16 三份复审与用户裁决）：新增 T-OBS-09（基本邮件通知，FR-OBS-010，MS-01）；改写 T-BASE-07（L0 内部顺序与 observability 库/服务拆分的层次检查、长期流保活）、T-BASE-11（`admin preflight` 只是检查，Helm `maxUnavailable: 0`，L0 目录取配置）、T-IAM-02（`linkMethod` 与授予平台角色时停用自动关联的 Identity）、T-TEN-04（删除 `dedicated-nodes`，`IsolationCommitments`）、T-WS-02/04/05/08/13（`Archive` 命令、T26、写回失败收敛、T21 守卫、复用卷启动守卫、环境变量受限名单、`providerExtensions` 键白名单）、T-RT-03（`last_known_epoch` 上界）、T-RT-10/16（排空与强制退役只写期望状态）、T-RT-14（凭据代在回执后提升）、T-OBS-02（IDE 内通知经投递队列）。**0.3.8 变更**（2026-10-17 三份复审与用户裁决）：T-OBS-09 由 A 改为 B 并拆为 09a/09b/09c、补齐依赖（ARCH-059 (11)、REL-052）；新增 T-NET-14（控制台与工作空间入口不重叠，REL-049）；T-BASE-04 的 04d 增加 `shard_leases`、租约写回谓词与 `db.ShardLeaseStore`（ARCH-054、REL-056）；T-BASE-07c 增加生成层、同层边与租约存储的调用方检查（ARCH-061）；T-IAM-02 改为 `IdentityLinkGuard`（ARCH-057）；T-IAM-05 会话 cookie 为 `__Host-`（REL-049）；T-NET-07 改为 gateway 模块的 `WorkspaceAccessIssuer`（ARCH-062 (c)）；T-TEN-04 删除 `isolationLevel` 与 `IsolationCommitments`（用户裁决删除 `dedicated-cluster`）；T-WS-04 增加 04i（失败后不自动重入、卷分离的有界等待、归档的写入前提/取消/重试上限、`Restore`、排空计时器，ARCH-053/056/060、REL-050/053、PR-039）与全局协调的谓词更正（ARCH-059 (4)）；T-RT-02 增加入口重叠与 `providerHints` 白名单校验（REL-049/055）；T-RT-03 改用 db 的租约存储（ARCH-054）；T-RT-10 删除 `ShardDrainHandler`（ARCH-053）。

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
| **禁止事项** | 不得修改 `internal/core` 对具体插件的依赖方向（INV-PLG-001）；不得绕过 `TenantScope`（INV-TEN-008）；不得在未更新 ADR 的情况下改变架构决策；不得用 `init()` 或空白 import 注册插件、不得绕过 `Point` 调用插件（ADR-0015）；不得让下层模块导入上层模块，反向需求只能经发起方定义的回调接口或 outbox 事件（ADR-0020）；不得在 `desiredState` 的写入上绕过 `WorkspaceCommands`（ARCH-023）；不得把工作空间机密写入任何集群对象、文件或日志（NFR-SEC-010）；日志只用 `log/slog`（唯一例外见 T-NET-13） |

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
│   ├── idekube-platform/      # server | controller | gateway | all-in-one；运维：migrate | config validate | admin keys rotate | admin preflight
│   ├── idekube-agent/
│   ├── idekube-supervisor/    # run | snapshot
│   └── idekube/              # CLI
├── proto/idekube/**/v1/*.proto
├── internal/
│   ├── core/                 # 禁止依赖 plugins/** (depguard)
│   │   ├── iam/ tenancy/ workspace/ runtime/ gateway/ storage/ scm/ observability/ plugin/
│   │   ├── db/ (migrations, Tx, repository base, TenantScope, outbox, leases, idempotency；ADR-0020)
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
| T-BASE-04 | DB 层：连接、迁移框架、`Tx`、`TenantScope`/`TeamScope`/`SubtreeScope`/`GlobalScope(reason, db.Actor)` 与 Repository 基类（归 `internal/core/db`，ADR-0020）、outbox 表与消费者、`leases` 表与选主 | B → 04a 迁移框架+连接；04b Repository 基类+`TenantScope`+静态检查；04c outbox（单表，领域与审计事件同表，`txid xid8`）+ NOTIFY 唤醒 + 提交水位游标 `db.OutboxCursor`（只读 `txid < pg_snapshot_xmin`，按 `(txid, id)` 推进；0.3.9，ARCH-065，db spec §4.1）；0.4.0：`Next` 以 `FOR UPDATE` 读游标行、广播读取 `ReadFrom`/`CurrentPosition` 与 `ErrPositionExpired`、清理按批短事务并保留 `retentionFloor`、无游标时不清理、配置驱动消费者的比对与告警、db spec §4.3 登记表的常设检查（ARCH-072/075、REL-068）；04d `leases` 与 `shard_leases`（0.3.8 起归 db）：`db.LeaseStore`、`db.ShardLeaseStore`（获取/续约/释放/置失效）与写回谓词 `db.ShardLeaseFence`/`db.GlobalLeaseFence`（`FOR SHARE`，`global_lease` 的 holder 每次获取唯一，ARCH-054、REL-056；0.4.0：写回模式先锁工作空间行、谓词最后，REL-069）；04e（0.4.0）`WatermarkPredicate`、`BatchRunner`（每项短事务、子键幂等）、会话超时 `db.session.*`、`SubtreeScope(teamIDs)` 与带 `tx`/`error` 的 `ScopeAuditHook`（ARCH-074/075、REL-065/069，用户裁决 3、4） | T-BASE-01 | ADR-0004（含补充 0.3.9）, ADR-0003, ADR-0010 §3, ADR-0020, 04-subsystems/db（0.3.9） | 单测；AC-NFR-ISO-001 静态检查接入 |
| T-BASE-05 | 加密：信封加密库、KeyProvider 接口与 `file` 实现 | A | T-BASE-04 | plugin-framework/interfaces.md §5 | AC-NFR-SEC-002 基础 |
| T-BASE-06 | observability 库：指标注册、日志（脱敏）、OTel、健康端点、审计中间件 + 本地审计文件库（L0）+ Dispatcher + database/stdout sink | B → 06a 指标/日志/健康；06b OTel；06c 审计中间件+outbox（fail-closed）；06d 本地审计文件库（单写者、组提交、轮转、游标）；06e Dispatcher+sinks（`id` 去重） | T-BASE-04 | observability/spec.md, ADR-0014 | AC-OBS-002/003/007, AC-OBS-001（部分）, AC-OBS-009（server/controller 部分） |
| T-BASE-07 | 插件框架核心：`Point[S, T]`（Register/Build/Get/All/One，无包级状态）、Invoker（截止时间/熔断/指标/traceparent/只读重试）、proto 代码生成器（直连适配器、装饰器、外部客户端，含流式桥接）、静态检查 | B → 07a `Point` 与配置 schema 校验；07b 代码生成器与 Invoker；07c depguard、`gochecknoinits`、禁止对 `plugins/**` 空白导入、模块导入环与层次检查（ADR-0020；0.3.8 起含生成层 `internal/gen`、声明过的同层边、`crypto` 不导入 `plugin`、`iam` 不导入 `tenancy`、只有 runtime 调用 `db.ShardLeaseStore`，ARCH-061/054）；07d 长期流方法类别（`long_lived_stream`、空闲超时、不计入熔断，ADR-0015 补充；0.3.7：`keepalive_interval` 必填、生成器缺失即报错，ARCH-046）；07c 的层次检查覆盖 L0 内部顺序（`db` ← `crypto` ← observability 库 ← `plugin`）与 observability 库/服务拆分（ADR-0020 补充 0.3.7） | T-BASE-01, T-BASE-02 | ADR-0007, ADR-0015, ADR-0020, plugin-framework spec §6 | AC-PLG-001/002/004/007 |
| T-BASE-08 | HTTP/Connect 服务器、认证/授权/审计/幂等中间件链、错误模型；幂等键表与中间件归 `internal/core/db`（ADR-0020）；IMPLICIT 权限的判定；0.4.0（用户裁决 5，ADR-0017 补充 0.4.0）："每个 RPC 恰好一个授权声明"——用户主体 RPC 的 `(idekube.authz).permission` 与服务身份服务的 service 级 `(idekube.authz).principal`（`GATEWAY`/`AGENT`/`AGENT_REGISTRATION`/`INSTANCE`，限定 `subjectRef`），两者都没有或同时出现时生成或 CI 失败；请求主机只在可信代理来源上取自转发头（REL-072） | B → 08a 服务器+错误模型；08b 中间件链（以 fake Principal/Authorizer） | T-BASE-02, 06 | architecture.md §9 | 中间件单测 |
| T-BASE-09 | Helm Chart 骨架（platform/agent）、`all-in-one`、kind 开发脚本 | A | T-BASE-01 | system-context.md §4 | `make dev-up` 空壳 |
| T-BASE-10 | 集成测试框架（kind + 真实 Agent 占位 + mock IdP/SCM + 测试数据构造器） | B → 10a 框架与 fixtures；10b mock IdP/SCM；10c CI 接入 | T-BASE-09 | 05/acceptance-criteria.md 方法定义 | 一个端到端空测试在 CI 运行 |
| T-BASE-12 | （0.4.0，ARCH-077）proto 常设检查（实体消息必须在某个模块的 proto 块中定义、跨包引用写全限定名）接入 CI；Agent/Supervisor 协议帧已在 runtime interfaces 定义（vN-1 兼容的对象，NFR-OPS-005），其余实体消息（traceability §6 记录的清单）在各模块任务卡开始前补齐 | A | T-BASE-02 | traceability §6 proto 判据 | 检查在 CI 中运行；协议帧未定义数为 0 |
| T-BASE-11 | 平台侧运维子命令：`migrate status`/`migrate up`、`config validate`、`admin keys rotate [--revoke-all]`、`admin preflight`、`admin outbox unregister-consumer`（0.4.0，db spec §4.4；`admin preflight` 另报告遗留预备事务与最老事务，db spec §4.5）；会改变状态的子命令执行前同步写 L0（actor `OPERATOR`，`<OS 用户>@<主机名>`），失败不执行，DB 可用时写 L1；`admin preflight` 为只读检查，可选地作为 Helm pre-upgrade hook，不作为滚动保护（0.3.7，REL-045）；Helm 为 server/controller/gateway 设 `maxUnavailable: 0`，启动中未完成密钥加载的进程 `/readyz` fail-closed；L0 目录取 `observability.audit.localFile.dir`（可由环境变量覆盖，PR-034）；自动迁移写 `platform.migration.applied` | A | T-BASE-03, T-BASE-06d | FR-ADM-007/008, ADR-0019（补充）, ADR-0014（补充） | AC-ADM-001/008/009, AC-NFR-SEC-002（preflight 部分） |

### 4.2 identity

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-IAM-01 | 数据模型与迁移 | A | T-BASE-04 | identity/spec.md §4 | 迁移单测 |
| T-IAM-02 | Identity Broker：登录流程编排、state/nonce/PKCE、JIT、linkByEmail（守卫：`emailAuthoritative`、目标 `primaryEmail` 已验证（FR-IAM-015）、目标用户无平台角色且本次映射不产生平台角色、判定前锁定 `users` 行，否则 `IAM_LINK_REQUIRES_MANUAL`；自动关联告警并通知；0.3.9，REL-059/060、ARCH-067）、Identity 的 `emailVerified` 按 FR-IAM-015 写入、域白名单、`IDP_DEPROVISIONED` 挂起的登录时自动解封；Identity 记 `linkMethod`；实现服务接口 `IdentityLinkGuard.DisableAutoLinked`，由 tenancy 在授予平台角色的事务内调用，停用 `AUTO_EMAIL` 的 Identity、撤销经它建立的会话并写 outbox 事件（0.3.7，REL-048；0.3.8，ARCH-057） | B → 02a 流程与 state 存储；02b JIT/关联/白名单 | T-IAM-01, T-BASE-07 | ADR-0002, ADR-0017（补充 §A.7）, data-flow §1 | AC-IAM-003/007/016/018 |
| T-IAM-03 | 内置 `oidc` 插件 | A | T-IAM-02 | identity/interfaces.md §4 | AC-IAM-001 |
| T-IAM-04 | 内置 `local` 插件（Argon2id、锁定、重置） | A | T-IAM-02 | — | AC-IAM-006 |
| T-IAM-05 | Session Service（JWT 签发/刷新/撤销/轮换、JWKS）；会话与 refresh cookie 为 host-only 的 `__Host-` cookie，server 启动时以 `auth.consoleUrl` 校验与全部非 `DECOMMISSIONED` Shard 入口不重叠（规范化比较，与写入校验、`admin preflight` 共用实现）；只在 `auth.consoleUrl` 的主机上签发与接受会话 cookie；`all-in-one` 单一监听按主机分流（0.3.8，REL-049；0.3.9，REL-058，ADR-0021 补充 0.3.9） | A | T-IAM-01, T-BASE-05 | ADR-0021 | AC-IAM-004, AC-NET-014 (2)(4)(6)(7) |
| T-IAM-06 | PAT、SSH Key、服务身份签发（含按 Shard 签发/轮换 Gateway 凭据与 Agent 凭据，AGENT 的 subjectRef = shardId） | A | T-IAM-05 | ADR-0011, ADR-0018 §7 | AC-IAM-005/011/012, AC-RT-019 |
| T-IAM-07 | 用户状态机与撤销传播（事件 → tenancy/workspace/gateway）；`suspensionSource`；注销唯一 owner 的守卫（回调接口 `SoleOwnerChecker`）；撤销条目种类 `USER`/`USER_TEAM`/`TEAM`/`WORKSPACE` 与 `issuedBefore`；0.4.0（用户裁决 3，REL-065、ARCH-073）：`RevocationWriter`（调用方事务内同步写入，删除对 `tenancy.authz.changed` 的消费）、`revocations.txid` 与 `RevocationReader`（提交水位增量读取与保留期全量快照）、server 撤销缓存的增量读取与周期全量校正、差异与时延指标 | B → 07a 状态机与写入；07b 读取、缓存与校正 | T-IAM-05, T-BASE-04e | SM-User, ADR-0017（补充 §C）, ADR-0004（补充 0.4.0） | AC-IAM-008, AC-IAM-019, AC-ADM-006 |
| T-IAM-08 | 用户/IdP 管理 API：每个 RPC 声明 `user.*` / `idp.*` 权限；`UpdateUser` 与 `UpdateUserPrimaryEmail`（0.3.9 拆分，`primaryEmail` 约束，OQ-040）、用户详情返回 `primaryEmailVerified`（FR-IAM-015）；IdP 配置 `emailVerifiedPolicy` 与插件消息的 `email_verified_present`（0.4.0，OQ-064 decided）；挂起/注销调用 `GrantGuard.EnsureNotLastPlatformAdmin`；不含授予平台角色 | A | T-IAM-02, T-TEN-03 | FR-ADM-006, FR-TEN-020, ADR-0017 | AC-ADM-006, AC-IAM-018 |
| T-IAM-09 | 登录时单向同步：Identity 属性/组快照更新 + 经回调接口 `MappingApplier` 调用 tenancy；`groups_present`；登录时映射移除的窗口计数与暂停（MS-02） | A | T-TEN-12 | FR-IAM-009, ADR-0013（含补充 0.3.6） | AC-IAM-009, AC-IAM-017 |
| T-IAM-10 | `ldap` / `saml` / `github` / `gitlab` IdP 插件（MS-02）；每个为一个 A 级任务，saml 为 B；`ldap` 须实现 `ListDirectory`（interface 1.1） | A×3 + B | T-IAM-02 | identity/interfaces.md §4 | AC-IAM-001, AC-IAM-014（ldap 部分） |
| T-IAM-11 | IdP 目录同步（controller 全局任务）：`ListDirectory` 宿主调用、逐用户短事务、停用处置、安全阀 `DEPROVISION_HELD` 与 `MAPPING_REMOVAL_HELD`、IdP 重新启用后的自动解封、`idp_sync_runs`、管理 API、IdP 级 `sessionMaxAge`（MS-02） | B → 11a 宿主调用与运行记录；11b 停用处置、自动解封与两个安全阀；11c 管理 API 与 `sessionMaxAge` | T-IAM-09, T-BASE-04d | FR-IAM-014, ADR-0013（含补充）, data-flow §9 | AC-IAM-014, AC-IAM-017, FS-029, FS-049 |
| T-IAM-12 | 用户管理委派（MS-03）：非 platform-admin 调用者的 `GrantGuard.CheckTarget` 目标规则；`platform-user-admin` 端到端（UC-024） | A | T-IAM-08, T-TEN-14 | FR-ADM-006, FR-TEN-021, INV-TEN-016 | AC-TEN-021(6), AC-TEN-022 |
| T-IAM-13 | IdP 附加角色与平台角色映射（MS-03）：静态 flag `identity.groupMapping.allowPlatformRoles`、`platformRoleMappings`/`additionalRoles` 配置与校验、登录时与目录同步传入映射配置 | A | T-IAM-09, T-IAM-11, T-TEN-12 | FR-IAM-009, ADR-0017 决策 7 | AC-IAM-015, FS-032 |

### 4.3 tenancy

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-TEN-01 | 数据模型（含 `parent_team_id`/`path`/`depth`/`archived_reason`、`member_inheritance`、`memberships.source_provider_id` 与映射行 CHECK、`memberships.role` 基础角色 CHECK、`roles`（`scope`/`rank`）与内置角色种子、`role_bindings`（复合外键与唯一索引）、`role_catalog_epoch`；不含 `allow_public_ports` 与 `platform_role_bindings`） | A | T-BASE-04 | tenancy/spec.md §4, ADR-0010, ADR-0017 | 迁移单测；INV-TEN-010/014/015 约束测试 |
| T-TEN-02 | Team/Membership Service + 状态机 + LAST_OWNER + 个人 Team（根 Team 场景） | A | T-TEN-01 | SM-Team | AC-TEN-001/002/005/007 |
| T-TEN-03 | Authorizer（ADR-0017 含补充 0.3.6）：权限目录常量（TEAM/PLATFORM/IMPLICIT 类、不可委派与信任锚标记）与 RPC 注解静态检查、`AccessSnapshot`/`PlatformAccess`（有效基础角色 + 权限并集，含祖先遍历，MS-01 时深度 0；资源门对 platform-admin 同样生效）、`WorkspaceAccessScope`、矩阵测试生成器、缓存与失效、基础/平台角色授予上界、`RoleBindingService` 的平台角色部分、`LAST_PLATFORM_ADMIN` 守卫、`CheckMappingGrant` | B → 03a 目录、注解检查与判定；03b 有效基础角色（继承）、并集、scope 与缓存；03c 平台角色绑定、授予上界与守卫 | T-TEN-01 | tenancy/spec.md §5.1/§5.5/§5.7/§5.9 | AC-TEN-003/004/020/023（静态）（MS-01）、AC-TEN-014（MS-02）、AC-INV-TEN-004（MS-01 部分） |
| T-TEN-04 | Quota Reserve（祖先链锁 + 子树聚合，计数经回调接口 `WorkspaceUsageCounter`，ADR-0020）与 Settings 有效值（继承 + 上限；`boundClusterIds` 写入时经 `ClusterBindingReader` 校验可用，`SETTING_CLUSTER_NOT_AVAILABLE`；0.3.8 删除 `isolationLevel` 与 `IsolationCommitments`，用户裁决删除 `dedicated-cluster`）；`QuotaReserver.Reserve` 收 `ClassResources`（ARCH-058） | B → 04a 有效配额/设置解析；04b Reserve 事务与锁协议；04c 并发测试 | T-TEN-01 | tenancy/spec.md §5.2, INV-TEN-007/011 | AC-TEN-006/008（MS-01）、AC-TEN-015/019（MS-02）、FS-007/026 |
| T-TEN-05 | 平台策略存储与 API（FR-ADM-003） | A | T-TEN-01 | — | AC-ADM-003 |
| T-TEN-06 | 邀请流程、Team 归档/删除（MS-02） | A | T-TEN-02 | — | AC-TEN-011 |
| T-TEN-07 | Team Tree Service：创建子 Team、GetTeamTree/ListAncestors、深度/PERSONAL/父状态守卫（MS-02） | A | T-TEN-02 | ADR-0010 §1, INV-TEN-009/010 | AC-TEN-013 |
| T-TEN-08 | 级联归档与自底向上删除、`PARENT_ARCHIVED` 语义、事件扇出（MS-02） | A | T-TEN-07 | tenancy/spec.md §5.3, SM-Team | AC-TEN-018, FS-027 |
| T-TEN-09 | 继承成员视图（`ListMembers includeInherited`、`GetTeamEffectiveRole`）、审计 `via`（MS-02） | A | T-TEN-03b | FR-TEN-017 | AC-TEN-017 |
| T-TEN-10 | Team 移动的发送与接收（0.4.0，用户裁决 6）：`team_moves` 表与 SM-TeamMove、`SendTeam`/`ReceiveTeam`/`CancelTeamMove`/`DeclineTeamMove`/`ListIncomingTeamMoves`（防环、深度、配额重校验、path 重写、过期任务）（MS-03） | A | T-TEN-07, T-TEN-04 | FR-TEN-016, tenancy spec §5.10 | AC-TEN-016, FS-026 |
| T-TEN-17 | （0.4.0）授权相关事件同事务经 iam `RevocationWriter` 写撤销条目（替换 T-TEN-16 中经 identity 消费的路径）；`TeamTree.SubtreeScope` 与 `CountForReservation(teamIDs)`（ARCH-074）；`UpdateSettings` 修改 class 时经 `WorkspaceImpactReader` 返回影响并要求确认（PR-055、REL-074）；`GrantPlatformRole` 先锁 `users` 行再写绑定（REL-071 (a)） | A | T-TEN-04, T-TEN-16, T-IAM-07 | tenancy spec §5.2/§5.8/§5.11/§10 | AC-IAM-019 (1)、AC-WS-028 (8)、AC-IAM-016 (7)、AC-INV-TEN-001 |
| T-TEN-11 | 树不变量 property test + invariant-checker 规则（INV-TEN-009~013）（MS-02） | A | T-TEN-07/08 | invariants.md | AC-INV-TEN-002 |
| T-TEN-12 | `MappingSyncer`（实现 iam 的回调接口 `MappingApplier`；映射配置由调用方传入；单 IdP 差集、MANUAL/他 IdP 冲突、不可映射 owner；`GroupsPresent`/`RemovalAllowed` 为 false 时不删除；IDP_MAPPING 移除时 DELETE 按 STOP）与映射行只读（`MEMBERSHIP_MANAGED_BY_IDP`）（MS-02；附加/平台角色绑定的差集在 MS-03 由 T-IAM-13 驱动扩展） | A | T-TEN-02 | tenancy/spec.md §5.4, INV-TEN-014 | AC-IAM-009, AC-INV-TEN-003 |
| T-TEN-13 | 自定义角色（MS-03）：`RoleService` CRUD、不可委派校验、`maxCustomRoles`、`ROLE_IN_USE`、角色目录 epoch 与 `tenancy.role.changed` 失效/令牌撤销 | A | T-TEN-03 | tenancy/spec.md §5.5/§5.6, FR-TEN-009 | AC-TEN-009, FS-033 |
| T-TEN-14 | 附加角色绑定（MS-03）：`RoleBindingService` 的 Team 部分、直接成员要求与级联删除、继承与阻断、授予上界、`GrantGuard.CheckTarget`、`GetTeamEffectiveRole` 来源明细与审计 `via` | B → 14a 绑定 API 与上界；14b 判定集成、继承与解释 | T-TEN-03, T-TEN-09 | tenancy/spec.md §5.1/§5.5, FR-TEN-021 | AC-TEN-021, AC-INV-TEN-004 |
| T-TEN-15 | 预定义职能角色（MS-03）：`workspace-operator`、`platform-user-admin`、`platform-workspace-operator` 种子与矩阵测试 | A | T-TEN-14 | FR-TEN-022 | AC-TEN-022 |
| T-TEN-16 | 授权相关事件闭集（0.3.6）：各写路径在同一事务写 `tenancy.authz.changed`（子树展开为 teamIds、`issuedBefore`），缓存失效与撤销条目的写入（0.4.0 起撤销条目在同一事务经 iam 的 `RevocationWriter` 写入，见 T-TEN-17）；覆盖 Membership、平台绑定、`allowAdminAccess`（MS-01），`memberInheritance`、归档（MS-02），附加绑定、Role 定义、移动（MS-03） | A | T-TEN-03, T-IAM-07 | tenancy/spec.md §5.8, ADR-0017（补充 §C） | AC-TEN-024 |

### 4.4 workspace

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-WS-01 | 数据模型（`name` 无唯一约束；`shard_id`；`port_exposures.visibility` CHECK 仅 private/team） | A | T-BASE-04 | workspace/spec.md §4 | 迁移单测；INV-WS-002 部分唯一索引测试；INV-WS-013 CHECK 测试 |
| T-WS-02 | Workspace API（create/start/stop/delete/get/list/update）+ `WorkspaceCommands`（期望状态的唯一写入口，用户与系统共用，ARCH-023）+ generation 乐观锁 + 幂等 | B → 02a create（含配额预留、SCM 上下文）；02b `WorkspaceCommands`（含 `Archive`、0.3.9 的 `CancelArchive` 与 `UpdateSettings`；`stop` 对已停止的工作空间纯幂等）与 start/stop/delete（所绑定 Shard 的 Agent `UNREACHABLE` 时 MS-01 拒绝用户 stop/delete、系统停止排队；`recovery_source`）；02c list/get/update（name 可重名、不改 generation）；02d（0.3.9，FR-WS-024）`UpdateWorkspaceSettings`（只在停止时；0.4.0 权限 `workspace.settings.update`）与启动时解析有效设置、`source` 不可变（MS-01 为解析部分，修改自身设置为 MS-03）；02e（0.4.0）有效设置的来源与 `next_start_settings`、错误的 `details.source`、`content_initialized_at` 的写入与初始化判定（REL-073）、只有 owner 的固定取消归档（`pinned_by`）、命令 × 状态矩阵的表驱动测试（REL-067） | T-WS-01, T-TEN-03/04, T-SCM-02 | state-machines §1.4/§1.5 | AC-WS-001/002/012/022/028, AC-WS-021（MS-01 部分） |
| T-WS-03 | 状态订阅（NOTIFY → SSE/stream） | A | T-WS-02 | ADR-0008 | AC-WS-010 |
| T-WS-04 | Reconciler 核心（按 Shard 租约持有者协调；`shardId` 为空或所绑定 Shard 已 `DECOMMISSIONED` 时为 `global_lease` 持有者，0.3.8 更正，ARCH-059 (4)） | C → 04a 创建/启动路径（T1–T7）；04b 停止/删除路径（T8–T10, T19–T20）；04c deadline 与 FAILED（NFR-AVL-007，含按 Shard 累计失联顺延与上限、会计字段持久化、§1.5 出边）；04d Resync 处理（FR-RT-008，含确定性名称直读与 `OwnershipConflict`）；04e 表驱动状态机测试套件（含 T23/T24/T25 与 Shard 失联守卫）；04f `phase` 写回附加租约 epoch 条件（ADR-0018 补充 §2）；04g 回调接口 `ShardLossHandler`（0.3.7：只写期望状态；0.3.8 删除 `ShardDrainHandler`）、T24 由 `global_lease` 持有者推进、恢复来源（spec §5.6）；04h（0.3.7，REL-039/042）T26、副作用之前先 CAS 写幂等键与副作用之后写回失败的收敛、T21 卷存在守卫、复用卷的启动一律确认旧实例消失且卷未挂载；04i（0.3.8）从失败回退的状态出发只在 `generation > observedGeneration` 时推进（ARCH-056）、复用卷启动的 `VolumeDetaching` 有界等待与 `VolumeStillAttached`（REL-050）、`WorkspaceCommands.Restore`（ARCH-060）（0.3.9 删除 0.3.8 的排空计时器：排空不涉及工作空间，用户裁决）；04j（0.3.9）启动时解析有效 class/IDE/环境变量（FR-WS-024）、T13 删卷无法确认时的 `DeleteUnconfirmed`（REL-064）、T12 的 `pinned` 复核经 `WorkspaceCommands.CancelArchive`、绑定事务经 `ClusterRegistry.LockForBinding`（ARCH-064）；写回谓词改用 `db.ShardLeaseFence`/`db.GlobalLeaseFence`（ARCH-054） | T-WS-01, T-RT-03 | ADR-0006（含补充）, ADR-0018（含补充）, state-machines §1 | AC-WS-018, AC-WS-021, AC-WS-024, AC-WS-025, AC-NFR-AVL-006, AC-NFR-AVL-005/007, AC-RT-017（单 Shard）, AC-RT-020, FS-004/006/008 |
| T-WS-05 | Scheduler（对 (Cluster, Shard) 对 filter/score，单集群退化；读取有效设置；只选 Agent `CONNECTED` 且无 `ScopeNotClean` 等阻断 condition 的 Shard；容量按来源打分；Shard 绑定与 Volume 插入同一事务；Cluster–Team 绑定只作调度范围过滤（0.3.7 删除专属 class 过滤，0.3.8 删除 `dedicated-cluster` 过滤）；class 的 `providerExtensions` 与 Shard 的 `providerHints` 按键合并、冲突时以 Shard 为准，键都 ⊆ Provider 声明的白名单） | A | T-RT-02, T-TEN-04a | workspace/spec.md §5.2, ADR-0011, ADR-0018 §9 | AC-RT-004, AC-NET-011（绑定部分） |
| T-WS-06 | 心跳/活动/自动停止/Unreachable | A | T-WS-04b | FR-WS-003/017 | AC-WS-003/017, FS-005 |
| T-WS-07 | Config Resolver + `.idekube.yaml` schema（`visibility: public` → private + `ConfigWarning`） | A | T-WS-02 | workspace/spec.md §5.4 | AC-WS-011, AC-WS-009（配置部分） |
| T-WS-08 | EnvVar 三级作用域与注入；Team/Project 级变量名按 `workspace.envPolicy.restrictedNamePatterns` 校验与合并时过滤（0.3.7，REL-044；0.3.8 不区分大小写、补齐类别，REL-054；0.3.9：`EnvVarService` 按作用域拆分为每个 RPC 一个权限，Team/Project 级变量在下次启动时生效，FR-WS-024；0.4.0：本人作用域 RPC 改名 `…MyEnvVar…`，`envOverrides` 只在非 owner 写入时受名单约束，PR-057 (3)） | A | T-WS-01, T-BASE-05 | — | AC-WS-008, AC-WS-026 |
| T-WS-09 | Port Service（`workspace.port.update`）+ Route Publisher | A | T-WS-04a | gateway/interfaces.md §2, ADR-0017（补充 §B） | AC-WS-009 |
| T-WS-10 | WorkspaceClass / IDE 管理 API，`vscode-web` IDE 插件 | A | T-WS-01 | plugin-framework/interfaces.md §3 | AC-WS-007/015, AC-ADM-002 |
| T-WS-11 | 启动日志（workspace_events）与 Logs API | A | T-WS-04a | — | AC-WS-020 |
| T-WS-12 | GC/Purger（软删 → 硬删） | A | T-WS-04b, T-STO-01 | — | AC-WS-004 |
| T-WS-13 | 快照 API 门面、Archiver/Restorer、pinned、maxRunningDuration（MS-02） | B → 13a 快照门面；13b Archiver（T12–T14；0.3.7：计时器只经 `WorkspaceCommands.Archive` 写期望状态，Snapshot 记录与 `ARCHIVING` 由 reconcile 写入；0.3.8：写入前提（快照能力与 SnapshotStore）、`ArchivePending`/`ArchiveUnavailable`、固定取消待定归档、T13 先写意图再删卷、T14 退避与上限，PR-039、REL-053；0.3.9：`ArchiveWorkspace`、`CancelPendingArchive`（`stop` 不再取消）、`RetryArchive`、`archiveAttempts` 清零时机、`ArchiveUnavailable` 信息级呈现，用户裁决、PR-045/046/050）；13c Restorer（T15–T17；0.4.0：恢复卷大小取 max、`EndpointChanged`）；13d pinned/maxDuration；0.4.0：T14 重试耗尽改经 `CancelArchive(SYSTEM, RetryExhausted)`（REL-067） | T-STO-02/03 | INV-WS-006/007 | AC-WS-005/006/014/016/027/029 |
| T-WS-16 | （0.4.0，MS-02，用户裁决 2、4、12）计划内退役的管理员迁出路径：`ListShardWorkspaces`（阻塞原因分类）、`ArchiveShardWorkspaces`（`stop_running`、T27、不可由 owner 取消、`ADMIN_ARCHIVE_PENDING`）、`PurgeShardDeletedWorkspaces`（显式确认、T22 提前）、`RetryArchive{shard_id}`；全部经 `db.BatchRunner` 每个工作空间一个短事务、逐项结果、子键幂等；子事务经 `LockShardStatus` 复核 `DRAINING`（ARCH-080） | B → 16a 列表与阻塞分类；16b 批量归档（含停止后归档与 T27）；16c 提前清除 | T-WS-13b, T-RT-10, T-BASE-04e | workspace spec §5.7, ADR-0018（补充 0.4.0） | AC-WS-029 (3)~(5), AC-RT-029, AC-TEN-023 (11) |
| T-WS-17 | （0.4.0，MS-03，用户裁决 6）工作空间所有权转移的发送与接收：`workspace_transfers` 与 SM-WorkspaceTransfer、5 个 RPC、接收时的停止要求、配额、清空 `envOverrides` 与同事务撤销 | A | T-WS-02, T-IAM-07 | workspace spec §5.8 | AC-WS-030 |
| T-WS-14 | 多集群调度打分插件链（MS-02） | A | T-WS-05 | plugin-framework/interfaces.md §4 | AC-RT-004 |
| T-WS-15 | 所绑定 Shard 的 Agent `UNREACHABLE` 时用户 stop/delete 的排队：API 写入、Reconciler 等待对账后执行、计时器暂停（MS-02） | A | T-WS-04b, T-RT-03c | FR-WS-021, INV-WS-001 | AC-WS-021（MS-02 部分） |

### 4.5 runtime

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-RT-01 | proto：`runtime.provider.v1`（含 `Configure`、`ListUnownedObjects`、能力位、长期流选项）、`runtime.agent.v1`（`ShardConfig`、`Hello`/`Command`/`AgentMessage` 的 epoch、`credential_generation`、`RotateCredential`）、`runtime.supervisor.v1`；不含首发前已删除的 deprecated 项（ADR-0008 补充） | A | T-BASE-02 | runtime/interfaces.md | buf lint；生成代码编译 |
| T-RT-02 | Cluster 与 Shard 模型（Cluster 管理生命周期 + 派生健康；Shard 的 `provider_scope` 唯一约束与 Agent 上报字段）、按 Shard 的注册令牌、Cluster API、状态机（SM-Cluster、SM-Shard）、`shard_capacity`；Cluster 创建时以请求的作用域自动创建 `default` Shard 并签发其 Gateway 凭据与 Agent 注册令牌；Shard 写入校验入口不与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`）与 `providerHints` 键白名单；Agent 凭据代两列在 `shards`（0.3.8，REL-049/055、ARCH-054）；0.3.9：`UpdateClusterProviderConfig`/`UpdateShardEntry`/`ListClusterSummaries` 与 `RegistryCredentialService` 按作用域拆分（ARCH-068）、`ClusterRegistry.LockForBinding`（ARCH-064）、`DRAINING` 可 uncordon 或直接 decommission、主机名规范化比较 | A | T-BASE-04, T-IAM-06 | SM-Cluster, SM-Shard, ADR-0011, ADR-0018 | AC-RT-003, AC-NET-011（default 部分）、AC-NET-014 (1)、AC-RT-028（0.3.8） |
| T-RT-03 | 控制面 Agent Endpoint：Connect 流、命令/事件、`shard_leases` 与 epoch fencing（ADR-0018 §5）、按 shardId 路由的 ProviderClient、Resync Coordinator（全局 ID 查找、批量阈值、`UNLABELED`/`UNOWNED` 登记） | B → 03a 流与命令/事件关联（含 epoch 校验、按 `currentInstanceId` 过滤）；03b 经 `db.ShardLeaseStore` 的续约与获取两条语句（0.3.8 起语句归 db，凭据代在 `shards` 表，ARCH-054）、`GREATEST` 规则、统一加锁顺序 `shards` → `shard_leases`（0.3.9，ARCH-064）、`last_known_epoch` 上界（0.3.7，REL-047）、存活检测、退出释放与时序预算（ADR-0018 补充 §1）；03c 按 Shard 的 Resync、`ListUnownedObjects` 分类与所有权规则 | T-RT-02 | ADR-0001, ADR-0018（含补充）, data-flow §5 | AC-RT-012, AC-RT-015（fake）, AC-RT-019, AC-RT-024, FS-001/021/037/051 |
| T-RT-04 | idekube-agent：Connection Manager（`Hello` 带 localTerm/lastKnownEpoch/作用域/Provider 类型/凭据代，拒收低 epoch 命令；应用 `provider_config` 并上报版本）、Provider Host（内置，启动时 `Configure`）、Heartbeat Buffer、Supervisor Relay（Register 时以 `VerifyInstancePeer` 校验身份证明并核对 Shard 归属，通过后 instance/workspace token 与机密只在内存下发，ADR-0016/0018；Register 并发上限；Supervisor 版本兼容窗口；supervisor 镜像由自身版本推导） | B → 04a 连接/重连/握手（单 Agent，备用见 T-RT-14）；04b Provider Host；04c Supervisor Relay | T-RT-01 | runtime/spec.md §5.1/§5.3, NFR-SEC-010 | 与 fake 控制面的集成测试；AC-NFR-SEC-010（Agent 部分） |
| T-RT-05 | Kubernetes Provider | C → 05a 实例与卷 CRUD；05b Informer 观察与事件；05c 隔离（Namespace/NetworkPolicy/PSS）；05d 镜像凭据；05e 快照 Job（supervisor 镜像，运行 `idekube-supervisor snapshot`，ADR-0019）；05f ListInstances/ListVolumes（限 Shard namespace 与 shard-id；卷标签 volume/workspace/team/shard id、`attached`）/`ListUnownedObjects`/删除带 Preconditions、无集合删除（INV-RT-010）；05h 同 namespace 跨 Team 引用校验与保留标签剥离、按 Team 标签的 NetworkPolicy 与 Agent Pod 入站策略（INV-RT-011，REL-036）；05i 停止与删除不使用 `gracePeriodSeconds=0`、一致性读、`DescribeVolume.attached` 与 `VolumeStillAttached`（REL-025）；05g 实例身份：`idk-workspace` ServiceAccount（无 RBAC）、投射 token 卷、TokenReview 版 `VerifyInstancePeer`（ADR-0016，INV-RT-008），以及"除镜像拉取 Secret 外不创建凭据对象"（INV-RT-007） | T-RT-04b | runtime/spec.md §5.2/§5.6 | AC-RT-002/005/006/007/008/013/027, AC-RT-023 |
| T-RT-06 | idekube-supervisor（`run` 子命令；`snapshot` 子命令见 T-STO-03c） | B → 06a Register（校验 Agent TLS 证书；每次 Register/重连重新读取 `IDEKUBE_IDENTITY_PROOF_FILE` 出示身份证明）/InstanceSpec/contentInit；06b config 上报与 tasks；06c IDE 启动与反代；06d 心跳/端口发现/SIGTERM | T-RT-01 | runtime/spec.md §5.3, NFR-SEC-010, ADR-0016 | AC-WS-001/011, AC-RT-006, AC-RT-013, AC-NFR-SEC-010 |
| T-RT-07 | Supervisor 内置 SSH 服务 | A | T-RT-06 | gateway/spec.md §5.4 | AC-NET-005 |
| T-RT-08 | 一致性测试套件（runtime，含 §12 第 11~13 项） | A | T-RT-05 | runtime/spec.md §12 | AC-RT-001, AC-RT-016 |
| T-RT-09 | Agent Helm Chart（每个 Shard 一个 release，安装到 Shard namespace）：Shard namespace 内的 Role（含对 `idk-agent-credential` 的条件更新）+ 最小集群级授权（`tokenreviews`，可选只读 nodes；下限待 OQ-044）、备用开关（关闭时仍以单副本运行本地选主）、`terminationGracePeriodSeconds`、不阻塞排空的 PDB、`agent-role` 标签与 Service（默认假设，待 OQ-055）、supervisor 镜像仓库前缀、安装自检（权限清单与 namespace 平台独占） | A | T-RT-04 | runtime/spec.md §5.2/§5.5, NFR-SEC-011 | AC-RT-003, AC-RT-019（权限清单）, AC-RT-022 |
| T-RT-10 | Cluster cordon/uncordon/drain（排空 RPC 只把 Cluster 与其 Shard 置 `DRAINING`，不写任何工作空间，0.3.9 用户裁决）/decommission 成功路径（`CORDONED` 或 `DRAINING`，MS-02）；0.4.0（DQ-24）：Shard 级 `UncordonShard`、`ClusterRegistry.LockShardStatus`、decommission 在锁定 Shard 行之后计数（REL-071 (b)）、强制退役确认页对 `DRAINING` Shard 的提示 | A | T-RT-02, T-RT-16, T-WS-13b | FR-RT-009, FR-RT-015（P1 部分）, ADR-0018（补充 0.3.9、0.4.0） | AC-RT-009, AC-RT-021, AC-RT-029 |
| T-RT-11 | Docker Provider（MS-02） | B → 11a 实例/卷；11b 观察；11c 一致性通过 | T-RT-01, 08 | — | AC-RT-011 |
| T-RT-12 | 外部 Provider 宿主模式（MS-02） | A | T-PLG-02 | — | UC-017 |
| T-RT-13 | Shard 管理 API（create/update/cordon/decommission、Gateway/Agent 凭据轮换、注册令牌重发、作用域唯一）、`maxShardsPerCluster`、按 Shard 下发 `ShardConfig`（MS-03，OQ-045） | A | T-RT-02, T-NET-08 | runtime/interfaces.md §4, ADR-0011, ADR-0018 | AC-NET-011 |
| T-RT-14 | Shard 内主备：Provider 能力 `localLeaderElection`（K8s Lease）、只有 leader 兑换令牌/连控制面/受理 Supervisor/建隧道、失去 leadership 的停止顺序、SIGTERM 显式交接、同一 Agent 快速重新获取（MS-02） | B → 14a K8s Lease 选主与 `AcquireLeadership`；14b Agent 角色切换与 NOT_PRIMARY；14c 冷启动凭据（create-only）与切换宽限；14d 凭据轮换协议与应急吊销（REL-029；0.3.7：`pending_credential_generation`，回执后才提升，REL-041） | T-RT-04, T-RT-05 | ADR-0018 §4 与补充 §8, runtime/spec.md §5.4/§5.5 | AC-RT-014, AC-RT-025, AC-NFR-AVL-008, FS-002/035/038/039 |
| T-RT-15 | 多 Shard 启用：多组 Agent 共存、Shard 排空（只表示不再放置，0.3.9）与强制退役、Cluster 健康派生、能力位协商拒绝旧 Agent（MS-03；0.4.0：`ArchiveShardWorkspaces` 与管理员迁出路径已在 MS-02 的 T-WS-16/T-RT-10 交付，DQ-24） | C（先在 04-subsystems/runtime 补设计，再拆 A 级任务） | T-RT-13, T-RT-14, T-WS-04 | ADR-0018 §8/§13, UC-026 | AC-RT-015/017（真实多 Shard）, AC-RT-018, AC-WS-029 (3), FS-034/040/044/045 |
| T-RT-16 | Cluster 强制退役（MS-01）：失联时长守卫、`confirm_data_loss`、对每个 Shard 经 `db.ShardLeaseStore` 锁住并置失效 `shard_leases` 行（0.3.8 起表归 db）、写 `forced_decommission_reason`、吊销凭据，经回调接口 `ShardLossHandler` 只写期望状态（0.3.7，ARCH-045；T24 由 T-WS-04g 推进，通知由 T-OBS-09 发出）；Shard 强制退役的同一守卫（Shard 部分的入口随 T-RT-15 在 MS-03 开放） | A | T-RT-02, T-WS-04g | FR-RT-016, ADR-0018（补充 §5） | AC-RT-020, FS-022 |

### 4.6 gateway

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-NET-01 | `gateway.v1` proto 与 server 侧 GatewayService（按 Shard 凭据鉴权；`GetShardConfig`、按 Shard 过滤的 WatchRoutes/WatchRevocations（撤销种类与 `issuedBefore`）、`AuthorizeWorkspaceAccess` 返回 scope、`ReportAuditEvents` 接收） | A | T-WS-09, T-IAM-05 | gateway/interfaces.md §2 | 单测；INV-IAM-006（Gateway 部分） |
| T-NET-02 | Gateway 进程骨架：Listeners、Router（subdomain）、本地缓存与 Control Sync | A | T-NET-01 | gateway/spec.md §5.1 | AC-NET-001（路由部分） |
| T-NET-03 | 认证（JWT/撤销/端口策略按 `scope`，无匿名旁路）、Callback、cookie 作用域、认证后的启动进度页（`/_idk/status`）；0.4.0（REL-065）：`WatchRevocations` 以 `(txid, id)` 续传、首批全量与 `snapshot_end`、周期以空续传标记全量校正与差异指标 | A | T-NET-02 | ADR-0005, ADR-0012, data-flow §3 | AC-NET-003/004, AC-NFR-SEC-009 |
| T-NET-04 | 反代（HTTP/1.1、HTTP/2、WebSocket、SSE）、上游 direct dialer、连接池 | B → 04a HTTP/WS 反代；04b 连接池与超时；04c 真实 VS Code Web 回归 | T-NET-02 | — | AC-NET-001（IDE 终端交互） |
| T-NET-05 | SSH 代理（用户名只接受工作空间 ID；要求 `scope=full` 授权） | B → 05a 公钥认证与授权；05b 上游转发 | T-NET-03, T-RT-07 | OQ-018 | AC-NET-005 |
| T-NET-06 | TLS 模式、`X-Forwarded-*` 信任（0.4.0：只在 `gateway.trustedProxies` 来源上采用，REL-072）、降级模式 | A | T-NET-02 | — | AC-NET-007/010, FS-013 |
| T-NET-07 | 工作空间访问 token 签发：gateway 模块（L6）的应用服务 `WorkspaceAccessIssuer`（调用 tenancy `WorkspaceAccessScope`、校验 `redirect` 主机、调用 iam `TokenIssuer`），`/auth/workspace-access`、`ExchangeToken`、`AuthorizeWorkspaceAccess` 的处理器只调用它（0.3.8，ARCH-062 (c)） | A | T-IAM-05, T-TEN-03 | ADR-0020（补充 0.3.8 §9） | AC-NET-003 |
| T-NET-14 | 控制台与工作空间入口不重叠（0.3.8，REL-049，ADR-0021）：Gateway 启动时以 `ShardConfig.console_url` 校验本 Shard 入口与本地 `consoleUrl`；转发前剥离平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）与携带平台凭据的 `Authorization` 头（识别规则：本请求用于认证的那个、`idk_pat_` 前缀的 PAT、平台签发的 JWT，其余原样转发，0.3.9）；比较前规范化主机名；`DRAINING` 的 Shard 照常服务（0.3.9）；`admin preflight` 增加同一检查 | A | T-NET-03, T-NET-10 | gateway spec §5.3/§5.8, ADR-0021 | AC-NET-014, FS-052 |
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
| T-STO-03 | Snapshot Orchestrator（两路径）、校验、Agent/Supervisor 执行端（MS-02；辅助实例主动连接 Agent 并 Register，消息定义待 OQ-055 第 1 项） | B → 03a 编排与状态机；03b Supervisor 执行；03c Job 执行（`idekube-supervisor snapshot` 子命令：快照的打包上传与恢复时的下载解包，复用 03b 的打包/上传代码与 T-RT-06a 的身份出示） | T-STO-02, T-RT-05e, T-RT-06 | storage/spec.md §5.1, ADR-0019 | AC-WS-005, AC-STO-002 |
| T-STO-04 | 归档/恢复编排、原子性守卫（MS-02） | A | T-STO-03 | INV-WS-007 | AC-STO-003/007, FS-010 |
| T-STO-05 | 保留策略/GC/孤儿对象清理（含快照 ID 高水位保护）、用量聚合（MS-02） | A | T-STO-02 | INV-STO-003 | AC-STO-005/006 |
| T-STO-06 | 孤儿卷定期 GC（按 Shard：在 Shard 租约持有者上运行、Agent 失联即暂停、按 Shard 计阈值；分类经回调接口 `WorkspaceReader`；管理 API 按 Shard）：登记、分类（高水位、shard-id 不符即 CONFLICT）、宽限、复核、批量阈值、暂停、管理 API（MS-01，不含删除前保存） | B → 06a 分类与登记（表驱动）；06b GC 运行与复核/阈值；06c 管理 API | T-STO-01, T-RT-03, T-RT-05 | storage/spec.md §5.5, SM-OrphanVolume, INV-STO-005 | AC-STO-008（MS-01 部分）, FS-012 |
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
| T-OBS-02 | IDE 内通知：workspace 的 `ide_notifications` 投递队列与 `IDENotificationQueue`，由所绑定 Shard 的租约持有者经 `SendToSupervisor` 投递；Notifier 运行在 `global_lease` 持有者（0.3.7，ARCH-044） | A | T-RT-06, T-WS-04 | — | AC-OBS-008 |
| T-OBS-03 | 审计查询/导出 API（MS-02） | A | T-BASE-06 | — | AC-OBS-006 |
| T-OBS-04 | `webhook`/`s3` Sink、webhook Notifier（MS-02） | A | T-BASE-06 | — | — |
| T-OBS-05 | Usage Meter 与 API（MS-02） | A | T-WS-04 | INV-OBS-004 | AC-OBS-005 |
| T-OBS-06 | 跨进程 trace 传播（MS-02） | A | T-RT-03 | — | AC-OBS-004 |
| T-OBS-07 | Grafana 仪表盘与告警规则样例、invariant-checker 任务框架 | A | — | invariants.md §8 | NFR-OBS-001, AC-INV-* |
| T-OBS-08 | 数据面 SLI（MS-02）：启动成功率、每 Shard 的 IDE 合成探测、Agent 切换时长、撤销传播时延；告警样例（含 R7、epoch 回退、`StopUnconfirmed`、映射移除挂起） | A | T-OBS-07, T-NET-04 | NFR-OBS-005, observability spec §6 | AC-NFR-OBS-005 |
| T-OBS-09 | 基本邮件通知（MS-01，0.3.7，FR-OBS-010；0.3.8 只发内置事件，PR-037/038、REL-051/052） | B → 09a Notifier 服务：db `OutboxCursor` 的提交水位游标消费者（0.3.9，ARCH-065）、独立有界工作池、内置规则（`FAILED(ClusterLost\|ShardLost)`、`iam.identity.linked{AUTO_EMAIL}`、`iam.identity.status.changed{RelinkRequired}`；0.3.9 删除排空通知）与优先级（REL-062）、`notification_deliveries` 的唯一约束去重、游标与登记同事务推进、投递工作池认领 `PENDING` 并先持久化尝试次数、发送次数 ≤ `maxAttempts`、确定的 `Message-ID`（REL-063、ARCH-069）、按渠道限速与退避、积压与延迟指标；09b 内置 `email` 插件：SMTP 强制 TLS 与证书校验、口令经 `SendRequest.config` 逐次传入、`Builtin.New` 不持有机密、纯文本与用户内容标注；09c 收件人解析与规则约束：iam `UserDirectory.VerifiedEmail`（已验证邮箱按 FR-IAM-015，OQ-063 decided）、`NotificationAdminService` 拒绝 email 渠道、Team 规则限于子树、投递时按读权限过滤（`RECIPIENT_NOT_AUTHORIZED`）、`ListTeamDeliveries`/`ListPlatformDeliveries` 与 IDE 内/webhook 规则的 RPC 拆分（0.3.9，ARCH-068） | T-BASE-04c（outbox 消费框架）, T-BASE-07, T-OBS-02, T-IAM-01, T-WS-04g, T-RT-16 | observability spec §3/§4/§7/§9/§10, FR-OBS-010, ADR-0017（补充 0.3.8） | AC-OBS-010, AC-RT-020（通知部分）, AC-TEN-023 (6), AC-IAM-003/016（通知部分） |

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
| T-QA-02 | 混沌测试集（FS-001/005/006/008/012/013/021/022/026/027/028/029/030/047/051（MS-01）；FS-046/048/049/050（MS-02）） | B → 每个 FS 一个 A | MS-01/02 | 对应 FS |
| T-QA-03 | 性能测试集（PERF/SCA AC） | A | MS-02 | AC-NFR-PERF-*, AC-NFR-SCA-* |
| T-QA-04 | 安全测试集（跨租户/跨树越权、cookie、隔离、机密扫描） | A | MS-01 | AC-NFR-ISO-001, AC-NFR-SEC-* |
| T-OPS-01 | 运维手册（部署变体、备份/恢复（含 DB 回退后的临时安全处置，待 OQ-053）、升级与 Agent 回滚、FS 处置手册、R7 手动让主、节点分区与 out-of-service 污点、凭据轮换与应急吊销、Shard/Cluster 丢失后的 PVC 收养） | A | MS-02 | NFR-OPS-004 |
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
| 邮件渠道依赖外部 SMTP 与用户已验证邮箱（0.3.7） | 未验证邮箱的 owner 收不到 Cluster 丢失等通知；已验证邮箱的规则已由用户裁决（FR-IAM-015，OQ-063 decided，0.3.9）；OIDC 显式 `email_verified=false` 的处理已由用户裁决（IdP 配置 `emailVerifiedPolicy`，默认视为未验证，OQ-064 decided，0.4.0） | 控制台的工作空间详情始终展示原因与恢复选项（AC-RT-020）；投递失败计指标并告警；审计员可经 `ListTeamDeliveries`/`ListPlatformDeliveries` 追溯（0.3.8；0.4.0 更正旧名，ARCH-078） | FR-OBS-010, PR-029, OQ-063 |
| team 端口在 MS-01 交付而工作空间之间的浏览器隔离待 Gateway 重审（0.3.8） | dogfood 中访问他人 team 端口的用户暴露于跨工作空间的浏览器侧风险；OQ-062 的裁决可能新增 MS-01 交付物（告知、开关或提示） | OQ-062 登记候选方案，不预设默认；MS-01 不宣称该隔离 | FR-NET-013, OQ-054, OQ-062, PR-041 |
| 按未决 OQ 默认值实现、Gateway 重审与 Supervisor 复核后返工（用户 2026-10-15 裁决推迟、不设最晚决策点） | T-NET-*、T-RT-04c/05g/06a/09 的相应部分重写 | 任务卡显式引用 milestones §MS-01 依赖表中的 OQ 与默认值；接口按 04 interfaces.md 冻结，便于局部替换 | PR-019, OQ-054, OQ-055 |
| Reconciler 状态组合爆炸 | 缺陷/僵尸 | 表驱动 + 穷举测试（T-WS-04e）+ invariant-checker | ADR-0006 |
| 自研 Gateway 协议边角 | IDE 功能异常 | T-NET-04c 用真实 VS Code Web 回归；评估回退到 Envoy 数据面（OQ-016） | ADR-0005 |
| K8s 发行版差异（托管 K8s、k3s 的 PSS 差异） | 部署失败 | MS-01/02 测试矩阵覆盖 kind/k3s 与至少一个托管 K8s [Assumption]；OpenShift 为远期（OQ-023），不在矩阵内 | NFR-PORT-004 |
| 孤儿卷误删 | 用户数据永久丢失 | 分类 + 宽限 + 复核 + 批量阈值 + 删除前保存（T-STO-06/07）；DB 回滚 CT 用例；备份恢复手册先暂停 GC | FR-STO-008, INV-STO-005 |
| IdP 目录同步误停用 | 大批用户失去访问 | 仅完整拉取才停用；`maxDeprovisionRatio` 安全阀；运行记录可审阅 | FR-IAM-014, FS-029 |
| 本地审计文件磁盘写满 | Gateway fail-closed，Shard 不可访问 | 轮转与保留、80% 告警、补传积压告警；运维手册含容量规划 | ADR-0014, FS-030 |
| 委派授权的提权路径（授予上界、目标规则、配置型授予、IdP 平台映射实现缺陷） | 平台级越权 | 信任锚类权限不可委派（0.3.6）；授予上界（含 IdP 映射写入）与目标规则集中在 tenancy `GrantGuard`；属性测试 AC-INV-TEN-004 含配置型授予；AC-TEN-023；IdP 平台映射默认关闭且不可映射 platform-admin、角色管理权与信任锚权限；MS-03 渗透测试覆盖 | ADR-0017（含补充）, FS-032 |
| 插件包装生成器的流式桥接缺陷 | 内置插件流式调用（快照数据、目录同步）异常 | 生成器自带针对每种流式形态的测试；一致性测试经 `Point` 调用 | ADR-0015 |
| 多 Agent 共存时的跨 Shard 误删 / 双主 | 误删正在使用的工作空间；同卷双写 | 所有权标签 + 全局 ID 查找 + 删除前置条件 + 批量阈值（INV-RT-010）；本地选主 + epoch fencing（INV-RT-009）；RWOP；多 Shard 开启前 FS-034~045 故障注入 | ADR-0018, FS-035/036/041 |
| 共享 Shard namespace 的弱隔离（用户接受，OQ-043） | 跨 Team 引用缺陷导致数据暴露 | Provider 层引用校验 INV-RT-011；namespace 平台独占自检；一致性测试同 namespace 变体；可选 ValidatingAdmissionPolicy | ADR-0018 §10, FS-043 |
| 实例身份引导依赖 kube-apiserver（TokenReview） | API server 故障期间新实例无法注册、断连实例无法重连 | 已运行流不受影响；Supervisor 退避重试；FS-031 演练 | ADR-0016, FS-031 |
| PostgreSQL 单点与 NOTIFY 连接池限制 | 扩展瓶颈 | 专用直连；读副本；MS-03 按 C-015 规模测试 | ADR-0004 |
| 配额预留根行锁热点（Team 树） | 大树内创建/启动串行化 | 观察 `idekube_tenancy_quota_reservation_lock_wait_seconds`；P2 物化计数器 | ADR-0010 |
| SAML 复杂度 | 延期 | 用成熟库；放 MS-02 末 | FR-IAM-001 |
| 机密经 Agent → Supervisor 传递的实现细节 | 安全缺陷 | 安全评审 + ST | NFR-SEC-002 |
| 代理实施的接口漂移（实现偏离 04 文档） | 子系统集成失败 | 任务卡强制引用接口文档；proto 为单一真相；CI 比对 OpenAPI 快照 | §2 |

## 7. 开放问题

- OQ-022：closed (not applicable)，见 milestones.md。
- OQ-024：**已裁决（decided, 2026-10-10）**——前端技术栈为 Vue 3 + Vue Router + Vite + TypeScript（与仓库 AGENTS.md 一致），见 architecture.md §8。
- OQ-028 / OQ-029 / OQ-030 / OQ-031：0.3.6 均已裁决（decided）：Shard 放置提示语义、IdP 重新启用后自动解封、不预创建用户且不可映射 owner、审计卷默认 `emptyDir`。
- OQ-040：`primaryEmail` 修改约束，影响 T-IAM-08；实施前须先确认（默认：限于已关联且已验证 Identity 的邮箱）。
- 0.3.6：依赖未决 OQ 默认值的 MS-01 任务与 AC 见 milestones §MS-01 依赖表（PR-019）；OQ-053（CRD 决策）影响 T-OPS-01 的 DR 章节；OQ-054/055 影响 T-NET-*、T-RT-04c/05g/06a/09、T-STO-03。
- OQ-044（deferred）：Agent 集群级权限下限，影响 T-RT-09；实施按当前基线（`tokenreviews` + 可选只读 nodes）。OQ-045：多 Shard 里程碑，影响 T-RT-13/15、T-NET-11。OQ-046：Agent 是否与工作空间同处 Shard namespace，影响 T-RT-09 与 AC-NFR-SEC-010 口径。OQ-048：新术语（`AgentUnreachable`、`AGENT_UNAVAILABLE` 等）确认后再写入 proto 与 UI 字符串。
