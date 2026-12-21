---
title: 使用 Helm 安装
---

该 chart 以 OCI 制品的形式发布在 `oci://ghcr.io/idekube-project/charts/idekube-platform`。镜像为 `ghcr.io/idekube-project/idekube-platform-apiserver`、`-agent`、`-sidecar` 和 `-frontend`（另有用于工作节点网关的 `docker.io/envoyproxy/envoy:distroless-v1.40.2`）。chart 的 `appVersion` 会选择匹配的镜像标签。

该 chart 安装控制平面，并在同一集群中安装一个名为 `local` 的[工作节点](../administration/workers.md)，工作空间在其中运行。其他集群中的工作节点稍后通过 `idekube-worker` chart 添加。

## 要求 {#requirements}

- **Kubernetes `>= 1.29` 和 Helm `>= 3.8`**（工作空间运行原生 sidecar 容器；chart 发布到 OCI 镜像仓库）。
- **能够执行 Kubernetes `NetworkPolicy` 的 CNI**，例如 Calico、Cilium 或 Antrea。
- **一个 ingress 控制器**，用于平台主机以及默认情况下的工作空间通配符域名，并将工作空间流量路由到本地工作节点的网关。任何能够传递 WebSocket 并转发 `X-Forwarded-For` 的控制器都可以；chart 的默认值假定使用 ingress-nginx（`ingress.className`、`worker.gateway.ingress.className`）。
  - 在平台主机（用于 `/v1/workers/connect` Agent 链路）和工作空间域名（用于编辑器、终端和 SSH 隧道）上，**两者**都要配置 **`>= 3600s`** 的 WebSocket 空闲超时。
  - 将工作空间 ingress 的请求体大小限制设为**无限制（`0`）**（用于工作空间文件上传），平台 ingress 至少设为 **`16m`**（否则上传会因 `413` 失败）。
  - 将 `ingress.trustedProxies`（连接到 `security.trusted_proxies`）设为 ingress 控制器的 Pod 或代理 CIDR，使速率限制和审计日志记录真实的客户端 IP（API 默认只信任环回地址，并通过 `security.trusted_proxy_hops` 解包 `1` 跳）。位于 Cloudflare 等外部负载均衡器或 CDN 后面时，还要为 API 配置 `ingress.trustedProxyHops` / `security.client_ip_source`，为工作空间网关配置 `worker.gateway.trustedHops`；参见[安全](../administration/security.md#the-clients-address)。
- **两条指向 ingress 控制器的 DNS 记录：**
  - 平台主机，例如 `idekube.example.org`；
  - 工作空间域名的通配符记录，例如 `*.ws.example.org`。每个工作空间都在 `<id>.ws.example.org` 上提供服务。
- **TLS secret（生产环境推荐）：** 一个用于平台主机的 TLS secret 和一个用于工作空间域名的通配符 TLS secret，两者都位于发布命名空间。请单独提供对外证书，内部 API 证书由 chart 另行配置。
  - Let's Encrypt 通配符证书需要 DNS-01 挑战。
  - `*.example.org` 的通配符证书只匹配一个子域名层级，**不**涵盖 `*.ws.example.org`；请签发涵盖 `*.ws.example.org` 的证书（或将工作空间放在根域下一级）。
  - 平台通过 HTTPS 提供服务时，工作空间也必须始终通过 HTTPS 提供服务：浏览器的混合内容规则会阻止纯 HTTP 工作空间，导致平台 UI 中的文件浏览和任务日志无法使用。
- **一个 StorageClass**，用于 PostgreSQL、Valkey 和工作空间存储卷（除非另行选择，否则使用集群默认 StorageClass）：
  - 必须支持**动态供给**和 **`allowVolumeExpansion: true`**（默认的 `standard` 存储卷类别具有 `expandable: true`）。
  - 共享存储卷和多节点集群需要支持 **`ReadWriteMany`** 的 StorageClass。
  - 检查 StorageClass 的 `reclaimPolicy`（`Delete` 或 `Retain`），避免删除存储卷声明或卸载测试发布时造成意外的数据丢失。
- **基准容量与超售：** 在用户工作空间之外，至少为控制平面和本地工作节点预留 2 vCPU 和 4 GiB RAM。默认情况下，`worker.memory_overcommit` 为 `4`（工作空间 Pod 的内存请求为其限制的四分之一），这会提高密度，但也可能因内存争用导致工作空间被 OOM 终止；在无法接受 OOM 终止的环境中，将其调低至接近 `1`。
- **集群级 RBAC：** 安装 chart 会创建工作空间 `Namespace`（`<release>-workspaces`，带有注解 `helm.sh/resource-policy: keep`）和供工作节点 Agent 使用的 `ClusterRole`，授予对 `nodes`、`storageclasses` 和 `runtimeclasses` 的只读权限（用于资源清单）；当 `worker.agent.usage: true` 时，还会授予最小权限的 `nodes/stats` 和 `nodes/metrics`（而不是 `nodes/proxy`）。`agent.selfUpgrade` 只对独立远程工作节点授予其自身命名空间内的 `deployments` 更新权限，绝不授予内置本地工作节点。API 服务器本身不持有任何 Kubernetes API 权限（`automountServiceAccountToken: false`）。

:::caution CNI 对 NetworkPolicy 的执行
在不执行 `NetworkPolicy` 的 CNI（例如 Flannel 或默认 `kind`）上，`networkPolicy.enabled: true` 和工作空间网络隔离会静默失效，导致 PostgreSQL、Valkey、API 服务器（包括可信代理的 `X-Forwarded-For` 处理）、sidecar 端口和跨租户工作空间流量暴露。安装后检查**工作节点**或**网络**页面，确认网络策略得到执行；参见[网络](../administration/network.md#enforcement)。
:::

:::caution Ingress 命名空间
将 `networkPolicy.ingressNamespace` 设置为控制器所在的命名空间，例如 `ingress-nginx`。默认值为空，允许工作空间命名空间之外的其他命名空间访问。如果使用的控制器并非 ingress-nginx，请显式设置 `ingress.className`。
:::

:::caution 内置 PostgreSQL 和 Valkey 不是高可用部署
内置 PostgreSQL 和 Valkey 是单副本实例，适用于评估和小型部署。生产环境需要高可用时，请禁用它们并连接外部托管或复制服务；参见[高可用](../administration/high-availability.md)。
:::

本地工作节点通过 HTTPS 连接 `<release>-apiserver-tls.<namespace>.svc.cluster.local:8443`。如果设置了额外的网络策略，请允许此流量。对于远程工作节点，请启用对外 TLS，并保护 Ingress 控制器到上游的连接。使用默认类或 `nginx` 时，chart 假定控制器是 ingress-nginx。独立的 Ingress 对 `/v1/workers/connect` 路径进行精确匹配，以 HTTPS 转发并验证上游主机名和证书。网页和其他 API 路径保留原来的路由。

如果使用其他控制器，请设置类名，并为工作节点路径配置同样经过验证的 HTTPS 上游。控制器支持时可设置 `ingress.workerTLS.enabled=true` 并指定控制器的 `ingress.workerTLS.annotations`，也可自行配置此精确路由。禁用此路由后，通用的 `/v1` Ingress 会以 HTTP 转发。

## 安装 {#install}

创建一个 values 文件：

```yaml title="values.yaml"
ingress:
  host: idekube.example.org
  tls:
    enabled: true
    secretName: idekube-tls

worker:
  workspaces:
    domain: ws.example.org
    tlsSecret: idekube-ws-tls
```

安装已发布的版本（chart 版本没有 `v` 前缀）：

```shell
helm install idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> \
  --namespace idekube --create-namespace \
  --values values.yaml
```

每个 API 服务器 Pod 在提供服务之前都会在 init 容器中运行 `idekube migrate`：这会应用数据库迁移并创建第一个管理员。然后继续[首次登录](first-sign-in.md)。

## 主要配置值 {#main-values}

| 配置值 | 默认值 | 含义 |
|---|---|---|
| `ingress.enabled` | `true` | 为平台主机创建 Ingress。 |
| `ingress.className` | `""` | 平台 Ingress 的 Ingress 类。工作空间使用 `worker.gateway.ingress.className`。 |
| `ingress.host` | `idekube.example.org` | 用户访问平台的地址。 |
| `ingress.trustedProxies`、`.trustedProxyHops` | `[]`、`""`（后端默认 `1`） | API 前面代理的 CIDR（`security.trusted_proxies`）和最大 `X-Forwarded-For` 跳数（`security.trusted_proxy_hops`）；参见[安全](../administration/security.md#the-clients-address)。 |
| `ingress.annotations` | `{}` | 平台 Ingress 上的注解。 |
| `ingress.tls.enabled`、`ingress.tls.secretName` | `false`、`""` | 使用此 secret 通过 HTTPS 提供平台服务。 |
| `global.controlPlaneTLS.enabled` | `true` | 在内部提供 HTTPS。只有在开发环境中才可设为 `false`，允许内置 Agent 以明文发送凭据。 |
| `global.controlPlaneTLS.existingSecret`、`.existingCASecret` | `""`、`""` | 可使用已有 Secret 分别提供 API 服务器证书和密钥及 CA 证书包。两个名称须同时设置。 |
| `ingress.workerTLS.enabled`、`.annotations` | 自动、`{}` | 工作节点连接通过 HTTPS 到达上游。启用内部 TLS 且类名为空或 `nginx` 时自动启用。 |
| `worker.enabled` | `true` | 在此集群中安装工作节点 `local`。不安装它时，必须先登记一个工作节点，用户才能创建工作空间。 |
| `worker.workspaces.namespace` | `""` | 工作空间运行的命名空间。为空时为 `<release>-workspaces`，Agent 不在其中，其权限永远不会及于平台自身的对象；除非该命名空间就是发布命名空间，否则 chart 会创建它。 |
| `worker.workspaces.domain` | `""` | 工作空间域名。为空时，工作空间仍会运行，但无法访问。 |
| `worker.workspaces.scheme` | `https` | 工作空间 URL 的协议。 |
| `worker.workspaces.tlsSecret` | `""` | 发布命名空间中包含 `*.<domain>` 证书的 secret。为空时，工作空间通过纯 HTTP 提供服务。 |
| `worker.gateway.ingress.enabled`、`.className` | `true`、`nginx` | 通过此 Ingress 类将工作空间域名路由到网关。 |
| `frontend.connectSources` | `[]` | 其他工作节点的工作空间域名，例如 `https://*.ws.gpu.example.org`，平台页面会连接这些域名以使用文件和任务功能。本地工作节点的域名已包含在内。 |
| `worker.agent.replicas` | `2` | 本地工作节点的 Agent 数量；参见[工作节点](../administration/workers.md#agents)。 |
| `admin.username`、`admin.password` | `admin`、`""` | 第一个管理员。密码为空时会自动生成。 |
| `secretKey` | `""` | 用于签名令牌和密封所存 secret 的密钥（`>= 32` 字节）。为空时自动生成；可使用 `openssl rand -base64 36` 生成。 |
| `previousSecretKeys` | `[]` | 被 `secretKey` 替换的密钥，最新的在前；参见[安全](../administration/security.md#rotating-the-secret-key)。 |
| `settings` | `{}` | 部署级[运行时设置](../administration/settings.md)。 |
| `apiserver.replicas` | `1` | 参见[高可用](../administration/high-availability.md)。 |
| `apiserver.logLevel` | `INFO` | API 服务器的日志级别。 |
| `postgresql.enabled`、`externalDatabase.url` | `true`、`""` | 使用内置 PostgreSQL 或外部 PostgreSQL。 |
| `valkey.enabled`、`externalValkey.url` | `true`、`""` | 使用内置 Valkey 或外部 Valkey。 |
| `prometheus.enabled`、`filebeat.enabled` | `false` | 参见[可观测性](../administration/observability.md)。 |
| `networkPolicy.enabled`、`.ingressNamespace`、`.apiserverFrom` | `true`、`""`、`[]` | 只允许 ingress 控制器和平台自身 Pod 访问 API 服务器、PostgreSQL 和 Valkey 的网络策略；参见[安全](../administration/security.md#the-clients-address)。设置为你的 ingress 控制器所在命名空间。 |
| `global.imageRegistry`、`global.imagePullSecrets` | `""`、`[]` | 参见[离线安装](../administration/air-gapped.md)。 |

仓库中的 `deploy/helm/idekube-platform/values.yaml` 列出了所有配置值。

chart 会将 `ingress.host` 和 `ingress.tls.enabled` 转换为运行时设置 `platform.external_url`。工作空间域名和协议由本地工作节点的 Agent 上报。

## 生成的 secret {#generated-secrets}

Helm 创建私有 CA 和配套的 API 证书，有效期为 3,650 天。升级时 Helm 会复用两个 Secret。`<release>-apiserver-tls` 包含仅供 API 服务器使用的 `tls.crt` 和 `tls.key`。`<release>-apiserver-tls-ca` 仅包含供 Agent 和 Ingress 控制器使用的 `ca.crt`。CA 签名私钥会被丢弃。使用 GitOps 时，请配置两个已有 Secret，并为上述内部服务主机名签发证书。请监控过期时间并提前轮换证书。更换 CA 时，先部署同时包含新旧 CA 的证书包并重启 Agent。然后更新服务端证书并重启 API Pod。待所有 API Pod 均使用新证书后，从证书包中移除旧 CA 并重启 Agent。

发布 secret（以发布名称命名，上文为 `idekube`）保存 `secret-key`、`admin-password`、`postgres-password`、`valkey-password`、`worker-token`（本地工作节点的）、`database-url` 和 `valkey-url`。每次升级都会从现有 secret 读回生成的值，因此它们保持稳定。

:::danger 从部署第一天起在集群外备份 `secretKey`
使用 `openssl rand -base64 36` 自行生成 `secretKey`，或在安装后立即从发布 secret 中读取生成的 `secret-key`，并将副本存入外部保险库或密码管理器。数据库[备份](../administration/backups.md)中**不**包含 `secretKey`；丢失它会使已密封的工作节点 mTLS CA、两步验证种子、环境变量、集群 SSH 密钥、用户 Webhook 以及 Git/Canvas 令牌无法恢复。
:::

:::caution GitOps 和 `helm template`
读回 secret 依赖 Helm 的 `lookup`，而在无法访问集群的情况下渲染模板时（`helm template`、Argo CD、Flux），它不会返回任何内容。此时，要么通过 `global.existingSecret` 引用预先创建的 Secret，要么显式设置 `secretKey`、`admin.password`、`postgresql.password`、`valkey.password` 和 `worker.token`（或者使用 `externalDatabase.url`、`externalValkey.url` 和 `worker.enabled=false`，并让独立的 `idekube-worker` 发布引用 `existingSecret`），否则每次同步都会重新生成凭据，导致 Valkey 身份验证和本地工作节点链路失效。
:::

仅更改 `secretKey` 会使所有访问令牌和工作空间会话失效，并使其密封的内容无法读取；应改用 `previousSecretKeys` 和 `idekube reseal` 来[轮换](../administration/security.md#rotating-the-secret-key)。

## 升级 {#upgrade}

```shell
helm upgrade idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> --namespace idekube --values values.yaml
```

从仅支持 HTTP 的版本升级时，旧版 Agent 仍可使用端口 8080 上的 API 服务。HTTPS 服务只选择新版 API 副本。为避免远程 Agent 短暂中断，可在首次升级时设置 `ingress.workerTLS.enabled=false`，待 TLS 服务就绪后再启用经过验证的 Ingress 路由。

新 Pod 启动时会自动运行迁移。并发副本会在数据库中串行执行迁移。
