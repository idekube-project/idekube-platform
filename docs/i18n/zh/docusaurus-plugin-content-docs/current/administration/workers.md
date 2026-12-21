---
title: 工作节点
---

**工作节点**是工作空间运行的位置：一个 Kubernetes 集群，或集群中的一个命名空间，其中安装了 **Agent**。Agent 主动连接控制平面并保持 WebSocket 连接，因此工作节点可以位于另一个网络中、防火墙或 NAT 之后，只要能访问控制平面的 URL 即可。其工作原理请参阅[工作节点、Agent 和连接](../architecture/worker.md)。

平台的 chart 会在自身集群中安装一个名为 `local` 的工作节点；在 [Docker Compose](../getting-started/install-docker.md) 安装中，`local` 会一直离线，直到你移除它。**运维**下的**工作节点**页面列出每个工作节点：其 Agent 是否已连接、工作空间使用的域名、运行的工作空间数量，以及其节点可以承载的资源。

![工作节点页面](img/workers.png)

## 登记工作节点 {#enroll-a-worker}

1. 在**工作节点**页面，选择**登记工作节点**打开全屏登记清单（`/workers/new`），按步骤完成各部分配置：
   - **标识与命名空间** — 工作节点名称（同时用作 Helm 发布名，例如 `gpu-lab`）、可选显示名称、发布命名空间与工作空间命名空间（默认为 `idekube-<name>` 与 `<name>-workspaces`）以及 Agent 副本数（默认为 `2` 以实现高可用）。
   - **控制平面与集群运行时** — 控制平面地址（自动预填 `platform.external_url`）、TLS 校验方式（受信任 CA、内联 PEM `caBundle`、`controlPlane.existingCASecret` 或仅限开发环境的明文 HTTP）、kubelet 监控指标 TLS（对 kubeadm、k3s、minikube 等使用自签名 kubelet 证书的集群启用 `agent.kubeletInsecureTLS`），以及可选的私有镜像仓库、镜像拉取 Secret 或 `existingSecret`。
   - **工作空间暴露方式** — 显式选择 **Ingress 控制器**（默认省略 `ingressClassName` 以沿用集群默认 `IngressClass`，也可选择 NGINX、Traefik、Contour、AWS ALB 或自定义类别）、**直连 LoadBalancer**、**直连 NodePort** 或**集群内部 / 自定义网关**（`ClusterIP`），并配置 `NetworkPolicy`（指定 Ingress 控制器命名空间或 `gatewayFrom` CIDR）与 `trustedHops`。
   - **工作空间域名与 TLS** — 必填的工作空间通配域名（例如 `ws.gpu-lab.example.org`）、访问协议（推荐 `https`）以及通配符 TLS Secret 名称（`workspaces.tlsSecret`）。
2. 随着选项调整，控制平面会实时渲染预览并给出可操作的风险提示（缺少域名或 TLS Secret、`localhost`/HTTP 地址、`NetworkPolicy` 缺口、所需 CSP 来源等）。选择**登记工作节点并生成命令**即可创建工作节点、保存其非敏感部署配置，并将一次性令牌嵌入生成的 **Helm**（`helm upgrade --install`）、**`values.yaml`** 以及与 chart 模板对齐的 **Kubernetes YAML**（`kubectl apply -f ...`）部署产物中：

   ```shell
   helm upgrade --install gpu-lab oci://ghcr.io/idekube-project/charts/idekube-worker \
     --version <version> \
     --namespace idekube-gpu-lab --create-namespace \
     --set controlPlane.url=https://idekube.example.org \
     --set-string token=idkw_... \
     --set workspaces.domain=ws.gpu-lab.example.org \
     --set workspaces.tlsSecret=gpu-lab-ws-tls \
     --set gateway.ingress.enabled=true
   ```

   *（若在没有入口控制器的情况下直接暴露网关，请在清单中选择**直连 LoadBalancer** 或**直连 NodePort**，生成的命令会自动设置 `gateway.service.type` 及所需的 `networkPolicy.gatewayFrom` CIDR。）*

   `workspaces.tlsSecret` 指定发布命名空间中保存 `*.<domain>` 证书的 Secret：请在安装发布之前创建该命名空间和 Secret。Let's Encrypt 只通过 DNS-01 挑战签发通配符证书。

   部署清单中的选项会持久化保存在工作节点上（`install_config`），你随时可以从工作节点详情页的**部署配置**卡片进入 `/workers/<id>/install`，调整参数、保存并重新复制最新的 `helm upgrade --install`、`values.yaml` 或 `kubectl` 命令，无需轮换工作节点令牌。

3. 登记页面会自动轮询直到首个 Agent 连接；工作节点会在几秒内显示为在线。
4. 将其工作空间域名添加到平台 chart 的 `frontend.connectSources`（或 Docker Compose 中的 `IDEKUBE_CONNECT_SRC`），例如 `https://*.ws.gpu-lab.example.org`，使平台页面可以显示其工作空间的文件和任务。请通过 HTTPS 提供工作节点服务：浏览器在打开通过纯 HTTP 提供的工作空间前会发出警告，并且不允许通过 HTTPS 提供的平台显示其文件和任务。如果工作空间域名解析到私有地址，而平台域名解析到公网地址，浏览器还会先请每个人允许平台访问其本地网络中的设备，平台页面才能显示工作空间的文件和任务。

工作节点的集群必须运行 Kubernetes 1.29 或更高版本：每个工作空间都运行一个原生 sidecar 容器。

工作节点通过自己的**网关**提供工作空间服务，网关是 Agent 旁边的 Envoy（请参阅[工作空间访问](../architecture/workspace-access.md)）。将其域名的通配 DNS 记录指向以下任意一项：

- 集群的入口控制器，使用 `--set gateway.ingress.enabled=true`；它使用 `workspaces.tlsSecret` 终止 TLS，并路由到网关；
- 网关的 Service，使用 `--set gateway.service.type=LoadBalancer`（或 `NodePort`）；网关自己使用 `workspaces.tlsSecret` 终止 TLS，并在 Secret 更新时重新加载证书。

工作节点不需要从控制平面到它的路由：授权与其他所有通信一样，都通过 Agent 的连接传输。

### 工作节点 chart 的值 {#values-of-the-worker-chart}

| 值 | 默认值 | 含义 |
|---|---|---|
| `controlPlane.url` | 必填 | Agent 访问控制平面的地址。 |
| `controlPlane.caBundle` | `""` | 要信任的 PEM 证书包，用于证书来自私有 CA 的控制平面：此后只信任其证书。 |
| `controlPlane.existingCASecret` | `""` | 发布命名空间中已有的 Secret，以键 `ca.crt` 保存私有控制平面 CA 证书。 |
| `controlPlane.insecure` | `false` | Agent 要求使用 `https://` 或 `wss://`，并拒绝重定向。仅在开发环境下允许 `http://` 或 `ws://`，它们会以明文传输令牌及工作节点的所有通信内容。 |
| `token` 或 `existingSecret` | 必填 | 工作节点的令牌，或在 `token` 键下保存该令牌的 Secret。 |
| `workspaces.namespace` | `<release>-workspaces` | 工作空间运行的命名空间，与 Agent 分开；除非它就是发布命名空间，否则由 chart 创建。Agent 只能更改此命名空间中的对象。 |
| `workspaces.domain` | `""` | 工作空间通过 `<id>.<domain>` 提供服务。留空会使其无法访问。 |
| `workspaces.scheme` | `https` | 工作空间 URL 的协议。 |
| `workspaces.tlsSecret` | `""` | 发布命名空间中包含 `*.<domain>` 证书的 Secret。 |
| `gateway.ingress.enabled`、`.className`、`.annotations` | `false`、`""`、`{}` | 通过入口控制器将域名路由到网关；`className` 留空时会省略 `ingressClassName`，交由集群默认 IngressClass 处理。 |
| `gateway.service.type` | `ClusterIP` | 使用 `LoadBalancer` 或 `NodePort` 直接访问网关。 |
| `gateway.trustedHops` | 启用 Ingress 时为 `1`，否则为 `0` | 网关前面会向 `X-Forwarded-For` 追加地址的代理数量。 |
| `gateway.maxConnections` | `50000` | 网关同时接受的连接数。 |
| `networkPolicy.enabled`、`.ingressNamespace`、`.gatewayFrom` | `true`、`""`、`[]` | 限制网关入站流量；启用 Ingress 时 `ingressNamespace` 留空表示允许除工作空间外的任意命名空间，直连模式使用 `gatewayFrom` CIDR。 |
| `agent.replicas` | `2` | 请参阅 [Agent](#agents)。 |
| `agent.sidecarPushers` | `48` | 每个 Agent 中配置工作空间 sidecar 的并发工作线程数（限制在 `1..512`，至少 25% / 最少 4 个槽位保留给 Pod 启动）。 |
| `agent.kubeletInsecureTLS` | `false` | 读取用量时跳过对 kubelet 证书的校验，用于 kubelet 使用自签名证书的集群。不开启时，Agent 会记录校验失败，并且不报告这些节点的用量。 |
| `agent.usage` | `true` | 报告工作空间、存储卷和节点的用量，通过最小权限的 `nodes/stats` 和 `nodes/metrics`（get）从 kubelet 读取；请参阅[资源指标](observability.md#resource-metrics)。 |
| `global.imageRegistry` | `""` | Agent 和 Envoy 镜像的仓库，用于离线集群。 |

两个工作节点不能使用同一个域名：第二个 Agent 会被拒绝，直到更改其域名。

## 工作节点的设置 {#settings-of-a-worker}

工作节点使用 `worker` [设置](settings.md#worker)运行工作空间：设备类别、运行时、存储卷类别、网络、镜像仓库加速、拉取策略和 Secret、超售比例、逻辑容量上限及节点选择器。在工作节点页面上，**设置**可以仅为该工作节点覆盖其中任何字段；留空的字段继承默认值。当多个工作节点共享同一物理 Kubernetes 集群时，可以为每个工作节点单独设置 `capacity`（`cpu_m`、`memory_mb`、`storage_mb`、`accelerators`），使各工作节点按各自的逻辑配额受限，而不信任其上报的整个物理集群容量；当同时有集群上报清单时，取二者中更小者生效。只有正在运行的工作空间所申请的资源（其上限除以超售比例）仍留有足够空间时，新工作空间才能在那里启动；工作节点页面会显示相对于其有效容量乘以超售比例后已分配的上限（设置 `capacity.storage_mb` 时也会显示已分配存储卷容量）。只要有任何活跃工作节点提供某种设备类别或存储卷类别，平台就会提供它；请求它的工作空间会被放置到提供它的工作节点上。

更改会在几秒内到达 Agent。

准入时，平台将每个 Pod 的 CPU 和内存上限分别除以对应的超配倍数，向上取整到整数毫核或 MiB，再汇总请求量。例如，CPU 超配 10 倍时，三个上限各为 101 毫核的 Pod 共请求 33 毫核。

## 放置 {#placement}

新工作空间或存储卷按以下规则放置到工作节点：

- 挂载现有存储卷的工作空间会前往这些存储卷所在的工作节点。不同工作节点上的存储卷不能一起挂载，之后也不能附加另一个工作节点的存储卷：工作空间及其存储卷始终共享一个工作节点。
- 有多个工作节点时，用户可以选择工作节点。已封锁的工作节点不能选择，不提供工作空间或存储卷所需内容的工作节点会被拒绝。
- 否则，候选者是提供工作空间所需内容（其设备类别、运行时、网络和存储卷类别）、运行支持其所需功能（例如切片细分类别所需的 `accelerator.slices.v1`）的 Agent 的**活跃**工作节点；对于设备，根据其节点上报的信息，还必须有足够的各类别和共享物理池可用容量。
- 优先选择在线工作节点，而不是不在线的工作节点。在其余候选者中，选择运行中工作空间的 CPU 相对于其节点 CPU 和**权重**最小的工作节点；存储卷则前往存储卷数量相对于其权重最少的工作节点。

如果工作节点没有任何节点（或配置的逻辑容量上限）能够容纳工作空间，或缺少所请求加速器的各类别/共享物理扩展资源容量，或在 `capacity.storage_mb` 下剩余存储不足，工作空间会被该工作节点拒绝；超过 30 分钟未上报的资源清单不会用来拒绝未设置限额的工作节点，而配置的逻辑 `capacity` 上限始终会在主库上通过按工作节点的准入锁强制校验，防止多副本并发请求超卖。多个同时创建的工作空间（例如集群的节点）也必须在现有运行内容之外共同放得下。

放置会分散负载，但不预留任何资源。同一时刻创建的两个工作空间可能都被放到最后一个空闲设备上，随后集群调度器会让其中一个保持等待，直到设备空闲。

在工作节点页面上可以将其设为**已封锁**：它保留现有内容，其工作空间仍可启动和停止，但不接收任何新内容。目前还不能将工作空间及其存储卷迁移到另一个工作节点。

用户可以看到每个工作节点的标题、是否在线、是否接收新工作空间，以及它提供的设备类别（名称、标题、可选说明和可用容量）和存储卷类别（`GET /v1/workers/locations`）；底层 Kubernetes 资源名称、调度器名称和 Pod 注解绝不会公开。

## 工作节点容量不足时 {#when-a-worker-shrinks}

当工作节点的节点不再有足够的空间运行计划在那里运行的内容时（例如节点被移除或某类加速器消失后），其页面会说明缺少什么，并通知拥有 `worker:manage` 权限的人；每次开始出现某种不足时通知一次。得不到所需空间的工作空间会保持**启动中**，说明调度器正在等待什么，直到启动超时（`workspaces.start_timeout_s`，默认 15 分钟）将其停止并释放配额；其创建者会收到原因通知。

降低逻辑上限可能立即触发容量不足告警。恢复容量后再降低上限，即使库存上报未变，也会再次通知。

## 工作节点离线时 {#when-a-worker-is-offline}

所有 Agent 都已有 90 秒没有联系的工作节点为**离线**。在它恢复之前，无法在其集群中更改任何内容：期间被停止的工作空间会继续在那里运行，并在 Agent 重新连接后停止。五分钟后，其运行中的工作空间会显示为**失联**，其计算不再计费，但仍保留配额。

## Agent {#agents}

Agent 是无状态的：它执行的所有操作都以控制平面的数据库和其集群中的对象为准，采用水平触发。一个工作节点可以运行多个 Agent，每个 Agent 都有自己的网关，并连接到负载均衡器选中的任意控制平面副本；默认的两个 Agent 可在一个重启时保持工作节点的工作空间可访问。Agent 重启时，网关会继续路由，但在 Agent 恢复之前无法授权新会话。

所有活跃 Agent 都会应用命令、为工作空间提供服务，并配置通过 Rendezvous 哈希分配给它们的运行中工作空间 sidecar 分片（独立运行或没有 peer Pod watch 时回退为仅主 Agent）。其中一个 Agent 通过 Lease `<release>-leader` 当选，成为**主 Agent**：只有它上报资源清单、检查网络、检查 sidecar TLS 续期、允许成组启动、移除孤儿和升级 Agent。Agent 会通过其 headless Service 互相询问是否拥有到控制平面的连接：

- 如果一个 Agent 在另一个 Agent 仍持有连接时失去自己的连接，它会立即报告未就绪，使 Kubernetes 将其从活跃网关和 sidecar 分片环中移除（让 peer 无需等待 Lease 过期即可接管其分片），并在 20 秒后交还主 Lease。当没有 Agent 持有连接时（例如控制平面重启期间），它们都会保持就绪，以提供缓存的网关会话，并由其中一个担任主 Agent。
- 新 Agent 建立连接后即就绪。因此，如果控制平面拒绝某次 Agent 滚动更新（例如不支持其协议），滚动会停在第一个 Agent，并保留可正常工作的 Agent。
- 被告知停止的 Agent 会立即交还 Lease，不再就绪，并通知控制平面，由控制平面将其命令发送给另一个 Agent；它会继续为其 Envoy 仍在服务的内容应答 15 秒（`IDEKUBE_DRAIN`），然后退出。

Agent 会在启动时和每小时检查其集群是否执行网络策略，工作节点页面会显示检查结果；请参阅[网络](../administration/network.md#enforcement)。它不需要超出 chart 授予范围的权限。

Agent 会移除其工作空间命名空间中带有 `app.kubernetes.io/managed-by=idekube` 标签、但控制平面不知道属于此工作节点的对象——包括工作空间和卷声明——条件是它们在两次快照中持续成为孤儿满十分钟。先删除孤儿工作空间，再删除孤儿卷声明，使 Pod 终止并让 PVC finalizer 正常释放。工作节点处于维护或排空状态时，绝不会移除任何内容。

## 检查 Agent 和日志 {#inspecting-agents-and-logs}

工作节点页面列出其 Agent，每个 Pod 一个，包括已连接的 Agent 和最近一小时的 Agent：其发布版本、是否已连接及连接到哪个控制平面副本、哪个是主 Agent、哪个正在下线、是否为工作空间提供服务、最近一次完整上报集群中所有内容的时间，以及某个 Agent 被拒绝的原因（例如控制平面不支持其协议）。与控制平面发布版本不同的 Agent 会被标记。下方是其 Agent 记录的 `INFO` 及以上级别的日志，最新的在前：控制平面保留每个 Agent 最近一周的最后 1000 行日志，使人无需进入工作节点的集群即可了解其中发生了什么。

## 升级 {#upgrades}

先升级控制平面，再升级工作节点的 Agent：控制平面也支持上一发布版本的协议，因此该版本的 Agent 在升级前可以继续工作。两者都不会重启工作空间：运行中的工作空间会保留启动时的 sidecar 和设置，直到下次启动；升级前没有 sidecar mTLS 的 Pod 在重启前仍可访问。将工作节点 chart 升级到支持 sidecar mTLS（`sidecar.mtls.v1`）的版本时，工作空间命名空间的 `Role` 会增加 `secrets` 权限，使 Agent 能管理挂载到 sidecar 的每个工作空间的 `ws-<id>-tls` Secret。每个工作节点运行两个 Agent，新 Agent 会在旧 Agent 停止前启动，使工作节点的网关全程提供服务；最近十五分钟内获准的会话在控制平面自身重启时也会继续。

工作节点通过其 chart（`helm upgrade`）升级，或者当工作节点设置 `agent.auto_upgrade` 开启时，其 Agent 会自动跟随控制平面：主 Agent 会将其 Deployment 滚动到控制平面的发布版本，默认使用其自身标签对应的镜像，或使用 `agent.image` 指定的镜像。如果新 Agent 在五分钟内未变为可用，滚动更新会回滚，并且不会再次尝试该镜像；工作节点页面会显示 Agent 的发布版本。其 chart 通过默认开启的 `agent.selfUpgrade` 允许此行为：Agent 随后只能更改其自身 Deployment 的镜像，不能更改其他内容。请将工作节点的 chart 安装在独立的命名空间中，其中只包含 Agent 及其令牌。与平台一起安装的工作节点绝不会自行升级；它随平台一起升级。Argo CD 等会使 Deployment 保持为 chart 值的工具应不干预其镜像，或关闭该设置。

## 维护 {#maintenance}

处于**维护**状态的工作节点会保持原样：其 Agent 不应用也不移除任何内容，其工作空间继续运行并保持可访问，运行中的 sidecar 保留现有配置。发给它的命令会以 `worker_maintenance` 等待，并且不会在其上放置任何新内容。

- **手动。** 在工作节点页面将其状态设为 `maintenance`，例如在恢复控制平面的数据库之前。
- **数据库恢复后。** 安装具有一个 ID 和一个纪元，纪元在数据库运行期间每分钟增长。每个 Agent 在其 ConfigMap `<release>-memory` 中保存见过的最高纪元；当控制平面告知它一个更低的纪元时，说明数据库发生了回退，Agent 会保持集群原样。当集群持有比其数据行更新一代的资源时，控制平面也会这样做。否则，根据过期数据行操作可能会停止或移除备份之后创建的内容。
- **重新创建的集群。** Agent 启动时没有 ConfigMap，且找不到其工作节点曾保存数据的任何卷，说明它处于一个全新的集群中，例如从零重新安装的集群。工作节点会保持原样，以便你判断这是否是预期的集群；恢复后，每个缺失的卷都会被标记为**已丢失**。

曾经就绪的卷存有数据。当其声明从工作节点的集群中消失时，卷会被标记为**已丢失**，而不会重新声明为空卷：挂载它的工作空间会停止且不再启动，其创建者和团队所有者会收到通知。在集群中恢复声明（例如从其背后的存储备份中恢复）后，下一次快照会重新发现卷已就绪；也可以从**存储卷**页面将其**重建为空卷**，或将其删除。

只有工作节点在线且被手动置于维护状态时，其页面上才可使用**排空**（数据库回退或集群被清空后为安全而保持时，绝不可用）。开始排空（`POST /v1/workers/{id}/drain`，以 `worker.drain` 审计）会使工作节点转为 `draining`：继续阻止新的放置和工作空间启动，停止工作节点上的每个运行中工作空间（`workspace.worker_drain`），并在工作空间停止后，将工作节点上的每个就绪卷归档到对象存储。排空完成（或失败，例如未配置对象存储）后，工作节点返回 `maintenance`，其页面显示排空结果。

在数据库正确后，从工作节点页面**恢复**它：其 Agent 从那时起采用数据库的状态，并协调与集群不同的数据行。可以直接恢复为**启用**（默认，接收新工作空间和存储卷）或**已封锁**（`POST /v1/workers/{id}/resume`，请求体为 `{"state": "cordoned"}`，解除维护锁定，使现有工作空间和存储卷恢复协调，同时继续阻止新的放置）。维护横幅中提供这两个选项，也可以在调度状态选择器中选择**启用**或**已封锁**。判断 Agent 是否处于维护状态时只计入已连接的 Agent。如果离线的 Agent 重新连接后仍处于维护状态，请再次恢复。更改状态时，只有通过恢复才能离开维护状态，恢复后的状态会记录在 `worker.resume` 审计日志中。工作节点保持期间，对其工作空间的访问仍由控制平面的数据库决定：备份之后被撤销的访问权限会再次生效，直到重新撤销。

## 重新安装 Agent {#installing-an-agent-again}

Agent 在其集群中创建的对象带有其工作节点 ID 和 chart 的发布名称。要在同一个集群中重新安装工作节点的 Agent（例如其 chart 被卸载后），请使用**相同的发布名称和该工作节点的令牌**安装 chart；如果令牌已丢失，可以先在其页面轮换。Agent 会找到现有工作空间和存储卷并接管它们，而不会再次应用任何内容，即使它已没有自己的 ConfigMap。

每个工作空间命名空间只属于一个工作节点。如果工作节点未经排空就被移除，而同一个集群/命名空间又作为新工作节点登记，新工作节点的主 Agent 会将遗留的带 `app.kubernetes.io/managed-by=idekube` 标签的工作空间和卷声明视为孤儿，并在孤儿宽限期后清理它们（维护保持期间绝不会清理）。如果要接管现有工作节点的资源，请在移除它之前轮换该工作节点的令牌，并使用该令牌以相同的发布名称安装 chart。只要较早的工作节点仍处于登记状态，新工作节点就不能使用其域名。

## 令牌和移除 {#tokens-and-removal}

- 工作节点页面上的**轮换令牌**（或部署页面上的**轮换令牌并嵌入**）会签发新令牌并将其嵌入生成的安装命令中；旧令牌在一小时内继续有效，以便给 Agent 换上新令牌：使用新令牌升级工作节点的 chart，或更改 Secret，Agent 会在每次连接时重新读取它。一小时结束时，其 Agent 会断开。对于已泄露的令牌，请改为**吊销令牌**：其 Agent 会在几秒内断开。本地工作节点的令牌就是部署的令牌：通过更改发布 Secret 的 `worker-token` 并重新部署来轮换它。
- 工作节点页面上的**轮换 Sidecar CA**（`POST /v1/workers/{id}/rotate-ca`）会生成新的 sidecar mTLS 证书颁发机构，同时在过渡期间保留旧 CA 以实现零停机切换，并将运行中的工作空间加入分批证书续期队列。
- **移除工作节点**要求所有工作空间和活跃存储卷都已清理完毕。完整归档的存储卷会保留，可恢复到其他工作节点。强制移除时也会保留尚未完成恢复的源归档。要遗忘其集群已不存在的工作节点，请勾选**同时清除其上的工作空间和存储卷**：每项都会按下述方式被遗忘，并且不会从集群中移除任何内容。请自行卸载其 chart。
- 工作节点页面上的**等待移除**列出已删除并等待其集群移除所持内容的工作空间和存储卷；随这些资源一起删除的账号或团队也是如此，**用户**页面会将其状态显示为**删除中**。工作节点沉默五分钟后，可以对其中一项使用**遗弃**，只将其从控制平面移除。每项分别以 `workspace.forget` 或 `volume.forget` 审计，仅由被遗忘的工作空间挂载的卷会依次等待。

工作节点权限包括由运维、监控和管理员持有的 `worker:read`，以及由管理员持有的 `worker:manage`。
