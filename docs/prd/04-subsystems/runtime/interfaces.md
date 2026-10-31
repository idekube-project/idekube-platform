# 子系统接口：运行时提供者（runtime）

| 项目 | 值 |
|---|---|
| 标题 | runtime 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [spec.md](spec.md), [ADR-0001](../../03-architecture/adr/ADR-0001-runtime-provider-abstraction-and-agent-model.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [ADR-0011](../../03-architecture/adr/ADR-0011-gateway-shards.md), [ADR-0016](../../03-architecture/adr/ADR-0016-instance-identity-bootstrap.md)（superseded）, [ADR-0023](../../03-architecture/adr/ADR-0023-idekube-container-image-contract.md), [ADR-0024](../../03-architecture/adr/ADR-0024-supervisor-sidecar-and-workspace-secrets.md), [ADR-0027](../../03-architecture/adr/ADR-0027-resource-gc-deletion-evidence.md), [ADR-0018](../../03-architecture/adr/ADR-0018-shard-unified-partition.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-100）：`RuntimeAgentService.Connect` 的流式写模式 `PER_MESSAGE` 按 ADR-0039（accepted，选项名照用），proto 注释由 proposed 改为 accepted。
> 0.7.2 变更（所有者 2026-10-31 裁决）：OQ-087 decided——0.7.1 补齐的 `RuntimeProvider` 协议帧、`extension_point`（`default_timeout` 10 s）、`ExecSnapshot`/`RestoreVolume` 的 `default_deadline` 30 min、`Exec` 1 h 与 `TailLogs` 的 `keepalive_interval` 15 s 按原定义接受；OQ-089 decided——`InstancePhase` 移入 `InstanceStatus.Phase`、`VolumePhase` 移入 `VolumeStatus.Phase`（取值名不变；Go 块中的同名 Go 类型不受影响）；proposed（OQ-100，ADR-0039）：`RuntimeAgentService.Connect` 的流式写模式 `PER_MESSAGE`。
> 0.7.1 变更（MS-00 收尾，变更请求 C1、A7）：§1 方法选项更正为 `idekube.plugin.core.v1` 包内的全名（`(idekube.plugin.core.v1.long_lived_stream)` 等，定义见 `proto/idekube/plugin/core/v1/options.proto`）；补齐 `RuntimeProvider` 的协议帧（`DeleteInstanceRequest`、`DescribeInstanceRequest`、`ListInstancesRequest/Response`、`WatchInstancesRequest`、`DeleteVolumeRequest`、`DescribeVolumeRequest`、`ListVolumesRequest/Response`、`ResizeVolumeRequest`）、代码生成器要求的服务选项 `extension_point` 与有界流的 `default_deadline`（proposed，OQ-087）；§3 `SupervisorService.TailLogs` 补 `keepalive_interval`（proposed，OQ-087）；service 级授权写作 `(idekube.service_authz).principal`（所有者 2026-10-31 批准）；同一包内枚举取值重名（`UNKNOWN`、`CREATING`、`FAILED`）见 OQ-089。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：`ShardConfig`/`Hello` 增加 `distrusted_ca_fingerprints = 14`（ADR-0035 补充 0.6.5，REL-103）。
> 0.6.3 变更（所有者 2026-10-17 裁决与 0.6.2 复审，ADR-0035）：`WorkloadKind.GATEWAY`；`WorkspaceSecrets.access_token` 删除（Provider 生成）；`SupervisorService` 删除 `idk-epoch`/`STALE_EPOCH`，改为单一 Agent 会话（`SESSION_SUPERSEDED`），新增 `ApplyRevocations`；`WatchStatusRequest.epoch` 删除；`WorkloadIdentityService` 由 `issuer` 容器实现；`ClusterService` 删除 `RotateShardGatewayCredential` 与 Gateway 凭据的返回，新增 `ResetShardWorkloadCA`；`Shard.acknowledge_no_browser_isolation` 删除（OQ-073）。
> 0.6.1 变更（所有者裁决 10，ADR-0031）：删除 `RuntimeAgentService.IssueTunnelToken`、`ShardConfig.gateway_mode`/`tunnel_endpoints`、`TunnelEndpoints`、`Shard.gateway_mode`/`tunnel_host`、`Capabilities.tunnel`（字段号保留）；`UpdateShardEntry` 的入口字段只剩 `routingMode`、`workspaceDomain`、`pathHost`。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 1/7，ADR-0028/0029/0030）：Provider 新增 `VerifyWorkloadAttestation`（工作负载证据的离线校验，ARCH-081）；`CreateInstanceRequest` 删除 `instance_identity_proof`（字段号 18 保留），`WorkspaceSecrets` 删除 `workspace_token`（字段号 4 保留）并增加 `ssh_host_key`；语义契约中"不得写入 Secret"与"必须写入 Secret"的矛盾更正（ARCH-091 C5）；`MainContainerSpec.reserved_ports` 改为保留端口集合的说明；新增 `WorkloadIdentityService`（Agent 实现，principal `WORKLOAD`）；`SupervisorService`/`SnapshotHelperService` 的 principal 改为 `SHARD_AGENT`（mTLS 客户端证书），全部调用携带 `idk-epoch`（ARCH-087、ARCH-094）；`Restore` 只属于 `SnapshotHelperService`、`ControlMessage` 注释与错误列表更正；`Hello` 增加 `workload_ca_bundle`，`ShardConfig.tunnel_endpoints` 改为结构化的副本发现（ADR-0026 补充 0.6.0 §2）；`ClusterRegistry` 增加 `ReconciledGeneration`；0.5.0 变更说明中"删除 `ControlMessage.supervisor`/`AgentMessage.supervisor`（字段号保留）"的写法更正为"同名同字段号承载新类型 `SupervisorCommand`/`SupervisorReport`（首个发布之前允许复用，ADR-0008 补充 0.3.6）"（ARCH-087）。
> 0.5.0 变更（所有者 issue #1/#2/#4/#6，ADR-0023/0024/0026/0027）：Provider 删除 `VerifyInstancePeer`（Agent 以证书固定确认 Supervisor，ADR-0024 决策 3）；`CreateInstanceRequest` 增加 `instance_identity_proof`、`workspace_secrets`、`main_container`（镜像契约所需的环境变量与安全档位），`SupervisorSpec` 删除 `agent_endpoint`/`agent_ca_bundle`；新增 `UpdateInstanceSecrets`（git 凭据续期）；`Capabilities` 增加 `security_profiles`；`ListInstances`/`ListVolumes` 响应增加 `complete` 与 `list_started_at`（ADR-0027 决策 3）；Agent 协议增加 `IssueTunnelToken`，删除 `ControlMessage.supervisor`/`AgentMessage.supervisor` 的 Supervisor 上下行转发（字段号保留）；Supervisor 协议改为 Agent 调用、Supervisor 实现（§3 重写）；`Shard` 删除 `ssh_host`/`ssh_port`、增加 `tunnel_host` 与 `acknowledge_no_browser_isolation`。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：`ClusterService` 每个 RPC 在定义行声明权限，service 注释不再承载权限（ARCH-076）；服务身份的服务在 service 级声明 `(idekube.authz).principal`——`RuntimeAgentService` 拆为 `AgentRegistrationService`（`AGENT_REGISTRATION`）与 `RuntimeAgentService`（`AGENT`），`SupervisorService` 为 `INSTANCE`（用户裁决 5）；`ClusterRegistry.LockShardStatus`（ARCH-080）；强制退役写明"不是计划内退役手段"（用户裁决 2）；补齐 Agent/Supervisor 协议帧与 Provider 消息（`Ack`、`CommandResult`、`Ping`/`Pong`、`Status`、`Log`、`PortOpened`、`Notify`、`Shutdown`、`ConfigUpdate`、`RefreshCredential`、`Source`、`GitCredential`、`IDESpec`、`SSHAuthorizedKey`、`ImagePullCredential`、`ExecInput`/`ExecOutput`、`Capacity`、`Health`、`Condition`），跨包引用写全限定名（ARCH-077）；`InstanceSpec.source` 增加 `NONE`（内容已初始化，REL-073）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：`DrainCluster`/`DrainShard` 只写 `DRAINING`（删除通知期参数与 `Shard` 的 `drain_*` 字段，字段号保留）；每个 RPC 一个权限——拆出 `UpdateClusterProviderConfig`、`UpdateShardEntry`、`ListClusterSummaries`，`RegistryCredentialService` 按作用域拆分（ARCH-068）；`ClusterRegistry.LockForBinding` 与加锁顺序（ARCH-064）；补齐 `RuntimeEventSink` 的参数类型、`ShardCapacity`、`ClusterFilter`，以及 proto 中引用而未定义的 `SnapshotStoreRef`、`VolumeEvent`、`SnapshotEvent`、`Heartbeat`、`ResyncResponse`、`OrphanDetected`（ARCH-066）。
> 0.3.8 变更：删除回调接口 `ShardDrainHandler`，排空 RPC 只写 Shard/Cluster（ARCH-053）；`UpdateCluster` 不再经 `IsolationCommitments` 校验、删除错误码 `ISOLATION_COMMITMENT_VIOLATION`（用户裁决删除 `dedicated-cluster`）；`CreateCluster`/`CreateShard`/`UpdateShard` 校验入口不与控制台主机重叠（`SHARD_HOST_CONFLICTS_CONSOLE`，REL-049）与 `providerHints` 键白名单（REL-055 (b)）；`RegistryCredentialService` 各作用域的权限（REL-055 (a)）；`Capabilities.volume_attachment_observable`（REL-057）；`StopInstanceRequest.force` 与 `ProviderClient.StopInstance` 的 `force` 参数删除（ARCH-059 (7)）。
> 0.3.7 变更：长期流的保活（`WatchInstances` 返回 `WatchInstancesResponse`，`LeadershipEvent` 增加 `HELD`，方法选项 `keepalive_interval`，ADR-0015 补充 0.3.7，ARCH-046）；删除隔离级别枚举与 `Capabilities.isolation_levels`、`IsolationSpec.level`，增加 `provider_extension_keys`（PR-032/REL-043）；`UpdateShard` 的入口字段与 `gateway_mode` 改需 `cluster.trust.manage` 且有绑定工作空间时不可修改（REL-038）；`Shard.forced_decommission_reason`；`last_known_epoch` 上界与 `EPOCH_OUT_OF_RANGE`（REL-047）；凭据代在回执后提升（REL-041）；`UpdateCluster` 的 `boundTeamIds` 重新校验（REL-043）；回调接口 `ShardDrainHandler`，`ShardLossHandler` 只写期望状态（ADR-0018/0020 补充 0.3.7，ARCH-043/045）；删除 `StopWorkspaceRequest.force` 的对应语义残留（REL-046）。
> 0.3.4 变更（ADR-0018）：Provider 新增 `Configure`（Shard 作用域与 epoch）、`ListUnownedObjects` 与能力位 `scoped_management`/`local_leader_election`/`capacity_source`；卷与快照请求携带 `shard_id`；Agent 协议按 Shard 注册，`Hello`/`Command`/`AgentMessage` 携带 epoch，`ClusterConfig` 由 `ShardConfig` 取代；ClusterService 增加 Shard 作用域、排空、强制退役与按 Shard 的凭据/令牌操作；`ProviderClient` 与 `ClusterRegistry` 改以 shardId 路由。
> 0.3.6 变更：按 ADR-0008 补充 0.3.6（首个发布之前直接删除被取代的契约）删除全部 `deprecated` 项（`ClusterConfig`、`ShardTunnelConfig`、`RegisterResponse.config`、`RotateAgentCredential`、`RegenerateRegistrationToken`、`Capabilities.namespace_strategies`、`IsolationSpec.namespace_strategy`）与无用字段 `team_slug`（ARCH-039、ARCH-040）；`ListUnownedObjects` 去掉 `live_shard_ids`，由各 Shard 的 Resync 调用（ARCH-025）；`provider_hints` 改名 `provider_extensions`（PR-026）；`Hello` 删除 `local_config_digest`、增加 `credential_generation`，`ShardConfig` 以 `provider_config_version` 取代摘要（ARCH-022）；`AcquireLeadership`/`WatchInstances` 声明为长期流（ADR-0015 补充）；Supervisor 版本兼容窗口；新增 `ForceDecommissionCluster`、`RotateCredential` 命令与权限注解 `cluster.trust.manage`（ADR-0017 补充）；controller 内的回调接口 `RuntimeEventSink`、`ShardLossHandler`（ADR-0020）。快照辅助实例的注册主体与快照任务消息待 OQ-055 第 1 项。

## 1. 插件接口 `idekube.plugin.runtime.v1`（RuntimeProvider，Agent 内调用）

```protobuf
syntax = "proto3";
package idekube.plugin.runtime.v1;

service RuntimeProvider {
  // 0.7.1（OQ-087，所有者 2026-10-31 批准）：代码生成器要求每个扩展点服务声明 extension_point（plugin-framework interfaces §1）；default_timeout 10 s [Assumption，A-012：须小于 Agent 的 renewDeadline 余量（runtime spec §5.5），验证方法为 runtime spec §12 一致性测试与 MS-01 的 dogfood]
  option (idekube.plugin.core.v1.extension_point) = { name: "runtime.provider.v1" cardinality: ONE default_timeout { seconds: 10 } interface_versions: ["1.0"] };
  rpc Configure(ConfigureRequest) returns (google.protobuf.Empty);           // 0.3.4：Agent 启动/epoch 变化/配置变更时调用；之后全部调用只作用于该作用域与 Shard
  rpc GetCapabilities(google.protobuf.Empty) returns (Capabilities) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc GetHealth(google.protobuf.Empty) returns (Health) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc GetCapacity(google.protobuf.Empty) returns (Capacity) { option (idekube.plugin.core.v1.idempotent_read) = true; }

  // 实例
  rpc CreateInstance(CreateInstanceRequest) returns (CreateInstanceResponse);   // 异步: 返回后通过 WatchInstances 推进
  rpc StopInstance(StopInstanceRequest) returns (google.protobuf.Empty);        // 优雅; grace 期满后删除实例对象（不使用 gracePeriodSeconds=0），对象确认消失才算停止
  rpc DeleteInstance(DeleteInstanceRequest) returns (google.protobuf.Empty);    // 幂等; 不存在视为成功
  rpc DescribeInstance(DescribeInstanceRequest) returns (InstanceStatus) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc ListInstances(ListInstancesRequest) returns (ListInstancesResponse);      // 本作用域内、本 Shard 的全量 (含孤儿), 分页
  rpc ListUnownedObjects(ListUnownedObjectsRequest) returns (ListUnownedObjectsResponse); // 0.3.6：本作用域内带平台标记、cluster-id 匹配但 shard-id 缺失或不等于本 Shard 的对象；由该 Shard 的 Resync 调用，控制面分类（只登记，INV-RT-010）
  rpc WatchInstances(WatchInstancesRequest) returns (stream WatchInstancesResponse) { option (idekube.plugin.core.v1.long_lived_stream) = true; option (idekube.plugin.core.v1.keepalive_interval) = { seconds: 10 }; }  // 0.3.6：长期流，空闲超时、不计入熔断；0.3.7：无事件时按 keepalive_interval 发送 Keepalive（ADR-0015 补充 0.3.7）
  rpc UpdateInstanceSecrets(UpdateInstanceSecretsRequest) returns (google.protobuf.Empty); // 0.5.0：更新实例作用域 Secret 中的指定键（如 git-credentials 续期），ADR-0024 决策 5
  rpc VerifyWorkloadAttestation(VerifyWorkloadAttestationRequest) returns (WorkloadIdentity); // 0.6.0（ADR-0028 决策 4）：离线校验 sidecar/快照辅助实例提交的工作负载证据，返回实例或辅助实例标识；不得调用平台控制面；K8s：投射 ServiceAccount token 经 JWKS 离线验签 + Pod UID/标签核对，不调用 TokenReview

  // 卷
  rpc CreateVolume(CreateVolumeRequest) returns (VolumeStatus);
  rpc DeleteVolume(DeleteVolumeRequest) returns (google.protobuf.Empty);
  rpc DescribeVolume(DescribeVolumeRequest) returns (VolumeStatus) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc ListVolumes(ListVolumesRequest) returns (ListVolumesResponse);
  rpc ResizeVolume(ResizeVolumeRequest) returns (VolumeStatus);                 // 可选 (capability volumeResize)

  // 快照数据面 (可选 capability snapshot)
  // 0.7.1（OQ-087，所有者 2026-10-31 批准）：有界流的整体截止时间默认等于 storage.snapshot.timeout 的默认值 30 min；可按插件方法在配置中覆盖（plugin-framework spec §7，OQ-091）
  rpc ExecSnapshot(ExecSnapshotRequest) returns (stream SnapshotProgress) { option (idekube.plugin.core.v1.default_deadline) = { seconds: 1800 }; }      // 从卷读取 → 上传 SnapshotStore
  rpc RestoreVolume(RestoreVolumeRequest) returns (stream SnapshotProgress) { option (idekube.plugin.core.v1.default_deadline) = { seconds: 1800 }; }    // 从 SnapshotStore → 写入卷

  // 可选: 直接执行 (调试/运维, capability exec)
  rpc Exec(stream ExecInput) returns (stream ExecOutput) { option (idekube.plugin.core.v1.default_deadline) = { seconds: 3600 }; }   // 0.7.1（OQ-087，所有者 2026-10-31 批准）：交互会话的整体上限 1 h [Assumption，A-012]

  // 可选: Shard 内本地选主 (capability local_leader_election, ADR-0018 §4)
  rpc AcquireLeadership(AcquireLeadershipRequest) returns (stream LeadershipEvent) { option (idekube.plugin.core.v1.long_lived_stream) = true; option (idekube.plugin.core.v1.keepalive_interval) = { seconds: 3 }; } // 持续流: ACQUIRED{term} / HELD{term}（0.3.7：持有期间按 keepalive_interval 发送）/ LOST；term = Lease 的 leaseTransitions；流的任何错误、断开或空闲超时一律视为 LOST（失效安全）；LOST 后 Agent 必须停止变更调用
}

message Capacity { CapacitySource source = 1; double allocatable_cpu = 2; double allocated_cpu = 3; int64 allocatable_memory_bytes = 4; int64 allocated_memory_bytes = 5; int32 running_instances = 6; int32 max_instances = 7; }   // 0.4.0（ARCH-077）：补定义
message Health { bool healthy = 1; string message = 2; repeated string degraded_reasons = 3; }
message ImagePullCredential { string registry = 1; string username = 2; string password = 3; /* 宿主解密后传入；只用于实例拉取 Secret（INV-RT-007） */ }
message ExecInput { oneof body { ExecStart start = 1; bytes stdin = 2; } }
message ExecStart { string instance_id = 1; repeated string command = 2; bool tty = 3; }
message ExecOutput { oneof body { bytes stdout = 1; bytes stderr = 2; int32 exit_code = 3; } }
message ConfigureRequest {
  string cluster_id = 1; string shard_id = 2;
  string provider_scope = 3;              // 不透明; K8s: namespace 名
  int64 epoch = 4;                        // 当前 fencing epoch（Provider 打在所创建对象的注解上，便于取证）
  google.protobuf.Struct provider_config = 5;  // Cluster 级 Provider 配置（宿主解密后传入）
}
message ListUnownedObjectsRequest { string page_token = 2; int32 page_size = 3; }   // 0.3.6 删除 live_shard_ids（字段号 1 保留不复用）
message UnownedObject { string kind = 1; /* instance|volume|other */ string provider_ref = 2; map<string,string> labels = 3; string observed_shard_id = 4; /* 对象上的 shard-id；空 = 缺失；控制面据此分类 UNLABELED/CONFLICT/UNOWNED */ }
message ListUnownedObjectsResponse { repeated UnownedObject objects = 1; string next_page_token = 2; }
message AcquireLeadershipRequest { string holder_identity = 1; /* = agent_instance_id */ }
message LeadershipEvent { enum Kind { KIND_UNSPECIFIED = 0; ACQUIRED = 1; LOST = 2; HELD = 3; /* 0.3.7：保活 */ } Kind kind = 1; int64 term = 2; }
message WatchInstancesRequest {}   // 0.7.1（OQ-087，所有者 2026-10-31 批准）：无字段——每次订阅先发当前全量（list-then-watch），没有续传位置；"已消失"的判定只用 ListInstances 的完整列表（ADR-0027 决策 3）
message WatchInstancesResponse { oneof body { InstanceEvent event = 1; Keepalive keepalive = 2; } }   // 0.3.7（ARCH-046）
message Keepalive { google.protobuf.Timestamp at = 1; }

message Capabilities {
  string provider_type = 1;                     // "kubernetes" | "docker" | ...
  repeated string interface_versions = 2;       // ["1.0"]
  reserved 3;                                   // 0.3.7 删除 isolation_levels：Provider 不声明隔离级别（PR-032）
  bool network_isolation = 4;                   // 能保证不同 team 实例互不可达
  bool snapshot = 5; bool volume_resize = 6; bool gpu = 7; bool exec = 8; reserved 9; /* 0.6.1 删除 tunnel（tunnel 模式删除，ADR-0031） */
  reserved 10;                                  // 0.3.6 删除 namespace_strategies（ADR-0008 补充）
  int32 max_instances = 11;
  bool scoped_management = 12;                  // 0.3.4：支持 Provider 作用域（false → 每 Cluster 仅 1 个 Shard）
  bool local_leader_election = 13;              // 0.3.4：支持 Shard 内本地选主（false → 不可开启备用）
  CapacitySource capacity_source = 14;          // 0.3.4
  repeated string provider_extension_keys = 15; // 0.3.7：WorkspaceClass providerExtensions 与（0.3.8）Shard providerHints 允许的键（如 "kubernetes.nodeSelector"）；其余键在写入时被拒
  bool volume_attachment_observable = 16;       // 0.3.8（REL-057）：能否以一致性读观察卷是否仍挂载；false 时复用卷启动的守卫只能确认旧实例消失（残余 R2）
  repeated string security_profiles = 17;       // 0.5.0：可运行的工作空间主容器安全档位（K8s：["BASELINE"]，ADR-0023）
}
enum CapacitySource { CAPACITY_SOURCE_UNSPECIFIED = 0; NODE_ALLOCATABLE = 1; SCOPE_QUOTA = 2; INSTANCE_COUNT_ONLY = 3; UNKNOWN = 4; }

message CreateInstanceRequest {
  string instance_id = 1;            // 幂等键; Provider 以此命名资源
  string workspace_id = 2; string team_id = 3; reserved 4; /* 0.3.6 删除 team_slug */ string owner_user_id = 5;
  string image = 6;
  ResourceSpec resources = 7;
  string volume_id = 8;              // 挂载到 persistent_dir
  string persistent_dir = 9;         // "/workspace"
  IsolationSpec isolation = 10;
  repeated ImagePullCredential pull_credentials = 11;
  SupervisorSpec supervisor = 12;
  map<string,string> labels = 13;    // 透传为 Provider 标签
  map<string,string> provider_extensions = 14;  // 0.3.6 由 provider_hints 改名：class 的 providerExtensions 与 Shard 的放置提示 providerHints 合并后的 Provider 特定参数（"kubernetes.nodeSelector": json, ...）
  map<string,string> plain_env = 15; // 非机密 env；机密只经 workspace_secrets（0.6.0 更正注释，ARCH-091 C5）
  google.protobuf.Duration startup_deadline = 16;
  string shard_id = 17;              // 必须等于 Configure 的 shard_id；Provider 必须打在实例及其附属对象上（INV-RT-010）
  reserved 18; /* 0.6.0 删除 instance_identity_proof：sidecar 以工作负载证据向 Agent 取得证书（ADR-0028） */
  WorkspaceSecrets workspace_secrets = 19;       // 0.5.0：宿主解密后传入；Provider 写入只提供给主容器（git-credentials、access-token 与 ssh-host-key 另投射给 sidecar）的凭据对象（K8s：Secret idk-ws-<instanceId>，先建 Pod 再建 Secret，创建时即带所有者引用）；0.6.3：access-token（容器访问令牌）由 Provider 在创建凭据对象时随机生成（32 字节），不来自本请求（ADR-0035 决策 3）；命令日志只存本字段的脱敏副本（INV-OBS-007）
  MainContainerSpec main_container = 20;         // 0.5.0：镜像契约所需的平台一侧参数（ADR-0023）
}
// 0.6.0 删除 InstanceIdentityProof（ADR-0028）
message WorkspaceSecrets { map<string,string> secret_env = 1; string git_credentials = 2; reserved 3; /* 0.6.3 删除 access_token：由 Provider 生成（ADR-0035 决策 3） */ reserved 4; /* 0.6.0 删除 workspace_token（ADR-0028 决策 7） */ repeated string process_env_keys = 5; /* 需要以 secretKeyRef 进入主容器进程环境的 secret_env 键 */ bytes ssh_host_key = 6; /* 0.6.0：该工作空间的 SSH host key 私钥（OpenSSH 格式），只投射给 sidecar，ADR-0026 补充 0.6.0 §6 */ }
message VerifyWorkloadAttestationRequest { string kind = 1; /* K8S_PROJECTED_SA_TOKEN | <Provider 定义> */ bytes evidence = 2; }
message WorkloadIdentity { WorkloadKind kind = 1; string id = 2; /* instanceId 或 snapshotId */ string provider_ref = 3; /* K8s：Pod UID */ }
enum WorkloadKind { WORKLOAD_KIND_UNSPECIFIED = 0; INSTANCE = 1; SNAPSHOT_HELPER = 2; GATEWAY = 3; /* 0.6.3（ADR-0035 决策 2）：本 Shard 的 Gateway 副本，id = Pod 名；K8s：ServiceAccount idk-gateway + 本 Shard 标签 + idekube.io/component=gateway */ }
message MainContainerSpec {
  int32 user_uid = 1; string shell = 2; string authorized_keys_b64 = 3; /* 公开信息 */
  string persistent_dir = 4; string working_dir = 5;
  string security_profile = 6;        // BASELINE
  int64 shm_size_bytes = 7;           // 0 = 不挂载 /dev/shm 的 emptyDir
  repeated int32 reserved_ports = 8;  // 0.6.0：模板 services[] 的端口；Supervisor 另并入 runtime.reservedPorts 与运行时 /health 的端口（INV-WS-016，ADR-0029 决策 3）
}
message UpdateInstanceSecretsRequest { string instance_id = 1; map<string,string> entries = 2; /* 只允许 git-credentials */ }
message SupervisorResources { string cpu_request = 1; string memory_request = 2; string cpu_limit = 3; string memory_limit = 4; }   // 0.6.0：sidecar 的资源（计入 Pod，不计入 WorkspaceClass）
message ResourceSpec { string cpu_request = 1; string cpu_limit = 2; string memory_request = 3; string memory_limit = 4; string ephemeral_storage = 5; map<string,string> extended = 6; }
message IsolationSpec { reserved 1; /* 0.3.7 删除 level：隔离级别由控制面调度执行（PR-032） */ reserved 2; /* 0.3.6 删除 namespace_strategy */ bool allow_privileged = 3; string egress_policy = 4; repeated string egress_allow_list = 5; }
message SupervisorSpec { string image = 1; /* 0.3.6：空 = Agent 用自身发布版本对应的镜像；非空为 provider_config.supervisorImage 覆盖 */ reserved 2, 5, 6; /* 0.5.0 删除 agent_endpoint、ssh_port（Supervisor 不再提供 SSH）与 agent_ca_bundle（Agent 主动连接 Supervisor，ADR-0024） */ int32 http_port = 4; /* = 22999（Agent 管理接口，mTLS） */ int32 files_port = 7; /* 0.6.0 起为工作空间入口端口 = 22998（ADR-0029；带外文件管理经同一入口）；字段名沿用 */ SupervisorResources resources = 8; /* 0.6.0 */ string workload_identity_endpoint = 9; /* 0.6.0：sidecar 申请证书的 Agent 地址（K8s：idk-agent.<ns>.svc:22990） */ }
// 0.5.0 删除 VerifyInstancePeerRequest/Response（ADR-0024 决策 3）
message CreateInstanceResponse { string provider_instance_ref = 1; }

// 0.7.1（OQ-087，所有者 2026-10-31 批准）：实例的删除、查询与列表。实例按 instance_id 在本作用域、本 Shard 的带管理标记的对象中查找（INV-RT-010）
message DeleteInstanceRequest { string instance_id = 1; }        // 幂等：不存在视为成功；先读后删并核对 cluster-id、shard-id 与实体 ID（语义契约）
message DescribeInstanceRequest { string instance_id = 1; }      // 不存在 → NOT_FOUND
message ListInstancesRequest { string page_token = 1; int32 page_size = 2; /* 0 = Provider 默认 */ }
message ListInstancesResponse { repeated InstanceStatus instances = 1; ListPageMeta page = 2; }   // 最后一页 page.complete = true（ADR-0027）
message StopInstanceRequest { string instance_id = 1; google.protobuf.Duration grace_period = 2; reserved 3; /* 0.3.8 删除 force（ARCH-059 (7)）：StopInstance 一律在优雅期满后删除实例对象并等待其确认消失，不得使用 gracePeriodSeconds=0 一类绕过节点确认的强制删除（REL-025） */ string reason = 4; }
message InstanceStatus {
  // 0.7.2（OQ-089，所有者 2026-10-31 批准）：由顶层 InstancePhase 移入本消息（取值 UNKNOWN 与 CapacitySource、CREATING/FAILED 与卷阶段在同一包内重名），取值名不变
  enum Phase { INSTANCE_PHASE_UNSPECIFIED = 0; PENDING = 1; CREATING = 2; RUNNING = 3; STOPPING = 4; STOPPED = 5; FAILED = 6; UNKNOWN = 7; }
  string instance_id = 1; string provider_instance_ref = 2; Phase phase = 3; string reason = 4; string message = 5;
  Endpoint endpoint = 6;              // Supervisor 可达地址
  google.protobuf.Timestamp started_at = 7; google.protobuf.Timestamp finished_at = 8; int32 exit_code = 9;
  map<string,string> labels = 10; bool managed = 11;  // managed=false → 孤儿或非本平台对象（过滤）
}
message Endpoint { string host = 1; int32 http_port = 2; int32 ssh_port = 3; }   // 0.5.0：http_port = 主容器 80（IDE 入口），ssh_port = 主容器 2222（SSH over WebSocket）；Supervisor 端口见 SupervisorSpec
message InstanceEvent { InstanceStatus status = 1; google.protobuf.Timestamp observed_at = 2; }
// 0.5.0（ADR-0027 决策 3）：ListInstancesResponse / ListVolumesResponse 在最后一页携带 complete=true 与 list_started_at（本次列表开始的时间）；只有 complete 的列表可用于"无记录""已消失"的判定
message ListPageMeta { bool complete = 1; google.protobuf.Timestamp list_started_at = 2; string next_page_token = 3; }

message CreateVolumeRequest { string volume_id = 1; string workspace_id = 2; string team_id = 3; reserved 4; /* 0.3.6 删除 team_slug */ int64 size_bytes = 5; map<string,string> provider_extensions = 6; /* 0.3.6 改名 */ string shard_id = 7; }
message VolumeStatus {
  enum Phase { VOLUME_PHASE_UNSPECIFIED = 0; CREATING = 1; READY = 2; DELETING = 3; DELETED = 4; FAILED = 5; }   // 0.7.2（OQ-089）：由顶层 VolumePhase 移入，取值名不变
  string volume_id = 1; string provider_volume_ref = 2; Phase phase = 3; int64 size_bytes = 4; string message = 5; bool managed = 6;
  map<string,string> labels = 7;      // 至少含 volume_id / workspace_id / team_id / shard_id（来自 CreateVolumeRequest），供所有权判定与孤儿卷分类（FR-STO-008）
  bool attached = 8;                  // 是否被任何实例挂载（孤儿卷删除前复核；ForcedStop/InstanceLost 之后启动前的守卫，0.3.6）；DescribeVolume 必须为一致性读（K8s：直读 VolumeAttachment，不经缓存）
}

// 0.7.1（OQ-087，所有者 2026-10-31 批准）：卷的删除、查询、列表与扩容
message DeleteVolumeRequest { string volume_id = 1; }            // 幂等：不存在视为成功；先读后删并核对标签（语义契约）
message DescribeVolumeRequest { string volume_id = 1; }          // 一致性读（VolumeStatus.attached）；不存在 → NOT_FOUND
message ListVolumesRequest { string page_token = 1; int32 page_size = 2; /* 0 = Provider 默认 */ }
message ListVolumesResponse { repeated VolumeStatus volumes = 1; ListPageMeta page = 2; }         // 最后一页 page.complete = true（ADR-0027）
message ResizeVolumeRequest { string volume_id = 1; int64 size_bytes = 2; }   // 目标容量；只扩不缩，小于当前容量 → INVALID_ARGUMENT；需要 capability volume_resize，否则 UNIMPLEMENTED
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
- `ListUnownedObjects` 返回本作用域内带平台标记、`cluster-id` 匹配但 `shard-id` 缺失或不等于本 Shard 的对象；由该 Shard 的 Resync 调用，只用于登记与告警，不得据此删除（0.3.6，ARCH-025）。
- `DeleteInstance`/`StopInstance` 不得使用绕过节点确认的强制删除（K8s：`gracePeriodSeconds=0`）；实例对象在优雅期后仍存在时如实上报，由控制面置 `StopUnconfirmed`（REL-025）。
- 删除与变更（`DeleteInstance`、`DeleteVolume`、`StopInstance`）必须先读取对象并核对 cluster-id、shard-id 与实体 ID，删除带 `Preconditions{UID, ResourceVersion}`；不得使用集合删除或按 selector 删除（INV-RT-010）。
- `CreateInstance` 必须拒绝引用 team-id 不同的卷或非本实例拉取 Secret 的请求，并剥离 `labels` 中的 `idekube.io/` 保留前缀（INV-RT-011）。
- `AcquireLeadership`（若声明 `local_leader_election`）：任一时刻同一作用域至多一个 holder 收到 `ACQUIRED`；holder 失去租约时必须在 renewDeadline 内收到 `LOST`（INV-RT-009）。
- `WatchInstances` 断开后重新订阅必须先发送当前全量（list-then-watch 语义）；无事件时按 `keepalive_interval` 发送 `Keepalive`（0.3.7，ARCH-046）。
- `AcquireLeadership` 的 holder 在持有期间按 `keepalive_interval` 发送 `HELD{term}`；宿主以 `idle_timeout`（`keepalive_interval` 的整数倍）判定流失效并视为 `LOST`（ADR-0015 补充 0.3.7）。
- `GetCapabilities.provider_extension_keys` 是 WorkspaceClass `providerExtensions` 的键白名单；这些键只表达放置与资源偏好，Provider 不得据此放宽安全上下文（如特权、hostPath）。
- （0.6.0 更正，ARCH-091 C5）Provider 不得缓存并复用任何机密；凭据只能出现在两类随实例回收的凭据对象中：`pull_credentials` 的镜像拉取凭据对象，与 `workspace_secrets` 的工作空间机密对象（主容器可见 `secret_env` 与 `git-credentials`，sidecar 可见 `git-credentials`、`access-token` 与 `ssh-host-key`）；不得写入 Pod spec 的明文值、环境变量明文、ConfigMap 或卷；Pod spec 中只出现引用（NFR-SEC-010，INV-RT-007）。K8s：先创建 Pod，再创建 Secret 并在创建请求中即带所有者引用（ADR-0024 补充 0.6.0 §5）。
- Provider 必须为 sidecar（与快照辅助实例）提供只交付给它、绑定到该实例这一次运行的工作负载证据，并在 `VerifyWorkloadAttestation` 中只对这种证据返回其标识（0.6.0，ADR-0028 决策 4）。
- Provider 必须保留工作空间主容器镜像的入口（不设置 `command`/`args`），按 `main_container` 提供镜像契约的环境变量、平台钩子与安全档位（ADR-0023）。
- `ListInstances`/`ListVolumes` 的最后一页必须携带 `complete=true` 与 `list_started_at`；任何分页失败都不得返回 `complete=true`（0.5.0，ADR-0027）；K8s 为对 kube-apiserver 的分页一致性读，不使用 informer 缓存，`continue` 令牌过期（`410`）即整轮失败（0.6.0，REL-091 (2)）。

## 2. 控制面 ↔ Agent：`idekube.runtime.agent.v1`

```protobuf
package idekube.runtime.agent.v1;

// 0.4.0（用户裁决 5，ADR-0017 补充 0.4.0 §1）：服务身份的服务在 service 级声明恰好一个 principal；同一 service 不得混用两种主体，因此 Register 与 Connect 分属两个 service
service AgentRegistrationService {   // option (idekube.service_authz).principal = AGENT_REGISTRATION（一次性注册令牌，subjectRef = shardId）
  rpc Register(RegisterRequest) returns (RegisterResponse);          // 一次性注册令牌 → 长期凭据
}
service RuntimeAgentService {        // option (idekube.service_authz).principal = AGENT（Agent 长期凭据，subjectRef = shardId；只接受本 Shard 的数据，INV-IAM-006）
  rpc Connect(stream AgentMessage) returns (stream ControlMessage);   // 双向流；0.7.3 accepted（ADR-0039，OQ-100）：option (idekube.stream) = { writes: PER_MESSAGE session_audit_action: "runtime.agent.session" }——每条入站消息一个短事务，会话开始（Hello 被接受）与结束各一条审计，AgentMessage 的成员都不声明 message_audit_action（观察与回执，以领域事件记录）；裁决前未声明 NO_SIDE_EFFECTS 的流式方法注册失败
  // 0.6.1 删除 IssueTunnelToken 及其消息（tunnel 模式删除，ADR-0031）
}

message RegisterRequest { string registration_token = 1; string agent_version = 2; string protocol_version = 3; idekube.plugin.runtime.v1.Capabilities capabilities = 4; string agent_instance_id = 5; int64 local_term = 6; /* 0.3.4：只有本地 leader 注册 */ }
message RegisterResponse { string cluster_id = 1; string agent_credential = 2; string negotiated_protocol_version = 3; reserved 4; /* 0.3.6 删除 config（ClusterConfig） */ string shard_id = 5; ShardConfig shard_config = 6; int64 credential_generation = 7; }   // 注册令牌与凭据按 Shard（subjectRef = shardId）
message SnapshotStoreRef { string store_id = 1; string type = 2; string region = 3; google.protobuf.Struct config = 4; /* 宿主解密后传入，不落盘 */ }   // 0.3.9（ARCH-066）：归 runtime（storage 的 StoreSelector 返回它）
message VolumeEvent { idekube.plugin.runtime.v1.VolumeStatus status = 1; google.protobuf.Timestamp observed_at = 2; }   // 0.3.9：补定义
message SnapshotEvent { string snapshot_id = 1; string phase = 2; /* CREATING|READY|FAILED */ int64 size_bytes = 3; string checksum = 4; string message = 5; }
message Heartbeat { idekube.plugin.runtime.v1.Capacity capacity = 1; idekube.plugin.runtime.v1.Health provider_health = 2; bool standby_present = 3; int64 applied_provider_config_version = 4; }
message ResyncResponse { repeated idekube.plugin.runtime.v1.InstanceStatus instances = 1; repeated idekube.plugin.runtime.v1.VolumeStatus volumes = 2; }
message ShardConfig {   // 0.3.4（ADR-0018）：只含本 Shard
  string cluster_id = 1; string shard_id = 2; string provider_scope = 3;
  SnapshotStoreRef snapshot_store = 4; google.protobuf.Duration heartbeat_interval = 5;
  reserved 6, 7, 13; /* 0.6.1 删除 gateway_mode 与 tunnel_endpoints（tunnel 模式删除，ADR-0031） */
  bytes workload_ca_bundle = 12;        // 0.6.0：本 Shard 工作负载 CA 证书（公开信息；由 Agent 生成并在 Hello 中上报，此处回传以便备用 Agent 校验一致）
  google.protobuf.Struct provider_config = 8; reserved 9; /* 0.3.6 删除 provider_config_digest */
  int64 epoch = 10;
  int64 provider_config_version = 11;   // 0.3.6：Agent 应用后在 Heartbeat 中上报（ARCH-022、REL-030）
  repeated string distrusted_ca_fingerprints = 14;   // 0.6.5（ADR-0035 补充 0.6.5）：distrust 集（SHA-256）；Agent 据 workload_ca_bundle − 本集合 投影 ConfigMap idk-shard-ca-bundle
}
message Hello {   // 流首消息
  string agent_instance_id = 1; string agent_version = 2; idekube.plugin.runtime.v1.Capabilities capabilities = 3;
  string shard_id = 4; int64 local_term = 5; /* = 本地 Lease 的 leaseTransitions */ int64 last_known_epoch = 6; /* 获取语句取 GREATEST(epoch, last_known_epoch)+1 */
  reserved 7; /* 0.3.6 删除 local_config_digest */ string provider_scope = 8; string cluster_fingerprint = 9;   // K8s: kube-system namespace UID
  bool standby_present = 10;
  string provider_type = 11;            // 0.3.6：与 provider_scope 一起作为 ConfigDrift 的比较对象
  int64 credential_generation = 12;     // 0.3.6：轮换回执前新旧两代都可获取租约，回执后只接受新代（0.3.7 更正，REL-041）
  bytes workload_ca_bundle = 13;        // 0.6.0：Shard 工作负载 CA 证书（公开信息，ADR-0028 决策 1）；0.6.5：不含已 distrust 的证书
  repeated string distrusted_ca_fingerprints = 14;   // 0.6.5（ADR-0035 补充 0.6.5，REL-103）：ConfigMap 中保存的 distrust 集，控制面与库内合并（只追加），使数据库回退不让已 distrust 的 CA 复活
}
// last_known_epoch 为 Agent 自报：超过 DB epoch + runtime.maxEpochRegression → FAILED_PRECONDITION/EPOCH_OUT_OF_RANGE，拒绝获取并告警（0.3.7，REL-047）

message ControlMessage {
  string id = 1;
  oneof body {
    Command command = 2;                 // CreateInstance / StopInstance / DeleteInstance / CreateVolume / DeleteVolume / ExecSnapshot / RestoreVolume / Resync / UpdateConfig / RotateCredential（0.3.6）
    SupervisorCommand supervisor = 3;   // 0.5.0：控制面请求 Agent 对某实例的 Supervisor 执行操作（InitContent / ApplyTasks / UpdateAuthorizedKeys / Notify / Snapshot / Shutdown）；Agent 以 §3 的 SupervisorService 调用执行（0.6.0 更正：Restore 只由快照辅助实例实现，FileOps 经 Gateway 的工作空间入口，ARCH-087）
    Ping ping = 4;
  }
}
message Ping { int64 seq = 1; google.protobuf.Timestamp sent_at = 2; }   // 0.4.0（ARCH-077）：协议帧补定义
message SupervisorCommand { string instance_id = 1; google.protobuf.Any request = 2; /* idekube.runtime.supervisor.v1 的请求消息之一 */ }
message SupervisorReport { string instance_id = 1; oneof body { idekube.runtime.supervisor.v1.Status status = 2; idekube.runtime.supervisor.v1.RepoConfig repo_config = 3; idekube.runtime.supervisor.v1.LogChunk log = 4; SupervisorConnectionState connection = 5; idekube.runtime.supervisor.v1.SnapshotProgress snapshot = 6; } }
enum SupervisorConnectionState { SUPERVISOR_CONNECTION_STATE_UNSPECIFIED = 0; CONNECTED = 1; UNAVAILABLE = 2; DENIED = 3; INCOMPATIBLE = 4; }
message Pong { int64 seq = 1; google.protobuf.Timestamp sent_at = 2; }
message Ack { string command_id = 1; bool accepted = 2; string error_reason = 3; /* 拒收原因，如 STALE_EPOCH */ }
message CommandResult { string command_id = 1; bool success = 2; string error_reason = 3; string message = 4; google.protobuf.Any payload = 5; }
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
    Heartbeat heartbeat = 8;             // capacity, provider health, agent health, applied_provider_config_version（0.3.6）
    ResyncResponse resync = 9;           // 全量 instances + volumes
    SupervisorReport supervisor = 10;    // 0.5.0：Agent 汇总的各实例 Supervisor 状态（contentReady、mainHealthy、ports、tasks、repoConfig 原文、日志块、连接状态）
    Pong pong = 11;
  }
}
```

错误/拒绝：`UNAUTHENTICATED`（凭据无效/已轮换）、`FAILED_PRECONDITION/STALE_CREDENTIAL_GENERATION`（0.3.6：轮换回执后的重叠期内以旧凭据代获取租约；0.3.7 更正：回执前不拒绝旧代）、`FAILED_PRECONDITION/EPOCH_OUT_OF_RANGE`（0.3.7：`last_known_epoch` 超出上界）、`PERMISSION_DENIED/SHARD_MISMATCH`（凭据的 subjectRef 与 `Hello.shard_id` 或上报对象的 Shard 不符，INV-IAM-006）、`FAILED_PRECONDITION/INCOMPATIBLE_PROTOCOL`（含缺少 `shardScopedOwnership`/`epochFencing` 能力位）、`FAILED_PRECONDITION/LEASE_HELD_BY_OTHER_AGENT`、`FAILED_PRECONDITION/STALE_EPOCH`、`FAILED_PRECONDITION/CONFIG_DRIFT`、`RESOURCE_EXHAUSTED`（命令队列满）。Agent 与 Supervisor 之间（0.6.0 更正方向，ARCH-087）：Supervisor 对 Agent 返回 `FAILED_PRECONDITION/STALE_EPOCH`（调用的 epoch 低于已见最高值）、`UNAUTHENTICATED`（客户端证书不链到本 Shard CA）；Agent 对其 Supervisor 连接判定 `INCOMPATIBLE_SUPERVISOR`（`supervisor_version` 不在兼容窗口 vN-1..vN 内，NFR-OPS-005，记为连接状态 `INCOMPATIBLE`）；失去 leadership 的 Agent 关闭全部 Supervisor 连接后不再发起调用。

## 3. Agent ↔ Supervisor：`idekube.runtime.supervisor.v1` 与 `idekube.runtime.workload.v1`（0.5.0 重写，ADR-0024；0.6.0 按 ADR-0028/0029 修订）

```protobuf
package idekube.runtime.supervisor.v1;

service SupervisorService {   // Supervisor sidecar 实现（Pod IP:22999，mTLS，服务端证书由 Shard CA 签发、SAN 为该实例）；本 Shard 活跃 Agent 调用；option (idekube.service_authz).principal = SHARD_AGENT（0.6.0：客户端证书链到本 Shard CA 且 SAN 为 Agent 身份；0.6.3（ADR-0035 决策 5，取代 idk-epoch/STALE_EPOCH 与已见值持久化）：每个实例只保留一个 Agent 会话——最近一次完成握手并发起 WatchStatus 的连接为当前会话，建立时关闭此前的会话，其他会话上的调用 → FAILED_PRECONDITION/SESSION_SUPERSEDED；Supervisor 不比较、不保存 epoch）
  // 0.7.1：本服务不是扩展点，代码生成器不处理它（只处理 idekube.plugin.*.v1）；以下方法选项是声明性的，Agent 的客户端按同一规则执行空闲超时（keepalive_interval 的整数倍，默认 3 倍）
  rpc WatchStatus(WatchStatusRequest) returns (stream Status) { option (idekube.plugin.core.v1.long_lived_stream) = true; option (idekube.plugin.core.v1.keepalive_interval) = { seconds: 15 }; }   // 首条为当前全量，之后为变化；无变化时按间隔重发
  rpc InitContent(InitContentRequest) returns (stream InitProgress);  // 内容初始化（克隆或校验恢复标记）
  rpc GetRepoConfig(google.protobuf.Empty) returns (RepoConfig);       // 读取 <workingDir>/.idekube.yaml 原文
  rpc ApplyTasks(ApplyTasksRequest) returns (google.protobuf.Empty);   // 写任务脚本，任务执行器执行
  rpc TailLogs(TailLogsRequest) returns (stream LogChunk) { option (idekube.plugin.core.v1.long_lived_stream) = true; option (idekube.plugin.core.v1.keepalive_interval) = { seconds: 15 }; }   // 0.7.1（OQ-087，所有者 2026-10-31 批准）：补保活——没有新日志时按间隔发送 data 为空、offset 为当前末尾的 LogChunk
  rpc UpdateAuthorizedKeys(UpdateAuthorizedKeysRequest) returns (google.protobuf.Empty);
  rpc Snapshot(SnapshotRequest) returns (stream SnapshotProgress);     // RUNNING 快照（预签名分片）
  rpc Notify(Notification) returns (google.protobuf.Empty);           // 终端广播（best-effort）
  rpc Shutdown(ShutdownRequest) returns (google.protobuf.Empty);       // 停止任务执行器的 command 并 sync（主容器停止前，可选）
  rpc ApplyRevocations(ApplyRevocationsRequest) returns (ApplyRevocationsResponse); // 0.6.3（ADR-0035 决策 4）：Agent leader 合批推送撤销条目（不含任何凭据）；Supervisor 在内存中保留到 issued_before + auth.workspaceTokenTTL，关闭会话键匹配且 iat < issued_before 的长连接，此后登记的新连接先比对；幂等
  // FileOps 为 Supervisor 工作空间入口（:22998）上的 HTTP 接口（P1），经 Gateway 访问，见 gateway spec §5.14
}
message ApplyRevocationsRequest { repeated RevocationEntry entries = 1; bool full_set = 2; /* 建立会话时的补推：保留期内全部条目 */ }
message RevocationEntry { string kind = 1; /* SESSION | PAT | USER | USER_TEAM | TEAM | WORKSPACE */ string ref = 2; string ref_team_id = 3; google.protobuf.Timestamp issued_before = 4; string id = 5; }
message ApplyRevocationsResponse { int32 closed_connections = 1; }
// 快照辅助实例（idekube-supervisor snapshot）实现的独立 service（0.6.0 更正：不是 SupervisorService 的子集，ARCH-087）
service SnapshotHelperService {   // option (idekube.service_authz).principal = SHARD_AGENT（同上，单一 Agent 会话，0.6.3）
  rpc Snapshot(SnapshotRequest) returns (stream SnapshotProgress);
  rpc Restore(RestoreRequest) returns (stream SnapshotProgress);
}

// 0.6.0：工作负载证书的签发（ADR-0028 决策 3），由每个 Agent 副本（主与备）在 :22990 实现；0.6.3：由 Agent Pod 中独立的 issuer 容器实现（不持有 Agent 凭据与 K8s 凭据），请求 ≤ 16 KiB、证据 ≤ 8 KiB，按来源 Pod IP 限流，证据经 Pod 内 Unix 套接字交 agent 容器的 VerifyWorkloadAttestation（ADR-0035 决策 6）；签发对象增加 GATEWAY
service WorkloadIdentityService {   // option (idekube.service_authz).principal = WORKLOAD（证据由 RuntimeProvider.VerifyWorkloadAttestation 校验）；服务端证书 SAN = spiffe://idekube/shard/<shardId>/agent，客户端以 idk-shard-ca-bundle 校验
  rpc IssueCertificate(IssueCertificateRequest) returns (IssueCertificateResponse);   // 证据无效 → PERMISSION_DENIED；超过 maxCertsPerInstance → RESOURCE_EXHAUSTED；按来源限流
}
message IssueCertificateRequest { bytes csr_der = 1; string attestation_kind = 2; bytes attestation = 3; }
message IssueCertificateResponse { bytes certificate_chain_pem = 1; bytes ca_bundle_pem = 2; google.protobuf.Timestamp not_after = 3; }

message WatchStatusRequest { string agent_instance_id = 1; reserved 2; /* 0.6.3 删除 epoch：Supervisor 不观察 epoch（ADR-0035 决策 5） */ string agent_version = 3; }
message Status {
  string supervisor_version = 1;          // Agent 按兼容窗口 vN-1..vN 校验（NFR-OPS-005）
  bool content_ready = 2; bool main_healthy = 3; map<string,bool> services_healthy = 4;   // 来自主容器 /health
  repeated TaskState tasks = 5; repeated PortState ports = 6;   // 端口已排除保留端口（含运行时 /health 报告的端口，0.6.0）
  repeated string conditions = 7;         // 如 ContentInitConflict
  google.protobuf.Timestamp observed_at = 8;
  IngressState ingress = 9;               // 0.6.0：工作空间入口与证书状态（ADR-0029）
  repeated int32 reserved_ports = 10;     // 0.6.0：本实例生效的保留端口集合（供 Gateway 与 API 校验）
}
message IngressState { bool ready = 1; google.protobuf.Timestamp cert_not_after = 2; int32 active_sessions = 3; }
message InitContentRequest { Source source = 1; string working_dir = 2; bool content_initialized = 3; }
message Source { SourceKind kind = 1; string url = 2; string ref = 3; string ref_type = 4; string snapshot_object_key = 5; }
enum SourceKind { SOURCE_KIND_UNSPECIFIED = 0; REPOSITORY = 1; SNAPSHOT = 2; EMPTY = 3; NONE = 4; }
message InitProgress { string phase = 1; /* waiting_home|cloning|checkout|done|failed */ string message = 2; bool done = 3; string error_reason = 4; /* RepositoryAccessDenied|ContentInitConflict|… */ }
message RepoConfig { bool present = 1; string raw_yaml = 2; string path = 3; }
message ApplyTasksRequest { repeated Task tasks = 1; map<string,string> env = 2; /* 非机密，写入 /run/idekube/env */ }
message Task { string name = 1; string init = 2; string command = 3; string open_mode = 4; string source = 5; /* TEMPLATE|REPO_CONFIG */ }
message TaskState { string name = 1; string state = 2; /* pending|running|succeeded|failed */ int32 exit_code = 3; }
message PortState { int32 port = 1; bool listening = 2; string protocol = 3; }
message TailLogsRequest { repeated string streams = 1; /* task:<name>|supervisor */ int64 from_offset = 2; }
message LogChunk { string stream = 1; bytes data = 2; int64 offset = 3; google.protobuf.Timestamp time = 4; }
message UpdateAuthorizedKeysRequest { repeated string public_keys = 1; /* 公开信息 */ }
message SnapshotRequest { string snapshot_id = 1; repeated PresignedPart parts = 2; repeated string exclude_paths = 3; string compression = 4; }
message RestoreRequest { string snapshot_id = 1; repeated string presigned_get_urls = 2; string checksum = 3; }
message PresignedPart { int32 part_number = 1; string url = 2; google.protobuf.Timestamp expires_at = 3; }   // 只在本 TLS 流的内存中
message SnapshotProgress { int64 bytes_done = 1; int64 bytes_total = 2; bool completed = 3; string checksum = 4; string error = 5; /* 如 UNREADABLE_FILES */ repeated string part_etags = 6; int64 skipped_files = 7; int64 unreadable_files = 8; repeated string unreadable_sample = 9; /* 0.6.0：非零即不得 READY（ADR-0024 补充 0.6.0 §2） */ }
message Notification { string level = 1; string title = 2; string message = 3; }
message ShutdownRequest { google.protobuf.Duration grace_period = 1; string reason = 2; }
```

语义：
- （0.6.0，ADR-0028）Agent 必须校验 Supervisor 的证书链到本 Shard CA、SAN 中的实例标识等于要连接的实例；Supervisor 必须拒绝不链到本 Shard CA 或 SAN 不是 Agent 身份的客户端证书（`UNAUTHENTICATED`，Agent 侧审计 `runtime.supervisor.connect_denied`），以及非当前 Agent 会话上的调用（`SESSION_SUPERSEDED`，0.6.3 取代 `STALE_EPOCH`）。
- Supervisor 的工作空间入口（`:22998`，HTTP，ADR-0029）不是 gRPC 服务：0.6.3 起为 mTLS，只接受本 Shard Gateway 证书（principal `GATEWAY`，ADR-0035 决策 3，取代 `X-Idekube-Upstream-Token` 与 `GATEWAY_UPSTREAM`），目标由 `X-IDK-Target` 指定；`/_idk/v1/revocations` 控制端点删除（撤销经 `ApplyRevocations`）；定义见 gateway interfaces §7。`:22997/livez` 只供 kubelet 的 livenessProbe（0.6.3，REL-098）。
- `WatchStatus` 断开不改变工作空间状态；Agent 退避重连；超过 `workspace.heartbeat.supervisorUnavailableAfter` 未连上时控制面加 `SupervisorUnavailable`。
- 0.4.0 的 `Register`、`ReportConfig`（Supervisor → Agent）、`Stream`（上下行）、`InstanceSpec`、`Heartbeat`、`RefreshCredential`、`ConfigUpdate`、`PortOpened` 与 `IDESpec`、`GitCredential`、`SSHAuthorizedKey` 消息删除（ADR-0008 补充 0.3.6：首个发布之前直接删除被取代的契约）：IDE 与 SSH 由镜像托管，git 凭据经实例作用域的 Secret 续期（`UpdateInstanceSecrets`），活动由 Gateway 上报。

## 4. 控制面公共 API `idekube.runtime.v1`（Cluster 管理）

```protobuf
package idekube.runtime.v1;

service ClusterService {   // 每个 RPC 恰好一个权限（0.3.9，ARCH-068）；0.4.0（ARCH-076）：权限一律写在每个 RPC 的定义行，本注释不承载权限
  rpc CreateCluster(CreateClusterRequest) returns (CreateClusterResponse);   // perm: cluster.trust.manage; 请求含 default Shard 的 provider_scope（0.3.4）; default Shard 的入口与控制台主机重叠 → INVALID_ARGUMENT/SHARD_HOST_CONFLICTS_CONSOLE（0.3.8，ADR-0021）; 同时创建 default Shard; 返回该 Shard 的 Agent 注册令牌 + defaultShardId + helm 命令（0.6.3 删除 Gateway 凭据，ADR-0035）
  rpc ListClusters(ListClustersRequest) returns (ListClustersResponse);      // perm: cluster.read ; 完整视图
  rpc ListClusterSummaries(ListClustersRequest) returns (ListClusterSummariesResponse); // 0.3.9：perm: catalog.read（IMPLICIT）; 只含 name/region/status（用于 selector UI）
  rpc GetCluster(GetClusterRequest) returns (Cluster);                       // perm: cluster.read
  rpc UpdateCluster(UpdateClusterRequest) returns (Cluster);                 // perm: cluster.manage ; update_mask 只能含 labels, region, snapshotStoreId, boundTeamIds（含其他字段 → INVALID_ARGUMENT）; boundTeamIds 只是调度范围，修改只影响此后的调度
  rpc UpdateClusterProviderConfig(UpdateClusterProviderConfigRequest) returns (Cluster); // 0.3.9 自 UpdateCluster 拆出（ARCH-068）：perm: cluster.trust.manage ; 变更使 provider_config_version +1，经 UpdateConfig 逐个 Shard 下发
  rpc CordonCluster(ClusterIdRequest) returns (Cluster);                     // perm: cluster.manage
  rpc UncordonCluster(ClusterIdRequest) returns (Cluster);                   // perm: cluster.manage ; CORDONED 或 DRAINING → ACTIVE（不改变其 Shard 的状态，Shard 须分别 UncordonShard）
  rpc DrainCluster(ClusterIdRequest) returns (Cluster);                      // perm: cluster.manage ; 0.3.9：只把 Cluster 与其全部非 DECOMMISSIONED Shard 置为 DRAINING（不再放置），不写任何工作空间、不触发归档、不发通知；删除 0.3.8 的通知期参数
  rpc DecommissionCluster(DecommissionClusterRequest) returns (Cluster);     // perm: cluster.manage ; 守卫：CORDONED 或 DRAINING（或 PENDING）且无绑定工作空间、孤儿已登记
  rpc ForceDecommissionCluster(ForceDecommissionClusterRequest) returns (Cluster); // perm: cluster.manage ; 0.3.6（FR-RT-016）：confirm_data_loss 必须为 true；全部 Shard 的 Agent 连续失联未超过 forceDecommissionAfter → FAILED_PRECONDITION/FORCE_DECOMMISSION_NOT_ALLOWED；对每个 Shard 执行 SMR-09（ClusterLost）；0.4.0：只用于 Cluster 真正丢失，不是计划内退役手段（用户裁决 2）
  // 0.3.6 删除 RotateAgentCredential、RegenerateRegistrationToken（ADR-0008 补充）
  // Shard（FR-NET-011, ADR-0011, SM-Shard）
  rpc CreateShard(CreateShardRequest) returns (CreateShardResponse);         // perm: cluster.trust.manage; 请求含 provider_scope（0.3.4）; 返回 Shard + Agent 注册令牌 + helm 命令与前置清单(仅一次)（0.6.3 删除 Gateway 凭据）; 超上限 FAILED_PRECONDITION/SHARD_LIMIT_EXCEEDED; 域名冲突 ALREADY_EXISTS/SHARD_DOMAIN_TAKEN; 作用域冲突 ALREADY_EXISTS/SCOPE_TAKEN; Provider 不支持作用域 FAILED_PRECONDITION/SCOPE_UNSUPPORTED; 入口与控制台主机重叠 INVALID_ARGUMENT/SHARD_HOST_CONFLICTS_CONSOLE（0.3.8）; providerHints 含 Provider 未声明的键 INVALID_ARGUMENT（0.3.8）
  rpc ListShards(ListShardsRequest) returns (ListShardsResponse);            // perm: cluster.read ; filter: cluster_id
  rpc UpdateShard(UpdateShardRequest) returns (Shard);                       // perm: cluster.manage ; update_mask 只能含 providerHints（键 ⊆ provider_extension_keys，0.3.8）
  rpc UpdateShardEntry(UpdateShardEntryRequest) returns (Shard);             // 0.3.9 自 UpdateShard 拆出（ARCH-068）：perm: cluster.trust.manage（不可委派，REL-038）; 入口字段（routingMode, workspaceDomain, pathHost；0.5.0 删除 sshHost/sshPort；0.6.1 删除 tunnelHost 与 gatewayMode，ADR-0031）（0.6.3 删除 path 模式的确认门槛与 BROWSER_ISOLATION_NOT_ACKNOWLEDGED，OQ-073 decided）; 有绑定工作空间 → FAILED_PRECONDITION/SHARD_IN_USE ; 与控制台主机重叠（规范化比较）→ INVALID_ARGUMENT/SHARD_HOST_CONFLICTS_CONSOLE
  rpc CordonShard(ShardIdRequest) returns (Shard);                           // perm: cluster.manage
  rpc UncordonShard(ShardIdRequest) returns (Shard);                         // perm: cluster.manage ; CORDONED 或 DRAINING → ACTIVE ; 以 FOR UPDATE 锁 Shard 行，与 LockShardStatus 的 FOR SHARE 串行化（0.4.0，ARCH-080）; 0.4.0 起 P1（随 Cluster 退役进入 MS-02，DQ-24）; 已写入的管理员归档意图不撤销
  rpc DecommissionShard(ShardIdRequest) returns (Shard);                     // perm: cluster.manage ; 状态 CORDONED 或 DRAINING ; 在 FOR UPDATE 锁定 Shard 行之后计数绑定工作空间（0.4.0，REL-071 (b)）; 守卫: 无绑定工作空间 (SHARD_IN_USE，details 含按 RetirementBlocker 分类的计数，见 workspace ListShardWorkspaces)、作用域内孤儿已登记或清理 (SHARD_HAS_ORPHANS)、非最后一个 Shard (LAST_SHARD)
  rpc DrainShard(ShardIdRequest) returns (Shard);                            // perm: cluster.manage ; 0.3.9：只写 Shard 的 DRAINING（可从 ACTIVE 或 CORDONED），不写任何工作空间；UncordonShard 可恢复为 ACTIVE
  rpc ForceDecommissionShard(ForceDecommissionShardRequest) returns (Shard); // perm: cluster.manage ; confirm_data_loss 必须为 true；Agent 连续失联未超过 forceDecommissionAfter → FORCE_DECOMMISSION_NOT_ALLOWED（0.3.6）；SMR-09；非最后一个 Shard (LAST_SHARD)；0.4.0：只用于 Shard 真正丢失，人为断开或停止 Agent 不是受支持的退役方式（用户裁决 2）；Shard 为 DRAINING 时控制台确认页显示"计划内退役请使用 ArchiveShardWorkspaces；强制退役会丢失 N 个工作空间的卷数据"
  // 0.6.3 删除 RotateShardGatewayCredential（Gateway 证书由 Shard CA 签发并自动续签，ADR-0035 决策 2）
  rpc ResetShardWorkloadCA(ResetShardWorkloadCARequest) returns (Shard);                        // 0.6.3（ADR-0035 决策 7，REL-093）：perm: cluster.trust.manage ; 允许 Agent 生成新 Shard CA 并追加到 bundle；distrust_previous=true 时立即移出旧 CA 证书；审计 runtime.shard.workload_ca_reset
  rpc RotateShardAgentCredential(RotateShardAgentCredentialRequest) returns (RotateResponse);    // perm: cluster.trust.manage；revoke_immediately（0.3.6，REL-029）
  rpc RegenerateShardRegistrationToken(ShardIdRequest) returns (RegistrationTokenResponse);      // perm: cluster.trust.manage
}
message Cluster {   // 0.3.4：status 为管理生命周期；health/capabilities 为派生
  string id = 1; string name = 2; string provider_type = 3; string region = 4; map<string,string> labels = 5;
  ClusterStatus status = 6; string snapshot_store_id = 7; repeated string bound_team_ids = 8;
  google.protobuf.Struct provider_config = 9; int64 provider_config_version = 13; /* 0.3.6 */
  ClusterHealth health = 10; repeated Condition health_conditions = 11; /* 含 shard_id 与原因 */
  repeated string capabilities = 12; /* 各 Shard 交集 */
}
enum ClusterStatus { CLUSTER_STATUS_UNSPECIFIED = 0; CLUSTER_PENDING = 1; CLUSTER_ACTIVE = 2; CLUSTER_CORDONED = 3; CLUSTER_DRAINING = 4; CLUSTER_DECOMMISSIONED = 5; }
enum ClusterHealth { CLUSTER_HEALTH_UNSPECIFIED = 0; CLUSTER_READY = 1; CLUSTER_DEGRADED = 2; CLUSTER_UNREACHABLE = 3; }
message Shard {
  string id = 1; string cluster_id = 2; string name = 3; ShardStatus status = 4;
  reserved 5; /* 0.6.1 删除 gateway_mode（ADR-0031） */ string routing_mode = 6; string workspace_domain = 7; string path_host = 8;
  reserved 9, 10; /* 0.5.0 删除 ssh_host/ssh_port（ADR-0026 决策 5） */ map<string,string> provider_hints = 11;
  google.protobuf.Timestamp gateway_last_seen_at = 12; int32 bound_workspaces = 13;
  string provider_scope = 14;                                              // 0.3.4
  AgentConnectivity agent_connectivity = 15;                               // 0.3.4：派生
  string agent_version = 16; google.protobuf.Timestamp agent_last_seen_at = 17; bool standby_present = 18;
  repeated Condition conditions = 19;                                      // ConfigDrift / IncompatibleAgent / ProviderUnavailable / ScopeConflict / ScopeNotClean（0.3.6）；NetworkPolicyNotEnforced（0.6.0）；0.4.0：Condition 为本包消息（ARCH-077）
  idekube.plugin.runtime.v1.CapacitySource capacity_source = 20;   // 0.4.0：全限定名（ARCH-077）
  google.protobuf.Timestamp unreachable_since = 21; int64 applied_provider_config_version = 22;   // 0.3.6
  string forced_decommission_reason = 23;   // 0.3.7：ShardLost | ClusterLost；强制退役时写入，协调器据此对绑定工作空间执行 T24
  reserved 24, 25, 26;   // 0.3.9 删除 0.3.8 的 drain_started_at、drain_notice_period、drain_pinned_notice_period（排空不再有通知期）
  reserved 27;                                                             // 0.6.1 删除 tunnel_host（ADR-0031）
  reserved 28;                                                             // 0.6.3 删除 acknowledge_no_browser_isolation（OQ-073 decided）
}
enum ShardStatus { SHARD_STATUS_UNSPECIFIED = 0; SHARD_ACTIVE = 1; SHARD_CORDONED = 2; SHARD_DECOMMISSIONED = 3; SHARD_DRAINING = 4; /* 0.3.4 */ }
message Condition { string type = 1; string status = 2; string reason = 3; string message = 4; google.protobuf.Timestamp last_transition_time = 5; string shard_id = 6; }   // 0.4.0（ARCH-077）：runtime 自己的 condition 消息
enum AgentConnectivity { AGENT_CONNECTIVITY_UNSPECIFIED = 0; AGENT_PENDING = 1; AGENT_CONNECTED = 2; AGENT_UNREACHABLE = 3; }
message RegistryCredential { string id = 1; string scope = 2; /* PLATFORM | TEAM | USER */ string owner_ref = 3; string registry = 4; string username = 5; google.protobuf.Timestamp created_at = 6; /* 口令只写不读 */ }   // 0.4.0（ARCH-077）
service RegistryCredentialService {   // 0.3.9 按作用域拆分，每个 RPC 一个权限（ARCH-068；FR-RT-007）
  rpc SetPlatformRegistryCredential(SetRegistryCredentialRequest) returns (RegistryCredential);     // perm: registry.platform.manage（不可委派）
  rpc ListPlatformRegistryCredentials(ListRegistryCredentialsRequest) returns (ListRegistryCredentialsResponse); // perm: registry.platform.manage ; 不返回口令
  rpc DeletePlatformRegistryCredential(DeleteRegistryCredentialRequest) returns (google.protobuf.Empty); // perm: registry.platform.manage
  rpc SetTeamRegistryCredential(SetTeamRegistryCredentialRequest) returns (RegistryCredential);     // perm: team.update（该 Team）
  rpc ListTeamRegistryCredentials(ListTeamRegistryCredentialsRequest) returns (ListRegistryCredentialsResponse); // perm: team.update
  rpc DeleteTeamRegistryCredential(DeleteTeamRegistryCredentialRequest) returns (google.protobuf.Empty); // perm: team.update
  rpc SetMyRegistryCredential(SetRegistryCredentialRequest) returns (RegistryCredential);           // perm: self.manage（IMPLICIT，只作用于本人）
  rpc ListMyRegistryCredentials(ListRegistryCredentialsRequest) returns (ListRegistryCredentialsResponse); // perm: self.manage
  rpc DeleteMyRegistryCredential(DeleteRegistryCredentialRequest) returns (google.protobuf.Empty);  // perm: self.manage
}
message ResetShardWorkloadCARequest { string shard_id = 1; bool distrust_previous = 2; string reason = 3; }
```

REST：`POST /api/v1/admin/clusters`、`GET /api/v1/admin/clusters/{id}`、`PATCH /api/v1/admin/clusters/{id}`、`PUT /api/v1/admin/clusters/{id}/provider-config`（0.3.9）、`POST /api/v1/admin/clusters/{id}:cordon|:uncordon|:drain|:decommission`、`GET /api/v1/clusters`（摘要，0.3.9）、`GET|POST /api/v1/admin/clusters/{id}/shards`、`PATCH /api/v1/admin/shards/{id}`、`PUT /api/v1/admin/shards/{id}/entry`（0.3.9）、`POST /api/v1/admin/shards/{id}:cordon|:uncordon|:drain|:decommission|:force-decommission|:rotate-agent-credential|:reset-workload-ca|:regenerate-registration-token`、`PUT /api/v1/admin/registry-credentials`、`PUT /api/v1/teams/{teamId}/registry-credentials`、`PUT /api/v1/me/registry-credentials`（0.3.9 按作用域拆分）。

## 5. 内部接口（Go，controller 内）

```go
type ProviderClient interface {   // workspace Reconciler 使用; 0.3.4：按 shardId 路由到该 Shard 租约持有者的 Agent 流（只有持有者副本可调用，否则 ErrNotLeaseHolder）; 每条命令带当前 epoch
    CreateInstance(ctx, shardID string, req CreateInstanceRequest) error     // 返回即表示 Agent 已 Ack
    StopInstance(ctx, shardID, instanceID string, grace time.Duration) error   // 0.3.8 删除 force（ARCH-059 (7)）
    DeleteInstance(ctx, shardID, instanceID string) error
    CreateVolume(ctx, shardID string, req CreateVolumeRequest) error
    DeleteVolume(ctx, shardID, volumeID string) error
    ExecSnapshot(ctx, shardID string, req ExecSnapshotRequest) error
    RestoreVolume(ctx, shardID string, req RestoreVolumeRequest) error
    SendToSupervisor(ctx, shardID, instanceID string, msg SupervisorDownlink) error
    RequestResync(ctx, shardID string) error
}
// 回调接口：由 runtime 定义并调用，组装层注入（ADR-0020；取代 workspace 中定义的 InstanceObserver）。一个接口只能有一个实现值：
// 组装层提供组合适配器——实例、心跳、Shard 状态与 Resync 交给 workspace，卷事件交给 storage 的 VolumeRegistry.OnProviderEvent（ADR-0020 补充 0.3.7）
type RuntimeEventSink interface {
    OnInstanceEvent(ctx context.Context, ev InstanceEvent)
    OnVolumeEvent(ctx context.Context, ev VolumeEvent)
    OnHeartbeat(ctx context.Context, hb []InstanceHeartbeat)
    OnShardStatus(ctx context.Context, shardID string, st ShardStatus)
    OnResync(ctx context.Context, shardID string, instances []InstanceSummary, volumes []VolumeSummary)
}
// 回调接口：Shard/Cluster 强制退役的管理 RPC 在同一事务内为绑定工作空间写期望状态（SMR-09），由 workspace 实现；
// 0.3.7（ARCH-045）：只经 WorkspaceCommands 写 desiredState，不写 phase；phase 由 global_lease 持有者的协调器按 T24 推进
type ShardLossHandler interface {
    ApplyShardLoss(ctx context.Context, tx db.Tx, shardID string, reason string /* ShardLost | ClusterLost */) error
}
// 0.3.8 删除回调接口 ShardDrainHandler（ARCH-053）：排空 RPC 只写 Shard/Cluster 的 DRAINING 与通知期，
// 由该 Shard 租约持有者的 workspace 计时器向下读取 Shard 状态推进（ADR-0018 补充 0.3.8 §1）
type ClusterRegistry interface {
    List(ctx context.Context, filter ClusterFilter) ([]Cluster, error)       // Cluster.Health 为派生值
    // 0.3.9（ARCH-064，ADR-0018 补充 0.3.9 §3）：Scheduler 在绑定事务（T2/T15/T25）中调用；以 FOR SHARE 依次读取 Cluster 行与 Shard 行，
    // 二者都须为 ACTIVE 且 Shard 的 Agent CONNECTED，否则 ErrShardNotSchedulable；与生命周期变更的 FOR UPDATE 串行化（INV-WS-014、INV-RT-003）
    LockForBinding(ctx context.Context, tx db.Tx, shardID string) (Shard, Cluster, error)
    // 0.6.0（ADR-0030 决策 5）：本 Shard 已完成完整 Resync 的数据库世代；storage 的孤儿卷 GC 与 workspace 的 T22/T28 在删除前读取（等于 db.RecoveryState 的当前世代才视为已对账）
    ReconciledGeneration(ctx context.Context, shardID string) (int64, error)
    // 0.4.0（ARCH-080）：ArchiveShardWorkspaces / PurgeShardDeletedWorkspaces 的每个子事务调用；以 FOR SHARE 读取 Shard 行并返回其状态，
    // 与 UncordonShard/DecommissionShard/强制退役的 FOR UPDATE 串行化；调用方据此判定是否仍为 DRAINING
    LockShardStatus(ctx context.Context, tx db.Tx, shardID string) (Shard, error)
    Capacity(ctx, shardID string) (ShardCapacity, error)     // 0.3.4：按 Shard，含 source
    Subscribe(handler func(ShardStatusEvent))                // 0.3.4：Shard 生命周期、Agent 连通性与 condition 变化
    Shards(ctx, clusterID string) ([]Shard, error)          // Scheduler 选择 Shard
    Shard(ctx, shardID string) (Shard, error)               // gateway 子系统: GetShardConfig
    TouchGateway(ctx, shardID string, at time.Time) error   // gateway 连接心跳 → gatewayLastSeenAt（节流）
}
// 0.3.9（ARCH-066）：回调与读取接口中的值类型（Cluster、Shard、ShardStatus、InstanceEvent、VolumeEvent 为 §1/§2/§4 的 proto 消息）
type ClusterFilter struct {
    Statuses []ClusterStatus
    Labels   map[string]string
    TeamID   string            // 非空时按调度范围（boundTeamIds/boundClusterIds）过滤
}
type ShardCapacity struct {
    ShardID                                     string
    Source                                      CapacitySource
    AllocatableCPU, AllocatedCPU                float64
    AllocatableMemoryBytes, AllocatedMemoryBytes int64
    RunningInstances, MaxInstances              int32
    ObservedAt                                  time.Time
}
type SessionCounts struct {
    IDE, SSH, Tunnel int32   // Tunnel：CLI 隧道
}
type InstanceHeartbeat struct {
    InstanceID, ShardID string
    LastActivityAt      time.Time
    ActiveSessions      SessionCounts
}
type InstanceSummary struct {
    InstanceID, WorkspaceID, ProviderInstanceRef string
    Phase                                        InstancePhase
    Labels                                       map[string]string
}
type VolumeSummary struct {
    VolumeID, ProviderVolumeRef string
    Phase                       VolumePhase
    SizeBytes                   int64
    Attached                    bool
    Labels                      map[string]string
}
type ShardStatusEvent struct {
    ShardID, ClusterID string
    Status             ShardStatus
    Connectivity       AgentConnectivity
    Epoch              int64
    StandbyPresent     bool
    Conditions         []string
}
```

## 6. 领域事件

`runtime.cluster.registered`, `runtime.cluster.status.changed{clusterId, from, to}`（管理生命周期）, `runtime.cluster.health.changed{clusterId, from, to, conditions}`（派生，0.3.4）, `runtime.shard.capacity.updated{shardId, source}`, `runtime.instance.observed{clusterId, shardId, instanceId, phase, reason, endpoint}`, `runtime.volume.observed{clusterId, shardId, ...}`, `runtime.snapshot.progress`, `runtime.orphan.detected{clusterId, shardId, kind: instance|volume, ownership: orphan|conflict|unlabeled|unowned, ref, labels}`（0.3.6：一律由所在 Shard 的 Resync 上报）（kind=volume 由 storage 消费，FR-STO-008）, `runtime.orphan.deleted`（仅实例）, `runtime.shard.created`, `runtime.shard.status.changed{shardId, clusterId, from, to}`, `runtime.shard.agent.changed{shardId, clusterId, connectivity, epoch, standbyPresent}`（0.3.4）, `runtime.shard.epoch_regression{shardId, dbEpoch, lastKnownEpoch}`（0.3.6）, `runtime.shard.updated{shardId, changedKeys}`.

`runtime.orphan.detected` 的载荷（0.3.9，ARCH-071 (3)：storage 经生成代码消费，不依赖 runtime 的 Go 类型）：

```protobuf
package idekube.runtime.v1;
message OrphanDetected { string cluster_id = 1; string shard_id = 2; string kind = 3; /* instance|volume */ string ownership = 4; /* orphan|conflict|unlabeled|unowned */ string ref = 5; map<string,string> labels = 6; int64 size_bytes = 7; bool attached = 8; }
```

错误码（ClusterService；0.3.9 新增内部错误 `ErrShardNotSchedulable`（`LockForBinding`）；0.3.8 新增 `SHARD_HOST_CONFLICTS_CONSOLE`，删除 0.3.7 新增的 `ISOLATION_COMMITMENT_VIOLATION`；0.3.7 新增 `EPOCH_OUT_OF_RANGE`；0.3.6 新增 `FORCE_DECOMMISSION_NOT_ALLOWED`、`STALE_CREDENTIAL_GENERATION`；0.3.0 新增）：`SHARD_LIMIT_EXCEEDED`, `SHARD_DOMAIN_TAKEN`, `SHARD_IN_USE`, `LAST_SHARD`, `SHARD_NOT_ACTIVE`；0.3.4 新增：`SCOPE_TAKEN`, `SCOPE_UNSUPPORTED`, `SHARD_HAS_ORPHANS`, `DATA_LOSS_NOT_CONFIRMED`.
