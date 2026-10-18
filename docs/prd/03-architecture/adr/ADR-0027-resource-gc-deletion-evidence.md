# ADR-0027：资源 GC 的删除依据、删除闸门与 ID 高水位的新用途

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增）。细化 OQ-021 的裁决（"设置定期的垃圾回收"）的实现；决策 2"无 DB 记录的卷与快照对象一律不自动删除"改变了 0.3.0 起 `UNKNOWN_OLD` 宽限期满即可删除的行为，作为取舍登记为 OQ-074 待所有者确认。**0.6.0 补充**：决策 5 的平台级删除闸门改为按 Shard/Store 的世代对账（[ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md) 决策 5），并精确定义受约束的执行者、调用前的检查时点、`KNOWN_DELETED` 的标签例外与"完整列表"的来源，见文末 |
| 日期 | 2026-10-20 |
| 关联需求 | FR-STO-005, FR-STO-008, FR-RT-008, FR-ADM-009, NFR-AVL-006, NFR-OPS-004, INV-RT-002, INV-RT-010, INV-STO-003, INV-STO-005, INV-STO-006, INV-STO-007, SM-OrphanVolume, FS-012, FS-058~061 |
| 相关 | [ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md)（恢复模式与放行条件）；[ADR-0018](ADR-0018-shard-unified-partition.md) §3（所有权与删除安全，不变）；[ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（实例附属对象的种类） |
| 上游 | 所有者 issue #6（2026-10-16）："数据库恢复到旧备份后，如果先创建新资源再扫描残留资源，最大 ID 会前移，缺失数据库记录的有效资源可能被归入可自动删除范围"；issue #7："随 GC 修订同步卷 ID 高水位的定义与用途" |

## 背景

0.3.0 的孤儿卷 GC（FR-STO-008）把"控制面无记录"的卷分为 `UNKNOWN_OLD`（卷 ID 早于 DB 中卷 ID 高水位）与 `UNKNOWN_NEW`（晚于卷 ID 高水位），前者宽限期满后自动删除，后者视为 DB 回退迹象永久保留；快照孤儿对象 GC（INV-STO-003）用快照 ID 高水位做同样的区分。

ID 高水位只在"回退之后、新资源创建之前"能区分两类卷。DB 回退到 T0 之后，只要平台继续创建了任何卷，卷 ID 高水位就前移到 T0 之后，T0 到回退之间创建、DB 已无记录的真实卷就从 `UNKNOWN_NEW` 变成 `UNKNOWN_OLD`，七天后被删除。快照对象更危险：恢复点之后归档的工作空间，其卷已被删除，归档快照对象是数据的唯一副本，而 DB 中它是一个"无记录的孤儿对象"。

另一方面，按 data-flow §2 与 storage spec §10 的记录优先规则（Volume 记录在 `CreateVolume` 之前提交），正常运行中**不会**产生无记录的受管卷：无记录卷只来自 DB 回退、人为删除 DB 记录、或标签误配。也就是说，"无记录"本身就是"不能证明它应被删除"的信号。

## 决策驱动因素

1. 数据不丢（NFR-AVL-006）优先于成本：自动删除只能基于"有证据应删除"。
2. 删除依据必须在 DB 回退后仍然成立；不得依赖会随新写入而移动的量。
3. 即使运维忘记声明恢复，自动删除也不能误删（不依赖人工步骤作为唯一防线）。
4. 删除前必须基于完整、一致的观察；列表中断、响应丢失、并发启动不能导致误删或误判。
5. 保留 OQ-021 的结论：定期 GC 仍然存在，仍会自动清理确有删除依据的残留。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 保持卷 ID 高水位分类，`UNKNOWN_OLD` 宽限后删除（0.3.0~0.4.0） | issue #6 指出的误删路径；否决 |
| B 持久化"最大已观测 ID"于 DB 之外（如 Agent 本地或对象存储） | 引入第二个状态存储，仍可能与 DB 一同丢失；复杂且不完全 |
| C 恢复后人工暂停 GC（0.3.0 起的备份恢复手册） | 依赖运维记得先做；单独不足以作为防线 |
| **D（选定）自动删除只依据 DB 中的删除依据（墓碑记录）；无记录者永不自动删除；ID 高水位改为回退检测；平台级删除闸门 + 每 Shard 暂停/阈值；删除前完整列表与直读复核** | 删除依据在回退后仍成立（墓碑记录不会凭空出现，ID 不复用）；代价是无记录对象的成本泄漏需要管理员处置 |

## 决策

### 1. 删除依据（墓碑记录）

一个派生资源可以被**自动**删除，当且仅当 DB 中存在证明"平台已决定删除它"的记录（**墓碑记录**），且下列复核全部通过。墓碑记录不会因 DB 回退而凭空出现：回退只会让较新的墓碑消失（资源因此变为"无记录"，归入决策 2），而 ID 永不复用，较旧的墓碑仍然正确。

### 2. 按资源类型的所有权、保留条件与删除依据

| 资源 | 所有者（执行者） | 保留条件 | 自动删除依据（墓碑） | 无 DB 记录 | 冲突 / 未知 |
|---|---|---|---|---|---|
| 实例及其附属对象（K8s：Pod、`idk-pull-*`、`idk-sup-*`、`idk-ws-*` Secret；快照辅助 Job 与其 Secret） | runtime（Shard 租约持有者） | 实例记录非终态 | 实例记录为终态（`STOPPED`/`FAILED`）→ 立即删除；附属对象随实例对象回收（`ownerReferences`） | 宽限 `orphanGracePeriod`（默认 10 min）后删除——实例不承载持久数据（持久数据在卷中，卷另行判定）；**删除闸门关闭时不删除** | 属于其他 Shard（`CONFLICT`）或缺少/失效 shard-id（`UNLABELED`/`UNOWNED`）：只登记告警，永不自动删除（INV-RT-010，不变） |
| 持久卷（K8s：PVC） | storage（孤儿卷 GC，Shard 租约持有者） | 有对应非 `DELETED`/`FAILED` 的 Volume 记录 | Volume 记录为 `DELETED` 或 `FAILED`，或其工作空间为 `PURGED`（`KNOWN_DELETED`） | **永不自动删除**（`UNKNOWN_OLD`/`UNKNOWN_NEW`，均 `RETAINED`）；管理员可保留、收养（FR-STO-009）或显式 `delete-now` | `CONFLICT` 永不自动删除（不变） |
| 快照对象（`snapshots/` 前缀） | storage（Retention & GC，`global_lease` 持有者） | Snapshot 记录为 `CREATING`/`READY`/`DELETING`，或 `retain=true` | Snapshot 记录为 `DELETED`/`FAILED`，或过期（`expiresAt` 已过且 `retain=false`）已由 GC 写为 `DELETING` | **永不自动删除**（登记为无记录快照对象，`RETAINED`，INV-STO-003 改写）；管理员可收养或显式删除 | 对象键中的 `teamId`/`workspaceId` 与 DB 不符：登记为冲突，永不自动删除 |
| 未完成的分段上传（multipart upload） | storage | 对应 Snapshot 记录为 `CREATING` 且未超过 `storage.snapshot.timeout` | 上传发起时间早于 `now − (snapshot.timeout + incompleteUploadGrace)` 且（无对应记录，或记录不是 `CREATING`）→ 中止（abort）上传 | 同左：未完成上传不是可用数据（平台从不补完未完成的上传），超过上限即可中止 | — |
| 孤儿卷删除前保存的对象（`orphans/` 前缀） | storage | OrphanVolume 记录在 `preservedRetention` 内 | OrphanVolume 记录存在且已过 `preservedRetention` | **永不自动删除**（OrphanVolume 记录可能随 DB 回退丢失） | — |

### 3. 删除前的完整列表与复核

- **完整列表**：判定"无记录""已消失"或推进 `RESOLVED` 只能基于一次**完整列表**：同一轮内全部分页都成功、Provider 未报告列表被截断、且列表开始于本轮判定之前（Agent 为每次 `ListVolumes`/`ListInstances` 返回 `complete=true` 与列表开始时间；SnapshotStore 列举同理）。任何分页失败、超时或 Agent 在列表过程中易主（epoch 变化）→ 本轮作废，不删除、不推进 `RESOLVED`、不把任何记录判为丢失。
- **删除前复核**（在同一 GC 流程中，删除调用之前）：(1) DB 中墓碑记录仍存在且分类未变；(2) 以一致性读直读该对象（不经 informer 缓存）：仍存在、UID 与登记时一致、所有权标签一致；(3) 卷 `attached=false`（不可观察挂载状态时，确认不存在引用它的实例对象）；(4) 没有进行中的恢复（`RESTORING` 的 `RestoreVolume`）或快照（`CREATING` 快照）引用它；(5) 删除闸门打开、该 Shard 的 GC 未暂停、未触发批量阈值。
- **挂载、恢复与启动的并发**：被自动删除的卷都带有墓碑（其 Volume 记录已 `DELETED`/`FAILED`），而工作空间只会挂载 `READY` 的 Volume 记录所指的卷、恢复只会写入新建的卷，因此"删除"与"启动/恢复"不会作用于同一个卷；复核 (2)(3)(4) 是对实现缺陷的二道防线。实例同理：实例 ID 每次启动新生成，删除带 `Preconditions{UID, ResourceVersion}`（INV-RT-010），不会删到同 ID 的新对象。
- **幂等重试与"删除成功但响应丢失"**：删除调用以 Provider 引用为幂等键；记录先以条件更新进入 `DELETING`（带截止时间），再发调用。响应丢失时，下一轮在完整列表或一致性直读中确认对象不存在 → `DELETING → DELETED`（而不是 `RESOLVED`）；对象仍存在 → 以同一幂等键重试；截止时间到仍无法确认 → 回到 `DETECTED` 并退避。"已不存在"永远只基于一致性读或完整列表，不基于一次错误响应。
- **删除前保存**：`snapshotBeforeDelete=true`（默认）时，自动删除前先保存到 `orphans/`，保存失败不删除（不变）；管理员对 `UNKNOWN_*`/`CONFLICT` 执行 `delete-now` 时默认同样先保存，跳过保存须另加 `--skip-preserve` 与理由。
- **批量阈值**：按 Shard（卷、实例）与按 Store（快照对象）各自计算；超过阈值本轮不删除并告警，需持有 `storage.manage` 者确认（不变，扩展到快照对象）。

### 4. ID 高水位的新用途：回退检测与告警分级

- **卷 ID 高水位**（术语已确认，issue #7）的定义不变：DB `volumes` 表（含 `DELETED` 行）中最大的 Volume ULID。用途改为：**回退检测与告警分级，不再作为自动删除的依据**。
  - 无记录且 ID 晚于卷 ID 高水位的卷（`UNKNOWN_NEW`）：DB 很可能丢失了记录 → 是 ADR-0022 决策 5 的回退迹象（把恢复状态置 `SUSPECTED`），并以最高优先级告警。
  - 无记录且 ID 早于卷 ID 高水位的卷（`UNKNOWN_OLD`）：可能是回退之后卷 ID 高水位已前移，也可能是人为删除了记录；同样 `RETAINED`，高优先级告警。
- **快照 ID 高水位**（`max(snapshots.id)`）与实例 ID 的同类比较用途相同：只用于回退检测与告警分级。
- 分类名 `UNKNOWN_OLD`/`UNKNOWN_NEW` 保留（作为告警分级的依据），两者的处置相同。

### 5. 删除闸门与暂停 / 放行条件

- **删除闸门**（平台级）：恢复状态（ADR-0022）为 `NORMAL` 时打开，其余状态关闭。闸门关闭时，所有执行者都不发起任何自动删除（实例、卷、快照对象、未完成上传、保存对象）；登记、分类、告警与管理员的显式 `delete-now`（需确认）照常。执行者在每次删除调用前读取闸门（同一事务内 `FOR SHARE` 读取 `platform_recovery` 行），与 `admin recovery begin` 的写入串行化。
- **每 Shard 暂停与阈值**（不变）：`orphan_gc_state`；该 Shard 的 Agent 失联时暂停；管理员可暂停/恢复。
- **放行**（ADR-0022 R5）：闸门重新打开时，闸门关闭期间登记的孤儿记录宽限重算为 `eligibleAt = max(原值, 放行时刻 + gracePeriod)`，给运维留出处置窗口；恢复期间被排除的 Shard 在完成完整 Resync 之前保持暂停。

### 6. 孤儿卷状态机（SM-OrphanVolume，改写）

- 首次登记：`KNOWN_DELETED` → `DETECTED`；`UNKNOWN_OLD`/`UNKNOWN_NEW`/`CONFLICT` → `RETAINED`。
- `DETECTED → DELETING` 只在宽限期满 ∧ 完整列表与复核通过 ∧ 删除闸门打开 ∧ Shard GC 未暂停 ∧ 未触发阈值时。
- `RETAINED → DETECTED`（`unretain`）只对 `KNOWN_DELETED`；`UNKNOWN_*` 只能 `delete-now`（显式确认，默认先保存）或经收养转为 `RESOLVED`（FR-STO-009）。
- `DELETING → DELETED` 只在一致性读或完整列表确认对象不存在时；`DETECTED|RETAINED → RESOLVED` 只在出现对应非 `DELETED` 记录，或该 Shard 的完整列表中对象已消失时。

## 后果

- 正面：issue #6 的误删路径不存在了——无记录的卷与快照对象在任何时刻都不会被自动删除，不依赖运维先暂停 GC；删除闸门让回退迹象出现后的实例删除同样停止；ID 高水位仍提供回退的早期信号。
- 负面：无记录卷与快照对象造成的存储成本需要管理员处置（告警与列表可见，OQ-074）；完整列表要求 Provider 与 Store 支持一致的分页与完成标记；删除路径的条件更多、测试面更大。
- 需同步的工件：FR-STO-005/008、FR-RT-008、INV-RT-002、INV-STO-003/005、INV-STO-006/007（新增）、SM-OrphanVolume、storage spec §5.3/§5.5/§5.6、storage interfaces、runtime interfaces（`ListVolumes`/`ListInstances` 的 `complete` 与 `listStartedAt`）、data-flow §10、FS-012 改写、FS-058~061（新增）、AC-STO-008 改写、AC-STO-009/010（新增）、T-STO-05/06、README OQ-021/074 与术语"孤儿卷""卷 ID 高水位"。

## 补充（0.6.0）：删除暂停的范围与检查时点、基于时间的墓碑、完整列表的来源

1. **暂停的表示**（取代决策 5 的平台级单行闸门；REL-091 (3)）：按范围记录已对账的数据库世代——`shards.reconciled_generation`（runtime 拥有，Resync 协调者在当前世代下完成完整 Resync 时写入；storage 经 runtime 的 `ClusterRegistry` 读取，符合 ADR-0020 的依赖方向）与 `snapshot_stores.reconciled_generation`（storage 拥有）；`orphan_gc_state` 保留为卷 GC 的暂停与阈值状态；一个范围在当前世代下完成完整列举后自动写入。另有平台级的人工暂停 `db_identity.hold_deletions`（`admin recovery hold`）与基于时间的下限 `db_identity.deletion_not_before`（ADR-0030 决策 3 (d)）。
2. **受约束的执行者**（REL-077 (3)、ARCH-085、REL-083 (c)）：

| 执行者 | 本范围未对账或 `hold_deletions` 时 | `now < deletion_not_before` 时 |
|---|---|---|
| 孤儿卷 GC（`DETECTED → DELETING`、删除调用、`DELETING → DELETED`、`RESOLVED`） | 暂停 | 暂停（宽限期视为未满） |
| 无记录实例的删除（runtime） | 暂停 | 不适用（不基于时间） |
| 快照对象 GC（有墓碑的对象删除、过期快照转 `DELETING`、`FAILED` 快照的清理） | 暂停 | 暂停 |
| 未完成分段上传的中止 | 暂停 | 暂停 |
| 保存对象（`orphans/`）的到期删除 | 暂停 | 暂停 |
| workspace 的 T22（保留期满 → `PURGED` 与 `DeleteVolume`、删除非 `retain` 快照） | 暂停 | 暂停 |
| T28（卷 `READY` 而完整列表中不存在 → `VolumeLost`） | 暂停（要求当前世代的完整列表） | 不适用 |
| 终态实例的残留对象与其附属 Secret（INV-RT-002） | **不暂停**（有墓碑、不承载持久数据；Secret 承载凭据，尽快删除更安全） | 不适用 |
| 管理员显式的 `delete-now` | 允许（显式确认 + 审计；`hold_deletions` 时同样要求先 `release`） | 允许 |

3. **检查时点**（REL-083 (a)(b)、ARCH-085 (2)）：每次 Provider 或 Store 的删除调用（含以同一幂等键的重试）之前，以独立的短事务读取当前世代、`hold_deletions`、`deletion_not_before` 与本范围的已对账世代；不满足 → 不发调用，记录 `DELETING → DETECTED`（条件更新）。不在删除调用期间持有事务或行锁（与 `db.session.idleInTransactionSessionTimeout` 不冲突）。0.5.0 db spec 中"闸门关闭后不会有新的删除调用"的论断删除：世代变更时，每个执行者至多一个已在进行中的调用会完成，它们都有墓碑。
4. **基于时间的墓碑**（REL-077）：决策 1"墓碑记录不会凭空出现"更正为"**已写入的**墓碑在回退后仍然成立；回退后的状态上由时间驱动的策略新生成的墓碑可能不代表用户意图"——后者由 `deletion_not_before` 推迟到顺延期之后，见上表。
5. **`KNOWN_DELETED` 的标签例外**（REL-091 (1)）：只凭"标签中的工作空间已 `PURGED`"判为 `KNOWN_DELETED` 还要求该卷的 Provider 创建时间早于该工作空间的 `purgedAt`；否则归 `UNKNOWN_OLD`（保留）。
6. **完整列表的来源**（REL-091 (2)）：Kubernetes Provider 的 `ListVolumes`/`ListInstances` 为对 kube-apiserver 的分页一致性读（`resourceVersion` 留空，`limit` + `continue`），不使用 informer 缓存；continue token 过期（`410 Gone`）或任何分页失败即整轮作废。
7. **对象年龄**（PR-070 (1)、REL-090）：0.4.0 遗留的"仅删除 `LastModified < now − orphanGracePeriod` 的孤儿对象"与配置 `storage.gc.orphanGracePeriod` 删除；对象年龄不是任何删除的依据。AC-STO-005 按决策 2 改写。
8. **收养并重建**：无记录卷或归档快照对象指向 DB 中不存在的工作空间时，可经收养重建工作空间记录（ADR-0030 决策 8，FR-STO-009）；为此卷的所有权标签与快照对象元数据自 0.6.0 起包含 owner（`idekube.io/owner-id`、`idekube-owner-id`）。
