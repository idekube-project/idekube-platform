# 子系统规格：存储与快照（storage）

| 项目 | 值 |
|---|---|
| 标题 | storage 子系统规格 |
| 状态 | Stable |
| 版本 | 0.7.1 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [FR-STO-*](../../01-requirements/functional-requirements.md#sto-存储与快照), [FR-WS-005/006](../../01-requirements/functional-requirements.md), [state-machines §6-7/§10](../../02-domain/state-machines.md), [invariants INV-STO-*, INV-WS-006/007](../../02-domain/invariants.md), [ADR-0022](../../03-architecture/adr/ADR-0022-no-crd-and-database-disaster-recovery.md), [ADR-0024](../../03-architecture/adr/ADR-0024-supervisor-sidecar-and-workspace-secrets.md), [ADR-0027](../../03-architecture/adr/ADR-0027-resource-gc-deletion-evidence.md)（含补充 0.6.0）, [ADR-0030](../../03-architecture/adr/ADR-0030-database-generation-and-automatic-recovery.md), C-011, A-005 |

## 1. 目的

拥有 Volume 与 Snapshot 元数据、SnapshotStore 配置；定义 `storage.snapshotstore.v1` 插件接口；实现快照/归档/恢复的编排（控制面侧）与保留策略/GC（含孤儿卷定期 GC）；数据面传输由 runtime Agent 执行。实现 FR-STO-001 ~ FR-STO-009。

> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准），无行为变化。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：配置 `snapshot.runningOomFailureLimit`（ADR-0029 补充 0.6.5，REL-104）。
> 0.6.3 变更（PR-078）：§5.6 定义孤儿队列（OQ-074 decided）的管理员视图与汇总口径。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 4，ADR-0027 补充 0.6.0、ADR-0030）：全部自动删除改为受"本范围在当前数据库世代下已对账 ∧ 无 `hold_deletions` ∧（基于时间者）`now ≥ deletion_not_before`"约束，并在每次删除调用（含重试）之前以独立短事务检查（§5.3/§5.5/§10，取代平台级删除闸门）；`snapshot_stores.reconciled_generation`；删除 0.4.0 遗留的"按对象年龄删除孤儿对象"与 `gc.orphanGracePeriod`（§10，PR-070、REL-090）；`KNOWN_DELETED` 的"工作空间已 PURGED"例外要求卷早于 `purgedAt`（REL-091 (1)）；快照辅助实例以工作负载证书与 Agent 相互确认，root + 最小能力集读取全部文件，任何快照有不可读或跳过的文件即不能 `READY`（§5.1，REL-078）；卷标签与对象元数据增加 owner，新增"收养并重建"（§5.6，PR-062、REL-088）；收养与 `delete-now` 的条件谓词（§5.6，REL-088 (b)）。
> 0.5.0 变更（所有者 issue #5/#6，ADR-0022/0027）：自动删除只依据墓碑记录——孤儿卷只有 `KNOWN_DELETED` 可自动删除，`UNKNOWN_OLD`/`UNKNOWN_NEW`/`CONFLICT` 永不自动删除，卷 ID 高水位改为回退检测与告警分级（§5.5）；无 DB 记录的快照对象永不自动删除，登记为无记录快照对象，未完成上传按年龄中止（§5.3）；判定只基于完整列表，删除前一致性直读复核，删除以条件更新先入 `DELETING`，响应丢失时以一致性读确认（§5.5）；全部自动删除受删除闸门约束（`platform_recovery`，db spec §4.7）；新增恢复后的存储对账与收养（§5.6，FR-STO-009）；快照上传时写入对象元数据（快照 ID、工作空间、Team、种类、checksum、卷大小、一致性）供收养校验；RUNNING 快照改由工作空间 Pod 的 Supervisor sidecar 执行（ADR-0024）。
> 0.4.0 变更：快照元数据记录卷大小，从归档恢复时建卷取 max(原卷大小, 当时有效 class 的存储)（PR-055）；归档意图可来自管理员对保留卷的 `FAILED` 工作空间的归档（T27），编排与 T12 相同（用户裁决 2）；提前清除的 `DELETED` 工作空间的卷经 T22 删除（workspace spec §5.5）。
> 0.3.9 变更：归档快照 READY 后删卷无法确认时工作空间保持 `ARCHIVING` 并带 `DeleteUnconfirmed`（与 SM-Workspace T13 一致，REL-064）；归档意图可来自停止超时、立即归档与管理员操作（FR-WS-006），本子系统的编排不变。
> 0.3.8 变更：归档的删卷改为先写意图——快照 `READY` 后在 workspace 的写回事务中经 `VolumeRegistry.MarkDeleting` 把卷置 `DELETING`，提交后再发 `DeleteVolume`，Provider 确认后置 `DELETED`；写回失败时以"归档快照 READY 且卷已 DELETING/DELETED"重新推导为 `ARCHIVED`（SM-Workspace T13，REL-053）。
> 0.3.7 变更：强制退役后的 Volume 记录由 `global_lease` 持有者在 T24 的写回事务中经 `MarkLost` 处置，目标状态按来源确定（`CREATING` → `FAILED`，`READY`/`DELETING` → `DELETED`），两者都归孤儿卷分类的 `KNOWN_DELETED`（ARCH-045、ARCH-051）；归档的 Snapshot 记录由 reconcile 在 `phase=ARCHIVING` 的同一次写回中创建（T12）；内部接口改用值类型 `WorkspaceBinding`（ARCH-043）。
> 0.3.6 变更：快照辅助实例改为主动连接 Agent（ARCH-021 一致性清理，消息定义待 OQ-055）；`volumes` 的唯一谓词排除 `FAILED`，Volume 记录与工作空间绑定同一事务写入（ARCH-028）；孤儿卷分类经 workspace 实现的回调接口 `WorkspaceReader` 读取绑定（ADR-0020，ARCH-031）；强制退役后 Volume 记录按丢失处理（REL-026）。
> 0.3.4 变更（ADR-0018）：孤儿卷 GC 改为按 Shard 执行——在持有该 Shard 租约的 controller 副本上运行、该 Shard 的 Agent 失联时暂停、批量阈值按 Shard 计算、“卷消失 → RESOLVED”只采信所属 Shard 的完整列表；`orphan_volumes` 记录 `shard_id`；缺少或带有失效 shard-id 的卷（UNLABELED/UNOWNED）一律 `CONFLICT` 并保留。
> 0.3.0 变更：依据 OQ-021 裁决（"设置定期的垃圾回收"）新增孤儿卷定期 GC（§5.5，SM-OrphanVolume，INV-STO-005）；SnapshotStore 孤儿对象 GC 增加快照 ID 高水位保护（INV-STO-003）。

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
| `snapshot_stores` | id, type, region, config_enc, health, is_default, reconciled_generation（0.6.0：本 Store 在该数据库世代下完成了 `snapshots/` 与 `orphans/` 的完整列举，ADR-0030 决策 5）, created_at | — |
| `storage_usage` (物化) | team_id, volume_gib, snapshot_bytes, observed_at | — |
| `orphan_volumes` | id, cluster_id, shard_id, provider_volume_ref, label_volume_id, label_workspace_id, label_team_id, label_owner_user_id（0.6.0）, provider_created_at（0.6.0）, size_bytes, classification, status, first_seen_at, last_seen_at, eligible_at, deleting_deadline, preserved_object_key, retained_by, reason, updated_at | `UNIQUE(cluster_id, provider_volume_ref) WHERE status NOT IN ('DELETED','RESOLVED')`；`INDEX(cluster_id, status, eligible_at)`；平台级运维记录（非租户资源） |
| `unrecorded_snapshot_objects`（0.5.0） | id, store_id, object_key, parsed_team_id, parsed_workspace_id, parsed_snapshot_id, parsed_owner_user_id（0.6.0）, object_metadata jsonb, size_bytes, first_seen_at, last_seen_at, status（`RETAINED`/`ADOPTED`/`DELETED`/`RESOLVED`）, retained_by, reason | `UNIQUE(store_id, object_key) WHERE status IN ('RETAINED')`；平台级运维记录；永不自动删除 |
| `orphan_gc_state` | shard_id PK, cluster_id, paused, paused_by, paused_reason, held_by_threshold, updated_at | 每 Shard 的 GC 暂停/阈值挂起状态（0.3.4 由 Cluster 改为 Shard） |

> `volumes` 行在卷删除后保留（`status=DELETED`），不做硬删除——它们是孤儿卷分类（`KNOWN_DELETED` 与卷 ID 高水位）的依据。

## 5. 功能细节

### 5.1 快照流程（FR-WS-005, FR-STO-002）

```
CreateSnapshot(ws, name, kind):
  1. 校验 phase ∈ {RUNNING, STOPPED}; 配额 Reserve(SNAPSHOT) (估算 = 卷已用量, 来自最近 Status)
  2. store := cluster.snapshotStoreId ?? default; objectKey := snapshots/<teamId>/<workspaceId>/<snapshotId>.tar.zst
  3. INSERT snapshots(CREATING, expires_at = now + retention)
  4. ProviderClient.ExecSnapshot{snapshotId, volumeId, instanceId(若 RUNNING), target{storeRef, objectKey, config(解密)}}
     - RUNNING: Agent 调用该实例 Supervisor sidecar 的 `Snapshot`（0.5.0，ADR-0024）: sync → tar --exclude .idekube/cache → zstd → 流式 multipart 上传；元数据 consistency=CRASH_CONSISTENT
     - STOPPED: Agent 创建辅助 Job（`idekube-supervisor snapshot`）挂载 PVC；辅助实例以投射 ServiceAccount token 向 Agent 取得 Shard CA 证书，Agent 以 mTLS 连接它（0.6.0，ADR-0028，取代 0.5.0 的残留表述"投射 token `Register`"，REL-090）；辅助实例以 root + `DAC_OVERRIDE`/`CHOWN`/`FOWNER`/`FSETID` 读取全部文件，打包不跟随符号链接（ADR-0024 补充 0.6.0 §2）
     - RUNNING 快照遇不可读文件即失败（`UNREADABLE_FILES`，列出路径样本），不得跳过后报告成功
     - 上传凭据（NFR-SEC-010）：Supervisor 与辅助实例不持有对象存储凭据；Agent 以宿主解密的 store config 调用 `PresignUpload`（multipart 分片）生成短期预签名 URL，经 mTLS 的 `SupervisorService`/`SnapshotHelperService` 调用下发，仅内存（runtime interfaces §3）；Store 不支持预签名时数据流经 Agent 上传。恢复下载同理（`PresignDownload`）
  4a. 上传时写入对象元数据（0.5.0，供恢复后收养校验，FR-STO-009）：`idekube-snapshot-id`、`idekube-workspace-id`、`idekube-team-id`、`idekube-owner-id`（0.6.0，供收养并重建）、`idekube-kind`、`idekube-volume-size-gib`、`idekube-consistency`；完成后以 `CopyObject` 或 Store 的等价能力补写 `idekube-checksum` [Assumption：S3 兼容 Store 支持用户元数据，验证方式为 AC-STO-010 (3)]
  5. 收到 SnapshotEvent{completed, checksum, size, skippedFiles, unreadableFiles} → 二者非零 → FAILED（0.6.0，ADR-0024 补充 0.6.0 §2：不完整的快照不能 READY，因此不能作为归档删卷的依据）；否则 Stat(objectKey) 校验存在、size 与元数据匹配 → READY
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
| FAILED 快照 | 24 h 后 GC（且 `now ≥ deletion_not_before`，0.6.0） |
| 无记录快照对象（Store 中有、DB 无，0.5.0 改写） | 完整列举 `snapshots/` 前缀后比对；**永不自动删除**：登记到 `unrecorded_snapshot_objects`（`RETAINED`）并告警；对象键或对象元数据指向仍存在的工作空间时为其加 `RecoveryReviewRequired`（§5.6）；快照 ID 晚于快照 ID 高水位（`max(snapshots.id)`）时另上报为数据库回退迹象（INV-STO-003，ADR-0022 决策 5）；管理员可收养、保留或显式删除（`storage.manage`，需确认） |
| 有墓碑的快照对象 | Snapshot 记录为 `DELETED`/`FAILED`，或过期（`expiresAt` 已过、`retain=false` 且 `now ≥ deletion_not_before`，0.6.0）已由 GC 条件更新为 `DELETING` → 删除前 `Stat` 复核对象存在且元数据中的快照 ID 与记录一致 → 调用前检查（本 Store 已在当前世代下对账、无 `hold_deletions`，短事务）→ `Delete` → 记录 `DELETED`；检查不通过 → 退回，不删除 |
| 未完成的分段上传 | 列举本平台前缀下的未完成上传；发起时间早于 `now − (snapshot.timeout + incompleteUploadGrace)`（默认 30 m + 24 h [Assumption]）且无对应 `CREATING` 记录在截止时间内 → `AbortMultipartUpload`；本 Store 未对账、`hold_deletions` 或 `now < deletion_not_before` 时不中止 |
| 孤儿卷删除前保存的对象（`orphans/` 前缀） | 由 `orphan_volumes.preserved_object_key` 登记；保留 `orphanVolumeGC.preservedRetention`（默认 30 天 [Assumption]）且 `now ≥ deletion_not_before` 后删除；**没有对应 OrphanVolume 记录的保存对象永不自动删除**（记录可能随 DB 回退丢失，0.5.0） |
| GC 周期 | 1 h |

### 5.4 用量（FR-STO-006）

- 卷：`sum(size_gib) GROUP BY team_id WHERE status=READY`（配额用 `maxStorageGiB`）。
- 快照：`sum(size_bytes) WHERE status=READY`（`maxSnapshotStorageGiB`）。
- 推送 UsageRecord（kind=VOLUME/SNAPSHOT）给 observability Usage Meter 每小时。

### 5.5 孤儿卷定期 GC（FR-STO-008，SM-OrphanVolume，INV-STO-005/006/007；0.5.0 按 ADR-0027 改写）

**定义**：孤儿卷 = Provider 中带本平台管理标记（`managed=true`、cluster-id 为本 Cluster、shard-id 为本 Shard）、但控制面没有与之对应的非 `DELETED`/`FAILED` Volume 记录的卷。缺少 shard-id 或 shard-id 不属于任何非 `DECOMMISSIONED` Shard 的卷由 runtime 以 `ownership=unlabeled|unowned` 上报，一律分类为 `CONFLICT`（INV-RT-010）。**卷 ID 高水位（HWM）** = 当前 DB `volumes` 表（含 `DELETED` 行）中最大的 `id`（Volume ID 为时间有序的 ULID）；0.5.0 起它**只用于告警分级与数据库回退检测，不是删除依据**。

**分类**（只在**完整列表**上重算：`ListVolumes` 全部分页成功、`complete=true`、列表期间 epoch 未变；否则本轮作废）：

```
classify(v):                                  // v = 完整 ListVolumes 的一项（含 labels）
  rec := volumes WHERE id = v.labels.volume_id
  if v.labels.volume_id 缺失或不是合法 ULID:            → CONFLICT
  if v.labels.shard_id 缺失或 ≠ 本 Shard:              → CONFLICT
  if rec 存在 ∧ rec.status ∉ {DELETED, FAILED}:
       if rec.cluster_id = 本 Cluster ∧ workspaceReader.BindingOf(rec.id).shardId = 本 Shard ∧ rec.provider_volume_ref = v.ref: 非孤儿
       else:                                           → CONFLICT
  if rec 存在 ∧ rec.status ∈ {DELETED, FAILED}:         → KNOWN_DELETED   // 墓碑记录：唯一可自动删除的分类
  if workspaceReader.IsPurged(v.labels.workspace_id) ∧ v.providerCreatedAt < workspaceReader.PurgedAt(v.labels.workspace_id):  → KNOWN_DELETED   // 墓碑记录（工作空间已 PURGED，且卷早于清除时间，0.6.0，REL-091 (1)）
  if time(v.labels.volume_id) ≤ time(HWM):              → UNKNOWN_OLD     // 无记录：保留，高优先级告警
  else:                                                 → UNKNOWN_NEW     // 无记录且晚于卷 ID 高水位：保留，最高优先级告警；首次登记时作为中等证据列入恢复报告（ADR-0030 决策 2）
```

**流程**（登记 → 宽限 → 复核 → 清除，ADR-0027 决策 3）：

1. 登记：首次发现即写 `orphan_volumes`（`firstSeenAt`、分类、标签线索），审计 `storage.orphan_volume.detected` 并告警；`KNOWN_DELETED` → `DETECTED`；`UNKNOWN_OLD`/`UNKNOWN_NEW`/`CONFLICT` → `RETAINED`。无记录卷的标签指向仍存在的工作空间时，另为该工作空间加 `RecoveryReviewRequired`（§5.6）。
2. 宽限：`eligibleAt = firstSeenAt + orphanVolumeGracePeriod`（默认 7 天 [Assumption]）；宽限期内每次完整 Resync 更新 `lastSeenAt` 并重算分类（变为非 `KNOWN_DELETED` 即转 `RETAINED`）。宽限期满还要求 `now ≥ deletion_not_before`（0.6.0，ADR-0030 决策 3 (d)，取代放行时的宽限重算）。
3. 复核（删除前，同一 GC 流程）：(a) 本 Shard 已在当前数据库世代下对账（`ClusterRegistry.ReconciledGeneration` = `RecoveryState.Snapshot().Generation`）、无 `hold_deletions`、该 Shard 的 GC 未暂停、Agent `CONNECTED`；(b) DB 中墓碑记录仍存在且分类未变；(c) 经该 Shard 的 Agent 以一致性读 `DescribeVolume`：仍存在、Provider 引用与 UID 与登记时一致、`attached=false`（不可观察挂载状态时，确认作用域内不存在引用它的实例对象）；(d) 没有 `RESTORING` 的恢复或 `CREATING` 的快照引用该卷。任一不满足 → 本轮跳过。
4. 批量阈值：本轮拟删除数 > max(`maxPendingRatio` × 该 Shard 受管卷数, `maxPendingFloor`)（默认 10% 与 5 个 [Assumption]）→ 该 Shard 本轮不删除，`orphan_gc_state.held_by_threshold=true` 并告警，需持有 `storage.manage` 者确认（`ConfirmOrphanDeletion`）或数量回落。
5. 清除：条件更新 `DETECTED → DELETING`（`WHERE status = 'DETECTED'`，截止时间默认 30 min）→ 可选保存（`snapshotBeforeDelete=true` 且 Cluster 有健康 SnapshotStore：`ExecSnapshot` 到 `orphans/<clusterId>/<orphanVolumeId>.tar.zst`，记录 `preserved_object_key`，保存失败则不删除并退避）→ 调用前以独立短事务再次检查 (a)（0.6.0，ADR-0027 补充 0.6.0 §3；不通过 → `DELETING → DETECTED`，不发调用）→ `DeleteVolume`（幂等键 = Provider 卷引用）→ 以一致性读确认不存在 → `DELETED`；审计 `storage.orphan_volume.deleted{classification, preservedObjectKey, actor}`。
6. 响应丢失与重试：`DeleteVolume` 的响应丢失或超时，下一轮对 `DELETING` 记录以一致性读或完整列表确认——不存在 → `DELETED`；存在 → 再次检查 (a) 后以同一幂等键重试；截止时间到仍无法确认 → 回到 `DETECTED` 并退避。"已不存在"从不基于一次错误响应。
7. 自动解除：出现对应的非 `DELETED` Volume 记录，或所属 Shard 的完整列表中卷已消失 → `RESOLVED`（Shard 失联或列表不完整时不推进）。

**管理**（`storage.read` / `storage.manage`，FR-TEN-020；内置角色中写权限仅 platform-admin 持有）：可列出孤儿卷与无记录快照对象、`retain`（排除出 GC）、`unretain`（仅 `KNOWN_DELETED`）、`adopt`（收养，FR-STO-009，§5.6）、`delete-now`（任意分类，需显式确认与理由，审计；对 `UNKNOWN_*`/`CONFLICT` 默认先保存，跳过须 `skipPreserve` 与理由）、按 Shard 暂停/恢复 GC。

**备选与权衡**（ADR-0027）：

| 方案 | 评估 |
|---|---|
| 不自动删除、仅告警（0.2.0 默认） | 最安全；成本泄漏、依赖人工；用户已否决（OQ-021） |
| 宽限期满即删除，不分类 | DB 从旧备份恢复时会删除备份点之后创建的真实数据；否决 |
| 卷 ID 高水位分类，`UNKNOWN_OLD` 宽限后删除（0.3.0~0.4.0） | 恢复后只要新建了卷，卷 ID 高水位就前移，恢复点之后的真实卷被归入 `UNKNOWN_OLD`；否决（issue #6） |
| （选定）只有墓碑记录可自动删除 + 完整列表 + 一致性复核 + 删除检查（0.6.0：按范围的世代对账与 `deletion_not_before`）+ 批量阈值 + 可选删除前保存 | 删除依据在回退后仍成立；代价是无记录卷需要管理员处置（OQ-074） |

### 5.6 恢复后的存储对账与收养（0.5.0，FR-STO-009；0.6.0 按 ADR-0030 决策 5/8 改写）

- **触发**：数据库世代变更后（db spec §4.7），storage 对每个 SnapshotStore 完整列举 `snapshots/` 与 `orphans/` 前缀，完成后写 `snapshot_stores.reconciled_generation`；并采信每个 Shard 在当前世代下的第一次完整卷列表（完成标记由 runtime 写入 `shards.reconciled_generation`）。
- **孤儿队列**（0.6.3，OQ-074 decided，PR-078）：`orphan_volumes` 中 `RETAINED` 者与 `unrecorded_snapshot_objects` 中 `RETAINED` 者合称孤儿队列；控制台的"孤儿队列"页合并 `ListOrphanVolumes` 与 `ListUnrecordedSnapshotObjects` 的结果，逐条显示种类、来源 Shard 或 Store、分类、标签中的工作空间与 Team、首次发现时间、容量与可执行动作（收养、保留、显式删除），并按 Shard/Store 汇总条数与容量（与 `idekube_storage_orphan_volumes`、`idekube_storage_unrecorded_snapshot_objects` 一致）；处置后条目离开 `RETAINED` 即移出队列。
- **发现**：无记录的卷登记为孤儿卷（`UNKNOWN_*`，§5.5）；无记录的快照对象登记到 `unrecorded_snapshot_objects`；两者的标签、对象键或对象元数据指向一个仍存在（非 `PURGED`）的工作空间时，经 `WorkspaceCommands` 为该工作空间加 condition `RecoveryReviewRequired`（含发现的对象与时间）。workspace 的协调器对卷 `READY` 但当前世代的完整列表中不存在的工作空间执行 T28（`FAILED(VolumeLost)`）。
- **收养卷**（`AdoptOrphanVolume`）：前提为孤儿卷分类为 `UNKNOWN_*`、标签中的 `team-id`/`workspace-id` 指向一个当前 `volumeId` 为空的工作空间（如 T28 之后的 `FAILED(VolumeLost)`、`ARCHIVED` 或 `PENDING`），且卷位于该工作空间所属 Team 可调度的 Shard；同一事务：以条件更新 `UPDATE orphan_volumes SET status = 'RESOLVED' WHERE id = :id AND status = 'RETAINED'`（影响 0 行 → `ABORTED/ORPHAN_STATE_CHANGED`，与 `delete-now` 串行化，REL-088 (b)）、新建 Volume 记录（`READY`、原 Provider 引用）、写工作空间的 `volumeId`/`shardId`（经 `LockForBinding`）并经 `WorkspaceCommands.AdoptVolume` 把 phase 置为 `STOPPED`；审计 `storage.orphan_volume.adopted`。
- **收养并重建**（0.6.0，P1，PR-062、REL-088 (a)）：标签所指的工作空间在 DB 中**不存在**时（恢复点之后创建），`AdoptOrphanVolume{recreate: {owner_user_id?}}` 或 `AdoptSnapshotObject{recreate: …}` 在同一事务中经 `WorkspaceCommands.RecreateForAdoption` 新建工作空间记录：ID 取标签中的工作空间 ID（该 ID 从未出现在当前 DB 中，不违反"ID 不复用"）；Team 取标签（须仍存在且 `ACTIVE`，否则 `FAILED_PRECONDITION/TEAM_NOT_ACTIVE`）；owner 取标签 `owner-id`（须仍是该 Team 的成员），不满足时须由管理员在请求中指定一个当前成员；`source = NONE`、`contentInitializedAt = now()`、设置取 Team 默认；卷的情形绑定该卷并为 `STOPPED`，归档快照对象的情形重建 Snapshot 记录并为 `ARCHIVED`；配额照常校验（超限 → `QUOTA_EXCEEDED`，管理员可先调整配额）；审计 `storage.orphan_volume.adopted{recreated: true}` 与 `workspace.created{reason: RecoveryAdoption}`；owner 经邮件收到"您的工作空间在数据库恢复后已被找回"（FR-OBS-010）。MS-01 中为已知限制，runbook 给出以 `delete-now` 的删除前保存对象或直接挂载 PVC 导出数据的步骤。
- **收养快照对象**（`AdoptSnapshotObject`）：前提为对象元数据完整（快照 ID、工作空间、Team、种类）、对象键与元数据一致、`Stat` 的大小与 checksum（重新计算或元数据中的值）一致、所指工作空间存在（或按上一条重建）；条件更新 `WHERE status = 'RETAINED'`；新建 Snapshot 记录（`READY`、`kind` 取元数据）；对 `ARCHIVE` 种类且工作空间当前无卷者，管理员可选择把它设为最新归档（工作空间 → `ARCHIVED`）；审计 `snapshot.adopted`。
- **`delete-now` 的复核**（REL-088 (b)）：对 `KNOWN_DELETED` 要求墓碑记录仍存在；对 `UNKNOWN_*` 要求仍无对应的非 `DELETED`/`FAILED` Volume 记录；二者都以 `WHERE status = :expected` 的条件更新进入 `DELETING`，与收养互斥（FS-060）。
- **处置完成**：管理员对每个 `RecoveryReviewRequired` 的工作空间执行收养、接受保留（`AcknowledgeRecoveryReview`）或删除后，清除该 condition；它只阻止该工作空间的启动，不阻止任何范围的对账完成（0.6.0：不再是全局放行条件）。

## 6. 配置项

```yaml
storage:
  snapshot:
    compression: zstd          # zstd | gzip | none
    zstdLevel: 3
    runningOomFailureLimit: 2  # 0.6.5（ADR-0029 补充 0.6.5，REL-104）：RUNNING 快照因 sidecar OOMKilled 连续失败的上限，达到后只允许 STOPPED 快照 [Assumption，A-012]
    timeout: 30m
    userRetention: 2160h       # 90d
    failedRetention: 24h
    excludePaths: [".idekube/cache"]
  gc: { interval: 1h }               # 0.6.0 删除 orphanGracePeriod：对象年龄不是删除依据（ADR-0027 补充 0.6.0 §7）
  orphanVolumeGC:                     # FR-STO-008；全部为 [Assumption] 默认值
    enabled: true
    interval: 1h
    gracePeriod: 168h                 # 7d
    maxPendingRatio: 0.1
    maxPendingFloor: 5
    deletingTimeout: 30m
    snapshotBeforeDelete: true        # 需 Cluster 配置 SnapshotStore；无则仅删除并在启动时告警
    preservedRetention: 720h          # 30d
  snapshotGC:                         # 0.5.0（ADR-0027）
    incompleteUploadGrace: 24h        # 未完成上传超过 snapshot.timeout + 本值后中止 [Assumption]
    maxDeleteRatioPerStore: 0.1       # 每个 Store 每轮删除的上限比例，超过即挂起并告警 [Assumption]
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
| 大量孤儿卷（DB 回退、cluster-id 标签误配） | 无记录卷（`UNKNOWN_*`）与 `CONFLICT` 全部 `RETAINED`，`UNKNOWN_NEW` 另作为中等证据告警并列入恢复报告；`KNOWN_DELETED` 超过批量阈值 → 该 Shard 删除挂起并告警（FS-012） |
| DB 回退后平台继续创建了卷，之后才扫描（0.5.0，issue #6） | 卷 ID 高水位已前移，恢复点之后的真实卷被分为 `UNKNOWN_OLD`，仍 `RETAINED`、永不自动删除（INV-STO-006，FS-058） |
| `ListVolumes` 中断、分页失败或列表期间 Agent 易主 | 本轮作废：不重算分类、不推进 `RESOLVED`、不删除（FS-059） |
| 删除与启动/恢复并发 | 被删除的卷只有墓碑记录，不会被启动或恢复引用；复核 (c)(d) 作为二道防线（FS-060） |
| 删除成功但响应丢失 | `DELETING` 记录在下一轮以一致性读确认后转 `DELETED`，不误判为 `RESOLVED`、不重复报错（FS-061） |
| 数据库世代变更后本范围未对账，或 `hold_deletions`（0.6.0） | 不发生任何自动删除；登记与告警照常；基于时间的删除另等到 `deletion_not_before`（INV-STO-007） |
| SnapshotStore 中出现无记录快照对象 | 登记、保留、告警；指向存在的工作空间时加 `RecoveryReviewRequired`；指向不存在的工作空间时可收养并重建（P1）；晚于快照 ID 高水位且首次登记时作为中等证据列入恢复报告 |
| 快照有不可读或跳过的文件（0.6.0） | `FAILED`（`UNREADABLE_FILES`），不 `READY`；归档不因此删卷（REL-078） |
| 孤儿卷 GC 期间 Shard 的 Agent 失联 | 暂停该 Shard 的 GC；进行中的 `DELETING` 超时回到 `DETECTED`；不因列表缺失把记录判为 `RESOLVED` |
| 卷标签漂移或缺少 shard-id | 一律 `CONFLICT` → `RETAINED`，永不自动删除（FS-041） |

## 10. 并发规则

- 同一 Workspace 同时最多一个 `CREATING` 快照（部分唯一索引）。
- GC 列举与新建对象可能竞争：无记录的对象一律不自动删除，因此不需要以对象年龄判断（0.6.0 删除 0.4.0 遗留的"按 `LastModified` 删除孤儿对象"，PR-070、REL-090）；有墓碑的对象由记录先于对象的规则保证不会是新建对象。
- 孤儿卷 GC 只在持有该 Shard 租约的副本上运行（ADR-0006、ADR-0018）；每次删除调用（含重试）之前以独立短事务读取 `RecoveryState.Snapshot` 与本范围的已对账世代，不在调用期间持有事务（0.6.0，取代 0.5.0 的 `FOR SHARE platform_recovery`）；对每条 `orphan_volumes` 记录的状态推进使用条件更新（`WHERE status = :expected`），删除前在同一流程内复核 Provider 与 DB；`DeleteVolume` 以 Provider 卷引用为幂等键，重放安全。
- 卷创建与孤儿判定不竞争：Volume 行与工作空间的 Shard 绑定、`volumeId` 在同一事务中提交，且总是在 `CreateVolume` 命令发出前提交（data-flow §2，ARCH-028），因此被列出的受管卷要么已有记录，要么是真正的孤儿。

## 11. 可观测性

`idekube_storage_snapshots{kind, status}`（gauge）、`idekube_storage_snapshot_stored_bytes{team_id?}`（gauge）、`idekube_storage_snapshot_duration_seconds{kind, outcome}`、`idekube_storage_snapshot_throughput_bytes_per_second`、`idekube_storage_volumes{status}`（gauge）、`idekube_storage_volumes_size_gib`（gauge；0.3.7 把按语义为 gauge 却以 `_total` 结尾的名字改为 gauge 命名，ARCH-049）、`idekube_storage_snapshot_store_health{store_id}`、`idekube_storage_gc_deleted_total{kind}`、`idekube_storage_orphans_total`、`idekube_storage_orphan_volumes{shard_id, classification, status}`、`idekube_storage_orphan_volume_deletions_total{classification, preserved}`、`idekube_storage_orphan_gc_held{shard_id}`、`idekube_storage_unrecorded_snapshot_objects{store_id, status}`（0.5.0）、`idekube_storage_gc_rounds_aborted_total{reason}`（0.5.0：列表不完整而作废的轮次）、`idekube_storage_store_reconciled{store_id}`（0.6.0，0/1，取代 `deletion_gate_open`）、`idekube_storage_snapshots_incomplete_total`（0.6.0：因不可读或跳过文件而失败的快照）、`idekube_storage_incomplete_uploads_aborted_total`（0.5.0）。

审计：`snapshot.created|ready|failed|deleted`、`workspace.archived|restored`（与 workspace 共用）、`snapshot_store.created|updated|deleted`、`storage.orphan_volume.detected|retained|unretained|deleted|resolved|adopted`、`storage.unrecorded_snapshot_object.detected|adopted|deleted`、`snapshot.adopted`（0.5.0）、`storage.orphan_volume.adopted{recreated}`（0.6.0）、`storage.orphan_gc.paused|resumed|held|confirmed`。

## 12. 验收标准（指针）

AC-STO-*（含 AC-STO-008 孤儿卷 GC、AC-STO-009/010 删除依据与恢复后对账，0.5.0）、AC-INV-STO-001、AC-RT-015、AC-ADM-010、FS-012/015/016/041/058~061。
