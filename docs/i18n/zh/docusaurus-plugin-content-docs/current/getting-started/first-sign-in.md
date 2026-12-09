---
title: 首次登录
---

## 获取管理员密码 {#get-the-administrator-password}

第一个管理员由 `idekube migrate` 创建，用户名来自 `admin.username`（默认为 `admin`），角色为 `super_admin`。除非设置了 `admin.password`，否则密码会在安装时生成并存入发布 secret：

```shell
kubectl -n idekube get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d
```

`helm install` 会打印相同的命令，其中使用你的发布名称和命名空间。

使用 [Docker Compose](install-docker.md) 时，用户名和密码是 `.env` 中的 `IDEKUBE_ADMIN_USERNAME` 和 `IDEKUBE_ADMIN_PASSWORD`。如果没有设置密码，第一次运行的 `migrate` 会生成一个，并以明文写入它的日志：

```shell
docker compose logs migrate | grep 'bootstrap administrator'
```

请立即记下它：`migrate` 被重建时（例如升级时），这份日志就没有了。

在浏览器中打开平台主机并登录。

:::note
这个 secret 只用于创建账号。之后在 UI 中修改密码或更改 `admin.password`（`IDEKUBE_ADMIN_PASSWORD`），都不会同步更新另一边。如果账号已经存在，`admin.password` 不会生效。
:::

## 后续步骤 {#then}

1. 在**个人资料**页面（通过侧栏底部的账户菜单打开）的**安全**标签页**修改密码**。
2. **检查设置和本地工作节点。** 在**系统设置**页面（“平台”下）确认平台 URL（`platform.external_url`），并在**工作节点**页面（“运维”下）确认 `local` 工作节点在线且使用你的工作空间域名。在 Docker Compose 安装中，`local` 会一直离线：请[添加工作节点](install-docker.md#add-a-worker)并移除 `local`。参见[运行时设置](../administration/settings.md)和[工作节点](../administration/workers.md)。
3. **发布几个模板。** 在**模板**页面**新建模板**，选择从 `idekube-container` 的一个示例开始并**提交审核**；在**待审核**标签页点开该模板并点击**通过**，然后在模板详情页右上角的**更多操作**（`…`）菜单中选择**分享给所有人**。没有模板，用户就无法创建工作空间。参见[模板](../administration/templates.md)。
4. 在**用户**页面**创建用户**，或[配置单点登录](../administration/single-sign-on.md)，使账号在首次登录时创建。
5. 如果内置默认配额不合适，**调整默认配额**。参见[配额](../administration/quotas.md)。

## Web 界面 {#the-web-ui}

| 页面 | 侧边栏分组 | 可见对象 | 用途 |
|---|---|---|---|
| **工作空间** | 主菜单 | 所有人 | 创建、打开、启动、停止、调整规格和删除工作空间。 |
| **集群** | 主菜单 | 所有人 | 创建和管理多节点工作空间集群。 |
| **存储卷** | 主菜单 | 所有人 | 创建、扩容、克隆、归档、共享、挂载和删除存储卷。 |
| **模板** | 主菜单 | 所有人 | 浏览模板、编写修订（`template:author`）和审核提交（`template:review`）。 |
| **团队** | 主菜单 | 所有人 | 查看个人和共享团队、成员、配额和支出。 |
| **用户** | 人员与计费 | `user:read` | 管理账号、角色、标签和会话。 |
| **角色** | 人员与计费 | `role:read` | 查看内置角色和管理自定义角色。 |
| **计费** | 人员与计费 | `billing:read`、`billing:manage`、`billing:credit` 或 `billing:quota` | 套餐、团队额度、配额和配额申请。 |
| **公告** | 人员与计费 | `notification:send` | 发送公告，并测试邮件/Webhook 投递。 |
| **审计日志** | 运维 | `audit:read` | 搜索和导出审计日志。 |
| **后台任务** | 运维 | `job:read` | 查看、重试、取消和重新调度后台任务。 |
| **工作节点** | 运维 | `worker:read` | 登记、配置、封锁、排空、恢复和监控工作节点。 |
| **用量** | 运维 | `worker:read` | 集群、节点、工作空间和存储卷的资源利用率。 |
| **网络** | 运维 | `settings:write` | 平台和工作节点的工作空间网络策略及 CNI 执行状态。 |
| **备份** | 运维 | `backup:manage` | 创建、查看和下载数据库备份。 |
| **插件** | 平台 | `settings:read` | 启用或禁用编译到平台中的插件（切换需要 `settings:write`）。 |
| **系统设置** | 平台 | `settings:read` | 运行时设置（编辑需要 `settings:write`）。 |
| **个人资料** | 侧栏底部账户菜单 | 所有人 | 自己的显示名称、邮箱、密码、两步验证、SSH 密钥、API 令牌和通知偏好。 |

UI 提供英语、中文和法语版本，并有浅色和深色主题。
