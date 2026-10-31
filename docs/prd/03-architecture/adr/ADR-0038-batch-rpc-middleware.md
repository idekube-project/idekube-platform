# ADR-0038：批量 RPC 的中间件模式（逐项事务、审计、部分成功、幂等与授权）

| 项目 | 值 |
|---|---|
| 状态 | proposed（0.7.1 新增，变更请求 C2；登记为 OQ-090；须在 MS-02 的 T-WS-13 与 T-WS-16 开始前由所有者裁决，裁决前不实现）；0.7.2：所有者 2026-10-31 决定保持 open、MS-02 开工前决定；补充 0.7.2 同步幂等键按主体划分与 ADR-0039 的单元事务执行器 |
| 日期 | 2026-10-31 |
| 关联需求 | FR-RT-015, FR-WS-006, FR-OBS-001, NFR-SEC-010, INV-OBS-001, AC-WS-029 |
| 相关 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) 补充 0.4.0 第 4 条（批量操作的事务粒度，本 ADR 不改变其语义）；[ADR-0008](ADR-0008-api-style.md)（决策 6 幂等、补充 0.7.1 的注解与错误码）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（强制审计层）；[ADR-0017](ADR-0017-authorization-model-v2.md)（每个 RPC 恰好一个授权声明）；[ADR-0020](ADR-0020-module-dependency-direction.md) 补充 0.7.1 第 2 条（中间件在 `internal/apiserver`） |
| 上游 | MS-00 实现（`internal/apiserver` 的写 RPC 中间件、`db.NewBatchRunner`）与变更请求 C2 |

## 背景

MS-00 实现的写 RPC 模型是"一个写 RPC 一个事务，事务由中间件持有"：中间件依次完成认证、授权，在同一事务中经 `db.IdempotencyStore` 处理 `Idempotency-Key`，调用处理器（领域服务经 `apiserver.NewJoiningTxRunner` 加入该事务），以方法的 `(idekube.audit_action)` 经 `observability.Auditor` 在同一事务中写 SUCCESS 审计事件（outbox，强制审计层），提交后再镜像到 L0 本地审计文件；失败的 RPC 回滚，并在单独的事务中记录 FAILURE 或 DENIED 事件。读方法以标准选项 `idempotency_level = NO_SIDE_EFFECTS` 识别，不开事务。

ADR-0004 补充 0.4.0 第 4 条为批量管理 RPC（`ArchiveShardWorkspaces`、`RetryArchive{shard_id}`、`PurgeShardDeletedWorkspaces`）规定了"每个工作空间一个短事务、可部分成功、汇总审计、按子键幂等"，db 提供了 `db.BatchRunner`。但上述中间件模型套不进来：

1. 中间件在处理器外围开一个事务，批量 RPC 若照此执行就是一个长事务，正是 ADR-0004 补充 0.4.0 要避免的（压住提交水位、阻塞续约）。
2. 审计事件每个 RPC 一条、写在那个事务里；批量操作需要每个子项的审计写在子项自己的事务里，另有一条汇总。
3. 幂等记录在那个事务里开始与完成；`db.BatchRunner` 要求父记录在子项之前已经存在（"whose record the caller began beforehand"），并以 `key + "/" + itemID` 记录子项。
4. 中间件没有办法在启动时识别一个方法是批量方法。

## 决策驱动因素

1. 不改变 ADR-0004 补充 0.4.0 第 4 条的语义。
2. 批量方法与普通写方法有同样的强制保证：处理器无法绕过授权、审计与幂等（INV-OBS-001）。
3. 复用 `db.BatchRunner`，新增机制最少。
4. 中间件在启动时静态识别批量方法，与识别读方法的方式一致。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A 方法选项标记批量方法，中间件提供子项执行器（**建议**） | 中间件不在处理器外围开事务；父幂等记录、子项事务与子项审计、汇总审计都由中间件完成，处理器只选出子项并给出每项的命令 | 满足驱动 1~4；新增一个方法选项与一个上下文中的执行器 |
| B 处理器自行管理 | 中间件对批量方法只做认证与授权，事务、审计与幂等由处理器调用 `db.BatchRunner` 与 `Auditor` 完成 | 每个批量处理器重复同一套逻辑，可能遗漏审计或幂等，违反驱动 2 |
| C 异步作业 | RPC 只创建作业记录并返回作业 ID，controller 执行子项，客户端轮询 | 需要新的实体与状态机，与现有同步的 `WorkspaceBatchResponse` 契约不一致；一个 Shard 至多 `maxInstancesPerShard` 个子项，同步执行足够；规模证明需要时再立 ADR |
| D 整批一个事务 | 保持一个 RPC 一个事务 | ADR-0004 补充 0.4.0 已否决（长事务） |

## 决策（proposed）

1. **识别**：在 `proto/idekube/annotations.proto` 新增方法选项 `BatchSpec batch = 51105;`，`message BatchSpec { string item_audit_action = 1; }`（名称 `(idekube.batch)` 与 `item_audit_action` 待所有者批准）。只有一元写方法可以声明它；声明了它的方法必须同时声明 `(idekube.authz).permission`、不得声明 `idempotency_level = NO_SIDE_EFFECTS`、响应必须是逐项结果（如 `WorkspaceBatchResponse`）且不含机密字段，否则服务启动失败。当前声明它的方法：`ArchiveShardWorkspaces`、`RetryArchive`、`PurgeShardDeletedWorkspaces`。
2. **事务**：中间件不在批量方法的处理器外围开事务。顺序为：
   - 认证与批级授权，与普通 RPC 相同（拒绝时在单独事务中记 DENIED）；
   - 有 `Idempotency-Key` 时，在自己的短事务中开始父记录 K（主体、方法、请求哈希）：K 已完成 → 返回存储的响应；K 存在但未完成（进行中或此前中断）→ 继续执行，已记录的子项由 `db.BatchRunner` 重放、不再执行；同一键用于不同请求 → `ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`；
   - 调用处理器。处理器在已授权的作用域内选出子项（如该 Shard 上满足条件的工作空间），调用中间件放入上下文的子项执行器（包装 `db.BatchRunner`，带 K）。每个子项一个短事务：处理器给出的函数写该子项的命令（领域服务经 `NewJoiningTxRunner` 加入子项事务）；结果为 `SUCCEEDED` 时，中间件在同一事务中写该子项的审计事件，提交后镜像到 L0；
   - 处理器返回后，中间件在最后一个短事务中写汇总审计事件并以响应完成 K，提交后镜像到 L0，然后才发送响应。
3. **部分成功**：批量开始执行后，RPC 返回 OK 与逐项结果（成功、跳过及原因、失败及原因、因前提变化未执行），子项失败不是 RPC 错误。只有以下情况返回错误：认证、授权或参数校验失败；在任何子项执行前检查的批级前提不满足（如 Shard 已不是 `DRAINING` → `FAILED_PRECONDITION/SHARD_NOT_DRAINING`）；执行中出现基础设施错误（如数据库不可用）。最后一种情况下已提交的子项保留，汇总事件以 `FAILURE` 在单独事务中记录，K 保持未完成，以同一键重试即可续做。
4. **幂等粒度**：RPC 级的 `Idempotency-Key` 为 K，子项记录在 `K + "/" + itemID`（`db.BatchRunner` 现有行为）。重试时已记录的 `SUCCEEDED`/`SKIPPED` 子项重放，`NOT_RUN` 与未记录的 `FAILED` 子项重新执行。同一键的并发请求在每个子项记录行上串行（后到者等前者的子项事务提交后读到结果并重放）。没有 `Idempotency-Key` 的批量请求不可续做，重发即重新选择子项并执行（每个子项的命令本身幂等，如 `stop` 对已停止者无副作用）。
5. **授权**：按批授权一次——RPC 的唯一权限（如 `workspace.archive.shard`、`workspace.purge.shard`、`workspace.archive.retry`）以批的作用域（Shard，或 `RetryArchive{workspace_id}` 时的该工作空间）为资源判定。子项只能由处理器从该作用域内选出；批量 RPC 不接受客户端给出的、跨越授权作用域的任意子项列表（将来需要时另立 ADR，逐项授权）。子项的领域规则（状态守卫、`LockShardStatus` 复核）在子项函数中判定，不满足即 `SKIPPED` 或 `NOT_RUN` 并带原因。
6. **审计命名**：汇总事件的 action 为 RPC 自身的审计动作，批量方法必须显式声明 `(idekube.audit_action)`（按方法名推导会得到 `shard_workspaces.archive` 这类与 workspace spec §11 不一致的名字）：`ArchiveShardWorkspaces` 用既有的 `workspace.shard_archive_requested`；`RetryArchive` 与 `PurgeShardDeletedWorkspaces` 的汇总动作建议为 `workspace.shard_archive_retry_requested` 与 `workspace.shard_purge_requested`（随 OQ-090 由所有者确认）。汇总事件的`details` 含批的作用域、各结果的计数，以及 `SKIPPED`/`FAILED`/`NOT_RUN` 子项的 ID 与原因（至多 `batchAuditItemLimit` 项，默认 100 [Assumption，A-012]，超出只计数）。子项事件的 action 为 `item_audit_action`，取 workspace spec §11 中对应单个工作空间的既有动作：`workspace.archive_requested`（`ArchiveShardWorkspaces`）、`workspace.archive_retried`（`RetryArchive`）、`workspace.purge_requested`（`PurgeShardDeletedWorkspaces`），使按工作空间查询的审计能看到批量造成的变化；子项事件与汇总事件共用 `request_id`，`details.batch` 记汇总事件的 action。`SKIPPED`/`FAILED` 子项没有单独的事件，只在汇总中出现。
7. **可观测性**：逐项结果计入各模块已有的指标（如 workspace 的 `idekube_workspace_batch_items_total{operation, outcome}`），中间件不另设指标。
8. **不适用**：系统发起的批量命令（`StopAllForTeam`、`StopAllForUser`、`ApplyMemberRemoval`）不经 RPC 中间件，仍由各自的消费者直接使用 `db.BatchRunner` 并以 actor `SYSTEM` 审计（db spec §4.6，不变）。

## 后果

- 正面：批量方法与普通写方法有同样的强制保证；处理器不接触事务、审计与幂等记录；`db.BatchRunner` 的子键幂等直接复用。
- 负面：中间件多一种执行路径与一个方法选项；汇总事件写在全部子项之后，进程在最后一个子项与汇总之间崩溃时只有子项事件（以同一键重试会补写汇总；不带键的请求则不会）；RPC 的响应时间随子项数线性增长（一个 Shard 至多 `maxInstancesPerShard` 项）。
- 需同步的工件（批准后）：`proto/idekube/annotations.proto`、workspace interfaces（三个批量 RPC 的选项）、db spec §4.6（指向本 ADR）、architecture §9（事务行）、implementation-plan T-BASE-08 的后续任务与 T-WS-13/T-WS-16、AC-WS-029 (5)、traceability §5.21。

## 补充（0.7.2）：幂等键按主体划分与子项键的分隔符；与 ADR-0039 共用单元事务执行器

上游：所有者 2026-10-31 批准的 MS-00 审查修复（修复任务 F2/F3 已实现）与 ADR-0039（proposed）。本补充只追加，本 ADR 仍为 proposed（OQ-090，所有者 2026-10-31：保持 open，MS-02 开工前决定）。

- 幂等键按主体划分（`idempotency_keys` 主键 `(principal_id, key)`，迁移 000006）：父记录与子项记录属于同一主体，`db.BatchRunner.Run(ctx, idempotencyKey, principalID, itemIDs, fn)` 带主体参数。子项键为 `key + db.IdempotencySubKeySeparator + itemID`（分隔符 `/`）；客户端提供的 `Idempotency-Key` 含 `/` 时返回 `INVALID_ARGUMENT/INVALID_ARGUMENT`，子项记录因此不会与任何客户端键相撞（ADR-0008 补充 0.7.2 第 2 条）。
- ADR-0039 的 `PER_MESSAGE` 流与本 ADR 的批量方法都由中间件持有每个单元的事务与审计；两者共用同一个单元事务执行器。ADR-0039 先实现（T-RT-03 在 MS-01），本 ADR 裁决时按它对齐。
