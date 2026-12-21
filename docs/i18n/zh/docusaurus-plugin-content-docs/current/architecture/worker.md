---
title: 工作节点、Agent 与连接
sidebar_label: 工作节点与 Agent
---

控制平面不直接与 Kubernetes 通信。工作空间运行在**工作节点**上：一个集群或集群中的一个命名空间，其中安装了一个或多个 **Agent**。Agent 主动连接控制平面，保持一条 WebSocket 连接，并执行控制平面要求其集群完成的操作。由于连接由 Agent 发起，工作节点可以位于防火墙或 NAT 之后；它只需能够访问控制平面的 URL。

```mermaid
flowchart LR
  subgraph cp[Control plane]
    A1[API server replica 1]
    A2[API server replica 2]
    DB[(PostgreSQL)]
  end
  subgraph w1[Worker local]
    G1[agent] --> K1[(Kubernetes API)]
  end
  subgraph w2[Worker gpu]
    G2[agent] --> K2[(Kubernetes API)]
  end
  G1 -- WebSocket --> A1
  G2 -- WebSocket --> A2
  A1 --- DB
  A2 --- DB
```

控制平面的 chart 会在其自身集群中安装一个名为 `local` 的工作节点。其他工作节点在**工作节点**页面登记，并使用 `idekube-worker` chart 安装；请参阅[工作节点](../administration/workers.md)。

## 接口约定 {#the-contract}

控制平面构建 `proto/idekube/worker/v1/` 中定义的消息（连接的帧定义在 `link.proto`，每种资源各有自己的文件），Agent 将这些消息交给其驱动：

```protobuf
message WorkspaceSpec {
  string id = 1;
  bool running = 2;
  string image = 3;
  uint32 port = 4;
  repeated string command = 5;
  repeated string args = 6;
  map<string, string> env = 7;
  uint32 cpu_m = 9;
  uint32 memory_mb = 10;
  uint32 shm_mb = 11;                   // 0 keeps the runtime's /dev/shm
  uint32 bandwidth_mbps = 26;           // 0 is unlimited (bandwidth.v1)
  Accelerator accelerator = 12;         // single-class device request
  repeated Accelerator accelerators = 27; // multi-class devices (multi_accelerator.v1)
  string runtime = 13;                  // a runtime the worker offers
  repeated Mount mounts = 14;           // volume_id, path, read_only
  string health_path = 15;              // empty probes the port
  string host = 16;                     // empty disables exposure
  map<string, string> labels = 17;
  repeated string public_paths = 19;    // served without authentication
  repeated string networks = 20;        // Multus networks the worker offers
  string access_token = 21;             // drawn at every start; see Workspace access
  string sidecar_image = 22;            // chosen at start, so upgrades restart nothing
  NetworkPolicy network = 23;           // ingress/egress rules when isolated
  string sidecar_token = 24;            // held by the sidecar alone
  Gang gang = 25;                       // cluster gang scheduling (gang.v1)
  SidecarTLS sidecar_tls = 28;          // per-workspace mTLS material (sidecar.mtls.v1)
  bool root_tasks = 29;                 // template declares root: true tasks (task.root.v1)
}

message VolumeSpec {
  string id = 1;
  uint64 size_mb = 2;
  string class = 3;                     // a volume class the worker offers
  bool shared = 4;                      // ReadWriteMany (volume.shared.v1)
  Transfer transfer = 5;                // archive out/in (volume.transfer.v1)
  bool existing = 6;                    // report missing PVC as absent (volume.existing.v1)
  string clone_of = 7;                  // source volume id (volume.clone.v1)
}

message Observation {
  Phase phase = 1;                      // PENDING, READY, STOPPED, FAILED, ABSENT
  string message = 2;
}
```

工作空间和存储卷是不同种类的**资源**，种类分别为 `workspace` 和 `volume`，由 `Object {kind, id}` 命名。驱动实现两个幂等方法（`worker.Driver`）：

| 方法 | 返回值 |
|---|---|
| `apply(Apply)` | 执行操作后观察到的结果；规格（`WorkspaceSpec` 或 `VolumeSpec`）表明资源种类。绝不返回 `ABSENT`。 |
| `delete(Object)` | 什么都不剩时返回 `ABSENT`。 |

调用方通过反复调用，直至观察结果符合预期来达成收敛。这正是[调和器](reconciliation.md)所做的事情：在控制平面上，工作节点的驱动是通往其某个 Agent 的连接，该 Agent 应用相应种类的资源，并运行 Kubernetes 驱动。

拥有某种资源数据行的模块通过 `Workers.Resource` 将这些行告知工作节点模块：对象发生变化时将行标记为到期，列出没有对应数据行的 ID，遗忘已移除工作节点的行，并说明每个工作节点持有哪些资源，供放置决策权衡。工作节点模块不读取这些模块的表。

## 连接 {#the-link}

`worker/link` 在每个 WebSocket 二进制消息中承载一个 protobuf `Frame`，双向皆是如此。请求携带 `id`；其回复携带 `reply_to`，并带有正文或错误。通知两者都不携带，也无需回复。对端不认识的正文会立即得到错误回复，使调用方不必等到截止期限；包含 Agent 不认识字段的命令也会如此，且不会被部分应用。错误除消息外还携带代码：`UNSUPPORTED`（来自不认识该请求的旧版本 Agent）和 `INVALID`（请求无法按现状处理）不会因重试而成功，`TIMEOUT`、`BUSY`（对端同时处理的请求数已达上限）和其他错误则可能成功。控制平面记录对端提供的消息，并显示代码：`worker_outdated`、`worker_error` 或 `worker_unreachable`。

| 帧 | 来源 | 含义 |
|---|---|---|
| `Hello` → `Configure` | Agent | 第一个请求：Agent 的版本和协议、其实例身份（其 Pod 的 UID）和进程启动时间、它应用的资源种类，以及其工作空间所使用的域和协议。回复是工作节点的设置及其 ID，Agent 创建的对象会携带该 ID。 |
| `Configure` | 控制平面 | 工作节点的设置、安装的 ID 和 epoch，或工作节点是否处于[维护](../administration/workers.md#maintenance)状态，在发生变化时发送，最短发送间隔为 30 秒。 |
| `Maintenance` | Agent | Agent 为何保持其集群现状不变，或它并未这样做；每次建立连接时以及发生变化时发送。 |
| `Health` | Agent | Agent 不服务工作空间时说明原因（如果适用），以及上次发送快照的时间；每次建立连接时以及发生变化时发送一次。Agent 是否存活由连接的 ping 判断。 |
| `Logs` | Agent | Agent 自上次上报以来记录的 `INFO` 及以上级别日志，每十秒发送一次；连接断开期间最多保留 500 行。 |
| `Resume` → 空 | 控制平面 | 管理员恢复了工作节点：Agent 退出维护状态，并将给定的 epoch 视为自己最近看到的 epoch。 |
| `Command` → `Observation` | 控制平面 | 一次驱动调用。应用操作携带对应数据行的代次，对象也会携带该代次。 |
| `Sidecar` → `SidecarConfig` | Agent | 代表工作空间询问其 [Sidecar](#the-sidecar) 提供的内容。 |
| `Revisions` | 控制平面 | 每个运行中工作空间的 Sidecar 所提供内容的版本，在发生变化时发送。 |
| `Authorize` → `Authorized` | Agent | 发往工作空间的请求是否可以通过，供[网关](workspace-access.md)使用。 |
| `Activity` | Agent | 过去半分钟内，网关传入和传出每个工作空间的字节数。 |
| `Inventory` | Agent | 可运行工作空间的就绪、可调度节点能够分配多少资源；这些节点由工作节点的节点选择器选中，其污点可被工作空间或设备类容忍。内容包括：全部此类节点及其中最大节点的 CPU 和内存、每种加速器类的可调度单元数、物理扩展资源总量（全局及每个规范化节点选择器/容忍度池，`accelerator.slices.v1`）、存储类和运行时类，以及不允许声明扩容的存储类。大于最大节点的工作空间不会被放置到该工作节点。每分钟检查一次，连接时和发生变化时发送，此外每十分钟发送一次，以表明情况仍然如此。 |
| `Changed` | Agent | 集群中对象发生变化的资源。其数据行会被标记为到期，使调和器立即检查，而不是等到下一次访问。 |
| `Statuses` → `Orphans` | Agent | 集群所持全部资源的快照，每页 2,000 项：每项包括其对象应用时所用的代次和当前状况，最后一页还包括其他工作节点的 Agent 创建了多少对象。紧随 `Hello` 之后发送；此后简要快照发现变化时，每十分钟发送一次完整快照；请参阅[追赶状态](#catching-up)。 |
| `Digest` → `Digested` | Agent | 每十分钟发送一次的简要快照：资源数量，以及每项资源的种类、ID、代次和阶段所计算的哈希（`worker.Digest`）。 |
| `ExternalVolumesNotice` | 控制平面 | 工作节点已登记并接管的现有外部 PVC 的摘要，发生变化时发送给声明支持 `volume.external_watch.v1` 的 Agent。 |
| `ListExternalVolumes` → `ExternalVolumesPage` | Agent | 工作节点已登记并接管的现有外部 PVC 的键集分页列表（`id`、`claim`、`shared`），连接时在初始快照之前获取，并在 `ExternalVolumesNotice` 每次变化时获取，使 Agent 以严格只读方式观察这些 PVC。 |

- **身份认证。** Agent 在发往 `GET /v1/workers/connect` 的升级请求中，将其工作节点令牌作为 bearer 令牌发送。令牌以 `idkw_` 开头；控制平面保存其 SHA-256 摘要。
- **存活检测。** 每端每 20 秒发送一次 ping，如果 10 秒内未收到 pong 就关闭连接。Agent 以 1 到 30 秒之间的抖动退避重新连接。读取绝不等待：超出对端可同时处理 64 个请求上限的请求会得到 `BUSY` 回复；通知会排队并逐一处理，保持发送顺序。
- **版本。** 控制平面支持从上一版本到自身版本的所有协议（`link.Oldest` 到 `link.Protocol`），并以 `UNSUPPORTED` 拒绝其他协议，同时说明自己支持哪些协议。先升级控制平面，再升级 Agent，双方版本相差不超过一个发布版本：上一发布版本的 Agent 在此期间可以继续工作。协议就是连接本身，即帧如何封装和回复，很少发生变化。
- **功能。** Agent 连接时会列出除应用其资源种类外还具备的功能，每项功能都有版本：`gang.v1`、`mount.read_only.v1`、`volume.shared.v1`、`volume.existing.v1`、`volume.clone.v1`、`volume.transfer.v1`、`volume.external.v1`、`volume.external_watch.v1`、`bandwidth.v1`、`strict_idle.v1`、`multi_accelerator.v1`、`sidecar.mtls.v1`、`task.root.v1`、`accelerator.slices.v1`，以及 `usage.v1`（启用 `agent.usage` 时）。需要某项功能的资源会交给其工作节点上列出该功能的 Agent；如果没有这样的 Agent，则以 `worker_outdated` 失败。需要某项功能的新工作空间或集群不会被放置到已连接 Agent 缺少该功能的工作节点上。当一项功能的变化超出另一端可以忽略的范围时，就采用下一个版本；只要 Agent 仍支持旧版本，就将新版本与旧版本一并列出，因此功能可以逐项变化，而协议完全不变。此外，包含 Agent 不认识字段的命令会被拒绝，而不是被部分应用；没有已连接 Agent 应用的资源种类也会以 `worker_outdated` 失败。Agent 的功能见 `GET /v1/workers/{id}`。

从另一个存储卷克隆的存储卷（`VolumeSpec.clone_of`，功能 `volume.clone.v1`）由一个 Job 填充。该 Job 名为 `clone-<id>`，由其声明拥有，以只读方式挂载源声明和新声明，并以 Sidecar 用户身份从 Sidecar 镜像运行 `idekube-sidecar copy`。Job 运行期间存储卷处于等待状态，Job 放弃时存储卷变为失败；成功后，声明会添加 `idekube.io/cloned` 注解，Job 随即删除。如果源声明的类不是 `ReadWriteMany`，且另一个节点上的工作空间挂载了它，Job 会等待该工作空间停止。存储卷归档和恢复（`VolumeSpec.transfer`，功能 `volume.transfer.v1`）以类似方式通过 `transfer-<id>` Job 运行；该 Job 通过 `TransferTarget` 帧向控制平面请求短期预签名 URL，而不向工作节点提供对象存储凭据。启用 `usage.v1` 后，主 Agent 每分钟发送一个 `Usage` 帧，包含 CPU、内存、GPU、流量和存储卷利用率。
- **命令**在 30 秒后超时。请求携带调用方等待的时长，该时长限制请求被处理的时间；放弃的调用方会发送一个帧来停止请求。取消帧可能先于命令到达，Agent 不会启动调用方已经放弃的命令。连接结束时命令也会被取消，因此任何命令都不会比其所来自的连接存续更久。

### 追赶状态 {#catching-up}

新连接在首份完整快照通过所有安全检查之前不接收命令。如果集群代次领先于数据库，或者首次连接的 Agent 报告已有数据缺失，控制平面会将工作节点置于维护状态，并且不返回孤立资源。恢复后，受影响的连接会重新建立以再次比较快照。

变更发生时会推送，但断开的连接会错过它们，连接结束时排队的通知也会丢失。Agent 不会重放这些变更，而是在每次连接时以及每十分钟根据 informer 缓存构建并发送快照，控制平面将其与工作节点的数据行比较。只有存在差异的行会被标记为到期：对象缺失、对象由另一个代次应用，或实际状况与数据行所述不同，例如 Pod 在连接断开期间崩溃。因此，运行中的工作空间不会按计时器被重复应用；控制平面重启后，发送的命令数量等于有差异的资源数量，而不是工作节点持有的资源总数。

Agent 每十分钟先发送简要快照。控制平面为每条连接保存最近一次完整快照的摘要，以及快照所比较数据行在比较完成后的哈希；两者都相同时，再次比较也会得到相同结果，因此控制平面会回复两者相同，并附上该快照发现的孤立资源。否则，或者当较早版本的控制平面不认识该帧时，Agent 会发送完整快照。两端都会压缩 512 字节及以上的帧（`permessage-deflate`，各自独立压缩）；`idekube_link_frames_total` 和 `idekube_link_frame_bytes_total` 在任一端统计每种帧的数量和字节开销。

最后一页的回复会列出控制平面没有数据行的资源。孤立工作空间和孤立存储卷声明持续孤立十分钟，并跨越至少两个快照后，主 Agent 会将两者删除（因此仍在创建的数据行，或因误操作丢失但很快恢复的数据行不会被误删）；删除时先处理孤立工作空间，再处理孤立声明，使 Pod 终止并让 PVC finalizer 正常释放。工作节点处于维护或排空状态时，绝不会删除任何内容。对象携带创建它的 Agent 所属工作节点的 ID：在两个工作节点共享的命名空间中，另一个工作节点的对象既不会被上报，也不会被删除。

### 多个副本、多个 Agent {#several-replicas-several-agents}

一个 Agent 的连接终止于一个 API 服务器副本。该副本在其**注册表**中持有工作节点，并且只有它会调和工作节点的数据行：每个副本认领自己持有的工作节点的到期行，将其他行留给持有相应工作节点的副本（请参阅[调和](reconciliation.md#workers)）。一个工作节点可以运行多个 Agent，每个 Agent 连接到负载均衡器选择的任意副本；命令具有幂等性，因此持有同一工作节点的副本之间无需协调。

工作节点 chart 运行两个 Agent，尽可能放在不同节点上，并通过中断预算保证保留一个；新版本会先完成滚动发布，再停止旧版本，因此工作节点的网关不会因重启、升级或排空而中断。两者都服务网关并接受命令；其中一个通过 Lease 选举为主 Agent，独自删除孤立资源、检查网络、上报资源清单和配置 Sidecar，避免另一个重复执行。

每个副本每 30 秒检查自己的连接：将对应工作节点标记为已联系，发送已变更的设置，并关闭令牌已轮换或工作节点已删除的 Agent 连接。所有 Agent 都连续 90 秒未被联系的工作节点即为离线。副本关闭时，会以 `going away` 关闭其连接，Agent 随后重新连接到另一个副本。

## 设置 {#settings}

工作节点的设置是 `worker` [设置区段](../administration/settings.md#worker)，工作节点自己的覆盖项会替换顶层字段。控制平面将设置发送给 Agent，由 Agent 据此构建集群对象。工作节点的服务地址信息（域、协议和命名空间）在工作节点安装处配置，其 Agent 在 `Hello` 中上报这些信息。

## 工作空间会变成什么 {#what-a-workspace-becomes}

`worker/kubernetes/manifests.go` 是从规格和工作节点设置到 Kubernetes 对象的纯函数。只有运行中的工作空间才有对象：已停止的工作空间在集群中只保留存储卷，因此对象数量随运行内容增长，而不是随工作空间总数增长。对于 ID 为 `abc` 的运行中工作空间：

| 对象 | 名称 | 说明 |
|---|---|---|
| StatefulSet | `ws-abc` | 1 个副本，其 Pod `ws-abc-0` 保持名称不变：只要旧 Pod 仍存在，控制器就绝不启动新 Pod，即使旧 Pod 正在被驱逐或位于失联节点上，从而确保任意两个 Pod 不会同时挂载一个 `ReadWriteOnce` 存储卷。更新策略为 `OnDelete`；驱动只会先缩容到零再变更它（见下文）。其注解告知网关如何提供服务：`idekube.io/host`、`idekube.io/port`、`idekube.io/public-paths` 和 `idekube.io/access-token`。这些注解位于 StatefulSet 而非其 Pod 模板上，因此修改它们不会重启任何内容。`idekube.io/spec` 是应用时所用规格的摘要：摘要匹配期间，Agent 会保持 Pod 不变，使工作节点设置和 Agent 自身版本从下次启动开始生效。`idekube.io/generation` 和标签 `idekube.io/worker` 表明应用的是数据行的哪个代次、属于哪个工作节点。 |
| Service | `ws-abc` | 仅用于调度组成员（`spec.gang`）：无头 Service，发布 Pod 地址，包括尚未就绪的 Pod，并由 StatefulSet 拥有，随后者一并删除。其他成员通过 `ws-abc-0.ws-abc` 访问该 Pod（`worker.MemberHost`）。 |
| Secret | `ws-abc-tls` | 每个工作空间独立的 mTLS 材料（`ca.crt`、`tls.crt`、`tls.key`），由 StatefulSet 拥有，并以只读方式挂载到 `/etc/idekube/tls`，仅供 `idekube` Sidecar 容器使用，绝不挂载到 `workspace` 容器。不计入 `idekube.io/spec`，因此证书轮换可以原地更新 Secret，而无需重启 Pod。 |
| NetworkPolicy | `ws-abc` | 只要 Agent 知道自己的命名空间和 Pod 标签就始终应用：即使工作空间网络隔离已关闭，也将 Sidecar 端口 `7070` 和 `7071` 严格限制为仅工作节点的 Agent Pod 可访问；隔离开启时，还会在所有非 Agent 入站规则中排除 `7070` 和 `7071`。 |

除此之外，每个工作空间没有自己的 Service 或 Ingress：工作节点的[网关](workspace-access.md)将每个工作空间的主机名路由到其 Pod 地址，运行期间可能变化的内容来自其 Sidecar。

ID 为 `xyz` 的存储卷会变成 PersistentVolumeClaim `vol-xyz`，使用其存储卷类别指定的 StorageClass。

Pod 中有一个名为 `workspace` 的容器，旁边是 [Sidecar](#the-sidecar) `idekube`。`workspace` 容器具有：

- 镜像，通过 `worker.registry_mirrors` 重写；
- 来自工作空间的 CPU 和内存限制，以及分别由限制除以 `worker.cpu_overcommit` 和 `worker.memory_overcommit` 得到的请求；
- 设备会体现为扩展资源及 `worker.accelerators` 中其类的任何 `extra_resources` 上相匹配的请求和限制，并带有该类的节点选择器、容忍度、`scheduler_name`、非保留 Pod `annotations` 和 RuntimeClass；
- 模板指定运行时时，以该运行时作为 RuntimeClass；
- 模板网络，位于 Pod 的 `k8s.v1.cni.cncf.io/networks` 注解中，供 Multus 使用（保留，尚未测试）；
- 模板健康路径上的 HTTP 就绪探针；未指定健康路径时，使用端口上的 TCP 探针；
- 模板的环境变量，以及模板无法设置的 `IDEKUBE_ACCESS_TOKEN`；
- 以只读方式挂载的 Sidecar 目录 `/run/idekube`，以及从该目录挂载到 `/etc/idekube/startup.bash/50-idekube.sh` 的启动钩子；`/run/idekube-tasks` 供任务写入；
- 每个已挂载存储卷对应一个挂载，挂载为只读时此处也为只读，Sidecar 中同样如此；模板设置共享内存大小时，使用相应大小的内存支持 `/dev/shm`；
- 无服务账户令牌，也无服务链接。

对象带有 `app.kubernetes.io/managed-by: idekube` 标签，工作空间对象还带有 `idekube.io/workspace: <id>` 和 `idekube.io/team: <team id>`，声明则带有 `idekube.io/volume: <id>`。共享存储卷的声明为 `ReadWriteMany`（`VolumeSpec.shared`），否则为 `ReadWriteOnce`。

### 调度组 {#gangs}

要么全部同时调度、要么全部不调度的各个工作空间，例如[集群](../using/clusters.md)的节点，共享一个调度组（`WorkspaceSpec.gang`：其名称、大小和成员的序号）。成员 Pod 带有标签 `idekube.io/gang`、注解 `idekube.io/gang-size` 和调度门控 `idekube.io/gang`，该门控阻止调度器放置 Pod。一旦调度组的所有 Pod 都存在，主 Agent 就会放行它们；它会在 Pod 变化时检查，此外每分钟检查一次，但绝不在维护期间执行。这是驱动 `gang` 功能的一项例程（`worker.Routine`：某项功能让主 Agent 自主执行的工作，Agent 无需了解其具体内容即可运行）；节点故障后重新创建的成员会发现其他成员已经存在，并立即放行。调度组扩大或缩小时，成员无需重启：其大小与网络规则一样，不计入决定是否重新创建 Pod 的摘要；带有门控的最新 Pod 表明当前成员数，使新增成员一起放行，而运行中的成员在变更前已经存在。被门控的 Pod 会报告自己正在等待组内其他成员。

控制平面根据工作节点上报的可用空间，将整个调度组作为一个整体接纳；如果其成员未能全部及时运行，也会将整个调度组停止：Kubernetes 自身的成组调度仍处于 alpha 阶段。调度组、只读挂载和共享存储卷都是[功能](#the-link)：未列出这些功能的 Agent 不会收到需要它们的资源，要求这些功能的数据行会以 `worker_outdated` 失败，直至 Agent 升级。

## Sidecar {#the-sidecar}

每个工作空间 Pod 都将 Sidecar `idekube` 作为原生 Sidecar 容器运行：它是一个 `restartPolicy: Always` 的初始化容器，需要 Kubernetes 1.29 或更高版本。它在工作空间之前启动，并与 Pod 生命周期相同。它以工作空间用户身份（`worker.sidecar.run_as_user`）运行，没有特权。它不会自行发出请求：由其工作节点的 Agent 配置它，且它能执行的操作不会超出其工作空间。

```mermaid
sequenceDiagram
  participant A as Agent
  participant S as Sidecar
  participant C as Control plane
  participant W as Workspace container
  Note over S: runs, its startup probe waits
  A->>S: GET /agent/v1/revision (sidecar token)
  A->>C: Sidecar over the link (access token)
  C-->>A: SidecarConfig (revision, variables, keys, tasks)
  A->>S: PUT /agent/v1/config
  S->>S: write /run/idekube
  Note over S,W: the startup probe passes, the workspace starts
  W->>W: startup.sh runs the hook as root
  C-->>A: Revisions, once something changes
  A->>S: PUT /agent/v1/config
```

1. **发送给它的内容。** 控制平面回复工作空间的变量、创建者的 SSH 密钥（当模板提供 SSH，且创建者账户处于活跃状态并仍可打开工作空间时）、git 凭据、模板任务、放置文件的步骤，以及 SSH 客户端的密钥和对等节点（其集群的其他节点），并附上一个版本号。版本号是数据库序列值，每当变量、SSH 密钥、团队成员身份或创建者账户发生变化时，触发器都会提升它，因此任何代码路径都不会遗忘它。每个控制平面副本每三秒读取一次其工作节点上运行中工作空间的版本摘要，即版本号的计数和总和，由部分索引响应；只有摘要变化或已过五分钟时才读取全部版本，并在版本变化时发送给 Agent。
2. **由谁配置。** Agent 的 informer 一发现 Sidecar 容器运行，以及每次版本变化时，Agent 就会进行配置：它询问 Sidecar 当前持有的版本，只有该版本较旧时才会发送配置。每个工作节点都有自己由控制平面管理的 ECDSA P-256 CA（其私钥密封在 PostgreSQL 中）；控制平面通过 `Configure` 向 Agent 下发短期客户端证书和 CA 证书包，并通过 `WorkspaceSpec.sidecar_tls` 下发每个工作空间的服务器证书（`ws-<id>.idekube.internal`）。Sidecar 仅在端口 `7071` 上通过 TLS 1.2+ 提供 `/agent/v1/`，使用 `RequireAndVerifyClientCert`（从磁盘上的 `/etc/idekube/tls` 热重载证书），并额外检查工作空间的 **Sidecar 令牌**（`Bearer`）；该令牌与访问令牌一样在每次启动时生成，且只提供给 Sidecar 容器。升级前已经运行且没有 mTLS 的 Pod 会回退到端口 `7070`，直至重启。Sidecar 会保留较新的版本而不是较旧的版本，其目录在其自身重启后仍会保留。重启后的 Agent 会询问每个 Sidecar，只发送发生变化的内容。在[维护](../administration/workers.md#maintenance)期间，已持有配置的 Sidecar 会保留该配置。
3. **它写入的内容。** 在 `/run/idekube` 中写入：供 shell 使用的 `env.sh`、供 PAM 使用的 `environment`、两个 `supervisord` 区段、`ssh/authorized_keys`、`ssh/id_idekube`、用于访问对等节点的 `ssh/config` 和 `ssh/hosts`、`tasks.sh`（非 root 任务）、`root-init.sh`、`root-tasks.sh`、`run-root-tasks.sh`，最后是 `revision`。每个文件都整体替换。Git 凭据**绝不会**写入磁盘：Sidecar 严格将其保存在内存中，通过 Unix 域套接字 `/run/idekube/git.sock` 提供给 git，并使用 `SO_PEERCRED` 验证对端 UID。第一份配置写入后，启动探针就会通过（或者在启动等待期限届满后通过，使控制平面无法访问时工作空间仍能启动，而任务会等待配置）。
4. **它提供的内容。** 在端口 `7070` 上，Sidecar 为 kubelet 的启动探针提供 `GET /healthz`，并通过网关向平台页面、`idkctl` 和 MCP 服务器提供 `/.idekube/`（工作空间存储卷中的文件——挂载在 Sidecar 内隔离的 `/volumes/` 路径下——以及任务状态及其输出）；请参阅[工作空间访问](workspace-access.md#the-platforms-pages-and-the-sidecar)。其 API 描述见 `backend/sidecar.openapi.json`。`/agent/v1/` 仅在端口 `7071` 上通过 mTLS 提供（mTLS 激活后绝不在端口 `7070` 上提供）。
5. **钩子。** 镜像的 `startup.sh` 在启动 `supervisord` 之前，以 root 身份运行 `50-idekube.sh`。它通过 `[supervisord] environment` 区段向服务提供变量（使用已安装版本的转义方式：在 4.3 及更早版本中，该设置会展开两次并在没有转义的情况下拆分），让登录 shell 和交互式 shell 加载 `env.sh`，将 `environment` 文件添加到 `sshd` 的 PAM 会话，使 `sshd` 在每次登录时向 `idekube-keys` 询问用户密钥（`AuthorizedKeysCommand`，仅响应工作空间用户），将 `/run/idekube-tasks` 锁定为 `0:0 1777`，并新建权限为 `0:0 0755` 的 `root/` 子目录和权限为 `0:0 0700` 的 `/var/lib/idekube/tasks`，在服务启动前以清理过的 `env -i` 环境同步运行 `root-init.sh`（如果 Sidecar 以失败时放行方式启动，则最多等待 `revision` 10 秒），并添加用于非 root 任务（`user=$user`）和 root 命令任务（`user=root`，仅在需要时）的 `supervisord` 程序。非 root 任务向日志追加内容，Sidecar 在日志超过 4 MiB 后进行轮转；root `init` 将输出限制为 4 MiB 且不产生 `SIGPIPE`，`run-root-tasks.sh` 在 root 命令日志超过 4 MiB 后轮转并保留一个较旧分段，而 Sidecar 只从 `/run/idekube-tasks/root` 提供 root 任务状态。`/run/idekube` 在工作空间中为只读。

## 网关 {#the-gateway}

Agent 的 Pod 还运行 Envoy，由 Agent 通过 xDS（`worker/gateway`）配置。监听器、TLS 和过滤器是静态的，位于工作节点 chart 渲染的引导配置中；Agent 提供路由和上游集群，并响应 Envoy 的授权检查。两者在 Pod 内通过 `127.0.0.1` 通信，Envoy 的管理接口也监听该地址，因此 Pod 之外没有任何对象能够读取路由及其中的访问令牌。

Agent 通过 informer 了解每个工作空间的 StatefulSet 和就绪 Pod。每个拥有就绪 Pod 的运行中工作空间都会成为其主机名对应的虚拟主机，路由到 Pod 地址；公共路径是独立路由，无需授权。任何其他主机都会落入一条只有授权过滤器响应的路由。配置版本是路由的哈希，因此工作节点的每个 Agent 都提供相同配置，而 Agent 重启期间 Envoy 会继续提供上一份配置。Envoy 以增量方式接收配置（delta xDS）：工作空间启动或停止时，只发送这一项变化。它只保留 Agent 读取的统计信息，即每个工作空间的流量和自身流量，因为一个工作节点可能运行数千个工作空间，每个工作空间对应两个上游集群。

## Kubernetes 驱动 {#the-kubernetes-driver}

`worker/kubernetes` 使用字段管理器 `idekube`，通过服务器端应用来应用这些对象，并强制解决冲突。工作空间的 Pod 绝不会被原地替换：规格变化时，驱动先将其 StatefulSet 缩容到零，等待集群中不再存在该工作空间的 Pod（从 API 服务器而非 informer 读取），然后才以 1 个副本应用新规格。已停止的工作空间也以同样方式缩容到零，随后删除其 StatefulSet；其声明会保留。较早版本用于运行工作空间的 Deployment 会像旧 Pod 一样被移除。

只要 Agent 知道自己的命名空间和 Pod 标签（`IDEKUBE_AGENT_NAMESPACE` 和 `IDEKUBE_AGENT_LABELS`，由 chart 设置），Sidecar 端口 `7070` 和 `7071` 就始终严格限制为仅工作节点的 Agent Pod 可访问。工作空间网络隔离关闭时，一个仅匹配该 Agent 所属发行实例的共享 Sidecar 防护 NetworkPolicy 会限制端口 `7070` 和 `7071`，同时保持所有其他工作空间流量开放。隔离开启时（`spec.network`），每个工作空间都会得到一个 NetworkPolicy `ws-<id>`，在 StatefulSet 之前应用，并在工作空间的 Pod 全部消失后删除：入站允许 Agent 的 Pod，并在所有非 Agent 规则中排除 `7070` 和 `7071`；出站始终允许工作空间通过 Agent 的控制/传输端口（`8081`）访问 Agent 的 Pod，并通过端口 53 访问集群 DNS 服务器（`worker.dns` 指定的 Pod 和地址，端口 53 上不允许任何其他主机），默认阻止私有、链路本地和云元数据 CIDR，然后在其上叠加规格中的规则。没有 `IDEKUBE_AGENT_NAMESPACE` 和 `IDEKUBE_AGENT_LABELS` 时，带有 `network` 的规格为 `FAILED`。

Agent 在启动时和每小时检查集群是否执行网络策略；如果一次检查无法确定，则五分钟后再次检查。它使用 Sidecar 镜像以 `probe` 模式运行 Deployment `idekube-netcheck-<agent>`，连接到其 Pod，为其添加不允许任何流量的 NetworkPolicy，并观察连接是否停止。它在资源清单中报告 `enforced`、`unenforced` 或 `unknown` 及原因，并移除这些对象；Agent 死亡时遗留的对象，会在一刻钟后的下一次检查中移除。资源清单报告带有 Agent 获取报告的时间；由于控制平面并发处理帧，早于已保留报告的报告会被丢弃。规格如果要求工作节点设置未提供的设备类、运行时、网络或存储卷类，就会变为 `FAILED`。对于已运行的工作空间，Agent 仍会应用其网络隔离策略。

它报告：

| 观察结果 | 时机 |
|---|---|
| `READY` | StatefulSet 运行当前规格，且有一个就绪副本。 |
| `STOPPED` | 工作空间不应运行，且其 StatefulSet 和 Pod 已消失。 |
| `PENDING` | 任何仍在收敛的情况。Pod 无法调度时，消息携带调度器的原因。 |
| `FAILED` | 某个容器（包括 Sidecar）因 `ImagePullBackOff`、`ErrImagePull`、`InvalidImageName`、`CrashLoopBackOff`、`CreateContainerConfigError` 或 `RunContainerError` 而等待；集群拒绝了对象本身（HTTP 400、403 或 422）；或声明为 `Lost`。 |
| `ABSENT` | 删除之后，StatefulSet 及其 Pod 或声明已消失。 |

其他集群错误会被抛出，显示为状态消息，并由调和器重试。驱动通过 informer 监视带有 `app.kubernetes.io/managed-by: idekube` 标签的 StatefulSet、Pod、声明和网络策略，并将每项变化报告为 `Changed`。

**凭据。** Agent 在集群内使用其 Pod 的服务账户，否则回退到本地 kubeconfig（`make agent.run`）。除非 chart 指定了其他命名空间，否则工作空间运行在 `<release>-workspaces` 中。

**权限。** `idekube-worker` chart 将 Agent 的服务账户绑定到工作空间命名空间中的一个 Role，该 Role 恰好涵盖这些对象：StatefulSet、Deployment（用于网络检查）、PersistentVolumeClaim 和 NetworkPolicy（get、list、watch、create、patch、delete），Secret（get、list、watch、create、update、patch、delete，用于每个工作空间的 Sidecar mTLS 证书），Pod（get、list、watch，以及用于放行调度组的 patch），Service（get、create、patch，用于调度组成员相互访问的名称）和 Job（get、create、patch、delete，用于存储卷克隆和传输）。一个 ClusterRole 允许它列出节点、StorageClass 和 RuntimeClass 以生成资源清单（并在启用 `agent.usage` 时授予最小权限的 `nodes/stats` 和 `nodes/metrics` get）；没有该 ClusterRole 时，Agent 会报告空资源清单，但仍能正常工作。API 服务器完全没有任何 Kubernetes 权限。
