# 子系统接口：工作空间生命周期（workspace）

| 项目 | 值 |
|---|---|
| 标题 | workspace 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md) |

## 1. 公共 API `idekube.workspace.v1`

```protobuf
package idekube.workspace.v1;

service WorkspaceService {
  rpc CreateWorkspace(CreateWorkspaceRequest) returns (Workspace);                 // perm: workspace.create ; Idempotency-Key
  rpc GetWorkspace(GetWorkspaceRequest) returns (Workspace);                       // perm: workspace.read
  rpc ListWorkspaces(ListWorkspacesRequest) returns (ListWorkspacesResponse);      // perm: workspace.read ; filter: teamId, ownerUserId, phase[], includeDeleted
  rpc UpdateWorkspace(UpdateWorkspaceRequest) returns (Workspace);                 // name（任意、可重名）/description/pinned ; perm: workspace.update(own) ; name/description 不改变 generation
  rpc StartWorkspace(StartWorkspaceRequest) returns (Workspace);                   // perm: workspace.start
  rpc StopWorkspace(StopWorkspaceRequest) returns (Workspace);                     // perm: workspace.stop ; 所绑定 Shard 的 Agent UNREACHABLE: MS-01 → AGENT_UNAVAILABLE, MS-02 → 排队 (desired=STOPPED, phase 不变) (FR-WS-021, ADR-0018)
  rpc DeleteWorkspace(DeleteWorkspaceRequest) returns (Workspace);                 // perm: workspace.delete
  rpc RestoreDeletedWorkspace(RestoreDeletedWorkspaceRequest) returns (Workspace); // P1 ; perm: workspace.delete (owner/admin)
  rpc TransferWorkspace(TransferWorkspaceRequest) returns (Workspace);             // P2
  rpc WatchWorkspace(WatchWorkspaceRequest) returns (stream WorkspaceEvent);       // perm: workspace.read ; server-streaming
  rpc WatchWorkspaces(WatchWorkspacesRequest) returns (stream WorkspaceEvent);     // 列表级 (teamId)
  rpc GetWorkspaceLogs(GetWorkspaceLogsRequest) returns (stream LogLine);          // 启动日志 FR-WS-020
  rpc KeepAlive(KeepAliveRequest) returns (google.protobuf.Empty);                 // UC-007 "保持运行": 重置活动时间
}

service SnapshotService {   // 元数据归 storage, API 门面放此处便于 UX
  rpc CreateSnapshot(CreateSnapshotRequest) returns (Snapshot);                   // perm: workspace.snapshot
  rpc ListSnapshots(ListSnapshotsRequest) returns (ListSnapshotsResponse);        // perm: snapshot.read
  rpc DeleteSnapshot(DeleteSnapshotRequest) returns (google.protobuf.Empty);      // perm: snapshot.delete
}

service PortService {
  rpc ListPorts(ListPortsRequest) returns (ListPortsResponse);                    // perm: workspace.read
  rpc ExposePort(ExposePortRequest) returns (PortExposure);                       // perm: workspace.update(own) ; visibility ∈ {PRIVATE, TEAM}
  rpc UpdatePortVisibility(UpdatePortVisibilityRequest) returns (PortExposure);
  rpc ClosePort(ClosePortRequest) returns (google.protobuf.Empty);
}

service EnvVarService {
  rpc ListEnvVars(ListEnvVarsRequest) returns (ListEnvVarsResponse);              // scope + ownerRef ; secret 值不返回
  rpc SetEnvVar(SetEnvVarRequest) returns (EnvVar);                               // perm: envvar.own.manage | envvar.team.manage | project.update
  rpc DeleteEnvVar(DeleteEnvVarRequest) returns (google.protobuf.Empty);
}

service WorkspaceClassService {
  rpc ListWorkspaceClasses(ListWorkspaceClassesRequest) returns (ListWorkspaceClassesResponse); // authenticated ; 按 Team 过滤 allowed
  rpc CreateWorkspaceClass(CreateWorkspaceClassRequest) returns (WorkspaceClass);  // perm: workspaceclass.manage（Update/Deprecate/Delete 同，FR-TEN-020）
  rpc UpdateWorkspaceClass(UpdateWorkspaceClassRequest) returns (WorkspaceClass);
  rpc DeprecateWorkspaceClass(DeprecateWorkspaceClassRequest) returns (WorkspaceClass);
  rpc DeleteWorkspaceClass(DeleteWorkspaceClassRequest) returns (google.protobuf.Empty); // 无引用时
}

service IDEService {
  rpc ListIDEs(google.protobuf.Empty) returns (ListIDEsResponse);
}

message CreateWorkspaceRequest {
  string team_id = 1;
  WorkspaceSource source = 2;
  string workspace_class_id = 3;      // 空 = Team 默认
  string ide_id = 4;                  // 空 = 平台默认
  string name = 5;                    // 展示名, 不要求唯一; 空 = 自动生成 (如 "acme-app-feature-x-7f3a")
  map<string,string> cluster_selector = 6;
  bool start = 7;                     // 默认 true
  map<string,string> env_overrides = 8;
}
message WorkspaceSource {
  SourceType type = 1;
  string project_id = 2;              // PROJECT
  string context_url = 3;             // REPOSITORY: 任意 URL, 由 scm 解析
  string snapshot_id = 4;             // SNAPSHOT
}
enum SourceType { SOURCE_TYPE_UNSPECIFIED = 0; PROJECT = 1; REPOSITORY = 2; EMPTY = 3; SNAPSHOT = 4; }

message Workspace {
  string id = 1; string team_id = 2; string owner_user_id = 3; string name = 4; string description = 5;
  string project_id = 6; ResolvedSource source = 7; string workspace_class_id = 8; string ide_id = 9;
  WorkspacePhase phase = 10; repeated Condition conditions = 11; DesiredState desired_state = 12;
  int64 generation = 13; int64 observed_generation = 14;
  WorkspaceInstance current_instance = 15;   // 可空
  string last_cluster_id = 16; bool pinned = 17;
  google.protobuf.Timestamp last_activity_at = 18; google.protobuf.Timestamp stopped_at = 19;
  google.protobuf.Timestamp archived_at = 20; google.protobuf.Timestamp deleted_at = 21;
  google.protobuf.Timestamp created_at = 22;
  string ide_url = 23;                         // RUNNING 时; 主机为所绑定 Shard 的工作空间域 / pathHost
  google.protobuf.Timestamp auto_stop_at = 24; // 预计自动停止时间
  string shard_id = 25;                        // 持有卷期间绑定的 Shard (FR-NET-011)
  string ssh_endpoint = 26;                    // "<sshHost>:<sshPort>", 来自所绑定 Shard
}
enum WorkspacePhase {
  WORKSPACE_PHASE_UNSPECIFIED = 0; PENDING = 1; PROVISIONING = 2; INITIALIZING = 3; RUNNING = 4;
  STOPPING = 5; STOPPED = 6; ARCHIVING = 7; ARCHIVED = 8; RESTORING = 9; FAILED = 10;
  DELETING = 11; DELETED = 12; PURGED = 13;
}
enum DesiredState { DESIRED_STATE_UNSPECIFIED = 0; DESIRED_RUNNING = 1; DESIRED_STOPPED = 2; DESIRED_DELETED = 3; }
message Condition { string type = 1; ConditionStatus status = 2; string reason = 3; string message = 4; google.protobuf.Timestamp last_transition_time = 5; }
message WorkspaceInstance { string id = 1; string cluster_id = 2; InstancePhase phase = 3; google.protobuf.Timestamp started_at = 4; google.protobuf.Timestamp stopped_at = 5; string stop_reason = 6; string shard_id = 7; /* 0.3.4 */ }
message WorkspaceEvent { string workspace_id = 1; EventType type = 2; Workspace workspace = 3; google.protobuf.Timestamp time = 4; }  // type: SNAPSHOT | PHASE_CHANGED | CONDITION_CHANGED | PORT_CHANGED | DELETED
message StopWorkspaceRequest { string workspace_id = 1; bool force = 2; }  // force 仅 admin: 跳过优雅期
message PortExposure { string workspace_id = 1; int32 port = 2; Visibility visibility = 3; string name = 4; string protocol = 5; bool discovered = 6; string url = 7; }
enum Visibility { VISIBILITY_UNSPECIFIED = 0; PRIVATE = 1; TEAM = 2; }   // 0.3.0 删除 PUBLIC (C-016, ADR-0012)
```

REST 别名：

| 方法 | 路径 |
|---|---|
| POST | `/api/v1/workspaces` |
| GET | `/api/v1/workspaces?teamId=&phase=` |
| GET / PATCH / DELETE | `/api/v1/workspaces/{id}` |
| POST | `/api/v1/workspaces/{id}:start` / `:stop` / `:restore` / `:keepalive` |
| GET | `/api/v1/workspaces/{id}/events`（SSE） |
| GET | `/api/v1/workspaces/{id}/logs?follow=true` |
| GET / POST | `/api/v1/workspaces/{id}/snapshots` |
| GET / POST | `/api/v1/workspaces/{id}/ports` ；PATCH `/ports/{port}` |
| GET / PUT / DELETE | `/api/v1/envvars?scope=TEAM&ownerRef=` |
| GET / POST | `/api/v1/admin/workspace-classes` |

## 2. 内部接口（Go）

```go
// 供 tenancy 事件处理与 admin 调用
type WorkspaceCommands interface {
    StopAllForTeam(ctx, teamID string, reason StopReason) error
    StopAllForUser(ctx, userID string, reason StopReason) error
    ApplyMemberRemoval(ctx, teamID, userID string, policy MemberRemovalPolicy) error
}
// 供 runtime 子系统回调（Agent 事件 → Reconciler）
type InstanceObserver interface {
    OnInstanceEvent(ctx, ev runtime.InstanceEvent)     // phase/endpoint/ideReady/exit
    OnVolumeEvent(ctx, ev runtime.VolumeEvent)
    OnHeartbeat(ctx, hb []runtime.InstanceHeartbeat)   // 批量
    OnShardStatus(ctx, shardID string, st runtime.ShardStatus)   // 0.3.4：Shard 生命周期与 Agent 连通性（取代 OnClusterStatus）
    OnResync(ctx, shardID string, instances []runtime.InstanceSummary, volumes []runtime.VolumeSummary)   // 0.3.4：按 Shard
}
// 供 gateway 子系统
type RouteSource interface {
    // 路由变更通过 outbox 事件 route.upsert / route.delete 发布; 此接口用于全量
    ListRoutes(ctx) ([]gateway.Route, error)
}
```

## 3. 领域事件（outbox）

| 事件 | payload |
|---|---|
| `workspace.created` | `{workspaceId, teamId, ownerUserId, source, classId}` |
| `workspace.desired.changed` | `{workspaceId, desiredState, generation}` |
| `workspace.scheduled` | `{workspaceId, clusterId, shardId}` |
| `workspace.phase.changed` | `{workspaceId, teamId, from, to, reason, instanceId?}` |
| `workspace.condition.changed` | `{workspaceId, condition}` |
| `workspace.port.changed` | `{workspaceId, port, visibility, op: upsert|delete}` |
| `workspace.deleted` / `workspace.purged` | `{workspaceId, teamId}` |
| `route.upsert` / `route.delete` | `{workspaceId, clusterId, shardId, endpoint{host, port}, mode, ports[{port, visibility}], teamId, ownerUserId}`（server 只把它推送给 `shardId` 对应 Gateway） |
| `usage.workspace.started` / `usage.workspace.stopped` | `{workspaceId, teamId, userId, classId, clusterId, at}` |

## 4. Supervisor 协议中控制面侧的语义（与 runtime/interfaces.md 的 `SupervisorService` 对应）

| 消息 | 方向 | 控制面处理 |
|---|---|---|
| `Register{instanceId, token, supervisorVersion}` | Supervisor → Agent → controller | `PROVISIONING → INITIALIZING`；下发 `InstanceSpec` |
| `ReportConfig{rawConfigYaml}` | ↑ | Config Resolver 合并 → 下发 `ResolvedConfig`；非法 → `ConfigWarning` |
| `Status{contentReady, tasks[], ideReady, ports[]}` | ↑ | `ideReady` → `RUNNING`；端口自动发现 upsert `discovered=true` |
| `Heartbeat{lastActivityAt, activeSessions{ide, ssh, tunnel}}` | ↑ | 更新 `last_activity_at` |
| `Log{stream, line}` | ↑ | 写 `workspace_events`（节流/截断） |
| `Notify{level, title, message, actions[]}` | controller → Agent → Supervisor | IDE 内通知（FR-OBS-008） |
| `Shutdown{gracePeriod, reason}` | ↓ | 配合 StopInstance |

## 5. 错误码

`WORKSPACE_BUSY`, `WORKSPACE_NOT_FOUND`, `WORKSPACE_CLASS_NOT_ALLOWED`, `WORKSPACE_CLASS_DEPRECATED`, `IDE_NOT_AVAILABLE`, `QUOTA_EXCEEDED`, `NO_CLUSTER_AVAILABLE`, `AGENT_UNAVAILABLE`（0.3.4 取代 `CLUSTER_UNAVAILABLE`：所绑定 Shard 的 Agent 失联，ADR-0018；术语待 OQ-048 确认）, `MAINTENANCE_MODE`, `TEAM_ARCHIVED`, `INVALID_CONTEXT_URL`, `PINNED_LIMIT_EXCEEDED`, `RESTORE_WINDOW_EXPIRED`。0.3.0 删除 `WORKSPACE_NAME_TAKEN`（name 不唯一，OQ-013）与 `PUBLIC_PORTS_DISABLED`（`Visibility` 不再含 `PUBLIC`，请求中出现非法取值即 `INVALID_ARGUMENT`，ADR-0012）。
