---
title: 编写插件
sidebar_label: 插件
---

插件无需修改平台即可为其添加功能：自己的表、操作、设置、权限、后台工作和页面，以及它在平台功能中的部分，例如模板、工作空间及其 Sidecar 和发生的事件。插件会被编译进平台，并在运行时开启和关闭（管理员说明见[插件](../administration/plugins.md)）。

本页介绍插件可以接入的每个位置。本仓库的插件位于 `backend/plugins/<name>/` 和 `frontend/src/plugins/<name>/`；`backend/tests/plugins_test.go` 中有一个使用所有钩子的小插件。

## 模块 {#the-module}

插件是带有 `Plugin` 描述的[模块](../architecture/overview.md#modules)。其构造函数接收共享依赖及其所基于的内置服务：

```go title="backend/plugins/greeting/greeting.go"
package greeting

func New(d *module.Deps, p *modules.Platform) *module.Module {
	return &module.Module{
		Name: "greeting",
		Plugin: &plugin.Info{
			Title:       "Greetings",
			Description: "Greets people when their workspace starts.",
			// Optional: list other plugins this plugin requires (built-in modules such as notification are always on).
		},
		Migrations: migrations, // fs.FS of its goose migrations
		Routes:     routes,
		Settings:   []settings.Entry{Section},
		Actions:    []string{"greeting.send"},
		Public:     module.Tells(public), // under "greeting" in /v1/meta while it is on
		Handlers:   []events.Handler{{On: "workspace.running", Run: greet}},
	}
}
```

`modules.Platform` 持有内置服务：`Users`、`Teams`、`Workers`、`Templates`、`Workspaces` 和 `Volumes`。`Name` 也是插件的名称，用于 `plugins` 设置节、其任务类型及其表名。

| `plugin.Info` | 含义 |
|---|---|
| `Title`、`Description` | 显示在**插件**页上。 |
| `Requires` | 它所依赖的插件。只有在这些插件开启后它才能开启，这些插件只有在它关闭后才能关闭，并且它只在这些插件开启时运行。 |
| `Disable` | 在关闭它的事务中运行。如果发生错误（例如与它仍管理的内容冲突），它会保持开启。 |

### 关闭时 {#while-it-is-off}

- 其操作返回 404 和错误码 `plugin_disabled`。通过 `a.HandleFunc` 注册、位于 Huma 之外的路由也返回相同结果；表单提交、回调等应使用它，而不是 `a.Mux`。
- 其任务不会被认领，不能手动启动，关闭时已排队的任务会失败。
- 事件不会到达其处理器，平台会跳过其模板字段及其对工作空间的贡献。
- 其协调器会继续运行。它在数据库之外管理的任何内容都必须收敛到关闭状态，例如删除它创建的内容。

### 经由其他站点的流程 {#a-flow-through-another-site}

将浏览器发送到其他站点再返回的授权（例如连接账户的 OAuth 流程）会绑定到发起它的浏览器：`api.Flow` 提供开始时要设置的 Cookie 以及流程状态所保存的内容，返回时通过 `api.Bound` 检查浏览器的 Cookie。没有这种绑定，某人发起的流程链接就会在任何打开它的浏览器中完成，并归属于发起者。

## 数据表 {#tables}

插件的迁移位于自己的目录中，在内置迁移之后应用，并记录在独立的版本表 `goose_<name>` 中。无论插件是否开启，迁移都会运行，因此开启插件是即时的，关闭插件也会保留其数据。必须遵守两条规则，插件违反规则时 `idekube migrate` 会失败：

- 其表命名为 `<name>_...`，使插件之间不会冲突。
- 从其表到其他表的引用必须使用 `ON DELETE CASCADE` 或 `ON DELETE SET NULL`。平台会直接删除工作空间、存储卷等资源的行，绝不等待插件。

按照其他插件的配置块，在 `backend/sqlc.yaml` 中添加一个配置块，其 schema 列出服务器、内置模块和该插件自身的迁移，然后运行 `make gen`。使用 `Migrations: module.Migrations(migrations)` 嵌入迁移。

## 事件 {#events}

处理器处理一种类型的事件。每个处理器都作为独立类型的任务 `<plugin>.on.<type>` 运行，并在变更的事务中入队，因此它恰好会在变更提交时得知变更，失败时还会再次运行。

- 每条[审计](../administration/observability.md#audit-log)记录都会发布，其操作就是事件类型：详细信息中带有 `reason` 的 `workspace.stop`、`template.approve`、`auth.login` 等。
- 工作空间模块发布其协调器观察到的结果：`workspace.running` 和 `workspace.failed`，每次启动只发布一次，无论中间阶段如何变化。

每种类型都由发布它的模块在 `Actions`（其审计的操作）或 `Events`（其余事件）中声明；插件的事件命名为 `<plugin>.*`。如果处理器使用任何模块都未声明的类型，组装会失败，因此拼错的 `On` 会立即被发现，而不是永远不被调用。API 将审计操作列为枚举 `AuditAction`，前端的审计筛选器根据它生成。

事件的 `ID` 标识一次发生：处理器据此让操作具有幂等性，例如在自己的表中为事件 ID 添加唯一约束。同一次发生在一周内再次发布时，不会到达任何处理器。

## 模板 {#templates}

插件使用 Go 类型为[模板语言](../using/templates.md)添加一个顶级字段：

```go
type field struct {
	Message string `json:"message" minLength:"1" maxLength:"200"`
}

p.Templates.Extend(template.Field("greeting", "greeting", func(f field) []template.Problem {
	return nil // rules the type cannot state; paths are relative to the field
}))
```

写入模板时，会根据字段类型和插件规则检查该字段，其问题会像其他字段一样定位。`GET /v1/template-language` 使用其 JSON Schema 向编辑器描述该字段。模板在使用时绝不会重新检查，因此开启规则更严格的插件不会破坏任何工作空间。插件关闭时，该字段是未知字段：会被保留、发出警告并忽略。使用 `template.Extract[field](document, "greeting")` 从工作空间存储的文档中读取它。

## 工作空间 {#workspaces}

插件通过 `p.Workspaces.Contribute(...)` 为工作空间做出贡献。每个钩子都是可选的，看到的工作空间均为 `workspace.Seen`，即插件可知信息的副本：其 ID、团队、创建者、模板、工作节点、是否位于创建者的个人团队，以及其规格。`Plugin` 指定做出贡献的模块；如果该名称不属于构建中的任何模块，则视为关闭。

```go
p.Workspaces.Contribute(workspace.Extend(workspace.Contribution{
	Plugin:    "greeting",
	Provision: provisioned,
}, workspace.Extension[Asked, Told]{
	Key:     "greeting",
	Admit:   admit,   // func(ctx, tx, *workspace.Admission, *Asked) error
	Created: created, // func(ctx, tx, workspace.Seen, *Asked) error
	Output:  told,    // func(ctx, q, ids) (map[string]Told, error)
}))
```

| 钩子 | 运行时机 |
|---|---|
| `Provision` | 每当工作空间的 Sidecar 请求其提供的内容时运行，通过 `workspace.Provisioning` 添加工作空间启动时具备的内容：环境变量、要克隆的仓库、要解压的归档、Git 凭据。当它读取的内容发生变化时，在同一事务中提高受影响工作空间的 `config_revision`；插件开启或关闭时，平台会执行此操作。 |
| `Manages` | 显示工作空间，或有人请求修改工作空间、其变量或网络规则、扩增其主目录时运行。它列出那些作为自身某个整体的组成部分来修改的工作空间，API 随后会拒绝单独修改这些工作空间（`workspace_managed`），并将其显示为 `managed`。平台自身执行的操作（例如停止闲置工作空间）不会被拒绝。 |

`Extension` 是插件在工作空间中位于其 `Key` 下的部分：创建工作空间时，请求可以在 `extensions` 中向它询问的内容（`Asked`），以及读取工作空间时插件在那里告知的内容（`Told`）。两者都是 Go 类型，API 将其描述为插件在 `WorkspaceExtensionsAsked` 和 `WorkspaceExtensions` 中的属性；前端从生成的类型中读取它们。请求的内容会先根据类型检查，再交给钩子处理。

| 钩子 | 运行时机 |
|---|---|
| `Admit` | 创建工作空间时，在创建事务中、团队锁定之后且配额检查之前运行，并接收请求的内容或 nil。它可以拒绝工作空间，或在 `Admission` 上设置其 CPU 和内存。插件锁定自己的行时，顺序在团队之后、工作空间之前。 |
| `Created` | 工作空间的行创建后运行，用于保存插件持有的相关信息。 |
| `Output` | 列出或读取工作空间时运行，用于告知它拥有信息的工作空间。 |

任何要求未开启插件提供内容的请求都会被拒绝。

插件不了解如何告知工作节点：它既不导入工作节点契约（`backend/gen`），也不导入 `backend/worker`，`archtest` 会检查这一点。平台自身的模块还有两个钩子 `Spec` 和 `Sidecar`，它们向该契约本身的消息添加内容并随其变化：工作空间的网络策略和集群的成组调度就是这样添加的。

像[集群](../using/clusters.md)一样管理工作空间的模块，通过 `Workspaces.Create`（使用 `Group` 将工作空间放置在能容纳全部工作空间的位置）、`CreateLike`（像其中一个工作空间一样创建另一个）、`Fits`、`Start`、`Stop`、`Update`、`Delete`、`SetMounts`、`Reapply` 和 `Reconfigure` 操作它们，并通过相应模块的服务操作其变量和网络规则。对于它管理的工作空间，这些操作不会被拒绝：模块会先为操作者授权并锁定团队。

### 预配步骤 {#provisioning-steps}

Sidecar 在模板任务运行前放置文件：以工作空间用户的身份逐步执行，每一步都报告为工作空间的任务之一。步骤的目录一旦存在，该步骤就已完成；失败时不会留下任何内容，因此下次启动时会重试。贡献在其 `Provision` 钩子中添加步骤：

```go
func provisioned(ctx context.Context, q db.DBTX, w workspace.Seen, p *workspace.Provisioning) error {
	p.Clone("repo", "project", url, "main")
	return nil
}
```

## 用户界面 {#the-ui}

插件的 UI 是 `frontend/src/plugins/<name>/index.ts` 中的一个定义，按位置自动发现：

```ts
export default defineModule({
  name: 'greeting',
  routes: [
    {
      path: 'greetings',
      name: 'greetings',
      component: () => import('./Greetings.vue'),
      meta: { menu: { group: 'main', icon: Hand } },
    },
  ],
  slots: { 'workspace.form': defineAsyncComponent(() => import('./GreetingField.vue')) },
  profileTabs: [{ value: 'greetings', component: defineAsyncComponent(() => import('./Tab.vue')) }],
  messages: { en, zh, fr },
})
```

| 部分 | 显示位置 |
|---|---|
| `routes` | 外壳内的页面，仅在插件开启时可访问。路由的 `meta.permission` 会阻止缺少该权限的人访问；`meta.menu` 会将其列入侧边栏的 `'main'`、`'people'`、`'operations'`、`'integrations'` 或 `'platform'` 组之一，向有权打开它的人显示。 |
| `bare` | 独立页面，位于外壳之外，无需登录即可访问；每个页面都自行让访问者登录，就像其他站点通过票据将用户带入的页面一样。`/lti/` 下的页面可由任何 HTTPS 站点嵌入框架。 |
| `slots.header` | 页头，位于**偏好设置**旁。 |
| `slots['workspace.form']` | 创建工作空间表单中的一个区块。它接收 `asked`，即工作空间以插件名称向插件请求的内容，类型为插件在 `WorkspaceExtensionsAsked` 中的部分，并通过 `update:asked` 发出该值；发出 undefined 表示不请求任何内容。它还接收 `template` 和 `team`。插件只能查看和设置自己的部分。 |
| `slots['workspace.detail']` | 工作空间抽屉中的一个区块；接收 `workspace`。 |
| `slots['workspace.badge']` | 列表中工作空间名称旁；接收 `workspace`。 |
| `slots.logo` | 侧边栏和登录页上的平台标志，替代默认标志；接收 `size`，即 `sm` 或 `lg`。 |
| `paint` | 一个函数，将插件告知 UI 的内容转换为所有页面（包括登录页）的外观：在浅色和深色主题下设置 `<html>` 上的 CSS 自定义属性，以及标签页图标。平台确认插件开启后应用它，插件关闭后移除它，并将其保存在浏览器中，以便下次访问时在任何内容加载前绘制页面。 |
| `settings` | “系统设置”页列出其设置节的位置：`group` 指定其导航组（未指定时为 `integrations`），或者 `page` 指定编辑这些设置的自有路由，使其不列入“系统设置”页。其标签位于 `messages` 的 `settings` 下，路径与平台设置相同。 |
| `profileTabs` | **个人资料**页的标签页。 |
| `messages` | 合并到 `modules.<name>` 下：`title` 和 `description` 是插件在**插件**页上的标题和描述，`nav.<route>` 标记其路由，`tabs.<value>` 标记其标签页。其 `errors` 会并入平台的错误消息，将错误码转换为文字。 |

组件应懒加载，使插件在显示之前不产生开销。它检查的权限必须在生成的 API 类型列出的权限之中。

## 自己的发行版 {#a-distribution-of-your-own}

本仓库之外的插件是独立的 Go 模块和前端目录。发行版是 `backend/cmd/idekube/main.go` 的副本，其 `build` 会追加这些插件；前端构建则将其 UI 放在 `src/plugins` 中。随后，`make gen` 会在用于生成前端客户端的 OpenAPI 文档中描述这些插件的操作。
