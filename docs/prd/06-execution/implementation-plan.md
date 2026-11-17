# 实施计划

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 实施计划 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [milestones.md](milestones.md), [../04-subsystems/](../04-subsystems/identity/spec.md), [../03-architecture/adr/README.md](../03-architecture/adr/README.md), [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096~102，记录性修订）：T-BASE-13a、T-BASE-14d、T-BASE-15、T-RT-01/09、T-NET-01、T-OBS-03 中 0.7.2 标 proposed 的设计改为 decided（ADR-0039 accepted）；写入附加条件：T-BASE-13a 的 AC-ADM-010 (8) 须在支持的每个 PostgreSQL 大版本上通过，否则按退路实现；T-BASE-15a 的解析器按种类批量查询；T-OPS-03 为 `idekube-agent` 发布 linux/darwin（amd64/arm64）二进制，此前 T-RT-09/T-OPS-01 的安装文档写明 `docker run` 的用法与 `exec` 认证插件的限制；OQ-102 接受多报，T-NET-12 不再为此设计机制，残余风险写入 T-OPS-01 与 §6；§7 登记 OQ-103（open）。
> 0.7.2 变更（所有者 2026-10-31 裁决与已批准的 MS-00 审查修复）：§6.1 登记所有者 2026-10-31 批准的新依赖（Kubernetes 客户端、身份、WebSocket、go-control-plane 的范围、前端、测试基础设施、小件与明确不引入的库）；OQ-087~089、OQ-091~095 decided（OQ-088 采用选项 B，T-NET-01/07 不再实现 `AuthorizeWorkspaceAccess`；OQ-094 另把 `db.listenDsn` 改名为 `db.directDsn`，由 T-BASE-14a 实现）；T-BASE-08/11 记录修复任务 F1~F3 已实现的行为；T-BASE-13a 增加世代变更等待在途写事务、世代号跨时间线唯一与外部位置（proposed，OQ-096）；新增 T-BASE-14d（outbox 指标与审计积压告警，proposed，OQ-097）、T-BASE-15（MS-01 早期的设计缺口：15a 声明式 subject，OQ-098；15b 幂等指纹，OQ-099；15c 流式方法的写模式，ADR-0039，OQ-100）；T-RT-03 依赖 T-BASE-15a/15c；T-RT-09 的权限自检改为 `idekube-agent preflight`、NetworkPolicy 探测用 `idekube-agent netprobe`（proposed，OQ-101）；T-UI-01（控制台 `embed`、不用组件库）、T-CLI-01（只粘贴 PAT）、T-NET-15（Envoy distroless 按 digest）、T-WS-18/T-QA-05（发布者给出 digest）、T-OBS-03（导出的审计）、T-OBS-09（STARTTLS 与隐式 TLS）、T-OPS-03（Envoy 镜像镜像到 ghcr）按所有者的技术选择更新；AC-PLG-007 按里程碑拆分。
> 0.7.1 变更（MS-00 收尾，所有者 2026-10-31 裁决）：新增 T-BASE-14（MS-01 早期：会话超时改为事务级 `set_config` 与 PgBouncer 要求、tracing 端点去掉默认值、chart 删除审计卷的 hostPath）、T-PLG-05（MS-01：按方法覆盖插件截止时间，OQ-091）、T-OPS-03（发布流水线，开始时间由所有者另定）；T-BASE-08 同步错误映射、注解名称与幂等中间件的位置（ADR-0008/0020 补充 0.7.1）；T-BASE-07 同步插件绑定包的层次；T-BASE-09 同步镜像 tag 约定与审计卷；T-BASE-12 记录协议帧已补齐（proposed，OQ-087）；T-NET-01、T-RT-01 依赖 OQ-087/088/089；T-OPS-01 写明审计卷的残余风险与 PgBouncer 要求；T-BASE-04、T-NET-03 的位置写作三元组。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：T-IAM-02 删除 linkByEmail 与 `IdentityLinkGuard`，改为 realm 内查找、JIT 用户名生成与冲突处理、统一加锁顺序；新增 T-IAM-15（跨 realm 迁移与 IdP 软删除）；T-TEN-12 增加 `RemoveProviderMappings` 与剔除 `user.realm.migrate`；T-TEN-17、T-OBS-09 删除对 AC-IAM-016 的引用。
> 0.6.7 变更（ADR-0017 补充 0.6.7）：T-IAM-08 增加 `CreateLocalUser`（`user.create`）与共用的一次性设置密码链接，验收增加 AC-IAM-020。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：T-IAM-08 同步邮箱裁决（ADR-0017 补充 0.6.6）。
> **0.6.3 变更**（所有者 2026-10-17 裁决与 0.6.2 复审）：新增 T-RT-17（Agent 的 GatewayService 中继与撤销推送）、T-RT-18（issuer 容器、Gateway 证书、Shard CA 保护）；T-NET-01/16、T-RT-04/06、T-IAM-06 按 ADR-0035 改写（删除 Gateway 服务凭据、上游令牌、`idk-epoch`、`/_idk/v1/revocations`）；T-RT-13/15、T-NET-11 改为 MS-02（OQ-045）；T-NET-13 改为 MS-03（OQ-035）；T-NET-09 删除 path 模式确认门槛（OQ-073）；英文标识按 WorkspaceTemplate 改名清单。
> **0.6.1 变更**（所有者裁决 10~12）：T-NET-08（tunnel 模式）删除，T-NET-01/11、T-RT-04/14 删除隧道相关工作（ADR-0031）；T-BASE-13 删除世代变更时的自动全局撤销与 `expect-switchover`，增加 `admin recovery revoke-sessions`（ADR-0033）；T-OPS-01 按档 A（OQ-066 decided）；风险表更新。
> **0.6.0 变更**（2026-10-20 三份评审与所有者 2026-10-21 裁决，ADR-0028~0030）：T-BASE-13 改为数据库身份检测与世代变更（含位置带世代、全局撤销钩子、按范围的删除检查、`admin recovery begin/report/hold/release`）；T-RT-04/05/06/09 按 Shard CA、投射 token 证明、mTLS、Supervisor 入口代理与会话守卫、NetworkPolicy 生效探测、快照辅助实例能力集改写；T-NET-16 改为 Gateway 侧的撤销推送（动态模块 PoC 删除）；T-WS-18 按语义化版本与引用、不降级、撤回需修复版本、发布影响确认改写，新增 T-WS-19（种子模板，ARCH-100）与 T-WS-20（工作空间设置中的模板、class 与 host key，提前到 MS-01）；T-STO-08 增加收养并重建；新增 T-IAM-14（撤销回灌）；§6.1 登记所有者批准的新依赖（裁决 6）。
> **0.5.0 变更**（所有者 issue #1~#7，2026-10-16，ADR-0022~0027）：新增 T-BASE-13（平台恢复状态、删除闸门与 `admin recovery` 子命令）、T-WS-18（模板与组合校验）、T-QA-05（idekube-container 镜像契约一致性测试）、T-NET-15（Envoy 集成与本地 xDS）、T-NET-16（会话守卫 PoC 与实现）、T-STO-08（恢复后的存储对账与收养）；改写 T-RT-04/05/06/09（Supervisor 原生 sidecar、Agent 主动连接与实例身份证明、实例作用域 Secret、无集群级权限、镜像契约）、T-NET-01~13（Envoy + 认证插件：`ext_authz`、SSH over WebSocket、隧道 token、浏览器隔离、活动上报、由 Envoy 输出的运维访问日志）、T-WS-06/07/10、T-STO-05/06（只依据墓碑记录删除、完整列表、删除闸门）、T-CLI-02（`ssh-config`/`ssh-proxy`）、T-QA-02、T-OPS-01（灾备与恢复）；新增依赖批准事项见 §6 风险登记。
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
| T-BASE-04 | DB 层：连接、迁移框架、`Tx`、`TenantScope`/`TeamScope`/`SubtreeScope`/`GlobalScope(reason, db.Actor)` 与 Repository 基类（归 `internal/core/db`，ADR-0020）、outbox 表与消费者、`leases` 表与选主；**0.7.2（已批准的修复，修复任务 F3 已实现）**：清理每批一个事务（注册锁 → 最慢与最快游标 → head → 超前检查 → 删除）、`Register` 取同一把锁、`Next` 在游标落后于清理边界时返回 `ErrPositionExpired`、`WatermarkPredicate` 两个标量子查询、`GlobalScope` 须在读写事务中、`ShardLeaseStore.Release` 带 epoch、幂等键主键 `(principal_id, key)`（迁移 000006，`BatchRunner.Run` 与 `IdempotencyStore.Complete` 带主体）、采样与清理 gauge 只由 `global_lease` 持有者导出（`Sampler.Reset`/`OutboxCleaner.Reset`）、listener 的 ping 以 `pingInterval` 为界、leader 任务在"最近一次续约开始时刻 + ttl"处停止 | B → 04a 迁移框架+连接；04b Repository 基类+`TenantScope`+静态检查；04c outbox（单表，领域与审计事件同表，`txid xid8`）+ NOTIFY 唤醒 + 提交水位游标 `db.OutboxCursor`（只读 `txid < pg_snapshot_xmin`，按 `(txid, id)` 推进；0.3.9，ARCH-065，db spec §4.1；0.6.0 起位置为 `(generation, txid, id)`，见 T-BASE-13）；0.4.0：`Next` 以 `FOR UPDATE` 读游标行、广播读取 `ReadFrom`/`CurrentPosition` 与 `ErrPositionExpired`、清理按批短事务并保留 `retentionFloor`、无游标时不清理、配置驱动消费者的比对与告警、db spec §4.3 登记表的常设检查（ARCH-072/075、REL-068）；04d `leases` 与 `shard_leases`（0.3.8 起归 db）：`db.LeaseStore`、`db.ShardLeaseStore`（获取/续约/释放/置失效）与写回谓词 `db.ShardLeaseFence`/`db.GlobalLeaseFence`（`FOR SHARE`，`global_lease` 的 holder 每次获取唯一，ARCH-054、REL-056；0.4.0：写回模式先锁工作空间行、谓词最后，REL-069）；04e（0.4.0）`WatermarkPredicate`、`BatchRunner`（每项短事务、子键幂等）、会话超时 `db.session.*`、`SubtreeScope(teamIDs)` 与带 `tx`/`error` 的 `ScopeAuditHook`（ARCH-074/075、REL-065/069，用户裁决 3、4） | T-BASE-01 | ADR-0004（含补充 0.3.9）, ADR-0003, ADR-0010 §3, ADR-0020, 04-subsystems/db（0.3.9） | 单测；AC-NFR-ISO-001 静态检查接入 |
| T-BASE-05 | 加密：信封加密库、KeyProvider 接口与 `file` 实现 | A | T-BASE-04 | plugin-framework/interfaces.md §5 | AC-NFR-SEC-002 基础 |
| T-BASE-06 | observability 库：指标注册、日志（脱敏）、OTel、健康端点、审计中间件 + 本地审计文件库（L0）+ Dispatcher + database/stdout sink；**0.7.2（已批准的修复，修复任务 F1 已实现）**：`appendTimeout`、就绪经追加队列的写探测恢复、多副本共用目录按实例管理文件、fsync 失败截回已确认长度、提交结果未知时也追加 L0、`Auditor.Record` 校验 tx、`ErrNestedTx` 与 `AuditTxRunner.Independent()`（事务接线规则：模块与 repository 只用加入式 runner，`TxRunner` 只开顶层事务，db spec §8、ADR-0020 补充 0.7.2 第 3 条） | B → 06a 指标/日志/健康；06b OTel；06c 审计中间件+outbox（fail-closed）；06d 本地审计文件库（单写者、组提交、轮转、游标）；06e Dispatcher+sinks（`id` 去重） | T-BASE-04 | observability/spec.md, ADR-0014 | AC-OBS-002/003/007, AC-OBS-001（部分）, AC-OBS-009（server/controller 部分） |
| T-BASE-07 | 插件框架核心：`Point[S, T]`（Register/Build/Get/All/One，无包级状态）、Invoker（截止时间/熔断/指标/traceparent/只读重试）、proto 代码生成器（直连适配器、装饰器、外部客户端，含流式桥接）、静态检查 | B → 07a `Point` 与配置 schema 校验；07b 代码生成器与 Invoker；07c depguard、`gochecknoinits`、禁止对 `plugins/**` 空白导入、模块导入环与层次检查（ADR-0020；0.3.8 起含生成层 `internal/gen`、声明过的同层边、`crypto` 不导入 `plugin`、`iam` 不导入 `tenancy`、只有 runtime 调用 `db.ShardLeaseStore`，ARCH-061/054）；07d 长期流方法类别（`long_lived_stream`、空闲超时、不计入熔断，ADR-0015 补充；0.3.7：`keepalive_interval` 必填、生成器缺失即报错，ARCH-046）；07c 的层次检查覆盖 L0 内部顺序（`db` ← `crypto` ← observability 库 ← `plugin`）与 observability 库/服务拆分（ADR-0020 补充 0.3.7）；0.7.1（所有者 2026-10-31 批准，ADR-0020 补充 0.7.1 第 1 条）：生成的插件绑定包 `<point>v1plugin` 归 plugin 层，只可导入生成代码与 `internal/core/plugin`，只由组装层、插件实现与测试导入（`scripts/archcheck` 的 `kindBinding`，已实现） | T-BASE-01, T-BASE-02 | ADR-0007, ADR-0015, ADR-0020, plugin-framework spec §6 | AC-PLG-001/002/004/007 |
| T-BASE-08 | HTTP/Connect 服务器、认证/授权/审计/幂等中间件链、错误模型（0.7.1：标准 HTTP 映射、`CODE/REASON` 与对照表，ADR-0008 补充 0.7.1）；幂等键表、`db.IdempotencyStore` 与过期清理归 `internal/core/db`，幂等中间件位于 `internal/apiserver`（0.7.1，ADR-0020 补充 0.7.1 第 2 条，0.7.1 proposed；0.7.2 所有者裁决 decided，OQ-093；ADR-0020 决策 4 原写中间件也归 db）；IMPLICIT 权限的判定；0.4.0（用户裁决 5，ADR-0017 补充 0.4.0）："每个 RPC 恰好一个授权声明"——用户主体 RPC 的 `(idekube.authz).permission` 与服务身份服务的 service 级 `(idekube.service_authz).principal`（0.7.1 更正注解名，所有者 2026-10-31 批准；`GATEWAY`/`AGENT`/`AGENT_REGISTRATION`/`SHARD_AGENT`/`WORKLOAD`，限定 `subjectRef`），审计动作 `(idekube.audit_action)`（未声明时由方法名推导），两者都没有或同时出现时生成或 CI 失败；批量 RPC 的中间件模式见 ADR-0038（proposed，OQ-090，MS-02 前裁决与实现）；请求主机只在可信代理来源上取自转发头（REL-072）；**0.7.2（已批准的修复，修复任务 F2 已实现）**：`iam.Principal.Kind` 与 service 声明的 principal 比对、`Unrestricted`（`Scopes` 为空即无权限）、资源解析器只有 `StoredResource` 与 `TeamResource` 并在注册时检查、服务身份 RPC 的 subject 兜底（`RequireSubject`/`SubjectNotRequired`）、授权完成之前的失败审计、未声明 `NO_SIDE_EFFECTS` 的流式方法注册失败、提交不随请求取消与 `ErrCommitOutcomeUnknown` → `UNAVAILABLE`、映射错误按级别记录完整错误链、客户端幂等键不得含 `/`、`auth.trustedProxyHeader`；幂等中间件位置 decided（OQ-093） | B → 08a 服务器+错误模型；08b 中间件链（以 fake Principal/Authorizer） | T-BASE-02, 06 | architecture.md §9 | 中间件单测 |
| T-BASE-09 | Helm Chart 骨架（platform/agent）、`all-in-one`、kind 开发脚本；0.7.1（所有者 2026-10-31 批准）：`image.tag` 为空时回落到 `appVersion`、拒绝空值与 `latest`（已实现，ADR-0019 补充 0.7.1）；审计卷只提供 `emptyDir` 与 PVC（OQ-031 修订；chart 现有的 hostPath 选项由 T-BASE-14c 删除） | A | T-BASE-01 | system-context.md §4 | `make dev-up` 空壳 |
| T-BASE-10 | 集成测试框架（kind + 真实 Agent 占位 + mock IdP/SCM + 测试数据构造器） | B → 10a 框架与 fixtures；10b mock IdP/SCM；10c CI 接入 | T-BASE-09 | 05/acceptance-criteria.md 方法定义 | 一个端到端空测试在 CI 运行 |
| T-BASE-12 | （0.4.0，ARCH-077）proto 常设检查（实体消息必须在某个模块的 proto 块中定义、跨包引用写全限定名）接入 CI；Agent/Supervisor 协议帧已在 runtime interfaces 定义（vN-1 兼容的对象，NFR-OPS-005），其余实体消息（traceability §6 记录的清单）在各模块任务卡开始前补齐；0.7.1：`make prd-proto-check` 接入，gateway 与 runtime 的 `*Request`/`*Response` 协议帧已补齐（0.7.1 proposed；0.7.2 所有者裁决 decided，OQ-087） | A | T-BASE-02 | traceability §6 proto 判据 | 检查在 CI 中运行；协议帧未定义数为 0 |
| T-BASE-11 | 平台侧运维子命令：`migrate status`/`migrate up`、`config validate`、`admin keys rotate [--revoke-all]`、`admin preflight`、`admin outbox unregister-consumer`（0.4.0，db spec §4.4；`admin preflight` 另报告遗留预备事务与最老事务，db spec §4.5）；会改变状态的子命令执行前同步写 L0（actor `OPERATOR`，`<OS 用户>@<主机名>`），失败不执行，DB 可用时写 L1；`admin preflight` 为只读检查，可选地作为 Helm pre-upgrade hook，不作为滚动保护（0.3.7，REL-045）；Helm 为 server/controller/gateway 设 `maxUnavailable: 0`，启动中未完成密钥加载的进程 `/readyz` fail-closed；L0 目录取 `observability.audit.localFile.dir`（可由环境变量覆盖，PR-034）；自动迁移写 `platform.migration.applied`；**0.7.2（已批准的修复，修复任务 F1 已实现）**：迁移审计不因取消或一次瞬时故障丢失，版本取 `Up` 实际返回值，未执行不记；运维子命令执行失败追加 FAILURE 事件到 L0（DB 可达时也写 L1）；`migrate status` 不报告"预计的最长单事务"（OQ-092 decided） | A | T-BASE-03, T-BASE-06d | FR-ADM-007/008, ADR-0019（补充）, ADR-0014（补充） | AC-ADM-001/008/009, AC-NFR-SEC-002（preflight 部分） |
| T-BASE-13 | （0.6.0 改写，ADR-0030；取代 0.5.0 的平台恢复状态与删除闸门）数据库身份与世代：`db_identity` 表与 `idk_db_generation()`、连接建立钩子的身份检测与世代变更事务（`GenerationChangeHook`（0.6.1 起不写 `ALL` 撤销条目，ADR-0033）、`deletion_not_before`）、心跳；outbox 与 `revocations` 的 `generation` 列与三元组位置、`ReadFrom`/`Next` 的旧世代与超前处理、`Cleanup` 失效安全；`RecoveryState.Snapshot`/`ReportEvidence`；平台侧运维子命令 `admin recovery begin/report/hold/release/dismiss-evidence`（写 L0；0.6.1 删除 `admin db expect-switchover`）；`admin preflight` 的 WAL 归档（含 `archive_timeout` ≤ 300 s，档 A）与身份函数检查；**0.6.1（ADR-0033）**：`admin recovery revoke-sessions` 与 `begin --revoke-sessions`（写 L0，经 iam 的 `RevocationWriter` 写 `ALL`，仅 `platform-admin`）与控制台恢复页按钮；**0.7.2 提出、0.7.3 decided（OQ-096，所有者 2026-10-31 批准，ADR-0030 补充 0.7.2/0.7.3）**：附加条件——AC-ADM-010 (8) 须在支持的每个 PostgreSQL 大版本上通过，不通过就按退路实现（`Outbox.Append` 与 `RevocationWriter.Write` 在插入之前单独执行 `LOCK TABLE … IN ROW EXCLUSIVE MODE`）；世代变更事务先以 `SHARE` 锁等待带世代的表（从 `pg_attrdef` 查出）上的在途写事务；世代号取 `GREATEST(generation + 1, 数据库时钟毫秒数)` 并在 `+1` 一支时记 `clockBehind`；`OutboxPosition.External`（`DecodeOutboxPosition` 置位），外部位置超前只回退全量、计 `idekube_db_external_position_ahead_total`；同一 Shard 的 `EPOCH_REGRESSION` 在其对账前只按中等证据记录；验收增加 AC-ADM-010 (8)~(10) | B → 13a 身份检测、世代变更与位置（MS-01）；13b 删除检查接入 runtime/storage/workspace（MS-01）；13c 子命令（含 `revoke-sessions`，MS-01） | T-BASE-04, T-BASE-11, T-IAM-05 | db spec §4.1/§4.7, ADR-0030, ADR-0033 | AC-ADM-010, AC-NFR-OPS-004 (6) |
| T-BASE-14 | （0.7.1，MS-01 早期；MS-00 收尾的实现同步）14a 会话超时（所有者 2026-10-31 批准，ADR-0004 补充 0.7.1）：主 DSN 上的每个事务开头以事务级 `set_config(..., true)` 设置 `statement_timeout`、`lock_timeout`、`idle_in_transaction_session_timeout`，不再作为连接启动参数下发（`internal/core/db/pool.go`）；迁移连接走直连（OQ-094 decided）；**0.7.2（所有者 2026-10-31 批准）：配置键 `db.listenDsn` 改名为 `db.directDsn`**——`internal/config` 的配置模型与生成的 JSON Schema、示例配置、环境变量 `IDEKUBE_DB_LISTEN_DSN` → `IDEKUBE_DB_DIRECT_DSN`、Helm 值 `database.listenDsnSecret` → `database.directDsnSecret` 与模板、NOTES、CI values、Go 符号（如 `ListenDSN`）一并改名（首个发布之前，不保留旧名）；安装文档写明 PgBouncer ≥ 1.21、`max_prepared_statements` 与直连 `directDsn` 的要求；以真实 PgBouncer 做集成测试的测试镜像 `ghcr.io/cloudnative-pg/pgbouncer` 已获所有者 2026-10-31 批准（§6.1）；以真实 PgBouncer 做集成测试需要新增测试镜像，该依赖须另行报所有者批准，批准前以单测覆盖每个事务都设置了三个超时；14b tracing（所有者裁决）：`observability.tracing.otlpEndpoint` 去掉 schema 默认值 `otel-collector:4317`（`internal/config/model.go`），开启 tracing 而未设端点时配置校验失败；14c 审计卷（OQ-031 修订）：删除 `idekube-platform` chart 的 `auditVolume.hostPath` 选项及其 CI values ；14d（0.7.2 提出、0.7.3 decided，OQ-097）：`idekube_db_outbox_consumer_lag` 增加 `category` 标签、新增 `idekube_db_outbox_consumer_lag_seconds{consumer}`，`watermark_lag` 的帮助文本按 db spec §9 的定义，告警样例按 observability spec §6（跨副本聚合、`absent` 告警、清理停滞告警） | B → 14a / 14b / 14c / 14d | T-BASE-04, T-BASE-06, T-BASE-09 | db spec §4.5/§5, observability spec §7, ADR-0004/0014 补充 0.7.1 | 14a：单测断言每个事务的三个超时生效，`ignore_startup_parameters` 不再需要；14b：配置校验单测覆盖"开启 tracing 未设端点"；14c：`helm template` 以 `auditVolume.type=hostPath` 渲染失败；14a 另验 `IDEKUBE_DB_DIRECT_DSN` 生效且旧名不再被识别；14d：AC-OBS-012 |
| T-BASE-15 | （0.7.2，MS-01 早期；作者补的设计，0.7.2 为 proposed，0.7.3 均已 decided：OQ-098~100，所有者 2026-10-31 批准，ADR-0039 accepted）15a 声明式 subject 作用域（OQ-098，ADR-0017 补充 0.7.2 第 3 条）：`annotations.proto` 的字段选项 `(idekube.subject)`（51106）与 `SubjectKind`，中间件在处理器之前（流式方法在每条消息之前）检查带注解的字段、组装层按种类注册解析器、注册时强制字段标注与解析器齐全，删除 `RequireSubject`/`SubjectNotRequired` 与运行时兜底；解析器对一条消息中同一种类的全部值批量查询，每条消息每个种类一次查询，不得逐字段查库（所有者附加要求，ADR-0017 补充 0.7.3）；15b 幂等指纹含机密字段（OQ-099，ADR-0008 补充 0.7.2 第 4 条）：`idempotency_fingerprint_keys` 表与迁移、指纹 `<密钥 ID> ‖ HMAC-SHA256`、`admin keys rotate` 替换指纹密钥；15c 流式方法的写模式（OQ-100，ADR-0039）：方法选项 `(idekube.stream)`（51107）与字段选项 `(idekube.message_audit_action)`（51108）、`AUDITED_READ` 的开始审计、`PER_MESSAGE` 的单元事务执行器与会话审计（与 ADR-0038 共用），注册规则由"一律拒绝"改为"恰好声明一种" | B → 15a / 15b / 15c | T-BASE-08 | ADR-0017/0008 补充 0.7.2、ADR-0039 | 15a：AC-TEN-025 (5)~(7)，须在 T-RT-03 与 T-NET-01 之前；15b：AC-ADM-013 (4)~(6)，须在 T-IAM-04/T-IAM-08 第一个携带机密的写 RPC 之前；15c：AC-OBS-013，须在 T-RT-03 与 T-OBS-03 之前 |

### 4.2 identity

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-IAM-01 | 数据模型与迁移 | A | T-BASE-04 | identity/spec.md §4 | 迁移单测 |
| T-IAM-02 | Identity Broker：登录流程编排、state/nonce/PKCE、realm 内按 `(providerId, subject)` 查找（0.7.0，ADR-0037：无跨 realm 关联，0.3.6~0.3.9 的 linkByEmail 守卫与 `IdentityLinkGuard` 删除）、JIT（`users.realm`、`link_method = JIT`；按 IdP 的 `username_claim`（默认 `preferred_username`）从 `raw_claims` 取值并规范化为 DNS label、realm 内冲突加数字后缀至 `identity.jit.usernameSuffixLimit`、`IAM_USERNAME_UNRESOLVABLE`、首登邮箱冲突 `IAM_PRIMARY_EMAIL_TAKEN`、并发首登的重读）、统一加锁顺序 `users` → `identities`、Identity 的 `emailVerified` 按 FR-IAM-015 写入、域白名单、`IDP_DEPROVISIONED` 挂起的登录时自动解封；IdP `id` 作为 realm slug 的格式校验与 `local` 保留 | B → 02a 流程与 state 存储；02b JIT、用户名生成与白名单 | T-IAM-01, T-BASE-07 | ADR-0002, ADR-0037, data-flow §1 | AC-IAM-003/007/018/021 |
| T-IAM-03 | 内置 `oidc` 插件 | A | T-IAM-02 | identity/interfaces.md §4 | AC-IAM-001 |
| T-IAM-04 | 内置 `local` 插件（Argon2id、锁定、重置） | A | T-IAM-02 | — | AC-IAM-006 |
| T-IAM-14 | （0.6.0，MS-02，ADR-0030 决策 4）撤销回灌：`RevocationReapplier`（回灌窗口、种类与时间的校验、去重、PAT/会话置为已撤销、需复核主体清单与通知）、server 撤销缓存的回灌、`GatewayService.ReportLostRevocations`；目录同步在世代变更后的立即触发 | A | T-BASE-13, T-IAM-09, T-NET-02 | identity spec §5、gateway spec §5.15 | AC-ADM-011 |
| T-IAM-15 | （0.7.0，MS-02，ADR-0037 决策 7~9）跨 realm 迁移：`UserAdminService.MigrateUserRealm`（`user.realm.migrate`；前置与冲突检查、`users` → `identities` 加锁、删源 Identity 与写目标 Identity、`local` 目标的一次性设置密码链接、`users.realm`/`username` 更新、`IDP_DEPROVISIONED` 改记 `MANUAL`、会话与 PAT 撤销及 `user` 撤销条目、经 `MappingApplier.RemoveProviderMappings` 删除源 realm 映射行、outbox `iam.user.realm_migrated` 与告警级审计、`already_migrated` 幂等）；IdP 删除改为 realm 为空时软删除（`IAM_REALM_NOT_EMPTY`、slug 不复用）；`ListUsers` 的 `realm` 过滤与 `qualified_username`；指标 `idekube_iam_realm_migrations_total` | B → 15a 迁移事务与幂等；15b 授权（含映射绑定剔除）、IdP 软删除与通知；15c 并发与故障注入测试 | T-IAM-08, T-IAM-07, T-TEN-12, T-OBS-09 | FR-IAM-016, INV-IAM-011, identity spec §5/§10, data-flow §14 | AC-IAM-021 (8)(9), AC-IAM-022, FS-069 |
| T-IAM-05 | Session Service（JWT 签发/刷新/撤销/轮换、JWKS）；会话与 refresh cookie 为 host-only 的 `__Host-` cookie，server 启动时以 `auth.consoleUrl` 校验与全部非 `DECOMMISSIONED` Shard 入口不重叠（规范化比较，与写入校验、`admin preflight` 共用实现）；只在 `auth.consoleUrl` 的主机上签发与接受会话 cookie；`all-in-one` 单一监听按主机分流（0.3.8，REL-049；0.3.9，REL-058，ADR-0021 补充 0.3.9） | A | T-IAM-01, T-BASE-05 | ADR-0021 | AC-IAM-004, AC-NET-014 (2)(4)(6)(7) |
| T-IAM-06 | PAT、SSH Key、服务身份签发（按 Shard 签发/轮换 Agent 凭据，AGENT 的 subjectRef = shardId；0.6.3 删除 Gateway 凭据，ADR-0035） | A | T-IAM-05 | ADR-0011, ADR-0018 §7 | AC-IAM-005/011/012, AC-RT-019 |
| T-IAM-07 | 用户状态机与撤销传播（事件 → tenancy/workspace/gateway）；`suspensionSource`；注销唯一 owner 的守卫（回调接口 `SoleOwnerChecker`）；撤销条目种类 `USER`/`USER_TEAM`/`TEAM`/`WORKSPACE` 与 `issuedBefore`；0.4.0（用户裁决 3，REL-065、ARCH-073）：`RevocationWriter`（调用方事务内同步写入，删除对 `tenancy.authz.changed` 的消费）、`revocations.txid` 与 `RevocationReader`（提交水位增量读取与保留期全量快照）、server 撤销缓存的增量读取与周期全量校正、差异与时延指标 | B → 07a 状态机与写入；07b 读取、缓存与校正 | T-IAM-05, T-BASE-04e | SM-User, ADR-0017（补充 §C）, ADR-0004（补充 0.4.0） | AC-IAM-008, AC-IAM-019, AC-ADM-006 |
| T-IAM-08 | 用户/IdP 管理 API：每个 RPC 声明 `user.*` / `idp.*` 权限；`CreateLocalUser`（0.6.7，`user.create`；同一事务写 User、local Identity、空 `password_hash`、个人 Team；返回与 `ResetLocalPassword` 共用的一次性设置密码链接，`identity.local.passwordLinkTTL`）、`UpdateUser` 与 `UpdateUserPrimaryEmail`（0.3.9 拆分；0.6.6 增加 `primary_email_trust`）、用户详情返回 `primaryEmailVerified` 与 `primaryEmailTrust`（FR-IAM-015 三级判定）；全局 `UpdateIdentitySettings`（`emailVerifiedPolicy`，0.6.6，ADR-0017 补充 0.6.6）与插件消息的 `email_verified_present`；备用邮箱不实现；挂起/注销调用 `GrantGuard.EnsureNotLastPlatformAdmin`；不含授予平台角色 | A | T-IAM-02, T-TEN-03 | FR-ADM-006, FR-IAM-006, FR-TEN-020, ADR-0017 | AC-ADM-006, AC-IAM-018, AC-IAM-020 |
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
| T-TEN-17 | （0.4.0）授权相关事件同事务经 iam `RevocationWriter` 写撤销条目（替换 T-TEN-16 中经 identity 消费的路径）；`TeamTree.SubtreeScope` 与 `CountForReservation(teamIDs)`（ARCH-074）；`UpdateSettings` 修改 class 时经 `WorkspaceImpactReader` 返回影响并要求确认（PR-055、REL-074）；（0.7.0 删除"`GrantPlatformRole` 先锁 `users` 行再写绑定"：授予不再调用 iam，ADR-0037） | A | T-TEN-04, T-TEN-16, T-IAM-07 | tenancy spec §5.2/§5.8/§5.11/§10 | AC-IAM-019 (1)、AC-WS-028 (8)、AC-INV-TEN-001 |
| T-TEN-11 | 树不变量 property test + invariant-checker 规则（INV-TEN-009~013）（MS-02） | A | T-TEN-07/08 | invariants.md | AC-INV-TEN-002 |
| T-TEN-12 | `MappingSyncer`（实现 iam 的回调接口 `MappingApplier`；映射配置由调用方传入；单 IdP 差集、MANUAL/他 IdP 冲突、不可映射 owner；`GroupsPresent`/`RemovalAllowed` 为 false 时不删除；IDP_MAPPING 移除时 DELETE 按 STOP；0.7.0：`RemoveProviderMappings`（跨 realm 迁移删除某 IdP 的全部映射行，不受安全阀约束，ADR-0037））与映射行只读（`MEMBERSHIP_MANAGED_BY_IDP`）（MS-02；附加/平台角色绑定的差集在 MS-03 由 T-IAM-13 驱动扩展；0.7.0：判定时 `IDP_MAPPING` 平台绑定剔除 `user.realm.migrate`，映射写入对内置 `platform-user-admin` 例外，随 T-IAM-13） | A | T-TEN-02 | tenancy/spec.md §5.4, INV-TEN-014 | AC-IAM-009, AC-IAM-022 (1), AC-INV-TEN-003 |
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
| T-WS-06 | 活动（0.5.0：消费 `GatewayService.ReportActivity`，多副本取最大值）/自动停止/`Unreachable`（主服务健康，`unhealthyAfter`）/`SupervisorUnavailable` | A | T-WS-04b, T-NET-01 | FR-WS-003/017 | AC-WS-003/017, FS-005 |
| T-WS-07 | Config Resolver（0.5.0：两阶段解析、来源记录、仓库偏好缓存 `repo_config` 与 `ConfigChangePending`、参数覆盖规则）+ `.idekube.yaml` schema（`workspaceTemplate`/`parameters`；`image` → `ConfigWarning`；`visibility: public` → private + `ConfigWarning`） | A | T-WS-02, T-WS-18 | workspace/spec.md §5.4, ADR-0025 决策 3/4 | AC-WS-011, AC-WS-033, AC-WS-009（配置部分） |
| T-WS-08 | EnvVar 三级作用域与注入；Team/Project 级变量名按 `workspace.envPolicy.restrictedNamePatterns` 校验与合并时过滤（0.3.7，REL-044；0.3.8 不区分大小写、补齐类别，REL-054；0.3.9：`EnvVarService` 按作用域拆分为每个 RPC 一个权限，Team/Project 级变量在下次启动时生效，FR-WS-024；0.4.0：本人作用域 RPC 改名 `…MyEnvVar…`，`envOverrides` 只在非 owner 写入时受名单约束，PR-057 (3)） | A | T-WS-01, T-BASE-05 | — | AC-WS-008, AC-WS-026 |
| T-WS-09 | Port Service（`workspace.port.update`）+ Route Publisher | A | T-WS-04a | gateway/interfaces.md §2, ADR-0017（补充 §B） | AC-WS-009 |
| T-WS-10 | WorkspaceClass（0.5.0：能力字段 `arch`/`accelerator`）/ IDE 入口目录管理 API | A | T-WS-01 | workspace/interfaces.md | AC-WS-007/015, AC-ADM-002 |
| T-WS-11 | 启动日志（workspace_events）与 Logs API | A | T-WS-04a | — | AC-WS-020 |
| T-WS-12 | GC/Purger（软删 → 硬删） | A | T-WS-04b, T-STO-01 | — | AC-WS-004 |
| T-WS-13 | 快照 API 门面、Archiver/Restorer、pinned、maxRunningDuration（MS-02） | B → 13a 快照门面；13b Archiver（T12–T14；0.3.7：计时器只经 `WorkspaceCommands.Archive` 写期望状态，Snapshot 记录与 `ARCHIVING` 由 reconcile 写入；0.3.8：写入前提（快照能力与 SnapshotStore）、`ArchivePending`/`ArchiveUnavailable`、固定取消待定归档、T13 先写意图再删卷、T14 退避与上限，PR-039、REL-053；0.3.9：`ArchiveWorkspace`、`CancelPendingArchive`（`stop` 不再取消）、`RetryArchive`、`archiveAttempts` 清零时机、`ArchiveUnavailable` 信息级呈现，用户裁决、PR-045/046/050）；13c Restorer（T15–T17；0.4.0：恢复卷大小取 max、`EndpointChanged`）；13d pinned/maxDuration；0.4.0：T14 重试耗尽改经 `CancelArchive(SYSTEM, RetryExhausted)`（REL-067） | T-STO-02/03 | INV-WS-006/007 | AC-WS-005/006/014/016/027/029 |
| T-WS-16 | （0.4.0，MS-02，用户裁决 2、4、12）计划内退役的管理员迁出路径：`ListShardWorkspaces`（阻塞原因分类）、`ArchiveShardWorkspaces`（`stop_running`、T27、不可由 owner 取消、`ADMIN_ARCHIVE_PENDING`）、`PurgeShardDeletedWorkspaces`（显式确认、T22 提前）、`RetryArchive{shard_id}`；全部经 `db.BatchRunner` 每个工作空间一个短事务、逐项结果、子键幂等；子事务经 `LockShardStatus` 复核 `DRAINING`（ARCH-080） | B → 16a 列表与阻塞分类；16b 批量归档（含停止后归档与 T27）；16c 提前清除 | T-WS-13b, T-RT-10, T-BASE-04e | workspace spec §5.7, ADR-0018（补充 0.4.0） | AC-WS-029 (3)~(5), AC-RT-029, AC-TEN-023 (11) |
| T-WS-17 | （0.4.0，MS-03，用户裁决 6）工作空间所有权转移的发送与接收：`workspace_transfers` 与 SM-WorkspaceTransfer、5 个 RPC、接收时的停止要求、配额、清空 `envOverrides` 与同事务撤销 | A | T-WS-02, T-IAM-07 | workspace spec §5.8 | AC-WS-030 |
| T-WS-18 | （0.5.0，ADR-0025；0.6.0 按补充 0.6.0 改写，FR-WS-025）模板（0.6.3：英文正式名 WorkspaceTemplate，OQ-068 decided；代码、proto、表名与 UI 字符串按 ADR-0025 补充 0.6.3 的改名清单）：`workspace_templates`/`workspace_template_versions` 表（语义化版本三列）与 SM-Template、`WorkspaceTemplateService`（`workspacetemplate.manage` 不可委派）、发布校验（版本号严格递增、固定标签或派生镜像的不可变标签 + digest、契约测试记录、`health.json` 与 `services[]` 一致、白名单、安全档位、影响确认 `confirm_impact`）、模板引用的解析（浮动主/次版本、精确固定、不低于 `workspace_template_version_floor`）、撤回需同一主版本内的修复版本、`Remedy` 与 `next_start_settings`（版本变化与版本说明）、`WorkspaceTemplateClassValidator`、Team 默认与允许列表、Project 覆盖、`CatalogReader`（tenancy/scm 共用）与 `WorkspaceImpactReader.WorkspaceTemplateImpact`；0.7.2（所有者 2026-10-31 批准）：发布请求中的镜像引用必须带 digest，平台校验该 digest 有 T-QA-05 的通过记录，控制面不查询 registry、不引入 OCI 客户端 | B → 18a 模型与 API；18b 引用解析、不降级与组合校验；18c 弃用/撤回与影响确认 | T-WS-01, T-TEN-02 | workspace spec §5.9, ADR-0025（含补充 0.6.0）, ADR-0020（补充 0.6.0） | AC-WS-031, AC-WS-032, AC-WS-034 |
| T-WS-19 | （0.6.0，ARCH-100）种子模板：安装或迁移时写入一组经契约测试的默认模板（`coder-base`、`coder-conda`、`jupyter-base`、`featured-base` 等，版本与 digest 来自发布清单），并设为平台默认；开发环境（`make dev-up`）以测试夹具登记契约测试记录，生产安装不提供跳过开关 | A | T-WS-18, T-QA-05 | workspace spec §5.9 | AC-WS-031 (1)、首个端到端 |
| T-WS-20 | （0.6.0，MS-01，所有者裁决 8，PR-060）工作空间设置中模板引用、模板参数、class 与 SSH host key 的修改（`UpdateWorkspaceSettings` 的这几项；`envOverrides` 仍为 MS-03）、host key 的生成与只写字段、`GetWorkspaceSSHHostKey`、`HOME_NOT_REINITIALIZED` 警告；（MS-02）一次性 home 重新初始化 | A | T-WS-18, T-WS-02 | workspace spec §5.10, FR-WS-024 (2) | AC-WS-034, AC-NET-005 |
| T-WS-14 | 多集群调度打分插件链（MS-02） | A | T-WS-05 | plugin-framework/interfaces.md §4 | AC-RT-004 |
| T-WS-15 | 所绑定 Shard 的 Agent `UNREACHABLE` 时用户 stop/delete 的排队：API 写入、Reconciler 等待对账后执行、计时器暂停（MS-02） | A | T-WS-04b, T-RT-03c | FR-WS-021, INV-WS-001 | AC-WS-021（MS-02 部分） |

### 4.5 runtime

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-RT-01 | proto：`runtime.provider.v1`（含 `Configure`、`ListUnownedObjects`、能力位、长期流选项；0.7.1：协议帧、`extension_point` 与 `default_deadline` 按 runtime interfaces §1 的定义（OQ-087，0.7.2 decided），枚举已按 OQ-089 移入消息（`InstanceStatus.Phase`、`VolumeStatus.Phase`，0.7.2 decided）；`RuntimeAgentService.Connect` 的方法选项按 ADR-0039（0.7.3 accepted，OQ-100））、`runtime.agent.v1`（`ShardConfig`、`Hello`/`Command`/`AgentMessage` 的 epoch、`credential_generation`、`RotateCredential`）、`runtime.supervisor.v1`；不含首发前已删除的 deprecated 项（ADR-0008 补充） | A | T-BASE-02 | runtime/interfaces.md | buf lint；生成代码编译 |
| T-RT-02 | Cluster 与 Shard 模型（Cluster 管理生命周期 + 派生健康；Shard 的 `provider_scope` 唯一约束与 Agent 上报字段）、按 Shard 的注册令牌、Cluster API、状态机（SM-Cluster、SM-Shard）、`shard_capacity`；Cluster 创建时以请求的作用域自动创建 `default` Shard 并签发其 Agent 注册令牌（0.6.3 删除 Gateway 凭据）；Shard 写入校验入口不与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`）与 `providerHints` 键白名单；Agent 凭据代两列在 `shards`（0.3.8，REL-049/055、ARCH-054）；0.3.9：`UpdateClusterProviderConfig`/`UpdateShardEntry`/`ListClusterSummaries` 与 `RegistryCredentialService` 按作用域拆分（ARCH-068）、`ClusterRegistry.LockForBinding`（ARCH-064）、`DRAINING` 可 uncordon 或直接 decommission、主机名规范化比较 | A | T-BASE-04, T-IAM-06 | SM-Cluster, SM-Shard, ADR-0011, ADR-0018 | AC-RT-003, AC-NET-011（default 部分）、AC-NET-014 (1)、AC-RT-028（0.3.8） |
| T-RT-03 | 控制面 Agent Endpoint：Connect 流、命令/事件、`shard_leases` 与 epoch fencing（ADR-0018 §5）、按 shardId 路由的 ProviderClient、Resync Coordinator（全局 ID 查找、批量阈值、`UNLABELED`/`UNOWNED` 登记）；0.7.2：`RuntimeAgentService.Connect` 按 ADR-0039 的 `PER_MESSAGE` 模式注册（依赖 T-BASE-15c，OQ-100），请求字段的 subject 作用域按 T-BASE-15a（OQ-098）；`ShardLeaseStore.Release` 带 epoch（已实现） | B → 03a 流与命令/事件关联（含 epoch 校验、按 `currentInstanceId` 过滤）；03b 经 `db.ShardLeaseStore` 的续约与获取两条语句（0.3.8 起语句归 db，凭据代在 `shards` 表，ARCH-054）、`GREATEST` 规则、统一加锁顺序 `shards` → `shard_leases`（0.3.9，ARCH-064）、`last_known_epoch` 上界（0.3.7，REL-047）、存活检测、退出释放与时序预算（ADR-0018 补充 §1）；03c 按 Shard 的 Resync、`ListUnownedObjects` 分类与所有权规则 | T-RT-02 | ADR-0001, ADR-0018（含补充）, data-flow §5 | AC-RT-012, AC-RT-015（fake）, AC-RT-019, AC-RT-024, FS-001/021/037/051 |
| T-RT-04 | idekube-agent：Connection Manager（`Hello` 带 localTerm/lastKnownEpoch/作用域/Provider 类型/凭据代/`workload_ca_bundle`，拒收低 epoch 命令；应用 `provider_config` 并上报版本）、Provider Host（内置，启动时 `Configure`）、**Shard 工作负载 CA**（0.6.0，ADR-0028：首次生成并 create-only 写入 `idk-shard-ca`、CA bundle ConfigMap、自身证书；主备都提供 `WorkloadIdentityService`：经 `VerifyWorkloadAttestation` 校验证据后签发 24 h 证书、按来源限流、每实例证书数上限）、**Supervisor Client**（mTLS，校验对端实例标识；0.6.3：每实例单一会话、leader 自我隔离，删除 `idk-epoch`，ADR-0035 决策 5；`WatchStatus`、`InitContent`、`ApplyTasks`、`UpdateAuthorizedKeys`、`Snapshot`、`Notify`；切换后只依据 Pod informer 重连，有并发上限；Supervisor 版本兼容窗口；git 凭据到期前经 `UpdateInstanceSecrets` 更新；对 Supervisor 返回的数据做大小与取值校验）；supervisor 镜像由自身版本推导（0.6.1 删除 `IssueTunnelToken` 与 tunnel 副本发现，ADR-0031） | B → 04a 连接/重连/握手（单 Agent，备用见 T-RT-14）；04b Provider Host；04c Supervisor Client 与 Shard CA/证书签发 | T-RT-01 | runtime/spec.md §5.1/§5.3, ADR-0028, NFR-SEC-010 | 与 fake 控制面的集成测试；AC-RT-013、AC-RT-031 |
| T-RT-05 | Kubernetes Provider | C → 05a 实例与卷 CRUD（0.5.0：原生 sidecar + 保留镜像入口的主容器、PVC 挂载到模板的 `persistentDir`、`/dev/shm`、`fsGroup`）；05b Informer 观察与事件（`ListInstances`/`ListVolumes` 的 `complete` 与 `listStartedAt`，ADR-0027）；05c 隔离（0.6.0：NetworkPolicy 只放行 Gateway → `22998`、Agent → `22999`/`22998`，主容器端口不放行；NetworkPolicy 生效探测与 `NetworkPolicyNotEnforced`；主容器 PSS `baseline` 能力集、sidecar `restricted`、可选 user namespace 与实例级记录）；05d 镜像凭据与实例作用域 Secret（`idk-pull-*`、`idk-ws-*`，先建 Pod 再建 Secret 且创建时即带 `ownerReferences`，`UpdateInstanceSecrets`；sidecar 的投射 ServiceAccount token 卷与专属 tmpfs；`VerifyWorkloadAttestation` 的 JWKS 离线校验）；05e 快照 Job（`idekube-supervisor snapshot`，root + `DAC_OVERRIDE`/`CHOWN`/`FOWNER`/`FSETID`，与 sidecar 相同的证书申请）；05f List*/`ListUnownedObjects`/删除带 Preconditions、无集合删除（INV-RT-010）；05g 平台钩子 ConfigMap（0.6.0：按 Agent 版本命名并回收旧版本；只读 git 凭据助手；host key 安装；一次性 `IDEKUBE_INIT_HOME`）与镜像契约环境变量（ADR-0023 决策 2）；05h 同 namespace 跨 Team 引用校验与保留标签剥离（INV-RT-011）；05i 停止与删除不使用 `gracePeriodSeconds=0`、一致性读、`DescribeVolume.attached`（REL-025） | T-RT-04 | runtime/spec.md §5.2/§5.6/§5.7, ADR-0023, ADR-0024（含补充 0.6.0）, ADR-0028, ADR-0029 | AC-RT-002/005/008/013/015/016/027/030/032, AC-NET-019 |
| T-RT-06 | idekube-supervisor（`run` 子命令，0.5.0 改为原生 sidecar；`snapshot` 子命令见 T-STO-03c） | B → 06a 工作负载证书（CSR + 投射 token、续签、sidecar 专属 tmpfs）与 `:22999` 的 mTLS 服务端、单一 Agent 会话（0.6.3 取代 epoch fencing）、`WatchStatus`、`ApplyRevocations` 与撤销条目保留（0.6.3）；06b **工作空间入口**（0.6.0，ADR-0029：`:22998` mTLS（0.6.3：只接受本 Shard Gateway 证书，取代上游令牌校验）、`X-IDK-Target` 的 loopback 转发、WebSocket/SSE 透传、CLI 隧道终结、IDE 入口 `/ssh` 拒绝、保留端口集合、会话登记（先比对保留的撤销条目）、最长连接时长 + 抖动；0.6.3 删除 `/_idk/v1/revocations`）；06h（0.6.3，REL-098）`:22997/livez` 与快照子进程（内存与 CPU 有界）；06c 内容初始化（等待 `home-ready`、临时目录克隆与原子改名、`ContentInitConflict`）与 `GetRepoConfig`；06d 任务执行器脚本与 `ApplyTasks`、日志收集；06e 主服务健康（`/health` 与其服务端口）、端口发现（含 loopback，排除保留端口）、`authorized_keys` 与 host key 维护、`Notify`、SIGTERM 处理；06f 共享卷路径解析（`openat2` 语义）与快照不可读文件即失败；06g（P1）带外文件管理 | T-RT-01 | runtime/spec.md §5.3, ADR-0024（含补充 0.6.0）, ADR-0028, ADR-0029；git 客户端已获批准（implementation-plan §6.1） | AC-WS-001/011/017, AC-RT-006, AC-RT-013, AC-RT-031, AC-NET-016, AC-NET-019 |
| T-RT-07 | ~~Supervisor 内置 SSH 服务~~ **已删除（0.5.0）**：SSH 由 idekube-container 主容器的 sshd 与 websocat 提供（ADR-0023 C9），Gateway 透明转发（ADR-0026）；编号保留 | — | — | — | — |
| T-RT-08 | 一致性测试套件（runtime，含 §12 第 11~13 项） | A | T-RT-05 | runtime/spec.md §12 | AC-RT-001, AC-RT-016 |
| T-RT-09 | Agent Helm Chart（每个 Shard 一个 release，安装到 Shard namespace）：Shard namespace 内的 Role（0.6.0，ADR-0028 决策 6：secrets 只有 `create`/`delete` 与 `idk-agent-credential`、`idk-shard-ca` 的 `get`/`update`，无 list/watch；`pods/log`；`idk-workspace-hook-*`、`idk-shard-ca-bundle` ConfigMap；**无集群级权限**，只读 nodes 为可选）、ServiceAccount `idk-workload`（无绑定）、Service `idk-agent`（`22990`）、namespace 的 PSS `baseline` 标签、备用开关（关闭时仍以单副本运行本地选主）、`terminationGracePeriodSeconds`、不阻塞排空的 PDB、supervisor 镜像仓库前缀、安装自检（权限清单含"不能 list secrets"、namespace 平台独占、PSS 标签、issuer discovery 可读、etcd 加密声明 `security.etcdEncryptionAttested`，A-017）；0.7.2：安装自检中"检查其他主体的权限"由安装者以自己的 kubeconfig 运行 `idekube-agent preflight`（SubjectAccessReview，不新增镜像；0.7.3 decided，OQ-101，ADR-0019 补充 0.7.2/0.7.3；T-OPS-03 发布二进制之前，安装文档写明以 `docker run` 挂载 kubeconfig 运行，并写明依赖外部认证插件（`exec`）的 kubeconfig（如 EKS、GKE）在容器中不可用）；NetworkPolicy 生效探测的探测 Pod 使用 Agent 自己的镜像与 `idekube-agent netprobe`，不用 busybox 等第三方镜像（所有者批准）；Kubernetes 客户端只用 `client-go`，不用 controller-runtime 与 envtest（§6.1） | A | T-RT-04 | runtime/spec.md §5.2/§5.5, NFR-SEC-011 | AC-RT-003, AC-RT-019（权限清单）, AC-RT-022, AC-NFR-SEC-011 |
| T-RT-10 | Cluster cordon/uncordon/drain（排空 RPC 只把 Cluster 与其 Shard 置 `DRAINING`，不写任何工作空间，0.3.9 用户裁决）/decommission 成功路径（`CORDONED` 或 `DRAINING`，MS-02）；0.4.0（DQ-24）：Shard 级 `UncordonShard`、`ClusterRegistry.LockShardStatus`、decommission 在锁定 Shard 行之后计数（REL-071 (b)）、强制退役确认页对 `DRAINING` Shard 的提示 | A | T-RT-02, T-RT-16, T-WS-13b | FR-RT-009, FR-RT-015（P1 部分）, ADR-0018（补充 0.3.9、0.4.0） | AC-RT-009, AC-RT-021, AC-RT-029 |
| T-RT-11 | Docker Provider（MS-02） | B → 11a 实例/卷；11b 观察；11c 一致性通过 | T-RT-01, 08 | — | AC-RT-011 |
| T-RT-12 | 外部 Provider 宿主模式（MS-02） | A | T-PLG-02 | — | UC-017 |
| T-RT-13 | Shard 管理 API（create/update/cordon/decommission、Agent 凭据轮换、`reset-shard-workload-ca`（0.6.3）、注册令牌重发、作用域唯一；0.6.3 删除 Gateway 凭据轮换）、`maxShardsPerCluster`、按 Shard 下发 `ShardConfig`（MS-02，0.6.3，OQ-045 decided） | A | T-RT-02 | runtime/interfaces.md §4, ADR-0011, ADR-0018 | AC-NET-011 |
| T-RT-14 | Shard 内主备：Provider 能力 `localLeaderElection`（K8s Lease）、只有 leader 兑换令牌/连控制面/受理 Supervisor（0.6.1 删除隧道）、失去 leadership 的停止顺序、SIGTERM 显式交接、同一 Agent 快速重新获取（MS-02） | B → 14a K8s Lease 选主与 `AcquireLeadership`；14b Agent 角色切换与 NOT_PRIMARY；14c 冷启动凭据（create-only）与切换宽限；14d 凭据轮换协议与应急吊销（REL-029；0.3.7：`pending_credential_generation`，回执后才提升，REL-041） | T-RT-04, T-RT-05 | ADR-0018 §4 与补充 §8, runtime/spec.md §5.4/§5.5 | AC-RT-014, AC-RT-025, AC-NFR-AVL-008, FS-002/035/038/039 |
| T-RT-15 | 多 Shard 启用：多组 Agent 共存、Shard 排空（只表示不再放置，0.3.9）与强制退役、Cluster 健康派生、能力位协商拒绝旧 Agent（MS-02，0.6.3，OQ-045 decided；0.4.0：`ArchiveShardWorkspaces` 与管理员迁出路径已在 MS-02 的 T-WS-16/T-RT-10 交付，DQ-24） | C（先在 04-subsystems/runtime 补设计，再拆 A 级任务） | T-RT-13, T-RT-14, T-WS-04 | ADR-0018 §8/§13, UC-026 | AC-RT-015/017（真实多 Shard）, AC-RT-018, AC-WS-029 (3), FS-034/040/044/045 |
| T-RT-16 | Cluster 强制退役（MS-01）：失联时长守卫、`confirm_data_loss`、对每个 Shard 经 `db.ShardLeaseStore` 锁住并置失效 `shard_leases` 行（0.3.8 起表归 db）、写 `forced_decommission_reason`、吊销凭据，经回调接口 `ShardLossHandler` 只写期望状态（0.3.7，ARCH-045；T24 由 T-WS-04g 推进，通知由 T-OBS-09 发出）；Shard 强制退役的同一守卫（Shard 部分的入口随 T-RT-15 在 MS-03 开放） | A | T-RT-02, T-WS-04g | FR-RT-016, ADR-0018（补充 §5） | AC-RT-020, FS-022 |
| T-RT-17 | （0.6.3，ADR-0035 决策 1/4）Agent 的 `GatewayService` 中继（`:22991`，只接受本 Shard Gateway 证书、leader-only、`NOT_LEADER`、原样转发流与续传标记、审计确认端到端、`idk-relayed-for` 元数据）与撤销推送（Agent 自己的 `WatchRevocations` 订阅、按标签选择实例、合批、建立会话时补推、`idekube_runtime_revocation_push_lag_seconds`）；leader 自我隔离 | B → 17a 中继；17b 撤销推送；17c 切换演练（AC-NET-017 (9)、AC-NET-016 (3)(7)） | T-RT-04, T-NET-01 | ADR-0035, gateway/interfaces.md §2, runtime/interfaces.md §3 | AC-NET-016, AC-NET-017 (9), FS-067 |
| T-RT-18 | （0.6.3，ADR-0035 决策 2/6/7）Agent Pod 的 `issuer` 容器（`idekube-agent issuer`：只读挂载 CA、无 SA token、Unix 套接字证据校验、预认证面加固与模糊测试）、`WorkloadKind.GATEWAY` 与 Gateway 证书签发、Shard CA 不自动重新生成与 bundle 只追加、`reset-shard-workload-ca`、sidecar/Gateway 的信任集热重载与即时续签；Helm 删除全部 ClusterRole | B → 18a issuer 容器；18b Gateway 身份；18c CA 保护与信任集变化 | T-RT-04, T-RT-09 | ADR-0035, ADR-0028 | AC-RT-019, AC-RT-033, AC-NFR-SEC-011, FS-068 |

### 4.6 gateway

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-NET-01 | `gateway.v1` proto 与 server 侧 GatewayService（0.6.3：principal `AGENT`，以 Agent 凭据鉴权并按 Shard 过滤，Gateway 经 Agent 中继调用，ADR-0035；`GetShardConfig`（0.6.3 删除 `acknowledge_no_browser_isolation`；0.6.1 删除 `tunnel_host`、`current_epoch`、`gateway_mode`、`tunnel_endpoints`）、按 Shard 过滤的 WatchRoutes（路由含入口路径、平台入口端口；0.6.3 删除上游访问令牌）/WatchRevocations、`ReportActivity`（0.5.0）、`ReportAuditEvents` 接收；0.7.1：`ListRoutes`、`ExchangeToken` 的帧按 gateway interfaces §2（OQ-087），`TEAM` 取值重名按 OQ-089 处理）；**0.7.2（所有者 2026-10-31 裁决）**：OQ-087 decided（帧按 gateway interfaces §2）；OQ-088 选项 B——`ReportUpstreamHealth` 与 `AuthorizeWorkspaceAccess` 都不实现（已从 proto 删除）；OQ-089 decided（`RevocationKind` → `RevocationEvent.Kind`）；`resume_token` 是外部位置（0.7.3 decided，OQ-096）；subject 作用域按 T-BASE-15a（OQ-098） | A | T-WS-09, T-IAM-05 | gateway/interfaces.md §2 | 单测；INV-IAM-006（Gateway 部分） |
| T-NET-02 | 认证插件进程骨架（`idekube-platform gateway`，0.5.0）：Control Sync 与内存缓存、本地审计文件与 shipper、保留路径的本地 HTTP、Pod 内 Unix 域套接字；与 Envoy 的集成见 T-NET-15 | A | T-NET-01 | gateway/spec.md §3/§4 | AC-NET-001（路由部分） |
| T-NET-03 | `ext_authz` 判定：认证（JWT/PAT 换取/撤销，按 `(generation, txid, id)` 续传与周期全量校正）、端口策略按 `scope`、平台入口端口、浏览器隔离（Fetch Metadata 与 `Origin`，0.5.0）、Callback 与 host-only cookie、启动进度页、请求头增删与上游地址（`ORIGINAL_DST`）、会话登记与活动汇总 | A | T-NET-02 | ADR-0026 决策 2/6/7, ADR-0012, data-flow §3 | AC-NET-003/004/013/018, AC-NFR-SEC-009 |
| T-NET-04 | 数据面回归：Envoy 对 HTTP/1.1、HTTP/2、WebSocket、SSE 的转发与超时配置；真实 code-server/JupyterLab/noVNC 回归（经 idekube-container 的 nginx） | B → 04a 路由与超时配置；04b 真实 IDE 回归（每个受支持的镜像族） | T-NET-15 | ADR-0026 | AC-NET-001（IDE 终端交互）, AC-NFR-PERF-004 |
| T-NET-05 | SSH over WebSocket（0.5.0）：`/_idk/ssh` 的授权（`scope=full`）与审计、转发到主容器 `:2222`；CLI `idekube ws ssh-proxy`/`ssh-config`（见 T-CLI-02） | A | T-NET-03 | ADR-0026 决策 5 | AC-NET-005 |
| T-NET-06 | TLS 模式（Envoy 终止经 SDS / 上游终止）、`X-Forwarded-*` 信任（只在 `gateway.trustedProxies` 来源上采用）、降级模式与最长连接时长（`max_stream_duration`） | A | T-NET-15 | ADR-0026 决策 9 | AC-NET-007/010, AC-NET-016 (3), FS-013 |
| T-NET-07 | 工作空间访问 token 签发：gateway 模块（L6）的应用服务 `WorkspaceAccessIssuer`（调用 tenancy `WorkspaceAccessScope`、校验 `redirect` 主机、调用 iam `TokenIssuer`），`/auth/workspace-access`、`ExchangeToken` 的处理器只调用它（0.3.8，ARCH-062 (c)；0.7.2 删除 `AuthorizeWorkspaceAccess`，OQ-088） | A | T-IAM-05, T-TEN-03 | ADR-0020（补充 0.3.8 §9） | AC-NET-003 |
| T-NET-14 | 控制台与工作空间入口不重叠（0.3.8，REL-049，ADR-0021）：Gateway 启动时以 `ShardConfig.console_url` 校验本 Shard 入口与本地 `consoleUrl`；转发前剥离平台 cookie（`__Host-idk_session`、`__Host-idk_refresh`、`idk_ws`）与携带平台凭据的 `Authorization` 头（识别规则：本请求用于认证的那个、`idk_pat_` 前缀的 PAT、平台签发的 JWT，其余原样转发，0.3.9）；比较前规范化主机名；`DRAINING` 的 Shard 照常服务（0.3.9）；`admin preflight` 增加同一检查 | A | T-NET-03, T-NET-10 | gateway spec §5.3/§5.8, ADR-0021 | AC-NET-014, FS-052 |
| T-NET-15 | （0.5.0，ADR-0026 决策 1/3；0.6.0 补充 §5）Envoy 集成：Gateway Pod 结构（Envoy + 认证插件）、Envoy bootstrap（只含 ADS）、插件的本地 ADS（LDS/RDS/CDS/SDS/RTDS 快照、NACK 处理）、`ext_authz` 集群（UDS，fail-closed，`clear_route_cache`）、HCM 首个过滤器剥离 `x-idk-*`、`ORIGINAL_DST` 集群的上游 TLS（Shard CA 信任锚、按请求 SNI/SAN 校验，A-019）、xDS 生成时校验每条转发路由都有 `ext_authz`、Gateway 出站 NetworkPolicy；Helm 与 Compose 中随附固定版本的 Envoy；只经 443 的部署（FR-NET-014）；0.7.2（所有者 2026-10-31 批准）：Envoy 镜像为 `envoyproxy/envoy-distroless`，按 digest 固定，从 docker.io 拉取；T-OPS-03 开始后再镜像到 ghcr | B → 15a Pod 与 bootstrap；15b 本地 ADS；15c Helm/Compose（0.6.1：Gateway 随 Agent chart 部署在 Shard 所在集群，`LoadBalancer`/`NodePort` Service 模板） | T-NET-02 | ADR-0026, ADR-0031；**依赖批准**：Envoy 镜像与 xDS 的 Go 实现库（AGENTS.md） | AC-NET-008, AC-NET-015, AC-NET-017 |
| T-NET-16 | （0.6.0 改写，ADR-0029 决策 5；0.6.3 按 ADR-0035 改写）Gateway 侧：`X-IDK-Session` 注入、Envoy `max_stream_duration` 上限兜底、经 Agent 中继的连接与以 Gateway 证书（投射 token 申请、SDS 交给 Envoy、过半期续签）建立到 Supervisor 的 mTLS；撤销推送移到 T-RT-17 | A | T-NET-15, T-RT-06b, T-RT-17 | ADR-0029 决策 5, ADR-0026 补充 0.6.0 §4 | AC-NET-016 |
| T-NET-08 | ~~tunnel 模式~~ **已删除（0.6.1）**：tunnel 模式随所有者裁决 10 删除（ADR-0031）；原工作（`TunnelService`、隧道 token、插件中继、Agent 端隧道）不再实施。 | — | — | ADR-0031 | — |
| T-NET-09 | path 路由模式（0.6.3：无确认门槛，OQ-073 decided）、CLI 隧道中继（`/_idk/tunnel`）、限流（MS-02） | A×3 | T-NET-03 | — | AC-NET-002/006/009 |
| T-NET-10 | Gateway 的 Shard 绑定：启动时 `GetShardConfig`、证书覆盖校验、只加载本 Shard 路由、`shard_config` 事件（MS-01，单 `default` Shard） | A | T-NET-01, T-NET-02 | gateway/spec.md §5.8, ADR-0011 | AC-NET-011（default 部分） |
| T-NET-11 | 多 Shard 端到端：多个 Gateway 并存（各经本 Shard Agent 中继）、故障隔离（MS-02，0.6.3，OQ-045 decided；0.6.1 删除 tunnel） | A | T-NET-10, T-RT-13 | ADR-0011 | AC-NET-011, FS-028 |
| T-NET-12 | Gateway 访问审计：放行前写本地审计文件（fail-closed）、去重窗口与拒绝聚合、补传 shipper 与游标（MS-01）；0.7.2：先设计 OQ-102——调用方 `appendTimeout` 超时之后才 fsync 完成的行，以及进程崩溃后未 fsync 却可读的行，都可能把被拒绝的访问补传为已发生的访问（ADR-0014 补充 0.7.2 第 7 条）；0.7.3（OQ-102 decided，所有者 2026-10-31 批准）：接受多报，不设计额外机制，本任务不再为此设计机制（ADR-0014 补充 0.7.3）；补传模式下一个审计目录只能有一个 gateway 进程 | A | T-BASE-06, T-NET-03 | gateway/spec.md §5.7, ADR-0014 | AC-OBS-009（gateway 部分）, FS-030 |
| T-NET-13 | Gateway 运维访问日志（0.5.0 改为由 Envoy 输出；0.6.3：P2、默认关闭，MS-03，OQ-035）：插件生成格式模板（字段名常量与 observability 一致）、`workspace_id`/`user_id` 经动态元数据、采样经 RTDS；0.3.1 的 zerolog 基准任务删除 | A | T-NET-15 | gateway/spec.md §5.9 | AC-NET-012 |

### 4.7 storage

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-STO-01 | Volume 模型与 Registry（MS-01） | A | T-BASE-04, T-RT-03 | SM-Volume | AC-STO-001 |
| T-STO-02 | Snapshot 模型、SnapshotStore 接口、`s3` 插件（MS-02） | A | T-BASE-07 | storage/interfaces.md §1 | AC-STO-004 |
| T-STO-03 | Snapshot Orchestrator（两路径）、校验、Agent/Supervisor 执行端（MS-02；辅助实例主动连接 Agent 并 Register，消息定义待 OQ-055 第 1 项） | B → 03a 编排与状态机；03b Supervisor 执行；03c Job 执行（`idekube-supervisor snapshot` 子命令：快照的打包上传与恢复时的下载解包，复用 03b 的打包/上传代码与 T-RT-06a 的身份出示） | T-STO-02, T-RT-05e, T-RT-06 | storage/spec.md §5.1, ADR-0019 | AC-WS-005, AC-STO-002 |
| T-STO-04 | 归档/恢复编排、原子性守卫（MS-02） | A | T-STO-03 | INV-WS-007 | AC-STO-003/007, FS-010 |
| T-STO-05 | 保留策略/快照对象 GC（0.5.0：只删除有墓碑记录的对象，无记录对象登记到 `unrecorded_snapshot_objects` 并永不自动删除；未完成上传按年龄中止；完整列举与 `snapshot_stores.reconciled_generation`；删除检查与 `deletion_not_before`（0.6.0）；按 Store 的批量阈值）、上传时写对象元数据、用量聚合（MS-02） | A | T-STO-02, T-BASE-13 | storage/spec.md §5.3, ADR-0027 | AC-STO-005/006/010 |
| T-STO-06 | 孤儿卷定期 GC（按 Shard：在 Shard 租约持有者上运行、Agent 失联即暂停、按 Shard 计阈值；分类经回调接口 `WorkspaceReader`；0.5.0 按 ADR-0027：只有 `KNOWN_DELETED` 可自动删除（0.6.0：凭 PURGED 标签者还要求卷早于 `purgedAt`），`UNKNOWN_*` 一律 `RETAINED`、`UNKNOWN_NEW` 首次登记时作为中等证据告警，只在完整列表上分类，删除前一致性直读复核，`DELETING` 条件更新与响应丢失后的确认，每次删除调用（含重试）前的删除检查：本 Shard 已对账、无 hold、`deletion_not_before`）：登记、分类、宽限、复核、批量阈值、暂停、管理 API（MS-01，不含删除前保存） | B → 06a 分类与登记（表驱动）；06b GC 运行、复核、阈值与删除检查；06c 管理 API | T-STO-01, T-RT-03, T-RT-05, T-BASE-13 | storage/spec.md §5.5, SM-OrphanVolume, INV-STO-005/006/007 | AC-STO-008、AC-STO-009（MS-01 部分）, FS-012/058~061 |
| T-STO-07 | 孤儿卷删除前保存（`snapshotBeforeDelete`，`orphans/` 前缀与保留）（MS-02） | A | T-STO-06, T-STO-03 | storage/spec.md §5.5 | AC-STO-008（保存部分） |
| T-STO-08 | （0.5.0，MS-02，FR-STO-009；0.6.0 按 ADR-0030 决策 8 修订）恢复后的存储对账与收养：世代变更后的完整列举、`RecoveryReviewRequired` 标记、`AdoptOrphanVolume`（含 `recreate` 收养并重建）、`UnrecordedSnapshotObjectAdminService`（收养快照对象含重建、保留、删除、`AcknowledgeRecoveryReview`）、收养与 `delete-now` 的条件更新互斥、`WorkspaceCommands.AdoptVolume`/`RecreateForAdoption`、owner 通知 | A | T-STO-05, T-STO-06, T-BASE-13 | storage/spec.md §5.6, workspace spec §5.11 | AC-STO-010 (4)(5), AC-NFR-OPS-004 (5) |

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
| T-OBS-03 | 审计查询/导出 API（MS-02）；0.7.2：`Export*AuditEvents` 的 `audit.export` 按 ADR-0039 的 `AUDITED_READ`（0.7.3 accepted，OQ-100，依赖 T-BASE-15c）；T-BASE-15c 实现之前它们无法注册 | A | T-BASE-06 | — | AC-OBS-006 |
| T-OBS-04 | `webhook`/`s3` Sink、webhook Notifier（MS-02） | A | T-BASE-06 | — | — |
| T-OBS-05 | Usage Meter 与 API（MS-02） | A | T-WS-04 | INV-OBS-004 | AC-OBS-005 |
| T-OBS-06 | 跨进程 trace 传播（MS-02） | A | T-RT-03 | — | AC-OBS-004 |
| T-OBS-07 | Grafana 仪表盘与告警规则样例、invariant-checker 任务框架 | A | — | invariants.md §8 | NFR-OBS-001, AC-INV-* |
| T-OBS-08 | 数据面 SLI（MS-02）：启动成功率、每 Shard 的 IDE 合成探测、Agent 切换时长、撤销传播时延；告警样例（含 R7、epoch 回退、`StopUnconfirmed`、映射移除挂起） | A | T-OBS-07, T-NET-04 | NFR-OBS-005, observability spec §6 | AC-NFR-OBS-005 |
| T-OBS-09 | 基本邮件通知（MS-01，0.3.7，FR-OBS-010；0.3.8 只发内置事件，PR-037/038、REL-051/052）；0.7.2（所有者 2026-10-31 批准）：SMTP 同时支持 STARTTLS（`tls: starttls`）与 465 端口的隐式 TLS（`tls: tls`）；测试用手写的假 SMTP 服务器，不引入 SMTP 服务器镜像 | B → 09a Notifier 服务：db `OutboxCursor` 的提交水位游标消费者（0.3.9，ARCH-065）、独立有界工作池、内置规则（`FAILED(ClusterLost\|ShardLost)`、`iam.user.realm_migrated`（0.7.0；取代 `iam.identity.linked{AUTO_EMAIL}`、`iam.identity.status.changed{RelinkRequired}`，ADR-0037）；0.3.9 删除排空通知）与优先级（REL-062）、`notification_deliveries` 的唯一约束去重、游标与登记同事务推进、投递工作池认领 `PENDING` 并先持久化尝试次数、发送次数 ≤ `maxAttempts`、确定的 `Message-ID`（REL-063、ARCH-069）、按渠道限速与退避、积压与延迟指标；09b 内置 `email` 插件：SMTP 强制 TLS 与证书校验、口令经 `SendRequest.config` 逐次传入、`Builtin.New` 不持有机密、纯文本与用户内容标注；09c 收件人解析与规则约束：iam `UserDirectory.VerifiedEmail`（已验证邮箱按 FR-IAM-015，OQ-063 decided）、`NotificationAdminService` 拒绝 email 渠道、Team 规则限于子树、投递时按读权限过滤（`RECIPIENT_NOT_AUTHORIZED`）、`ListTeamDeliveries`/`ListPlatformDeliveries` 与 IDE 内/webhook 规则的 RPC 拆分（0.3.9，ARCH-068） | T-BASE-04c（outbox 消费框架）, T-BASE-07, T-OBS-02, T-IAM-01, T-WS-04g, T-RT-16 | observability spec §3/§4/§7/§9/§10, FR-OBS-010, ADR-0017（补充 0.3.8） | AC-OBS-010, AC-RT-020（通知部分）, AC-TEN-023 (6), AC-IAM-022（迁移通知部分，0.7.0；原 AC-IAM-003/016 的关联通知删除） |

### 4.10 plugin-framework

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-PLG-02 | 外部插件：`plugin.core.v1`、握手（插件令牌经 stdin 首行传递）、拉起/连接、健康与重启（MS-02）；超时/熔断包装复用 T-BASE-07 的生成装饰器 | B → 02a 握手与连接；02b 健康检查与重启 | T-BASE-07 | plugin-framework interfaces.md §1 | AC-PLG-003/005 |
| T-PLG-03 | Go SDK、脚手架 CLI、conformance 运行器（MS-02） | A | T-PLG-02, T-RT-08 | — | AC-PLG-006 |
| T-PLG-04 | 插件管理 API（MS-02） | A | T-PLG-02 | — | — |
| T-PLG-05 | （0.7.1，MS-01）按方法覆盖插件截止时间：配置键 `plugins[].methodTimeouts`（0.7.2 decided，OQ-091，所有者 2026-10-31 批准；plugin-framework spec §6/§7）；优先级：按方法覆盖 > proto `default_deadline` > `plugins[].timeout` > 扩展点 `default_timeout`；长期流不可设置；`config validate` 校验方法名 | A | T-BASE-07 | plugin-framework spec §6/§7 | 单测：四级优先级、长期流与未知方法名被拒；`config validate` 同样报错 |

### 4.11 控制台与 CLI

| ID | 任务 | 粒度 | 依赖 | 额外输入 | 验收 |
|---|---|---|---|---|---|
| T-UI-01 | SPA 骨架（Vue 3 + Vue Router + Vite + TypeScript，pnpm；生成的 API 客户端；路由守卫；anti-CSRF 头）、登录、工作空间列表/详情/创建/操作、状态订阅；0.7.2（所有者 2026-10-31 批准）：构建产物以 Go `embed` 打进 `idekube-platform`（Dockerfile 增加 Node 构建阶段，未构建前端时 `go build` 使用占位页，ADR-0019 补充 0.7.2）；MS-01 不使用 UI 组件库，手写少量基础组件；依赖见 §6.1 | B → 01a 骨架与登录；01b 工作空间页 | T-WS-03, T-BASE-02 | architecture.md §8 | AC-ADM-004 |
| T-UI-02 | Team 管理（含树导航/面包屑、继承成员标识）、设置页 | B → 02a Team 与成员（MS-01 扁平）；02b 树导航与继承展示（MS-02）；02c 个人设置 | T-TEN-02, T-IAM-06, T-SCM-03 | — | AC-ADM-004 |
| T-UI-03 | 管理员区：IdP、Cluster、Class、策略、用户 | B → 每页一个 A | 各 Admin API | — | AC-ADM-004 |
| T-UI-04 | 审计页、用量页、插件页（MS-02） | A×3 | T-OBS-03/05 | — | — |
| T-CLI-01 | `idekube` CLI：login、ws 子命令、`--json`；0.7.2（所有者 2026-10-31 批准）：MS-01 的 `login` 只支持粘贴 PAT（输入不回显），凭据存为 `~/.idekube/` 下权限 0600 的文件，不使用系统钥匙串；浏览器登录流程以后再加 | A | T-BASE-02 | — | AC-ADM-005 |
| T-CLI-02 | `ws ssh-config` 与 `ws ssh-proxy`（0.5.0：SSH over WebSocket 的 ProxyCommand，取代 `sshEndpoint`）、`ws ssh`、`port-forward`（`/_idk/tunnel`）、admin/team 子命令 | A | T-NET-05/09 | ADR-0026 决策 5 | AC-NET-005, AC-NET-006 |

### 4.12 质量与运维

| ID | 任务 | 粒度 | MS | 验收 |
|---|---|---|---|---|
| T-QA-02 | 混沌测试集（FS-001/005/006/008/012/013/021/022/026/027/028/029/030/047/051/058/059/060/061/062/063（MS-01）；FS-046/048/049/050（MS-02）） | B → 每个 FS 一个 A | MS-01/02 | 对应 FS |
| T-QA-03 | 性能测试集（PERF/SCA AC） | A | MS-02 | AC-NFR-PERF-*, AC-NFR-SCA-* |
| T-QA-04 | 安全测试集（跨租户/跨树越权、cookie、隔离、机密扫描） | A | MS-01 | AC-NFR-ISO-001, AC-NFR-SEC-* |
| T-QA-05 | （0.5.0，ADR-0023，A-015）idekube-container 镜像契约一致性测试：对每个受支持的镜像变体按 runtime spec §12 第 15 项与 §5.7 运行，输出按 digest 的通过记录（模板发布的前提）；核实 `/health` 的 HTTP 状态码、钩子时点与 shell 工具的假设；0.7.2：通过记录按发布者给出的 digest 查找（控制面不解析 tag） | A | MS-01（依赖 T-RT-05；runtime spec §5.7/§12） | AC-RT-030 |
| T-OPS-01 | 运维手册（部署变体（0.7.1：主 DSN 经 PgBouncer 事务模式的要求，db spec §4.5；本地审计卷默认 `emptyDir`、可选 PVC、不支持 hostPath，`emptyDir` 下控制面不可用期间 Gateway Pod 被删除会丢失未补传审计事件的残余风险，OQ-031 修订）、**备份/灾备与恢复**（0.5.0：PITR 的配置与档 A（0.6.1，OQ-066 decided；同步备库 deferred）、计划内切换无需登记、管理员决定是否 `revoke-sessions`（ADR-0033）、KEK 与审计源的保留、UC-032 的两类场景、数据库世代变更与 `admin recovery begin/report/hold/release`、需复核主体的处置、收养与收养并重建、原地 `pg_restore --clean` 必须显式声明、恢复点之后轮换或吊销过的服务凭据的个别处置（0.6.0，ADR-0030））、升级与 Agent 回滚、FS 处置手册、R7 手动让主、节点分区与 out-of-service 污点、凭据轮换与应急吊销、Shard/Cluster 丢失后的 PVC 收养、etcd 静态加密前置条件（A-017）；0.7.3：安装自检 `idekube-agent preflight` 在二进制发布（T-OPS-03）之前以 `docker run` 挂载 kubeconfig 运行，依赖外部认证插件（`exec`）的 kubeconfig（如 EKS、GKE）在容器中不可用（OQ-101）；gateway 本地审计可能多报的残余风险——调用方 `appendTimeout` 超时之后才 fsync 完成的行、进程崩溃后未 fsync 却可读的行，可能把被拒绝或未发生的访问补传为已发生的访问，多报优于漏报，平台不另设机制（OQ-102，ADR-0014 补充 0.7.3）） | A | MS-02 | NFR-OPS-004, ADR-0022 |
| T-OPS-02 | 气隙安装清单与验证 | A | MS-03 | AC-NFR-PORT-002 |
| T-OPS-03 | （0.7.1，所有者 2026-10-31 批准的约定，ADR-0019 补充 0.7.1）发布流水线：git tag `vX.Y.Z` 触发 CI 构建并推送 3 个镜像 `ghcr.io/idekube-project/<binary>:vX.Y.Z`，同步两个 chart 的 `version`（`X.Y.Z`）与 `appVersion`（`vX.Y.Z`）；开始向 ghcr 发布的时间由所有者另定，在此之前不实现推送作业；依赖 T-BASE-01、T-BASE-09；0.7.2：开始后把 Gateway 使用的 Envoy 镜像（`envoyproxy/envoy-distroless`，按 digest）镜像到 ghcr；0.7.3（OQ-101，所有者 2026-10-31 批准）：为 `idekube-agent` 提供 linux/darwin（amd64/arm64）二进制（安装者以自己的 kubeconfig 运行 `preflight`） | A | 所有者决定开始发布时 | tag 构建的镜像与 chart 版本一致；`helm template` 不设 `image.tag` 时使用 `appVersion` |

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
  WS4 --> WS9[T-WS-09 Routes] --> NET[T-NET-01..04, 15 Envoy] --> E2E
  TPL[T-WS-18 模板] --> WS2
  QA5[T-QA-05 镜像契约测试] --> TPL
  TPL --> SEED[T-WS-19 种子模板] --> E2E
  BASE --> REC[T-BASE-13 数据库世代与删除检查] --> STO6[T-STO-06 孤儿卷 GC]
  RT4 --> RT6
  E2E --> WS6[T-WS-06 自动停止] & NET5[T-NET-05 SSH] & UI[T-UI-01..03] & QA[T-QA-02/04]
```

关键路径：`T-BASE-04 → T-RT-03 → T-WS-04 → E2E`，与 `T-RT-04 → T-RT-05` 并行；0.6.0（ARCH-100）：创建工作空间需要模板（`WORKSPACE_TEMPLATE_REQUIRED`），E2E 另依赖 `T-RT-05 → T-QA-05 → T-WS-18 → T-WS-19`，开发环境以测试夹具登记契约测试记录，使 T-WS 的单元与集成测试不必等待真实镜像；Supervisor 入口（T-RT-06b）在 IDE 流量路径上，依赖 T-RT-04 的证书签发；0.6.3（ADR-0035）：Gateway 的全部控制面数据经 Agent 中继，E2E 另依赖 `T-RT-04 → T-RT-17/18 → T-NET-16`。建议最早启动 K8s Provider 与 Reconciler，以尽早暴露接口问题。

| 并行轨道 | 任务序列 | 轨道间接口（冻结点） |
|---|---|---|
| 轨 A 控制面核心 | T-BASE → T-TEN/T-IAM → T-WS-02 → T-WS-04 | `ProviderClient`（runtime/interfaces.md §5）在 T-RT-01 后冻结，轨 A 用 fake 实现 |
| 轨 B 运行时 | T-RT-01 → T-RT-04 → T-RT-05 → T-RT-06；T-RT-04 → T-RT-17/18（0.6.3） | `runtime.agent.v1` proto 冻结后轨 B 用 fake 控制面 |
| 轨 C 接入与前端 | T-NET-01 → T-NET-02/15/03/04 → T-NET-05/16 → T-CLI-01/02 → T-UI-01 | `gateway.v1`、公共 API proto 与 Supervisor 入口契约（gateway interfaces §7）冻结；Envoy 版本与 go-control-plane 已获批（0.6.0） |
| 轨 D 质量 | T-BASE-10 → T-QA-04 → T-QA-02 | 以 AC/FS 为输入，独立于实现 |

轨道可由多个代理并行执行；跨轨道依赖只通过 04 interfaces.md 中定义的接口与 fake 实现解耦。

## 6. 风险登记

| 风险 | 影响 | 缓解 | 关联 |
|---|---|---|---|
| 邮件渠道依赖外部 SMTP 与用户已验证邮箱（0.3.7） | 未验证邮箱的 owner 收不到 Cluster 丢失等通知；已验证邮箱的规则已由用户裁决（FR-IAM-015，OQ-063 decided，0.3.9）；OIDC 显式 `email_verified=false` 的处理已由用户裁决（默认视为未验证，OQ-064 decided，0.4.0；0.6.6 起为全局 `emailVerifiedPolicy`，管理员可按用户设置信任） | 控制台的工作空间详情始终展示原因与恢复选项（AC-RT-020）；投递失败计指标并告警；审计员可经 `ListTeamDeliveries`/`ListPlatformDeliveries` 追溯（0.3.8；0.4.0 更正旧名，ARCH-078） | FR-OBS-010, PR-029, OQ-063 |
| 工作空间之间的浏览器隔离随 team 端口在 MS-01 交付（0.6.4，OQ-062 decided） | Fetch Metadata/`Origin` 检查误拒真实 IDE 的请求（如 IDE 内跨端口预览）会阻塞 MS-01 | T-NET-03 实现、T-NET-04 的真实 IDE 回归与 AC-NET-013 在 MS-01 一并验证；path 模式（MS-02）为已知限制 | FR-NET-013, OQ-062, ADR-0026 |
| 按未决 OQ 默认值实现、Gateway 重审与 Supervisor 复核后返工（用户 2026-10-15 裁决推迟、不设最晚决策点） | T-NET-*、T-RT-04c/05g/06a/09 的相应部分重写 | 任务卡显式引用 milestones §MS-01 依赖表中的 OQ 与默认值；接口按 04 interfaces.md 冻结，便于局部替换 | PR-019, OQ-054, OQ-055 |
| Reconciler 状态组合爆炸 | 缺陷/僵尸 | 表驱动 + 穷举测试（T-WS-04e）+ invariant-checker | ADR-0006 |
| Envoy 集成（0.5.0；0.6.0 修订） | 按请求的上游 SNI/SAN 校验依赖 Envoy 的特定能力（A-019）；会话守卫已移入 Supervisor，不再依赖动态模块 | Envoy 版本固定；AC-NET-019 在固定版本上验证，升级时回归；A-019 不成立时退回为每个实例一个上游集群（ADR-0029 备选） | ADR-0026, ADR-0029 |
| Supervisor 成为工作空间入口的单点（0.6.0） | sidecar 缺陷或崩溃即该工作空间入口中断；额外一跳的延迟与资源 | sidecar 代码面受 AC-RT-031 与故障注入覆盖；资源默认值与 AC-NFR-PERF-004 的对比测量；崩溃即 `SupervisorUnavailable` 告警 | ADR-0029, FS-062 |
| Shard CA 与证书签发（0.6.0） | CA 私钥泄漏可冒充本 Shard 任意工作负载；Agent 长时间不可达使证书过期 | CA 在平台独占 namespace 的固定 Secret 中（与 Agent 凭据同级）；证书剩余 12 h 告警（FS-065）；CA 泄漏的 runbook | ADR-0028 |
| 数据库世代变更的副作用（0.6.0；0.6.1 修订） | 基于时间的删除至少顺延 72 h；会话不自动作废，恢复点之后被撤销的会话可能复活，直到管理员执行 `revoke-sessions` | `deletionGrace` 可配置；告警与恢复报告提示管理员考虑 `revoke-sessions`（ADR-0033） | ADR-0030, ADR-0033 |
| 主容器以 root 入口运行（PSS baseline，0.5.0） | 容器逃逸面大于 restricted | baseline 能力集、`RuntimeDefault` seccomp、可用时 user namespace（OQ-071）、工作空间之间网络默认拒绝；T-QA-04 覆盖 | ADR-0023 决策 3 |
| idekube-container 契约漂移（0.5.0） | 镜像更新使平台钩子、上游认证或健康判定失效 | T-QA-05 对每个模板版本的 digest 运行契约测试；模板只引用固定版本标签 | A-015, FS-064 |
| K8s 发行版差异（托管 K8s、k3s 的 PSS 差异） | 部署失败 | MS-01/02 测试矩阵覆盖 kind/k3s 与至少一个托管 K8s [Assumption]；OpenShift 为远期（OQ-023），不在矩阵内 | NFR-PORT-004 |
| 孤儿卷误删 | 用户数据永久丢失 | 0.5.0：只依据墓碑记录自动删除，无记录者永不自动删除（ADR-0027）；完整列表、一致性复核、删除检查（0.6.0：按范围的世代对账与 `deletion_not_before`，T-BASE-13）、批量阈值、删除前保存（T-STO-06/07）；FS-058~061 的 CT 用例 | FR-STO-008, INV-STO-005/006/007 |
| IdP 目录同步误停用 | 大批用户失去访问 | 仅完整拉取才停用；`maxDeprovisionRatio` 安全阀；运行记录可审阅 | FR-IAM-014, FS-029 |
| 本地审计文件磁盘写满 | Gateway fail-closed，Shard 不可访问 | 轮转与保留、80% 告警、补传积压告警；运维手册含容量规划 | ADR-0014, FS-030 |
| 委派授权的提权路径（授予上界、目标规则、配置型授予、IdP 平台映射实现缺陷） | 平台级越权 | 信任锚类权限不可委派（0.3.6）；授予上界（含 IdP 映射写入）与目标规则集中在 tenancy `GrantGuard`；属性测试 AC-INV-TEN-004 含配置型授予；AC-TEN-023；IdP 平台映射默认关闭且不可映射 platform-admin、角色管理权与信任锚权限；MS-03 渗透测试覆盖 | ADR-0017（含补充）, FS-032 |
| 插件包装生成器的流式桥接缺陷 | 内置插件流式调用（快照数据、目录同步）异常 | 生成器自带针对每种流式形态的测试；一致性测试经 `Point` 调用 | ADR-0015 |
| 多 Agent 共存时的跨 Shard 误删 / 双主 | 误删正在使用的工作空间；同卷双写 | 所有权标签 + 全局 ID 查找 + 删除前置条件 + 批量阈值（INV-RT-010）；本地选主 + epoch fencing（INV-RT-009）；RWOP；多 Shard 开启前 FS-034~045 故障注入 | ADR-0018, FS-035/036/041 |
| 共享 Shard namespace 的弱隔离（用户接受，OQ-043） | 跨 Team 引用缺陷导致数据暴露 | Provider 层引用校验 INV-RT-011；namespace 平台独占自检；一致性测试同 namespace 变体；可选 ValidatingAdmissionPolicy | ADR-0018 §10, FS-043 |
| ~~实例身份引导依赖 kube-apiserver（TokenReview）~~ | 0.5.0 不再适用；0.6.0：投射 token 经 JWKS 离线校验，JWKS 有缓存（ADR-0028） | — | ADR-0028 |
| PostgreSQL 单点与 NOTIFY 连接池限制 | 扩展瓶颈 | 专用直连；读副本；MS-03 按 C-015 规模测试 | ADR-0004 |
| 配额预留根行锁热点（Team 树） | 大树内创建/启动串行化 | 观察 `idekube_tenancy_quota_reservation_lock_wait_seconds`；P2 物化计数器 | ADR-0010 |
| SAML 复杂度 | 延期 | 用成熟库；放 MS-02 末 | FR-IAM-001 |
| 机密经 Agent → Supervisor 传递的实现细节 | 安全缺陷 | 安全评审 + ST；0.6.0：mTLS、epoch fencing、sidecar 视共享卷为不可信输入 | NFR-SEC-002, ADR-0028 |
| 迁移在 `outbox` 表创建之前失败（0.7.2，修复任务 F1 指出的残余问题） | 最早几个迁移失败时 `platform.migration.applied` 写不进 L1，只有执行进程的 L0 | 接受：只影响首次安装；L0 由日志采集器收集；安装文档提示核对首次安装的 L0 | FR-ADM-007, ADR-0014 补充 0.7.2 |
| gateway 本地审计追加的超时与崩溃语义（0.7.2，OQ-102） | 调用方超时之后才 fsync 完成的行、进程崩溃后未 fsync 却可读的行，可能把被拒绝的访问补传为已发生的访问 | 0.7.3 OQ-102 decided（所有者 2026-10-31 批准）：接受多报（多报优于漏报），不设计额外机制；写入运维手册（T-OPS-01） | INV-OBS-005, ADR-0014 补充 0.7.2/0.7.3 |
| 代理实施的接口漂移（实现偏离 04 文档） | 子系统集成失败 | 任务卡强制引用接口文档；proto 为单一真相；CI 比对 OpenAPI 快照 | §2 |

### 6.1 已批准的新依赖（0.6.0，所有者 2026-10-21 裁决 6："允许引入新依赖"；0.7.2 追加所有者 2026-10-31 的批准）

| 依赖 | 用途 | 许可证（C-001） | 状态 |
|---|---|---|---|
| Envoy 官方镜像（版本由平台固定） | Gateway 数据面（ADR-0026） | Apache-2.0，兼容 | 已批准，T-NET-15 引入 |
| go-control-plane（`github.com/envoyproxy/go-control-plane`，xDS 的 Go 实现） | 认证插件的本地 ADS（ADR-0026 决策 3） | Apache-2.0，兼容 | 已批准，T-NET-15 引入 |
| Envoy 动态模块 Go SDK | 0.5.0 的会话守卫候选 | Apache-2.0，兼容 | 已批准但**不引入**：0.6.0 起会话守卫在 Supervisor（ADR-0029），若今后需要须以新 ADR 说明 |
| supervisor 镜像中的 git 客户端 | 仓库克隆（ADR-0024 决策 4） | GPL-2.0-only：作为独立可执行文件放在镜像中、由 Supervisor 以子进程调用、不与平台代码链接，属于聚合分发 [Assumption：T-BASE 的许可证扫描确认，并在镜像中随附 git 的许可证与源码获取方式] | 已批准，T-RT-06 引入；许可证检查结果写入发布清单 |

| **0.7.2（所有者 2026-10-31 批准，许可证均已核对）** | | | |
| Kubernetes 客户端：`k8s.io/client-go`、`k8s.io/api`、`k8s.io/apimachinery` | K8s Provider、`idekube-agent preflight`/`netprobe`（ADR-0019 补充 0.7.2） | Apache-2.0，兼容 | 已批准；只用 client-go 本身，**不用** controller-runtime 与 envtest；只进 `idekube-agent`。规则例外：klog 经 `klog.SetSlogLogger` 接到 slog，`slog-only` 的 lint 规则只对 runtime 开口 |
| 身份：`github.com/coreos/go-oidc/v3`、`golang.org/x/oauth2`、`github.com/go-jose/go-jose/v4`、`golang.org/x/crypto`（argon2、ssh） | OIDC 登录、OAuth2（含 SCM 授权）、JWT/JWS（go-jose 是唯一的 JOSE 库，不引入 golang-jwt）、Argon2id 与 SSH 公钥解析 | Apache-2.0 / BSD-3-Clause，兼容 | 已批准，T-IAM-02~06 引入 |
| WebSocket：`github.com/coder/websocket` | SSH over WebSocket 等 WebSocket 端点 | ISC，兼容 | 已批准；SSH 不引入库：sshd 在工作空间镜像内，平台只透传字节 |
| go-control-plane 的范围扩展：子模块 `/envoy`、`/ratelimit` 与传递依赖 `github.com/cncf/xds/go`、`envoyproxy/protoc-gen-validate`、`cel.dev/expr` | 认证插件的本地 ADS（上方已批准项的范围） | Apache-2.0，兼容 | 已批准；接受 `idekube-platform` 单二进制因此增大十几 MiB，不改 ADR-0019 |
| 前端运行与构建：`vue` 3.5、`vue-router` 4.x（不用 5.x）、`vite` 8、`@vitejs/plugin-vue` | 控制台（T-UI-01） | MIT，兼容 | 已批准 |
| 前端测试：`vitest`、`@vue/test-utils`、`happy-dom`、`@playwright/test` | 单元与组件测试；浏览器自动化测试放在单独的 Make 目标中运行 | MIT / Apache-2.0，兼容 | 已批准 |
| 前端类型检查：`vue-tsc`；`typescript` 由 7.0.2 降到 **6.0.3** | 类型检查 | MIT / Apache-2.0，兼容 | 已批准；vue-tsc 目前不能在 TypeScript 7 上运行，待其支持后再升级 |
| 只在构建期使用的 MPL-2.0 包：Vite 8 带入的 lightningcss、Playwright 的 Firefox 构建 | 构建与浏览器测试，不进入任何发布产物 | MPL-2.0，构建期使用可以接受 | 已批准 |
| 测试镜像 `ghcr.io/cloudnative-pg/pgbouncer` | 以真实 PgBouncer 做集成测试（T-BASE-14a 待批的那一项） | Apache-2.0（PgBouncer 本身为 ISC），兼容 | 已批准 |
| `kindest/node` v1.29 与最新版，按 digest 固定 | kind 端到端测试矩阵 | Apache-2.0，兼容 | 已批准；不引入 Dex、Gitea 或 SMTP 服务器：OIDC 用已有的 mock IdP，克隆测试用 git 的 `git http-backend`，SMTP 用手写的假服务器 |
| 小件：`go.yaml.in/yaml/v3`（`.idekube.yaml`）、`github.com/distribution/reference`、`golang.org/x/{sys,text,net,sync,term,time}`（作为一类批准）、`github.com/fsnotify/fsnotify`；开发工具 `go-licenses` | 仓库偏好解析、镜像引用解析、标准扩展库、文件监视；许可证扫描（含 git 的许可证核对） | MIT / Apache-2.0 / BSD-3-Clause，兼容 | 已批准 |
| **明确不引入** | `google/go-github`（大版本更新太频繁）、GitLab 官方客户端（带入 HashiCorp 的 MPL 库）、`go-containerregistry`（依赖图中有云厂商模块，违反 NFR-PORT-001）、`golang-jwt` | — | SCM 客户端用 `net/http` 手写，配合 `x/oauth2`；模板镜像的 digest 由发布者给出，控制面不需要 OCI 客户端（workspace spec §5.9） |

AGENTS.md 的"新增依赖须先批准"对以上各项已满足；版本升级不需要再次批准，但许可证变化需要。

## 7. 开放问题

- OQ-022：closed (not applicable)，见 milestones.md。
- OQ-024：**已裁决（decided, 2026-10-10）**——前端技术栈为 Vue 3 + Vue Router + Vite + TypeScript（与仓库 AGENTS.md 一致），见 architecture.md §8。
- OQ-028 / OQ-029 / OQ-030 / OQ-031：0.3.6 均已裁决（decided）：Shard 放置提示语义、IdP 重新启用后自动解封、不预创建用户且不可映射 owner、审计卷默认 `emptyDir`。
- OQ-040（decided，0.6.2；0.6.3 规则，PR-075）：`primaryEmail` 可改为任意邮箱、已验证与否按 FR-IAM-015 派生，影响 T-IAM-08；OQ-083（decided，0.6.4）：不提供邮箱验证流程。
- 0.6.3：OQ-067 decided（对账前拒绝新建/启动/恢复，ADR-0036）影响 T-BASE-13 与 T-RT-03；OQ-073 decided（path 模式无门槛）影响 T-NET-09；OQ-084（后台活动能力，P2）影响 MS-03 的工作空间任务。0.6.4：OQ-062 decided——T-NET-03 的浏览器隔离与 AC-NET-013 属于 MS-01；`emailVerifiedPolicy` 运行时生效（按当前策略在读取时派生）影响 T-IAM-08 与 identity 的 `identities` 表（`email_verified_claim`）。OQ-084 decided——配额项 `allowBackgroundActivity`（tenancy 的配额任务与 workspace 的不活动计时任务，MS-03），判定来源（Supervisor CPU 上报）在任务卡评审时验证。
- 0.3.6：依赖未决 OQ 默认值的 MS-01 任务与 AC 见 milestones §MS-01 依赖表（PR-019）；OQ-053 的 CRD 部分已 decided（0.5.0），RPO/RTO 档位（OQ-066，0.6.1 decided：档 A）与恢复期间的可用性（OQ-067）影响 T-OPS-01 与 T-BASE-13；OQ-054/055 的机制已由 ADR-0026/0024 给出，剩余 OQ-072/073/075/076 影响 T-NET-06/09/16 与 T-CLI-02。
- 0.5.0：OQ-068（模板正式名称）影响 T-WS-18 的 proto 与 UI 字符串；OQ-069（版本默认策略）影响 T-WS-18b；OQ-070/071（特权变体、user namespace）影响 T-RT-05c 与 T-QA-05；OQ-074 影响 T-STO-05/06 的管理员处置界面；OQ-077 影响 T-WS-18 的作用域。
- 0.6.0：OQ-067（恢复期间的可用性，新默认不拒绝登录）、OQ-081（回灌不完整时的复核）影响 T-BASE-13 与 T-IAM-14；OQ-072（会话守卫随 MS-01）影响 T-NET-16 与 T-RT-06b；OQ-078（派生镜像）影响 T-WS-18a 与 T-QA-05；OQ-079（单一 443 地址后的多副本 tunnel）影响 T-NET-09（0.6.1：随 tunnel 模式删除而作废）；OQ-080（loopback 契约扩展）影响 T-RT-05c。
- 0.7.2：OQ-087~089、OQ-091~095 decided（所有者 2026-10-31；OQ-088 采用选项 B）；OQ-090 保持 open，MS-02 开工前决定；新增 OQ-096（世代变更与外部位置，T-BASE-13a）、OQ-097（outbox 指标，T-BASE-14d）、OQ-098（声明式 subject，T-BASE-15a，T-RT-03/T-NET-01 之前）、OQ-099（幂等指纹，T-BASE-15b）、OQ-100（流式写模式，ADR-0039，T-BASE-15c，T-RT-03/T-OBS-03 之前）、OQ-101（`idekube-agent preflight`/`netprobe`，T-RT-09）、OQ-102（gateway 本地审计追加的超时与崩溃语义，T-NET-12），均为 open；0.7.3 均已 decided（所有者 2026-10-31 批准）。
- 0.7.3：新增 OQ-103（open，无默认值）：运维动作的提交结果未知（提交实际已生效但报告了错误）时，平台侧运维子命令现在记 FAILURE；结果未知时是否应记 FAILURE？
- 0.7.1（0.7.2 起除 OQ-090 外均已 decided）：OQ-087（协议帧与 RuntimeProvider 的扩展点选项）影响 T-NET-01、T-RT-01；OQ-088（删除 `ReportUpstreamHealth`）影响 T-NET-01；OQ-089（同一包内枚举取值重名）影响 T-RT-01、T-NET-01 及各模块的 proto 任务；OQ-090（ADR-0038，批量 RPC 的中间件模式）影响 T-WS-13、T-WS-16；OQ-091（`methodTimeouts` 键名）影响 T-PLG-05；OQ-092（删除"预计的最长单事务"）影响 T-BASE-11；OQ-093（幂等中间件位于 `internal/apiserver`）记录 T-BASE-08 的现状；OQ-094（迁移连接走直连）影响 T-BASE-14a；OQ-095（错误码中需取舍的归类）影响全部 API 任务。
- OQ-044（decided；0.6.3 所有者裁决"Agent 只有 namespace 内的权限"，ADR-0035）：Agent 无任何集群级权限、无 Secret 的 list/watch，签发在 `issuer` 容器（T-RT-09、T-RT-18）。
