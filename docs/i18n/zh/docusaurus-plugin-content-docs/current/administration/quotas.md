---
title: 配额
---

配额限制一个[团队](teams.md)可同时持有的资源（并发资源上限，不同于消耗性[额度](billing.md)）。它包含七个资源维度、可选的各设备类别限制，以及（个人团队的）`max_owned_teams`：

| 维度 | 单位 | 计入的内容 |
|---|---|---|
| `workspaces` | 数量 | 团队中每个并非正在删除的工作空间，无论运行还是停止。 |
| `cpu_m` | 毫核 | 期望状态为运行的工作空间的 CPU 限制。 |
| `memory_mb` | MiB | 期望状态为运行的工作空间的内存限制。 |
| `gpu` | 设备数 | 期望状态为运行的工作空间所使用的 GPU 和 NPU，不限类别。 |
| `storage_mb` | MiB | 团队中每个并非正在删除的存储卷的大小，无论是否挂载，包括主目录卷。 |
| `archive_mb` | MiB | 上传时预留存储卷全额容量，上传完成后按压缩大小计入，直到恢复或删除。 |
| `bandwidth_mbps` | Mbit/s | 期望状态为运行的工作空间的带宽限制，适用于工作空间受限的情况（见下文）。 |

停止工作空间会释放其 CPU、内存、GPU 和带宽。它仍计为一个工作空间，其存储卷仍计入存储。

## 优先级与基础配额 {#precedence-and-baseline-quotas}

团队的有效资源配额按以下顺序确定：

1. 生效中的[临时配额覆盖](#temporary-quota-overrides)（如果已设置且尚未过期）。
2. 团队自身的永久基础配额（`PATCH /v1/teams/{team_id}`）。
3. 其有效[套餐](billing.md#plans)（生效中的临时套餐覆盖、永久分配的套餐，或其类型 `personal` / `shared` 的默认套餐）。
4. [运行时设置](settings.md)中的 `teams.personal_quota` 或 `teams.team_quota`。

团队自身的配额会完全取代继承的基础配额。未指定的字段采用内置默认值：10 个工作空间、8000 毫核 CPU、16384 MiB 内存、51200 MiB 存储、0 个 GPU、512000 MiB 归档和 10000 Mbit/s 带宽。将其设为 `null` 可让团队恢复使用套餐或平台默认值。

在团队的**配额与套餐**标签页设置其基础配额，或调用 `PATCH /v1/teams/{team_id}`（需持有 `billing:quota` 或 `team:manage`）：

```json
{"quota": {"workspaces": 20, "cpu_m": 32000, "memory_mb": 65536, "storage_mb": 204800, "gpu": 2}}
```

## 临时配额覆盖 {#temporary-quota-overrides}

`billing:quota` 持有者可在不修改团队永久基础配额或套餐的情况下，向团队授予临时配额覆盖：在团队的**配额与套餐**标签页操作、批准带有效期的配额申请，或调用 `PUT /v1/teams/{team_id}/quota-override`：

```json
{
  "quota": {"workspaces": 40, "cpu_m": 64000, "memory_mb": 131072, "storage_mb": 409600, "gpu": 4},
  "expires_in": "14d",
  "note": "Course finals week boost"
}
```

- 指定相对时长（`expires_in`，例如 `24h`、`7d`、`14d`、`30d`、`90d`、`1y` 或 `<N><h|d|w|m|y>`）或精确的未来 RFC 3339 时间戳（`expires_at`），二者任选其一。
- 一个团队同一时间最多有一个生效中的临时覆盖；`PUT` 会替换任何现有的生效中覆盖，`DELETE /v1/teams/{team_id}/quota-override` 会立即撤销它。
- 准入时会实时检查是否过期，周期性 `team.expire_quota_overrides` 任务每分钟运行一次，将到期的覆盖标记为已过期并通知团队所有者（`team.quota_override_expired`）。
- **平滑恢复：**临时覆盖过期或被撤销时，团队会恢复使用其基础配额。现有工作空间、存储卷和拥有的共享团队绝不会被停止或删除；只有超出恢复后配额的新增分配或扩容会被阻止。
- 更改会记录为 `team.quota_override_set` 和 `team.quota_override_revoke` 审计事件。

## 带宽 {#bandwidth}

运行时设置中的 `workspaces.bandwidth_mbps` 限制每个新工作空间发送和接收的带宽，每个方向均以 Mbit/s 计，除非工作空间请求更低的限制；工作空间的限制可在其页面更改，正在运行的工作空间会重启以应用限制。设置该值后，任何工作空间都不能请求无限制，团队运行中工作空间的限制会计入其 `bandwidth_mbps`。保持为 0 时，工作空间除非主动请求，否则不受限制，也不计入任何带宽用量。

该限制通过 Pod 的 `kubernetes.io/ingress-bandwidth` 和 `kubernetes.io/egress-bandwidth` 注解传递到集群，由 CNI 的 [bandwidth 插件](https://www.cni.dev/plugins/current/meta/bandwidth/)执行：Calico 和大多数其他网络都包含该插件，或将其链入。没有该插件的网络会让工作空间不受限制地通过，尽管它仍计入配额。只有支持带宽限制的版本（`bandwidth.v1`）的 agent 才会运行受限工作空间；较旧的 agent 会以版本过旧为由拒绝，直到完成升级。

## 按类别限制设备 {#per-class-device-limits}

`accelerators` 在 `gpu` 总额内限制各类[加速器](templates.md#device-classes-and-runtimes)的设备数量。未列出的类别仅受 `gpu` 限制；`0` 表示团队完全不能使用某个类别：

```json
{"quota": {"gpu": 4, "accelerators": {"a100": 1, "h100": 0}}}
```

此团队最多可运行四个设备，其中 A100 最多一个，H100 为零。检查失败时返回 `quota_exceeded.gpu:<class>`。`GET /v1/teams/{team_id}` 下的用量按类别列出正在使用的设备。

## 何时检查 {#when-it-is-checked}

| 操作 | 检查内容 |
|---|---|
| 创建工作空间 | `workspaces`、主目录卷的 `storage_mb`，以及立即启动时的计算资源。 |
| 启动工作空间 | 计算资源。 |
| 调整期望状态为运行的工作空间的大小，或更改其设备类别 | 计算资源的增量，设备按类别检查。 |
| 创建存储卷 | `storage_mb`。 |
| 扩容存储卷 | `storage_mb` 的增量。 |

会超出限制的请求将失败，返回 `422` 和错误代码 `quota_exceeded.<dimension>`。检查会锁定团队的数据行，因此并发请求无法超额使用。

只检查新增内容。降低配额、临时覆盖过期，或将账户的 `max_owned_teams` 上限降至当前用量以下，都不会停止或删除任何内容；只会阻止进一步扩容或创建新团队。

`GET /v1/teams/{team_id}` 在 `usage` 下返回团队的有效配额和当前用量，并返回其永久 `baseline_quota`、`quota_source`（`override`、`custom`、`plan` 或 `default`）、任何生效中的 `quota_override`、有效 `plan`、`baseline_plan`、生效中的 `plan_override`、生效中的 `plan_schedules`；对于个人团队，还返回 `team_limit`，其中包含账户拥有的共享团队数量、有效上限、来源（`override`、`custom`、`plan` 或 `default`）和自定义覆盖。
