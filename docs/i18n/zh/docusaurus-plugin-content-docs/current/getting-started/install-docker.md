---
title: 使用 Docker Compose 安装
---

控制平面可以用 Docker Compose 运行在一台主机上：API 服务器、Web UI、PostgreSQL、Valkey，以及前面的 Caddy，由它使用 Let's Encrypt 的证书通过 HTTPS 提供这些服务。工作空间仍然运行在[工作节点](../administration/workers.md)上，也就是由 Agent 主动连接控制平面的 Kubernetes 集群；主机不需要到它们的路由。

```mermaid
flowchart LR
  people[浏览器] -->|443| caddy
  agents[工作节点 Agent] -->|443, WebSocket| caddy
  subgraph host[主机]
    caddy[caddy] -->|/v1| apiserver[apiserver]
    caddy -->|/| frontend[frontend]
    apiserver --> postgres[(postgres)]
    apiserver --> valkey[(valkey)]
  end
```

与 [Helm chart](install.md) 相比，这种方式放弃了以下几点：

- **只有一台主机。** API 服务器、PostgreSQL 和 Valkey 各只有一个，数据在主机的磁盘上。需要[高可用](../administration/high-availability.md)时，请安装 chart。
- **没有自带的工作节点。** 与 chart 一样，数据库一开始就有一个名为 `local` 的工作节点，但不会有任何 Agent 连接它。请登记每个工作节点并在其集群中安装，然后移除 `local`（见[添加工作节点](#add-a-worker)）。

PostgreSQL 和 Valkey 位于一个没有外出路由、也不发布任何端口的 Docker 网络上；只有 Caddy 的 80 和 443 端口对外发布。

## 要求 {#requirements}

- **Linux 上的 Docker Engine，以及 Docker Compose v2.24 或更高版本**；参见[安装 Docker Engine](https://docs.docker.com/engine/install/)。
- **至少 2 vCPU、4 GB 内存和 20 GB 磁盘。**
- **对互联网开放 80 和 443 端口**：TCP，以及用于 HTTP/3 的 UDP 443。Caddy 在这两个端口上应答 Let's Encrypt 的挑战，并把 HTTP 重定向到 HTTPS。
- **一条平台主机的 DNS 记录**，例如 `idekube.example.org`，指向这台主机。请直接指向主机，不要经过 CDN 代理：这样 API 只从 Caddy 读取客户端地址（参见[安全](../administration/security.md#the-clients-address)）。

## 获取文件 {#get-the-files}

以 root 身份（`sudo -i`）运行本页的命令：它们会写入 `/opt` 并操作 Docker。

把要安装的发布版本的 `compose.yaml` 和 `.env.example` 下载到一个单独的目录，并从示例生成 `.env`：

```shell
version=v0.1.0
mkdir -p /opt/idekube && cd /opt/idekube
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/compose.yaml
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/.env.example
cp .env.example .env && chmod 600 .env
```

Compose 项目名为 `idekube`：它的容器、网络和存储卷都以此为前缀。

## 配置 {#configure}

填写 `.env`；它保存着各项密钥，`docker compose` 会从 `compose.yaml` 所在目录读取它。可选变量默认被注释掉：去掉 `#` 即可设置。

| 变量 | 含义 |
|---|---|
| `IDEKUBE_DOMAIN` | 平台主机，例如 `idekube.example.org`。`platform.external_url` 为 `https://` 加上它。 |
| `IDEKUBE_VERSION` | 发布版本，带 `v`：`v0.1.0`。 |
| `IDEKUBE_SECRET_KEY` | 用于签署令牌和加密保存的机密；至少 32 字节。用 `openssl rand -base64 36` 生成。 |
| `POSTGRES_PASSWORD`、`VALKEY_PASSWORD` | 分别用 `openssl rand -hex 32` 生成。它们会写进连接 URL，因此只能使用 URL 中可以原样出现的字符。 |
| `IDEKUBE_ADMIN_USERNAME`、`IDEKUBE_ADMIN_PASSWORD` | 第一个管理员，默认为 `admin`。密码为 8 到 256 个字符；不设置时，`migrate` 会生成一个并写入日志（参见[首次登录](first-sign-in.md)）。 |
| `IDEKUBE_CONNECT_SRC` | 各工作节点的工作空间主机，以空格分隔，例如 `https://*.ws.example.org`。平台页面会从这些主机读取工作空间的文件和任务。登记工作节点之前留空。 |
| `IDEKUBE_REGISTRY` | 平台镜像所在的镜像仓库，默认为 `ghcr.io/idekube-project`；参见[离线安装](../administration/air-gapped.md)。 |
| `IDEKUBE_LOG_LEVEL` | 默认为 `INFO`。 |
| `IDEKUBE_PREVIOUS_SECRET_KEYS` | 被 `IDEKUBE_SECRET_KEY` 替换的密钥，在[轮换](../administration/security.md#rotating-the-secret-key)期间使用。 |
| `IDEKUBE_EDGE_SUBNET` | Caddy 与 API 服务器之间 Docker 网络的子网，默认为 `192.168.255.0/24`。如果与主机已有的网络重叠，请修改。 |

:::danger 在主机之外备份 `IDEKUBE_SECRET_KEY`
它不在数据库[备份](../administration/backups.md)中。没有它，加密保存的工作节点 mTLS CA、两步验证种子、环境变量、集群 SSH 密钥、用户 Webhook 以及 Git 和 Canvas 令牌都无法打开。
:::

`compose.yaml` 根据 `.env` 写出[部署设置文件](../administration/settings.md#three-layers)：其中有 `platform.external_url`，以及设为 `IDEKUBE_EDGE_SUBNET` 的 `security.trusted_proxies` 和 `security.trusted_proxy_hops: 1`，使 API 只相信 Caddy 告诉它的客户端地址。其他设置请在**系统设置**页面修改。

## 启动 {#start}

```shell
docker compose up -d
```

PostgreSQL 和 Valkey 先启动。然后 `migrate` 执行数据库迁移、创建第一个管理员并退出；每次 `docker compose up` 都会再运行它。它成功退出后，API 服务器才会启动。

Caddy 启动后几秒内就会获得证书；在此之前，HTTPS 请求会因 TLS 告警而失败。`docker compose logs caddy | grep 'certificate obtained'` 可以看到它何时拿到证书。如果一直拿不到，请检查 DNS 记录是否指向这台主机，以及 80 和 443 端口是否开放。

检查一切是否正常运行：

```shell
docker compose ps -a
docker compose exec caddy wget -qO- http://apiserver:9090/healthz/readiness
curl -fsS https://idekube.example.org/v1/meta
```

`migrate` 显示为以代码 `0` 退出，其他服务显示为运行中；就绪检查返回 `{"status":"ok"}`，`/v1/meta` 返回版本。`docker compose logs <service>` 显示某个服务的日志：API 服务器输出 JSON 日志。每个容器保留 5 个 10 MB 的日志文件。

接下来请继续[首次登录](first-sign-in.md)。

## 添加工作节点 {#add-a-worker}

1. 按照[工作节点](../administration/workers.md#enroll-a-worker)中的说明登记工作节点，并在其集群中安装 Agent，其中 `controlPlane.url=https://idekube.example.org`，即你的 `IDEKUBE_DOMAIN`。几秒内，该工作节点就会在**工作节点**页面上显示为在线。
2. 把它的工作空间域名添加到 `.env` 的 `IDEKUBE_CONNECT_SRC` 中，例如 `https://*.ws.example.org`，然后应用：

   ```shell
   docker compose up -d
   ```

3. 移除一直离线的工作节点 `local`：在它的页面上点击**移除工作节点**。在此之前，用户创建工作空间时会在可选的工作节点中看到它。

## 升级 {#upgrade}

先阅读[发布说明](https://github.com/idekube-project/idekube-platform/releases)。然后在 `compose.yaml` 所在目录中，下载新版本的 `compose.yaml` 和 `.env.example`，并把 `.env` 中的 `IDEKUBE_VERSION` 设为新版本：

```shell
version=v0.2.0
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/compose.yaml
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/.env.example
sed -i "s/^IDEKUBE_VERSION=.*/IDEKUBE_VERSION=$version/" .env
docker compose config -q
```

如果新版本需要 `.env` 中缺少的变量，`docker compose config -q` 会指出它；请从新的 `.env.example` 中补上，可选变量也在那里说明。然后应用：

```shell
docker compose pull
docker compose run --rm migrate
docker compose up -d
```

`docker compose run --rm migrate` 会在旧版本继续服务的同时更新数据库：迁移只会增加表结构，旧版本可以在增加后的表结构上运行。随后 `up -d` 替换各个容器：在旧的 API 服务器处理完手头请求期间，API 会有几秒钟无法访问，Web UI 大约十秒。Agent 会自行重新连接。请先升级控制平面，再升级工作节点的 Agent；参见[工作节点](../administration/workers.md#upgrades)。

## 运维 {#operate}

- **备份。** 配置[对象存储](../administration/storage.md#object-storage)后，平台会把数据库备份到那里；[备份](../administration/backups.md#with-docker-compose)说明了如何用 Compose 恢复备份。
- **数据。** PostgreSQL、Valkey 和 Caddy 的证书保存在存储卷 `idekube_postgres`、`idekube_valkey` 和 `idekube_caddy-data` 中。`docker compose down` 会保留它们；`docker compose down -v` 会删除它们，平台保存的一切也随之删除。
- **指标。** API 服务器在 `idekube_edge` 网络的 `9090` 端口提供 Prometheus 指标，地址为 `http://apiserver:9090/metrics`；把你的 Prometheus 接入该网络，或者在 `compose.override.yaml` 中把这个端口发布到 `127.0.0.1`。参见[可观测性](../administration/observability.md)。
- **你自己的改动**，例如更多部署设置或其他资源限制，放在 `compose.yaml` 旁边的 `compose.override.yaml` 中，Docker Compose 会合并它；这样升级时可以直接用新版本的文件替换 `compose.yaml`。
