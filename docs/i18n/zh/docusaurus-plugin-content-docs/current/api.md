---
title: API
---

REST API 位于平台主机的 `/v1` 下。Web UI 使用的就是它；UI 能执行的所有操作，脚本都能执行。

:::note `v0.x` 稳定性
IDEKube Platform 处于 `v0.x` 期间，`/v1` 端点、请求/响应字段、`idkctl` CLI 和 Go 客户端签名可能会在次版本（`0.y.0`）之间变化，并记录在发布说明中。严格的向后兼容性保证从 `v1.0.0` 开始。
:::

## 参考 {#reference}

完整且自动生成的描述是 OpenAPI 文档：

- 仓库中：[`backend/openapi.json`](https://github.com/idekube-project/idekube-platform/blob/main/backend/openapi.json)；
- 正在运行的安装中：`/v1/openapi.json`。

API 服务器还在 `/docs` 提供交互式文档，它位于 `/v1` 之外，chart 的 Ingress 不会路由到它；请直接访问：

```shell
kubectl -n idekube port-forward svc/idekube-apiserver 8080
# then open http://127.0.0.1:8080/docs
```

## 资源分组 {#resource-groups}

| 前缀 | 资源 | 所需条件 |
|---|---|---|
| `/v1/auth` | 登录、刷新、退出登录、身份提供方流程、设备登录。 | 无需任何条件；确认本人身份或授权设备时需要登录。 |
| `/v1/meta` | 每个正在运行的模块在任何人登录之前以自身名称提供的信息：站点名称和公告（`system`）、登录方式（`auth`）、存储卷类别（`worker`）、价格（`team`）、工作空间表单的默认值（`workspace`），以及已开启的插件和它们各自提供的信息。 | 无需任何条件。 |
| `/v1/users/me` | 调用者的个人资料和权限、头像、两步验证、已关联的提供方、会话、API 令牌、SSH 密钥和环境变量。 | 已登录。 |
| `/v1/users` | 账户：创建、修改、禁用、删除、退出登录、重置第二验证因素。 | `user:read`、`user:write`。 |
| `/v1/roles`、`/v1/permissions` | 角色及其包含的权限。 | `role:read`、`role:write`；列出角色需要登录。 |
| `/v1/teams` | 团队及其成员、配额、额度和账本。 | 访问自己的团队需要登录；`team:read`、`team:create`、`team:manage`；额度操作需要 `billing:read`、`billing:credit`。 |
| `/v1/templates`、`/v1/template-language` | 模板、其修订及其编写语言。 | 访问自己的和共享的模板需要登录；编写需要 `template:author`，批准或拒绝需要 `template:review`，访问其他团队的模板需要 `template:read`、`template:manage`。 |
| `/v1/workers` | 工作节点：登记、配置、封锁、轮换令牌、移除。`/v1/workers/connect` 是 Agent 的 WebSocket。 | `worker:read`、`worker:manage`；`connect` 需要工作节点令牌。 |
| `/v1/workers/locations` | 可放置新工作空间或存储卷的工作节点。 | 已登录。 |
| `/v1/workspaces` | 工作空间：创建、更新、启动、停止、删除、打开、设置挂载的存储卷、变量及其 Sidecar 的令牌。 | 已登录；启动、停止或删除其他团队的工作空间需要 `workspace:maintain`；完整跨团队访问需要 `workspace:manage`。 |
| `/v1/clusters` | 工作空间集群：创建、修改（包括其规模）、启动、停止、删除；其变量和网络规则。 | 已登录；启动、停止或删除其他团队的集群需要 `workspace:maintain`；完整跨团队访问需要 `workspace:manage`。 |
| `/v1/volumes` | 存储卷。 | 已登录；归档、恢复或删除其他团队的存储卷需要 `storage:maintain`；完整跨团队访问需要 `storage:manage`。 |
| `/v1/notifications`、`/v1/announcements` | 自己的通知和偏好；公告。 | 已登录；发布公告需要 `notification:send`。 |
| `/v1/network/workers` | 工作节点网络规则和 CNI 强制执行检查。 | `worker:read`、`worker:manage`。 |
| `/v1/backups` | 数据库备份：列出、执行、下载。 | `backup:manage`。 |
| `/v1/usage` | 集群、节点、工作空间和存储卷的利用率指标。 | `worker:read`。 |
| `/v1/audit` | 审计日志。 | `audit:read`。 |
| `/v1/settings` | 运行时设置。 | `settings:read`、`settings:write`。 |
| `/v1/plugins` | 本发行版的插件；开启或关闭插件。 | `settings:read`、`settings:write`。 |
| `/v1/system` | 版本、副本。 | `settings:read`。 |
| `/v1/jobs`、`/v1/job-kinds` | 后台任务及其计划。 | `job:read`；重试、取消、运行和重新计划需要 `job:manage`。 |
| `/v1/mcp` | 面向 AI Agent 的[模型上下文协议](using/mcp.md)服务器。 | 已登录；默认开启，除非 `mcp` 设置将其关闭。 |

## 身份认证 {#authentication}

如需编写脚本，请在**个人资料**页的**开发者**标签页创建 [API 令牌](using/account.md#api-tokens)，并将其作为持有者令牌发送：

```shell
BASE=https://idekube.example.org
curl -sS "$BASE/v1/workspaces" -H "Authorization: Bearer $IDEKUBE_TOKEN"
```

API 令牌以 `idk_` 开头，在过期或被删除前一直有效。`POST /v1/users/me/tokens` 可从[已确认本人身份](using/account.md#confirming-it-is-you)的会话创建令牌；其 `scopes` 可包含 [API 令牌](using/account.md#api-tokens)中列出的范围以及调用者持有的权限，默认不设置任何范围，表示完整访问权限。超出这些范围的请求会被拒绝，并返回 `403` 和 `insufficient_scope`。`GET /v1/users/me` 返回令牌的 `token_scopes`。

命令行客户端通过**设备授权流程**（RFC 8628）登录，无需处理密码，[`idkctl login`](using/cli.md#sign-in) 就是这样做的：

1. 使用 `{"name": "…"}` 调用 `POST /v1/auth/device`，其中包含要创建的令牌名称，也可以包含 `scopes` 和 `expires_in_days`；返回 `device_code`、八个字符的 `user_code`（例如 `ABCD-EFGH`）以及 `verification_uri_complete`，即平台的 `/device?code=…` 页面。两个代码的有效期均为 `expires_in` 秒，即 600 秒。
2. 用户登录后打开该页面，在确认本人身份后授权或拒绝。
3. 同时，客户端每隔 `interval` 秒（即 3 秒）使用 `{"device_code": "…"}` 调用 `POST /v1/auth/device/token`。在获得授权前，它返回 `400` 和 `authorization_pending`；获得授权后返回新令牌；如果被拒绝，则返回 `403` 和 `device_denied`；代码过期或被使用后，返回 `400` 和 `device_code_invalid`。

交互式客户端则直接登录：

```shell
curl -sS "$BASE/v1/auth/login" -H 'Content-Type: application/json' \
  -d '{"username": "alice", "password": "..."}'
```

响应为 `{"tokens": {...}, "mfa": null}`，其中 `tokens` 包含 `access_token`、`refresh_token`、`token_type`（`bearer`）和 `expires_in`，即访问令牌的有效期秒数。对于启用了[两步验证](using/account.md#two-step-verification)的账户，响应为 `{"tokens": null, "mfa": {"ticket": "...", "methods": ["totp", "webauthn", "recovery"]}}`；使用 `POST /v1/auth/mfa/verify` 和 `{"ticket", "method", "code"}` 完成验证。

- 使用 `{"refresh_token": "..."}` 调用 `POST /v1/auth/refresh` 会返回一对新令牌。请保存新的刷新令牌：旧令牌会在一分钟后失效。在这一分钟内再次使用旧令牌请求（例如丢失响应后），会返回同一个新刷新令牌。
- 使用刷新令牌调用 `POST /v1/auth/logout` 会结束其会话。

## 错误 {#errors}

错误是 JSON 对象，包含稳定、机器可读的 `code` 和人类可读的 `message`：

```json
{"code": "quota_exceeded.memory_mb", "message": "memory_mb quota exceeded: 4096 used + 16384 requested > 16384"}
```

| 状态 | 错误码 | 含义 |
|---|---|---|
| `400` | `captcha_required`、`captcha_invalid`，或 `volume_shrink`、`workspace_domain_unset`、`authorization_pending` 等特定错误码 | 请求无法按所述内容执行。 |
| `401` | `unauthorized`、`invalid_credentials`、`invalid_token`、`account_inactive` | 凭据缺失、错误或过期。 |
| `402` | `insufficient_credit`、`storage_frozen` | 团队没有可用额度。 |
| `403` | `forbidden`、`insufficient_scope`、`reauth_required`、`wrong_password`、`mcp_disabled`、`device_denied` | 调用者或其令牌无权执行该操作、尚未确认本人身份，或功能已关闭。 |
| `404` | `not_found`、`template_unavailable` | 资源不存在，或调用者无权查看。 |
| `409` | `name_taken`、`username_taken`、`volume_attached`、`mount_path_taken`、`workspace_managed`、`volume_managed`、`worker_full`、`worker_cordoned` | 资源已存在、仍被引用、属于只能整体修改的对象，或处于错误状态。 |
| `422` | `quota_exceeded.<dimension>`、`invalid`、`worker_unoffered`、`volumes_apart`、`volume_elsewhere` | 会超出配额、值无效，或无法放置请求的内容。 |
| `429` | `too_many_requests`、`too_many_attempts` | 超过[速率或猜测次数限制](administration/security.md)；`Retry-After` 指明需要等待的秒数。 |
| `500` | `internal_error` | 平台故障。会连同请求 ID 一起记录日志；错误消息不会透露更多信息。 |
| `502` | `worker_unreachable`、`worker_error`、`worker_outdated` | 工作节点的 Agent 不在线、拒绝了请求，或其版本不了解请求的内容。 |
| `503` | `unavailable`、`captcha_unavailable` | 数据库繁忙，或当前无法检查 Turnstile 挑战。请重试。 |
| `504` | `timeout` | 操作耗时过长。 |

请求正文或参数不符合 schema 时，会返回 `422` 和错误码 `invalid`。`details` 列出发现的每个问题及其位置，供表单按字段显示：

```json
{"code": "invalid", "message": "body.name: expected length >= 1", "details": [
  {"location": "body.name", "message": "expected length >= 1"},
  {"location": "body.cpu_m", "message": "expected number >= 100"}
]}
```

## 分页 {#pagination}

列表端点接受 `limit`（1 到 500，默认 50）和 `offset`（默认 0），并返回一页：

```json
{"items": [], "total": 0}
```

`total` 是分页前的匹配数量。大多数列表还接受 `q` 进行文本搜索；工作空间、集群和存储卷接受 `all=true`，用于包含其他团队的资源，但需要相应的 `:read`、`:maintain` 或 `:manage` 权限才会生效。

## 批量操作 {#batch-operations}

`POST /v1/workspaces/batch`（`start`、`stop`、`delete`）和 `POST /v1/users/batch`（`enable`、`disable`、`delete`）最多接受 500 个 ID。每一项都独立成功或失败：

```json
{"succeeded": ["k3v9x0a2bq"], "failed": {"p0o9i8u7y6": {"code": "not_found", "message": "workspace not found"}}}
```

## 异步结果 {#asynchronous-results}

创建、启动、停止或删除工作空间或存储卷时，请求一经记录就会返回。集群随后跟进。轮询资源并读取 `phase` 可查看结果；参见[工作空间](using/workspaces.md#phases)。平台暂时无法到达集群时，`status_code` 使用上述错误码之一说明原因，`status_message` 则以文字说明；平台会持续重试，间隔越来越长，直到能够访问集群。成功后，`status_code` 为空，`status_message` 保存工作节点对该资源的说明（如果有）。

`GET /v1/workspaces/{workspace_id}` 的可选字段 `startup_diagnostic` 需要 `workspace:maintain` 或 `workspace:manage` 权限。它包含工作节点归类后的观测结果，不包含集群原始消息或容器日志。`mount_count` 统计已配置的路径，同一卷上的多个路径分别计数。可将其与 `GET /v1/volumes?workspace_id=…&all=true` 返回的匹配路径数对照。该接口受存储卷权限限制。卷的 `mountable` 字段表示其生命周期状态是否允许新挂载。挂载时还会检查访问权限、工作节点和独占使用情况。

存在 `idle_stop_at` 时，`idle_stop_reason` 指出该期限由空闲（`idle`）还是断开连接（`disconnected`）决定。

## 客户端 {#clients}

[`idkctl` 命令行](using/cli.md)和面向 AI Agent 的 [MCP 服务器](using/mcp.md)都通过此 API 工作。两者都构建在 Go 包 [`github.com/idekube-project/idekube-platform/backend/client`](https://github.com/idekube-project/idekube-platform/tree/main/backend/client) 之上，其他 Go 程序也可以导入该包。
