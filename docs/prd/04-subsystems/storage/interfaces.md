# 子系统接口：存储与快照（storage）

| 项目 | 值 |
|---|---|
| 标题 | storage 子系统接口 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [spec.md](spec.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md) |

> 0.4.0 变更：管理服务的权限写在每个 RPC 的定义行，service 注释不再承载权限（ARCH-076）；`SnapshotMetadata.volume_size_gib`（从归档恢复时按 max(原卷大小, 当时有效 class 的存储) 建卷，PR-055）。
> 0.3.9 变更：补齐 `Usage`、`Volume`、`OrphanGCReport`，`SnapshotStoreRef` 改为 `runtime.SnapshotStoreRef`，`OnOrphanDetected` 改收生成的事件消息（ARCH-066、ARCH-071 (3)）；`GetTeamStorageUsage` 只声明 `usage.team.read`（每个 RPC 一个权限）。
> 0.3.8 变更：`VolumeRegistry.Delete` 改为 `MarkDeleting`（在调用方事务中先写意图，T13 先写意图再删卷，REL-053）。

> 0.3.7 变更：`SnapshotOrchestrator.Create` 与 `VolumeRegistry.Create` 改为接收 storage 自己的值类型 `WorkspaceBinding`，不再引用 workspace 的 `Workspace`（ADR-0020 补充 0.3.7，ARCH-043 (b)）；`MarkLost` 按来源状态确定目标状态，由 T24 的协调器调用（ARCH-045、ARCH-051）。

> 0.3.6 变更（同步 ADR-0018 的按 Shard 模型，ARCH-026）：`OrphanVolume`、`OrphanGCState`、孤儿卷管理 API 与 `OrphanVolumeGC` 以 Shard 为单元；`VolumeRegistry.Create` 在调用方事务中执行并携带 `shardID`；事件携带 `shardId`；新增回调接口 `WorkspaceReader`（ADR-0020）。插件宿主增加 server（ADR-0007 补充 0.3.6）。

## 1. 插件接口 `idekube.plugin.snapshotstore.v1`

```protobuf
package idekube.plugin.snapshotstore.v1;

service SnapshotStore {
  rpc Describe(google.protobuf.Empty) returns (StoreDescriptor);        // type, config schema, capabilities{presign, sse, multipart}
  rpc ValidateConfig(ValidateConfigRequest) returns (ValidateConfigResponse);
  rpc Health(HealthRequest) returns (HealthResponse);                    // HeadBucket 等

  rpc Put(stream PutRequest) returns (PutResponse);                      // 首帧 meta{key, content_type, sse}, 后续 chunk; 返回 etag/size
  rpc Get(GetRequest) returns (stream GetResponse);                      // key, range
  rpc Stat(StatRequest) returns (ObjectInfo);                            // size, last_modified, etag, checksum metadata
  rpc Delete(DeleteRequest) returns (google.protobuf.Empty);             // 幂等
  rpc List(ListRequest) returns (stream ObjectInfo);                     // prefix, 分页/流式 (GC 用)

  rpc PresignUpload(PresignRequest) returns (PresignResponse);           // 可选: 让 Supervisor/辅助 Pod 直传, 不经 Agent
  rpc PresignDownload(PresignRequest) returns (PresignResponse);
}
message StoreDescriptor { string type = 1; string config_json_schema = 2; bool supports_presign = 3; bool supports_sse = 4; bool supports_multipart = 5; repeated string interface_versions = 6; }
message PutRequest { oneof body { PutMeta meta = 1; bytes chunk = 2; } }
message PutMeta { google.protobuf.Struct config = 1; string key = 2; string content_type = 3; string sse = 4; string kms_key_id = 5; map<string,string> metadata = 6; }
message ObjectInfo { string key = 1; int64 size = 2; google.protobuf.Timestamp last_modified = 3; string etag = 4; map<string,string> metadata = 5; }
```

契约：`config` 每次传入（宿主解密）；插件不持久化；`Delete` 对不存在对象返回成功；`List` 必须支持 ≥ 10 万对象的前缀流式返回。

## 2. 公共 API `idekube.storage.v1`

```protobuf
service SnapshotStoreAdminService {   // FR-TEN-020；0.4.0 起权限写在每个 RPC 的定义行（ARCH-076）
  rpc ListSnapshotStores(ListSnapshotStoresRequest) returns (ListSnapshotStoresResponse);   // perm: storage.read
  rpc CreateSnapshotStore(CreateSnapshotStoreRequest) returns (SnapshotStore);   // perm: storage.manage（不可委派，信任锚）; ValidateConfig + Health
  rpc UpdateSnapshotStore(UpdateSnapshotStoreRequest) returns (SnapshotStore);   // perm: storage.manage
  rpc DeleteSnapshotStore(DeleteSnapshotStoreRequest) returns (google.protobuf.Empty);   // perm: storage.manage ; 无引用快照与 Cluster
  rpc TestSnapshotStore(TestSnapshotStoreRequest) returns (TestSnapshotStoreResponse);   // perm: storage.manage
}
service StorageUsageService {
  rpc GetTeamStorageUsage(GetTeamStorageUsageRequest) returns (TeamStorageUsage); // perm: usage.team.read（0.3.9：每个 RPC 一个权限；配额页的用量另见 tenancy GetQuota）
}
service OrphanVolumeAdminService {   // FR-TEN-020；FR-STO-008, SM-OrphanVolume；0.4.0 起权限写在每个 RPC 的定义行（ARCH-076）
  rpc ListOrphanVolumes(ListOrphanVolumesRequest) returns (ListOrphanVolumesResponse);   // perm: storage.read ; filter: cluster_id, shard_id, classification, status
  rpc RetainOrphanVolume(OrphanVolumeActionRequest) returns (OrphanVolume);             // perm: storage.manage ; → RETAINED
  rpc UnretainOrphanVolume(OrphanVolumeActionRequest) returns (OrphanVolume);           // perm: storage.manage ; 仅 KNOWN_DELETED / UNKNOWN_OLD → DETECTED；否则 FAILED_PRECONDITION/ORPHAN_NOT_ELIGIBLE
  rpc DeleteOrphanVolumeNow(DeleteOrphanVolumeNowRequest) returns (OrphanVolume);       // perm: storage.manage ; 任意分类；必须 confirm=true 与 reason；遵守 snapshotBeforeDelete
  rpc SetOrphanGCPaused(SetOrphanGCPausedRequest) returns (OrphanGCState);              // perm: storage.manage ; 按 Shard 暂停/恢复（0.3.6）
  rpc ConfirmOrphanDeletion(ConfirmOrphanDeletionRequest) returns (OrphanGCState);      // perm: storage.manage ; 解除该 Shard 的批量阈值挂起（本轮）
}
message OrphanVolume {
  string id = 1; string cluster_id = 2; string provider_volume_ref = 3;
  map<string,string> labels = 4;          // volume_id / workspace_id / team_id / shard_id（线索，未经校验）
  string shard_id = 14;                   // 0.3.6：上报该卷的 Shard（ADR-0018）
  int64 size_bytes = 5; OrphanClassification classification = 6; OrphanVolumeStatus status = 7;
  google.protobuf.Timestamp first_seen_at = 8; google.protobuf.Timestamp last_seen_at = 9; google.protobuf.Timestamp eligible_at = 10;
  string preserved_object_key = 11; string retained_by = 12; string reason = 13;
}
enum OrphanClassification { ORPHAN_CLASSIFICATION_UNSPECIFIED = 0; KNOWN_DELETED = 1; UNKNOWN_OLD = 2; UNKNOWN_NEW = 3; CONFLICT = 4; }
enum OrphanVolumeStatus { ORPHAN_VOLUME_STATUS_UNSPECIFIED = 0; DETECTED = 1; RETAINED = 2; DELETING = 3; DELETED = 4; RESOLVED = 5; }
message DeleteOrphanVolumeNowRequest { string id = 1; bool confirm = 2; string reason = 3; }
message OrphanGCState { string cluster_id = 1; bool paused = 2; string paused_reason = 3; bool held_by_threshold = 4; int32 pending = 5; string shard_id = 6; /* 0.3.6：状态按 Shard */ }
message SetOrphanGCPausedRequest { string shard_id = 1; bool paused = 2; string reason = 3; }
message ConfirmOrphanDeletionRequest { string shard_id = 1; string reason = 2; }
// Snapshot 的用户 API 见 workspace/interfaces.md SnapshotService (门面), 其实现调用本子系统:
message Snapshot {
  string id = 1; string team_id = 2; string workspace_id = 3; string created_by_user_id = 4; SnapshotKind kind = 5; string name = 6;
  SnapshotStatus status = 7; int64 size_bytes = 8; string checksum = 9; bool retain = 10;
  google.protobuf.Timestamp created_at = 11; google.protobuf.Timestamp ready_at = 12; google.protobuf.Timestamp expires_at = 13;
  SnapshotMetadata metadata = 14;   // image, workspace_class_id, ide_id, source, volume_size_gib（0.4.0：创建快照时卷的大小，恢复建卷时取 max(该值, 当时有效 class 的存储)，PR-055）
}
enum SnapshotKind { SNAPSHOT_KIND_UNSPECIFIED = 0; USER = 1; ARCHIVE = 2; }
enum SnapshotStatus { SNAPSHOT_STATUS_UNSPECIFIED = 0; CREATING = 1; READY = 2; FAILED = 3; DELETING = 4; DELETED = 5; }
```

REST：`GET/POST /api/v1/admin/snapshot-stores`、`GET /api/v1/teams/{teamId}/storage-usage`、`GET /api/v1/admin/orphan-volumes?clusterId=&shardId=`、`POST /api/v1/admin/orphan-volumes/{id}:retain|:unretain|:delete-now`、`PUT /api/v1/admin/shards/{shardId}/orphan-gc`、`POST /api/v1/admin/shards/{shardId}/orphan-gc:confirm`。

## 3. 内部接口（Go）

```go
type SnapshotOrchestrator interface {
    Create(ctx, tx db.Tx, ws WorkspaceBinding, kind SnapshotKind, name string, actor db.Actor) (Snapshot, error)   // 0.3.7：值类型；归档时在 reconcile 的 phase 写回事务中调用（T12）
    // Archiver 使用: 阻塞直到 READY/FAILED 或 ctx 超时
    AwaitReady(ctx, snapshotID string) (Snapshot, error)
    MarkDeleting(ctx, snapshotID string) error
}
type VolumeRegistry interface {
    Create(ctx, tx db.Tx, ws WorkspaceBinding, sizeGiB int) (Volume, error)    // 0.3.6：在 workspace 的调度/恢复事务中插入 CREATING 记录（ARCH-028）；CreateVolume 命令在事务提交后由 Reconciler 发出；0.3.7：ws 为值类型
    MarkDeleting(ctx context.Context, tx db.Tx, volumeID string) error        // 0.3.8（REL-053，T13 第 1 步）：在 workspace 的写回事务中把 READY 置 DELETING；守卫 INV-WS-007（存在 READY 归档快照或工作空间已 PURGED）此处二次校验；DeleteVolume 由 Reconciler 在提交后以幂等键 volumeId 发出，Provider 确认后经 OnProviderEvent 置 DELETED
    OnProviderEvent(ctx context.Context, ev runtime.VolumeEvent)   // 作为 runtime.RuntimeEventSink 的卷事件部分由组装层注入（0.3.9：VolumeEvent 在 runtime interfaces §2 定义）
    MarkLost(ctx, tx db.Tx, volumeID, reason string) error   // 强制退役后由 global_lease 持有者在 T24 的写回事务中调用（0.3.7，ARCH-045）；目标状态按来源：CREATING → FAILED，READY/DELETING → DELETED（status_reason = ShardLost|ClusterLost，ARCH-051）
}
// storage 自己的值类型（0.3.7，ARCH-043 (b)）：调用方（workspace）填充，storage 不引用 workspace 的类型
type WorkspaceBinding struct { WorkspaceID, TeamID, ClusterID, ShardID string; Phase string /* 只在 WorkspaceReader 返回时填写 */ }
// 回调接口：由 storage 定义、workspace 实现（ADR-0020），孤儿卷分类使用
type WorkspaceReader interface {
    BindingOf(ctx context.Context, volumeID string) (WorkspaceBinding, error)   // {workspaceID, shardID, phase}
    IsPurged(ctx context.Context, workspaceID string) (bool, error)
}
type StoreSelector interface {
    ForCluster(ctx, clusterID string) (runtime.SnapshotStoreRef, error)   // 0.3.9：类型归 runtime（ARCH-066）
    ClustersWithAccess(ctx, storeID string) ([]string, error)   // Scheduler 用于 RESTORING
}
type StorageUsage interface { Team(ctx, teamID string) (Usage, error) }
// 0.3.9（ARCH-066）：值类型
type Usage struct {
    TeamID                 string
    VolumeGiB              float64
    SnapshotBytes          int64
    ObservedAt             time.Time
}
type Volume struct {
    ID, WorkspaceID, ClusterID, ProviderVolumeRef, Status, StatusReason string
    SizeGiB                                                            int
}
type OrphanGCReport struct {
    ShardID                                 string
    Detected, Retained, Deleted, Resolved   int
    HeldByBatchThreshold                    bool
}

// 孤儿卷 GC（controller 内，在持有该 Shard 租约的副本上运行，0.3.6 由 Cluster 改为 Shard）
type OrphanVolumeGC interface {
    OnOrphanDetected(ctx context.Context, ev *runtimev1.OrphanDetected) error   // 0.3.9（ARCH-071 (3)）：参数为 runtime.orphan.detected{kind=volume} 的生成消息类型，不依赖 runtime 的 Go 类型；登记/分类/RESOLVED
    RunOnce(ctx, shardID string) (OrphanGCReport, error)                        // 复核 → 阈值 → (保存) → 删除
}
```

## 4. 领域事件

`storage.volume.status.changed{volumeId, workspaceId, clusterId, shardId, from, to}`、`storage.snapshot.status.changed{snapshotId, workspaceId, teamId, kind, from, to, sizeBytes?}`、`storage.store.health.changed{storeId, health}`、`storage.gc.completed{deleted, orphans}`、`storage.orphan_volume.status.changed{orphanVolumeId, clusterId, shardId, classification, from, to, preservedObjectKey?}`、`storage.orphan_gc.held{clusterId, shardId, pending}`。

## 5. 错误码

`SNAPSHOT_IN_PROGRESS`, `SNAPSHOT_NOT_READY`, `SNAPSHOT_EXPIRED`, `STORE_UNAVAILABLE`, `STORE_NOT_ACCESSIBLE_FROM_CLUSTER`, `CHECKSUM_MISMATCH`, `VOLUME_IN_USE`, `QUOTA_EXCEEDED{field: maxSnapshotStorageGiB}`, `ORPHAN_NOT_ELIGIBLE`, `ORPHAN_CONFIRMATION_REQUIRED`, `ORPHAN_GC_PAUSED`.
