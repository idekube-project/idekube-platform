# 子系统接口：运行时提供者（runtime）

| 项目 | 值 |
|---|---|
| 标题 | runtime 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0001](../../03-architecture/adr/ADR-0001-runtime-provider-abstraction-and-agent-model.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0016](../../03-architecture/adr/ADR-0016-instance-identity-bootstrap.md), [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md) |

> 0.3.4 变更（ADR-0018）：Provider 新增 `Configure`（Shard 作用域与 epoch）、`ListUnownedObjects` 与能力位 `scoped_management`/`local_leader_election`/`capacity_source`；卷与快照请求携带 `shard_id`；Agent 协议按 Shard 注册，`Hello`/`Command`/`AgentMessage` 携带 epoch，`ClusterConfig` 由 `ShardConfig` 取代；ClusterService 增加 Shard 作用域、排空、强制退役与按 Shard 的凭据/令牌操作；`ProviderClient` 与 `ClusterRegistry` 改以 shardId 路由。按 ADR-0008 只增不删：被取代的字段标 `deprecated`。

## 1. 插件接口 `idekube.plugin.runtime.v1`（RuntimeProvider，Agent 内调用）

```protobuf
syntax = "proto3";
package idekube.plugin.runtime.v1;

service RuntimeProvider {
  rpc Configure(ConfigureRequest) returns (google.protobuf.Empty);           // 0.3.4：Agent 启动/epoch 变化/配置变更时调用；之后全部调用只作用于该作用域与 Shard
  rpc GetCapabilities(google.protobuf.Empty) returns (Capabilities);
  rpc GetHealth(google.protobuf.Empty) returns (Health);
  rpc GetCapacity(google.protobuf.Empty) returns (Capacity);

  // 实例
  rpc CreateInstance(CreateInstanceRequest) returns (CreateInstanceResponse);   // 异步: 返回后通过 WatchInstances 推进
  rpc StopInstance(StopInstanceRequest) returns (google.protobuf.Empty);        // 优雅; grace 后 force
  rpc DeleteInstance(DeleteInstanceRequest) returns (google.protobuf.Empty);    // 幂等; 不存在视为成功
  rpc DescribeInstance(DescribeInstanceRequest) returns (InstanceStatus);
  rpc ListInstances(ListInstancesRequest) returns (ListInstancesResponse);      // 本作用域内、本 Shard 的全量 (含孤儿), 分页
  rpc ListUnownedObjects(ListUnownedObjectsRequest) returns (ListUnownedObjectsResponse); // 0.3.4：带平台标记但缺少 shard-id 或 shard-id 不属于 live_shard_ids 的对象（只登记，INV-RT-010）
  rpc WatchInstances(WatchInstancesRequest) returns (stream InstanceEvent);
  rpc VerifyInstancePeer(VerifyInstancePeerRequest) returns (VerifyInstancePeerResponse); // 校验对端出示的实例身份证明（ADR-0016；K8s：TokenReview）

  // 卷
  rpc CreateVolume(CreateVolumeRequest) returns (VolumeStatus);
  rpc DeleteVolume(DeleteVolumeRequest) returns (google.protobuf.Empty);
  rpc DescribeVolume(DescribeVolumeRequest) returns (VolumeStatus);
  rpc ListVolumes(ListVolumesRequest) returns (ListVolumesResponse);
  rpc ResizeVolume(ResizeVolumeRequest) returns (VolumeStatus);                 // 可选 (capability volumeResize)

  // 快照数据面 (可选 capability snapshot)
  rpc ExecSnapshot(ExecSnapshotRequest) returns (stream SnapshotProgress);      // 从卷读取 → 上传 SnapshotStore
  rpc RestoreVolume(RestoreVolumeRequest) returns (stream SnapshotProgress);    // 从 SnapshotStore → 写入卷

  // 可选: 直接执行 (调试/运维, capability exec)
  rpc Exec(stream ExecInput) returns (stream ExecOutput);

  // 可选: Shard 内本地选主 (capability local_leader_election, ADR-0018 §4)
  rpc AcquireLeadership(AcquireLeadershipRequest) returns (stream LeadershipEvent); // 持续流: ACQUIRED{term} / LOST；LOST 后 Agent 必须停止变更调用
}

message ConfigureRequest {
  string cluster_id = 1; string shard_id = 2;
  string provider_scope = 3;              // 不透明; K8s: namespace 名
  int64 epoch = 4;                        // 当前 fencing epoch（Provider 打在所创建对象的注解上，便于取证）
  google.protobuf.Struct provider_config = 5;  // Cluster 级 Provider 配置（宿主解密后传入）
}
message ListUnownedObjectsRequest { repeated string live_shard_ids = 1; string page_token = 2; int32 page_size = 3; }
message UnownedObject { string kind = 1; /* instance|volume|other */ string provider_ref = 2; map<string,string> labels = 3; string ownership = 4; /* unlabeled|unowned */ }
message ListUnownedObjectsResponse { repeated UnownedObject objects = 1; string next_page_token = 2; }
message AcquireLeadershipRequest { string holder_identity = 1; /* = agent_instance_id */ }
message LeadershipEvent { enum Kind { KIND_UNSPECIFIED = 0; ACQUIRED = 1; LOST = 2; } Kind kind = 1; int64 term = 2; }

message Capabilities {
  string provider_type = 1;                     // "kubernetes" | "docker" | ...
  repeated string interface_versions = 2;       // ["1.0"]
  repeated IsolationLevel isolation_levels = 3; // 支持的隔离级别
  bool network_isolation = 4;                   // 能保证不同 team 实例互不可达
  bool snapshot = 5; bool volume_resize = 6; bool gpu = 7; bool exec = 8; bool tunnel = 9;
  repeated string namespace_strategies = 10 [deprecated = true];    // 0.3.4 取消（一个 Shard 一个作用域，ADR-0018）
  int32 max_instances = 11;
  bool scoped_management = 12;                  // 0.3.4：支持 Provider 作用域（false → 每 Cluster 仅 1 个 Shard）
  bool local_leader_election = 13;              // 0.3.4：支持 Shard 内本地选主（false → 不可开启备用）
  CapacitySource capacity_source = 14;          // 0.3.4
}
enum CapacitySource { CAPACITY_SOURCE_UNSPECIFIED = 0; NODE_ALLOCATABLE = 1; SCOPE_QUOTA = 2; INSTANCE_COUNT_ONLY = 3; UNKNOWN = 4; }
enum IsolationLevel { ISOLATION_LEVEL_UNSPECIFIED = 0; SHARED = 1; DEDICATED_NODES = 2; DEDICATED_CLUSTER = 3; }

message CreateInstanceRequest {
  string instance_id = 1;            // 幂等键; Provider 以此命名资源
  string workspace_id = 2; string team_id = 3; string team_slug = 4; string owner_user_id = 5;
  string image = 6;
  ResourceSpec resources = 7;
  string volume_id = 8;              // 挂载到 persistent_dir
  string persistent_dir = 9;         // "/workspace"
  IsolationSpec isolation = 10;
  repeated ImagePullCredential pull_credentials = 11;
  SupervisorSpec supervisor = 12;
  map<string,string> labels = 13;    // 透传为 Provider 标签
  map<string,string> provider_hints = 14;  // "kubernetes.nodeSelector": json, ...
  map<string,string> plain_env = 15; // 非机密 env; 机密经 Supervisor 通道
  google.protobuf.Duration startup_deadline = 16;
  string shard_id = 17;              // 必须等于 Configure 的 shard_id；Provider 必须打在实例及其附属对象上（INV-RT-010）；Shard 的 providerHints 已由控制面并入 provider_hints
}
message ResourceSpec { string cpu_request = 1; string cpu_limit = 2; string memory_request = 3; string memory_limit = 4; string ephemeral_storage = 5; map<string,string> extended = 6; }
message IsolationSpec { IsolationLevel level = 1; string namespace_strategy = 2 [deprecated = true]; bool allow_privileged = 3; string egress_policy = 4; repeated string egress_allow_list = 5; }
message SupervisorSpec { string image = 1; string agent_endpoint = 2; int32 http_port = 4; int32 ssh_port = 5; bytes agent_ca_bundle = 6; /* 公开 CA 证书，可写入 Pod spec */ }  // 0.3.1 删除 instance_token_ref：Pod 中不预置任何凭据（NFR-SEC-010）
message VerifyInstancePeerRequest {
  oneof subject { string instance_id = 1; string snapshot_id = 4; /* 快照辅助实例 */ }
  bytes identity_proof = 3;     // Provider 特定、对核心不透明；K8s：投射 ServiceAccount token（0.3.2 删除 peer_address：不以网络位置作身份依据）
}
message VerifyInstancePeerResponse { bool verified = 1; string reason = 2; string instance_incarnation = 3; /* K8s: Pod UID */ }
message CreateInstanceResponse { string provider_instance_ref = 1; }

message StopInstanceRequest { string instance_id = 1; google.protobuf.Duration grace_period = 2; bool force = 3; string reason = 4; }
message InstanceStatus {
  string instance_id = 1; string provider_instance_ref = 2; InstancePhase phase = 3; string reason = 4; string message = 5;
  Endpoint endpoint = 6;              // Supervisor 可达地址
  google.protobuf.Timestamp started_at = 7; google.protobuf.Timestamp finished_at = 8; int32 exit_code = 9;
  map<string,string> labels = 10; bool managed = 11;  // managed=false → 孤儿或非本平台对象（过滤）
}
enum InstancePhase { INSTANCE_PHASE_UNSPECIFIED = 0; PENDING = 1; CREATING = 2; RUNNING = 3; STOPPING = 4; STOPPED = 5; FAILED = 6; UNKNOWN = 7; }
message Endpoint { string host = 1; int32 http_port = 2; int32 ssh_port = 3; }
message InstanceEvent { InstanceStatus status = 1; google.protobuf.Timestamp observed_at = 2; }

message CreateVolumeRequest { string volume_id = 1; string workspace_id = 2; string team_id = 3; string team_slug = 4; int64 size_bytes = 5; map<string,string> provider_hints = 6; string shard_id = 7; /* 0.3.4 */ }
message VolumeStatus { string volume_id = 1; string provider_volume_ref = 2; VolumePhase phase = 3; int64 size_bytes = 4; string message = 5; bool managed = 6;
  map<string,string> labels = 7;      // 至少含 volume_id / workspace_id / team_id / shard_id（来自 CreateVolumeRequest），供所有权判定与孤儿卷分类（FR-STO-008）
  bool attached = 8;                  // 是否被任何实例挂载（孤儿卷删除前复核）
}
enum VolumePhase { VOLUME_PHASE_UNSPECIFIED = 0; CREATING = 1; READY = 2; DELETING = 3; DELETED = 4; FAILED = 5; }

message ExecSnapshotRequest { string snapshot_id = 1; string volume_id = 2; string instance_id = 3; /* 可空: 若实例运行则由 Supervisor 执行 */ SnapshotTarget target = 4; string shard_id = 5; /* 0.3.4 */ }
message RestoreVolumeRequest { string volume_id = 1; SnapshotTarget source = 2; string shard_id = 3; /* 0.3.4 */ }
message SnapshotTarget { string store_ref = 1; string object_key = 2; string compression = 3; map<string,string> store_config = 4; /* 宿主解密后传入 */ }
message SnapshotProgress { int64 bytes_done = 1; int64 bytes_total = 2; bool completed = 3; string checksum = 4; string error = 5; }
```

**语义契约**：
- 所有以 `*_id` 作为幂等键的 Create 方法，重复调用必须返回成功（或 `ALREADY_EXISTS`）且不产生第二个资源。
- `Configure` 之后，Provider 的全部调用只作用于该 `provider_scope` 内、`shard-id` = 该 Shard 的对象（0.3.4，INV-RT-010）；`scoped_management=false` 的 Provider 收到非空作用域时返回 `INVALID_ARGUMENT/SCOPE_UNSUPPORTED`。
- `ListInstances` 必须返回本作用域内、带本平台管理标记且 `shard-id` = 本 Shard 的全部实例，用于对账（INV-RT-001）；其他 Shard 或作用域外的对象不可见。
- `ListVolumes` 必须返回本作用域内、本 Shard 的全部带管理标记的卷及其 `labels` 与 `attached`；Provider 必须把 `CreateVolumeRequest` 的 `volume_id`、`workspace_id`、`team_id`、`shard_id` 持久地记录为卷标签（所有权判定与孤儿卷分类依据，FR-STO-008）。
- `ListUnownedObjects` 返回本作用域内带平台标记、但缺少 `shard-id` 或其 `shard-id` 不在 `live_shard_ids` 中的对象；由 global 任务调用，只用于登记与告警，不得据此删除。
- 删除与变更（`DeleteInstance`、`DeleteVolume`、`StopInstance`）必须先读取对象并核对 cluster-id、shard-id 与实体 ID，删除带 `Preconditions{UID, ResourceVersion}`；不得使用集合删除或按 selector 删除（INV-RT-010）。
- `CreateInstance` 必须拒绝引用 team-id 不同的卷或非本实例拉取 Secret 的请求，并剥离 `labels` 中的 `idekube.io/` 保留前缀（INV-RT-011）。
- `AcquireLeadership`（若声明 `local_leader_election`）：任一时刻同一作用域至多一个 holder 收到 `ACQUIRED`；holder 失去租约时必须在 renewDeadline 内收到 `LOST`（INV-RT-009）。
- `WatchInstances` 断开后重新订阅必须先发送当前全量（list-then-watch 语义）。
- Provider 不得缓存并复用 `plain_env` 以外的任何机密；不得把任何凭据写入实例的 Pod spec、环境变量、ConfigMap、Secret 或卷，**唯一例外**是 `pull_credentials` 所需的镜像拉取 Secret（`ownerReferences` 指向实例，随实例回收）（NFR-SEC-010，INV-RT-007）。
- Provider 必须在每个实例（及快照辅助实例）内提供**实例身份证明**，并通过环境变量 `IDEKUBE_IDENTITY_PROOF_FILE` 告知其文件路径；证明须绑定实例的这一次运行、短期有效、不进入持久存储（至多存在于实例内的内存文件系统）、不能用于访问底层平台管理 API（INV-RT-008）。K8s：kubelet 投射的 ServiceAccount token（ADR-0016）；其他 Provider 提供等价机制。
- `VerifyInstancePeer` 必须以密码学方式校验 `identity_proof`（K8s：TokenReview，`spec.audiences` 为平台专用 audience），并把其中的实例身份与 Provider 在本作用域内记录的该 subject 当前运行（K8s：Pod 名称与 UID，且 Pod 的 cluster-id/shard-id/instance-id 标签与请求一致，0.3.4）比对；不得以网络位置作为身份依据；判定失败时 Agent 拒绝 `Register`。

## 2. 控制面 ↔ Agent：`idekube.runtime.agent.v1`

```protobuf
package idekube.runtime.agent.v1;

service RuntimeAgentService {
  rpc Register(RegisterRequest) returns (RegisterResponse);          // 一次性注册令牌 → 长期凭据
  rpc Connect(stream AgentMessage) returns (stream ControlMessage);   // 双向流, 需 agent 凭据
}

message RegisterRequest { string registration_token = 1; string agent_version = 2; string protocol_version = 3; Capabilities capabilities = 4; string agent_instance_id = 5; int64 local_term = 6; /* 0.3.4：只有本地 leader 注册 */ }
message RegisterResponse { string cluster_id = 1; string agent_credential = 2; string negotiated_protocol_version = 3; ClusterConfig config = 4 [deprecated = true]; string shard_id = 5; ShardConfig shard_config = 6; }   // 0.3.4：注册令牌与凭据按 Shard（subjectRef = shardId）
message ClusterConfig { SnapshotStoreRef snapshot_store = 3; google.protobuf.Duration heartbeat_interval = 4; repeated ShardTunnelConfig shards = 5; }  // deprecated（0.3.4，由 ShardConfig 取代）
message ShardTunnelConfig { string shard_id = 1; string gateway_mode = 2; /* direct | tunnel */ repeated string tunnel_endpoints = 3; /* tunnel 时该 Shard Gateway 的副本地址或 headless service */ }
message ShardConfig {   // 0.3.4（ADR-0018）：只含本 Shard
  string cluster_id = 1; string shard_id = 2; string provider_scope = 3;
  SnapshotStoreRef snapshot_store = 4; google.protobuf.Duration heartbeat_interval = 5;
  string gateway_mode = 6; repeated string tunnel_endpoints = 7;
  google.protobuf.Struct provider_config = 8; string provider_config_digest = 9;   // Cluster 级 Provider 配置及其摘要（ConfigDrift 判定）
  int64 epoch = 10;
}
message Hello {   // 流首消息
  string agent_instance_id = 1; string agent_version = 2; idekube.plugin.runtime.v1.Capabilities capabilities = 3;
  string shard_id = 4; int64 local_term = 5; int64 last_known_epoch = 6;
  string local_config_digest = 7; string provider_scope = 8; string cluster_fingerprint = 9;   // K8s: kube-system namespace UID
  bool standby_present = 10;
}

message ControlMessage {
  string id = 1;
  oneof body {
    Command command = 2;                 // CreateInstance / StopInstance / DeleteInstance / CreateVolume / DeleteVolume / ExecSnapshot / RestoreVolume / Resync / UpdateConfig
    SupervisorDownlink supervisor = 3;   // 转发给 Supervisor: InstanceSpec / ResolvedConfig / Notify / Shutdown
    Ping ping = 4;
  }
}
message Command { string idempotency_key = 1; string kind = 2; google.protobuf.Any payload = 3; google.protobuf.Timestamp deadline = 4; int64 epoch = 5; /* 0.3.4：低于 Agent 已知 epoch → 拒收 STALE_EPOCH；deadline 已过 → 丢弃 */ }

message AgentMessage {
  string id = 1;
  int64 epoch = 12;                      // 0.3.4：控制面丢弃低于当前 epoch 的消息
  oneof body {
    Hello hello = 2;                     // 流首消息（见上）
    Ack ack = 3;                         // command_id, accepted|rejected, error
    CommandResult result = 4;            // command_id, success, payload
    idekube.plugin.runtime.v1.InstanceEvent instance_event = 5;
    VolumeEvent volume_event = 6;
    SnapshotEvent snapshot_event = 7;
    Heartbeat heartbeat = 8;             // capacity, provider health, agent health
    ResyncResponse resync = 9;           // 全量 instances + volumes
    SupervisorUplink supervisor = 10;    // 来自 Supervisor: Register / ReportConfig / Status / Heartbeat(批量) / Log
    Pong pong = 11;
  }
}
```

错误/拒绝：`UNAUTHENTICATED`（凭据无效/已轮换）、`PERMISSION_DENIED/SHARD_MISMATCH`（凭据的 subjectRef 与 `Hello.shard_id` 或上报对象的 Shard 不符，INV-IAM-006）、`FAILED_PRECONDITION/INCOMPATIBLE_PROTOCOL`（含缺少 `shardScopedOwnership`/`epochFencing` 能力位）、`FAILED_PRECONDITION/LEASE_HELD_BY_OTHER_AGENT`、`FAILED_PRECONDITION/STALE_EPOCH`、`FAILED_PRECONDITION/CONFIG_DRIFT`、`RESOURCE_EXHAUSTED`（命令队列满）。Agent 侧对 Supervisor：`UNAVAILABLE/NOT_PRIMARY`（非 leader 或已失去 leadership）。

## 3. Supervisor ↔ Agent：`idekube.runtime.supervisor.v1`

```protobuf
package idekube.runtime.supervisor.v1;

service SupervisorService {   // Agent 实现; Supervisor 调用 (集群内地址, 实例 token)
  rpc Register(SupervisorRegisterRequest) returns (InstanceSpec);
  rpc ReportConfig(ReportConfigRequest) returns (ResolvedConfig);
  rpc Stream(stream SupervisorUplink) returns (stream SupervisorDownlink);   // Status/Heartbeat/Log ↑ ; Notify/Shutdown/ConfigUpdate ↓
}

message SupervisorRegisterRequest { string instance_id = 1; string supervisor_version = 3; bytes identity_proof = 4; }   // identity_proof：每次 Register/重连时重新读取 IDEKUBE_IDENTITY_PROOF_FILE（应对轮换），Agent 经 VerifyInstancePeer 校验（ADR-0016）
message InstanceSpec {
  string workspace_id = 1; string persistent_dir = 2;
  Source source = 3;                       // REPOSITORY{url, ref, ref_type} | SNAPSHOT | EMPTY
  GitCredential git_credential = 4;        // 短期 token (≤ 1h), 可刷新
  IDESpec ide = 5;                         // image/launch_command/readiness/port
  map<string,string> env = 6;              // 含 secret, 仅内存
  repeated SSHAuthorizedKey ssh_keys = 7;  // 可选: 直连 SSH 时
  google.protobuf.Duration heartbeat_interval = 8;
  string workspace_token = 9;              // 工作空间内 CLI 使用；由 Supervisor 注入其启动的进程环境，仅内存
  string instance_token = 10;              // Supervisor 校验 Gateway 转发请求所用；仅内存
}
message ReportConfigRequest { string raw_yaml = 1; string path = 2; }
message ResolvedConfig { repeated Task tasks = 1; repeated Port ports = 2; map<string,string> env = 3; IDESpec ide = 4; repeated string warnings = 5; }
message Task { string name = 1; string init = 2; string command = 3; string open_mode = 4; }
message Port { int32 port = 1; string name = 2; string visibility = 3; string on_open = 4; }

message SupervisorUplink {
  oneof body {
    Status status = 1;         // content_ready, ide_ready, tasks[{name, state, exit_code}], ports[{port, listening}]
    Heartbeat heartbeat = 2;   // last_activity_at, active_sessions{ide, ssh, tunnel}, load
    Log log = 3;               // stream(task|ide|supervisor), line, time
    PortOpened port_opened = 4;
  }
}
message SupervisorDownlink {
  oneof body {
    Notify notify = 1;          // level, title, message, actions[{id, label}]
    Shutdown shutdown = 2;      // grace_period, reason
    ConfigUpdate config = 3;    // 热更新 ports 可见性 / heartbeat 间隔
    RefreshCredential cred = 4; // 新 git token
  }
}
```

## 4. 控制面公共 API `idekube.runtime.v1`（Cluster 管理）

```protobuf
service ClusterService {   // 0.3.3：读 RPC（ListClusters 完整视图、GetCluster、ListShards）perm: cluster.read；其余 perm: cluster.manage（FR-TEN-020）
  rpc CreateCluster(CreateClusterRequest) returns (CreateClusterResponse);   // perm: cluster.manage; 请求含 default Shard 的 provider_scope（0.3.4）; 同时创建 default Shard; 返回该 Shard 的 Agent 注册令牌 + defaultShardId + Gateway 凭据(仅一次) + helm 命令
  rpc ListClusters(ListClustersRequest) returns (ListClustersResponse);      // perm: cluster.read 返回完整视图; 其他已认证用户只见 name/region/status 子集 (用于 selector UI)
  rpc GetCluster(GetClusterRequest) returns (Cluster);
  rpc UpdateCluster(UpdateClusterRequest) returns (Cluster);                 // labels, region, snapshotStoreId, boundTeamIds, providerConfig（0.3.4，变更经 UpdateConfig 下发到各 Shard）（gatewayMode 已移至 Shard）
  rpc CordonCluster(ClusterIdRequest) returns (Cluster);
  rpc UncordonCluster(ClusterIdRequest) returns (Cluster);
  rpc DrainCluster(DrainClusterRequest) returns (Cluster);                   // notice_period
  rpc DecommissionCluster(DecommissionClusterRequest) returns (Cluster);     // force
  rpc RotateAgentCredential(ClusterIdRequest) returns (RotateResponse) { option deprecated = true; }   // 0.3.4：改用 RotateShardAgentCredential
  rpc RegenerateRegistrationToken(ClusterIdRequest) returns (CreateClusterResponse) { option deprecated = true; } // 0.3.4：改用 RegenerateShardRegistrationToken
  // Shard（FR-NET-011, ADR-0011, SM-Shard）; perm: cluster.manage（ListShards: cluster.read）
  rpc CreateShard(CreateShardRequest) returns (CreateShardResponse);         // 请求含 provider_scope（0.3.4）; 返回 Shard + Gateway 凭据 + Agent 注册令牌 + helm 命令与前置清单(仅一次); 超上限 FAILED_PRECONDITION/SHARD_LIMIT_EXCEEDED; 域名冲突 ALREADY_EXISTS/SHARD_DOMAIN_TAKEN; 作用域冲突 ALREADY_EXISTS/SCOPE_TAKEN; Provider 不支持作用域 FAILED_PRECONDITION/SCOPE_UNSUPPORTED
  rpc ListShards(ListShardsRequest) returns (ListShardsResponse);            // filter: cluster_id
  rpc UpdateShard(UpdateShardRequest) returns (Shard);                       // gatewayMode, routingMode, workspaceDomain/pathHost, sshHost/sshPort, providerHints; 有绑定工作空间时禁止改域名 (SHARD_IN_USE)
  rpc CordonShard(ShardIdRequest) returns (Shard);
  rpc UncordonShard(ShardIdRequest) returns (Shard);
  rpc DecommissionShard(ShardIdRequest) returns (Shard);                     // 守卫: 无绑定工作空间 (SHARD_IN_USE)、作用域内孤儿已登记或清理 (SHARD_HAS_ORPHANS)、非最后一个 Shard (LAST_SHARD)
  rpc DrainShard(DrainShardRequest) returns (Shard);                         // 0.3.4：notice_period、pinned_notice_period（FR-RT-015）
  rpc ForceDecommissionShard(ForceDecommissionShardRequest) returns (Shard); // 0.3.4：confirm_data_loss 必须为 true；SMR-09；非最后一个 Shard (LAST_SHARD)
  rpc RotateShardGatewayCredential(ShardIdRequest) returns (RotateResponse);
  rpc RotateShardAgentCredential(ShardIdRequest) returns (RotateResponse);   // 0.3.4
  rpc RegenerateShardRegistrationToken(ShardIdRequest) returns (RegistrationTokenResponse); // 0.3.4
}
message Cluster {   // 0.3.4：status 为管理生命周期；health/capabilities 为派生
  string id = 1; string name = 2; string provider_type = 3; string region = 4; map<string,string> labels = 5;
  ClusterStatus status = 6; string snapshot_store_id = 7; repeated string bound_team_ids = 8;
  google.protobuf.Struct provider_config = 9;
  ClusterHealth health = 10; repeated Condition health_conditions = 11; /* 含 shard_id 与原因 */
  repeated string capabilities = 12; /* 各 Shard 交集 */
}
enum ClusterStatus { CLUSTER_STATUS_UNSPECIFIED = 0; CLUSTER_PENDING = 1; CLUSTER_ACTIVE = 2; CLUSTER_CORDONED = 3; CLUSTER_DRAINING = 4; CLUSTER_DECOMMISSIONED = 5; }
enum ClusterHealth { CLUSTER_HEALTH_UNSPECIFIED = 0; CLUSTER_READY = 1; CLUSTER_DEGRADED = 2; CLUSTER_UNREACHABLE = 3; }
message Shard {
  string id = 1; string cluster_id = 2; string name = 3; ShardStatus status = 4;
  string gateway_mode = 5; string routing_mode = 6; string workspace_domain = 7; string path_host = 8;
  string ssh_host = 9; int32 ssh_port = 10; map<string,string> provider_hints = 11;
  google.protobuf.Timestamp gateway_last_seen_at = 12; int32 bound_workspaces = 13;
  string provider_scope = 14;                                              // 0.3.4
  AgentConnectivity agent_connectivity = 15;                               // 0.3.4：派生
  string agent_version = 16; google.protobuf.Timestamp agent_last_seen_at = 17; bool standby_present = 18;
  repeated Condition conditions = 19;                                      // ConfigDrift / IncompatibleAgent / ProviderUnavailable / ScopeConflict
  CapacitySource capacity_source = 20;
}
enum ShardStatus { SHARD_STATUS_UNSPECIFIED = 0; SHARD_ACTIVE = 1; SHARD_CORDONED = 2; SHARD_DECOMMISSIONED = 3; SHARD_DRAINING = 4; /* 0.3.4 */ }
enum AgentConnectivity { AGENT_CONNECTIVITY_UNSPECIFIED = 0; AGENT_PENDING = 1; AGENT_CONNECTED = 2; AGENT_UNREACHABLE = 3; }
service RegistryCredentialService { rpc Set(...); rpc List(...); rpc Delete(...); }   // scope PLATFORM（perm: registry.platform.manage）/TEAM/USER
```

REST：`POST /api/v1/admin/clusters`、`GET /api/v1/admin/clusters/{id}`、`POST /api/v1/admin/clusters/{id}:cordon|:drain|:decommission`、`GET|POST /api/v1/admin/clusters/{id}/shards`、`PATCH /api/v1/admin/shards/{id}`、`POST /api/v1/admin/shards/{id}:cordon|:uncordon|:drain|:decommission|:force-decommission|:rotate-gateway-credential|:rotate-agent-credential|:regenerate-registration-token`、`PUT /api/v1/registry-credentials`。

## 5. 内部接口（Go，controller 内）

```go
type ProviderClient interface {   // workspace Reconciler 使用; 0.3.4：按 shardId 路由到该 Shard 租约持有者的 Agent 流（只有持有者副本可调用，否则 ErrNotLeaseHolder）; 每条命令带当前 epoch
    CreateInstance(ctx, shardID string, req CreateInstanceRequest) error     // 返回即表示 Agent 已 Ack
    StopInstance(ctx, shardID, instanceID string, grace time.Duration, force bool) error
    DeleteInstance(ctx, shardID, instanceID string) error
    CreateVolume(ctx, shardID string, req CreateVolumeRequest) error
    DeleteVolume(ctx, shardID, volumeID string) error
    ExecSnapshot(ctx, shardID string, req ExecSnapshotRequest) error
    RestoreVolume(ctx, shardID string, req RestoreVolumeRequest) error
    SendToSupervisor(ctx, shardID, instanceID string, msg SupervisorDownlink) error
    RequestResync(ctx, shardID string) error
}
type ClusterRegistry interface {
    List(ctx, filter ClusterFilter) ([]Cluster, error)       // Cluster.Health 为派生值
    Capacity(ctx, shardID string) (ShardCapacity, error)     // 0.3.4：按 Shard，含 source
    Subscribe(handler func(ShardStatusEvent))                // 0.3.4：Shard 生命周期、Agent 连通性与 condition 变化
    Shards(ctx, clusterID string) ([]Shard, error)          // Scheduler 选择 Shard
    Shard(ctx, shardID string) (Shard, error)               // gateway 子系统: GetShardConfig
    TouchGateway(ctx, shardID string, at time.Time) error   // gateway 连接心跳 → gatewayLastSeenAt（节流）
}
```

## 6. 领域事件

`runtime.cluster.registered`, `runtime.cluster.status.changed{clusterId, from, to}`（管理生命周期）, `runtime.cluster.health.changed{clusterId, from, to, conditions}`（派生，0.3.4）, `runtime.shard.capacity.updated{shardId, source}`, `runtime.instance.observed{clusterId, shardId, instanceId, phase, reason, endpoint}`, `runtime.volume.observed{clusterId, shardId, ...}`, `runtime.snapshot.progress`, `runtime.orphan.detected{clusterId, shardId?, kind: instance|volume, ownership: orphan|conflict|unlabeled|unowned, ref, labels}`（kind=volume 由 storage 消费，FR-STO-008）, `runtime.orphan.deleted`（仅实例）, `runtime.shard.created`, `runtime.shard.status.changed{shardId, clusterId, from, to}`, `runtime.shard.agent.changed{shardId, clusterId, connectivity, epoch, standbyPresent}`（0.3.4）, `runtime.shard.updated{shardId, changedKeys}`.

错误码（ClusterService，0.3.0 新增）：`SHARD_LIMIT_EXCEEDED`, `SHARD_DOMAIN_TAKEN`, `SHARD_IN_USE`, `LAST_SHARD`, `SHARD_NOT_ACTIVE`；0.3.4 新增：`SCOPE_TAKEN`, `SCOPE_UNSUPPORTED`, `SHARD_HAS_ORPHANS`, `DATA_LOSS_NOT_CONFIRMED`.
