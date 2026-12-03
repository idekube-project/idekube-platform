---
title: 离线安装
---

无法访问公共镜像仓库的安装环境需要三样东西：私有镜像仓库中的平台镜像、Chart，以及拉取工作空间镜像的方法。

## 平台镜像 {#platform-images}

`global.imageRegistry` 会替换 Chart 部署的每个镜像的仓库地址，同时保留仓库路径：

| 镜像 | 默认引用 |
|---|---|
| API 服务器 | `ghcr.io/idekube-project/idekube-platform-apiserver` |
| 工作节点 Agent | `ghcr.io/idekube-project/idekube-platform-agent` |
| 工作空间 Sidecar | `ghcr.io/idekube-project/idekube-platform-sidecar` |
| 前端 | `ghcr.io/idekube-project/idekube-platform-frontend` |
| 工作节点网关（Envoy） | `docker.io/envoyproxy/envoy:distroless-v1.40.2` |
| PostgreSQL | `docker.io/library/postgres:17-alpine` |
| Valkey | `docker.io/valkey/valkey:8-alpine` |
| Prometheus（可选） | `quay.io/prometheus/prometheus:v3.1.0` |
| Filebeat（可选） | `docker.elastic.co/beats/filebeat:8.17.0` |

```yaml title="values.yaml"
global:
  imageRegistry: registry.internal
  imagePullSecrets: [registry-credentials]
```

这样，API 服务器会从 `registry.internal/idekube-project/idekube-platform-apiserver` 拉取，Agent 会从 `registry.internal/idekube-project/idekube-platform-agent` 拉取，Sidecar 会从 `registry.internal/idekube-project/idekube-platform-sidecar` 拉取，Envoy 会从 `registry.internal/envoyproxy/envoy:distroless-v1.40.2` 拉取，PostgreSQL 会从 `registry.internal/library/postgres` 拉取，依此类推。请按相同的仓库路径镜像这些镜像，或逐个镜像覆盖 `repository`。

`global.imagePullSecrets` 指定发布命名空间中的 Secret。它们适用于平台和工作节点 Agent 的 Pod，不适用于工作空间。

## Chart {#the-chart}

在有网络访问的环境中拉取 Chart（如果在其他集群中部署工作节点，还要拉取 `idekube-worker`），然后从文件安装：

```shell
helm pull oci://ghcr.io/idekube-project/charts/idekube-platform --version <version>
helm install idekube ./idekube-platform-<version>.tgz --namespace idekube --create-namespace --values values.yaml
```

## 自行构建镜像 {#building-the-images-yourself}

`docker-bake.hcl` 通过变量接收仓库地址、版本和每个基础镜像，因此构建时可以使用镜像后的基础镜像：

| 变量 | 默认值 |
|---|---|
| `REGISTRY` | `ghcr.io/idekube-project` |
| `VERSION` | `dev` |
| `PLATFORMS` | 空：仅构建主机平台 |
| `GO_IMAGE` | `golang:1.26.10-bookworm` |
| `RUNTIME_IMAGE` | `gcr.io/distroless/static-debian12:nonroot` |
| `NODE_IMAGE` | `node:22-alpine` |
| `NGINX_IMAGE` | `nginxinc/nginx-unprivileged:1.27-alpine` |

```shell
REGISTRY=registry.internal/idekube-project VERSION=v1.2.3 \
GO_IMAGE=registry.internal/library/golang:1.26.10-bookworm \
RUNTIME_IMAGE=registry.internal/distroless/static-debian12:nonroot \
NODE_IMAGE=registry.internal/library/node:22-alpine \
NGINX_IMAGE=registry.internal/nginxinc/nginx-unprivileged:1.27-alpine \
docker buildx bake --push
```

构建还会下载 Go 模块和 Node 软件包，因此需要可访问的模块代理（`GOPROXY`）和软件包索引，或它们的镜像。

## 工作空间镜像 {#workspace-images}

模板仍引用公共镜像。在工作空间创建到其工作节点集群时，`worker.registry_mirrors` 会重写镜像仓库地址：它将仓库主机映射为用于替换它的前缀。位于其他网络中的工作节点可以用自己的镜像覆盖此设置；请参阅[工作节点](workers.md#settings-of-a-worker)。

```yaml title="values.yaml"
settings:
  worker:
    registry_mirrors:
      docker.io: registry.internal/dockerhub
      ghcr.io: registry.internal/ghcr
    image_pull_secrets: [registry-credentials]
```

| 模板镜像 | 拉取地址 |
|---|---|
| `ghcr.io/idekube-project/idekube-container-coder:conda-v0.8.3` | `registry.internal/ghcr/idekube-project/idekube-container-coder:conda-v0.8.3` |
| `ubuntu:24.04` | `registry.internal/dockerhub/library/ubuntu:24.04` |
| `traefik/whoami:v1.10` | `registry.internal/dockerhub/traefik/whoami:v1.10` |
| `quay.io/org/image:1` | 不变：未为 `quay.io` 配置镜像 |

没有仓库主机的镜像会被视为 `docker.io`，单名称镜像会被视为 `docker.io/library/<name>`。

`worker.image_pull_secrets` 指定工作空间命名空间中的 Secret，需要自行创建。`worker.image_pull_policy` 默认为 `IfNotPresent`。

在平台 Chart 上设置 `global.imageRegistry` 时，Chart 已经会将其应用于 `worker.sidecar.image`（生成 `registry.internal/idekube-project/idekube-platform-sidecar:<tag>`，而不是 `ghcr.io/...`）。请按其他平台镜像的相同仓库路径镜像 `idekube-platform-sidecar`，并确保 `worker.image_pull_secrets` 允许工作空间命名空间访问该仓库。`worker.registry_mirrors` 会重写工作空间模板镜像（只有 `worker.sidecar.image` 的主机与某个镜像条目匹配时才会重写它——例如，远程工作节点镜像了控制平面的仓库，或控制平面未设置 `global.imageRegistry` 时）。

工作节点的 Agent 和网关镜像（`ghcr.io/idekube-project/idekube-platform-agent` 和 `docker.io/envoyproxy/envoy:distroless-v1.40.2`）来自其 Chart 的 `global.imageRegistry`；平台 Chart 的 `global.imageRegistry` 也适用于其本地工作节点。
