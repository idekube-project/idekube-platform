---
title: 模块与组合
sidebar_label: 概览
---

## 进程 {#processes}

| 组件 | 说明 |
|---|---|
| API 服务器 | Go，单个静态二进制文件。在 `/v1` 下提供 REST API，通过工作节点 Agent 的连接响应这些工作节点网关的授权检查，保持与工作节点 Agent 的连接，并运行调和器和后台任务。 |
| Agent | Go，单个静态二进制文件，位于每个[工作节点](worker.md)的集群中。主动连接控制平面并驱动其集群。唯一与 Kubernetes 通信的组件。 |
| 前端 | Vue 3 + TypeScript 单页应用，由 nginx 作为静态文件提供。其 API 类型从后端的 OpenAPI 文档生成。 |
| PostgreSQL | 所有持久状态：用户、模板、工作空间、存储卷、设置、审计日志。 |
| Valkey | 刷新令牌、待完成的登录、缓冲的活跃时间戳，以及用于提醒其他副本的发布/订阅通道。 |

API 服务器镜像只有一个入口点 `idekube`，包含五个命令：

| 命令 | 用途 |
|---|---|
| `idekube serve` | 运行 API 服务器。 |
| `idekube migrate` | 将数据库模式更新到最新，并创建第一个管理员。可安全地并发运行。 |
| `idekube restore` | 恢复备份模块生成的数据库快照。 |
| `idekube reseal` | 使用当前的 `IDEKUBE_SECRET_KEY` 重新加密数据库中的密封列。 |
| `idekube openapi` | 输出 OpenAPI 文档。 |

## 源码布局 {#source-layout}

```text
backend/
  cmd/idekube/          the API server; lists the modules compiled in
  cmd/idekube-agent/    the agent of a worker
  cmd/idekube-sidecar/  what runs next to every workspace
  cmd/idkctl/           idkctl, the command-line client
  client/               the Go client of the API and of the sidecar, which idkctl and the MCP server use
  mcp/                  the MCP server, served at /v1/mcp and by idkctl mcp serve
  app/                  assembles the modules into the server and runs it
  core/                 what modules build on: api, db, bus (Valkey), settings, authz,
                        reconcile, jobs, work, events, notice, ownership, security, ...
  modules/              auth, user, team, worker, workspace, access, variable, storage,
                        template, notification, network, cluster, audit, job, backup,
                        observability, mcp, system
  plugins/              the plugins of this distribution, one package each
  worker/               the contract's Go side: Driver, kinds, features, the registry of drivers
    link/               the WebSocket link between an agent and the control plane
    agent/              what an agent does with its link
    kubernetes/         the Kubernetes driver and the manifests it applies
    gateway/            Envoy's control plane, which asks the agent who may reach a workspace
    sidecar/            the sidecar: what may change while a workspace runs
  archtest/             tests of the module boundaries no linter states
  tests/                the assembled server against PostgreSQL and Valkey
  migrations/           the server's own SQL migrations (goose); each module has its own
  gen/                  generated protobuf code
```

[AGENTS.md](https://github.com/idekube-project/idekube-platform/blob/main/AGENTS.md)保留了完整的结构图。

技术栈包括：基于 `net/http` 的 [Huma](https://huma.rocks) 用于路由和 OpenAPI 文档，pgx 搭配 [sqlc](https://sqlc.dev) 用于查询，goose 用于迁移，valkey-go，用于连接的 coder/websocket，以及仅在 Agent 中使用的 client-go。

## 模块 {#modules}

后端由其所有模块组成。模块拥有自己的表、查询、路由、运行时设置、权限和后台工作，并在 `module.Module`（`core/module`）中声明它们：

| 字段 | 贡献内容 |
|---|---|
| `Name` | 标识符。 |
| `Plugin` | 为插件设置：其描述、依赖，以及是否同意关闭。 |
| `Migrations` | 模块自己的迁移，按模块顺序应用。 |
| `Routes` | 注册模块的操作。 |
| `Settings` | [运行时设置](../administration/settings.md)区。 |
| `Permissions` | 模块检查的权限；要求或授予任何模块都未声明的权限会导致组装失败。 |
| `Constraints` | 客户端可能违反的数据库约束，每项对应其返回的 `apierr` 错误。 |
| `Grants` | 模块授予每个角色的权限。 |
| `Reconcilers` | 模块资源的调和器。 |
| `Setup`、`Stop` | 启动和结束服务器运行期间持有的内容，例如 Agent 的连接。 |
| `Jobs` | [后台任务](jobs.md)类型，按计划调度或加入队列。 |
| `Actions` | 模块审计的操作，例如 `workspace.stop`。每项都会作为该类型的事件发布，并列入审计日志；记录未声明的操作会失败。 |
| `Events` | 模块发布的其他事件，例如 `workspace.running`。 |
| `Handlers` | 模块对事件的处理，每个处理器都是独立的任务。处理任何模块都未声明的事件类型会导致组装失败。 |
| `Notices` | 模块需要告知用户的内容，命名为 `<module>.*`：每种通知关于一种类型的事件，说明事件涉及谁、各语言的邮件内容，以及是否默认发送邮件（除非有人另行设置）（`core/notice`）。通知模块负责投递，不命名这些通知所属的模块；UI 在所属模块消息的 `notices` 下为每种通知提供文案。 |
| `Public` | 模块运行期间，在用户登录前通过 `/v1/meta` 中以其名称命名的部分告知 UI 的内容；API 按其 Go 类型描述它。 |
| `Usage` | 团队持有的、计入配额的内容，例如 `{"storage_mb": 2048}`。 |
| `Billable` | 按小时向团队计费的内容；未设置时使用 `Usage` 统计的内容。 |
| `Release` | 将团队拥有的一切安排为删除。 |
| `Suspend` | 停止团队正在运行的内容，例如团队额度用尽时。 |

内置模块：

| 模块 | 路由 | 设置 | 后台工作 |
|---|---|---|---|
| `worker` | `/v1/workers`, `/v1/workers/connect` | `worker` | 与 Agent 的连接、放置、`worker.advance_epoch`、`worker.mark_offline`、`worker.prune_agents`、`worker.trim_logs` |
| `user` | `/v1/users`, `/v1/roles`, `/v1/permissions` | | `user.collect_deleted`、`user.prune_tokens` |
| `team` | `/v1/teams` | `teams`, `billing` | `team.meter`、`team.allowances`、`team.collect_deleted` |
| `auth` | `/v1/auth` | `auth` | `auth.prune_devices` |
| `template` | `/v1/templates`, `/v1/template-language` | | |
| `workspace` | `/v1/workspaces` | `workspaces` | 工作空间调和器、`workspace.mark_volumes_used`、`workspace.mark_unreachable`、`workspace.give_up_starting` |
| `access` | `/v1/workspaces/{id}/session`, `/v1/workspaces/{id}/token` | `access` | 响应网关、`access.sweep_idle` |
| `variable` | `/v1/users/me/variables`, `/v1/workspaces/{id}/variables` | | 作为工作空间贡献，将变量交给 sidecar |
| `storage` | `/v1/volumes` | | 存储卷调和器 |
| `notification` | `/v1/notifications`, `/v1/announcements` | `notification` | 向用户告知事件、`notification.email`、`notification.prune` |
| `network` | `/v1/workspaces/{id}/network`, `/v1/network/workers` | `network` | 工作空间的网络策略，作为工作空间贡献 |
| `cluster` | `/v1/clusters` | `cluster` | `cluster.watch`；节点的成组调度、对等节点和密钥，作为工作空间贡献 |
| `audit` | `/v1/audit` | `audit` | `audit.prune` |
| `job` | `/v1/jobs`, `/v1/job-kinds` | | |
| `mcp` | `/v1/mcp` | `mcp` | |
| `system` | `/v1/settings`, `/v1/plugins`, `/v1/system`, `/v1/object-storage/check` | `platform` | |

服务器本身拥有 `jobs`、`security`、`logging`、`plugins` 和 `object_storage` 设置区，以及 `jobs.prune` 和 `events.prune` 任务，并提供 `/healthz`、`/readyz`、`/metrics`、`/v1/openapi.json` 和 `/v1/meta`；后者汇集各模块告知的内容。内置模块列表（`modules.Builtin`）的顺序在模块释放用户拥有的资源时很重要：工作空间先于其存储卷。

### 插件 {#plugins}

模块会编译进平台。平台自身提供的功能是始终存在的内置模块；插件则将平台连接到安装环境可能没有的内容，例如 Git 主机或 LMS。插件是带有 `Plugin` 描述的模块，基于内置模块的服务（`modules.Platform`）构建，并列在 `plugins.All` 中；包含其他插件的发行版是 `cmd/idekube/main.go` 的副本，其中列出这些插件。插件在运行时通过 `plugins` 设置区开启和关闭。插件关闭时，其操作返回 404，任务不运行，事件不会到达插件，平台也会跳过其钩子。

除了任何模块都能贡献的内容，插件还通过以下方式挂接到平台：

- **事件**（`core/events`）：每条审计记录和调和器观察到的阶段，都会在变更事务中发布给已开启插件的处理器；
- **模板字段**（`template.Field`）：模板语言中带类型的顶级字段；
- **工作空间贡献**（`workspace.Contribution`）：参与工作空间的创建和对它的请求，并参与其工作节点运行的内容、其 sidecar 提供的内容（包括放置文件的步骤）以及对它的描述；
- **UI 定义**（`frontend/src/plugins`）：页面、侧边栏条目、个人资料标签页和页面所提供插槽中的组件。

[编写插件](../development/plugins.md)分别介绍了这些内容。

## 启动 {#start-up}

`app.Assemble` 构建模块，注册其设置区、授权、所有权钩子和调和器，并让每个模块注册自己的路由。它不执行任何 I/O，因此 `idekube openapi` 无需数据库即可描述 API。随后 `idekube serve` 会：

1. 连接 PostgreSQL 和 Valkey，并加载设置；
2. 接受工作节点 Agent 的连接，每个连接都附加其工作节点的驱动；
3. 启动后台工作：总线监听器、定期设置刷新、带调度计划的任务运行器，以及每个调和器一个循环；
4. 提供 HTTP 服务，直到收到 SIGTERM。随后使 `/readyz` 返回失败，并继续服务 5 秒，让负载均衡器感知；用最多 25 秒排空进行中的请求，同时任务运行器和调和器不再认领工作，并给正在运行的工作 15 秒完成，之后交还；让模块结束其持有的内容，例如此前工作一直需要的 Agent 连接；最后停止监听总线。Chart 为 Pod 提供 45 秒完成这些操作。

## 保证正确性的规则 {#rules-that-keep-it-correct}

- **期望状态保存在 PostgreSQL 中；集群通过调和与之匹配。** 请求处理器更改数据行，绝不调用集群。参见[期望状态与调和](reconciliation.md)。
- **驱动边界是 protobuf 契约。** `worker/` 之外没有任何代码导入 Kubernetes 客户端，API 服务器也不链接任何 Kubernetes 客户端：集群由 Agent 驱动。参见[工作节点、Agent 与连接](worker.md)。
- **每个请求一个事务。** 每个操作都通过 `api.Register` 注册，它向处理器提供一个事务；事务在第一条语句时开始，并在写入响应前提交，因此提交失败会成为错误响应。服务接收事务，但绝不提交。必须在提交后进行的工作，例如通知其他副本，通过 `tx.OnCommit` 注册。
- **审计记录与其描述的变更共享事务。**
- **配额检查锁定团队行**（先 `Teams.Lock`，再 `Teams.Admit`），因此并发请求不会超额使用。通过 API 进行更改时，先锁定团队，再以锁定方式读取要更改的内容。锁定顺序为团队、插件自己的行、工作空间、存储卷；批处理按同一顺序处理各条目。
- 操作员可能更改的任何内容都使用**运行时设置，而不是环境变量**。
- **任务是幂等的**：被崩溃中断的任务会在另一个副本上再次运行。
- **总线消息只是提示。** 每个订阅者还会通过轮询数据库收敛，因此丢失消息只会增加延迟。
