# 子系统接口：工作空间生命周期（workspace）

| 项目 | 值 |
|---|---|
| 标题 | workspace 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.9 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md) |

> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：新增 `ArchiveWorkspace`（`workspace.archive`）、`CancelPendingArchive`（`workspace.archive.cancel`）、`UpdateWorkspaceSettings`（`workspace.update`，只在停止时）与 `WorkspaceAdminService`（`RetryArchive`、`ArchiveShardWorkspaces`）；`StopWorkspace` 对已停止的工作空间纯幂等，删除 `SHARD_DRAINING`；`WorkspaceCommands` 增加 `CancelArchive`、`UpdateSettings`；`EnvVarService` 按作用域拆分（每个 RPC 一个权限，ARCH-068）；补齐 `IDENotice`、`PortPolicy`、`StopReason`、`ArchiveReason` 等类型（ARCH-066）；删除事件 `workspace.drain.notified`；新错误码 `WORKSPACE_NOT_STOPPED`、`ARCHIVE_UNAVAILABLE`、`NO_PENDING_ARCHIVE`、`SHARD_NOT_DRAINING`、`WORKSPACE_CLASS_NOT_SUPPORTED`、`WORKSPACE_CLASS_IN_USE`。
> 0.3.8 变更：`WorkspaceCommands` 增加 `Restore`、`actor` 改为 `db.Actor`（ARCH-060、ARCH-058）；`StopWorkspace` 可取消待定的自动归档、`UpdateWorkspace` 固定时取消，新错误码 `SHARD_DRAINING`（PR-039）；`StartWorkspace` 的卷守卫只在 DB 中已有 `VolumeStillAttached` 时同步拒绝（REL-050、ARCH-059 (6)）；不再实现 runtime 的 `ShardDrainHandler`（ARCH-053）；事件增加 `workspace.drain.notified`。
> 0.3.7 变更：`DesiredState` 增加 `DESIRED_ARCHIVED`，`WorkspaceCommands` 增加 `Archive`（ARCH-045）；删除 `StopWorkspaceRequest.force`（REL-046）；`RouteSource` 返回 workspace 自己的 `RouteEntry`，新增 `IDENotificationQueue`，实现 runtime 的 `ShardDrainHandler`（ADR-0020 补充 0.3.7，ARCH-043/044）；`ListWorkspaceClasses` 不再按 `dedicatedTeamIds` 过滤（PR-032）；新错误码 `ENV_VAR_NAME_RESTRICTED`（REL-044）、`RESTORE_SOURCE_UNAVAILABLE`（REL-042）。
> 0.3.6 变更：端口 RPC 权限改为 `workspace.port.update`（PR-017）；目录类读取为 `catalog.read`（IMPLICIT，ARCH-042）；`StartWorkspaceRequest.recovery_source`（REL-026）；用户 `stop`/`delete` 在 Shard 失联时的语义（REL-024）；内部接口改为实现 tenancy/runtime/storage 定义的回调接口，`InstanceObserver` 由 runtime 的 `RuntimeEventSink` 取代，`WorkspaceCommands` 成为期望状态的唯一写入口（ADR-0020、ARCH-023）；§4 删除 0.3.1 之前残留的 `Register{instanceId, token, …}`（ARCH-019）；新错误码 `RECOVERY_SOURCE_REQUIRED`、`VOLUME_STILL_ATTACHED`。

## 1. 公共 API `idekube.workspace.v1`

```protobuf
package idekube.workspace.v1;

service WorkspaceService {
  rpc CreateWorkspace(CreateWorkspaceRequest) returns (Workspace);                 // perm: workspace.create ; Idempotency-Key
  rpc GetWorkspace(GetWorkspaceRequest) returns (Workspace);                       // perm: workspace.read
  rpc ListWorkspaces(ListWorkspacesRequest) returns (ListWorkspacesResponse);      // perm: workspace.read ; filter: teamId, ownerUserId, phase[], includeDeleted
  rpc UpdateWorkspace(UpdateWorkspaceRequest) returns (Workspace);                 // name（任意、可重名）/description/pinned ; perm: workspace.update ; name/description 不改变 generation ; 不含端口与设置 ; pinned=true 时取消原因为 StoppedTimeout 的待定归档（经 WorkspaceCommands.CancelArchive，generation+1，0.3.8/0.3.9）
  rpc UpdateWorkspaceSettings(UpdateWorkspaceSettingsRequest) returns (Workspace); // 0.3.9（FR-WS-024）：perm: workspace.update ; 只在 phase ∈ {STOPPED, ARCHIVED} 且期望状态与之相同时，否则 WORKSPACE_NOT_STOPPED ; class 须在允许列表且非 DEPRECATED（WORKSPACE_CLASS_NOT_ALLOWED / WORKSPACE_CLASS_DEPRECATED）; env_overrides 受受限名单约束（ENV_VAR_NAME_RESTRICTED）; 下次启动生效 ; generation+1
  rpc ArchiveWorkspace(ArchiveWorkspaceRequest) returns (Workspace);               // 0.3.9（FR-WS-006 (b)）：perm: workspace.archive（默认 own）; 只对 phase=STOPPED ∧ desired=STOPPED，否则 WORKSPACE_NOT_STOPPED ; 已待定归档或已 ARCHIVED → 200 无副作用 ; 无归档前提 → ARCHIVE_UNAVAILABLE ; 不受 pinned 限制 ; reason UserRequested ; 审计 workspace.archive_requested
  rpc CancelPendingArchive(CancelPendingArchiveRequest) returns (Workspace);       // 0.3.9（FR-WS-006 (3)，PR-045）：perm: workspace.archive.cancel（默认 own）; desired=ARCHIVED ∧ phase=STOPPED → 期望改回 STOPPED、写 archive_timer_reset_at、清 ArchivePending ; ARCHIVING → WORKSPACE_BUSY ; 无待定归档的 STOPPED → 200 无副作用 ; ARCHIVED → NO_PENDING_ARCHIVE ; 审计 workspace.archive_cancelled
  rpc StartWorkspace(StartWorkspaceRequest) returns (Workspace);                   // perm: workspace.start ; FAILED(ShardLost|ClusterLost) 时必须带 recovery_source，否则 RECOVERY_SOURCE_REQUIRED（列出可用快照）; 复用卷的启动只写期望，卷分离由协调器有界等待（VolumeDetaching），只有 DB 中已有 VolumeStillAttached 时才同步返回 VOLUME_STILL_ATTACHED（0.3.8，REL-050）; 对 FAILED/ARCHIVED 即使期望已是 RUNNING 也 generation+1（ARCH-056）; 0.3.9：所绑定 Shard 为 DRAINING 时照常启动；启动时解析有效 class/IDE（FR-WS-024），有效 class 不被所绑定 Cluster 支持 → WORKSPACE_CLASS_NOT_SUPPORTED；清除 ArchiveFailed(RetryExhausted)
  rpc StopWorkspace(StopWorkspaceRequest) returns (Workspace);                     // perm: workspace.stop ; 所绑定 Shard 的 Agent UNREACHABLE: MS-01 → AGENT_UNAVAILABLE, MS-02 → 排队 (desired=STOPPED, phase 不变) (FR-WS-021, ADR-0018) ; 对 STOPPED（含待定归档）/STOPPING/ARCHIVING/ARCHIVED 返回 200 且不改变任何状态（0.3.9，用户裁决：删除 0.3.8 的"stop 取消待定归档"与 SHARD_DRAINING）
  rpc DeleteWorkspace(DeleteWorkspaceRequest) returns (Workspace);                 // perm: workspace.delete ; 有非终态实例且所绑定 Shard 的 Agent UNREACHABLE: MS-01 → AGENT_UNAVAILABLE, MS-02 → 排队 (FR-WS-021)
  rpc RestoreDeletedWorkspace(RestoreDeletedWorkspaceRequest) returns (Workspace); // P1 ; perm: workspace.delete (owner/admin) ; 经 WorkspaceCommands.Restore（0.3.8，ARCH-060）; 卷存在守卫（T21）：无可用卷且无 READY 归档快照 → RESTORE_SOURCE_UNAVAILABLE
  rpc TransferWorkspace(TransferWorkspaceRequest) returns (Workspace);             // P2
  rpc WatchWorkspace(WatchWorkspaceRequest) returns (stream WorkspaceEvent);       // perm: workspace.read ; server-streaming
  rpc WatchWorkspaces(WatchWorkspacesRequest) returns (stream WorkspaceEvent);     // perm: workspace.read ; 列表级 (teamId)
  rpc GetWorkspaceLogs(GetWorkspaceLogsRequest) returns (stream LogLine);          // perm: workspace.read ; 启动日志 FR-WS-020
  rpc KeepAlive(KeepAliveRequest) returns (google.protobuf.Empty);                 // perm: workspace.access（默认 own） ; UC-007 "保持运行": 重置活动时间
}

service WorkspaceAdminService {   // 0.3.9（FR-WS-006 (c)(5)）：平台管理员的归档操作
  rpc RetryArchive(RetryArchiveRequest) returns (RetryArchiveResponse);                       // perm: workspace.archive.retry ; target ∈ {workspace_id, shard_id}：只处理 ArchiveFailed(RetryExhausted) 且 phase=STOPPED ∧ desired=STOPPED 者 → 清除该 condition、archive_attempts=0、经 WorkspaceCommands.Archive(actor, AdminRetry) 写入归档意图 ; 审计 workspace.archive_retried
  rpc ArchiveShardWorkspaces(ArchiveShardWorkspacesRequest) returns (ArchiveShardWorkspacesResponse); // perm: workspace.archive.shard ; Shard 须为 DRAINING，否则 SHARD_NOT_DRAINING ; 对其上全部 phase=STOPPED ∧ desired=STOPPED 的工作空间（含 pinned）经 WorkspaceCommands.Archive(actor, AdminRequested) 写入归档意图 ; 运行中、无归档前提者跳过 ; 审计 workspace.shard_archive_requested
}

service SnapshotService {   // 元数据归 storage, API 门面放此处便于 UX
  rpc CreateSnapshot(CreateSnapshotRequest) returns (Snapshot);                   // perm: workspace.snapshot
  rpc ListSnapshots(ListSnapshotsRequest) returns (ListSnapshotsResponse);        // perm: snapshot.read
  rpc DeleteSnapshot(DeleteSnapshotRequest) returns (google.protobuf.Empty);      // perm: snapshot.delete
}

service PortService {
  rpc ListPorts(ListPortsRequest) returns (ListPortsResponse);                    // perm: workspace.read
  rpc ExposePort(ExposePortRequest) returns (PortExposure);                       // perm: workspace.port.update（默认 own，0.3.6 自 workspace.update 拆出）; visibility ∈ {PRIVATE, TEAM}
  rpc UpdatePortVisibility(UpdatePortVisibilityRequest) returns (PortExposure);   // perm: workspace.port.update
  rpc ClosePort(ClosePortRequest) returns (google.protobuf.Empty);                 // perm: workspace.port.update
}

service EnvVarService {   // 0.3.9：按作用域拆分，每个 RPC 一个权限（ARCH-068）；secret 值从不返回
  rpc ListUserEnvVars(ListUserEnvVarsRequest) returns (ListEnvVarsResponse);      // perm: envvar.own.manage（只限本人）
  rpc SetUserEnvVar(SetUserEnvVarRequest) returns (EnvVar);                        // perm: envvar.own.manage ; 不受受限名单约束（只作用于本人）
  rpc DeleteUserEnvVar(DeleteUserEnvVarRequest) returns (google.protobuf.Empty);   // perm: envvar.own.manage
  rpc ListTeamEnvVars(ListTeamEnvVarsRequest) returns (ListEnvVarsResponse);      // perm: envvar.team.manage
  rpc SetTeamEnvVar(SetTeamEnvVarRequest) returns (EnvVar);                        // perm: envvar.team.manage ; 变量名命中 workspace.envPolicy.restrictedNamePatterns → INVALID_ARGUMENT/ENV_VAR_NAME_RESTRICTED（0.3.7，FR-WS-008）
  rpc DeleteTeamEnvVar(DeleteTeamEnvVarRequest) returns (google.protobuf.Empty);   // perm: envvar.team.manage
  rpc ListProjectEnvVars(ListProjectEnvVarsRequest) returns (ListEnvVarsResponse); // perm: project.read
  rpc SetProjectEnvVar(SetProjectEnvVarRequest) returns (EnvVar);                  // perm: project.update ; 受限名单同 Team 级 ; 下次启动生效（FR-WS-024）
  rpc DeleteProjectEnvVar(DeleteProjectEnvVarRequest) returns (google.protobuf.Empty); // perm: project.update
}

service WorkspaceClassService {
  rpc ListWorkspaceClasses(ListWorkspaceClassesRequest) returns (ListWorkspaceClassesResponse); // perm: catalog.read (IMPLICIT) ; 按 Team 有效设置的 allowedWorkspaceClassIds 过滤
  rpc CreateWorkspaceClass(CreateWorkspaceClassRequest) returns (WorkspaceClass);  // perm: workspaceclass.manage（Update/Deprecate/Delete 同，FR-TEN-020）
  rpc UpdateWorkspaceClass(UpdateWorkspaceClassRequest) returns (WorkspaceClass);   // perm: workspaceclass.manage
  rpc DeprecateWorkspaceClass(DeprecateWorkspaceClassRequest) returns (DeprecateWorkspaceClassResponse); // perm: workspaceclass.manage ; 0.3.9（PR-044）：返回 class 与受影响的引用（以它为默认值或在允许列表中的 Team、覆盖它的 Project、引用它的工作空间数）
  rpc DeleteWorkspaceClass(DeleteWorkspaceClassRequest) returns (google.protobuf.Empty); // perm: workspaceclass.manage ; 须已 DEPRECATED 且无工作空间（含保留期内已删除者）、Team 设置或 Project 引用，否则 WORKSPACE_CLASS_IN_USE（0.3.9，FR-ADM-002）
}

service IDEService {
  rpc ListIDEs(google.protobuf.Empty) returns (ListIDEsResponse);   // perm: catalog.read (IMPLICIT)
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
  string project_id = 6; ResolvedSource source = 7; /* 创建时写入、不可变（FR-WS-024） */ string workspace_class_id = 8; string ide_id = 9; /* 0.3.9：最近一次启动解析出的有效值 */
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
  WorkspaceSettings settings = 27;             // 0.3.9：工作空间自身的设置（空字段 = 继承），只在停止时可改
  bool shard_retiring = 28;                    // 0.3.9：所绑定 Shard 为 DRAINING（读取时派生），控制台据此提示可立即归档（FR-RT-015）
}
message WorkspaceSettings { string workspace_class_id = 1; string ide_id = 2; map<string,string> env_overrides = 3; }
message UpdateWorkspaceSettingsRequest { string workspace_id = 1; WorkspaceSettings settings = 2; google.protobuf.FieldMask update_mask = 3; int64 expected_generation = 4; }
message ArchiveWorkspaceRequest { string workspace_id = 1; }
message CancelPendingArchiveRequest { string workspace_id = 1; }
message RetryArchiveRequest { oneof target { string workspace_id = 1; string shard_id = 2; } }
message RetryArchiveResponse { repeated string workspace_ids = 1; repeated SkippedWorkspace skipped = 2; }
message ArchiveShardWorkspacesRequest { string shard_id = 1; }
message ArchiveShardWorkspacesResponse { repeated string workspace_ids = 1; repeated SkippedWorkspace skipped = 2; }
message SkippedWorkspace { string workspace_id = 1; string reason = 2; /* WORKSPACE_NOT_STOPPED | ARCHIVE_UNAVAILABLE | ALREADY_PENDING */ }
message DeprecateWorkspaceClassResponse { WorkspaceClass workspace_class = 1; repeated string default_for_team_ids = 2; repeated string allowed_in_team_ids = 3; repeated string overridden_by_project_ids = 4; int32 referencing_workspaces = 5; }
enum WorkspacePhase {
  WORKSPACE_PHASE_UNSPECIFIED = 0; PENDING = 1; PROVISIONING = 2; INITIALIZING = 3; RUNNING = 4;
  STOPPING = 5; STOPPED = 6; ARCHIVING = 7; ARCHIVED = 8; RESTORING = 9; FAILED = 10;
  DELETING = 11; DELETED = 12; PURGED = 13;
}
enum DesiredState { DESIRED_STATE_UNSPECIFIED = 0; DESIRED_RUNNING = 1; DESIRED_STOPPED = 2; DESIRED_DELETED = 3; DESIRED_ARCHIVED = 4; /* 0.3.9：由停止超时计时器、ArchiveWorkspace 与管理员操作经 WorkspaceCommands.Archive 写入 */ }
message Condition { string type = 1; ConditionStatus status = 2; string reason = 3; string message = 4; google.protobuf.Timestamp last_transition_time = 5; }
message WorkspaceInstance { string id = 1; string cluster_id = 2; InstancePhase phase = 3; google.protobuf.Timestamp started_at = 4; google.protobuf.Timestamp stopped_at = 5; string stop_reason = 6; string shard_id = 7; /* 创建时写入、不可变（INV-WS-005，0.3.6 补入领域模型与表） */ }
message WorkspaceEvent { string workspace_id = 1; EventType type = 2; Workspace workspace = 3; google.protobuf.Timestamp time = 4; }  // type: SNAPSHOT | PHASE_CHANGED | CONDITION_CHANGED | PORT_CHANGED | DELETED
message StopWorkspaceRequest { string workspace_id = 1; reserved 2; /* 0.3.7 删除 force："跳过优雅期"与禁止绕过节点确认的强制删除矛盾且无需求引用（REL-046） */ }
message StartWorkspaceRequest { string workspace_id = 1; RecoverySource recovery_source = 2; /* 0.3.6 */ }
message RecoverySource { oneof source { string snapshot_id = 1; /* 该工作空间某个 READY 快照（T25） */ bool empty = 2; /* 以空卷重新开始（T18） */ } }
message PortExposure { string workspace_id = 1; int32 port = 2; Visibility visibility = 3; string name = 4; string protocol = 5; bool discovered = 6; string url = 7; }
enum Visibility { VISIBILITY_UNSPECIFIED = 0; PRIVATE = 1; TEAM = 2; }   // 0.3.0 删除 PUBLIC (C-016, ADR-0012)
```

REST 别名：

| 方法 | 路径 |
|---|---|
| POST | `/api/v1/workspaces` |
| GET | `/api/v1/workspaces?teamId=&phase=` |
| GET / PATCH / DELETE | `/api/v1/workspaces/{id}` |
| POST | `/api/v1/workspaces/{id}:start` / `:stop` / `:restore` / `:keepalive` / `:archive` / `:cancel-archive`（0.3.9） |
| PATCH | `/api/v1/workspaces/{id}/settings`（0.3.9） |
| POST | `/api/v1/admin/workspaces/{id}:retry-archive`、`/api/v1/admin/shards/{id}:archive-workspaces`（0.3.9） |
| GET | `/api/v1/workspaces/{id}/events`（SSE） |
| GET | `/api/v1/workspaces/{id}/logs?follow=true` |
| GET / POST | `/api/v1/workspaces/{id}/snapshots` |
| GET / POST | `/api/v1/workspaces/{id}/ports` ；PATCH `/ports/{port}` |
| GET / PUT / DELETE | `/api/v1/me/envvars`、`/api/v1/teams/{teamId}/envvars`、`/api/v1/projects/{projectId}/envvars`（0.3.9 按作用域拆分） |
| GET / POST | `/api/v1/admin/workspace-classes` |

## 2. 内部接口（Go）

```go
// 期望状态的唯一写入口（0.3.6，ARCH-023）：API 处理器、计时器、tenancy/identity 事件处理、管理员操作与强制退役都只经此写 desiredState；
// 每次写入 generation+1 并 CAS；系统写入的审计 actor 为 SYSTEM 并带 reason
type WorkspaceCommands interface {
    Start(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, recovery *RecoverySource) (Workspace, error)   // 0.3.9：解析有效 class/IDE；清除 ArchiveFailed(RetryExhausted)、archive_attempts=0
    Stop(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason StopReason) (Workspace, error)   // 0.3.9：对已停止的工作空间（含待定归档）不改变任何状态
    Delete(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64) (Workspace, error)
    Archive(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason ArchiveReason) (Workspace, error)   // 0.3.9：守卫 phase=STOPPED ∧ desired=STOPPED、Provider snapshot 能力与 Cluster snapshotStoreId；写 desiredState=ARCHIVED、archive_attempts=0 与 ArchivePending
    CancelArchive(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason CancelReason) (Workspace, error)   // 0.3.9：desired=ARCHIVED ∧ phase=STOPPED → STOPPED，写 archive_timer_reset_at、archive_attempts=0，清 ArchivePending
    Restore(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64) (Workspace, error)   // 0.3.8（ARCH-060，T21）：守卫保留期、配额与卷存在；写 desiredState=STOPPED 或 ARCHIVED 并清除 deletedAt
    UpdateSettings(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, settings WorkspaceSettings) (Workspace, error)   // 0.3.9（FR-WS-024）：只在 phase ∈ {STOPPED, ARCHIVED} ∧ desired = phase；generation+1，期望状态不变
    StopAllForTeam(ctx context.Context, teamID string, reason StopReason) error
    StopAllForUser(ctx context.Context, userID string, reason StopReason) error
    ApplyMemberRemoval(ctx context.Context, teamID, userID string, policy tenancy.MemberRemovalPolicy, source tenancy.MembershipSource) error   // source=IDP_MAPPING 时 DELETE 按 STOP 执行
}
// 0.3.9（ARCH-066）：命令参数与回调值类型的定义
type StopReason string
const (
    StopUser                  StopReason = "User"
    StopInactivity            StopReason = "Inactivity"
    StopMaxDuration           StopReason = "MaxDuration"
    StopUserSuspended         StopReason = "UserSuspended"
    StopTeamArchived          StopReason = "TeamArchived"
    StopUnreachable           StopReason = "Unreachable"
    StopArchiveRetryExhausted StopReason = "ArchiveRetryExhausted"
    StopShardLost             StopReason = "ShardLost"
    StopClusterLost           StopReason = "ClusterLost"
)   // 0.3.9 删除 ShardDrain、ClusterDrain（排空不再停止工作空间）
type ArchiveReason string
const (
    ArchiveStoppedTimeout ArchiveReason = "StoppedTimeout"
    ArchiveUserRequested  ArchiveReason = "UserRequested"
    ArchiveAdminRequested ArchiveReason = "AdminRequested"
    ArchiveAdminRetry     ArchiveReason = "AdminRetry"
)   // 0.3.9 删除 ShardDrain
type CancelReason string
const (
    CancelUser   CancelReason = "User"
    CancelPinned CancelReason = "Pinned"   // pinned=true 或 T12 的 pinned 复核（actor SYSTEM）
)
// Workspace、RecoverySource、WorkspaceSettings 为 §1 的 proto 消息（生成代码），命令直接使用

// workspace 实现的回调接口（定义在发起方，ADR-0020）：
//   runtime.RuntimeEventSink（卷事件部分经组装层的组合适配器交给 storage）、runtime.ShardLossHandler（spec §5.6；只写期望状态）
//   tenancy.WorkspaceUsageCounter、tenancy.ClassCatalogReader
//   storage.WorkspaceReader
// 供 gateway 子系统（L6 向下调用；0.3.7 返回 workspace 自己的值类型，gateway 转换为其 proto Route，ARCH-043 (a)）
type RouteSource interface {
    // 路由变更通过 outbox 事件 route.upsert / route.delete 发布; 此接口用于全量
    ListRoutes(ctx context.Context, shardID string) ([]RouteEntry, error)
}
type RouteEndpoint struct {
    Host              string
    HTTPPort, SSHPort int32
}
type PortPolicy struct {
    Port       int32
    Visibility string   // PRIVATE | TEAM（INV-WS-013）
}
type RouteEntry struct {
    WorkspaceID, TeamID, OwnerUserID, ClusterID, ShardID string
    Endpoint RouteEndpoint
    Mode     string       // DIRECT | TUNNEL
    Ports    []PortPolicy
    Phase    string       // INITIALIZING | RUNNING
    Version  int64
}
// 供 observability 服务部分的 Notifier（L6 向下调用，0.3.7，ADR-0020 补充 §3）：IDE 内通知的投递队列；
// 写入 ide_notifications 并经 outbox 唤醒所绑定 Shard 的租约持有者，由其经 ProviderClient.SendToSupervisor 投递
type IDENotificationQueue interface {
    Enqueue(ctx context.Context, workspaceID string, notice IDENotice) error   // 工作空间无运行中实例时记 DROPPED，不报错
}
type IDENotice struct {
    Level, Title, Message string   // Level: info | warning | error；不含机密
    Actions               []string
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
| `workspace.port.changed` | `{workspaceId, port, visibility, op: upsert\|delete}` |
| `workspace.deleted` / `workspace.purged` | `{workspaceId, teamId}` |
| `workspace.archive.requested`（0.3.9） | `{workspaceId, teamId, reason: StoppedTimeout\|UserRequested\|AdminRequested\|AdminRetry, actor}` |

0.3.9 删除 0.3.8 的 `workspace.drain.notified`（排空不再产生通知，用户裁决）。

| `route.upsert` / `route.delete` | `{workspaceId, clusterId, shardId, endpoint{host, port}, mode, ports[{port, visibility}], teamId, ownerUserId}`（server 只把它推送给 `shardId` 对应 Gateway） |
| `usage.workspace.started` / `usage.workspace.stopped` | `{workspaceId, teamId, userId, classId, clusterId, shardId, at}`（`shardId` 0.3.6，取自实例） |

## 4. Supervisor 协议中控制面侧的语义（与 runtime/interfaces.md 的 `SupervisorService` 对应）

| 消息 | 方向 | 控制面处理 |
|---|---|---|
| `Register{instanceId, supervisorVersion, identityProof}` | Supervisor → Agent（Agent 经 `VerifyInstancePeer` 校验并核对 Shard 归属）→ controller | `PROVISIONING → INITIALIZING`；经 Agent 在内存中下发 `InstanceSpec`（0.3.6 删除 0.3.1 之前残留的 `token` 字段：Pod 中不预置任何 token，ADR-0016） |
| `ReportConfig{rawConfigYaml}` | ↑ | Config Resolver 合并 → 下发 `ResolvedConfig`；非法 → `ConfigWarning` |
| `Status{contentReady, tasks[], ideReady, ports[]}` | ↑ | `ideReady` → `RUNNING`；端口自动发现 upsert `discovered=true` |
| `Heartbeat{lastActivityAt, activeSessions{ide, ssh, tunnel}}` | ↑ | 更新 `last_activity_at` |
| `Log{stream, line}` | ↑ | 写 `workspace_events`（节流/截断） |
| `Notify{level, title, message, actions[]}` | controller（所绑定 Shard 的租约持有者）→ Agent → Supervisor | IDE 内通知（FR-OBS-008）：倒计时提醒由持有者直接发出；其他事件经 `IDENotificationQueue` 排队，由持有者投递（0.3.7，ARCH-044） |
| `Shutdown{gracePeriod, reason}` | ↓ | 配合 StopInstance |

## 5. 错误码

`WORKSPACE_BUSY`, `WORKSPACE_NOT_FOUND`, `WORKSPACE_CLASS_NOT_ALLOWED`, `WORKSPACE_CLASS_DEPRECATED`, `IDE_NOT_AVAILABLE`, `QUOTA_EXCEEDED`, `NO_CLUSTER_AVAILABLE`, `AGENT_UNAVAILABLE`（0.3.4 取代 `CLUSTER_UNAVAILABLE`：所绑定 Shard 的 Agent 失联，ADR-0018；术语待 OQ-048 确认）, `MAINTENANCE_MODE`, `TEAM_ARCHIVED`, `RECOVERY_SOURCE_REQUIRED`（0.3.6）, `VOLUME_STILL_ATTACHED`（0.3.6；0.3.7 起适用于所有复用卷的启动）, `RESTORE_SOURCE_UNAVAILABLE`（0.3.7）, `ENV_VAR_NAME_RESTRICTED`（0.3.7）, `WORKSPACE_NOT_STOPPED`（0.3.9：立即归档、管理员归档与设置修改要求已停止）, `ARCHIVE_UNAVAILABLE`（0.3.9：所绑定 Cluster 不具备归档前提）, `NO_PENDING_ARCHIVE`（0.3.9）, `SHARD_NOT_DRAINING`（0.3.9：`ArchiveShardWorkspaces` 只接受 `DRAINING` 的 Shard）, `WORKSPACE_CLASS_NOT_SUPPORTED`（0.3.9：有效 class 不被所绑定 Cluster 的 Provider 支持）, `WORKSPACE_CLASS_IN_USE`（0.3.9：删除被引用或未弃用的 class）, `INVALID_CONTEXT_URL`, `PINNED_LIMIT_EXCEEDED`, `RESTORE_WINDOW_EXPIRED`；0.3.9 删除 0.3.8 的 `SHARD_DRAINING`（排空归档删除）。`WORKSPACE_CLASS_DEPRECATED` 的 `details.source ∈ {REQUEST, TEAM_DEFAULT, PROJECT}`（0.3.9，PR-044）。0.3.0 删除 `WORKSPACE_NAME_TAKEN`（name 不唯一，OQ-013）与 `PUBLIC_PORTS_DISABLED`（`Visibility` 不再含 `PUBLIC`，请求中出现非法取值即 `INVALID_ARGUMENT`，ADR-0012）。
