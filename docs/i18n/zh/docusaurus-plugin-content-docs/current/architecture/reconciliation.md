---
title: 期望状态与调和
sidebar_label: 调和
---

工作空间和存储卷是**受调和的资源**。API 请求记录应当存在的内容；调和器使集群与之匹配，并记录观察结果。调和器采用 level-triggered（按当前状态触发）方式：它作用于当前行，而非更改该行的事件，因此可以安全地在每个副本上运行、崩溃和重复执行。

## 列 {#the-columns}

每张受调和的表都有相同的列（参见 `core/reconcile`）：

| 列 | 含义 |
|---|---|
| `generation` | 期望状态每次更改时递增。 |
| `observed_generation` | 已记录的 `phase` 所描述的代次。 |
| `reconcile_at` | 该行下次到期的时间。`NULL` 表示将其搁置到下次更改。 |
| `lease_until` | 副本持有该行的截止时间；没有副本持有时为 `NULL`。 |
| `claims` | 该行被认领的次数：作为结果的防护令牌。 |
| `failures` | 自上次成功以来连续失败的尝试次数，用于退避。 |
| `deleted_at` | 请求删除时设置。该行会保留到外部资源消失。 |
| `phase` | 最近一次观察到的状态。 |
| `status_code`、`status_message` | 最近一次尝试失败的原因，包括[错误码](../api.md#errors)和可显示的文字；或者，在成功后，工作节点对资源的说明。 |

请求处理器更改该行并调用 `reconcile.Request()`，后者会递增 `generation`，并在提交后通过 Valkey 发布唤醒消息。表上的触发器 `reconcile_requested` 会使代次发生变化的行立即到期并清除其失败记录，无论是哪段代码更改了它。

## 认领、执行、记录 {#claim-act-record}

```mermaid
sequenceDiagram
  participant H as API handler
  participant DB as PostgreSQL
  participant R as Reconciler (any replica)
  participant D as Driver
  H->>DB: change row, generation += 1 (the trigger: reconcile_at = now())
  H-->>R: wake (Valkey, best effort)
  R->>DB: claim due rows FOR UPDATE SKIP LOCKED: lease_until = now() + 60 s, claims += 1, reconcile_at = NULL
  Note over R,DB: The claim commits. No transaction is held while acting; the lease is renewed every 20 s.
  R->>D: apply or delete (idempotent)
  D-->>R: observation
  R->>DB: lock row, compare claims, look at reconcile_at
  alt still this claim's, and not due
    R->>DB: phase, status, observed_generation, next reconcile_at, lease_until = NULL
  else due again meanwhile
    R->>DB: lease_until = NULL, outcome dropped
  else claimed by another replica
    Note over R,DB: nothing recorded
  end
```

1. **认领。** 调和器使用 `FOR UPDATE SKIP LOCKED`，从它持有的工作节点中取出已到期且未被租用，或租约已过期的行。每行租用 60 秒，记录一次认领并清除 `reconcile_at`。
2. **执行。** 它在任何事务之外，使用根据该行构建的规范调用驱动。每个副本对一张表最多同时处理 32 行，一行完成后立即为下一行腾出位置。处理器运行期间会续租；如果处理器无法在租约可能到期前续租，就会被取消，运行超过 2 分钟的处理器也会被取消。
3. **记录。** 它再次锁定该行。如果 `claims` 仍与本次认领相同，且期间没有任何操作使该行到期，就存储结果、安排下次访问并释放租约。如果该行在此期间被更改或提醒，观察结果可能已经过期：丢弃结果并释放租约，已经到期的该行会立即再次被认领。如果租约到期后另一个副本认领了该行，则不记录任何内容。

每个副本对每张受调和的表运行一个这样的循环。循环会在收到总线消息、任何处理器完成时唤醒，并且至少每 2 秒唤醒一次。副本停止时，处理器有 15 秒完成；未完成的处理器会被取消，其行会被释放并立即到期。

## 为什么跨副本也安全 {#why-this-is-safe-across-replicas}

- **不会重复处理。** `SKIP LOCKED` 让并发认领跳过彼此的行，租约则防止其他副本处理已认领的行，直到租约被释放或到期。更改该行不会破坏租约，因此即使正在删除一行，也绝不会有两个副本同时对它执行操作。
- **崩溃不会丢失任何内容。** 如果副本在认领和记录之间终止，租约会到期，另一个副本会重复这项工作。驱动调用是幂等的，因此重复执行无害。
- **调和期间的更改不会丢失。** 更改会使该行到期，因此被它超越的那次访问的结果会被丢弃；该次访问释放该行后，会立即再次调和。
- **滞后的副本无法覆盖更新的结果。** 如果副本停滞到租约到期之后，另一个副本认领了该行，`claims` 就不再匹配，第一个副本不会记录任何内容。
- **丢失唤醒消息只会增加延迟。** 无论如何，循环都会轮询数据库。

## 失败 {#failures}

失败的处理器会保留该行的阶段。错误会像 API 中一样统一分类一次（`apierr.Errors.Classify`）：

- `status_code` 和 `status_message` 说明可以显示的内容：工作节点的 Agent 不在线时为 `worker_unreachable`，Agent 拒绝时为 `worker_error` 或 `worker_outdated`，其他情况为 `internal_error`。内部出错细节会连同该行的 ID 写入日志，而不会提供给用户。
- 持续失败时，该行会在 5 秒、10 秒、20 秒……后重试，最长间隔为 5 分钟。当再次请求也无济于事时，例如工作节点的 Agent 不理解该行请求的内容（`worker_outdated`），该行会被搁置：在它发生更改时，或工作节点集群的快照发现实际情况与其所述不符时再试；快照会在 Agent 每次连接时以及每 10 分钟获取一次。正在删除的行会在每次快照时再次检查，直到消失。任何行都不会被放弃：操作员修复问题后，无需任何人改动该行，系统就会继续处理它。
- 可能会自行恢复的失败记录为警告，平台自身的故障记录为错误，处理器中的 panic 只会使该行的本次尝试失败。

## 工作节点 {#workers}

每个工作空间和存储卷都属于一个[工作节点](worker.md)，记录在 `worker_id` 列中（等待第一个工作空间的存储卷没有工作节点，也没有需要调和的内容），只有连接了该工作节点 Agent 的副本才能对其执行操作。因此，副本只认领其持有工作节点的到期行，并在 Agent 每次连接时唤醒调和器。

- **所有 Agent 都断开连接的工作节点不会被调和。** 其行保持到期状态，并由该工作节点的 Agent 下次连接到的副本接手。UI 会将该工作节点显示为离线。
- **集群发出提醒。** Agent 报告发生更改的对象；其行会立即到期，而不更改 `generation`（`reconcile.Nudge`）。在每次连接时以及每十分钟，Agent 还会发送集群所持全部内容的快照，与快照不同的行会被提醒（参见[追赶](worker.md#catching-up)）：任何行都无需通过定时器来发现集群中发生的变化。上述防护会丢弃被提醒超越的那次访问的结果，使提醒不会因该次访问重新排队而丢失。
- **应在失联工作节点上运行的内容不计费。** 任务 `workspace.mark_unreachable` 会将位于已五分钟没有消息的工作节点上、状态为 `running` 或 `starting` 的工作空间转为 `unreachable`。它们保留配额，但不消耗额度。Agent 恢复连接后会报告其对象，使其再次得到检查。

## 下次访问 {#next-visit}

处理器返回一个结果，说明何时再次检查：

| 资源 | 观察到的状态 | 下次访问 |
|---|---|---|
| 工作空间 | `running` | 搁置到下次更改或提醒 |
| 工作空间 | `starting`、`stopping`、`deleting` | 2 秒 |
| 工作空间 | `failed` | 15 秒 |
| 工作空间 | `stopped` | 搁置到下次更改 |
| 存储卷 | `ready` | 搁置到下次更改 |
| 存储卷 | `pending`、`failed` | 30 秒 |
| 存储卷 | `deleting` | 10 秒 |

## 删除 {#deletion}

删除会设置 `deleted_at` 并请求调和。随后处理器调用驱动的删除方法，直到驱动报告不再有任何内容。只有这时，该行才会在记录事务中移除，同时执行模块的清理：对于工作空间，随它创建的存储卷会被删除，除非另一个工作空间挂载了它们；它对其他存储卷的挂载会被移除。

删除用户在更高一层采用相同方式：用户被标记为 `deleting`，每个模块释放该用户拥有的内容，当不再有工作空间或存储卷引用该用户时，一个计划[任务](jobs.md)会移除该行。
