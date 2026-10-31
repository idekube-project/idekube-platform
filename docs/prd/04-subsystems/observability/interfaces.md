# 子系统接口：可观测性与审计（observability）

| 项目 | 值 |
|---|---|
| 标题 | observability 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [spec.md](spec.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-100）：审计导出方法的流式写模式 `AUDITED_READ` 按 ADR-0039（accepted）；proto 块中的注释由 proposed 改为 accepted，选项名照用。
> 0.7.2 变更（所有者 2026-10-31 批准的 MS-00 审查修复；本版加注）：下一条"实现同步（F1）"的 Go 块变化为 0.7.2 的已批准修复，就绪规则以 spec §9 为准，此前 `CheckReady` 的"目录探测成功即恢复"作废；审计导出的流式写模式为 proposed（ADR-0039，OQ-100）。
> 实现同步（MS-00 复审修复 F1）：§3 `Auditor.Record` 要求 tx 是 `AuditTxRunner` 为该 ctx 打开且仍未结束的事务；新增 `ErrNestedTx`、`OutboxAuditor.RecordAppended`（只写 outbox，供已先写 L0 的事件使用）、`AuditTxRunner.Independent`（供 `db.BatchRunner`）；`AuditTxRunner` 在提交结果未知（`db.ErrCommitOutcomeUnknown`）时也追加 L0；`LocalAuditLogConfig` 增加 `AppendTimeout`（`observability.audit.localFile.appendTimeout`，所有者批准 D15）并按实例划分文件归属；`Close` 改为 `Close(ctx)`；`CheckReady` 的目录探测改为经写入队列的写探测；签名以代码为准。
> 实现同步（T-BASE-08b）：§3 `Tracing` 增加 `TracerProvider()`，供自建 tracer 的库（插件调用包装 `plugin.NewInvokerFactory`）使用；签名以代码为准。
> 实现同步（T-BASE-06c/e）：§2 `AuditSink` 补全消息（`ValidateConfig(ValidateConfigRequest) returns (ValidateConfigResponse)`、`SinkDescriptor`、`DeliverRequest`、`DeliverResponse`、`HealthResponse`）与扩展点选项；§3 `ActionFromRPC` 改收 `protoreflect.MethodDescriptor` 并写明推导规则，方法注解改为字符串扩展 `(idekube.audit_action)`（原 `(idekube.audit).action` 与包 `idekube.audit.v1` 的命名空间冲突，protobuf 不允许二者并存；扩展号 51102 不变，删除 `MethodAudit` 消息；所有者 2026-10-31 确认），补充 `NewAuditor`/`OutboxAuditor`、提交后追加 L0 的 `AuditTxRunner`、`ScopeAuditHook`、`NewAuditEventID`、`AuditEvent.Proto`/`AuditEventFromProto` 与服务部分的 `Dispatcher`；签名以代码为准。
> 实现同步（T-BASE-06a/b/d）：§3 库部分改为实例化 API（`NewMetricsRegistry`、`NewOpsHandler`、`NewHealth`、`NewTracing`、`NewLocalAuditLog`，取代包级 `Metrics()`、`Tracer()`、`RegisterReadinessCheck()`），补充 `Outcome` 类型、`LocalAuditLogConfig`、`CommittedCursor`、`CheckReady`、`AppendOperatorEvent` 与日志上下文辅助函数；签名以代码为准。
> 0.5.0 变更（所有者 issue #7）：术语统一为"强制审计层"；Gateway 的本地审计文件由认证插件进程写入（ADR-0014 补充 0.5.0）。
> 0.4.0 变更：按作用域拆分的 RPC 统一为 `<Verb><My|Team|Platform><Noun>`——`QueryAuditEvents`/`ExportAuditEvents`/`GetAuditEvent` → `QueryTeamAuditEvents`/`ExportTeamAuditEvents`/`GetTeamAuditEvent`，`ExportUsage` → `ExportTeamUsage`，`…IdeRule` → `…IDERule`（用户裁决 7，ARCH-078）；§1 的 proto 块写明包名并补定义 `AuditEvent`、`Outcome`（Gateway 补传协议引用，ARCH-077）；Notifier、Sink、Usage Meter 是 db spec §4.3 登记的持久游标消费者，配置中删除的 Sink 须经运维子命令注销（REL-068）。
> 0.3.9 变更：每个 RPC 一个权限（ARCH-068）——`AuditService` 的 Team 级与平台级查询、导出与读取拆为不同 RPC，`ListDeliveries` 拆为 `ListTeamDeliveries`/`ListPlatformDeliveries`，`NotificationAdminService` 的 IDE 内规则与 webhook 规则拆为不同 RPC；`email` 插件不再收到重试与限速参数（宿主配置 `observability.notifications.email.*`），宿主以投递记录 ID 生成 `Message-ID`（ARCH-069）；补齐 `AuditEvent`、`Cursor`、`UsageStarted`（ARCH-066）；Notifier 经 db 的 `OutboxCursor` 消费（ARCH-065）。
> 0.3.8 变更：`NotificationAdminService` 的规则不能选择 `email`（`NOTIFICATION_CHANNEL_NOT_ALLOWED`），新增 `ListDeliveries`（PR-037、PR-042）；`Notifier.Send` 的 `SendRequest` 增加逐次调用的 `config`，宿主解析机密后传入，内置插件不在构建时保存机密（ARCH-062 (b)）；`AuditIngest` 移到服务部分（ARCH-059 (8)）；`Auditor.Record` 的 `tx` 为 `db.Tx`、`Notifier.Handle` 的事件为 `db.OutboxEvent`（ARCH-058）；领域事件 `notification.sent|failed` 删除，投递结果只记在 `notification_deliveries`（PR-042）。
> 0.3.7 变更：内置 `email` Notifier 插件与 `Notification.targets` 的收件人约束（FR-OBS-010、REL-038）；接口按库部分与服务部分分开，`Notifier` 与 `UsageRecorder` 只属于服务部分，`UsageRecorder.Start` 改收值类型，workspace 不调用它（ADR-0020 补充 0.3.7，ARCH-044）；`ScopeAuditHook` 的实现（ARCH-044）。
> 0.3.6 变更：`UsageRecorder.Start` 增加 `shardID`（ARCH-026）；审计 actor 类型增加 `OPERATOR`（FR-ADM-008）；`NotificationAdminService` 中 webhook 渠道规则需 `notification.webhook.manage`（不可委派，ADR-0017 补充）；日志字段增加 `shard_id`。

## 1. 公共 API `idekube.audit.v1` / `idekube.usage.v1`

```protobuf
package idekube.audit.v1;

service AuditService {
  // 0.3.9：每个 RPC 一个权限（ARCH-068）；0.4.0：Team 作用域的 RPC 带 Team 限定词（ARCH-078）
  rpc QueryTeamAuditEvents(QueryAuditEventsRequest) returns (QueryAuditEventsResponse);  // perm: audit.team.read ; team_id 必填
  rpc ExportTeamAuditEvents(ExportAuditEventsRequest) returns (stream ExportChunk);      // perm: audit.team.read ; JSONL; 产生审计 audit.export；0.7.3 accepted（ADR-0039，OQ-100）：option (idekube.stream) = { writes: AUDITED_READ }，发送第一条消息之前写审计
  rpc GetTeamAuditEvent(GetAuditEventRequest) returns (AuditEvent);                      // perm: audit.team.read ; 事件须属于请求的 team_id
  rpc QueryPlatformAuditEvents(QueryAuditEventsRequest) returns (QueryAuditEventsResponse); // perm: audit.platform.read ; team_id 可空（platform-admin / platform-auditor 持有）
  rpc ExportPlatformAuditEvents(ExportAuditEventsRequest) returns (stream ExportChunk);  // perm: audit.platform.read ; 0.7.3 accepted（ADR-0039，OQ-100）：同上，AUDITED_READ
  rpc GetPlatformAuditEvent(GetAuditEventRequest) returns (AuditEvent);                  // perm: audit.platform.read
}
message QueryAuditEventsRequest {
  string team_id = 1; google.protobuf.Timestamp from = 2; google.protobuf.Timestamp to = 3;
  repeated string actions = 4;            // 支持前缀 "workspace.*"
  string actor_id = 5; string resource_type = 6; string resource_id = 7; repeated Outcome outcomes = 8;
  int32 page_size = 9; string page_token = 10;
}
// 0.4.0（ARCH-077）：Gateway 补传协议（GatewayService.ReportAuditEvents）引用的审计事件消息，schema 见 spec §5
message AuditEvent {
  string id = 1; google.protobuf.Timestamp time = 2;
  AuditActor actor = 3; string action = 4; AuditResource resource = 5; Outcome outcome = 6;
  google.protobuf.Struct details = 7; string request_id = 8; string trace_id = 9;
}
message AuditActor { string type = 1; /* USER | SERVICE | SYSTEM | OPERATOR */ string id = 2; string ip = 3; string user_agent = 4; }
message AuditResource { string type = 1; string id = 2; string team_id = 3; string name = 4; }
enum Outcome { OUTCOME_UNSPECIFIED = 0; SUCCESS = 1; DENIED = 2; FAILURE = 3; }
service UsageService {
  rpc GetTeamUsage(GetTeamUsageRequest) returns (TeamUsage);          // perm: usage.team.read ; 按 kind/user/class 聚合, period
  rpc ExportTeamUsage(ExportTeamUsageRequest) returns (stream ExportChunk);   // perm: usage.team.read ; CSV（0.4.0 由 ExportUsage 改名）；0.7.2：只读流，声明 idempotency_level = NO_SIDE_EFFECTS
  rpc GetPlatformUsage(GetPlatformUsageRequest) returns (PlatformUsage); // perm: usage.platform.read
}
service NotificationAdminService {
  // 0.3.9：IDE 内规则与 webhook 规则拆为不同 RPC，每个 RPC 一个权限（ARCH-068）；规则不能选择 email（email 只用于 FR-OBS-010 的内置事件）
  rpc ListIDERules(ListRulesRequest) returns (ListRulesResponse);              // perm: notification.manage（0.4.0：Ide → IDE，ARCH-078）
  rpc UpsertIDERule(UpsertIDERuleRequest) returns (NotificationRule);           // perm: notification.manage ; 收件人只能是 owner 或平台用户 ID ; 请求中出现 email/webhook 渠道 → INVALID_ARGUMENT/NOTIFICATION_CHANNEL_NOT_ALLOWED
  rpc DeleteIDERule(DeleteRuleRequest) returns (google.protobuf.Empty);        // perm: notification.manage
  rpc TestIDERule(TestRuleRequest) returns (TestRuleResponse);                  // perm: notification.manage
  rpc ListWebhookRules(ListRulesRequest) returns (ListRulesResponse);          // perm: notification.webhook.manage（不可委派，信任锚，0.3.6）
  rpc UpsertWebhookRule(UpsertWebhookRuleRequest) returns (NotificationRule);   // perm: notification.webhook.manage
  rpc DeleteWebhookRule(DeleteRuleRequest) returns (google.protobuf.Empty);    // perm: notification.webhook.manage
  rpc TestWebhookRule(TestRuleRequest) returns (TestRuleResponse);              // perm: notification.webhook.manage
  rpc ListTeamDeliveries(ListDeliveriesRequest) returns (ListDeliveriesResponse);     // 0.3.8（PR-042）/0.3.9：perm: audit.team.read ; team_id 必填，只返回该 Team 资源的投递记录 ; filter: event_id、recipient_user_id、channel、outcome、时间范围
  rpc ListPlatformDeliveries(ListDeliveriesRequest) returns (ListDeliveriesResponse); // 0.3.9：perm: audit.platform.read
}
```

REST：`GET /api/v1/teams/{teamId}/audit-events?from=&to=&action=`、`GET /api/v1/admin/audit-events`、`GET /api/v1/teams/{teamId}/usage?period=2026-10`、`GET /api/v1/teams/{teamId}/usage:export`。

## 2. 插件接口

```protobuf
package idekube.plugin.audit.v1;
service AuditSink {   // at-least-once：宿主重投整批直到全部确认，Sink 按事件 id 去重
  option (idekube.plugin.core.v1.extension_point) = { name: "audit.sink.v1" cardinality: MANY default_timeout { seconds: 30 } interface_versions: ["1.0"] };
  rpc Describe(google.protobuf.Empty) returns (SinkDescriptor) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc ValidateConfig(ValidateConfigRequest) returns (ValidateConfigResponse);   // 只校验不生效
  rpc Deliver(DeliverRequest) returns (DeliverResponse);                 // batch of AuditEvent; 必须全成功或返回 failed_ids
  rpc Health(google.protobuf.Empty) returns (HealthResponse) { option (idekube.plugin.core.v1.idempotent_read) = true; }
}
message SinkDescriptor { string type = 1; string config_json_schema = 2; int32 max_batch = 3; }   // max_batch 0 = 不限；宿主取 min(dispatcher.batchSize, max_batch)
message ValidateConfigRequest { google.protobuf.Struct config = 1; }
message ValidateConfigResponse { repeated string problems = 1; }   // 空 = 有效
message DeliverRequest { repeated idekube.audit.v1.AuditEvent events = 1; }   // 按 outbox 顺序
message DeliverResponse { repeated string failed_ids = 1; }
message HealthResponse { idekube.plugin.core.v1.HealthStatus status = 1; }

package idekube.plugin.notify.v1;
service Notifier {
  rpc Describe(google.protobuf.Empty) returns (NotifierDescriptor);      // type, supports_actions
  rpc Send(SendRequest) returns (SendResponse);                          // SendRequest{config, notification}：config 为宿主解密/解析后的渠道配置（含 SMTP 口令），逐次调用传入，插件不得持久化或在构建时保存（0.3.8，ARCH-062 (b)，plugin-framework spec §机密）；Notification{level, title, message, actions[], targets{emails | webhook}}；宿主解析收件人：email 插件只收到宿主从平台用户解析出的已验证邮箱（0.3.7，FR-OBS-010），插件不能自行扩展收件人
  rpc Health(google.protobuf.Empty) returns (HealthResponse);
}
```

## 3. 内部接口（Go，库）

内置 Notifier 插件（0.3.7）：`email`（SMTP：`smtpHost`、`smtpPort`、`tls: starttls|tls`（强制，STARTTLS 不可用即失败，校验证书，可选 `caFile`）、`from`、`username`、`password`（以 `${env:}`/`${file:}` 引用，由宿主配置层解析，经 `SendRequest.config` 逐次传入，0.3.8）；重试次数与限速由宿主按宿主配置 `observability.notifications.email.maxAttempts`、`rateLimitPerMinute` 执行，不传给插件；宿主在 `SendRequest` 中给出确定的 `Message-ID`（由投递记录 ID 生成，0.3.9，ARCH-069）；邮件正文为纯文本，含事件原因、下一步操作与控制台链接（取 `auth.consoleUrl`），用户可控文本标注为用户内容，不含机密与工作空间内容；0.3.8 起只用于 FR-OBS-010 的内置事件）、`webhook`（P1）。IDE 内通知不是插件（见 §3 `Notifier`）。

```go
// ---- 库部分（L0，所有进程内嵌；实例由组装层在服务启动前创建，库中没有包级可变状态）----
// 审计
type Auditor interface {
    // 在调用方事务 tx 中写 outbox（强制审计层）; 由 RPC 中间件自动调用, 子系统仅在非 RPC 路径 (controller 动作) 手动调用
    // 事务提交后由 AuditTxRunner 把同一事件追加到 LocalAuditLog（冗余副本）
    Record(ctx context.Context, tx db.Tx, ev AuditEvent) error   // 写 db outbox（category = AUDIT）
}
// 实现同步（T-BASE-06c）：校验、按 RedactAttr 规则脱敏 Details、编码为 idekube.audit.v1.AuditEvent，以 db.OutboxEvent{ID: ev.ID, Category: AUDIT,
// Name: AuditEventRecorded} 写入；任何错误都返回，调用方事务必须失败（INV-OBS-001）；ctx 不是 AuditTxRunner 事务的 ctx 时返回错误（保证每个事件都有 L0 副本）
// 实现同步（F1）：tx 不是 AuditTxRunner 为该 ctx 打开、且仍未结束的那个事务时也返回错误（L0 副本跟随事件所在事务的结果，而不是 ctx）
const AuditEventRecorded = "audit.event.recorded"
func NewAuditor(outbox db.Outbox) (*OutboxAuditor, error)   // OutboxAuditor 实现 Auditor
// 只写 outbox，不追加 L0：供调用方已先写入 L0 的事件（运维子命令的 L0 前置事件、自动迁移事件），tx 可来自任意 runner
func (a *OutboxAuditor) RecordAppended(ctx context.Context, tx db.Tx, ev AuditEvent) error
// 在 ctx 携带一个尚未结束的 AuditTxRunner 事务时再打开独立事务（非 Independent）即返回此错误：独立事务会单独提交，并可能等待外层事务持有的锁
var ErrNestedTx error
// 组装层的事务入口：为不在任何事务中的代码打开事务（API server 的 RPC 事务、controller 的任务）；模块与 repository 拿到的是基于它的 joining runner。
// 在事务 ctx 中收集 Record 写入的事件，inner.InTx 返回 nil（已提交）或提交结果未知（db.ErrCommitOutcomeUnknown，L0 副本按事件 id 与 L1 对账）后
// 逐个 LocalAuditLog.Append（ctx 去掉取消），回滚或提交失败时丢弃；Append 失败不改变已提交的结果，只记日志（失败计数与就绪由 LocalAuditLog 负责，
// ADR-0014 决策 3）；ctx 携带尚未结束的事务时返回 ErrNestedTx
func NewAuditTxRunner(inner db.TxRunner, local *LocalAuditLog, logger *slog.Logger) (*AuditTxRunner, error)
// 每个事务单独提交，即使 ctx 携带尚未结束的事务；供 db.BatchRunner（每项一个事务），各事务的事件在其自身提交后追加 L0
func (r *AuditTxRunner) Independent() *AuditTxRunner
// db.ScopeAuditHook 的实现：在查询事务中经 Auditor 写 audit.global_scope.used（actor 取自钩子参数，resource.type = "global_scope"，details.reason）
func NewScopeAuditHook(auditor Auditor) (*ScopeAuditHook, error)
func NewAuditEventID() string                                       // 小写 ULID，生产者为 AuditEvent.ID 赋值
func (e AuditEvent) Proto() (*auditv1.AuditEvent, error)            // 校验并脱敏 Details
func AuditEventFromProto(p *auditv1.AuditEvent) (AuditEvent, error) // 校验并再次脱敏 Details
// 0.3.9（ARCH-066）：审计事件的 Go 值类型（schema 见 spec §5；跨模块经 Auditor.Record 构造）
// JSON 编码即 spec §5 的格式（camelCase 键，time 为 UTC RFC3339Nano，空的可选字段省略）；编码时 Details 经与 RedactAttr 相同的规则脱敏
type AuditActor struct {
    Type                 db.ActorType   // USER | SERVICE | SYSTEM | OPERATOR
    ID, IP, UserAgent    string
}
type AuditResource struct {
    Type, ID, TeamID, Name string
}
type Outcome string
const (OutcomeSuccess Outcome = "SUCCESS"; OutcomeDenied Outcome = "DENIED"; OutcomeFailure Outcome = "FAILURE")
type AuditEvent struct {
    ID                 string          // 生产者生成的小写 ULID（跨层去重键）
    Time               time.Time
    Actor              AuditActor
    Action             string          // <resource>.<verb>
    Resource           AuditResource
    Outcome            Outcome
    Details            map[string]any  // 经脱敏白名单
    RequestID, TraceID string
}
func (e AuditEvent) Validate() error   // ID 为小写 ULID；Time、Actor、Action、Resource.Type 必填；Outcome 为三者之一
// 本地审计文件的补传游标（gateway）：File 中最后一条已补传行之后的字节偏移；零值表示最旧文件的开头
type Cursor struct {
    File   string
    Offset int64
}

// L0 本地审计文件（ADR-0014）；每进程一个实例，启动前创建
type LocalAuditLogConfig struct {
    Dir, Component, Instance           string        // 文件 <Dir>/audit-<Component>-<Instance>-<startTime>.jsonl；目录 0700（已有目录收紧为 0700，无法收紧则拒绝），文件 0600
                                                     // 实现同步（F1）：非 Shipping 时进程只管理（计入总量、轮转、删除）自身 Component+Instance 的文件，副本可共用 Dir；
                                                     // 其他进程的文件在保留期过后删除（其最新文件须最后写入早于 max(Retention, MaxFileAge)），目录中有 .cursor 时不删除；
                                                     // Shipping 时进程接管本 Component 的全部文件（一个目录只有一个 gateway 进程）
    Shipping                           bool          // gateway：按游标补传，游标未越过的数据不被保留期或总量上限删除
    QueueSize                          int           // 有界队列；队列满即写失败
    AppendTimeout                      time.Duration // 实现同步（F1，D15）：Append 等待 fsync 的上限；超时按写失败计数，调用方放弃后写者尚未开始写的行不再写入
    FsyncWindow, MaxFileAge, Retention time.Duration
    MaxFileSize, MaxTotalSize          int64
    UnhealthyAfterFailures             int
    DiskUsageAlertRatio                float64
}
func NewLocalAuditLog(config LocalAuditLogConfig, registerer prometheus.Registerer, logger *slog.Logger) (*LocalAuditLog, error)
// 同步追加并等待组提交 fsync; 返回 error 时调用方必须按 fail-closed 处理（gateway: 拒绝访问）
// 错误包括 ErrLocalAuditQueueFull、ErrLocalAuditCapReached（gateway 未补传数据达到 MaxTotalSize）、ErrLocalAuditAppendTimeout（超过 AppendTimeout）、
// ErrLocalAuditClosed 与 I/O 错误；fsync 失败时文件截回最后一次成功 fsync 的长度，重启后也读不到报告失败的行
func (l *LocalAuditLog) Append(ctx context.Context, ev AuditEvent) error
// gateway 补传（仅 Shipping）: 从游标读取下一批已 fsync 的事件; Commit 在 server 确认后推进并落盘游标（<Dir>/.cursor），不可后退
func (l *LocalAuditLog) ReadFrom(ctx context.Context, cursor Cursor, maxEvents int) ([]AuditEvent, Cursor, error)
func (l *LocalAuditLog) Commit(ctx context.Context, cursor Cursor) error
func (l *LocalAuditLog) CommittedCursor() Cursor   // 已落盘的游标；重启后补传的起点
func (l *LocalAuditLog) CheckReady(ctx context.Context) error   // 连续 UnhealthyAfterFailures 次写失败（含队列满、超时、总量上限）后返回 error；任一追加成功，或失败状态下每次调用经追加队列交给写者的写探测（写者在追加之后创建、写入、fsync 并删除本进程的探测文件 .probe-<Component>-<Instance>；Shipping 时还要求总量上限下仍有空间；同一时刻只有一个探测；不写审计文件，失败不计入写失败指标）成功，即恢复；server/controller 注册为就绪检查
func (l *LocalAuditLog) Close(ctx context.Context) error        // 写完已入队的追加后关闭；ctx 先结束时返回 ctx 的错误，写者在后台继续
// 平台侧运维子命令（FR-ADM-008）：打开目录、以 fsync 追加一条 OPERATOR 事件、关闭；返回 error 时子命令不得执行
func AppendOperatorEvent(ctx context.Context, config LocalAuditLogConfig, logger *slog.Logger, ev AuditEvent) error

// 实现同步（T-BASE-06c）：方法注解 (idekube.audit_action) 非空时取之；否则由方法名推导 <resource>.<verb>：PascalCase 的第一个词（小写）为 verb，
// 其余词（缩写词保持为一个词）以 snake_case 连接为 resource（CreateWorkspace → workspace.create，UpsertIDERule → ide_rule.upsert）；
// 方法名只有一个词时 resource 取服务名去掉 Service 后缀（AuthService.Login → auth.login）
func ActionFromRPC(method protoreflect.MethodDescriptor) string

// 指标
func NewMetricsRegistry() *prometheus.Registry   // 每进程一个，含 Go 运行时与进程 collector
func NewOpsHandler(gatherer prometheus.Gatherer, health *Health) http.Handler   // /metrics、/healthz、/readyz 同一 mux（observability.metrics.listen）
func CheckMetricName(name string, metricType dto.MetricType) error   // idekube_<subsystem>_<name>[_<unit>]，<subsystem> 为模块名或 api；只有 counter 以 _total 结尾
func CheckMetricNames(gatherer prometheus.Gatherer) error            // 对 gatherer 的全部指标族（go_*、process_* 除外）执行 CheckMetricName
// 测试辅助 internal/core/observability/obstest（只在 _test.go 中使用）：AssertMetricsExposed(t, handler, names...)、AssertMetricNaming(t, gatherer)

// 日志
func NewLogHandler(w io.Writer, level slog.Leveler) slog.Handler   // 包装 slog.JSONHandler：Handle(ctx, r) 从 ctx 注入字段（总在顶层）；ReplaceAttr 把 time 改名为 ts 并调用 RedactAttr（恒开）；level 传 *slog.LevelVar 即可运行时调整
func NewLogger(w io.Writer, level slog.Leveler, component string) *slog.Logger
func WithLogger(ctx context.Context, logger *slog.Logger) context.Context
func Logger(ctx context.Context) *slog.Logger   // ctx 中的 logger（没有则 slog.Default()），绑定 ctx：自动注入 request_id/trace_id/span_id/实体 ID
func WithRequestID(ctx context.Context, requestID string) context.Context   // 另有 WithUserID、WithTeamID、WithWorkspaceID、WithInstanceID、WithClusterID、WithShardID（string）与 WithEpoch（int64）
func RequestID(ctx context.Context) string
func TraceID(ctx context.Context) string   // ctx 中 span 的 trace ID（hex），没有则为空
func RedactAttr(groups []string, a slog.Attr) slog.Attr            // 脱敏规则的唯一实现；Gateway 运维访问日志复用
const RedactedValue = "[REDACTED]"
const (FieldTimestamp = "ts"; FieldRequestID = "request_id"; FieldTraceID = "trace_id"; FieldSpanID = "span_id"; FieldWorkspaceID = "workspace_id" /* … §4 全部字段名常量的唯一定义 */)

// 追踪
type TracingConfig struct {
    Enabled                  bool
    OTLPEndpoint             string    // host:port（TLS）或 http://（明文）/ https:// URL
    SampleRatio              float64   // ParentBased(TraceIDRatioBased)
    ServiceName, Component   string    // 资源属性 service.name、idekube.component；service.version 取构建版本
}
func NewTracing(ctx context.Context, config TracingConfig) (*Tracing, error)   // 关闭时为 no-op provider，不访问网络
func (t *Tracing) Tracer(name string) trace.Tracer
func (t *Tracing) TracerProvider() trace.TracerProvider        // 供自建 tracer 的库，如 plugin.NewInvokerFactory
func (t *Tracing) Propagator() propagation.TextMapPropagator   // W3C traceparent
func (t *Tracing) Shutdown(ctx context.Context) error           // 在 ctx 截止前导出剩余 span

// 健康
type CheckFunc func(ctx context.Context) error
func NewHealth(checkTimeout time.Duration) (*Health, error)       // 每项检查的超时
func (h *Health) RegisterLivenessCheck(name string, check CheckFunc) error      // 只用于进程自身状态；失败 → /healthz 503
func (h *Health) RegisterReadinessCheck(name string, check CheckFunc) error     // 任一失败 → /readyz 503
func (h *Health) RegisterInformationalCheck(name string, check CheckFunc) error  // leader/租约状态等：出现在 /readyz 正文中，不影响就绪
// /healthz、/readyz 正文：{"status":"ok|fail","checks":[{"name","status":"ok|fail","reason"?,"informational"?}]}；reason 经脱敏并截断
// db.ScopeAuditHook 的实现（上文 NewScopeAuditHook）由组装层把 db.GlobalScope 的使用接到 Auditor（ADR-0020 补充 0.3.7）

// ---- 服务部分（L6，internal/core/observability/service；global_lease 持有者 / server）----
// 实现同步（T-BASE-06e）：Audit Dispatcher。组装层启动时创建一次，只在持有 global_lease 期间调用 Run（ctx 随租约失去而取消；Run 不可并发）。
// audit.dispatcher（迁移种入零位置的游标）：每轮一个事务 Next(category = AUDIT) → 按事件月份建分区 → INSERT … ON CONFLICT (id, time) DO NOTHING → Advance(last)；
// 每个 Sink 一个持久游标 audit.sink.<name>（Run 中 Register）：短事务 Next → 事务外 Deliver → 全部确认后另一短事务 Advance；失败不推进，退避自 interval 翻倍、上限 5 min；
// MaxAttempts > 0 时同一批失败该次数后跳过并计 dropped。各消费者各自一个 goroutine，经 outbox NOTIFY（OutboxWakeups，即 db.OutboxListener）与 interval 唤醒；
// Run 期间下月分区按月提前创建（失败记错误日志并退避重试）。
type DispatcherConfig struct { BatchSize int; Interval time.Duration; MaxAttempts int }   // observability.audit.dispatcher.*
type AuditSink struct { Name string; Client sinkv1.AuditSinkClient }   // sinkv1 = internal/gen/idekube/plugin/audit/v1；组装层由 audit.sink.v1 Point 构建（已包装）
type OutboxWakeups interface { Subscribe(buffer int) (<-chan string, func(), error) }
const DispatcherConsumer = "audit.dispatcher"
func SinkConsumer(name string) string   // "audit.sink." + name
func NewDispatcher(runner db.TxRunner, cursors db.OutboxCursor, wakeups OutboxWakeups, sinks []AuditSink, config DispatcherConfig, registerer prometheus.Registerer, logger *slog.Logger) (*Dispatcher, error)
func (d *Dispatcher) Run(ctx context.Context) error   // ctx 结束后返回 nil
func (d *Dispatcher) SinkConsumers() []string         // 传给 db.Sampler.Sample 的已配置 Sink 游标名
// server 侧接收 gateway 补传（GatewayService.ReportAuditEvents 的实现调用；同层边 gateway → observability/service，ADR-0020 补充 0.3.8 §8；0.3.8 由库部分移来，ARCH-059 (8)）
type AuditIngest interface {
    Ingest(ctx context.Context, shardID string, evs []AuditEvent) (lastPersistedID string, err error) // ON CONFLICT (id) DO NOTHING
}
// 用量：只由 Usage Meter 在消费 usage.workspace.* outbox 事件时调用；workspace 不调用（0.3.7）
type UsageRecorder interface {
    Start(ctx context.Context, tx db.Tx, ev UsageStarted) error   // ShardID 取自实例（不可变）
    Stop(ctx context.Context, tx db.Tx, workspaceID string, at time.Time) error   // 从 usage_open_intervals 取 shard_id 写入 usage_records
    RecordStorage(ctx context.Context, teamID string, volumeGiB, snapshotBytes float64, at time.Time) error
}

type UsageStarted struct {   // 0.3.9（ARCH-066）：由 usage.workspace.started 事件载荷填充的值类型
    WorkspaceID, TeamID, UserID, ClassID, ClusterID, ShardID string
    At                                                      time.Time
}

// 通知：消费 outbox 事件，按规则路由；ide 渠道经 workspace.IDENotificationQueue，email/webhook 经 notify.notifier.v1 插件（0.3.7）
// 0.3.8（REL-052）：Notifier 是 outbox 的独立消费者，游标与去重见 spec §3/§4；事件载荷由 proto 生成代码解码（ADR-0020 补充 0.3.8 §6）；0.3.9：经 db.OutboxCursor 读取（提交水位），Handle 只登记投递记录
type Notifier interface { Handle(ctx context.Context, ev db.OutboxEvent) error }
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
| `user_id`, `team_id`, `workspace_id`, `instance_id`, `cluster_id`, `shard_id`, `epoch` | 有上下文时 | — |
| `err` | error 级 | 不含机密 |

## 5. 领域事件

`audit.event.recorded`（内部）、`audit.export{actorId, teamId?, filter}`、`usage.record.created`。0.3.8 删除 `notification.sent|failed`：投递结果只记在 `notification_deliveries`，不是审计事件，也不作为领域事件发布（PR-042）。

## 6. 错误码

`AUDIT_QUERY_RANGE_TOO_LARGE`（> 90 天需分页导出）、`EXPORT_IN_PROGRESS`、`NOTIFICATION_CHANNEL_UNAVAILABLE`、`NOTIFICATION_CHANNEL_NOT_ALLOWED`（0.3.8：管理员规则选择 email）、`AUDIT_UNAVAILABLE`（强制审计层不可写，fail-closed）.
