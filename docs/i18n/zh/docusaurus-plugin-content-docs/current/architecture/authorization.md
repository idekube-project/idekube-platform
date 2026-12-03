---
title: 身份认证与授权
sidebar_label: 授权
---

## 身份认证 {#authentication}

使用密码（`POST /v1/auth/login`）或通过身份提供方登录后，会得到一对令牌：

| 令牌 | 形式 | 有效期 | 说明 |
|---|---|---|---|
| 访问令牌 | 签名的 JWT（HS256），受众为 `access`。 | `auth.access_token_ttl_s`，默认 15 分钟。 | 以 `Authorization: Bearer <token>` 发送。验证时无需在数据库中查询令牌本身。 |
| 刷新令牌 | 不透明的随机字符串。仅将其 SHA-256 哈希存储在 Valkey 中。 | `auth.refresh_token_ttl_s`，默认 7 天。 | 采用轮换机制：`POST /v1/auth/refresh` 返回一对新令牌。旧令牌随后还可存续一分钟，在此期间会返回同一个后继令牌；后继令牌由旧令牌和 `IDEKUBE_SECRET_KEY` 派生，因此即使客户端因重新加载或网络问题丢失响应，也能保持登录状态。`POST /v1/auth/logout` 会结束会话，无论提供的是该会话的哪个令牌。 |
| API 令牌 | `idk_` 后接 32 个随机字节。仅将其 SHA-256 哈希存储在 PostgreSQL 中。 | 直至到期（如果设置了到期时间）或被删除。 | 发送方式与访问令牌相同。以其所有者的权限执行操作；如果设有作用域，则权限收窄至这些作用域。由已确认身份的会话创建，或通过设备流程创建。 |

**会话。** 每次登录都会启动一个会话；轮换刷新令牌会保留该会话，访问令牌则携带其 ID（`sid`）。会话记录登录方式、地址和浏览器，并可在 `/v1/users/me/sessions` 下列出和撤销。修改自己的密码会结束其他所有会话；`DELETE /v1/users/{user_id}/sessions` 会结束一个账户的所有会话。结束会话会删除其刷新令牌：已经签发的访问令牌仍可继续使用，直至到期，最长为 `auth.access_token_ttl_s`。

**受限令牌。** API 令牌的作用域分为两类：区域（`workspaces:read`、`workspaces:write` 等；请参阅 [API 令牌](../using/account.md#api-tokens)）和权限。受限令牌只保留其作用域中的权限（`Principal.WithToken`）。每次请求时，要求某项权限的操作会照常检查该权限；其他操作则按方法和路径匹配到一个区域，如果令牌缺少对应区域，或没有区域覆盖该路径，就以 `insufficient_scope` 拒绝（`Principal.MayAccessRoute`）。读取变量需要该区域的 `:write` 作用域，因为读取会返回变量值。令牌始终不能确认身份，因此不能执行任何要求确认身份的操作，也不能更改其所有者的密码、第二因素或会话。

**设备登录。** `POST /v1/auth/device` 在 PostgreSQL 中存储一个待处理请求（`device_authorizations`），以其设备代码的摘要为索引，并带有一个用户代码，用户可输入该代码，或跟随链接到 `/device`。从已确认身份的会话授权该请求时，会在同一事务中创建 API 令牌，并将其密封保存在该行中，直到客户端下一次轮询时一次性取走；行在变更期间会被锁定，因此两个副本不能同时授权、拒绝或发放令牌。请求在 10 分钟后到期，或在被授权或拒绝 2 分钟后到期；`auth.prune_devices` 每 15 分钟删除已到期或已取走的请求。

**模拟身份。** 由 `POST /v1/users/{user_id}/impersonate` 创建的会话属于该账户，但其访问令牌在 RFC 8693 的 `act` 声明中携带实际操作者的信息（`sub`、`name` 和 `until`）。会话在 `until` 时结束，即开始一小时后：其刷新令牌和访问令牌的有效期都不会超过该时刻，并且每次刷新都会再次检查操作者是否仍可模拟该账户。注册为 `api.Personal` 的操作会拒绝此类会话（`impersonating`），确认身份的操作也会拒绝；审计日志会随每项变更记录实际操作者。

每次请求都会从数据库加载用户，且用户必须为 `active`，因此即使用户的访问令牌仍然有效，禁用或删除用户也会立即生效。

**两步验证。** 对于配置了 TOTP 应用或 WebAuthn 密钥的账户，密码登录会返回一个质询而非令牌：一张有效期为 5 分钟、可尝试 5 次的票据，通过 `POST /v1/auth/mfa/verify`（TOTP 或恢复码），或先调用 `POST /v1/auth/mfa/webauthn/options` 再调用 `/verify` 完成验证。TOTP 种子使用由 `IDEKUBE_SECRET_KEY` 派生的密钥加密，一个 TOTP 验证码只接受一次，恢复码以哈希形式存储。WebAuthn 使用 `platform.external_url` 的主机名作为依赖方，因此如果该主机名发生变化，通行密钥将停止工作。持有 `user:write` 的用户可以通过 `DELETE /v1/users/{user_id}/mfa` 移除账户的所有验证因素。

密码使用 Argon2 进行哈希。即使登录的账户不存在，系统仍会验证一个哈希，因此响应时间不会泄露账户是否存在。

### 身份提供方 {#identity-providers}

身份提供方流程绝不会将令牌放入 URL：

1. 浏览器导航到 `GET /v1/auth/oidc/{name}/login`。API 将状态和 PKCE 验证器存入 Valkey，保留 10 分钟，然后重定向到身份提供方。
2. 身份提供方重定向回 `/v1/auth/oidc/{name}/callback`。API 交换授权码、读取用户信息、应用过滤器并[匹配账户](../administration/single-sign-on.md#how-accounts-are-matched)。
3. API 通过一张有效期为 60 秒的一次性票据重定向到 UI 的 `/login/callback`。
4. UI 使用 `POST /v1/auth/exchange` 将票据换成令牌。

## 授权 {#authorization}

**路由要求权限，绝不要求角色。** 操作通过 `api.Require("user:write")` 注册，后者甚至会在读取输入之前检查调用方的权限。调用方的权限是其角色所授予权限的并集，每次请求都会解析：内置角色的权限来自已加载模块的 `Grants`，自定义角色的权限来自其数据行。因此，添加角色只是数据变更，升级时新模块的权限也会进入内置角色。`super_admin` 持有 `*`，可满足所有检查。

权限和角色列在[用户和角色](../administration/users-and-roles.md)下。`GET /v1/users/me` 返回调用方的权限，UI 据此决定显示哪些内容。

**对于团队资源，首先考虑团队成员身份。** 工作空间和存储卷路由不需要平台权限：服务加载数据行并调用 `team.Authorize`，允许以下调用方：

- 读取时，资源所属团队的任何成员，或持有该类资源 `:read` 或 `:manage` 权限的用户；
- 修改或打开时，身为 `member` 的资源创建者、团队的任何 `admin` 或 `owner`，或持有 `:manage` 权限的用户。

对其他所有人而言，资源不存在：响应为 `404`。在列表端点中，只有持有 `:read` 或 `:manage` 权限时才会接受 `all=true`。

**任何人都不能授予自己未持有的权限。** 操作者只有持有涉及的所有权限，才能分配角色、写入自定义角色或管理账户。在团队中，任何人都不能授予高于自己的角色。

**工作空间流量**由每个工作节点的 Envoy 网关单独逐请求授权：网关询问其 Agent，Agent 通过其 WebSocket 连接向控制平面验证凭据并缓存决定，所采用的规则与打开工作空间相同。请参阅[工作空间访问](workspace-access.md)。
