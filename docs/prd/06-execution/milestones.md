# 里程碑

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 里程碑 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../01-requirements/system-prd.md](../01-requirements/system-prd.md)（优先级定义）, [../05-verification/acceptance-criteria.md](../05-verification/acceptance-criteria.md), [../05-verification/traceability.md](../05-verification/traceability.md), [implementation-plan.md](implementation-plan.md) |

> 里程碑 ID：MS-xx。**0.2.0 变更**：依据 OQ-022 裁决（实施由 AI 编码代理完成，而非固定人数的人类团队），本文档**不含时长与人力估算**；里程碑以**任务依赖顺序、退出条件（AC/FS）与可并行轨道**定义，进度以"已通过的 AC 数 / 该里程碑 AC 总数"衡量。**0.3.0 变更**：依 OQ 批注裁决调整范围——无匿名访问（FR-NET-004）、`default` Shard、孤儿卷 GC、本地审计文件、工作空间按 ID 寻址进入 MS-01；IdP 单向同步、多 Shard、排队的 stop、孤儿卷删除前保存进入 MS-02；OpenShift 移出 MS-01/MS-02（远期，P3）。**0.3.3 变更**：依 ADR-0017（Q3：现在定数据模型、MS-03 实现）——MS-01 落地 `roles`/`role_bindings` 最终 schema、权限目录与全部 RPC 注解、并集判定、基础/平台角色的授予上界、`UpdateUser` 与最后一个平台管理员守卫；附加角色、自定义角色、预定义职能角色、平台职能委派与 IdP 附加/平台角色映射进入 MS-03。**0.3.4 变更**（ADR-0018）：MS-01 起数据模型、协议与凭据以 Shard 为键（`shard_leases` + epoch、所有权标签与删除前置条件、Shard namespace 内按 Team 标签隔离）；备用 Agent 与本地选主进入 MS-02；**多 Shard（多个 Gateway + 多组 Agent）由 MS-02 移至 MS-03**（因驱动为规模，OQ-042；默认值见 OQ-045，可由用户拉回 MS-02），连同 Shard 排空/强制退役与 NFR-SCA-006 规模验证。

## 总览

```mermaid
flowchart LR
  MS00[MS-00 Foundation<br/>工程基线] --> MS01[MS-01 MVP<br/>核心生命周期] --> MS02[MS-02 Beta<br/>企业试点] --> MS03[MS-03 GA<br/>生产就绪]
  MS01 -.dogfood 反馈.-> MS02
  MS02 -.试点反馈 / 阈值校准.-> MS03
```

| 里程碑 | 完成度量 | 进入条件 | 退出条件摘要 |
|---|---|---|---|
| MS-00 | 基线 AC 全部通过 | 评审无 BLOCKER | 空壳可部署、横切机制就位 |
| MS-01 | MS-01 列 AC 全部通过 + P0 FS 通过 | MS-00 退出 | 单集群端到端可用（UC-005/006/007/009/010） |
| MS-02 | MS-02 列 AC 全部通过 | MS-01 退出 + dogfood 2 周 | 多集群、Shard 内主备 Agent、快照归档、Team 树、IdP 单向同步、审计导出、外部插件 |
| MS-03 | MS-03 列 AC 全部通过 + 渗透测试 | MS-02 退出 + ≥ 2 试点反馈闭环 | 规模/HA 验证、多 Shard（ADR-0018）、SDK 1.0、气隙 |

## MS-00 Foundation（工程基线）

| 项 | 内容 |
|---|---|
| 目标 | 可编译、可测试、可部署的"空壳"，所有横切机制就位，使后续任务可由代理独立并行实施 |
| 范围 | 仓库结构；Connect/gRPC 服务骨架（ADR-0008）；PostgreSQL 迁移框架与 outbox（ADR-0004）；Repository 基类与 `TenantScope`/`SubtreeScope`（ADR-0003/0010）；插件框架核心（`Point[S, T]`、组装层显式注册、proto 生成的装饰器与直连适配器）+ depguard/`gochecknoinits`（ADR-0007, ADR-0015, INV-PLG-001/002）；审计中间件 + 本地审计文件库（ADR-0014）+ 指标/日志/trace 库；KeyProvider `file` + 信封加密；配置加载与 JSON Schema（FR-ADM-001）；CI；Helm Chart 骨架；`all-in-one` 子命令；**集成测试框架骨架（kind + mock IdP/SCM）**，使每个后续任务都有可独立运行的验收测试载体 |
| 任务 | T-BASE-01 ~ T-BASE-10（见 implementation-plan.md） |
| 退出条件 | `make dev-up` 启动空壳并通过 `/readyz`；AC-ADM-001、AC-PLG-002/007、AC-OBS-002/003/007 通过；ADR-0001~0018 评审通过（proposed → accepted） |
| 风险 | Connect 与 SSE 桥接的工程细节 |

## MS-01 MVP（内部可用）

| 项 | 内容 |
|---|---|
| 目标 | 单集群、多 Team（扁平使用，树结构仅落库）、OIDC + local 登录、从 GitHub/GitLab 仓库创建工作空间并在浏览器 IDE/SSH 中使用；可停止/自动休眠/恢复/删除 |
| 包含 FR（P0） | IAM-001~008, 011~013（oidc/local）；TEN-001~008, 010, 012，**TEN-020（权限目录与 RPC 注解、platform-admin/auditor；`roles`/`role_bindings` 最终 schema 与并集判定，ADR-0017）、TEN-021 的授予上界（基础角色与平台角色）**，**TEN-013 的 schema 部分**（`parent_team_id`/`path`/`depth` 列与 Authorizer 的祖先遍历，深度 0 退化）；WS-001~004, 007~012, 015, 017~020，**WS-021（UNREACHABLE 时拒绝 stop）, WS-022（按 ID 寻址、name 可重名）**；RT-001~008, 012（单集群），**RT-013 的 P0 部分（按 Shard 注册、凭据与 `shard_leases`/epoch，单 Agent）、RT-014（`default` Shard 的作用域、所有权标签、按 Shard 对账与删除规则、单 namespace 内按 Team 隔离）**；NET-001, 003, **004（无匿名访问）**, 005, 007, 008(direct), 010，**011（每 Cluster 一个 `default` Shard）, 012（运维访问日志）**；STO-001，**STO-008（孤儿卷登记/分类/宽限/删除，不含删除前保存）**；SCM-001~004；OBS-001（L0 本地审计文件/database/stdout）, 002, 003, 007, 008(ide)，**OBS-009**；PLG-001, 002, 004；ADM-001~006（ADM-006 含 `UpdateUser`，由 platform-admin 执行） |
| 包含 NFR | AVL-002/003/005/006/007、SEC-001~005/008/009/010/**011**、ISO-001/002、PERF-002、OPS-002/003/006、PORT-001/004（标准 K8s） |
| 依赖顺序 | 见 implementation-plan.md §3 关键路径：`T-BASE → T-RT-03 → T-WS-04 → 首个端到端（UC-005）`，与 `T-RT-04 → T-RT-05` 并行 |
| 退出条件 | 全部 MS-01 列 AC 通过；FS 覆盖矩阵 P0 必测项通过（FS-001, 003~008, 012~014, 018, 021, 028, 030, 041, 042, 043）；AC-RT-015（fake Provider）/016/019、AC-INV-RT-002（epoch 与所有权部分）通过；追溯矩阵无 P0 孤儿；评审无未关闭 BLOCKER/HIGH；一个真实团队（dogfood）连续使用 2 周 |
| 不包含 | 快照/归档、多集群、多 Shard（MS-03）、备用 Agent 与本地选主（MS-02）、LDAP/SAML、IdP 目录同步、外部进程插件、路径路由、JetBrains、Team 树的用户可见 API、OpenShift（远期，OQ-023）。（"公开端口"已被 C-016 取消，不再是任何里程碑的范围） |
| 风险 | Gateway 自研的协议边角；K8s 隔离与不同发行版（托管 K8s / k3s）的 PSS 差异；冷启动性能；本地审计文件磁盘写满导致 Gateway fail-closed（FS-030）；孤儿卷误删（FS-012）；共享 Shard namespace 下的跨 Team 引用缺陷（FS-043，弱隔离由用户接受，OQ-043） |

## MS-02 Beta（企业试点）

| 项 | 内容 |
|---|---|
| 目标 | 企业试点可用：多集群、**Shard 内主备 Agent（本地选主，备用可关闭）**、快照与归档、**Team 嵌套（继承/配额分层/级联）**、完整 RBAC/配额、**IdP 单向同步（组映射 + 目录同步）**、审计导出、LDAP/SAML/GitHub OAuth、外部插件、Docker Provider、本地一键体验 |
| 包含 FR（P1） | IAM-001（ldap/saml/github/gitlab）, **009（单向组映射）, 014（目录同步）**；TEN-006（全部字段）, 008（全部）, 011，**TEN-013（API）, 014, 015, 017, 018, 019**；WS-005, 006, 014, 016，**021（UNREACHABLE 时排队 stop）**；RT-003/004（多集群）, 009, 011，**RT-013 的 P1 部分（备用 Agent 与本地选主）**；NET-002, 006, 008(tunnel), 009；STO-002~007，**008（删除前保存）**；SCM-005, 006；OBS-001(webhook/s3), 004, 005, 006；PLG-003, 005, 006；ADM-004（管理员区全量）, 007 |
| 包含 NFR | SCA-001/003/004、AVL-001/004/**008**、SEC-006/007、OBS-004、ISO-003/004、PERF-001/003~006、OPS-001(compose)/004/005/007、PORT-002(文档)/003 |
| 退出条件 | MS-02 列 AC 通过（含 AC-TEN-013~015/017~019、AC-INV-TEN-002）；AC-NFR-OPS-006（100 次随机 kill）通过；性能 AC 达标或阈值经用户重新确认；≥ 2 个外部试点团队反馈闭环；补齐追溯矩阵 §7 中标记 MS-02 的缺口；AC-RT-014、AC-NFR-AVL-008、AC-NFR-ISO-003、AC-INV-RT-002（本地选主部分）、AC-IAM-009/014、AC-WS-021（排队）、AC-STO-008（删除前保存）通过；FS-002/035/039 故障注入通过 |
| 不包含 | OpenShift（远期，P3，OQ-023） |
| 风险 | SAML 实现复杂度；tunnel 模式性能；归档/恢复的数据一致性；配额预留的根行锁热点（观察 `idekube_quota_reservation_lock_wait_seconds`）；IdP 目录同步误停用（FS-029，安全阀 `maxDeprovisionRatio`）；主备切换时 Supervisor 集中重新注册（FS-038） |

## MS-03 GA（生产就绪）

| 项 | 内容 |
|---|---|
| 目标 | 可对外宣称生产可用：规模验证（C-015 上限）、HA 验证、**多 Shard（每个 Shard 一个 namespace、一组主备 Agent、一个 Gateway，ADR-0018）**、安全审计、文档与 SDK 稳定、气隙安装 |
| 包含 FR（P2） | IAM-010；TEN-009，**TEN-016（Team 移动）、TEN-021（附加角色、平台职能委派、目标规则、来源解释）、TEN-022（预定义职能角色）**，**IAM-009 的附加/平台角色映射、ADM-006 的委派部分（ADR-0017）**；WS-013，**WS-023（Shard 排空归档）**；RT-010，**RT-013 的 P2 部分（多 Shard）、RT-015（Shard 排空与强制退役）**；**NET-011（多 Shard，0.3.4 由 P1 调整，OQ-045）**；SCM bitbucket；OBS-008(email)；PLG authz.hook |
| 包含 NFR | SCA-002（按 C-015 上限验证）/005/**006**、SEC-006（签名/SBOM 门禁）、PORT-002（气隙验证）、PORT-005 |
| 退出条件 | AC-NFR-SCA-002（5,000 并发 / 20 Cluster 模拟）；第三方渗透测试无 HIGH 以上未修复；接口 `v1` 冻结并发布兼容承诺；插件 SDK 1.0；完整运维手册（备份/恢复/升级/故障处理对应 FS 列表）；补齐追溯矩阵 §7 全部缺口（含 AC-TEN-016）；AC-TEN-009/021/022、AC-IAM-015、AC-INV-TEN-004（全部）通过；AC-NET-011（多 Shard）、AC-RT-015/017（真实多 Shard）、AC-RT-018、AC-NFR-SCA-006 通过；FS-034~045 的故障注入通过（开启多 Shard 的前提） |
| 风险 | 规模逼近 C-015 时 PostgreSQL 写延迟（触发 ADR-0004 Revisit Trigger 仅作安全阀）；每个 Shard 一套 Gateway 的 DNS/证书运维负担（OQ-047，待 Gateway 整体重审）；A-013（namespace 切分降低单 Agent 事件处理负载）不成立时需下调 `maxInstancesPerShard` |

## 远期（未排期，P3）

| 项 | 来源 |
|---|---|
| OpenShift（SCC）兼容：安全上下文适配、测试矩阵、文档 | 用户 2026-10-10 裁决 OQ-023："不支持，MS-02也不，这是相当远期的工作"；C-003、NFR-PORT-004 |

## 开放问题

- OQ-022：**closed (not applicable)**——用户裁决"是 Agent 开发"，实施由 AI 编码代理完成，不以人力估算组织计划；本文档已移除时长/人力内容。
- OQ-023：**已裁决（decided, 2026-10-10）**——MS-01、MS-02 均不支持 OpenShift，列为远期（P3，未排期）。
- OQ-045：多 Shard 的交付里程碑——默认 MS-03（因驱动为规模，OQ-042）；用户可拉回 MS-02（届时 AC-NET-011 多 Shard、AC-RT-015/017/018 与 FS-034~045 随之前移）。
