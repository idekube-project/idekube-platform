# 子系统规格：存储与快照（storage）

| 项目 | 值 |
|---|---|
| 标题 | storage 子系统规格 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-STO-*](../../01-requirements/functional-requirements.md#sto-存储与快照), [FR-WS-005/006](../../01-requirements/functional-requirements.md), [state-machines §6-7](../../02-domain/state-machines.md), [invariants INV-STO-*, INV-WS-006/007](../../02-domain/invariants.md), C-011, A-005 |

## 1. 目的

拥有 Volume 与 Snapshot 元数据、SnapshotStore 配置；定义 `storage.snapshotstore.v1` 插件接口；实现快照/归档/恢复的编排（控制面侧）与保留策略/GC；数据面传输由 runtime Agent 执行。实现 FR-STO-001 ~ FR-STO-007。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| Volume / Snapshot / SnapshotStore 元数据与状态机 | 创建 PVC 等具体操作（runtime Provider） |
| 快照编排：选择 Store、生成 objectKey、调用 Provider ExecSnapshot、校验 checksum、写 READY | 打包与上传本身（Agent / Supervisor） |
| 归档/恢复编排（配合 workspace Archiver） | 决定何时归档（workspace 子系统 Timer） |
| 保留策略、过期、孤儿对象 GC | 对象存储本身的运维 |
| 存储用量聚合（卷 GiB、快照 bytes）供配额与计量 | 计费 |
| `SnapshotStore` 插件接口与 S3 内置实现（含 presign） | — |

**宿主进程**：server（API 元数据）、controller（编排、GC）、agent（数据面：使用同一插件接口的 Put/Get）。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Volume Registry | Volume 记录、与 Provider 事件同步 |
| Snapshot Orchestrator | 创建快照流程；RUNNING（Supervisor 执行）vs STOPPED（辅助 Job 执行）的路径选择 |
| Store Registry | SnapshotStore 配置、健康、按 Cluster/Region 选择 |
| Retention & GC | 过期扫描、孤儿对象列举比对、删除 |
| Usage Aggregator | 每 Team 卷/快照用量物化视图（每 5 min） |
| S3 Store Plugin | AWS SDK v2；支持 path-style、自定义 endpoint（MinIO）、SSE-S3/KMS；multipart 上传 |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `volumes` | id, workspace_id, cluster_id, provider_volume_ref, size_gib, status, last_attached_instance_id, created_at, deleted_at | `UNIQUE(workspace_id) WHERE status <> 'DELETED'` (INV-STO-001) |
| `snapshots` | id, team_id, workspace_id, created_by_user_id, kind, name, status, store_id, object_key, size_bytes, checksum, compression, source_instance_id, metadata jsonb, retain, expires_at, created_at, ready_at, deleted_at | `INDEX(team_id, workspace_id)`, `INDEX(status, expires_at)` |
| `snapshot_stores` | id, type, region, config_enc, health, is_default, created_at | — |
| `storage_usage` (物化) | team_id, volume_gib, snapshot_bytes, observed_at | — |

## 5. 功能细节

### 5.1 快照流程（FR-WS-005, FR-STO-002）

```
CreateSnapshot(ws, name, kind):
  1. 校验 phase ∈ {RUNNING, STOPPED}; 配额 Reserve(SNAPSHOT) (估算 = 卷已用量, 来自最近 Status)
  2. store := cluster.snapshotStoreId ?? default; objectKey := snapshots/<teamId>/<workspaceId>/<snapshotId>.tar.zst
  3. INSERT snapshots(CREATING, expires_at = now + retention)
  4. ProviderClient.ExecSnapshot{snapshotId, volumeId, instanceId(若 RUNNING), target{storeRef, objectKey, config(解密)}}
     - RUNNING: Agent 把命令转给 Supervisor: sync → tar --exclude .idekube/cache → zstd → 流式 multipart 上传
     - STOPPED: Agent 创建辅助 Job 挂载 PVC 执行同样逻辑
  5. 收到 SnapshotEvent{completed, checksum, size} → Stat(objectKey) 校验存在且 size 匹配 → READY
  6. 失败/超时 30m → FAILED; 删除半成品对象 (best effort)
```

不包含在快照中：`persistentDir/.idekube/cache`、`node_modules`? **不排除**（用户期望完整恢复；大小由配额约束）[Assumption]。

### 5.2 归档/恢复（FR-WS-006, FR-STO-003）

- 归档 = `kind: ARCHIVE` 快照（`retain=true` 直到被新归档替代或工作空间 PURGED；不计用户快照配额但计 `maxSnapshotStorageGiB` [Assumption]）→ READY 后由 workspace Archiver 调用 `DeleteVolume`（INV-WS-007）。
- 恢复 = `CreateVolume`（目标 Cluster）→ `RestoreVolume{source}`（辅助 Job 下载解包，校验 checksum）→ 写 marker `/.idekube/restored-from=<snapshotId>` → Volume READY。
- 跨 Cluster 恢复要求目标 Cluster 的 Agent 能访问该 Store（Cluster 配置 `snapshotStoreId` 相同或 Store 标记 `global`）。

### 5.3 保留与 GC（FR-STO-005）

| 规则 | 值（默认，[Assumption]） |
|---|---|
| 用户快照保留 | 90 天（`expires_at`），`retain=true` 不过期 |
| 归档快照 | 工作空间 PURGED 时删除；新的归档 READY 后旧归档标记 `expires_at = now + 7d` |
| FAILED 快照 | 24 h 后 GC |
| 孤儿对象（Store 中有、DB 无） | 列举 `snapshots/` 前缀，比对，> 24 h 删除 |
| GC 周期 | 1 h |

### 5.4 用量（FR-STO-006）

- 卷：`sum(size_gib) GROUP BY team_id WHERE status=READY`（配额用 `maxStorageGiB`）。
- 快照：`sum(size_bytes) WHERE status=READY`（`maxSnapshotStorageGiB`）。
- 推送 UsageRecord（kind=VOLUME/SNAPSHOT）给 observability Usage Meter 每小时。

## 6. 配置项

```yaml
storage:
  snapshot:
    compression: zstd          # zstd | gzip | none
    zstdLevel: 3
    timeout: 30m
    userRetention: 2160h       # 90d
    failedRetention: 24h
    excludePaths: [".idekube/cache"]
  gc: { interval: 1h, orphanGracePeriod: 24h }
  stores:
    - id: s3-eu
      type: s3
      region: eu-central-1
      isDefault: true
      config:
        endpoint: https://s3.eu-central-1.amazonaws.com   # MinIO: http://minio.svc:9000
        bucket: idekube-snapshots
        prefix: ""
        pathStyle: false
        accessKeyId: ${env:S3_AK}
        secretAccessKey: ${env:S3_SK}
        sse: aws:kms                                    # none | AES256 | aws:kms
        kmsKeyId: arn:aws:kms:...
        multipartPartSizeMiB: 64
```

## 7. 依赖

runtime（ProviderClient、Agent 数据面）、workspace（Archiver 调用、phase 守卫）、tenancy（配额）、crypto（config 加密）、plugin-framework（store 插件）、observability。

## 8. 生命周期

- 启动：加载 stores、健康检查（`HeadBucket`）；不健康 → `health=UNHEALTHY`，依赖它的 Cluster → `DEGRADED`。
- 运行：GC、用量聚合、健康检查（每 60 s）。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 上传失败 | Snapshot FAILED；RUNNING 工作空间不受影响；ARCHIVING 回退 STOPPED（INV-WS-007） |
| checksum 不匹配 | FAILED + 删除对象 + 告警 |
| 恢复失败 | RESTORING → ARCHIVED；半成品卷删除 |
| Store 不可达 | 新快照拒绝 `STORE_UNAVAILABLE`；GC 暂停 |
| 卷删除失败（归档后） | 工作空间仍 ARCHIVED，Volume `DELETING` 重试；指标 |

## 10. 并发规则

- 同一 Workspace 同时最多一个 `CREATING` 快照（部分唯一索引）。
- GC 列举与新建对象可能竞争：仅删除 `LastModified < now - orphanGracePeriod` 的孤儿。

## 11. 可观测性

`idekube_snapshots_total{kind, status}`、`idekube_snapshot_bytes_total{team_id?}`、`idekube_snapshot_duration_seconds{kind, outcome}`、`idekube_snapshot_throughput_bytes_per_second`、`idekube_volumes_total{status}`、`idekube_volume_gib_total`、`idekube_snapshot_store_health{store_id}`、`idekube_storage_gc_deleted_total{kind}`、`idekube_storage_orphans_total`。

审计：`snapshot.created|ready|failed|deleted`、`workspace.archived|restored`（与 workspace 共用）、`snapshot_store.created|updated|deleted`。

## 12. 验收标准（指针）

AC-STO-*、FS-015/016。
