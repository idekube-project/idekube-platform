---
title: 额度与计费
sidebar_label: 计费
---

平台会计量每个[团队](teams.md)持有的资源，并以**额度**收费（消耗性货币，不同于并发资源[配额](quotas.md)）。平台不连接支付系统：额度由管理员、套餐内置的 Cron 定时发放规则或旧版策略周期额度发放，支出可按周期设置上限。

## 权限 {#permissions}

计费和配额能力按权限拆分，而非全部并入团队管理权限（`team:manage`）：

| 权限 | 授予的能力 |
|---|---|
| `billing:read` | 查看套餐（及其定时额度发放）、待处理和历史申请，以及每个团队的计费视图（`GET /v1/teams?all=true`、`GET /v1/teams/{team_id}`、`GET /v1/teams/{team_id}/ledger`）。 |
| `billing:credit` | 在任何团队手动发放或收回额度（`POST /v1/teams/{team_id}/credits`）。 |
| `billing:quota` | 直接设置或清除团队的基础配额、`max_owned_teams` 和额度策略（`PATCH /v1/teams/{team_id}`），并管理临时配额覆盖（`PUT`/`DELETE /v1/teams/{team_id}/quota-override`），但不会获得 `team:manage` 的工作空间或成员管理权限。 |
| `billing:manage` | 创建、更新和删除套餐（包括内嵌的周期性 Cron 额度发放规则），将套餐永久或临时分配给团队，并批准或拒绝团队申请。 |

内置的 `billing_admin` 和 `admin` 角色拥有全部四项计费权限；自定义角色可授予其中任意子集。

## 价格 {#prices}

`billing.prices` 设置每种资源每单位每小时的价格，以额度计：

| 价格 | 单位 | 计费时机 |
|---|---|---|
| `cpu_core` | vCPU | 工作空间运行期间：从就绪到停止。 |
| `memory_gib` | GiB 内存 | 同上。 |
| `gpu` | 设备 | 同上，适用于所属类别没有单独价格的设备。 |
| `accelerators.<class>` | 该类别的设备 | 同上。见 [GPU 档位](#gpu-tiers)。 |
| `storage_gib` | GiB 存储卷 | 始终计费，无论是否挂载（PVC 的标称大小；挂载与未挂载的分类统计在[资源指标](observability.md#resource-metrics)中跟踪）。 |
| `archive_gib` | 已归档存储卷的归档经压缩后所占的 GiB | 归档期间计费，替代 `storage_gib`。 |
| `network_gib` | 工作空间发送或接收的 GiB | 通过 Worker Link 上专用且未采样的 `meter.v1` 单调递增流量流采集（与诊断性可观测数据表解耦，因此诊断采样或降级绝不会改变账单）。 |

计算资源仅在工作空间实际运行时计费。等待调度（例如等待空闲 GPU）、拉取镜像或启动失败的工作空间不计费，但从被要求运行时起就会占用其[配额](quotas.md)。

计算用量通过事务性、幂等的 `workspace_usage_sessions` 跟踪，这些会话在工作空间生命周期和协调阶段转换（进入和退出 `running`）时打开和关闭，而非通过即时轮询快照。短暂运行绝不会被遗漏，无法访问的工作节点也不会在其最后观测状态之后继续产生超额计费。

高优先级的 `team.meter` 任务每分钟以并行分块方式运行。在每个团队的事务内，它为开放用量会话设置检查点、结算单调递增的流量差值，并将已过去的存储小时数计费为单条每日 `credit_ledger` 记录，按资源分列。没有运行中计算资源且没有网络流量的团队（包括仅持有已停止工作空间的主目录卷的个人团队）会转为 `metered_idle`，每 15 分钟结算一次精确的已过去存储小时数，从而消除大量不活跃团队每分钟产生的数据库写入放大。计费延迟（`idekube_billing_meter_lag_seconds`）和孤立开放会话（`idekube_state_drift_objects{kind="usage_open_session_orphan"}`）在[可观测性](observability.md#metrics)中监控。

## GPU 档位 {#gpu-tiers}

设备按其[加速器类别](templates.md#device-classes-and-runtimes)定价，包括不透明的分数切片类别，因此拥有多种 GPU/NPU 型号或切片大小的设备集群可按各档位的小时费率分别收费：

```yaml
billing:
  prices:
    gpu: 1              # any class not listed below
    accelerators:
      ascend-910b3-1-8: 2
      ascend-910b3-1-4: 4
      ascend-910b3-1-2: 7.5
      a100-1-4: 3
```

在**系统设置 → 计费**（以及**系统设置 → 团队**中的按类别配额）中，`accelerators` 映射选择器会列出已配置的加速器类别，管理员可按名称选择档位，无需输入原始键。账本的用量条目按类别细分设备，格式为 `gpu:<class>`。模板可提供多个类别供用户选择；结合[按类别设置的配额](quotas.md#per-class-device-limits)，档位可让安装实例向所有人提供廉价设备或较小切片，并将昂贵档位保留给部分团队。

## 额度 {#credit}

团队余额是其账本的总和：发放、周期额度、用量和过期。

- **发放。**创建团队时发放一次 `billing.initial_credits`。`billing:credit` 持有者可在团队的**额度**标签页或通过 `POST /v1/teams/{team_id}/credits` 发放更多额度，或通过负数金额收回额度。
- **有效期与过期。**正数发放默认为长期，也可指定相对时长（`expires_in`，支持 `24h`、`7d`、`14d`、`30d`、`90d`、`1y` 等常用预设或任何 `<N><h|d|w|m|y>` 时长）或精确的未来 RFC 3339 时间戳（`expires_at`）。`expires_in` 和 `expires_at` 互斥，负数收回不接受这两个字段。团队余额为负（累计欠款）时，新发放会先偿还欠款，然后才留下会过期的余额。用量扣款和负数收回会按先到期先出（FEFO）的顺序消耗生效中的有限期发放，再扣除长期额度。`team.expire_credits` 任务每分钟运行一次，将任何已过期的额度批次清零，为未使用金额写入一条 `expire` 账本记录，并在团队余额降至零或以下时执行限制。
- **策略周期额度。**由 `team.allowances` 在每天、每周（星期一）或每月开始时按 UTC 发放。未用完的额度会结转；每期周期额度都有按周期生成的键，因此绝不会重复发放。
- **限额**限制团队每天、每周或每月可支出的额度，无论其余额多少。

周期额度和限额共同构成**额度策略**。`billing.personal_policy` 和 `billing.team_policy` 是默认值；团队可在其**额度**标签页设置自己的策略（`billing:quota` 或 `team:manage`）：

```json
{"credit_policy": {"allowances": [{"period": "week", "credits": 50}], "limits": [{"period": "day", "credits": 20}]}}
```

## 套餐 {#plans}

套餐是统一的预设，包含[配额](quotas.md)（包括按类别的 GPU 限制）、消费限额（`credit_policy.limits`）、数量不限的周期性 Cron **定时额度发放**（`credit_schedules`），以及（个人或通用套餐的）账户可拥有共享团队数量的可选上限（`max_owned_teams`）。计费管理员（`billing:manage`）在**计费 → 套餐**下的独立整页表单中创建和编辑套餐（`/billing/plans/new` 和 `/billing/plans/:id/edit`）。未设置配额或消费限额的套餐会继承团队类型的默认值。

### 套餐定时额度发放 {#plan-scheduled-credit-grants}

每个套餐都可直接在其 `credit_schedules` 列表中定义任意数量的周期性 Cron 额度发放规则：

- **自动定位有效套餐：**有效套餐为此套餐的每个活跃团队都会收到发放，无论是永久分配、使用生效中的临时套餐覆盖，还是通过 `default_for`（`personal` 或 `shared`）继承。团队持有临时套餐覆盖期间，只收到临时套餐的发放规则（绝不会由其基础套餐重复发放）。
- **频率与时区：**任何标准的 5 段 Cron 表达式（或 `@hourly`、`@daily`、`@weekly`、`@monthly`、`@yearly`；拒绝 `@every`），在 `UTC` 或 `Asia/Shanghai` 等 IANA 时区中求值。`GET /v1/billing/schedules/preview` 验证表达式并返回即将运行的时间。
- **按批次过期：**每条规则可发放长期额度，或为其创建的每个批次附加相对 `validity_spec`（例如 `24h`、`7d`、`30d`、`3m`、`1y`）。
- **多副本幂等：**`team.credit_schedules` 每分钟运行，使用 `FOR UPDATE SKIP LOCKED` 认领到期规则，将 `next_run_at` 推进到当前时间之后（停机后跳过错过的槽位，而不是补发），并将 `team.credit_schedule_run` 按 `(schedule_id, slot)` 为键加入队列。每次向团队发放都会在团队锁下重新验证团队的有效套餐，并使用 `ON CONFLICT DO NOTHING` 写入账本键 `sched:<schedule_id>:<slot_unix>`，因此重试或切换套餐绝不会重复发放。
- **生命周期：**编辑套餐的非发放规则字段或规则的备注/金额，会保留规则的 ID、`next_run_at` 和运行历史；删除未使用的套餐会级联自动移除其额度发放规则。

### 优先级与临时套餐分配 {#precedence-and-temporary-plan-assignment}

团队的**有效套餐**按顺序确定：任何生效中的临时套餐覆盖（`team_plan_overrides`）、其永久分配的基础套餐（`teams.plan_id`），或其类型（`personal` 或 `shared`）的默认套餐。每种类型最多有一个默认套餐。更改套餐会立即更改每个继承它的团队所拥有的内容。

团队的有效配额按顺序确定：任何生效中的[临时配额覆盖](quotas.md#temporary-quota-overrides)；其自身的永久基础配额（`billing:quota` 或 `team:manage`）；其有效套餐的配额；最后是 `teams.personal_quota` 或 `teams.team_quota`。额度策略遵循相同的优先级（自身策略、有效套餐、`billing.personal_policy`/`billing.team_policy`），`max_owned_teams` 则依次遵循生效中的临时配额覆盖、自身基础覆盖、有效套餐、默认 `personal` 套餐和 `teams.max_owned_teams`。

计费管理员在团队的**配额与套餐**标签页分配套餐，或调用 `PUT /v1/teams/{team_id}/plan`：

- **永久分配：**省略 `expires_in` 和 `expires_at`（传入 `plan_id: null` 可恢复为该类型的默认套餐）。任何生效中的临时套餐覆盖都会被撤销，使新的基础套餐立即生效。
- **临时分配：**指定非空的 `plan_id`，同时指定 `expires_in` 或 `expires_at`（以及可选的 `note`）。团队的永久基础套餐保持不变；临时套餐在 `expires_at` 之前决定配额、`max_owned_teams`、额度策略和套餐 Cron 额度发放规则。
- **恢复与过期：**`DELETE /v1/teams/{team_id}/plan-override` 立即撤销生效中的临时套餐。系统会实时检查过期，周期性 `team.expire_plan_overrides` 任务每分钟运行一次，将到期的覆盖标记为已过期并通知团队所有者（`team.plan_override_expired`）。恢复时，现有工作空间、存储卷和拥有的团队绝不会被停止或删除。

已分配给任何团队的套餐（永久分配或通过生效中的临时覆盖分配）无法删除（`plan_in_use`），直到这些团队改用其他套餐。

## 申请 {#requests}

团队管理员从团队的**配额与套餐**标签页提交申请（或点击**额度**标签页上的**申请额度**）：申请其他套餐、更大的配额（包括个人团队更高的 `max_owned_teams` 上限）或额度，并说明理由。申请人**不**选择有效期，只有审批人在批准时设置过期时间。一个团队同一时间只有一条待处理申请。

计费管理员在**计费 → 申请**中作出决定：

- **额度申请：**将有效期保持为“长期”，或选择任何预设/自定义时长（`expires_in`）或精确时间戳（`expires_at`）。
- **配额申请：**将有效期保持为“长期”以更新团队的永久基础配额，或选择过期时间（`expires_in` 或 `expires_at`），将其批准为到期后自动恢复的[临时配额覆盖](quotas.md#temporary-quota-overrides)。
- **套餐申请：**将有效期保持为“长期”以更改团队的永久基础套餐，或选择过期时间（`expires_in` 或 `expires_at`）以临时授予套餐，并在到期后自动恢复为基础套餐。

申请人或团队管理员可撤回仍在等待处理的申请。

| 端点 | |
|---|---|
| `GET /v1/plans`、`GET /v1/plans/{plan_id}` | 列出或查看套餐及其周期性额度发放规则。 |
| `POST /v1/plans`、`PUT`、`DELETE /v1/plans/{plan_id}` | 创建、更新（包括内嵌的 `credit_schedules`）和删除套餐（`billing:manage`）。 |
| `GET /v1/billing/schedules/preview` | 验证 Cron 表达式和时区，并预览即将运行的时间（`billing:read`、`billing:manage` 或 `billing:credit`）。 |
| `PUT /v1/teams/{team_id}/plan`、`DELETE /v1/teams/{team_id}/plan-override` | 分配永久或临时套餐，或撤销生效中的临时套餐（`billing:manage`）。 |
| `POST /v1/teams/{team_id}/requests` | 作为团队管理员提交申请。 |
| `GET /v1/requests?status=pending` | 等待决定的内容（`billing:read` 或 `billing:manage`）。 |
| `POST /v1/requests/{request_id}/approve`、`.../reject` | 作出决定（`billing:manage`）。 |
| `POST /v1/requests/{request_id}/withdraw` | 撤回。 |

套餐、临时套餐覆盖和申请分别记录为 `team.plan_*`、`team.plan_override_*` 和 `team.request*` 审计事件。

## 强制执行 {#enforcement}

启用 `billing.enforce` 后，余额为零或以下、或已达到某项支出限额的团队：

- 无法创建运行中的工作空间、启动工作空间或扩容正在运行的工作空间：请求失败，返回 `402` 和错误代码 `insufficient_credit`；
- 其运行中的工作空间会在下一次 `team.meter` 运行时被停止。

存储卷会保留并继续计费，因此没有人因额度不足而丢失数据，余额也会继续降至零以下：之后发放的额度会先偿还欠款。关闭强制执行时，用量仍会被计量和显示。

团队额度即将用尽时，其所有者每次都会收到一次通知，团队页面也会显示其状态：

| 状态 | 触发条件 | 发生的变化 |
|---|---|---|
| 低 | 按当前支出速度，团队额度可持续的时间少于 `billing.warn_hours`（默认 24 小时）。 | 手动调整、定期额度或计划发放后，告警会保留到计量任务测得新的消耗速率或额度耗尽。 |
| 耗尽 | 余额为零或以下，或已达到某项支出限额。 | 计算资源被停止，且无法启动。 |
| 冻结 | 余额为零或以下的状态已持续 `billing.storage_grace_days`（默认 14 天；0 表示永不冻结）。 | 不能创建或扩容其任何存储卷（`storage_frozen`）；存储卷会保留并继续计费。 |

团队恢复额度后，会在一分钟内的下一次计量时恢复正常。
