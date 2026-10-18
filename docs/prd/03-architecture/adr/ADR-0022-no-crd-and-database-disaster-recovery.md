# ADR-0022：平台状态不使用 CRD；数据库灾备、恢复模式与恢复后对账

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增）。决策 1 为所有者已确认的决定（issue #5），关闭 OQ-053 的 CRD 部分；决策 3 的 RPO/RTO 目标值与是否要求同步复制待 OQ-066，决策 5 中恢复期间的可用性策略待 OQ-067。**0.6.0：决策 4~7 与决策 2 表的"本地审计文件与外部审计 Sink"一行 superseded by [ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md)**（所有者 2026-10-21 裁决 4）；决策 1~3 仍有效。**0.6.1：决策 3 按所有者裁决 12 改为采用档 A（RPO ≤ 5 min、RTO ≤ 4 h），档 B deferred，OQ-066 关闭**（见补充 0.6.1）。**0.6.1（二）：补充 0.6.1 中引用 ADR-0032 的两句失效（ADR-0032 撤回，ADR-0033）** |
| 日期 | 2026-10-20 |
| 关联需求 | C-005, A-004, AP-1, NFR-OPS-004, FR-ADM-009, FR-STO-009, FS-051, FS-058, INV-RT-012, INV-STO-006, INV-STO-007, SM-PlatformRecovery |
| 相关 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md)（PostgreSQL 真相源，本 ADR 确认并补充灾备）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（本地审计文件与外部 Sink 作为恢复点之后安全事件的来源）；[ADR-0018](ADR-0018-shard-unified-partition.md) 补充 0.3.6 §1（epoch 取 `GREATEST`，不变）；[ADR-0027](ADR-0027-resource-gc-deletion-evidence.md)（删除依据与删除闸门） |
| 上游 | 所有者 issue #5（2026-10-16）："平台确定不使用 CRD，继续以 PostgreSQL 作为平台状态的唯一事实来源，由 RuntimeProvider 管理派生运行时资源"；"将数据库 RPO/RTO、复制要求及灾备流程作为后续设计项，提出方案与需要确认的目标" |

## 背景

OQ-053（用户 2026-10-15 推迟）把三件事捆在一起：是否重新审视"平台状态不用 CRD"、DB 的 RPO/RTO 与复制要求、以及 DB 回退后安全状态的重建。所有者在 issue #5 中确认了第一件，要求为后两件给出方案并登记待确认的目标。

DB 回退（异步副本被提升、从 PITR 或备份恢复）会造成三类问题：

1. **安全状态复活**：恢复点之后的用户挂起、会话/PAT 撤销、角色撤销、Identity 停用、凭据吊销都会消失，被撤销的访问重新生效（REL-027 B）。
2. **派生资源与记录不一致**：恢复点之后创建的工作空间、卷、快照对象、Shard 在 DB 中不存在，但仍存在于 Provider 与对象存储；恢复点之后删除的资源在 DB 中仍"存在"。
3. **自动删除误删数据**：孤儿卷 GC 与快照孤儿对象 GC 以 ID 高水位区分"DB 回退迹象"，但恢复后只要先创建新资源，ID 高水位就会前移，恢复点之后创建、DB 已无记录的真实数据被归入可删范围（issue #6，见 ADR-0027）。

此外，C-005 的原措辞"不得用 CRD 作为唯一真相源"允许把 CRD 当作副本或索引，与"唯一事实来源"的意图不一致。

## 决策驱动因素

1. C-005：控制面必须能在非 K8s 环境（单机 Compose）运行，事实来源不能依赖 K8s API。
2. 单一事实来源：同一状态不得有两份可以各自写入的权威副本（双写会产生第二套一致性问题）。
3. 回退之后不得放宽任何安全状态；不得自动删除可能仍有价值的数据（NFR-AVL-006）。
4. 不新增运行时依赖：灾备能力由部署方的 PostgreSQL 运维提供（企业普遍具备），平台提供检查、流程与恢复工具。
5. 可演练、可验证：恢复步骤是确定的命令序列，有可审计的开始、放行与报告。

## 备选方案

### 平台状态的存储形态

| 方案 | 评估 |
|---|---|
| A CRD 为唯一事实来源 | 违反 C-005（Compose 部署没有 K8s API）；多集群下 CRD 放在哪个集群无解；etcd 不适合复杂查询与大对象 |
| B CRD 作为 DB 的副本或索引（双写，便于 kubectl 观察） | 两个可写的副本需要冲突解决；DB 回退时 CRD 与 DB 谁为准再次成为问题；对 C-005 部署无意义 |
| **C（选定）不使用任何 CRD**：PostgreSQL 是平台状态的唯一事实来源；RuntimeProvider 在其作用域内创建的对象是派生运行时资源，以所有权标签记录归属，可由 DB 重新推导或进入对账 | 与 ADR-0004、AP-1 一致；回退问题集中为"DB 与派生资源对账"一处 |

### 灾备

| 方案 | 评估 |
|---|---|
| D1 只提供备份/恢复说明，回退后的处置靠人工（0.3.6 至 0.4.0 的临时做法，FS-051） | 步骤不可验证；GC 误删与安全状态复活依赖运维记得先做什么 |
| **D2（选定）部署方提供 PITR 与可选同步副本；平台提供恢复模式**：回退迹象自动暂停全部自动删除，运维以平台侧运维子命令声明恢复、执行安全状态重建与派生资源对账，满足放行条件后才恢复正常 | 平台不承担数据库复制；回退之后的行为确定、可审计、可演练 |
| D3 平台内建跨区域复制或逻辑复制 | 抬高依赖与运维门槛；与"PostgreSQL 由部署方提供"（NFR-AVL-001）冲突；C-015 规模不需要 |

## 决策

### 1. 不使用 CRD（所有者已确认，关闭 OQ-053 的 CRD 部分）

- 平台不定义、不创建、不读取任何 CustomResourceDefinition，CRD 不作为事实来源、副本、索引或缓存。
- PostgreSQL（≥ 14）是平台状态的唯一事实来源（ADR-0004 决策 1）；Provider 在 Shard 作用域内创建的对象（K8s：Pod、PVC、Secret、ConfigMap、NetworkPolicy、Job、Lease）是**派生运行时资源**：它们的存在以 DB 中的期望状态为依据，归属以所有权标签记录（INV-RT-010），删除只依据 DB 中的删除依据（ADR-0027）。
- C-005、A-004、AP-1 据此改写；本决策不改变 ADR-0004 的任何其他决策。

### 2. 备份要求（部署方负责，平台检查）

| 对象 | 要求 | 平台的检查与说明 |
|---|---|---|
| PostgreSQL | 连续 WAL 归档 + 周期基础备份，可做时间点恢复（PITR） | `admin preflight` 读取 `archive_mode`、`wal_level`、`archive_command` 是否已配置，未配置时警告（不阻止启动） |
| KEK / KeyProvider 材料 | 与 DB 备份分开保存；任何一份 DB 备份都必须能找到当时有效的 KEK | 安装文档写明：缺少 KEK 时加密列无法解密，恢复失败 |
| 对象存储（SnapshotStore） | 不随 DB 回退；推荐开启对象版本化或对象锁，防止误删 | 文档推荐；平台不依赖其存在 |
| 本地审计文件（L0）与外部审计 Sink（L2） | 保留期应覆盖"最近一次可用备份之后"的窗口，作为恢复点之后安全事件的来源 | 文档推荐保留期 ≥ 2 × 基础备份间隔 [Assumption：验证方式为恢复演练中统计可重放事件的覆盖率，AC-ADM-011] |

### 3. 目标档位（推荐，[Assumption]，待 OQ-066；0.6.1 起采用档 A、档 B deferred，见补充 0.6.1）

| 档位 | 部署方配置 | RPO | RTO（含对账与安全重建） |
|---|---|---|---|
| A（默认推荐） | PITR（WAL 归档 + 每日基础备份） | ≤ 5 min | ≤ 4 h |
| B（高可用） | 同步副本（`synchronous_commit = on`，quorum 1）+ PITR | 计划外主库故障切换 = 0；从备份恢复同档 A | 故障切换 ≤ 15 min；从备份恢复同档 A |

平台不强制同步复制（默认，OQ-066）。数值是建议，不构成平台承诺；平台只承诺"在部署方提供的恢复点上，按本 ADR 的流程恢复后不放宽安全状态、不误删数据"。

### 4. 恢复的分类

- **无数据丢失**：同步副本被提升（档 B 的计划外切换）、计划内切换。不进入恢复模式；epoch 规则照常生效（INV-RT-012）。
- **有数据丢失**：异步副本被提升、PITR 或从备份恢复。必须进入恢复模式（决策 5）。运维不确定是否丢失数据时按有数据丢失处理。

### 5. 平台恢复模式（SM-PlatformRecovery，db 模块拥有）

状态与转换（权威定义见 state-machines §13）：

| 状态 | 含义 | 对平台的影响 |
|---|---|---|
| `NORMAL` | 正常运行 | 删除闸门打开（ADR-0027） |
| `SUSPECTED` | 自动检测到回退迹象，尚未由运维确认 | 删除闸门关闭；其余照常；高优先级告警 |
| `RECOVERING` | 运维已声明恢复，正在重建安全状态与对账 | 删除闸门关闭；默认拒绝新建/启动/恢复工作空间与非 platform-admin 的登录，已运行的工作空间不受影响 [默认，OQ-067] |
| `RECONCILED` | 放行条件已满足，等待运维放行 | 同 `RECOVERING` |

**回退迹象**（闭集；任一出现即由检测者以条件更新把 `NORMAL` 置 `SUSPECTED` 并审计）：

1. Agent 在 `Hello` 中上报的 `last_known_epoch` 大于 DB 中该 Shard 的 epoch（已有告警 `runtime.shard.epoch_regression`）。
2. 续传位置超前：Gateway 的 `WatchRevocations`/`WatchRoutes` 续传标记、或 `outbox_cursors.last_txid` 中的事务号大于当前 `pg_current_xact_id()`。
3. Provider 中出现无 DB 记录、且 ID 晚于对应 ID 高水位的卷或实例；SnapshotStore 中出现无 DB 记录、且 ID 晚于快照 ID 高水位的快照对象（ADR-0027 决策 4）。

`SUSPECTED` 不自动转为 `RECOVERING`：只有运维能声明恢复（`admin recovery begin`），也只有运维能在确认误报后解除（`admin recovery dismiss --reason`）。

### 6. 恢复流程（R0–R6）

所有步骤由平台侧运维子命令执行（`idekube-platform admin recovery …`，FR-ADM-008/009；写状态的步骤先写 L0、写失败不执行），每步写审计并可重复执行（幂等）。

- **R0 准备**：停止 server/controller（Gateway 与 Agent 可继续运行，已运行的工作空间不受影响）；把 DB 恢复到恢复点；确认 KEK；对象存储与 Provider 中的对象不回退。
- **R1 声明恢复**：`admin recovery begin --restore-point <RFC3339> --reason <文本> [--revoke-all-pats]`：写 `platform_recovery`（`RECOVERING`、恢复点、操作者）；把 `leases` 与 `shard_leases` 的 `expires_at` 置为当前时间（epoch 不重置，下一次获取取 `GREATEST(epoch, last_known_epoch) + 1`，INV-RT-012）；之后启动 server/controller。
- **R2 安全状态重建**（放行前必须完成）：
  - (a) `admin keys rotate --revoke-all`：全部会话与工作空间访问 token 失效（UC-027）。
  - (b) 轮换全部非 `DECOMMISSIONED` Shard 的 Gateway 与 Agent 服务凭据并重签注册令牌：恢复点之后签发的凭据在 DB 中不存在（持有者认证失败，须以新令牌重新注册），恢复点之后吊销的凭据会复活（轮换使其失效）。
  - (c) **收紧事件重放**：`admin recovery replay --source <L0 目录 | L2 导出文件>` 读取恢复点之后的审计事件，只重放"收紧"类事件（闭集，FR-ADM-009）：用户挂起与注销、会话撤销、PAT 撤销、Identity 停用、成员移除与基础角色降级、附加/平台角色绑定撤销、角色定义中权限的移除、IdP 删除或禁用、`allowAdminAccess` 关闭、`memberInheritance` 阻断、服务凭据吊销。**从不重放放宽类事件**（授予、解封、PAT 创建、IdP 创建等）：它们以"恢复点之后的操作丢失"处理，由当事人重新执行。无法重放的收紧事件（目标已不存在等）列入报告。没有可用审计源时，运维须显式 `--waive-replay --reason`，并建议在 R1 使用 `--revoke-all-pats`（全部 PAT 失效，由用户重建）。
  - (d) 对每个声明 `directorySync` 的 IdP 执行一次完整目录同步（IdP 是用户停用状态的事实来源，FR-IAM-014）。
- **R3 派生资源对账**：每个非 `DECOMMISSIONED` Shard 的 Agent 以 R2(b) 的新凭据连接、获取租约，并完成一次**完整 Resync**（全部分页成功，ADR-0027 决策 3）；SnapshotStore 完成一次完整列举。对账规则：

| 观察 | 处置 |
|---|---|
| DB 中实例非终态，Provider 中不存在（直读确认） | `FAILED(InstanceLost)`（T9，不变） |
| Provider 中的实例无 DB 记录 | 登记、告警，恢复模式下不删除；放行后按 ADR-0027 的实例规则处理（实例不承载持久数据） |
| DB 中卷 `READY`，Provider 中不存在（完整列表与直读一致确认） | 工作空间 `FAILED(VolumeLost)`（T28），清空 `volumeId`/`shardId`；之后的 `start` 须显式选择恢复来源（同 T18/T25） |
| Provider 中的卷无 DB 记录 | 孤儿卷 `UNKNOWN_*`，`RETAINED`，永不自动删除（ADR-0027） |
| SnapshotStore 中的快照对象无 DB 记录 | 登记为无记录快照对象，永不自动删除（ADR-0027） |
| 无记录的卷或快照对象的标签/键指向一个仍存在（非 `PURGED`）的工作空间 | 该工作空间加 condition `RecoveryReviewRequired`（恢复点之后它可能有更新的数据在别处），`start` 返回 `409 RECOVERY_REVIEW_REQUIRED`，直到管理员处置（R4） |
| Agent 以 DB 中不存在的 Shard 注册 | 拒绝；该作用域中的对象只登记为 `UNOWNED`（INV-RT-010） |

- **R4 管理员处置**：`admin recovery report` 输出全部发现（无记录实例/卷/快照对象、`RecoveryReviewRequired` 的工作空间、未重放事件）。对每项：**收养**（把无记录卷重新关联到其标签所指、当前无卷的工作空间；把无记录快照对象经元数据与 checksum 校验后重建 Snapshot 记录，FR-STO-009，P1）、**保留**（维持 `RETAINED`，由管理员日后处理）或**确认可删**（仅经显式确认的 `delete-now`，默认先保存）。管理员处置后清除对应工作空间的 `RecoveryReviewRequired`。
- **R5 放行**：放行条件全部满足时 `platform_recovery` 自动进入 `RECONCILED`，运维执行 `admin recovery complete` 进入 `NORMAL`：
  1. 每个非 `DECOMMISSIONED` Shard 自 R1 之后完成至少一次完整 Resync，或由管理员以理由显式排除（被排除的 Shard 的删除闸门保持关闭，直到它完成完整 Resync）；
  2. R2 (a)(b) 完成；(c) 完成或已豁免并记录理由；(d) 完成或不存在声明 `directorySync` 的 IdP；
  3. 不存在未处置的 `RecoveryReviewRequired`（处置包括"接受保留"）。
  放行时，删除闸门打开；恢复模式期间登记的孤儿记录的宽限重新计算为 `eligibleAt = max(原值, 放行时刻 + gracePeriod)`（ADR-0027 决策 5）；`maintenanceMode` 恢复为 R1 之前的值。
- **R6 报告**：`complete` 写一条告警级审计 `platform.recovery.completed{restorePoint, lostWindow, replayed, waived, adopted, retained}`。

### 7. 与租约、凭据与会话的关系（汇总）

| 状态 | 恢复后的规则 |
|---|---|
| Shard 租约 / epoch | 获取取 `GREATEST(epoch, last_known_epoch) + 1`（INV-RT-012，不变）；R1 置过期，避免恢复点时刻的持有者记录误判仍有效 |
| `global_lease` | R1 置过期；持有者标识每次获取唯一（ADR-0018 补充 0.3.8 §7，不变） |
| Agent / Gateway 服务凭据 | R2(b) 全部轮换 |
| 会话、工作空间访问 token | R2(a) 签名密钥轮换后全部失效 |
| PAT | R2(c) 重放 PAT 撤销；无审计源时 `--revoke-all-pats` |
| 用户状态、Identity、成员身份、角色绑定、角色定义 | R2(c) 只重放收紧；R2(d) 以 IdP 为准再同步 |
| 撤销条目（`revocations`） | R2(a) 之后旧 token 全部失效，恢复点之后丢失的撤销条目不再需要 |

## 后果

- 正面：事实来源只有一个，回退问题集中到一处对账；回退迹象自动关闭删除闸门（运维忘记声明恢复也不会误删，见 ADR-0027 决策 2 的独立防线）；安全状态在放行前不会比恢复点之后更宽松；步骤可演练、可审计。
- 负面：有数据丢失的恢复会让新建/启动与普通用户登录在恢复期间不可用（OQ-067）；R2(a) 让全部用户重新登录；R2(c) 依赖审计源的保留期；恢复点之后的放宽类操作需要当事人重做。
- 风险：L0 与 L2 都不可用时只能豁免重放，此时恢复点之后的 PAT 撤销等收紧只能靠 `--revoke-all-pats` 与人工核对；该残余风险写入运维手册。
- 需同步的工件：C-005、A-004、AP-1、NFR-OPS-004、FR-ADM-009（新增）、FR-STO-009（新增）、db spec §4.7、state-machines §13（SM-PlatformRecovery）与 SM-Workspace T28、INV-STO-006/007、FS-051 改写、FS-058（新增）、AC-NFR-OPS-004 改写、AC-ADM-010/011（新增）、T-OPS-01、T-BASE-13（新增）、README OQ-053/066/067。

## 补充（0.6.0）：恢复流程由 ADR-0030 取代

- **被取代**：决策 4（恢复的分类）、决策 5（四状态恢复模式、`SUSPECTED`、恢复期间拒绝登录的默认）、决策 6（R0~R6 人工流程、收紧事件重放、`complete` 与放行条件）、决策 7（恢复后的凭据规则），以及决策 2 表中"本地审计文件（L0）与外部审计 Sink（L2）作为恢复点之后安全事件的来源"一行。取代者为 [ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md)：以数据库身份变化自动触发"世代变更"，在同一事务内失效全部短期凭据、使旧位置过期、顺延基于时间的删除，删除按 Shard/Store 对账后自动恢复，撤销条目由仍在运行的读取方回灌。
- **仍有效**：决策 1（不使用任何 CRD）、决策 2 中 PostgreSQL、KEK 与对象存储的备份要求、决策 3（推荐档位与 OQ-066）。
- 本 ADR 的 R3 对账表中"Provider 中的卷无 DB 记录 → 永不自动删除"与"`RecoveryReviewRequired`"两条规则由 ADR-0030 决策 8 沿用。

## 补充（0.6.1）：采用档 A，档 B deferred（所有者裁决 12；关闭 OQ-066）

所有者裁决 12（0.6.1）：RPO/RTO 采用档 A（定期备份 + WAL 归档 PITR，RPO ≤ 5 min，RTO ≤ 4 h），关闭 OQ-066；同步备库（档 B）的设计 deferred，可能在更远的未来添加。

- **决策 3 改为**：平台的数据库灾备目标是**档 A**——部署方配置连续 WAL 归档（`archive_timeout` ≤ 300 s，使归档间隔不超过 RPO）与周期基础备份（默认每日），RPO ≤ 5 min，RTO ≤ 4 h。RTO 从开始恢复数据库算起，到平台恢复服务为止，包括 PITR 回放、世代变更（ADR-0030 决策 3）与各 Shard 的首次对账；不包括恢复后的人工复核。RTO 的前提是数据库规模与回放速度满足"基础备份恢复 + 一天的 WAL 回放 ≤ 3 h" [Assumption：验证方式为 AC-NFR-OPS-004 的恢复演练；超出时缩短基础备份间隔]。平台的恢复演练与验收按档 A 进行；`admin preflight` 检查 `archive_mode`、`wal_level`、`archive_command` 与 `archive_timeout`，不满足档 A 时警告（不阻止启动）。数据库由部署方运行，因此 RPO/RTO 是"按安装文档配置时可达到并经演练验证的目标"，不是平台对任意部署的保证。
- **档 B（同步备库）deferred**：本 ADR 决策 3 表中的档 B 不再是当前可选的推荐档位，而是未来可能添加的设计，不在任何里程碑内。平台不要求、不检测、也不依赖同步复制。部署方自行启用同步复制不会改变平台行为：数据库身份变化同样按 ADR-0032 的自动判定处理（同步副本被提升时通常判定为无丢失）。
- **决策 4 中"同步副本被提升（档 B 的计划外切换）、计划内切换为无数据丢失"一句**（已被 ADR-0030 取代）不再适用：是否丢失由 ADR-0032 逐次判定，不按切换类型预设。
- 逻辑备份（`pg_dump`）仍受支持（ADR-0030 决策 10），但不满足档 A 的 RPO，只作为补充手段。

## 补充（0.6.1 二）

- 补充 0.6.1 中"数据库身份变化同样按 ADR-0032 的自动判定处理"与"是否丢失由 ADR-0032 逐次判定"两句随 ADR-0032 撤回而失效：任何身份变化都执行 ADR-0030 的世代变更（不自动作废会话，ADR-0033）。档 A 与档 B deferred 不变。
