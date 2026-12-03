---
title: 发布流程
sidebar_label: 发布
---

一次发布包括版本标签 `vX.Y.Z`（以及匹配的 Go 子目录模块标签 `backend/vX.Y.Z`）和由它构建的产物：

| 产物 | 引用 |
|---|---|
| API 服务器镜像 | `ghcr.io/idekube-project/idekube-platform-apiserver:vX.Y.Z` |
| 工作节点 Agent 镜像 | `ghcr.io/idekube-project/idekube-platform-agent:vX.Y.Z` |
| 工作空间 Sidecar 镜像 | `ghcr.io/idekube-project/idekube-platform-sidecar:vX.Y.Z` |
| 前端镜像 | `ghcr.io/idekube-project/idekube-platform-frontend:vX.Y.Z` |
| 平台 Helm chart | `oci://ghcr.io/idekube-project/charts/idekube-platform`，版本 `X.Y.Z` |
| 工作节点 Helm chart | `oci://ghcr.io/idekube-project/charts/idekube-worker`，版本 `X.Y.Z` |
| [`idkctl`](../using/cli.md) | GitHub 发布的资产：`linux`、`darwin` 和 `windows`（`.exe`）在 `amd64` 和 `arm64` 上的 `idkctl_vX.Y.Z_<os>_<arch>`，以及它们的 `checksums.txt` |

镜像为 `linux/amd64` 和 `linux/arm64` 构建。两个 chart 的版本都是去掉 `v` 的标签，其 `appVersion` 是标签（包括 `idekube-platform` 内嵌的 `idekube-worker` 子 chart），因此 chart 版本始终部署同一发布的镜像。由于 Go 模块位于 `backend/` 子目录（`github.com/idekube-project/idekube-platform/backend`），必须在发布提交上**同时**添加 `vX.Y.Z` 和 `backend/vX.Y.Z` 标签，使 `go get .../backend/client@vX.Y.Z` 和 `go install .../backend/cmd/idkctl@vX.Y.Z` 能够正常解析。

## 发布 {#publishing}

为 `vX.Y.Z` 发布 GitHub release（并在同一提交上添加 `backend/vX.Y.Z` 标签）会运行 `release` 工作流，该工作流会：

1. 使用 `docker buildx bake` 构建并推送全部四个镜像（`apiserver`、`agent`、`sidecar`、`frontend`）；除非发布是预发布，还会将其推送为 `latest`；
2. 使用 `make chart` 打包两个 Helm chart（`idekube-platform` 和 `idekube-worker`，验证没有遗留 `:dev` 标签），并使用 `helm push` 推送；
3. 为每个系统构建 `idkctl`，将其附加到发布，并在 `checksums.txt` 中附上 SHA-256 校验和。

也可以使用版本号手动启动该工作流；它会检出该标签并从干净状态构建产物。

## 手动操作 {#by-hand}

在 `docker login ghcr.io` 和 `helm registry login ghcr.io` 之后，从该标签的检出执行相同步骤：

```shell
git tag v1.2.3 && git tag backend/v1.2.3
make images.push VERSION=v1.2.3
make chart VERSION=v1.2.3
helm push dist/idekube-platform-1.2.3.tgz oci://ghcr.io/idekube-project/charts
helm push dist/idekube-worker-1.2.3.tgz oci://ghcr.io/idekube-project/charts
```

版本会嵌入 API 服务器、Agent、Sidecar 和 `idkctl` 二进制文件，并由 `GET /v1/meta` 报告。

## 添加标签之前 {#before-tagging}

- `make fmt lint test` 通过，且 `make gen.check` 不报告过期内容。
- [安全护栏](security.md)得到遵守，没有未关闭的 P0/P1 发现；其要求的对抗和失败交错测试通过。
- 新的数据库结构变更有迁移，且上一发布版本可以在滚动升级期间基于该迁移运行。
- `TIER=extended make e2e` 在具有开发服务、Canvas、Zitadel 和第二个工作节点的 `make minikube.up` 安装上通过。

## 网站 {#websites}

项目的 `idekube.io` 站点和本文档都是提供静态文件的 Cloudflare Workers。Cloudflare 的 Workers Builds 会拉取此仓库，当改变其目录的提交到达 `main` 时部署一个 Worker；其他分支上的提交会构建为具有独立 URL 的预览。Worker 目录中的 `wrangler.jsonc` 命名该 Worker，并说明它提供哪些文件以及使用哪些域。

| Worker | 目录 | 域 | 构建命令 | 构建监视路径 |
|---|---|---|---|---|
| `idekube-landing` | `sites/landing/` | `idekube.io`；`www.idekube.io` 以相同路径重定向到那里 | 无：按原样提供 `public/` | `sites/landing/*` |
| `idekube-docs` | `docs/` | `docs.idekube.io` | `pnpm build` | `docs/*` |

要连接一个 Worker，在持有 `idekube.io` 区域的 Cloudflare 账户中，依次选择 **Workers & Pages**、**Create application**，然后选择 GitHub 仓库。按照其 `wrangler.jsonc` 命名 Worker，否则构建会失败；将根目录设为它的目录，并设置构建命令和部署命令 `npx wrangler deploy`。在 Worker 的 **Settings**、**Build** 下，设置构建监视路径并启用预览构建。Cloudflare 使用 `package.json` 的 `packageManager` 所指定的 pnpm 安装依赖。首次部署会添加 Worker 的域及其 DNS 记录和证书；已有 CNAME 记录的主机名必须先清除该记录。

手动操作时，执行 `pnpm exec wrangler login` 后，在 `docs/` 中运行 `pnpm install && pnpm build && pnpm exec wrangler deploy`，在 `sites/landing/` 中运行 `pnpm install && pnpm exec wrangler deploy`。
