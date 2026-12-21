---
title: 存储
---

## 存储卷类别 {#volume-classes}

存储卷按**存储卷类别**创建。类别由 `worker` 设置提供，也可在每个工作节点的覆盖设置中单独提供；存储卷会创建在提供其类别的工作节点上（请参阅[工作节点](workers.md#placement)）。类别指定其背后的 Kubernetes StorageClass、其中的存储卷能否扩容，以及多个工作空间能否同时挂载一个存储卷：

```yaml title="values.yaml"
settings:
  worker:
    volume_classes:
      - name: standard        # what users choose; the first class is the default
        title: Standard
        storage_class: ""      # empty: the cluster's default StorageClass
        expandable: true
      - name: fast
        title: Fast SSD
        storage_class: ceph-rbd-ssd
        expandable: true
      - name: bulk
        title: Bulk HDD
        storage_class: nfs-hdd
        expandable: false
      - name: shared
        title: Shared
        storage_class: nfs-client   # must support ReadWriteMany
        expandable: true
        shared: true
```

用户在创建存储卷或工作空间的主目录卷时选择类别；不选择时使用第一个类别。指定未提供的类别会失败并报告 `worker_unoffered`。默认提供一个类别 `standard`，使用集群的默认 StorageClass。

之后移除类别不会影响集群中的现有存储卷，但其声明将无法再协调：它们会报告 `failed`，直到重新提供该类别。

## 存储卷就是 PersistentVolumeClaim {#volumes-are-persistentvolumeclaims}

工作节点上的每个存储卷都会成为工作空间命名空间中一个名为 `vol-<id>` 的 PersistentVolumeClaim，其请求为以 MiB 计的存储卷容量，并使用该类别的 StorageClass。`shared` 类别的存储卷以 `ReadWriteMany` 声明，可由同一团队、同一工作节点上的多个工作空间同时挂载；其他存储卷使用 `ReadWriteOnce`，最多由一个工作空间挂载，数据库会保证这一限制。存储卷保留创建时的访问模式：之后将类别标记为共享只影响新存储卷，因为 Kubernetes 无法更改声明的访问模式。

只有 StorageClass 支持跨节点 `ReadWriteMany`（NFS、CephFS、云文件服务）时，才应将类别标记为 `shared`。单节点开发集群的 hostpath 存储会接受声明，但这不能证明真实环境中的行为。

创建工作节点未定的存储卷时，在工作空间挂载它之前不会有声明（阶段为 `unbound`）；随后其工作节点就是工作空间所在的工作节点，两者在同一事务中选定。放置工作空间时会考虑此类存储卷的类别。

## 纳入外部 PersistentVolumeClaim {#adopting-external-persistentvolumeclaims}

拥有 `storage:manage` 权限的管理员可以通过**存储卷 -> 纳入已有数据卷**，或使用带 `external_claim` 和 `worker_id` 的 `POST /v1/volumes`，纳入工作节点的工作空间命名空间中已有的 PersistentVolumeClaim（例如共享数据集或云文件服务声明）（`size_mb` 可选，会从集群容量观测得出；`shared` 可选择覆盖类别的共享模式）。工作节点必须运行宣告支持 `volume.external.v1` 的 Agent。

纳入的外部存储卷遵循严格的非破坏性约束：

- **只读的集群验证和观测。** 工作节点 Agent 只读取 PVC，确认它存在、尚未由 IDEKube 管理（`idekube.io/volume` / `app.kubernetes.io/managed-by=idekube`），并在标记为 `shared` 时支持 `ReadWriteMany`。以 `vol-` 开头的声明名称会被拒绝，确保平台管理的声明绝不会被纳入。IDEKube 绝不会对已纳入的 PVC 应用或修改标签、注解或规格。宣告支持 `volume.external_watch.v1` 的 Agent 通过 Kubernetes watch 和重连快照，以严格只读方式观测已注册的外部 PVC，因此在初始纳入失败后出现的 PVC 会自动从 `failed` 恢复为 `ready`，容量扩展会更新 `capacity_mb`，上游删除会使存储卷变为 `lost`（恢复后回到 `ready`），且绝不会触发孤儿清理或集群被清空后的维护锁定。
- **注销而不删除数据。** 删除已纳入的存储卷——直接删除、批量删除或删除其团队时——只会移除 PostgreSQL 记录（并将其从 Agent 的只读观测集合中移除），绝不会删除 Kubernetes 中的底层 PVC。
- **不影响配额或计费。** 已纳入的存储卷不计入团队 `storage_mb` 配额和计费存储，也不参与闲置归档和工作节点排空。
- **支持的操作。** 已纳入的存储卷可以重命名、由工作空间挂载（并以 `ro`、`rw` 或 `clone` 共享给团队），以及克隆为常规的托管存储卷。扩容、归档和重建为空卷会被拒绝并报告 `volume_external`；请改为直接在 Kubernetes 中管理 PVC。
- **声明名称的可见性。** 每个能查看存储卷的调用方都会收到 `external: true`，而 `external_claim` 只返回给拥有 `storage:read`、`storage:maintain` 或 `storage:manage` 权限的调用方。

## 预期行为 {#behaviour-to-expect}

- **等待中的存储卷。** 对于首次使用时才绑定的 StorageClass（`WaitForFirstConsumer`），存储卷会保持 `pending`，直到挂载它的工作空间被调度。这是正常现象。
- **扩容。** 存储卷只能扩容，并且只能位于 `expandable` 类别中；否则请求会失败并报告 `volume_fixed_size`。只有 StorageClass 设置了 `allowVolumeExpansion` 时，才应将类别标记为可扩容；如果集群仍拒绝更改，存储卷会报告 `failed` 并附上集群的消息。
- **挂载。** Kubernetes 无法向正在运行的 Pod 添加存储卷，因此如果工作空间正在运行，更改其挂载内容会使它重启。工作空间的挂载内容作为一个整体设置（`PUT /v1/workspaces/{id}/mounts`，或在 `PATCH /v1/workspaces/{id}` 中使用 `mounts`，在一个事务中同时更新设置和挂载），使一次更改只重启一次。挂载可以是只读的，也可以指定可选的相对 `sub_path`（需要工作节点功能 `mount.sub_path.v1`）；驱动程序通过 `os.OpenRoot` 将 `subPath` 相同地应用于工作空间容器及其 sidecar 容器，并在同一个共享（`ReadWriteMany`）存储卷以不同路径多次挂载时，对 `Pod.Spec.Volumes` 去重。Kubernetes 会在读写挂载时自动创建缺失的 `sub_path` 目录，而只读挂载要求目录事先存在。
- **升级。** 挂载已从 `volumes.workspace_id` 移至 `volume_mounts` 表，并且存储卷的工作节点可以为空。在滚动升级到此版本期间，被替换之前，上一版本的副本看不到挂载，并且会在未放置的存储卷上失败。
- **最近使用。** 每个存储卷都会记录运行中的工作空间最近一次挂载它的时间（`last_used_at`，精度约为五分钟），这是归档无人使用的存储卷的依据。
- **删除。** 删除存储卷会删除其声明。底层数据的处理方式取决于 StorageClass 的回收策略。
- **权限。** `storage:read` 可以列出和检查每个团队的存储卷；`storage:maintain`（由 `operator` 持有）还允许执行运维生命周期操作——归档、恢复、取消归档和删除——但不允许克隆、共享、扩容、创建或挂载其他团队的存储卷。完整的跨团队存储卷管理需要 `storage:manage`（由 `admin` 持有）。
- **配额。** 存储卷容量计入所有者的 `storage_mb` 配额。请参阅[配额](quotas.md)。

## 对象存储 {#object-storage}

一些插件会将文件保存在数据库之外：[Canvas](../plugins/canvas.md) 插件会保存活动的课程文件。这些文件会进入 S3 兼容的对象存储，例如 AWS S3、MinIO、SeaweedFS 或 Ceph，并在 `object_storage` 设置部分中配置：

```yaml
settings:
  object_storage:
    endpoint: https://s3.eu-west-1.amazonaws.com
    region: eu-west-1
    bucket: idekube           # it must exist
    prefix: production/       # every key starts with it
    access_key: ...
    secret_key: ...
    path_style: false         # true for most MinIO, SeaweedFS and Ceph installs
```

设置页面上的**检查对象存储**或 `POST /v1/object-storage/check` 会使用当前设置访问存储桶。请在存储桶中添加生命周期规则，在一天后中止未完成的分段上传：否则，中途停止的上传会留下分段。

凭据保留在控制平面。需要某个对象的工作空间会通过其工作节点的 Agent 获得一个有效期为十五分钟的签名链接；因此，工作空间会直接访问对象存储。如果工作空间使用的访问地址与控制平面不同，请将该地址设为工作节点的 `object_storage_endpoint`。

## 归档 {#archives}

长期无人使用的存储卷会一直占用工作节点上的存储。配置对象存储后，存储卷可以被**归档**：其中保存的内容会压缩并移至对象存储，其声明会从工作节点的集群中移除；需要时再进行**恢复**，原有内容恢复后存储卷即就绪。用户可以在**存储卷**页面归档和恢复自己的存储卷；`archive.after_days`（默认为 0，即不自动归档）会让每小时运行的任务 `storage.archive_idle` 将这么久无人挂载的存储卷分批归档，每次几个。无论哪种方式，都会通知其创建者。

只有在没有任何运行中或启动中的工作空间挂载存储卷时，才会归档它；挂载已归档存储卷的工作空间在存储卷恢复或不再挂载之前无法启动。恢复需要存储卷容量对应的配额，并且可以指定任何在线、接受新存储卷且同名存储卷类别与存储卷共享模式匹配的工作节点（或其当前工作节点）。恢复到其他工作节点会将先前工作节点上所有已停止的工作空间与该存储卷分离，并重置观测容量；已归档的存储卷也可以在工作节点被移除后继续保留，之后恢复到另一个兼容的工作节点。

工作节点的主 Agent 使用 sidecar 镜像运行一个名为 `transfer-<volume>` 的任务，挂载声明，将其中内容写成 zstd 压缩的 tar 流，分成 32 MiB 的部分，最后写入清单，因此中途停止的归档绝不会被当作完整归档读取；恢复会将其读回一个新的声明，绝不会写到声明之外。与工作空间的抓取一样，该任务使用只有它持有的令牌向 Agent 询问每个对象的位置，控制平面则以有效期为一小时的签名链接告知其位置：对象存储的凭据绝不会到达工作节点。任务以 sidecar 用户身份运行：无法读取的文件会导致归档失败，随后放弃归档；**取消归档**会停止归档，存储卷保持原样。归档保存在 `archives/<volume>/<transfer>/` 下，在恢复后或随其存储卷一起移除。

释放源存储卷声明前，控制平面会读取清单并检查分片序列和总大小。检查失败时保留源存储卷声明。可选择**停止归档**来丢弃未完成的上传。

归档按其中压缩后的内容单独计费，以 GiB 计（`billing.prices.archive_gib`），并计入团队的 `archive_mb` 配额（默认 500 GiB），而不计入存储配额。上传期间按源卷容量预留归档配额。上传完成后按压缩大小占用，恢复期间仍然计入。存储卷所在工作节点必须运行支持传输的版本（`volume.transfer.v1`）。

## 平台自身的存储 {#storage-of-the-platform-itself}

随附的 PostgreSQL、Valkey 和 Prometheus 各使用一个 PersistentVolumeClaim，分别通过 `postgresql.storage`、`valkey.storage` 和 `prometheus.storage`（`size` 和 `storageClass`）设置容量和放置位置。PostgreSQL 保存全部期望状态：请备份它。
