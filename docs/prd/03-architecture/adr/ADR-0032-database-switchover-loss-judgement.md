# ADR-0032：数据库身份变化的自动无丢失判定——计划内切换不吊销会话

| 项目 | 值 |
|---|---|
| 状态 | **superseded by [ADR-0033](ADR-0033-admin-initiated-global-relogin.md)**（0.6.1 撤回，不随 0.6.6 批准；原为 proposed，0.6.1 新增）。落实所有者裁决 11（0.6.1）："手动切换不应该要求吊销用户重新登陆；让平台自动判断"。**取代** [ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md) 决策 1 中"身份不同 → 执行世代变更事务"的触发规则（改为先判定，见决策 4），以及决策 3 末段的 `admin db expect-switchover`（删除）；ADR-0030 决策 6 第 1 条与"后果"中"每次数据库身份变化都让全体用户重新登录"一句随之失效。ADR-0030 的其余决策不变：判定为"可能丢失"时的处置就是 ADR-0030 决策 3。**0.6.1：整体 superseded by [ADR-0033](ADR-0033-admin-initiated-global-relogin.md)（撤回，所有者裁决 13）**；本文仅作为决策历史保留，其机制不实施 |
| 日期 | 2026-10-22 |
| 关联需求 | NFR-OPS-004, FR-ADM-009, INV-OBS-006, INV-OBS-008, INV-IAM-003, SM-PlatformRecovery, AC-ADM-010, AC-ADM-012, AC-NFR-OPS-004, FS-051, FS-066 |
| 相关 | [ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md) 补充 0.6.1（采用档 A，档 B deferred）；[ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md)（无状态控制面：全部写入者都是平台自己的进程） |
| 上游 | 所有者裁决 11、12（0.6.1） |

## 背景

ADR-0030 把数据库身份（系统标识、时间线、数据库 OID）的任何变化都当作"可能回退"：世代变更时写入全局撤销条目（全体用户重新登录）、顺延基于时间的删除、全部范围重新对账。计划内切换（Patroni `switchover`、CloudNativePG 切换主库、手工提升已追平的副本）同样会产生新的时间线，因此也会让全体用户重新登录。0.6.0 提供了 `admin db expect-switchover`，要求运维在切换前手工登记。所有者裁决不应要求运维登记，也不应在没有数据丢失时吊销会话，而应由平台自动判断。

所有者同时裁决只采用档 A（定期备份 + WAL 归档 PITR，ADR-0022 补充 0.6.1），因此判定必须在**没有同步备库**的部署中成立，例如异步副本被提升、Patroni 计划内 switchover。

### 调研（2026-10-22）

| 来源 | 内容 | 对判定的意义 |
|---|---|---|
| PostgreSQL 文档：系统信息函数 | `pg_current_xact_id()` 返回当前事务的 64 位 ID（`xid8`，安装期内不回绕）；`pg_xact_status(xid8)` 报告近期事务是 `committed`、`aborted` 还是 `in progress`，过旧时返回 NULL，文档举例的用途正是"COMMIT 进行中断开连接后判断事务是否已提交"；文档未写权限要求 [Confirmed：文档内容] | 平台可以在新主库上逐个确认自己的事务；但新主库被提升后会从自己的 `nextXid` 起重新分配事务号，**丢失的事务号可能被新事务复用**，因此只凭事务号判断"已提交"会误判（决策 2 改用平台自己的计数行） |
| PostgreSQL 文档：恢复信息函数 | `pg_last_wal_replay_lsn()` 与 `pg_last_xact_replay_timestamp()` 在恢复结束后保持为恢复期间最后应用的位置与时间；服务器未经恢复正常启动时返回 NULL；不是超级用户专用 [Confirmed：文档内容] | 新主库能报告"切换点"，但新主库重启后就变为 NULL；LSN 只能与平台自己采样的提交位置比较，而采样无法覆盖每一次提交（见下文） |
| PostgreSQL walsender 关闭流程（2017 年提交 c6c3334） | 关闭检查点完成后，walsender 发送剩余 WAL（含关闭检查点记录），等它被复制到备库后才退出；2013 年的讨论曾指出更早版本不等待；官方文档没有写明这一保证 [二手资料：提交说明与邮件列表；不是文档承诺] | 正常关闭主库后切换，一般不丢数据；但平台不能把它当作前提，因为异常关闭、`switchoverDelay` 超时后的立即关闭、备库断开都会打破它 |
| Patroni 文档：复制模式 | 异步模式下故障切换最多丢失 `maximum_lag_on_failover` 字节；同步模式只提升确认持有全部已提交事务的备库；仍可手工强制切换而丢数据 [Confirmed：Patroni 文档] | HA 工具的状态只给出上界或依赖配置，不能逐次证明"这一次没有丢" |
| CloudNativePG 文档：故障切换 | 快速关闭成功时服务中断但不丢数据；快速关闭超时（`switchoverDelay`）后立即关闭会停止 WAL 写入，可能丢数据；只有 quorum 故障切换能确认被提升的实例持有全部同步提交的数据 [Confirmed：CloudNativePG 1.28 文档] | 同一个"切换"操作可能丢也可能不丢，取决于运行时情况，必须逐次判定 |
| `pg_stat_replication` | 主库上每个备库的 `sent/write/flush/replay_lsn` 与 `sync_state`；其他角色的行需要 `pg_read_all_stats`（`pg_monitor`）才能看到 LSN 列 | 只能在旧主库存活时采样，最后一次采样之后的提交无法覆盖；旧主库宕机后无从读取。不作为判据 |

结论：HA 工具、PostgreSQL 的复制视图和 LSN 采样都只能在"旧主库正常关闭且备库收到了全部 WAL"时间接成立，无法逐次证明。能逐次证明"没有丢失已提交数据"的，只有**平台自己对自己写入的记账**：数据库的全部写入者都是平台自己的进程（ADR-0004），每个写入者都知道自己最后一次成功提交了什么，只要新主库上能找到这些提交，并且能证明不存在已经消失、未被统计的写入者，就没有丢失。

## 决策驱动因素

1. 计划内切换、已追平副本的提升：不吊销会话、不顺延删除、不需要人工操作。
2. 失效安全：任何一项无法证明，都按"可能丢失"执行 ADR-0030 决策 3 的完整处置。
3. 不依赖特定 HA 工具（Patroni、CloudNativePG、托管服务）或额外的数据库权限；只依赖 PostgreSQL 的普通读写。
4. 只有档 A（无同步备库）时同样成立。
5. 开销小，不改变业务事务的语义。

## 决策

### 1. 写入者登记（`db_writers`，db 模块拥有）

- **写入者**：任何对平台数据库执行写事务的进程（server、controller、写 L0 的 `admin` 子命令）。Agent 与 Gateway 不直连数据库，不是写入者。
- 表 `db_writers`：`writer_id`（每次登记新生成）、`kind`、`registered_at`、`renewed_at`、`lease_expires_at`、`acked_by`、`acked_at`、`deregistered_at`。
- **登记**：进程首次写入前插入自己的行（`lease_expires_at = now() + db.writers.leaseDuration`，默认 60 s [Assumption：长于常见计划内切换的写入中断时间，以 AC-ADM-012 校准]），并 `NOTIFY idk_writer_registered`。
- **确认（ack）**：登记的行在被**另一个**租约有效的写入者确认（`acked_by = 对方`）之前，该写入者不得执行任何其他写事务。在线的写入者收到通知后立即确认（在一个写事务中设置 `acked_by`），并在每次续约时顺带确认尚未确认的行。如果确认时不存在其他租约有效的写入者（单副本部署、或全部其他写入者都已失效），写入者在同一事务中确认这一点后自我确认（`acked_by = 自己`）。
- **续约与自我隔离**：每 `leaseDuration / 3` 续约一次（`renewed_at`、`lease_expires_at`）；距上次续约的**开始**超过 `leaseDuration − db.writers.fenceMargin`（默认 5 s）仍未续约成功时，写入者停止发起写事务（自我隔离）。之后要恢复写入，必须以新的 `writer_id` 重新登记。
- 正常退出时设置 `deregistered_at`；`global_lease` 持有者删除租约过期超过 24 h 的行。

### 2. 写入计数（`db_write_seq`）与写入者自己的证据

- 表 `db_write_seq(writer_id, slot, seq)`：写入者连接池中的每条连接对应一个 `slot`。db 模块的写事务包装（`WithTx`）在每个写事务中执行一次 `UPDATE db_write_seq SET seq = seq + 1 WHERE writer_id = $1 AND slot = $2 RETURNING seq`。一条连接同一时刻只运行一个事务，因此不产生行锁争用。
- 写入者在内存中为每个 `slot` 记住：已确认提交的最大 `seq`（COMMIT 返回成功）；结果不确定的 `seq`（COMMIT 期间连接断开）；以及这些提交所在的数据库身份与世代。
- 用计数行而不是 `pg_xact_status`：新主库会复用丢失的事务号，一个丢失的事务号可能被新事务"提交"，造成误判（调研表第 1 行）；计数行的值只会被它的拥有者推进，而判定完成之前没有任何写入者在新主库上写它（决策 3）。

### 3. 检测与判定窗口

- 身份检测不变（ADR-0030 决策 1：连接建立钩子比较系统标识、时间线、数据库 OID）。发现不同后，该进程**不在新主库上执行任何业务写事务**，直到本次身份变化判定完成。面向用户的 API 返回 `503 DB_IDENTITY_CHANGING`（可重试，至多 `db.identity.judgementWindow`，默认 30 s [Assumption]）；Gateway 以缓存继续服务（与控制面不可达相同），Agent 重试。
- 每个检测到变化的写入者在新主库上写入一条**报告**（`db_writer_reports`；报告写入不推进 `db_write_seq`）：`writer_id`（含此前自我隔离而重新登记的全部 `writer_id`）、各 `slot` 的已确认 `seq` 与不确定 `seq`、这些提交所在的身份与世代、自登记以来租约是否从未中断（`lease_continuous`）。
- 判定由持有判定咨询锁的进程执行：全部预期写入者都已报告，或判定窗口到期，以先到者为准。预期写入者是新主库上 `deregistered_at IS NULL` 且 `lease_expires_at ≥ max(renewed_at) − db.writers.clockMargin`（默认 2 s）的写入者，其中 `max(renewed_at)` 是新主库上可见的最后一次续约时间。

### 4. 判定规则（全部成立才是"无丢失"）

| # | 条件 | 不成立的典型原因 |
|---|---|---|
| a | 系统标识与数据库 OID 与记录相同，时间线大于记录值，且 A-018 的身份函数可执行 | 从备份恢复到新集群、逻辑恢复、权限不足 |
| b | 每个预期写入者都已报告；每个报告者的 `writer_id` 都在新主库的 `db_writers` 中且已确认 | 有写入者在切换前后宕机；有写入者在切换点之后才登记（登记本身就丢了） |
| c | 每份报告中的提交身份与世代等于新主库记录的身份与世代 | 旧主库上发生过、但新主库上不存在的世代变更 |
| d | 每个 `slot`：新主库上的 `seq` ≥ 报告的已确认 `seq`；对不确定的 `seq`，新主库上的 `seq` ≥ 它 | 旧主库上已提交、未复制到新主库的写入 |
| e | 至少一个报告者是**见证者**：在新主库上已登记且已确认，`lease_continuous = true` | 全部写入者都在切换期间重启或自我隔离（例如数据库写入中断超过 `leaseDuration`） |
| f | 判定窗口内没有收到强证据（`POSITION_AHEAD`、`EPOCH_REGRESSION`，ADR-0030 决策 2） | 库外读取方持有新主库上不存在的位置 |

**为什么这足以证明没有丢失**：设旧主库在切换点之后还提交了写入。提交它的写入者如果仍在运行，会在报告中给出更大的 `seq`，条件 d 不成立。如果它已经宕机，它在写入前必须已被确认，确认它的是另一个写入者 v。若这次确认在切换点之前，该写入者就在新主库的登记中；它在切换点附近仍在续约，因此是预期写入者却没有报告，条件 b 不成立。若确认在切换点之后，v 本身在切换点之后提交过写入：v 仍在运行则条件 d 不成立，v 已宕机则对 v 重复同一论证。登记时间沿这条链严格递减，链会终止：要么终止于一个在切换点之前登记、因此被条件 b 或 d 抓住的写入者，要么终止于一个在切换点之后自我确认的写入者。后一种情况只可能发生在当时没有其他租约有效的写入者时，而见证者在整个切换期间租约有效，两者矛盾，因此条件 e 不成立。这条推理只依赖平台自己的写入路径，与 HA 工具和复制方式无关。

### 5. 两种结果

- **无丢失**（`LOSSLESS`）：执行世代变更中不影响用户的部分——世代加 1，原因 `IDENTITY_CHANGED_LOSSLESS`（旧位置失效，广播读取者回到全量快照，ADR-0030 决策 2），记录新身份；已对账世代等于旧世代的 Shard 与 SnapshotStore 在同一事务中更新为新世代（不需要重新对账）；审计（信息级）`platform.db.identity_changed{classification: LOSSLESS, writers, witness}`。**不**写全局撤销条目，**不**设置 `deletion_not_before`，**不**让租约过期，不通知用户。
- **可能丢失**（`POSSIBLE_LOSS`）：执行 ADR-0030 决策 3 的完整处置；`change_reason` 记录未成立的条件（如 `UNREPORTED_WRITER`、`SEQ_MISSING`、`NO_WITNESS`）；恢复报告列出这些条件，供运维确认是否真的丢了数据。
- 无丢失判定之后，如果任何读取方又出示了强证据，再执行一次完整处置（升级，失效安全）。判定结果与证据写入 `db_identity_changes`（只增），`admin recovery report` 可读取。

### 6. 删除的机制与不变的部分

- 删除 `admin db expect-switchover`（ADR-0030 决策 3 末段）及其配置；不提供任何"切换前登记"的入口。
- 不变：`admin recovery begin`（原地恢复、身份不变时的显式声明，或运维已知数据回退时强制完整处置）；ADR-0030 决策 2 的位置与证据规则、决策 4~11。

### 7. 只有档 A 时的典型情形

| 情形 | 预期判定 |
|---|---|
| Patroni 计划内 switchover（异步副本），写入中断数秒 | 旧主库正常关闭，备库收到全部 WAL：写入者存活，`seq` 都在新主库上 → `LOSSLESS`；备库没有收全 → `seq` 缺失 → `POSSIBLE_LOSS` |
| CloudNativePG 切换主库，快速关闭在 `switchoverDelay` 内完成 | 同上 |
| 快速关闭超时后立即关闭 | 视实际是否丢失 WAL：未丢 → `LOSSLESS`；丢了 → `POSSIBLE_LOSS` |
| 异步副本在主库宕机后被提升 | 有复制延迟时几乎总是 `POSSIBLE_LOSS`；副本恰好已追平且写入者都存活 → `LOSSLESS`（正确） |
| 写入中断超过 `leaseDuration`（如长时间的手工切换） | 写入者自我隔离 → 没有见证者 → `POSSIBLE_LOSS`（保守） |
| PITR、从备份恢复、逻辑恢复 | 系统标识或 OID 变化，或写入者的 `seq` 缺失 → `POSSIBLE_LOSS` |
| server 单副本部署，切换期间进程未重启 | 该进程即见证者 → 可以是 `LOSSLESS` |
| 切换期间平台进程恰好重启或宕机 | 条件 b 或 e 不成立 → `POSSIBLE_LOSS`（保守） |

## 备选方案

| 方案 | 说明 | 结论 |
|---|---|---|
| A 平台写入记账 + 写入者确认链（选定） | 决策 1~5 | 不依赖 HA 工具与额外权限，逐次可证；代价是每个写事务多一条单行更新，进程启动时等待一次确认 |
| B 比较 LSN：平台记录的最后提交位置 ≤ 新主库的 `pg_last_wal_replay_lsn()` | 写入者在提交后采样 `pg_current_wal_lsn()` | 提交与采样之间旧主库关闭时缺少采样；已宕机写入者的提交无法统计；新主库重启后切换点变为 NULL |
| C `pg_xact_status` 检查最后提交的事务号 | 不需要计数行 | 新主库复用丢失的事务号会误判为已提交（不失效安全） |
| D 读取 HA 工具状态（Patroni `/history`、DCS 中的 leader optime；CloudNativePG Cluster 状态） | 由 HA 工具"担保" | 依赖特定工具与集群 API；optime 为周期采样；只给出上界或依赖配置 |
| E 旧主库存活期间采样 `pg_stat_replication`，判断备库是否追平 | 需要 `pg_monitor` | 最后一次采样之后的提交无法覆盖；旧主库宕机后无从读取 |
| F 保留 `expect-switchover` | 0.6.0 | 所有者裁决删除 |

## 后果

- 正面：计划内切换与已追平副本的提升对用户不可见（除了几秒到几十秒的写入中断）；判定可审计、可解释；与 HA 工具无关。
- 负面：每个写事务多一条单行 `UPDATE`（HOT 更新，[Assumption：对 C-015 规模的写入吞吐影响 < 5%，以 AC-NFR-OPS-004 (7) 测量]）；进程启动的首次写入要等待一次确认（通常为毫秒级，最长一个续约周期）；判定窗口内面向用户的写 API 返回 503；切换期间恰好有平台进程重启时按"可能丢失"处理（误报只会导致一次重新登录与删除顺延，不会放宽安全状态）。
- 需同步的工件：NFR-OPS-004、FR-ADM-009、SM-PlatformRecovery（判定中的短暂状态不是新状态：判定期间平台仍为 `NORMAL`，写入暂停）、domain-model（`db_writers`、判定结果）、db spec §3/§4.7 与 interfaces（写事务包装、`RecoveryState`、配置）、UC-032、AC-ADM-010、AC-ADM-012（新增）、AC-NFR-OPS-004、FS-051、FS-066（新增）、T-BASE-13/14、README OQ-067/081 与 §7"数据库世代"。

## 补充（0.6.1）：撤回

所有者裁决 13（"干脆别做这个功能，清除掉所有的此类保护；管理员来决定要不要按下按钮让所有人重新登录"）：本 ADR 的全部决策撤回，由 ADR-0033 取代。
