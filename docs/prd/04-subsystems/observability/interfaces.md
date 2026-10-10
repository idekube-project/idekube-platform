# 子系统接口：可观测性与审计（observability）

| 项目 | 值 |
|---|---|
| 标题 | observability 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.3 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md) |

## 1. 公共 API `idekube.audit.v1` / `idekube.usage.v1`

```protobuf
service AuditService {
  rpc QueryAuditEvents(QueryAuditEventsRequest) returns (QueryAuditEventsResponse);  // perm: audit.team.read (teamId 必填) 或 audit.platform.read (teamId 可空; platform-admin / platform-auditor 持有)
  rpc ExportAuditEvents(ExportAuditEventsRequest) returns (stream ExportChunk);      // JSONL; 产生审计 audit.export
  rpc GetAuditEvent(GetAuditEventRequest) returns (AuditEvent);
}
message QueryAuditEventsRequest {
  string team_id = 1; google.protobuf.Timestamp from = 2; google.protobuf.Timestamp to = 3;
  repeated string actions = 4;            // 支持前缀 "workspace.*"
  string actor_id = 5; string resource_type = 6; string resource_id = 7; repeated Outcome outcomes = 8;
  int32 page_size = 9; string page_token = 10;
}
service UsageService {
  rpc GetTeamUsage(GetTeamUsageRequest) returns (TeamUsage);          // perm: usage.team.read ; 按 kind/user/class 聚合, period
  rpc ExportUsage(ExportUsageRequest) returns (stream ExportChunk);   // CSV
  rpc GetPlatformUsage(GetPlatformUsageRequest) returns (PlatformUsage); // perm: usage.platform.read
}
service NotificationAdminService { rpc ListRules(...); rpc UpsertRule(...); rpc DeleteRule(...); rpc TestRule(...); }   // perm: notification.manage（FR-TEN-020）
```

REST：`GET /api/v1/teams/{teamId}/audit-events?from=&to=&action=`、`GET /api/v1/admin/audit-events`、`GET /api/v1/teams/{teamId}/usage?period=2026-10`、`GET /api/v1/teams/{teamId}/usage:export`。

## 2. 插件接口

```protobuf
package idekube.plugin.audit.v1;
service AuditSink {
  rpc Describe(google.protobuf.Empty) returns (SinkDescriptor);          // type, config schema, max_batch
  rpc ValidateConfig(...) returns (...);
  rpc Deliver(DeliverRequest) returns (DeliverResponse);                 // batch of AuditEvent; 必须全成功或返回 failed_ids
  rpc Health(google.protobuf.Empty) returns (HealthResponse);
}

package idekube.plugin.notify.v1;
service Notifier {
  rpc Describe(google.protobuf.Empty) returns (NotifierDescriptor);      // type, supports_actions
  rpc Send(SendRequest) returns (SendResponse);                          // Notification{level, title, message, actions[], targets{userIds, workspaceIds, webhook}}
  rpc Health(google.protobuf.Empty) returns (HealthResponse);
}
```

## 3. 内部接口（Go，库）

```go
// 审计
type Auditor interface {
    // 在调用方事务 tx 中写 outbox（强制层）; 由 RPC 中间件自动调用, 子系统仅在非 RPC 路径 (controller 动作) 手动调用
    // 事务提交后由中间件/调用方把同一事件追加到 LocalAuditLog（冗余副本）
    Record(ctx context.Context, tx Tx, ev AuditEvent) error
}

// L0 本地审计文件（ADR-0014）；每进程一个实例，启动前初始化
type LocalAuditLog interface {
    // 同步追加并等待组提交 fsync; 返回 error 时调用方必须按 fail-closed 处理（gateway: 拒绝访问）
    Append(ctx context.Context, ev AuditEvent) error
    // gateway 补传: 从游标读取下一批; Commit 在 server 确认后推进并落盘游标
    ReadFrom(ctx context.Context, cursor Cursor, max int) ([]AuditEvent, Cursor, error)
    Commit(ctx context.Context, cursor Cursor) error
}

// server 侧接收 gateway 补传（GatewayService.ReportAuditEvents 的实现调用）
type AuditIngest interface {
    Ingest(ctx context.Context, shardID string, evs []AuditEvent) (lastPersistedID string, err error) // ON CONFLICT (id) DO NOTHING
}
func ActionFromRPC(fullMethod string) string   // proto option (idekube.audit).action 或默认推导

// 指标/日志/追踪
func Metrics() *prometheus.Registry
func Logger(ctx) *slog.Logger             // 自动注入 request_id/trace_id/实体 ID
func NewLogHandler(w io.Writer, level slog.Leveler) slog.Handler   // 包装 slog.JSONHandler：Handle(ctx, r) 从 ctx 注入字段；ReplaceAttr = RedactAttr
func RedactAttr(groups []string, a slog.Attr) slog.Attr            // 脱敏规则的唯一实现；Gateway 运维访问日志复用
const (FieldRequestID = "request_id"; FieldTraceID = "trace_id"; FieldWorkspaceID = "workspace_id" /* … 字段名常量的唯一定义 */)
func Tracer(name string) trace.Tracer

// 用量
type UsageRecorder interface {
    Start(ctx, tx Tx, ws WorkspaceRef, classID, clusterID string, at time.Time) error
    Stop(ctx, tx Tx, workspaceID string, at time.Time) error
    RecordStorage(ctx, teamID string, volumeGiB, snapshotBytes float64, at time.Time) error
}

// 通知
type Notifier interface { Notify(ctx, n Notification) error }

// 健康
func RegisterReadinessCheck(name string, fn func(ctx) error)
```

## 4. 日志字段规范

日志库：`log/slog`（JSON）。字段名常量与脱敏函数在本库定义，全平台与 Gateway 运维访问日志（gateway spec §5.9）共用；后者是唯一允许使用 zerolog 编码器的位置（需基准测试证明收益）。

| 字段 | 必填 | 说明 |
|---|---|---|
| `ts` | ✓ | RFC3339Nano |
| `level` | ✓ | debug/info/warn/error |
| `msg` | ✓ | — |
| `component` | ✓ | server/controller/gateway/agent/supervisor + 模块 |
| `request_id` | RPC 内 | — |
| `trace_id` / `span_id` | 有 trace 时 | — |
| `user_id`, `team_id`, `workspace_id`, `instance_id`, `cluster_id` | 有上下文时 | — |
| `err` | error 级 | 不含机密 |

## 5. 领域事件

`audit.event.recorded`（内部）、`audit.export{actorId, teamId?, filter}`、`usage.record.created`、`notification.sent|failed`。

## 6. 错误码

`AUDIT_QUERY_RANGE_TOO_LARGE`（> 90 天需分页导出）、`EXPORT_IN_PROGRESS`、`NOTIFICATION_CHANNEL_UNAVAILABLE`、`AUDIT_UNAVAILABLE`（强制审计层不可写，fail-closed）.
