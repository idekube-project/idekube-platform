# 失败场景与期望行为

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 失败场景 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../02-domain/state-machines.md](../02-domain/state-machines.md), [../02-domain/invariants.md](../02-domain/invariants.md), [../03-architecture/data-flow.md](../03-architecture/data-flow.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 格式：FS-xxx | 场景 | 触发 | 检测 | 期望行为（用户可见 / 系统内部）| 恢复 | 关联 | 验证 | 优先级。
> 严重度用于描述"若行为不符合期望"的后果等级：BLOCKER / HIGH / MEDIUM / LOW。

## A. 运行时与集群

### FS-001 Cluster / Agent 失联（网络分区）
- **触发**：Agent ↔ 控制面网络中断（防火墙、控制面重启、DNS）。
- **检测**：控制面 60 s 未收到 Agent 心跳 → Cluster `UNREACHABLE`；`idekube_agent_connected=0`。
- **期望行为**：
  - 用户：该 Cluster 上工作空间显示 condition `ClusterUnreachable`，phase 不变；`start` 返回 `CLUSTER_UNAVAILABLE`；`stop` 返回 `CLUSTER_UNAVAILABLE`（MS-01）[Assumption：MS-02 改为排队执行，OQ-020]；direct 模式 IDE 继续可用，tunnel 模式 503。
  - 系统：调度器排除该 Cluster；该 Cluster 所有计时器（无活动、deadline）暂停；Agent 本地继续中继 Supervisor 心跳并缓冲。
- **恢复**：Agent 重连（退避 ≤ 30 s）→ Resync → 差异修正 → `READY`，条件清除，计时器恢复（以恢复时刻为基准，不补扣）。
- **关联**：UC-014, FR-RT-012, NFR-AVL-003, INV-RT-001, SM-Cluster。
- **验证**：AC-RT-012（CT）。**严重度**：BLOCKER。

### FS-002 Agent 进程崩溃 / 主备切换
- **触发**：Agent OOM、节点驱逐。
- **检测**：流断开；`agent_leases` 过期。
- **期望**：备用 Agent（若部署）在租约过期后接管并 Resync；无备用时同 FS-001；进行中的命令由控制面在 Resync 后根据实际状态决定重发（幂等）。
- **恢复**：自动。**关联**：ADR-0001, FR-RT-012。**验证**：CT。**严重度**：HIGH。

### FS-003 镜像拉取失败
- **触发**：镜像不存在、凭据错误、registry 不可达。
- **检测**：K8s Pod `ErrImagePull/ImagePullBackOff` → Provider `InstanceEvent{FAILED, ImagePullFailed}`。
- **期望**：工作空间 `FAILED`，message 含镜像名与 registry 错误摘要（不含凭据）；Pod 删除；卷保留；用户可修正后重试；通知渠道发送 `workspace.failed`。
- **关联**：FR-WS-018, UC-005 5a。**验证**：AC-WS-018。**严重度**：HIGH。

### FS-004 Provisioning / Initializing 超时
- **触发**：集群无容量 Pod 长期 Pending、节点慢、仓库巨大。
- **检测**：`phase_deadline` 超过。
- **期望**：`FAILED(ProvisioningTimeout|InitTimeout)`；`DeleteInstance` 清理；审计。对 `Pending` 因容量不足的情况，message 指明 `Unschedulable` 原因。
- **关联**：NFR-AVL-007, INV-WS-008。**验证**：AC-NFR-AVL-007。**严重度**：HIGH。

### FS-005 工作空间僵尸：Supervisor 心跳丢失但实例存在
- **触发**：Supervisor 挂起、Agent 本地 gRPC 问题。
- **检测**：连续 6 次（3 min）无心跳且 Provider 报告 RUNNING。
- **期望**：condition `Unreachable`；**不**按无活动自动停止；Gateway 若上游不可达返回 502；`unreachableForceStopAfter`（30 min）后按策略强制停止并 `AutoStopped/Unreachable`；用户可随时手动 stop。
- **关联**：FR-WS-017, UC-007 1a。**验证**：AC-WS-017。**严重度**：HIGH。

### FS-006 实例被外部删除（Pod 被 kubectl 删除 / 节点回收）
- **检测**：Informer 事件或 Resync 差异。
- **期望**：若 `desiredState=RUNNING` → `FAILED(InstanceLost)`，卷保留，路由移除；若 `desiredState=STOPPED`（正巧在停止中）→ `STOPPED`。用量区间关闭。
- **关联**：FR-RT-008, INV-RT-001。**验证**：AC-RT-008。**严重度**：HIGH。

### FS-011 集群 API 不可达（Provider 降级）
- **触发**：kube-apiserver 故障。
- **检测**：Provider `GetHealth` 失败；命令连续失败。
- **期望**：Cluster `DEGRADED/ProviderUnavailable`；不调度新实例；已有实例按上次观察状态显示并附 condition；命令退避重试至 deadline。
- **恢复**：健康恢复 → Resync。**关联**：SM-Cluster。**验证**：CT。**严重度**：HIGH。

### FS-012 孤儿实例 / 卷（Provider 有、控制面无）
- **触发**：控制面 DB 恢复到旧备份；命令 Ack 丢失后控制面回滚。
- **检测**：Resync 差异。
- **期望**：标记 `runtime.orphan.detected`；10 min 宽限后删除实例；**孤儿卷不自动删除**（可能含数据），仅告警，由运维决定 [Assumption]。
- **关联**：INV-RT-002, NFR-OPS-004。**验证**：AC-RT-008。**严重度**：MEDIUM。

### FS-022 Cluster 永久丢失（decommission）
- **触发**：集群被销毁。
- **期望**：运维 `decommission --force`；该 Cluster 上 `RUNNING/STOPPED` 工作空间 → `FAILED(ClusterLost)`，卷记录 `DELETED`；有归档快照的工作空间 → `ARCHIVED`（可在他处恢复）；通知受影响用户。
- **关联**：SM-Cluster, UC-014 4a。**验证**：IT。**严重度**：MEDIUM。

### FS-024 K8s 节点故障
- **触发**：节点 NotReady。
- **期望**：Pod `Unknown` → condition `Unreachable`（同 FS-005）；K8s 驱逐后 → FS-006 路径；PVC（网络存储）可在其他节点重新挂载，用户 start 即可恢复。本地盘 StorageClass 的数据丢失风险在文档中明示。
- **验证**：CT。**严重度**：HIGH。

## B. 工作空间生命周期与并发

### FS-007 配额超限与并发创建
- **触发**：100 并发创建，配额 50。
- **期望**：恰 50 成功；其余 `QUOTA_EXCEEDED` 且无残留记录/卷；无死锁（Team 行锁串行化）。
- **关联**：NFR-ISO-002, INV-TEN-007, UC-011。**验证**：AC-TEN-006。**严重度**：BLOCKER。

### FS-008 控制器在过渡态崩溃
- **触发**：kill controller 于 PROVISIONING（已发 CreateInstance 未收事件）。
- **期望**：新 leader/租约持有者 Resync → 发现实例存在 → 继续等待事件 → RUNNING；若实例不存在 → 重发 CreateInstance（同 instanceId，幂等）；不产生第二个 Pod；不丢失用量。
- **关联**：NFR-AVL-005, NFR-OPS-006, ADR-0006。**验证**：AC-NFR-AVL-005。**严重度**：BLOCKER。

### FS-009 停止超时（进程不退出）
- **期望**：30 s 优雅期后强制删除；2 min 内到 STOPPED；condition `ForcedStop`；数据以最后 sync 为准。
- **关联**：T10, NFR-PERF-005。**验证**：IT。**严重度**：MEDIUM。

### FS-010 归档上传失败 / 恢复失败
- **期望（归档）**：Snapshot FAILED → 工作空间回 STOPPED，**卷不删**，condition `ArchiveFailed`，下轮退避重试（1h, 2h, 4h…）。
- **期望（恢复）**：RESTORING 失败 → ARCHIVED + `RestoreFailed`，半成品卷删除，用户可重试；归档快照不受影响。
- **关联**：NFR-AVL-006, INV-WS-007, UC-020。**验证**：AC-STO-007。**严重度**：BLOCKER。

### FS-023 配额下调低于当前用量
- **期望**：保存成功；用量 > 配额期间所有"新增"类操作（create/start/snapshot/pin）被拒并提示；不强制停止；控制台显示超额警告。
- **关联**：INV-TEN-007, UC-011 1b。**验证**：AT。**严重度**：LOW。

## C. 接入与安全

### FS-013 控制面不可用时的 Gateway 降级
- **触发**：server 全部下线或 DB 不可用。
- **期望**：已持有 ws cookie 的用户 IDE/端口/SSH（已建立）继续 ≤ 15 min（`maxStaleness`）；新认证 503 `GATEWAY_DEGRADED` 友好页；撤销列表停止更新（明示风险）；Gateway `idekube_gateway_degraded=1`。
- **恢复**：全量路由/JWKS/撤销同步。
- **关联**：NFR-AVL-002, FR-NET-010, ADR-0005。**验证**：AC-NET-010。**严重度**：HIGH。

### FS-014 用户挂起 / 成员移除后的访问撤销
- **期望**：≤ 60 s 内：控制台 401；Gateway 拒绝其 ws cookie（撤销列表 USER / TEAM_MEMBERSHIP）与 SSH；工作空间按策略停止；PAT 失效。
- **关联**：FR-IAM-008, INV-IAM-003, UC-015。**验证**：AC-IAM-008。**严重度**：HIGH。

### FS-020 认证源宕机
- **触发**：企业 OIDC 不可达。
- **期望**：该 IdP 入口隐藏并标记 UNHEALTHY；已登录用户不受影响（会话独立于 IdP）；local 紧急账号可登录；审计 `auth.provider.unhealthy`。
- **关联**：FR-PLG-005, UC-013 1a。**验证**：CT。**严重度**：MEDIUM。

### FS-025 tunnel 模式隧道断开
- **期望**：该 Cluster 路由 503 `CLUSTER_TUNNEL_DOWN`；Agent 退避重连所有 Gateway 副本；恢复后自动可用；direct 模式不受影响。
- **验证**：AC-NET-008。**严重度**：HIGH。

## D. 存储与外部依赖

### FS-015 对象存储不可达
- **期望**：新快照/归档 `STORE_UNAVAILABLE`；ARCHIVING 不开始（守卫检查 Store 健康）；依赖该 Store 的 Cluster `DEGRADED`（仅快照能力）；启动/停止不受影响；RESTORING 的工作空间保持 ARCHIVED 并提示。
- **验证**：CT。**严重度**：MEDIUM。

### FS-016 快照 checksum 不匹配
- **期望**：Snapshot FAILED，对象删除，告警；归档路径回 STOPPED 不删卷；恢复路径拒绝使用并报 `CHECKSUM_MISMATCH`。
- **验证**：AT（篡改对象）。**严重度**：HIGH。

### FS-017 SCM token 失效
- **期望**：启动时 `FAILED(RepositoryAccessDenied)` 并给出重新授权链接；运行中的工作空间 `RefreshCredential` 失败 → IDE 通知"Git 凭据已失效"，工作空间继续运行。
- **验证**：AC-SCM-002。**严重度**：MEDIUM。

### FS-018 审计 Sink 不可达 / outbox 积压
- **期望**：业务不受影响；积压指标告警；Sink 恢复后按序补发，无丢失/可重复；outbox 磁盘增长受保留策略约束（> 7 天积压告警升级）。
- **关联**：NFR-OBS-003, INV-OBS-001。**验证**：AC-OBS-001。**严重度**：MEDIUM。

### FS-019 外部插件崩溃
- **期望**：仅该插件能力降级；宿主自动重启（≤ 5 次/10 min）；其他扩展点不受影响；必需插件崩溃 → 宿主 `/readyz` 失败（K8s 不再路由流量到该副本，其他副本继续）。
- **验证**：AC-PLG-005。**严重度**：MEDIUM。

### FS-021 数据库不可用
- **期望**：server 返回 503（`/readyz` 失败）；controller 暂停所有 reconcile 并保持 Agent 连接（命令不下发）；Gateway 进入 FS-013；工作空间继续运行；DB 恢复后 controller 全量 Resync 并继续；无数据损坏（所有写都是事务）。
- **验证**：CT。**严重度**：BLOCKER。

### FS-026 Team 树并发变更：移动成环 / 并发创建突破祖先配额
- **触发**：两个并发 `MoveTeam` 分别把 A 移到 B 下、B 移到 A 下；或两个子 Team 同时启动工作空间使祖先聚合超限。
- **检测**：事务内在持有父行锁后重算 path 并校验；配额预留按 root → leaf 锁定祖先链。
- **期望**：移动：至多一个成功，另一个 `400 TEAM_CYCLE`，树始终无环（INV-TEN-009）；配额：聚合不超过任一祖先配额（INV-TEN-011），无死锁（锁顺序一致）。
- **关联**：FR-TEN-015/016, NFR-ISO-002, UC-022。**验证**：AC-TEN-015/016, AC-INV-TEN-002。**严重度**：HIGH。

### FS-027 父 Team 归档级联过程中子 Team 发生写操作
- **触发**：父 Team 归档事务进行中，子 Team 用户同时创建工作空间。
- **检测**：归档事务按 path 顺序锁定子树 Team 行；子 Team 的创建需锁定祖先链（含正在归档的父）→ 串行化。
- **期望**：要么创建先完成随后被级联停止（`AutoStopped/TeamArchived`），要么创建在归档后执行并返回 `TEAM_ARCHIVED`；不存在"父已归档、子仍 ACTIVE"的中间态被外部观察到（INV-TEN-012）。
- **关联**：FR-TEN-018, SM-Team。**验证**：AC-TEN-018（并发变体）。**严重度**：MEDIUM。

## E. 覆盖矩阵

| 失败域 | 场景 | P0 必测 |
|---|---|---|
| 集群/Agent | FS-001, 002, 011, 012, 022, 024 | 001, 006, 012 |
| 实例 | FS-003, 004, 005, 006, 009 | 003, 004, 005, 006 |
| 并发/协调 | FS-007, 008, 023, 026, 027 | 007, 008, 026 |
| 接入/安全 | FS-013, 014, 020, 025 | 013, 014 |
| 存储 | FS-010, 015, 016 | 010 |
| 外部依赖 | FS-017, 018, 019, 021 | 018, 021 |

## F. 开放问题

- OQ-020：Cluster UNREACHABLE 时的 `stop` 请求是排队（MS-02）还是拒绝（MS-01）？
- OQ-021：孤儿卷是否自动删除？当前假设不删（只告警）。
- OQ-025：Team 删除是否级联到子树（当前：阻止，须自底向上）。
