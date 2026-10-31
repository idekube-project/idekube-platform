# 里程碑

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 里程碑 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [../01-requirements/system-prd.md](../01-requirements/system-prd.md)（优先级定义）, [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md), [../05-verification/traceability.md](../05-verification/traceability.md), [implementation-plan.md](implementation-plan.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096~102，记录性修订）：MS-01 依赖表中 OQ-096~102 改为 decided（所有者 2026-10-31 批准），规则列写入附加条件（OQ-096：AC-ADM-010 (8) 须在支持的每个 PostgreSQL 大版本上通过，否则按退路实现；OQ-098：解析器按种类批量查询；OQ-101：T-OPS-03 发布二进制，此前用 `docker run`；OQ-102：接受多报，作为残余风险）；MS-01 退出条件中 AC 的 proposed 断言随之确定。
> 0.7.2 变更（所有者 2026-10-31 裁决）：AC-PLG-007 按里程碑拆分——MS-00 的退出条件只含其内置插件部分（已通过），依赖 Agent 的部分进入 MS-01、外部 fake Provider 的部分进入 MS-02（外部进程插件在 MS-02，FR-PLG-003）；MS-01 依赖表中 OQ-087~089、OQ-091~095 改为 decided（OQ-088 采用选项 B），新增 OQ-096~102（open），其中 OQ-098、OQ-100 须在 T-RT-03 之前裁决；MS-01 退出条件增加 AC-TEN-025、AC-ADM-013、AC-OBS-012/013 的 MS-01 部分。
> 0.7.1 变更（MS-00 收尾）：MS-00 已在 `feat/ms-00` 实现并验证，实现中发现的冲突由所有者 2026-10-31 裁决（README §5.1 的 0.7.1 行）；MS-01 的依赖 OQ 表增加 OQ-087~089、OQ-091~095（open，按默认实现），MS-01 早期先做 T-BASE-14；MS-02 的批量 RPC 依赖 OQ-090（ADR-0038）。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：MS-01 包含 FR-IAM-003（realm 隔离）与 FR-IAM-007 的用户名生成规则，退出条件中 AC-IAM-016（已删除）改为 AC-IAM-021；MS-02 包含 FR-IAM-016（跨 realm 迁移，P1 [Assumption，OQ-085]），退出条件增加 AC-IAM-022 与 FS-069；依赖 OQ 的表增加 OQ-085/086。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：MS-00 的 ADR 批准门禁已满足；OQ-064 说明同步。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：MS-02 的 TEN-006 排除 `allowBackgroundActivity`（PR-081）；MS-01 风险行引用本轮复审（PR-082）；依赖表 OQ-048 状态更正（ARCH-112）。
> 里程碑 ID：MS-xx。**0.6.3 变更**（所有者 2026-10-17 裁决与 0.6.2 复审）：多 Shard（含排空、退役与强制退役）与 FS-034~045 进入 MS-02 的范围与退出条件，MS-03 只保留规模验证（PR-074、ARCH-107 (5)）；FR-NET-012 移到 MS-03（P2）；MS-01 加入 ADR-0035（Gateway 经 Agent）、ADR-0036（对账前拒绝启动）、AC-RT-033 与 FS-067/068；MS-01 依赖表改为已定规则（PR-076）；MS-02 删除悬空的 AC-ADM-010 (7)（PR-079）；MS-00 门禁扩展到 ADR-0036。**0.2.0 变更**：依据 OQ-022 裁决（实施由 AI 编码代理完成，而非固定人数的人类团队），本文档**不含时长与人力估算**；里程碑以**任务依赖顺序、退出条件（AC/FS）与可并行轨道**定义，进度以"已通过的 AC 数 / 该里程碑 AC 总数"衡量。**0.6.1 变更**（所有者裁决 10~12）：tunnel 模式从 MS-02 范围删除，FR-NET-008 改为 MS-01 的部署规则（ADR-0031）；`expect-switchover` 删除，世代变更不自动作废会话，管理员 `revoke-sessions` 进入 MS-01（ADR-0033）；AC-NFR-OPS-004 按档 A 判定，同步备库 deferred（OQ-066 decided）；MS-00 门禁扩展到 ADR-0033（ADR-0032 已撤回，不参与门禁）。**0.6.0 变更**（2026-10-20 三份评审与所有者 2026-10-21 裁决）：MS-00 的 accepted 门禁加入 ADR-0028~0030；MS-01 增加 Supervisor 工作空间入口与会话守卫（FR-NET-015 全部，ADR-0029，原 MS-02 的会话守卫提前）、Shard CA 与 mTLS（ADR-0028）、工作空间设置中模板引用/参数/class/host key 的修改（FR-WS-024 (2) 的这几项提前，所有者裁决 8，PR-060）、模板撤回与发布影响确认（AC-WS-032 全部）、数据库身份检测与世代变更及按范围暂停（FR-ADM-009 的 P0 部分改写，无 `complete` 步骤，PR-063）；MS-02 增加撤销回灌、收养并重建、`expect-switchover`、tunnel 模式的副本发现；退出条件按改写的 AC 调整；MS-01 依赖表按新的 OQ 状态改写。**0.5.0 变更**（所有者 issue #1~#7）：Gateway 整体重审与 Supervisor 身份复核已完成（ADR-0026/0024），MS-00 的"待重审"豁免撤销，ADR-0022~0027 加入 accepted 门禁（ADR-0016 已被取代）；MS-01 增加模板与组合校验（FR-WS-025）、镜像契约、Supervisor sidecar、Envoy Gateway（只经 443、SSH over WebSocket、最长连接时长）、删除依据与删除闸门（FR-STO-008 改写、FR-ADM-009 的 P0 部分），退出条件补 AC-WS-031~033、AC-RT-030~032、AC-NET-015/017/018 与 AC-NET-016/AC-STO-009/010/AC-ADM-010 的 MS-01 部分及 FS-058~063；MS-02 增加会话守卫（AC-NET-016 (2)）、恢复流程的重放与收养（FR-ADM-009/FR-STO-009 的 P1 部分，AC-ADM-011、AC-STO-010 (4)）与 JetBrains（AC-WS-015 (3)）；MS-01 依赖表按新的 OQ 状态改写。**0.4.0 变更**：用户 2026-10-19 裁决 12（DQ-24）——`ArchiveShardWorkspaces` 与 Shard 级 `UncordonShard` 提前为 P1，随 Cluster 退役进入 MS-02，计划内退役的其余管理员迁出路径（`ListShardWorkspaces`、不可取消的管理员归档、停止后归档、`FAILED` 归档、`PurgeShardDeletedWorkspaces`，用户裁决 2）同批进入 MS-02（PR-056）；MS-01 退出条件补 AC-IAM-019、AC-OBS-011 与 FS-055/056，MS-02 补 AC-RT-029 与 FS-057，MS-03 补 AC-WS-030；OQ-064、OQ-065 decided，AC-IAM-016 (1) 与 AC-IAM-018 (1) 按用户裁决的默认值改写，不再依赖未决 OQ（PR-058 (1)）。**0.3.9 变更**：用户 2026-10-18 裁决删除排空归档——FR-WS-023 删除，MS-03 改为包含 `ArchiveShardWorkspaces` 与 FR-RT-015 的"排空 → 显式归档 → 退役"；MS-02 包含立即归档、取消待定归档与 `RetryArchive`（FR-WS-006）；MS-01 退出条件补 AC-IAM-018、AC-WS-028 与含 class 键白名单的 AC-ADM-002，摘要补 UC-028~030（PR-049）；OQ-063 decided，移出 MS-01 依赖表。**0.3.0 变更**：依 OQ 批注裁决调整范围——无匿名访问（FR-NET-004）、`default` Shard、孤儿卷 GC、本地审计文件、工作空间按 ID 寻址进入 MS-01；IdP 单向同步、多 Shard、排队的 stop、孤儿卷删除前保存进入 MS-02；OpenShift 移出 MS-01/MS-02（远期，P3）。**0.3.3 变更**：依 ADR-0017（Q3：现在定数据模型、MS-03 实现）——MS-01 落地 `roles`/`role_bindings` 最终 schema、权限目录与全部 RPC 注解、并集判定、基础/平台角色的授予上界、`UpdateUser` 与最后一个平台管理员守卫；附加角色、自定义角色、预定义职能角色、平台职能委派与 IdP 附加/平台角色映射进入 MS-03。**0.3.4 变更**（ADR-0018）：MS-01 起数据模型、协议与凭据以 Shard 为键（`shard_leases` + epoch、所有权标签与删除前置条件、Shard namespace 内按 Team 标签隔离）；备用 Agent 与本地选主进入 MS-02；**多 Shard（多个 Gateway + 多组 Agent）由 MS-02 移至 MS-03**（因驱动为规模，OQ-042；默认值见 OQ-045，可由用户拉回 MS-02），连同 Shard 排空/强制退役与 NFR-SCA-006 规模验证。**0.3.6 变更**（用户 2026-10-15 裁决）：Gateway 整体重审与 Supervisor 身份复核继续推迟、不设最晚决策点，MS-00 的 ADR 门禁豁免"待重审"的 ADR；MS-01 中依赖未决 OQ 默认值的 AC 与任务逐一标注（§MS-01 依赖表），并登记"按默认值实现、重审后可能返工"的风险（PR-019）；Cluster 强制退役（FR-RT-016）、平台侧运维子命令审计（FR-ADM-008）、信任锚权限的静态检查、租约与 epoch 演练进入 MS-01，Cluster 排空归档进入 MS-02（PR-018）；P0 NFR 的验收归入 MS-01（PR-023）。**0.3.7 变更**（用户 2026-10-16 裁决）：基本邮件通知（FR-OBS-010）进入 MS-01，邮件扩展（模板、订阅偏好）不在范围内（PR-029）；NFR-OPS-001 的 Helm + 单二进制部分与 NFR-AVL-006 的卷持久性部分各有 MS-01 AC（PR-033）；工作空间之间的浏览器隔离（FR-NET-013）的机制与里程碑随 Gateway 重审确定（REL-040）；MS-01 退出门禁按用户裁决"现在还是设计阶段"本轮不修改，与"推迟至重审"的 HIGH 的关系在 MS-01 开工前复核（PR-030，见风险栏）。**0.3.8 变更**（用户 2026-10-17 裁决）：删除 `dedicated-cluster`，MS-02 的 AC-NFR-ISO-003 改为验证 Cluster–Team 绑定的调度范围；控制台与工作空间入口不重叠（AC-NET-014、FS-052，REL-049）、`providerHints` 白名单（AC-RT-028）进入 MS-01 退出条件；邮件通知只发内置事件，含账号关联与停用通知（PR-037/038）；待定归档的固定与取消（AC-WS-027）进入 MS-02；MS-01 交付 team 端口而工作空间之间的浏览器隔离尚未设计，其告知与控制登记为 OQ-062（不预设默认，PR-041）；local 账号的邮箱验证语义按 OQ-063 的默认值实现。

## 总览

```mermaid
flowchart LR
  MS00[MS-00 Foundation<br/>工程基线] --> MS01[MS-01 MVP<br/>核心生命周期] --> MS02[MS-02 Beta<br/>企业试点] --> MS03[MS-03 GA<br/>生产就绪]
  MS01 -.dogfood 反馈.-> MS02
  MS02 -.试点反馈 / 阈值校准.-> MS03
```

| 里程碑 | 完成度量 | 进入条件 | 退出条件摘要 |
|---|---|---|---|
| MS-00 | 基线 AC 全部通过 | 评审无 BLOCKER | 空壳可部署、横切机制就位、除"待重审"外的 ADR accepted |
| MS-01 | MS-01 列 AC 全部通过 + P0 FS 通过 | MS-00 退出 | 单集群端到端可用（UC-005/006/007/009/010；平台与 Team 管理员的前置旅程 UC-028/029/030，0.3.9，PR-049） |
| MS-02 | MS-02 列 AC 全部通过 + FS-034~045 故障注入通过 | MS-01 退出 + dogfood 2 周 | 多集群、**多 Shard（含多 Shard 的排空、退役与强制退役，0.6.3，OQ-045 decided）**、Shard 内主备 Agent、快照归档、Team 树、IdP 单向同步、审计导出、外部插件 |
| MS-03 | MS-03 列 AC 全部通过 + 渗透测试 | MS-02 退出 + ≥ 2 试点反馈闭环 | 规模/HA 验证（含多 Shard 的规模验证 NFR-SCA-006）、SDK 1.0、气隙（0.6.2/0.6.3：多 Shard 的功能在 MS-02，OQ-045） |

## MS-00 Foundation（工程基线）

| 项 | 内容 |
|---|---|
| 目标 | 可编译、可测试、可部署的"空壳"，所有横切机制就位，使后续任务可由代理独立并行实施 |
| 范围 | 仓库结构；Connect/gRPC 服务骨架（ADR-0008）；PostgreSQL 迁移框架与 outbox（ADR-0004）；`internal/core/db` 中的 Repository 基类、`TenantScope`/`SubtreeScope`、幂等键中间件与导入环/层次检查（ADR-0003/0010/0020）；平台侧运维子命令骨架与 L0 审计（FR-ADM-008）；插件框架核心（`Point[S, T]`、组装层显式注册、proto 生成的装饰器与直连适配器）+ depguard/`gochecknoinits`（ADR-0007, ADR-0015, INV-PLG-001/002）；审计中间件 + 本地审计文件库（ADR-0014）+ 指标/日志/trace 库；KeyProvider `file` + 信封加密；配置加载与 JSON Schema（FR-ADM-001）；CI；Helm Chart 骨架；`all-in-one` 子命令；**集成测试框架骨架（kind + mock IdP/SCM）**，使每个后续任务都有可独立运行的验收测试载体 |
| 任务 | T-BASE-01 ~ T-BASE-10（见 implementation-plan.md） |
| 退出条件 | `make dev-up` 启动空壳并通过 `/readyz`；AC-ADM-001、AC-ADM-008（骨架部分）、AC-PLG-002、AC-PLG-007 的 MS-00 部分（内置插件；0.7.2 拆分，已通过）、AC-OBS-002/003/007 通过；**ADR-0001~0036 中未被整体取代者均评审通过（proposed → accepted）**（0.6.6：所有者 2026-10-18 已批准全部未被整体取代的 ADR，此项已满足）（0.6.3：ADR-0035/0036 加入，ADR-0034 决策 2 已被 ADR-0035 取代；0.6.1：ADR-0031/0033 加入、ADR-0032 撤回不参与，ADR-0005/0011/0018/0026/0029 的隧道部分与 ADR-0030 决策 3 (c) 已被取代；0.6.0：ADR-0028~0030 加入；ADR-0022 决策 4~7 与 ADR-0024 决策 3 已被取代，评审其余部分；0.5.0：Gateway 整体重审与 Supervisor 身份复核已由 ADR-0026/0024 完成，ADR-0005、ADR-0011 与 ADR-0018 §11/§14 的"待重审"豁免撤销；ADR-0016 已整体 superseded by ADR-0024，不参与门禁；ADR-0022~0027 中依赖未决 OQ 的条款按 MS-01 依赖表的默认值评审） |
| 风险 | Connect 与 SSE 桥接的工程细节；ADR-0020 的回调接口接线使组装层变复杂 |

## MS-01 MVP（内部可用）

| 项 | 内容 |
|---|---|
| 目标 | 单集群、多 Team（扁平使用，树结构仅落库）、OIDC + local 登录、从 GitHub/GitLab 仓库创建工作空间并在浏览器 IDE/SSH 中使用；可停止/自动休眠/恢复/删除 |
| 包含 FR（P0） | IAM-001~008, 011~013（oidc/local）, **015（邮箱的已验证状态，0.3.9）**；TEN-001~008, 010, 012，**TEN-020（权限目录与 RPC 注解、platform-admin/auditor；`roles`/`role_bindings` 最终 schema 与并集判定，ADR-0017）、TEN-021 的授予上界（基础角色与平台角色）**，**TEN-013 的 schema 部分**（`parent_team_id`/`path`/`depth` 列与 Authorizer 的祖先遍历，深度 0 退化）；WS-001~004, 007~012, 015, 017~020，**WS-024 (1)(3)(4)（来源不可变、Team/Project 设置在下次启动时生效，0.3.9）与 (2) 中模板引用、模板参数、class、SSH host key 的修改（0.6.0，所有者裁决 8：启动因模板被拒时的自助出口不依赖 MS-03）**，**WS-025 的 P0 部分（模板、语义化版本与引用、不降级、撤回需修复版本、组合校验与发布影响确认，0.5.0/0.6.0）**，**WS-021（UNREACHABLE 时拒绝 stop）, WS-022（按 ID 寻址、name 可重名）**；RT-001~008, 012（单集群），**RT-013 的 P0 部分（按 Shard 注册、凭据与 `shard_leases`/epoch，单 Agent）、RT-014（`default` Shard 的作用域、所有权标签、按 Shard 对账与删除规则、单 namespace 内按 Team 隔离）**；NET-001, 003, **004（无匿名访问）**, **013（subdomain 模式的工作空间之间浏览器隔离，0.6.4 提前，OQ-062）**, 005（0.5.0：SSH over WebSocket）, 007, 008（0.6.1：Gateway 与 Shard 同集群直连，tunnel 模式删除）, 010，**011（每 Cluster 一个 `default` Shard；0.6.3：Gateway 经本 Shard Agent 中继，ADR-0035）**（0.6.3：012 运维访问日志降为 P2、默认关闭，移到 MS-03，OQ-035），**014（只经 80/443）、015（全部：新连接撤销、Supervisor 中的会话守卫、最长连接时长 24 h + 抖动、失联与重启行为；0.6.0 起会话守卫随 Supervisor 入口进入 MS-01）**；**RT-006 的工作空间入口（Supervisor 代理，0.6.0，ADR-0029）与 Shard CA/mTLS（ADR-0028）；Agent 的 `GatewayService` 中继、撤销推送、`issuer` 容器与 Shard CA 保护（0.6.3，ADR-0035）**；STO-001，**STO-008（孤儿卷登记/分类/宽限/删除，不含删除前保存；0.5.0 按 ADR-0027 只依据墓碑记录）**；SCM-001~004；OBS-001（L0 本地审计文件/database/stdout）, 002, 003, 007, 008(ide)，**OBS-009、OBS-010（基本邮件通知，0.3.7）**；PLG-001, 002, 004；ADM-001~006（ADM-006 含 `UpdateUser` 与注销唯一 owner 的守卫，由 platform-admin 执行）、**ADM-007 的 P0 部分（自动迁移与 `migrate` 子命令）、ADM-008（平台侧运维子命令审计）**、**ADM-009 的 P0 部分（0.6.0 改写：数据库身份检测、世代变更、按范围暂停删除与 `deletion_not_before`、对账前拒绝新建/启动/恢复（0.6.3，ADR-0036）、`admin recovery begin/report/hold/release` 与管理员的 `revoke-sessions`（0.6.1 起世代变更不自动写全局撤销）；没有放行步骤，PR-063）**；**RT-016（Cluster 强制退役，0.3.6）** |
| 包含 NFR | SCA-001 的 P0 部分（多副本可运行）、AVL-002/003/005/006/007、SEC-001~005/008/009/010/**011**、ISO-001/002、PERF-001/002、OBS-001/002/003、**OPS-001（Helm + 单二进制，0.3.7 补入，PR-033）**/002/003/006、PORT-001/004（标准 K8s）/005（0.3.6：P0 NFR 全部归入 MS-01，PR-023） |
| 依赖顺序 | 见 implementation-plan.md §3 关键路径：`T-BASE → T-RT-03 → T-WS-04 → 首个端到端（UC-005）`，与 `T-RT-04 → T-RT-05` 并行；0.7.1：T-BASE-14（会话超时、tracing 端点、审计卷）在 MS-01 早期完成，T-NET-01 与 T-RT-01 开始前确认 OQ-087~089（0.7.2 已 decided）；0.7.2：T-BASE-15a（OQ-098）与 15c（OQ-100）在 T-RT-03 之前、15b（OQ-099）在第一个携带机密的写 RPC 之前，T-BASE-13a 的世代变更按 OQ-096（0.7.3：OQ-096~101 均已 decided） |
| 退出条件 | 全部 MS-01 列 AC 通过（含 P0 NFR 的 AC）；FS 覆盖矩阵 P0 必测项通过（FS-001, 003~008, 012~014, 018, 021, **022**, 028, 030, 041, 042, 043, **047, 051（世代变更、epoch、删除暂停与对账前拒绝启动部分）, 052（0.3.8）, 055, 056（0.4.0）, 058, 059, 060, 061, 062, 063（0.5.0）, 065（0.6.0）, 067, 068（0.6.3）**）；AC-RT-015（fake Provider）/016/019/**020/024/027**、AC-INV-RT-002（epoch 与所有权部分）、**AC-TEN-023（MS-01 部分）/024（MS-01 部分）、AC-WS-024/025/026、AC-IAM-021（0.7.0，取代已删除的 AC-IAM-016）、AC-ADM-008/009、AC-OBS-010、AC-NFR-AVL-006、AC-NFR-OPS-001（MS-01 部分）、AC-NET-014、**AC-IAM-019、AC-OBS-011（0.4.0）**、AC-RT-028（0.3.8）、AC-IAM-018、AC-WS-028（MS-01 部分）、AC-ADM-002（含 class 键白名单，0.3.9）**、**AC-WS-031、AC-WS-032（全部，0.6.0）、AC-WS-033 与 AC-WS-015 的 MS-01 部分、AC-WS-034（0.6.0）、AC-RT-013、AC-RT-030/031（MS-01 部分）/032/033（0.6.3）、AC-NET-008（0.6.1）、AC-NET-015、AC-NET-016（全部，0.6.0）、AC-NET-017、AC-NET-018、AC-NET-019（0.6.0）、AC-STO-009、AC-STO-010 (1)~(3)、AC-ADM-010（0.5.0/0.6.0；0.7.2 的 (8)~(10) 随 OQ-096）**、**AC-PLG-007 的 MS-01 部分、AC-TEN-025、AC-ADM-013、AC-OBS-012、AC-OBS-013（0.7.2；0.7.2 标 proposed 的断言于 0.7.3 随 OQ-096~100 decided）** 通过；追溯矩阵无 P0 孤儿；评审无未关闭 BLOCKER/HIGH；一个真实团队（dogfood）连续使用 2 周 |
| 不包含 | 快照/归档、多集群、多 Shard（MS-02，0.6.2；MS-01 按多 Shard 设计数据模型、协议、调度与每 Shard 的 Gateway/CA，只部署 `default` Shard）、运维访问日志（P2，MS-03）、备用 Agent 与本地选主（MS-02）、LDAP/SAML、IdP 目录同步、外部进程插件、路径路由、JetBrains、Team 树的用户可见 API、撤销回灌与收养并重建（MS-02；MS-01 中"恢复点之后创建的工作空间"的数据交还为已知限制，按 runbook 导出）、特权镜像变体（OQ-070）、OpenShift（远期，OQ-023）。（"公开端口"已被 C-016 取消，不再是任何里程碑的范围） |
| 风险 | **0.6.3/0.6.4 的修订已经三位审查者复审（2026-10-18，`reviews/2026-10-18-*-v0.6.4.md`，均为 CONDITIONAL、无 BLOCKER），0.6.5 处置了其中的 HIGH（PR-080、ARCH-108/109、REL-102）；所有者 2026-10-18 决定不再定向复核、转入执行（0.6.6，全部 ADR accepted、各层 Stable）**；Agent leader 成为 Gateway 控制链路的单点（切换 ≤ 20 s 期间新的 PAT 换取失败，FS-067）；Agent Pod 分为两个容器增加部署复杂度；**0.6.0 与 0.6.1 的修订**：ADR-0031（删除 tunnel 模式）与 ADR-0033（世代变更不自动作废会话）也是新的设计；Shard CA 与 mTLS（ADR-0028）、Supervisor 入口代理（ADR-0029）与数据库世代（ADR-0030）是新的核心路径设计，复审意见可能导致返工；按未决 OQ 的默认值实现（MS-01 依赖表）；新依赖（Envoy 镜像、go-control-plane、supervisor 镜像中的 git）已获所有者批准（裁决 6，implementation-plan §6.1），git 的许可证扫描待核实；**Supervisor 成为每个工作空间入口的单点**（sidecar 崩溃即入口中断，FS-062）与额外一跳的开销（AC-NFR-PERF-004 在 MS-02）；工作负载证书依赖 Agent 可用（FS-065）；会话守卫随 MS-01 交付使 MS-01 范围增大（0.6.0，替代 0.5.0 的"MS-01 已建立连接最长 8 h 不可撤销"，PR-065）；主容器以 root 入口运行（PSS baseline，OQ-071）；Gateway 自研的协议边角；K8s 隔离与不同发行版（托管 K8s / k3s）的 PSS 差异；冷启动性能；本地审计文件磁盘写满导致 Gateway fail-closed（FS-030）；孤儿卷误删（FS-012）；共享 Shard namespace 下的跨 Team 引用缺陷（FS-043，弱隔离由用户接受，OQ-043）；工作空间之间的浏览器隔离（FR-NET-013 的 subdomain 模式，ADR-0026 决策 6）随 team 端口在 MS-01 交付（0.6.4，OQ-062 decided，所有者 2026-10-18："subdomain模式提前到MS-01"），MS-01 只有 subdomain 模式，path 模式在 MS-02 作为已知限制交付；Gateway 的 Fetch Metadata/`Origin` 检查若误拒真实 IDE 的请求会阻塞 MS-01（以 AC-NET-013 与 T-NET-04 的真实 IDE 回归覆盖）；**MS-01 退出门禁中的"评审无未关闭 BLOCKER/HIGH"与"推迟至重审、不设截止点"的 HIGH（ARCH-019/021、REL-019/023）的关系本轮不处理：用户 2026-10-16 裁决"现在还是设计阶段"，门禁不改、不加豁免，在 MS-01 开工前复核（PR-030）** |

### MS-01 中依赖 OQ 的 AC 与任务（0.3.6，PR-019；0.6.3 改写）

0.6.3：表中 OQ 均已裁决（0.6.4：OQ-083 亦已裁决），"规则"列为已定规则而不再是默认假设；实施代理在任务卡中引用对应 OQ 与 ADR。仍为 open 的 OQ 按其默认假设实现与验收，裁决改变默认值时相应 AC 与任务随之修订。

| OQ（状态） | MS-01 采用的规则 | 依赖它的 MS-01 AC | 依赖它的 MS-01 任务 |
|---|---|---|---|
| OQ-033（decided，ADR-0029） | Gateway → Supervisor 入口以 Shard CA 确认实例身份；0.6.3 起为 mTLS（ADR-0035） | AC-NFR-SEC-001、AC-NET-019 | T-NET-04、T-RT-06 |
| OQ-034（decided） | 认证插件不落盘路由，控制面或 Agent 不可用期间重启的副本不就绪；Gateway 经本 Shard Agent leader 中继（ADR-0035） | AC-NET-010、AC-NET-017 (5)(9) | T-NET-01/02/06、T-RT-17 |
| OQ-035（decided） | 运维访问日志 P2、默认关闭（MS-03） | —（AC-NET-012 为 MS-03） | — |
| OQ-040（decided；0.6.3 规则，PR-075） | `primaryEmail` 可改为任意邮箱；已验证与否按 FR-IAM-015 派生；修改不改变 Identity 的邮箱 | AC-ADM-006 | T-IAM-08 |
| OQ-044（decided，0.6.3 所有者裁决） | Agent 只有 Shard namespace 内的 Role，无任何集群级权限（只读 nodes 删除），`agent`/`issuer` 两个容器（ADR-0035 决策 6） | AC-RT-019、AC-NFR-SEC-011 | T-RT-09、T-RT-18 |
| OQ-046（decided） | Agent 与工作空间同处 Shard namespace；0.6.3 起 Gateway 也部署在 Shard namespace | AC-NFR-SEC-010、AC-RT-027 | T-RT-09 |
| OQ-047（decided） | 每 Shard 一个逻辑 Gateway（Envoy + 认证插件） | AC-NET-011（default 部分） | T-NET-10/15 |
| OQ-048（decided，0.6.2） | 术语 `AgentUnreachable`、`AGENT_UNAVAILABLE`、`ShardLost`/`ClusterLost` 等；0.6.3 新增 `WorkloadCAMissing`、`SESSION_SUPERSEDED`、`NOT_LEADER` | AC-WS-021、AC-RT-012、AC-RT-020 | T-RT-01、T-WS-02b |
| OQ-061（decided） | 应急运维子命令保持 fail-closed | AC-ADM-008、AC-ADM-010 (2) | T-BASE-11/13 |
| OQ-062（decided，0.6.4） | subdomain 模式的工作空间之间浏览器隔离在 MS-01 交付；path 模式为 MS-02 的已知限制 | AC-NET-013 | T-NET-03 |
| OQ-067（decided，0.6.3，ADR-0036） | 世代变更不拒绝登录、不作废会话；Shard 对账完成前拒绝该 Shard 上的新建、启动与恢复（`UNAVAILABLE/SHARD_RECONCILING`），对账包含无记录实例的处置 | AC-ADM-010 (3)(4) | T-BASE-13、T-RT-03 |
| OQ-068（decided） | 英文标识统一为 WorkspaceTemplate（改名清单见 ADR-0025 补充 0.6.3） | AC-WS-031/032 | T-WS-18 |
| OQ-069（decided） | 只写 slug 为 LATEST（原样保存、可跨主版本、主版本升级有显著预告）；工作空间不降级 | AC-WS-032 (2)(6)、AC-WS-034 (1)(2) | T-WS-18b |
| OQ-070（decided） | 特权镜像变体当前不支持 | AC-RT-030 | T-QA-05、T-WS-18a |
| OQ-071（decided） | 主容器 PSS `baseline`；user namespace `auto` | AC-RT-002、AC-NFR-SEC-004 | T-RT-05c |
| OQ-072（decided） | 最长连接时长 24 h + `[0, +10%]` 抖动；会话守卫随 MS-01 | AC-NET-016 | T-NET-06/16、T-RT-06 |
| OQ-073（decided，0.6.3） | path 模式保留，无工作空间之间的浏览器隔离，无确认门槛（MS-02 的范围） | —（AC-NET-002 为 MS-02） | — |
| OQ-074（decided） | 无 DB 记录的卷与快照对象进入孤儿队列，一律不自动删除 | AC-STO-008/009/010 | T-STO-05/06 |
| OQ-075（decided） | 会话守卫在 Supervisor；0.6.3 起撤销由 Agent leader 推送 | AC-NET-016 | T-NET-16、T-RT-17 |
| OQ-076（decided） | SSH 只接受 owner 的公钥 | AC-NET-005 | T-NET-05 |
| OQ-077（decided） | 不提供 Team 级模板 | AC-WS-031 | T-WS-18 |
| OQ-078（closed） | 派生镜像可通过发布闸门，但不在支持承诺内 | AC-RT-030、AC-WS-032 (1) | T-WS-18a、T-QA-05 |
| OQ-080（closed） | C12 不作为前提；NetworkPolicy 与生效自检为屏障，节点来源为残余风险 | AC-NET-019 (4) | T-RT-05c |
| OQ-081（decided） | 不另设机制，管理员届时决定是否 `revoke-sessions`/`--revoke-all-pats` | AC-ADM-011 | T-BASE-13 |
| OQ-083（decided，0.6.4） | 不提供邮箱验证流程（OIDC 等身份源即为验证，未来可能提供）；`primaryEmail` 改为未验证邮箱的用户邮件通知不可达 | AC-ADM-006 | T-IAM-08 |
| OQ-087（decided，0.7.2） | gateway 与 runtime 的协议帧、`RuntimeProvider` 的 `extension_point`（`default_timeout` 10 s）、`ExecSnapshot`/`RestoreVolume` 30 min、`Exec` 1 h、`TailLogs` 的 `keepalive_interval` 15 s 按 interfaces 的定义 | AC-RT-001 | T-NET-01、T-RT-01 |
| OQ-088（decided，0.7.2，选项 B） | `ReportUpstreamHealth`、`AuthorizeWorkspaceAccess` 与事件 `gateway.upstream.unhealthy` 都已删除 | — | T-NET-01 |
| OQ-089（decided，0.7.2） | 冲突的枚举已移入使用它的消息内（取值名不变；interfaces 的 proto 块已改写） | — | T-RT-01、T-NET-01 与各模块的 proto 任务 |
| OQ-091（decided，0.7.2） | 按方法覆盖插件截止时间的键为 `plugins[].methodTimeouts` | AC-PLG-007 | T-PLG-05 |
| OQ-092（decided，0.7.2） | `migrate status` 不报告"预计的最长单事务" | — | T-BASE-11 |
| OQ-093（decided，0.7.2） | 幂等中间件位于 `internal/apiserver`，表与存储在 db | — | T-BASE-08 |
| OQ-094（decided，0.7.2） | 迁移连接走直连 `directDsn`（由 `listenDsn` 改名），为空时用 `dsn` | — | T-BASE-14a |
| OQ-095（decided，0.7.2） | 错误码按 ADR-0008 补充 0.7.1 第 7 条的归类（上限类取 `FAILED_PRECONDITION` 等） | 断言错误码的 MS-01 AC | 全部 API 任务 |
| OQ-096（decided，0.7.3，所有者 2026-10-31 批准） | 世代变更以 `SHARE` 锁等待在途写事务；世代号取 `GREATEST(+1, 数据库时钟毫秒数)`；外部位置超前只回退全量（ADR-0030 补充 0.7.2）；附加条件：AC-ADM-010 (8) 须在支持的每个 PostgreSQL 大版本上通过，否则按退路实现（写入前单独执行 `LOCK TABLE … IN ROW EXCLUSIVE MODE`，ADR-0030 补充 0.7.3） | AC-ADM-010 (8)~(10) | T-BASE-13a |
| OQ-097（decided，0.7.3，所有者 2026-10-31 批准） | 审计积压按 dispatcher 游标之后的积压（`category` 标签与 `…_consumer_lag_seconds`）告警，另设清理停滞告警；保留下限是近似值 | AC-OBS-012 | T-BASE-14d、T-OBS-07 |
| OQ-098（decided，0.7.3，所有者 2026-10-31 批准） | 服务身份的 subject 作用域以字段注解 `(idekube.subject)` 声明，中间件检查（ADR-0017 补充 0.7.2）；解析器对一条消息中同一种类的全部值批量查询，每条消息每个种类一次查询（ADR-0017 补充 0.7.3）；T-BASE-15a 实现之前沿用运行时兜底 | AC-TEN-025 (5)~(7) | T-BASE-15a、T-RT-03、T-NET-01 |
| OQ-099（decided，0.7.3，所有者 2026-10-31 批准） | 幂等指纹 `<密钥 ID> ‖ HMAC-SHA256`，含机密字段，指纹密钥由 KEK 包装（ADR-0008 补充 0.7.2） | AC-ADM-013 (4)~(6) | T-BASE-15b、T-IAM-04、T-IAM-08 |
| OQ-100（decided，0.7.3，所有者 2026-10-31 批准） | 流式方法以 `(idekube.stream)` 声明 `AUDITED_READ` 或 `PER_MESSAGE`（ADR-0039 accepted，名称照用）；INV-OBS-001 按写单元理解；T-BASE-15c 实现之前 `RuntimeAgentService.Connect` 与审计导出无法注册 | AC-OBS-013 | T-BASE-15c、T-RT-03、T-OBS-03 |
| OQ-101（decided，0.7.3，所有者 2026-10-31 批准） | 权限自检为 `idekube-agent preflight`（安装者的 kubeconfig），NetworkPolicy 探测 Pod 用 `idekube-agent netprobe`（ADR-0019 补充 0.7.2）；T-OPS-03 为 `idekube-agent` 发布 linux/darwin（amd64/arm64）二进制，此前安装文档写明以 `docker run` 挂载 kubeconfig 运行及 `exec` 认证插件的限制（ADR-0019 补充 0.7.3） | AC-RT-019、AC-NFR-SEC-011 | T-RT-09、T-OPS-01、T-OPS-03 |
| OQ-102（decided，0.7.3，所有者 2026-10-31 批准） | 接受多报，不设计额外机制：调用方超时之后才 fsync 完成的行、进程崩溃后未 fsync 却可读的行可能把被拒绝或未发生的访问补传为已发生的访问，作为残余风险写入运维手册与风险登记（ADR-0014 补充 0.7.3） | AC-OBS-009（gateway 部分） | T-NET-12、T-OPS-01 |

## MS-02 Beta（企业试点）

| 项 | 内容 |
|---|---|
| 目标 | 企业试点可用：多集群、**多 Shard（每个 Shard 一个 namespace、一组主备 Agent、一个 Gateway 与一个工作负载 CA；含多 Shard 的排空、退役与强制退役，0.6.3，OQ-045 decided）**、**Shard 内主备 Agent（本地选主，备用可关闭）**、快照与归档、**Team 嵌套（继承/配额分层/级联）**、完整 RBAC/配额、**IdP 单向同步（组映射 + 目录同步）**、审计导出、LDAP/SAML/GitHub OAuth、外部插件、Docker Provider、本地一键体验 |
| 包含 FR（P1） | IAM-001（ldap/saml/github/gitlab）, **009（单向组映射，含移除安全阀）, 014（目录同步，含自动解封）**, **016（跨 realm 迁移，0.7.0，ADR-0037）**；TEN-006（除 `allowBackgroundActivity` 外的全部字段；该字段随 FR-WS-026 属 MS-03，0.6.5，PR-081）, 008（全部）, 011，**TEN-013（API）, 014, 015, 017, 018, 019**；WS-005, 006, 014, 016，**021（UNREACHABLE 时排队 stop）**；RT-003/004（多集群）, 009（0.3.9：Cluster 排空只表示不再放置，显式归档后退役）, 011，**RT-015 的 P1 部分与 WS-006 的 `ArchiveShardWorkspaces`（0.4.0，DQ-24：管理员迁出路径与 Shard 级 `uncordon`，随 Cluster 退役对 `default` Shard 生效）**，**RT-013 的 P1 部分（备用 Agent 与本地选主、多 Shard）**，**RT-015 的多 Shard 部分（排空、退役与强制退役，0.6.3）**，**NET-011 的多 Shard 部分（0.6.3）**；**WS-027（实例历史保留，0.6.3）**；NET-002, 006, 009（0.6.1 删除 008 的 tunnel 部分，ADR-0031）；STO-002~007，**008（删除前保存）、009（恢复后的存储对账与收养，0.5.0）**；**ADM-009 的 P1 部分（撤销回灌，0.6.0 改写；0.6.1 删除 `expect-switchover`）**；**STO-009 的收养并重建（0.6.0）**；SCM-005, 006；OBS-001(webhook/s3), 004, 005, 006；PLG-003, 005, 006；ADM-004（管理员区全量）, 007（N-1 滚动升级）；NET-013 的 path 模式部分（已知限制：不提供隔离；0.6.4 起 subdomain 模式部分在 MS-01） |
| 包含 NFR | SCA-001（吞吐线性度 PT）/003/004、AVL-001/004/**008**（含 Agent 切换对 Gateway 中继的影响，0.6.3）、SEC-006/007、OBS-004/**005**、ISO-003/004、PERF-003~006、OPS-001(compose)/004/005/007、PORT-002(文档)/003 |
| 退出条件 | MS-02 列 AC 通过（含 AC-TEN-013~015/017~019、AC-INV-TEN-002）；AC-NFR-OPS-006（100 次随机 kill）通过；性能 AC 达标或阈值经用户重新确认；≥ 2 个外部试点团队反馈闭环；补齐追溯矩阵 §7 中标记 MS-02 的缺口；AC-RT-014、**AC-RT-021/022/023/025/026**、**AC-RT-029、AC-WS-029（全部，0.4.0）**、AC-NFR-AVL-008、AC-NFR-ISO-003、AC-INV-RT-002（本地选主部分）、AC-IAM-009/014/**017**、**AC-IAM-022（跨 realm 迁移，0.7.0）**、AC-WS-021（排队）、AC-STO-008（删除前保存）、**AC-NFR-OPS-004/005**（备份恢复与版本兼容演练）通过；FS-002/035/039、**FS-034~045（开启多 Shard 的前提，0.6.3）**、**FS-046/048/049/050**、**FS-057（0.4.0）**、**FS-069（0.7.0）** 故障注入通过；**AC-NET-011（多 Shard）、AC-RT-015/017（真实多 Shard）、AC-RT-018（0.6.3，OQ-045）、AC-WS-036、AC-NET-016 (7) 的规模部分、AC-ADM-011、AC-STO-010 (4)(5)、AC-WS-015 (3)、AC-WS-033 (4)、AC-RT-031 (6) 与辅助实例部分、AC-NET-017 (6)~(8)、AC-NFR-PERF-004（含 Supervisor 一跳）（0.5.0/0.6.0）**、**AC-PLG-007 的 MS-02 部分（外部 fake Provider，0.7.2）** 通过 |
| 不包含 | OpenShift（远期，P3，OQ-023） |
| 风险 | **批量 RPC 的中间件模式待裁决（0.7.1）**：`ArchiveShardWorkspaces`、`RetryArchive`、`PurgeShardDeletedWorkspaces`（T-WS-13、T-WS-16）依赖 ADR-0038（proposed，OQ-090），裁决前不实现；**多 Shard 前移（0.6.3，OQ-045）**：每个 Shard 一套 Gateway 的通配 DNS 与证书运维（OQ-047 已接受）、每个 Shard 一个工作负载 CA 与 `issuer`、FS-034~045 的故障注入量大；依赖顺序：多 Shard 的绑定与调度（T-RT-13）→ Gateway 按 Shard 部署与中继（T-NET-11、T-RT-17）→ 排空/退役（T-RT-15）→ FS-034~045；AC-NET-013 的机制已定（ADR-0026 决策 6），path 模式为已知限制（OQ-073）；Supervisor 身份复核（OQ-055）若改变 Agent 部署形态，AC-RT-022 需重做；SAML 实现复杂度；归档/恢复的数据一致性；配额预留的根行锁热点（观察 `idekube_tenancy_quota_reservation_lock_wait_seconds`）；IdP 目录同步误停用（FS-029，安全阀 `maxDeprovisionRatio`）；主备切换时 Supervisor 集中重连（FS-038，0.6.0 起不读取任何每实例 Secret） |

## MS-03 GA（生产就绪）

| 项 | 内容 |
|---|---|
| 目标 | 可对外宣称生产可用：规模验证（C-015 上限，含多 Shard 的规模验证 NFR-SCA-006）、HA 验证、安全审计、文档与 SDK 稳定、气隙安装（0.6.3：多 Shard 的功能移到 MS-02） |
| 包含 FR（P2） | IAM-010；TEN-009，**TEN-016（Team 移动）、TEN-021（附加角色、平台职能委派、目标规则、来源解释）、TEN-022（预定义职能角色）**，**IAM-009 的附加/平台角色映射、ADM-006 的委派部分（ADR-0017）**；WS-013（0.4.0：所有权转移的发送与接收），**WS-024 (2) 中 `envOverrides` 的修改（0.6.0：模板、参数、class、host key 提前到 MS-01，IDE 与一次性 home 重新初始化在 MS-02）**（0.4.0：WS-006 的 `ArchiveShardWorkspaces` 提前到 MS-02，DQ-24）；RT-010（0.6.3：RT-013/015 与 NET-011 的多 Shard 部分移到 MS-02）；**NET-012（运维访问日志，P2、默认关闭，OQ-035）**；**WS-026（后台活动能力，P2；0.6.4：Team 配额项 `allowBackgroundActivity`，OQ-084 decided）**；SCM bitbucket；PLG authz.hook（0.3.7：原 OBS-008(email) 的基本能力已作为 FR-OBS-010 进入 MS-01，模板与订阅偏好不在当前范围） |
| 包含 NFR | SCA-002（按 C-015 上限验证）/005/**006**、PORT-002（气隙验证）（0.3.6：SEC-006 归 MS-02、PORT-005 归 MS-01，PR-023） |
| 退出条件 | AC-NFR-SCA-002（5,000 并发 / 20 Cluster 模拟）；第三方渗透测试无 HIGH 以上未修复；接口 `v1` 冻结并发布兼容承诺；插件 SDK 1.0；完整运维手册（备份/恢复/升级/故障处理对应 FS 列表）；补齐追溯矩阵 §7 全部缺口（含 AC-TEN-016，0.4.0 起为发送与接收）；AC-WS-030（0.4.0）通过；AC-TEN-009/021/022、AC-IAM-015、AC-INV-TEN-004（全部）通过；AC-NFR-SCA-006、AC-NET-012、AC-WS-035、AC-TEN-023（全部）、AC-TEN-024（全部）通过（0.6.3：多 Shard 的 AC 与 FS-034~045 移到 MS-02） |
| 风险 | 规模逼近 C-015 时 PostgreSQL 写延迟（触发 ADR-0004 Revisit Trigger 仅作安全阀）；每个 Shard 一套 Gateway 的 DNS/证书运维负担在规模上限下的验证（OQ-047 已接受）；A-013（namespace 切分降低单 Agent 事件处理负载）不成立时需下调 `maxInstancesPerShard` |

## 远期（未排期，P3）

| 项 | 来源 |
|---|---|
| OpenShift（SCC）兼容：安全上下文适配、测试矩阵、文档 | 用户 2026-10-10 裁决 OQ-023："不支持，MS-02也不，这是相当远期的工作"；C-003、NFR-PORT-004 |
| 官方日志采集器集成：为本地审计文件提供 filebeat 等采集器的配置、部署与验证 | 用户 2026-10-10 对 OQ-019 的补充批注："会用 filebeat 等工具收集，算到 future work 里"（ADR-0014 补充 0.3.6） |

## 开放问题

- OQ-022：**closed (not applicable)**——用户裁决"是 Agent 开发"，实施由 AI 编码代理完成，不以人力估算组织计划；本文档已移除时长/人力内容。
- OQ-023：**已裁决（decided, 2026-10-10）**——MS-01、MS-02 均不支持 OpenShift，列为远期（P3，未排期）。
- OQ-053：**CRD 部分已裁决（decided，0.5.0）**；RPO/RTO 采用档 A（OQ-066 decided，0.6.1，所有者裁决 12），AC-NFR-OPS-004（MS-02）按 RPO ≤ 5 min、RTO ≤ 4 h 判定；同步备库 deferred，不在任何里程碑内。
- OQ-054 / OQ-055（closed）：剩余决策 OQ-072/073/075/076 均已裁决。
- OQ-062（decided，0.6.4，所有者 2026-10-18："subdomain模式提前到MS-01"）：subdomain 模式的工作空间之间浏览器隔离随 team 端口在 MS-01 交付（AC-NET-013 为 MS-01），不另设平台开关或提示。
- OQ-063：**已裁决（decided，用户 2026-10-18）**——见 FR-IAM-015；AC-OBS-010 (7) 不再依赖未决 OQ。
- OQ-064：**已裁决（decided，用户 2026-10-19）**——`emailVerifiedPolicy`（0.6.6 起为全局配置，见 FR-IAM-015 三级判定），默认显式 false 视为未验证；AC-IAM-016 (1)、AC-IAM-018 (1) 已按裁决改写，MS-01 不再依赖未决 OQ（PR-058 (1)）。
- OQ-065：**已裁决（decided，用户 2026-10-19）**——Team 移动拆为发送与接收（MS-03）。
- OQ-045（decided，0.6.2）：多 Shard 在 MS-02 交付，从 MS-01 起按多 Shard 设计；0.6.3 已把 AC-NET-011 多 Shard、AC-RT-015/017/018、FR-RT-015 的多 Shard 部分与 FS-034~045 移入 MS-02 的范围与退出条件（PR-074、ARCH-107 (5)）；规模验证（NFR-SCA-006）留在 MS-03。
- OQ-083（decided，0.6.4）：不提供邮箱验证流程（未来可能提供）。OQ-084（decided，0.6.4）：后台活动能力由 Team owner 或 platform-admin 以配额项 `allowBackgroundActivity` 设置（P2，MS-03，判定来源为 [Assumption]）。0.6.4 起 §5 无 open 或 deferred 的 OQ。
- 0.7.1：OQ-087~089、OQ-091~095 于 0.7.2 decided（所有者 2026-10-31）；OQ-090（ADR-0038）保持 open，MS-02 开工前决定。
- 0.7.2：OQ-096~102 影响 MS-01 的任务（见上方依赖表）；0.7.3 均已 decided（所有者 2026-10-31 批准），T-RT-03 不再被裁决阻塞，仍依赖 T-BASE-15a/15c 的实现。
- 0.7.3：新增 OQ-103（open，无默认值）：运维动作的提交结果未知时是否应记 FAILURE（README §5）。
