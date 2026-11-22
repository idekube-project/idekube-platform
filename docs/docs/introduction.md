---
slug: /
title: Introduction
---

IDEKube Platform is a control plane that gives each user browser-accessible development workspaces on Kubernetes. A workspace is a container, typically from the `idekube-container` image family, served on its own host name and protected by the platform's sign-in.

The platform consists of an API server (Go), a web UI (Vue 3 single-page application), PostgreSQL and Valkey. It is installed with a Helm chart.

## Concepts

| Concept | Meaning |
|---|---|
| **User** | An account that signs in with a password or through an identity provider. A user has exactly one role and owns workspaces and volumes. |
| **Workspace** | A running or stopped container created from a template, with CPU, memory and GPU limits. It is served on `<id>.<workspace domain>`. |
| **Volume** | A persistent disk. Each workspace gets a home volume when its template defines a home path; additional volumes can be created and mounted by one workspace at a time, or by several at once, read-only if wanted, when shared. |
| **Template** | A document in the template language describing what a workspace runs: image, default resources, devices, endpoints. Written in a team, published once reviewed. |
| **Role and permission** | Routes require permissions such as `workspace:manage`. A role is a named set of permissions. The built-in roles are `user`, `admin` and `super_admin`. |
| **Quota** | Per-user limits on the number of workspaces, CPU, memory, GPU and storage. A platform default applies unless a user has an individual quota. |

## Architecture at a glance

```mermaid
flowchart LR
  browser([Browser])
  subgraph cluster[Kubernetes cluster]
    ingress[ingress-nginx]
    subgraph cp[Control plane]
      fe[Frontend]
      api[API server replicas]
      pg[(PostgreSQL)]
      vk[(Valkey)]
    end
    subgraph wsns[Workspaces namespace]
      ws[Workspace: StatefulSet, NetworkPolicy]
      pvc[(Volume: PersistentVolumeClaim)]
    end
  end
  browser -->|platform host| ingress
  browser -->|workspace host| ingress
  ingress -->|/| fe
  ingress -->|/v1| api
  ingress -.->|auth subrequest| api
  ingress --> ws
  api --> pg
  api --> vk
  api -->|reconcile| ws
  api -->|reconcile| pvc
  ws --- pvc
```

- **Desired state lives in PostgreSQL.** API requests only change rows. A reconciler in every API server replica drives the cluster towards those rows and records what it observes. See [Desired state and reconciliation](architecture/reconciliation.md).
- **Workspaces are plain Kubernetes objects**: a StatefulSet of one pod, a NetworkPolicy when its network is restricted, and a PersistentVolumeClaim per volume. See [Worker contract and Kubernetes driver](architecture/worker.md).
- **Access to a workspace is authorized by the platform** through the ingress controller's external authentication. See [Workspace access](architecture/workspace-access.md).
- **Valkey** holds refresh tokens, sign-in state and activity timestamps, and carries change notifications between replicas. It is never the source of truth for resources.

## Where to go next

- Try it on a laptop: [Local cluster](getting-started/local-cluster.md).
- Install it on a real cluster: [Install with Helm](getting-started/install.md).
- Operate it: [Runtime settings](administration/settings.md).
- Use it: [Workspaces](using/workspaces.md).
- Change it: [Development setup](development/setup.md).
