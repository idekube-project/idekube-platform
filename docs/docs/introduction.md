---
slug: /
title: Introduction
---

IDEKube Platform is a control plane that gives each user browser-accessible development workspaces on Kubernetes. A workspace is a container, typically from the `idekube-container` image family, served on its own host name and protected by the platform's sign-in.

The platform consists of a control plane — API server replicas (Go), a web UI (Vue 3 single-page application), PostgreSQL and Valkey — and one or more **workers**, each running stateless worker agents, an Envoy gateway and a native sidecar per workspace. It is installed with Helm charts, or its control plane on one host with Docker Compose.

## Concepts

| Concept | Meaning |
|---|---|
| **User** | An account that signs in with a password or through an identity provider. A user may hold multiple roles, has a personal team, and can belong to shared teams. |
| **Team** | The owner of workspaces, volumes and templates, and the boundary of quotas and billing credits. Every account has a personal team; shared teams let members collaborate with team roles (`owner`, `admin`, `member`, `viewer`). |
| **Worker** | A Kubernetes cluster, or a namespace of one, running worker agents and an Envoy gateway. Agents dial the control plane over a WebSocket link and reconcile workspaces and volumes in their cluster. |
| **Workspace** | A running or stopped container created from a template, with CPU, memory and accelerator limits plus a native sidecar container. It is served on `<id>.<workspace domain>` through its worker's gateway. |
| **Volume** | A persistent disk owned by a team. Each workspace gets a home volume when its template defines a home path; additional volumes can be mounted by one workspace at a time, or by several at once when shared, and archived to object storage. |
| **Template** | A document in the template language describing what a workspace runs: image, default resources, devices, endpoints and tasks. Written in a team, published once reviewed. |
| **Role and permission** | Routes require permissions such as `workspace:manage`. A role is a named set of permissions, and an account may hold several. Nine roles are built in (`super_admin`, `admin`, `operator`, `monitor`, `hr`, `template_reviewer`, `billing_admin`, `auditor`, `user`), alongside custom roles. |
| **Quota** | Per-team limits on workspaces, CPU, memory, storage, archives, bandwidth and accelerators. Platform defaults or billing plans apply unless overridden per team. |

## Architecture at a glance

```mermaid
flowchart LR
  browser([Browser])
  subgraph cp[Control plane]
    fe[Web UI]
    api[API server replicas]
    pg[(PostgreSQL)]
    vk[(Valkey)]
    api --- pg
    api --- vk
  end
  subgraph wk[Worker cluster]
    gw[Envoy gateway]
    agent[Worker agents]
    subgraph wsns[Workspaces namespace]
      ws[Workspace pod: container + sidecar, NetworkPolicy]
      pvc[(Volume: PersistentVolumeClaim)]
    end
    gw -. authorize .-> agent
    gw --> ws
    agent -->|apply| ws
    agent -->|apply| pvc
    ws --- pvc
  end
  browser -->|platform host| fe
  fe -->|/v1| api
  browser -->|"&lt;id&gt;.ws.example.org"| gw
  agent <==>|WebSocket link| api
```

- **Desired state lives in PostgreSQL.** API requests only change rows. Reconcilers in every API server replica drive connected workers towards those rows over the agents' WebSocket links and record what they observe. See [Desired state and reconciliation](architecture/reconciliation.md).
- **Workers isolate Kubernetes access from the control plane.** The API server holds no Kubernetes credentials. Each worker's agents manage plain Kubernetes objects in its workspaces namespace: a StatefulSet of one pod with a native sidecar container, a NetworkPolicy, and a PersistentVolumeClaim per volume. See [Workers, agents and the link](architecture/worker.md).
- **Access to a workspace is served and authorized by its worker's gateway.** Envoy routes `<id>.<workspace domain>` directly to the workspace pod (and `/.idekube/` to its sidecar) after asking the worker agent, which validates credentials with the control plane over its link and caches decisions. See [Workspace access](architecture/workspace-access.md).
- **Valkey** holds refresh tokens, sign-in state, rate-limit counters and activity timestamps, and carries change notifications between replicas. It is never the source of truth for resources.

## Where to go next

- Try it on a laptop: [Local cluster](getting-started/local-cluster.md).
- Install it on a real cluster: [Install with Helm](getting-started/install.md).
- Run the control plane on one host: [Install with Docker Compose](getting-started/install-docker.md).
- Operate it: [Runtime settings](administration/settings.md).
- Use it: [Workspaces](using/workspaces.md).
- Change it: [Development setup](development/setup.md).
