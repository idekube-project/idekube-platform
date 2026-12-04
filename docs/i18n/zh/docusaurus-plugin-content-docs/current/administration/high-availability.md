---
title: 高可用性
---

下文内容需要使用 [Helm chart](../getting-started/install.md)：[Docker Compose](../getting-started/install-docker.md) 安装在一台主机上只运行一个 API 服务器、一个 PostgreSQL 和一个 Valkey。

## API 服务器副本 {#api-server-replicas}

将 `apiserver.replicas` 设置为 2 或更多（或启用 `apiserver.autoscaling`）。Chart 以 StatefulSet 运行 API 服务器，在节点间使用首选反亲和性；副本数大于一时，还会创建一个允许一个副本不可用的 PodDisruptionBudget。

各副本是对称的。每个副本都会：

- 在 `:8080` 提供 API，在 `:9090` 提供内部运维和指标，并处理工作节点网关通过其 Agent 链路发送的授权检查；
- 运行协调器，使用由声明计数提供防护的租约认领工作，确保两个副本绝不会同时协调同一个工作空间或存储卷；
- 在内存中保存一份运行时设置副本，在设置更改时及每 30 秒刷新一次；
- 运行[后台任务](../architecture/jobs.md)（默认 `jobs.concurrency: 12`），包括下列定时任务。一个任务在租约下同时间只在一个副本上运行；该副本停止运行后，另一个副本会在 30 秒后接手。

| 任务 | 间隔 | 用途 |
|---|---|---|
| `team.meter` | 60 秒 | 结算未结束的用量会话、单调递增的流量计量和存储时长（高优先级；仅使用存储的空闲团队每 15 分钟结算一次）。 |
| `access.sweep_idle` | 60 秒 | 持久化活跃时间戳并停止空闲工作空间。 |
| `workspace.give_up_starting` | 60 秒 | 停止启动时间超过 `workspaces.start_timeout_s` 的工作空间（高优先级）。 |
| `user.collect_deleted` | 30 秒 | 已删除用户拥有的所有内容消失后，移除这些用户。 |
| `audit.prune` | 1 小时 | 删除超过保留期限的审计记录。 |
| `jobs.prune` | 1 小时 | 删除超过保留期限的已完成任务。 |

API 服务、协调和后台任务不需要领导者选举。对于 Prometheus [可观测性](observability.md#leader-only-cluster-metrics)，一个副本持有兼容 PgBouncer 的 PostgreSQL 租约行（`observability_leases`），负责刷新并暴露集群级计量指标（`idekube_cluster_metrics_leader == 1`），避免在各副本上重复执行数据库查询。`GET /v1/system` 会报告版本和应答副本的名称。

在工作空间协调中途停止运行的副本会在 60 秒后失去其声明，另一个副本会重复这项工作。请参阅[期望状态与协调](../architecture/reconciliation.md)。

前端是无状态的；可通过 `frontend.replicas` 或 `frontend.autoscaling` 扩展它。

## 工作节点 Agent {#worker-agents}

每个工作节点默认运行两个 Agent（`agent.replicas`），两者均处于活跃状态：任一个都可以应用命令、为工作节点的 Envoy 网关提供服务，并向通过 Rendezvous 哈希分给它的运行中工作空间 Sidecar 分片推送配置。每个 Agent 都会监视发布命名空间中属于本发布、已就绪、未终止且支持分片的 Pod（`idekube.io/sidecar-sharding: "v1"`）；在具有预留启动槽位的两级队列中，正在启动的 Pod 会排在稳态探测之前（`agent.sidecarPushers`，默认 `48`）。当 Agent 离开或关闭，或失去控制平面链路而另一个对等 Agent 仍保持连接时，它会停止推送并退出就绪状态，使对等 Agent 能在 Watch 事件发生时立即接管其 `1/M` 分片，无需等待领导者租约到期。滚动升级期间，缺少分片注解的升级前 Pod 会被排除在哈希环之外，因此已升级的 Agent 会覆盖 100% 的分片，直到所有副本完成滚动更新。一个 Agent 通过 Kubernetes Lease 成为领导者，并独自执行单例工作（孤儿清理、kubelet 用量采样、网络检查、Sidecar TLS 续期检查和自升级）。请参阅[工作节点](workers.md#agents)。

## PostgreSQL 和 Valkey {#postgresql-and-valkey}

捆绑的 PostgreSQL 和 Valkey 是面向评估和小型集群的单实例。对于生产高可用环境，请禁用它们并连接托管或复制的外部服务：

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

两个 URL 都存储在发布 Secret 中（或通过 `global.existingSecret` 提供）。

### 连接池、PgBouncer 和只读副本 {#connection-pooling-pgbouncer-and-read-replicas}

- **连接预算**：`apiserver.poolMaxConns` 限制每个 API 副本的 `pgxpool` 大小（Chart 中默认为 `20`；`values-scale.yaml` 中为 `40`），捆绑的 PostgreSQL 设置 `postgresql.maxConnections: 200`。请让 `apiserver.replicas * apiserver.poolMaxConns` 安全地低于 PostgreSQL 的 `max_connections`（为迁移初始化容器、监控导出器和超级用户槽位留出余量）。
- **PgBouncer 事务池**：扩展到约 8 个以上 API 副本时，在 PostgreSQL 前放置处于**事务池**模式的 PgBouncer。IDEKube 不依赖会话级咨询锁或 `UNLOGGED` 表进行协调（集群指标领导者使用事务性的 `observability_leases` 表，协调器和任务使用带隔离的行租约），因此事务池可以与流式只读副本顺畅配合。
- **只读副本**：设置 `externalDatabase.readUrl`（`IDEKUBE_DATABASE_READ_URL`），将读取密集型查询和导出卸载到流式只读副本。写入后，写后读粘性会在短时间内将调用者的读取路由到主库，并按 `(actor, subject)` 分区，因此使用单个服务账号的 LMS 流量可以继续使用只读副本。所有破坏性、配额、额度、所有权、网络隔离和网关准入决策始终读取主库已提交的状态。
- **超时**：每个池化连接都会强制执行 30 秒的 `lock_timeout`，同时采用 `statement_timeout` 和 `idle_in_transaction_session_timeout` 默认值（迁移除外），可在 URL 中调整（例如 `&statement_timeout=120s`）。

### 大规模 PostgreSQL 和 Valkey 调优 {#postgresql-and-valkey-tuning-at-scale}

对于大型部署（数千个并发工作空间和 10,000 个以上 PVC）：

- **PostgreSQL 16/17**：8–16 vCPU、32–64 GiB RAM、200–500 GiB NVMe（`>= 10,000` IOPS）、`max_connections = 500`（或 PgBouncer）、`shared_buffers = 8–16GiB`、`work_mem = 32–64MB`、`max_wal_size = 8–16GB`，并在 `workspaces`、`volumes`、`jobs` 和 `observability_*` 上设置 `autovacuum_vacuum_scale_factor = 0.02`。
- **Valkey 高可用**：Sentinel 或托管高可用，1–2 vCPU、2 GiB RAM、`maxmemory 1536mb`、`maxmemory-policy volatile-lru`，以及采用 `no-appendfsync-on-rewrite yes` 的 NVMe 持久化。

各存储对可用性的意义：

- **PostgreSQL** 是事实来源。没有它，API 不会应答，也不会协调任何内容。运行中的工作空间会继续运行，对它们的请求仍会被准入，因为工作节点网关会将允许决策缓存一分钟（控制平面无法访问时最长缓存 15 分钟）。
- **Valkey** 保存刷新令牌、待完成的登录、速率限制计数器、缓冲的活跃时间戳以及副本间的发布/订阅通知。失去 Valkey 后，UI 用户会在访问令牌到期时退出登录，空闲停止可能延迟；不会丢失工作空间或存储卷状态，副本仍会轮询 PostgreSQL。

## 大规模部署 {#large-scale-deployments}

Chart 附带 `deploy/helm/idekube-platform/values-scale.yaml`，其规模为 **10,000 个账号、2,000 DAU、5,000 个并发运行的工作空间、5 分钟内启动 2,000 个工作空间（约 6.67 次启动/秒），以及 10,000–20,000 个 PVC**：

| 组件 | 默认（`values.yaml`） | 规模预设（`values-scale.yaml`） |
|---|---|---|
| **API 服务器** | `1` 个副本，请求 `100m/512Mi`（上限 `1/1Gi`），`poolMaxConns: 20` | `4` 个副本（HPA `4–10`），`2–4 vCPU / 2–4 GiB`，`poolMaxConns: 40`，`jobs.concurrency: 16` |
| **PostgreSQL** | 捆绑的单实例（`maxConnections: 200`） | 外部高可用主库 + 流式只读副本（`externalDatabase.readUrl`），`8–16 vCPU / 32–64 GiB`，NVMe |
| **Valkey** | 捆绑的单实例（`maxmemory 256mb`） | 外部高可用（`1–2 vCPU / 2 GiB`，`maxmemory 1536mb`，`volatile-lru`） |
| **工作节点 Agent** | `2` 个副本，请求 `50m/128Mi`（上限 `500m/512Mi`），`200` QPS / `400` 突发，`sidecarPushers: 48` | `3` 个副本（每个工作节点集群 `2–4` 个），`1–2 vCPU / 2–4 GiB`，`kubeQPS: 400`，`kubeBurst: 800`，`sidecarPushers: 96` |
| **Envoy 网关** | `concurrency: 2`，请求 `100m/128Mi`（上限 `500m/512Mi`），`50,000` 个连接 | `concurrency: 4`，`2–4 vCPU / 2–4 GiB`，`50,000–100,000` 个连接 |
| **可观测性** | Lite（`:9090`/`:9091` + `/internal/v1/telemetry/summary`，OTLP 关闭） | Standard/Scale（`ServiceMonitor`、`PrometheusRule`、启用 OTLP 追踪、`networkPolicy.opsFrom`） |

使用规模预设和外部 Secret 安装或升级：

```shell
helm upgrade --install idekube deploy/helm/idekube-platform \
  -f deploy/helm/idekube-platform/values-scale.yaml \
  --set global.existingSecret=idekube-prod-secrets \
  --set ingress.host=idekube.example.org \
  --set worker.workspaces.domain=ws.idekube.example.org
```

此规模下的运维建议：

- **分布在 2–4 个工作节点集群中**：将每个工作节点集群保持在约 1,500–2,500 个并发工作空间和 5,000–10,000 个 PVC，使 Kubernetes API Priority & Fairness（APF）、Envoy 路由表和 kubelet 统计信息抓取都能从容地保持在预算内。
- **配置 `ingress.trustedProxies`**：设置入口控制器 Pod/子网的 CIDR，使校园 NAT 流量和速率限制能够解析真实客户端 IP，避免所有学生都收敛到一个入口 IP 之后。
- **委托 LMS 令牌**：当 LMS 通过一个服务令牌创建工作空间时，为该令牌授予 `delegated_subject`，并根据需要提高 `security.credential_requests_per_minute`，以应对课程开始时的突发流量。
