# ADR-0004：控制面无状态化与状态存储

| 项目 | 值 |
|---|---|
| 状态 | proposed |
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
