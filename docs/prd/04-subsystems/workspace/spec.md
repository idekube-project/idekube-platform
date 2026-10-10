# 子系统规格：工作空间生命周期（workspace）

| 项目 | 值 |
|---|---|
| 标题 | workspace 子系统规格 |
| 状态 | Draft |
| 版本 | 0.3.1 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-WS-*](../../01-requirements/functional-requirements.md#ws-工作空间生命周期), [state-machines §1-2](../../02-domain/state-machines.md), [invariants INV-WS-*](../../02-domain/invariants.md), [ADR-0006](../../03-architecture/adr/ADR-0006-workspace-reconciliation-model.md), [ADR-0004](../../03-architecture/adr/ADR-0004-stateless-control-plane-and-state-store.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0012](../../03-architecture/adr/ADR-0012-no-anonymous-workspace-access.md) |

## 1. 目的

拥有 Workspace / WorkspaceInstance / WorkspaceClass / EnvVar / PortExposure / IDE 注册，提供工作空间命令 API 与状态订阅（server 侧），并以声明式协调器推进生命周期（controller 侧）。实现 FR-WS-001 ~ FR-WS-022。

> 0.3.0 变更：`name` 不再唯一、以 ID 寻址（OQ-013）；端口可见性仅 `private`/`team`（OQ-010）；Scheduler 同时绑定 Shard（OQ-015）；`inactivityTimeout` 平台默认 2 h（OQ-012）；Cluster `UNREACHABLE` 时 `stop` 的 MS-01 拒绝 / MS-02 排队（OQ-020）；init 失败不阻止 RUNNING（OQ-017 确认）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 工作空间命令（create/start/stop/delete/snapshot/pin/update）与状态查询/订阅 | 配额判定（调用 tenancy.Reserve） |
| `.idekube.yaml` 解析与配置合并（Project 覆盖、Team 默认、Class） | 仓库访问与上下文解析（scm） |
| Workspace Reconciler、Scheduler（Cluster 与 Shard 选择、Shard 绑定）、超时与自动停止、归档/恢复编排、GC | Provider 调用的具体实现（runtime 子系统封装 Agent 流） |
| EnvVar 三级作用域与合并 | 机密加密（crypto 库） |
| PortExposure 与路由发布（向 gateway 子系统提交路由变更） | 流量转发（gateway） |
| Supervisor 协议的**控制面侧语义**（心跳、活动、端口、状态） | Supervisor 进程本身（runtime 子系统交付） |
| WorkspaceClass、IDE 注册管理 API | — |

**宿主进程**：server（API 模块）+ controller（Reconciler/Scheduler/Archiver/GC）。

## 3. 内部组件

```mermaid
flowchart TB
  subgraph server
    WSAPI[Workspace API<br/>命令校验 · 配额预留 · desiredState 写入]
    SUBS[Status Subscription<br/>NOTIFY → SSE/stream]
    CFG[Config Resolver<br/>.idekube.yaml + Project + Team + Class → ResolvedConfig]
    ENV[EnvVar Service]
    PORTS[Port Service]
    CLASS[Class & IDE Registry API]
  end
  subgraph controller
    RECON[Reconciler<br/>per-cluster, 表驱动状态机]
    SCHED[Scheduler<br/>filter → score → bind]
    TIMERS[Deadline & Inactivity Timers]
    ARCH[Archiver / Restorer]
    GC[GC & Purger]
    ROUTEPUB[Route Publisher]
  end
  WSAPI --> CFG
  WSAPI -->|outbox| RECON
  SCHED --> RECON
  TIMERS --> RECON
  RECON -->|runtime.ProviderClient| RT[(runtime 子系统)]
  RECON --> ROUTEPUB -->|outbox| GW[(gateway 子系统)]
```

## 4. 拥有的数据

| 表 | 关键列 | 约束/索引 |
|---|---|---|
| `workspaces` | id, team_id, owner_user_id, name, description, project_id, source jsonb, workspace_class_id, ide_id, phase, phase_deadline, conditions jsonb, desired_state, generation, observed_generation, current_instance_id, volume_id, last_cluster_id, **shard_id**, pinned, last_activity_at, stopped_at, archived_at, deleted_at, purged_at | `name` **无唯一约束**（OQ-013，FR-WS-022）；`INDEX(team_id, phase)`; `INDEX(shard_id) WHERE shard_id IS NOT NULL`; `INDEX(owner_user_id)`; `INDEX(phase, phase_deadline)`; `INDEX(phase, stopped_at)` |
| `workspace_instances` | id, workspace_id, cluster_id, provider_instance_ref, phase, supervisor_endpoint jsonb, ide_url, resolved_config jsonb, resource_spec jsonb, started_at, stopped_at, stop_reason, exit_code | `UNIQUE(workspace_id) WHERE phase NOT IN ('STOPPED','FAILED')` (INV-WS-002) |
| `workspace_classes` | id, name, description, cpu_request, cpu_limit, memory_request, memory_limit, storage_gib, ephemeral_storage_gib, extended_resources jsonb, provider_hints jsonb, status, price_hint | `UNIQUE(name)` |
| `ides` | id, display_name, kind, image, launch_command, readiness_probe jsonb, default_port, enabled, plugin_name | — |
| `env_vars` | id, scope, owner_ref, name, value_enc, secret, repo_pattern | `UNIQUE(scope, owner_ref, name, repo_pattern)` |
| `port_exposures` | id, workspace_id, port, visibility, name, protocol, discovered | `UNIQUE(workspace_id, port)`；`CHECK(visibility IN ('private','team'))`（INV-WS-013） |
| `workspace_events` | id, workspace_id, instance_id, time, type, message | 启动日志/事件时间线（FR-WS-020），保留 30 天 |
| `idempotency_keys` | key, principal_id, request_hash, response jsonb, created_at | TTL 24 h；`response` 不得包含一次性明文（NFR-SEC-010 (4)）：返回明文的 RPC（创建 PAT、Cluster 注册令牌、Shard Gateway 凭据、密码重置链接）只缓存不含明文的资源元数据，重放时返回该元数据，明文丢失须撤销后重建 |

## 5. 核心算法

### 5.1 Reconciler（ADR-0006）

```
reconcile(wsId):
  ws := load(ws, instance, volume, cluster)   // 一次事务读取
  switch (ws.desiredState, ws.phase):
    case (RUNNING, PENDING):          -> 若无 cluster: 交给 Scheduler; 若 volume 缺: CreateVolume; 若 volume READY: CreateInstance → PROVISIONING
    case (RUNNING, PROVISIONING):     -> 等待 Agent 事件; 超时 → FAILED(ProvisioningTimeout) + DeleteInstance
    case (RUNNING, INITIALIZING):     -> 等待 ideReady; 超时 → FAILED(InitTimeout)
    case (RUNNING, RUNNING):          -> 校验路由已发布; 校验 instance 存在 (对账)
    case (RUNNING, STOPPED):          -> 预留配额(START) → PROVISIONING(复用 volume, 必须 lastClusterId)
    case (RUNNING, ARCHIVED):         -> RESTORING: 选 cluster → CreateVolume → RestoreVolume
    case (RUNNING, FAILED):           -> 若用户 start: 清 conditions → PENDING/PROVISIONING
    case (STOPPED, RUNNING|INITIALIZING|PROVISIONING): -> 若 Cluster UNREACHABLE: 不动作（排队的 stop，MS-02，FR-WS-021）; 否则 STOPPING: 撤路由 → StopInstance(grace)
    case (STOPPED, STOPPING):         -> 等待 STOPPED 事件; 超时 2m → DeleteInstance(force) → STOPPED(ForcedStop)
    case (DELETED, *非终态*):          -> 若有 instance: 先 STOPPING 序列; 然后 DELETING → DELETED
    case (*, ARCHIVING/RESTORING):    -> 由 Archiver 子流程驱动, 失败回退
  每次写回: UPDATE workspaces SET phase=?, observed_generation=generation, phase_deadline=? WHERE id=? AND phase=:readPhase AND generation=:readGeneration
```

- 触发：outbox 事件（`workspace.*`、`runtime.instance.observed`、`runtime.volume.observed`）、Agent 事件、`phase_deadline` 扫描（10 s）、周期全量（60 s/Cluster）。
- 幂等：Provider 调用使用 `instanceId`/`volumeId` 作为幂等键；重复调用 Provider 对已存在对象返回 `ALREADY_EXISTS` 视为成功。

### 5.2 Scheduler（FR-RT-004）

```
candidates := clusters WHERE status IN (READY, DEGRADED-with-required-capabilities) AND NOT cordoned
filter: providerType 支持 class (providerHints 命名空间匹配) 
        AND isolation capability >= team.isolationLevel (INV-RT-004)
        AND (team.boundClusterIds 空 OR cluster ∈ boundClusterIds) AND (cluster.boundTeamIds 空 OR team ∈ cluster.boundTeamIds)
        AND labels ⊇ team.clusterSelector ∪ request.clusterSelector
        AND snapshotStore 可访问 (若 source=SNAPSHOT 或 RESTORING)
score (scheduler.scorer.v1 插件链, 默认): 
        capacity: (allocatable - allocated)/allocatable * 50
        affinity: cluster == ws.lastClusterId ? +30 : 0
        region:   cluster.region == user.preferredRegion ? +20 : 0
pick max; tie → 随机。
Shard 选择 (FR-NET-011, ADR-0011): 若 ws.shardId 非空且属于所选 Cluster 且非 DECOMMISSIONED → 沿用（卷存续期间绑定不变）;
        否则 shards WHERE cluster_id = 所选 AND status = ACTIVE
        score: gatewayLastSeenAt 新鲜 +50 (Gateway 离线不阻止绑定); 绑定的非终态工作空间数越少越高; tie → 随机
        (Shard.providerHints 非空时并入 CreateInstance/CreateVolume 的 provider_hints，语义见 OQ-028)
写 lastClusterId、shardId; 事件 workspace.scheduled{clusterId, shardId}
无候选 → FAILED(NoClusterAvailable) (PENDING 阶段) 或 CLUSTER_UNAVAILABLE (start on STOPPED)
```

`shardId` 在卷释放时清空（T13 归档、T22 清除，SM-Workspace）；路由事件 `route.upsert/delete` 携带 `shardId`，只下发给该 Shard 的 Gateway（INV-WS-014）。

### 5.3 自动停止与超时（FR-WS-003/016/017）

- `inactivityTimeout` 取 Team 有效设置（平台默认 2 h，用户 2026-10-10 裁决 OQ-012，可配置并受平台上限约束）；测试一律注入超时值，不断言默认值。
- `last_activity_at` 由心跳更新（批量，每 Cluster 每 10 s 一次 UPDATE，减少写放大）。
- 每 30 s 扫描 `RUNNING AND last_activity_at < now - timeout + 5m` → 发 Notifier；`< now - timeout` → `desiredState=STOPPED` + condition。
- 心跳缺失但 Agent 报告实例存在 → condition `Unreachable`，**暂停**无活动计时（避免误停）；缺失 > `unreachableForceStopAfter`（默认 30 min [Assumption]）→ 按策略强制停止。
- 控制面/Agent 断连期间：Agent 本地缓存最后心跳，重连后补报；controller 在 Cluster `UNREACHABLE` 期间对该 Cluster 暂停所有计时。

### 5.4 Config Resolver（FR-WS-011）

合并顺序（后者覆盖前者）：平台默认 → Team 设置 → Project 覆盖 → `.idekube.yaml` → 创建请求显式参数。`.idekube.yaml` 在 `INITIALIZING` 阶段由 Supervisor 读取并回传给控制面（因为需先克隆仓库）；控制面校验后下发 `ResolvedConfig`（含最终 tasks、ports、ide、env 引用）。`image` 字段若与 Team 允许的镜像仓库白名单不符 → `FAILED(ImageNotAllowed)`。`ports[].visibility` 只接受 `private`/`team`；`public` 按 `private` 处理并追加 `ConfigWarning`（C-016，ADR-0012）。

`.idekube.yaml` schema（v1）：

```yaml
# .idekube.yaml
version: 1
image: ghcr.io/acme/dev-base:1.4            # 或 { file: .idekube/Dockerfile }（NG-002: MVP 拒绝并给 ConfigWarning）
workspaceClass: large                        # 偏好，受 Team 限制
ide: vscode-web
tasks:
  - name: deps
    init: npm ci                             # 仅首次（创建/从快照恢复后不执行）
    command: npm run dev                     # 每次启动
    openMode: tab-after                      # IDE 终端布局提示
ports:
  - port: 3000
    name: web
    visibility: private                      # private | team（无 public：平台不提供匿名端口，C-016）
    onOpen: notify                           # notify | open-browser | ignore
env:
  NODE_ENV: development
vscode:
  extensions: [dbaeumer.vscode-eslint]
```

### 5.5 GC / Purger（FR-WS-004, FR-STO-005）

每 10 min：`DELETED AND deleted_at < now - retentionDays` → `DeleteVolume` → 删除非 `retain` 快照 → `PURGED`；失败退避重试，condition `PurgeFailed`。

## 6. 配置项

```yaml
workspace:
  defaults:
    ide: vscode-web
    persistentDir: /workspace
    stopGracePeriod: 30s
  timeouts:
    pending: 5m
    provisioning: 10m
    initializing: 15m
    stopping: 2m
    archiving: 30m
    restoring: 15m
    deleting: 5m
  heartbeat:
    interval: 30s
    missedThreshold: 6
    unreachableForceStopAfter: 30m
  reconcile:
    resyncInterval: 60s
    deadlineScanInterval: 10s
    maxConcurrentPerCluster: 50
  gc:
    interval: 10m
  imageAllowList: ["^ghcr\\.io/acme/.*", "^registry\\.corp/.*"]   # 空 = 允许所有
  configFileName: .idekube.yaml
  startupLogRetention: 720h
```

## 7. 依赖

| 依赖 | 用途 |
|---|---|
| tenancy | 授权、配额预留、有效设置 |
| runtime | `ProviderClient`（经 Agent 流）；Cluster 状态与容量；Supervisor 事件 |
| storage | Volume/Snapshot 元数据与 Archiver 调用 |
| scm | StartContext 解析、git 凭据派生 |
| gateway | 路由发布接口 |
| identity | 实例 token 签发（经 runtime） |
| observability | 审计、Usage Meter 开始/结束记录、Notifier |
| plugin-framework | `scheduler.scorer.v1`、`ide.provider.v1` |

## 8. 生命周期

- server 启动：加载 Class/IDE 缓存；注册 NOTIFY 监听。
- controller 启动：获取租约后对持有的 Cluster 做全量 reconcile；全局 leader 启动 Scheduler/Archiver/GC/Timers。
- 关闭：停止接受新 reconcile；进行中的 Provider 调用由幂等性保证可被下一个持有者重放。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| Provider 调用超时/错误 | 记录 condition；指数退避重试（最多到 phase deadline）；超时 → FAILED |
| Agent 断连 | 暂停该 Cluster 的 reconcile 与计时；工作空间 condition `ClusterUnreachable` |
| 配额预留失败 | API 返回 409，不创建任何记录 |
| `.idekube.yaml` 非法 | 默认配置 + `ConfigWarning` |
| init 任务失败 | 进入 RUNNING + `InitTaskFailed`（用户确认 OQ-017） |
| Cluster `UNREACHABLE` 时收到 stop | MS-01：`CLUSTER_UNAVAILABLE`，不写 desiredState；MS-02：写入 `desiredState=STOPPED` 排队，Agent 重连对账后执行（FR-WS-021） |
| 所绑定 Shard 的 Gateway 不可用 | 工作空间状态不变（SMR-06）；用户无法访问该 Shard 的工作空间；Scheduler 降低该 Shard 打分；告警（FS-028） |
| 镜像不在白名单 | FAILED(ImageNotAllowed) |
| 路由发布失败 | RUNNING 仍成立，但 condition `RouteUnpublished`；重试 |
| 控制器崩溃 | 下一次 reconcile 从 DB 状态继续（NFR-OPS-006） |

## 10. 并发规则

- API 写：`UPDATE workspaces SET desired_state=?, generation=generation+1 WHERE id=? AND generation=? AND phase IN (允许集合)`；0 行 → `WORKSPACE_BUSY`/`CONFLICT`。`stop` 在同一事务内读取所在 Cluster 状态：`UNREACHABLE` 时 MS-01 拒绝、MS-02 照常写入（FR-WS-021）。
- `name`/`description` 不属于期望状态：更新不改变 `generation`、不触发 reconcile，以最后写入者为准（无运行时副作用，FR-WS-022）。
- 同一 Workspace 的 reconcile 单飞（per-workspace 互斥，内存锁 + DB 行条件更新双保险）。
- 每 Cluster 并发 reconcile 上限 `maxConcurrentPerCluster`。
- 心跳写入批量化，不与 reconcile 冲突（只更新 `last_activity_at`）。

## 11. 可观测性

| 指标 | 类型 | 标签 |
|---|---|---|
| `idekube_workspaces` | gauge | team_id(可选高基数开关), phase |
| `idekube_workspace_phase_transitions_total` | counter | from, to, reason |
| `idekube_workspace_start_duration_seconds` | histogram | kind(cold/warm/restore), cluster_id |
| `idekube_workspace_stop_duration_seconds` | histogram | forced |
| `idekube_workspace_failures_total` | counter | reason |
| `idekube_reconcile_duration_seconds` | histogram | cluster_id, result |
| `idekube_reconcile_queue_depth` | gauge | cluster_id |
| `idekube_reconcile_drift_total` | counter | kind(instance_lost/orphan) |
| `idekube_scheduler_decisions_total` | counter | outcome |
| `idekube_phase_deadline_exceeded_total` | counter | phase |

审计：`workspace.create|start|stop|delete|restore|snapshot|pin|unpin|update|transfer`、`workspace.port.exposed|visibility_changed`、`workspace.auto_stopped`、`workspace.archived|restored`、`workspace.purged`、`envvar.created|updated|deleted`、`workspace_class.created|updated|deprecated`。

## 12. 验收标准（指针）

AC-WS-*、AC-INV-WS-*、AC-NET-011（Shard 绑定）、FS-003 ~ FS-010、FS-028。

## 13. 开放问题

- OQ-017：**已裁决（decided, 2026-10-10）**——init 任务失败不阻止进入 RUNNING，附 `InitTaskFailed` condition。
- OQ-028：Shard 是否携带放置约束（影响 Scheduler 的 Shard 选择与 provider_hints 合并）。
