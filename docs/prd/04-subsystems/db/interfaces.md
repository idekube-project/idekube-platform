# 子系统接口：平台基础数据层（db）

| 项目 | 值 |
|---|---|
| 标题 | db 子系统接口（`internal/core/db`） |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [spec.md](spec.md), [ADR-0020](../../03-architecture/adr/ADR-0020-module-dependency-direction.md)（补充 0.3.9 §1） |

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
type Repository struct { /* 模块仓储的共享基类：持有 TxRunner 与 ScopeAuditHook；按 TenantScope 生成 WHERE 片段；CI 拒绝不经它的租户表 SQL（INV-TEN-008） */ }

// SQL 片段：谓词构造的统一返回形式；调用方以 AND 拼入自己的 WHERE，占位符由调用方重新编号
type Fragment struct {
    SQL  string
    Args []any
}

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
func GlobalScope(reason string, actor Actor) TenantScope   // 每次使用经 ScopeAuditHook 产生审计 audit.global_scope.used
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
    TxID      uint64          // 写入事务号（xid8）；Append 时忽略，读取时填充
    Category  OutboxCategory
    Name      string          // 事件名，如 workspace.phase.changed、audit.event.recorded
    Payload   []byte          // proto 编码（internal/gen 的事件消息，ADR-0020 补充 0.3.8 §6）
    CreatedAt time.Time
}
type Outbox interface {
    Append(ctx context.Context, tx Tx, ev OutboxEvent) error   // 在调用方事务中插入；提交后 pg_notify('outbox', id)
}
type OutboxPosition struct {
    TxID uint64
    ID   string
}
type OutboxFilter struct {
    Categories   []OutboxCategory
    NamePrefixes []string
}
func (p OutboxPosition) Encode() string                 // base64url(txid || id)，对外不透明的续传标记（resume_token）
func DecodeOutboxPosition(token string) (OutboxPosition, error)
// 提交水位片段（0.4.0，REL-065）：生成 "<txidColumn> < pg_snapshot_xmin(pg_current_snapshot())"；
// 任何按"大于上次位置"增量读取 DB 表的读取者都以 (txid, id) 为位置并使用它（spec §4.1；如 iam 的 revocations）
func WatermarkPredicate(txidColumn string) Fragment
var ErrPositionExpired = errors.New("db: position is older than the outbox cleanup boundary")
// 提交水位游标：只返回低于提交水位的行，按 (txid, id) 升序（spec §4.1、§4.3）
type OutboxCursor interface {
    // 持久游标（outbox_cursors 中一行；只有 spec §4.3 登记表中"持久游标"类的消费者使用）
    Next(ctx context.Context, tx Tx, consumer string, filter OutboxFilter, max int) (events []OutboxEvent, last OutboxPosition, err error)   // 0.4.0：以 FOR UPDATE 读取游标行；last 为读到的最后一行（含被过滤的行）
    Advance(ctx context.Context, tx Tx, consumer string, pos OutboxPosition) error   // 只增不减；与本批处理结果同一事务提交
    Register(ctx context.Context, consumer string) error     // 从注册时的水位开始；已存在则不变
    Unregister(ctx context.Context, consumer string) error   // 只由运维子命令 admin outbox unregister-consumer 调用（spec §4.4，写 L0 审计）
    // 广播读取者（0.4.0，ARCH-072）：无持久状态，不参与清理计算；pos 早于清理边界 → ErrPositionExpired，调用方回退到源表全量快照
    ReadFrom(ctx context.Context, tx Tx, pos OutboxPosition, filter OutboxFilter, max int) (events []OutboxEvent, last OutboxPosition, err error)
    CurrentPosition(ctx context.Context, tx Tx) (OutboxPosition, error)   // 当前提交水位以下的最大位置；广播读取者在发送全量快照的同一快照中取得续传起点
}

// ---- 租约 ----
// global_lease（ADR-0004 决策 3；holder 每次获取唯一，ADR-0018 补充 0.3.8 §7）
type LeaseStore interface {
    Acquire(ctx context.Context, name, replicaID string, ttl time.Duration) (holder string, ok bool, err error)   // holder = replicaID + 本次随机值
    Renew(ctx context.Context, name, holder string, ttl time.Duration) (bool, error)
    Release(ctx context.Context, name, holder string) error
}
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
    Release(ctx context.Context, shardID, holderID string) error
    Invalidate(ctx context.Context, tx Tx, shardID string) (ShardLease, error)   // FOR UPDATE；租约仍有效 → ErrLeaseHeld；置 holder_id=NULL、expires_at=now()、epoch+1
    Get(ctx context.Context, shardID string) (ShardLease, error)                 // 只读，供 Agent 连通性派生
}
// 写回谓词：生成以 FOR SHARE 读取租约行的 EXISTS 片段（spec §4.2）；0.4.0：调用方先 FOR UPDATE 锁定工作空间行，带谓词的 UPDATE 是事务的最后一条语句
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
    IdleInTransactionSessionTimeout, StatementTimeout, LockTimeout, WritebackLockTimeout time.Duration
}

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
    // fn 返回 ErrBatchStop 时停止，剩余项记 NOT_RUN
    Run(ctx context.Context, idempotencyKey string, itemIDs []string, fn func(ctx context.Context, tx Tx, itemID string) (BatchItemOutcome, string, error)) ([]BatchItemResult, error)
}
var ErrBatchStop = errors.New("db: batch precondition no longer holds")

// ---- 幂等中间件（TTL 24 h；response 不得含一次性明文，NFR-SEC-010 (4)）----
type IdempotencyRecord struct {
    Key       string
    Response  []byte
    Completed bool
    ExpiresAt time.Time
}
type IdempotencyStore interface {
    Begin(ctx context.Context, tx Tx, key, principalID, method string, requestHash []byte) (rec IdempotencyRecord, existing bool, err error)
    Complete(ctx context.Context, tx Tx, key string, response []byte) error
}
```

## 2. 错误

`ErrLeaseHeld`（`Invalidate` 时租约仍有效）、`ErrPositionExpired`（0.4.0：广播读取的位置早于清理边界）、`ErrBatchStop`（0.4.0）、`ErrNotFound`、`ErrConflict`（CAS 影响 0 行时由调用方映射为 `WORKSPACE_BUSY`/`CONFLICT` 等）。db 不定义对外的错误原因字符串，由调用方模块映射。

## 3. 指标

见 spec §9。
