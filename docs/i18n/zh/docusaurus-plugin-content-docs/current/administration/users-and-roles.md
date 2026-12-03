---
title: 用户、角色与权限
sidebar_label: 用户与角色
---

## 用户 {#users}

用户拥有 `username`（唯一且不区分大小写）、可选的 `email` 和 `display_name`、任意数量的**角色**、`status`，以及一个[个人团队](teams.md)。

- 用户名以字母或数字开头，可包含字母、数字、`.`、`_`、`@` 和 `-`，最长 64 个字符。
- 密码至少包含 8 个字符。创建时未设置密码的账户只能通过身份提供方登录。
- `status` 为 `active` 或 `disabled`。已禁用的用户无法登录，现有令牌会停止工作，对工作空间的访问也会被拒绝：网关会拒绝其进入，其创建的工作空间的 sidecar 会在几秒内停止接受其 SSH 密钥，并移除其变量和 Git 凭据。
- 除非授予其他角色，新账户持有 `user` 角色。

删除用户会一并删除其个人团队及团队中的所有内容，并将其从每个共享团队中移除。失去最后一位所有者的共享团队会转给剩余成员中资历最高者；如果没有剩余成员，则删除该团队。账户会立即从列表中消失，其数据行会在不再被任何内容引用时移除。

用户可在“人员与计费”下的**用户**页面或通过 `/v1/users` 管理。`POST /v1/users/batch` 可在一次请求中启用、禁用、删除、标记或取消标记最多 500 个用户，并报告每个用户的处理结果。

![用户页面](img/users.png)

`user:write` 持有者可以为账户添加**标签**（最多 32 个，每个最长 32 个字符，不得包含逗号）和**备注**。其他任何人都看不到这两项，账户本人也看不到。“用户”页面可按标签筛选；`GET /v1/users?tag=a&tag=b` 同样会筛选出拥有所有指定标签的账户，`GET /v1/users/tags` 则列出使用中的标签及拥有各标签的账户数量。

## 权限 {#permissions}

授权以权限为依据：路由绝不检查角色。每个模块声明自己检查的权限；`GET /v1/permissions` 列出这些权限及其说明。

| 权限 | 允许的操作 |
|---|---|
| `user:read`、`user:write` | 查看账户；创建、更改、禁用和删除账户。 |
| `user:impersonate` | [以某个账户的身份操作](#acting-as-an-account)，前提是该账户不拥有操作者未拥有的权限。除非自定义角色授予，否则只有 `super_admin` 持有此权限。 |
| `role:read`、`role:write` | 查看角色；创建、更改和删除自定义角色。 |
| `team:create` | 创建共享团队，数量最多为 `teams.max_owned_teams`。 |
| `team:read`、`team:manage` | 查看每个团队；作为每个团队的所有者执行操作，并设置配额和额度策略。 |
| `billing:read`、`billing:credit`、`billing:quota` | 查看每个团队的支出；发放或收回额度；直接设置团队配额、额度策略、团队拥有上限和临时配额覆盖。 |
| `billing:manage` | 创建[套餐](billing.md#plans)（包含周期性定时额度发放），将其永久或临时分配给团队，并决定如何处理团队申请。 |
| `workspace:read`、`workspace:maintain`、`workspace:manage` | 查看每个团队的工作空间；在不打开工作空间或更改其配置的情况下启动、停止和删除它们；或者创建、更改、打开和删除它们。 |
| `storage:read`、`storage:maintain`、`storage:manage` | 查看每个团队的存储卷；在不克隆、共享或调整其大小的情况下归档、恢复和删除它们；或者创建、更改和删除它们。 |
| `template:author` | 在自己的团队中编写模板并提交审核。 |
| `template:review` | 批准或拒绝提交的模板；与所有人共享模板。 |
| `template:read`、`template:manage` | 查看每个团队的模板，或者更改、禁用和删除这些模板。 |
| `job:read`、`job:manage` | 查看后台任务；重试、取消、运行和重新调度它们。 |
| `worker:read`、`worker:manage` | 查看工作节点；注册、配置、封锁、恢复和移除它们。 |
| `backup:manage` | 在**备份**页面列出、创建和下载数据库备份。 |
| `notification:send` | 发布公告和发送测试邮件。 |
| `audit:read` | 读取审计日志。 |
| `settings:read`、`settings:write` | 读取或更改运行时设置。 |

插件会添加以其自身命名的权限，例如 `canvas:manage`。

在自己的团队内工作无需平台权限；由[团队角色](teams.md#roles-in-a-team)决定。

## 角色 {#roles}

角色是具名的一组权限，一个账户可拥有多个角色。平台内置九个角色；其权限来自正在运行的代码，因此会随升级更新且不可编辑：

| 角色 | 适用对象 | 授予的权限 |
|---|---|---|
| `super_admin` | 安装实例的所有者。 | `*`，即每项权限，包括以后添加的模块的权限。 |
| `admin` | 运行平台。 | 除 `settings:write` 和 `user:impersonate` 之外的所有权限。 |
| `operator` | 维持系统运行，但不进入用户工作空间。 | `workspace:read`、`workspace:maintain`、`storage:read`、`storage:maintain`、`job:*`、`worker:read`、`template:read`、`team:read`、`notification:send`、`settings:read`。 |
| `monitor` | 只读监督。 | 用户、团队、计费、工作空间、存储卷、模板、工作节点、任务和设置的 `:read` 权限。 |
| `hr` | 管理人员。 | `user:read`、`user:write`、`role:read`、`team:read`、`notification:send`。 |
| `template_reviewer` | 审核用户编写的内容，阻止有害模板。 | `template:review`、`template:read`。 |
| `billing_admin` | 计费。 | `billing:manage`、`billing:quota`、`billing:credit`、`billing:read`、`team:read`。 |
| `auditor` | 合规。 | `audit:read`、`user:read`、`role:read`、`team:read`、`billing:read`、`workspace:read`、`storage:read`、`template:read`。 |
| `user` | 所有人。 | `template:author`、`team:create`。 |

**自定义角色**可组合权限目录中的任意权限。在“角色”页面或使用 `POST /v1/roles` 创建：

```json
{"name": "lab_assistant", "description": "Helps students", "permissions": ["workspace:read", "user:read"]}
```

删除自定义角色会将其从所有持有该角色的账户中移除。

## 管理账户和角色的规则 {#rules-for-managing-accounts-and-roles}

- **任何人都不能授予自己未拥有的权限。**操作者只有在拥有某个角色所授予的全部权限时，才能分配该角色或编写该自定义角色；只有在拥有某个账户的全部权限时，才能更改或删除该账户。因此，`admin` 无法更改或删除 `super_admin`，也无法创建一个。
- 任何人都不能更改自己的角色或状态，也不能删除自己。
- 调用方无权查看的资源会报告为 `404`，而非 `403`。

## 以账户身份操作 {#acting-as-an-account}

为了查看他人所见的内容，或修复只有对方才能访问的内容，`user:impersonate` 持有者可以以其账户身份操作：点击“用户”页面上的**以此账号身份操作**，或调用 `POST /v1/users/{user_id}/impersonate`，后者会返回一个会话的令牌。

- 它首先要求操作者[确认是你本人](../using/account.md#confirming-it-is-you)，并且只能针对活跃账户，且该账户不得拥有操作者未拥有的任何权限。即使 `admin` 被授予此权限，也仍不能以 `super_admin` 的身份操作。
- 无论刷新多少次，会话都只持续一小时；一旦操作者失去此权限或目标账户权限中的任何一项，或被禁用，会话会在下一次刷新时提前结束。
- 它绝不能执行只有账户本人才能执行的操作：确认本人身份、创建 API 令牌或授权设备、添加 SSH 密钥、查看或设置自己的环境变量、更改个人资料、密码或第二验证因素、关联身份提供方或 Git 和 LMS 账户，或结束会话（`impersonating`）。
- 账户本人不会收到通知，但模拟操作会被记录（`auth.impersonate`），其间执行的所有操作也会被记录：记录为由该账户执行，操作者写入记录的 `impersonator_name`，审计日志将其显示为*操作者代账户*。
- 浏览器会另外保留操作者自己的会话：在此期间，每页显示的横幅中都有**结束模拟**，点击即可结束模拟并返回操作者自己的会话。

## 强制使用单点登录时通过密码登录 {#signing-in-with-a-password-when-single-sign-on-is-enforced}

关闭 `auth.password_login` 后，只有拥有 `settings:write` 的账户仍可使用密码登录。这样可确保 `super_admin` 能够修复损坏的身份提供方配置。
