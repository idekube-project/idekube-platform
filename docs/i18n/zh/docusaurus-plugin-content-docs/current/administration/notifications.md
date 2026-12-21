---
title: 通知
---

平台通过收件箱告知人们与其相关的事项；对于重要事项，还会通过邮件或 Webhook 告知。管理员也可以发布公告，并可让聊天频道或服务获知平台发生的事情。未配置邮件服务器时，所有内容仍会送达收件箱，个人资料中会说明不发送邮件。

## 人们会收到哪些通知 {#what-people-are-told}

页面顶部的铃铛会显示未读通知数量并列出最新通知；**查看全部通知**会打开收件箱。每条通知都会链接到与其相关的内容。

| 类型 | 何时 | 是否通过邮件发送（除非用户另行选择） |
|---|---|---|
| 公告 | 管理员发布公告。 | 是，如果公告要求发送邮件。 |
| 工作空间因空闲而停止 | 平台停止了无人使用的工作空间。 | 否 |
| 工作空间因额度不足而停止 | 平台因工作空间所属团队的额度耗尽而将其停止。 | 是 |
| 工作空间启动失败 | 正在启动的工作空间启动失败，例如无法拉取其镜像。每次启动只通知一次，无论之后失败多少次。 | 是 |
| 无法连接到工作空间 | 运行中工作空间所在的工作节点已有五分钟没有联系。每次启动只通知一次。 | 是 |
| 存储卷丢失 | 曾保存数据的存储卷已从所在工作节点的集群中消失；请参阅[工作节点](workers.md#maintenance)。通知其创建者及团队所有者。 | 是 |
| 工作节点失联 | 工作节点的所有 Agent 已有五分钟没有联系。每次失联时，通知所有拥有 `worker:manage` 权限的人。 | 是 |
| 模板已通过或被驳回 | 审核人对某人提交的修订作出决定，并附上审核人的说明。 | 是 |

每种通知类型都由其所属的平台组件声明，因此一个版本可能包含上表之外的类型。人们会收到关于自己创建的工作空间和自己编写的模板的通知；如果工作空间或集群的创建者账号已删除，相关通知会发送给所属团队的所有者。在个人资料的**通知**下，人们可以逐类选择哪些通知还通过邮件发送；如果设置了 Webhook，也可以选择哪些通知同时推送到 Webhook。所有通知都会进入收件箱。邮件使用他们上次阅读平台时所用的语言撰写。

## 公告 {#announcements}

“人员与计费”下的**公告**页面需要 `notification:send` 权限，管理员、运维和人事角色拥有此权限。公告可以发送给所有人、团队成员、角色持有者、具有某些[标签](users-and-roles.md)的人，或像用户页面一样按姓名、角色或标签选择的人；用户页面上的**发通知**会向那里选中的人撰写公告。每个人只会收到一次。公告内容按原文送达。收件箱投递完成后会自动更新接收人数，未匹配到收件人时显示 0。公告会记录为 `notification.announce` 审计操作。

## 邮件 {#email}

在 `notification` 设置分区中配置邮件服务器：

| 字段 | 含义 |
|---|---|
| `smtp_host`、`smtp_port` | 邮件服务器。未设置主机时，不发送邮件。 |
| `smtp_security` | `starttls` 将明文连接升级为加密连接，无法加密时拒绝继续；`tls` 从一开始就使用 TLS 连接，通常使用 465 端口；`none` 用于受信网络中的服务器。 |
| `smtp_username`、`smtp_password` | 用户名留空即可不登录直接发送。 |
| `from` | 发件人，例如 `IDEKube <noreply@example.org>`。 |
| `emails_per_minute` | 无论同时产生多少通知，所有副本在任意一分钟内最多发送此数量的邮件；其余邮件等待下一分钟。 |
| `email_off` | 无论人们如何选择，都不通过邮件发送的通知类型，从**系统设置**中的可搜索列表选择（例如 `announcement` 或 `team.invited`）。人们会在偏好设置中看到该类型的邮件开关已关闭。 |
| `retention_days` | 超过此时长的通知会被删除，无论是否已读。 |

通过邮箱地址邀请某人加入团队时，平台会通过邮件向其发送链接，因此只有在 `team.invited` 仍通过邮件发送且已配置邮件服务器时才能这样做；否则只能邀请已有账号的人，对方会在收件箱中收到通知。

公告页面上的**发送测试邮件**会向调用者发送一封邮件，用于测试设置。只有拥有邮箱地址的账号才能收到邮件。

任务 `notification.email` 会发送待发送的邮件，在通知产生后数秒内执行，之后每分钟执行一次。发送失败的邮件会在下次运行时重试，失败五次后或邮件产生满一天后放弃；任务结果和日志中的警告会说明原因。如果副本在发送过程中停止运行，一封邮件可能会发送两次。

## Webhook {#webhooks}

平台的 Webhook 会将其订阅类型的通知告知聊天频道和服务，无论通知的接收者是谁，每条通知只推送一次。例如，在工作节点失联时通知运维频道，或向课程群组推送公告。在 `notification` 设置分区的 `webhooks` 字段中列出它们：

```yaml
notification:
  webhooks:
    - {name: ops, url: https://hooks.slack.com/services/..., format: slack, kinds: [worker.offline, worker.short], locale: en}
    - {name: course, url: https://open.feishu.cn/open-apis/bot/v2/hook/..., format: feishu, secret: ..., kinds: [announcement], locale: zh}
    - {name: crm, url: https://crm.example.org/idekube, format: json, secret: ...}
```

| 字段 | 含义 |
|---|---|
| `url` | 推送地址。保存后会被掩码，因为聊天服务会将令牌放在其中。 |
| `format` | 平台自己的 `json`，或 `slack`（Mattermost、Rocket.Chat 以及使用 `/slack` URL 的 Discord 也支持）、`feishu`（飞书和 Lark）或 `dingtalk` 的传入 Webhook。 |
| `secret` | 为推送内容签名；留空则不签名。飞书和钉钉将其作为各自机器人的签名校验。 |
| `kinds` | 接收的通知类型，例如 `announcement`、`worker.offline` 或 `workspace.failed`；留空则接收所有类型。 |
| `locale` | `en`、`zh` 或 `fr`：通知所使用的语言。 |

`json` 会发送 `{"id", "kind", "title", "body", "link", "site", "at"}`，并带有请求头 `X-Idekube-Event`（通知类型）和 `X-Idekube-Delivery`（通知 ID，无论推送多少次都相同）。设置密钥后，`X-Idekube-Timestamp` 保存以秒为单位的时间，`X-Idekube-Signature` 为 `sha256=` 加上对时间戳、一个点和正文计算的十六进制 HMAC-SHA256：请校验签名，并拒绝时间戳早于数分钟之前的请求。

开启 `user_webhooks` 后，人们可以在个人资料中设置自己的 Webhook，接收进入其收件箱的通知。设置时会试发一次，只有得到响应才会保存；Webhook 只能使用公网地址，以防有人让平台调用平台自身所在的内部网络，其 URL 会在数据库中密封存储。个人资料会说明最近一次调用的情况。设置和移除 Webhook 分别记录为 `notification.webhook_set` 和 `notification.webhook_delete` 审计操作。

任务 `notification.webhook` 会发起待执行的调用，在通知产生后数秒内执行，之后每分钟执行一次；每次同时调用八个，且每分钟最多调用 `webhooks_per_minute` 次。因错误、非 2xx 响应或飞书、钉钉错误码而失败的调用，会在 30 秒后重试，随后依次间隔一分钟、两分钟，直至最长一小时；尝试八次后或调用产生满一天后放弃。不会跟随重定向。公告页面上的**试发**会逐个测试平台的 Webhook。

通知是内置模块，始终会投递到应用内收件箱。将 `smtp_host` 留空可禁用邮件投递，将 `webhooks` 留空可禁用平台 Webhook，关闭 `user_webhooks` 可阻止用户添加个人 Webhook。
