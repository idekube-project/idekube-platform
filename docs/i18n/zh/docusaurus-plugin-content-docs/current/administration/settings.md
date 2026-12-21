---
title: 运行时设置
---

运维人员在平台运行时可能想要更改的一切都是运行时设置：具有类型、按分区分组、存储在 PostgreSQL 中，并在每个副本上热重载。环境变量仅用于进程在能够连接数据库之前所需的配置。

## 三个层级 {#three-layers}

字段的有效值取自定义该字段的最高优先级层级：

| 层级 | 来源 | 更改方式 |
|---|---|---|
| 1. 代码默认值 | 后端中的分区类。 | 版本发布。 |
| 2. 部署文件 | `IDEKUBE_SETTINGS_FILE` 指定的 YAML 文件。chart 根据其派生的值（见[安装](../getting-started/install.md#main-values)）与 `settings:` 值合并后渲染该文件，并将其挂载到 `/etc/idekube/settings.yaml`；[Docker Compose](../getting-started/install-docker.md#configure) 根据 `.env` 写出该文件。 | `helm upgrade`，或 `docker compose up -d`。 |
| 3. 运维人员覆盖 | `settings` 表中的行，通过“系统设置”页面或 `PATCH /v1/settings/{name}` 写入。 | 拥有 `settings:write` 的账户。 |

各层级按分区的顶层字段合并。覆盖 `teams.personal_quota` 或 `auth.providers` 会替换整个字段；运维人员从未修改过的字段会继续跟随部署文件。

覆盖会一直保留，直到被移除：为字段发送 `null` 即可删除其覆盖并恢复为部署值。

“平台”下的**系统设置**页面以表单或 YAML 形式编辑每个分区。

![系统设置页面](img/settings.png)

chart 的 `settings:` 值示例：

```yaml title="values.yaml"
settings:
  worker:
    registry_mirrors:
      docker.io: registry.internal/dockerhub
  teams:
    personal_quota: {workspaces: 5, cpu_m: 8000, memory_mb: 16384, storage_mb: 51200, gpu: 0}
```

## 系统设置页面 {#the-settings-page}

该页面按组列出各分区及其图标，并以表单形式显示一个分区：数字可使用所选单位（如分钟或 GiB），不常用的字段折叠在*高级设置*下，对象列表（如存储卷类别）显示为行，或显示为可在旁边打开项目的列表。在此处设置的字段会显示*恢复默认*，用于删除其覆盖。*YAML* 以 YAML 形式显示整个分区，以便一次性读取或编辑。更改在保存后生效。

## 热重载 {#hot-reload}

通过 API 所做的更改在请求提交后立即在处理该请求的副本上生效。该副本在 Valkey 上发布通知，其他副本随即重新加载。每个副本还会每 30 秒重新加载一次，既能应对通知丢失，也能在无需重启的情况下应用部署文件的更改。

如果某个分区已存储或已部署的设置不再有效（例如升级后或部署文件出错），它会保留原有值（刚启动的副本则保留默认值）并说明原因：在“系统设置”页面上、在 `GET /v1/settings` 的 `problem` 中，以及在日志中。副本仍会全部启动。

## API {#api}

- `GET /v1/settings`（`settings:read`）返回每个分区及其 `name`、`title`、值的 JSON Schema（`json_schema`）、有效的 `value`、通过 API 设置的字段（`overridden`），以及所设内容无效时的 `problem`。
- `PATCH /v1/settings/{name}`（`settings:write`）将请求体合并到分区的顶层字段中。无效值会被拒绝，返回 `422` 和错误代码 `invalid`。

机密以 `**********` 返回。原样发回该掩码即可保留已存储的机密；列表项按其 `name` 匹配。

```shell
curl -X PATCH https://idekube.example.org/v1/settings/workspaces \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"idle_timeout_s": 7200}'
```

部署文件或补丁中的未知字段会被忽略。

## 分区 {#sections}

### `platform` {#platform}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `external_url` | `""` | Web UI 的公开 URL，例如 `https://idekube.example.org`。单点登录回调以及将工作空间访问者转至登录页面时需要此值。 |
| `cdn_url` | `""` | 可选的 `http://` 或 `https://` CDN 源站 URL（末尾不带斜杠，例如 `https://cdn.example.com`），用作为品牌图片（`/v1/branding/images/*`）和用户头像（`/v1/users/*/avatar`）等公开静态资源 URL 添加前缀。留空则直接由平台源站提供这些资源。 |
| `site_name` | `IDEKube` | UI 显示的名称。 |
| `announcement` | `""` | 登录页面上显示的文本。 |
| `cors_allowed_origins` | `[]` | 允许从浏览器使用 `Bearer` 令牌调用 `/v1/*` 的精确 `http://` 或 `https://` 来源（不允许通配符、路径、查询参数或片段）。留空会禁用 API CORS；绝不发送 `Access-Control-Allow-Credentials`。 |

设置 `cdn_url` 后，请将 CDN 分发的源站指向 IDEKube API 服务器（转发 `/v1/branding/images/*` 和 `/v1/users/*/avatar`，并将 `v` 查询参数纳入缓存键），并通过 `https://` 提供 CDN，以满足前端的 `Content-Security-Policy`（`img-src 'self' data: blob: https:`）。两个公开资源端点都会发出强 `ETag` / `304 Not Modified`；对于匹配的 `?v=` 请求，发出不可变的 `Cache-Control: public, max-age=31536000, immutable`（对于未带版本或版本已过期的请求，则发出 `public, max-age=60, must-revalidate`），此外还发出 `Access-Control-Allow-Origin: *`、`Cross-Origin-Resource-Policy: cross-origin`、`Vary: Origin` 和 `X-Content-Type-Options: nosniff`。需要身份认证的端点仍保持私有，绝不添加 `cdn_url` 前缀。

### `auth` {#auth}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `password_login` | `true` | 允许使用密码登录。即使关闭此选项，拥有 `settings:write` 的账户也始终可以使用密码登录。 |
| `access_token_ttl_s` | `900` | 访问令牌的有效期。 |
| `refresh_token_ttl_s` | `604800` | 刷新令牌的有效期（7 天）。 |
| `providers` | `[]` | 身份提供方。见[单点登录](single-sign-on.md)。 |

### `teams` {#teams}

| 字段 | 默认值 | 说明 |
|---|---|---|
| `personal_quota` | `{workspaces: 10, cpu_m: 8000, memory_mb: 16384, storage_mb: 51200, archive_mb: 512000, bandwidth_mbps: 10000, gpu: 0}` | 未单独设置配额的个人团队所使用的配额（还支持在 `gpu` 内按类别设置 `accelerators` 限制）。见[配额](quotas.md)。 |
| `team_quota` | 同上 | 未单独设置配额的共享团队所使用的配额。 |
| `max_owned_teams` | `3` | 一个账户可拥有的共享团队数量；`team:manage` 持有者不受限制。 |

### `billing` {#billing}

| 字段 | 默认值 | 说明 |
|---|---|---|
| `enforce` | `false` | 拒绝向无额度的团队提供计算资源，并停止其正在运行的内容。见[计费](billing.md)。 |
| `prices` | 全部为 `0` | 每单位每小时的额度：`cpu_core`、`memory_gib`、`storage_gib`、`archive_gib`、`gpu`、`network_gib`（按传输的每 GiB 计），以及按类别设置的 `accelerators`。 |
| `initial_credits` | `0` | 向每个新团队发放一次。 |
| `personal_policy`、`team_policy` | 无周期额度，无消费限额 | 个人团队和共享团队的默认额度策略。 |
| `warn_hours` | `24` | 当团队额度按当前消耗速度可持续的时间少于此值时，通知其所有者；`0` 表示不通知任何人。 |
| `storage_grace_days` | `14` | 无额度的团队可继续使用其存储卷的时长；超过此时长后，存储卷会被冻结、保留并继续计费，但在团队恢复额度之前不能新建或扩容。`0` 表示永不冻结。 |

### `jobs` {#jobs}

| 字段 | 默认值 | 说明 |
|---|---|---|
| `concurrency` | `4` | 一个副本同时运行的任务数。见[后台任务](../architecture/jobs.md)。 |
| `retention_days` | `14` | 早于此时长的已完成任务会被删除。 |

### `workspaces` {#workspaces}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `idle_timeout_s` | `3600` | 新工作空间的默认空闲超时时间。`0` 表示永不停止。 |
| `idle_timeout_max_s` | `0` | 工作空间可保持空闲的最长时间，除非其团队允许更长时间。`0` 表示无限制。 |
| `team_idle_timeout_max_s` | `0` | 团队管理员可允许其工作空间保持空闲的最长时间。`0` 表示无限制。 |
| `start_timeout_s` | `900` | 工作空间启动可用的时长，例如等待工作节点留出资源；超过此时长后，工作空间会被停止并释放其配额。`0` 表示永久等待。 |
| `bandwidth_mbps` | `0` | 每个新工作空间的默认发送/接收带宽上限，单位为 Mbit/s；工作空间运行时计入团队的 `bandwidth_mbps` 配额（`0` 表示不设置默认上限）。在支持的情况下由工作节点的 CNI 执行。 |

工作空间的服务地址是其[工作节点](workers.md)的属性：工作节点的 agent 会报告安装时配置的域名和协议。

### `access` {#access}

用户访问运行中工作空间的方式。见[工作空间访问](../architecture/workspace-access.md)。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `session_ttl_s` | `43200` | 工作空间主机上的会话 Cookie 有效期（12 小时）。 |
| `activity_bytes` | `8192` | 工作空间必须在半分钟内通过其网关交换多少字节才计为正在使用。见[活动](../architecture/workspace-access.md#activity)。 |
| `cookie_same_site` | `lax` | `idekube_ws` Cookie 的 `SameSite` 属性（`lax` 或 `none`）。默认的 `lax` 会阻止跨站嵌入；`none` 会在 HTTPS 工作节点上发出 `SameSite=None; Secure; Partitioned`，以支持跨源 iframe 嵌入（在纯 HTTP 上则回退为 `Lax`）。 |

### `mcp` {#mcp}

**MCP 服务**分区：在 `/v1/mcp` 向 [AI 智能体](../using/mcp.md)提供哪些工具。智能体可获得的工具绝不会超出其令牌和权限所允许的范围。这些字段不会传给 `idkctl mcp serve`，后者在用户自己的机器上运行。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `enabled` | `true` | 提供 `/v1/mcp`；关闭时返回 `403` 和 `mcp_disabled`。 |
| `read_only` | `false` | 即使令牌拥有完整访问权限，也只提供读取工具。 |
| `allow_admin_tools` | `true` | 向拥有相应读取权限的用户提供管理员工具，例如 `admin_query_audit`。 |
| `allow_workspace_files` | `true` | 提供读取和写入运行中工作空间文件的工具。 |

### `worker` {#worker}

每个[工作节点](workers.md)的设置。工作节点页面上设置的自身覆盖会替换整个顶层字段。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `image_pull_policy` | `IfNotPresent` | 工作空间容器使用 `Always` 或 `IfNotPresent`。 |
| `image_pull_secrets` | `[]` | 工作空间命名空间中拉取机密的名称。 |
| `registry_mirrors` | `{}` | 镜像仓库主机到镜像前缀的映射。见[离线安装](air-gapped.md)。 |
| `cpu_overcommit` | `10` | 运行中工作空间的 CPU 限制总和可达集群 CPU 的多少倍。每个工作空间向调度器请求其限制除以此值后的 CPU。 |
| `memory_overcommit` | `4` | 内存的超额分配倍数。大于 1 时，工作空间可能因其他工作空间占用内存而被终止。 |
| `capacity` | 全为 `0` / `{}` | 逻辑容量上限（`cpu_m`、`memory_mb`、`storage_mb`、`accelerators`），不依赖集群上报的物理容量，适用于多个工作节点共享同一物理 Kubernetes 集群。`0`（或未列出的加速器类别）表示该维度不限额；将某加速器类别设为 `0` 表示禁止在该工作节点使用该类别。 |
| `stop_timeout_s` | `60` | 仅当终止中的 Pod 从未分配到节点时，Agent 才会在超时后强制删除它。`0` 禁用强制删除。已分配节点的 Pod 必须等 Kubernetes 完成终止才能替换或清理。节点失联时，手动删除 Pod 前须先隔离节点。 |
| `node_selector` | `{}` | 工作空间 Pod 的节点选择器。 |
| `accelerators` | 一个类别，`nvidia` | 模板可请求的设备类别：名称、标题、扩展资源、RuntimeClass、节点选择器和容忍度。见[模板](templates.md#device-classes-and-runtimes)。 |
| `runtimes` | `[]` | 模板可指定的 RuntimeClass。 |
| `volume_classes` | 一个类别，`standard` | 创建存储卷时可用的存储类别；第一个为默认类别。见[存储](storage.md)。 |
| `networks` | `[]` | 模板可将工作空间连接到的 Multus NetworkAttachmentDefinition。保留：尚未经过 Multus 测试。 |
| `sidecar.image` | 工作节点 Agent 的版本 | 每个工作空间旁 [sidecar](../architecture/worker.md#the-sidecar) 的镜像；留空时使用与该工作节点 Agent 版本一致的 sidecar（未知时回退到控制平面版本）。自定义 `sidecar.image` 或 `global.imageRegistry` 时，chart 会显式设置该项。工作空间会保留启动时使用的镜像。 |
| `sidecar.run_as_user` | `1000` | sidecar 运行时使用的用户：工作空间镜像的用户。 |
| `dns` | `kube-system`、`k8s-app: kube-dns` | 集群的 DNS 服务器：DNS Pod 的命名空间和标签，以及用于这些 Pod 之外服务器的 `cidrs`，例如位于 `169.254.20.10/32` 的节点本地缓存。网络受限的工作空间只能通过 53 端口访问这些服务器。 |
| `agent.auto_upgrade` | `false` | 在 chart 允许的情况下（`agent.selfUpgrade`），工作节点的 agent 会自动滚动升级到控制平面的发布版本；见[升级](workers.md#upgrades)。 |
| `agent.image` | `""` | agent 升级到的镜像；留空则使用其自身在控制平面发布版本中的镜像。 |
| `object_storage_endpoint` | `""` | 工作节点的工作空间未通过对象存储的 `endpoint` 访问它时，所使用的对象存储访问地址。见[对象存储](storage.md#object-storage)。 |

agent 会在几秒内收到更改后的设置。工作空间在下次启动时采用这些设置：绝不会因工作节点设置更改或 agent 发布新版本而重启正在运行的工作空间。存储卷在下次协调时采用这些设置。

### `object_storage` {#object_storage}

插件用于保存文件的 S3 兼容存储。见[对象存储](storage.md#object-storage)。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `endpoint` | `""` | 存储的 URL；留空则关闭。 |
| `region` | `us-east-1` | 请求签名所用的区域。 |
| `bucket` | `""` | 存储桶，必须已存在。 |
| `prefix` | `""` | 每个键的前缀，例如 `idekube/`。 |
| `access_key`、`secret_key` | `""` | 凭据；机密不会再次显示。 |
| `path_style` | `false` | 在路径而非主机名中指定存储桶。 |

### `audit` {#audit}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `retention_days` | `180` | 早于此时长的审计记录会被删除；如需保留，请先导出。见[可观测性](observability.md#audit-log)。 |

### `security` {#security}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `client_ip_source` | `x_forwarded_for` | 在可信代理之后读取客户端地址的来源：`x_forwarded_for`、`cf_connecting_ip`、`x_real_ip`、`true_client_ip` 或 `custom`。 |
| `client_ip_header` | `""` | `client_ip_source` 为 `custom` 时使用的自定义 HTTP 请求头名称，例如 `Fly-Client-IP`（`X-Forwarded-For` 会被拒绝）。 |
| `trusted_proxies` | `["127.0.0.0/8", "::1/128"]` | API 前端代理的网络（CIDR），用于采信客户端 IP 请求头和 `X-Forwarded-For`。在 Kubernetes Ingress 后，请明确设置为 Ingress 控制器/代理的 CIDR。 |
| `trusted_proxy_hops` | `1` | 从 `X-Forwarded-For` 解包的最大可信代理跳数（`0`–`10`）；`0` 表示跟随每个连续的可信代理。 |
| `address_requests_per_minute` | `3000` | 每个客户端地址的请求数；`0` 表示不限制。 |
| `credential_requests_per_minute` | `600` | 每个令牌的请求数；`0` 表示不限制。 |
| `account_failures`、`address_failures`、`failure_window_s` | `5`、`30`、`900` | 每个账户和每个地址允许的密码及验证码猜测次数。 |
| `captcha` | `provider: off` | 人机验证：`provider`（`off`、`turnstile`）、`mode`（`failures`、`always`），以及 `turnstile.site_key` 和 `turnstile.secret_key` 等提供方设置。 |

见[安全](security.md)。

### `logging` {#logging}

| 字段 | 默认值 | 含义 |
|---|---|---|
| `level` | `""` | 覆盖服务器启动时使用的日志级别。 |
| `access_log` | `errors` | `off`、`errors` 或 `all`。 |
| `slow_request_ms` | `2000` | 超过此时长的请求会记录为慢请求。 |

见[可观测性](observability.md#logs)。

### `archive` {#archive}

将闲置存储卷自动归档到[对象存储](storage.md#object-storage)。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `after_days` | `0` | 当没有任何运行中的工作空间挂载存储卷时，将其在未被挂载达到此天数后归档；`0` 表示禁用自动归档。 |

### `observability` {#observability}

资源指标历史和空间不足通知。见[可观测性](observability.md#resource-metrics)。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `prometheus_url` | 启用 `prometheus.enabled` 时为内置 Prometheus | **用量**页面查询历史图表所用的 Prometheus URL；留空则仅显示当前利用率。 |
| `volume_full_percent` | `90` | 存储卷用量达到此百分比时通知其创建者（或团队所有者）；`0` 表示禁用提醒。 |

### 其他分区 {#other-sections}

拥有独立页面的模块会在相应页面介绍其分区：`notification` 见[通知](notifications.md)，`backup` 见[备份](backups.md)，`network` 见[网络](network.md)，`cluster` 见[集群](../using/clusters.md)；插件的分区（如 `git` 和 `canvas`）见 [Git](../plugins/git.md) 和 [Canvas](../plugins/canvas.md)。

## 进程配置 {#process-configuration}

这些环境变量在启动时读取一次。chart 和 Docker Compose 文件会设置它们；它们主要用于开发。

| 变量 | 默认值 | 含义 |
|---|---|---|
| `IDEKUBE_DATABASE_URL` | `postgresql://idekube:idekube@127.0.0.1:5432/idekube` | PostgreSQL 主连接。 |
| `IDEKUBE_DATABASE_READ_URL` | 未设置 | 可选的 PostgreSQL 只读副本 URL；未设置时，读取使用 `IDEKUBE_DATABASE_URL`。 |
| `IDEKUBE_VALKEY_URL` | `valkey://127.0.0.1:6379/0` | Valkey 连接。 |
| `IDEKUBE_SECRET_KEY` | 不安全的开发密钥（发布版本会拒绝） | 为访问令牌和工作空间会话签名，并密封敏感数据库列（工作节点 mTLS CA 密钥、TOTP 种子、变量、集群 SSH 密钥、用户 webhook、Git 令牌、Canvas 密钥/令牌）。发布版本中必须至少为 32 字节；请在外部备份，并见[轮换密钥](security.md#rotating-the-secret-key)。 |
| `IDEKUBE_PREVIOUS_SECRET_KEYS` | 未设置 | 被当前密钥替换的旧密钥，最新者在前，以逗号分隔：在 `idekube reseal` 完成且旧令牌过期之前，旧密钥签名或密封的内容仍会被接受。 |
| `IDEKUBE_HOST`、`IDEKUBE_PORT` | `0.0.0.0`、`8080` | HTTP 监听地址。 |
| `IDEKUBE_TLS_CERT_FILE`、`IDEKUBE_TLS_KEY_FILE`、`IDEKUBE_TLS_PORT` | 未设置、未设置、`8443` | 同时设置两个 PEM 文件路径以额外启用 HTTPS 监听端口。Helm chart 默认挂载[内部证书](../getting-started/install.md#generated-secrets)。 |
| `IDEKUBE_LOG_LEVEL`、`IDEKUBE_LOG_JSON` | `INFO`、`false` | 日志。 |
| `IDEKUBE_SETTINGS_FILE` | 未设置 | 部署设置文件的路径。 |
| `IDEKUBE_BOOTSTRAP_ADMIN_USERNAME`、`IDEKUBE_BOOTSTRAP_ADMIN_PASSWORD` | `admin`、未设置 | 由 `idekube migrate` 创建的首位管理员。未提供密码时，会生成一个密码并仅记录一次。 |
| `IDEKUBE_BOOTSTRAP_WORKER_TOKEN` | 未设置 | 工作节点 `local` 的令牌，由 `idekube migrate` 设置。chart 将其设置为提供给本地工作节点 agent 的令牌。 |
| `IDEKUBE_REPLICA` | 主机名 | 此副本在 `GET /v1/system` 中报告的名称。 |
