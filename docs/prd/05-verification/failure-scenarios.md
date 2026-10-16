# 失败场景与期望行为

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 失败场景 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [../02-domain/state-machines.md](../02-domain/state-machines.md), [../02-domain/invariants.md](../02-domain/invariants.md), [../03-architecture/data-flow.md](../03-architecture/data-flow.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md), [../01-requirements/use-cases.md](../01-requirements/use-cases.md) |

> 格式：FS-xxx | 场景 | 触发 | 检测 | 期望行为（用户可见 / 系统内部）| 恢复 | 关联 | 验证 | 优先级。
> 严重度用于描述"若行为不符合期望"的后果等级：BLOCKER / HIGH / MEDIUM / LOW。
> 0.4.0 变更：新增 FS-055（撤销条目漏读，REL-065）、FS-056（长事务与长锁等待使平台事件停滞或续约受阻，REL-069、ARCH-073）、FS-057（计划内退役停滞与以断开 Agent 代替退役，REL-070，用户裁决 2）；改写 FS-054（重试耗尽改经取消归档的命令，REL-067）。
> 0.3.9 变更：改写 FS-052（同源情形只由不重叠校验防护、规范化比较、server 只在控制台主机上接受会话 cookie，REL-058）、FS-053（游标表示"已登记"、发送次数上限、`Message-ID`、优先级，REL-062/063、ARCH-069）、FS-054（删除排空停滞，增加重试耗尽后的 `RetryArchive` 与删卷无法确认，PR-046、REL-064）。
> 0.3.8 变更：新增 FS-052（控制台与工作空间入口重叠，REL-049）、FS-053（通知积压、丢失或重复，REL-052）、FS-054（归档无法完成，REL-053）；改写 FS-032（邮件只用于内置事件，管理员规则只能用 IDE 内渠道并按读权限过滤，REL-051）、FS-048（复用卷启动的有界等待与 `volumeAttachmentObservable`，REL-050/057）。
> 0.3.7 变更：改写 FS-009（优雅期满后经 Provider 删除并确认消失，REL-046）、FS-013（已建立连接与 `maxStaleness` 的关系与 gateway spec 一致，REL-046）、FS-022/FS-044（管理 RPC 只写期望状态，T24 由 `global_lease` 持有者推进；通知经邮件渠道，ARCH-045、PR-029）、FS-032（Shard 入口字段与邮件收件人，REL-038）、FS-047（KMS 中断期间的保护改为 `maxUnavailable=0` 加启动中副本 fail-closed，REL-045）。
> 0.3.6 变更：改写 FS-011（按 Shard、截止时间顺延，REL-037）、FS-014（已建立连接不在当前基线，REL-019）、FS-021（DB 不可用时关闭流，REL-005）、FS-022（Cluster 强制退役，严重度 HIGH，纳入 MS-01 必测，PR-018）、FS-024（节点故障，REL-025）、FS-025（`SHARD_TUNNEL_DOWN`）、FS-032（信任锚权限不可委派，REL-018）、FS-035（残余风险 R7，REL-028）、FS-044（强制退役守卫与恢复来源，REL-026）；新增 FS-046（错误的 provider_config 或 supervisor 镜像，REL-030）、FS-047（KMS 中断，REL-033）、FS-048（节点分区与同卷双写，REL-025）、FS-049（IdP 组声明异常，REL-021）、FS-050（Agent 升级/回滚卡住，REL-022）、FS-051（DB 故障切换或从备份恢复，REL-027）。Register 洪泛与 APF 级联（REL-023）、Agent CA 轮换（REL-035）的失败场景待 Supervisor 身份复核后补充（OQ-055）。
> 0.3.4 变更（ADR-0018）：FS-001/002/012/022 改为 Shard 粒度；新增 FS-034~045（Shard 故障域、主备与 fencing、所有权、跨 Shard 机密、同 namespace 跨 Team、Shard 丢失、混合版本），开启多 Shard 前须通过其故障注入（REL-T01~T17 的映射见各条“验证”）。
> 0.3.3 变更：新增 FS-032（IdP 组误配导致批量授予平台角色）、FS-033（角色定义变更与授权缓存/令牌不一致窗口）（ADR-0017）。

## A. 运行时与集群

### FS-001 Shard 的 Agent 失联（网络分区）
- **触发**：某 Shard 的活跃 Agent ↔ 控制面网络中断（防火墙、控制面重启、DNS）。
- **检测**：控制面 60 s 未收到该 Shard Agent 的心跳 → 该 Shard 的 Agent 连通性 `UNREACHABLE`；`idekube_runtime_agent_connected{shard_id}=0`；Cluster 健康派生为 `DEGRADED`（全部 Shard 失联时为 `UNREACHABLE`）。
- **期望行为**：
  - 用户：该 Shard 上的工作空间显示 condition `AgentUnreachable`，phase 不变；`start` 返回 `AGENT_UNAVAILABLE`；`stop`：MS-01 返回 `AGENT_UNAVAILABLE`，MS-02 接受并排队（`desiredState=STOPPED`，`phase` 不变，重连对账后执行）（用户确认 OQ-020，FR-WS-021）；direct 模式 IDE 继续可用，tunnel 模式 503。同 Cluster 其他 Shard 不受影响。
  - 系统：调度器排除该 Shard；该 Shard 的不活动计时暂停，过渡态截止时间按累计失联时长顺延（有上限，state-machines §1.4）；尚未建卷的 `PENDING` 被重新调度（T23）；Agent 本地继续中继 Supervisor 心跳并缓冲；该 Shard 的孤儿卷 GC 暂停。
- **恢复**：Agent 重连（退避 ≤ 30 s）→ 本 Shard Resync → 差异修正 → `CONNECTED`，条件清除，计时器恢复（以恢复时刻为基准，不补扣）；MS-02 下排队的 stop 随后执行。
- **关联**：UC-014, FR-RT-012, FR-WS-021, NFR-AVL-003, INV-RT-001, INV-WS-001, INV-WS-008, SM-Cluster, SMR-02/08。
- **验证**：AC-RT-012、AC-WS-021、AC-RT-017（CT）。**严重度**：BLOCKER。

### FS-002 活跃 Agent 进程崩溃 / 主备切换
- **触发**：活跃 Agent OOM、Pod 驱逐、失去本地 Lease。
- **检测**：本地 Lease 过期；控制面流断开；`idekube_runtime_agent_failovers_total`。
- **期望**：开启备用时，备用在本地 Lease 时长内成为 leader，兑换已有凭据、连接控制面，`shard_leases` epoch 加 1，Resync；Supervisor 收到断流后退避重连到新 leader（incarnation 未变时不重发机密）；切换宽限窗口内心跳缺失不计入 FS-005；进行中的命令由控制面在 Resync 后根据实际状态重新推导（不盲目重放）。无备用时同 FS-001，直到 Deployment 重启 Agent。
- **恢复**：自动。**关联**：ADR-0018 §4/§5, FR-RT-013, NFR-AVL-008, INV-RT-009。**验证**：AC-RT-014（CT）。**严重度**：HIGH。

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
- **触发**：某 Shard 所在集群的 kube-apiserver 故障。
- **检测**：Provider `GetHealth` 失败；命令连续失败。
- **期望**：该 Shard condition `ProviderUnavailable`（Cluster 健康派生为 `DEGRADED`，0.3.6 按 Shard 描述，REL-037）；Scheduler 不选该 Shard；已有实例按上次观察状态显示并附 condition；命令退避重试；`ProviderUnavailable` 的持续时长计入该 Shard 的累计失联顺延，过渡态截止时间随之顺延，超过 `maxDeadlineExtension` 后按 state-machines §1.5 处置；期间新实例的身份校验（TokenReview）不可用见 FS-031。
- **恢复**：健康恢复 → Resync。**关联**：SM-Cluster, SM-Workspace §1.4/§1.5, ADR-0018。**验证**：CT。**严重度**：HIGH。

### FS-012 孤儿实例 / 卷（Provider 有、控制面无）
- **触发**：控制面 DB 恢复到旧备份；运维直接删除了 DB 记录；`cluster-id`/`shard-id` 标签误配；Agent 在控制面不知情时遗留对象。
- **检测**：Resync 差异（`runtime.orphan.detected{kind}`）。
- **期望（实例）**：按实例 ID 全局查找后确属孤儿的，10 min 宽限后删除并审计（INV-RT-002）；属于其他 Shard 的归 `CONFLICT`、永不自动删除；单轮待删数超过按 Shard 的批量阈值时本轮不删（INV-RT-010）。
- **期望（卷，0.3.0 依 OQ-021 裁决改为定期 GC，FR-STO-008）**：
  - 登记到 `orphan_volumes` 并告警、审计；按卷 ID 与 DB 卷 ID 高水位分类。
  - `KNOWN_DELETED`/`UNKNOWN_OLD`：宽限期（默认 7 天）满、删除前复核仍为孤儿且未挂载、未触发批量阈值、GC 未暂停 → （可选先保存到 SnapshotStore）删除并审计。
  - `UNKNOWN_NEW`（典型为 DB 从旧备份恢复后，备份点之后创建的卷）与 `CONFLICT`：**永不自动删除**，`RETAINED` 并高优先级告警，由 platform-admin 决定。
  - 大量孤儿同时出现（DB 回滚、标签误配）：超过批量阈值 → 该 Shard 删除挂起，告警，需确认。
- **数据丢失防护**：分类只允许删除"有证据应删除"的卷；宽限期给运维留出处置窗口；删除前复核；批量阈值；默认删除前保存（需 SnapshotStore）；备份恢复手册要求先暂停 GC（NFR-OPS-004）。残余风险：`UNKNOWN_OLD` 卷（无记录且早于高水位）在 7 天宽限后会被删除，若未配置 SnapshotStore 则不可恢复。
- **关联**：INV-RT-002, INV-STO-005, FR-STO-008, NFR-AVL-006, NFR-OPS-004, SM-OrphanVolume。**验证**：AC-RT-008、AC-STO-008。**严重度**：HIGH（若行为不符则可能永久丢失用户数据）。

### FS-022 Cluster 永久丢失（Cluster 强制退役）
- **触发**：集群被销毁（单 Cluster 部署从 MS-01 起就可能发生）。
- **检测**：该 Cluster 全部 Shard 的 Agent 连续 `UNREACHABLE`；Cluster 健康 `UNREACHABLE`。
- **期望**（0.3.6 改写，用户裁决，PR-018/REL-026）：失联超过 `runtime.forceDecommissionAfter` 前，强制退役被拒；超过后管理员确认数据丢失并执行 Cluster 强制退役（FR-RT-016）：管理 RPC 在同一事务内锁住并置失效各 Shard 的租约、把 Cluster 与 Shard 置 `DECOMMISSIONED`、吊销凭据，并只写各工作空间的期望状态（SMR-09，reason `ClusterLost`；0.3.7，ARCH-045）；`global_lease` 持有者在协调周期内按 T24 推进——`PENDING` 重新调度、`RESTORING` 回 `ARCHIVED`、`DELETED` 保持、其余 `FAILED(ClusterLost)`，卷记录 `CREATING` → `FAILED`、`READY` → `DELETED`；**不自动采用任何归档快照**；owner 经邮件收到通知（FR-OBS-010，无已验证邮箱时记录未送达），并在控制台看到原因与恢复选项；之后 `start` 须显式选择恢复来源（MS-01 只有空卷，快照恢复从 MS-02 起可用）。
- **恢复**：开发者选择快照在其他 Cluster 恢复，或以空卷重新开始。
- **关联**：SM-Cluster, SMR-05/09, FR-RT-016, UC-014 4b。**验证**：AC-RT-020（CT）。**严重度**：HIGH（0.3.6 由 MEDIUM 提升：处置不当会使用户静默回到陈旧内容或长期卡在失联状态）。单个 Shard 永久丢失见 FS-044。

### FS-024 K8s 节点故障
- **触发**：节点 NotReady。
- **期望**（0.3.6 改写，REL-025）：Pod `Unknown` → condition `Unreachable`（同 FS-005）；平台不做 `gracePeriodSeconds=0` 的强制删除；节点确已失效且 Pod 对象被 K8s 回收后 → FS-006 路径；之后的 `start` 先以一致性读确认旧 Pod 已消失且卷未被挂载，网络存储的 PVC 才在其他节点重新挂载；卷仍被挂载 → `VolumeStillAttached`，按 runbook 处置。节点只是网络分区、工作负载仍在运行的情形见 FS-048。本地盘 StorageClass 的数据丢失风险在文档中明示。
- **验证**：AC-RT-023（CT）。**严重度**：HIGH。

### FS-007 配额超限与并发创建
- **触发**：100 并发创建，配额 50。
- **期望**：恰 50 成功；其余 `QUOTA_EXCEEDED` 且无残留记录/卷；无死锁（Team 行锁串行化）。
- **关联**：NFR-ISO-002, INV-TEN-007, UC-011。**验证**：AC-TEN-006。**严重度**：BLOCKER。

### FS-008 控制器在过渡态崩溃
- **触发**：kill controller 于 PROVISIONING（已发 CreateInstance 未收事件）。
- **期望**：新 leader/租约持有者 Resync → 发现实例存在 → 继续等待事件 → RUNNING；若实例不存在 → 重发 CreateInstance（同 instanceId，幂等）；不产生第二个 Pod；不丢失用量。
- **关联**：NFR-AVL-005, NFR-OPS-006, ADR-0006。**验证**：AC-NFR-AVL-005。**严重度**：BLOCKER。

### FS-009 停止超时（进程不退出）
- **期望**（0.3.7 改写，REL-046）：优雅期（默认 30 s）满后，控制面请求 Provider 删除实例对象（带优雅期的删除，不使用 `gracePeriodSeconds=0`）；对象确认消失后 `STOPPED` 并加 condition `ForcedStop`；`stopping` 超时（默认 2 min）仍未确认消失 → 保持 `STOPPING` 并加 `StopUnconfirmed`（state-machines §1.5，FS-048）；数据以最后 sync 为准。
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
- **期望**（0.3.7 与 gateway spec §6 对齐，REL-046）：在 `maxStaleness`（默认 15 min）内，已持有 ws cookie 的用户可继续以缓存的路由与 JWKS 发起新请求与新连接；超过 `maxStaleness` 后新连接被拒，**已建立的连接不因此断开**（其最长时长属于 Gateway 重审，OQ-054 第 1 项）；需要新认证的请求得到 503 `GATEWAY_DEGRADED` 友好页；撤销列表停止更新（明示风险）；访问审计照常写入 Gateway 本地审计文件（不因控制面不可用而拒绝访问）；Gateway `idekube_gateway_degraded=1`。
- **恢复**：全量路由/JWKS/撤销同步；本地审计文件中累积的事件按序补传到 `audit_events`（按 `id` 去重，ADR-0014）。
- **关联**：NFR-AVL-002, FR-NET-010, ADR-0005。**验证**：AC-NET-010。**严重度**：HIGH。

### FS-014 用户挂起 / 成员移除及其他授权相关事件后的访问撤销
- **期望**：≤ 60 s 内：控制台 401；Gateway 以撤销条目（`USER`/`USER_TEAM`/`TEAM`/`WORKSPACE`，带 `issuedBefore`，REL-020）拒绝其 ws cookie 发起的**新请求与新连接**与新的 SSH 会话；工作空间按策略停止；PAT 失效。**当前基线不主动断开已建立的 IDE WebSocket、SSH 会话与 CLI 隧道**（0.3.6 如实写明，REL-019）：它们持续到工作空间停止或连接自然结束；目标（与新请求一致，控制面不可达期间保持连接但设最长时长）已由用户裁决，机制待 Gateway 重审（OQ-054 第 1 项）。
- **关联**：FR-IAM-008, INV-IAM-003, UC-015, ADR-0017（补充 §C）。**验证**：AC-IAM-008、AC-TEN-024。**严重度**：HIGH。

### FS-020 认证源宕机
- **触发**：企业 OIDC 不可达。
- **期望**：该 IdP 入口隐藏并标记 UNHEALTHY；已登录用户不受影响（会话独立于 IdP）；local 紧急账号可登录；审计 `auth.provider.unhealthy`。
- **关联**：FR-PLG-005, UC-013 1a。**验证**：CT。**严重度**：MEDIUM。

### FS-025 tunnel 模式隧道断开
- **期望**：该 Shard 路由 503 `SHARD_TUNNEL_DOWN`（0.3.6 改名）；该 Shard 的活跃 Agent 退避重连本 Shard Gateway 的所有副本；恢复后自动可用；direct 模式不受影响。
- **验证**：AC-NET-008。**严重度**：HIGH。

### FS-032 IdP 组误配或委派权限滥用导致提权
- **触发**：已开启 `identity.groupMapping.allowPlatformRoles`；IdP 侧把大量用户加入被映射到平台角色的组（如误把"全员"组嵌套进 `hr-ops`），或 platform-admin 把平台映射配置到错误的组；或持有委派平台角色的内部人员试图借配置型操作扩大权限（REL-018 (a)~(e)）；或持有可委派的 `cluster.manage` 者修改 Shard 的入口字段，把工作空间访问 token 与 SSH 会话引向自己控制的端点，或以 `notification.manage` 把事件发往任意邮件地址（REL-038），或把其他 Team 的事件路由给无权读取的用户（REL-051）。
- **检测**：`role.binding.granted{scope: platform, source: IDP_MAPPING}` 告警级审计；指标 `idekube_tenancy_role_bindings{scope="platform", source="IDP_MAPPING"}` 突增告警（阈值可配置）；IdP 定义、映射与信任锚类操作的告警级审计；平台角色持有者列表（`ListPlatformRoleBindings`）。
- **期望**（0.3.6 改写，用户裁决）：信任锚类权限（`idp.manage`、`cluster.trust.manage`、`scm.manage`、`storage.manage`、`registry.platform.manage`、`notification.webhook.manage`）只属于 platform-admin，既不能出现在自定义角色中，也不能经映射获得；映射永远不能产生 `platform-admin`、角色管理权或任何不可委派权限（判定时剔除）；映射配置的写入受授予上界约束；linkByEmail 不会自动关联持有平台角色的用户，用户获得平台角色后其经邮箱自动关联的 Identity 被停用（REL-048）；Shard 的入口字段与 `gatewayMode` 只属于不可委派的 `cluster.trust.manage`，且有绑定工作空间时不可修改（0.3.7，REL-038）；邮件通知只用于平台内置事件、只发往平台用户本人的已验证邮箱，管理员规则只能用 IDE 内渠道且投递时按收件人读权限过滤（0.3.8，REL-051）；因此被误授予者无法继续扩大权限、授予他人、改变认证来源或收割机密；接管类操作不可委派；`platform-user-admin` 不能操作权限更高的用户（目标规则）。残余影响限于被映射角色本身的可委派权限（例如批量用户获得用户挂起能力）。
- **恢复**：修正 IdP 组成员或删除平台映射 → 下次登录 / 目录同步删除绑定；紧急时关闭静态 flag 并滚动重启（判定立即忽略全部映射平台绑定），或由 platform-admin 挂起涉事用户；按审计回溯误授予期间的操作。
- **关联**：FR-IAM-003/009, FR-TEN-020/021, INV-TEN-014/016, ADR-0017（含补充 0.3.6 §A）, UC-024, OQ-039。**验证**：AC-IAM-015、AC-IAM-016、AC-TEN-023、AC-INV-TEN-004（REL-T18）。**严重度**：HIGH（平台级越权）。

### FS-033 角色定义变更与授权缓存 / 工作空间访问令牌不一致
- **触发**：持有 `role.manage` 者从某自定义角色中移除权限（或删除绑定）；某副本未收到 `tenancy.role.changed` 的 NOTIFY（连接中断、副本重启中）；Gateway 撤销流延迟。
- **检测**：各副本上报的 `idekube_tenancy_role_catalog_epoch` 不一致；invariant-checker 比对 epoch。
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
- **期望**（0.3.6 改写，REL-005）：server 返回 503（`/readyz` 失败）；controller 暂停所有 reconcile，无法续约 `shard_leases`，于 `shardLeaseTTL − shardLeaseMargin` 内关闭各 Shard 的 Agent 流（不再"保持 Agent 连接"）；Agent 退避重连，继续中继 Supervisor，运行中的工作空间不受影响；Gateway 进入 FS-013；DB 恢复后 controller 重新获取租约（epoch 单调，INV-RT-012）并全量 Resync 后继续；无数据损坏（所有写都是事务）。
- **验证**：AC-RT-024 (5)（CT）。**严重度**：BLOCKER。

### FS-026 Team 树并发变更：移动成环 / 并发创建突破祖先配额
- **触发**：两个并发的 Team 移动接收（`ReceiveTeam`，0.4.0 起移动分发送与接收两步）分别把 A 移到 B 下、B 移到 A 下；或两个子 Team 同时启动工作空间使祖先聚合超限。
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
- **检测**：`gatewayLastSeenAt` 超过 `gatewayStaleAfter`；`idekube_runtime_shard_gateway_connected=0`；外部探测。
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
- **检测**：`idekube_observability_audit_local_write_failures_total` 增长；`idekube_observability_audit_local_disk_usage_ratio` ≥ 告警阈值。
- **期望**：Gateway：新访问 503 `AUDIT_UNAVAILABLE`（SSH/隧道新连接断开），已建立连接不中断（fail-closed，INV-OBS-005）。server/controller：业务事务照常（强制层是 outbox），本地副本写失败计指标告警，连续失败达阈值后该副本 `/readyz` 失败被摘除，其余副本继续服务。
- **恢复**：释放磁盘/恢复补传后自动恢复，无需重启。
- **关联**：ADR-0014, FR-OBS-009, OQ-019。**验证**：AC-OBS-009。**严重度**：HIGH（fail-closed 导致该 Shard 不可访问）。

### FS-031 实例身份校验失败（TokenReview 不可用 / 身份证明过期或被冒用）
- **触发**：kube-apiserver 故障导致 TokenReview 不可用；投射 token 过期且未被轮换读取；有人以其他 Pod 的 token 或伪造 token 冒用 instanceId `Register`。
- **检测**：`VerifyInstancePeer` 失败；审计 `runtime.supervisor.register_denied`；指标 `idekube_runtime_identity_verifications_total{outcome}`。
- **期望**：校验失败一律拒绝 `Register`，不下发任何机密（INV-RT-008）；冒用记录审计（含连接对端地址，仅供排查）。TokenReview 不可用时：新实例停在 `PROVISIONING`，Supervisor 指数退避重试，超时则 `FAILED(ProvisioningTimeout)`；已建立流的实例不受影响；期间断开重连的实例无心跳 → `Unreachable`（FS-005 路径），不被误停。
- **恢复**：API server 恢复后 Supervisor 重新读取 token 并 `Register`，自动恢复。
- **关联**：ADR-0016, NFR-SEC-010, INV-RT-008。**验证**：AC-RT-013。**严重度**：HIGH（若校验被绕过则机密泄露给错误的实例）。

### FS-034 某 Shard 的 Agent 全部失联（故障域按 Shard）
- **触发**：Shard A 的活跃与备用 Agent 都不可用（namespace 级故障、配额耗尽、镜像拉取失败）。
- **检测**：同 FS-001，限 Shard A。
- **期望**：只有 A 的工作空间获得 `AgentUnreachable`；同 Cluster 其他 Shard 的调度、启停、归档、计时器与孤儿卷 GC 照常；Scheduler 不再绑定 A；A 上未建卷的 `PENDING` 被重新调度到其他 Shard。
- **恢复**：A 的任一 Agent 恢复 → Resync。**关联**：ADR-0018 §8, SMR-02/08, NFR-AVL-003。**验证**：AC-RT-017（REL-T12）。**严重度**：HIGH（若故障扩散则整 Cluster 不可用）。

### FS-035 旧主存活但与控制面分区
- **触发**：活跃 Agent 到控制面的网络中断，但它仍能访问 kube-apiserver 与集群内网络。
- **检测**：控制面心跳超时；本地 Lease 仍由旧主持有。
- **期望**：旧主仍是唯一的本地 leader，备用不上位，**不出现双 ready**；Shard 被判 `UNREACHABLE`，计时器按 FS-001 处理，Supervisor 心跳被缓冲而不是误判为无活动；旧主收不到命令，不发起变更；告警"Shard `UNREACHABLE` 且 `standby_present=1`"（0.3.6）。
- **残余风险 R7**（0.3.6，REL-028）：leader 所在节点的出口单独故障时，能访问控制面的备用无法上位，整个 Shard 不可用（start 被拒、MS-01 stop 被拒、tunnel 模式 503），直到人工按 runbook 删除 leader Pod 或调用 `step-down` 管理端点；是否采纳自动让主由用户裁决（OQ-056）。
- **恢复**：网络恢复后旧主以同一 `agent_instance_id` 重新获取租约（epoch 加 1），补报缓冲的心跳。**关联**：INV-RT-009, NFR-AVL-003/008。**验证**：AC-RT-014（REL-T06）。**严重度**：HIGH（若双 ready 则心跳被困、批量误停）。

### FS-036 旧主迟到执行命令（共享卷）
- **触发**：旧主在失去 leadership 或租约之前收到的 `CreateInstance` 因 API 限流迟迟未完成，换主后才成功。
- **检测**：Resync 发现控制面已视为终态的实例对应的 Pod；`stale_epoch_rejections`。
- **期望**：新 epoch 之后，旧主的命令与事件被拒或丢弃；旧主失去 leadership 后先停止发起变更，已发出的调用受单次超时约束；终态实例的残留 Pod 立即删除，且永远收不到 InstanceSpec；RWOP 卷阻止同节点第二个 Pod 挂载；同一卷任一时刻至多一个实例持有 InstanceSpec。
- **恢复**：自动。**关联**：ADR-0018 §3/§4/§5, INV-RT-009。**验证**：AC-RT-019、AC-INV-RT-002（REL-T07）。**严重度**：HIGH（若失效则同卷双写、数据损坏）。

### FS-037 controller 停顿或与 DB 部分分区
- **触发**：持有 Shard 租约的 controller 长时间停顿（GC、CPU 限流）后恢复；或该副本到 DB 的连接中断、其他副本正常。
- **检测**：续约失败；epoch 变化；`stale_epoch_rejections{side=agent}`。
- **期望**：续约失败的副本在 `shardLeaseTTL − margin` 内关闭该 Shard 的流；Agent 改连其他副本并快速重新获取（只换 holder）；停顿恢复的副本发出的命令因 epoch 过低被 Agent 拒绝；不出现两个协调者。
- **恢复**：自动。**关联**：ADR-0018 §5, ADR-0006。**验证**：AC-RT-019（REL-T08/T09）。**严重度**：HIGH。

### FS-038 切换后 Supervisor 集中重新注册
- **触发**：一个 Shard 的 Agent 切换，其全部 Supervisor 同时重连；叠加 API Priority and Fairness 对 TokenReview 限流（429）或 KMS 配额。
- **检测**：`idekube_runtime_supervisor_register_duration_seconds{kind}`、TokenReview 错误与 429 计数。
- **期望**：Supervisor 全抖动退避；Agent 侧 Register 并发上限，首次注册优先；incarnation 未变的恢复不重发机密；切换宽限窗口内不判 `Unreachable`；没有工作空间因此进入 FAILED 或被强制停止。
- **恢复**：自动。**关联**：ADR-0018 §6, NFR-SCA-006, NFR-AVL-008。**验证**：AC-NFR-AVL-008（REL-T11）。**严重度**：MEDIUM。

### FS-039 控制面滚动升级引发不必要的 Agent 切换
- **触发**：逐个重启 controller 副本。
- **检测**：`idekube_runtime_agent_failovers_total`。
- **期望**：Agent 只换 holder（同一 `agent_instance_id` 快速重新获取），本地 leader 不变，不触发主备切换、不触发 Supervisor 重连；Shard 不进入 `UNREACHABLE`。
- **关联**：NFR-AVL-004/008, UC-018。**验证**：AC-RT-014（REL-T10）。**严重度**：MEDIUM。

### FS-040 作用域 / 配置冲突或重复注册
- **触发**：为同一 Cluster 新建与已有 Shard 相同作用域的 Shard；Agent 本地配置的 namespace 或 Cluster 级 Provider 配置与控制面不一致；同一物理集群被注册为两个 Cluster。
- **检测**：`SCOPE_TAKEN`（同步）；Shard condition `ConfigDrift`；`runtime.cluster.fingerprint_conflict` 告警。
- **期望**：重叠的作用域在写入时被拒；配置不一致的 Agent 拒绝服务，既有健康 Shard 不受影响；重复注册只告警，不自动处置。
- **关联**：ADR-0018 §1/§2, FR-RT-014。**验证**：AC-RT-003、AC-RT-015（REL-T03/T04）。**严重度**：HIGH（若放行则跨 Shard 误删）。

### FS-041 所有权标签漂移与无主对象
- **触发**：人工或策略引擎改写、删除 `shard-id`/`cluster-id` 标签；历史对象缺少标签；Shard 退役后的残留。
- **检测**：`OwnershipConflict` condition；`idekube_runtime_ownership_conflicts`、`idekube_runtime_unowned_objects`。
- **期望**：不删除任何此类对象；不因对象从过滤列表中缺失而判 `InstanceLost`（先按确定性名称直读）；卷一律 `CONFLICT` → `RETAINED`；告警并按 runbook 由管理员收养或清理。
- **关联**：INV-RT-010, FR-RT-008/014, FR-STO-008。**验证**：AC-RT-015（REL-T01/T02）。**严重度**：HIGH（若失效则误删正在使用的工作空间或同卷双写）。

### FS-042 跨 Shard 的机密请求或实例冒用
- **触发**：被攻破或有缺陷的 Shard A 的 Agent 为 Shard B 的实例发起 Supervisor 上行；用 A 中 Pod 的投射 token 向 B 的 Agent 注册；删除 Pod 后同名重建冒用。
- **检测**：`PERMISSION_DENIED/SHARD_MISMATCH`；`runtime.supervisor.register_denied{reason}`。
- **期望**：控制面只把本 Shard 实例的机密下发给本 Shard 的 Agent；B 的 Agent 拒绝不属于本 Shard 的 Pod；incarnation 不一致即拒绝。
- **关联**：INV-IAM-006, INV-RT-008, ADR-0018 §7。**验证**：AC-RT-013 (8)、AC-RT-019（REL-T14）。**严重度**：HIGH（机密泄露）。

### FS-043 同 namespace 内的跨 Team 引用缺陷
- **触发**：调度或 Provider 缺陷导致 `CreateInstance` 引用其他 Team 的 PVC 或拉取 Secret；透传标签伪造保留键；空 selector 的清理调用。
- **检测**：Provider 校验拒绝；审计。
- **期望**：Provider 拒绝跨 Team 引用（INV-RT-011）；保留前缀被剥离；不存在集合删除；网络隔离不受标签伪造影响（放行规则组合 namespaceSelector 与 podSelector）。
- **关联**：NFR-ISO-003, INV-RT-005/011, OQ-043。**验证**：AC-RT-016（REL-T15）。**严重度**：HIGH（跨租户数据暴露）。

### FS-044 Shard 永久丢失
- **触发**：Shard 的 namespace 被回收、权限被吊销且无法恢复；或管理员误对健康 Shard 执行强制退役（REL-026）。
- **期望**（0.3.6 改写，用户裁决）：Agent 连续失联未超过 `runtime.forceDecommissionAfter` 时强制退役被拒，没有健康时的覆盖开关；超过后管理员确认数据丢失并 `force-decommission`：RPC 只写 Shard 生命周期与工作空间期望状态，该 Shard 的**全部**绑定工作空间（含保留卷的 `FAILED` 与 `DELETED`）由 `global_lease` 持有者按 SMR-09/T24 推进（0.3.7，ARCH-045），不自动采用任何归档快照，`start` 须显式选择恢复来源；owner 经邮件收到通知（FR-OBS-010），并在控制台看到可用快照列表；同 Cluster 其他 Shard 不受影响；吊销其 Gateway 与 Agent 凭据。丢失 namespace 中可能仍运行的 Supervisor 在内存中持有机密：runbook 要求确认 namespace 已销毁或隔离；残留 PVC 的导出/收养按 runbook 处理。
- **关联**：SM-Shard, SMR-09, FR-RT-015, UC-026。**验证**：AC-RT-018（REL-T13、REL-T26）。**严重度**：HIGH（0.3.6 由 MEDIUM 提升：误执行或陈旧归档会使用户静默丢失数据）。

### FS-045 混合版本与回滚
- **触发**：多 Shard 的 Cluster 中接入不支持 `shardScopedOwnership`/`epochFencing` 的旧版 Agent；把 Agent 回滚到不按 shard-id 过滤的版本。
- **期望**：缺少能力位的 Agent 在多 Shard 的 Cluster 中被拒（`INCOMPATIBLE_PROTOCOL`）；因此回滚不会造成跨 Shard 孤儿删除。
- **关联**：NFR-OPS-005, ADR-0018 §13。**验证**：IT（REL-T16）。**严重度**：HIGH。

### FS-046 错误的 provider_config 或 supervisor 镜像发布（0.3.6，REL-030）
- **触发**：修改 Cluster 级 `providerConfig`（如 `storageClass`）或 supervisor 镜像覆盖为有缺陷的值；或发布有缺陷的 agent chart（附带同版本 supervisor）。
- **检测**：各 Shard 上报 `appliedProviderConfigVersion`；新启动、归档与恢复的失败率按 Shard 告警。
- **期望**：配置按 Shard 逐个下发并上报已应用版本，重连的 Agent 收到新配置而不被判 `ConfigDrift`；默认 supervisor 镜像随 agent chart 逐 Shard 升级，天然分阶段；已运行的工作空间不受影响；回滚即写回旧值或回滚 agent chart。残余：同一镜像同时承载启动、归档与恢复，一个有缺陷的覆盖值会同时影响这三条路径。
- **恢复**：写回旧值或 `helm rollback`。**关联**：ADR-0018（补充 §3）, NFR-OPS-005。**验证**：AC-RT-026（REL-T30）。**严重度**：HIGH。

### FS-047 KMS / KeyProvider 中断（0.3.6，REL-033）
- **触发**：KMS 不可用、配额耗尽或 KEK 轮换失败。
- **检测**：KeyProvider 健康检查失败；解密错误率；`/readyz` 中的 KeyProvider 项。
- **期望**（0.3.7 改写，REL-045）：运行中的副本使用内存中的 DEK 缓存与签名私钥继续服务，缓存过期的数据解密失败只影响相应请求，`/readyz` 不因 KeyProvider 不健康而摘除已就绪副本；新启动的副本无法加载密钥即不就绪（fail-closed）；server/controller/gateway 以 `maxUnavailable: 0` 滚动，因此 `helm upgrade`（含 `--no-hooks`）、`helm rollback` 与 `kubectl rollout restart` 都只会停滞、不会减少可用副本；`admin preflight` 只是可选的提前检查。残余：崩溃、OOM、节点故障等非计划重启无法阻止，副本可能逐个流失；compose 与 `all-in-one` 单实例部署重启即不可用。紧急覆盖：按 runbook 临时调大 `maxUnavailable` 或删除旧 Pod。
- **恢复**：KMS 恢复后自动。**关联**：NFR-SEC-002, identity spec §9。**验证**：AC-NFR-SEC-002（REL-T32）。**严重度**：HIGH。

### FS-048 节点网络分区与同卷双写（0.3.6，REL-025）
- **触发**：RUNNING 实例所在节点只与 API 分区，kubelet 与工作负载仍在运行并写卷。
- **检测**：Pod `Unknown`/Terminating；condition `Unreachable`、`StopUnconfirmed`；`VolumeStillAttached`。
- **期望**：平台不做 `gracePeriodSeconds=0` 的强制删除；停止超时后工作空间保持 `STOPPING` + `StopUnconfirmed`，不判 `STOPPED`；之后的 `start` 只写期望，协调器在旧 Pod 未消失或卷仍被挂载时不推进（`VolumeDetaching` 有界等待，超时 `VolumeStillAttached` 并告警，0.3.8，REL-050）；判定 `InstanceLost` 与挂载状态一律用一致性读；不发生同卷双写。Provider 无法观察挂载状态（`volumeAttachmentObservable=false`）且不使用 RWOP 时，守卫只能确认旧 Pod 已消失，残余见 ADR-0018 R2，安装自检告警（0.3.8，REL-057）。
- **恢复**：确认节点已关机后为其打 out-of-service 污点（runbook，[Assumption，A-014]），旧 Pod 回收、卷分离后可启动。**关联**：SM-Workspace §1.5, INV-WS-008, runtime spec §5.6。**验证**：AC-RT-023（REL-T25）。**严重度**：HIGH（若失效则数据损坏）。

### FS-049 IdP 组声明异常（0.3.6，REL-021）
- **触发**：IdP 因组过多不返回组声明 [Assumption：以 Microsoft Entra ID 的 groups overage 为例]；组被改名；`groupsClaim` 配置错误；目录同步中大量用户的组为空。
- **检测**：`idekube_iam_auth_groups_claim_missing_total`；`idekube_iam_idp_sync_mapping_removals_held_total`；运行状态 `MAPPING_REMOVAL_HELD`。
- **期望**：未返回组声明时不移除任何映射行；目录同步拟移除比例超过阈值时挂起移除并告警；登录时移除在窗口内超过上限时暂停；因映射移除而删除成员身份时 `DELETE` 策略按 `STOP` 执行，没有工作空间被批量删除（INV-TEN-018）。
- **恢复**：修正 IdP 或映射配置后确认执行，或在下次运行比例恢复正常时自动执行。**关联**：FR-IAM-009/014, ADR-0013（补充 0.3.6）。**验证**：AC-IAM-017（REL-T21）。**严重度**：HIGH（若失效则整个组织的成员身份被清空、工作空间被批量删除）。

### FS-050 Agent 的 Helm 升级或回滚卡住（0.3.6，REL-022）
- **触发**：开启备用时执行 `helm upgrade`/`rollback`；关闭备用时的滚动更新；节点排空。
- **检测**：Deployment `Progressing=False`；`idekube_runtime_agent_role{role=active}` 之和。
- **期望**：升级与回滚在 progressDeadline 内完成；单副本也运行本地选主，滚动更新期间任一时刻至多一个 active；PDB 不阻塞节点排空；SIGTERM 序列在 `terminationGracePeriodSeconds` 内完成显式释放。readiness 语义与 Supervisor 定位活跃 Agent 的方式按 OQ-055 第 2 项的默认假设实现。
- **恢复**：自动；卡住时按 runbook 处置。**关联**：ADR-0018（补充 §7）, INV-RT-009。**验证**：AC-RT-022（REL-T22）。**严重度**：HIGH。

### FS-051 DB 故障切换或从备份恢复（0.3.6，REL-027）
- **触发**：PostgreSQL 主库故障，异步副本被提升（丢失最近数秒的提交）；或从备份恢复（丢失数小时到数天）。
- **期望（epoch，已定）**：Shard 租约获取取 `GREATEST(epoch, lastKnownEpoch) + 1`，新 epoch 仍大于 Agent 已知值，命令可以执行；`lastKnownEpoch > DB epoch` 告警 `runtime.shard.epoch_regression`（INV-RT-012）；恢复后先暂停孤儿卷 GC 再对账（FS-012）。
- **期望（安全状态，推迟）**：备份点之后的用户挂起、会话撤销、角色撤销、IdP 与映射删除、凭据轮换会随 DB 回退而"复活"。RPO/RTO、是否要求同步复制以及 DR 后安全状态的重建流程，依赖"平台状态是否继续不用 CRD、以 PostgreSQL 为唯一事实来源"的重新审视，由用户推迟（OQ-053）；在此之前运维手册给出临时做法：恢复后执行 `idekube-platform admin keys rotate --revoke-all`、轮换全部服务凭据、从 L0/外部审计 Sink 人工核对恢复点之后的安全事件、执行目录同步后再开放登录。
- **关联**：NFR-OPS-004, INV-RT-012, ADR-0018（补充 §1）。**验证**：AC-RT-024 (4)（epoch 部分）、AC-NFR-OPS-004。**严重度**：HIGH。

### FS-052 控制台与工作空间入口重叠（0.3.8，REL-049）
- **触发**：单主机安装把 Shard 的 `pathHost` 配成控制台主机；或把控制台放在某个 Shard 的 `workspaceDomain` 之下；或先建 Shard、后修改控制台地址。
- **检测**：`CreateCluster`/`CreateShard`/`UpdateShardEntry` 的写入校验；server 与 Gateway 的启动校验；`admin preflight` 的提前检查（三者共用同一规范化比较实现，0.3.9）。
- **期望**：写入被拒（`SHARD_HOST_CONFLICTS_CONSOLE`，主机名规范化后比较：大小写、末尾点、IDN、端口的不同写法都视为同一主机）；已存在的冲突使 server 或 Gateway 启动失败并列出冲突的 Shard 与主机，任何受支持的部署形态都不会进入控制台与工作空间同源的状态；server 只在控制台主机上签发与接受会话 cookie，`all-in-one` 的单一监听按主机精确分流。**同源情形的唯一防线是不重叠校验**（0.3.9 更正，REL-058）：host-only `__Host-` cookie 与 Gateway 的剥离只在不同源时提供额外保护——使转发到工作空间的请求中不含访问者的控制台会话、工作空间 token 或 PAT。
- **恢复**：修改 Shard 入口（无绑定工作空间时，`cluster.trust.manage`）或控制台地址后重启。
- **关联**：NFR-SEC-009, INV-IAM-008, ADR-0021, FR-NET-002。**验证**：AC-NET-014（REL-T40）。**严重度**：HIGH（若失效则工作空间代码可以访问者的控制台会话行事，访问者为平台管理员时等价于平台管理员）。

### FS-053 通知积压、丢失或重复（0.3.8，REL-052）
- **触发**：大规模强制退役一次产生大量通知；SMTP 限流或超时；Notifier 运行中 `global_lease` 易主；outbox 清理任务运行。
- **检测**：`idekube_observability_notification_backlog`、`idekube_observability_notification_delivery_lag_seconds`、`notifications_sent_total{outcome="failed"}`；按 `event_id` 查询 `notification_deliveries` 的覆盖率。
- **期望**：Notifier 是 outbox 的独立游标消费者（提交水位游标，长事务不会造成遗漏，0.3.9），游标与投递记录的登记同一事务推进，易主后从游标续传；`notification_deliveries` 的唯一约束防止重复登记，调用插件前先持久化尝试次数，每封邮件的实际发送次数 ≤ `maxAttempts`，重复以相同的 `Message-ID` 标识；投递失败不阻塞游标与 outbox 清理；outbox 清理只删除全部已注册消费者游标都已越过的行；限速时强制退役与账号类事件（`HIGH`）先于其他内置事件（0.3.9，REL-062/063）；按渠道限速与退避；Notifier 使用独立工作池，T24 等协调任务的推进不等待通知；积压与延迟超过阈值告警。
- **恢复**：SMTP 恢复后自动消化积压；超过 `maxAttempts` 的投递记为 `FAILED`，owner 仍可在控制台看到原因与恢复选项。
- **关联**：FR-OBS-010, observability spec §3/§4/§9, ADR-0020（补充 0.3.8 §12）。**验证**：AC-OBS-010 (10)（REL-T42）。**严重度**：MEDIUM（强制退役后 owner 可能不知情，但控制台始终可见）。

### FS-054 归档无法完成（0.3.8，REL-053）
- **触发**：Provider 没有快照能力或 Cluster 未配置 SnapshotStore 时到达归档期限；对象存储持续失败；T13 写回与用户操作冲突。
- **检测**：condition `ArchiveUnavailable`、`ArchiveFailed`（含次数）、`DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）；`idekube_workspace_archive_pending`、`idekube_workspace_archive_pending_age_seconds`、`idekube_workspace_archive_attempts_total{outcome="exhausted"}`。
- **期望**：不具备归档前提时不写入归档意图、不产生快照记录（显式归档返回 `ARCHIVE_UNAVAILABLE`）；归档失败按退避重试，达到上限后经 `CancelArchive(SYSTEM, RetryExhausted)` 把期望清回 `STOPPED`（0.4.0，REL-067：不经对已停止者不改变状态的 `stop`）、`ArchiveFailed(RetryExhausted)` 并告警（不通知用户，控制台说明无需操作），停止超时计时器不再为它写入归档意图，FAILED 的快照记录数有界；T13 先写意图再删卷，写回失败后仍能从 READY 归档快照恢复或 restore；删卷无法确认时保持 `ARCHIVING` 并带 `DeleteUnconfirmed`，不回退、不丢数据（0.3.9，REL-064）。Shard 退役时，未能归档的工作空间使 decommission 被拒（`SHARD_IN_USE`），不会诱导系统自行删除卷；管理员按 FS-057 的迁出路径处理。巡检：`ArchiveFailed(RetryExhausted)` 而期望不是 `STOPPED` 的工作空间数（`idekube_workspace_archive_desired_mismatch`）恒为 0。
- **恢复**：修复存储后平台管理员执行 `RetryArchive`（单个或按 Shard，0.3.9，PR-046），或用户启动工作空间；删卷无法确认时按 runbook 处置后 T13 继续。
- **关联**：SM-Workspace T12~T14/T21, FR-WS-006, NFR-AVL-006。**验证**：AC-WS-024、AC-WS-027、AC-WS-029（REL-T43、REL-T53）。**严重度**：MEDIUM（若失效则无限重试，或个别已归档工作空间无法恢复）。

### FS-055 撤销条目漏读（0.4.0，REL-065）
- **触发**：多个撤销写入事务并发，较早分配序号的事务较晚提交；读取方（Gateway 的 `WatchRevocations`、server 的撤销缓存）在此期间已越过该位置；或任何读取方实现错误、流中断后续传位置有误。
- **检测**：周期全量校正发现"全量中有而本地没有"的条目（`idekube_gateway_revocation_resync_diff_total`、`idekube_iam_revocation_resync_diff_total` > 0 即告警）；撤销应用时延（`…_revocation_apply_lag_seconds`）超过 60 s 目标。
- **期望**：撤销条目与授权变更在同一事务中写入（不经 outbox，不因 outbox 水位停滞而延迟）；增量位置为 `(txid, id)` 且只读提交水位以下的行（INV-OBS-006），因此乱序提交不造成漏读；即使出现其他原因的漏读，也在一个全量校正周期内补上并留下告警信号。
- **恢复**：自动（全量校正）；差异计数非 0 时按 runbook 排查读取方实现与续传位置。
- **关联**：FR-IAM-008, INV-IAM-003, INV-OBS-006, ADR-0004（补充 0.4.0）。**验证**：AC-IAM-019（REL-T54）。**严重度**：HIGH（若失效则被撤销的会话、用户或 Team 访问在 token 过期前仍被接受且无检测信号）。

### FS-056 长事务或长锁等待使平台事件停滞、续约受阻（0.4.0，REL-069、ARCH-073）
- **触发**：同一 PostgreSQL 实例上其他数据库或运维会话中长时间运行的写事务、遗留的预备事务、平台自身的大事务（如未分批的迁移）；协调写回在等待工作空间行锁时持有租约行的共享锁。
- **检测**：`idekube_db_outbox_watermark_lag_seconds`、`idekube_db_outbox_watermark_blocker_age_seconds`（日志给出阻塞会话的数据库名、应用名与开始时间，不含语句文本）、`idekube_db_session_timeouts_total`、`idekube_db_lease_renew_duration_seconds` 与 `idekube_db_lease_renew_lock_waits_total`；`admin preflight` 报告遗留预备事务与最老事务。
- **期望**：平台自身的连接受 `idle_in_transaction_session_timeout`、`statement_timeout`、`lock_timeout` 约束（配置项 `db.session.*`），批量管理操作每个工作空间一个短事务，迁移按批提交；写回先锁工作空间行、最后一步才读租约行，续约与易主不等待排队中的写回；平台之外的长事务只推迟事件的可见时间（审计外发、通知、用量、路由与状态推送），不丢失，撤销不受影响（同步写入）。平台不要求独占 PostgreSQL 实例，安装文档写明共享实例的影响（NFR-OPS-001）。
- **恢复**：按 runbook 定位并终止阻塞水位的会话、处置遗留预备事务；水位恢复后各消费者自动追上。
- **关联**：ADR-0004（补充 0.4.0）、db spec §4.2/§4.5/§4.6、INV-RT-012。**验证**：AC-OBS-011 (6)、AC-RT-020（写回并发变体）、AC-IAM-019 (3)（REL-T58）。**严重度**：MEDIUM（若失效则单个异常会话即可造成平台级事件停滞或 Shard 租约易主抖动）。

### FS-057 计划内退役停滞，或以断开 Agent 代替退役（0.4.0，REL-070，用户裁决 2）
- **触发**：`DRAINING` 的 Shard 上仍有运行中、owner 反复取消或启动、保留卷的 `FAILED`、保留期内持卷的 `DELETED`、不具备归档前提或重试耗尽的工作空间；运维人员在压力下考虑停止 Agent、等待失联超过 `forceDecommissionAfter` 后强制退役。
- **检测**：`ListShardWorkspaces` 的阻塞原因计数与 `idekube_workspace_shard_retirement_blockers{shard_id, blocker}`；decommission 返回 `SHARD_IN_USE`（带分类计数）；`DRAINING` Shard 的 `AgentUnreachable` 告警附带"这不是退役手段"的说明。
- **期望**：计划内退役总有不丢数据的完成路径：管理员经 `ArchiveShardWorkspaces`（不可由 owner 取消，可先停止运行中的，含保留卷的 `FAILED`）、`RetryArchive`、`PurgeShardDeletedWorkspaces` 迁出，配置 SnapshotStore 解决无归档前提者，`MANUAL_INTERVENTION` 者按 runbook 处置；**人为断开或停止 Agent 不是受支持的退役方式**——强制退役会让全部卷数据丢失，其守卫（失联超过阈值、显式确认）保持不变，只用于 Shard/Cluster 真正丢失；强制退役确认页在 Shard 为 `DRAINING` 时显示将丢失卷数据的工作空间数并指向迁出路径。
- **恢复**：恢复 Agent 连接（若已被断开）后按管理员迁出路径完成；完成后 decommission。
- **关联**：FR-RT-015, FR-WS-006, SM-Shard, SM-Workspace T8/T12/T22/T27, ADR-0018（补充 0.4.0）, UC-026。**验证**：AC-RT-029、AC-WS-029 (3)~(5)（REL-T59）。**严重度**：HIGH（若失效则退役无限期停滞，或诱导丢数据的强制退役）。

## E. 覆盖矩阵

| 失败域 | 场景 | P0 必测 |
|---|---|---|
| 集群/Agent | FS-001, 002, 011, 012, 022, 024, 034~041, 044, 045, 046, 048, 050, 051, 057 | 001, 006, 012, 022, 041, 051（epoch 部分） |
| 实例 | FS-003, 004, 005, 006, 009 | 003, 004, 005, 006 |
| 并发/协调 | FS-007, 008, 023, 026, 027 | 007, 008, 026 |
| 接入/安全 | FS-013, 014, 020, 025, 028, 029, 031, 032, 033, 042, 043, 052, 055 | 013, 014, 028, 031, 042, 043, 052, 055 |
| 存储 | FS-010, 015, 016, 054 | 010 |
| 外部依赖 | FS-017, 018, 019, 021, 030, 047, 049, 053, 056 | 018, 021, 030, 047, 056 |

## F. 开放问题

- OQ-020：**已裁决（decided, 2026-10-10）**——MS-01 拒绝，MS-02 排队（FR-WS-021）。
- OQ-021：**已裁决（decided, 2026-10-10）**——孤儿卷定期 GC（FR-STO-008），防护措施见 FS-012。
- OQ-025：**已裁决（decided, 2026-10-10）**——删除不级联，自底向上。
- OQ-029：**已裁决（decided，0.3.6）**——IdP 重新启用后自动解封 `IDP_DEPROVISIONED` 挂起。
- OQ-031：**已裁决（decided，0.3.6）**——默认 `emptyDir`（FS-013 中 Pod 被删除时未补传事件丢失的残余风险保留，运维手册写明）。
- OQ-053（deferred）：DB 的 RPO/RTO 与 DR 后安全状态重建（FS-051 的推迟部分），随 CRD 决策一并处理。
- OQ-054 / OQ-055（deferred）：已建立连接的撤销（FS-014）；Register 洪泛与 APF 级联、Agent CA 轮换的失败场景待 Supervisor 身份复核后补充。
- OQ-056：只与控制面分区的 leader 的残余风险 R7（FS-035）。
- OQ-044（deferred）：Agent 集群级权限下限随 Supervisor 身份设计复核（影响 FS-031/042）。
- OQ-045：多 Shard 里程碑（默认 MS-03）；开启多 Shard 的退出条件是 FS-034~045 的故障注入通过。
- OQ-039：**已裁决（decided, 2026-10-10）**——含角色管理权的角色不可经 IdP 映射（FS-032 的防护之一）。
