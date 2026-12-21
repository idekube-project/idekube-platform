---
title: 团队
---

工作空间和存储卷属于**团队**，而非个人。每个账户都有一个仅包含自己的**个人团队**；`team:create` 持有者还可在其有效 `max_owned_teams` 上限内创建**共享团队**并邀请他人。团队为其持有的资源付费，也是[配额](quotas.md)和[额度](billing.md)的计算单位。

账户的共享团队数量上限绑定到其个人团队，并按以下顺序确定：任何生效中的[临时配额覆盖](quotas.md#temporary-quota-overrides)（`billing:quota`）、个人团队自身的基础 `max_owned_teams` 覆盖（`billing:quota` 或 `team:manage`）、其有效[套餐](billing.md#plans)（生效中的临时套餐覆盖、已分配套餐或默认 `personal` 套餐），最后是平台设置 `teams.max_owned_teams`。`team:manage` 持有者不受限制。降低上限会保留现有团队，仅阻止创建新团队；账户可在其个人团队的**配额与套餐**标签页申请提高上限。

侧边栏顶部可搜索的团队切换器用于选择“工作空间”和“存储卷”页面所操作的团队。除非在表单中另选团队，新工作空间或存储卷会归入该团队。侧边栏的**团队**页面列出你所属的团队（拥有 `team:read` 或任何 `billing:*` 权限的管理员可通过开关查看所有团队），并允许你创建团队和打开待处理邀请。

## 团队中的角色 {#roles-in-a-team}

| 角色 | 可执行的操作 |
|---|---|
| `viewer` | 查看团队、其成员及其持有的一切。 |
| `member` | 还可创建工作空间和存储卷，并更改、打开或删除自己创建的这些资源。 |
| `admin` | 还可对团队的所有资源执行操作，并邀请、更改和移除角色最高为 `admin` 的成员。 |
| `owner` | 还可任命和移除所有者，并删除团队。 |

- 团队始终至少保留一位所有者：在任命另一位所有者之前，最后一位所有者既不能退出，也不能降级。
- 任何人都不能授予高于自己的角色，也不能更改角色高于自己的成员。
- 除最后一位所有者外，任何人都可以退出团队。
- 个人团队没有其他成员。其账户被删除时，个人团队也会随之删除。

团队页面的**成员**标签页列出团队成员；团队管理员可在此邀请他人、更改角色和移除成员。

![团队成员](img/team-members.png)

## 成员配额 {#member-quota}

团队管理员可在团队的**设置**标签页规定每位成员可在其中创建多少资源，避免单个成员占满团队配额：工作空间、运行中资源的 CPU 和内存、存储及 GPU，每项均为可选。在“成员”标签页，管理员可为某位成员单独设置限制，取代团队的成员配额。无论资源通过何种方式加入团队，成员创建的内容都计入其配额；管理员启动的工作空间则计入其创建者。管理员和所有者不受限制，个人团队也不受限制。超出其份额后，成员的请求会被拒绝，错误代码为 `member_quota_exceeded.<dimension>`；团队自身配额则以 `quota_exceeded.<dimension>` 拒绝请求。

## 邀请成员 {#inviting-members}

团队管理员从**成员**标签页邀请用户。他们可按用户名的开头、显示名称或完整邮箱地址查找账户（邮箱地址绝不能只输入一部分，以防地址被猜测），也可输入未找到对应账户的邮箱地址。账户会在通知中收到邀请，并根据其选择通过邮件收到邀请；邮箱地址会收到一个加入链接，任何持有该链接的人登录后都可使用它。登录时浏览器将邀请令牌保留在当前标签页，登录和身份提供方地址中都不包含该令牌。被邀请者在“团队邀请”页面接受后才会加入，邀请有效期为七天。管理员可查看尚未接受的邀请并撤回。`team:manage` 持有者还可直接添加账户，无需征求对方同意。

平台权限可跨团队生效：`team:manage` 可作为每个团队的所有者执行操作，`workspace:manage` 和 `storage:manage` 可对每个团队的资源执行全部操作，`workspace:maintain` 和 `storage:maintain` 可执行运行维护操作（启动、停止、归档、恢复、删除），但不能访问工作空间内容或克隆/共享存储卷，`:read` 权限则提供查看能力。持有任何跨团队工作空间或存储权限（`workspace:read`、`workspace:maintain`、`workspace:manage`、`storage:read`、`storage:maintain` 或 `storage:manage`）的用户会在团队切换器中看到其他人看不到的**所有团队**：此时，“工作空间”、“存储卷”和“集群”页面会列出每个团队的资源及其所属团队，与 API 中的 `all=true` 相同。他们创建的资源仍归入最近选择的团队。

## 工作空间生命周期策略 {#workspace-lifecycle-policy}

在共享团队的**设置**标签页，团队管理员可配置其工作空间的回收方式：

- **默认**和**最长**空闲超时时间（不超过平台上限）。
- **严格交互空闲检测**（`strict_idle`）：忽略 sidecar 后台流量，仅统计直接的工作空间流量和通过网关的活跃用户连接。
- **断开连接超时**（`disconnect_timeout_s`）：启用严格交互空闲检测时，在所有活跃用户连接均保持关闭达到此时长后，停止正在运行的工作空间。
- **最长连续运行时间**（`max_runtime_s`）：从工作空间启动时开始计算的连续运行硬性上限，不受活动情况影响。

## 删除团队 {#deleting-a-team}

删除共享团队会删除其中的每个工作空间和存储卷。团队会立即消失，其数据行会在其持有的内容全部移除后由 `team.collect_deleted` 任务删除。

## API {#api}

| 端点 | 用途 |
|---|---|
| `GET /v1/teams` | 调用方的团队，个人团队排在最前。使用 `all=true` 且拥有 `team:read` 或任何 `billing:*` 权限时，返回所有团队。 |
| `POST /v1/teams` | 创建共享团队；调用方成为其所有者。 |
| `GET`、`PATCH`、`DELETE /v1/teams/{team_id}` | 获取团队及其用量、基础配额、生效中的覆盖和额度；重命名；设置其基础配额、`max_owned_teams` 和额度策略（`billing:quota` 或 `team:manage`）；删除团队。 |
| `PUT`、`DELETE /v1/teams/{team_id}/quota-override` | 设置或撤销临时配额覆盖（`billing:quota`）。 |
| `PUT /v1/teams/{team_id}/plan`、`DELETE /v1/teams/{team_id}/plan-override` | 分配永久或临时套餐，或撤销生效中的临时套餐（`billing:manage`）。 |
| `GET`、`PUT /v1/teams/{team_id}/idle` | 读取或更新团队的工作空间空闲限制、严格交互空闲模式（`strict_idle`）、断开连接超时（`disconnect_timeout_s`）和最长连续运行时间（`max_runtime_s`）。 |
| `/v1/teams/{team_id}/members` | 列出成员及各自创建的资源，更改和移除成员；直接添加成员（`team:manage`）。`PUT …/members/{user_id}/quota` 为某位成员单独设置限制。 |
| `GET /v1/teams/{team_id}/candidates?q=` | 团队管理员可邀请的账户。 |
| `/v1/teams/{team_id}/invitations` | 列出、发送（`user_id` 或 `email`，以及 `role`）和撤回邀请。 |
| `/v1/invitations` | 调用方的邀请；接受或拒绝邀请，或接受链接邀请（`POST /v1/invitations/accept` 并携带其 `token`）。 |
| `GET /v1/teams/{team_id}/ledger` | 额度账本。 |
| `POST /v1/teams/{team_id}/credits` | 发放额度（`billing:credit`）。 |
