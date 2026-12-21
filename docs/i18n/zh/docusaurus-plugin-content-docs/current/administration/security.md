---
title: 安全
---

API 会防御请求洪流和猜测攻击。其计数器保存在 Valkey 中，因此每个副本都执行相同的限制。`security` 设置部分用于调整这些防护。

## 客户端地址 {#the-clients-address}

限制和审计日志需要真实客户端的地址，而不是 API 前面的入口地址。API 从其对端开始沿 `X-Forwarded-For` 反向追踪，只要每个地址都属于 `security.trusted_proxies`，最多追踪 `security.trusted_proxy_hops` 跳（默认 `1`；`0` 表示跟随所有连续的可信代理），并将所得地址作为客户端地址。默认情况下，`security.trusted_proxies` 只信任环回地址（`127.0.0.0/8`、`::1/128`），因此未配置的部署绝不会信任来自私网、VPN 或校园网客户端的伪造 `X-Forwarded-For` 请求头。

在 Kubernetes 入口控制器或反向代理后运行时，请通过 Helm 中的 `ingress.trustedProxies`（或 `settings.security.trusted_proxies`）显式配置其 Pod 或代理 CIDR，并将 `ingress.trustedProxyHops` / `security.trusted_proxy_hops` 设置为 API 前面会向 `X-Forwarded-For` 追加地址的代理数量（仅有入口控制器时通常为 `1`；位于外部负载均衡器或 CDN 加入口控制器之后时为 `2`）。保持 `trusted_proxy_hops: 1` 可确保即使真实客户端从内部或 VPN 地址连接，API 也会在解开入口代理后停止，不会继续读取更左侧由客户端伪造的条目。

[Docker Compose](../getting-started/install-docker.md) 安装会将 `security.trusted_proxies` 设为 Caddy 与 API 服务器之间网络的子网（`IDEKUBE_EDGE_SUBNET`），并将 `security.trusted_proxy_hops` 设为 `1`。Caddy 会用客户端的地址替换客户端发送的 `X-Forwarded-For`。

chart 为 API 服务器提供网络策略，只允许入口控制器（`networkPolicy.ingressNamespace`）、随附工作节点的 Agent 和随附的 Prometheus 访问；同时只允许 API 服务器和专用恢复任务（`app.kubernetes.io/component: restore`）访问 PostgreSQL 和 Valkey。其他对端（例如你自己的 Prometheus）可添加到 `networkPolicy.apiserverFrom` 下。策略只有在集群网络执行它们时才有效（请参阅[网络](../administration/network.md#enforcement)）：在其他环境中，必须将 `trusted_proxies` 严格限定为入口控制器的地址。无论哪种情况，Valkey 都需要密码。

Docker Compose 安装只发布 Caddy 的端口。PostgreSQL 和 Valkey 位于一个没有外出路由的 Docker 网络上，只有 API 服务器和 `migrate` 加入该网络；API 服务器的端口 `8080` 和运维端口 `9090` 只能从 `idekube_edge` 网络访问。

在 Cloudflare 或集群外的其他代理之后，可以将其地址范围添加到 `trusted_proxies`（并提高 `trusted_proxy_hops` 以匹配代理数量），也可以将 `security.client_ip_source` 设为预设值（`cf_connecting_ip`、`x_real_ip`、`true_client_ip`），或设为 `custom` 并配置 `security.client_ip_header`（例如 `Fly-Client-IP`；`X-Forwarded-For` 不能用作自定义请求头，请改用 `x_forwarded_for`）。只有在没有任何流量能绕过该代理直接到达入口时，才能设置单值请求头：任何能绕过代理的人所提供的值都会被信任。

对于经外部负载均衡器或 CDN 后通过工作节点 Envoy 网关的工作空间流量，还要设置 `worker.gateway.trustedHops`（独立工作节点上为 `gateway.trustedHops`），将其设为 Envoy 前面会向 `X-Forwarded-For` 追加地址的代理总数（例如 Cloudflare 加入口控制器为 `2`）。否则，Envoy 会将外部代理的 IP 用作未命中限流器的客户端地址。

## 请求速率 {#request-rates}

| 设置 | 默认值 | 限制对象 |
|---|---|---|
| `address_requests_per_minute` | `3000` | 一个客户端地址的请求。许多人可能共享一个地址，例如 NAT 后面的教室。 |
| `credential_requests_per_minute` | `600` | 使用同一个访问令牌或 API 令牌发出的请求。 |

超过限制的请求会收到 `429` 响应、错误代码 `too_many_requests` 和 `Retry-After` 响应标头。`0` 表示关闭限制。工作空间流量由各工作节点的 Envoy 网关通过其 Agent 的 WebSocket 连接授权，而不是通过 API HTTP 路由，并使用网关自己的未命中限流器（请参阅[工作空间访问](../architecture/workspace-access.md#properties)）。

## 猜测密码和验证码 {#guessing-passwords-and-codes}

每次密码登录、每次第二因素验证码校验和每次密码确认（修改密码、移除第二因素）都会在检查前消耗该账号的一次猜测机会，因此并发尝试也无法绕过限制。完整登录会恢复账号的猜测机会；仅知道密码不会恢复，因此无法通过反复登录来猜测第二因素。

| 设置 | 默认值 | |
|---|---|---|
| `account_failures` | `5` | 窗口内一个账号的猜测次数。 |
| `address_failures` | `30` | 窗口内来自一个地址的失败猜测次数，无论针对哪个账号。 |
| `failure_window_s` | `900` | 时间窗口。之后每经过“窗口时长除以限制次数”的时间，允许再猜测一次；默认每三分钟一次。 |

地址超过限制后需要等待（`429`、`too_many_attempts`）。账号超过限制后也需要等待，除非启用了 Cloudflare Turnstile；此时登录会改为要求完成人机验证。任何人都可以通过猜测账号密码使其进入等待状态；启用 Turnstile 后，账号所有者可以完成人机验证并立即登录。通过身份提供方登录的账号不受影响。

管理员可以在用户页面查看账号是否受到限制，**解除登录限制**会恢复其猜测机会（`DELETE /v1/users/{user_id}/sign-in/failures`，记录为 `user.unblock`）。

## 人机验证 {#human-verification}

人机验证保护密码登录、密码重置和设备登录，防止自动猜测。提供方在 `security.captcha` 下配置；首先支持 [Cloudflare Turnstile](https://developers.cloudflare.com/turnstile/)。在 Cloudflare 控制台中为平台的主机名创建一个小组件，然后：

```yaml title="values.yaml"
settings:
  security:
    captcha:
      provider: turnstile    # off or turnstile
      mode: failures         # failures or always
      turnstile:
        site_key: 0x4AAAAAAA...
        secret_key: 0x4AAAAAAA...
```

| 设置 | 含义 |
|---|---|
| `provider: off` | 禁用。被猜测的账号改为等待。 |
| `provider: turnstile` + `mode: failures` | 账号用完猜测机会后，密码登录会要求完成人机验证。 |
| `provider: turnstile` + `mode: always` | 密码登录、忘记密码和设备登录始终要求完成人机验证。 |

API 会向配置的提供方校验每个令牌，并将其绑定到操作（`login`、`forgot` 或 `device`）。无法访问验证服务时，尝试会被拒绝并返回 `503` 和 `captcha_unavailable`：无法检查的人机验证不视为已通过。通过身份提供方登录从不要求人机验证。对于 Turnstile，登录页面会从 `challenges.cloudflare.com` 加载小组件，浏览器必须能够访问该地址。

使用 `always` 时，启动[设备登录](../using/cli.md#sign-in)（`POST /v1/auth/device`）的命令行客户端也会被要求完成人机验证，并绑定到 `device` 操作。`idkctl login` 无法应答此验证：其用户需要使用自己创建的 API 令牌登录（`idkctl login --token`）。

## HTTP 标头 {#headers}

每个 API 响应都携带 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Cache-Control: no-store`（端点有意缓存的除外），以及同样出现在 API 日志中的 `X-Request-ID`（入口发送时使用入口的值）。

Web UI 使用内容安全策略提供服务，只允许来自平台自身和 Cloudflare Turnstile 的脚本和框架，并带有 `X-Frame-Options: DENY`、`Strict-Transport-Security`，以及关闭摄像头、麦克风、位置和支付的 `Permissions-Policy`。

## Git 凭据和传输 {#git-credentials-and-transport}

启用 [Git 插件](../plugins/git.md)后，工作空间凭据遵循最小权限原则，并且不会写入磁盘：

- **默认使用 HTTPS，绝不嵌入 userinfo：** 提供方 URL、令牌主机和仓库 URL 一律拒绝嵌入凭据（`user:password@`），并且除非管理员显式启用 `git.allow_insecure_http`，否则要求使用 `https://`。
- **内存中的 Unix socket IPC：** sidecar 严格在内存中保存凭据（绝不会将明文凭据文件写入 `/run/idekube`），并通过 `/run/idekube/git.sock` 提供凭据，使用 `SO_PEERCRED` 验证对端 UID，拒绝 `nobody`（UID `65534`）。
- **按仓库限定并限制模式：** 只有用户个人团队中附加了仓库的工作空间才会收到凭据，并通过 `credential.useHttpPath=true` 将其严格限定到所附加的 `(scheme, host, path)`。没有仓库的工作空间不会收到凭据，`clone_only` 凭据会在初始克隆后立即从 sidecar 内存中清除。
- **取消关联时撤销上游授权：** 断开 GitHub 或 GitLab 账号时，会在删除本地记录之前、在任何数据库事务之外撤销上游 OAuth 授权或令牌；除非用户明确确认强制本地断开，否则按失败关闭处理。

## 工作空间网络隔离 {#workspace-network-isolation}

启用工作空间隔离（默认）后，工作空间 `NetworkPolicy` 规则会阻止来自其他工作空间的入站流量，并默认阻止前往私有/内部网络（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`fc00::/7`）、CGNAT 与集群内部地址段（`100.64.0.0/10`，涵盖阿里云元数据地址 `100.100.100.200/32`）、链路本地范围（`169.254.0.0/16`，含 IPv4 云元数据地址 `169.254.169.254/32`，以及 `fe80::/10`）和 AWS IPv6 实例元数据端点（`fd00:ec2::254/128`）的出站流量，同时始终允许必要的平台连接（工作节点 Agent 的控制/传输端口和所配置集群 DNS 的 53 端口）以及管理员显式添加的 `allow` 规则。有关规则优先级和 CNI 执行检查，请参阅[网络](network.md)。

工作空间访问令牌与 Sidecar 令牌使用平台密钥加密保存。从旧版本升级时，先暂停创建和重启工作空间，待所有 API 副本升级后运行 `idekube reseal`，再恢复操作。旧版副本无法读取新版签发的加密令牌。

## 轮换密钥 {#rotating-the-secret-key}

`IDEKUBE_SECRET_KEY` 用于签署令牌（访问令牌、工作空间票据和工作空间会话 Cookie），并静态加密数据库中的敏感列：

- 工作节点 sidecar mTLS CA 私钥（`workers.ca_key`）；
- 两步验证 TOTP 种子（`users.totp_secret`）；
- 用户和工作空间环境变量（`variables.value`）；
- 集群节点间 SSH 私钥（`clusters.ssh_key`）；
- 用户通知 Webhook URL（`notification_user_webhooks.url_sealed`）；
- Git 插件 OAuth 和个人访问令牌（`git_accounts`）；
- Canvas 插件 LTI 私钥、API 客户端密钥和 OAuth 令牌（`canvas_keys`、`canvas_platforms`、`canvas_tokens`）。

发布版本会检查当前密钥和所有旧密钥。每个密钥必须至少包含 32 字节，且不得使用开发回退密钥。旧密钥列表会忽略空项，并去除每项首尾的空白字符。使用 `openssl rand -base64 36` 生成强密钥，并从第一天起将其备份到集群之外：没有它，数据库[备份](backups.md)中的加密数据将无法打开。

要在不停机且不丢失数据的情况下更换密钥：

1. 生成新密钥，将其设为 `secretKey`，并将旧密钥移到 `previousSecretKeys`（最新的在前）：

   ```yaml title="values.yaml"
   secretKey: <new key>
   previousSecretKeys: [<old key>]
   ```

   像旧密钥一样，把新密钥备份到集群或主机之外。使用 Docker Compose 时，改为在 `.env` 中设置 `IDEKUBE_SECRET_KEY`，并将 `IDEKUBE_PREVIOUS_SECRET_KEYS`（这一行默认被注释掉）设为旧密钥（以逗号分隔，最新的在前）。

2. 升级发布，使所有 API 服务器副本加载两个密钥。使用 Docker Compose 时，`docker compose up -d` 会重启唯一的 API 服务器，平台会中断几秒钟。令牌和加密值会记录生成它们的密钥：平台使用 `secretKey` 签署和加密新值，同时仍可验证和解开由 `previousSecretKeys` 生成的值，因此没有人会退出登录，也不会丢失任何加密值。从密钥派生的值（例如假名）会立即改用新密钥。
3. 运行 `idekube reseal`（从携带该发布的 `IDEKUBE_DATABASE_URL`、`IDEKUBE_SECRET_KEY` 和 `IDEKUBE_PREVIOUS_SECRET_KEYS` 的一次性 Pod 或 Kubernetes Job 中运行；使用 Docker Compose 时为 `docker compose run --rm --no-deps apiserver reseal`），使用新密钥重新加密数据库中的每一行加密数据，并确认其正常退出。它会输出每个模块重新加密的行数，然后输出 `total`；再运行一次会输出 `total: 0`。
4. `idekube reseal` 完成且旧密钥签署的现有令牌过期后（最长取决于 `auth.access_token_ttl_s` 和 `access.session_ttl_s`，通常为一天），从 `previousSecretKeys` 中移除旧密钥并再次升级。

:::danger
在 `idekube reseal` 成功完成之前，**不要**从 `previousSecretKeys` 中移除旧密钥。如果仍有数据行使用旧密钥加密，移除它会永久破坏工作节点 sidecar mTLS CA，使两步验证用户无法登录，并导致加密变量、集群 SSH 密钥、用户 Webhook 以及 Git/Canvas 凭据无法读取。
:::
