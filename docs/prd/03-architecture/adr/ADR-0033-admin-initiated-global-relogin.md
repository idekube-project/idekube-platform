# ADR-0033：撤回自动的会话作废——数据库世代变更不再强制全员重新登录，由管理员决定

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.1 新增）。落实所有者裁决 13（0.6.1）："干脆别做这个功能，清除掉所有的此类保护；管理员来决定要不要按下按钮让所有人重新登录。"**取代** [ADR-0032](ADR-0032-database-switchover-loss-judgement.md) 的全部决策（ADR-0032 整体 superseded，作为撤回记录保留）；[ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md) 决策 3 (c)（世代变更时自动写全局撤销条目 `ALL`）、决策 6 第 1 条（"用户只需重新登录一次"）与对比表、后果中相应的表述；ADR-0030 补充 0.6.1 中关于无丢失判定的各条。**0.6.3：补充（0.6.1 二）中"Shard/Store 对账照常进行但不拒绝启动与恢复"superseded by [ADR-0036](ADR-0036-reject-start-before-shard-reconciled.md)**（所有者对 OQ-067 的裁决：对账前拒绝新建、启动、恢复）；补充 0.6.3：`revoke-sessions` 的持久性（REL-100），见文末 |
| 日期 | 2026-10-22 |
| 关联需求 | NFR-OPS-004, NFR-SEC-005, FR-ADM-009, FR-IAM-008, INV-IAM-003, SM-PlatformRecovery, AC-ADM-010, FS-051 |
| 上游 | 所有者裁决 13（0.6.1） |

## 决策

1. **不做自动的无丢失判定**：ADR-0032 的写入者登记与确认、每连接写入计数（`db_write_seq`）、判定窗口与 `503 DB_IDENTITY_CHANGING`、`LOSSLESS`/`POSSIBLE_LOSS` 分类、实体 DbWriter、`IDENTITY_CHANGED_LOSSLESS` 全部删除；随之删除的 ID：AC-ADM-012、FS-066、INV-OBS-008（行保留为"已删除"，ID 不复用）。
2. **世代变更不再自动作废会话与 token**：ADR-0030 决策 3 的 (c) 删除；世代变更事务只做 (a) 世代加 1、(d) `deletion_not_before`、(e) 各范围标为未对账、(f) 告警与审计。用户不会因为数据库切换或恢复而被强制重新登录。
3. **管理员显式操作"全员重新登录"**：平台侧运维子命令 `idekube-platform admin recovery revoke-sessions --reason <文本>`（写 L0，FR-ADM-008），以及 `admin recovery begin` 的选项 `--revoke-sessions`：写一条撤销种类 `ALL` 的条目（`issued_before = now()`），此前签发的全部会话（含刷新）与工作空间访问 token 对新请求失效；PAT 与服务凭据不受影响（PAT 另有 `--revoke-all-pats`）；已建立的连接不关闭。告警级审计 `platform.recovery.sessions_revoked`。控制台恢复页把它作为一个按钮提供给平台管理员（`platform-admin`）。是否执行由管理员决定，平台不自动执行，也不在报告中把它设为必经步骤。
4. **保留的正确性与数据安全机制**（不属于"强制重新登录/自动安全处置"）：数据库身份检测与世代、位置带世代与旧位置回退全量快照、超前位置拒绝续传（ADR-0030 决策 1、2）——删除会导致读取方跳过或重复事件；epoch 单调（INV-RT-012）；按范围对账后才恢复删除、`deletion_not_before`、无墓碑不自动删除（ADR-0027、ADR-0030 决策 5）；逻辑恢复的支持与 KEK 要求。
5. **保留但需所有者确认是否也属于"此类保护"**：撤销回灌（ADR-0030 决策 4：仍在运行的读取方把丢失的撤销条目提交回来，只会多拒绝）与"需复核的主体"报告。默认保留（它不强制任何人重新登录）。

## 后果

- 正面：没有写路径开销与判定窗口；数据库切换与恢复对用户透明。
- 负面（所有者接受）：数据库回退后，恢复点之后被撤销的会话与工作空间访问 token 在管理员执行 `revoke-sessions` 之前（或在其自然过期之前，工作空间访问 token ≤ 24 h，会话按刷新周期）可再次使用；撤销回灌只覆盖仍在读取方中的条目。
- 需同步的工件：NFR-OPS-004、NFR-SEC-005、FR-ADM-009、FR-IAM-008、INV-IAM-003、SM-PlatformRecovery、domain-model、db spec/interfaces、identity、data-flow §13、UC-032、AC-ADM-010、AC-NFR-OPS-004、FS-051、T-BASE-13、README 术语。

## 补充（0.6.1 二）

所有者裁决（"不要让租约过期，Shard 对账也不要 503，这不是什么重要的问题，简单改动一下"）：世代变更不再让租约过期（取代 ADR-0030 决策 3 (b)），Shard/Store 对账照常进行但不拒绝启动与恢复（删除 ADR-0030 决策 5 中的 `503 SHARD_RECONCILING`）；删除前的对账门槛、`deletion_not_before`、撤销回灌与 `--revoke-all-pats`/`--keep-pats` 不变。

## 补充（0.6.3）：`revoke-sessions` 不依赖撤销条目的保留期（REL-100）

- `admin recovery revoke-sessions`（及 `begin --revoke-sessions`）在写入 `ALL` 撤销条目的**同一事务**中，把 `created_at < issued_before` 且未撤销的会话置为已撤销（`sessions.revoked_at = now()`，与回灌中 `session` 种类的处理一致）；这些会话的 refresh token 此后不能再刷新，与 `ALL` 条目是否仍在保留期内无关。
- `revocations` 的清理规则：`ALL` 条目保留不短于 `auth.refreshAbsoluteTTL`（默认 30 d）；其他种类不变。
- 对账前拒绝启动的范围见 ADR-0036。
