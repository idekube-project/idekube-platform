---
title: 模板
---

模板描述工作空间运行的内容。任何团队的成员都可以使用[模板语言](../using/templates.md)编写模板，但只有拥有 `template:review` 权限的人通过后才会发布，确保集群不会运行无人审阅过的内容。

## 审核 {#reviewing}

**模板**页面为拥有 `template:review` 权限的人（内置 `template_reviewer` 和 `admin` 角色）提供**待审核**选项卡，列出已有修订被提交审核的模板。点击列表中的模板打开其详情页，顶部的待审核修订卡片会显示文档、存在的问题、与已发布修订的差异，以及右上角的**通过**和**驳回**按钮。

- **通过**会发布该修订。审核人不能通过自己编写的修订；必须由另一位审核人或拥有 `template:manage` 权限的人通过。新工作空间将从该修订创建，已有工作空间会在下次启动时采用它。
- **驳回**需要填写说明，告知作者驳回原因。作者下次编辑时会开始新的草稿。

需要检查的内容包括：镜像及其来源、`command` 和 `args`、标记为 `root: true` 的 `tasks`（审核页面和通过对话框中会以警告横幅突出显示；逐行阅读每个 `init` 和 `command` 脚本）、`public` 端点（无需登录平台即可访问）、`runtime`，以及会耗尽用户配额的默认资源。

已提交的修订绝不会改变。如果作者撤回，该修订会一直保持撤回状态；因此，通过操作始终只针对审核人实际阅读的文档。通过和驳回会连同说明一起，分别以 `template.approve` 和 `template.reject` 记录在审计日志中。

## 分享 {#sharing}

模板属于编写时所在的团队，只有该团队的成员才能看到和使用它。要将其分享给所有人（`visibility: public`），请打开该模板的详情页，点击右上角的**更多操作**（`…`）菜单并选择**分享给所有人**（需要 `template:review` 权限），或调用 `PATCH /v1/templates/{id}`；要恢复为仅限本团队，可在同一菜单中选择**仅限本团队**（只需要对该模板的写权限）。**全局**模板不属于任何团队，发布后所有人即可使用，因此没有团队分享开关。

**停用**和**删除模板**同样位于模板详情页右上角的**更多操作**（`…`）菜单中（也可以在模板列表的多选操作栏中批量执行）。**停用**模板会向团队以外的所有人隐藏它，并阻止用它创建新工作空间；已有工作空间会继续使用各自的副本运行。**删除**模板同样会保留已有工作空间。团队被删除时，其模板也会一并删除。

## 设备类别和运行时 {#device-classes-and-runtimes}

GPU、NPU 和运行时由 `worker` 设置部分提供，也可在每个工作节点的覆盖设置中单独提供。模板中指定这些名称；除此之外的任何内容都不会传入 Pod。模板可以指定至少一个活跃工作节点提供的类别或运行时，其工作空间会被调度到提供全部所需内容的工作节点上。

```yaml
worker:
  accelerators:
    - name: nvidia            # what templates write as resources.accelerator.class
      title: NVIDIA GPU       # shown to users
      resource: nvidia.com/gpu
      runtime_class: nvidia   # optional, for clusters where GPUs need a RuntimeClass
    - name: ascend-910b3-1-4
      title: Ascend 910B3 · 1/4
      description: 16 GB HBM · course labs
      resource: huawei.com/Ascend910B3
      extra_resources:
        huawei.com/Ascend910B3-memory: 16000
      node_selector: {accelerator: ascend-910b3}
      tolerations:
        - {key: huawei.com/Ascend910B3, operator: Exists, effect: NoSchedule}
    - name: a100-1-4
      title: NVIDIA A100 · 1/4
      description: 20 GB VRAM · 25% compute
      resource: nvidia.com/gpu
      extra_resources:
        nvidia.com/gpumem: 20480
        nvidia.com/gpucores: 25
      scheduler_name: hami-scheduler
      annotations:
        nvidia.com/use-gputype: A100
      node_selector: {gpu-model: a100}
  runtimes: [kata]
```

| 字段 | 含义 |
|---|---|
| `accelerators[].name` | 模板引用的小写 DNS 标签。 |
| `accelerators[].title` | 向用户显示的名称。 |
| `accelerators[].description` | 可选的档位说明，向用户显示；原始 Kubernetes 资源键、调度器名称和 Pod 注解绝不会向非管理员公开。 |
| `accelerators[].resource` | 设备插件公布的扩展资源。 |
| `accelerators[].extra_resources` | 每单位设备额外申请的 Kubernetes 扩展资源（同时写入 `requests` 和 `limits`，需要 `accelerator.slices.v1`）。 |
| `accelerators[].scheduler_name` | 使用该类别的 Pod 的可选 Kubernetes `schedulerName`（需要 `accelerator.slices.v1`）。 |
| `accelerators[].annotations` | 该类别的可选 Pod 模板注解；平台管理的前缀（`idekube.io/`、`kubernetes.io/`、`k8s.io/`、`k8s.v1.cni.cncf.io/`）会被拒绝（需要 `accelerator.slices.v1`）。 |
| `accelerators[].runtime_class` | 设备所需的 RuntimeClass。模板自身的 `runtime` 优先。 |
| `accelerators[].node_selector`、`tolerations` | 合并到 Pod 中，使其调度到拥有这些设备的节点上。 |
| `runtimes` | 模板可以在 `runtime` 中指定的 RuntimeClass。 |

当多个切片类别共享相同的物理节点和 Kubernetes 扩展资源（例如同一个 NPU 或 vGPU 池的 `1/2`、`1/4` 和 `1/8` 切片）时，Agent 会分别按全局以及每个节点选择器/容忍度池，只上报一次各节点的物理扩展资源；准入检查会核对每个类别、每个池以及全局的上限，防止同级切片超售同一物理卡。

默认提供一个类别 `nvidia`，使用 `nvidia.com/gpu`，不提供运行时。模板如果指定未提供的类别或运行时，将无法保存或通过。之后移除某个类别或运行时，会阻止使用它的工作空间启动，并报告 `template_unoffered`；正在运行的工作空间会继续运行。

类别也是一个**档位**：它有自己的[价格](billing.md#gpu-tiers)，也可以有自己的[配额](quotas.md#per-class-device-limits)；此外，每台设备仍计入 `gpu` 总额。一个模板可以提供多个类别，让用户选择。

## 示例模板 {#example-templates}

编辑器为 `idekube-container` 镜像提供固定到特定发布版本的现成模板：VS Code、JupyterLab、Linux 桌面、AI 智能体 Shell 和使用 GPU 的 PyTorch。它们是起点；管理员通常会在安装后立即将其中几个发布给所有人。
