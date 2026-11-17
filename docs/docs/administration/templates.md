---
title: Templates
---

A template describes what a workspace runs. Templates are shared by all users and edited by accounts with `template:write`.

A template has a unique `name`, a `description`, an `enabled` flag and a `spec`.

## Spec fields

| Field | Default | Meaning |
|---|---|---|
| `image` | required | Container image. |
| `port` | `80` | The single HTTP port the workspace serves on. |
| `command` | `[]` | Overrides the image's entry point. |
| `args` | `[]` | Overrides the image's arguments. |
| `env` | `{}` | Environment variables, name to string value. |
| `home` | `/home/idekube` | Mount path of the home volume. Empty means workspaces of this template have no home volume. |
| `resources.cpu_m` | `2000` | Default CPU limit in millicores (at least 100). |
| `resources.memory_mb` | `4096` | Default memory limit in MiB (at least 128). |
| `resources.storage_mb` | `10240` | Default size of the home volume in MiB. |
| `resources.gpu` | `0` | Default number of GPUs. |
| `gpu_resource` | `nvidia.com/gpu` | Kubernetes resource name GPUs are requested under. |
| `runtime_class` | `""` | RuntimeClass of the pod. |
| `public_paths` | `[]` | Path prefixes served without platform authentication. |

Users may override CPU, memory, GPU and home volume size when they create a workspace, within their quota.

The platform adds `IDEKUBE_WORKSPACE_ID` and `IDEKUBE_USER` to the environment of every workspace.

### Unknown fields are preserved

The spec is stored exactly as written. Fields this version does not know are kept and ignored, never rejected, so a spec written for a plugin or a newer release still loads. In API responses `spec` is the stored document and `resolved` is how the platform reads it, with defaults filled in.

## Example: an `idekube-container` image

Images of the `idekube-container` family serve everything on a single port, 80. Listing `/ssh` as a public path lets clients that cannot carry the browser session reach that endpoint; the image is then responsible for authenticating those requests itself.

```json
{
  "name": "coder",
  "description": "VS Code in the browser",
  "spec": {
    "image": "ghcr.io/idekube-project/idekube-container-coder:latest",
    "port": 80,
    "public_paths": ["/ssh"],
    "resources": {"cpu_m": 2000, "memory_mb": 4096, "storage_mb": 10240, "gpu": 0}
  }
}
```

Create it on the Templates page or with `POST /v1/templates`.

A GPU template additionally sets `resources.gpu`, and `runtime_class` or `gpu_resource` where the cluster needs them. Users need a non-zero `gpu` quota to start such a workspace.

## How workspaces follow a template

A workspace keeps its own copy of the spec. The copy is taken:

- when the workspace is created;
- every time the workspace is started, if its template still exists and is enabled;
- when the workspace is moved to another template.

Editing a template therefore does not disturb running workspaces; they pick the change up at their next start.

- **Disabling** a template hides it from users without `template:write` and prevents new workspaces from it. Existing workspaces keep working with the copy they have.
- **Deleting** a template leaves its workspaces in place, with their last copy of the spec.
