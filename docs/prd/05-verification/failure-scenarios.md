# 失败场景与期望行为

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 失败场景 |
| 状态 | Draft |
| 版本 | 0.3.3 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../02-domain/state-machines.md](../02-domain/state-machines.md), [../02-domain/invariants.md](../02-domain/invariants.md), [../03-architecture/data-flow.md](../03-architecture/data-flow.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 格式：FS-xxx | 场景 | 触发 | 检测 | 期望行为（用户可见 / 系统内部）| 恢复 | 关联 | 验证 | 优先级。
> 严重度用于描述"若行为不符合期望"的后果等级：BLOCKER / HIGH / MEDIUM / LOW。
> 0.3.3 变更：新增 FS-032（IdP 组误配导致批量授予平台角色）、FS-033（角色定义变更与授权缓存/令牌不一致窗口）（ADR-0017）。

## A. 运行时与集群

### FS-001 Cluster / Agent 失联（网络分区）
- **触发**：Agent ↔ 控制面网络中断（防火墙、控制面重启、DNS）。
- **检测**：控制面 60 s 未收到 Agent 心跳 → Cluster `UNREACHABLE`；`idekube_agent_connected=0`。
- **期望行为**：
  - 用户：该 Cluster 上工作空间显示 condition `ClusterUnreachable`，phase 不变；`start` 返回 `CLUSTER_UNAVAILABLE`；`stop`：MS-01 返回 `CLUSTER_UNAVAILABLE`，MS-02 接受并排队（`desiredState=STOPPED`，`phase` 不变，重连对账后执行）（用户确认 OQ-020，FR-WS-021）；direct 模式 IDE 继续可用，tunnel 模式 503。
  - 系统：调度器排除该 Cluster；该 Cluster 所有计时器（无活动、deadline）暂停；Agent 本地继续中继 Supervisor 心跳并缓冲。
- **恢复**：Agent 重连（退避 ≤ 30 s）→ Resync → 差异修正 → `READY`，条件清除，计时器恢复（以恢复时刻为基准，不补扣）；MS-02 下排队的 stop 随后执行。
- **关联**：UC-014, FR-RT-012, FR-WS-021, NFR-AVL-003, INV-RT-001, INV-WS-001, SM-Cluster。
- **验证**：AC-RT-012、AC-WS-021（CT）。**严重度**：BLOCKER。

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
- **触发**：控制面 DB 恢复到旧备份；运维直接删除了 DB 记录；`cluster-id` 标签误配；Agent 在控制面不知情时遗留对象。
- **检测**：Resync 差异（`runtime.orphan.detected{kind}`）。
- **期望（实例）**：10 min 宽限后删除孤儿实例，审计（INV-RT-002）。
- **期望（卷，0.3.0 依 OQ-021 裁决改为定期 GC，FR-STO-008）**：
  - 登记到 `orphan_volumes` 并告警、审计；按卷 ID 与 DB 卷 ID 高水位分类。
  - `KNOWN_DELETED`/`UNKNOWN_OLD`：宽限期（默认 7 天）满、删除前复核仍为孤儿且未挂载、未触发批量阈值、GC 未暂停 → （可选先保存到 SnapshotStore）删除并审计。
  - `UNKNOWN_NEW`（典型为 DB 从旧备份恢复后，备份点之后创建的卷）与 `CONFLICT`：**永不自动删除**，`RETAINED` 并高优先级告警，由 platform-admin 决定。
  - 大量孤儿同时出现（DB 回滚、标签误配）：超过批量阈值 → 该 Cluster 删除挂起，告警，需确认。
- **数据丢失防护**：分类只允许删除"有证据应删除"的卷；宽限期给运维留出处置窗口；删除前复核；批量阈值；默认删除前保存（需 SnapshotStore）；备份恢复手册要求先暂停 GC（NFR-OPS-004）。残余风险：`UNKNOWN_OLD` 卷（无记录且早于高水位）在 7 天宽限后会被删除，若未配置 SnapshotStore 则不可恢复。
- **关联**：INV-RT-002, INV-STO-005, FR-STO-008, NFR-AVL-006, NFR-OPS-004, SM-OrphanVolume。**验证**：AC-RT-008、AC-STO-008。**严重度**：HIGH（若行为不符则可能永久丢失用户数据）。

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
- **期望**：已持有 ws cookie 的用户 IDE/端口/SSH（已建立）继续 ≤ 15 min（`maxStaleness`）；新认证 503 `GATEWAY_DEGRADED` 友好页；撤销列表停止更新（明示风险）；访问审计照常写入 Gateway 本地审计文件（不因控制面不可用而拒绝访问）；Gateway `idekube_gateway_degraded=1`。
- **恢复**：全量路由/JWKS/撤销同步；本地审计文件中累积的事件按序补传到 `audit_events`（按 `id` 去重，ADR-0014）。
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

### FS-032 IdP 组误配导致批量授予平台角色
- **触发**：已开启 `identity.groupMapping.allowPlatformRoles`；IdP 侧把大量用户加入被映射到平台角色的组（如误把"全员"组嵌套进 `hr-ops`），或 platform-admin 把平台映射配置到错误的组。
- **检测**：`role.binding.granted{scope: platform, source: IDP_MAPPING}` 告警级审计；指标 `idekube_role_bindings_total{scope="platform", source="IDP_MAPPING"}` 突增告警（阈值可配置）；平台角色持有者列表（`ListPlatformRoleBindings`）。
- **期望**：映射永远不能产生 `platform-admin`，也不能产生角色管理权（`role.assign` / `role.manage`，判定时剔除），因此被误授予者无法继续扩大权限或授予他人；接管类操作（重置密码、改 `primaryEmail`）不可委派；`platform-user-admin` 不能操作权限更高的用户（目标规则）。残余影响限于被映射角色本身的权限（例如批量用户获得用户挂起能力）。
- **恢复**：修正 IdP 组成员或删除平台映射 → 下次登录 / 目录同步删除绑定；紧急时关闭静态 flag 并滚动重启（判定立即忽略全部映射平台绑定），或由 platform-admin 挂起涉事用户；按审计回溯误授予期间的操作。
- **关联**：FR-IAM-009, FR-TEN-020/021, INV-TEN-014/016, ADR-0017, UC-024, OQ-039。**验证**：AC-IAM-015、AC-INV-TEN-004。**严重度**：HIGH（平台级越权）。

### FS-033 角色定义变更与授权缓存 / 工作空间访问令牌不一致
- **触发**：持有 `role.manage` 者从某自定义角色中移除权限（或删除绑定）；某副本未收到 `tenancy.role.changed` 的 NOTIFY（连接中断、副本重启中）；Gateway 撤销流延迟。
- **检测**：各副本上报的 `idekube_role_catalog_epoch` 不一致；invariant-checker 比对 epoch。
- **期望**：其他副本最迟在授权缓存与角色目录快照的 TTL（60 s [Assumption]）后按新定义判定；被移除权限的持有者的工作空间访问令牌经撤销列表失效（与 FR-IAM-008 的 ≤ 60 s 目标一致）；不一致窗口内只可能"多允许已被移除的权限"，不会多允许从未授予过的权限（授予上界在写入时已校验）。
- **恢复**：自动（TTL 到期重载）；epoch 不一致持续超过 TTL 的副本由 invariant-checker 告警。
- **关联**：FR-TEN-009, ADR-0017 决策 9, tenancy spec §5.6。**验证**：AC-TEN-009（移除权限后失效）。**严重度**：MEDIUM（有界窗口内的权限残留）。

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
- **期望**：业务不受影响（外部 Sink 不是强制层）；积压指标告警；Sink 恢复后按序补发，无丢失/可重复；outbox 磁盘增长受保留策略约束（> 7 天积压告警升级）；各进程本地审计文件仍持续写入，可作为企业日志采集的替代来源。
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

### FS-028 某个 Shard 的 Gateway 全部不可用
- **触发**：该 Shard 的 Gateway 副本全部崩溃、所在节点/网络故障、证书过期导致启动失败。
- **检测**：`gatewayLastSeenAt` 超过 `gatewayStaleAfter`；`idekube_shard_gateway_connected=0`；外部探测。
- **期望**：仅绑定该 Shard 的工作空间无法访问（连接失败/DNS 指向不可用入口）；其他 Shard 不受影响；工作空间 `phase` 不变（SMR-06），无活动计时照常（停止会保留持久数据）；Scheduler 降低该 Shard 打分，新工作空间优先绑定其他 ACTIVE Shard；告警。
- **恢复**：Gateway 恢复后拉取全量路由，访问恢复；补传其本地审计文件。
- **关联**：ADR-0011, FR-NET-011, SM-Shard。**验证**：AC-NET-011（CT 变体）。**严重度**：HIGH。

### FS-029 IdP 目录同步异常
- **触发**：IdP 不可达；分页中途失败；搜索根配置错误导致返回空集或极少用户；IdP 侧大规模误禁用。
- **检测**：`ListDirectory` 以错误结束；拟停用比例 > `maxDeprovisionRatio`。
- **期望**：拉取未完整成功 → 运行 `FAILED`，**不停用任何用户**，已完成的属性/映射更新保留；拟停用比例超阈值 → `DEPROVISION_HELD`，不停用，告警，等待 platform-admin 确认；已登录用户的会话不受同步失败影响。
- **恢复**：下周期重试；管理员修正配置或确认后执行。
- **关联**：FR-IAM-014, ADR-0013, UC-023。**验证**：AC-IAM-014。**严重度**：HIGH（误停用会使大批用户失去访问）。

### FS-030 本地审计文件不可写（磁盘满 / 只读 / I/O 错误）
- **触发**：审计卷写满、文件系统只读、I/O 错误；补传长期失败导致未补传文件不能清理而写满。
- **检测**：`idekube_audit_local_write_failures_total` 增长；`idekube_audit_local_disk_usage_ratio` ≥ 告警阈值。
- **期望**：Gateway：新访问 503 `AUDIT_UNAVAILABLE`（SSH/隧道新连接断开），已建立连接不中断（fail-closed，INV-OBS-005）。server/controller：业务事务照常（强制层是 outbox），本地副本写失败计指标告警，连续失败达阈值后该副本 `/readyz` 失败被摘除，其余副本继续服务。
- **恢复**：释放磁盘/恢复补传后自动恢复，无需重启。
- **关联**：ADR-0014, FR-OBS-009, OQ-019。**验证**：AC-OBS-009。**严重度**：HIGH（fail-closed 导致该 Shard 不可访问）。

### FS-031 实例身份校验失败（TokenReview 不可用 / 身份证明过期或被冒用）
- **触发**：kube-apiserver 故障导致 TokenReview 不可用；投射 token 过期且未被轮换读取；有人以其他 Pod 的 token 或伪造 token 冒用 instanceId `Register`。
- **检测**：`VerifyInstancePeer` 失败；审计 `runtime.supervisor.register_denied`；指标 `idekube_runtime_identity_verifications_total{outcome}`。
- **期望**：校验失败一律拒绝 `Register`，不下发任何机密（INV-RT-008）；冒用记录审计（含连接对端地址，仅供排查）。TokenReview 不可用时：新实例停在 `PROVISIONING`，Supervisor 指数退避重试，超时则 `FAILED(ProvisioningTimeout)`；已建立流的实例不受影响；期间断开重连的实例无心跳 → `Unreachable`（FS-005 路径），不被误停。
- **恢复**：API server 恢复后 Supervisor 重新读取 token 并 `Register`，自动恢复。
- **关联**：ADR-0016, NFR-SEC-010, INV-RT-008。**验证**：AC-RT-013。**严重度**：HIGH（若校验被绕过则机密泄露给错误的实例）。

## E. 覆盖矩阵

| 失败域 | 场景 | P0 必测 |
|---|---|---|
| 集群/Agent | FS-001, 002, 011, 012, 022, 024 | 001, 006, 012 |
| 实例 | FS-003, 004, 005, 006, 009 | 003, 004, 005, 006 |
| 并发/协调 | FS-007, 008, 023, 026, 027 | 007, 008, 026 |
| 接入/安全 | FS-013, 014, 020, 025, 028, 029, 031, 032, 033 | 013, 014, 028, 031 |
| 存储 | FS-010, 015, 016 | 010 |
| 外部依赖 | FS-017, 018, 019, 021, 030 | 018, 021, 030 |

## F. 开放问题

- OQ-020：**已裁决（decided, 2026-10-10）**——MS-01 拒绝，MS-02 排队（FR-WS-021）。
- OQ-021：**已裁决（decided, 2026-10-10）**——孤儿卷定期 GC（FR-STO-008），防护措施见 FS-012。
- OQ-025：**已裁决（decided, 2026-10-10）**——删除不级联，自底向上。
- OQ-029：IdP 停用处置（影响 FS-029 的期望行为细节）。
- OQ-031：本地审计文件卷类型（影响 FS-013 中 Pod 被删除时未补传事件的残余风险）。
- OQ-039：**已裁决（decided, 2026-10-10）**——含角色管理权的角色不可经 IdP 映射（FS-032 的防护之一）。
