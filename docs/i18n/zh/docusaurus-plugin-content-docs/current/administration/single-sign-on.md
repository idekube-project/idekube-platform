---
title: 单点登录
---

用户可以通过任意数量的 OpenID Connect 或纯 OAuth 2.0 身份提供方登录。平台使用带 PKCE（`S256`）的授权码流程，接受 `client_secret_basic` 或 `client_secret_post` 令牌认证方式，并从提供方的 userinfo 端点读取用户信息。

## 设置身份提供方 {#set-up-a-provider}

1. 确保 `platform.external_url` 是 Web UI 的公开 URL。chart 会根据 `ingress.host` 设置它。
2. 在身份提供方注册一个客户端，使用以下重定向 URI，其中 `<name>` 是下方将选择的提供方名称：

   ```text
   <external_url>/v1/auth/oidc/<name>/callback
   ```

3. 在**系统设置**页面将提供方添加到 `auth.providers`，或通过 API 添加：

   ```shell
   curl -X PATCH https://idekube.example.org/v1/settings/auth \
     -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
     -d '{"providers": [{
           "name": "sso",
           "display_name": "Company SSO",
           "issuer": "https://sso.example.org",
           "client_id": "idekube",
           "client_secret": "..."
         }]}'
   ```

提供方会在登录页面上显示为一个按钮。`providers` 是一个完整字段：补丁会替换整个列表，因此要包含现有提供方，其已掩码的密钥保持 API 返回的原样。

:::caution
提供方也可以在 chart 的 `settings.auth.providers` 中设置，但部署设置文件是 ConfigMap，因此客户端密钥会以明文存储在其中。请优先使用**系统设置**页面或 API，将密钥存储在数据库中。
:::

## 提供方字段 {#provider-fields}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `name` | 必填 | URL 中使用的标识符：小写字母、数字和 `-`，最多 32 个字符。 |
| `display_name` | `""` | 登录按钮的标签。留空时使用 `name`。 |
| `client_id`、`client_secret` | 必填 | 客户端凭据。 |
| `allow_private_networks` | `false` | 仅为需要访问内网的可信提供方启用。发现、令牌交换和用户信息请求在连接时检查目标地址，且不跟随重定向。发现文档返回的令牌和用户信息端点如与签发者不同源，必须显式指定。 |
| `issuer` | `""` | OIDC 签发者。其发现文档（`/.well-known/openid-configuration`）会提供下方留空的端点。 |
| `authorization_url`、`token_url`、`userinfo_url` | `""` | 显式指定的端点。对于纯 OAuth 2.0 提供方，设置全部三个端点并将 `issuer` 留空。 |
| `scopes` | `["openid", "profile", "email"]` | 请求的权限范围。 |
| `userinfo_path` | `$` | userinfo 响应中用户文档的 JSONPath，适用于将用户文档包装在其他结构中的提供方。 |
| `subject_path` | `sub` | 稳定用户标识符的 JSONPath。未取到值时使用用户名。 |
| `username_path` | `preferred_username` | 用户名的 JSONPath。 |
| `email_path` | `email` | 邮箱地址的 JSONPath。 |
| `display_name_path` | `name` | 显示名称的 JSONPath。 |
| `user_filter` | `{}` | 用户文档必须匹配的 MongoDB 风格查询，匹配后才接受登录。 |
| `auto_create` | `true` | 首次登录时创建账号。关闭后，只有自行关联了此提供方的账号才能登录。 |
| `default_roles` | `["user"]` | 首次登录时创建的账号所具有的角色。 |

`subject_path`、`username_path`、`email_path`、`display_name_path` 和 `user_filter` 都针对 `userinfo_path` 选定的文档求值。

以下示例适用于将用户包装在 `data` 中且只允许一个组织登录的提供方：

```json
{
  "userinfo_path": "$.data",
  "subject_path": "id",
  "username_path": "account",
  "user_filter": {"organization.id": "26000"}
}
```

## 账号如何匹配 {#how-accounts-are-matched}

账号按登录方式相互区分。本地账号使用密码登录；由提供方创建的账号只能通过该提供方登录，没有密码，并在**用户**页面显示其来源（`oidc:<provider>`）。身份绝不会按名称匹配到账号。

每次登录时，平台都会查找（提供方名称，subject）这一组合：

1. **已知身份**：与其关联的账号登录。
2. **未知身份**：启用 `auto_create` 时，为其创建一个具有 `default_roles`、个人团队且没有密码的账号并建立关联；否则拒绝登录并报告 `oidc_no_account`。如果提供方给出的用户名可用，账号就采用该用户名；否则在名称后加上提供方（`carol@sso`），再加上编号（`carol@sso-2`）：此处已被占用的用户名可能属于任何人。

同一身份的多个首次登录同时进行时，也只会创建一个账号。已登录的人还可以在个人资料中将提供方关联到自己的账号，这是身份关联到已有账号的唯一方式。已禁用的账号会被拒绝登录。要为用户分配角色或独立配额，可以在其首次登录后修改账号，也可以通过 `default_roles` 向提供方创建的所有账号授予角色。

登录失败会将浏览器带回登录页面并给出错误代码：`oidc_denied`、`oidc_state`（登录尝试超过 10 分钟）、`oidc_filtered`、`oidc_no_user`、`oidc_no_account`、`account_inactive` 或 `oidc_failed`。API 服务器会记录原因。

可以同时配置多个提供方，每个提供方都有自己的按钮。已登录的用户可以在个人资料（**安全**选项卡）中将更多提供方**关联**到同一账号：平台会带他们完成提供方的登录流程，并关联返回的身份，而不是执行登录。返回平台时，发起关联的会话必须仍有效，且凭据版本未发生变化。每个账号在同一个提供方只能关联一个身份。已关联到其他账号的身份会被拒绝。除非某个提供方是用户唯一的登录方式，否则用户可以取消关联。

通过提供方登录会跳过平台的[两步验证](../using/account.md#two-step-verification)，改为由提供方自身的保护措施负责。

## 强制使用单点登录 {#enforcing-single-sign-on}

关闭 `auth.password_login` 可移除密码登录。拥有 `settings:write` 权限的账号仍可使用密码登录；请参阅[用户和角色](users-and-roles.md#signing-in-with-a-password-when-single-sign-on-is-enforced)。

## 使用 Zitadel 测试 {#testing-with-zitadel}

在通过 HTTPS 提供服务的[本地集群](../getting-started/local-cluster.md#what-plugins-talk-to)中（已配置 `DEV_WS_DOMAIN` 和 `DEV_TLS_SECRET`），`make minikube.up` 和 `make minikube.zitadel` 会在 `https://zitadel.<DEV_WS_DOMAIN>` 运行一个开发用 Zitadel 实例，预置一个带项目角色断言和测试账号的机密 OIDC Web 应用，将凭据写入 `e2e/zitadel.json`，并自动将 `zitadel` 注册为 `auth.providers` 中的活跃提供方（保留任何其他已配置的提供方），使 Zitadel SSO 立即出现在登录页面上。随时运行 `scripts/cluster/zitadel.sh register` 可以重新注册已有的种子文件，并使用以下命令针对该实例运行 Zitadel 端到端测试套件：

```shell
make e2e GROUP=auth TIER=extended-only SPECS=specs/oidc-zitadel.spec.ts
```

该测试套件涵盖首次预置、重复登录、SSO 会话确认（`prompt=login`）、本地账号关联与取消关联、`auto_create: false`，以及基于邮箱和 Zitadel 项目角色（`urn:zitadel:iam:org:project:roles.<role>`）的 `user_filter` 匹配。
