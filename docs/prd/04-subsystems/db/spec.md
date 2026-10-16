# 子系统规格：平台基础数据层（db）

| 项目 | 值 |
|---|---|
| 标题 | db 子系统规格（`internal/core/db`） |
| 状态 | Draft |
| 版本 | 0.3.9 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [ADR-0004](../../03-architecture/adr/ADR-0004-stateless-control-plane-and-state-store.md)（含补充 0.3.9）, [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md)（补充 0.3.6 §1、0.3.8 §2、0.3.9 §4）, [ADR-0020](../../03-architecture/adr/ADR-0020-module-dependency-direction.md)（§1/§2 与补充 0.3.8 §1、0.3.9 §1）, [invariants INV-TEN-008、INV-WS-014、INV-RT-009/012](../../02-domain/invariants.md), [NFR-ISO-001](../../01-requirements/non-functional-requirements.md) |

> 0.3.9 新增（评审发现 ARCH-066、ARCH-065）：此前 db 只在 ADR 与其他模块的散文中出现，租约语句、写回谓词与 outbox 的签名和 schema 无从验证。本文档与 [interfaces.md](interfaces.md) 是这些契约的唯一权威来源。

## 1. 目的

L0 基础模块（ADR-0020 §1）：提供全部模块共用的事务、租户作用域、审计主体值类型、仓储基类、事务 outbox（含提交水位游标）、两类租约（`global_lease` 与按 Shard 的 `shard_leases`）及其写回谓词、幂等键。它不包含任何业务规则；租约获取条件 (a)(b)(c) 是 db 承载的唯一领域语义，且只有 runtime 调用（ADR-0020 补充 0.3.8 §1）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| `Tx` 与事务执行器（隔离级别固定为 READ COMMITTED）、Repository 基类、`TenantScope` 族与 `GlobalScope` 的审计钩子 | 任何模块的业务表（各模块经 Repository 基类访问自己的表） |
| `outbox` 表、写入原语、提交水位游标与清理（ADR-0004 补充 0.3.9） | 事件载荷的定义（`proto/idekube/<module>/v1/events.proto`，生成到 `internal/gen`）与消费逻辑（各消费者模块） |
| `leases`（`global_lease`）与 `shard_leases` 两张表及其获取、续约、释放、置失效语句；写回谓词构造 | 租约的业务前提（Shard 生命周期、凭据代——runtime 在调用前于 `shards` 行上校验） |
| `idempotency_keys` 与幂等中间件（TTL 24 h，`response` 不得含一次性明文） | — |

**宿主进程**：所有访问 DB 的进程（server、controller、`all-in-one`、平台侧运维子命令）。

## 3. 拥有的数据

| 表 | 关键列 | 约束 / 写入者 |
|---|---|---|
| `outbox` | id（生产者 ULID）, txid（`xid8`，`DEFAULT pg_current_xact_id()`）, category（`DOMAIN`\|`AUDIT`）, event_name, payload（`bytea`，proto 编码）, created_at | `PRIMARY KEY(id)`；`INDEX(txid, id)`；写入者：任何模块经 `Outbox.Append` 在自己的业务事务中写入；审计事件即 `category = AUDIT` 的行（ADR-0014 补充 0.3.9） |
| `outbox_cursors` | consumer（如 `audit.dispatcher`、`audit.sink.<name>`、`notifier`、`usage.meter`、`gateway.routes`）, last_txid（`xid8`）, last_id, updated_at | `PRIMARY KEY(consumer)`；只由该消费者经 `OutboxCursor.Advance` 在其处理事务中推进（只增不减） |
| `leases` | name（如 `global`）, holder（副本身份 + 本次获取的随机值）, expires_at | ADR-0004 决策 3；ADR-0018 补充 0.3.8 §7 |
| `shard_leases` | shard_id, agent_instance_id, local_term, holder_id, epoch, expires_at, renewed_at | 只经 `ShardLeaseStore` 写入；获取语句是 epoch 的唯一递增点（INV-RT-012）；续约不改 epoch |
| `idempotency_keys` | key, principal_id, method, request_hash, response, completed, expires_at | TTL 24 h；`response` 不含一次性明文（INV-IAM-004） |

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

### 4.1 提交水位游标（ADR-0004 补充 0.3.9）

```
Next(tx, consumer, filter, max):
  cur := SELECT last_txid, last_id FROM outbox_cursors WHERE consumer = :c
  SELECT … FROM outbox
   WHERE (txid, id) > (:cur.last_txid, :cur.last_id)
     AND txid < pg_snapshot_xmin(pg_current_snapshot())      -- 低于提交水位：这些事务都已结束
     AND category = ANY(:filter.categories) AND event_name LIKE ANY(:filter.prefixes)
   ORDER BY txid, id LIMIT :max
Advance(tx, consumer, pos):   -- 与本批处理结果同一事务提交
  UPDATE outbox_cursors SET last_txid = :pos.txid, last_id = :pos.id, updated_at = now()
   WHERE consumer = :c AND (last_txid, last_id) < (:pos.txid, :pos.id)
Cleanup():                    -- global_lease 持有者上的周期任务
  DELETE FROM outbox WHERE (txid, id) <= (SELECT min((last_txid, last_id)) FROM outbox_cursors)
```

- 过滤条件只影响返回哪些行，游标按读到的最后一行（含被过滤掉的行）推进，避免过滤后的空洞反复扫描。
- 长事务会使水位停在其 `txid` 之前：可见时间推迟，但不会丢失；`idekube_db_outbox_watermark_lag_seconds` 告警。
- 认领式消费（`FOR UPDATE SKIP LOCKED`）只用于带逐行状态的队列表（如 `notification_deliveries`），不用于 outbox。

### 4.2 租约语句与写回谓词（ADR-0018 补充 0.3.6 §1、0.3.8 §2、0.3.9 §4）

- `ShardLeaseStore.Acquire`：`UPDATE shard_leases SET holder_id = :h, agent_instance_id = :a, local_term = :t, epoch = GREATEST(epoch, :lastKnownEpoch) + 1, expires_at = now() + :ttl, renewed_at = now() WHERE shard_id = :s AND (expires_at < now() OR (agent_instance_id = :a AND renewed_at < now() - :staleAfter) OR local_term < :t)`（首次获取以 `INSERT … ON CONFLICT DO NOTHING` 建行）。调用方（runtime）在同一事务中**先**以 `FOR SHARE` 读取并校验 `shards` 行（凭据代、非 `DECOMMISSIONED`），db 的语句不读取 `shards`。
- `ShardLeaseStore.Invalidate`：`SELECT … FROM shard_leases WHERE shard_id = :s FOR UPDATE`，要求 `expires_at < now()`，然后 `holder_id = NULL, expires_at = now(), epoch = epoch + 1`。调用方（runtime 的强制退役）在同一事务中**先**锁 Cluster 行（Cluster 强制退役时）与 `shards` 行。
- 统一加锁顺序：`clusters` → `shards` → `shard_leases`（ADR-0018 补充 0.3.9 §4）。
- 写回谓词：`ShardLeaseFence{ShardID, Holder, Epoch}.Predicate()` 生成 `EXISTS (SELECT 1 FROM shard_leases l WHERE l.shard_id = $1 AND l.holder_id = $2 AND l.epoch = $3 AND l.expires_at > now() FOR SHARE)`；`GlobalLeaseFence{Holder}.Predicate()` 生成 `EXISTS (SELECT 1 FROM leases WHERE name = 'global' AND holder = $1 AND expires_at > now() FOR SHARE)`。调用方以 `AND` 拼入自己的 `UPDATE`，任何模块的 SQL 都不直接写出租约表名。

## 5. 配置项

```yaml
db:
  dsn: ${env:IDEKUBE_DB_DSN}
  listenDsn: ${env:IDEKUBE_DB_LISTEN_DSN}   # LISTEN/NOTIFY 专用直连（不经 PgBouncer 事务模式）
  outbox:
    cleanupInterval: 5m                     # [Assumption，A-012]
    batchSize: 200
  idempotency:
    ttl: 24h
```

## 6. 依赖

只依赖 `internal/gen`（生成层）与 PostgreSQL（≥ 14，`xid8` 与 `pg_current_xact_id()` 自 PostgreSQL 13 起可用）。`GlobalScope` 的审计经自己定义的回调接口 `ScopeAuditHook`，由组装层接到 observability 的 `Auditor`（ADR-0020 补充 0.3.7 §1）。

## 7. 失败行为

| 失败 | 行为 |
|---|---|
| outbox 插入失败 | 调用方业务事务失败（DB 写路径的强制审计层，fail-closed，INV-OBS-001） |
| 长事务使提交水位停滞 | 游标消费者暂停推进（不丢失）；`idekube_db_outbox_watermark_lag_seconds` 告警 |
| 某消费者长期不推进（被禁用或故障） | outbox 不清理该消费者之后的行；`idekube_db_outbox_consumer_lag{consumer}` 告警；禁用的消费者须显式注销 |
| 获取与强制退役并发 | 按统一加锁顺序串行化；若出现 `40P01`，强制退役返回 `ABORTED`，可重试，不部分生效 |
| `Invalidate` 时租约仍有效 | `ErrLeaseHeld`（强制退役的失联守卫本应先拒绝） |

## 8. 并发规则

- 事务隔离级别固定为 READ COMMITTED：跨模块的序列化点（INV-TEN-007/011 的祖先链锁、INV-IAM-009 的 `users` 行锁、INV-WS-014 的 `LockForBinding`）依赖"取得行锁后的下一条语句读取已提交结果"。
- 游标只由其消费者推进，推进与处理结果同一事务提交；同一消费者同一时刻只有一个运行者（`global_lease` 持有者或该 Shard 的租约持有者）。
- 写回谓词以 `FOR SHARE` 读取租约行：易主语句（`FOR UPDATE`）等待在途写回提交。

## 9. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_db_lease_holder` | gauge | lease |
| `idekube_db_outbox_rows` | gauge | category |
| `idekube_db_outbox_watermark_lag_seconds` | gauge | —（最老的未结束写事务使水位落后的时长） |
| `idekube_db_outbox_consumer_lag` | gauge | consumer（游标之后、水位以下的行数） |
| `idekube_db_outbox_cleanup_deleted_total` | counter | — |

## 10. 验收标准（指针）

AC-OBS-001、AC-OBS-010 (10)(12)、AC-RT-020（加锁顺序变体）、AC-RT-024、AC-INV-TEN-001。

## 11. 开放问题

无。
