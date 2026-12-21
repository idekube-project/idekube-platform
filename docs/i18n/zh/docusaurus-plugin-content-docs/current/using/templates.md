---
title: 编写模板
---

模板描述工作空间运行的内容。它是用 IDEKube 模板语言编写的简短 YAML 文档，在你的某个团队中编写，经审核后才能供人运行。

**模板**页面会在**目录**下列出你可以用来创建工作空间的模板，并在**本团队**下列出侧边栏中所选团队的模板，包括草稿。

![模板页面](img/templates.png)

```yaml
name: VS Code
description: VS Code with Miniconda in the browser.
tags: [vscode, python]
image: ghcr.io/idekube-project/idekube-container-coder:conda-v0.8.3

resources:
  cpu: 2
  memory: 4Gi
  storage: 10Gi

endpoints:
  - name: VS Code
    path: /coder/
  - name: SSH
    path: /ssh
    protocol: ssh
```

模板页面的编辑器以 [`idekube-container`](https://github.com/idekube-project/idekube-container) 系列每个镜像的示例为起点，在你输入时检查文档，并指出每个问题所在的行。

## 全局模板 {#global-templates}

不属于任何团队的模板是**全局**模板，由平台自己提供：一旦发布修订，所有人都可以用它创建工作空间，只有拥有 `template:manage` 权限的人才能更改它。拥有该权限的人可以在编辑器中开启**全局模板**，或在 `POST /v1/templates` 中使用 `"global": true` 来创建全局模板。同时拥有 `template:manage` 和 `team:manage` 权限的人可以在模板页面看到所有模板，并通过**移动**将模板转到另一个团队或设为全局（调用 `POST /v1/templates/{id}/move`，传入 `team_id` 或 `null`）。模板移动后，由它创建的工作空间保持不变，仍可从该模板启动。

只有团队模板才提供**分享给所有人**和**仅限本团队**操作。要限制全局模板的可见范围，请先把它移到团队。

## 从草稿到发布 {#from-draft-to-published}

```mermaid
stateDiagram-v2
  [*] --> draft: create or edit
  draft --> pending: submit
  pending --> approved: a reviewer approves
  pending --> rejected: a reviewer rejects, with a note
  pending --> withdrawn: you withdraw it
  approved --> [*]: published
```

1. **编写草稿。** 创建模板或编辑模板都会保存一个草稿修订。草稿可以保存任意多次，但不能包含错误；警告不影响保存。
2. **提交审核。** 已提交的修订不会再发生变化，因此审核人通过的就是他们阅读的确切内容。如需更改，请先撤回；下次编辑会开始一个新的草稿。
3. **等待审核。** 拥有 `template:review` 权限的人在**待审核**选项卡中打开该模板，在顶部的待审核修订卡片中点击**通过**（这会将其发布）或附上说明点击**驳回**。审核人可以看到它与已发布修订之间的差异。

工作空间只会从**已发布**修订创建。发布新修订不会影响正在运行的工作空间：工作空间会在下次启动时采用模板当前发布的修订，除非其用户已在设置中关闭**采用模板的新版本**。工作空间运行的修订会显示在其页面上，有更新的修订时也会显示。

可以更改模板的人可以从模板菜单中**要求使用**其已发布修订，让由它创建的每个工作空间都使用该修订：每个工作空间都会在下次启动时采用，无论其用户如何选择；也可以选择**立即要求升级并重启**立即生效（`POST /v1/templates/{id}/require`）。工作空间的创建者会收到通知，每个工作空间都会记录 `workspace.require_revision` 审计事件。删除模板时，平台会说明有多少工作空间由它创建：这些工作空间会保留自己的副本并继续启动，但不会再采用新修订。停用模板则可以为它们保留模板。

谁可以执行哪些操作：

| | |
|---|---|
| 编写和提交 | 模板所在团队中拥有 `template:author` 权限的成员（每个账户都拥有该权限）。成员可以更改自己创建的模板；团队管理员可以更改所有模板。 |
| 查看草稿和历史 | 模板所在团队的成员，以及拥有 `template:read` 或 `template:review` 权限的人。 |
| 通过或驳回 | 拥有 `template:review` 权限的人只能通过他人编写的模板；拥有 `template:manage` 权限的人也可以通过自己编写的模板。 |
| 使用 | 模板所在团队的成员；审核人在模板详情页右上角的**更多操作**（`…`）菜单中选择**分享给所有人**后，所有人都可以使用（全局模板发布后即对所有人可用）。 |

## 模板语言 {#the-language}

展开 YAML 别名后，包含结构开销的模板及其 JSON 表示均不能超过 256 KiB。嵌套最多 128 层。省略 CPU 或内存字段时使用默认值，不能显式填写空值或 null。

模板是一个 YAML 映射（JSON 也可以，因为它也是 YAML）。这里未列出的字段会保留并忽略，因此为插件或更新版本编写的模板仍可加载；编辑器会警告这些字段，以防出现拼写错误。名称以 `x-` 开头的字段由你自行使用，永远不会触发警告。

| 字段 | 默认值 | 含义 |
|---|---|---|
| `version` | `1` | 模板语言的版本。 |
| `name` | 必填 | 显示在目录中。 |
| `description` | | 显示在目录中。 |
| `tags` | `[]` | 最多 16 个用于查找模板的词。 |
| `image` | 必填 | 容器镜像，例如 `ghcr.io/org/image:tag`。 |
| `command`、`args` | 镜像的值 | 覆盖镜像的入口点及其参数。编辑器会对 `command` 发出警告：没有镜像自己的启动脚本，工作空间就不会获得变量、实时 SSH 密钥或任务。 |
| `env` | `{}` | 环境变量，由名称映射到字符串值。 |
| `port` | `80` | 镜像提供服务的唯一 HTTP 端口。 |
| `home` | `/home/idekube` | 工作空间主目录卷的挂载位置。`""` 表示工作空间没有主目录卷。 |
| `health` | `/health` | 工作空间就绪后返回 `200` 的路径。`""` 表示改为等待端口接受连接，适用于没有此类路径的镜像。 |
| `runtime` | 集群默认值 | 管理员提供的运行时，例如用于更强隔离的 `kata`。 |
| `networks` | `[]` | 管理员提供的、通过 Multus 挂接的辅助网络。保留功能：尚未与 Multus 一同测试。 |
| `resources.cpu` | `2` | 默认 CPU 上限：核数，或 `500m` 这样的毫核数。至少为 `100m`。 |
| `resources.memory` | `4Gi` | 默认内存上限，至少为 `128Mi`。 |
| `resources.storage` | `10Gi` | 主目录卷的默认大小。 |
| `resources.shm` | 运行时的值（64 MiB） | `/dev/shm` 的大小。它属于内存，计入内存上限。 |
| `resources.accelerator.class` | | 管理员提供的设备类别，例如 `nvidia`。未配置加速器时，由该模板创建的工作空间没有 GPU 或 NPU，除非用户自行请求其工作节点提供的任意类别。 |
| `resources.accelerator.classes` | `[class]` | 用户可改为从中选择的类别，例如 `[t4, a100]`；指定 `class` 时，它必须是其中之一并作为默认值，否则默认使用第一个类别。 |
| `resources.accelerator.count` | `1` | 默认设备数量；`0` 表示设备为可选项。 |
| `endpoints` | `[]` | 值得直接打开的工作空间路径，见下文。 |
| `tasks` | `[]` | 工作空间启动时运行的 Shell 命令，见下文。 |

大小使用 Kubernetes 数量格式：`512Mi`、`4Gi`、`1.5Gi`，或使用十进制幂的 `10G`。**不带单位的数字按字节计算**，因此应写 `memory: 4Gi`，而不是 `memory: 4096`。

用户可以在配额范围内，于创建工作空间时更改 CPU、内存、设备和主目录卷大小；模板只设置默认值。

平台会向每个工作空间的环境中添加 `IDEKUBE_WORKSPACE_ID` 和 `IDEKUBE_USER`。

### 端点 {#endpoints}

`idekube-container` 系列的镜像在 80 端口上按服务路径提供所有内容。端点会列出这些路径，使工作空间页面可以提供每个服务的入口：

```yaml
endpoints:
  - name: Desktop
    path: /vnc/
  - name: VS Code
    path: /coder/
  - name: SSH
    path: /ssh
    protocol: ssh
```

| 字段 | 含义 |
|---|---|
| `name` | 显示在工作空间页面上；在模板内必须唯一。 |
| `path` | 绝对 URL 路径；在模板内必须唯一。 |
| `protocol` | `http`（默认），或用于通过 WebSocket 隧道连接 SSH 服务器的 `ssh`。最多一个 SSH 端点。 |
| `public` | 无需平台登录即可提供该路径。镜像必须自行保护它。 |

`ssh` 端点始终无需平台登录即可访问：SSH 使用密钥进行身份验证。只要创建者仍是工作空间所在团队的成员，工作空间就会接受其 [SSH 密钥](account.md)。个人资料中添加或移除密钥会在几秒内生效，无需重启。请参阅[工作空间](workspaces.md#connect-over-ssh)。

### 任务 {#tasks}

任务在工作空间启动时运行。默认情况下（`root: false`），每个任务都会以工作空间用户身份在主目录中后台运行，并使用用户的[变量](account.md#environment-variables)，此时编辑器已经可以使用：

```yaml
tasks:
  - name: deps                       # lower-case letters, digits and dashes
    init: pip install -r requirements.txt
  - name: notebook
    command: jupyter lab --port 8888 --no-browser
  - name: system-setup
    root: true
    init: |
      set -e
      mkdir -p /etc/idekube
```

- `init` 在每个主目录卷上只运行一次：首次启动时运行，之后只有使用新的主目录卷时才再次运行。如果设置了 `home: ""`，请自行在已挂载的存储卷上保证幂等性。任务的 `init` 失败后，该任务会停在这里。
- `command` 在每次启动时运行，位于 `init` 之后。
- `root`（可选，默认 `false`）以 `root` 身份在清洗后的环境中运行任务（`env -i`、`HOME=/root`、`bash --noprofile --norc`）：
  - `root` 任务的 `init` 会在 `50-idekube.sh` 内**按声明顺序同步**运行，先于 `supervisord` 启动工作空间服务，并阻塞就绪状态直至完成（计入 `start_timeout_s`）。它的哨兵文件位于容器 rootfs（`/var/lib/idekube/tasks/<name>`，权限为 `0700 root:root`），因此每次全新容器启动时都会运行一次。
  - `root` 任务的 `command` 会在 `init` 成功后，通过专用的 `user=root` `supervisord` 程序运行。
  - 包含 `root: true` 任务的模板会在编辑器中触发警告，必须经审核批准（`template:review`）后才能供人启动，并且只会在声明支持 `task.root.v1` 的工作节点上运行。
- 一个任务可以包含 `init`、`command` 或两者；最多 16 个任务，名称必须各不相同，每个脚本最大 16 KiB。

非 root 任务的输出保存在 `/run/idekube-tasks/<name>.log`（以及 `<name>.exit`），root 任务的输出则隔离保存在 `/run/idekube-tasks/root/<name>.log`（以及 `<name>.exit`）；工作空间的**任务**面板会显示这两类输出。模板编辑器还提供结构化的**任务**部分，与 YAML 文档双向同步。任务需要 `idekube-container` 系列的镜像，其启动过程会运行平台钩子。

任务控件可以读取 YAML 别名和合并的默认值。更改继承的脚本或关闭**以 root 身份运行**时，会为该任务写入显式覆盖；其他任务保留原值。你也可以先向空文档添加任务，再在 YAML 中填写必需的模板字段。

### 插件字段 {#fields-of-plugins}

已开启的插件可以添加顶层字段。插件开启时，这些字段会像其他字段一样接受检查；插件关闭时，这些字段会保留但被忽略。编辑器会列出这些字段。例如，[Git](../plugins/git.md) 插件会读取 `git:`，即每个工作空间要克隆的仓库。名称以 `x-` 开头的字段不会被平台及其插件改动。

### 加速器 {#accelerators}

```yaml
resources:
  cpu: 8
  memory: 32Gi
  shm: 8Gi
  accelerator:
    class: nvidia
    count: 1
```

管理员定义设备类别，每种设备对应一个类别：它决定以哪个 Kubernetes 资源名称申请设备、哪些节点拥有这些设备，以及需要哪个运行时。类别同时也是价格档位。编辑器会列出可用的类别和运行时。

要让用户选择档位，请列出类别：

```yaml
resources:
  accelerator:
    classes: [t4, a100]   # T4 by default, A100 for those who need it
    count: 1
```

工作空间会选择一个类别和数量；拥有 `gpu` 配额的用户之后可以更改两者。

## 通过 API 操作 {#through-the-api}

```shell
# Check a document without saving it.
curl -H "Authorization: Bearer $TOKEN" -X POST $API/v1/template-language/check \
  -d "$(jq -n --rawfile source vscode.yaml '{source: $source}')"

# Create it in your personal team (or pass team_id), then submit revision 1.
curl ... -X POST $API/v1/templates -d "$(jq -n --rawfile source vscode.yaml '{source: $source}')"
curl ... -X POST $API/v1/templates/$ID/revisions/1/submit
```

`PUT /v1/templates/{id}/draft` 保存下一个草稿；`GET /v1/template-language` 列出设备类别、运行时和示例。
