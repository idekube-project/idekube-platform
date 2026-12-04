---
title: 开发环境搭建
sidebar_label: 环境搭建
---

## 仓库结构 {#repository-layout}

```text
backend/    Go: Huma, pgx + sqlc, goose, client-go; PostgreSQL, Valkey
frontend/   Vue 3 + TypeScript + Vite single-page application
proto/      Control plane to worker contract (protobuf)
deploy/     Helm chart, Docker Compose deployment, Dockerfiles, local development stack
docs/       This site (Docusaurus)
scripts/    Developer scripts by purpose (test/, cluster/), not part of the product
```

根目录的 `AGENTS.md` 说明了代码、注释和提交的约定。首次修改前请阅读它。

## 工具 {#tools}

需要 Go（版本见 `backend/go.mod`）、供 sqlc 使用的 C 编译器、Node.js 22 与 pnpm、带 Compose 和 Buildx 的 Docker、Helm，以及 `make`。所有操作都通过根目录的 `Makefile` 进行；`make help` 列出所有目标。

开发工具（buf、sqlc、golangci-lint）的版本固定在 `backend/tools.mod` 中；Makefile 使用 `go tool -modfile=tools.mod` 运行它们，因此无需另行安装其他工具。

## 在本地运行 {#run-it-locally}

```shell
make dev.up         # PostgreSQL and Valkey in Docker, on 127.0.0.1:5432 and :6379
make backend.run    # apply migrations, then the API server on :8080
make frontend.run   # Vite dev server on :5173, proxying /v1 to :8080
```

打开 `http://localhost:5173`。首次执行 `make backend.run` 会创建用户 `admin`，并仅记录一次生成的密码（`created the first administrator ... password=...`）。如需自行指定密码，请事先设置 `IDEKUBE_BOOTSTRAP_ADMIN_PASSWORD`。

API 服务器在 `http://127.0.0.1:8080/docs` 提供交互式 API 文档。

:::note
API 服务器不驱动任何集群，驱动集群的是 Agent。若要通过本地后端运行工作空间，还需运行本地工作节点的 Agent：

```shell
make agent.run      # the agent of the worker local, against your kubeconfig's current context
```

它会在当前 context 的命名空间或 `IDEKUBE_NAMESPACE` 中创建 StatefulSet 和存储声明。请将 context 指向 minikube 等一次性集群。没有 Agent 时，工作空间会一直处于 `starting` 状态，其工作节点会显示为离线。
:::

如需为本地后端提供部署级设置，请编写一个按设置节组织的 YAML 文件，并将 `IDEKUBE_SETTINGS_FILE` 设为该文件的路径。其他变量列在[进程配置](../administration/settings.md#process-configuration)中。

`make dev.down` 会停止这两个服务并删除其数据。

如需完整系统（包括镜像和 chart），请使用 [`make minikube.up`](../getting-started/local-cluster.md)。

## Make 目标 {#make-targets}

| 目标 | 作用 |
|---|---|
| `dev.up`、`dev.down` | 启动开发用 PostgreSQL 和 Valkey，或停止它们并清除数据。 |
| `backend.run` | 执行迁移，然后在 `:8080` 运行 API 服务器。 |
| `agent.run` | 使用 kubeconfig 的当前 context 运行工作节点 `local` 的 Agent。 |
| `frontend.run` | 在 `:5173` 运行 Web UI。 |
| `docs.run` | 以实时重载方式提供本站；`LOCALE=zh` 提供翻译版本。 |
| `gen` | 重新生成从 `proto/`、SQL 和 API 派生的全部内容（`gen.proto`、`gen.sql`、`gen.openapi`、`gen.client`）。 |
| `gen.check` | 重新生成，并在已提交文件过期时报错。 |
| `fmt` | 格式化后端（gofmt、goimports）和前端（prettier）。 |
| `lint` | 检查后端和前端，对前端进行类型检查，并对 chart 执行 `helm lint`。 |
| `test` | 运行后端和前端测试（`GROUP=<name>`、`TIER=standard\|extended`、`NOCACHE=1`）。 |
| `test.unit` | 运行无需 PostgreSQL 或 Valkey 的后端和前端单元测试（`GROUP=<name>`）。 |
| `images` | 为本机构建两个镜像并加载到 Docker 中。 |
| `images.push` | 构建 `linux/amd64` 和 `linux/arm64` 镜像并推送到 `REGISTRY`。 |
| `chart` | 将 Helm chart 打包到 `dist/`。 |
| `docs` | 将本站构建到 `docs/build`。 |
| `minikube.up`、`minikube.down` | 安装到本地 minikube，或从其中移除。 |
| `minikube.services` | 运行插件所连接服务的开发替代实现。参见[插件连接的服务](../getting-started/local-cluster.md#what-plugins-talk-to)。 |
| `minikube.accounts` | 使其包含 `e2e/accounts.yaml` 中的[测试账户](../getting-started/local-cluster.md#test-accounts)。 |
| `minikube.canvas` | 为 Canvas 插件运行 Canvas LMS，其中包含测试账户的人员和课程。 |
| `minikube.zitadel` | 为 `@zitadel` 端到端测试运行 Zitadel OIDC 身份提供方。 |
| `minikube.certs` | 为 minikube 安装自身的域名签发证书。 |
| `minikube.delete` | 删除 minikube 节点及其网络。 |
| `e2e` | 针对该安装运行浏览器端到端测试套件。 |

`VERSION` 默认为 `git describe`；`REGISTRY` 默认为 `ghcr.io/idekube-project`。

## 测试 {#tests}

后端、前端和端到端套件中的测试按 `scripts/test/groups.json` 定义的**子系统组**（`core`、`auth`、`teams`、`templates`、`workspaces`、`network`、`cluster`、`workers`、`ops`、`plugins`）和两个**层级**组织：

- **`standard`（默认）**：高信号、快速的测试，覆盖核心契约、安全边界、分布式不变量以及无外部依赖的单元测试。
- **`extended`**：较慢、较重的测试，包括次要边界情况、以数据库/Valkey 为后端的单元测试、可选插件套件，以及需要额外基础设施的端到端测试。

```shell
make test                              # standard tier across all subsystems
make test TIER=extended                # standard + extended across all subsystems
make test GROUP=auth                   # standard tests for one subsystem
make test GROUP=auth,teams TIER=extended
make test.unit GROUP=network           # backend and frontend unit tests only, no PostgreSQL or Valkey needed
```

`make test` 会启动开发服务，在需要时创建数据库 `idekube_test`，并调用 `scripts/test/run.sh`；后者针对所选组运行 `go test -race`（`standard` 下加 `-short`，`extended` 下运行完整测试，`NOCACHE=1` 时再加 `-count=1`）和 `vitest`。拉取请求 CI 运行 `standard`；推送到 `main` 以及执行 `make ci` 时，会以 `NOCACHE=1` 运行 `extended`。

`backend/tests/` 中的测试针对真实 PostgreSQL 和 Valkey 运行组装后的服务器，并将 Kubernetes 驱动替换为可立即收敛或按测试要求报告结果的伪实现。无需集群；可通过 `IDEKUBE_TEST_DATABASE_URL` 和 `IDEKUBE_TEST_VALKEY_URL` 指向其他实例。`backend/tests/` 中的每个集成测试都带有其子系统前缀（`TestCore_`、`TestAuth_`、`TestWorkspaces_` 等），扩展测试会调用 `extended(t)`；`backend/archtest` 会验证每个后端、前端和端到端测试都属于一个已声明的子系统。

这些测试并行运行，每个测试使用独立的平台：

- **每个测试一个数据库。** 每轮运行的首个测试会执行迁移并建立模板数据库 `idekube_tpl_<digest>`，其名称由迁移和测试配置决定；随后每个测试都获得一个克隆，并在结束时将其删除。更改迁移会构建新模板并删除旧模板。模板和克隆均从 `idekube_test` 创建，而它本身保持为空。
- **每个测试一个 Valkey 命名空间**，以其数据库命名，使键、速率限制和发布/订阅彼此隔离。
- **通过 API 修改设置。** 设置节的值保存在平台的设置存储中，测试像管理员一样通过 `PATCH /v1/settings/<section>`（`e.configure`）更改它。

测试的任何行为都不得依赖于单独运行：不得使用包级状态，也不得在共享位置使用固定名称。如需直接使用 `go test` 缩小范围：

```shell
cd backend && go test -short ./tests -run '^TestWorkers_'
cd backend && go test -short ./worker/...
```

针对正在运行的安装，`make e2e` 会在浏览器中操作平台，并使用相同的 `GROUP` 和 `TIER` 控制参数检查集群中的结果；参见[本地集群](../getting-started/local-cluster.md#check-it-end-to-end)。

## 推送前 {#before-pushing}

```shell
make hooks   # once: check each commit message as CI does
make ci      # what main CI runs: gen.check, lint, full uncached extended tests and the docs
```

`make lint` 会检查 `AGENTS.md` 中可由工具验证的规则：使用带 depguard 和 forbidigo 的 golangci-lint 检查后端边界（`worker/` 之外不得使用 Kubernetes 客户端，平台不得点名插件，`core/config` 之外不得读取环境变量，每个操作都必须通过 `api.Register`），使用 `buf lint` 检查工作节点契约，使用 eslint 检查前端边界（供人阅读的字符串不得位于 vue-i18n 之外，颜色不得位于设计令牌之外，`src/api` 之外不得使用 `fetch`，Reka UI 只能用于 shadcn-vue 组件所在的 `src/components/ui`），并使用 prettier 检查格式。`backend/archtest` 检查 linter 未覆盖的规则：模块不得使用其他模块生成的 store，只能读取位于其下的模块的 schema；每张表只能有一个写入方；插件不得导入工作节点契约的任何内容；不得使用 `internal`；迁移只能扩展；每个错误码都必须列出。对于当前代码违反规则之处，测试会将其列为已知违规，并在出现任何新违规时失败。在拉取请求中，CI 还会针对目标分支运行 `buf breaking`，并检查每个提交的主题。

## 生成的代码 {#generated-code}

以下四类产物会被生成并提交：

| 目标 | 来源 | 输出 |
|---|---|---|
| `make gen.proto` | `proto/` | `backend/gen/` |
| `make gen.sql` | 迁移以及每个模块或插件的 `queries.sql` | `backend/modules/*/store/`、`backend/plugins/*/store/` |
| `make gen.openapi` | API 操作及其类型，包括 Sidecar 的操作和类型 | `backend/openapi.json`、`backend/sidecar.openapi.json` |
| `make gen.client` | 上述文档和错误码 | `frontend/src/api/schema.ts`、`sidecar.d.ts`、`errorCodes.ts` |

修改 `proto/`、迁移、查询、API 类型或操作后，请运行 `make gen` 并提交生成结果。CI 会运行 `make gen.check`，并在输出过期时失败。切勿编辑生成的文件，也切勿在前端手动编写请求或响应类型。
