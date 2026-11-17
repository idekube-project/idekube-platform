# 子系统接口：平台基础数据层（db）

| 项目 | 值 |
|---|---|
| 标题 | db 子系统接口（`internal/core/db`） |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [spec.md](spec.md), [ADR-0020](../../03-architecture/adr/ADR-0020-module-dependency-direction.md)（补充 0.3.9 §1） |

> 0.7.4 变更（所有者 2026-11-02 批准租约时钟修复，并授权本 session 的架构取舍）：租约接口签名不变；明确 Acquire/Renew/Invalidate 与写回谓词的锁后实际时间语义（spec §4.2、ADR-0018 补充 0.7.4）。
> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：`OutboxPosition.External`、`DecodeOutboxPosition` 与 `ChangeGeneration` 注释中 0.7.2 标的 proposed 改为 decided；§2 正文的哨兵错误清单补 `ErrOutboxEventExists`（Go 块已有）。
> 0.7.2 变更：`OutboxPosition.External`（proposed，OQ-096，ADR-0030 补充 0.7.2：外部位置超前只回退全量、不报告证据）；配置键 `db.listenDsn` 改名为 `db.directDsn`（所有者 2026-10-31 批准，OQ-094；Go 签名中的参数名随 T-BASE-14a 的代码改名同步）；已批准修复的 Go 块变化（修复任务 F2/F3 同步，本版加注 0.7.2）：`DB.InTx` 的提交不随 ctx 取消、`ErrCommitOutcomeUnknown`；`GlobalScope` 须在读写事务中使用；`WatermarkPredicate` 改为两个标量子查询；`Next` 在游标落后于清理边界时返回 `ErrPositionExpired`；`Register` 与清理批次串行；`OutboxCleaner.Cleanup` 每批先取锁再读游标与 head、`OutboxCleaner.Reset` 与 `Sampler.Reset`；`ShardLeaseStore.Release` 增加 epoch；`BatchRunner.Run` 与 `IdempotencyStore.Complete` 增加 principalID、`IdempotencySubKeySeparator`，幂等键按主体划分。含 proposed 内容，状态由 Stable 转为 Review。
> 0.7.1 变更（MS-00 收尾，所有者 2026-10-31 批准按实现同步，变更请求 B3）：Go 块按 `go doc ./internal/core/db` 补齐已实现的导出 API（`DB`/`Open`/`ConnectHook`、`And`/`Join`、`Repository` 的方法、`OutboxCursorStore`（`CursorPosition`、`RecordSnapshotFallback`）、`OutboxCleaner`、`OutboxListener`、`Migrator`/`SchemaStatus`/`LatestSchemaVersion`、`InspectServer`/`ServerInspection`/`CheckIdentityDetection`、`Sampler`、`IdempotencyConfig`/`PurgeExpiredIdempotencyKeys`、`SessionTimeoutKind`/`ClassifySessionTimeout`/`SetWritebackLockTimeout`、`ErrConflict` 等）；位置的写法统一为三元组 `(generation, txid, id)`；`CurrentPosition` 的调用顺序取代"同一快照"的表述；`ErrConflict` 的对外映射按 ADR-0008 补充 0.7.1。`RecoveryState`、`GenerationChangeHook` 与 `internal/core/db/recovery` 为 MS-01（T-BASE-13）的设计，尚未实现。
> 0.6.1 变更（所有者裁决 11、13）：`GenerationChange` 删除 `SkipCredentialInvalidation`，删除 `ExpectSwitchover`；世代变更不再经 iam 写全局撤销条目（ADR-0033）。
> 0.6.0 变更（ADR-0030）：`OutboxPosition` 增加 `Generation`，`WatermarkPredicate` 接收世代列，新增 `ErrPositionAhead`；`RecoveryState` 改为数据库世代接口（`Snapshot`、`ReportEvidence`、`ChangeGeneration`），删除 `DeletionGate` 与 `ErrDeletionGateClosed`；新增回调接口 `GenerationChangeHook`。
> 0.5.0 变更：新增 `RecoveryState` 与 `DeletionGate`（spec §4.7，ADR-0022/0027）。
> 0.4.0 变更：`SubtreeScope` 改收 tenancy 解析的 Team ID 列表，片段只引用调用方传入的列（ARCH-074）；`ScopeAuditHook.OnGlobalScope` 带 `tx` 并返回 `error`（ARCH-075 (3)）；`OutboxCursor.ReadFrom`、`ErrPositionExpired` 与位置编码（ARCH-072、REL-068）；`WatermarkPredicate`（REL-065，用户裁决 3）；`BatchRunner`（用户裁决 4）；`SessionConfig`（ARCH-073、REL-069）。
> 0.3.9 新增（ARCH-066）：其他模块 Go 签名中的 `db.*` 限定名都在本文档定义；traceability §6 的类型解析检查据此判定。

## 1. 内部接口（Go）

```go
package db // internal/core/db；无包级可变状态

// ---- 事务与仓储 ----
type Tx interface {
    Exec(ctx context.Context, sql string, args ...any) (int64, error)   // 返回影响行数；写回 CAS 以 0 行判定失败
    Query(ctx context.Context, sql string, args ...any) (Rows, error)
    QueryRow(ctx context.Context, sql string, args ...any) Row
}
type Rows interface { Next() bool; Scan(dest ...any) error; Err() error; Close() }
type Row interface { Scan(dest ...any) error }
type TxOptions struct { ReadOnly bool }   // 隔离级别固定为 READ COMMITTED（spec §8）
type TxRunner interface {
    InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error   // fn 返回错误即回滚
}
// Row.Scan 在查询没有结果行时返回 ErrNotFound

// 0.7.1 补记：连接池（实现 TxRunner）；池的大小取自 DSN（pool_max_conns 等）；每条连接带 SessionConfig 的超时（0.7.1 起改为每个事务开头设置，spec §4.5，T-BASE-14a）
type DB struct { /* 无导出字段 */ }
func Open(ctx context.Context, dsn string, session SessionConfig, registerer prometheus.Registerer, hooks ...ConnectHook) (*DB, error)   // 只创建池，不连接
func (d *DB) InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error   // 0.7.2：COMMIT 不随 ctx 取消，以 session.statementTimeout 为界（为 0 时无界）；连接在服务器应答前失败时返回包装 ErrCommitOutcomeUnknown 的错误
var ErrCommitOutcomeUnknown = errors.New("db: commit outcome unknown")   // 0.7.2：提交可能已生效也可能未生效；服务器以 ERROR 拒绝的提交与从未发出的提交不属于此类
func (d *DB) Ping(ctx context.Context) error                         // /readyz 使用
func (d *DB) CheckSchema(ctx context.Context) error                  // 数据库不能服务本二进制时返回 *SchemaVersionError
func (d *DB) SchemaStatus(ctx context.Context) (SchemaStatus, error)  // 关闭自动迁移时的就绪检查
func (d *DB) Close()
// 连接池把连接交出之前对每条新连接执行；返回错误即丢弃该连接（身份检测钩子由 T-BASE-13 提供）
type ConnectHook interface {
    AfterConnect(ctx context.Context, conn *pgx.Conn) error
}
// 0.7.1 补记：方法同名包装 Tx 的方法，额外要求 TenantScope；租户表 SQL 以 {scope:<column>} 标记 team 列，执行前替换为作用域谓词，GlobalScope 在同一事务中先经 ScopeAuditHook 审计
type Repository struct { /* 模块仓储的共享基类：持有 TxRunner 与 ScopeAuditHook；CI 拒绝不经它的租户表 SQL（INV-TEN-008）；未替换的标记被 PostgreSQL 拒绝 */ }
func NewRepository(runner TxRunner, audit ScopeAuditHook) (Repository, error)
func (r Repository) InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error
func (r Repository) Exec(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) (int64, error)
func (r Repository) Query(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) (Rows, error)
func (r Repository) QueryRow(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) Row

// SQL 片段：谓词构造的统一返回形式；调用方以 AND 拼入自己的 WHERE，占位符由调用方重新编号
type Fragment struct {
    SQL  string
    Args []any
}
func And(parts ...Fragment) (Fragment, error)               // 0.7.1 补记：各部分加括号后以 AND 连接，并重新编号占位符
func Join(sep string, parts ...Fragment) (Fragment, error)  // 0.7.1 补记：以 sep 连接，后面片段的占位符顺延到前面片段的参数之后

// ---- 审计主体（不依赖 iam.Principal，ADR-0020 §2）----
type ActorType string
const (
    ActorUser     ActorType = "USER"
    ActorService  ActorType = "SERVICE"
    ActorSystem   ActorType = "SYSTEM"
    ActorOperator ActorType = "OPERATOR"
)
type Actor struct {
    Type ActorType
    ID   string   // userId / serviceIdentityId / "system" / "<OS 用户>@<主机名>"
}

// ---- 租户作用域（INV-TEN-008）----
// 0.4.0（ARCH-074）：片段只引用调用方传入的列（teamColumn），不引用任何其他表；db 不知道 Team 树
type TenantScope interface {
    Predicate(teamColumn string) Fragment   // TeamScope: <col> = $1；SubtreeScope: <col> = ANY($1)；GlobalScope: TRUE
}
func TeamScope(teamID string) TenantScope
func SubtreeScope(teamIDs []string) TenantScope   // 0.4.0：Team ID 列表由 tenancy 的 TeamTree.SubtreeScope 在调用方事务中解析（tenancy interfaces §2）
func GlobalScope(reason string, actor Actor) TenantScope   // 每次使用经 ScopeAuditHook 产生审计 audit.global_scope.used；0.7.2：审计写在查询的事务中，因此即使只读也须在读写事务中使用，只读事务中执行任何语句之前即失败
// 回调接口：db 定义，组装层接到 observability 的 Auditor（ADR-0020 补充 0.3.7 §1）
// 0.4.0（ARCH-075 (3)）：在调用方事务中写审计；返回错误时 Repository 使该查询失败（INV-OBS-001 fail-closed）
type ScopeAuditHook interface {
    OnGlobalScope(ctx context.Context, tx Tx, reason string, actor Actor) error
}

// ---- 事务 outbox（ADR-0004 补充 0.3.9）----
type OutboxCategory string
const (
    OutboxDomain OutboxCategory = "DOMAIN"
    OutboxAudit  OutboxCategory = "AUDIT"
)
type OutboxEvent struct {
    ID        string          // 生产者生成的 ULID（跨层去重键）
    Generation int64          // 写入时的数据库世代；Append 时忽略，读取时填充；(Generation, TxID, ID) 即该事件的位置
    TxID      uint64          // 写入事务号（xid8）；Append 时忽略，读取时填充
    Category  OutboxCategory
    Name      string          // 事件名，如 workspace.phase.changed、audit.event.recorded
    Payload   []byte          // proto 编码（internal/gen 的事件消息，ADR-0020 补充 0.3.8 §6）
    CreatedAt time.Time
}
type Outbox interface {
    Append(ctx context.Context, tx Tx, ev OutboxEvent) error   // 在调用方事务中插入；提交后 pg_notify('outbox', id)；outbox 已有同 ID 的事件 → ErrOutboxEventExists
}
func NewOutbox() Outbox
var ErrOutboxEventExists = errors.New("db: the outbox already holds an event with this id")   // 事件 ID 唯一，即同一事件已由更早的事务写入（如提交报错但已生效的一次尝试）
type OutboxPosition struct {
    Generation int64   // 0.6.0：数据库世代（ADR-0030）
    TxID       uint64
    ID         string
    External   bool    // 0.7.2 提出、0.7.3 decided（OQ-096）：只由 DecodeOutboxPosition 置 true（远端提交的续传标记）；不参与排序与编码。外部位置超前只回退全量（ErrPositionExpired），不报告 POSITION_AHEAD
}
type OutboxFilter struct {
    Categories   []OutboxCategory
    NamePrefixes []string
}
func (p OutboxPosition) Encode() string                 // base64url(generation || txid || id)，对外不透明的续传标记（resume_token）
func DecodeOutboxPosition(token string) (OutboxPosition, error)   // 0.7.2 提出、0.7.3 decided：返回的位置 External = true
// 提交水位片段（0.4.0，REL-065；0.6.0 加世代）：生成 "<generationColumn> < (SELECT idk_db_generation()) OR <txidColumn> < (SELECT pg_snapshot_xmin(pg_current_snapshot()))"（0.7.2：标量子查询，每条语句只求值一次）；
// 任何按"大于上次位置"增量读取 DB 表的读取者都以 (generation, txid, id) 为位置并使用它（spec §4.1；如 iam 的 revocations）
func WatermarkPredicate(generationColumn, txidColumn string) Fragment
var ErrPositionExpired = errors.New("db: position is older than the outbox cleanup boundary or the current database generation")
var ErrPositionAhead = errors.New("db: position is ahead of the current transaction id in the same generation")   // 0.6.0：同时触发世代变更（0.7.2 提出、0.7.3 decided：只有平台自持的位置触发）
// 提交水位游标：只返回旧世代或低于提交水位的行，按 (generation, txid, id) 升序（spec §4.1、§4.3）
type OutboxCursor interface {
    // 持久游标（outbox_cursors 中一行；只有 spec §4.3 登记表中"持久游标"类的消费者使用）
    Next(ctx context.Context, tx Tx, consumer string, filter OutboxFilter, limit int) (events []OutboxEvent, last OutboxPosition, err error)   // 0.4.0：以 FOR UPDATE 读取游标行；last 为读到的最后一行（含被过滤的行）；0.7.2：游标落后于清理边界（未读的行已被删除）→ ErrPositionExpired
    Advance(ctx context.Context, tx Tx, consumer string, pos OutboxPosition) error   // 只增不减；与本批处理结果同一事务提交
    Register(ctx context.Context, consumer string) error     // 从注册时的水位开始；已存在则不变；0.7.2：与每个清理批次经同一事务级 advisory lock 串行，新游标不会起始于被清理删除的行之前
    Unregister(ctx context.Context, consumer string) error   // 只由运维子命令 admin outbox unregister-consumer 调用（spec §4.4，写 L0 审计）
    // 广播读取者（0.4.0，ARCH-072）：无持久状态，不参与清理计算；pos 早于清理边界 → ErrPositionExpired，调用方回退到源表全量快照
    ReadFrom(ctx context.Context, tx Tx, pos OutboxPosition, filter OutboxFilter, limit int) (events []OutboxEvent, last OutboxPosition, err error)
    // 全量快照的续传起点：max(提交水位以下的最后一行, 清理边界, 当前世代的起点)。READ COMMITTED 下每条语句各取一个快照，
    // 因此须在同一事务中先调用它、再做源表的快照读取（0.7.1 更正"同一快照"的表述，spec §4.1）
    CurrentPosition(ctx context.Context, tx Tx) (OutboxPosition, error)
}

// 0.7.1 补记：OutboxCursor 的实现（outbox_cursors 中的持久游标与无状态的广播读取）
type OutboxCursorStore struct { /* 无导出字段 */ }
func NewOutboxCursorStore(runner TxRunner, reporter EvidenceReporter, registerer prometheus.Registerer) (*OutboxCursorStore, error)
func (s *OutboxCursorStore) CursorPosition(ctx context.Context, tx Tx, consumer string) (OutboxPosition, error)   // 读取持久游标并锁定其行直到 tx 结束
func (s *OutboxCursorStore) RecordSnapshotFallback(reader string)   // 广播读取者在 ErrPositionExpired 后回退到全量快照时计数
// 0.7.1 补记：清理（只由 global_lease 持有者运行，spec §4.1）
type OutboxCleanupConfig struct {
    BatchSize      int             // 每个清理事务删除的行数上限（db.outbox.cleanupBatchSize）
    RetentionFloor time.Duration   // db.outbox.retentionFloor
}
type OutboxCleanupResult struct {
    Deleted           int64
    Batches           int    // 至少删除了一行的事务数
    NoDurableConsumer bool   // outbox_cursors 为空，本轮未删除
}
type OutboxCleaner struct { /* 无导出字段 */ }
func NewOutboxCleaner(runner TxRunner, config OutboxCleanupConfig, registerer prometheus.Registerer) (*OutboxCleaner, error)
func (c *OutboxCleaner) Cleanup(ctx context.Context) (OutboxCleanupResult, error)   // 0.7.2：每批一个事务：先取游标注册锁，再读游标、后读 head，按最慢游标删除；任何游标超前 → ErrPositionAhead，该批不删除任何行
func (c *OutboxCleaner) Reset()   // 0.7.2：停止导出清理的 gauge 直到下一轮；副本不再持有 global_lease 时调用
// 0.7.1 补记：唤醒（LISTEN outbox）。只使用直连（0.7.2 起配置键为 db.directDsn，原 listenDsn），从不使用池中的连接
type OutboxListenerConfig struct {
    ReconnectMinBackoff, ReconnectMaxBackoff time.Duration   // db.listener.*：首次失败后等待 min，之后翻倍到 max
    PingInterval                             time.Duration   // db.listener.pingInterval
}
type OutboxListener struct { /* 无导出字段 */ }
func NewOutboxListener(listenDSN string, session SessionConfig, config OutboxListenerConfig, registerer prometheus.Registerer, logger *slog.Logger) (*OutboxListener, error)
func (l *OutboxListener) Run(ctx context.Context) error   // 监听直到 ctx 结束，有界退避重连；只能运行一次
// 返回 outbox ID 的通道；每次（重）连接后先送一个空 ID（断线期间的通知已丢失，订阅者须重扫）；缓冲区满即丢弃该唤醒并计 idekube_db_outbox_wakeups_dropped_total
func (l *OutboxListener) Subscribe(buffer int) (<-chan string, func(), error)

// ---- 租约 ----
// 时间判定统一按 spec §4.2：先锁租约行，再以数据库实际时间 clock_timestamp() 判定；有效 >，过期 <=。
// global_lease（ADR-0004 决策 3；holder 每次获取唯一，ADR-0018 补充 0.3.8 §7）
const GlobalLeaseName = "global"   // global_lease 在 leases 中的 name；GlobalLeaseFence 只针对它
type LeaseStore interface {
    Acquire(ctx context.Context, name, replicaID string, ttl time.Duration) (holder string, ok bool, err error)   // holder = replicaID + 本次随机值
    Renew(ctx context.Context, name, holder string, ttl time.Duration) (bool, error)
    Release(ctx context.Context, name, holder string) error   // 失败时调用方也已停止使用租约：idekube_db_lease_holder 先置 0，租约在 TTL 后过期
}
func NewLeaseStore(runner TxRunner, registerer prometheus.Registerer) (LeaseStore, error)
type ShardLeaseAcquire struct {
    ShardID, AgentInstanceID, HolderID string
    LocalTerm, LastKnownEpoch          int64
    StaleAfter, TTL                    time.Duration
}
type ShardLease struct {
    ShardID, AgentInstanceID, HolderID string
    LocalTerm, Epoch                   int64
    ExpiresAt, RenewedAt               time.Time
}
// 只由 runtime 调用（T-BASE-07c 的调用方检查）；调用方先在同一事务按 spec §4.2 的统一加锁顺序加锁并校验（强制退役：clusters → shards → ApplyShardLoss(workspaces) → Invalidate）
type ShardLeaseStore interface {
    Acquire(ctx context.Context, tx Tx, in ShardLeaseAcquire) (lease ShardLease, ok bool, err error)   // 条件 (a)(b)(c)；epoch = GREATEST(epoch, lastKnownEpoch) + 1
    Renew(ctx context.Context, shardID, holderID string, epoch int64, ttl time.Duration) (bool, error)  // 不改 epoch；0 行即失去租约
    Release(ctx context.Context, shardID, holderID string, epoch int64) error   // 0.7.2：只释放该 epoch 的租约：holderID 标识 controller 副本，同一副本可能已持有更新的 epoch
    Invalidate(ctx context.Context, tx Tx, shardID string) (ShardLease, error)   // 先 FOR UPDATE，后一语句按实际时间判定过期；仍有效 → ErrLeaseHeld；置 holder_id=NULL、expires_at=clock_timestamp()、epoch+1
    Get(ctx context.Context, shardID string) (ShardLease, error)                 // 只读，供 Agent 连通性派生
}
func NewShardLeaseStore(runner TxRunner, registerer prometheus.Registerer) (ShardLeaseStore, error)
// 写回谓词：EXISTS 内以 MATERIALIZED CTE 先 FOR SHARE 锁定租约行，外层再按 clock_timestamp() 判断有效；调用方先 FOR UPDATE 锁定工作空间行，带谓词的 UPDATE 是事务的最后一条语句
type ShardLeaseFence struct {
    ShardID, Holder string
    Epoch           int64
}
type GlobalLeaseFence struct {
    Holder string
}
func (f ShardLeaseFence) Predicate() Fragment
func (f GlobalLeaseFence) Predicate() Fragment

// ---- 数据库会话（0.4.0，spec §4.5；值来自配置 db.session.*，不硬编码）----
type SessionConfig struct {
    IdleInTransactionSessionTimeout, StatementTimeout, LockTimeout, WritebackLockTimeout time.Duration   // 0 = 关闭该超时；WritebackLockTimeout 必须设置且不大于 LockTimeout
}
func SetWritebackLockTimeout(ctx context.Context, tx Tx) error   // 0.7.1 补记：set_config('lock_timeout', writebackLockTimeout, true)；写回与续约路径先调用它
type SessionTimeoutKind string   // 0.7.1 补记：idekube_db_session_timeouts_total 的标签值
const (
    SessionTimeoutIdleInTransaction SessionTimeoutKind = "idle_in_transaction"
    SessionTimeoutStatement         SessionTimeoutKind = "statement"
    SessionTimeoutLock              SessionTimeoutKind = "lock"
)
func ClassifySessionTimeout(err error) (SessionTimeoutKind, bool)   // 会话超时引起的错误可重试，RPC 映射为 UNAVAILABLE；调用方自己的取消不算

// ---- 批量管理操作（0.4.0，用户裁决 4，spec §4.6）：每个工作空间一个短事务、逐项结果、按子键幂等 ----
type BatchItemOutcome string
const (
    BatchSucceeded BatchItemOutcome = "SUCCEEDED"
    BatchSkipped   BatchItemOutcome = "SKIPPED"
    BatchFailed    BatchItemOutcome = "FAILED"
    BatchNotRun    BatchItemOutcome = "NOT_RUN"   // 前提变化后停止，剩余项未执行
)
type BatchItemResult struct {
    ItemID  string
    Outcome BatchItemOutcome
    Reason  string   // 跳过或失败的原因（错误原因字符串，如 WORKSPACE_NOT_STOPPED）
}
type BatchRunner interface {
    // 对每个 itemID 在独立事务中调用 fn；idempotencyKey 非空时以 idempotencyKey+"/"+itemID 记录并重放子项结果；
    // fn 返回 ErrBatchStop 时停止，剩余项记 NOT_RUN；0.7.2：幂等键属于 principalID（父记录与子项记录都在该主体之下）
    Run(ctx context.Context, idempotencyKey, principalID string, itemIDs []string, fn func(ctx context.Context, tx Tx, itemID string) (BatchItemOutcome, string, error)) ([]BatchItemResult, error)
}
var ErrBatchStop = errors.New("db: batch precondition no longer holds")
const IdempotencySubKeySeparator = "/"   // 0.7.2：子项键 = idempotencyKey + IdempotencySubKeySeparator + itemID；客户端发送的幂等键不得包含它（RPC 层以 INVALID_ARGUMENT 拒绝）
func NewBatchRunner(runner TxRunner) (BatchRunner, error)
// 0.7.1 补记（实现的语义）：fn 返回 nil 即提交该子项；有幂等键时调用方须事先开始父记录，已提交的子项记录在 key+"/"+itemID 下，重放直接返回记录的结果；
// fn 返回 ErrBatchStop → 回滚该子项并结束，它与其余子项为 NOT_RUN（不记录，重放时会执行）；其他错误回滚该子项：带 FAILED 与原因时该子项失败（不记录）、批继续，否则 Run 连同已有结果返回该错误

// ---- 幂等中间件（TTL 24 h；response 不得含一次性明文，NFR-SEC-010 (4)）----
type IdempotencyRecord struct {
    Key       string
    Response  []byte
    Completed bool
    ExpiresAt time.Time
}
type IdempotencyStore interface {
    // 0.7.2：键按主体划分（主键 (principal_id, key)，迁移 000006）：不同主体的同一键是两条记录
    // 创建记录，或返回该主体该键的有效记录并置 existing；方法或请求哈希不同的记录 → ErrConflict，且不暴露其响应
    Begin(ctx context.Context, tx Tx, key, principalID, method string, requestHash []byte) (rec IdempotencyRecord, existing bool, err error)
    Complete(ctx context.Context, tx Tx, key, principalID string, response []byte) error   // 0.7.2：只完成该主体已开始、未完成的记录
}
type IdempotencyConfig struct { TTL time.Duration }   // 0.7.1 补记：db.idempotency.ttl
func NewIdempotencyStore(config IdempotencyConfig) (IdempotencyStore, error)
func PurgeExpiredIdempotencyKeys(ctx context.Context, tx Tx, limit int) (int64, error)   // 0.7.1 补记：在 tx 中至多删除 limit 条过期记录；global_lease 持有者按 db.idempotency.purgeInterval 以短事务重复调用，直到返回值小于 limit
// 0.7.1：幂等中间件位于 internal/apiserver（ADR-0020 补充 0.7.1 第 2 条；0.7.2 decided，OQ-093）；同一键用于不同请求 → ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED，
// 响应含机密时不缓存、重放返回 FAILED_PRECONDITION/IDEMPOTENCY_RESPONSE_NOT_STORED（ADR-0008 补充 0.7.1）

// ---- 迁移（0.7.1 补记）：二进制内嵌的只前进迁移，在自己的连接上执行，会话超时取 MigrationConfig ----
type Migration struct { Version uint; File string }
type MigrationConfig struct { StatementTimeout time.Duration }   // db.migration.statementTimeout：每个迁移事务与迁移会话的锁等待上限
type Migrator struct { /* 无导出字段 */ }
func NewMigrator(dsn string, session SessionConfig, migration MigrationConfig) (*Migrator, error)   // 0.7.2 decided（OQ-094）：dsn 取直连 db.directDsn（原 listenDsn），为空时用 db.dsn
func (m *Migrator) Latest() uint
func (m *Migrator) Status(ctx context.Context) (SchemaStatus, error)
func (m *Migrator) Pending(status SchemaStatus) []Migration          // 高于 status.Current 的内嵌迁移，旧的在前
func (m *Migrator) Up(ctx context.Context) (from, to uint, err error) // 并发调用者以 advisory lock 串行化，恰有一个执行每个迁移；to 是本次最后成功执行的版本，随后失败、中断或末尾读回版本失败时也如此；from == to 表示本次未执行；ctx 结束时进行中的迁移执行完、不再开始下一个
type SchemaStatus struct {
    Current uint   // 首次迁移前为 0
    Dirty   bool   // 迁移 Current 失败；每个迁移文件一个事务，因此它没有任何部分生效
    Latest  uint
}
func (s SchemaStatus) Check() error   // 数据库落后于本二进制或 dirty 时失败；更新的 schema 通过（滚动升级期间上一版本照常服务）
type SchemaVersionError struct { Current, Latest uint; Dirty bool }
func LatestSchemaVersion() (uint, error)

// ---- 实例检查（0.7.1 补记，admin preflight 使用，spec §4.5）----
type Setting[T any] struct { Value T; Visible bool }   // Visible = false：本版本没有该设置或平台角色无权读取
type PreparedTransaction struct { Database string; Prepared time.Time }
type WatermarkBlocker struct { Database, ApplicationName string; Started time.Time; Prepared bool }   // 持有最老事务号的事务；不含语句文本
type ServerInspection struct {
    MaxPreparedTransactions Setting[int]
    ArchiveMode, WALLevel, ArchiveCommand, ArchiveLibrary Setting[string]
    ArchiveTimeout          Setting[time.Duration]   // 0 = 不强制切换 WAL
    PreparedTransactions    []PreparedTransaction    // 实例上全部预备事务，最老的在前
    OldestTransaction       *WatermarkBlocker        // 没有持有事务号的事务或平台角色看不到时为 nil
}
func InspectServer(ctx context.Context, runner TxRunner) (ServerInspection, error)   // 经 pg_settings 读取，看不到的设置不报错
func CheckIdentityDetection(ctx context.Context, runner TxRunner) error             // 在自己的事务中执行身份查询；出错表示平台角色无法据身份识别恢复或切换后的数据库（A-018）

// ---- 采样（0.7.1 补记）：需要查询数据库的 gauge 由 global_lease 持有者按 db.outbox.sampleInterval 刷新，抓取时不查询数据库 ----
type SampleReport struct {
    Blocker             *WatermarkBlocker   // 没有持有事务号的事务或看不到时为 nil
    UnregisteredCursors []string            // 配置中已不存在、仍阻止清理的 audit.sink.<name> 游标
    Generation          int64
}
type Sampler struct { /* 无导出字段 */ }
func NewSampler(runner TxRunner, registerer prometheus.Registerer) (*Sampler, error)
func (s *Sampler) Sample(ctx context.Context, expectedSinkConsumers []string) (SampleReport, error)   // 一个只读事务读取全部 gauge
func (s *Sampler) Reset()   // 0.7.2：停止导出全部采样 gauge 直到下一次 Sample；副本不再持有 global_lease 时调用，不再导出上次采样的值
```

```go
// 0.6.0（spec §4.7，ADR-0030）：数据库身份与世代；派生状态 NORMAL | RECONCILING 由各范围的已对账世代计算（SM-PlatformRecovery）
// 0.7.1 注：MS-00 只实现了 Evidence 与 EvidenceReporter（OutboxCursorStore 经它报告 POSITION_AHEAD）；本块其余部分由 MS-01 的 T-BASE-13 实现
type Evidence struct {   // 0.6.0（取代 RollbackEvidence）
    Kind     string    // 强证据 "POSITION_AHEAD" | "EPOCH_REGRESSION"（触发世代变更）；中等证据 "UNRECORDED_AFTER_HWM"（只告警，只对首次登记的对象报告）
    Source   string    // 报告者组件与对象标识（如 shardId、storeId、objectKey）
    Detail   string
    Observed time.Time
    ObservedGeneration int64   // 报告者观察到的世代；同一世代内的强证据只触发一次世代变更
}
type RecoverySnapshot struct {
    Generation        int64
    HoldDeletions     bool
    DeletionNotBefore time.Time   // 零值 = 无限制
    RestorePoint      time.Time   // 估计或声明的恢复点
}
type RecoveryState interface {
    Snapshot(ctx context.Context) (RecoverySnapshot, error)              // 只读、无锁；删除执行者在每次删除调用前以独立短事务读取（spec §4.7）
    ReportEvidence(ctx context.Context, ev Evidence) error              // 强证据 → 世代变更；中等证据 → 追加并告警
}
// RecoveryState 中报告证据的部分：OutboxCursor 的实现经它报告 POSITION_AHEAD，组装层传入 RecoveryState 的实现
type EvidenceReporter interface {
    ReportEvidence(ctx context.Context, ev Evidence) error
}
// 回调接口（0.6.0）：世代变更事务内由 db 调用，组装层接到 observability（审计）；0.6.1 起 iam 不再在世代变更时写全局撤销条目（ADR-0033）
type GenerationChangeHook interface {
    OnGenerationChange(ctx context.Context, tx Tx, change GenerationChange) error
}
type GenerationChange struct { Previous, Current int64; Reason string; RestorePoint time.Time; LostWindow time.Duration }   // 0.6.1 删除 SkipCredentialInvalidation（expect-switchover 删除）
// 0.7.2 提出、0.7.3 decided（OQ-096）：ChangeGeneration 先以 SHARE 锁等待带世代的表（从 pg_attrdef 查出）上的在途写事务，再取 Current = max(Previous + 1, 数据库时钟的 Unix 毫秒数)；
// 取了 +1 一支时审计 details.clockBehind = true；GenerationChange 可增加 ClockBehind bool 字段，名称以实现为准
```

连接建立钩子与世代变更（`ChangeGeneration`）、显式声明、`Hold`/`Release`、`DismissEvidence` 由 `internal/core/db/recovery` 提供：钩子只被连接池使用，其余只被 `idekube-platform admin recovery`/`admin db` 调用（depguard 限定导入方）。0.6.1 删除 `ExpectSwitchover`。0.5.0 的 `DeletionGate`、`ErrDeletionGateClosed` 与 `Begin`/`MarkReplay`/`Dismiss`/`MarkReconciled`/`Complete` 删除（ADR-0008 补充 0.3.6）。

## 2. 错误

`ErrLeaseHeld`（`Invalidate` 时租约仍有效）、`ErrPositionExpired`（0.4.0：广播读取的位置早于清理边界或世代低于当前世代；0.7.2：`Next` 在持久游标落后于清理边界——未读的行已被删除——时也返回它，消费者停止）、`ErrPositionAhead`（0.6.0）、`ErrBatchStop`（0.4.0）、`ErrNotFound`（`Row.Scan` 无结果行）、`ErrConflict`（条件写入影响 0 行，或同一主体的幂等键属于其他请求；0.7.2 起不同主体的同一键是两条记录）、`ErrCommitOutcomeUnknown`（0.7.2，已批准的修复：提交可能已生效也可能未生效，db spec §7）、`ErrOutboxEventExists`（`Outbox.Append` 时 outbox 已有同 ID 的事件：事件 ID 唯一，即同一事件已由更早的事务写入，如提交报错但实际已生效的一次尝试；审计的 L1 记录路径把它视为已记录，observability spec §9）。db 不定义对外的错误原因字符串：RPC 层把未被调用方映射的 `ErrNotFound` 映射为 `NOT_FOUND/NOT_FOUND`、`ErrConflict` 与死锁或序列化失败映射为 `ABORTED/ABORTED`、会话超时与 `ErrCommitOutcomeUnknown` 映射为 `UNAVAILABLE/UNAVAILABLE`（后者不记 FAILURE 审计）；调用方可映射为领域原因（如 `UNAVAILABLE/WORKSPACE_BUSY`）；幂等中间件把 `Begin` 的 `ErrConflict` 映射为 `ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`（ADR-0008 补充 0.7.1）。

## 3. 指标

见 spec §9。
