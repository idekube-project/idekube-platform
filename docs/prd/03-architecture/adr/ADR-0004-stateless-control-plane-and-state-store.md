# ADR-0004：控制面无状态化与状态存储

| 项目 | 值 |
|---|---|
| 状态 | proposed；0.3.9 补充：单一 outbox 表归 db、扇出消费者用提交水位游标、认领式只用于逐行状态队列 |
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
