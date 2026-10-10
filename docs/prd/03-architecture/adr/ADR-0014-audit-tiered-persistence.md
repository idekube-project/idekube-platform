# ADR-0014：审计分层持久化与 fail-closed（本地审计文件 + 事务 outbox + 外部 Sink）

| 项目 | 值 |
|---|---|
| 状态 | proposed |
| 日期 | 2026-10-10 |
| 关联需求 | C-008, G-008, FR-OBS-001, FR-OBS-009, FR-NET-004, NFR-OBS-003, NFR-AVL-002, NFR-SCA-001, INV-OBS-001, INV-OBS-002, INV-OBS-005 |
| 扩展 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) 决策第 2 条（事务 outbox）：outbox 仍是 DB 写路径的强制审计层，本 ADR 在其前后增加本地层与外部层 |
| 上游 | 用户 2026-10-10 对 OQ-019 的裁决：确认 fail-closed（"✅"），并要求"需要配合多种审计日志源，低级审计日志源包括本地audit文件，几乎不可能失败" |

## 背景

0.2.0 的审计管道是：写事务内插入 `audit_outbox` → Dispatcher（controller leader）写入 `audit_events` 并投递到外部 Sink；outbox 写失败时业务事务失败（fail-closed，当时为假设）。用户确认 fail-closed，并要求多种审计日志源，其中最底层是几乎不可能失败的本地审计文件。现有设计还有三个缺口：(1) Gateway 不访问 DB，其访问审计"经 server 入 outbox"，控制面不可用时（NFR-AVL-002 降级期）无处可写——要么丢失，要么只能拒绝访问；(2) 企业常用节点日志代理采集本地审计文件送往 SIEM，现有设计没有这样的日志源；(3) DB 从备份恢复时，备份点之后的审计记录随之丢失。

## 决策驱动因素

1. C-008：审计追加写、可导出、带时间与操作者；OQ-019：审计写不进强制层则操作不得生效。
2. fail-closed 的可用性代价必须很小：强制层应是"几乎不可能失败"的本地操作或与业务同生共死的 DB 事务。
3. NFR-AVL-002：控制面不可用期间 Gateway 仍要放行已认证用户，同时不能丢审计。
4. 最小依赖（ADR-0004）：不把外部日志系统变成必需依赖。
5. 可去重：同一事件可能经多条路径到达同一层，必须可去重。

## 备选方案

| 方案 | 评估 |
|---|---|
| X1 只有事务 outbox（0.2.0 现状） | Gateway 审计在控制面不可用时无处落地；没有本地日志源；DB 回滚即丢审计 |
| X2 以外部 Sink（syslog/Kafka）作为同步强制层 | 可用性被外部系统绑定；违反最小依赖；fail-closed 代价过高 |
| X3（选定）三层：L0 本地审计文件（每个控制面进程同步追加）+ L1 DB（同事务 outbox → `audit_events`）+ L2 外部 Sink（异步 at-least-once）；按生产者类型确定强制层 | 满足裁决；强制层或为本地追加写、或为业务同一事务；Gateway 降级期审计不丢 |
| X4 只有本地文件，由外部采集器汇聚（类似 K8s apiserver 审计日志） | 失去可查询的审计存储与与业务事务的绑定，审计查询 API（FR-OBS-006）需依赖外部系统；否决 |

## 决策

1. **分层**：
   - **L0 本地审计文件**（`file` sink，恒开、不可禁用）：server、controller、gateway 的每个进程把自身产生的每条审计事件以 JSONL 追加写入本地目录 `observability.audit.localFile.dir`；组提交 fsync（窗口默认 10 ms [Assumption]）；文件权限 0600、目录 0700；按大小（默认 100 MiB [Assumption]）或时间轮转，按 `retention`（默认 7 天 [Assumption]）清理；平台写入后从不改写。该目录同时是企业日志采集器可直接采集的审计日志源。
   - **L1 数据库**（`database` sink）：`audit_outbox`（与业务写同事务）→ Dispatcher → `audit_events`（追加表，INV-OBS-002）。审计查询与导出的权威来源。
   - **L2 外部 Sink**（`audit.sink.v1` 插件：stdout、webhook、s3、P1 syslog/kafka）：Dispatcher 从 L1 异步 at-least-once 投递，各 Sink 独立游标（不变）。
2. **事件标识**：审计事件 `id` 为生产者生成的 ULID；L1 以 `id` 为主键去重（`ON CONFLICT (id) DO NOTHING`）；L2 消费者可据 `id` 去重。
3. **强制层与 fail-closed**：
   - DB 写路径（server/controller 的 RPC 与控制器动作）：强制层 = L1 outbox（同事务）；outbox 写失败 → 整个事务失败、请求失败（不变）。事务提交后再追加 L0（冗余副本）；L0 追加失败不回滚已提交事务，计 `idekube_audit_local_write_failures_total` 并告警，连续失败达到阈值（默认 3 次 [Assumption]）时该进程 `/readyz` 失败，由负载均衡摘除。
   - Gateway 访问：强制层 = L0；访问授予在转发前先追加 L0，失败即拒绝（503 `AUDIT_UNAVAILABLE`）（INV-OBS-005）。已建立的连接不因后续 L0 故障被中断（其授予已审计）。
   - 拒绝事件同样写入强制层；为防止未认证请求洪泛写满磁盘，Gateway 对拒绝事件按（来源 IP、workspaceId、原因）在去重窗口内聚合计数后写一条。
4. **Gateway 访问审计单位**：新 WebSocket 连接、新 SSH 会话、新 CLI 隧道各记一条；普通 HTTP 请求按（userId、workspaceId、port）在 `accessAuditWindow`（默认 5 min [Assumption]）内首个请求记一条。
5. **Gateway 补传**：Gateway 把 L0 中的事件经 `GatewayService.ReportAuditEvents`（批量、按 Shard 凭据鉴权，INV-IAM-006）补传到 server，server 写入 L1；收到确认后 Gateway 把游标（文件、偏移）落盘；控制面不可用时事件在 L0 累积，恢复后按序补传。尚未补传的文件不被保留策略清理；磁盘使用率达到告警阈值（默认 80% [Assumption]）时告警，写满则 fail-closed。
6. **卷**：L0 目录默认使用 `emptyDir`（容器重启不丢，Pod 删除丢）[Assumption，OQ-031]；Helm 提供 PVC / hostPath 选项；Gateway 优雅退出时在 `drainTimeout` 内尽力完成补传。
7. **不变的部分**：审计事件 schema、`audit_events` 追加写与 DB 权限、Dispatcher 单实例与各 Sink 游标、外部 Sink 插件接口均不变。

## 后果

- 正面：控制面不可用期间 Gateway 审计不丢且不需要拒绝访问；fail-closed 的强制层要么是本地追加写，要么与业务同一事务，可用性代价可忽略；企业可直接采集本地审计文件；DB 从旧备份恢复时，各进程的 L0 文件保留了备份点之后的审计副本。
- 负面：Gateway 不再是纯无状态（持有本地审计缓冲与游标）；需要磁盘容量规划与监控；审计存储有冗余（L0 与 L1）；默认 `emptyDir` 下"控制面不可用期间 Gateway Pod 被删除"会丢失未补传事件（残余风险，OQ-031）。
- 安全：L0 只防止平台自身改写，不防止主机管理员篡改；需要防篡改的部署应把 L0 实时采集到外部 WORM/SIEM（L2 或日志代理）。
- 需同步的工件：C-008 推论、FR-OBS-001/009、NFR-OBS-003、NFR-SCA-001、NFR-AVL-002、INV-OBS-005、observability 与 gateway spec/interfaces、data-flow §7、AC-OBS-001/009、FS-013/018/030、T-BASE-06、T-NET-12。
