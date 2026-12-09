---
title: Templates
---

Templates describe what workspaces run. They are written in the [template language](../using/templates.md) by members of any team and published only once someone with `template:review` has approved them, so that nothing runs in the cluster that nobody has read.

## Reviewing

The **Templates** page has a **Review** tab for holders of `template:review` (the built-in `template_reviewer` and `admin` roles). It lists the templates with a submitted revision; click a template to open its detail page, where the pending revision card at the top shows the document, its problems, its difference to the published revision, and the **Approve** and **Reject** buttons.

- **Approve** publishes the revision. A reviewer cannot approve a revision they wrote; another reviewer does, or someone with `template:manage`. New workspaces are created from it, and existing ones pick it up at their next start.
- **Reject** needs a note telling the author why. The author's next edit starts a new draft.

What to look for: the image and where it comes from, `command` and `args`, `tasks` marked `root: true` (highlighted with a warning banner on the review page and in the approval dialog; read every `init` and `command` script line by line), `public` endpoints (served without the platform's sign-in), the `runtime`, and resource defaults that would exhaust users' quotas.

A submitted revision never changes. If the author withdraws it, it stays withdrawn; an approval therefore always covers the exact document the reviewer read. Approval and rejection are in the audit log as `template.approve` and `template.reject`, with the note.

## Sharing

A template belongs to the team it was written in and only that team's members see and use it. To share it with everyone (`visibility: public`), open the template's detail page and choose **Share with everyone** from the **More actions** (`…`) menu at the top right (requires `template:review`), or call `PATCH /v1/templates/{id}`; to make it team-only again, choose **Limit to the team** from the same menu (requires write access to the template). **Global** templates belong to no team and are available to everyone once published, so they have no team-sharing toggle.

**Disable** and **Delete template** live in the same **More actions** (`…`) menu on the template's detail page (and in the selection bar on the Templates list). **Disabling** a template hides it from everyone outside its team and stops new workspaces from it; existing workspaces keep running with their copy. **Deleting** it keeps existing workspaces too. Templates of a deleted team are deleted with it.

## Device classes and runtimes

GPUs, NPUs and runtimes are offered in the `worker` settings section, and per worker in its overrides. Templates name them; nothing else reaches the pod. A template may name what at least one active worker offers, and its workspaces are placed on a worker that offers all of it.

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

| Field | Meaning |
|---|---|
| `accelerators[].name` | Lower-case DNS label templates refer to. |
| `accelerators[].title` | Display name shown to users. |
| `accelerators[].description` | Optional tier description shown to users; raw Kubernetes resource keys, scheduler names and pod annotations are never exposed to non-administrators. |
| `accelerators[].resource` | Extended resource the device plugin advertises. |
| `accelerators[].extra_resources` | Additional Kubernetes extended resources requested per device unit (emitted in both `requests` and `limits`, requires `accelerator.slices.v1`). |
| `accelerators[].scheduler_name` | Optional Kubernetes `schedulerName` for pods using the class (requires `accelerator.slices.v1`). |
| `accelerators[].annotations` | Optional pod template annotations for the class; platform-managed prefixes (`idekube.io/`, `kubernetes.io/`, `k8s.io/`, `k8s.v1.cni.cncf.io/`) are rejected (requires `accelerator.slices.v1`). |
| `accelerators[].runtime_class` | RuntimeClass the devices need. A template's own `runtime` takes precedence. |
| `accelerators[].node_selector`, `tolerations` | Merged into the pod, to land on the nodes that have the devices. |
| `runtimes` | RuntimeClasses templates may name in `runtime`. |

When several slice classes share the same physical nodes and Kubernetes extended resources (for example `1/2`, `1/4` and `1/8` slices of one NPU or vGPU pool), the agent reports each node's physical extended resources once (globally and per node-selector/toleration pool), and admission checks per-class, per-pool and global bounds so sibling slices cannot oversell the same physical cards.

The default offers one class, `nvidia`, on `nvidia.com/gpu`, and no runtime. A template naming a class or runtime that is not offered cannot be saved or approved. Removing one later stops workspaces that use it from starting, with the code `template_unoffered`; running ones keep running.

A class is also a **tier**: it has its own [price](billing.md#gpu-tiers) and may have its own [quota](quotas.md#per-class-device-limits), on top of the `gpu` total every device counts against. A template can offer several classes and let users choose.

## Example templates

The editor offers ready-made templates for the `idekube-container` images, pinned to a release: VS Code, JupyterLab, a Linux desktop, an AI-agent shell and PyTorch on a GPU. They are a starting point; an administrator usually publishes a few of them to everyone right after installation.
