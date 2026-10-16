# 子系统接口：工作空间生命周期（workspace）

| 项目 | 值 |
|---|---|
| 标题 | workspace 子系统接口 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md) |

> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：`UpdateWorkspaceSettings` 改用独立权限 `workspace.settings.update`，非 owner 写入的 `env_overrides` 受受限名单约束（用户裁决 1，PR-052、REL-066、PR-057 (3)）；只有 owner 本人把 `pinned` 置为 true 才取消待定归档（用户裁决 1）；`ArchiveShardWorkspaces` 写入的归档意图不可由 owner 取消，可选先停止运行中的工作空间，并归档保留卷的 `FAILED` 工作空间；新增 `PurgeShardDeletedWorkspaces`（`workspace.purge.shard`）与 `ListShardWorkspaces`（`cluster.read`，按退役阻塞原因分类）；批量管理 RPC 每个工作空间一个短事务、返回逐项结果（用户裁决 2、4，REL-070、PR-054、ARCH-080）；`TransferWorkspace` 拆为 `SendWorkspace`/`ReceiveWorkspace` 等（用户裁决 6）；`ListUserEnvVars` 等改名 `ListMyEnvVars` 等（用户裁决 7，ARCH-078）；系统路径改经 `CancelArchive`，`CancelReason` 增加 `RetryExhausted`、`ShardLost`、`ClusterLost`（REL-067）；`Workspace` 增加 `archive_reason`、`next_start_settings`、`archive_available`、`content_initialized_at`、`last_shard_id`、`pending_transfer`、`purge_requested_at`，condition `EndpointChanged`（PR-053、PR-055、REL-073、DQ-23）；`WORKSPACE_CLASS_NOT_SUPPORTED` 与由 class 引起的 `QUOTA_EXCEEDED` 带 `details.source`（PR-055）；每个 RPC 在定义行声明权限（ARCH-076）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：新增 `ArchiveWorkspace`（`workspace.archive`）、`CancelPendingArchive`（`workspace.archive.cancel`）、`UpdateWorkspaceSettings`（`workspace.update`，只在停止时）与 `WorkspaceAdminService`（`RetryArchive`、`ArchiveShardWorkspaces`）；`StopWorkspace` 对已停止的工作空间纯幂等，删除 `SHARD_DRAINING`；`WorkspaceCommands` 增加 `CancelArchive`、`UpdateSettings`；`EnvVarService` 按作用域拆分（每个 RPC 一个权限，ARCH-068）；补齐 `IDENotice`、`PortPolicy`、`StopReason`、`ArchiveReason` 等类型（ARCH-066）；删除事件 `workspace.drain.notified`；新错误码 `WORKSPACE_NOT_STOPPED`、`ARCHIVE_UNAVAILABLE`、`NO_PENDING_ARCHIVE`、`SHARD_NOT_DRAINING`、`WORKSPACE_CLASS_NOT_SUPPORTED`、`WORKSPACE_CLASS_IN_USE`。
> 0.3.8 变更：`WorkspaceCommands` 增加 `Restore`、`actor` 改为 `db.Actor`（ARCH-060、ARCH-058）；`StopWorkspace` 可取消待定的自动归档、`UpdateWorkspace` 固定时取消，新错误码 `SHARD_DRAINING`（PR-039）；`StartWorkspace` 的卷守卫只在 DB 中已有 `VolumeStillAttached` 时同步拒绝（REL-050、ARCH-059 (6)）；不再实现 runtime 的 `ShardDrainHandler`（ARCH-053）；事件增加 `workspace.drain.notified`。
> 0.3.7 变更：`DesiredState` 增加 `DESIRED_ARCHIVED`，`WorkspaceCommands` 增加 `Archive`（ARCH-045）；删除 `StopWorkspaceRequest.force`（REL-046）；`RouteSource` 返回 workspace 自己的 `RouteEntry`，新增 `IDENotificationQueue`，实现 runtime 的 `ShardDrainHandler`（ADR-0020 补充 0.3.7，ARCH-043/044）；`ListWorkspaceClasses` 不再按 `dedicatedTeamIds` 过滤（PR-032）；新错误码 `ENV_VAR_NAME_RESTRICTED`（REL-044）、`RESTORE_SOURCE_UNAVAILABLE`（REL-042）。
> 0.3.6 变更：端口 RPC 权限改为 `workspace.port.update`（PR-017）；目录类读取为 `catalog.read`（IMPLICIT，ARCH-042）；`StartWorkspaceRequest.recovery_source`（REL-026）；用户 `stop`/`delete` 在 Shard 失联时的语义（REL-024）；内部接口改为实现 tenancy/runtime/storage 定义的回调接口，`InstanceObserver` 由 runtime 的 `RuntimeEventSink` 取代，`WorkspaceCommands` 成为期望状态的唯一写入口（ADR-0020、ARCH-023）；§4 删除 0.3.1 之前残留的 `Register{instanceId, token, …}`（ARCH-019）；新错误码 `RECOVERY_SOURCE_REQUIRED`、`VOLUME_STILL_ATTACHED`。

## 1. 公共 API `idekube.workspace.v1`

```protobuf
package idekube.workspace.v1;

service WorkspaceService {
  rpc CreateWorkspace(CreateWorkspaceRequest) returns (Workspace);                 // perm: workspace.create ; Idempotency-Key ; env_overrides 由创建者（即 owner）写入，不受受限名单约束（0.4.0，PR-057 (3)）
  rpc GetWorkspace(GetWorkspaceRequest) returns (Workspace);                       // perm: workspace.read
  rpc ListWorkspaces(ListWorkspacesRequest) returns (ListWorkspacesResponse);      // perm: workspace.read ; filter: teamId, ownerUserId, phase[], includeDeleted ; 每项含 shard_retiring、archive_available 与 EndpointChanged condition（0.4.0，DQ-23）
  rpc UpdateWorkspace(UpdateWorkspaceRequest) returns (Workspace);                 // perm: workspace.update ; name（任意、可重名）/description/pinned ; name/description 不改变 generation ; 不含端口与设置 ; 0.4.0（用户裁决 1）：只有 owner 本人把 pinned 置为 true 时，才经 WorkspaceCommands.CancelArchive(actor, Pinned) 取消原因为 StoppedTimeout 的待定归档（generation+1）；其他调用者固定不改变已写入的归档意图；记录 pinned_by
  rpc UpdateWorkspaceSettings(UpdateWorkspaceSettingsRequest) returns (Workspace); // perm: workspace.settings.update（0.4.0 自 workspace.update 拆出，用户裁决 1）; 只在 phase ∈ {STOPPED, ARCHIVED} 且期望状态与之相同时，否则 WORKSPACE_NOT_STOPPED ; class 须在允许列表且非 DEPRECATED（WORKSPACE_CLASS_NOT_ALLOWED / WORKSPACE_CLASS_DEPRECATED）; 调用者不是 owner 时 env_overrides 受受限名单约束（ENV_VAR_NAME_RESTRICTED），owner 本人写入不受限（与用户级变量同一信任级别，FR-WS-008）; 下次启动生效 ; generation+1
  rpc ArchiveWorkspace(ArchiveWorkspaceRequest) returns (Workspace);               // perm: workspace.archive（默认 own）; 只对 phase=STOPPED ∧ desired=STOPPED，否则 WORKSPACE_NOT_STOPPED ; 已待定归档或已 ARCHIVED → 200 无副作用 ; 无归档前提 → ARCHIVE_UNAVAILABLE ; 不受 pinned 限制 ; reason UserRequested ; 审计 workspace.archive_requested
  rpc CancelPendingArchive(CancelPendingArchiveRequest) returns (Workspace);       // perm: workspace.archive.cancel（默认 own）; desired=ARCHIVED ∧ phase=STOPPED → 期望改回 STOPPED、写 archive_timer_reset_at、清 ArchivePending ; 0.4.0（用户裁决 2）：archive_reason ∈ {AdminRequested, AdminRetry} → ADMIN_ARCHIVE_PENDING（只有 platform-admin 可取消，固定领域规则）; ARCHIVING → WORKSPACE_BUSY ; 无待定归档的 STOPPED → 200 无副作用 ; ARCHIVED → NO_PENDING_ARCHIVE ; 审计 workspace.archive_cancelled
  rpc StartWorkspace(StartWorkspaceRequest) returns (Workspace);                   // perm: workspace.start ; FAILED(ShardLost|ClusterLost) 时必须带 recovery_source，否则 RECOVERY_SOURCE_REQUIRED（列出可用快照）; 复用卷的启动只写期望，卷分离由协调器有界等待（VolumeDetaching），只有 DB 中已有 VolumeStillAttached 时才同步返回 VOLUME_STILL_ATTACHED（0.3.8，REL-050）; 对 FAILED/ARCHIVED 即使期望已是 RUNNING 也 generation+1（ARCH-056）; 0.3.9：所绑定 Shard 为 DRAINING 时照常启动；启动时解析有效 class/IDE（FR-WS-024），有效 class 不被所绑定 Cluster 支持 → WORKSPACE_CLASS_NOT_SUPPORTED（0.4.0：details.source/sourceId）；清除 ArchiveFailed(RetryExhausted)；0.4.0：desired=ARCHIVED 且 archive_reason ∈ {AdminRequested, AdminRetry} → ADMIN_ARCHIVE_PENDING（用户裁决 2）；从 STOPPED 启动时清除 EndpointChanged
  rpc StopWorkspace(StopWorkspaceRequest) returns (Workspace);                     // perm: workspace.stop ; 所绑定 Shard 的 Agent UNREACHABLE: MS-01 → AGENT_UNAVAILABLE, MS-02 → 排队 (desired=STOPPED, phase 不变) (FR-WS-021, ADR-0018) ; 期望已是 STOPPED 或 ARCHIVED（含待定归档与管理员的停止后归档）且 phase ∈ {STOPPED, STOPPING, ARCHIVING, ARCHIVED} 或期望为 ARCHIVED 的任何 phase → 200 且不改变任何状态（命令矩阵见 spec §10）
  rpc DeleteWorkspace(DeleteWorkspaceRequest) returns (Workspace);                 // perm: workspace.delete ; 有非终态实例且所绑定 Shard 的 Agent UNREACHABLE: MS-01 → AGENT_UNAVAILABLE, MS-02 → 排队 (FR-WS-021)
  rpc RestoreDeletedWorkspace(RestoreDeletedWorkspaceRequest) returns (Workspace); // P1 ; perm: workspace.delete (owner/admin) ; 经 WorkspaceCommands.Restore（0.3.8，ARCH-060）; 卷存在守卫（T21）：无可用卷且无 READY 归档快照 → RESTORE_SOURCE_UNAVAILABLE ; 0.4.0：已有提前清除请求（purge_requested_at）→ RESTORE_WINDOW_EXPIRED
  // 0.4.0（用户裁决 6，FR-WS-013，SM-WorkspaceTransfer）：所有权转移拆为发送与接收两步，取代无权限注解的 TransferWorkspace
  rpc SendWorkspace(SendWorkspaceRequest) returns (WorkspaceTransfer);            // P2 ; perm: workspace.transfer.send（默认 owner/admin 全部、member own）; 接收者须为该 Team 成员且持有 workspace.create（固定领域规则，否则 WORKSPACE_TRANSFER_RECIPIENT_INVALID）; 已有待接收转移 → WORKSPACE_TRANSFER_PENDING
  rpc ReceiveWorkspace(ReceiveWorkspaceRequest) returns (Workspace);              // P2 ; perm: workspace.transfer.receive ; 调用者须为该转移的接收者（固定领域规则，否则 WORKSPACE_TRANSFER_NOT_RECIPIENT）; 要求 phase ∈ {STOPPED, ARCHIVED} ∧ desired = phase（WORKSPACE_NOT_STOPPED）; 过期 / 非 PENDING / 发送后 owner 已变 → WORKSPACE_TRANSFER_EXPIRED / WORKSPACE_TRANSFER_NOT_PENDING / WORKSPACE_TRANSFER_STALE ; 接收者的 maxWorkspacesPerUser 配额 ; 清空 settings.env_overrides ; 同一事务写 WORKSPACE 撤销条目
  rpc CancelWorkspaceTransfer(WorkspaceTransferIdRequest) returns (WorkspaceTransfer);  // P2 ; perm: workspace.transfer.send
  rpc DeclineWorkspaceTransfer(WorkspaceTransferIdRequest) returns (WorkspaceTransfer); // P2 ; perm: workspace.transfer.receive ; 只有接收者（固定领域规则）
  rpc ListMyWorkspaceTransfers(ListMyWorkspaceTransfersRequest) returns (ListWorkspaceTransfersResponse); // P2 ; perm: self.manage ; 发给调用者的 PENDING 转移
  rpc WatchWorkspace(WatchWorkspaceRequest) returns (stream WorkspaceEvent);       // perm: workspace.read ; server-streaming
  rpc WatchWorkspaces(WatchWorkspacesRequest) returns (stream WorkspaceEvent);     // perm: workspace.read ; 列表级 (teamId)
  rpc GetWorkspaceLogs(GetWorkspaceLogsRequest) returns (stream LogLine);          // perm: workspace.read ; 启动日志 FR-WS-020 ; follow 时按 (txid, id) 只读提交水位以下的行（0.4.0，INV-OBS-006）
  rpc KeepAlive(KeepAliveRequest) returns (google.protobuf.Empty);                 // perm: workspace.access（默认 own） ; UC-007 "保持运行": 重置活动时间
}

service WorkspaceAdminService {   // 0.3.9（FR-WS-006 (c)(5)）：平台管理员的归档操作；0.4.0：Shard 退役的管理员路径（FR-RT-015，用户裁决 2）；批量 RPC 每个工作空间一个短事务、逐项结果、按 Idempotency-Key 的子键幂等（db spec §4.6，用户裁决 4）
  rpc RetryArchive(RetryArchiveRequest) returns (WorkspaceBatchResponse);         // perm: workspace.archive.retry ; target ∈ {workspace_id, shard_id}：只处理 ArchiveFailed(RetryExhausted) 且 phase=STOPPED ∧ desired=STOPPED 者 → 清除该 condition、archive_attempts=0、经 WorkspaceCommands.Archive(actor, AdminRetry) 写入归档意图 ; 审计 workspace.archive_retried（逐个）与汇总
  rpc ArchiveShardWorkspaces(ArchiveShardWorkspacesRequest) returns (WorkspaceBatchResponse); // perm: workspace.archive.shard ; 每个子事务先经 runtime ClusterRegistry.LockShardStatus 以 FOR SHARE 复核 Shard 为 DRAINING（否则剩余项 NOT_RUN/SHARD_NOT_DRAINING，ARCH-080）; 对其上 phase=STOPPED ∧ desired=STOPPED（含 pinned）、保留卷的 FAILED（非 ShardLost/ClusterLost），以及 stop_running=true 时 PROVISIONING/INITIALIZING/RUNNING 的工作空间，经 WorkspaceCommands.Archive(actor, AdminRequested, …) 写入归档意图（运行中的先停止再归档，T8 → T12；FAILED 经 T27）; owner 不能取消（ADMIN_ARCHIVE_PENDING）; 无归档前提者跳过 ; 审计 workspace.archive_requested（逐个）与 workspace.shard_archive_requested（汇总）
  rpc PurgeShardDeletedWorkspaces(PurgeShardDeletedWorkspacesRequest) returns (WorkspaceBatchResponse); // 0.4.0 ; perm: workspace.purge.shard ; Shard 须为 DRAINING（同上）; confirm_shard_id 须等于 shard_id 且 reason 非空，否则 PURGE_CONFIRMATION_REQUIRED ; 对其上保留期内仍持有卷的 DELETED 工作空间经 WorkspaceCommands.Purge(actor, AdminEarlyPurge) 写 purge_requested_at，GC 随后执行 T22 ; 审计 workspace.purge_requested（逐个，告警级）与汇总
  rpc ListShardWorkspaces(ListShardWorkspacesRequest) returns (ListShardWorkspacesResponse);   // 0.4.0（PR-054、REL-070）; perm: cluster.read ; 某 Shard 上仍绑定的全部工作空间（含保留期内的 DELETED）及其退役阻塞原因、owner、phase、期望状态与归档原因 ; blocker_counts 与 Shard.bound_workspaces 一致 ; confined_team_ids 列出调度范围内除本 Shard 所在 Cluster 外没有其他 ACTIVE Cluster 的 Team（这些 Team 的工作空间归档后无处恢复，先调整其 boundClusterIds）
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

service EnvVarService {   // 0.3.9：按作用域拆分，每个 RPC 一个权限（ARCH-068）；0.4.0：本人作用域统一用 My（ARCH-078）；secret 值从不返回
  rpc ListMyEnvVars(ListMyEnvVarsRequest) returns (ListEnvVarsResponse);          // perm: envvar.own.manage（只限本人）
  rpc SetMyEnvVar(SetMyEnvVarRequest) returns (EnvVar);                            // perm: envvar.own.manage ; 不受受限名单约束（只作用于本人）
  rpc DeleteMyEnvVar(DeleteMyEnvVarRequest) returns (google.protobuf.Empty);       // perm: envvar.own.manage
  rpc ListTeamEnvVars(ListTeamEnvVarsRequest) returns (ListEnvVarsResponse);      // perm: envvar.team.manage
  rpc SetTeamEnvVar(SetTeamEnvVarRequest) returns (EnvVar);                        // perm: envvar.team.manage ; 变量名命中 workspace.envPolicy.restrictedNamePatterns → INVALID_ARGUMENT/ENV_VAR_NAME_RESTRICTED（0.3.7，FR-WS-008）
  rpc DeleteTeamEnvVar(DeleteTeamEnvVarRequest) returns (google.protobuf.Empty);   // perm: envvar.team.manage
  rpc ListProjectEnvVars(ListProjectEnvVarsRequest) returns (ListEnvVarsResponse); // perm: project.read
  rpc SetProjectEnvVar(SetProjectEnvVarRequest) returns (EnvVar);                  // perm: project.update ; 受限名单同 Team 级 ; 下次启动生效（FR-WS-024）
  rpc DeleteProjectEnvVar(DeleteProjectEnvVarRequest) returns (google.protobuf.Empty); // perm: project.update
}

service WorkspaceClassService {
  rpc ListWorkspaceClasses(ListWorkspaceClassesRequest) returns (ListWorkspaceClassesResponse); // perm: catalog.read (IMPLICIT) ; 按 Team 有效设置的 allowedWorkspaceClassIds 过滤
  rpc CreateWorkspaceClass(CreateWorkspaceClassRequest) returns (WorkspaceClass);  // perm: workspaceclass.manage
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
  map<string,string> env_overrides = 8;   // 由 owner 写入，不受受限名单约束（0.4.0）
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
  bool shard_retiring = 28;                    // 0.3.9：所绑定 Shard 为 DRAINING（读取时派生）；0.4.0（DQ-23）：控制台列表、详情页与 CLI（ws list/get）都显示，文案按 archive_available 区分
  string archive_reason = 29;                  // 0.4.0：期望为 ARCHIVED 时的归档原因（StoppedTimeout | UserRequested | AdminRequested | AdminRetry）
  EffectiveSettingsPreview next_start_settings = 30;   // 0.4.0（PR-055）：读取时派生的"下次启动将使用的 class 与 IDE 及其来源"
  bool archive_available = 31;                 // 0.4.0（PR-053）：读取时派生，所绑定 Cluster 是否具备归档前提（Provider snapshot 能力且配置了 SnapshotStore）
  google.protobuf.Timestamp content_initialized_at = 32;   // 0.4.0（REL-073）：首次内容初始化成功的时间；为空时下次启动按 source 初始化
  string last_shard_id = 33;                   // 0.4.0：最近一次解绑前所在的 Shard；从归档恢复到不同 Shard 时据此加 EndpointChanged
  WorkspaceTransfer pending_transfer = 34;     // 0.4.0：PENDING 的所有权转移（可空）
  google.protobuf.Timestamp purge_requested_at = 35;   // 0.4.0：管理员提前清除的请求时间（只对 DELETED）
  string pinned_by = 36;                       // 0.4.0：最近一次把 pinned 置为 true 的用户
}
message WorkspaceSettings { string workspace_class_id = 1; string ide_id = 2; map<string,string> env_overrides = 3; }
// 0.4.0（PR-055）：有效值与来源；不含 .idekube.yaml 的偏好（INITIALIZING 时才读取）与环境变量（可能含机密）
message EffectiveSettingsPreview { EffectiveValue workspace_class = 1; EffectiveValue ide = 2; }
message EffectiveValue { string value = 1; SettingSource source = 2; string source_id = 3; /* Team ID 或 Project ID */ }
enum SettingSource { SETTING_SOURCE_UNSPECIFIED = 0; SETTINGS = 1; /* 工作空间自身 */ PROJECT = 2; TEAM_DEFAULT = 3; PLATFORM_DEFAULT = 4; }
message UpdateWorkspaceSettingsRequest { string workspace_id = 1; WorkspaceSettings settings = 2; google.protobuf.FieldMask update_mask = 3; int64 expected_generation = 4; }
message ArchiveWorkspaceRequest { string workspace_id = 1; }
message CancelPendingArchiveRequest { string workspace_id = 1; }
message RetryArchiveRequest { oneof target { string workspace_id = 1; string shard_id = 2; } }
message ArchiveShardWorkspacesRequest { string shard_id = 1; bool stop_running = 2; /* 0.4.0：true 时先停止运行中的工作空间再归档（中断会话，审计记录 actor） */ }
message PurgeShardDeletedWorkspacesRequest { string shard_id = 1; string confirm_shard_id = 2; string reason = 3; }
// 0.4.0（用户裁决 4）：批量管理 RPC 的逐项结果；取代 0.3.9 的 workspace_ids/skipped
message WorkspaceBatchResponse { repeated WorkspaceBatchItem items = 1; int32 succeeded = 2; int32 skipped = 3; int32 failed = 4; int32 not_run = 5; }
message WorkspaceBatchItem { string workspace_id = 1; BatchOutcome outcome = 2; string reason = 3; /* 跳过或失败的错误原因，如 WORKSPACE_NOT_STOPPED、ARCHIVE_UNAVAILABLE、ALREADY_PENDING、SHARD_NOT_DRAINING */ }
enum BatchOutcome { BATCH_OUTCOME_UNSPECIFIED = 0; SUCCEEDED = 1; SKIPPED = 2; FAILED = 3; NOT_RUN = 4; }
message ListShardWorkspacesRequest { string shard_id = 1; repeated RetirementBlocker blockers = 2; /* 空 = 全部 */ int32 page_size = 3; string page_token = 4; }
message ListShardWorkspacesResponse {
  repeated ShardWorkspaceItem items = 1; map<string,int32> blocker_counts = 2; /* RetirementBlocker 名 → 数量 */
  repeated string confined_team_ids = 3; string next_page_token = 4;
}
message ShardWorkspaceItem { string workspace_id = 1; string team_id = 2; string owner_user_id = 3; string name = 4; WorkspacePhase phase = 5; DesiredState desired_state = 6; string archive_reason = 7; RetirementBlocker blocker = 8; }
// 0.4.0（REL-070、PR-054）：退役阻塞原因；每个仍绑定的工作空间恰属一类
enum RetirementBlocker {
  RETIREMENT_BLOCKER_UNSPECIFIED = 0;
  RUNNING = 1;               // PROVISIONING/INITIALIZING/RUNNING：ArchiveShardWorkspaces(stop_running) 或 owner 自行停止后归档
  STOPPED = 2;               // 可归档：ArchiveShardWorkspaces
  PENDING_ARCHIVE = 3;       // 已写入归档意图，等待推进
  ARCHIVING = 4;
  ARCHIVE_UNAVAILABLE = 5;   // 所在 Cluster 不具备归档前提：先配置 SnapshotStore
  RETRY_EXHAUSTED = 6;       // RetryArchive
  FAILED_WITH_VOLUME = 7;    // ArchiveShardWorkspaces 经 T27 归档
  DELETED_WITH_VOLUME = 8;   // PurgeShardDeletedWorkspaces
  TRANSITIONING = 9;         // PENDING/STOPPING/DELETING/RESTORING：有截止时间，等待
  MANUAL_INTERVENTION = 10;  // StopUnconfirmed / DeleteUnconfirmed / VolumeStillAttached：按 runbook 处置
}
message DeprecateWorkspaceClassResponse { WorkspaceClass workspace_class = 1; repeated string default_for_team_ids = 2; repeated string allowed_in_team_ids = 3; repeated string overridden_by_project_ids = 4; int32 referencing_workspaces = 5; }
// 0.4.0（用户裁决 6）：所有权转移
message WorkspaceTransfer {
  string id = 1; string workspace_id = 2; string from_user_id = 3; string to_user_id = 4;
  WorkspaceTransferStatus status = 5; string status_reason = 6;
  google.protobuf.Timestamp requested_at = 7; google.protobuf.Timestamp expires_at = 8; google.protobuf.Timestamp decided_at = 9;
}
enum WorkspaceTransferStatus { WORKSPACE_TRANSFER_STATUS_UNSPECIFIED = 0; TRANSFER_PENDING = 1; TRANSFER_ACCEPTED = 2; TRANSFER_DECLINED = 3; TRANSFER_CANCELLED = 4; TRANSFER_EXPIRED = 5; }
message SendWorkspaceRequest { string workspace_id = 1; string to_user_id = 2; }
message ReceiveWorkspaceRequest { string transfer_id = 1; }
message WorkspaceTransferIdRequest { string transfer_id = 1; }
message ListMyWorkspaceTransfersRequest { int32 page_size = 1; string page_token = 2; }
message ListWorkspaceTransfersResponse { repeated WorkspaceTransfer transfers = 1; string next_page_token = 2; }
enum WorkspacePhase {
  WORKSPACE_PHASE_UNSPECIFIED = 0; PENDING = 1; PROVISIONING = 2; INITIALIZING = 3; RUNNING = 4;
  STOPPING = 5; STOPPED = 6; ARCHIVING = 7; ARCHIVED = 8; RESTORING = 9; FAILED = 10;
  DELETING = 11; DELETED = 12; PURGED = 13;
}
enum DesiredState { DESIRED_STATE_UNSPECIFIED = 0; DESIRED_RUNNING = 1; DESIRED_STOPPED = 2; DESIRED_DELETED = 3; DESIRED_ARCHIVED = 4; /* 0.3.9：由停止超时计时器、ArchiveWorkspace 与管理员操作经 WorkspaceCommands.Archive 写入；0.4.0：管理员操作可对运行中与保留卷的 FAILED 工作空间写入 */ }
message Condition { string type = 1; ConditionStatus status = 2; string reason = 3; string message = 4; google.protobuf.Timestamp last_transition_time = 5; }
message WorkspaceInstance { string id = 1; string cluster_id = 2; InstancePhase phase = 3; google.protobuf.Timestamp started_at = 4; google.protobuf.Timestamp stopped_at = 5; string stop_reason = 6; string shard_id = 7; /* 创建时写入、不可变（INV-WS-005，0.3.6 补入领域模型与表） */ }
message WorkspaceEvent { string workspace_id = 1; EventType type = 2; Workspace workspace = 3; google.protobuf.Timestamp time = 4; }  // type: SNAPSHOT | PHASE_CHANGED | CONDITION_CHANGED | PORT_CHANGED | DELETED
message StopWorkspaceRequest { string workspace_id = 1; reserved 2; /* 0.3.7 删除 force："跳过优雅期"与禁止绕过节点确认的强制删除矛盾且无需求引用（REL-046） */ }
message StartWorkspaceRequest { string workspace_id = 1; RecoverySource recovery_source = 2; /* 0.3.6 */ }
message RecoverySource { oneof source { string snapshot_id = 1; /* 该工作空间某个 READY 快照（T25） */ bool empty = 2; /* 以空卷重新开始（T18；不按 source 重新拉取代码，REL-073） */ } }
message PortExposure { string workspace_id = 1; int32 port = 2; Visibility visibility = 3; string name = 4; string protocol = 5; bool discovered = 6; string url = 7; }
enum Visibility { VISIBILITY_UNSPECIFIED = 0; PRIVATE = 1; TEAM = 2; }   // 0.3.0 删除 PUBLIC (C-016, ADR-0012)
```

REST 别名：

| 方法 | 路径 |
|---|---|
| POST | `/api/v1/workspaces` |
| GET | `/api/v1/workspaces?teamId=&phase=` |
| GET / PATCH / DELETE | `/api/v1/workspaces/{id}` |
| POST | `/api/v1/workspaces/{id}:start` / `:stop` / `:restore` / `:keepalive` / `:archive` / `:cancel-archive`（0.3.9）/ `:send`（0.4.0） |
| PATCH | `/api/v1/workspaces/{id}/settings`（0.3.9） |
| POST | `/api/v1/workspace-transfers/{id}:receive` / `:cancel` / `:decline`；GET `/api/v1/me/workspace-transfers`（0.4.0） |
| POST | `/api/v1/admin/workspaces/{id}:retry-archive`、`/api/v1/admin/shards/{id}:archive-workspaces`（0.3.9）、`/api/v1/admin/shards/{id}:purge-deleted-workspaces`（0.4.0） |
| GET | `/api/v1/admin/shards/{id}/workspaces?blocker=`（0.4.0） |
| GET | `/api/v1/workspaces/{id}/events`（SSE） |
| GET | `/api/v1/workspaces/{id}/logs?follow=true` |
| GET / POST | `/api/v1/workspaces/{id}/snapshots` |
| GET / POST | `/api/v1/workspaces/{id}/ports` ；PATCH `/ports/{port}` |
| GET / PUT / DELETE | `/api/v1/me/envvars`、`/api/v1/teams/{teamId}/envvars`、`/api/v1/projects/{projectId}/envvars`（0.3.9 按作用域拆分） |
| GET / POST | `/api/v1/admin/workspace-classes` |

## 2. 内部接口（Go）

```go
// 期望状态的唯一写入口（0.3.6，ARCH-023）：API 处理器、计时器、tenancy/identity 事件处理、管理员操作与强制退役都只经此写 desiredState；
// 每次写入 generation+1 并 CAS；系统写入的审计 actor 为 SYSTEM 并带 reason。
// 命令 × 当前 (phase, desiredState) 的完整结果矩阵见 spec §10（0.4.0，REL-067）：系统路径不得依赖幂等命令改变状态
type WorkspaceCommands interface {
    Start(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, recovery *RecoverySource) (Workspace, error)   // 解析有效 class/IDE；清除 ArchiveFailed(RetryExhausted)、archive_attempts=0；0.4.0：管理员归档待定时 ErrAdminArchivePending；从 STOPPED 启动时清除 EndpointChanged
    Stop(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason StopReason) (Workspace, error)   // 期望已是 STOPPED/ARCHIVED 时不改变任何状态（spec §10）
    Delete(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64) (Workspace, error)
    // 守卫：所绑定 Cluster 的 Provider snapshot 能力与 Cluster snapshotStoreId；默认只接受 phase=STOPPED ∧ desired=STOPPED；
    // reason=AdminRequested 时另接受保留卷的 FAILED（非 ShardLost/ClusterLost，T27），以及 opts.StopRunning 时的 PROVISIONING/INITIALIZING/RUNNING（先停止，T8 → T12）；
    // 写 desiredState=ARCHIVED、archive_reason、archive_attempts=0 与 ArchivePending
    Archive(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason ArchiveReason, opts ArchiveOptions) (Workspace, error)
    // desired=ARCHIVED → STOPPED，写 archive_timer_reset_at、清 ArchivePending；
    // reason=User|Pinned：只在 phase=STOPPED；archive_reason ∈ {AdminRequested, AdminRetry} 时只有 platform-admin 的 User 取消被接受，否则 ErrAdminArchivePending；archive_attempts=0；
    // reason=RetryExhausted（SYSTEM，T14）：只在 phase=STOPPED；保留 archive_attempts（诊断值），ArchiveFailed 的 reason 置 RetryExhausted（0.4.0，REL-067）；
    // reason=ShardLost|ClusterLost（SYSTEM，ShardLossHandler）：任何 phase（含 ARCHIVING 与停止后归档中的运行态）（0.4.0，REL-067）
    CancelArchive(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason CancelReason) (Workspace, error)
    Restore(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64) (Workspace, error)   // 0.3.8（ARCH-060，T21）：守卫保留期、配额与卷存在；0.4.0：purge_requested_at 非空 → RESTORE_WINDOW_EXPIRED；写 desiredState=STOPPED 或 ARCHIVED 并清除 deletedAt
    UpdateSettings(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, settings WorkspaceSettings) (Workspace, error)   // 0.3.9（FR-WS-024）：只在 phase ∈ {STOPPED, ARCHIVED} ∧ desired = phase；generation+1，期望状态不变；0.4.0：actor ≠ owner 时 env_overrides 受受限名单约束
    Purge(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, reason PurgeReason) (Workspace, error)   // 0.4.0（用户裁决 2）：只对仍持有卷的 DELETED；写 purge_requested_at，GC 执行 T22
    Transfer(ctx context.Context, actor db.Actor, wsID string, expectedGeneration int64, toUserID string) (Workspace, error)   // 0.4.0：ReceiveWorkspace 与 memberRemovalPolicy=TRANSFER_TO_OWNER 共用；要求 phase ∈ {STOPPED, ARCHIVED} ∧ desired = phase；清空 env_overrides；同一事务经 iam.RevocationWriter 写 WORKSPACE 撤销条目
    // 批量系统命令：每个工作空间一个短事务（db.BatchRunner，用户裁决 4）
    StopAllForTeam(ctx context.Context, teamID string, reason StopReason) ([]db.BatchItemResult, error)
    StopAllForUser(ctx context.Context, userID string, reason StopReason) ([]db.BatchItemResult, error)
    ApplyMemberRemoval(ctx context.Context, teamID, userID string, policy tenancy.MemberRemovalPolicy, source tenancy.MembershipSource) ([]db.BatchItemResult, error)   // source=IDP_MAPPING 时 DELETE 按 STOP 执行
}
type ArchiveOptions struct {
    StopRunning bool   // 只对 reason=AdminRequested 有效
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
    StopAdminArchive          StopReason = "AdminArchive"           // 0.4.0：管理员的停止后归档（T8 的 condition AutoStopped reason）
    StopShardLost             StopReason = "ShardLost"
    StopClusterLost           StopReason = "ClusterLost"
)   // 0.3.9 删除 ShardDrain、ClusterDrain（排空不再停止工作空间）；0.4.0 删除 ArchiveRetryExhausted（改经 CancelArchive(RetryExhausted)，REL-067）
type ArchiveReason string
const (
    ArchiveStoppedTimeout ArchiveReason = "StoppedTimeout"
    ArchiveUserRequested  ArchiveReason = "UserRequested"
    ArchiveAdminRequested ArchiveReason = "AdminRequested"
    ArchiveAdminRetry     ArchiveReason = "AdminRetry"
)   // 0.3.9 删除 ShardDrain
type CancelReason string
const (
    CancelUser           CancelReason = "User"
    CancelPinned         CancelReason = "Pinned"           // owner 本人 pinned=true 或 T12 的 pinned 复核（actor SYSTEM；只在固定者为 owner 时）
    CancelRetryExhausted CancelReason = "RetryExhausted"   // 0.4.0（REL-067）：T14 重试耗尽
    CancelShardLost      CancelReason = "ShardLost"        // 0.4.0（REL-067）：ShardLossHandler
    CancelClusterLost    CancelReason = "ClusterLost"
)
type PurgeReason string
const PurgeAdminEarly PurgeReason = "AdminEarlyPurge"   // 0.4.0
var ErrAdminArchivePending = errors.New("workspace: admin-requested archive is pending")   // 映射为 409 ADMIN_ARCHIVE_PENDING
// Workspace、RecoverySource、WorkspaceSettings 为 §1 的 proto 消息（生成代码），命令直接使用

// workspace 实现的回调接口（定义在发起方，ADR-0020）：
//   runtime.RuntimeEventSink（卷事件部分经组装层的组合适配器交给 storage）、runtime.ShardLossHandler（spec §5.6；只写期望状态）
//   tenancy.WorkspaceUsageCounter、tenancy.ClassCatalogReader、tenancy.WorkspaceImpactReader（0.4.0）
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

消费者与类别见 db spec §4.3 的登记表（0.4.0）。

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
| `workspace.transfer.sent` / `.received` / `.cancelled` / `.declined` / `.expired`（0.4.0） | `{transferId, workspaceId, teamId, fromUserId, toUserId}` |
| `route.upsert` / `route.delete` | `{workspaceId, clusterId, shardId, endpoint{host, port}, mode, ports[{port, visibility}], teamId, ownerUserId}`（server 只把它推送给 `shardId` 对应 Gateway） |
| `usage.workspace.started` / `usage.workspace.stopped` | `{workspaceId, teamId, userId, classId, clusterId, shardId, at}`（`shardId` 0.3.6，取自实例） |

0.3.9 删除 0.3.8 的 `workspace.drain.notified`（排空不再产生通知，用户裁决）。

## 4. Supervisor 协议中控制面侧的语义（与 runtime/interfaces.md 的 `SupervisorService` 对应）

| 消息 | 方向 | 控制面处理 |
|---|---|---|
| `Register{instanceId, supervisorVersion, identityProof}` | Supervisor → Agent（Agent 经 `VerifyInstancePeer` 校验并核对 Shard 归属）→ controller | `PROVISIONING → INITIALIZING`；经 Agent 在内存中下发 `InstanceSpec`（0.3.6 删除 0.3.1 之前残留的 `token` 字段：Pod 中不预置任何 token，ADR-0016）；0.4.0（REL-073）：`InstanceSpec.source` 只在 `content_initialized_at` 为空时携带仓库来源，否则为 `NONE`（已初始化，不再拉取） |
| `ReportConfig{rawConfigYaml}` | ↑ | Config Resolver 合并 → 下发 `ResolvedConfig`；非法 → `ConfigWarning` |
| `Status{contentReady, tasks[], ideReady, ports[]}` | ↑ | `contentReady` 且 `content_initialized_at` 为空 → 同一写回写入 `content_initialized_at`（0.4.0）；`ideReady` → `RUNNING`；端口自动发现 upsert `discovered=true` |
| `Heartbeat{lastActivityAt, activeSessions{ide, ssh, tunnel}}` | ↑ | 更新 `last_activity_at` |
| `Log{stream, line}` | ↑ | 写 `workspace_events`（节流/截断） |
| `Notify{level, title, message, actions[]}` | controller（所绑定 Shard 的租约持有者）→ Agent → Supervisor | IDE 内通知（FR-OBS-008）：倒计时提醒由持有者直接发出；其他事件经 `IDENotificationQueue` 排队，由持有者投递（0.3.7，ARCH-044） |
| `Shutdown{gracePeriod, reason}` | ↓ | 配合 StopInstance |

## 5. 错误码

`WORKSPACE_BUSY`, `WORKSPACE_NOT_FOUND`, `WORKSPACE_CLASS_NOT_ALLOWED`, `WORKSPACE_CLASS_DEPRECATED`, `IDE_NOT_AVAILABLE`, `QUOTA_EXCEEDED`, `NO_CLUSTER_AVAILABLE`, `AGENT_UNAVAILABLE`（0.3.4 取代 `CLUSTER_UNAVAILABLE`：所绑定 Shard 的 Agent 失联，ADR-0018；术语待 OQ-048 确认）, `MAINTENANCE_MODE`, `TEAM_ARCHIVED`, `RECOVERY_SOURCE_REQUIRED`（0.3.6）, `VOLUME_STILL_ATTACHED`（0.3.6；0.3.7 起适用于所有复用卷的启动）, `RESTORE_SOURCE_UNAVAILABLE`（0.3.7）, `ENV_VAR_NAME_RESTRICTED`（0.3.7）, `WORKSPACE_NOT_STOPPED`（0.3.9：立即归档、管理员归档、设置修改与所有权接收要求已停止）, `ARCHIVE_UNAVAILABLE`（0.3.9：所绑定 Cluster 不具备归档前提）, `NO_PENDING_ARCHIVE`（0.3.9）, `SHARD_NOT_DRAINING`（0.3.9：`ArchiveShardWorkspaces`、`PurgeShardDeletedWorkspaces` 只接受 `DRAINING` 的 Shard）, `WORKSPACE_CLASS_NOT_SUPPORTED`（0.3.9：有效 class 不被所绑定 Cluster 的 Provider 支持）, `WORKSPACE_CLASS_IN_USE`（0.3.9：删除被引用或未弃用的 class）, `ADMIN_ARCHIVE_PENDING`（0.4.0：管理员发起的归档待定，owner 不能取消或启动）, `PURGE_CONFIRMATION_REQUIRED`（0.4.0）, `WORKSPACE_TRANSFER_PENDING`、`WORKSPACE_TRANSFER_NOT_PENDING`、`WORKSPACE_TRANSFER_EXPIRED`、`WORKSPACE_TRANSFER_STALE`、`WORKSPACE_TRANSFER_NOT_RECIPIENT`、`WORKSPACE_TRANSFER_RECIPIENT_INVALID`（0.4.0）, `INVALID_CONTEXT_URL`, `PINNED_LIMIT_EXCEEDED`, `RESTORE_WINDOW_EXPIRED`；0.3.9 删除 0.3.8 的 `SHARD_DRAINING`（排空归档删除）。`WORKSPACE_CLASS_DEPRECATED` 的 `details.source ∈ {REQUEST, TEAM_DEFAULT, PROJECT}`（0.3.9，PR-044）；`WORKSPACE_CLASS_NOT_SUPPORTED` 与由有效 class 引起的 `QUOTA_EXCEEDED` 的 `details.source ∈ {SETTINGS, PROJECT, TEAM_DEFAULT, PLATFORM_DEFAULT}` 并带 `details.sourceId`（0.4.0，PR-055），控制台据此提示联系对应的管理员。0.3.0 删除 `WORKSPACE_NAME_TAKEN`（name 不唯一，OQ-013）与 `PUBLIC_PORTS_DISABLED`（`Visibility` 不再含 `PUBLIC`，请求中出现非法取值即 `INVALID_ARGUMENT`，ADR-0012）。
