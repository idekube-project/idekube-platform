# ADR-0030：数据库世代与自动恢复处置——以数据库身份检测回退，自动失效短期凭据、回灌撤销、按范围暂停删除

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.0 新增）。落实所有者 2026-10-21 裁决 4（"数据恢复问题：审计事件被删除，可以接受；你有更好的解决数据库恢复流程的方法吗？或许进行一些研究"）与裁决 3（"访问令牌不能出现在事件里，要脱敏"，决策 9）。**取代 [ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md) 决策 4~7**（恢复的分类、四状态恢复模式与 `SUSPECTED`、R0~R6 人工流程与收紧事件重放、恢复后的凭据规则）以及决策 2 表的"本地审计文件与外部审计 Sink 作为重放来源"一行；**修改 [ADR-0027](ADR-0027-resource-gc-deletion-evidence.md) 决策 5**（删除闸门由平台级单行改为按范围的世代对账，见 ADR-0027 补充 0.6.0）。ADR-0022 决策 1~3（不使用 CRD、备份要求、推荐档位与 OQ-066）保持。**0.6.1：决策 1 的触发规则与决策 3 末段的 `admin db expect-switchover` superseded by [ADR-0032](ADR-0032-database-switchover-loss-judgement.md)**（所有者裁决 11：身份变化先自动判定是否可能丢失，无丢失时不吊销会话、不顺延删除）；决策 6 第 1 条与后果中"每次身份变化都重新登录"随之失效；文中"档 B"相关表述按 ADR-0022 补充 0.6.1 改为 deferred；隧道 token 随 ADR-0031 删除。**0.6.1（二）：决策 3 (c) 与决策 6 第 1 条 superseded by [ADR-0033](ADR-0033-admin-initiated-global-relogin.md)**（世代变更不再自动写 `ALL`，改为管理员命令 `admin recovery revoke-sessions`）；补充 0.6.1 中引用 ADR-0032 的各条随 ADR-0032 撤回而失效。**0.6.3：决策 5 中对账期间的 `503 SHARD_RECONCILING` 由 [ADR-0036](ADR-0036-reject-start-before-shard-reconciled.md) 恢复并重新限定范围**（取代 ADR-0033 补充 0.6.1 二的相应一句），决策 6 中"新建：允许"同时取代；决策 9 的"首个实例"（`upstream_token_enc` 解密填入 `Route.upstream_token`）随上游访问令牌删除而失效（ADR-0035 决策 3）；补充 0.6.3：决策 9 的范围扩展到全部持久化数据（REL-092），见文末。**0.6.5：决策 5"未对账的范围"暂停列表中的"无记录实例"一项由 [ADR-0036](ADR-0036-reject-start-before-shard-reconciled.md) 补充 0.6.5 修改**——无记录实例对象的停止与删除是对账步骤本身，不受删除暂停与 `hold_deletions` 约束（卷不动），并有等待上限 |
| 日期 | 2026-10-21 |
| 关联需求 | NFR-OPS-004, FR-ADM-009, FR-STO-009, FR-IAM-008, INV-IAM-003, INV-OBS-006, INV-OBS-007, INV-RT-012, INV-STO-006, INV-STO-007, SM-PlatformRecovery, FS-051, FS-058, AC-ADM-010, AC-ADM-011, AC-NFR-OPS-004 |
| 相关 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md)（outbox 与提交水位，位置增加世代）；[ADR-0013](ADR-0013-idp-one-way-sync.md)（目录同步作为身份状态的事实来源）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（本地审计文件不再是恢复的输入）；[ADR-0018](ADR-0018-shard-unified-partition.md) 补充 0.3.6 §1（epoch 取 `GREATEST`，不变） |
| 上游 | 所有者 2026-10-21 裁决 3、4；产品评审 PR-061/062/063、架构评审 ARCH-083/084/085、可靠性评审 REL-075/076/077/081/083/088/091（2026-10-20） |

## 背景

0.5.0 的恢复流程（ADR-0022 决策 5/6）由运维逐步执行：声明恢复（`begin`）→ 轮换签名密钥并吊销全部会话 → 轮换全部 Shard 的服务凭据并重新部署 Gateway 与 Agent → 从本地审计文件或外部 Sink 重放"收紧"事件 → 目录同步 → 每个 Shard 完整 Resync → 逐项处置 → `complete`。三份评审指出它既复杂又自相矛盾：

- 重放的来源在默认部署中会被流程自己销毁（本地审计文件在 `emptyDir`，R0 先停 server/controller），收紧事件的闭集不完整且靠手写维护（REL-075）。
- R1 到 R2(a) 之间被撤销的会话复活；R2(a) 之后非管理员在整个恢复期间无法登录；R2(b) 立即吊销 Gateway 凭据会中断全部 Shard 的访问（REL-076、PR-061）。
- 时间驱动的策略在回退后的状态上生成新的墓碑，放行后删除用户在恢复点之后保护过的数据（REL-077）。
- `xid8` 位置在恢复后没有定义：逻辑恢复使持久游标越过新写入、Cleanup 删除未投递的审计事件；物理恢复或副本提升使库外持有的位置超前（ARCH-084、REL-081）。
- MS-01 交付 `complete` 却不交付放行检查（PR-063）；恢复点之后创建的工作空间的数据无法交还（PR-062、REL-088）；删除闸门的作用范围互相矛盾（ARCH-085、REL-083）；需要跨团队重新部署每个集群（PR-072）。

### 业界做法调研（2026-10-21）

| 来源 | 做法 | 对本平台的启示 |
|---|---|---|
| etcd 恢复（Kubernetes 的状态存储） | 恢复较旧的快照会让 revision 倒退，控制器的 informer 缓存可能无法正确刷新；`etcdutl snapshot restore --bump-revision <n> --mark-compacted` 让 revision 只增不减，并把旧 revision 标为已压缩，**使全部 watch 终止、客户端重新 list** [Confirmed：etcd 官方 Disaster recovery 文档] | 不要让读取方带着旧位置续传：恢复后给位置加一个只增的"世代"，旧世代的位置一律视为过期并回退到全量快照 |
| PostgreSQL 时间线与 Patroni | 副本提升与归档恢复结束时会开始新的时间线（`pg_control_checkpoint().timeline_id`）；异步模式下的自动故障切换可能丢失最多 `maximum_lag_on_failover` 加最后一个 TTL 内写入的数据，同步模式只提升确认持有全部已提交事务的副本 [Confirmed：Patroni 文档与 GitLab 基础设施 issue] | 数据库身份（系统标识、时间线、数据库 OID）的变化是可以自动检测的"可能回退"信号；即使是计划内切换，读取方重新全量也是安全且廉价的 |
| CloudNativePG | 恢复从不就地进行，而是从备份引导出一个新集群并重放 WAL 到目标点；每次恢复应使用新的 `serverName`，避免新集群覆盖原有的备份数据 [Confirmed：CloudNativePG 文档、Keycloak 部署指南] | 恢复后的数据库应被当作"新的一代"，不能与旧的一代混用位置与备份标识 |
| Keycloak | 管理员可以设置领域级或客户端级的 "not before" 吊销策略，使此前签发的全部 token 失效 [Confirmed：Keycloak CVE-2026-8922/18218 公告中描述的既有功能] | 用一条"在此之前签发的全部无效"的全局撤销代替逐个找回丢失的撤销，并且它与签名密钥轮换效果相同但更简单 |
| HashiCorp Vault 快照恢复 | 恢复必须隔离，否则恢复出的实例会吊销或续租外部系统中仍在使用的凭据；快照之后签发的租约在恢复后无从管理，应用需要重新认证 [Confirmed：Vault Restore SOP 与社区讨论] | 恢复后的状态不能主动删除外部世界中的东西；短期凭据过期 + 重新认证是标准的收口方式 |
| GitLab | 恢复要求相同版本，要求恢复 `gitlab-secrets.json`（否则加密列无法解密），恢复时停止 Puma 与 Sidekiq，事后运行检查任务 [Confirmed：GitLab Restore 文档] | 与本平台的 KEK 要求一致（ADR-0022 决策 2）；没有任何"重放安全事件"的机制 |
| Coder | 没有正式的备份恢复方法，按标准 PostgreSQL 流程 dump/restore 后重启 [Confirmed：Coder 知识库] | 同类 CDE 平台通常只做数据库层恢复；本平台的差异是派生资源（卷、快照对象）不随 DB 回退，需要删除保护 |
| Gitea | `gitea dump` 生成数据库与仓库的归档，恢复为手工流程（未找到更细的官方说明，Unknown） | — |

## 决策驱动因素

1. **不依赖人工步骤作为唯一防线**：数据库被回退后，即使没有人执行任何命令，也不放宽安全状态、不误删数据。
2. **把"回退"统一为一个可自动检测的事件**，而不是由运维判断类别并逐步执行。
3. **用短期凭据的有效期与"之前签发的全部失效"限定复活窗口**，不依赖本地审计文件的重放。
4. **身份状态以 IdP/目录同步为事实来源**；平台内的收紧变更由"仍在运行的读取方持有的撤销条目"回灌补齐。
5. **删除只在本范围完成对账之后恢复**，基于时间的删除期限在回退后顺延。
6. 恢复期间非管理员尽快恢复访问；不要求重新部署任何集群。
7. 简单：不增加新组件，不增加人工必经步骤。

## 决策

### 1. 数据库身份与世代（`db_identity`，db 模块拥有）

- 单行表 `db_identity`：`system_identifier`、`timeline_id`、`database_oid`、`generation`（只增的整数）、`changed_at`、`change_reason`、`heartbeat_at`、`restore_point_estimate`、`lost_window_estimate`、`deletion_not_before`、`hold_deletions`。
- **身份检测**：平台的每条新数据库连接在交给连接池使用之前（连接建立钩子）读取实时身份：`pg_control_system().system_identifier`、`pg_control_checkpoint().timeline_id`、当前数据库的 `pg_database.oid` [Assumption A-018：平台数据库角色可执行 `pg_control_system()`/`pg_control_checkpoint()`，验证方式为 `admin preflight` 以 `has_function_privilege` 检查；不可执行时只依靠决策 2 的迹象检测并告警]，与 `db_identity` 中记录的身份比较；不同 → 在同一连接上执行**世代变更事务**（决策 3），提交后连接才可用。条件更新 `WHERE (system_identifier, timeline_id, database_oid) IS DISTINCT FROM (:live…)` 使多个副本并发检测时只有一个生效。
  - 物理 PITR、从备份恢复、副本提升（含计划内切换）：时间线变化；
  - 逻辑恢复到新集群或新数据库（`pg_dump`/`pg_restore`、迁移到托管 PostgreSQL）：系统标识或数据库 OID 变化；
  - 同一数据库内的原地逻辑恢复（如 `pg_restore --clean`）与文件系统快照恢复：身份可能不变，由决策 2 的迹象与运维的显式声明（决策 7）覆盖。
- **心跳与恢复点估计**：`global_lease` 持有者每 `db.identity.heartbeatInterval`（默认 30 s [Assumption，A-012]）更新 `heartbeat_at`；世代变更时 `restore_point_estimate = heartbeat_at`、`lost_window_estimate = now() − heartbeat_at`（包含停机时间，是丢失窗口的上界）。运维显式声明时以声明的恢复点为准。

### 2. 位置带世代；回退迹象只作为世代变更的另一个触发

- 全部增量位置由 `(txid, id)` 改为 **`(generation, txid, id)`**：outbox 与 `revocations` 增加列 `generation`（默认值取当前世代），按三元组排序；提交水位片段改为 `generation < :current OR txid < pg_snapshot_xmin(pg_current_snapshot())`；对外不透明的续传标记（`resume_token`）编码三元组。
- **广播读取者**（`WatchRoutes`、`WatchRevocations`、SSE、server 撤销缓存）：位置的世代低于当前世代 → `ErrPositionExpired`，回退到全量快照（与 etcd 的 `--mark-compacted` 同理）。
- **持久游标**（`audit.dispatcher` 等）：按三元组顺序继续读取——先读完旧世代中游标之后的行，再读新世代的行，因此逻辑恢复后新写入的事件不会被越过（ARCH-084 (1)）。
- **同一世代内的超前位置**（身份未变的原地恢复）：任何读取方的位置满足 `txid ≥ pg_current_xact_id()`（同一世代内不可能出现）→ 拒绝续传并回退到全量快照，同时触发世代变更（迹象 `POSITION_AHEAD`）；`Cleanup` 在任何持久游标处于这种状态时不运行（失效安全）。库内游标与库内事务号的比较不再作为迹象（二者一起回退，REL-081 (b)）。
- **其余触发世代变更的迹象**（闭集，强证据）：`EPOCH_REGRESSION`（Agent `Hello.last_known_epoch` 大于 DB 中该 Shard 的 epoch）。`UNRECORDED_AFTER_HWM`（无记录且晚于对应 ID 高水位的卷、实例或快照对象）是中等证据：只对**首次登记**的对象产生，对已登记或已处置的记录不再产生（REL-081 (c)）；它不触发世代变更，只以最高优先级告警并在报告中列出（对象本身按 ADR-0027 永不自动删除），运维确认后以决策 7 声明。

### 3. 世代变更时的自动处置（一个事务，在任何请求被服务之前）

| # | 处置 | 作用 |
|---|---|---|
| a | `generation = generation + 1`，记录身份、原因、恢复点与丢失窗口估计 | 全部旧位置失效（决策 2） |
| b | `leases` 与 `shard_leases` 的 `expires_at = now()`（epoch 不重置，下次获取取 `GREATEST`，INV-RT-012） | 恢复点时刻的持有者记录不会被误认为仍有效 |
| c | 写一条全局撤销条目（种类 `ALL`，`issued_before = now()`）：使此前签发的**全部会话（含刷新）、工作空间访问 token、隧道 token** 失效；不影响 PAT 与 Agent/Gateway 的长期服务凭据；不关闭已建立的连接 | 恢复点之后被撤销的会话与短期 token 全部无法复活——没有 0.5.0 的 R1→R2(a) 窗口（REL-076 (a)），也不需要轮换签名密钥 |
| d | `deletion_not_before = now() + lost_window_estimate + db.recovery.deletionGrace`（默认 72 h [Assumption]） | 全部**基于时间**的删除与墓碑生成（决策 5）在此之前不执行 |
| e | 每个 Shard 与每个 SnapshotStore 的"已对账世代"低于当前世代 | 该范围的自动删除与基于"缺失"的判定暂停，直到它完成一次完整列举（决策 5） |
| f | 告警级审计 `platform.db.generation_changed{reason, previousIdentity, identity, restorePointEstimate, lostWindowEstimate}`；平台管理员收到控制台横幅与邮件 | 可见性 |

之后（不在同一事务中，由 `global_lease` 持有者异步执行）：对每个声明 `directorySync` 的 IdP 立即执行一次完整目录同步（ADR-0013；IdP 管理的用户的挂起、注销与组映射由此恢复）；生成恢复报告（决策 8）。

计划内切换（档 B 的同步副本）也会改变时间线并触发上述处置，代价是全体用户重新登录一次。部署方可在计划内切换前执行 `admin db expect-switchover --within <时长>`（P1）：在该时间内发生的、只有时间线变化、没有任何迹象、`lost_window_estimate` 不超过 `db.identity.heartbeatInterval` 的世代变更跳过 (c) 与 (d)。

### 4. 撤销回灌（取代收紧事件重放）

- 世代变更后，每个仍在运行的读取方——Gateway 认证插件与 server 副本的撤销缓存——在收到新世代的全量快照时，把自己持有、但不在快照中的撤销条目（`revoked_at ≥ restore_point_estimate − 2 × heartbeatInterval`）视为**丢失的撤销**：继续在本地执行它们直到其自然过期，并经 `GatewayService.ReportLostRevocations`（Gateway，principal `GATEWAY`）或进程内接口（server）提交。
- server 在世代变更后的 `db.recovery.reapplyWindow`（默认 1 h）内接受这些提交：只接受撤销类条目（种类 `session`/`pat`/`user`/`user_team`/`team`/`workspace`），以条目 ID 去重，经 iam 的 `RevocationWriter` 重新写入；`pat` 与 `session` 种类同时把对应的 PAT 或会话置为已撤销。撤销只会拒绝访问，因此即使来源不可信，最坏结果是多拒绝（拒绝服务），不会放宽任何访问。每条回灌写审计 `iam.revocation.reapplied`。
- **需复核的主体**：`user`、`user_team`、`team` 种类的回灌条目意味着丢失窗口内发生过挂起、注销、成员移除、角色撤销或 Team 级授权收紧，而这些状态本身（用户行、成员行、角色绑定）已随回退恢复为旧值；报告把这些主体列为"需复核"，平台管理员收到通知，逐个确认或重新执行。IdP 管理的用户由目录同步自动纠正。
- 保留期之外（`lost_window_estimate` 大于撤销条目保留期 `gateway.revocationRetention`，默认 48 h）或读取方都已重启时，回灌不完整：告警明确提示"建议执行 `admin recovery begin --revoke-all-pats`"（决策 7）。
- 不再需要本地审计文件或外部 Sink 作为恢复输入（REL-075 的来源缺口与闭集维护问题不再存在）；配置了外部 Sink 时，`admin recovery report --audit-export <文件>` 只**列出**恢复点之后的授权与身份事件供人工核对，不自动重放。

### 5. 删除的暂停范围与基于时间的期限（取代 ADR-0027 决策 5 的平台级闸门）

- **按范围对账**：每个 Shard（`shards.reconciled_generation`，runtime 拥有）与每个 SnapshotStore（`snapshot_stores.reconciled_generation`，storage 拥有）记录已对账的世代。一个范围在当前世代下完成一次**完整列举**（Shard：Agent 的完整 Resync；Store：`snapshots/` 与 `orphans/` 前缀的完整列举，ADR-0027 决策 3 的完整性规则）后，自动写入当前世代。
- **未对账的范围**：不执行任何自动删除（卷、快照对象、保存对象、未完成上传的中止、无记录实例），不执行基于"缺失"的推进（`DELETING → DELETED`、`RESOLVED`、T28 `VolumeLost`）——这些都要求当前世代的完整列表；工作空间在该 Shard 上的启动与恢复返回 `503 SHARD_RECONCILING`（可重试，通常为分钟级）。
- **不受暂停约束**：已是终态的实例的残留对象与其附属 Secret（有墓碑、不承载持久数据，且 Secret 承载凭据，尽快删除更安全；INV-RT-002）；实例丢失的判定 T9（不删除任何数据）。
- **基于时间的删除与墓碑生成**：T22 的保留期清除、用户快照过期、`FAILED` 快照保留期、孤儿记录的宽限、保存对象的保留期——执行者除了自己的期限，还要求 `now() ≥ deletion_not_before`。这样，回退后的状态上不会立即生成新的墓碑；用户在丢失窗口内做过的恢复删除、设置 `retain` 或延长保留，在顺延期内可以重新执行（报告列出期限被顺延的对象，REL-077）。
- **检查时点**：每次 Provider 或 Store 的删除调用（含重试）之前，以独立的短事务读取当前世代、`deletion_not_before`、`hold_deletions` 与本范围的已对账世代；不满足 → 不发调用，`DELETING` 退回 `DETECTED`（ADR-0027 补充 0.6.0）。世代变更时已在进行中的调用（每个执行者至多一个）照常完成——它们都有墓碑。
- 运维需要更长的人工核对时，以 `admin recovery hold --reason` 设置 `hold_deletions`，全部范围暂停自动删除，直到 `admin recovery release`。

### 6. 恢复期间的可用性（取代 OQ-067 的默认）

- 不拒绝登录：世代变更事务提交后，新签发的会话与 token 的 `iat` 都晚于全局撤销条目，立即可用。非管理员只需重新登录一次。
- 已建立的连接（IDE、SSH、隧道）不被关闭（全局撤销条目不作用于会话守卫，ADR-0029 决策 5）；新连接需要新的工作空间访问 token，即重新登录后可用。
- 新建工作空间：允许（调度优先选择已对账的 Shard）。启动与恢复：所绑定 Shard 已对账即允许；带 `RecoveryReviewRequired` 的工作空间仍被拒，直到管理员处置（决策 8）。
- Agent 与 Gateway：不需要重新部署或轮换凭据。恢复点之后轮换过的服务凭据在 DB 中不存在，持有者认证失败——此时只影响该 Shard，按既有的 `regenerate-shard-registration-token` 与 `rotate-gateway-credential` 处置（runbook）；恢复点之后被吊销的服务凭据会复活，运维已知存在这类吊销时（例如因泄漏而吊销）按 runbook 重新吊销。

### 7. 运维的显式声明（回退到旧状态时使用，不是必经步骤）

`idekube-platform admin recovery begin --restore-point <RFC3339> --reason <文本> [--revoke-all-pats | --keep-pats] [--hold-deletions]`（平台侧运维子命令，写 L0，FR-ADM-008）：

- 未发生世代变更时（原地恢复、身份未变）立即执行一次世代变更（决策 3），原因为 `DECLARED`；已发生时只更新恢复点（覆盖估计值并重算 `deletion_not_before`）。
- `--revoke-all-pats`：全部 PAT 失效，由用户重建。`lost_window_estimate` 大于撤销条目保留期时，命令要求显式二选一。
- `--hold-deletions`：同 `admin recovery hold`。
- 其他子命令：`report`（只读）、`hold`/`release`、`dismiss-evidence <id> --reason`（确认某条中等证据为误报）。0.5.0 的 `replay`、`complete` 与 `--waive-replay` 删除。

### 8. 报告与交还路径

- `admin recovery report` 与控制台的恢复页列出：世代变更历史与估计的恢复点、回灌的撤销与需复核的主体、尚未对账的 Shard 与 Store、世代变更时处于 `DELETING` 的记录（REL-083 (2)）、期限被顺延的对象、无记录的卷与快照对象、带 `RecoveryReviewRequired` 的工作空间、可选的外部审计导出清单，以及一份"恢复点之后可能丢失的管理员收紧变更"核对清单（下一条）。
- **`RecoveryReviewRequired`**（不变）：无记录的卷或快照对象指向一个仍存在的工作空间时加在该工作空间上，只阻止它的启动，由管理员收养或确认保留后清除。
- **恢复点之后创建的工作空间的交还**（PR-062、REL-088）：无记录的卷或归档快照对象指向一个 DB 中**不存在**的工作空间时，管理员可"收养并重建"：以标签中的工作空间 ID 新建工作空间记录（ID 从未在 DB 中出现过，不违反"ID 不复用"）、Team 取标签（须仍存在且 `ACTIVE`）、owner 取标签 `idekube.io/owner-id`（卷与快照对象元数据自 0.6.0 起写入；须仍是该 Team 成员，否则由管理员指定）、设置取 Team 默认、`source = NONE` 且内容已初始化；卷的情形为 `STOPPED`，归档快照的情形为 `ARCHIVED`；owner 经邮件收到"您的工作空间在数据库恢复后已被找回"（FR-OBS-010）。P1（MS-02）；MS-01 中作为已知限制，runbook 给出数据导出步骤。

### 9. 事件与 outbox 中不含凭据（所有者裁决 3）

- 任何领域事件、审计事件与 outbox 载荷都不得包含令牌或其他凭据的明文（上游访问令牌、会话与工作空间访问 token、PAT、服务凭据、注册令牌、git/SCM 凭据、secret 环境变量值、预签名 URL、私钥）；需要凭据的消费者在处理时从其拥有者的加密存储读取。新增 INV-OBS-007 与常设检查：proto 中标注 `x-idekube-secret` 的字段不得出现在任何事件消息中（traceability §6）。
- 首个实例：`route.upsert` 只携带路由的非机密字段；`WatchRoutes` 的处理器（server，持有 KeyProvider）在发送全量快照与增量时从 `workspace_instances.upstream_token_enc` 解密并填入 `Route.upstream_token`（ARCH-083）。

### 10. 逻辑恢复（`pg_dump`/`pg_restore`）的支持

- **支持**。世代机制使逻辑恢复与物理恢复走同一条路径：恢复到新集群或新数据库时系统标识或数据库 OID 变化，自动触发世代变更；旧世代的 outbox 行按三元组排序在前，持久游标不会越过新写入。
- 前提与限制（写入安装文档）：恢复到新的数据库（或新集群）；KEK 与备份对应（不变）；RPO 等于 dump 的间隔（通常远大于 PITR，属于"回退到旧状态"，建议同时执行决策 7 的显式声明）；原地 `pg_restore --clean` 不被身份检测覆盖，**必须**执行 `admin recovery begin`。这是推荐而非取舍，不登记 OQ。

### 11. 已接受的风险（所有者 2026-10-21 裁决 4："审计事件被删除，可以接受"）

- 数据库回退会丢失恢复点之后提交的审计事件（`audit_events` 与尚未投递的 outbox 审计行）；运行中的进程的本地审计文件可能仍保留其中一部分，但平台不再把它们作为恢复输入，也不承诺补齐。评审指出的"恢复后游标停滞导致审计行被 Cleanup 删除"（ARCH-084 (1)）由决策 2 的世代排序与 Cleanup 失效安全消除；仍可能残留的审计缺口按所有者裁决作为已接受风险记录，不再作为发现跟踪。
- 平台内（非 IdP 管理）的收紧变更在丢失窗口内复活、而对应的撤销条目也已不在任何读取方中（窗口超过保留期或读取方均已重启）时，只能靠人工复核；见 OQ-081。不产生撤销条目的收紧变更同样属于这一类（REL-075 (b) 列出的类别）：SSH 公钥删除、端口可见性收窄、模板版本撤回与模板弃用、Team 允许列表收窄、secret 环境变量与用户级机密的删除或轮换、SCM 授权断开、IdP 配置收紧、Shard 的 `cordon`；报告把这些类别列为核对清单（配置了外部 Sink 时附上恢复点之后的相关审计事件），由平台管理员与当事人重新执行。其中模板版本撤回影响面最大：撤回的版本在回退后重新为 `ACTIVE`，核对清单把"恢复点之后发布或撤回过的模板版本"放在首位。

## 与 0.5.0 方案的对比

| 方面 | 0.5.0（ADR-0022 决策 4~7） | 0.6.0（本 ADR） |
|---|---|---|
| 是否需要人工才能保证安全 | 是：`begin` → 轮换 → 重放 → 处置 → `complete`；漏做任何一步都可能放宽安全状态 | 否：世代变更在任何请求被服务之前自动完成；人工只用于"回退到旧状态"的显式声明与复核 |
| 回退检测 | 迹象 → `SUSPECTED`（只关删除闸门） | 数据库身份变化或强证据 → 自动世代变更（一次完整处置） |
| 会话复活窗口 | R1 到 R2(a) 之间无上限 | 无：全局撤销条目与世代变更同一事务 |
| 恢复期间非管理员的访问 | 拒绝登录直到 `complete`（取决于人工处置速度） | 重新登录即可；只有未对账 Shard 上的启动短暂返回 503 |
| 收紧状态的恢复 | 从本地审计文件或 Sink 重放手写闭集；默认部署中来源会被流程自身销毁 | 短期凭据一律失效 + 仍在运行的读取方回灌撤销条目 + IdP 目录同步；剩余部分列为需复核的主体 |
| 服务凭据 | 全部轮换，需要逐个集群重新部署（跨团队协调） | 不需要；只处置受影响的个别 Shard |
| 删除保护 | 平台级闸门到 `complete`；时间驱动的墓碑在放行后删除用户数据 | 按 Shard/Store 对账后自动恢复；基于时间的删除统一顺延到 `deletion_not_before` |
| 位置与游标 | `(txid, id)` 在恢复后无定义；逻辑恢复导致审计丢失 | `(generation, txid, id)`；旧世代位置一律回退到全量；持久游标按序继续 |
| 逻辑恢复 | 未定义 | 支持，走同一路径 |
| 状态机 | 四状态 + 七个子命令 | 两状态（`NORMAL`/`RECONCILING`，见 SM-PlatformRecovery）+ `hold` 标记；子命令 `begin`/`report`/`hold`/`release`/`dismiss-evidence` |
| MS-01 的范围 | 交付 `complete` 却不交付放行检查（PR-063） | MS-01 交付身份检测、世代变更与按范围暂停（全部自动，无放行步骤）；回灌与收养重建在 MS-02 |

## 后果

- 正面：评审指出的复活窗口、恢复期间的长时间不可用、重放来源缺失、时间驱动的误删、位置语义未定义、跨团队重新部署都不再存在；大多数恢复不需要人工操作；故障切换与 PITR 到故障前（丢失窗口为秒到分钟）和回退到旧状态（小时到天）使用同一机制，后者只多一次显式声明。
- 负面：每次数据库身份变化（包括计划内切换）都让全体用户重新登录一次（可经 `expect-switchover` 避免）；基于时间的删除在每次世代变更后至少顺延 `deletionGrace`（存储成本短期上升）；回灌依赖读取方在恢复期间仍在运行，窗口超过撤销保留期时不完整；新增一列世代与一个连接建立钩子。
- 需同步的工件：NFR-OPS-004、FR-ADM-009、FR-STO-009、FR-IAM-008、INV-IAM-003、INV-OBS-006、INV-OBS-007（新增）、INV-STO-006/007、INV-RT-002、SM-PlatformRecovery（改写）、SMR-10、domain-model（PlatformRecovery、OrphanVolume 标签）、db spec §3/§4.1/§4.3/§4.7 与 interfaces、identity spec（`ALL` 撤销种类、回灌）、gateway spec/interfaces（`ReportLostRevocations`、续传标记）、storage spec §5.3/§5.5/§5.6、workspace spec（T22 的期限、`SHARD_RECONCILING`）、data-flow §13、UC-032、AC-ADM-010/011、AC-NFR-OPS-004、FS-051/058、T-BASE-13、README OQ-066/067/081。

## 补充（0.6.1）：自动的无丢失判定、档 A 与隧道 token 的删除

- **决策 1 的触发规则**（所有者裁决 11，ADR-0032）：身份检测仍在连接建立时进行，但检测到不同之后不再直接执行世代变更事务，而是先按 ADR-0032 决策 3~4 判定。判定为 `LOSSLESS` 时只执行世代变更中不影响用户的部分：世代加 1，读取方回到全量快照，对账世代随之前移；不执行决策 3 的 (b)(c)(d)(e)。判定为 `POSSIBLE_LOSS` 时执行决策 3 的全部处置。强证据（决策 2）仍直接触发完整处置。
- **决策 3 末段删除**：`admin db expect-switchover` 及"计划内切换（档 B 的同步副本）也会……全体用户重新登录一次"的表述作废。计划内切换是否无丢失由 ADR-0032 逐次自动判定，不需要运维登记。
- **决策 6 第 1 条的更正**："非管理员只需重新登录一次"只适用于判定为可能丢失的身份变化；判定为无丢失时用户不受影响（判定窗口内写 API 返回 `503 DB_IDENTITY_CHANGING`，至多 30 s）。
- **档位**（所有者裁决 12，ADR-0022 补充 0.6.1）：采用档 A；文中"档 B 的同步副本"等表述只作为历史背景，档 B deferred。
- **决策 3 (c) 的范围**：隧道 token 随 tunnel 模式删除（ADR-0031），全局撤销条目作用于会话（含刷新）与工作空间访问 token。
- **对比表"每次数据库身份变化都让全体用户重新登录"**（后果·负面）更正为：只有判定为可能丢失的身份变化才让全体用户重新登录一次；误判方向只会是"多一次重新登录与删除顺延"。

## 补充（0.6.1 二）：撤回自动会话作废（ADR-0033）

- 补充 0.6.1 第 1~3 条（无丢失判定、`DB_IDENTITY_CHANGING`）随 ADR-0032 撤回而失效；身份不同即执行世代变更事务（决策 1 原文），但事务内不再写全局撤销条目（决策 3 (c) 删除）。
- 决策 3 末段 `expect-switchover` 仍删除；全员重新登录改为管理员显式执行 `admin recovery revoke-sessions` 或 `admin recovery begin --revoke-sessions`（ADR-0033 决策 3）。
- 决策 6 第 1 条改为：世代变更后用户不需要重新登录。

## 补充（0.6.3）：任何持久化的数据都不含凭据明文（REL-092）

- 决策 9 与 INV-OBS-007 的范围从"领域事件、审计事件与 outbox 载荷"扩展为**任何持久化的数据**：DB 的任何列（含命令日志 `runtime_commands.payload`/`result`、`workspace_instances.resolved_config`、幂等响应缓存）、进程日志与审计文件。数据进入 WAL、WAL 归档与备份，而这些介质的保管面通常比 KEK 更广（档 A 的 PITR 归档）。
- **命令日志**：控制面写入 `runtime_commands` 前，以由 proto 生成的脱敏函数清除全部标注 `x-idekube-secret` 的字段（`WorkspaceSecrets` 的全部字段、`pull_credentials`、`ssh_host_key`、预签名 URL），只保留"字段存在"与机密的版本号；发送给 Agent 的命令仍在发送时从加密列解密填入（与 `WatchRoutes` 同一模式）。换主后不重放命令日志（runtime spec §5.1 不变），因此命令日志不需要机密。
- **proto lint**：标注 `x-idekube-secret` 的字段不得出现在任何会被持久化的消息中——`events.proto`、命令日志的存储形式与 `resolved_config`；日志处理器对 proto 消息一律经同一脱敏函数输出。
- **常设检查**（traceability §6）的检索范围扩展到 04 层全部表定义与日志字段；REL-T79 的哨兵检索覆盖 `pg_dump`、WAL 归档与本地审计文件。
