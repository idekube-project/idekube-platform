# 追溯矩阵

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 追溯矩阵 |
| 状态 | Draft |
| 版本 | 0.3.8 |
| 最后更新 | 2026-10-17 |
| 上游依赖 | 全部上游文档（00 → 05） |

> 追溯链：用户目标 UG → 目标 G → 功能/非功能需求 FR/NFR → 用例 UC → 领域（实体/SM/INV）→ 架构 ADR → 子系统 → 接口 → 验收 AC / 失败场景 FS → 里程碑 MS。
> 本文档由人工维护，每次需求变更后重跑一致性检查（§6）。

## 1. 目标 → 需求

| 目标 | UG | 主要 FR | 主要 NFR |
|---|---|---|---|
| G-001 水平可扩展控制面 | UG-06 | FR-ADM-007, FR-RT-013（按 Shard 分散协调） | NFR-SCA-001~006, NFR-AVL-004/005/008 |
| G-002 可插拔身份源 | UG-03 | FR-IAM-001~003, 007, 009, 014 | NFR-SEC-007 |
| G-003 完整生命周期 | UG-01, 02 | FR-WS-001~006, 012, 014, 016~018, 021~023, FR-STO-008, FR-OBS-010（Cluster 丢失与排空通知，0.3.7） | NFR-PERF-001/002/005/006, NFR-AVL-006/007 |
| G-004 RuntimeProvider 抽象 | UG-03, 07 | FR-RT-001~016 | NFR-PORT-001/004, NFR-SCA-006, NFR-SEC-011, NFR-ISO-003 |
| G-005 多 Team RBAC | UG-04, UG-08 | FR-TEN-001~022, FR-ADM-006, FR-IAM-009 | NFR-ISO-001~004, NFR-SEC-003 |
| G-006 模块化可插拔 | UG-07 | FR-PLG-001~006, FR-IAM-002, FR-RT-001, FR-STO-004, FR-SCM-001, FR-OBS-001 | NFR-PORT-001 |
| G-007 安全接入 | UG-01 | FR-NET-001~013, FR-WS-009（C-016） | NFR-SEC-001/004/005/009, NFR-AVL-002 |
| G-008 可审计 | UG-05 | FR-OBS-001, 006, 009, FR-IAM-013, FR-TEN-012, FR-WS-019, FR-ADM-008 | NFR-OBS-003 |
| G-009 一键本地 | 社区 | FR-RT-011, FR-ADM-001 | NFR-OPS-001 |
| G-010 声明式项目配置 | UG-01 | FR-WS-011, FR-SCM-003/004 | — |
| G-011 气隙友好 | UG-03 | FR-ADM-001, FR-RT-007, FR-STO-004 | NFR-PORT-002 |

## 2. 功能需求 → 用例 → 子系统 → ADR → 接口 → 验收 → 里程碑

> 0.3.6：增加"接口"列（proto service/RPC、Go 接口或端口，ARCH-036）；更正 FR-IAM-004/006/009 与 FR-TEN-003/004/005 的 ADR 引用（原误写 ADR-0016，应为 ADR-0017）。

| FR | UC | 子系统 | 领域 | ADR | 接口 | AC | MS |
|---|---|---|---|---|---|---|---|
| FR-IAM-001 | UC-001, 013 | identity | IdentityProvider | ADR-0002 | `IdentityProviderAdminService`、`/auth/providers` | AC-IAM-001 | MS-01 |
| FR-IAM-002 | UC-013, 017 | identity, plugin-framework | — | ADR-0002, 0007 | `idekube.plugin.identity.v1.IdentityProvider` | AC-IAM-002 | MS-01 |
| FR-IAM-003 | UC-002, 013 | identity | Identity, INV-IAM-001/002 | ADR-0002, 0017 | `/auth/callback`、`UserService.BeginLinkIdentity`/`UnlinkIdentity`、`IdentityLinkGuard`（iam 服务接口，0.3.8） | AC-IAM-003, AC-IAM-016, AC-OBS-010 | MS-01 |
| FR-IAM-004 | UC-002 | identity, tenancy | Session, INV-IAM-005 | ADR-0004, 0017 | `/auth/refresh`、`UserService.ListSessions`/`RevokeSession`、`UserAdminService.RevokeAllSessions` | AC-IAM-004, AC-TEN-021 | MS-01 |
| FR-IAM-005 | UC-010 | identity | PAT | ADR-0009 | `TokenService` | AC-IAM-005 | MS-01 |
| FR-IAM-006 | UC-001 | identity | — | ADR-0002, 0017 | `/auth/login`（local）、`UserService.ChangePassword`、`UserAdminService.ResetLocalPassword` | AC-IAM-006, AC-TEN-022 | MS-01 |
| FR-IAM-007 | UC-002 | identity | User | ADR-0002 | `/auth/callback`（JIT）、`PersonalTeamProvisioner`（回调接口） | AC-IAM-007 | MS-01 |
| FR-IAM-008 | UC-015 | identity, tenancy, workspace, gateway | SM-User, INV-IAM-003 | ADR-0017 | `UserAdminService.SuspendUser`/`DeactivateUser`、`GatewayService.WatchRevocations` | AC-IAM-008, AC-TEN-024, FS-014 | MS-01 |
| FR-IAM-009 | UC-002, 023, 024 | identity, tenancy | Membership(source, sourceProviderId), RoleBinding(source), INV-TEN-014 | ADR-0002, 0013, 0017 | `IdentityProviderAdminService`（组映射）、`MappingApplier`（回调接口） | AC-IAM-009, AC-IAM-015, AC-IAM-017, AC-TEN-023, AC-INV-TEN-003, FS-032, FS-049 | MS-02（基础角色映射）/MS-03（附加/平台角色映射） |
| FR-IAM-010 | — | identity | — | — | — | **缺 AC（P2）** | MS-03 |
| FR-IAM-011 | UC-010 | identity, gateway | SSHPublicKey | ADR-0005 | `SSHKeyService`、`GatewayService.LookupSSHKey` | AC-IAM-011 | MS-01 |
| FR-IAM-012 | UC-003 | identity, runtime | ServiceIdentity, INV-IAM-006 | ADR-0001, 0016 | `RuntimeAgentService.Register`、`TokenIssuer`、`SupervisorService.Register`（实例身份证明，不是服务身份） | AC-IAM-012 | MS-01 |
| FR-IAM-013 | UC-002 | identity, observability | AuditEvent | — | `Auditor`（审计中间件） | AC-IAM-013 | MS-01 |
| FR-IAM-014 | UC-023 | identity, tenancy, plugin-framework | Identity.status, SM-User, `idp_sync_runs` | ADR-0013, 0007(补充) | `IdentityProvider.ListDirectory`、`IdentityProviderAdminService.TriggerDirectorySync`/`ConfirmDirectoryDeprovision` | AC-IAM-014, AC-IAM-017, FS-029, FS-049 | MS-02 |
| FR-TEN-001 | UC-004 | tenancy | Team, SM-Team | ADR-0003 | `TeamService.CreateTeam` | AC-TEN-001 | MS-01 |
| FR-TEN-002 | UC-004 | tenancy, workspace | Membership, INV-TEN-002 | ADR-0003 | `MembershipService` | AC-TEN-002, AC-IAM-017 | MS-01 |
| FR-TEN-003 | UC-004, 005, 009, 012 | tenancy | Role（基础角色） | ADR-0009, 0017 | `Authorizer`、`(idekube.authz).permission` | AC-TEN-003 | MS-01 |
| FR-TEN-004 | UC-001, 012, 015 | tenancy | Role, RoleBinding（平台）, INV-TEN-017 | ADR-0009, 0017 | `RoleBindingService.GrantPlatformRole`/`RevokePlatformRole` | AC-TEN-004 | MS-01 |
| FR-TEN-005 | UC-004, 025 | tenancy | INV-TEN-001, RoleBinding | ADR-0003, 0017 | `MembershipService.GetEffectiveRole`、`Authorizer.AccessSnapshot` | AC-TEN-005, AC-TEN-021 | MS-01（基础角色）/MS-03（附加角色） |
| FR-TEN-006 | UC-011 | tenancy, workspace | Quota, INV-TEN-007 | ADR-0003, 0004 | `QuotaService`、`QuotaReserver`、`WorkspaceUsageCounter`（回调接口） | AC-TEN-006, FS-007 | MS-01 |
| FR-TEN-007 | UC-002 | tenancy, identity | INV-TEN-005/006 | ADR-0003 | `PersonalTeamProvisioner`（回调接口） | AC-TEN-007 | MS-01 |
| FR-TEN-008 | UC-004, 007, 028, 029 | tenancy | TeamSettings（0.3.0 删 allowPublicPorts） | ADR-0003（补充 0.3.8）, 0012, 0018（补充 0.3.7 §5） | `TeamSettingsService`、`SettingsReader`、`ClassCatalogReader`/`ClusterBindingReader`（回调接口；0.3.8 删除 `IsolationCommitments`） | AC-TEN-008, AC-WS-003, AC-TEN-019, AC-NFR-ISO-003, AC-WS-026 | MS-01（核心项）/MS-02（其余） |
| FR-TEN-009 | UC-025 | tenancy | Role, INV-TEN-016 | ADR-0017 | `RoleService` | AC-TEN-009, AC-TEN-023, FS-033 | MS-03 |
| FR-TEN-010 | 全部 | tenancy | INV-TEN-003 | ADR-0003 | `db.TenantScope`、Repository 基类 | AC-TEN-010 | MS-01 |
| FR-TEN-011 | UC-019 | tenancy, workspace | SM-Team | — | `TeamService.ArchiveTeam`/`DeleteTeam` | AC-TEN-011 | MS-02 |
| FR-TEN-012 | UC-004 | tenancy, observability | — | — | `Auditor` | AC-TEN-012 | MS-01 |
| FR-TEN-013 | UC-021 | tenancy | Team(parent/path/depth), INV-TEN-009/010, SM-Team | ADR-0010 | `TeamService.CreateTeam`/`GetTeamTree`/`ListAncestors` | AC-TEN-013 | MS-01(schema)/MS-02 |
| FR-TEN-014 | UC-021, 025 | tenancy | INV-TEN-013 | ADR-0009(补充), ADR-0010, ADR-0017 | `Authorizer`（继承） | AC-TEN-014, AC-TEN-021 | MS-02 |
| FR-TEN-015 | UC-022 | tenancy, workspace | INV-TEN-011 | ADR-0010 | `QuotaReserver`、`QuotaService.UpdateQuota` | AC-TEN-015, FS-026 | MS-02 |
| FR-TEN-016 | — | tenancy | INV-TEN-009 | ADR-0010 | `TeamService.MoveTeam` | AC-TEN-016, FS-026 | MS-03 |
| FR-TEN-017 | UC-021 | tenancy, observability | OWN-11 | ADR-0010 | `MembershipService.ListMembers` | AC-TEN-017 | MS-02 |
| FR-TEN-018 | UC-019, 021 | tenancy, workspace | INV-TEN-012, SM-Team | ADR-0010 | `TeamService.ArchiveTeam`/`DeleteTeam` | AC-TEN-018, FS-027 | MS-02 |
| FR-TEN-019 | UC-021 | tenancy, workspace(scheduler) | OWN-12 | ADR-0010 | `TeamSettingsService` | AC-TEN-019, AC-NFR-ISO-003 | MS-02 |
| FR-TEN-020 | UC-015, 024 | tenancy, 全部子系统（RPC 注解） | Role（平台）, 权限目录 | ADR-0017 | `RoleService.GetPermissionMatrix`、RPC 权限注解 | AC-TEN-004, AC-TEN-020, AC-TEN-023, AC-INV-TEN-004, AC-NET-011（入口字段守卫）, AC-OBS-010, AC-RT-028 | MS-01（目录与 platform-admin/auditor）/MS-03（职能角色） |
| FR-TEN-021 | UC-024, 025 | tenancy, identity | RoleBinding, INV-TEN-015/016/017 | ADR-0017 | `RoleBindingService`、`GrantGuard` | AC-TEN-003, AC-TEN-021, AC-INV-TEN-004 | MS-01（基础/平台角色的授予上界）/MS-03 |
| FR-TEN-022 | UC-024, 025 | tenancy | Role（内置职能角色） | ADR-0017 | `RoleService`（内置角色） | AC-TEN-022, AC-WS-009 | MS-03 |
| FR-WS-001 | UC-005, 008 | workspace, scm, tenancy | Workspace, SM-Workspace T1 | ADR-0006, 0008 | `WorkspaceService.CreateWorkspace` | AC-WS-001 | MS-01 |
| FR-WS-002 | UC-006 | workspace, runtime | T8/T10/T11 | ADR-0006 | `WorkspaceService.StartWorkspace`/`StopWorkspace`、`ProviderClient.StopInstance` | AC-WS-002, AC-RT-023 | MS-01 |
| FR-WS-003 | UC-007 | workspace | T8, FR-WS-017 | ADR-0006 | `WorkspaceService.KeepAlive`、`WorkspaceCommands.Stop` | AC-WS-003 | MS-01 |
| FR-WS-004 | UC-016 | workspace, storage | T19–T22 | — | `WorkspaceService.DeleteWorkspace`/`RestoreDeletedWorkspace` | AC-WS-004 | MS-01 |
| FR-WS-005 | UC-008 | workspace, storage, runtime | Snapshot, SM-Snapshot | — | `SnapshotService.CreateSnapshot`、`SnapshotOrchestrator` | AC-WS-005 | MS-02 |
| FR-WS-006 | UC-020 | workspace, storage | T12–T17, INV-WS-006/007 | — | `SnapshotOrchestrator`、`ProviderClient.ExecSnapshot`/`RestoreVolume`、`WorkspaceCommands.Archive`、`StopWorkspace`（取消待定归档） | AC-WS-006, FS-010, AC-WS-024, AC-WS-027, FS-054 | MS-02 |
| FR-WS-007 | UC-005, 028 | workspace, tenancy | WorkspaceClass, INV-WS-011 | — | `WorkspaceClassService` | AC-WS-007 | MS-01 |
| FR-WS-008 | UC-029, 030 | workspace | EnvVar | — | `EnvVarService`、`InstanceSpec.env`、配置 `workspace.envPolicy.restrictedNamePatterns` | AC-WS-008, AC-WS-026 | MS-01 |
| FR-WS-009 | UC-009 | workspace, gateway | PortExposure（private/team）, INV-WS-013 | ADR-0005, 0012, 0017 | `PortService`、`GatewayService`（`Route.ports`）、`WorkspaceAccessDecider` | AC-WS-009, AC-NET-004, AC-TEN-022 | MS-01（private）/MS-02（team） |
| FR-WS-010 | UC-005 | workspace | — | ADR-0004, 0008 | `WorkspaceService.WatchWorkspace`、SSE `/events` | AC-WS-010 | MS-01 |
| FR-WS-011 | UC-005 | workspace, runtime(supervisor) | WorkspaceConfig | — | `SupervisorService.ReportConfig` | AC-WS-011 | MS-01 |
| FR-WS-012 | UC-006 | workspace | INV-WS-002/012 | ADR-0006 | `WorkspaceCommands` | AC-WS-012, AC-WS-024, AC-INV-WS-001 | MS-01 |
| FR-WS-013 | — | workspace | — | — | `WorkspaceService.TransferWorkspace` | **缺 AC（P2）** | MS-03 |
| FR-WS-014 | UC-020 | workspace | INV-WS-009 | — | `WorkspaceService.UpdateWorkspace`（pinned） | AC-WS-014, AC-WS-027 | MS-02 |
| FR-WS-015 | UC-005 | workspace, plugin-framework | IDE | ADR-0007 | `IDEService`、`idekube.plugin.ide.v1.IDEProvider` | AC-WS-015 | MS-01 |
| FR-WS-016 | — | workspace | T8 | — | `WorkspaceCommands.Stop` | AC-WS-016 | MS-02 |
| FR-WS-017 | UC-007 | workspace, runtime | Condition Unreachable | ADR-0001 | `SupervisorService.Stream`（Heartbeat）、`RuntimeEventSink.OnHeartbeat` | AC-WS-017, FS-005 | MS-01 |
| FR-WS-018 | UC-005 | workspace | FAILED, T3/T5/T7 | — | `Workspace.conditions` | AC-WS-018, AC-WS-025, FS-003, AC-WS-024 | MS-01 |
| FR-WS-019 | 全部 | workspace, observability | 领域事件 | ADR-0004 | outbox 事件 `workspace.*` | AC-WS-019 | MS-01 |
| FR-WS-020 | UC-005 | workspace, runtime | workspace_events | — | `WorkspaceService.GetWorkspaceLogs` | AC-WS-020 | MS-01 |
| FR-WS-021 | UC-014 | workspace, runtime | SM-Workspace T8/T11 守卫（所绑定 Shard 的 Agent 连通性）, INV-WS-001, SMR-02/08 | ADR-0006, 0018 | `WorkspaceService.StartWorkspace`/`StopWorkspace`/`DeleteWorkspace` | AC-WS-021, AC-WS-024, AC-RT-017, FS-001, FS-034 | MS-01（拒绝）/MS-02（排队） |
| FR-WS-022 | UC-005 | workspace, gateway, CLI | Workspace.id / name | ADR-0008 | `WorkspaceService.UpdateWorkspace` | AC-WS-022 | MS-01 |
| FR-WS-023 | UC-026 | workspace, storage, runtime | SM-Workspace T12（系统触发）, SM-Shard DRAINING | ADR-0018 | `ClusterService.DrainShard`/`DrainCluster`（只写 Shard/Cluster）、workspace 排空计时器、`workspace.drain.notified`（0.3.8） | AC-RT-018, AC-RT-021 | MS-03 |
| FR-RT-001 | UC-017 | runtime | RuntimeProvider | ADR-0001 | `idekube.plugin.runtime.v1.RuntimeProvider` | AC-RT-001 | MS-01 |
| FR-RT-002 | UC-005 | runtime | — | ADR-0001 | `RuntimeProvider`（kubernetes 实现） | AC-RT-002 | MS-01 |
| FR-RT-003 | UC-003 | runtime | Cluster（管理生命周期 + 派生健康）, SM-Cluster, Shard(default, providerScope) | ADR-0001, 0011, 0018 | `ClusterService.CreateCluster`、`RuntimeAgentService.Register` | AC-RT-003 | MS-01 |
| FR-RT-004 | UC-005, 006 | workspace(scheduler), runtime | INV-RT-003/004, INV-WS-005, ShardCapacity | ADR-0003, 0018 | `scheduler.scorer.v1`（`PlacementCandidate`）、`ClusterRegistry` | AC-RT-004, AC-NFR-ISO-003, AC-RT-028 | MS-01/02 |
| FR-RT-005 | UC-005 | runtime | INV-RT-005/011 | ADR-0003, 0018 | `CreateInstanceRequest.isolation` | AC-RT-005, AC-RT-016 | MS-01 |
| FR-RT-006 | UC-005 | runtime | INV-RT-007/008 | ADR-0001, 0016 | `SupervisorSpec`、`SupervisorService.Register` | AC-RT-006, AC-RT-013 | MS-01 |
| FR-RT-007 | UC-005 | runtime | RegistryCredential | — | `RegistryCredentialService`（按 scope 判定权限，0.3.8） | AC-RT-007, AC-TEN-023 (8) | MS-01 |
| FR-RT-008 | UC-014 | runtime, workspace, storage | INV-RT-001/002/010 | ADR-0006, 0018 | `RuntimeProvider.ListInstances`/`WatchInstances`、`RuntimeEventSink.OnResync` | AC-RT-008, AC-RT-015, FS-006, FS-012, FS-041（卷见 FR-STO-008） | MS-01 |
| FR-RT-009 | UC-014 | runtime | SM-Cluster | ADR-0018 | `ClusterService.DrainCluster`（只写 Cluster 与 Shard，0.3.8）/`DecommissionCluster` | AC-RT-009, AC-RT-021 | MS-02 |
| FR-RT-010 | — | runtime | WorkspaceClass.extendedResources | — | `ResourceSpec.extended` | **缺 AC（P2）** | MS-03 |
| FR-RT-011 | — | runtime | Capabilities（scopedManagement=false） | ADR-0001, 0018 | `RuntimeProvider`（docker 实现） | AC-RT-011 | MS-02 |
| FR-RT-012 | UC-003, 014 | runtime | Shard.agentConnectivity, SMR-02 | ADR-0001, 0018 | `RuntimeAgentService.Connect` | AC-RT-012, FS-001 | MS-01 |
| FR-RT-013 | UC-003, 014, 018 | runtime, identity, workspace | Shard（Agent 字段）, ServiceIdentity(AGENT→shardId), INV-RT-009, INV-IAM-006 | ADR-0018 | `RuntimeAgentService.Connect`（`Hello`/epoch）、`RuntimeProvider.AcquireLeadership`、`ClusterService.RotateShardAgentCredential` | AC-RT-014, AC-RT-019, AC-RT-022, AC-RT-024, AC-RT-025, AC-INV-RT-002, FS-002, FS-035~039 | MS-01（P0）/MS-02（备用）/MS-03（多 Shard） |
| FR-RT-014 | UC-003, 017 | runtime, storage | Shard.providerScope, OWN-13, INV-RT-010/011 | ADR-0018 | `RuntimeProvider.Configure`/`ListUnownedObjects`、`ClusterService.CreateShard` | AC-RT-003, AC-RT-015, AC-RT-016, FS-040, FS-041, FS-043 | MS-01 |
| FR-RT-015 | UC-026 | runtime, workspace | SM-Shard（DRAINING、强制退役）, SMR-09, T24 | ADR-0018 | `ClusterService.DrainShard`（只写 Shard，0.3.8）/`ForceDecommissionShard`、`ShardLossHandler`（回调接口） | AC-RT-018, FS-044 | MS-03 |
| FR-RT-016 | UC-014 | runtime, workspace | SM-Cluster、SMR-05/09、T24/T25 | ADR-0018（补充 0.3.6、0.3.7）, ADR-0020 | `ClusterService.ForceDecommissionCluster`、`ShardLossHandler`（回调接口） | AC-RT-020, AC-OBS-010, FS-022 | MS-01 |
| FR-NET-001 | UC-005 | gateway | Shard.workspaceDomain | ADR-0005, 0011 | `GatewayService.WatchRoutes` | AC-NET-001 | MS-01 |
| FR-NET-002 | — | gateway | Shard.pathHost | ADR-0005, 0011, 0021 | `GatewayService.GetShardConfig` | AC-NET-002, AC-NET-014 | MS-02 |
| FR-NET-003 | UC-005, 009 | gateway, identity, tenancy | INV-WS-010, INV-WS-013 | ADR-0005, 0009, 0012, 0021 | `/auth/workspace-access`、`GatewayService.ExchangeToken`、`WorkspaceAccessDecider`、`WorkspaceAccessIssuer`（gateway 模块，0.3.8） | AC-NET-003, AC-WS-009, AC-NET-014 | MS-01 |
| FR-NET-004 | UC-009 | gateway, workspace | C-016, INV-WS-013 | ADR-0012 | Gateway 入口行为契约（gateway interfaces §1） | AC-NET-004 | MS-01 |
| FR-NET-005 | UC-010 | gateway, runtime(supervisor) | Shard.sshHost | ADR-0005, 0011 | `GatewayService.LookupSSHKey`/`AuthorizeWorkspaceAccess` | AC-NET-005 | MS-01 |
| FR-NET-006 | UC-010 | gateway, CLI | — | ADR-0005 | `/_idk/tunnel` | AC-NET-006 | MS-02 |
| FR-NET-007 | UC-003 | gateway | — | ADR-0005 | Gateway 配置 `tls` | AC-NET-007 | MS-01 |
| FR-NET-008 | UC-003 | gateway, runtime | Shard.gatewayMode, INV-IAM-006（隧道按 Shard） | ADR-0001, 0005, 0011, 0018 | `TunnelService.Open` | AC-NET-008, AC-NET-011, FS-025 | MS-01/02 |
| FR-NET-009 | — | gateway | — | — | Gateway 配置 `limits` | AC-NET-009 | MS-02 |
| FR-NET-010 | UC-005 | gateway | — | ADR-0005 | `GatewayService.WatchRoutes`（本地缓存） | AC-NET-010, FS-013 | MS-01 |
| FR-NET-011 | UC-003, 005 | runtime（Shard 所有者）, gateway, workspace(scheduler), identity | Shard, SM-Shard, OWN-13, INV-WS-014, INV-IAM-006 | ADR-0011, 0018 | `ClusterService.CreateShard`、`GatewayService.GetShardConfig` | AC-NET-011, FS-028 | MS-01（default）/MS-03（多 Shard，OQ-045） |
| FR-NET-012 | —（技术） | gateway, observability | — | — | `RedactAttr`、字段名常量（observability 库） | AC-NET-012 | MS-01 |
| FR-NET-013 | UC-009 | gateway | INV-WS-013（访问需认证，非隔离） | ADR-0005（待重审） | Gateway 入口行为契约（gateway interfaces §1、spec §5.10） | AC-NET-013（依赖 OQ-054） | 随 OQ-054（默认 MS-02） |
| FR-STO-001 | UC-005 | storage, runtime | Volume, INV-STO-001 | ADR-0001 | `RuntimeProvider.CreateVolume`、`VolumeRegistry` | AC-STO-001 | MS-01 |
| FR-STO-002 | UC-008 | storage, runtime | Snapshot | — | `RuntimeProvider.ExecSnapshot`、`SnapshotStore.PresignUpload` | AC-STO-002 | MS-02 |
| FR-STO-003 | UC-020 | storage, workspace | INV-WS-007 | — | `RuntimeProvider.RestoreVolume` | AC-STO-003 | MS-02 |
| FR-STO-004 | UC-017 | storage, plugin-framework | SnapshotStore | ADR-0007 | `idekube.plugin.snapshotstore.v1.SnapshotStore` | AC-STO-004 | MS-02 |
| FR-STO-005 | UC-016 | storage | INV-STO-003 | — | `SnapshotStore.List`/`Delete` | AC-STO-005 | MS-02 |
| FR-STO-006 | UC-011 | storage, observability | UsageRecord | — | `StorageUsageService` | AC-STO-006 | MS-02 |
| FR-STO-007 | — | storage | — | — | `PutMeta.sse` | AC-STO-007（含归档原子性） | MS-02 |
| FR-STO-008 | —（技术） | storage, runtime | OrphanVolume（+shardId）, SM-OrphanVolume, INV-STO-005, INV-RT-010 | ADR-0006, 0018（按 Shard 租约） | `OrphanVolumeAdminService`、`OrphanVolumeGC`、`WorkspaceReader`（回调接口） | AC-STO-008, AC-RT-008, FS-012 | MS-01/MS-02（删除前保存） |
| FR-SCM-001 | UC-005 | scm | SCMConnection | ADR-0007 | `idekube.plugin.scm.v1.SCMProvider` | AC-SCM-001 | MS-01 |
| FR-SCM-002 | UC-005 | scm, runtime(supervisor) | SCMAuthorization | — | `SCMAuthorizationService`、`SCMProvider.GetGitCredential` | AC-SCM-002, FS-017 | MS-01 |
| FR-SCM-003 | UC-030 | scm | Project | — | `ProjectService` | AC-SCM-003 | MS-01 |
| FR-SCM-004 | UC-005 | scm | StartContext | — | `ContextService.ResolveContext`、`SCMProvider.ParseContextURL` | AC-SCM-004 | MS-01 |
| FR-SCM-005 | — | scm | — | — | `SCMProvider.RegisterWebhook`/`ParseWebhook` | AC-SCM-005 | MS-02 |
| FR-SCM-006 | — | scm | DeployKey | — | `DeployKeyService` | AC-SCM-006 | MS-02 |
| FR-OBS-001 | UC-012 | observability | AuditEvent, INV-OBS-001/002 | ADR-0004, 0014 | `Auditor`、`audit_outbox` | AC-OBS-001, FS-018 | MS-01 |
| FR-OBS-002 | —（技术） | 全部 | — | — | `/metrics`、`Metrics()` | AC-OBS-002 | MS-01 |
| FR-OBS-003 | 全部（横切，0.3.7 补标） | 全部 | — | — | `Logger`、`RedactAttr` | AC-OBS-003, AC-NET-012（共享字段与脱敏） | MS-01 |
| FR-OBS-004 | — | 全部 | — | ADR-0001 | `Tracer` | AC-OBS-004 | MS-02 |
| FR-OBS-005 | UC-011 | observability | UsageRecord, INV-OBS-004 | — | `UsageService`、`UsageRecorder` | AC-OBS-005 | MS-02 |
| FR-OBS-006 | UC-012 | observability | — | ADR-0009 | `AuditService` | AC-OBS-006 | MS-02 |
| FR-OBS-007 | UC-001, 018 | 全部 | — | — | `/healthz`、`/readyz` | AC-OBS-007 | MS-01 |
| FR-OBS-008 | UC-007 | observability, workspace | — | ADR-0007 | `notify.notifier.v1`、`IDENotificationQueue`（workspace） | AC-OBS-008 | MS-01/02 |
| FR-OBS-009 | UC-005, 012 | observability, gateway | INV-OBS-005 | ADR-0014 | `LocalAuditLog`、`GatewayService.ReportAuditEvents` | AC-OBS-009, AC-ADM-008, FS-013, FS-030 | MS-01 |
| FR-OBS-010 | UC-002, 013, 014, 026 | observability（服务部分）, identity, workspace | NotificationRule、`notification_deliveries` | ADR-0020（补充 0.3.7/0.3.8）, ADR-0017（补充 0.3.7/0.3.8） | `notify.notifier.v1`（内置 `email`）、`UserDirectory.VerifiedEmail`、`NotificationAdminService`（含 `ListDeliveries`）、`notification_consumer_cursor` | AC-OBS-010, AC-RT-020, AC-RT-021, AC-IAM-003, AC-IAM-016, FS-053 | MS-01 |
| FR-PLG-001 | UC-017 | plugin-framework | ExtensionPoint | ADR-0007 | `PluginInfo`、`Point` | AC-PLG-001 | MS-01 |
| FR-PLG-002 | —（技术） | plugin-framework, 各进程组装层 | INV-PLG-001/002 | ADR-0007, 0015 | `Point.Register`/`Build` | AC-PLG-002, AC-PLG-007 | MS-01 |
| FR-PLG-003 | UC-013, 017 | plugin-framework | SM-Plugin | ADR-0007 | `PluginInfo.Describe`（握手） | AC-PLG-003 | MS-02 |
| FR-PLG-004 | UC-017 | plugin-framework | — | ADR-0007 | 配置 `plugins:` | AC-PLG-004 | MS-01 |
| FR-PLG-005 | UC-013 | plugin-framework | INV-PLG-002/003 | ADR-0007 | `PluginInfo.Health` | AC-PLG-005, FS-019 | MS-02 |
| FR-PLG-006 | UC-017 | plugin-framework | — | ADR-0007 | `pkg/plugin/sdk`、`idekube plugin conformance` | AC-PLG-006 | MS-02 |
| FR-ADM-001 | UC-001 | 全部 | — | — | `idekube-platform config validate` | AC-ADM-001 | MS-01 |
| FR-ADM-002 | UC-028 | workspace | WorkspaceClass | — | `WorkspaceClassService` | AC-ADM-002 | MS-01 |
| FR-ADM-003 | UC-004, 011 | tenancy | platform_policies | — | `PlatformAdminService` | AC-ADM-003 | MS-01 |
| FR-ADM-004 | 全部 | console | — | ADR-0008 | 公共 API（Connect） | AC-ADM-004 | MS-01/02 |
| FR-ADM-005 | UC-010 | CLI | — | ADR-0008 | `idekube` CLI | AC-ADM-005 | MS-01 |
| FR-ADM-006 | UC-015, 024 | identity, tenancy | SM-User, User, INV-TEN-017 | ADR-0017 | `UserAdminService` | AC-ADM-006, AC-TEN-021/022 | MS-01（platform-admin 执行）/MS-03（委派） |
| FR-ADM-007 | UC-018 | 全部 | — | ADR-0004, 0019 | `idekube-platform migrate` | AC-ADM-007, AC-ADM-009 | MS-01（P0）/MS-02（N-1） |
| FR-ADM-008 | UC-018, UC-027 | 全部（`idekube-platform`）、observability | AuditEvent（actor `OPERATOR`） | ADR-0014（补充）, ADR-0019（补充） | `idekube-platform migrate`/`admin keys rotate`/`admin preflight`、`LocalAuditLog` | AC-ADM-008 | MS-01 |

## 3. 非功能需求 → 架构 → 验收/失败场景

> 0.3.6：逐条列出，不再用区间合并（PR-023）；缺少 AC 的标注"**缺 AC**"。

| NFR | 优先级 / 里程碑 | ADR / 机制 | AC / FS |
|---|---|---|---|
| NFR-SCA-001 | P0（多副本）MS-01 / P1（PT）MS-02 | ADR-0004、0006、0011、0014、0018 | AC-NFR-SCA-001 |
| NFR-SCA-002 | P1 / MS-03 | ADR-0006 | AC-NFR-SCA-002 |
| NFR-SCA-003 | P1 / MS-02 | ADR-0008 | AC-NFR-SCA-003 |
| NFR-SCA-004 | P1 / MS-02 | ADR-0005 | AC-NFR-SCA-004 |
| NFR-SCA-005 | P2 / MS-03 | ADR-0003（team_id 前导索引） | RV |
| NFR-SCA-006 | P2 / MS-03 | ADR-0018 §6、A-013 | AC-NFR-SCA-006 |
| NFR-AVL-001 | P1 / MS-02 | 部署文档、observability §6 | AC-NFR-AVL-001 |
| NFR-AVL-002 | P0 / MS-01 | ADR-0005（缓存）、ADR-0014（降级期审计） | AC-NET-010、AC-OBS-009、FS-013 |
| NFR-AVL-003 | P0 / MS-01 | ADR-0001、0018 | AC-RT-012、AC-RT-017、FS-001、FS-034 |
| NFR-AVL-004 | P1 / MS-02 | ADR-0004、0006 | AC-NFR-AVL-004 |
| NFR-AVL-005 | P0 / MS-01 | ADR-0006（幂等） | AC-NFR-AVL-005、FS-008 |
| NFR-AVL-006 | P0 / MS-01 | INV-WS-007 | AC-NFR-AVL-006（MS-01）、AC-STO-007（归档原子性，MS-02）、FS-010 |
| NFR-AVL-007 | P0 / MS-01 | INV-WS-008、state-machines §1.5 | AC-NFR-AVL-007、AC-WS-024、FS-004 |
| NFR-AVL-008 | P1 / MS-02 | ADR-0018 §4/§5 与补充 §1、INV-RT-009 | AC-RT-014、AC-RT-024、AC-NFR-AVL-008、FS-002、FS-035、FS-038、FS-039 |
| NFR-SEC-001 | P0 / MS-01 | system-context §3、FR-NET-007 | AC-NFR-SEC-001（依赖 OQ-033 默认值） |
| NFR-SEC-002 | P0 / MS-01 | 信封加密、KeyProvider、Helm `maxUnavailable: 0` + 启动中进程 fail-closed（ADR-0019 补充 0.3.7） | AC-NFR-SEC-002、FS-047 |
| NFR-SEC-003 | P0 / MS-01 | ADR-0009、ADR-0017（含补充） | AC-TEN-003、AC-TEN-020、AC-TEN-021、AC-TEN-023、AC-NET-003 |
| NFR-SEC-004 | P0 / MS-01 | ADR-0003、runtime §5.2 | AC-NFR-SEC-004、AC-RT-005、AC-RT-027 |
| NFR-SEC-005 | P0 / MS-01 | identity spec、ADR-0011/0018（按 Shard 的凭据与轮换协议）、INV-IAM-007 | AC-IAM-012、AC-NET-011、AC-RT-019、AC-RT-025、AC-WS-009 |
| NFR-SEC-006 | P1 / MS-02 | 发布流程 | AC-NFR-SEC-006 |
| NFR-SEC-007 | P1 / MS-02 | identity/gateway 限流 | AC-NFR-SEC-007 |
| NFR-SEC-008 | P0 / MS-01 | observability 脱敏 | AC-OBS-003 |
| NFR-SEC-009 | P0 / MS-01 | ADR-0005（cookie 作用域；工作空间之间的隔离不在本 NFR，见 FR-NET-013）、ADR-0021（控制台与工作空间入口不重叠，0.3.8）、INV-IAM-008 | AC-NFR-SEC-009、AC-NET-003、AC-NET-014、FS-052 |
| NFR-SEC-010 | P0 / MS-01 | runtime spec §5.2/§5.3、data-flow §2、storage spec §5.1、ADR-0016 | AC-NFR-SEC-010、AC-RT-013、AC-SCM-002、AC-WS-008、FS-031 |
| NFR-SEC-011 | P0 / MS-01 | ADR-0018 §11、runtime spec §5.2（下限待 OQ-044） | AC-NFR-SEC-011、AC-RT-019 |
| NFR-OBS-001 | P0 / MS-01 | observability §6 | AC-NFR-OBS-001 |
| NFR-OBS-002 | P0 / MS-01 | observability §3（Logging、Tracing） | AC-NFR-OBS-002 |
| NFR-OBS-003 | P0 / MS-01 | ADR-0014 | AC-OBS-001、AC-OBS-009、AC-ADM-008 |
| NFR-OBS-004 | P1 / MS-02 | 状态订阅 | AC-WS-010 |
| NFR-OBS-005 | P1 / MS-02 | observability §6（数据面 SLI） | AC-NFR-OBS-005（目标值待 OQ-059） |
| NFR-ISO-001 | P0 / MS-01 | ADR-0003、ADR-0020（`db.TenantScope`） | AC-NFR-ISO-001 |
| NFR-ISO-002 | P0 / MS-01 | tenancy §5.2 | AC-TEN-006、FS-007 |
| NFR-ISO-003 | P1 / MS-02 | ADR-0003（补充 0.3.7、0.3.8：删除 `dedicated-cluster`）、ADR-0018 §10 与补充 0.3.8 §3 | AC-NFR-ISO-003、AC-RT-016、FS-043 |
| NFR-ISO-004 | P1 / MS-02 | gateway 限流、class limits、API 限流 | AC-NFR-ISO-004、AC-NET-009 |
| NFR-PERF-001 | P0 / MS-01 | — | AC-NFR-PERF-001 |
| NFR-PERF-002 | P0 / MS-01 | — | AC-NFR-PERF-002 |
| NFR-PERF-003 | P1 / MS-02 | — | AC-NFR-PERF-003 |
| NFR-PERF-004 | P1 / MS-02 | ADR-0005 | AC-NFR-PERF-004 |
| NFR-PERF-005 | P1 / MS-02 | — | AC-NFR-PERF-005 |
| NFR-PERF-006 | P1 / MS-02 | — | AC-NFR-PERF-006 |
| NFR-OPS-001 | P0 / MS-01（Helm + 二进制）、P1 / MS-02（Compose） | ADR-0019 | AC-NFR-OPS-001（MS-01：Helm 与单二进制安装后 UC-005 冒烟；MS-02：Compose 与 `make dev-up` 计时；0.3.7 补齐，PR-033） |
| NFR-OPS-002 | P0 / MS-01 | ADR-0019 | AC-ADM-001 |
| NFR-OPS-003 | P0 / MS-01 | ADR-0019 | AC-ADM-009、AC-ADM-007 |
| NFR-OPS-004 | P1 / MS-02 | 备份恢复指南；RPO/RTO 待 OQ-053 | AC-NFR-OPS-004（部分，依赖 OQ-053）、FS-051 |
| NFR-OPS-005 | P1 / MS-02 | ADR-0018（补充 §3）；0.3.8 更正：Supervisor 不与控制面通信 | AC-NFR-OPS-005、AC-RT-026 |
| NFR-OPS-006 | P0 / MS-01 | ADR-0006 | AC-NFR-OPS-006（MS-02 的 100 次演练）、AC-NFR-AVL-005（MS-01） |
| NFR-OPS-007 | P1 / MS-02 | — | AC-NFR-OPS-007 |
| NFR-PORT-001 | P0 / MS-01 | ADR-0007 | AC-NFR-PORT-001 |
| NFR-PORT-002 | P1 / MS-02（文档）MS-03（验证） | — | AC-NFR-PORT-002 |
| NFR-PORT-003 | P1 / MS-02 | — | AC-NFR-PORT-003 |
| NFR-PORT-004 | P0 / MS-01（标准 K8s）、P3（OpenShift） | ADR-0001 | AC-RT-002（OpenShift 无 AC，OQ-023） |
| NFR-PORT-005 | P0 / MS-01 | — | AC-NFR-PORT-005 |

## 4. 不变量 → 执行位置 → 验收

| INV 组 | 执行位置（子系统） | AC |
|---|---|---|
| INV-TEN-* | tenancy（DB 约束 + Reserve 事务 + 树操作事务 + 映射同步（含移除安全阀，INV-TEN-018）+ 授权判定 + 授予上界（含配置型授予）+ 平台管理员守卫） | AC-INV-TEN-001, AC-INV-TEN-002, AC-INV-TEN-003, AC-INV-TEN-004, AC-TEN-004/006/010/013/015/018/021/023, AC-IAM-009, AC-IAM-015, AC-IAM-017 |
| INV-IAM-* | identity；INV-IAM-006 的 Gateway 部分由 gateway 子系统的 GatewayService 与 TunnelService 鉴权执行，Agent 部分由 runtime 的 Agent Endpoint 执行（0.3.4）；INV-IAM-007 由签发端点（tenancy `WorkspaceAccessScope`）与 Gateway 端口策略执行（0.3.6）；INV-IAM-008 由 runtime 的 Shard 写入校验、server/Gateway 的启动校验与 Gateway 转发管线执行（0.3.8） | AC-INV-IAM-001, AC-IAM-012, AC-NET-011, AC-NET-014, AC-RT-019, AC-WS-009, AC-TEN-022, AC-TEN-024 |
| INV-WS-* | workspace（Reconciler 守卫 + DB 部分唯一索引 + Shard 绑定双向守卫 + 按 Shard 的累计失联顺延）、gateway（INV-WS-013 无匿名旁路） | AC-INV-WS-001, AC-WS-012, AC-WS-021, AC-NET-004, AC-NET-011, AC-RT-017 |
| INV-RT-* | runtime（Resync）+ workspace Scheduler；INV-RT-007/008 由 Agent、Provider 与一致性测试执行；INV-RT-009 由本地选主 + `shard_leases` epoch 执行；INV-RT-012 由获取语句的 `GREATEST` 规则执行（0.3.6）；INV-RT-010/011 由 Provider 前置条件、控制面全局 ID 查找与一致性测试执行（0.3.4） | AC-INV-RT-001, AC-INV-RT-002, AC-RT-005/008/013~016/019/024, AC-NFR-SEC-010 |
| INV-STO-* | storage（含孤儿卷 GC） | AC-INV-STO-001, AC-STO-005, AC-STO-008 |
| INV-OBS-* | observability（中间件、本地审计文件库）、gateway（INV-OBS-005） | AC-INV-OBS-001, AC-OBS-009 |
| INV-PLG-* | plugin-framework（`Point` + 生成装饰器）+ CI | AC-INV-PLG-001, AC-PLG-007 |

## 5. 用例 → 失败场景覆盖

| UC | 相关 FS |
|---|---|
| UC-002 | FS-032, FS-049 |
| UC-003 | FS-002, FS-040, FS-045, FS-052 |
| UC-005 | FS-003, 004, 007, 008, 017, 028, 030, 031, 046, 047 |
| UC-006 | FS-009, 048 |
| UC-007 | FS-005 |
| UC-008 | FS-015, 016 |
| UC-011 | FS-007, 023 |
| UC-013 | FS-019, 020 |
| UC-014 | FS-001, 011, 012, 022, 024, 025, 034~038, 041, 042, 048, 051, 053 |
| UC-015 | FS-014 |
| UC-016 | FS-012 |
| UC-018 | FS-008, 021, 039, 045, 047, 050 |
| UC-027 | FS-013 |
| UC-020 | FS-010, FS-054 |
| UC-021 | FS-027 |
| UC-022 | FS-026 |
| UC-023 | FS-029, 049 |
| UC-024 | FS-032 |
| UC-025 | FS-033 |
| UC-026 | FS-044, FS-054 |

## 5.1 0.2.0 变更影响（OQ-003 / OQ-006 / OQ-022 裁决）

| 变更 | 受影响 ID |
|---|---|
| Team 嵌套（OQ-003） | G-005, NG-008, FR-TEN-013~019, UC-021/022, Team 实体/OWN-10~12, SM-Team, INV-TEN-009~013, ADR-0003(部分 superseded), ADR-0009(补充), ADR-0010(新), tenancy spec/interfaces, AC-TEN-013~019, AC-INV-TEN-002, FS-026/027, MS-01/02/03 范围, T-TEN-07~10 |
| 规模确认（OQ-006） | A-002 → C-015, NFR-SCA-002 来源, ADR-0004 Revisit Trigger |
| 实施方式为 AI 代理（OQ-022） | milestones.md（移除时长/人力）, implementation-plan.md（粒度等级、代理约定、任务卡要素） |

## 5.2 0.3.0 变更影响（README §5 OQ 批注裁决）

| 变更 | 受影响 ID |
|---|---|
| 按默认定稿：OQ-001/005/007/008/009/017/020/025/026/027 | C-001（并入 A-001）、NG-011、FR-RT-004、OWN-07、FR-TEN-008/013/014/018、FR-WS-004、UC-005、UC-014、FS-001、SM-Team、ADR-0009/0010（补充）、tenancy spec §13、workspace spec §9 |
| 无匿名公开端口（OQ-010） | C-016（新）、G-007、FR-WS-009、FR-NET-003/004、FR-TEN-008（删 allowPublicPorts）、PortExposure、INV-WS-013（新）、ADR-0012（新）、ADR-0005（部分 superseded）、gateway/workspace/tenancy spec 与 interfaces、system-context、data-flow §3、UC-009、AC-WS-009、AC-NET-004、T-NET-03/09 |
| IdP 单向同步、不做 SCIM（OQ-011） | NG-012（新）、A-008、FR-IAM-009（改写）、FR-IAM-014（新）、Identity/IdentityProvider/Membership、SM-User、INV-TEN-014（新）、ADR-0013（新）、ADR-0002（部分 superseded）、ADR-0007（补充）、identity/tenancy/plugin-framework spec 与 interfaces、data-flow §1/§9、UC-002、UC-023（新）、AC-IAM-009、AC-IAM-014（新）、AC-INV-TEN-003（新）、FS-029（新）、T-IAM-09/10/11、T-TEN-12、OQ-029/030（新） |
| 自动停止默认 2 h（OQ-012） | FR-TEN-008、FR-WS-003、UC-007、tenancy spec §6、workspace spec §5.3、AC-WS-003、A-012 |
| name 可任意编辑、以 ULID 寻址（OQ-013） | FR-WS-022（新）、FR-TEN-003（补 `workspace.update`）、Workspace 实体、workspace spec §4/§10 与 interfaces（删 `WORKSPACE_NAME_TAKEN`）、AC-WS-022（新）、ADR-0009（补充） |
| 每 Cluster 多 Shard、每 Shard 一个 Gateway（OQ-015） | G-007、FR-NET-001/002/005/008（改写）、FR-NET-011（新）、FR-RT-003、Shard 实体、OWN-13、SM-Shard（新）、INV-WS-014（新）、INV-IAM-006、ADR-0011（新）、ADR-0005（部分 superseded）、architecture/system-context/data-flow、runtime/gateway/workspace/identity spec 与 interfaces、NFR-SCA-001/004、NFR-SEC-005、UC-003、AC-NET-011（新）、FS-028（新）、T-RT-02/13、T-NET-10/11、T-WS-05、A-011、OQ-028（新） |
| 审计 fail-closed + 多层 Sink + 本地审计文件（OQ-019） | C-008、FR-OBS-001（改写）、FR-OBS-009（新）、NFR-OBS-003、NFR-AVL-002、NFR-SCA-001、INV-OBS-005（新）、ADR-0014（新）、ADR-0004（补充）、observability/gateway spec 与 interfaces、data-flow §7、AC-OBS-001、AC-OBS-009（新）、FS-013/018、FS-030（新）、T-BASE-06、T-NET-12、OQ-031（新） |
| 孤儿卷定期 GC（OQ-021） | FR-RT-008、FR-STO-008（新）、OrphanVolume 实体、OWN-14、SM-OrphanVolume（新）、INV-STO-003（改）、INV-STO-005（新）、runtime/storage spec 与 interfaces、data-flow §10、AC-RT-008、AC-STO-005、AC-STO-008（新）、FS-012（改写，严重度 MEDIUM → HIGH）、T-RT-05f、T-STO-05/06/07 |
| OpenShift 移出 MS-01/MS-02（OQ-023） | C-003、NFR-PORT-004、milestones（远期 P3）、implementation-plan 风险登记 |
| 前端 Vue 3（OQ-024） | architecture.md §8、implementation-plan §3 与 T-UI-01 |
| 与上述裁决无关的一致性修正 | system-prd §1.2（Organization 表述与 NG-008 对齐）；FR-NET-003（控制台会话 cookie 不作用于工作空间域，与 ADR-0005 A1/A2 对齐）；identity interfaces `iam.user.logged_in`（组映射改为登录事务内同步调用，与 identity spec 一致）；UC-009 审计 action 名与 gateway spec 对齐；mermaid 渲染修复：domain-model 限界上下文图子图 ID 与节点重名、data-flow 时序图消息中的 ASCII 分号、identity/runtime/gateway 流程图中含括号的未加引号标签（全部 35 个图经 mermaid 11 解析通过） |

## 5.3 0.3.1 变更影响（用户对 AGENTS.md 冲突的裁决）

| 变更 | 受影响 ID |
|---|---|
| 通配 DNS 兜底保持、对外仅 HTTPS | NFR-SEC-001（补充 TLS 终止位置说明）、gateway spec §6 注释；C-007、FR-NET-002、ADR-0005、ADR-0011 不变 |
| Go 版本固定 1.27 | C-012（确认）、A-003（并入 C-012）、architecture §8 |
| 项目命名 idekube-project | plugin-framework spec §8（SDK 模块路径）、runtime spec §6（镜像）、architecture §3（镜像仓库约定） |
| 插件在组装层显式注册、包装一视同仁 | ADR-0015（新）、ADR-0007（补充）、FR-PLG-002、INV-PLG-002、plugin-framework spec §5/§6/§10 与 interfaces §1/§7、architecture §5/§7/§8、AC-PLG-007（新）、AC-INV-PLG-001、T-BASE-07、T-PLG-02 |
| 日志统一 log/slog，Gateway 运维访问日志 | FR-OBS-003、FR-NET-012（新）、observability spec/interfaces、gateway spec §5.9（新）/§6/§9/§10/§11、AC-NET-012（新）、T-NET-13（新） |
| 机密不随意保存 | NFR-SEC-010（新）、INV-RT-007（新）、INV-IAM-004、FR-WS-008、data-flow §2、runtime spec/interfaces（删除 `instance_token_ref` 与 Register 中的 token，新增 `VerifyInstancePeer`、`agent_ca_bundle`）、storage spec §5.1、gateway spec §8（删除本地路由快照）、workspace spec §4（幂等缓存）、plugin-framework spec §5（插件令牌经 stdin）、AC-NFR-SEC-010（新）、T-RT-04/05/06、OQ-032（新） |

## 5.4 0.3.2 变更影响（用户对 0.3.1 待定项的裁决）

| 变更 | 受影响 ID |
|---|---|
| OQ-032 decided：实例身份改用 K8s 投射 ServiceAccount token + TokenReview | ADR-0016（新）、NFR-SEC-010（补 (5)）、INV-RT-008（新）、runtime spec §5.2/§5.3/§6/§9/§11/§12 与 interfaces（`VerifyInstancePeer` 改为基于 `identity_proof`，删除 `peer_address`；`SupervisorRegisterRequest.identity_proof`）、FR-RT-011、data-flow §2、AC-RT-002、AC-RT-013（新）、AC-NFR-SEC-010、FS-031（新）、T-RT-04/05/06 |
| Agent 长期凭据存于 K8s Secret（用户接受） | runtime spec §4（去除 [Assumption]） |
| Gateway 待定项登记为 deferred | OQ-033、OQ-034、OQ-035（新，deferred）；NFR-SEC-001、FR-NET-012 只加引用，Gateway 设计未改 |

## 5.5 0.3.3 变更影响（权限模型 v2，ADR-0017）

| 变更 | 受影响 ID |
|---|---|
| 基础角色 + 附加角色绑定 + 平台角色绑定，权限并集（Q2） | G-005、FR-TEN-005/014、FR-TEN-021（新）、Role/RoleBinding（新）/Membership、PlatformRoleBinding（deprecated）、OWN-15（新）、INV-TEN-013（改写）、INV-TEN-015（新）、ADR-0017（新）、ADR-0009/0010（部分 superseded）、tenancy spec §1/§3/§4/§5.1/§9~§11 与 interfaces、gateway interfaces（JWT `roles`）、identity interfaces（`AccessSnapshot`）、data-flow §1、architecture §授权、AC-TEN-005/014/021、AC-INV-TEN-002/004 |
| 平台权限目录与职能委派（Q1、HR/运维场景） | FR-TEN-004（改写）、FR-TEN-020/022（新）、FR-IAM-004/006、FR-ADM-006（改写）、NFR-SEC-003、NFR-ISO-001、INV-TEN-008/016/017、R-PA/R-TA（改写）、R-PUA/R-PWO/R-TWO（新）、UC-015（改写）、UC-024/025（新）、全部子系统 interfaces 的权限注解、identity spec/interfaces（`UpdateUser`、删除 `GrantPlatformRole`）、tenancy `RoleBindingService`/`GrantGuard`、AC-TEN-003/004/020/022、AC-ADM-006 |
| 自定义角色在平台目录定义（Q3、OQ-036） | FR-TEN-009（改写）、A-012、tenancy spec §5.5/§5.6、AC-TEN-009（新）、FS-033（新） |
| IdP 组映射到附加角色与平台角色（Q4、OQ-039） | FR-IAM-009（扩展）、IdentityProvider、INV-TEN-014（扩展）、ADR-0013（决策 3 扩展）、identity spec §4/§6、tenancy spec §5.4 与 `MappingSyncer`（改由调用方传入映射）、data-flow §1/§9、AC-IAM-015（新）、FS-032（新） |
| 接管类操作不可委派、`primaryEmail` 约束（OQ-038、OQ-040） | FR-TEN-020、FR-ADM-006、User 实体、identity interfaces（`IAM_PRIMARY_EMAIL_NOT_LINKED`）、AC-ADM-006 |
| 里程碑切分（Q3） | milestones MS-01/MS-03、implementation-plan T-TEN-01/03/12/13/14/15、T-IAM-08/12/13 |

## 5.6 0.3.4 变更影响（Shard 统一分区，ADR-0018；用户裁决 OQ-041~043，OQ-044 deferred）

| 变更 | 受影响 ID |
|---|---|
| Shard 为 Cluster 的统一分区单元（一个 Provider 作用域 = 一个 namespace + 一组 Agent + 一个 Gateway） | ADR-0018（新）、ADR-0001（决策 4/5 部分 superseded）、ADR-0011（决策 1 扩展、决策 2/7 superseded、补充）、G-004/G-007、C-015（影响列澄清，OQ-050）、C-004 推论、A-013（新）、FR-RT-003/004/011/013（新）/014（新）、FR-NET-008/011、Cluster/Shard/ShardCapacity（原 ClusterCapacity）/Volume/OrphanVolume 实体、OWN-13、SM-Cluster（生命周期与派生健康分离）、SM-Shard（DRAINING、强制退役）、SMR-05/08（新）/09（新）、INV-RT-003/004/009（新）/010（新）、INV-WS-005/014（双向）、runtime spec/interfaces（全面）、architecture §2/§3/§6/§10、system-context、data-flow §2/§5/§10、UC-003/017/018 |
| 每 Shard 一组主备 Agent（备用可关闭，本地选主）与单一 Shard 流租约 + epoch | FR-RT-013、NFR-AVL-008（新）、INV-RT-009、ADR-0006（决策 2 superseded、补充）、runtime spec §4/§5.1/§5.5/§8/§10、data-flow §5、AC-RT-014/019（新）、AC-NFR-AVL-008（新）、AC-INV-RT-002（新）、FS-002（改写）、FS-035~039（新）、T-RT-03/04/14（新） |
| 按 Shard 的所有权与删除安全 | FR-RT-008/014、FR-STO-008、INV-RT-010、INV-STO-005、storage spec §5.5、AC-RT-008/015（新）、AC-STO-008、FS-012（改写）、FS-040/041（新）、T-RT-05f、T-STO-06 |
| Agent 凭据与机密下行按 Shard（INV-IAM-006）；实例身份追加 Shard 归属校验 | ServiceIdentity、INV-IAM-006、INV-RT-008、ADR-0016（补充）、identity spec/interfaces、gateway spec/interfaces（TunnelService Hello）、NFR-SEC-005、AC-RT-013/019、AC-NET-011、FS-042（新）、T-IAM-06 |
| 健康、守卫与计时器按 Shard（`AgentUnreachable`/`AGENT_UNAVAILABLE`，术语待 OQ-048） | SM-Workspace T2/T3/T8/T9/T11/T12/T15/T17/T23（新）/T24（新）、state-machines §1.4、SMR-02、INV-WS-001/008、FR-WS-021、NFR-AVL-003、workspace spec/interfaces、domain-model condition 表、UC-006/014、AC-WS-021、AC-RT-012/017（新）、FS-001/034（新） |
| 弱隔离：一个 Shard 一个 namespace，各 Team 共用（OQ-043） | ADR-0003（决策 3 superseded、补充）、ADR-0010（§后果 per-team namespace superseded、补充）、G-005 取舍原则、FR-RT-005、NFR-ISO-003（改写）、INV-RT-005/007/011（新）、NFR-SEC-010 (3)、NFR-SEC-011（新）、system-context §3、runtime spec §5.2、AC-RT-005/016（新）、AC-NFR-ISO-003（新）、AC-NFR-SEC-010/011、FS-043（新）、T-RT-05h、T-RT-09 |
| Shard 排空与强制退役 | FR-RT-015（新）、FR-WS-023（新）、UC-026（新）、SM-Shard、SMR-09、AC-RT-018（新）、FS-044（新）、T-RT-15（新） |
| 规模与里程碑：驱动为 API Server 负载与事件处理（OQ-042）；多 Shard 移至 MS-03（OQ-045） | NFR-SCA-006（新）、A-013、AC-NFR-SCA-006（新）、G-007 优先级、FR-NET-011 优先级、milestones MS-00/01/02/03、implementation-plan T-RT-13/15、T-NET-11、AC-NET-011（多 Shard 移至 MS-03）、FS-045（新） |

## 5.7 0.3.5 变更影响（二进制、子命令、镜像与组件命名，ADR-0019；用户 2026-10-10 批准）

| 变更 | 受影响 ID |
|---|---|
| 控制面单一二进制 `idekube-platform`（server/controller/gateway/all-in-one），agent、supervisor 为独立二进制；组件名不带前缀 | ADR-0019（新）、architecture AP-5（改写）/§2/§3/§5、data-flow §1~§3、identity/tenancy/gateway spec（宿主进程）、AC-PLG-002 |
| 运维子命令按凭据划分 | FR-ADM-007、NFR-OPS-002、AC-ADM-001、AC-RT-011、system-context §4、identity spec §9（`idekube-platform admin keys rotate --revoke-all`）、plugin-framework spec §10、implementation-plan §3 |
| 快照辅助实例并入 supervisor（`idekube-supervisor snapshot`），镜像减为 3 个 | architecture §3（镜像清单）、runtime spec §5.2/§6（删除 Agent 侧独立辅助镜像配置，容器内路径 `/.idekube/bin/idekube-supervisor`）、implementation-plan §3、T-RT-05e、T-RT-06、T-STO-03c；runtime interfaces、ADR-0016 与 storage spec 不变 |
| 官方外部插件命名 `idekube-plugin-<point>-<impl>` | plugin-framework spec §5/§7 |
| 不受影响（依赖 OQ-047） | NFR-OPS-001、UC-003 中的 Gateway chart 描述 |

## 5.8 0.3.6 变更影响（2026-10-15 三份评审与用户裁决）

| 变更 | 受影响 ID |
|---|---|
| 信任锚类权限不可委派；IdP 映射写入纳入授予上界；linkByEmail 守卫（用户裁决 1，REL-018/034） | ADR-0017（补充 §A）、FR-TEN-009/020、FR-IAM-003/009、INV-TEN-016、FS-032、AC-TEN-023、AC-IAM-016、AC-INV-TEN-004、data-flow §1、identity spec/interfaces、tenancy spec §5.5 与 interfaces、T-IAM-02、T-TEN-03 |
| team 端口权限与 token scope（用户裁决 2，PR-017/ARCH-032） | ADR-0017（补充 §B）、FR-TEN-003/022、FR-WS-009、FR-NET-003、INV-IAM-007（新）、NFR-SEC-005、identity spec §5、tenancy spec §5.9、gateway spec §5.2 与 interfaces §2/§4、workspace interfaces、data-flow §3、UC-009/025、AC-WS-009、AC-TEN-022、T-NET-03、T-WS-09 |
| Gateway 重审与 Supervisor 复核继续推迟（用户裁决 3，PR-019） | ADR README（待重审）、ADR-0005/0011/0016 状态、ADR-0019（补充：更正"接口不变"）、milestones MS-00/MS-01 依赖表与风险、OQ-054/055（新）；一致性清理：data-flow §2/§6、state-machines T4、domain-model WorkspaceInstance、workspace interfaces §4、identity spec §5、runtime spec §5.2、storage spec §5.1 |
| CRD 决策与 DB RPO/RTO 推迟（用户裁决 4，REL-027/032）；租约语句与 epoch 单调（REL-005） | OQ-053（新）、NFR-OPS-004、FS-051（新）、ADR-0018（补充 §1）、INV-RT-012（新）、FS-021、runtime spec §4/§5.1/§8/§10、data-flow §5、AC-RT-024（新）、T-RT-03b |
| IdP 重新启用后自动解封；批注落地（OQ-019/028/029/030/031） | ADR-0013（补充，改变决策 4）、ADR-0014（补充）、SM-User、FR-IAM-014、FR-OBS-009、User 实体、identity spec、AC-IAM-014/OBS-009、milestones 远期 |
| supervisor 镜像跟随 Agent、兼容窗口、ConfigDrift 只比较本地配置（ARCH-022、REL-030） | ADR-0018（补充 §3）、ADR-0019（补充）、NFR-OPS-005、FR-RT-014、runtime spec/interfaces、FS-046、AC-RT-003/026 |
| Shard/Cluster 强制退役守卫、源集合与恢复来源（PR-018、REL-026、ARCH-029） | FR-RT-009/015/016（新）、SM-Workspace T18/T24/T25（新）、SM-Cluster、SM-Shard、SMR-05/09、FS-022/044、AC-RT-009/018/020/021、UC-014/026、T-RT-10/16 |
| 模块依赖方向（ARCH-020/031） | ADR-0020（新）、architecture §5、tenancy/identity/workspace/runtime/storage interfaces 的回调接口、`idempotency_keys` 归 db、T-BASE-04/07/08 |
| 期望状态单一入口、DB 侧 epoch 条件、Volume 同事务绑定、过渡态出边表（ARCH-023/024/028/030、REL-024/031） | ADR-0006（补充）、state-machines §1.4/§1.5、INV-WS-001/004/008/014、INV-STO-001、data-flow §4、workspace spec、AC-WS-012/021/024 |
| 运维子命令审计、注销唯一 owner、隔离级别规则、价值追溯（PR-021/022/024/025） | FR-ADM-006/008（新）、SM-User、system-prd §2、NFR-ISO-003、FR-TEN-008、INV-RT-004、vision §4/§5（UG-08）、goals G-005、AC-ADM-006/008、AC-NFR-ISO-003 |
| 其余 MEDIUM/LOW（ARCH-025/026/027/033/035/036/038~042，REL-020/021/022/025/028/029/033/036/037，PR-020/023/026/027） | 见评审过程文件 `reviews/review-dispositions-v0.3.6.md`（不随基线提交） |

## 5.9 0.3.7 变更影响（2026-10-16 三份复审与用户裁决）

| 变更 | 受影响 ID |
|---|---|
| Shard 入口字段与 `gatewayMode` 归不可委派的 `cluster.trust.manage`、SSH 入口加 `SHARD_IN_USE` 守卫、邮件收件人限于已验证邮箱、可委派写权限的常设审查（REL-038，解除 BLOCK） | ADR-0017（补充 0.3.7）、FR-TEN-020、INV-TEN-016、FS-032、AC-TEN-023、AC-INV-TEN-004、AC-NET-011、runtime interfaces §4（`UpdateShard`）与 spec §5.4、gateway spec §5.8、domain-model（Shard）、§6.1 |
| 基本邮件通知；Notifier 的运行位置与投递路径（用户裁决 2，PR-029、ARCH-044） | FR-OBS-010（新）、FR-OBS-008、FR-RT-009/015/016、FR-WS-023、ADR-0020（补充 0.3.7）、observability spec/interfaces、workspace spec §4 与 interfaces（`IDENotificationQueue`）、identity interfaces（`UserDirectory`）、plugin-framework spec、system-context、data-flow §11（新）、AC-OBS-008/010（新）、AC-RT-018/020/021、UC-014/026、milestones、T-OBS-02/09（新） |
| 管理操作只写期望状态（用户裁决 3，ARCH-045） | ADR-0018/0006（补充 0.3.7）、SM-Workspace T12/T14/T19/T24/T26（新）与 §1.4、SM-Volume、SMR-01/09、INV-WS-001/014、domain-model（`desiredState = ARCHIVED`、Shard）、data-flow §6/§11、workspace spec §5.1/§5.6 与 interfaces、runtime spec/interfaces、storage interfaces、FR-WS-012、FR-RT-015/016、FS-022/044、AC-RT-018/020、AC-WS-024、AC-INV-WS-001、T-WS-04、T-RT-16 |
| 删除 `dedicated-nodes`；`dedicated-cluster` 的承诺范围与重新校验；`allowedWorkspaceClassIds` 唯一定义（用户裁决 4，PR-032、REL-043） | ADR-0003/0018（补充 0.3.7）、G-005 取舍、FR-TEN-006/008/019、FR-WS-007、FR-RT-004/005、NFR-ISO-003、INV-RT-004、INV-WS-011、domain-model（Quota、TeamSettings、WorkspaceClass、RuntimeProvider、Cluster）、tenancy spec/interfaces（`IsolationCommitments`）、runtime spec/interfaces、workspace spec/interfaces、AC-NFR-ISO-003、UC-017、T-TEN-04、T-WS-05 |
| Team 级环境变量与 Project 配置不是安全边界、受限变量名（用户裁决 5，REL-044） | FR-WS-008、FR-TEN-008、domain-model §7、workspace spec §5.4/§6 与 interfaces、AC-WS-026（新）、T-WS-08 |
| 工作空间之间的浏览器隔离（用户裁决 7，REL-040） | FR-NET-013（新）、FR-NET-002、NFR-SEC-009、data-flow §3、system-context §3、gateway spec §5.10 与 interfaces §1、domain-model §7、AC-NET-013（新）、OQ-054 第 5 项 |
| 其余（REL-039/041/042/045~048、ARCH-043/046~052、PR-033~035；PR-030 推迟、PR-031 下一轮） | 见评审过程文件 `reviews/review-dispositions-v0.3.7.md`（不随基线提交） |

## 5.10 0.3.8 变更影响（2026-10-17 三份复审与用户裁决）

| 变更 | 受影响 ID |
|---|---|
| 控制台与工作空间入口不重叠、host-only `__Host-` 会话 cookie、Gateway 剥离平台 cookie 与凭据头（REL-049，HIGH） | ADR-0021（新）、NFR-SEC-009、FR-NET-003、INV-IAM-008（新）、domain-model（Shard）、runtime spec §5.4/§9 与 interfaces §4（`SHARD_HOST_CONFLICTS_CONSOLE`）、gateway spec §5.3/§5.8/§9 与 interfaces、identity spec §6、data-flow §1/§3、system-context §3/§4、UC-003、AC-NET-003/014（新）、FS-052（新）、T-IAM-05、T-RT-02、T-NET-14（新） |
| 删除 `dedicated-cluster` 与 `isolationLevel`，Cluster–Team 绑定只作调度范围（用户裁决 3/4；REL-043、ARCH-055、PR-040 概念删除） | ADR-0003（补充 0.3.8）、ADR-0010（状态）、ADR-0018（补充 0.3.8 §3）、ADR-0020（补充 0.3.8 §3）、G-005 取舍、FR-TEN-008/019、FR-RT-004/005、NFR-ISO-003、INV-RT-004、domain-model（TeamSettings、Cluster、OWN-07、§7）、tenancy spec/interfaces、runtime interfaces、workspace spec §5.2、AC-NFR-ISO-003、AC-TEN-019、§6.1、T-TEN-04、T-WS-05、OQ-057（不再适用）、OQ-048 |
| 邮件只发内置事件；账号关联与停用通知；投递记录；读权限过滤；Notifier 游标、去重与隔离（用户裁决 1/2；PR-037/038/042、REL-051/052） | FR-OBS-010、FR-IAM-003、FR-TEN-020、ADR-0017/0020（补充 0.3.8）、observability spec/interfaces、identity spec/interfaces、data-flow §1/§11、UC-002/013、AC-IAM-003/016、AC-OBS-010、AC-RT-020、AC-TEN-023、FS-032、FS-053（新）、T-OBS-09（拆分）、OQ-063（新） |
| team 端口与浏览器隔离的告知或控制（用户裁决 5，PR-041） | OQ-062（新）、milestones MS-01 风险与依赖表、implementation-plan 风险 |
| Team 级配置不是安全边界的残余写明个人凭据；受限名单补齐类别并不区分大小写；`project.update` 的影响范围（用户裁决 6，REL-054） | FR-WS-008、workspace spec §5.4/§6、scm interfaces、UC-029/030（新）、AC-WS-026、T-WS-08 |
| 镜像仓库凭据各作用域的权限、`providerHints` 白名单（REL-055 (a)(b)；(c) 用户裁决忽略） | FR-TEN-020、FR-RT-007、ADR-0017/0018（补充 0.3.8）、runtime spec/interfaces、workspace spec §5.2、AC-TEN-023 (7)(8)、AC-RT-028（新）、§6.1 |
| 排空由 Shard 租约持有者的计时器推进，删除 `ShardDrainHandler`（ARCH-053） | FR-RT-009/015、FR-WS-023、ADR-0018/0020（补充 0.3.8）、SM-Shard、SM-Cluster、domain-model（Shard、领域事件）、runtime spec/interfaces、workspace spec/interfaces、data-flow §12（新）、UC-026、AC-RT-018/021、T-RT-10、T-WS-04i |
| `shard_leases` 与写回谓词归 db、凭据代移到 `shards`、`global_lease` 任期唯一（ARCH-054、REL-056） | ADR-0018/0020（补充 0.3.8）、state-machines §1.4、architecture §5/§6、runtime spec §4/§5.1/§5.4/§10、workspace spec §5.1、AC-RT-024、T-BASE-04d、T-RT-03 |
| 失败回退后只在新意图时重入；归档的写入前提、取消、T13 顺序与 T14 上限；`Restore`；卷分离的有界等待（ARCH-056/060、REL-050/053/057、PR-039） | ADR-0006/0018（补充 0.3.8）、SM-Workspace T11~T14/T17/T18/T21/T24 与 §1.4/§1.5、INV-WS-001/004/009、FR-WS-006/014/018、domain-model（Workspace、condition、命令）、workspace spec/interfaces、storage spec/interfaces、data-flow §6、UC-020、AC-WS-024/025/027、FS-048、FS-054（新）、T-WS-04i、T-WS-13b |
| 授予事务内停用经邮箱自动关联的 Identity；事件载荷由 proto 定义；生成层与同层边；签发编排归 gateway 模块；未限定类型名（ARCH-057/058/061/062、REL-048） | ADR-0020（补充 0.3.8）、FR-IAM-003、identity/tenancy/workspace/observability/scm/plugin-framework/gateway 的 spec 与 interfaces、architecture §5、AC-IAM-016、AC-PLG-007、T-IAM-02、T-NET-07、T-BASE-07c |
| 文本残留（ARCH-059） | state-machines T24、ADR-0006（补充 0.3.8）、ADR-0020（补充 0.3.8 §4）、T-WS-04、identity interfaces §1、workspace interfaces、runtime interfaces（`force`）、observability interfaces §3、NFR-OPS-005、T-OBS-09 |
| 用例按正文核对（PR-036） | use-cases（UC-001~005、010~014、017、020、024~027 的步骤，新增 UC-028~030）、§2 UC 列、§6 判据 |
| 其余（PR-043：UC-027 不受影响的凭据） | UC-027、FR-ADM-008 |

## 6. 一致性检查结果（本轮，0.3.8）

> 0.3.8（PR-036、架构评审的常设检查评估）：评审指出 0.3.7 的"P0 FR ↔ UC"因把用例的"关联"行算作引用而必然通过，"模块依赖方向"与"每张表一个拥有模块"的检索模式覆盖不足，且缺少"期望/观察状态写入"与"跨模块不变量序列化点"两项检查。本轮改为下表的判据并用脚本实际运行，结论如实记录；脚本的判定方式写在"方法"列，复审可按同一方法复跑。复跑中发现了 0.3.7 判据遗漏的问题（下表"本轮发现并修正"一栏），已一并修正。

| 检查 | 方法 | 结果 |
|---|---|---|
| 计数一致性（常设，PR-027） | 解析 FR/NFR 表行、UC 与 FS 标题、AC 表行 | 通过：FR 126、NFR 52、UC 30（新增 UC-028~030）、AC 197（新增 AC-WS-027、AC-RT-028、AC-NET-014）、FS 54（新增 FS-052~054），与 README §3 一致 |
| **每条 P0 FR 在某个 UC 的正文中被引用**（常设；0.3.8 改判据，PR-036） | 解析 use-cases.md：只计 UC 的前置条件、主流程、备选/异常流与后置条件中的 FR 编号（展开 FR 编号的斜杠简写与 `~` 区间；不计"关联"行）；P0 判定取 FR 表优先级列（按未转义的竖线切列）；结果再逐条人工核对步骤内容是否描述了该 FR 的行为（§6.2） | 本轮首次按此判据运行：86 条 P0 FR 中 40 条只出现在"关联"行（另有 FR-PLG-004 因 0.3.7 的脚本按竖线切列时误判了优先级而漏检）。已在相应步骤中写出行为并引用（UC-001~005、010~014、017、020、024~027），新增 UC-028（FR-ADM-002、FR-WS-007）、UC-029（FR-WS-008）、UC-030（FR-SCM-003），撤销 FR-STO-008→UC-016、FR-PLG-002→UC-017 等错误映射。复跑：78 条在正文步骤中被引用；4 条为运维/技术需求、无用例、由 AC 直接覆盖（FR-NET-012、FR-OBS-002、FR-STO-008、FR-PLG-002，§2 的 UC 列记"—（技术）"）；4 条为横切需求（FR-TEN-010、FR-WS-019、FR-OBS-003、FR-ADM-004）。逐条核对表见 §6.2 |
| 每条 P0 FR 有 ≥ 1 AC | AC 表"需求"列引用（展开简写；`FR-` 前不得紧接大写字母，避免把 `NFR-` 误计为 `FR-`） | 通过（86/86） |
| 每条 P1/P2 FR 有 AC | 同上 | **3 条 P2 缺 AC**：FR-IAM-010、FR-WS-013、FR-RT-010（未变）；FR-NET-013（P1）的 AC-NET-013 依赖 OQ-054 |
| §2 的 AC 列完整（常设，PR-033） | 对每条 FR，在需求列中引用它的 AC（不含 AC-INV-*）都应出现在 §2 该行（展开 AC 编号的斜杠简写，如 `AC-TEN-021/022`） | 首次运行缺 1 处（FR-NET-002 ← AC-NET-014），已回填；复跑：通过。注：0.3.7 的同名检查用的是未加前缀约束的正则，本轮修正后才排除了 `NFR-` 的误匹配 |
| 每条 P0 NFR 的 AC 位于 MS-01（常设，PR-033） | 引用它的 AC ∪ §3 所列 AC，至少一个位于 MS-01 | 通过 |
| AC 引用的 FR/NFR 都存在；§2/§3 引用的 AC 都存在 | 解析 | 通过 |
| 每个 ADR 被 ≥ 1 FR/NFR 或 §2/§3 引用 | 检索 01 层与本文档 | 通过（ADR-0021 由 NFR-SEC-009、FR-NET-002/003 引用） |
| 既有常设检索（ADR 引用、`ROLE_ESCALATION_DENIED`、Cluster → Shard 术语、0.3.1 之前的残留、Supervisor 控制面身份、deprecated 契约、停止与镜像来源旧文字、`dedicated-nodes`、`revocations` 单一写入路径、浏览器隔离的过度宣称、KMS 中断的过度承诺） | 0.3.7 表中的各条 `rg` 命令原样复跑 | 通过：命中只在变更记录、ADR 原文（已由补充取代）、删除说明、否定表述与本表的命令文本；`revocations` 只由 identity（含 0.3.8 的 `IdentityLinkGuard`）写入 |
| **`dedicated-cluster` 与隔离级别的删除**（常设，0.3.8 新增，用户裁决） | `rg -n "dedicated-cluster\|isolationLevel\|IsolationLevel\|isolation_level\|IsolationCommitments\|ISOLATION_COMMITMENT_VIOLATION\|SETTING_ISOLATION_CLUSTER_MISMATCH\|DEDICATED_CLUSTER" docs/prd/0[0-6]* docs/prd/README.md`，逐条核对 | 通过：命中只在变更记录、删除说明、ADR 原文与补充、domain-model §7 的矛盾登记、AC-NFR-ISO-003 的"不存在"检查与本表；不存在仍把绑定描述为隔离承诺的正文 |
| **`ShardDrainHandler` 残留**（常设，0.3.8 新增，ARCH-053） | `rg -n "ShardDrainHandler" docs/prd/0[0-6]*` | 通过：只命中变更记录、删除说明与 ADR-0018/0020 的 0.3.7 补充原文（已由 0.3.8 补充取代） |
| **期望/观察状态写入规则**（常设，0.3.8 新增，架构评审建议） | `rg -n 'desiredState=STOPPED`。一律\|observedGeneration` 与 `phase`\|DENY` 时\|force bool\|phase=ARCHIVING\|按 T24 设定\|`shardId` 为空时' docs/prd/0[2-6]*`；另检索 `SET desired\|写 `desiredState\|写入 `desiredState` 中不经 `WorkspaceCommands`/命令入口的描述 | 通过：`phase=ARCHIVING` 只出现在协调器写回（data-flow §6、workspace spec §5.1）与变更记录；`observedGeneration` 与 `phase` 的旧写法只剩 ADR-0006 决策 5 原文（ADR 只追加，已由补充 0.3.8 勘误）；`desiredState` 的写入描述都经命令入口，或为 ADR-0018 原文（已被取代） |
| **模块依赖方向**（常设；0.3.8 改为全部类型标识符，ARCH-058） | 从 04 层每个子系统 spec 与 interfaces 的 Go 块提取接口方法签名、结构体字段与类型声明中的类型标识符：限定名按 ADR-0020 层次（含 0.3.8 的生成层与同层边）检查方向；未限定且首字母大写的类型必须在本模块的 Go 块（`type X`）或 proto 块（`message`/`enum`/`service`）中有定义 | 首次运行：上行引用 0；未限定的跨模块类型 2 处（workspace 的 `MemberRemovalPolicy`、`MembershipSource` 定义在 tenancy），已改为 `tenancy.*`；评审指出的 5 处（`QuotaReserver` 的 `WorkspaceClass`、`WorkspaceCommands` 的 `Actor`、`Auditor.Record` 的 `Tx`、`Notifier.Handle` 的 `OutboxEvent`、`ProjectReader` 的 `TenantScope`）已更正。复跑：上行 0、跨模块未限定 0；**另有 31 个类型在本模块的 Go/proto 块中没有定义**（如 identity 的 `AgentCredential`、runtime 的 `VolumeEvent`/`InstanceSummary`、tenancy 的 `PermissionSet`、workspace 的 `StopReason`/`IDENotice`、storage 的 `Volume`），属于 04 层的定义缺口而非跨模块引用，**本项未通过**，登记于 §7（MS-00 接口冻结前补齐）；另有 1 处为脚本对内联结构体的误判（workspace `RouteEntry.Endpoint` 的 `Host`） |
| **每张表只有一个拥有模块**（常设；0.3.8 改为检索 SQL 与伪代码中的表名，ARCH-054） | 从 04 层各 spec 的"拥有的数据"表收集表名与拥有模块（`leases`、`shard_leases`、`idempotency_keys`、`outbox` 归 db）；在 04 层全部 spec 与 interfaces 中检索 `FROM`/`UPDATE`/`INSERT INTO`/`JOIN`/`DELETE FROM` 后的表名，表的拥有模块与所在子系统不同即报告；另运行评审给出的 `rg -n "FROM (shard_leases\|leases)\b" docs/prd/04-subsystems` | 首次运行发现 workspace 写回直接读取 runtime 的 `shard_leases`（ARCH-054），以及 data-flow §11、SMR-09 中的直接 SQL；0.3.8 把 `shard_leases` 与写回谓词归 db 后复跑：0 处跨模块表访问（另有 1 处误报：tenancy 伪代码中的 `UPDATE role` 指列而非表）；无表被两个模块同时声明拥有 |
| **跨模块不变量的序列化点**（常设，0.3.8 新增，架构评审建议） | 对执行层含 TX、且涉及两个模块表的不变量，逐条写明锁或序列化点（ADR-0020 补充 0.3.8 §11） | 通过，见下表 |
| **指标名有定义且子系统合法**（常设，ARCH-049） | `rg -o "idekube_[a-z0-9_]+"` 的结果都应出现在某个 04 层 spec；`<subsystem>` ∈ 模块名（含 `db`）或 `api`；表格中标为 gauge 的指标不以 `_total` 结尾 | 首次运行发现 `idekube_gateway_routes_total` 是 gauge（0.3.7 判为通过但不成立），已改为 `idekube_gateway_routes`；复跑：只剩 ADR-0019 补充中作为改名示例的 4 个旧名 |
| **可委派写权限的信任锚审查**（常设，REL-038） | 见 §6.1；AC-TEN-023 (7) 以静态检查比对 RPC 注解与可写字段 | 本轮更新 `cluster.manage`（`providerHints` 白名单）、`notification.manage`（只含 IDE 内规则、读权限过滤）、`team.update`（删除 `isolationLevel`、增加 `RegistryCredentialService` 的 TEAM 作用域）与 `envvar.team.manage`/`project.*`（残余写明个人凭据）各行，新增 `self.manage` 的 USER 作用域行 |
| 每条 INV 有执行层与 AC | — | 通过（新增 INV-IAM-008 → AC-NET-014） |
| 状态机转换 ↔ FR | — | 通过（T1–T26；0.3.8 改写 T11~T14、T17、T18、T21、T24） |
| 矛盾检查 | — | 0.3.8 新增矛盾及解决见 domain-model §7（`dedicated-cluster`、排空顺序、失败回退的重入、控制台与工作空间入口）；未决语义集中在 OQ-002/004/014/016/018/040/045~052/056、058~063（OQ-033~035、OQ-044、OQ-053~055 为 deferred；OQ-057 不再适用） |

**跨模块不变量的序列化点**（0.3.8）：

| 不变量 | 涉及的表（模块） | 序列化点 |
|---|---|---|
| INV-TEN-007、INV-TEN-011 | `teams`/`quotas`（tenancy）、`workspaces`（workspace） | `QuotaReserver.Reserve` 在调用方事务中按 `depth ASC, id ASC` 对祖先链的 Team 行 `FOR UPDATE`，再经 `WorkspaceUsageCounter` 在同一事务计数 |
| INV-WS-014、INV-RT-003 | `workspaces`（workspace）、`shards`/`clusters`（runtime）、`shard_leases`（db） | Scheduler 的绑定事务以 `FOR SHARE` 读取所选 Shard 与 Cluster 行，与生命周期变更的 `FOR UPDATE` 串行化；强制退役以 `db.ShardLeaseStore.Invalidate` 的 `FOR UPDATE` 锁住租约行并同事务吊销凭据；T24 由 `global_lease` 持有者以 `db.GlobalLeaseFence` 写回 |
| INV-TEN-017 | `role_bindings`（tenancy）、`users`（iam） | 挂起、注销、撤销与目录同步停用在同一事务中经 `PlatformAdminGuard` 锁住全部 `platform-admin` 绑定行后计数 |
| FR-IAM-003 的授予时停用（REL-048；无独立 INV） | `role_bindings`（tenancy）、`identities`/`sessions`（iam） | 授予平台角色绑定与 `IdentityLinkGuard.DisableAutoLinked` 在同一事务 |
| INV-RT-004 | `team_settings`（tenancy）、`clusters`（runtime） | 0.3.8 起只约束调度决策（读取），不再有变更时的跨模块校验，不需要序列化点 |
| INV-WS-011 | `team_settings`（tenancy）、`workspaces`/`workspace_classes`（workspace） | 只在创建时判定（创建事务内读取有效设置）；之后的设置变更不追溯已有工作空间，不需要序列化点 |

### 6.1 可委派写权限的信任锚审查（常设，0.3.7，REL-038）

信任锚类权限的定义见 ADR-0017 补充 0.3.6 §A.1：能改变平台的认证来源、组件凭据、在工作空间内执行的代码，或把数据发往平台外部。下表逐个列出可委派的写权限、其 RPC 的可写字段，以及不属于信任锚的理由。新增可委派写权限或在其 RPC 中新增可写字段时，必须先在本表中给出理由，否则按信任锚处理（ADR-0017 补充 0.3.7 §5）。

| 权限 | RPC / 可写字段 | 不属于信任锚的理由 |
|---|---|---|
| `user.update` | `UpdateUser`：`display_name`、`avatar_url` | 只是展示信息；`primary_email`（接管键）另属不可委派的 `user.email.update` |
| `user.suspend` / `user.deactivate` / `user.session.revoke` | 挂起、恢复、注销、撤销会话 | 只减少目标用户的访问，受目标规则约束（不能操作权限更高的用户）与最后一个平台管理员守卫；不能授予访问或改变认证来源 |
| `role.manage` | 自定义角色的权限项、描述 | 受授予上界约束，不能放入不可委派权限（`PERMISSION_NOT_DELEGABLE`），INV-TEN-016 |
| `role.assign` | 授予/撤销平台角色绑定 | 受授予上界约束，只有 platform-admin 能授予 platform-admin；不可经 IdP 映射获得 |
| `idp.sync` | 触发目录同步、确认挂起的停用 | 只按 IdP 的现有结果执行同步，不修改 IdP 定义、映射或 `linkByEmail`（这些属 `idp.manage`） |
| `cluster.manage` | `UpdateCluster`：`labels`、`region`、`boundTeamIds`、`snapshotStoreId`；`UpdateShard`：`providerHints`；cordon/uncordon/drain/decommission/强制退役 | 标签、区域、放置提示只影响调度与放置；`boundTeamIds` 只决定此后哪些 Team 的工作空间可以调度到该 Cluster（调度范围，0.3.8 删除 `dedicated-cluster` 后不构成任何隔离承诺）；`providerHints` 的键限于 Provider 声明的白名单并与 class 扩展字段按键合并（0.3.8，REL-055 (b)），残余：白名单中的 `runtimeClassName` 等键可改变整个 Shard 的容器运行时隔离强度，记为隔离强度风险；`snapshotStoreId` 只能在 platform-admin 以 `storage.manage` 登记过的 Store 中选择；生命周期操作影响可用性与数据（强制退役有失联时长与确认守卫），不改变认证来源、凭据、执行的代码或外发路径。入口字段与 `gatewayMode` 已移出（`cluster.trust.manage`） |
| `workspaceclass.manage` | CPU/内存/存储、`extendedResources`、`providerExtensions`（Provider 声明的键白名单：K8s 为 `nodeSelector`、`tolerations`、`runtimeClassName`、`priorityClassName`）、`status`、`priceHint` | 只影响资源与放置；白名单之外的键被拒，Provider 不得据此放宽 `restricted` 安全上下文；不涉及镜像、凭据或外发。残余：`runtimeClassName` 可选择隔离强度不同的容器运行时，记为隔离强度风险而非信任锚 |
| `policy.update` | `UpdatePlatformPolicies`：`inactivityTimeout` 默认与上限、镜像仓库白名单、是否允许用户创建 Team、是否启用个人 Team、默认配额、`maintenanceMode`（FR-ADM-003；环境变量受限名单 `workspace.envPolicy` 只能经平台配置文件修改，不在本 RPC 中） | 镜像白名单只限制用户在**自己的**工作空间中能用哪些镜像，放宽它不会让操作者在他人工作空间中执行代码；其余为配额与可用性策略。认证、映射平台角色开关与 KEK 等只能经静态配置修改，不在本 RPC 中 |
| `team.create.root` | 创建根 Team | 创建者成为该 Team 的 owner，不获得其他 Team 或平台的权限 |
| `notification.manage` | IDE 内渠道的规则：`event_pattern`、收件人（owner 或平台用户 ID）、`enabled`（0.3.8 起不能选择 email 渠道） | 收件人只能是平台用户本人的 IDE，不能填写任意地址，因此不构成外发路径；**读取范围**（0.3.8，REL-051）：投递时按每个收件人对事件所涉资源的读权限过滤（不满足即 `DROPPED/RECIPIENT_NOT_AUTHORIZED`），Team 作用域规则只匹配该 Team 子树的事件，因此不能把无权读取的事件元数据路由给他人；邮件只用于平台内置事件、只发给事件所涉的用户本人；发往外部端点的 webhook 规则属不可委派的 `notification.webhook.manage` |
| TEAM 类：`team.update` | TeamSettings（`allowAdminAccess`、`memberInheritance`、`clusterSelector`、`boundClusterIds`、超时、保留期、`memberRemovalPolicy` 等；0.3.8 删除 `isolationLevel`）；`RegistryCredentialService`（`scope = TEAM`，0.3.8，REL-055 (a)） | 作用域限于本 Team 子树；Cluster 选择只能在平台允许该 Team 使用的 Cluster 中收窄（调度范围）；Team 级镜像仓库凭据只用于本 Team 工作空间的镜像拉取，不改变平台的认证来源、组件凭据或平台范围执行的代码；共享节点上已缓存的私有镜像可被其他 Team 的实例使用（REL-055 (c)），用户 2026-10-17 裁决忽略，记为已知残余 |
| IMPLICIT：`self.manage` 中的 `RegistryCredentialService`（`scope = USER`，0.3.8） | 本人的镜像仓库凭据 | 只作用于本人的工作空间 |
| TEAM 类：`member.*`、`quota.update`、`team.create_child`、`team.move` | 成员与基础角色、配额、子 Team、移动 | 受授予上界、配额上限与树守卫约束；`team.transfer`、`team.delete` 另属不可委派 |
| TEAM 类：`envvar.team.manage`、`project.create/update/delete` | Team 级环境变量；Project 的仓库与配置覆盖 | 会在本 Team 成员的工作空间中生效，用户裁决（REL-044）明确它**不是**安全边界，残余影响包括成员工作空间内的个人凭据（SCM token、个人 SSH 密钥、用户级变量，0.3.8 用户裁决"写明"，REL-054），作用域限于本 Team 的工作空间；变量名受平台受限名单约束（不区分大小写，FR-WS-008）；`project.update` 修改仓库不受名单约束，只影响此后创建的工作空间；平台范围的代码执行面（supervisor 镜像覆盖、IDE 注册）不在这些权限中（前者属 `cluster.trust.manage`，后者只经平台配置） |
| TEAM 类：`workspace.*`、`workspace.port.update`、`snapshot.delete`、`envvar.own.manage` | 工作空间生命周期、端口可见性（默认 `own`）、快照、个人变量 | 作用于具体工作空间或本人；端口可见性的修改默认只限本人的工作空间（ADR-0017 补充 0.3.6 §B） |

### 6.2 P0 FR ↔ UC 步骤核对表（0.3.8，PR-036）

脚本给出每条 P0 FR 在用例正文中首次出现的步骤（最多列 3 处）；0.3.8 新增的引用逐条人工核对过步骤内容。

| FR | UC 步骤 |
|---|---|
| FR-IAM-001 | UC-001 4 |
| FR-IAM-002 | UC-013 1 |
| FR-IAM-003 | UC-002 3a、UC-013 2 |
| FR-IAM-004 | UC-002 5 |
| FR-IAM-005 | UC-010 4 |
| FR-IAM-006 | UC-001 3 |
| FR-IAM-007 | UC-002 3 |
| FR-IAM-008 | UC-015 2、UC-023 3、UC-027 3a |
| FR-IAM-011 | UC-010 1 |
| FR-IAM-012 | UC-003 4、UC-003 6 |
| FR-IAM-013 | UC-002 5 |
| FR-TEN-001 | UC-004 1 |
| FR-TEN-002 | UC-004 3 |
| FR-TEN-003 | UC-005 2 |
| FR-TEN-004 | UC-001 2 |
| FR-TEN-005 | UC-025 1 |
| FR-TEN-006 | UC-004 2、UC-005 3 |
| FR-TEN-007 | UC-002 3 |
| FR-TEN-008 | UC-004 2、UC-028 3 |
| FR-TEN-010 | —（横切需求，适用于全部用例） |
| FR-TEN-012 | UC-004 5 |
| FR-TEN-013 | UC-021 1 |
| FR-TEN-020 | UC-024 2 |
| FR-TEN-021 | UC-004 3a、UC-015 1 |
| FR-WS-001 | UC-005 3 |
| FR-WS-002 | UC-006 1 |
| FR-WS-003 | UC-007 3、UC-010 3 |
| FR-WS-004 | UC-016 1 |
| FR-WS-007 | UC-005 1、UC-005 3b、UC-028 1 |
| FR-WS-008 | UC-029 1、UC-029 1b、UC-029 3b… |
| FR-WS-009 | UC-009 2 |
| FR-WS-010 | UC-005 3 |
| FR-WS-011 | UC-005 6 |
| FR-WS-012 | UC-006 1 |
| FR-WS-015 | UC-005 6 |
| FR-WS-017 | UC-007 1a |
| FR-WS-018 | UC-005 4a、UC-020 3a |
| FR-WS-019 | —（横切需求，适用于全部用例） |
| FR-WS-020 | UC-005 5a |
| FR-WS-021 | UC-014 2 |
| FR-WS-022 | UC-005 3 |
| FR-RT-001 | UC-005 4 |
| FR-RT-002 | UC-005 5 |
| FR-RT-003 | UC-003 1 |
| FR-RT-004 | UC-005 前置、UC-005 4、UC-006 4 |
| FR-RT-005 | UC-005 5 |
| FR-RT-006 | UC-005 5 |
| FR-RT-007 | UC-005 5、UC-005 5a |
| FR-RT-008 | UC-014 4 |
| FR-RT-012 | UC-014 4 |
| FR-RT-013 | UC-003 3、UC-003 4a |
| FR-RT-014 | UC-003 1 |
| FR-RT-016 | UC-014 4b |
| FR-NET-001 | UC-005 7 |
| FR-NET-003 | UC-005 7、UC-009 3 |
| FR-NET-004 | UC-009 3b |
| FR-NET-005 | UC-010 2 |
| FR-NET-007 | UC-003 6 |
| FR-NET-008 | UC-003 1 |
| FR-NET-010 | UC-005 7a |
| FR-NET-011 | UC-003 1 |
| FR-NET-012 | —（运维/技术需求，由 AC 直接覆盖） |
| FR-STO-001 | UC-005 4 |
| FR-STO-008 | —（运维/技术需求，由 AC 直接覆盖） |
| FR-SCM-001 | UC-005 2 |
| FR-SCM-002 | UC-005 前置、UC-030 前置 |
| FR-SCM-003 | UC-030 1 |
| FR-SCM-004 | UC-005 2 |
| FR-OBS-001 | UC-012 3 |
| FR-OBS-002 | —（运维/技术需求，由 AC 直接覆盖） |
| FR-OBS-003 | —（横切需求，适用于全部用例） |
| FR-OBS-007 | UC-001 2a |
| FR-OBS-008 | UC-007 2 |
| FR-OBS-009 | UC-027 2 |
| FR-OBS-010 | UC-002 3a、UC-013 2、UC-014 4b… |
| FR-PLG-001 | UC-017 1 |
| FR-PLG-002 | —（运维/技术需求，由 AC 直接覆盖） |
| FR-PLG-004 | UC-017 4、UC-017 4a |
| FR-ADM-001 | UC-001 2 |
| FR-ADM-002 | UC-028 1 |
| FR-ADM-003 | UC-004 1a、UC-011 1a |
| FR-ADM-004 | —（横切需求，适用于全部用例） |
| FR-ADM-005 | UC-010 4 |
| FR-ADM-006 | UC-015 1 |
| FR-ADM-007 | UC-001 2、UC-018 2 |
| FR-ADM-008 | UC-018 1、UC-018 2、UC-018 2b… |

## 7. 待补齐清单

| 项 | 负责层 | 目标里程碑 |
|---|---|---|
| AC for FR-IAM-010 / FR-WS-013 / FR-RT-010 | 05 | MS-03 规划时 |
| ~~AC for NFR-ISO-003 dedicated-cluster~~ | 05 | 0.3.4 已补 AC-NFR-ISO-003 |
| AC for NFR-OPS-004 备份/恢复演练 | 05 | MS-02 |
| ~~OQ-003（Organization）决策后对 02/03 的影响分析~~ | 02/03 | 已于 0.2.0 完成 |
| ~~OQ-028~031 裁决后的影响分析~~ | 01/02/03/04 | 0.3.6 已完成 |
| ~~NFR-OPS-001 MS-01 部分（Helm + 二进制安装）的独立 AC~~ | 05 | 0.3.7 已补（AC-NFR-OPS-001 的 MS-01 部分） |
| OQ-053（CRD 决策）裁决后：NFR-OPS-004 的 RPO/RTO、DR 后安全状态重建流程与 AC-NFR-OPS-004 补全 | 01/03/05 | 用户发起时 |
| OQ-054/055（Gateway 重审、Supervisor 复核）后：实例 token、已建立连接撤销、隧道凭据、工作空间之间的浏览器隔离（FR-NET-013、AC-NET-013 的判定标准）、隧道 epoch 校验、快照数据面协议、Agent 部署形态、Register 洪泛与 APF、Agent CA 轮换的设计与 FS/AC | 03/04/05 | 用户发起时 |
| OQ-040 裁决后对 identity（`UpdateUser` 的 `primaryEmail` 约束）的影响分析 | 01/02/04 | 用户裁决后 |
| OQ-044（deferred）随 Supervisor 身份设计复核后的 Agent 权限下限与 ADR-0016 修订 | 01/03/04 | 用户发起复核时 |
| OQ-045~052 裁决后的影响分析（多 Shard 里程碑、Agent 与工作空间是否分 namespace、Gateway 耦合条款、新术语、ResourceQuota、C-015 措辞、新角色、Shard 级 boundTeamIds） | 00/01/04/06 | 用户裁决后 |
| T-RT-15（多 Shard 启用）的 04-subsystems/runtime 设计补充 | 04 | MS-03 规划时 |
| 开启多 Shard 前 FS-034~045 的故障注入用例落地（对应评审建议 REL-T01~T17） | 05/QA | MS-03 |
| PR-031：MS-01 依赖表补入 OQ-002/016/018/060（用户裁决"下一轮解决"） | 06 | 下一轮 |
| OQ-062（team 端口与浏览器隔离的告知或控制，0.3.8）裁决后：可能新增 MS-01 交付物、平台策略项与 AC | 01/04/05/06 | 用户裁决后 |
| OQ-063（local 账号的邮箱验证语义，0.3.8）裁决后：FR-OBS-010、identity spec、AC-OBS-010 (7) 的修订 | 01/04/05 | 用户裁决后 |
| 模块依赖方向常设检查发现的本模块未定义类型（§6，0.3.8 首次运行） | 04 | MS-00（接口冻结前） |
| OQ-061（应急运维子命令的 L0 旁路）裁决后对 FR-ADM-008 与 AC-ADM-008 的修订 | 01/05 | 用户裁决后 |
