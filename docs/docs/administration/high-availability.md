---
title: High availability
---

What follows needs the [Helm chart](../getting-started/install.md): a [Docker Compose](../getting-started/install-docker.md) installation runs one API server, one PostgreSQL and one Valkey on one host.

## API server replicas

Set `apiserver.replicas` to 2 or more (or enable `apiserver.autoscaling`). The chart runs the API servers as a StatefulSet with preferred anti-affinity across nodes and, with more than one replica, a PodDisruptionBudget that allows one replica to be unavailable.

Replicas are symmetric. Each one:

- serves the API on `:8080`, internal ops and metrics on `:9090`, and the authorization checks workers' gateways send over their agents' links;
- runs the reconciler, which claims work with leases fenced by a claim count so two replicas never reconcile the same workspace or volume at once;
- keeps an in-memory copy of runtime settings, refreshed on change and every 30 seconds;
- runs [background jobs](../architecture/jobs.md) (default `jobs.concurrency: 12`), including the scheduled ones below. A job runs on one replica at a time under a lease; when that replica dies, another picks it up after 30 seconds.

| Job | Interval | Purpose |
|---|---|---|
| `team.meter` | 60 s | Settle open usage sessions, monotonic traffic meters, and storage hours (high priority; idle storage-only teams settle every 15 m). |
| `access.sweep_idle` | 60 s | Persist activity timestamps and stop idle workspaces. |
| `workspace.give_up_starting` | 60 s | Stop workspaces stuck starting past `workspaces.start_timeout_s` (high priority). |
| `user.collect_deleted` | 30 s | Remove deleted users once everything they owned is gone. |
| `audit.prune` | 1 h | Delete audit records past their retention. |
| `jobs.prune` | 1 h | Delete finished jobs past their retention. |

API serving, reconciliation, and background jobs require no leader election. For Prometheus [observability](observability.md#leader-only-cluster-metrics), one replica holds a PgBouncer-safe PostgreSQL lease row (`observability_leases`) to refresh and expose cluster-wide gauges (`idekube_cluster_metrics_leader == 1`) without duplicating database queries across replicas. `GET /v1/system` reports the version and the name of the replica that answered.

A replica that dies in the middle of reconciling a workspace loses its claim after 60 seconds and another replica repeats the work. See [Desired state and reconciliation](../architecture/reconciliation.md).

The frontend is stateless; scale it with `frontend.replicas` or `frontend.autoscaling`.

## Worker agents

Each worker runs two agents by default (`agent.replicas`), both active: either applies commands, serves the worker's Envoy gateway, and pushes configuration to its Rendezvous-hashed shard of running workspace sidecars. Each agent watches its release's own ready, non-terminating, sharding-capable pods (`idekube.io/sidecar-sharding: "v1"`) in the release namespace; starting pods jump ahead of steady-state probes in a two-tier queue with reserved startup slots (`agent.sidecarPushers`, default `48`). When an agent leaves/shuts down or loses its control-plane link while another peer stays connected, it stops pushing and drops out of readiness so peers immediately take over its `1/M` shard on the Watch event without waiting for leader lease expiry. During rolling upgrades, pre-upgrade pods lacking the sharding annotation are excluded from the hash ring so upgraded agents cover 100% until every replica rolls over. One agent leads via a Kubernetes Lease and alone performs singleton work (orphan cleanup, kubelet usage sampling, network checks, sidecar TLS renewal checks, and self-upgrade). See [Workers](workers.md#agents).

## PostgreSQL and Valkey

The bundled PostgreSQL and Valkey are single instances intended for evaluation and small clusters. For production high availability, disable them and connect managed or replicated external services:

```yaml title="values.yaml"
apiserver:
  replicas: 4
  poolMaxConns: 40

postgresql:
  enabled: false
externalDatabase:
  url: postgresql://idekube:password@postgres-primary.example.org:5432/idekube
  readUrl: postgresql://idekube:password@postgres-replica.example.org:5432/idekube

valkey:
  enabled: false
externalValkey:
  url: valkey://:password@valkey-ha.example.org:6379/0
```

Both URLs are stored in the release Secret (or supplied via `global.existingSecret`).

### Connection pooling, PgBouncer, and read replicas

- **Connection budget**: `apiserver.poolMaxConns` caps each API replica's `pgxpool` size (default `20` in the chart; `40` in `values-scale.yaml`), and the bundled PostgreSQL sets `postgresql.maxConnections: 200`. Keep `apiserver.replicas * apiserver.poolMaxConns` safely below PostgreSQL's `max_connections` (leaving headroom for migration init containers, monitoring exporters, and superuser slots).
- **PgBouncer transaction pooling**: Place PgBouncer in **transaction pooling** mode in front of PostgreSQL when scaling past ~8 API replicas. IDEKube does not rely on session-level advisory locks or `UNLOGGED` tables for coordination (the cluster-metrics leader uses the transactional `observability_leases` table and reconcilers/jobs use fenced row leases), so transaction pooling works cleanly with streaming read replicas.
- **Read replicas**: Set `externalDatabase.readUrl` (`IDEKUBE_DATABASE_READ_URL`) to offload read-heavy queries and exports to a streaming read replica. After a write, read-after-write stickiness routes the caller's reads to the primary briefly, partitioned by `(actor, subject)` so single-service-account LMS traffic continues using the read replica. All destructive, quota, credit, ownership, network-isolation, and gateway-admission decisions always read committed primary state.
- **Timeouts**: Each pooled connection enforces a 30-second `lock_timeout` alongside `statement_timeout` and `idle_in_transaction_session_timeout` defaults (migrations excepted), tunable in the URL (for example `&statement_timeout=120s`).

### PostgreSQL and Valkey tuning at scale

For large deployments (thousands of concurrent workspaces and 10,000+ PVCs):

- **PostgreSQL 16/17**: 8–16 vCPU, 32–64 GiB RAM, 200–500 GiB NVMe (`>= 10,000` IOPS), `max_connections = 500` (or PgBouncer), `shared_buffers = 8–16GiB`, `work_mem = 32–64MB`, `max_wal_size = 8–16GB`, and `autovacuum_vacuum_scale_factor = 0.02` on `workspaces`, `volumes`, `jobs`, and `observability_*`.
- **Valkey HA**: Sentinel or managed HA with 1–2 vCPU, 2 GiB RAM, `maxmemory 1536mb`, `maxmemory-policy volatile-lru`, and NVMe persistence with `no-appendfsync-on-rewrite yes`.

What each store means for availability:

- **PostgreSQL** is the source of truth. Without it the API does not answer and nothing is reconciled. Running workspaces keep running, and requests to them keep being admitted because workers' gateways cache allowed decisions for a minute (and up to 15 minutes while the control plane is unreachable).
- **Valkey** holds refresh tokens, pending sign-ins, rate-limit counters, buffered activity timestamps, and pub/sub notifications between replicas. Losing Valkey signs UI users out once their access token expires and may delay idle stops; no workspace or volume state is lost, and replicas still poll PostgreSQL.

## Large-scale deployments

The chart ships `deploy/helm/idekube-platform/values-scale.yaml`, sized for **10,000 accounts, 2,000 DAU, 5,000 concurrent running workspaces, 2,000 workspace starts in 5 minutes (~6.67 starts/s), and 10,000–20,000 PVCs**:

| Component | Default (`values.yaml`) | Scale preset (`values-scale.yaml`) |
|---|---|---|
| **API Server** | `1` replica, `100m/512Mi` req (`1/1Gi` lim), `poolMaxConns: 20` | `4` replicas (HPA `4–10`), `2–4 vCPU / 2–4 GiB`, `poolMaxConns: 40`, `jobs.concurrency: 16` |
| **PostgreSQL** | Bundled single instance (`maxConnections: 200`) | External HA Primary + Streaming Read Replica (`externalDatabase.readUrl`), `8–16 vCPU / 32–64 GiB`, NVMe |
| **Valkey** | Bundled single instance (`maxmemory 256mb`) | External HA (`1–2 vCPU / 2 GiB`, `maxmemory 1536mb`, `volatile-lru`) |
| **Worker Agent** | `2` replicas, `50m/128Mi` req (`500m/512Mi` lim), `200` QPS / `400` burst, `sidecarPushers: 48` | `3` replicas (`2–4` per worker cluster), `1–2 vCPU / 2–4 GiB`, `kubeQPS: 400`, `kubeBurst: 800`, `sidecarPushers: 96` |
| **Envoy Gateway** | `concurrency: 2`, `100m/128Mi` req (`500m/512Mi` lim), `50,000` conns | `concurrency: 4`, `2–4 vCPU / 2–4 GiB`, `50,000–100,000` conns |
| **Observability** | Lite (`:9090`/`:9091` + `/internal/v1/telemetry/summary`, OTLP off) | Standard/Scale (`ServiceMonitor`, `PrometheusRule`, OTLP tracing enabled, `networkPolicy.opsFrom`) |

Install or upgrade with the scale preset and an external Secret:

```shell
helm upgrade --install idekube deploy/helm/idekube-platform \
  -f deploy/helm/idekube-platform/values-scale.yaml \
  --set global.existingSecret=idekube-prod-secrets \
  --set ingress.host=idekube.example.org \
  --set worker.workspaces.domain=ws.idekube.example.org
```

Operational recommendations at this scale:

- **Distribute across 2–4 worker clusters**: Keep each worker cluster around 1,500–2,500 concurrent workspaces and 5,000–10,000 PVCs so Kubernetes API Priority & Fairness (APF), Envoy route tables, and kubelet stats scraping stay comfortably within budget.
- **Configure `ingress.trustedProxies`**: Set the ingress controller pod/subnet CIDR(s) so campus NAT traffic and rate limits resolve real client IPs without collapsing every student behind one ingress IP.
- **Delegated LMS tokens**: When an LMS creates workspaces through one service token, grant `delegated_subject` on the token and raise `security.credential_requests_per_minute` as needed to accommodate class-start bursts.
