---
title: 后台任务
---

不属于请求的工作以**任务**形式运行：`jobs` 表中的一行，任何 API 服务器副本都可以接手。周期性工作，例如停止空闲工作空间，是由**调度计划**放入队列的任务。没有领导者：每个副本都运行任务并维护调度计划，数据库确保每个任务同一时间只运行一次。

## 生命周期 {#lifecycle}

```
queued ──claim──▶ running ──▶ succeeded
  ▲                  │
  └──── backoff ◀────┤ (attempts left)
                     ├──▶ failed      (attempts spent, or a permanent error)
                     └──▶ cancelled   (by a person)
```

- **认领。** 一个副本最多同时运行 `jobs.concurrency` 个任务，并在槽位空出后立即填补：长任务只占用自己的槽位。它使用 `FOR UPDATE SKIP LOCKED` 取得到期任务，将其标记为 `running`，并持有 30 秒租约，在任务运行期间每 10 秒续租一次。如果无法在租约可能到期前续租，它会取消任务，而不是在另一个副本可能已经接手的情况下继续运行。
- **崩溃恢复。** 租约过期的任务会被任何副本重新认领，因此被崩溃、驱逐或滚动升级中断的任务会自行恢复。因此，任务必须是幂等的。
- **防护。** 每次认领都会递增 `attempts`，只有仍然持有该任务的认领才能记录结果。停滞到租约到期之后的副本无法覆盖接手副本的结果。
- **重试。** 失败的尝试会在 10 秒、20 秒、40 秒……后重试，最长间隔为一小时，直到用完该类型的尝试次数。再次请求也无法解决的错误会使任务立即失败：客户端错误（`apierr` 4xx，但 408、425 和 429 除外）、被破坏的不变量，或由 `apierr.Permanent` 包装的错误。每次尝试都随副本一同终止的任务会被视为遭遗弃并失败。
- **取消。** 取消正在运行的任务会通知所有副本立即续租；运行该任务的副本会发现它已不再被持有，并取消任务的上下文。
- **关闭。** 停止的副本不再认领任务，并给正在运行的任务 15 秒完成。随后取消这些任务并将它们交还队列，使其立即到期且不消耗本次尝试，供另一个副本运行。
- **保留。** `jobs.prune` 任务会删除早于 `jobs.retention_days` 的已完成任务。

## 调度计划 {#schedules}

声明了 `Every` 的类型会在 `job_schedules` 中获得一行。推进调度计划和将其运行加入队列，会在锁定行上的同一个事务中完成；未完成的运行持有键 `schedule:<kind>`，因此无论有多少副本，一个调度计划都不会同时运行两次。操作员可以在 **后台任务** 页面或通过 `/v1/job-kinds` 更改间隔、暂停调度计划或立即运行。

## 编写任务 {#writing-a-job}

模块在 `module.Module.Jobs` 中列出其任务类型：

```go
jobs.Kind{
    Name:        "storage.collect_orphans",
    Every:       10 * time.Minute, // omit for jobs that are only enqueued
    MaxAttempts: 5,
    Timeout:     5 * time.Minute,
    Run: func(ctx context.Context, job *jobs.Job) error {
        in, err := jobs.Decode[Input](job)
        ...
        job.Result = map[string]int{"deleted": n} // shown on the job
        return nil
    },
}
```

并在请求事务中将任务加入队列，使任务恰好在请求它的变更存在时存在：

```go
d.Jobs.Enqueue(ctx, tx, "notification.send", payload, jobs.Options{Key: "notify:" + id, Actor: actor})
```

`Key` 会使入队操作在另一个排队任务持有该键时不添加任务，而是将排队的持有者提前到两个运行时间中较早的一个。因此，手动运行调度计划会立即运行其待执行的运行。该键下正在运行的任务不会吸收入队请求：一个新任务会排在它后面，等待它完成，因此工作进行期间到达的触发（例如文件再次更改）不会丢失。因此，一个键最多有一个正在运行的任务和一个排队任务。
