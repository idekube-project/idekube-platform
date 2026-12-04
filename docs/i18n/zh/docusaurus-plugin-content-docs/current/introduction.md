---
slug: /
title: 简介
---

IDEKube Platform 是一个控制平面，为每位用户提供在 Kubernetes 上运行、可通过浏览器访问的开发工作空间。工作空间是一个容器，通常来自 `idekube-container` 镜像系列，通过自己的主机名提供服务，并受平台登录保护。

平台由控制平面（API 服务器副本（Go）、Web UI（Vue 3 单页应用）、PostgreSQL 和 Valkey）以及一个或多个**工作节点**组成；每个工作节点运行无状态的工作节点 Agent、一个 Envoy 网关，并为每个工作空间运行一个原生 sidecar。平台通过 Helm chart 安装，其控制平面也可以用 Docker Compose 安装在一台主机上。

## 概念 {#concepts}

| 概念 | 含义 |
|---|---|
| **用户** | 使用密码或通过身份提供方登录的账号。一个用户可以拥有多个角色，有一个个人团队，也可以加入共享团队。 |
| **团队** | 工作空间、存储卷和模板的所有者，也是配额和计费额度的边界。每个账号都有一个个人团队；共享团队让成员以团队角色（`owner`、`admin`、`member`、`viewer`）协作。 |
| **工作节点** | 一个 Kubernetes 集群或集群中的一个命名空间，运行工作节点 Agent 和 Envoy 网关。Agent 通过 WebSocket 链路连接控制平面，并在其集群中调和工作空间和存储卷。 |
| **工作空间** | 从模板创建的运行中或已停止的容器，具有 CPU、内存和加速器限制，并带有一个原生 sidecar 容器。它通过所在工作节点的网关在 `<id>.<workspace domain>` 上提供服务。 |
| **存储卷** | 团队拥有的持久磁盘。模板定义主目录路径时，每个工作空间都会获得一个主目录卷；额外存储卷一次只能由一个工作空间挂载，共享时则可由多个工作空间同时挂载，还可以归档到对象存储。 |
| **模板** | 一份以模板语言编写的文档，描述工作空间运行的内容：镜像、默认资源、设备、端点和任务。在团队中编写，经审核后发布。 |
| **角色与权限** | 路由要求具有 `workspace:manage` 等权限。角色是一组权限的命名集合，一个账号可以拥有多个角色。平台内置九个角色（`super_admin`、`admin`、`operator`、`monitor`、`hr`、`template_reviewer`、`billing_admin`、`auditor`、`user`），同时支持自定义角色。 |
| **配额** | 每个团队在工作空间、CPU、内存、存储、归档、带宽和加速器方面的限制。除非按团队单独覆盖，否则应用平台默认值或计费套餐。 |

## 架构概览 {#architecture-at-a-glance}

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

- **期望状态保存在 PostgreSQL 中。** API 请求只修改数据行。每个 API 服务器副本中的调和器通过 Agent 的 WebSocket 链路，驱动已连接的工作节点向这些数据行收敛，并记录观测结果。参见[期望状态与调和](architecture/reconciliation.md)。
- **工作节点将 Kubernetes 访问与控制平面隔离。** API 服务器不持有 Kubernetes 凭据。每个工作节点的 Agent 在其工作空间命名空间中管理普通 Kubernetes 对象：一个包含单 Pod 和原生 sidecar 容器的 StatefulSet、一个 NetworkPolicy，以及每个存储卷一个 PersistentVolumeClaim。参见[工作节点、Agent 与链路](architecture/worker.md)。
- **工作空间的访问由所在工作节点的网关提供并授权。** Envoy 先询问工作节点 Agent，由 Agent 通过其链路向控制平面验证凭据并缓存决策，然后将 `<id>.<workspace domain>` 直接路由到工作空间 Pod（并将 `/.idekube/` 路由到其 sidecar）。参见[工作空间访问](architecture/workspace-access.md)。
- **Valkey** 保存刷新令牌、登录状态、速率限制计数器和活动时间戳，并在副本之间传递变更通知。它绝不是资源事实的来源。

## 下一步 {#where-to-go-next}

- 在笔记本电脑上试用：[本地集群](getting-started/local-cluster.md)。
- 安装到真实集群：[使用 Helm 安装](getting-started/install.md)。
- 在一台主机上运行控制平面：[使用 Docker Compose 安装](getting-started/install-docker.md)。
- 运维：[运行时设置](administration/settings.md)。
- 使用：[工作空间](using/workspaces.md)。
- 修改：[开发环境搭建](development/setup.md)。
