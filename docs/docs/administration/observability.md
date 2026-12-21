---
title: Observability
---

IDEKube separates observation from business traffic physically and logically so monitoring never degrades workspace or API operations.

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

## Five pillars

Each signal has a dedicated role, cardinality boundary, and retention contract:

| Pillar | Purpose | Cardinality contract | Sampling and retention |
|---|---|---|---|
| **1. Metrics** | SLOs, capacity headroom, drift detection, and fast alerting. | Strictly low-cardinality (`<= 10,000` series per target). No UUIDs, IPs, emails, or raw paths. | Never sampled; scrape every 15–30 s. |
| **2. Logs** | Error context and per-request or per-reconcile troubleshooting. | Payload may include `request_id`, `trace_id`, and resource IDs; index tags stay low-cardinality (`stream`, `level`). | Errors, warnings, audit, and security logs are never dropped arbitrarily; burst floods are per-key rate-limited. Debug overrides expire automatically by TTL. |
| **3. Traces** | Cross-service latency breakdown from HTTP through DB, jobs, reconcilers, Worker Link, and agent Kubernetes calls. | Allowlisted span attributes only; never secrets, tokens, cookies, or request bodies. | Configurable head sampling (`IDEKUBE_OTLP_SAMPLE_RATIO`); error and slow spans carry tail-sampling attributes. Drop-on-full non-blocking export. |
| **4. Audit** | Immutable compliance and lifecycle history per team, actor, and delegated end user. | Stored in PostgreSQL `audit_logs` with structured indexes (`team_id`, `target`, `end_user_subject`). | 100% transactional and unsampled; exported as JSONL before pruning. |
| **5. Meters and usage** | Compute, storage, and traffic [billing](billing.md). | Per-workspace `workspace_usage_sessions` and monotonic `meter.v1` traffic checkpoints, decoupled from diagnostic observability tables. | 100% unsampled; checkpointed atomically with lag and orphan-session drift alerts. |

## Deployment profiles

One binary and chart support three observability footprints:

| Profile | Environment | Components | Notes |
|---|---|---|---|
| **Lite** | Small or campus single cluster without Prometheus/Loki/Tempo (for example Netdata-only clusters). | `:9090/metrics` and `:9091/metrics` + `:9090/internal/v1/telemetry/summary` + stdout JSONL. OTLP disabled by default. | Zero extra storage stack. `GET /internal/v1/telemetry/summary` on `:9090` returns one read-only JSON snapshot of cluster utilization, activity tiers, drift counts, and queue depths. |
| **Standard** | Production cluster (10–100 nodes, hundreds to thousands of workspaces). | `monitoring.serviceMonitor.enabled: true` and `monitoring.prometheusRule.enabled: true` with Prometheus Operator, Grafana, Loki/Fluent Bit, and OTel Collector (tail sampling) + Tempo. | Full metrics, logs, traces, Exemplars, and multi-window burn-rate alerts. |
| **Scale** | Multi-worker clusters or commercial/large campus deployments (`values-scale.yaml`). | VictoriaMetrics or Thanos for long-term metrics, ClickHouse for logs/audit/billing analytics, OTel Collector, and optional continuous profiling. | See [High availability](high-availability.md#large-scale-deployments). |

## Health

Health probes, Prometheus metrics, dependency diagnostics, and optional Go profiling live on dedicated internal ops ports separated from business traffic:

- **API server ops port**: `9090` (`IDEKUBE_OPS_PORT`, `apiserver.opsPort`). The business Ingress routes `/v1` to port `8080` and the verified worker-link Ingress routes `/v1/workers/connect` to port `8443` when enabled. The chart’s NetworkPolicy separates the business ports from the ops plane by restricting `:9090` to bundled Prometheus and `networkPolicy.opsFrom` peers.
- **Worker agent ops port**: `9091` (`IDEKUBE_METRICS_LISTEN`, `agent.metricsPort`), separated from sidecar transfers on `:8081` so workspace pods cannot reach metrics, probes, or peer standing.

| Endpoint | Port | Meaning |
|---|---|---|
| `GET /healthz/liveness` | `9090` (API) / `9091` (agent) | Pure process health. Never checks PostgreSQL, Valkey, Kubernetes, or OTel, preventing dependency blips from triggering restart storms. |
| `GET /healthz/startup` | `9090` / `9091` | Returns `503` until startup completes (settings loaded and migrations ready on the API server; informers synced on the agent). |
| `GET /healthz/readiness` | `9090` / `9091` | Returns `200` when ready and not draining. The API server checks PostgreSQL and leaves Valkey out so a cache outage does not take every replica out of service at once. |
| `GET /healthz/dependencies` | `9090` / `9091` | Ops-only TTL-cached JSON health of external dependencies (PostgreSQL primary/read pools, Valkey, object storage, workers or control-plane link) with `age_ms` and a bounded timeout. |
| `GET /metrics` | `9090` / `9091` | OpenMetrics 1.0 text exposition with Exemplars. Never returns `503` on a database outage; serves runtime/HTTP/work metrics plus the last cached cluster snapshot with `idekube_metrics_collector_stale{collector} == 1`. |
| `GET /internal/v1/telemetry/summary` | `9090` | Read-only JSON diagnostic summary for Lite/Netdata environments without Prometheus. |
| `GET /debug/pprof/*` | `9090` / `9091` | Opt-in Go profiling profiles, disabled by default (`apiserver.pprofEnabled: true` or `worker.agent.pprofEnabled: true`, setting `IDEKUBE_PPROF_ENABLED=true`). |

`GET /v1/system` (`settings:read`) returns the version and the replica name on the business API.

## Metrics

Each API server exposes instance-level metrics on `:9090/metrics` using OpenMetrics 1.0 (with `trace_id` Exemplars attached to HTTP and startup duration histograms when tracing is enabled):

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `idekube_http_requests_total` | counter | `method`, `route`, `status` | Business HTTP requests. `route` is the registered route template; 404/405 scans fold to `route="__unmatched__"`. Ops port traffic is excluded. |
| `idekube_http_request_duration_seconds` | histogram | `method`, `route` | Business HTTP request duration (with Exemplars). |
| `idekube_db_pool_acquired`, `..._idle`, `..._total`, `..._max` | gauge | `pool` | `pgxpool` connection counts for `pool="primary"` and `pool="read"`. |
| `idekube_db_pool_empty_acquire_total`, `..._wait_seconds_total` | counter | `pool` | Pool saturation and wait time. |
| `idekube_bus_publish_total`, `..._receive_total`, `..._reconnects_total` | counter | `result` | Valkey pub/sub and stream health (`ok`, `error`, `dropped`). |
| `idekube_admission_rate_limited_total` | counter | `scope`, `reason` | Rate-limit rejections (`scope`: `address` or `credential`; `reason`: `rate_limit` or `unavailable`). |
| `idekube_work_running` | gauge | `loop` | Items this replica runs: jobs (`jobs`) and reconcilers (`reconcile.workspaces`, `reconcile.volumes`). |
| `idekube_work_items_total` | counter | `loop`, `outcome` | Items run by outcome: `done`, `failed`, `lost` (lease lost), or `released` (shutdown handoff). |
| `idekube_work_duration_seconds` | histogram | `loop` | How long items ran. |
| `idekube_panics_total` | counter | `where` | Panics recovered by `core/safe`. Any increase indicates a bug. |
| `idekube_worker_agents` | gauge | `worker` | Agents of each [worker](workers.md) linked to this replica. Summed across replicas, `0` means the worker is offline. |
| `idekube_link_requests_total`, `..._duration_seconds` | counter, histogram | `direction`, `kind`, `result` | Worker Link commands and notices (`sent` or `served`). |
| `idekube_link_queue_depth`, `idekube_link_drops_total` | gauge, counter | | Bounded Worker Link send/notice queue depth and drops. |
| `idekube_worker_ask_in_flight`, `..._rejected_total` | gauge, counter | `lane` | Control-plane Worker Link lane saturation (`auth`, `sidecar`, `bg`). |
| `idekube_workspace_authorizations_total` | counter | `result` | Gateway authorization checks answered (`allowed`, `denied`, `error`). |
| `idekube_workspace_startup_phase_duration_seconds` | histogram | `worker`, `phase` | Per-phase workspace startup latency (`api_admit`, `db_commit`, `queue_wait`, `k8s_apply`, `pod_schedule`, `container_ready`, `xds_acked`) with Exemplars. |
| `idekube_workspace_start_queue_depth` | gauge | `worker` | Pending workspace starts awaiting reconciliation. |
| `idekube_billing_meter_lag_seconds` | gauge | | Age of the oldest uncheckpointed billing metering interval. |
| `idekube_gc_last_success_timestamp_seconds` | gauge | `job` | Unix timestamp of the last successful run of each periodic cleanup job. |
| `idekube_idle_reaper_actions_total` | counter | `action`, `reason`, `result` | Idle workspace stop/reap actions. |
| `idekube_cluster_metrics_leader` | gauge | `replica` | `1` on the single API replica holding the cluster-metrics lease, `0` on followers. |
| `idekube_metrics_collector_stale` | gauge | `collector` | `1` when a collector is serving a cached snapshot because the database was unreachable. |
| `idekube_observability_collector_duration_seconds` | histogram | `collector` | Background snapshot collection duration. |
| `idekube_observability_active_series_estimated` | gauge | | Estimated active series count exported by the process. |
| `idekube_observability_cardinality_dropped_total` | counter | `metric`, `reason` | Series folded into `__other__` by runtime cardinality caps. |
| `idekube_observability_log_rate_limited_total` | counter | `level`, `stream` | Duplicate log lines suppressed by the structured log rate limiter. |

The standard process (`process_*`) and Go runtime (`go_*`) metrics are exposed as well.

### Leader-only cluster metrics

Cluster-wide gauges (`idekube_objects`, `idekube_node_*`, `idekube_worker_*`, `idekube_storage_bytes`, `idekube_workspaces_by_activity_tier`, `idekube_workspace_idle_memory_bytes`, `idekube_state_drift_objects`, and bounded team gauges) are refreshed asynchronously every 30 seconds by **one** API replica elected via a PgBouncer-safe PostgreSQL lease table (`observability_leases`).

- `/metrics` reads purely from an in-memory atomic snapshot and never runs SQL queries during a scrape.
- Only the leader replica (`idekube_cluster_metrics_leader{replica} == 1`) exposes cluster-wide gauges; follower replicas emit `0` and omit them, avoiding N× database load and `sum()` double-counting across replicas.

### Cardinality governance

Four safeguards keep Prometheus cardinality bounded even at 10,000+ accounts and 20,000+ volumes:

1. **Route normalization**: Unmatched HTTP routes (404/405 scanners) always collapse to `route="__unmatched__"`.
2. **Metric registry**: `observability/registry.yaml` declares every `idekube_*` metric and its allowed label keys.
3. **Runtime Top-K caps**: Per-team Prometheus gauges cap at the Top-50 active teams and fold all remaining teams into `team="__other__"`, incrementing `idekube_observability_cardinality_dropped_total`. Enabling optional per-workspace gauges (`workspace_metrics`) enforces a hard runtime cap as well.
4. **CI scrape gate**: `backend/archtest` scrapes `/metrics` in tests and rejects unregistered `idekube_*` metrics, UUID/IP/email label values, or series counts above the `10,000` per-target budget.

### Agents

An agent answers `/healthz/liveness`, `/healthz/startup`, `/healthz/readiness`, `/healthz/dependencies`, `/standing`, and `/metrics` on port `9091` (`agent.metricsPort`, isolated from sidecar transfers on `:8081`). It becomes ready once its Kubernetes SharedInformers sync and its Envoy gateway is serving. Readiness leaves the control-plane link out when no agent holds one (for example during a control-plane restart), so cached gateway sessions keep working while `idekube_agent_connected` reflects link loss.

Agents maintain local `SharedInformer` caches for Pods, StatefulSets, PVCs (with `app.kubernetes.io/managed-by!=idekube` on the external-volume informer so managed PVCs are never cached twice), Nodes, StorageClasses, RuntimeClasses, and the release's own agent Pods (for Rendezvous sidecar sharding), eliminating periodic live `List()` polling against `kube-apiserver`.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `idekube_agent_connected` | gauge | | `1` while the link to the control plane is up. |
| `idekube_agent_leading` | gauge | | `1` while this agent holds the worker's Kubernetes leader Lease. |
| `idekube_agent_orphan_claims` | gauge | | Orphan PVCs found by the last snapshot. |
| `idekube_agent_sidecar_pushes_total` | counter | `priority`, `result` | Sidecar configuration pushes and revision probes by priority (`starting`, `steady`) and result (`ok`, `error`). |
| `idekube_agent_sidecar_queue_depth` | gauge | `priority` | Pending workspace sidecars queued for push by priority (`starting`, `steady`). |
| `idekube_agent_sidecar_shard_peers` | gauge | | Active sharding-capable agent peers participating in the sidecar Rendezvous hash ring (`0` when standby/paused, `1` when single-pusher/leader-only). |
| `idekube_link_requests_total`, `..._duration_seconds` | counter, histogram | `direction`, `kind`, `result` | Agent-side Worker Link RPCs and notices. |
| `idekube_gateway_checks_total` | counter | `outcome`, `cached` | Gateway `ext_authz` decisions (`allowed`, `denied`, `no_credential`, `not_running`, `unknown_host`, `limited`, `unavailable`). |
| `idekube_gateway_xds_pushes_total`, `..._nacks_total` | counter | `type` | Envoy xDS delta push and NACK counts (`cds`, `rds`, `other`). |
| `idekube_gateway_xds_push_duration_seconds` | histogram | `type` | Envoy xDS push latency. |
| `idekube_gateway_xds_snapshot_build_duration_seconds` | histogram | | xDS route/cluster build time. |
| `idekube_gateway_xds_version`, `..._resources` | gauge | `type` | Current xDS snapshot version and resource counts (`cds`, `rds`). |

**Envoy gateway stats**: Envoy keeps its full admin interface strictly bound to `127.0.0.1:9901`. When `gateway.metricsPort` is non-zero (`9902` by default), Envoy exposes a read-only listener that accepts `GET /stats/prometheus` only (returning `404` for all other paths or methods) and is restricted by NetworkPolicy to Prometheus peers. Scrapers pass `?filter=^(server\.|http\.gateway\.|cluster\.agent\.)` and drop `envoy_cluster_name=~"(ws|side)-.+"` so gateway response codes (`http.gateway.downstream_rq_*`), latency histograms (`http.gateway.downstream_rq_time`), and `ext_authz` stats are collected without importing thousands of per-workspace cluster series.

### Resource metrics

Each worker's leading agent samples workspace CPU/memory/GPU/network, mounted volume usage, and node utilization from kubelet `/stats/summary` using least-privilege `nodes/stats` and `nodes/metrics` (`get`) RBAC (`agent.usage: false` removes both permissions and sampling).

Prometheus labels longer than 48 characters are shortened with a stable suffix to distinguish similar names. A scrape emits each combination of metric and labels once.

The platform ignores samples older than five minutes and limits future timestamps to one minute ahead. It retains up to 5,000 node names and 256 storage classes per worker, including partial reports. `GET /v1/usage/nodes` returns up to 10,000 nodes. Usage reports trigger at most one metrics snapshot refresh every five seconds.

The **Metrics** page (`worker:read`) shows cluster summary panels, per-node gauges and history charts (including GPU utilization from `idekube_node_gpu_busy_percent` or `DCGM_FI_DEV_GPU_UTIL`), the busiest workspaces, and volume usage. The leader API replica exposes low-cardinality cluster metrics for Prometheus:

| Metric | Labels | Meaning |
|---|---|---|
| `idekube_objects` | `kind`, `phase` | Counts of `workspace` and `volume` rows by phase. |
| `idekube_node_cpu_cores`, `idekube_node_memory_bytes` | `worker`, `node` | Current node CPU and memory usage. |
| `idekube_node_allocatable_cpu_cores`, `..._memory_bytes` | `worker`, `node` | Allocatable node CPU and memory. |
| `idekube_node_fs_used_bytes`, `..._capacity_bytes` | `worker`, `node` | Node root filesystem used and capacity. |
| `idekube_node_gpu_count`, `..._gpu_used`, `..._gpu_busy_percent`, `..._gpu_memory_*` | `worker`, `node` | GPU allocation, duty cycle, and framebuffer memory on GPU nodes. |
| `idekube_storage_bytes` | `worker`, `storage_class`, `kind` | Dual nominal vs physical storage view: `nominal_requested`, `mounted_requested`, `unmounted_requested`, plus deduplicated `physical_used` and `physical_capacity` (preventing N× over-counting on shared NFS/RWX backends). |
| `idekube_workspaces_by_activity_tier` | `worker`, `tier` | Workspaces grouped by fused multi-signal activity (`interactive_active`, `agent_outbound_active`, `compute_active`, `idle_connected`, `idle_zombie`), combining gateway traffic, cgroup CPU/memory, and pod rx/tx so outbound-only AI agents are visible. |
| `idekube_workspace_idle_memory_bytes` | `worker` | Reclaimable memory held by idle/zombie workspaces. |
| `idekube_state_drift_objects` | `worker`, `kind` | Control-plane vs cluster drift counts (`db_running_k8s_missing`, `k8s_running_db_missing`, `orphan_unmounted_pvc`, `usage_open_session_orphan`, `soft_deleted_non_terminal`). |
| `idekube_worker_*` | `worker` | Worker-level aggregated compute, memory, and traffic gauges. |

| `observability.` | Default | |
|---|---|---|
| `prometheus_url` | the bundled one, when `prometheus.enabled` | Prometheus URL queried by the **Metrics** page for historical charts. Empty shows live utilization only. |
| `volume_full_percent` | `90` | Notify a volume's creator (or team owners once the creator is gone) when usage reaches this percentage; once per threshold crossing, resetting 5 points below. `0` disables alerts. |

### Scraping

All scraping targets **Headless Services** (`<release>-apiserver-headless:9090` and `<release>-agent-headless:9091`/`:9902`) so every replica is discovered individually—never scrape through a load-balanced ClusterIP Service.

The pods carry `prometheus.io/scrape: "true"`, `prometheus.io/port: "9090"` (API server) or `"9091"` (agent), and `prometheus.io/path: /metrics`.

#### Bundled Prometheus

For clusters without an existing Prometheus, `prometheus.enabled: true` deploys a bounded single-replica Prometheus with OpenMetrics Exemplar storage (`--enable-feature=exemplar-storage`) scraping API servers (`:9090`), local worker agents (`:9091`), Envoy stats (`:9902`), and optional external PostgreSQL/Valkey exporters:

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

Reach it with `kubectl -n idekube port-forward pod/idekube-prometheus-0 9090`.

#### Prometheus Operator CRDs (Standard and Scale)

For clusters running `kube-prometheus-stack` or VictoriaMetrics Operator, authorize the monitoring namespace in `networkPolicy.opsFrom` and enable the opt-in `ServiceMonitor` (or `PodMonitor`) and `PrometheusRule` templates:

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

The `PrometheusRule` ships recording rules and alerts covering:

- **Scrape completeness**: alerts if healthy scraped API server or agent targets drop below expected replicas (`sum by (job) (up) < expected`), catching silent single-replica misses.
- **Meta-observability**: slow scrapes (`scrape_duration_seconds > 5`), sample budget overruns (`scrape_samples_scraped > 10000`), missing or duplicate cluster-metrics leaders, cardinality drops, log rate limiting, stale metric collectors (`idekube_metrics_collector_stale == 1`), and DaemonSet log collector CPU burn (`> 0.5` cores sustained for 10m).
- **State drift and metering**: persistent `idekube_state_drift_objects > 0`, `usage_open_session_orphan > 0` past 15m, `idekube_billing_meter_lag_seconds > 900`, and stale GC jobs (`idekube_gc_last_success_timestamp_seconds`).
- **Burst and availability SLOs**: multi-window API 5xx fast burn (`5m/1h`) and slow burn (`6h/24h`) with minimum-traffic guards, workspace startup phase p95/p99 latency, PostgreSQL pool saturation (`> 90%`), Envoy xDS NACKs, offline workers, and recovered panics.

## Logs

The API server and agent log JSON lines to standard output with `time`, `level`, `logger`, `stream` (`access`, `app`, `audit`, or `security`), `message`, `request_id`, and (when tracing is active) `trace_id` and `span_id`. `apiserver.logLevel` and `worker.agent.logLevel` set the startup level.

To prevent dependency outages (such as Valkey disconnects) from causing log storms or collector CPU spikes, `core/logging` applies a per-`(level, msg)` token-bucket rate limiter that emits a sample plus a dropped count and increments `idekube_observability_log_rate_limited_total`. `audit` and `security` streams are never suppressed.

Runtime log settings hot-reload without restarting replicas:

| `logging.` | Default | |
|---|---|---|
| `level` | empty | `debug`, `info`, `warn`, or `error`; empty keeps the startup level. Temporary debug overrides expire automatically by TTL. |
| `access_log` | `errors` | Which business API requests emit an `access` log line: `off`, `errors` (failed and slow), or `all`. Ops port probes and scrapes are excluded. |
| `slow_request_ms` | `2000` | Requests taking longer are logged as slow. |

A request line records the method, route template, path without query string (which may carry codes or tickets), status, duration, client address, and slow flag.

`filebeat.enabled: true` deploys Filebeat as a DaemonSet with explicit CPU/memory limits (`requests: 50m/64Mi`, `limits: 200m/256Mi`) to prevent node-level collector CPU runaway. Inputs are split cleanly:

- `filebeat.controlPlane` (enabled by default): collects release-namespace control-plane logs with `maxBytes: 65536`, decodes JSON lines into `idekube.*`, and drops noisy health-check/metrics lines.
- `filebeat.workspaces` (disabled by default): optionally collects workspace namespace logs with `maxBytes: 16384` and `closeInactive: 5m`, without running `decode_json_fields` into `idekube.*` so tenant stdout cannot spoof control-plane log fields.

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

Filebeat runs as root with host paths mounted, and the chart creates a ClusterRole for pod, namespace, and node metadata.

:::note Optional Filebeat license
The optional Filebeat container image (`docker.elastic.co/beats/filebeat:8.17.0`, disabled by default) is distributed by Elastic under the **Elastic License v2 / SSPL**, which is not an OSI-approved open-source license. Review its terms before enabling `filebeat.enabled: true`, or use an Apache-2.0/MIT log shipper such as Fluent Bit, Vector, or OpenTelemetry Collector.
:::

## Traces

OpenTelemetry OTLP trace export is disabled by default (Lite profile) and enabled via `apiserver.tracing` and `worker.agent.tracing`:

```yaml title="values.yaml"
apiserver:
  tracing:
    enabled: true
    endpoint: otel-collector.monitoring.svc:4317
    protocol: grpc       # grpc or http
    insecure: true       # plaintext inside cluster; false enforces TLS
    sampleRatio: 0.05    # head sampling ratio (0.0–1.0)
```

These chart values set `IDEKUBE_OTLP_ENDPOINT`, `IDEKUBE_OTLP_PROTOCOL`, `IDEKUBE_OTLP_INSECURE`, `IDEKUBE_OTLP_SAMPLE_RATIO`, and `IDEKUBE_OTLP_SERVICE_NAME`.

- Spans export asynchronously through a bounded, drop-on-full batch processor so an unreachable collector never blocks API requests or reconciliation.
- W3C `traceparent` context propagates across HTTP requests, database/Valkey operations, background jobs, reconcilers, Worker Link frames (`Frame.traceparent`), and agent Kubernetes operations.
- Error and slow spans carry tail-sampling attributes, and sampled `trace_id` values attach as Prometheus Exemplars on latency histograms for direct metrics-to-traces jumps.

## Delegated subjects and multi-tenant privacy

When an upstream portal or LMS manages workspaces through a single service API token, create an API token with `delegated_subject` enabled (and a `client_id` identifying the calling integration). Calls authenticated with that token may pass:

- `X-Idekube-Subject`: end-user identifier (`<= 128` safe printable ASCII characters).
- `X-Idekube-Group`: optional course or project slug (`<= 64` slug characters).

Security and cardinality rules:

- **Fail-closed authorization**: `X-Idekube-Subject` and `X-Idekube-Group` are silently ignored for every session or API token that does not explicitly grant `delegated_subject`.
- **No Prometheus cardinality leakage**: `end_user_subject` and `actor_client_id` are recorded in PostgreSQL (`workspaces`, `workspace_usage_sessions`, `audit_logs`, and `plugins/analysis` for accurate DAU/WAU) and in logs/traces—they are **never** emitted as Prometheus metric labels.
- **Read-replica friendliness**: Read-after-write stickiness partitions by `(actor, subject)` so writes for one student do not pin another student's `GET` requests to the primary PostgreSQL node.
- **Three visibility tiers**:
  - **Platform SREs / operators**: access internal ops ports (`:9090`/`:9091`/`:9902`), cluster metrics, and redacted logs/traces (never secrets, JWTs, cookies, or raw SQL parameters).
  - **Team administrators**: access team-scoped quotas, billing, usage, and `GET /v1/teams/{team_id}/audit` through authenticated APIs, never direct Prometheus queries.
  - **End users**: see only their own workspace startup progress and resource usage.

## Workers in other clusters

What the platform's chart collects covers its own cluster, including a bundled local worker. A worker in another cluster installed with the `idekube-worker` chart exposes `/metrics` on `:9091` and read-only Envoy stats on `:9902`, and supports standalone `monitoring.serviceMonitor.enabled`, `monitoring.podMonitor.enabled`, optional bundled Prometheus (with `remoteWrite`), and bounded Filebeat:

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

When enabled, the standalone worker Prometheus scrapes its agents (`:9091`), read-only Envoy stats (`:9902`), and each node's kubelet cAdvisor metrics filtered to the workspaces namespace using least-privilege `nodes/stats` and `nodes/metrics` (`get`) RBAC. Both Prometheus and Filebeat ship with explicit CPU/memory limits and honour `global.imageRegistry`.

## Audit log

The actions listed below are recorded in the `audit_logs` table in the same database transaction as the change they describe: the record commits with the change or not at all.

Each record stores `at`, actor (`actor_id`, `actor_name`, `actor_client_id`, `end_user_subject`), `team_id`, `action`, `target`, `request_id`, `trace_id`, client `ip`, and a `detail` object. Platform-initiated actions (such as stopping an idle workspace) use the actor name `system`. Actions made with an [API token](../using/account.md#api-tokens) record the token's first twelve characters in `detail.token`.

| Area | Actions |
|---|---|
| Sign-in | `auth.login`, `auth.login_failed`, `auth.mfa_failed`, `auth.device_authorize` |
| Users | `user.create`, `user.update`, `user.delete`, `user.password_change`, `user.unblock`, `user.sessions_revoke`, and the `user.mfa_*`, `user.token_*`, `user.ssh_key_*`, `user.identity_*` and `user.variable_*` changes of accounts |
| Roles | `role.create`, `role.update`, `role.delete` |
| Teams | `team.create`, `team.update`, `team.delete`, `team.member_*`, `team.credit` |
| Templates | `template.create`, `template.update`, `template.delete`, `template.submit`, `template.withdraw`, `template.approve`, `template.reject` |
| Workspaces | `workspace.create`, `workspace.update`, `workspace.start`, `workspace.stop`, `workspace.delete`, `workspace.forget`, `workspace.require_revision`, `workspace.attach`, `workspace.detach`, `workspace.variable_*` |
| Clusters | `cluster.create`, `cluster.update`, `cluster.start`, `cluster.stop`, `cluster.delete` |
| Volumes | `volume.create`, `volume.update`, `volume.recreate`, `volume.delete`, `volume.forget` |
| Workers | `worker.create`, `worker.update`, `worker.delete`, `worker.rotate_token`, `worker.resume`, `worker.drain` |
| Network | `network.update`, `network.worker` |
| Notifications | `notification.announce` |
| Settings and plugins | `settings.update`, `plugin.enable`, `plugin.disable` |
| Plugins' own | named after them, such as `git.connect` or `canvas.register` |
| Jobs | `job.create`, `job.run`, `job.retry`, `job.cancel`, `job.schedule` |
| Audit | `audit.export` |

Platform administrators read audit logs on the **Audit** page or with `GET /v1/audit` (`audit:read`), filtering by indexed fields (`team_id`, `target`, `end_user_subject`, `action` prefix, `since`, `until`) or `q`. Team administrators inspect strictly their own team's records through `GET /v1/teams/{team_id}/audit` (enforcing `team.Authorize` and never returning platform-wide rows without a `team_id`).

Records older than `audit.retention_days` (default `180`) are deleted in bounded batches by the hourly `audit.prune` job. Export records before pruning via **Export** on the **Audit** page or `GET /v1/audit/export`, which streams matching records oldest first as JSON Lines and records `audit.export`.
