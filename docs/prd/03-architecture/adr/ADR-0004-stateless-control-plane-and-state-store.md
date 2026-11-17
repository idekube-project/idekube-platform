# ADR-0004：控制面无状态化与状态存储

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.9 补充：单一 outbox 表归 db、扇出消费者用提交水位游标、认领式只用于逐行状态队列；0.4.0 补充：消费者三类与登记表、撤销同步写入、数据库会话超时、批量管理操作的事务粒度；**0.5.0 补充**：所有者确认不使用任何 CRD（issue #5），数据库灾备、恢复模式与恢复后对账见 [ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md)；**0.6.0 补充**：增量位置增加数据库世代（[ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md)），事件与 outbox 载荷不得含任何凭据明文（所有者裁决 3）；**0.7.1 补充**：会话超时改为每个事务开头以事务级 `set_config` 设置，经 PgBouncer 事务模式时要求 ≥ 1.21 与 `max_prepared_statements`（所有者 2026-10-31 批准）；迁移连接走直连为 proposed（OQ-094）；**0.7.2 补充**：OQ-094 decided，配置键 `db.listenDsn` 改名为 `db.directDsn`（所有者 2026-10-31 批准） |
| 日期 | 2026-10-10 |
| 关联需求 | G-001, NFR-SCA-001, NFR-AVL-004, NFR-AVL-005, NFR-OPS-006, NFR-OBS-003, C-005, A-004 |

## 背景

控制面需水平扩展（G-001）、滚动升级无中断、崩溃后自愈。需决定真相源（数据库 vs K8s CRD vs 专用 KV）、事件传播机制（消息队列 vs 数据库）、以及是否引入缓存层。

## 决策驱动因素

1. C-005：控制面必须能在非 K8s 环境（单机 Compose）运行 → CRD 不能是唯一真相源。
2. 事务性：配额检查与资源创建需原子（NFR-ISO-002）；审计事件与业务写需同事务（NFR-OBS-003）。
3. 最小必需依赖：企业普遍能提供 PostgreSQL；要求 Kafka/NATS/etcd 会抬高门槛。
4. 规模目标 ≤ 5,000 并发工作空间（A-002）——远未到 PostgreSQL 极限。

## 备选方案

| 方案 | 真相源 | 事件 | 评估 |
|---|---|---|---|
| S1 K8s CRD + controller-runtime | etcd via CRD | watch | K8s 原生但违反 C-005；多集群下 CRD 位置尴尬；etcd 不适合大对象与复杂查询 |
| S2（选定）PostgreSQL + 事务 outbox + `LISTEN/NOTIFY` | PostgreSQL | outbox 表轮询 + NOTIFY 唤醒 | 单一依赖；事务一致；NOTIFY 提供低延迟唤醒；外部总线可作为可选 Sink |
| S3 PostgreSQL + Kafka/NATS | PostgreSQL | 外部总线 | 双写问题（除非仍走 outbox）；多一依赖；对 5k 规模是过度设计 |
| S4 PostgreSQL + Redis（缓存会话/路由） | PostgreSQL | Redis pub/sub | Redis 为额外依赖；会话以签名 JWT + DB 撤销表即可无状态；路由表以 Gateway 本地缓存 + 流推送即可 |

## 决策

1. **PostgreSQL（≥ 14）为唯一真相源**；所有控制面组件无本地持久状态。
2. **事务 outbox**：每个写事务在 `outbox` 表插入领域事件与审计事件；`pg_notify('outbox', id)` 在事务提交后触发；消费者（controller 分片/leader、server 的 SSE 广播）以 `SELECT ... FOR UPDATE SKIP LOCKED` 批量消费；消费游标持久化。外部消息总线（Kafka/NATS）仅作为 `audit.sink` 或 `event.sink` 插件（P2），不是核心依赖。
3. **协调与租约**：leader election 与 Cluster 分片租约用 PostgreSQL 表（`leases(name, holder, expires_at)` + 原子 `UPDATE ... WHERE expires_at < now()`），不引入 etcd/ZooKeeper。
4. **会话无状态**：access token 为签名 JWT（15 min），refresh 为 DB 中的 opaque；撤销通过 DB 表 + Gateway 增量拉取。
5. **不引入 Redis**（MVP）。限流用进程内令牌桶 + 可选 Redis 插件（P2）。
6. 迁移：内置版本化迁移（`golang-migrate` 风格），N-1 兼容（NFR-OPS-005）。

## 后果

- 正面：依赖清单 = PostgreSQL + 对象存储；事务一致简化了配额与审计；崩溃恢复 = 重新读 DB（NFR-OPS-006）。
- 负面：PostgreSQL 成为唯一扩展瓶颈（NFR-SCA-005 预留 `team_id` 分片）；outbox 需要清理任务；`LISTEN/NOTIFY` 在连接池（PgBouncer 事务模式）下不可用 → 消费者使用专用直连；高频心跳写需要节流/批量（data-flow §4）。
- **Revisit Trigger（保留）**：若实际规模逼近 C-015 上限的 4 倍（~20k 并发工作空间）或 PostgreSQL 写延迟 P95 持续 > 50 ms，需重新评估（引入专用总线或分库）。OQ-006 已裁决"不超过 5,000"（C-015），因此本触发器仅作为安全阀，不驱动当前设计。

## 补充（0.3.0）：审计分层

决策第 2 条中的事务 outbox 仍是 DB 写路径的强制审计层（fail-closed，用户 2026-10-10 确认 OQ-019）。[ADR-0014](ADR-0014-audit-tiered-persistence.md) 在其前后增加本地审计文件（L0）与外部 Sink（L2）两层，并为不访问 DB 的 Gateway 指定本地审计文件为强制层；本 ADR 的其余决策不变。

## 补充（0.3.9）：outbox 的提交水位游标与两种消费模式

上游：评审发现 ARCH-065（MEDIUM）、REL-063（LOW），`reviews/2026-10-18-{architecture,reliability}-v0.3.8.md`。本补充只追加；与决策 2 冲突之处以本补充为准。

**问题**：决策 2 同时写了"以 `FOR UPDATE SKIP LOCKED` 批量消费"与"消费游标持久化"，未区分两种模型。0.3.8 的 Notifier、审计 Sink 与 Usage Meter 以 `id > last_outbox_id` 推进游标，而 outbox 行的 `id` 是事务内由应用生成的 ULID：先生成 `id`、后提交的长事务会落在已越过的游标之后，对这些消费者永久不可见；按游标最小值清理时还可能在任何消费者读到之前删除它。

**决策**：

1. **单一 outbox 表归 `internal/core/db`**：领域事件与审计事件写同一张 `outbox` 表（列 `id`（生产者 ULID）、`txid xid8 NOT NULL DEFAULT pg_current_xact_id()`、`category`（`DOMAIN`\|`AUDIT`）、`event_name`、`payload bytea`（proto 编码，ADR-0020 补充 0.3.8 §6）、`created_at`）。ADR-0014 与 observability 文档中的 `audit_outbox` 指该表中 `category = AUDIT` 的行（名称勘误，ADR-0014 补充 0.3.9）；L1 的强制层语义不变。
2. **扇出消费者使用提交水位游标**：每个消费者（如 `audit.dispatcher`、`audit.sink.<name>`、`notifier`、`usage.meter`、`gateway.routes`）在 `outbox_cursors(consumer, last_txid, last_id)` 中有一行；读取只取 `(txid, id) > (:last_txid, :last_id) AND txid < pg_snapshot_xmin(pg_current_snapshot())` 的行，按 `(txid, id)` 排序，推进游标与本批处理结果在同一事务中提交。低于提交水位的事务都已结束，因此游标不会越过任何尚未可见的行。原语由 db 提供（`db.OutboxCursor`，db interfaces）。
3. **认领式消费只用于带逐行状态的队列表**（如 `notification_deliveries` 的重试、`ide_notifications` 的投递），以 `FOR UPDATE SKIP LOCKED` 认领；outbox 本身不再被认领或标记。
4. **清理**：db 的清理任务只删除 `(txid, id)` 不大于全部已注册消费者游标最小值的行；新注册的消费者从注册时的水位开始。被禁用的消费者须显式注销，否则会阻止清理（积压告警）。
5. **唤醒**：`pg_notify('outbox', …)` 只携带 ID 作为唤醒信号，消费者仍从游标读取。

**备选**：B 每消费者一张认领表 `outbox_consumptions(consumer, outbox_id)`，以 `SKIP LOCKED` 认领——行数随消费者数成倍增长，清理更复杂；否决。

**后果**：Notifier、审计投递与用量计量共用一个原语；长事务只会推迟可见时间，不会造成丢失。代价：一个长时间运行的事务会使全部游标消费者停在其 `txid` 之前（以 `idekube_db_outbox_watermark_lag_seconds` 告警）。仓库 AGENTS.md 的"Outbox and queue consumers claim rows with `FOR UPDATE SKIP LOCKED`"需同步改为"认领式队列用 `SKIP LOCKED`，outbox 扇出消费者用 db 的提交水位游标"（交用户）。

需同步的工件：04-subsystems/db（新）、observability spec §3/§4/§9/§10 与 interfaces、data-flow §7/§11、ADR-0014（补充 0.3.9）、ADR-0020（补充 0.3.9）、AC-OBS-010 (10)(12)、AC-OBS-001、implementation-plan T-BASE-04c、traceability §6。

## 补充（0.4.0）：outbox 消费者类别、撤销的同步写入、会话超时与批量操作的事务粒度

上游：评审发现 ARCH-072、ARCH-073、ARCH-075（MEDIUM/LOW）、REL-065（HIGH）、REL-068、REL-069（MEDIUM），`reviews/2026-10-19-{architecture,reliability}-v0.3.9.md`；用户 2026-10-19 裁决 3（撤销及时生效）与 4（批量管理操作的短事务）。本补充只追加；与 0.3.9 补充冲突之处以本补充为准。

**问题**：(1) 0.3.9 的 db 契约只定义了"单运行者、持久游标"一种消费原语，而基线中还有每副本的广播读取者（授权缓存失效、SSE、`WatchRoutes`）与只需唤醒的协调器；`gateway.routes` 被错误地列为持久游标消费者，若按单游标实现，事件只能到达一个副本的 Gateway 流，副本崩溃留下的游标行还会永久阻止清理。(2) identity 消费 `tenancy.authz.changed` 写 `revocations` 这条异步链经过实例级的提交水位：同一 PostgreSQL 实例上任何长事务都会推迟撤销，INV-IAM-003 的 60 s 上限因此取决于平台之外的因素；`revocations` 自身又以 `serial` 作为增量游标，存在 0.3.9 在 outbox 上修复过的同一类漏读。(3) 平台没有任何事务时长或锁等待的上界；一次处理整个 Shard 的批量管理 RPC 会形成长事务。

**决策**：

1. **三类消费者**（db spec §4.3）：持久游标（`outbox_cursors` 一行，`global_lease` 持有者运行，`Next` 以 `FOR UPDATE` 读取游标行使同名运行者在数据库内串行）；广播读取者（每副本在内存持有位置，经 `OutboxCursor.ReadFrom` 读取，不登记、不参与清理计算，位置早于清理边界时回退到源表全量快照）；唤醒型（只收 `NOTIFY`，以周期全量兜底）。每个事件的消费者、类别与运行者登记在 db spec §4.3 的常设表中；`gateway.routes` 改为广播读取者。清理按批短事务执行，并保留 `db.outbox.retentionFloor` 以内的行，使广播读取者的常规断线可以续传。配置驱动的消费者（审计 Sink）不自动注销，多余的游标行告警，经带审计的运维子命令注销。
2. **撤销条目同步写入**（用户裁决 3，ARCH-073 方案 (a)）：tenancy（L2）在授权相关事件的同一事务中经 iam（L1）定义并实现的服务接口 `RevocationWriter` 写 `revocations`（方向向下；`revocations` 的写入代码仍只在 iam 中）。`tenancy.authz.changed` 只保留给授权缓存失效（广播读取者）。`revocations` 增加 `txid xid8 DEFAULT pg_current_xact_id()`，Gateway 的 `WatchRevocations` 与 server 的撤销缓存以 `(txid, id)` 为位置、以 db 的 `WatermarkPredicate` 增量读取，并周期全量校正、暴露增量与全量的差异计数（REL-065）。任何按"大于上次位置"增量读取 DB 表的读取者都必须基于提交水位（常设检查）。撤销路径因此不受 outbox 水位停滞影响；它自身读取 `revocations` 时仍受实例级水位约束，由第 3 条的超时与告警限定。
3. **数据库会话超时**（用户裁决 3）：平台连接设置 `idle_in_transaction_session_timeout`、`statement_timeout`、`lock_timeout`（配置项 `db.session.*`，写回与续约路径取更短的 `writebackLockTimeout`）；迁移按批提交并有单事务上限；`admin preflight` 报告遗留预备事务与最老的事务。平台**不强制独占 PostgreSQL 实例**；安装文档写明"共享实例上的长事务会推迟平台事件的可见时间（不丢失）"（db spec §4.5）。
4. **"一个 RPC 一个事务"的明文例外**（用户裁决 4）：只适用于对一组工作空间逐个执行同一命令的批量操作——管理 RPC `ArchiveShardWorkspaces`、`RetryArchive{shard_id}`、`PurgeShardDeletedWorkspaces`，以及系统命令 `StopAllForTeam`、`StopAllForUser`、`ApplyMemberRemoval`。边界：(a) 每个工作空间一个短事务，该事务内写该工作空间的命令与它自己的审计事件，对单个工作空间而言仍是"一个命令一个事务"；(b) 整体可部分成功，响应逐项返回结果（成功、跳过及原因、失败及原因、因前提变化未执行），另写一条汇总审计；(c) 幂等可重放：RPC 级 `Idempotency-Key` 下以 `key + "/" + workspaceId` 记录子项结果，重试不重复写入；(d) 已提交的子项不因后续子项失败而回滚。其他任何 RPC 仍是一个事务（db spec §4.6，`db.BatchRunner`）。
5. **统一加锁顺序加入 `workspaces` 与 `volumes`**：`clusters` → `shards` → `workspaces` → `volumes` → `shard_leases`/`leases`；协调写回先锁工作空间行，带租约谓词的 `UPDATE` 是事务的最后一步（ADR-0018 补充 0.4.0 §4）。

**备选**：
- 撤销保留异步、只加超时与告警（ARCH-073 方案 (b)）：撤销时限仍取决于整个实例上最长的写事务，告警只能事后发现；否决。
- 每副本一行游标的广播实现：副本崩溃无法注销，游标会永久阻止清理（REL-068）；否决。
- 要求平台独占 PostgreSQL 实例：与 C-003 的托管数据库场景冲突，用户裁决不强制；否决。
- 批量 RPC 保持单事务：处理整个 Shard 的长事务会停滞全部游标消费者并阻塞续约（REL-069）；否决。

**后果**：删除一个异步消费者（identity 的撤销写入者）；撤销时限只剩"写入 → `WatchRevocations` 读取"一跳；广播读取者与持久消费者各有明确的清理与恢复语义；批量管理操作可能部分完成，调用方与控制台必须展示逐项结果。仓库 AGENTS.md 的"One RPC = one transaction"需增加上述例外（交主会话）。

需同步的工件：db spec/interfaces、identity spec/interfaces（`RevocationWriter`、`revocations.txid`、撤销缓存）、tenancy spec §5.8 与 interfaces、gateway spec §3/§9 与 interfaces、workspace spec/interfaces（批量 RPC 的逐项结果）、ADR-0020 补充 0.4.0、data-flow §1/§7、INV-IAM-003、AC-IAM-019、AC-OBS-011、FS-055、FS-056、traceability §6。

## 补充（0.5.0）：不使用 CRD 的确认与灾备

上游：所有者 issue #5（2026-10-16）。本补充只追加。

- 决策 1 的"PostgreSQL 为唯一真相源"经所有者确认，并明确为"不使用任何 CRD（不作为事实来源、副本、索引或缓存）"；备选 S1 的否决理由不变（[ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md) 决策 1，关闭 OQ-053 的 CRD 部分）。
- DB 的备份要求、RPO/RTO 推荐档位（待 OQ-066）、回退迹象的自动检测、恢复模式（SM-PlatformRecovery）与恢复后对账见 ADR-0022；本 ADR 的决策 3（租约表）在恢复时按 ADR-0022 决策 6 R1 置过期，epoch 规则不变（INV-RT-012）。

## 补充（0.6.0）：位置带世代；事件载荷不含凭据

1. **位置**：outbox 与 `revocations` 的增量位置由 `(txid, id)` 改为 `(generation, txid, id)`，`generation` 为数据库世代（ADR-0030 决策 1/2）；提交水位片段改为 `generation < :current OR txid < pg_snapshot_xmin(pg_current_snapshot())`。广播读取者遇到旧世代的位置回退到全量快照；持久游标按三元组顺序继续。本补充不改变 0.3.9/0.4.0 补充中的其余规则。
2. **事件载荷**（所有者 2026-10-21 裁决 3："访问令牌不能出现在事件里，要脱敏"）：任何领域事件、审计事件与 outbox 行的载荷都不得包含令牌或其他凭据的明文；需要凭据的消费者在处理时从凭据拥有者的加密存储读取（INV-OBS-007）。`route.upsert` 不再携带上游访问令牌，`WatchRoutes` 的处理器在发送时解密填入（ARCH-083）。

## 补充（0.7.1）：主 DSN 经 PgBouncer 事务模式时的会话超时

上游：MS-00 实现中发现的冲突，所有者 2026-10-31 裁决（变更请求 A2）。本补充只追加；第 1~3 条为所有者 2026-10-31 批准的裁决，第 4 条是作者在核对实现时补充的缺口（proposed，OQ-094）。

**问题**：0.4.0 补充第 3 条要求平台连接设置三个会话超时，本 ADR 的后果栏又允许主 DSN 经连接池（PgBouncer 事务模式），因此 LISTEN/NOTIFY 另走直连 `listenDsn`。MS-00 的实现把 `statement_timeout`、`lock_timeout`、`idle_in_transaction_session_timeout` 作为连接启动参数下发（`internal/core/db/pool.go`）。PgBouncer 默认拒绝这些启动参数，连接直接失败；若部署方把它们加进 `ignore_startup_parameters`，超时被静默丢弃，此后任何一个卡住的事务都会压住 `pg_snapshot_xmin`，全部 outbox 消费者随之停滞，0.4.0 补充第 3 条的防线失效。pgx 默认缓存预编译语句，事务模式下还依赖 PgBouncer 的协议级预编译语句支持。

**决策**（所有者 2026-10-31 批准）：

1. 主 DSN 上的每个事务开头用事务级 `set_config(<name>, <value>, true)` 设置这三个超时，与 `db.SetWritebackLockTimeout` 同一写法，不再作为连接启动参数下发。这在任何池模式下都正确，代价是每个事务多一次往返。写回与租约续约路径随后照旧把 `lock_timeout` 降为 `writebackLockTimeout`。
2. 部署要求：主 DSN 可以直连 PostgreSQL，也可以经 PgBouncer。经 PgBouncer 事务模式时，要求 PgBouncer ≥ 1.21 且 `max_prepared_statements` > 0，并且必须配置直连的 `listenDsn`；不需要也不应把这三个参数加入 `ignore_startup_parameters`。会话模式池没有额外要求。
3. 实施：待实现，MS-01 早期（implementation-plan T-BASE-14a）。用真实 PgBouncer 做集成测试需要新增测试镜像，这项依赖须另行报所有者批准（C-001）。

**作者补充**（proposed，OQ-094）：

4. 迁移的连接：`idekube-platform migrate` 与自动迁移以会话级 advisory lock 串行化，并同样以启动参数设置超时（`internal/core/db/migrate.go`），二者在事务模式池下都不可用（advisory lock 与解锁可能落在不同的服务端连接上）。默认：迁移连接改用 `listenDsn`（直连），为空时用 `dsn`，不新增配置键；`admin preflight` 在 `listenDsn` 为空时不判定池模式，只在安装文档中写明要求。

**后果**：每个事务多一次往返；超时不再依赖池模式与 `ignore_startup_parameters`；LISTEN 连接本来就直连，仍以启动参数设置超时（实现不变）。

需同步的工件：db spec §4.5 与 §5、T-BASE-14、traceability §5.21、README §5（OQ-094）。

## 补充（0.7.2）：迁移连接走直连（decided）与配置键改名为 `db.directDsn`

上游：所有者 2026-10-31 裁决（变更请求 0.7.2 A6）。本补充只追加。

1. **补充 0.7.1 第 4 条 decided**（OQ-094，所有者 2026-10-31 批准）：迁移连接（`idekube-platform migrate` 与自动迁移）走直连，为空时用 `dsn`。
2. **改名**（所有者 2026-10-31 批准）：配置键 `db.listenDsn` 改名为 **`db.directDsn`**，含义为"不经连接池的直连 DSN，用于 LISTEN/NOTIFY 与迁移"；为空时用 `db.dsn`；环境变量为 `IDEKUBE_DB_DIRECT_DSN`。理由：它不再只用于 LISTEN，旧名会误导运维；首个发布之前改名几乎没有成本（补充 0.3.6 的契约清理原则，ADR-0008）。早于本补充的 ADR 正文（补充 0.7.1 第 2、4 条与后果）中的 `listenDsn` 按 `directDsn` 读取，不改写。
3. **实施**：代码改名由 T-BASE-14a 实现——`internal/config` 的配置模型、生成的 JSON Schema、示例配置、`IDEKUBE_DB_LISTEN_DSN` → `IDEKUBE_DB_DIRECT_DSN`，Helm chart 的 `database.listenDsnSecret` 随之改为 `database.directDsnSecret`（同一概念同一名称，AGENTS.md）。改名之前（MS-00 的实现）仍为 `listenDsn`。

需同步的工件：db spec §4.5/§5 与 interfaces、architecture §9.1、T-BASE-14a、README §5（OQ-094）与 §5.1。

## 补充（0.7.4）：租约时间在加锁之后判定

上游：所有者 2026-11-02 批准 MS-00 租约时钟修复，并授权本 session 的架构取舍。本补充只追加；决策 3 中 `expires_at < now()` 的写法由 [ADR-0018 补充 0.7.4](ADR-0018-shard-unified-partition.md#补充074租约先加锁再按数据库实际时间判定) 取代：两类租约先取得对应行锁，再按 `clock_timestamp()` 判定时间，有效 `>`、过期 `<=`。获取/续约/置失效使用锁后另一条语句；写回通过 `MATERIALIZED` 锁定 CTE 之后的实际时间条件判定。holder、epoch、统一加锁顺序与写回共享锁持有至事务结束的规则保持不变，具体 SQL 与验收以 db spec §4.2、AC-RT-024 (11)~(14) 为准。
