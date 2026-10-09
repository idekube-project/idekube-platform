# 子系统规格：可观测性与审计（observability）

| 项目 | 值 |
|---|---|
| 标题 | observability 子系统规格 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-OBS-*](../../01-requirements/functional-requirements.md#obs-可观测性与审计), [NFR-OBS-*](../../01-requirements/non-functional-requirements.md), [C-008](../../00-vision/constraints.md), [invariants INV-OBS-*](../../02-domain/invariants.md), [data-flow §7](../../03-architecture/data-flow.md) |

## 1. 目的

提供审计事件管道（outbox → 持久表 → Sink）、审计查询、指标/日志/追踪基础库、用量计量、通知分发、健康端点。实现 FR-OBS-001 ~ FR-OBS-008。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 审计中间件（写事务内写 outbox）、Audit Dispatcher、`audit_events` 持久表、`audit.sink.v1` 插件 | 决定哪些操作需要审计（各子系统声明；默认所有写 RPC） |
| 审计查询 API 与导出 | 外部 SIEM |
| 统一指标注册、日志库（字段规范、脱敏）、OTel tracing 初始化 | Prometheus/Grafana/Loki 部署（提供样例） |
| Usage Meter：从 `usage.*` 事件与存储用量生成 UsageRecord；查询与导出 | 计费（NG-004） |
| Notifier 路由（`notify.notifier.v1`：ide / webhook / email） | IDE 内 UI 渲染（Supervisor/IDE 插件） |
| `/healthz` `/readyz` 框架 | — |

**宿主进程**：所有进程内嵌库；Dispatcher/Meter 在 controller 全局 leader。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Audit Middleware | 包装每个 RPC：成功/拒绝/失败都产出 AuditEvent（`outcome`）；从 Principal、RPC 注解（action 名）、资源解析器获取字段；`details` 经脱敏白名单 |
| Audit Outbox Consumer | `FOR UPDATE SKIP LOCKED` 批量读 → 写 `audit_events`（追加表）→ 投递 Sink（并行、各 Sink 独立游标）→ 标记 |
| Sink Registry | 内置：`database`（即 audit_events，恒开）、`stdout`（JSON 行）、`webhook`（批量 POST + HMAC）、`s3`（按小时分片 JSONL）；P1：`syslog`、`kafka` |
| Audit Query | 按 team scope 查询 `audit_events`；platform-auditor GlobalScope；导出 JSONL（流式） |
| Metrics | Prometheus registry；命名 `idekube_<subsystem>_<name>_<unit>`；高基数标签（team_id、workspace_id）默认关闭 |
| Logging | zerolog/slog JSON；必带字段 `ts, level, msg, component, request_id, trace_id, user_id?, team_id?, workspace_id?, cluster_id?`；脱敏 hook（`password`, `token`, `secret`, `authorization` 键与 JWT 形态值） |
| Tracing | OTel SDK；OTLP exporter 可配置；跨 Agent 流传播 `traceparent` 在消息元数据 |
| Usage Meter | 消费 `usage.workspace.started/stopped` 配对成 `WORKSPACE_RUNNING` 记录（按小时切片，便于聚合）；每小时拉取 storage 用量；对账补齐（INV-OBS-004） |
| Notifier | 事件 → 规则 → 渠道；`ide` 渠道经 workspace `SendToSupervisor` |
| Health | `/healthz` 进程存活；`/readyz` 聚合依赖检查（DB ping、必需插件健康、leader/租约状态仅信息） |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `audit_outbox` | id, event jsonb, created_at, delivered_at, attempts, next_attempt_at | `INDEX(next_attempt_at) WHERE delivered_at IS NULL` |
| `audit_events` | id, time, actor_type, actor_id, actor_ip, actor_user_agent, action, resource_type, resource_id, team_id, resource_name, outcome, details jsonb, request_id, trace_id | **追加写**：DB 角色无 UPDATE/DELETE 权限（INV-OBS-002）；`INDEX(team_id, time desc)`, `INDEX(actor_id, time)`, `INDEX(action, time)`；按月分区 |
| `audit_sink_cursors` | sink_name, last_outbox_id, updated_at | — |
| `usage_records` | id, team_id, user_id, workspace_id, workspace_class_id, cluster_id, kind, period_start, period_end, quantity | `INDEX(team_id, period_start)`；按月分区 |
| `usage_open_intervals` | workspace_id PK, started_at, team_id, user_id, class_id, cluster_id | 配对用 |
| `notification_rules` | id, scope(platform/team), event_pattern, channel, config_enc, enabled | — |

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
| 集群健康 | `idekube_cluster_status{status=UNREACHABLE}` | 任一 = 1 持续 2 min |
| Agent 连接 | `idekube_agent_connected` | = 0 |
| Gateway 错误 | `idekube_gateway_requests_total{status_class=5xx}` | > 1% |
| 审计积压 | `idekube_audit_outbox_backlog` | > 10,000 或最老 > 10 min |
| 对账漂移 | `idekube_reconcile_drift_total` | 速率 > 0 持续 |
| 不变量违反 | `idekube_invariant_violation_total{inv}` | > 0 |
| 过渡态超时 | `idekube_phase_deadline_exceeded_total` | 速率异常 |
| 租约 | `idekube_lease_holder{lease}` | 切换频繁 |

## 7. 配置项

```yaml
observability:
  logging: { level: info, format: json, redact: true }
  metrics: { listen: ":9090", highCardinalityLabels: false }
  tracing: { enabled: true, otlpEndpoint: otel-collector:4317, sampleRatio: 0.1 }
  audit:
    retentionDays: 365
    dispatcher: { batchSize: 200, interval: 1s, maxAttempts: 0 }   # 0 = 无限重试 (at-least-once)
    sinks:
      - { name: stdout, type: stdout, enabled: false }
      - { name: siem, type: webhook, enabled: true, config: { url: https://siem.corp/ingest, hmacSecret: ${env:SIEM_HMAC}, batch: 100 } }
      - { name: archive, type: s3, enabled: true, config: { bucket: idekube-audit, prefix: audit/, storeId: s3-eu } }
  usage: { aggregationInterval: 1h, retentionDays: 730 }
  notifications:
    channels:
      - { name: ide, type: ide, enabled: true }
      - { name: ops-webhook, type: webhook, enabled: true, config: { url: ..., events: ["workspace.failed", "cluster.status.changed"] } }
```

## 8. 依赖

PostgreSQL、plugin-framework（sink/notifier）、workspace（Notify 通道）、storage（用量）、identity（actor 解析）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| Sink 不可达 | 该 Sink 游标停滞、重试退避（上限 5 min）；其他 Sink 不受影响；积压指标告警；outbox 不清理直到所有启用 Sink 交付（或 Sink 被禁用） |
| outbox 写失败 | 业务事务失败（同事务，INV-OBS-001 优先于可用性）[Assumption：fail-closed 是企业审计的常见要求；验证：与用户确认 OQ-019] |
| 审计表写满/分区缺失 | 自动创建下月分区（提前 7 天）；失败告警 |
| OTLP 不可达 | 丢弃 span，不影响业务 |
| Notifier 失败 | 记录，不重试超过 3 次（通知为尽力而为） |

## 10. 并发规则

- Dispatcher 单实例（全局 leader）；多 Sink 并行；每 Sink 保序（按 outbox id）。
- Usage Meter 配对使用 `usage_open_intervals` 行锁。

## 11. 可观测性（自身）

`idekube_audit_events_total{action_prefix, outcome}`、`idekube_audit_outbox_backlog`、`idekube_audit_sink_delivery_total{sink, outcome}`、`idekube_audit_sink_lag_seconds{sink}`、`idekube_usage_records_total{kind}`、`idekube_notifications_sent_total{channel, outcome}`。

## 12. 验收标准（指针）

AC-OBS-*、FS-018。

## 13. 开放问题

- OQ-019：审计 outbox 写失败时是否应使业务请求失败（fail-closed）？默认是。
