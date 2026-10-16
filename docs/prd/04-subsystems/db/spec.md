# 子系统规格：平台基础数据层（db）

| 项目 | 值 |
|---|---|
| 标题 | db 子系统规格（`internal/core/db`） |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [ADR-0004](../../03-architecture/adr/ADR-0004-stateless-control-plane-and-state-store.md)（含补充 0.3.9、0.4.0）, [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md)（补充 0.3.6 §1、0.3.8 §2、0.3.9 §4、0.4.0 §4）, [ADR-0020](../../03-architecture/adr/ADR-0020-module-dependency-direction.md)（§1/§2 与补充 0.3.8 §1、0.3.9 §1、0.4.0）, [invariants INV-TEN-008、INV-WS-014、INV-RT-009/012、INV-IAM-003](../../02-domain/invariants.md), [NFR-ISO-001](../../01-requirements/non-functional-requirements.md) |

> 0.4.0 变更（2026-10-19 三份 Round 5 复审与用户裁决）：outbox 消费者分为三类并给出事件 → 消费者常设登记表（§4.3，ARCH-072、REL-068）；广播读取者的 `OutboxCursor.ReadFrom` 与清理保留下限；`Next` 以 `FOR UPDATE` 读取游标行、清理按批短事务并修正不可执行的 `min(record)`（ARCH-075 (1)(2)、REL-068 (d)）；配置驱动的消费者不自动注销（REL-068 (b)）；提交水位读取片段 `WatermarkPredicate` 供 `revocations` 等其他增量读取复用（用户裁决 3，REL-065）；数据库会话超时与长事务的部署说明（用户裁决 3，ARCH-073、REL-069）；统一加锁顺序加入 `workspaces`/`volumes`，写回先锁工作空间行、最后求值租约谓词（REL-069 (3)、ARCH-075 (5)）；`SubtreeScope` 改为接收 tenancy 解析的 Team ID 列表（ARCH-074）；`ScopeAuditHook` 带 `tx` 与 `error`（ARCH-075 (3)）；§1 声明第二处领域语义（ARCH-075 (4)）。
> 0.3.9 新增（评审发现 ARCH-066、ARCH-065）：此前 db 只在 ADR 与其他模块的散文中出现，租约语句、写回谓词与 outbox 的签名和 schema 无从验证。本文档与 [interfaces.md](interfaces.md) 是这些契约的唯一权威来源。

## 1. 目的

L0 基础模块（ADR-0020 §1）：提供全部模块共用的事务、租户作用域、审计主体值类型、仓储基类、事务 outbox（含提交水位游标与广播读取）、两类租约（`global_lease` 与按 Shard 的 `shard_leases`）及其写回谓词、幂等键与数据库会话超时。它不包含业务规则，只承载两处领域语义，且都只有 runtime 调用（ADR-0020 补充 0.3.8 §1；0.4.0 写全，ARCH-075 (4)）：(1) 租约获取条件 (a)(b)(c)；(2) `ShardLeaseStore.Invalidate` 的"租约已过期"守卫（`ErrLeaseHeld`）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| `Tx` 与事务执行器（隔离级别固定为 READ COMMITTED）、Repository 基类、`TenantScope` 族与 `GlobalScope` 的审计钩子 | 任何模块的业务表（各模块经 Repository 基类访问自己的表）；Team 树的解析（`SubtreeScope` 只接收 tenancy 给出的 Team ID 列表，ARCH-074） |
| `outbox` 表、写入原语、持久游标、广播读取与清理（ADR-0004 补充 0.3.9/0.4.0）；提交水位读取片段 `WatermarkPredicate`（供其他模块的增量读取复用，0.4.0） | 事件载荷的定义（`proto/idekube/<module>/v1/events.proto`，生成到 `internal/gen`）与消费逻辑（各消费者模块）；使用 `WatermarkPredicate` 的业务表（如 iam 的 `revocations`）归其模块 |
| `leases`（`global_lease`）与 `shard_leases` 两张表及其获取、续约、释放、置失效语句；写回谓词构造 | 租约的业务前提（Shard 生命周期、凭据代——runtime 在调用前于 `shards` 行上校验） |
| `idempotency_keys` 与幂等中间件（TTL 24 h，`response` 不得含一次性明文） | — |
| 平台数据库连接的会话超时（§4.5，0.4.0） | PostgreSQL 实例本身的部署与共享策略（安装文档说明影响，见 §4.5） |

**宿主进程**：所有访问 DB 的进程（server、controller、`all-in-one`、平台侧运维子命令）。

## 3. 拥有的数据

| 表 | 关键列 | 约束 / 写入者 |
|---|---|---|
| `outbox` | id（生产者 ULID）, txid（`xid8`，`DEFAULT pg_current_xact_id()`）, category（`DOMAIN`\|`AUDIT`）, event_name, payload（`bytea`，proto 编码）, created_at | `PRIMARY KEY(id)`；`INDEX(txid, id)`；写入者：任何模块经 `Outbox.Append` 在自己的业务事务中写入；审计事件即 `category = AUDIT` 的行（ADR-0014 补充 0.3.9） |
| `outbox_cursors` | consumer（只允许 §4.3 登记表中"持久游标"类的名字，如 `audit.dispatcher`、`audit.sink.<name>`、`notifier`、`usage.meter`、`workspace.lifecycle`）, last_txid（`xid8`）, last_id, updated_at | `PRIMARY KEY(consumer)`；只由该消费者经 `OutboxCursor.Advance` 在其处理事务中推进（只增不减）；0.4.0 删除 `gateway.routes`（它是广播读取者，不持有游标行，ARCH-072） |
| `leases` | name（如 `global`）, holder（副本身份 + 本次获取的随机值）, expires_at | ADR-0004 决策 3；ADR-0018 补充 0.3.8 §7 |
| `shard_leases` | shard_id, agent_instance_id, local_term, holder_id, epoch, expires_at, renewed_at | 只经 `ShardLeaseStore` 写入；获取语句是 epoch 的唯一递增点（INV-RT-012）；续约不改 epoch |
| `idempotency_keys` | key, principal_id, method, request_hash, response, completed, expires_at | TTL 24 h；`response` 不含一次性明文（INV-IAM-004）；批量管理 RPC 的子事务以 `key + "/" + workspaceId` 记录逐项结果（§4.6） |

outbox 的 SQL 形态（权威）：

```sql
CREATE TABLE outbox (
  id         text        PRIMARY KEY,
  txid       xid8        NOT NULL DEFAULT pg_current_xact_id(),
  category   text        NOT NULL CHECK (category IN ('DOMAIN', 'AUDIT')),
  event_name text        NOT NULL,
  payload    bytea       NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX outbox_txid_id ON outbox (txid, id);
CREATE TABLE outbox_cursors (
  consumer   text        PRIMARY KEY,
  last_txid  xid8        NOT NULL,
  last_id    text        NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
```

## 4. 核心算法

### 4.1 提交水位读取（ADR-0004 补充 0.3.9/0.4.0）

提交水位条件 `txid < pg_snapshot_xmin(pg_current_snapshot())` 由 `WatermarkPredicate(txidColumn)` 生成：低于它的事务都已结束，按 `(txid, id)` 推进的读取者不会越过一个尚未可见的行。**任何以"大于上次读到的位置"增量读取 DB 表的读取者，位置都必须是 `(txid, id)` 并使用该片段**（常设检查"增量游标必须基于提交水位"，traceability §6）；序号（`serial`）、应用生成的 ID 或时间戳都不能作为增量位置，因为它们在插入时分配、而非提交时（REL-065）。

```
Next(tx, consumer, filter, max):                -- 持久游标
  cur := SELECT last_txid, last_id FROM outbox_cursors WHERE consumer = :c FOR UPDATE   -- 0.4.0：同名运行者在数据库内串行（ARCH-075 (2)）
  SELECT … FROM outbox
   WHERE (txid, id) > (:cur.last_txid, :cur.last_id)
     AND <WatermarkPredicate("txid")>
     AND category = ANY(:filter.categories) AND event_name LIKE ANY(:filter.prefixes)
   ORDER BY txid, id LIMIT :max
Advance(tx, consumer, pos):                     -- 与本批处理结果同一事务提交
  UPDATE outbox_cursors SET last_txid = :pos.txid, last_id = :pos.id, updated_at = now()
   WHERE consumer = :c AND (last_txid, last_id) < (:pos.txid, :pos.id)
ReadFrom(tx, pos, filter, max):                 -- 广播读取者（0.4.0，ARCH-072）：无持久状态
  若 pos < 清理边界 → ErrPositionExpired（调用方回退到源表全量快照）
  SELECT … FROM outbox WHERE (txid, id) > (:pos.txid, :pos.id) AND <WatermarkPredicate("txid")> AND <filter>
   ORDER BY txid, id LIMIT :max
Cleanup():                                      -- global_lease 持有者上的周期任务；按批短事务（0.4.0，REL-068 (d)、ARCH-075 (1)）
  boundary := SELECT last_txid, last_id FROM outbox_cursors ORDER BY last_txid, last_id LIMIT 1
  若无任何游标行 → 不按游标清理，只告警 idekube_db_outbox_no_durable_consumer（持久消费者至少有 audit.dispatcher）
  每批一个事务：
    DELETE FROM outbox WHERE id IN (
      SELECT id FROM outbox
       WHERE (txid, id) <= (:boundary.last_txid, :boundary.last_id)
         AND created_at < now() - :retentionFloor          -- 保留下限：广播读取者的常规断线可续传
       ORDER BY txid, id LIMIT :cleanupBatchSize)
  影响 0 行即结束本轮；清理边界 = 最近一次删除的最大 (txid, id)，供 ReadFrom 判定 ErrPositionExpired
```

- 过滤条件只影响返回哪些行，游标按读到的最后一行（含被过滤掉的行）推进，避免过滤后的空洞反复扫描。
- 长事务会使水位停在其 `txid` 之前：可见时间推迟，但不会丢失；部署约束与防线见 §4.5。
- 认领式消费（`FOR UPDATE SKIP LOCKED`）只用于带逐行状态的队列表（如 `notification_deliveries`、`ide_notifications`），不用于 outbox。
- 位置编码（`resume_token` 等对外不透明的续传标记）：`OutboxPosition` 编码为 `base64url(txid || id)`；`revocations` 的续传标记使用同一编码（identity spec §4）。

### 4.2 租约语句、写回谓词与统一加锁顺序（ADR-0018 补充 0.3.6 §1、0.3.8 §2、0.3.9 §4、0.4.0 §4）

- `ShardLeaseStore.Acquire`：`UPDATE shard_leases SET holder_id = :h, agent_instance_id = :a, local_term = :t, epoch = GREATEST(epoch, :lastKnownEpoch) + 1, expires_at = now() + :ttl, renewed_at = now() WHERE shard_id = :s AND (expires_at < now() OR (agent_instance_id = :a AND renewed_at < now() - :staleAfter) OR local_term < :t)`（首次获取以 `INSERT … ON CONFLICT DO NOTHING` 建行）。调用方（runtime）在同一事务中**先**以 `FOR SHARE` 读取并校验 `shards` 行（凭据代、非 `DECOMMISSIONED`），db 的语句不读取 `shards`。
- `ShardLeaseStore.Invalidate`：`SELECT … FROM shard_leases WHERE shard_id = :s FOR UPDATE`，要求 `expires_at < now()`（第二处领域语义，§1），然后 `holder_id = NULL, expires_at = now(), epoch = epoch + 1`。
- 写回谓词：`ShardLeaseFence{ShardID, Holder, Epoch}.Predicate()` 生成 `EXISTS (SELECT 1 FROM shard_leases l WHERE l.shard_id = $1 AND l.holder_id = $2 AND l.epoch = $3 AND l.expires_at > now() FOR SHARE)`；`GlobalLeaseFence{Holder}.Predicate()` 生成 `EXISTS (SELECT 1 FROM leases WHERE name = 'global' AND holder = $1 AND expires_at > now() FOR SHARE)`。调用方以 `AND` 拼入自己的 `UPDATE`，任何模块的 SQL 都不直接写出租约表名。
- **写回模式**（0.4.0，REL-069 (3)）：协调器（workspace 模块，在它自己的仓储中）的写回事务先以 `FOR UPDATE` 锁定该工作空间行（在 `db.session.writebackLockTimeout` 下；SQL 属 workspace，db 不写出其表名），**最后**一条语句才是带写回谓词的 `UPDATE`；租约行的共享锁因此只在事务的最后一步取得、随即提交释放，续约与易主不会等待一个仍在排队等工作空间行锁的写回。
- **统一加锁顺序**（0.4.0 扩展，REL-069 (3)、ARCH-075 (5)）：`clusters` → `shards` → `workspaces` → `volumes` → `shard_leases`/`leases`。各路径：
  - 绑定事务（T2/T15/T25）：`LockForBinding`（`clusters`、`shards` 的 `FOR SHARE`）→ 写 `workspaces` → `INSERT volumes`；
  - 获取事务：`shards`（`FOR SHARE`）→ `shard_leases`；
  - 写回事务：`workspaces`（`FOR UPDATE`）→（`volumes`）→ 写回谓词读取租约行（`FOR SHARE`，最后一步）；
  - 强制退役事务：`clusters`（`FOR UPDATE`，Cluster 强制退役时）→ `shards`（`FOR UPDATE`）→ `ShardLossHandler.ApplyShardLoss` 写 `workspaces` → `Invalidate` 锁 `shard_leases`（0.4.0 起 `Invalidate` 在 `ApplyShardLoss` 之后，同一事务提交，原子性不变）；
  - 计划内 decommission：`shards`（`FOR UPDATE`）之后才计数绑定工作空间（REL-071 (b)）。
  不死锁的论证：全部路径按同一顺序取锁，不存在反向等待；0.3.9 依赖的"写回谓词与 `Invalidate` 的过期条件互斥"不再是唯一保证，任一谓词改动都不会引入环路。

### 4.3 outbox 消费者类别与登记表（0.4.0，ARCH-072、REL-068；常设检查的权威输入）

| 类别 | 语义 | 运行者 | 正确性来源 | 丢失容忍 |
|---|---|---|---|---|
| **持久游标** | `outbox_cursors` 中一行；`Next` → 处理 → 同一事务 `Advance` | `global_lease` 持有者（按 Shard 运行的持久消费者命名为 `<name>.<shardId>`，Shard `DECOMMISSIONED` 时注销；当前没有此类消费者） | 游标 + 提交水位；处理幂等（按事件 `id` 去重或 `ON CONFLICT`），租约易主重叠期内同名运行者经 `Next` 的 `FOR UPDATE` 串行 | 不容忍：游标未越过的行不清理 |
| **广播读取者** | 每个副本（或每条流）在内存中持有位置，经 `ReadFrom` 读取；不登记游标、不参与清理计算 | 每个 server/controller 副本 | 源表回读：位置早于清理边界（`ErrPositionExpired`）或副本重启时回退到源表全量快照 | 容忍：全量快照与周期全量兜底 |
| **唤醒型** | 只接收 `NOTIFY outbox`（载荷只含 ID），不读 outbox | 对应的协调者 | 电平触发：周期全量或定时扫描兜底 | 容忍 |

**事件 → 消费者登记表**（新增事件或消费者时必须同步本表；常设检查以 04 层各 interfaces 的领域事件为输入，逐个匹配本表的事件模式）：

| 事件模式 | 消费者 | 类别 | 运行者 | 幂等 / 兜底 |
|---|---|---|---|---|
| `category = AUDIT`（全部审计事件） | `audit.dispatcher`（写 `audit_events`） | 持久游标 | `global_lease` 持有者 | `ON CONFLICT (id) DO NOTHING` |
| `category = AUDIT` | `audit.sink.<name>`（每个外部 Sink 一个） | 持久游标 | `global_lease` 持有者 | Sink 以事件 `id` 去重（at-least-once） |
| `workspace.phase.changed`、`iam.identity.linked`、`iam.identity.status.changed`，以及管理员 IDE 规则匹配的事件 | `notifier` | 持久游标 | `global_lease` 持有者 | `notification_deliveries` 唯一约束（事件、收件人、渠道） |
| `usage.workspace.started`/`stopped` | `usage.meter` | 持久游标 | `global_lease` 持有者 | 按 `(workspaceId, 事件 id)` 配对，重复事件被忽略；对账补齐（INV-OBS-004） |
| `tenancy.team.status.changed`、`tenancy.membership.changed`、`iam.user.status.changed` | `workspace.lifecycle`（停止或按策略处理工作空间，0.4.0 登记） | 持久游标 | `global_lease` 持有者 | 经 `WorkspaceCommands` 的命令幂等（`stop` 对已停止者无副作用），每个工作空间一个短事务（§4.6） |
| `tenancy.authz.changed`、`tenancy.membership.changed`、`tenancy.role_binding.changed`、`tenancy.role.changed`、`tenancy.team.moved`、`tenancy.team.move.*`、`tenancy.settings.updated` | 授权缓存失效与角色目录重载 | 广播读取者 | 每个 server/controller 副本 | 授权缓存 60 s TTL、角色目录 epoch 回读 |
| `workspace.*`（`workspace.created`、`desired.changed`、`scheduled`、`phase.changed`、`condition.changed`、`port.changed`、`deleted`/`purged`、`archive.requested`、`transfer.*`） | SSE 与 `WatchWorkspace(s)` 订阅推送 | 广播读取者 | 每个 server 副本 | 订阅建立与 `ErrPositionExpired` 时先发全量快照 |
| `route.upsert`/`route.delete`、`runtime.shard.updated`、`runtime.shard.status.changed` | `WatchRoutes` 推送（按 Shard 过滤） | 广播读取者 | 持有该 Gateway 流的 server 副本 | `resume_token` = 位置；首批全量、每 5 min 全量、`ErrPositionExpired` 时全量（gateway spec §3） |
| `workspace.*`、`runtime.instance.observed`、`runtime.volume.observed`、`runtime.shard.agent.changed`、`tenancy.settings.updated` | Workspace Reconciler 与计时器 | 唤醒型 | 所绑定 Shard 的租约持有者 / `global_lease` 持有者 | 每 Shard 60 s 全量协调、10 s 截止扫描 |
| `runtime.orphan.detected` | storage `OrphanVolumeGC` | 唤醒型 | 该 Shard 的租约持有者 | 每次 Resync 重新上报 |
| `runtime.cluster.*`、`runtime.shard.capacity.updated`、`runtime.shard.created`、`runtime.shard.epoch_regression`、`runtime.orphan.deleted`、`runtime.snapshot.progress` | Scheduler 缓存（`ClusterRegistry.Subscribe`） | 唤醒型 | 各副本 | 调度前回读 Shard 行；绑定事务经 `LockForBinding` 复核 |
| `storage.*`、`scm.*`、`gateway.upstream.unhealthy`、`iam.user.created`、`iam.user.logged_in`、`iam.session.revoked`、`iam.identity.unlinked`、`iam.directory.sync.completed`、`tenancy.team.created`、`tenancy.quota.updated`、`audit.*`、`usage.record.created` | 无平台内消费者（只用于审计、指标或外部集成；清理按游标边界） | — | — | — |

撤销条目不经 outbox：tenancy 在授权相关事件的同一事务中经 iam 的 `RevocationWriter` 同步写入 `revocations`（用户裁决 3，ARCH-073 方案 (a)），读取方（Gateway 的 `WatchRevocations` 与 server 的撤销缓存）以 `WatermarkPredicate` 增量读取 `revocations` 本身并周期全量校正（identity spec §4/§5）。0.3.7~0.3.9 中"identity 消费 `tenancy.authz.changed` 写 `revocations`"的异步链删除。

### 4.4 消费者的注册与注销（0.4.0，REL-068 (b)）

- 持久消费者由其所在模块在 `global_lease` 持有者启动时 `Register`（从注册时的水位开始，已存在则不变）。
- 配置驱动的消费者（`audit.sink.<name>`）：启动时把 `outbox_cursors` 中 `audit.sink.*` 的行与当前配置比对；多出的行（配置中已删除或改名的 Sink）**不自动注销**——它们继续阻止清理，`idekube_db_outbox_unregistered_cursors` 告警。注销经平台侧运维子命令 `idekube-platform admin outbox unregister-consumer <name> --reason <text>`（FR-ADM-008：写 L0 本地审计，actor `OPERATOR`；注销意味着该 Sink 永久缺失注销点之后的审计，命令输出缺失区间的起点）。
- 广播读取者从不注册，副本崩溃不留下任何阻止清理的状态。

### 4.5 数据库会话超时与长事务（0.4.0，用户裁决 3；ARCH-073、REL-069）

- 平台的每条数据库连接在建立时设置会话参数（配置项见 §5，不硬编码）：`idle_in_transaction_session_timeout`、`statement_timeout`、`lock_timeout`；写回与租约续约路径另以 `SET LOCAL lock_timeout = :writebackLockTimeout` 取更短值。超时使该事务失败，调用方按各自的失败路径处理（RPC 返回 `UNAVAILABLE` 可重试；协调写回放弃本轮；续约失败按租约规则处理）。
- 迁移（`idekube-platform migrate`）：按批提交，单事务时长受 `db.migration.statementTimeout` 约束；`migrate status`/dry-run 报告预计的最长单事务。
- `admin preflight` 检查并输出：`max_prepared_transactions` 与遗留的预备事务（存在即警告）、当前最老的已分配事务号的会话（数据库名、应用名、开始时间，不含语句文本）。
- **安装文档必须写明**："提交水位是 PostgreSQL 实例级的：同一实例上任何数据库中长时间运行的写事务（含其他应用、运维会话中未结束的事务、遗留的预备事务）都会推迟平台事件（审计外发、通知、用量、路由与工作空间状态推送）的可见时间，但不会丢失。平台不要求独占实例；共享实例时应为其他应用设置事务超时，并关注 `idekube_db_outbox_watermark_lag_seconds` 告警。" 撤销不受此影响（同步写入，§4.3）。[Assumption：默认超时值按 A-012 在 dogfood 后校准]
- 检测与止损：`idekube_db_outbox_watermark_lag_seconds` 与 `idekube_db_outbox_watermark_blocker_age_seconds` 告警；runbook 给出定位阻塞水位的会话并终止它、处置遗留预备事务的步骤（FS-056）。

### 4.6 批量管理操作的事务粒度（0.4.0，用户裁决 4；ADR-0004 补充 0.4.0 §3）

"一个 RPC 一个事务"的明文例外只适用于对一组工作空间逐个执行同一命令的批量管理 RPC（`ArchiveShardWorkspaces`、`RetryArchive{shard_id}`、`PurgeShardDeletedWorkspaces`）与批量系统命令（`StopAllForTeam`、`StopAllForUser`、`ApplyMemberRemoval`）。db 为它们提供 `BatchRunner`：

- 每个工作空间一个短事务：该事务内完成该工作空间的命令写入与它自己的审计事件（outbox），与普通 RPC 的"一个事务"语义相同；
- 整体可部分成功：响应逐项返回结果（成功、跳过及原因、失败及原因），并另写一条汇总审计事件（含 Shard 或 Team、成功/跳过/失败数）；
- 幂等可重放：RPC 级 `Idempotency-Key` 下，每个子事务以 `key + "/" + workspaceId` 在 `idempotency_keys` 中记录结果；以同一键重试时已完成的子项直接返回原结果，不重复写入；
- 单个子事务失败不回滚已提交的子项；遇到使后续子项必然失败的前提变化（如 Shard 已不再 `DRAINING`）时停止并在响应中标明剩余项未执行。

## 5. 配置项

```yaml
db:
  dsn: ${env:IDEKUBE_DB_DSN}
  listenDsn: ${env:IDEKUBE_DB_LISTEN_DSN}   # LISTEN/NOTIFY 专用直连（不经 PgBouncer 事务模式）
  session:                                  # 0.4.0（§4.5）：连接建立时设置；[Assumption，A-012]
    idleInTransactionSessionTimeout: 60s
    statementTimeout: 30s
    lockTimeout: 10s
    writebackLockTimeout: 2s                # 协调写回与租约续约路径的 SET LOCAL lock_timeout
  migration:
    statementTimeout: 10m                   # 迁移单事务上限；迁移按批提交
  outbox:
    cleanupInterval: 5m                     # [Assumption，A-012]
    cleanupBatchSize: 1000                  # 0.4.0：每批一个短事务
    retentionFloor: 15m                     # 0.4.0：广播读取者常规断线可续传的保留下限
    batchSize: 200
  idempotency:
    ttl: 24h
```

## 6. 依赖

只依赖 `internal/gen`（生成层）与 PostgreSQL（≥ 14，`xid8` 与 `pg_current_xact_id()` 自 PostgreSQL 13 起可用）。`GlobalScope` 的审计经自己定义的回调接口 `ScopeAuditHook`，由组装层接到 observability 的 `Auditor`（ADR-0020 补充 0.3.7 §1）；钩子在调用方事务中写入，失败使查询失败（0.4.0，INV-OBS-001）。

## 7. 失败行为

| 失败 | 行为 |
|---|---|
| outbox 插入失败 | 调用方业务事务失败（DB 写路径的强制审计层，fail-closed，INV-OBS-001） |
| 长事务使提交水位停滞 | 持久游标与广播读取者暂停推进（不丢失）；`idekube_db_outbox_watermark_lag_seconds` 与 `…_blocker_age_seconds` 告警；平台自身的连接受 §4.5 超时约束；其他应用或运维会话按 runbook 定位并终止（FS-056）。有时延目标的路径（撤销，INV-IAM-003）不经 outbox，不受影响 |
| 某持久消费者长期不推进（被禁用或故障） | outbox 不清理该消费者之后的行；`idekube_db_outbox_consumer_lag{consumer}` 与 `idekube_db_outbox_oldest_row_age_seconds` 告警；配置中已删除的 Sink 的游标行告警并需显式注销（§4.4） |
| 广播读取者的位置早于清理边界 | `ErrPositionExpired`，读取者回退到源表全量快照（计 `idekube_db_outbox_broadcast_snapshot_fallback_total{reader}`） |
| `GlobalScope` 的审计钩子失败 | 查询失败（不执行未审计的全局查询） |
| 获取与强制退役并发 | 按统一加锁顺序串行化；若出现 `40P01`，强制退役返回 `ABORTED`，可重试，不部分生效 |
| `Invalidate` 时租约仍有效 | `ErrLeaseHeld`（强制退役的失联守卫本应先拒绝） |
| 会话超时（§4.5） | 该事务失败；RPC 返回 `UNAVAILABLE`（可重试）；写回放弃本轮、下一轮重新推导；续约失败计 `idekube_db_lease_renew_lock_waits_total` |

## 8. 并发规则

- 事务隔离级别固定为 READ COMMITTED：跨模块的序列化点（INV-TEN-007/011 的祖先链锁、INV-IAM-009 的 `users` 行锁、INV-WS-014 的 `LockForBinding`、`LockShardStatus`）依赖"取得行锁后的下一条语句读取已提交结果"。
- 持久游标只由其消费者推进，推进与处理结果同一事务提交；`Next` 以 `FOR UPDATE` 读取游标行，租约易主重叠期内两个同名运行者在数据库内串行，后者读到前者推进后的位置（0.4.0）；`Advance` 不附加租约谓词，因为串行化已由游标行锁保证，处理的幂等要求见 §4.3 登记表。
- 写回谓词以 `FOR SHARE` 读取租约行，且是写回事务的最后一步（§4.2）：易主语句（`FOR UPDATE`）只等待已进入最后一步的写回提交。
- 加锁顺序见 §4.2。

## 9. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_db_lease_holder` | gauge | lease |
| `idekube_db_lease_renew_duration_seconds` | histogram | lease（0.4.0） |
| `idekube_db_lease_renew_lock_waits_total` | counter | lease（0.4.0：续约因锁等待超时） |
| `idekube_db_outbox_rows` | gauge | category |
| `idekube_db_outbox_oldest_row_age_seconds` | gauge | —（0.4.0） |
| `idekube_db_outbox_watermark_lag_seconds` | gauge | —（最老的未结束写事务使水位落后的时长） |
| `idekube_db_outbox_watermark_blocker_age_seconds` | gauge | —（0.4.0：阻塞水位的会话已运行的时长；会话的数据库名、应用名与开始时间写入日志，不含语句文本） |
| `idekube_db_outbox_consumer_lag` | gauge | consumer（游标之后、水位以下的行数；也是审计积压的唯一指标，0.4.0 起 observability 不再定义重复指标，ARCH-075 (6)） |
| `idekube_db_outbox_unregistered_cursors` | gauge | —（0.4.0：与配置不符的持久游标行数） |
| `idekube_db_outbox_no_durable_consumer` | gauge | —（0.4.0：没有任何持久游标行时为 1） |
| `idekube_db_outbox_broadcast_snapshot_fallback_total` | counter | reader（0.4.0） |
| `idekube_db_outbox_cleanup_deleted_total` | counter | — |
| `idekube_db_session_timeouts_total` | counter | kind（`idle_in_transaction`/`statement`/`lock`，0.4.0） |

## 10. 验收标准（指针）

AC-OBS-001、AC-OBS-010 (10)(12)、AC-OBS-011（0.4.0：消费者类别、广播读取回退、清理、注销）、AC-IAM-019（0.4.0：撤销的提交水位读取）、AC-RT-020（加锁顺序变体）、AC-RT-024、AC-INV-TEN-001、FS-055、FS-056。

## 11. 开放问题

无。
