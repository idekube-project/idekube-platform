# 子系统规格：存储与快照（storage）

| 项目 | 值 |
|---|---|
| 标题 | storage 子系统规格 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [FR-STO-*](../../01-requirements/functional-requirements.md#sto-存储与快照), [FR-WS-005/006](../../01-requirements/functional-requirements.md), [state-machines §6-7/§10](../../02-domain/state-machines.md), [invariants INV-STO-*, INV-WS-006/007](../../02-domain/invariants.md), C-011, A-005 |

## 1. 目的

拥有 Volume 与 Snapshot 元数据、SnapshotStore 配置；定义 `storage.snapshotstore.v1` 插件接口；实现快照/归档/恢复的编排（控制面侧）与保留策略/GC（含孤儿卷定期 GC）；数据面传输由 runtime Agent 执行。实现 FR-STO-001 ~ FR-STO-008。

> 0.4.0 变更：快照元数据记录卷大小，从归档恢复时建卷取 max(原卷大小, 当时有效 class 的存储)（PR-055）；归档意图可来自管理员对保留卷的 `FAILED` 工作空间的归档（T27），编排与 T12 相同（用户裁决 2）；提前清除的 `DELETED` 工作空间的卷经 T22 删除（workspace spec §5.5）。
> 0.3.9 变更：归档快照 READY 后删卷无法确认时工作空间保持 `ARCHIVING` 并带 `DeleteUnconfirmed`（与 SM-Workspace T13 一致，REL-064）；归档意图可来自停止超时、立即归档与管理员操作（FR-WS-006），本子系统的编排不变。
> 0.3.8 变更：归档的删卷改为先写意图——快照 `READY` 后在 workspace 的写回事务中经 `VolumeRegistry.MarkDeleting` 把卷置 `DELETING`，提交后再发 `DeleteVolume`，Provider 确认后置 `DELETED`；写回失败时以"归档快照 READY 且卷已 DELETING/DELETED"重新推导为 `ARCHIVED`（SM-Workspace T13，REL-053）。
> 0.3.7 变更：强制退役后的 Volume 记录由 `global_lease` 持有者在 T24 的写回事务中经 `MarkLost` 处置，目标状态按来源确定（`CREATING` → `FAILED`，`READY`/`DELETING` → `DELETED`），两者都归孤儿卷分类的 `KNOWN_DELETED`（ARCH-045、ARCH-051）；归档的 Snapshot 记录由 reconcile 在 `phase=ARCHIVING` 的同一次写回中创建（T12）；内部接口改用值类型 `WorkspaceBinding`（ARCH-043）。
> 0.3.6 变更：快照辅助实例改为主动连接 Agent（ARCH-021 一致性清理，消息定义待 OQ-055）；`volumes` 的唯一谓词排除 `FAILED`，Volume 记录与工作空间绑定同一事务写入（ARCH-028）；孤儿卷分类经 workspace 实现的回调接口 `WorkspaceReader` 读取绑定（ADR-0020，ARCH-031）；强制退役后 Volume 记录按丢失处理（REL-026）。
> 0.3.4 变更（ADR-0018）：孤儿卷 GC 改为按 Shard 执行——在持有该 Shard 租约的 controller 副本上运行、该 Shard 的 Agent 失联时暂停、批量阈值按 Shard 计算、“卷消失 → RESOLVED”只采信所属 Shard 的完整列表；`orphan_volumes` 记录 `shard_id`；缺少或带有失效 shard-id 的卷（UNLABELED/UNOWNED）一律 `CONFLICT` 并保留。
> 0.3.0 变更：依据 OQ-021 裁决（"设置定期的垃圾回收"）新增孤儿卷定期 GC（§5.5，SM-OrphanVolume，INV-STO-005）；SnapshotStore 孤儿对象 GC 增加 DB 高水位保护（INV-STO-003）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| Volume / Snapshot / SnapshotStore 元数据与状态机 | 创建 PVC 等具体操作（runtime Provider） |
| 快照编排：选择 Store、生成 objectKey、调用 Provider ExecSnapshot、校验 checksum、写 READY | 打包与上传本身（Agent / Supervisor） |
| 归档/恢复编排（配合 workspace Archiver） | 决定何时归档（workspace 子系统 Timer） |
| 保留策略、过期、孤儿对象 GC | 对象存储本身的运维 |
| **孤儿卷**的登记、分类、宽限、复核、删除（及可选删除前保存）与管理 API（FR-STO-008） | 孤儿卷的发现（runtime Resync 上报 `runtime.orphan.detected{kind=volume}`）；PVC 删除的具体执行（Provider） |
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
| Orphan Volume GC | 消费孤儿卷上报 → 分类 → `orphan_volumes` 登记 → 宽限 → 复核 → （可选保存）→ 删除；批量阈值与暂停；在持有该 Shard 租约的 controller 副本上执行（0.3.4） |
| Usage Aggregator | 每 Team 卷/快照用量物化视图（每 5 min） |
| S3 Store Plugin | AWS SDK v2；支持 path-style、自定义 endpoint（MinIO）、SSE-S3/KMS；multipart 上传 |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `volumes` | id, workspace_id, cluster_id, provider_volume_ref, size_gib, status, status_reason（如 `ShardLost`，0.3.6）, last_attached_instance_id, created_at, deleted_at | `UNIQUE(workspace_id) WHERE status NOT IN ('DELETED','FAILED')`（INV-STO-001，0.3.6）；行由 workspace 的调度事务插入（`VolumeRegistry.Create(tx, …)`） |
| `snapshots` | id, team_id, workspace_id, created_by_user_id, kind, name, status, store_id, object_key, size_bytes, checksum, compression, source_instance_id, metadata jsonb（0.4.0 含 `volumeSizeGiB`，恢复时建卷取 max(该值, 当时有效 class 的存储)，PR-055）, retain, expires_at, created_at, ready_at, deleted_at | `INDEX(team_id, workspace_id)`, `INDEX(status, expires_at)` |
| `snapshot_stores` | id, type, region, config_enc, health, is_default, created_at | — |
| `storage_usage` (物化) | team_id, volume_gib, snapshot_bytes, observed_at | — |
| `orphan_volumes` | id, cluster_id, shard_id, provider_volume_ref, label_volume_id, label_workspace_id, label_team_id, size_bytes, classification, status, first_seen_at, last_seen_at, eligible_at, deleting_deadline, preserved_object_key, retained_by, reason, updated_at | `UNIQUE(cluster_id, provider_volume_ref) WHERE status NOT IN ('DELETED','RESOLVED')`；`INDEX(cluster_id, status, eligible_at)`；平台级运维记录（非租户资源） |
| `orphan_gc_state` | shard_id PK, cluster_id, paused, paused_by, paused_reason, held_by_threshold, updated_at | 每 Shard 的 GC 暂停/阈值挂起状态（0.3.4 由 Cluster 改为 Shard） |

> `volumes` 行在卷删除后保留（`status=DELETED`），不做硬删除——它们是孤儿卷分类（`KNOWN_DELETED` 与高水位）的依据。

## 5. 功能细节

### 5.1 快照流程（FR-WS-005, FR-STO-002）

```
CreateSnapshot(ws, name, kind):
  1. 校验 phase ∈ {RUNNING, STOPPED}; 配额 Reserve(SNAPSHOT) (估算 = 卷已用量, 来自最近 Status)
  2. store := cluster.snapshotStoreId ?? default; objectKey := snapshots/<teamId>/<workspaceId>/<snapshotId>.tar.zst
  3. INSERT snapshots(CREATING, expires_at = now + retention)
  4. ProviderClient.ExecSnapshot{snapshotId, volumeId, instanceId(若 RUNNING), target{storeRef, objectKey, config(解密)}}
     - RUNNING: Agent 把命令转给 Supervisor: sync → tar --exclude .idekube/cache → zstd → 流式 multipart 上传
     - STOPPED: Agent 创建辅助 Job（`idekube-supervisor snapshot`）挂载 PVC；辅助实例主动连接 Agent 并以投射 token `Register`（与 Supervisor 相同，ADR-0016），通过校验后执行同样逻辑
     - 上传凭据（NFR-SEC-010）：Supervisor 与辅助实例不持有对象存储凭据；Agent 以宿主解密的 store config 调用 `PresignUpload`（multipart 分片）生成短期预签名 URL，经已认证的本地通道（Supervisor 流 / 辅助实例 `Register` 后建立的流）下发，仅内存；消息定义待 OQ-055 第 1 项；Store 不支持预签名时数据流经 Agent 上传。恢复下载同理（`PresignDownload`）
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
| 孤儿对象（Store 中有、DB 无） | 列举 `snapshots/` 前缀，比对，> 24 h 删除；**例外**：对象键中的快照 ID 晚于 DB 快照 ID 高水位（`max(snapshots.id)`）时视为 DB 回滚迹象，不删除、告警（INV-STO-003） |
| 孤儿卷删除前保存的对象（`orphans/` 前缀） | 由 `orphan_volumes.preserved_object_key` 登记；保留 `orphanVolumeGC.preservedRetention`（默认 30 天 [Assumption]）后删除 |
| GC 周期 | 1 h |

### 5.4 用量（FR-STO-006）

- 卷：`sum(size_gib) GROUP BY team_id WHERE status=READY`（配额用 `maxStorageGiB`）。
- 快照：`sum(size_bytes) WHERE status=READY`（`maxSnapshotStorageGiB`）。
- 推送 UsageRecord（kind=VOLUME/SNAPSHOT）给 observability Usage Meter 每小时。

### 5.5 孤儿卷定期 GC（FR-STO-008，SM-OrphanVolume，INV-STO-005）

**定义**：孤儿卷 = Provider 中带本平台管理标记（`managed=true`、cluster-id 为本 Cluster、shard-id 为本 Shard）、但控制面没有与之对应的非 `DELETED` Volume 记录的卷。缺少 shard-id 或 shard-id 不属于任何非 `DECOMMISSIONED` Shard 的卷由 runtime 以 `ownership=unlabeled|unowned` 上报，一律分类为 `CONFLICT`（0.3.4，INV-RT-010）。**卷 ID 高水位（HWM）** = 当前 DB `volumes` 表（含 `DELETED` 行）中最大的 `id`；Volume ID 为时间有序的 ULID，因此可按其时间分量比较先后。

**分类**（每次 Resync 重算）：

```
classify(v):                                  // v = ListVolumes 的一项（含 labels）
  rec := volumes WHERE id = v.labels.volume_id
  if v.labels.volume_id 缺失或不是合法 ULID:            → CONFLICT
  if v.labels.shard_id 缺失或 ≠ 本 Shard:              → CONFLICT     // 0.3.4：不跨 Shard 判定
  if rec 存在 ∧ rec.status ∉ {DELETED, FAILED}:
       if rec.cluster_id = 本 Cluster ∧ workspaceReader.BindingOf(rec.id).shardId = 本 Shard ∧ rec.provider_volume_ref = v.ref: 非孤儿   // 回调接口 WorkspaceReader（ADR-0020）
       else:                                           → CONFLICT
  if rec 存在 ∧ rec.status ∈ {DELETED, FAILED}:         → KNOWN_DELETED   // FAILED 卷来自 CREATING 失败或 T23 解绑，从未承载数据；status_reason=ShardLost 的 DELETED 记录同样归此类
  if workspaceReader.IsPurged(v.labels.workspace_id):    → KNOWN_DELETED
  if time(v.labels.volume_id) ≤ time(HWM):              → UNKNOWN_OLD
  else:                                                 → UNKNOWN_NEW     // DB 很可能从旧备份恢复
```

**流程**（标记 → 宽限 → 复核 → 清除）：

1. 登记：首次发现即写 `orphan_volumes`（`firstSeenAt`、分类、标签线索），审计 `storage.orphan_volume.detected` 并告警；`UNKNOWN_NEW`/`CONFLICT` 直接 `RETAINED`（高优先级告警）。
2. 宽限：`eligibleAt = firstSeenAt + orphanVolumeGracePeriod`（默认 7 天 [Assumption]）；宽限期内每次 Resync 更新 `lastSeenAt` 并重算分类。
3. 复核：GC 周期（默认 1 h [Assumption]）对 `eligibleAt` 已到的 `DETECTED` 记录，在删除前经该 Shard 的 Agent 重新 `ListVolumes`、确认仍为孤儿、`attached=false`，并在 DB 中再次确认无对应记录与分类未变；该 Shard 的 Agent 不是 `CONNECTED` 时本轮跳过。
4. 批量阈值：本轮拟删除数 > max(`maxPendingRatio` × 该 Shard 受管卷数, `maxPendingFloor`)（默认 10% 与 5 个 [Assumption]）→ 该 Shard 本轮不删除，`orphan_gc_state.held_by_threshold=true` 并告警，需持有 `storage.manage` 者（内置角色中仅 platform-admin）确认（`ConfirmOrphanDeletion`）或数量回落。
5. 清除：`DELETING`（截止时间默认 30 min）→ 可选保存（`snapshotBeforeDelete=true` 且 Cluster 有健康 SnapshotStore：`ExecSnapshot` 到 `orphans/<clusterId>/<orphanVolumeId>.tar.zst`，记录 `preserved_object_key`，保存失败则不删除并退避）→ `DeleteVolume`（幂等键 = Provider 卷引用）→ `DELETED`；审计 `storage.orphan_volume.deleted{classification, preservedObjectKey, actor}`。
6. 自动解除：出现对应的非 `DELETED` Volume 记录，或该卷所属 Shard 的完整 `ListVolumes` 中卷已消失 → `RESOLVED`（只采信所属 Shard 的完整列表；Shard 失联时不推进）。

**管理**（`storage.read` / `storage.manage`，FR-TEN-020；内置角色中写权限仅 platform-admin 持有）：可列出孤儿卷、`retain`（排除出 GC）、`unretain`（仅 `KNOWN_DELETED`/`UNKNOWN_OLD`）、`delete-now`（任意分类，需显式确认与理由，审计）、按 Shard 暂停/恢复 GC。备份恢复手册（NFR-OPS-004）要求恢复 DB 后先暂停孤儿卷 GC 再做对账。

**备选与权衡**：

| 方案 | 评估 |
|---|---|
| 不自动删除、仅告警（0.2.0 默认） | 最安全；成本泄漏、依赖人工；用户已否决 |
| 宽限期满即删除，不分类 | 最简单；DB 从旧备份恢复时会删除备份点之后创建的真实工作空间数据，违反 NFR-AVL-006；否决 |
| （选定）分类 + 宽限 + 复核 + 批量阈值 + 可选删除前保存 | 只删除"有证据应删除"的卷；DB 回滚与标签异常不会触发自动删除；代价是实现复杂度与 `volumes` 行不可硬删 |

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
  orphanVolumeGC:                     # FR-STO-008；全部为 [Assumption] 默认值
    enabled: true
    interval: 1h
    gracePeriod: 168h                 # 7d
    maxPendingRatio: 0.1
    maxPendingFloor: 5
    deletingTimeout: 30m
    snapshotBeforeDelete: true        # 需 Cluster 配置 SnapshotStore；无则仅删除并在启动时告警
    preservedRetention: 720h          # 30d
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

runtime（ProviderClient：ListVolumes/DeleteVolume/ExecSnapshot，按 shardId；`runtime.orphan.detected` 事件；Shard 租约；storage 实现 `RuntimeEventSink` 中的卷事件部分）、workspace（Archiver 调用、phase 守卫；storage 定义回调接口 `WorkspaceReader`，由 workspace 实现，孤儿卷分类经它读取绑定与 `PURGED` 状态，ADR-0020）、tenancy（配额）、crypto（config 加密）、plugin-framework（store 插件）、observability。

## 8. 生命周期

- 启动：加载 stores、健康检查（`HeadBucket`）；不健康 → `health=UNHEALTHY`，依赖它的 Shard 置 condition，Cluster 健康派生为 `DEGRADED`。
- 运行：GC、用量聚合、健康检查（每 60 s）；孤儿卷 GC 在持有对应 Shard 租约的 controller 副本上按周期运行，该 Shard 的 Agent `UNREACHABLE` 期间暂停该 Shard 的孤儿卷 GC。

## 9. 失败行为

| 失败 | 行为 |
|---|---|
| 上传失败 | Snapshot FAILED；RUNNING 工作空间不受影响；ARCHIVING 回退 STOPPED（INV-WS-007） |
| checksum 不匹配 | FAILED + 删除对象 + 告警 |
| 恢复失败 | RESTORING → ARCHIVED；半成品卷删除 |
| Store 不可达 | 新快照拒绝 `STORE_UNAVAILABLE`；GC 暂停 |
| 卷删除失败（归档快照 READY 之后） | 工作空间保持 `ARCHIVING`（T13 在卷 `DELETED` 后才写回 `ARCHIVED`），Volume `DELETING` 由协调器以幂等键重试；`timeouts.archiving` 后加 `DeleteUnconfirmed`（reason `ArchiveVolumeDelete`）并告警（0.3.9 更正，REL-064） |
| 孤儿卷删除前保存失败 / 删除失败 | 回到 `DETECTED`，退避重试；不在未保存成功时删除（`snapshotBeforeDelete=true` 时） |
| 大量孤儿卷（DB 回滚、cluster-id 标签误配） | `UNKNOWN_NEW`/`CONFLICT` 全部 `RETAINED`；其余超过批量阈值 → 该 Shard 删除挂起并告警（FS-012） |
| 孤儿卷 GC 期间 Shard 的 Agent 失联 | 暂停该 Shard 的 GC；进行中的 `DELETING` 超时回到 `DETECTED`；不因列表缺失把记录判为 `RESOLVED` |
| 卷标签漂移或缺少 shard-id | 一律 `CONFLICT` → `RETAINED`，永不自动删除（FS-041） |

## 10. 并发规则

- 同一 Workspace 同时最多一个 `CREATING` 快照（部分唯一索引）。
- GC 列举与新建对象可能竞争：仅删除 `LastModified < now - orphanGracePeriod` 的孤儿。
- 孤儿卷 GC 只在持有该 Shard 租约的副本上运行（ADR-0006、ADR-0018）；对每条 `orphan_volumes` 记录的状态推进使用条件更新（`WHERE status = :expected`），删除前在同一流程内复核 Provider 与 DB；`DeleteVolume` 以 Provider 卷引用为幂等键，重放安全。
- 卷创建与孤儿判定不竞争：Volume 行与工作空间的 Shard 绑定、`volumeId` 在同一事务中提交，且总是在 `CreateVolume` 命令发出前提交（data-flow §2，ARCH-028），因此被列出的受管卷要么已有记录，要么是真正的孤儿。

## 11. 可观测性

`idekube_storage_snapshots{kind, status}`（gauge）、`idekube_storage_snapshot_stored_bytes{team_id?}`（gauge）、`idekube_storage_snapshot_duration_seconds{kind, outcome}`、`idekube_storage_snapshot_throughput_bytes_per_second`、`idekube_storage_volumes{status}`（gauge）、`idekube_storage_volumes_size_gib`（gauge；0.3.7 把按语义为 gauge 却以 `_total` 结尾的名字改为 gauge 命名，ARCH-049）、`idekube_storage_snapshot_store_health{store_id}`、`idekube_storage_gc_deleted_total{kind}`、`idekube_storage_orphans_total`、`idekube_storage_orphan_volumes{shard_id, classification, status}`、`idekube_storage_orphan_volume_deletions_total{classification, preserved}`、`idekube_storage_orphan_gc_held{shard_id}`。

审计：`snapshot.created|ready|failed|deleted`、`workspace.archived|restored`（与 workspace 共用）、`snapshot_store.created|updated|deleted`、`storage.orphan_volume.detected|retained|unretained|deleted|resolved`、`storage.orphan_gc.paused|resumed|held|confirmed`。

## 12. 验收标准（指针）

AC-STO-*（含 AC-STO-008 孤儿卷 GC）、AC-INV-STO-001、AC-RT-015、FS-012/015/016/041。
