# 子系统接口：存储与快照（storage）

| 项目 | 值 |
|---|---|
| 标题 | storage 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.3 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md) |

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
service SnapshotStoreAdminService {   // perm: storage.read（ListSnapshotStores）/ storage.manage（其余）（FR-TEN-020）
  rpc ListSnapshotStores(...) returns (...);
  rpc CreateSnapshotStore(CreateSnapshotStoreRequest) returns (SnapshotStore);   // ValidateConfig + Health
  rpc UpdateSnapshotStore(...) returns (SnapshotStore);
  rpc DeleteSnapshotStore(...) returns (google.protobuf.Empty);                   // 无引用快照与 Cluster
  rpc TestSnapshotStore(...) returns (TestResult);
}
service StorageUsageService {
  rpc GetTeamStorageUsage(GetTeamStorageUsageRequest) returns (TeamStorageUsage); // perm: usage.team.read / quota.read
}
service OrphanVolumeAdminService {   // perm: storage.read（ListOrphanVolumes）/ storage.manage（其余）（FR-TEN-020）；FR-STO-008, SM-OrphanVolume
  rpc ListOrphanVolumes(ListOrphanVolumesRequest) returns (ListOrphanVolumesResponse);   // filter: cluster_id, classification, status
  rpc RetainOrphanVolume(OrphanVolumeActionRequest) returns (OrphanVolume);             // → RETAINED
  rpc UnretainOrphanVolume(OrphanVolumeActionRequest) returns (OrphanVolume);           // 仅 KNOWN_DELETED / UNKNOWN_OLD → DETECTED；否则 FAILED_PRECONDITION/ORPHAN_NOT_ELIGIBLE
  rpc DeleteOrphanVolumeNow(DeleteOrphanVolumeNowRequest) returns (OrphanVolume);       // 任意分类；必须 confirm=true 与 reason；遵守 snapshotBeforeDelete
  rpc SetOrphanGCPaused(SetOrphanGCPausedRequest) returns (OrphanGCState);              // 按 Cluster 暂停/恢复
  rpc ConfirmOrphanDeletion(ConfirmOrphanDeletionRequest) returns (OrphanGCState);      // 解除批量阈值挂起（本轮）
}
message OrphanVolume {
  string id = 1; string cluster_id = 2; string provider_volume_ref = 3;
  map<string,string> labels = 4;          // volume_id / workspace_id / team_id（线索，未经校验）
  int64 size_bytes = 5; OrphanClassification classification = 6; OrphanVolumeStatus status = 7;
  google.protobuf.Timestamp first_seen_at = 8; google.protobuf.Timestamp last_seen_at = 9; google.protobuf.Timestamp eligible_at = 10;
  string preserved_object_key = 11; string retained_by = 12; string reason = 13;
}
enum OrphanClassification { ORPHAN_CLASSIFICATION_UNSPECIFIED = 0; KNOWN_DELETED = 1; UNKNOWN_OLD = 2; UNKNOWN_NEW = 3; CONFLICT = 4; }
enum OrphanVolumeStatus { ORPHAN_VOLUME_STATUS_UNSPECIFIED = 0; DETECTED = 1; RETAINED = 2; DELETING = 3; DELETED = 4; RESOLVED = 5; }
message DeleteOrphanVolumeNowRequest { string id = 1; bool confirm = 2; string reason = 3; }
message OrphanGCState { string cluster_id = 1; bool paused = 2; string paused_reason = 3; bool held_by_threshold = 4; int32 pending = 5; }
// Snapshot 的用户 API 见 workspace/interfaces.md SnapshotService (门面), 其实现调用本子系统:
message Snapshot {
  string id = 1; string team_id = 2; string workspace_id = 3; string created_by_user_id = 4; SnapshotKind kind = 5; string name = 6;
  SnapshotStatus status = 7; int64 size_bytes = 8; string checksum = 9; bool retain = 10;
  google.protobuf.Timestamp created_at = 11; google.protobuf.Timestamp ready_at = 12; google.protobuf.Timestamp expires_at = 13;
  SnapshotMetadata metadata = 14;   // image, workspace_class_id, ide_id, source
}
enum SnapshotKind { SNAPSHOT_KIND_UNSPECIFIED = 0; USER = 1; ARCHIVE = 2; }
enum SnapshotStatus { SNAPSHOT_STATUS_UNSPECIFIED = 0; CREATING = 1; READY = 2; FAILED = 3; DELETING = 4; DELETED = 5; }
```

REST：`GET/POST /api/v1/admin/snapshot-stores`、`GET /api/v1/teams/{teamId}/storage-usage`、`GET /api/v1/admin/orphan-volumes?clusterId=`、`POST /api/v1/admin/orphan-volumes/{id}:retain|:unretain|:delete-now`、`PUT /api/v1/admin/clusters/{clusterId}/orphan-gc`、`POST /api/v1/admin/clusters/{clusterId}/orphan-gc:confirm`。

## 3. 内部接口（Go）

```go
type SnapshotOrchestrator interface {
    Create(ctx, ws Workspace, kind SnapshotKind, name string, actor Principal) (Snapshot, error)
    // Archiver 使用: 阻塞直到 READY/FAILED 或 ctx 超时
    AwaitReady(ctx, snapshotID string) (Snapshot, error)
    MarkDeleting(ctx, snapshotID string) error
}
type VolumeRegistry interface {
    Create(ctx, ws Workspace, clusterID string, sizeGiB int) (Volume, error)    // 调用 ProviderClient.CreateVolume
    Delete(ctx, volumeID string) error                                         // 守卫 INV-WS-007 由调用方 (Archiver) 保证; 此处二次校验
    OnProviderEvent(ctx, ev runtime.VolumeEvent)
}
type StoreSelector interface {
    ForCluster(ctx, clusterID string) (SnapshotStoreRef, error)
    ClustersWithAccess(ctx, storeID string) ([]string, error)   // Scheduler 用于 RESTORING
}
type StorageUsage interface { Team(ctx, teamID string) (Usage, error) }

// 孤儿卷 GC（controller 内，在持有该 Cluster 租约的副本上运行）
type OrphanVolumeGC interface {
    OnOrphanDetected(ctx, clusterID string, vols []runtime.VolumeSummary) error   // 消费 runtime.orphan.detected{kind=volume}: 登记/分类/RESOLVED
    RunOnce(ctx, clusterID string) (OrphanGCReport, error)                        // 复核 → 阈值 → (保存) → 删除
}
```

## 4. 领域事件

`storage.volume.status.changed{volumeId, workspaceId, clusterId, from, to}`、`storage.snapshot.status.changed{snapshotId, workspaceId, teamId, kind, from, to, sizeBytes?}`、`storage.store.health.changed{storeId, health}`、`storage.gc.completed{deleted, orphans}`、`storage.orphan_volume.status.changed{orphanVolumeId, clusterId, classification, from, to, preservedObjectKey?}`、`storage.orphan_gc.held{clusterId, pending}`。

## 5. 错误码

`SNAPSHOT_IN_PROGRESS`, `SNAPSHOT_NOT_READY`, `SNAPSHOT_EXPIRED`, `STORE_UNAVAILABLE`, `STORE_NOT_ACCESSIBLE_FROM_CLUSTER`, `CHECKSUM_MISMATCH`, `VOLUME_IN_USE`, `QUOTA_EXCEEDED{field: maxSnapshotStorageGiB}`, `ORPHAN_NOT_ELIGIBLE`, `ORPHAN_CONFIRMATION_REQUIRED`, `ORPHAN_GC_PAUSED`.
