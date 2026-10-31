# 子系统规格：可观测性与审计（observability）

| 项目 | 值 |
|---|---|
| 标题 | observability 子系统规格 |
| 状态 | Review |
| 版本 | 0.7.1 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [FR-OBS-*](../../01-requirements/functional-requirements.md#obs-可观测性与审计), [NFR-OBS-*](../../01-requirements/non-functional-requirements.md), [C-008](../../00-vision/constraints.md), [invariants INV-OBS-*](../../02-domain/invariants.md), [data-flow §7](../../03-architecture/data-flow.md), [ADR-0014](../../03-architecture/adr/ADR-0014-audit-tiered-persistence.md) |

> 0.7.1 变更（MS-00 收尾，所有者 2026-10-31 裁决；变更请求 A3、A4、A6、A8、B4）：§7 `tracing.enabled` 默认 `false`、开启时 `otlpEndpoint` 必填且无默认值；删除 `observability.logging.redact`（脱敏恒开）；本地审计卷默认 `emptyDir`、可选 PVC、删除 hostPath（OQ-031 修订，ADR-0014 补充 0.7.1）；补记已批准的配置键与行为（`observability.health.checkTimeout`、`observability.audit.localFile.queueSize`、`/metrics`/`/healthz`/`/readyz` 共用 `observability.metrics.listen`、SIGHUP 只重新应用日志级别、审计 Sink 与 dispatcher 的配置位置）；§4 `audit_events` 主键 `(id, time)`、只追加由触发器保证、迁移为 `audit.dispatcher` 种入零位置游标（ADR-0014 补充 0.7.1）。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：Notifier 内置规则删除 `iam.identity.linked{linkMethod=AUTO_EMAIL}` 与 `iam.identity.status.changed{reason=RelinkRequired}`，新增 `iam.user.realm_migrated` → 该用户本人（HIGH，FR-OBS-010 (6)）；邮件中的用户以限定用户名 `username@realm` 展示。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：告警表增加对账中无记录实例停止无法确认；内置邮件事件增加 `runtime.shard.stray_instance_stopped`（REL-102）。
> 0.6.0 变更（ADR-0014 补充 0.6.0、ADR-0030）：本地审计文件不再是数据库恢复的输入（取消收紧事件重放，0.5.0 的对应表述作废）；数据库回退丢失审计事件为所有者接受的风险；即将自动停止的提醒以控制台与邮件为可靠渠道，IDE 内终端广播降为 best-effort（FR-OBS-008，PR-068）。
> 0.5.0 变更（所有者 issue #2/#4/#7）：术语统一为"强制审计层"；Gateway 的本地审计文件由认证插件进程写入；IDE 内通知改为由 Supervisor 投递到主容器的终端会话（ADR-0024）；本地审计文件作为数据库恢复时收紧事件重放的来源（ADR-0022）。
## 1. 目的

提供分层审计管道（L0 本地审计文件 → L1 outbox/持久表 → L2 外部 Sink，ADR-0014）、审计查询、指标/日志/追踪基础库、用量计量、通知分发、健康端点。实现 FR-OBS-001 ~ FR-OBS-010。

> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：outbox 消费者按 db spec §4.3 的三类登记（Dispatcher、各 Sink、Notifier、Usage Meter 为持久游标；授权缓存失效与 SSE 为广播读取者），配置中删除的 Sink 不自动注销（ARCH-072、REL-068）；删除与 `idekube_db_outbox_consumer_lag{consumer="audit.dispatcher"}` 重复的 `idekube_observability_audit_outbox_backlog`（ARCH-075 (6)）；RPC 改名 `QueryTeamAuditEvents`、`ExportTeamAuditEvents`、`GetTeamAuditEvent`、`ExportTeamUsage`、`…IDERule`（用户裁决 7，ARCH-078）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：删除内置事件"排空通知"（`workspace.drain.notified`，用户裁决删除排空归档）；内置邮件事件分优先级，强制退役与账号类事件先于其他内置事件（REL-062）；outbox 改为 db 的单表与提交水位游标，Dispatcher、各 Sink、Usage Meter 与 Notifier 都是游标消费者，`audit_outbox`/`audit_sink_cursors`/`notification_consumer_cursor` 由 db 的 `outbox`/`outbox_cursors` 取代（ARCH-065）；Notifier 的游标表示"已登记"，重试由投递记录的 `next_attempt_at` 驱动、调用插件前先持久化尝试次数，总发送次数不超过 `maxAttempts`（REL-063）；`maxAttempts`、`rateLimitPerMinute` 移到宿主配置 `observability.notifications.email.*`，以投递记录 ID 生成确定的 `Message-ID`（ARCH-069）；收件人的已验证邮箱规则见 FR-IAM-015；审计查询、投递记录与通知规则的 RPC 按权限拆分（ARCH-068）。
> 0.3.8 变更（用户 2026-10-17 裁决：邮件"仅限内置事件"）：`email` 渠道只发送 FR-OBS-010 的内置事件，管理员规则只能用 `ide` 或 `webhook`（PR-037、REL-051）；内置事件增加账号自动关联与 `RelinkRequired` 停用（PR-038）与排空通知 `workspace.drain.notified`（ARCH-053）；投递时按收件人读权限过滤、Team 规则限于子树（REL-051）；Notifier 成为 outbox 的独立消费者，持久化游标、按事件与收件人去重、限速与退避、独立工作池，outbox 清理纳入其游标（REL-052）；未送达只记投递记录，`notification.failed` 不再作为事件名，审计员经 `ListDeliveries` 查询（PR-042）；`email` 插件强制 TLS 并校验证书，SMTP 口令由宿主解析后逐次调用传入（REL-051、ARCH-062 (b)）；邮件中的控制台链接取 server 的 `auth.consoleUrl`；`AuditIngest` 归服务部分（ARCH-059 (8)）。
> 0.3.7 变更（用户 2026-10-16 裁决"增加基本的邮件通知"；ARCH-044、ARCH-049）：新增内置 `email` Notifier 插件（SMTP）与收件人规则（只发往平台用户的已验证邮箱，FR-OBS-010）；本子系统拆为库部分（L0，所有进程内嵌）与服务部分（L6，Dispatcher、Ingest、Query、Usage Meter、Notifier，运行在 controller 的 `global_lease` 持有者上，ADR-0020 补充 0.3.7）；IDE 内通知改经 workspace 的投递队列由所绑定 Shard 的租约持有者投递；审计中间件的 actor 取自 `db.Actor`；指标命名、日志必带字段与 `usage_open_intervals.shard_id` 的残留更正；Gateway 的本地审计写失败计数统一为 `idekube_observability_audit_local_write_failures_total{component="gateway"}`。
> 0.3.6 变更：本地审计文件增加总量上限与滚动（用户对 OQ-019 的补充批注）；平台侧运维子命令写 L0（FR-ADM-008）；数据面 SLI（NFR-OBS-005）与新告警（Shard `UNREACHABLE` 且备用在位、epoch 回退、`StopUnconfirmed`、映射移除挂起）；指标名统一为 `idekube_<subsystem>_<name>[_<unit>]`（ADR-0019 补充 0.3.6）；UsageRecord 增加 `shardId`。
> 0.3.0 变更：OQ-019 裁决确认 fail-closed，并要求多种审计日志源、以本地审计文件为最底层：新增 L0 本地审计文件（所有控制面进程恒开）、Gateway 以 L0 为强制审计层并补传、`audit_events` 以事件 `id` 去重。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 审计中间件（写事务内写 outbox；提交后追加本地审计文件）、**本地审计文件库（L0，server/controller/gateway 共用）**、Gateway 审计补传的接收端（经 `GatewayService.ReportAuditEvents` 写入 L1）、Audit Dispatcher、`audit_events` 持久表、`audit.sink.v1` 插件 | 决定哪些操作需要审计（各子系统声明；默认所有写 RPC）；Gateway 访问审计的单位与去重（gateway spec §5.7） |
| 审计查询 API 与导出 | 外部 SIEM |
| 统一指标注册、日志库（字段规范、脱敏）、OTel tracing 初始化 | Prometheus/Grafana/Loki 部署（提供样例） |
| Usage Meter：从 `usage.*` 事件与存储用量生成 UsageRecord；查询与导出 | 计费（NG-004） |
| Notifier 路由：事件 → 规则 → 渠道（IDE 内通知交 workspace 的投递队列；`notify.notifier.v1` 插件：内置 `email`（SMTP，0.3.7，FR-OBS-010；0.3.8 起只用于内置事件）与 `webhook`（P1））；投递记录的查询 | IDE 内 UI 渲染（Supervisor/IDE 插件）；IDE 内通知的实际投递（所绑定 Shard 的租约持有者，workspace）；通知模板系统与用户订阅偏好（不在范围内） |
| `/healthz` `/readyz` 框架 | — |

**宿主进程与分层**（0.3.7，ADR-0020 补充）：库部分（L0：指标、日志、追踪、`Auditor`、`LocalAuditLog`、健康检查框架）内嵌于所有进程；服务部分（`internal/core/observability/service`，L6：Audit Dispatcher、Audit Ingest、Audit Query、Usage Meter、Notifier）中，Dispatcher、Usage Meter 与 Notifier 运行在 controller 的 `global_lease` 持有者上，Ingest 与 Query 运行在 server。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Audit Middleware | 包装每个 RPC：成功/拒绝/失败都产出 AuditEvent（`outcome`，`id` 为生产者生成的 ULID）；actor 取自组装层放入 context 的 `db.Actor`（库部分不依赖 `iam.Principal`，0.3.7），action 名取自 RPC 注解，资源取自资源解析器；`details` 经脱敏白名单；事件在业务事务内写 outbox（强制审计层），提交后追加 L0 |
| Local Audit Log（L0） | 每进程一个单写者：有界队列 + 组提交 fsync（窗口默认 10 ms [Assumption]）；JSONL、0600；按大小/时间轮转、按保留期清理（Gateway 未补传文件除外）；总量上限 `maxTotalSize`：server/controller 达到上限删除最旧文件（其事件已在 L1），gateway 只删除已补传的最旧文件，未补传数据达到上限即视为写失败（0.3.6，ADR-0014 补充）；平台侧运维子命令（FR-ADM-008）复用本库，actor 类型 `OPERATOR`；连续写失败达到阈值 → 本进程 `/readyz` 失败（server/controller）或拒绝新访问（gateway） |
| Audit Ingest | server 侧接收 Gateway 补传：校验事件属于该 Shard，以 `ON CONFLICT DO NOTHING` 写入 outbox（主键 `id`）或 `audit_events`（主键 `(id, time)`，同一事件的副本 `time` 相同，0.7.1） |
| Audit Outbox Consumer | db `outbox` 的提交水位游标消费者（0.3.9，ADR-0004 补充 0.3.9）：`audit.dispatcher` 读取 `category = AUDIT` 的行，先创建这些事件所在月份的分区，再写入 `audit_events`（`ON CONFLICT (id, time) DO NOTHING`，0.7.1）并在同一事务推进游标；它的游标行由迁移 000005 以零位置写入，首次注册之前的审计事件不会被跳过（0.7.1，ADR-0014 补充 0.7.1）；每个外部 Sink 是独立的游标消费者 `audit.sink.<name>`，投递成功后推进，失败时游标不动、退避重试，互不影响 |
| Sink Registry | 内置：`file`（L0 本地审计文件，由生产者同步写，恒开，不经 Dispatcher）、`database`（L1，即 audit_events，恒开）、`stdout`（JSON 行）、`webhook`（批量 POST + HMAC）、`s3`（按小时分片 JSONL）；P1：`syslog`、`kafka` |
| Audit Query | 按 team scope 查询 `audit_events`；持有 `audit.platform.read` 者（platform-admin、platform-auditor）GlobalScope；导出 JSONL（流式） |
| Metrics | Prometheus registry；命名 `idekube_<subsystem>_<name>[_<unit>]`（`<subsystem>` 为模块名，含 `db`，或 `api`；无单位的 gauge 省略 `<unit>`，ADR-0019 补充 0.3.6 §4；0.3.7 更正残留，ARCH-049）；counter 以 `_total` 结尾，gauge 不以 `_total` 结尾；本节 §6 与各子系统 spec 的指标表是指标名的唯一来源；高基数标签（team_id、workspace_id）默认关闭 |
| Logging | `log/slog` JSON Handler（全平台唯一日志库；唯一例外：Gateway 运维访问日志的热路径在基准测试证明收益后可用 zerolog，见 gateway spec §5.9）；必带字段 `ts, level, msg, component, request_id, trace_id, user_id?, team_id?, workspace_id?, instance_id?, cluster_id?, shard_id?, epoch?`（与 interfaces §4 一致，0.3.7）；`request_id`/`trace_id`/实体 ID 由包装 JSON Handler 的自定义 slog Handler 在 `Handle(ctx, record)` 中从 context 注入；脱敏通过 `HandlerOptions.ReplaceAttr`（`password`、`token`、`secret`、`authorization` 键与 JWT 形态值 → `[REDACTED]`），恒开、不可关闭（0.7.1，所有者 2026-10-31 裁决删除 `observability.logging.redact`）；日志级别可在运行中经 SIGHUP 重新应用（§7）；字段名常量与脱敏函数由本库导出，供 Gateway 运维访问日志复用 |
| Tracing | OTel SDK；OTLP exporter 可配置，默认关闭（0.7.1，§7）；关闭时为不访问网络的 no-op provider；跨 Agent 流传播 `traceparent` 在消息元数据 |
| Usage Meter | 消费 workspace 写入的 `usage.workspace.started/stopped` outbox 事件（workspace 不调用本组件）配对成 `WORKSPACE_RUNNING` 记录（按小时切片，便于聚合）；每小时经 storage 的 `StorageUsage` 拉取存储用量；对账补齐（INV-OBS-004） |
| Notifier | db `outbox` 的**独立游标消费者** `notifier`（0.3.8，REL-052；0.3.9 改为提交水位游标，ARCH-065）：在 `global_lease` 持有者上运行，独立的有界工作池（`workers`、`queueSize`），与 T24 等协调任务互不阻塞；`global_lease` 易主后新持有者从游标续传。事件 → 规则 → 收件人 → 渠道：(1) **内置规则**（FR-OBS-010，只有它们可以使用 `email` 渠道）：`workspace.phase.changed{to=FAILED, reason ∈ {ClusterLost, ShardLost}}` → 该工作空间的 owner；`iam.user.realm_migrated`（0.7.0，ADR-0037；取代 0.3.8 的 `iam.identity.linked{linkMethod=AUTO_EMAIL}` 与 `iam.identity.status.changed{reason=RelinkRequired}`）→ 该用户本人（迁移后的已验证邮箱；邮件中以限定用户名 `username@realm` 展示）（0.3.9 删除排空通知）；`runtime.shard.stray_instance_stopped{workspace_id}`（0.6.5，ADR-0036 补充 0.6.5）→ 该工作空间的 owner（`NORMAL`）；内置事件的优先级（0.3.9，用户裁决，REL-062）：强制退役与账号类事件为 `HIGH`，其他内置事件为 `NORMAL`（0.6.5 起为 `runtime.shard.stray_instance_stopped`），限速时按优先级、同一优先级内按事件产生顺序发送；(2) **管理员规则** `notification_rules` 只能使用 `ide` 渠道（`notification.manage`）或 `webhook` 渠道（`notification.webhook.manage`），选择 `email` 即 `INVALID_ARGUMENT/NOTIFICATION_CHANNEL_NOT_ALLOWED`；Team 作用域规则的 `event_pattern` 只匹配该 Team 子树的事件；投递前对每个收件人按事件所涉资源的读权限判定（工作空间事件需对其 Team 持有 `workspace.read`），不满足即记 `DROPPED`（reason `RECIPIENT_NOT_AUTHORIZED`，REL-051）。**登记与投递分离**（0.3.9，REL-063）：游标批次内对每个匹配以 `INSERT … ON CONFLICT (event_id, recipient_user_id, channel) DO NOTHING` 写投递记录（`PENDING`，带优先级），与推进游标同一事务提交——游标表示"已登记"而不是"已送达"，单个事件的处理错误（非渠道错误）记 `FAILED` 后继续，不阻塞游标与 outbox 清理；投递工作池按 `(priority, next_attempt_at)` 以 `FOR UPDATE SKIP LOCKED` 认领到期的 `PENDING` 记录，**调用插件前先持久化 `attempts + 1`**，成功置 `SENT`，失败按指数退避写 `next_attempt_at`，`attempts` 达到 `maxAttempts` 置 `FAILED`；因此每封邮件的实际发送次数 ≤ `maxAttempts`（崩溃发生在发送之后、置 `SENT` 之前时，下一次尝试仍计入上限）。SMTP 没有幂等键：邮件的 `Message-ID` 由投递记录 ID 确定（`<delivery-id>@<consoleUrl 主机>`），重复投递可被收件端识别（0.3.9，ARCH-069，AGENTS.md 无幂等键副作用的例外）；按渠道限速（`rateLimitPerMinute`）。`ide` 渠道调用 workspace 的 `IDENotificationQueue.Enqueue`，由该工作空间所绑定 Shard 的租约持有者经 `ProviderClient.SendToSupervisor` 投递（Notifier 自身不调用 `SendToSupervisor`，0.3.7，ARCH-044）；`email` 渠道收件人只能是平台用户本人，地址取 iam `UserDirectory.VerifiedEmail`（规则见 FR-IAM-015），没有已验证邮箱的投递记录置 `FAILED`、reason `NO_VERIFIED_EMAIL`；邮件为纯文本，用户可控文本（工作空间名等）以"（用户内容）"标注并转义；`email` 插件强制 TLS 并校验证书；`webhook` 渠道发往规则中配置的端点 |
| Health | `/healthz` 进程存活（只含进程本地的检查，依赖故障不会使进程被重启）；`/readyz` 聚合依赖检查（DB ping、schema 版本（关闭自动迁移时）、本地审计文件、必需插件健康；leader/租约状态仅信息）；每项检查受 `observability.health.checkTimeout` 约束，超时即失败；每个进程在 `observability.metrics.listen` 上同时提供 `/metrics`、`/healthz` 与 `/readyz`，该监听在启动较慢的步骤之前打开，使探针在启动期间就能得到回答（0.7.1 补记） |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| （`outbox`、`outbox_cursors`） | — | 0.3.9 起归 `internal/core/db`（ADR-0004 补充 0.3.9，db spec §3）：审计事件是 `outbox` 中 `category = AUDIT` 的行（原 `audit_outbox`）；Dispatcher、各 Sink、Usage Meter 与 Notifier 的游标是 `outbox_cursors` 中的行（原 `audit_sink_cursors`、`notification_consumer_cursor`） |
| `audit_events` | id（生产者 ULID，跨层去重键）, time（产生时固定）, actor_type, actor_id, actor_ip, actor_user_agent, action, resource_type, resource_id, team_id, resource_name, outcome, details jsonb, request_id, trace_id | `PRIMARY KEY (id, time)`（0.7.1：按 UTC 月分区，PostgreSQL 要求主键包含分区键；同一事件的副本 `time` 相同，去重不受影响）；**只追加**（INV-OBS-002）由触发器保证——表的属主不受 `REVOKE` 约束，分区父表上的行级 `BEFORE UPDATE OR DELETE` 触发器自动克隆到每个分区，父表与每个分区另各有一个 `BEFORE TRUNCATE` 触发器（分区上的由建分区函数 `idk_audit_events_ensure_partitions` 添加）；保留期清理按分区整体删除，不受影响（0.7.1，ADR-0014 补充 0.7.1）；`INDEX(team_id, time desc)`, `INDEX(actor_id, time)`, `INDEX(action, time)` |
| `usage_records` | id, team_id, user_id, workspace_id, workspace_class_id, cluster_id, shard_id（0.3.6）, kind, period_start, period_end, quantity | `INDEX(team_id, period_start)`；按月分区 |
| `usage_open_intervals` | workspace_id PK, started_at, team_id, user_id, class_id, cluster_id, shard_id（0.3.7：Stop 时写入 `usage_records.shard_id` 的来源，ARCH-049） | 配对用 |
| `notification_rules` | id, scope(platform/team), team_id?, event_pattern, channel（`ide` \| `webhook`；0.3.8 起不能为 `email`）, recipients（`owner` \| `userIds[]`，只用于 ide 渠道）, config_enc（只用于 webhook 渠道）, enabled | Team 作用域规则只匹配该 Team 子树的事件（0.3.8，REL-051） |
| `notification_deliveries`（0.3.7） | id（亦作邮件 `Message-ID` 的来源，0.3.9）, rule_id?（内置规则为空）, event_id, channel, recipient_user_id?, priority（`HIGH`\|`NORMAL`，0.3.9）, outcome(PENDING/SENT/FAILED/DROPPED), reason（如 `NO_VERIFIED_EMAIL`、`RECIPIENT_NOT_AUTHORIZED`、`SMTP_UNAVAILABLE`、`TLS_REQUIRED`）, attempts, next_attempt_at, team_id?, created_at, updated_at | `UNIQUE(event_id, recipient_user_id, channel)`（去重，0.3.8，REL-052）；`INDEX(priority, next_attempt_at) WHERE outcome = 'PENDING'`（投递工作池认领，0.3.9）；不是审计事件，审计员经 `NotificationAdminService.ListTeamDeliveries`/`ListPlatformDeliveries` 查询（PR-042；0.3.9 按权限拆分）；保留 30 天 |

| 本地审计文件（非 DB） | `<localFile.dir>/audit-<component>-<instance>-<startTime>.jsonl` + `.cursor`（仅 gateway） | 每行一个 AuditEvent（与 §5 schema 相同）；只追加；卷：Helm 默认 `emptyDir`，可选 PVC，不提供 hostPath（OQ-031，0.7.1 修订，ADR-0014 补充 0.7.1） |

## 5. 审计事件 schema（FR-OBS-001）

```json
{
  "id": "01J9...",
  "time": "2026-10-10T08:00:00.123Z",
  "actor": { "type": "USER", "id": "01J9A...", "ip": "203.0.113.5", "userAgent": "Mozilla/5.0 ..." },
  "action": "workspace.start",
  "resource": { "type": "workspace", "id": "01J9X...", "teamId": "01J9B...", "name": "acme-app-feature-x" },
  "outcome": "SUCCESS",
  "details": { "workspaceClassId": "large", "clusterId": "prod-eu-1" },
  "requestId": "req_...",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736"
}
```

`action` 命名 = `<resource>.<verb>`，与各子系统 spec 中"审计"小节一致；拒绝为 `outcome: DENIED` 并带 `details.permission`。

## 6. 关键指标清单（NFR-OBS-001，跨子系统汇总）

| SLI | 指标 | 告警样例 |
|---|---|---|
| API 可用性 | `idekube_api_requests_total{code}` | 5xx 比例 > 1% 持续 5 min |
| API 延迟 | `idekube_api_request_duration_seconds` | P95 > 0.5 s |
| 启动成功率 | `idekube_workspace_phase_transitions_total{to=RUNNING}` / `{to=FAILED}` | 失败率 > 5% |
| 启动时长 | `idekube_workspace_start_duration_seconds{kind}` | warm P95 > 30 s |
| 集群健康 | `idekube_runtime_cluster_health{health=UNREACHABLE\|DEGRADED}`（派生，0.3.4） | 任一 = 1 持续 2 min |
| Agent 连接 | `idekube_runtime_agent_connected{shard_id}` | 任一 Shard = 0 |
| Agent 双主 | `idekube_runtime_agent_role{shard_id, role=active}` | 同一 Shard 之和 > 1（INV-RT-009） |
| 备用缺失 | `idekube_runtime_agent_standby_present{shard_id}` | 开启了备用但 = 0 持续 10 min |
| 切换抖动 | `idekube_runtime_agent_failovers_total{shard_id}` | 1 h 内 > 3 [Assumption] |
| 所有权异常 | `idekube_runtime_ownership_conflicts`、`idekube_runtime_unowned_objects` | > 0 |
| 事件处理延迟 | `idekube_runtime_event_lag_seconds{shard_id}` | P95 超过 NFR-SCA-006 口径 |
| Gateway 错误 | `idekube_gateway_requests_total{status_class=5xx}` | > 1% |
| 审计积压 | `idekube_db_outbox_consumer_lag{consumer="audit.dispatcher"}` 与 `idekube_db_outbox_oldest_row_age_seconds`（0.4.0 起只用 db 的指标，ARCH-075 (6)） | > 10,000 或最老 > 10 min |
| 本地审计文件 | `idekube_observability_audit_local_write_failures_total{component}`（含 `component="gateway"`，Gateway 复用同一库，0.3.7 统一，ARCH-049）、`idekube_observability_audit_local_disk_usage_ratio{component}` | 失败速率 > 0；使用率 ≥ 0.8 |
| 通知（0.3.7） | `idekube_observability_notifications_sent_total{channel, outcome}`、`idekube_observability_notification_backlog`、`idekube_observability_notification_delivery_lag_seconds`（0.3.8，REL-052） | `channel=email, outcome=failed` 速率持续 > 0；积压持续 > 10 min [Assumption] |
| Gateway 未补传 | `idekube_gateway_audit_unshipped_events`、`idekube_gateway_audit_ship_lag_seconds` | 积压持续 > 15 min |
| 对账漂移 | `idekube_workspace_reconcile_drift_total` | 速率 > 0 持续 |
| 不变量违反 | `idekube_observability_invariant_violation_total{inv}` | > 0 |
| 过渡态超时 | `idekube_workspace_phase_deadline_exceeded_total` | 速率异常 |
| 租约 | `idekube_db_lease_holder{lease}`、`idekube_runtime_agent_lease_epoch{shard_id}` | 切换频繁 |
| epoch 回退（0.3.6） | 审计事件 `runtime.shard.epoch_regression` 计数 | > 0（DB 回退迹象，INV-RT-012） |
| leader 只与控制面分区（0.3.6，R7） | `idekube_runtime_agent_connected{shard_id}` = 0 且 `idekube_runtime_agent_standby_present{shard_id}` = 1 | 持续 2 min（runbook：手动让主，OQ-056） |
| 对账中无记录实例停止无法确认（0.6.5，ADR-0036 补充 0.6.5） | `idekube_runtime_shard_reconcile_pending_stray_instances{shard_id}`、`idekube_runtime_shard_reconcile_duration_seconds{shard_id}`；告警 `IdekubeShardStrayInstanceStopUnconfirmed` | 等待超过 `runtime.reconcile.strayStopTimeout`（runbook 见 FS-051） |
| 停止/删除无法确认（0.3.6） | `idekube_workspace_phase_deadline_exceeded_total{phase}` 与 condition `StopUnconfirmed`/`DeleteUnconfirmed` 计数 | > 0 |
| IdP 映射移除挂起（0.3.6） | `idekube_iam_idp_sync_mapping_removals_held_total` | > 0 |
| 数据面 SLI（0.3.6，NFR-OBS-005） | 启动成功率（扣除用户侧错误）、IDE 可达率（合成探测 `idekube_workspace_synthetic_probe_success_ratio{shard_id}`）、Agent 切换时长 `idekube_runtime_agent_failover_duration_seconds{shard_id}`、撤销传播时延 `idekube_gateway_revocation_lag_seconds` | 目标值待用户确认（OQ-059），在此之前只上报 |

## 7. 配置项

默认值与校验以 `deploy/config/idekube-platform.schema.json` 为权威，本节与之一致；带"0.7.1"的注释为所有者 2026-10-31 的裁决或批准写入规格的已实现行为。

```yaml
observability:
  logging: { level: info, format: json }  # 0.7.1：删除 redact，脱敏恒开、不可关闭；收到 SIGHUP 时按同样的来源（文件、环境变量、--set）重新读取配置，只应用 level，其余键的变化需重启，配置不合法时保持当前级别并记错误日志
  metrics: { listen: ":9090", highCardinalityLabels: false }   # 0.7.1：每个进程在该地址上同时提供 /metrics、/healthz 与 /readyz；该监听使用 server.* 的超时（readHeaderTimeout、idleTimeout、shutdownTimeout，architecture §9.1）
  tracing: { enabled: false, sampleRatio: 0.1 }   # 0.7.1（所有者裁决）：默认关闭（NFR-PORT-002：默认安装中不存在 OTel collector，默认开启只会不断重试并打印错误日志）；开启时 otlpEndpoint 必填（host:port 为 TLS，或 http(s):// URL），不提供默认值
  health:
    checkTimeout: 2s                      # 0.7.1 补记：每项存活与就绪检查的时限，超时即失败
  audit:
    retentionDays: 365
    localFile:                            # L0（ADR-0014），所有控制面进程共用；全部默认值为 [Assumption]
      dir: /var/lib/idekube/audit         # 0.7.1（OQ-031 修订）：Helm 默认 emptyDir，可选 PVC（需要节点本地盘时用 local StorageClass 的 PVC）；不提供 hostPath（PSS 自 baseline 起禁止，控制面 chart 按 restricted 编写）
      queueSize: 1024                     # 0.7.1 补记：等待单写者的追加数上限；队列满的追加按写失败处理（§10）
      fsyncWindow: 10ms
      maxFileSize: 100MiB
      maxFileAge: 24h
      retention: 168h                     # 7d；Gateway 未补传的文件不清理
      maxTotalSize: 2GiB                  # 0.3.6：每进程总量上限（用户对 OQ-019 的补充）；gateway 不删除未补传数据，达到上限即 fail-closed
      unhealthyAfterFailures: 3           # server/controller 连续失败后 /readyz 失败
      diskUsageAlertRatio: 0.8
    dispatcher: { batchSize: 200, interval: 1s, maxAttempts: 0 }   # Audit Dispatcher 与各外部 Sink 的参数（0.7.1 补记：在 observability.audit.dispatcher.* 下）：batchSize 为 dispatcher 与每个 Sink 每轮读取的 outbox 行数；interval 为没有唤醒时的轮询周期与首次重试的退避；maxAttempts 为一批投递到某个 Sink 的次数上限，0 = 无限重试 (at-least-once)
    sinks:                                # 0.7.1 补记：外部审计 Sink 在 observability.audit.sinks[] 中配置（不在 plugins[] 中）：name 唯一（游标为 audit.sink.<name>）、type 为内置 audit.sink.v1 实现、enabled 默认 true、config 按该 Sink 发布的 JSON Schema 校验；删除或改名的 Sink 留下的游标须经运维子命令注销（db spec §4.4）
      - { name: stdout, type: stdout, enabled: false }
      - { name: siem, type: webhook, enabled: true, config: { url: https://siem.corp/ingest, hmacSecret: ${env:SIEM_HMAC}, batch: 100 } }
      - { name: archive, type: s3, enabled: true, config: { bucket: idekube-audit, prefix: audit/, storeId: s3-eu } }
  usage: { aggregationInterval: 1h, retentionDays: 730 }
  notifications:
    workers: 4                                         # 0.3.8（REL-052）：Notifier 独立工作池，与协调任务隔离 [Assumption]
    queueSize: 1000
    retryBackoff: { initial: 30s, max: 30m }           # [Assumption]
    email:                                             # 0.3.9（ARCH-069）：宿主执行的重试与限速参数，不传给插件
      maxAttempts: 3                                   # 每封邮件的总发送次数上限 [Assumption，A-012]
      rateLimitPerMinute: 60                           # 按渠道限速，按优先级让路 [Assumption，A-012]
    channels:
      - { name: ide, type: ide, enabled: true }        # 由 workspace 投递队列与 Shard 持有者投递，不是插件
      - name: email                                    # 0.3.7（FR-OBS-010）：内置 email Notifier 插件；未配置时只在控制台与审计中可见
        type: email
        enabled: false
        config: { smtpHost: smtp.example.com, smtpPort: 587, tls: starttls, caFile: "", from: "IDEKube <noreply@example.com>", username: idekube, password: "${env:IDEKUBE_NOTIFY_SMTP_PASSWORD}" }   # 0.3.8：tls 只能为 starttls|tls（STARTTLS 不可用即失败、校验证书，caFile 可指定私有 CA）；password 由宿主配置层解析，逐次调用传给插件（ARCH-062 (b)）；控制台链接取 auth.consoleUrl；0.3.9：重试与限速参数移到上方 notifications.email（ARCH-069）
      - { name: ops-webhook, type: webhook, enabled: true, config: { url: ..., events: ["workspace.failed", "cluster.status.changed"] } }
```

## 8. 依赖

库部分：PostgreSQL（`db`）、`crypto`。服务部分（L6）：plugin-framework（`audit.sink.v1`、`notify.notifier.v1`）、workspace（`IDENotificationQueue`）、storage（`StorageUsage`）、identity（`UserDirectory.VerifiedEmail`）；外部邮件服务器（SMTP，可选）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| Sink 不可达 | 该 Sink 的游标停滞、重试退避（上限 5 min）；其他 Sink 不受影响；积压指标告警；outbox 不清理该 Sink 游标之后的行，直到交付或 Sink 被禁用并注销（0.3.9：游标消费者，ADR-0004 补充 0.3.9） |
| outbox 写失败 | 业务事务失败（同事务，INV-OBS-001 优先于可用性；fail-closed 经用户 2026-10-10 确认 OQ-019） |
| 本地审计文件写失败（server/controller，事务已提交） | 不回滚；`idekube_observability_audit_local_write_failures_total` 告警；连续 `unhealthyAfterFailures` 次后 `/readyz` 失败，由负载均衡摘除本副本 |
| 本地审计文件写失败（gateway；含未补传数据达到总量上限） | 新访问 503 `AUDIT_UNAVAILABLE`（fail-closed，INV-OBS-005，FS-030） |
| 本地审计目录达到总量上限（server/controller） | 删除最旧文件，计 `idekube_observability_audit_local_rotated_by_cap_total` 并告警 |
| 平台侧运维子命令写 L0 失败 | 子命令不执行，非零退出（FR-ADM-008） |
| Gateway 补传重复到达 | `ON CONFLICT (id) DO NOTHING`，无副作用 |
| 审计表写满/分区缺失 | Dispatcher 每轮写入前先创建该批事件所在月份的分区（`idk_audit_events_ensure_partitions`，并发创建同一分区不算错误），写入不依赖提前创建；下月分区另按月提前创建，失败记错误日志并退避重试（0.7.1 按实现） |
| OTLP 不可达 | 丢弃 span，不影响业务 |
| Notifier 失败 | 记录于 `notification_deliveries`，按退避重试，每封邮件的总发送次数不超过 `maxAttempts`（通知为尽力而为）；`email` 渠道失败计 `idekube_observability_notifications_sent_total{channel="email", outcome="failed"}` 并告警；事件本身仍在控制台与审计中可见；投递失败不阻塞游标与 outbox 清理（0.3.9，REL-063） |
| 收件人没有已验证邮箱 | 不发送，投递记录 `FAILED`、reason `NO_VERIFIED_EMAIL`（FR-OBS-010；0.3.8 统一写法，PR-042） |
| 收件人对事件资源无读权限（管理员规则） | 投递记录 `DROPPED`、reason `RECIPIENT_NOT_AUTHORIZED`（0.3.8，REL-051） |
| SMTP 不支持 STARTTLS 或证书校验失败 | 不降级为明文，投递记录 `FAILED`、reason `TLS_REQUIRED` 并告警（0.3.8，REL-051） |
| `global_lease` 易主 / 批量事件（如大规模强制退役） | 新持有者从游标续传；唯一约束防止重复登记；发送前先持久化尝试次数，每封邮件至多 `maxAttempts` 次，重复以相同 `Message-ID` 标识；按渠道限速与退避，限速时 `HIGH`（强制退役与账号类事件）先于其他内置事件，同为 `HIGH` 时按产生顺序；积压与延迟指标告警；T24 的推进不等待通知（0.3.8，REL-052；0.3.9，REL-062/063） |
| 工作空间未运行时的 IDE 内通知 | 投递队列记 `DROPPED`，不重试 |

## 10. 并发规则

- Dispatcher 单实例（全局 leader）；多 Sink 并行；每 Sink 按 `(generation, txid, id)` 保序（提交水位游标，0.3.9；0.6.0 起位置带世代）。
- Notifier 单实例（`global_lease` 持有者），独立的有界工作池；游标只由它推进，与本批投递记录的登记同一事务提交（游标表示"已登记"）；投递工作池以 `SKIP LOCKED` 认领到期的 `PENDING` 记录，与游标互不阻塞（0.3.8，REL-052；0.3.9 统一写法，REL-063）。
- Usage Meter 配对使用 `usage_open_intervals` 行锁。
- 本地审计文件每进程单写者（有界队列；队列满视同写失败，不丢弃审计——符合"审计不可丢弃"的约定）；读取补传与轮转清理通过游标协调，清理只删除游标之前且超过保留期的文件。

## 11. 可观测性（自身）

`idekube_observability_audit_events_total{action_prefix, outcome}`、（0.4.0 删除 `idekube_observability_audit_outbox_backlog`，审计积压见 `idekube_db_outbox_consumer_lag{consumer="audit.dispatcher"}`）、`idekube_observability_audit_local_write_failures_total{component}`、`idekube_observability_audit_local_write_duration_seconds{component}`、`idekube_observability_audit_local_disk_usage_ratio{component}`、`idekube_observability_audit_ingest_events_total{outcome(inserted/duplicate)}`、`idekube_observability_audit_sink_delivery_total{sink, outcome}`、`idekube_observability_audit_sink_lag_seconds{sink}`、`idekube_observability_usage_records_total{kind}`、`idekube_observability_notifications_sent_total{channel, outcome}`、`idekube_observability_notification_backlog`（0.3.8）、`idekube_observability_notification_delivery_lag_seconds{priority}`（0.3.8，事件产生到投递完成；0.3.9 增加低基数标签 `priority`）、`idekube_observability_notification_pending{priority}`（0.3.9：待投递记录数，与游标滞后 `idekube_db_outbox_consumer_lag{consumer="notifier"}` 分开告警，REL-063）。

## 12. 验收标准（指针）

AC-OBS-*（含 AC-OBS-009）、AC-INV-OBS-001、FS-013/018/030。

## 13. 开放问题

- OQ-019：**已裁决（decided, 2026-10-10）**——fail-closed；并以多层审计日志源、本地审计文件为最底层（ADR-0014）。
- OQ-031：**已裁决（decided）**——默认 `emptyDir`，Helm 提供 PVC 选项；**0.7.1 修订（所有者 2026-10-31）**：删除 hostPath 选项（PSS 自 `baseline` 起禁止 hostPath，控制面 chart 按 `restricted` 编写；节点本地盘用 `local` StorageClass 的 PVC）。默认 `emptyDir` 下控制面不可用期间 Gateway Pod 被删除会丢失未补传事件，残余风险写入运维手册（T-OPS-01）。
- 用户对 OQ-019 的补充（2026-10-10 批注，2026-10-15 确认）：本地审计文件必须有大小上限并滚动；官方 filebeat 等采集器集成列为远期工作（milestones"远期"）。
