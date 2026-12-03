---
title: 扩展后端
sidebar_label: 扩展
---

[模块与组合](../architecture/overview.md)介绍了各个部分如何组合。本页列出常见修改的步骤。

## 添加迁移 {#add-a-migration}

每项 schema 变更都随一条 SQL 迁移一起交付，迁移位于拥有该表的模块的迁移目录 `backend/modules/<module>/migrations/` 中，命名为 `<version>_<slug>.sql`，版本号从模块的 `00001` 基线开始顺序编号。服务器自身的表（设置、任务、事件、审计日志）的迁移位于 `backend/migrations/`。

```sql title="backend/modules/storage/migrations/00002_volume_labels.sql"
-- +goose Up
ALTER TABLE volumes ADD COLUMN labels jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE volumes DROP COLUMN labels;
```

然后运行 `make gen`：sqlc 从迁移读取 schema，因此生成的查询代码会随之更新。

每个模块的迁移都记录在独立的版本表 `goose_<module>` 中，并在服务器迁移之后按 `modules.Builtin` 的顺序运行：模块只能引用服务器及排在其之前的模块的表。它在 `sqlc.yaml` 中的配置块将同一组迁移列为自己的 schema，因此查询更上层模块的表会导致生成失败；`backend/archtest` 会检查这些配置块。带表的新模块需要加入该顺序，并嵌入自己的迁移：

```go
//go:embed migrations/*.sql
var migrations embed.FS

// in Module(): Migrations: module.Migrations(migrations),
```

让数据库维护不变量：为每个可以提供默认值的列设置默认值，并添加约束，而不是在代码中检查。带 `updated_at` 列的表使用 `touch_updated_at` 触发器。

`idekube migrate` 应用迁移；每个 API 服务器 Pod 都会在提供服务前运行它。并发运行通过 PostgreSQL 咨询锁串行化。滚动升级期间，旧副本会继续基于新 schema 运行，因此迁移只能扩展 schema：只有在不再有任何会读取某列的发行版运行后，才可删除、重命名、更改该列类型或将其改为必填；此类步骤必须在前一行用 `-- contract:` 说明这一点及原因，`archtest` 会检查。

## 添加查询 {#add-a-query}

在模块的 `queries.sql` 中编写查询并添加 sqlc 注解，运行 `make gen.sql`，然后调用 `store.New(tx)` 上生成的方法：

```sql
-- name: ListLabelledVolumes :many
SELECT * FROM volumes WHERE labels ? @label::text ORDER BY created_at DESC;
```

## 添加设置节 {#add-a-settings-section}

1. 声明一个带 JSON 标签的结构体及其设置节，并提供默认值：

   ```go
   type Settings struct {
       Retention int `json:"retention_days" doc:"Records older than this are deleted."`
   }

   var Section = settings.New("reports", "Reports", func() Settings { return Settings{Retention: 30} })
   ```

   默认值函数每次都必须返回一个新值。使用 API 的结构体标签声明约束（`enum`、`minimum`、`pattern`），使用 `doc` 提供运维人员阅读的描述；对于没有默认值的字段，添加 `required:"true"` 标签。

   **系统设置**页按结构体中的顺序渲染字段。另外三个标签用于指定简单的展示方式：`unit:"seconds"` 用于数值，让用户可以选择单位填写（`seconds`、`milliseconds`、`hours`、`days`、`bytes`、`mebibytes`、`millicores` 或 `percent`）；`advanced:"true"` 用于少有人需要、保持折叠的字段；`when:"mode=failures|always"` 用于仅在同级字段为其中某个值时才有意义的字段。
2. 将 `Section` 添加到模块的 `Settings`。
3. 在使用处通过 `Section.Of(d.Settings)` 读取，其中 `d` 是模块的 `module.Deps`。不要保留读取结果，因为该值会在运行时变化。设置节只声明设置；其值保存在存储中，因此同一进程中的两个平台（例如两个测试）之间不会共享任何值。测试使用 `Section.Set(store, value)` 更改它。

随后，该设置节会出现在 `GET /v1/settings` 和**系统设置**页中；页面根据其 JSON Schema 渲染表单：嵌套结构体显示为字段组，小型结构体列表显示为多行，其他列表在旁边编辑，只有没有合适控件的内容才使用 YAML。每个字段都必须在所属模块的消息中提供标签（`frontend/src/modules/<name>/messages`，插件位于 `frontend/src/plugins/<name>/`）；没有自身 UI 的模块则在 `frontend/src/i18n/` 中提供。字段标签位于 `settings.fields.<section>.<field>`，嵌套结构体的字段位于 `settings.fields.<section>.<Type>.<field>`；提示位于相同路径下的 `settings.hints`，选项文字位于相同路径下的 `settings.options`，空选项为 `_`。字段缺少标签时测试会失败。模块的 UI 定义通过 `settings: { group }` 指定该设置节列入页面导航的哪个组；没有自身 UI 的模块，其设置节列入 `frontend/src/components/settings/sections.ts` 的 `GROUPS`。机密使用 `settings.Secret`，在响应中会被掩码。如果 chart 需要派生某个值，请将其添加到 `deploy/helm/idekube-platform/templates/settings.yaml`。

只有进程在连接数据库之前就需要的内容，才可在 `core/config` 中为其添加环境变量。

## 添加权限 {#add-a-permission}

1. 使用该权限保护操作：

   ```go
   api.Register(a, api.Operation(http.MethodGet, "/v1/reports", "list_reports", "reports"),
       api.Require("report:read"), list)
   ```

   在处理器中，`r.Actor.Can("report:manage")` 可有条件地检查权限。
2. 在模块中授予该权限：`Grants: map[string][]string{"admin": {"report:read"}}`。

`super_admin` 无需授权。前端的 `Permission` 类型根据模块声明的权限生成，因此运行 `make gen` 后，`can('report:read')` 就能通过类型检查。

## 添加操作 {#add-an-operation}

使用 `api.Register(a, op, access, handler)` 注册操作。处理器接收请求的事务、操作者和输入；输入与输出均为 Go 结构体，其标签用于生成 OpenAPI 文档：

```go
func list(ctx context.Context, r *api.Request, in *struct {
    api.Paging
    Q string `query:"q"`
}) (*api.Body[api.Page[ReportOut]], error)
```

对于客户端应看到的任何错误，返回 `apierr` 错误，例如 `apierr.NotFound("not_found", "report not found")`；其他错误都会成为记录在日志中的 500 错误。客户端可能违反的数据库约束（例如名称唯一约束）应按名称声明在模块上：`Constraints: map[string]*apierr.Error{"uq_reports_team_id_name": apierr.Conflict("name_taken", "")}`；违反任何其他约束都是服务器的错误，会记录日志并返回 500。`apierr.Errors.Classify` 为 API、任务和协调器统一解释错误的含义：显示什么、重试是否可能有帮助（`apierr.Permanent` 表示没有帮助），以及是否属于需要记录的故障。输出类型按前端引用它们的方式命名，然后运行 `make gen`，让客户端随之更新。

## 添加功能 {#add-a-feature}

每个功能都是独立的模块，构建在位于其下的模块之上，因此同时开发两个功能时，除生成文件外不会共同修改任何文件。功能添加的内容位于自己的目录中，通过声明接入，而不是在其他地方列出：

| 内容 | 位置 |
|---|---|
| 表、查询、操作、设置、权限、任务、事件 | 它的 `module.Module`，位于 `backend/modules/<name>/`（插件位于 `backend/plugins/<name>/`）。 |
| 它在工作空间中的部分 | 一个 `workspace.Contribution`：工作空间启动时具备的内容（`Provision`），可以向它询问什么以及它会告知什么（`workspace.Extend`），以及它作为自身某个整体的组成部分来修改、因而不允许单独修改的工作空间（`Manages`）。 |
| 向人们告知的内容 | 它的 `Notices`，每项都关于自己的一个事件。 |
| 其自身工作空间之间越过网络规则进行的通信 | `Network.Peers`。 |
| 工作节点必须为它执行的工作 | Agent 列出的一个带版本的功能，以及资源的哪些内容需要该功能（`worker/features.go`）；主 Agent 为它独立执行的工作是驱动的一个 `worker.Routine`。 |
| 页面、平台页面中的区块以及所有文字 | `frontend/src/modules/<name>/`（插件位于 `frontend/src/plugins/<name>/`），按位置自动发现：路由、插槽及其 `messages`，其中按相应键包含错误码、审计操作、设置标签、阶段和通知。 |
| 其设置的基准表单 | 独立文件 `backend/tests/testdata/settings/<section>.json`，由 `go test ./tests -update` 写入。 |

新模块仍需在五个地方各添加一行：`modules.Builtin`（或 `plugins.All`）、它在 `backend/sqlc.yaml` 中的配置块、有表时在 `backend/archtest` 的 `layers` 中的位置、有测试时在 `scripts/test/groups.json` 中的子系统，以及文档的侧边栏；没有自身 UI 的模块还需在 `frontend/src/components/settings/sections.ts` 的 `GROUPS` 中列出其设置节。`make gen` 生成的内容会随每个功能变化：两个分支在此处冲突时，任选一边，然后重新运行它。

模块无法从自己的目录添加的是一种新的工作节点工作类型：`proto/` 中契约的字段或帧、驱动对其的处理，以及 chart 允许 Agent 操作的内容。此类修改应限定在自身关注点的文件中（`workspace.proto`、`volume.proto`、`worker/kubernetes` 中的独立文件），并为其提供功能，而不是协议。

## 添加模块 {#add-a-module}

1. 创建 `backend/modules/<name>/`，其中包含 `queries.sql`、代码以及返回 `*module.Module` 的构造函数。
2. 将其添加到 `modules.Builtin`。顺序对 `Release` 很重要：资源引用其他模块资源的模块排在前面。
3. 按照[添加迁移](#add-a-migration)中的说明，将其迁移和查询配置块添加到 `sqlc.yaml`，运行 `make gen`，并编写测试。

如果功能用于连接安装环境可能不具备的外部系统，并且管理员可以开启和关闭它，则应改为插件；参见[编写插件](plugins.md)。

模块遵循以下约定：

- 服务接收请求的事务，且绝不提交事务。
- 在与变更相同的事务中，使用 `d.Audit.Record(ctx, tx, actor, "thing.action", target, detail)`（`core/audit`）写入审计记录；它也会作为 `thing.action` 类型的事件发布。在模块的 `Actions` 中声明该操作，并在前端消息的 `audit.actions` 下为其提供标签（插件在自身的 `audit.<verb>` 下提供）；缺少标签时测试会失败。
- 每次修改团队持有的资源，都先调用 `Teams.Lock(ctx, tx, team)`，然后在锁定状态下重新读取要修改的内容（`team.Fetch` 同时完成这两步）。如果计入配额，则在该锁下调用 `Teams.Admit(...)`，并通过模块的 `Usage` 钩子计入用量。
- 如果用户拥有模块的资源，请提供 `Release` 钩子，以便删除用户时拆除这些资源。

### 存在于数据库之外的资源 {#a-resource-that-exists-outside-the-database}

1. 为表添加 `core/reconcile` 列出的协调列：`worker_id`、`generation`、`observed_generation`、`reconcile_at`、`lease_until`、`claims`、`failures`、`deleted_at`、`phase`、`status_code` 和 `status_message`，以及 `reconcile_requested` 触发器。
2. 编写 `Handle(ctx, claimed) (Outcome, error)`，读取行、使外部世界与其匹配并报告观察结果；编写 `Finalize(ctx, tx, id)`，在外部资源消失后删除该行。两者都必须具有幂等性。
3. 将 `reconcile.Reconciler{Table, Kind, Handle, Finalize, Held: workers.Registry.Held}` 添加到模块的 `Reconcilers`，并像工作空间和存储模块一样，通过 `Workers.Resource`（`Nudge`、`Diff`、`Version`、`Rows`、`Forget`、`Load`）向工作节点模块提供其行。
4. 在服务中修改行并调用 `reconcile.Request(...)`。切勿从请求处理器调用集群。

如果资源位于工作节点的集群中，请将其设为契约的一种类型：其规格位于 `Apply` 中（`proto/`），其名称位于 `worker` 中（`KindOf`），并定义 Kubernetes 驱动对其的处理。驱动的 `Apply` 和 `Delete` 保持不变；切勿在模块中导入 Kubernetes 客户端。

### 周期性工作 {#periodic-work}

将 `jobs.Kind{Name, Every, Run}` 添加到模块的 `Jobs`；对于通过 `Deps.Jobs.Enqueue` 入队的工作，省略 `Every`。任何副本都可能运行它，崩溃会导致它再次运行，因此它必须具有幂等性。参见[后台任务](../architecture/jobs.md)。

## 从前端获取数据 {#fetch-from-the-frontend}

使用 `apiQuery` 查询端点，它会按端点及查询内容设置键；在操作中指定其修改的资源，从而使这些资源的查询失效：

```ts
const { data } = useQuery({
  ...apiQuery('/v1/reports', () => ({ params: { query: { team_id: team.value } } })),
  enabled: () => !!team.value,
})
const remove = useAction((id: string) => unwrap(api.DELETE('/v1/reports/{id}', { params: { path: { id } } })), {
  invalidate: ['reports'],
})
```

不是 API GET 请求的查询（例如查询工作空间的 Sidecar）在 `src/api` 中命名，并使用自己的键；lint 会阻止在页面中使用 `queryKey`。API 描述的列表（例如阶段或权限）来自生成的 `src/api/schema.ts`（`workspaceOutPhaseValues`、`permissionNameValues`）；不要复制该列表。
