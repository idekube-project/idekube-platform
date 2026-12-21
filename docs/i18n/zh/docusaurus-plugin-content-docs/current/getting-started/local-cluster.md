---
title: 本地集群
---

`make minikube.up` 构建全部四个镜像（`apiserver`、`agent`、`sidecar` 和 `frontend`），将它们加载到一个 minikube 节点中并安装 chart。这是查看整个系统运行的最快方式。

## 前置条件 {#prerequisites}

需要带 Buildx 的 Docker、`minikube`、`helm`、`kubectl` 和 `make`。运行端到端测试套件（`make e2e`）还需要 Go `1.26`（用于构建 `idkctl`）、Node.js `22`、`pnpm` 和 Playwright 的 Chromium 浏览器（`pnpm --dir e2e exec playwright install chromium`）。

## 启动 {#bring-it-up}

```shell
make minikube.up
```

该目标会：

1. 在 `192.168.58.0/24` 上创建 Docker 网络 `idekube`（参见[从其他机器访问](#reach-it-from-other-machines)），并在该网络上启动名为 `idekube` 的 minikube 配置，启用 `ingress` 附加组件并使用 Calico 作为网络，以执行工作空间的[网络](../administration/network.md)策略；已经存在的则不会重复创建；
2. 使用新的 `dev-<timestamp>` 标签构建 `apiserver`、`agent`、`sidecar` 和 `frontend` 镜像，将它们加载到节点中，并在发布完成滚动更新后删除较早的构建；
3. 使用 `deploy/helm/idekube-platform/values-minikube.yaml` 在命名空间 `idekube` 中安装或升级发布 `idekube`（两个 API 服务器副本、调试日志、内置 Prometheus），工作节点 `local` 及其 Agent 位于同一命名空间；
4. 将 `ingress.host` 设置为 `idekube.<minikube ip>.nip.io`，将 `worker.workspaces.domain` 设置为 `ws.<minikube ip>.nip.io`，除非 `.env.local` 指定了你自己的名称（见下文）；
5. 配置了 `DEV_WS_DOMAIN` 和 `DEV_TLS_SECRET` 时（且命名空间中存在该 TLS secret），运行 `make minikube.zitadel`，从而部署并初始化 Zitadel，在 `auth.providers` 中注册，供你在登录页面上测试；
6. 打印 URL 和管理员凭据。

`nip.io` 名称解析到 minikube 节点 IP，因此你的机器必须能够访问该 IP。

可以使用 `PROFILE` 和 `NAMESPACE` 更改配置和命名空间，例如 `make minikube.up PROFILE=dev`。

要在自己的域名上提供服务，请在仓库根目录将 `.env.local.example` 复制为 `.env.local`，并填写你的名称。Git 会忽略 `.env.local`；没有该文件时，`make minikube.up` 会说明这一点并使用 `nip.io` 名称。

```shell title=".env.local"
DEV_HOST=idekube.example.org
DEV_WS_DOMAIN=ws.example.org
DEV_TLS_SECRET=idekube-tls   # optional, see "Serve it over HTTPS"
DEV_ZONE=example.org         # the Cloudflare zone the certificate is issued in
```

这些名称必须解析到 minikube 节点 IP，默认为 `192.168.58.2`。

## 从其他机器访问 {#reach-it-from-other-machines}

Docker 的默认桥接模式会丢弃路由到未发布容器端口的流量，因此即使有到节点的路由，其他机器也无法访问节点的 80 和 443 端口。因此，`make minikube.up` 让节点在自己的网络上以网关模式 `nat-unprotected` 运行，允许路由流量通过；`.env.local` 中的 `DEV_SUBNET` 可更改其子网。

之后的访问由能够路由到该子网的设施控制。使用 NetBird 时，在运行 minikube 的机器上将 `192.168.58.0/24` 添加为一个网络，并在策略中授予访问权限；该策略允许的每个对等方都能访问节点的所有端口。将 DNS 名称以仅 DNS 记录的形式指向 `192.168.58.2`。

此前创建的集群，或直接通过 `minikube start` 创建的集群，位于会丢弃路由流量的网络上，也不会执行网络策略；`make minikube.up` 会拒绝使用前者，并对后者发出警告。使用 `make minikube.delete` 重新创建，该命令会删除节点及其网络，然后运行 `make minikube.up`。

## 第二个工作节点 {#a-second-worker}

`make minikube.worker` 在一个独立集群中运行第二个工作节点：minikube 配置 `idekube-plain` 与第一个节点并排在同一 Docker 网络上。它会创建集群，将工作节点 `plain` 登记到平台并设为已封锁，因此只有明确指定它的资源才会调度到那里；再使用平台运行的发布版本，通过 `idekube-worker` chart 安装其 Agent。其网络是 minikube 的默认网络，不执行网络策略，因此也能展示平台对此类工作节点的说明。此后，`make minikube.up` 会为它提供每个新构建，`make minikube.delete` 也会将它删除。一台机器上的两个集群需要 `fs.inotify.max_user_instances` 达到 512 或更高；低于该值时，脚本会给出说明。

## 插件连接的服务 {#what-plugins-talk-to}

有些插件会访问平台之外的服务。`make minikube.services` 在 `idekube-dev` 命名空间中运行用于开发的替代服务，minikube values 会将插件设置指向这些服务：

| 服务 | 替代对象 | 访问方式 |
|---|---|---|
| Mailpit | [通知](../administration/notifications.md)的邮件服务器。它保留每封邮件，不会继续发送任何邮件。 | 运行 `kubectl -n idekube-dev port-forward svc/mailpit 8025`，然后访问 http://127.0.0.1:8025 |
| Gitea | [Git](../plugins/git.md)插件的 Git 托管服务，地址为 `http://gitea.<node IP>.nip.io`。使用 `kubectl -n idekube-dev exec deploy/gitea -- gitea admin user create --admin ...` 创建第一个用户，然后创建一个 OAuth2 应用，将其列为 `gitea` 提供方。其数据会随 Pod 一并丢失。 | http://gitea.192.168.58.2.nip.io |
| Forgejo | Gitea 的分支 Forgejo，地址为 `http://forgejo.<node IP>.nip.io`，[Git](../plugins/git.md)插件会将其视为 `gitea` 托管服务。设置方式与 Gitea 相同，但使用 `forgejo admin user create`。其数据会随 Pod 一并丢失。 | http://forgejo.192.168.58.2.nip.io |
| SeaweedFS | 平台的[对象存储](../administration/storage.md#object-storage)，带有一个存储桶 `idekube`。其数据会随 Pod 一并丢失。 | `kubectl -n idekube-dev port-forward svc/seaweedfs 8333` |
| Canvas | [Canvas](../plugins/canvas.md)插件的 LMS，地址为 `https://canvas.<DEV_WS_DOMAIN>`，使用工作空间的通配符名称和证书。`make minikube.canvas` 会运行它；它不属于 `minikube.services`，因为需要 3 GiB 内存和十分钟才能启动。随后，它会创建[测试账号](#test-accounts)中的人员和课程，以及用于其文件的开发者密钥（`scripts/cluster/canvas.sh seed`），并将课程和密钥的 ID 保存在未提交的 `e2e/canvas.json` 中。其数据会随 Pod 一并丢失。 | 以某个[测试账号](#test-accounts)访问 `https://canvas.<DEV_WS_DOMAIN>` |
| Zitadel | 用于[单点登录](../administration/single-sign-on.md)的 OpenID Connect 身份提供方，地址为 `https://zitadel.<DEV_WS_DOMAIN>`，使用工作空间的通配符名称和证书。`make minikube.zitadel`（设置了 `DEV_WS_DOMAIN` 和 `DEV_TLS_SECRET` 时也会由 `make minikube.up` 自动调用）会运行它和一个临时 PostgreSQL sidecar，初始化 IDEKube 项目、OIDC 应用和测试用户（`scripts/cluster/zitadel.sh seed`）并写入 `e2e/zitadel.json`（未跟踪），再在 `auth.providers` 中注册 `zitadel`（`scripts/cluster/zitadel.sh register`），使 Zitadel SSO 立即出现在登录页面上。其数据会随 Pod 一并丢失。 | `https://zitadel.<DEV_WS_DOMAIN>` |

## 测试账号 {#test-accounts}

`e2e/accounts.yaml` 列出了可用于试用安装的账号及其密码，这些账号仅供开发使用：

- 平台上有两名管理员（`ada-admin` 是 `super_admin`，另一名为 `brook-admin`）、一名运维、一名模板审核员、一名审计员，以及分属两个共享团队的四名人员；
- Canvas 上有两名账号管理员、三名教师和五名学生，分布在三门课程中，其中有些人教授或修读不止一门课程。

`make minikube.accounts` 会让平台持有这些账号，每次 `make e2e` 也会这样做；`make minikube.canvas` 则对 Canvas 执行相同操作。两者都会添加缺失的账号、纠正不一致之处，只在密码无法登录时更正密码，并不改动文件中未列出的内容。首次运行时，它们以初始管理员身份创建账号；初始管理员启用第二验证因素后，改为将管理员的 API 令牌赋给 `ADMIN_TOKEN`。Canvas 中的人员首次启动活动时才会获得其平台账号。

## 端到端检查 {#check-it-end-to-end}

```shell
make e2e                          # standard tier (needs only make minikube.up)
make e2e GROUP=network            # standard tests for one subsystem
make e2e GROUP=auth TIER=extended # standard + extended for one subsystem
make e2e TIER=extended            # full suite including extra-infrastructure specs
```

`e2e/` 中的测试套件像用户一样操作安装实例：通过 Playwright 在 Chrome 中操作，先构建 `idkctl` 再通过它使用 SSH，并使用 `kubectl` 查看集群中产生的对象：账号和第二验证因素、模板及其审核、网关后的工作空间、其 sidecar、文件和任务、存储卷、Calico 网络策略、多节点集群、用量报告、平台的防御机制以及可选插件。无论是否通过，每个测试文件都会清理自己创建的用户、模板、工作空间、设置和插件开关。

扩展套件中的 Canvas 测试需要专用的临时 LMS。运行测试时保持 `CANVAS_NAMESPACE` 的值不变。测试只会移除自己创建的平台注册，结束后可删除临时命名空间和本地密钥文件。

```shell
export CANVAS_NAMESPACE=idekube-canvas-test-$(date +%s)
make minikube.canvas
make e2e TIER=extended
kubectl --context idekube delete namespace "$CANVAS_NAMESPACE"
unlink "tmp/$CANVAS_NAMESPACE.json"
unset CANVAS_NAMESPACE
```

每个测试都声明一个来自 `scripts/test/groups.json` 的子系统标签（`@core`、`@auth`、`@teams`、`@templates`、`@workspaces`、`@network`、`@cluster`、`@workers`、`@ops`、`@plugins`）。`standard` 层级只运行自包含的测试，这些测试除了 `make minikube.up` 之外别无要求。较慢的测试文件和需要额外基础设施的测试文件还会同时带有 `@extended` 及其要求标签：`@services`（`make minikube.services`）、`@multi-worker`（`make minikube.worker`）、`@canvas`（`make minikube.canvas`）、`@zitadel`（`make minikube.zitadel`）、`@chaos`（通过 minikube 终止 Pod 和容器）和 `@internet`（访问 Cloudflare Turnstile）。`SPECS=specs/gateway.spec.ts make e2e` 可缩小到特定文件；`TIER=extended-only` 只运行扩展测试文件。最近一次运行的报告位于 `e2e/report`。

它充当[测试账号](#test-accounts)中的第一个 `super_admin`，初始管理员则留给人员使用。它通过 `kubectl` 查找安装实例：从 ingress 获取地址，从发布 secret 获取初始管理员密码，以便首次创建测试账号。要针对另一个安装实例运行：

```shell
KUBE_CONTEXT=prod KUBE_NAMESPACE=idekube BASE_URL=https://idekube.example.org ADMIN_PASSWORD=... make e2e
```

## 通过 HTTPS 提供服务 {#serve-it-over-https}

`scripts/cluster/cloudflare-certs.sh` 为域名由 Cloudflare 管理的安装实例签发 Let's Encrypt 证书。它通过 DNS-01 挑战证明域名所有权，因此集群无需入站连接，可以位于私有网络中，例如 VPN 后面。

```shell
CLOUDFLARE_API_TOKEN=... ZONE=example.org scripts/cluster/cloudflare-certs.sh up
```

该令牌需要此区域的 Zone / Zone / Read 和 Zone / DNS / Edit 权限。脚本会：

1. 将 cert-manager 安装到命名空间 `cert-manager`；
2. 创建 ClusterIssuer `letsencrypt-cloudflare`，通过 Cloudflare API 完成挑战；
3. 为 `idekube.example.org` 和 `*.example.org` 申请一张证书，存入发布命名空间的 secret `idekube-tls`，并等待证书签发；
4. 打印让发布使用该证书的 chart values。

脚本不会改动 DNS 或发布。自行将名称指向集群，然后使用打印的 values 升级发布：`ingress.host`、`ingress.tls.enabled`、`ingress.tls.secretName`、`worker.workspaces.domain` 和 `worker.workspaces.tlsSecret`。对于 minikube，改为将名称、secret 和区域写入 `.env.local`，并在 `make minikube.up` 之前或之后运行一次 `CLOUDFLARE_API_TOKEN=... make minikube.certs`。cert-manager 会在证书到期前续期。

默认情况下，工作空间域名位于区域下一级；`WS_DOMAIN=ws.example.org` 会将其再下移一级。`HOST` 和 `WS_DOMAIN` 更改名称，`SECRET` 更改 secret，`EMAIL` 设置 ACME 账号的联系方式，`CONTEXT` 和 `NAMESPACE` 选择安装实例。实验时使用 `STAGING=1`：Let's Encrypt 每周允许签发五张相同证书。证书必须位于发布命名空间，即网关 ingress 所在的位置。

`scripts/cluster/cloudflare-certs.sh down` 删除证书、签发器和 cert-manager。

## 清理 {#tear-it-down}

```shell
make minikube.down
```

这会卸载发布并删除命名空间，包括其中的工作空间。minikube 配置本身会继续运行；`make minikube.delete` 会将配置连同其网络一起删除。重新创建的集群需要再次运行 `make minikube.certs`。
