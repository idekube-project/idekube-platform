---
title: 可观测性
---

IDEKube 在物理和逻辑上将观测流量与业务流量分开，确保监控绝不会降低工作空间或 API 的运行性能。

```mermaid
flowchart TB
    subgraph Business["Business Plane"]
        API8080["API Server :8080<br/>(REST, WebSockets, Worker Link)"]
        GW8080["Envoy Gateway :8080/:8443<br/>(Workspace HTTP/WS)"]
        AG8081["Worker Agent :8081<br/>(Sidecar transfers)"]
    end

    subgraph Ops["Internal Ops Plane (NetworkPolicy-restricted)"]
        API9090["API Server :9090<br/>(/metrics, /healthz/*, /internal/v1/telemetry/summary)"]
        AG9091["Worker Agent :9091<br/>(/metrics, /standing, /healthz/*)"]
        GW9902["Envoy Stats :9902<br/>(Read-only GET /stats/prometheus)"]
    end

    subgraph Backends["Observation Backends"]
        PROM["Prometheus / VictoriaMetrics / Netdata"]
        OTEL["OTel Collector (OTLP Traces)"]
        LOGS["Log Shipper (JSONL, bounded)"]
    end

    API9090 & AG9091 & GW9902 -->|"OpenMetrics + Exemplars"| PROM
    API8080 & AG8081 -->|"Non-blocking OTLP"| OTEL
    API8080 & AG8081 -->|"Structured JSONL"| LOGS
```

## 五大支柱 {#five-pillars}

每种信号都有专门的用途、基数边界和保留约定：

| 支柱 | 用途 | 基数约定 | 采样和保留 |
|---|---|---|---|
| **1. 指标** | SLO、容量余量、漂移检测和快速告警。 | 严格保持低基数（每个目标 `<= 10,000` 个序列）。不使用 UUID、IP、邮箱或原始路径。 | 从不采样；每 15–30 秒抓取一次。 |
| **2. 日志** | 错误上下文以及按请求或按协调的故障排查。 | 负载可以包含 `request_id`、`trace_id` 和资源 ID；索引标签保持低基数（`stream`、`level`）。 | 错误、警告、审计和安全日志绝不会被任意丢弃；突发日志洪流按键进行速率限制。调试覆盖会在 TTL 到期后自动失效。 |
| **3. 追踪** | 跨服务延迟分解，涵盖 HTTP、数据库、任务、协调器、Worker Link 以及 Agent 的 Kubernetes 调用。 | 仅允许白名单中的 Span 属性；绝不包含 Secret、令牌、Cookie 或请求体。 | 可配置的头部采样（`IDEKUBE_OTLP_SAMPLE_RATIO`）；错误和慢 Span 带有尾部采样属性。导出队列已满时丢弃，且导出不会阻塞。 |
| **4. 审计** | 按团队、操作者和委托最终用户记录不可变的合规与生命周期历史。 | 存储在 PostgreSQL `audit_logs` 中，带有结构化索引（`team_id`、`target`、`end_user_subject`）。 | 100% 事务化且不采样；清理前导出为 JSONL。 |
| **5. 计量和用量** | 计算、存储和流量[计费](billing.md)。 | 每个工作空间的 `workspace_usage_sessions` 和单调递增的 `meter.v1` 流量检查点，与诊断性可观测性表解耦。 | 100% 不采样；以原子方式记录检查点，并针对滞后和孤儿会话漂移告警。 |

## 部署配置 {#deployment-profiles}

同一个二进制文件和 Chart 支持三种可观测性占用规模：

| 配置 | 环境 | 组件 | 说明 |
|---|---|---|---|
| **Lite** | 没有 Prometheus/Loki/Tempo 的小型或校园单集群（例如仅使用 Netdata 的集群）。 | `:9090/metrics` 和 `:9091/metrics` + `:9090/internal/v1/telemetry/summary` + 标准输出 JSONL。默认禁用 OTLP。 | 不需要额外的存储栈。`:9090` 上的 `GET /internal/v1/telemetry/summary` 返回一个只读 JSON 快照，包含集群利用率、活跃层级、漂移计数和队列深度。 |
| **Standard** | 生产集群（10–100 个节点，数百到数千个工作空间）。 | 使用 Prometheus Operator、Grafana、Loki/Fluent Bit 和 OTel Collector（尾部采样）+ Tempo，设置 `monitoring.serviceMonitor.enabled: true` 和 `monitoring.prometheusRule.enabled: true`。 | 完整的指标、日志、追踪、Exemplar 和多窗口燃烧率告警。 |
| **Scale** | 多工作节点集群或商业/大型校园部署（`values-scale.yaml`）。 | 使用 VictoriaMetrics 或 Thanos 长期保存指标，ClickHouse 用于日志/审计/计费分析，OTel Collector，以及可选的持续性能分析。 | 请参阅[高可用性](high-availability.md#large-scale-deployments)。 |

## 健康检查 {#health}

健康探测、Prometheus 指标、依赖诊断和可选的 Go 性能分析位于专用的内部运维端口，与业务流量分离：

- **API 服务器运维端口**：`9090`（`IDEKUBE_OPS_PORT`、`apiserver.opsPort`）。业务 Ingress 将 `/v1` 路由到 `8080` 端口。启用经过验证的工作节点 Ingress 时，`/v1/workers/connect` 会被路由到 `8443` 端口。Chart 的 NetworkPolicy 将 `:9090` 限制为仅允许捆绑的 Prometheus 和 `networkPolicy.opsFrom` 对等方访问。
- **工作节点 Agent 运维端口**：`9091`（`IDEKUBE_METRICS_LISTEN`、`agent.metricsPort`），与 `:8081` 上的 Sidecar 传输分离，使工作空间 Pod 无法访问指标、探测或对等方状态。

| 端点 | 端口 | 含义 |
|---|---|---|
| `GET /healthz/liveness` | `9090`（API）/ `9091`（Agent） | 纯粹的进程健康检查。绝不检查 PostgreSQL、Valkey、Kubernetes 或 OTel，防止依赖短暂波动触发重启风暴。 |
| `GET /healthz/startup` | `9090` / `9091` | 启动完成前返回 `503`（API 服务器要求设置已加载且迁移已就绪；Agent 要求 Informer 已同步）。 |
| `GET /healthz/readiness` | `9090` / `9091` | 就绪且未排空时返回 `200`。API 服务器会检查 PostgreSQL，但不检查 Valkey，因此缓存故障不会同时让所有副本退出服务。 |
| `GET /healthz/dependencies` | `9090` / `9091` | 仅供运维使用、经 TTL 缓存的外部依赖 JSON 健康状态（PostgreSQL 主库/只读池、Valkey、对象存储、工作节点或控制平面链路），包含 `age_ms` 和有界超时。 |
| `GET /metrics` | `9090` / `9091` | 带 Exemplar 的 OpenMetrics 1.0 文本暴露格式。数据库故障时绝不返回 `503`；提供运行时/HTTP/工作指标以及最近缓存的集群快照，并设置 `idekube_metrics_collector_stale{collector} == 1`。 |
| `GET /internal/v1/telemetry/summary` | `9090` | 面向没有 Prometheus 的 Lite/Netdata 环境的只读 JSON 诊断摘要。 |
| `GET /debug/pprof/*` | `9090` / `9091` | 选择性启用的 Go 性能分析，默认禁用（`apiserver.pprofEnabled: true` 或 `worker.agent.pprofEnabled: true`，设置 `IDEKUBE_PPROF_ENABLED=true`）。 |

业务 API 上的 `GET /v1/system`（`settings:read`）返回版本和副本名称。

## 指标 {#metrics}

每个 API 服务器都在 `:9090/metrics` 上使用 OpenMetrics 1.0 暴露实例级指标（启用追踪时，HTTP 和启动时长直方图会附带 `trace_id` Exemplar）：

| 指标 | 类型 | 标签 | 含义 |
|---|---|---|---|
| `idekube_http_requests_total` | 计数器 | `method`、`route`、`status` | 业务 HTTP 请求。`route` 是已注册的路由模板；404/405 扫描会归入 `route="__unmatched__"`。不包括运维端口流量。 |
| `idekube_http_request_duration_seconds` | 直方图 | `method`、`route` | 业务 HTTP 请求时长（带 Exemplar）。 |
| `idekube_db_pool_acquired`、`..._idle`、`..._total`、`..._max` | 计量器 | `pool` | `pool="primary"` 和 `pool="read"` 的 `pgxpool` 连接数。 |
| `idekube_db_pool_empty_acquire_total`、`..._wait_seconds_total` | 计数器 | `pool` | 连接池饱和度和等待时间。 |
| `idekube_bus_publish_total`、`..._receive_total`、`..._reconnects_total` | 计数器 | `result` | Valkey 发布/订阅和流的健康状态（`ok`、`error`、`dropped`）。 |
| `idekube_admission_rate_limited_total` | 计数器 | `scope`、`reason` | 速率限制拒绝（`scope`：`address` 或 `credential`；`reason`：`rate_limit` 或 `unavailable`）。 |
| `idekube_work_running` | 计量器 | `loop` | 此副本运行的项目：任务（`jobs`）和协调器（`reconcile.workspaces`、`reconcile.volumes`）。 |
| `idekube_work_items_total` | 计数器 | `loop`、`outcome` | 按结果统计已运行项目：`done`、`failed`、`lost`（租约丢失）或 `released`（关闭时交接）。 |
| `idekube_work_duration_seconds` | 直方图 | `loop` | 项目运行时长。 |
| `idekube_panics_total` | 计数器 | `where` | `core/safe` 恢复的 panic。任何增长都表示存在缺陷。 |
| `idekube_worker_agents` | 计量器 | `worker` | 每个[工作节点](workers.md)连接到此副本的 Agent。跨副本求和为 `0` 表示该工作节点离线。 |
| `idekube_link_requests_total`、`..._duration_seconds` | 计数器、直方图 | `direction`、`kind`、`result` | Worker Link 命令和通知（`sent` 或 `served`）。 |
| `idekube_link_queue_depth`、`idekube_link_drops_total` | 计量器、计数器 | | 有界 Worker Link 发送/通知队列的深度和丢弃数。 |
| `idekube_worker_ask_in_flight`、`..._rejected_total` | 计量器、计数器 | `lane` | 控制平面 Worker Link 通道饱和度（`auth`、`sidecar`、`bg`）。 |
| `idekube_workspace_authorizations_total` | 计数器 | `result` | 已应答的网关授权检查（`allowed`、`denied`、`error`）。 |
| `idekube_workspace_startup_phase_duration_seconds` | 直方图 | `worker`、`phase` | 按阶段统计的工作空间启动延迟（`api_admit`、`db_commit`、`queue_wait`、`k8s_apply`、`pod_schedule`、`container_ready`、`xds_acked`），带 Exemplar。 |
| `idekube_workspace_start_queue_depth` | 计量器 | `worker` | 等待协调的工作空间启动数。 |
| `idekube_billing_meter_lag_seconds` | 计量器 | | 最早未记录检查点的计费计量间隔的时长。 |
| `idekube_gc_last_success_timestamp_seconds` | 计量器 | `job` | 每个定期清理任务最近一次成功运行的 Unix 时间戳。 |
| `idekube_idle_reaper_actions_total` | 计数器 | `action`、`reason`、`result` | 空闲工作空间停止/回收操作。 |
| `idekube_cluster_metrics_leader` | 计量器 | `replica` | 持有集群指标租约的单个 API 副本上为 `1`，追随者上为 `0`。 |
| `idekube_metrics_collector_stale` | 计量器 | `collector` | 因数据库无法访问而由收集器提供缓存快照时为 `1`。 |
| `idekube_observability_collector_duration_seconds` | 直方图 | `collector` | 后台快照收集时长。 |
| `idekube_observability_active_series_estimated` | 计量器 | | 进程导出的估计活跃序列数。 |
| `idekube_observability_cardinality_dropped_total` | 计数器 | `metric`、`reason` | 因运行时基数上限而归入 `__other__` 的序列数。 |
| `idekube_observability_log_rate_limited_total` | 计数器 | `level`、`stream` | 被结构化日志速率限制器抑制的重复日志行数。 |

标准进程（`process_*`）和 Go 运行时（`go_*`）指标也会暴露。

### 仅领导者提供的集群指标 {#leader-only-cluster-metrics}

集群级计量指标（`idekube_objects`、`idekube_node_*`、`idekube_worker_*`、`idekube_storage_bytes`、`idekube_workspaces_by_activity_tier`、`idekube_workspace_idle_memory_bytes`、`idekube_state_drift_objects` 和有界团队指标）由通过兼容 PgBouncer 的 PostgreSQL 租约表（`observability_leases`）选出的**一个** API 副本每 30 秒异步刷新。

- `/metrics` 只读取内存中的原子快照，在抓取期间绝不运行 SQL 查询。
- 只有领导者副本（`idekube_cluster_metrics_leader{replica} == 1`）暴露集群级计量指标；追随者副本发出 `0` 并省略这些指标，避免 N 倍数据库负载以及跨副本 `sum()` 的重复计数。

### 基数治理 {#cardinality-governance}

即使在 10,000 个以上账号和 20,000 个以上存储卷的规模下，四项保障也能让 Prometheus 基数保持有界：

1. **路由规范化**：不匹配的 HTTP 路由（404/405 扫描器）始终归入 `route="__unmatched__"`。
2. **指标注册表**：`observability/registry.yaml` 声明每个 `idekube_*` 指标及其允许的标签键。
3. **运行时 Top-K 上限**：按团队的 Prometheus 计量指标最多保留 50 个最活跃团队，其余所有团队归入 `team="__other__"`，并增加 `idekube_observability_cardinality_dropped_total`。启用可选的按工作空间计量指标（`workspace_metrics`）时，也会强制执行严格的运行时上限。
4. **CI 抓取检查**：`backend/archtest` 在测试中抓取 `/metrics`，拒绝未注册的 `idekube_*` 指标、值为 UUID/IP/邮箱的标签，或超过每个目标 `10,000` 个序列预算的情况。

### Agent {#agents}

Agent 在 `9091` 端口（`agent.metricsPort`，与 `:8081` 上的 Sidecar 传输隔离）应答 `/healthz/liveness`、`/healthz/startup`、`/healthz/readiness`、`/healthz/dependencies`、`/standing` 和 `/metrics`。其 Kubernetes SharedInformer 同步且 Envoy 网关开始服务后，Agent 就会就绪。当没有 Agent 持有控制平面链路时（例如控制平面重启期间），就绪检查不考虑该链路，因此缓存的网关会话可以继续工作，而 `idekube_agent_connected` 会反映链路丢失。

Agent 为 Pod、StatefulSet、PVC（外部卷 Informer 使用 `app.kubernetes.io/managed-by!=idekube`，因此托管 PVC 绝不会被缓存两次）、Node、StorageClass、RuntimeClass 以及本发布自己的 Agent Pod（用于 Rendezvous Sidecar 分片）维护本地 `SharedInformer` 缓存，从而不再定期对 `kube-apiserver` 执行实时 `List()` 轮询。

| 指标 | 类型 | 标签 | 含义 |
|---|---|---|---|
| `idekube_agent_connected` | 计量器 | | 与控制平面的链路连接期间为 `1`。 |
| `idekube_agent_leading` | 计量器 | | 此 Agent 持有工作节点的 Kubernetes 领导者 Lease 期间为 `1`。 |
| `idekube_agent_orphan_claims` | 计量器 | | 最近一次快照发现的孤儿 PVC。 |
| `idekube_agent_sidecar_pushes_total` | 计数器 | `priority`、`result` | 按优先级（`starting`、`steady`）和结果（`ok`、`error`）统计的 Sidecar 配置推送和修订探测。 |
| `idekube_agent_sidecar_queue_depth` | 计量器 | `priority` | 按优先级（`starting`、`steady`）统计的等待推送的工作空间 Sidecar 队列深度。 |
| `idekube_agent_sidecar_shard_peers` | 计量器 | | 参与 Sidecar Rendezvous 哈希环的活跃且支持分片的 Agent 对等方数量（待机/暂停时为 `0`，单推送者/仅领导者模式下为 `1`）。 |
| `idekube_link_requests_total`、`..._duration_seconds` | 计数器、直方图 | `direction`、`kind`、`result` | Agent 侧的 Worker Link RPC 和通知。 |
| `idekube_gateway_checks_total` | 计数器 | `outcome`、`cached` | 网关 `ext_authz` 决策（`allowed`、`denied`、`no_credential`、`not_running`、`unknown_host`、`limited`、`unavailable`）。 |
| `idekube_gateway_xds_pushes_total`、`..._nacks_total` | 计数器 | `type` | Envoy xDS 增量推送和 NACK 计数（`cds`、`rds`、`other`）。 |
| `idekube_gateway_xds_push_duration_seconds` | 直方图 | `type` | Envoy xDS 推送延迟。 |
| `idekube_gateway_xds_snapshot_build_duration_seconds` | 直方图 | | xDS 路由/集群构建时间。 |
| `idekube_gateway_xds_version`、`..._resources` | 计量器 | `type` | 当前 xDS 快照版本和资源数（`cds`、`rds`）。 |

**Envoy 网关统计信息**：Envoy 始终将其完整管理接口严格绑定到 `127.0.0.1:9901`。当 `gateway.metricsPort` 非零时（默认为 `9902`），Envoy 会暴露一个只读监听器，只接受 `GET /stats/prometheus`（所有其他路径或方法均返回 `404`），并通过 NetworkPolicy 限制为仅允许 Prometheus 对等方访问。抓取器会传递 `?filter=^(server\.|http\.gateway\.|cluster\.agent\.)`，并丢弃 `envoy_cluster_name=~"(ws|side)-.+"`，从而收集网关响应码（`http.gateway.downstream_rq_*`）、延迟直方图（`http.gateway.downstream_rq_time`）和 `ext_authz` 统计信息，而不会引入数千个按工作空间划分的集群序列。

### 资源指标 {#resource-metrics}

每个工作节点的领导 Agent 使用最小权限的 `nodes/stats` 和 `nodes/metrics`（`get`）RBAC，从 kubelet `/stats/summary` 采样工作空间 CPU/内存/GPU/网络、已挂载存储卷用量和节点利用率（`agent.usage: false` 会移除这两项权限和采样）。

长度超过 48 个字符的 Prometheus 标签会被缩短并加上稳定的后缀，以区分相似名称。每次抓取中，相同指标和标签的组合只会出现一次。

平台忽略超过五分钟的样本，并将未来时间戳限制为最多提前一分钟。每个工作节点最多保留 5,000 个节点名称和 256 个存储类别，分批上报也受此限制。`GET /v1/usage/nodes` 最多返回 10,000 个节点。用量上报触发的指标快照刷新每五秒最多执行一次。

**指标**页面（`worker:read`）显示集群摘要面板、按节点划分的计量和历史图表（包括来自 `idekube_node_gpu_busy_percent` 或 `DCGM_FI_DEV_GPU_UTIL` 的 GPU 利用率）、资源占用最多的工作空间以及存储卷用量。领导 API 副本为 Prometheus 暴露低基数集群指标：

| 指标 | 标签 | 含义 |
|---|---|---|
| `idekube_objects` | `kind`、`phase` | 按阶段统计 `workspace` 和 `volume` 行的数量。 |
| `idekube_node_cpu_cores`、`idekube_node_memory_bytes` | `worker`、`node` | 当前节点 CPU 和内存用量。 |
| `idekube_node_allocatable_cpu_cores`、`..._memory_bytes` | `worker`、`node` | 节点可分配的 CPU 和内存。 |
| `idekube_node_fs_used_bytes`、`..._capacity_bytes` | `worker`、`node` | 节点根文件系统的已用容量和总容量。 |
| `idekube_node_gpu_count`、`..._gpu_used`、`..._gpu_busy_percent`、`..._gpu_memory_*` | `worker`、`node` | GPU 节点的 GPU 分配、占空比和帧缓冲内存。 |
| `idekube_storage_bytes` | `worker`、`storage_class`、`kind` | 名义存储与物理存储的双重视图：`nominal_requested`、`mounted_requested`、`unmounted_requested`，以及去重后的 `physical_used` 和 `physical_capacity`（防止共享 NFS/RWX 后端上的 N 倍重复计数）。 |
| `idekube_workspaces_by_activity_tier` | `worker`、`tier` | 按融合的多信号活跃度（`interactive_active`、`agent_outbound_active`、`compute_active`、`idle_connected`、`idle_zombie`）对工作空间分组，综合网关流量、cgroup CPU/内存和 Pod 接收/发送流量，使只有出站流量的 AI Agent 也能被看见。 |
| `idekube_workspace_idle_memory_bytes` | `worker` | 空闲/僵尸工作空间占用的可回收内存。 |
| `idekube_state_drift_objects` | `worker`、`kind` | 控制平面与集群之间的漂移计数（`db_running_k8s_missing`、`k8s_running_db_missing`、`orphan_unmounted_pvc`、`usage_open_session_orphan`、`soft_deleted_non_terminal`）。 |
| `idekube_worker_*` | `worker` | 工作节点级聚合的计算、内存和流量计量指标。 |

| `observability.` | 默认值 | |
|---|---|---|
| `prometheus_url` | 当 `prometheus.enabled` 时为捆绑的 Prometheus | **指标**页面为历史图表查询的 Prometheus URL。留空则只显示实时利用率。 |
| `volume_full_percent` | `90` | 当存储卷用量达到此百分比时，通知其创建者（创建者已删除时通知团队所有者）；每次跨过阈值只通知一次，降到阈值以下 5 个百分点时重置。`0` 禁用告警。 |

### 抓取 {#scraping}

所有抓取目标都是 **Headless Service**（`<release>-apiserver-headless:9090` 和 `<release>-agent-headless:9091`/`:9902`），因此每个副本都会被单独发现——绝不通过负载均衡的 ClusterIP Service 抓取。

Pod 带有 `prometheus.io/scrape: "true"`、`prometheus.io/port: "9090"`（API 服务器）或 `"9091"`（Agent），以及 `prometheus.io/path: /metrics`。

#### 捆绑的 Prometheus {#bundled-prometheus}

对于没有现有 Prometheus 的集群，`prometheus.enabled: true` 会部署一个有界单副本 Prometheus，启用 OpenMetrics Exemplar 存储（`--enable-feature=exemplar-storage`），抓取 API 服务器（`:9090`）、本地工作节点 Agent（`:9091`）、Envoy 统计信息（`:9902`）以及可选的外部 PostgreSQL/Valkey 导出器：

```yaml title="values.yaml"
prometheus:
  enabled: true
  retention: 15d
  storage:
    size: 20Gi
  exporters:
    postgresql:
      enabled: true
      targets: ["postgres-exporter.database.svc:9187"]
    valkey:
      enabled: true
      targets: ["valkey-exporter.cache.svc:9121"]
```

使用 `kubectl -n idekube port-forward pod/idekube-prometheus-0 9090` 访问它。

#### Prometheus Operator CRD（Standard 和 Scale） {#prometheus-operator-crds-standard-and-scale}

对于运行 `kube-prometheus-stack` 或 VictoriaMetrics Operator 的集群，在 `networkPolicy.opsFrom` 中授权监控命名空间，并启用选择性加入的 `ServiceMonitor`（或 `PodMonitor`）和 `PrometheusRule` 模板：

```yaml title="values.yaml"
networkPolicy:
  opsFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: monitoring

monitoring:
  serviceMonitor:
    enabled: true
    labels:
      release: kube-prometheus-stack
  prometheusRule:
    enabled: true
    labels:
      release: kube-prometheus-stack
```

`PrometheusRule` 附带涵盖以下内容的记录规则和告警：

- **抓取完整性**：健康且被抓取的 API 服务器或 Agent 目标数低于预期副本数时告警（`sum by (job) (up) < expected`），发现不易察觉的单副本遗漏。
- **元可观测性**：抓取缓慢（`scrape_duration_seconds > 5`）、样本预算超限（`scrape_samples_scraped > 10000`）、集群指标领导者缺失或重复、基数丢弃、日志速率限制、指标收集器过期（`idekube_metrics_collector_stale == 1`），以及 DaemonSet 日志收集器 CPU 消耗（持续 10 分钟 `> 0.5` 核）。
- **状态漂移和计量**：持续的 `idekube_state_drift_objects > 0`、`usage_open_session_orphan > 0` 超过 15 分钟、`idekube_billing_meter_lag_seconds > 900`，以及过期的 GC 任务（`idekube_gc_last_success_timestamp_seconds`）。
- **突发和可用性 SLO**：带最低流量保护的多窗口 API 5xx 快速燃烧（`5m/1h`）和慢速燃烧（`6h/24h`）、工作空间启动阶段 p95/p99 延迟、PostgreSQL 池饱和度（`> 90%`）、Envoy xDS NACK、离线工作节点和已恢复的 panic。

## 日志 {#logs}

API 服务器和 Agent 以 JSON 行格式记录到标准输出，字段包括 `time`、`level`、`logger`、`stream`（`access`、`app`、`audit` 或 `security`）、`message`、`request_id`，以及（追踪活跃时）`trace_id` 和 `span_id`。`apiserver.logLevel` 和 `worker.agent.logLevel` 设置启动时的级别。

为防止依赖故障（例如 Valkey 断开连接）引发日志风暴或收集器 CPU 飙升，`core/logging` 应用按 `(level, msg)` 划分的令牌桶速率限制器，输出一个样本和丢弃计数，并增加 `idekube_observability_log_rate_limited_total`。`audit` 和 `security` 流绝不会被抑制。

运行时日志设置会热重载，无需重启副本：

| `logging.` | 默认值 | |
|---|---|---|
| `level` | 空 | `debug`、`info`、`warn` 或 `error`；留空则保持启动时的级别。临时调试覆盖会在 TTL 到期后自动失效。 |
| `access_log` | `errors` | 哪些业务 API 请求会生成 `access` 日志行：`off`、`errors`（失败和缓慢）或 `all`。不包括运维端口探测和抓取。 |
| `slow_request_ms` | `2000` | 超过此时长的请求会记录为慢请求。 |

请求日志行记录方法、路由模板、不含查询字符串的路径（查询字符串可能带有代码或票据）、状态、时长、客户端地址和慢请求标志。

`filebeat.enabled: true` 以 DaemonSet 部署 Filebeat，并设置明确的 CPU/内存限制（`requests: 50m/64Mi`，`limits: 200m/256Mi`），防止节点级收集器 CPU 失控。输入被清晰地分开：

- `filebeat.controlPlane`（默认启用）：收集发布命名空间中的控制平面日志，`maxBytes: 65536`，将 JSON 行解码到 `idekube.*`，并丢弃嘈杂的健康检查/指标日志行。
- `filebeat.workspaces`（默认禁用）：可选地收集工作空间命名空间日志，`maxBytes: 16384`，`closeInactive: 5m`，不会运行 `decode_json_fields` 解码到 `idekube.*`，因此租户标准输出无法伪造控制平面日志字段。

```yaml title="values.yaml"
filebeat:
  enabled: true
  controlPlane:
    enabled: true
    maxBytes: 65536
  workspaces:
    enabled: false
  output:
    elasticsearch:
      hosts: ["http://elasticsearch:9200"]
```

Filebeat 以 root 身份运行并挂载主机路径，Chart 会创建一个用于 Pod、命名空间和节点元数据的 ClusterRole。

:::note 可选的 Filebeat 许可证
可选的 Filebeat 容器镜像（`docker.elastic.co/beats/filebeat:8.17.0`，默认禁用）由 Elastic 按 **Elastic License v2 / SSPL** 分发，该许可证不是 OSI 批准的开源许可证。启用 `filebeat.enabled: true` 前请审查其条款，或使用 Fluent Bit、Vector、OpenTelemetry Collector 等 Apache-2.0/MIT 日志传送器。
:::

## 追踪 {#traces}

OpenTelemetry OTLP 追踪导出默认禁用（Lite 配置），通过 `apiserver.tracing` 和 `worker.agent.tracing` 启用：

```yaml title="values.yaml"
apiserver:
  tracing:
    enabled: true
    endpoint: otel-collector.monitoring.svc:4317
    protocol: grpc       # grpc or http
    insecure: true       # plaintext inside cluster; false enforces TLS
    sampleRatio: 0.05    # head sampling ratio (0.0–1.0)
```

这些 Chart 值会设置 `IDEKUBE_OTLP_ENDPOINT`、`IDEKUBE_OTLP_PROTOCOL`、`IDEKUBE_OTLP_INSECURE`、`IDEKUBE_OTLP_SAMPLE_RATIO` 和 `IDEKUBE_OTLP_SERVICE_NAME`。

- Span 通过有界、队列已满时丢弃的批处理器异步导出，因此无法访问的收集器绝不会阻塞 API 请求或协调。
- W3C `traceparent` 上下文会跨 HTTP 请求、数据库/Valkey 操作、后台任务、协调器、Worker Link 帧（`Frame.traceparent`）和 Agent Kubernetes 操作传播。
- 错误和慢 Span 带有尾部采样属性，采样的 `trace_id` 值会作为 Prometheus Exemplar 附加到延迟直方图，以便直接从指标跳转到追踪。

## 委托主体和多租户隐私 {#delegated-subjects-and-multi-tenant-privacy}

当上游门户或 LMS 通过单个服务 API 令牌管理工作空间时，请创建一个启用 `delegated_subject` 的 API 令牌（并用 `client_id` 标识调用集成）。使用该令牌认证的调用可以传递：

- `X-Idekube-Subject`：最终用户标识符（`<= 128` 个安全的可打印 ASCII 字符）。
- `X-Idekube-Group`：可选的课程或项目 slug（`<= 64` 个 slug 字符）。

安全和基数规则：

- **失败时默认拒绝的授权**：对于未明确授予 `delegated_subject` 的任何会话或 API 令牌，`X-Idekube-Subject` 和 `X-Idekube-Group` 都会被静默忽略。
- **无 Prometheus 基数泄漏**：`end_user_subject` 和 `actor_client_id` 会记录在 PostgreSQL（`workspaces`、`workspace_usage_sessions`、`audit_logs`，以及用于准确 DAU/WAU 的 `plugins/analysis`）以及日志/追踪中——它们**绝不会**作为 Prometheus 指标标签发出。
- **对只读副本友好**：写后读粘性按 `(actor, subject)` 分区，因此一个学生的写入不会将另一个学生的 `GET` 请求固定到 PostgreSQL 主节点。
- **三个可见性层级**：
  - **平台 SRE / 运维人员**：访问内部运维端口（`:9090`/`:9091`/`:9902`）、集群指标以及经过脱敏的日志/追踪（绝不包含 Secret、JWT、Cookie 或原始 SQL 参数）。
  - **团队管理员**：通过经过身份认证的 API 访问团队范围的配额、计费、用量和 `GET /v1/teams/{team_id}/audit`，绝不直接查询 Prometheus。
  - **最终用户**：只能看到自己工作空间的启动进度和资源用量。

## 其他集群中的工作节点 {#workers-in-other-clusters}

平台 Chart 收集的范围涵盖其自身集群，包括捆绑的本地工作节点。使用 `idekube-worker` Chart 安装在其他集群中的工作节点会在 `:9091` 暴露 `/metrics`，在 `:9902` 暴露只读 Envoy 统计信息，并支持独立的 `monitoring.serviceMonitor.enabled`、`monitoring.podMonitor.enabled`、可选的捆绑 Prometheus（带 `remoteWrite`）和有界 Filebeat：

```yaml title="worker values.yaml"
monitoring:
  serviceMonitor:
    enabled: true
    labels: {release: kube-prometheus-stack}

prometheus:
  enabled: false
  externalLabels: {worker: gpu-a}
  remoteWrite:
    - url: https://prometheus.example.org/api/v1/write

filebeat:
  enabled: false
  fields: {worker: gpu-a}
  output:
    elasticsearch:
      hosts: ["http://elasticsearch.example.org:9200"]
```

启用后，独立工作节点 Prometheus 会抓取其 Agent（`:9091`）、只读 Envoy 统计信息（`:9902`），以及每个节点的 kubelet cAdvisor 指标（使用最小权限的 `nodes/stats` 和 `nodes/metrics`（`get`）RBAC 过滤到工作空间命名空间）。Prometheus 和 Filebeat 都带有明确的 CPU/内存限制，并遵循 `global.imageRegistry`。

## 审计日志 {#audit-log}

下列操作会在 `audit_logs` 表中记录，并与它们描述的更改处于同一个数据库事务中：记录与更改一起提交，否则都不提交。

每条记录存储 `at`、操作者（`actor_id`、`actor_name`、`actor_client_id`、`end_user_subject`）、`team_id`、`action`、`target`、`request_id`、`trace_id`、客户端 `ip` 和一个 `detail` 对象。平台发起的操作（例如停止空闲工作空间）使用操作者名称 `system`。使用 [API 令牌](../using/account.md#api-tokens)执行的操作会在 `detail.token` 中记录令牌的前十二个字符。

| 领域 | 操作 |
|---|---|
| 登录 | `auth.login`、`auth.login_failed`、`auth.mfa_failed`、`auth.device_authorize` |
| 用户 | `user.create`、`user.update`、`user.delete`、`user.password_change`、`user.unblock`、`user.sessions_revoke`，以及账号的 `user.mfa_*`、`user.token_*`、`user.ssh_key_*`、`user.identity_*` 和 `user.variable_*` 更改 |
| 角色 | `role.create`、`role.update`、`role.delete` |
| 团队 | `team.create`、`team.update`、`team.delete`、`team.member_*`、`team.credit` |
| 模板 | `template.create`、`template.update`、`template.delete`、`template.submit`、`template.withdraw`、`template.approve`、`template.reject` |
| 工作空间 | `workspace.create`、`workspace.update`、`workspace.start`、`workspace.stop`、`workspace.delete`、`workspace.forget`、`workspace.require_revision`、`workspace.attach`、`workspace.detach`、`workspace.variable_*` |
| 集群 | `cluster.create`、`cluster.update`、`cluster.start`、`cluster.stop`、`cluster.delete` |
| 存储卷 | `volume.create`、`volume.update`、`volume.recreate`、`volume.delete`、`volume.forget` |
| 工作节点 | `worker.create`、`worker.update`、`worker.delete`、`worker.rotate_token`、`worker.resume`、`worker.drain` |
| 网络 | `network.update`、`network.worker` |
| 通知 | `notification.announce` |
| 设置和插件 | `settings.update`、`plugin.enable`、`plugin.disable` |
| 插件自身 | 以插件命名，例如 `git.connect` 或 `canvas.register` |
| 任务 | `job.create`、`job.run`、`job.retry`、`job.cancel`、`job.schedule` |
| 审计 | `audit.export` |

平台管理员可在**审计日志**页面或通过 `GET /v1/audit`（`audit:read`）读取审计日志，按索引字段（`team_id`、`target`、`end_user_subject`、`action` 前缀、`since`、`until`）或 `q` 过滤。团队管理员通过 `GET /v1/teams/{team_id}/audit` 严格只检查自己团队的记录（强制执行 `team.Authorize`，且绝不会返回没有 `team_id` 的全平台记录）。

超过 `audit.retention_days`（默认 `180`）的记录由每小时运行的 `audit.prune` 任务按有界批次删除。清理前，通过**审计日志**页面上的**导出**或 `GET /v1/audit/export` 导出记录；该接口按从最早到最新的顺序，以 JSON Lines 流式传输匹配的记录，并记录 `audit.export`。
