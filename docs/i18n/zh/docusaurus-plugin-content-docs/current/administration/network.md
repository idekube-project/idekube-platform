---
title: 网络
---

平台会阻止工作空间互相访问，使被入侵的工作空间无法成为进入其他工作空间的途径。平台、每个工作节点和每个工作空间都可以在**网络**页面上叠加规则。

规则会成为每个工作空间的 NetworkPolicy，由集群网络执行。Calico、Cilium 和 Antrea 会执行 NetworkPolicy，单独使用 Flannel 则不会，平台本身不安装其中任何一种。每个工作节点都会[检查](#enforcement)其集群是否执行这些策略。

## 工作空间可以交换哪些流量 {#what-a-workspace-exchanges}

使用默认规则时：

- 其他工作空间无法访问某个工作空间（为工作空间本身、其文件、任务和 Agent 传输提供服务的必要平台连接始终允许）；
- 工作空间可以通过 53 端口访问配置的集群 DNS 服务器和公开的外部目标；
- 前往私有/内部、CGNAT、链路本地和云元数据网络（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`100.64.0.0/10`、`169.254.0.0/16`、`fc00::/7`、`fe80::/10`、`fd00:ec2::254/128`）的出站流量会被阻止，除非管理员在默认规则之前添加显式的 `allow` 规则。

规则分为三个级别，按以下顺序读取：

1. **平台的规则**，适用于每个工作空间；
2. **其工作节点的规则**，适用于一个工作节点上的工作空间；
3. **工作空间自己的规则**。

在各级别内部和不同级别之间，**第一条对某项流量作出决定的规则生效**：工作节点无法撤销平台的拒绝，工作空间也无法撤销其工作节点的拒绝。没有规则作出决定的流量保持默认行为：其他工作空间无法访问某个工作空间，而出站流量可以到达公开的外部目标。

## 平台和工作节点的规则 {#the-platforms-and-the-workers-rules}

两者都是有序规则列表，在**网络**页面维护：先是**平台**，然后每个工作节点一个条目。拥有 `settings:write` 权限的管理员设置平台规则，它们同时也是 `network` 设置部分；拥有 `worker:manage` 权限的管理员设置工作节点规则。工作节点规则适合处理其集群特有的需求，例如在默认的私网拒绝规则之前允许某个特定的内部服务 CIDR。

设置 `rules` 会替换整个列表，包括默认规则。删除默认拒绝规则会放行相应的流量。请把允许的例外放在拒绝规则之前。

```yaml
settings:
  network:
    rules:
      # Allow workspaces to reach a shared internal package mirror.
      - {direction: egress, action: allow, protocol: tcp, ports: "443", peer: 10.42.8.10/32}
      # Default private, link-local and cloud-metadata denies follow.
      - {direction: egress, action: deny, protocol: any, peer: "169.254.0.0/16"}
      - {direction: egress, action: deny, protocol: any, peer: "fd00:ec2::254/128"}
      - {direction: egress, action: deny, protocol: any, peer: "10.0.0.0/8"}
      - {direction: egress, action: deny, protocol: any, peer: "172.16.0.0/12"}
      - {direction: egress, action: deny, protocol: any, peer: "192.168.0.0/16"}
      - {direction: egress, action: deny, protocol: any, peer: "100.64.0.0/10"}
      - {direction: egress, action: deny, protocol: any, peer: "fc00::/7"}
      - {direction: egress, action: deny, protocol: any, peer: "fe80::/10"}
      # No SSH between workspaces, whatever else they allow.
      - {direction: ingress, action: deny, protocol: tcp, ports: "22", peer: workspaces}
      # Workspaces of a team reach each other.
      - {direction: ingress, action: allow, protocol: any, peer: team}
```

如果某个工作节点的集群将对象存储放在 `10.42.7.0/24`，而平台规则将 `10.0.0.0/8` 留给工作节点决定，则该工作节点可以使用以下规则：

```yaml
- {direction: egress, action: allow, protocol: tcp, ports: "8333", peer: 10.42.7.0/24}
- {direction: egress, action: deny, protocol: any, peer: 10.0.0.0/8}
```

| 字段 | 值 |
|---|---|
| `direction` | `ingress`：谁可以访问工作空间；`egress`：工作空间可以访问什么。 |
| `action` | `allow` 或 `deny`。 |
| `protocol` | `any`、`tcp` 或 `udp`。 |
| `ports` | 一个端口、一个范围（例如 `8000-8100`），或留空表示所有端口。 |
| `peer` | 对于 `ingress`，为 `workspaces`（该工作节点的每个工作空间）或 `team`（该工作空间所在团队的工作空间）。对于 `egress`，为一个地址或地址块。 |
| `note` | 自由文本。 |

运行中的工作空间会在一分钟内采用更改后的规则，无需重启。工作节点的规则随工作节点保存。工作节点规则的更改以 `network.worker` 审计，平台规则的更改则作为设置更改审计。

平台规则的 API 是 `PATCH /v1/settings/network`，工作节点规则的 API 是 `GET /v1/network/workers` 和 `PUT /v1/network/workers/{worker_id}`。

## 工作空间的规则 {#a-workspaces-rules}

在工作空间抽屉的**网络**下，有权更改工作空间的人可以按协议和端口，允许整个团队或团队中的一个工作空间访问它。关于某个工作空间的规则会在该工作空间被删除时移除。更改以 `network.update` 审计。

抽屉还会列出与该工作空间有关的平台和工作节点规则，并在工作空间所在环境未执行网络隔离时发出警告。

## 执行情况 {#enforcement}

主 Agent 会在连接控制平面并获得主节点身份后立即检查其集群是否执行 NetworkPolicy，之后每小时检查一次；如果一次检查无法确定结果，则五分钟后重试（若在返回“未知”后更改了 `worker.sidecar.image`，则会立即重试）。它在工作空间命名空间中进行以下检查：

1. 运行一个使用 sidecar 镜像的 Pod（该命名空间本来就会为每个工作空间拉取此镜像），并连接到它；
2. 给该 Pod 一条不允许任何流量的策略；
3. 如果连接在半分钟内中断，说明集群会执行策略；如果连接继续，则说明不会执行。

随后会移除该 Pod 和策略。**工作节点**页面和**网络**页面会显示结果：

| 结果 | 含义 |
|---|---|
| 已执行 | 规则生效。 |
| 未执行 | 集群网络忽略 NetworkPolicy：在集群运行会执行该策略的网络之前，规则不会改变任何行为。 |
| 未知 | 检查无法确定结果，原因会显示出来，例如其 Pod 无法拉取镜像，或 Agent 在集群外运行且无法访问 Pod。 |

重启 Agent 会立即再次检查。

## 限制 {#limits}

- **协议。** NetworkPolicy 指定 TCP 和 UDP 端口。当规则允许所有流量时，其他协议（包括 ICMP）可以通过，除非更早的规则已经处理了其中部分流量。
- **地址。** 出站规则按地址匹配目标，包括集群中的 Pod。服务按其 Pod 的地址匹配，而不是按其集群 IP 匹配。
- **入站。** 入站规则指定工作空间，而不是地址。工作节点之外的任何流量都只能经由其网关到达工作空间。

## 不启用隔离 {#without-isolation}

**网络**页面上的**隔离工作空间**是 `network` 设置部分的 `isolation` 字段，除非关闭，否则默认开启。关闭后，工作空间会在一分钟内取消出站和跨工作空间限制，自由交换流量，而内部平台管理端点仍仅限平台自身访问；所有已配置的规则都会保留，供重新开启隔离时使用。

从将此功能作为网络插件的版本升级的安装会保留原有状态：如果插件关闭且已有工作空间，隔离会保持关闭。如果插件是在部署设置文件中而不是在**插件**页面开启的，升级无法判断：请在**网络**页面清除覆盖设置。

如果工作节点的集群不[执行](#enforcement) NetworkPolicy，其工作空间仍会照常运行，但没有任何措施将它们隔离：**网络**页面会列出此类工作节点，其各自页面及其工作空间面板也会说明这一点。
