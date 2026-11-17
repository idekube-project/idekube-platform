# 追溯矩阵

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 追溯矩阵 |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | 全部上游文档（00 → 05） |

> 0.7.4 变更（所有者 2026-11-02 批准租约时钟修复，并授权本 session 的架构取舍）：新增 §5.24（租约锁后时间判定的影响）与 §6.K（针对性一致性检查）；ADR-0004/0018 追加补充，AC-RT-024 扩展。
> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096~102，记录性修订）：新增 §5.23（0.7.3 变更影响）与 §6.J（0.7.3 轻量一致性检查）；§6.I 记录的常设检查新增判据随 OQ-096/098/100 decided 生效。
> 0.7.2 变更（所有者 2026-10-31 裁决与已批准的 MS-00 审查修复）：FR-PLG-002 行的 AC-PLG-007 按里程碑拆分；FR-PLG-004 行的 `methodTimeouts` decided；新增 §5.22（0.7.2 变更影响）与 §6.I（0.7.2 轻量一致性检查），常设检查增加四项判据（见 §6.I）。
> 0.7.1 变更（MS-00 收尾，所有者 2026-10-31 裁决）：FR-PLG-004 行加入 ADR-0015 与 `plugins[].methodTimeouts`（proposed）；新增 §5.21（0.7.1 变更影响）与 §6.H（0.7.1 轻量一致性检查）。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：FR-IAM-003 行改写、新增 FR-IAM-016 行，FR-IAM-001/007/015、FR-TEN-020、FR-ADM-006 行与 §6.2 同步；新增 §5.20（0.7.0 变更影响）与 §6.G（0.7.0 轻量一致性检查）。
> 追溯链：用户目标 UG → 目标 G → 功能/非功能需求 FR/NFR → 用例 UC → 领域（实体/SM/INV）→ 架构 ADR → 子系统 → 接口 → 验收 AC / 失败场景 FS → 里程碑 MS。
> 本文档由人工维护，每次需求变更后重跑一致性检查（§6）。

## 1. 目标 → 需求

| 目标 | UG | 主要 FR | 主要 NFR |
|---|---|---|---|
| G-001 水平可扩展控制面 | UG-06 | FR-ADM-007, FR-RT-013（按 Shard 分散协调） | NFR-SCA-001~006, NFR-AVL-004/005/008 |
| G-002 可插拔身份源 | UG-03 | FR-IAM-001~003, 007, 009, 014, 015（0.3.9）, 016（0.7.0：跨 realm 迁移）, FR-OBS-010（0.7.0：跨 realm 迁移通知是账号改挂的检测信号） | NFR-SEC-007 |
| G-003 完整生命周期 | UG-01, 02 | FR-WS-001~008, 012, 014, 016~018, 021, 022, 024（0.3.9；FR-WS-023 已删除）, FR-STO-008, FR-ADM-002, FR-OBS-010（Cluster 丢失通知，0.3.7） | NFR-PERF-001/002/005/006, NFR-AVL-006/007 |
| G-004 RuntimeProvider 抽象 | UG-03, 07 | FR-RT-001~016 | NFR-PORT-001/004, NFR-SCA-006, NFR-SEC-011, NFR-ISO-003 |
| G-005 多 Team RBAC | UG-04, UG-08 | FR-TEN-001~022, FR-ADM-006, FR-IAM-003（0.7.0：realm 隔离，邮箱不是跨源接管键）, FR-IAM-016（迁移权不可委派、不经映射获得）, FR-IAM-009 | NFR-ISO-001~004, NFR-SEC-003 |
| G-006 模块化可插拔 | UG-07 | FR-PLG-001~006, FR-IAM-002, FR-RT-001, FR-STO-004, FR-SCM-001, FR-OBS-001 | NFR-PORT-001 |
| G-007 安全接入 | UG-01 | FR-NET-001~013, FR-WS-009（C-016） | NFR-SEC-001/004/005/009, NFR-AVL-002 |
| G-008 可审计 | UG-05 | FR-OBS-001, 006, 009, FR-IAM-013, FR-TEN-012, FR-WS-019, FR-ADM-008 | NFR-OBS-003 |
| G-009 一键本地 | 社区 | FR-RT-011, FR-ADM-001 | NFR-OPS-001 |
| G-010 声明式项目配置 | UG-01 | FR-WS-011, FR-WS-024（0.3.9）, FR-WS-025（0.6.0 补，PR-071）, FR-SCM-003/004 | — |
| G-011 气隙友好 | UG-03 | FR-ADM-001, FR-RT-007, FR-STO-004 | NFR-PORT-002 |

## 2. 功能需求 → 用例 → 子系统 → ADR → 接口 → 验收 → 里程碑

> 0.6.7 变更（ADR-0017 补充 0.6.7）：FR-IAM-006 行（接口 `CreateLocalUser`、AC-IAM-020）、§5.19、§6.F。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：FR-IAM-015 行接口与 ADR 列；§5.18 与 §6.E。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：§5.17 0.6.5 变更影响与 §6.D 轻量一致性检查；FR-TEN-006 行注明 `allowBackgroundActivity` 属 MS-03（PR-081）；常设检查增加检索词（ARCH-112）。
> 0.6.3 变更（所有者 2026-10-17 裁决与三份 0.6.2 复审）：§2 更新 FR-RT-013/015、FR-NET-011/012、NFR-SEC-011 的里程碑与 ADR，新增 FR-WS-026/027；新增 §5.16；§6 为本轮检查结果（0.6.1 结果改为 §6.C 历史）；§7 更新多 Shard、OQ-040/044 相关行。
> 0.6.1 变更（所有者裁决 10~12）：FR-NET-008/014、NFR-AVL-002、NFR-SEC-005、NFR-OPS-004、FR-ADM-009 与 INV 组的追溯更新（ADR-0031、ADR-0033、ADR-0022 补充 0.6.1）；新增 §5.15；§6 为 0.6.1 的自查结果，0.6.0 的结果移为 §6.B（历史）。
> 0.3.6：增加"接口"列（proto service/RPC、Go 接口或端口，ARCH-036）；更正 FR-IAM-004/006/009 与 FR-TEN-003/004/005 的 ADR 引用（原误写 ADR-0016，应为 ADR-0017）。

| FR | UC | 子系统 | 领域 | ADR | 接口 | AC | MS |
|---|---|---|---|---|---|---|---|
| FR-IAM-001 | UC-001, 013 | identity | IdentityProvider | ADR-0002 | `IdentityProviderAdminService`（0.7.0：`id` 即 realm slug，删除为软删除）、`/auth/providers` | AC-IAM-001, AC-IAM-021 (8)(9) | MS-01 |
| FR-IAM-002 | UC-013, 017 | identity, plugin-framework | — | ADR-0002, 0007 | `idekube.plugin.identity.v1.IdentityProvider` | AC-IAM-002 | MS-01 |
| FR-IAM-003 | UC-002, 013 | identity, tenancy | User.realm, Identity, INV-IAM-001/002/010（0.7.0；INV-IAM-009 deprecated） | ADR-0002, 0037（0.7.0；取代 ADR-0017 补充 §A.7/0.3.8 第 4 条、ADR-0020 补充 0.3.8 §5/0.3.9 §5） | `/auth/callback`（realm 内查找）、`User.realm`/`qualified_username`、`UserAdminService.ListUsers{realm}`（0.7.0 删除 `BeginLinkIdentity`/`UnlinkIdentity`、`IdentityLinkGuard`、`PlatformRoleReader`） | AC-IAM-003（0.7.0 改写；AC-IAM-016 已删除） | MS-01 |
| FR-IAM-004 | UC-002 | identity, tenancy | Session, INV-IAM-005 | ADR-0004, 0017 | `/auth/refresh`、`UserService.ListSessions`/`RevokeSession`、`UserAdminService.RevokeAllSessions` | AC-IAM-004, AC-TEN-021 | MS-01 |
| FR-IAM-005 | UC-010 | identity | PAT | ADR-0009 | `TokenService` | AC-IAM-005 | MS-01 |
| FR-IAM-006 | UC-001 | identity | User, Identity, User.primaryEmailTrust | ADR-0002, 0017（补充 0.6.7） | `/auth/login`（local）、`UserService.ChangePassword`、`UserAdminService.ResetLocalPassword`、`UserAdminService.CreateLocalUser`（0.6.7） | AC-IAM-006, AC-IAM-020, AC-TEN-022 | MS-01 |
| FR-IAM-007 | UC-002 | identity | User | ADR-0002, ADR-0037（决策 5） | `/auth/callback`（JIT；`IdentityProvider.username_claim`、`identity.jit.usernameSuffixLimit`）、`PersonalTeamProvisioner`（回调接口） | AC-IAM-007, AC-IAM-021 | MS-01 |
| FR-IAM-008 | UC-015 | identity, tenancy, workspace, gateway | SM-User, INV-IAM-003, INV-OBS-006 | ADR-0017, ADR-0004（补充 0.4.0） | `UserAdminService.SuspendUser`/`DeactivateUser`、`RevocationWriter`/`RevocationReader`（iam，0.4.0）、`GatewayService.WatchRevocations` | AC-IAM-008, AC-IAM-019, AC-TEN-024, FS-014, FS-055 | MS-01 |
| FR-IAM-009 | UC-002, 023, 024 | identity, tenancy | Membership(source, sourceProviderId), RoleBinding(source), INV-TEN-014 | ADR-0002, 0013, 0017 | `IdentityProviderAdminService`（组映射）、`MappingApplier`（回调接口） | AC-IAM-009, AC-IAM-015, AC-IAM-017, AC-TEN-023, AC-INV-TEN-003, FS-032, FS-049 | MS-02（基础角色映射）/MS-03（附加/平台角色映射） |
| FR-IAM-010 | — | identity | — | — | — | **缺 AC（P2）** | MS-03 |
| FR-IAM-011 | UC-010 | identity, runtime(supervisor) | SSHPublicKey | ADR-0026（取代 ADR-0005 决策 5） | `SSHKeyService`、`MainContainerSpec.authorized_keys_b64`、`SupervisorService.UpdateAuthorizedKeys`（0.5.0：公钥由主容器 sshd 认证） | AC-IAM-011, AC-NET-005 | MS-01 |
| FR-IAM-012 | UC-003 | identity, runtime | ServiceIdentity, INV-IAM-006, INV-RT-008 | ADR-0001, 0024（取代 0016） | `AgentRegistrationService.Register`、`TokenIssuer`、Agent → `SupervisorService`（实例身份证明：Agent 生成的实例凭据，不是服务身份，0.5.0） | AC-IAM-012, AC-RT-013 | MS-01 |
| FR-IAM-013 | UC-002 | identity, observability | AuditEvent | — | `Auditor`（审计中间件） | AC-IAM-013 | MS-01 |
| FR-IAM-014 | UC-023 | identity, tenancy, plugin-framework | Identity.status, SM-User, `idp_sync_runs` | ADR-0013, 0007(补充) | `IdentityProvider.ListDirectory`、`IdentityProviderAdminService.TriggerDirectorySync`/`ConfirmDirectoryDeprovision` | AC-IAM-014, AC-IAM-017, FS-029, FS-049 | MS-02 |
| FR-IAM-015 | UC-002, 013 | identity, observability | Identity.emailVerified, User.primaryEmailVerified, User.primaryEmailTrust（0.6.6）, IdentitySettings.emailVerifiedPolicy（0.6.6 由 IdP 移为全局） | ADR-0002, ADR-0017（补充 0.4.0 第 5 条、补充 0.6.6） | `UserAdminService.GetUser`/`ListUsers`（`primary_email_verified`、`primary_email_trust`）、`UpdateUserPrimaryEmail`（`primary_email_trust`）、`IdentityProviderAdminService.UpdateIdentitySettings`、`UserDirectory.VerifiedEmail` | AC-IAM-018, AC-ADM-006, AC-OBS-010 | MS-01 |
| FR-IAM-016 | UC-013 | identity, tenancy, observability | User.realm, Identity.linkMethod=REALM_MIGRATION, SM-User（迁移行）, INV-IAM-011, INV-TEN-014/016 | ADR-0037（决策 7/8）, ADR-0017（补充 0.3.6 §C） | `UserAdminService.MigrateUserRealm`（`user.realm.migrate`）、`MappingApplier.RemoveProviderMappings`（回调接口）、`RevocationWriter`、事件 `iam.user.realm_migrated` | AC-IAM-022, AC-IAM-015 (9), AC-OBS-010 (6), FS-069 | MS-02 |
| FR-TEN-001 | UC-004 | tenancy | Team, SM-Team | ADR-0003 | `TeamService.CreateMyRootTeam`/`CreatePlatformRootTeam`（0.3.9 拆分，0.4.0 改名） | AC-TEN-001 | MS-01 |
| FR-TEN-002 | UC-004 | tenancy, workspace | Membership, INV-TEN-002 | ADR-0003 | `MembershipService` | AC-TEN-002, AC-IAM-017 | MS-01 |
| FR-TEN-003 | UC-004, 005, 009, 012 | tenancy | Role（基础角色） | ADR-0009, 0017 | `Authorizer`、`(idekube.authz).permission`（0.4.0：每个 RPC 恰好一个授权声明） | AC-TEN-003, AC-WS-029, AC-WS-030 | MS-01 |
| FR-TEN-004 | UC-001, 012, 015 | tenancy | Role, RoleBinding（平台）, INV-TEN-017 | ADR-0009, 0017 | `RoleBindingService.GrantPlatformRole`/`RevokePlatformRole` | AC-TEN-004 | MS-01 |
| FR-TEN-005 | UC-004, 025 | tenancy | INV-TEN-001, RoleBinding | ADR-0003, 0017 | `MembershipService.GetMyEffectiveRole`/`GetTeamEffectiveRole`（0.4.0 改名）、`Authorizer.AccessSnapshot` | AC-TEN-005, AC-TEN-021 | MS-01（基础角色）/MS-03（附加角色） |
| FR-TEN-006 | UC-011 | tenancy, workspace | Quota, INV-TEN-007 | ADR-0003, 0004 | `QuotaService`、`QuotaReserver`、`WorkspaceUsageCounter`（回调接口） | AC-TEN-006, FS-007 | MS-01（`allowBackgroundActivity`：MS-03，FR-WS-026） |
| FR-TEN-007 | UC-002 | tenancy, identity | INV-TEN-005/006 | ADR-0003 | `PersonalTeamProvisioner`（回调接口） | AC-TEN-007 | MS-01 |
| FR-TEN-008 | UC-004, 007, 028, 029 | tenancy | TeamSettings（0.3.0 删 allowPublicPorts） | ADR-0003（补充 0.3.8）, 0012, 0018（补充 0.3.7 §5） | `TeamSettingsService`、`SettingsReader`、`ClassCatalogReader`/`ClusterBindingReader`（回调接口；0.3.8 删除 `IsolationCommitments`） | AC-TEN-008, AC-WS-003, AC-TEN-019, AC-NFR-ISO-003, AC-WS-026 | MS-01（核心项）/MS-02（其余） |
| FR-TEN-009 | UC-025 | tenancy | Role, INV-TEN-016 | ADR-0017 | `RoleService` | AC-TEN-009, AC-TEN-023, FS-033 | MS-03 |
| FR-TEN-010 | 全部 | tenancy | INV-TEN-003 | ADR-0003 | `db.TenantScope`、Repository 基类 | AC-TEN-010 | MS-01 |
| FR-TEN-011 | UC-019 | tenancy, workspace | SM-Team | — | `TeamService.ArchiveTeam`/`DeleteTeam` | AC-TEN-011 | MS-02 |
| FR-TEN-012 | UC-004 | tenancy, observability | — | — | `Auditor` | AC-TEN-012 | MS-01 |
| FR-TEN-013 | UC-021 | tenancy | Team(parent/path/depth), INV-TEN-009/010, SM-Team | ADR-0010 | `TeamService.CreateChildTeam`（0.3.9 拆分）/`GetTeamTree`/`ListAncestors` | AC-TEN-013 | MS-01(schema)/MS-02 |
| FR-TEN-014 | UC-021, 025 | tenancy | INV-TEN-013 | ADR-0009(补充), ADR-0010, ADR-0017 | `Authorizer`（继承） | AC-TEN-014, AC-TEN-021 | MS-02 |
| FR-TEN-015 | UC-022 | tenancy, workspace | INV-TEN-011 | ADR-0010 | `QuotaReserver`、`QuotaService.UpdateQuota` | AC-TEN-015, FS-026 | MS-02 |
| FR-TEN-016 | — | tenancy | INV-TEN-009, TeamMove, SM-TeamMove | ADR-0010, ADR-0017（补充 0.4.0） | `TeamService.SendTeam`/`ReceiveTeam`/`CancelTeamMove`/`DeclineTeamMove`/`ListIncomingTeamMoves`（0.4.0） | AC-TEN-016, FS-026 | MS-03 |
| FR-TEN-017 | UC-021 | tenancy, observability | OWN-11 | ADR-0010 | `MembershipService.ListMembers` | AC-TEN-017 | MS-02 |
| FR-TEN-018 | UC-019, 021 | tenancy, workspace | INV-TEN-012, SM-Team | ADR-0010 | `TeamService.ArchiveTeam`/`DeleteTeam` | AC-TEN-018, FS-027 | MS-02 |
| FR-TEN-019 | UC-021 | tenancy, workspace(scheduler) | OWN-12 | ADR-0010 | `TeamSettingsService` | AC-TEN-019, AC-NFR-ISO-003 | MS-02 |
| FR-TEN-020 | UC-015, 024 | tenancy, 全部子系统（RPC 注解） | Role（平台）, 权限目录 | ADR-0017 | `RoleService.GetPermissionMatrix`、RPC 授权声明（`permission`/`principal`，0.4.0） | AC-TEN-004, AC-TEN-020, AC-TEN-023, AC-INV-TEN-004, AC-NET-011（入口字段守卫）, AC-OBS-010, AC-RT-028, AC-WS-029 | MS-01（目录与 platform-admin/auditor）/MS-03（职能角色） |
| FR-TEN-021 | UC-024, 025 | tenancy, identity | RoleBinding, INV-TEN-015/016/017 | ADR-0017 | `RoleBindingService`、`GrantGuard` | AC-TEN-003, AC-TEN-021, AC-INV-TEN-004 | MS-01（基础/平台角色的授予上界）/MS-03 |
| FR-TEN-022 | UC-024, 025 | tenancy | Role（内置职能角色） | ADR-0017（补充 0.4.0） | `RoleService`（内置角色） | AC-TEN-022, AC-WS-009, AC-TEN-023 | MS-03 |
| FR-WS-001 | UC-005, 008 | workspace, scm, tenancy | Workspace, SM-Workspace T1 | ADR-0006, 0008 | `WorkspaceService.CreateWorkspace` | AC-WS-001 | MS-01 |
| FR-WS-002 | UC-006 | workspace, runtime | T8/T10/T11 | ADR-0006 | `WorkspaceService.StartWorkspace`/`StopWorkspace`、`ProviderClient.StopInstance` | AC-WS-002, AC-RT-023 | MS-01 |
| FR-WS-003 | UC-007 | workspace, gateway | T8, FR-WS-017 | ADR-0006, ADR-0026 决策 8 | `GatewayService.ReportActivity`（按副本，0.6.0）、`WorkspaceCommands.Stop` | AC-WS-003 | MS-01 |
| FR-WS-004 | UC-016 | workspace, storage | T19–T22 | — | `WorkspaceService.DeleteWorkspace`/`RestoreDeletedWorkspace` | AC-WS-004 | MS-01 |
| FR-WS-005 | UC-008 | workspace, storage, runtime | Snapshot, SM-Snapshot | — | `SnapshotService.CreateSnapshot`、`SnapshotOrchestrator` | AC-WS-005 | MS-02 |
| FR-WS-006 | UC-020, 026 | workspace, storage | T12–T17、T27（0.4.0）, INV-WS-006/007/009 | ADR-0006（补充 0.3.9、0.4.0）, ADR-0018（补充 0.3.9、0.4.0） | `SnapshotOrchestrator`、`ProviderClient.ExecSnapshot`/`RestoreVolume`、`WorkspaceCommands.Archive`/`CancelArchive`、`ArchiveWorkspace`、`CancelPendingArchive`、`WorkspaceAdminService.RetryArchive`/`ArchiveShardWorkspaces`（0.3.9；0.4.0 不可由 owner 取消、停止后归档、`FAILED` 归档）、`db.BatchRunner` | AC-WS-006, AC-RT-018, AC-RT-021, AC-RT-029, FS-010, AC-WS-024, AC-WS-027, AC-WS-029, AC-TEN-023, FS-054, FS-057 | MS-02 |
| FR-WS-007 | UC-005, 028 | workspace, tenancy | WorkspaceClass（0.5.0 能力字段）, INV-WS-011, INV-WS-015 | ADR-0025 | `WorkspaceClassService`、`WorkspaceTemplateClassValidator` | AC-WS-007, AC-ADM-002, AC-WS-031 | MS-01 |
| FR-WS-008 | UC-029, 030 | workspace, runtime | EnvVar, INV-RT-007 | ADR-0024 决策 5 | `EnvVarService`（0.3.9 按作用域拆分）、`WorkspaceSecrets.secret_env`（实例作用域 Secret，0.5.0）、配置 `workspace.envPolicy.restrictedNamePatterns` | AC-WS-008, AC-WS-026, AC-RT-032 | MS-01 |
| FR-WS-009 | UC-009 | workspace, gateway, runtime | PortExposure（private/team）, INV-WS-013, INV-WS-016 | ADR-0005, 0012, 0017, 0029 决策 3 | `PortService`、`GatewayService`（`Route.ports`、`reserved_ports`）、`WorkspaceAccessDecider`、Supervisor 入口 `port:<n>`（gateway interfaces §7） | AC-WS-009, AC-NET-004, AC-NET-018, AC-TEN-022 | MS-01（private）/MS-02（team） |
| FR-WS-010 | UC-005 | workspace | — | ADR-0004, 0008 | `WorkspaceService.WatchWorkspace`、SSE `/events` | AC-WS-010 | MS-01 |
| FR-WS-011 | UC-005 | workspace, runtime(supervisor), scm | WorkspaceConfig, Workspace.repoConfig | ADR-0025 决策 4 | `SupervisorService.GetRepoConfig`/`ApplyTasks`、Config Resolver（两阶段）、`SCMProvider.GetFile`（P1） | AC-WS-011, AC-WS-033 | MS-01（预读 MS-02） |
| FR-WS-012 | UC-006 | workspace | INV-WS-002/012 | ADR-0006 | `WorkspaceCommands` | AC-WS-012, AC-WS-024, AC-INV-WS-001 | MS-01 |
| FR-WS-013 | — | workspace | WorkspaceTransfer, SM-WorkspaceTransfer | ADR-0017（补充 0.4.0） | `WorkspaceService.SendWorkspace`/`ReceiveWorkspace`/`CancelWorkspaceTransfer`/`DeclineWorkspaceTransfer`/`ListMyWorkspaceTransfers`（0.4.0） | AC-WS-030 | MS-03 |
| FR-WS-014 | UC-020 | workspace | INV-WS-009 | — | `WorkspaceService.UpdateWorkspace`（pinned；只有 owner 本人固定才取消 `StoppedTimeout` 的待定归档，0.4.0） | AC-WS-014, AC-WS-027 | MS-02 |
| FR-WS-015 | UC-005, UC-010 | workspace | IDE（入口种类）, WorkspaceTemplateVersion.ide | ADR-0023, 0025, 0007（补充 0.6.0） | `IDEService`、`WorkspaceTemplateService`、配置注册表 `workspace.entryKinds`（0.6.0 取代 `ide.provider.v1`） | AC-WS-015 | MS-01（JetBrains MS-02） |
| FR-WS-016 | — | workspace | T8 | — | `WorkspaceCommands.Stop` | AC-WS-016 | MS-02 |
| FR-WS-017 | UC-007 | workspace, runtime | Condition Unreachable / SupervisorUnavailable | ADR-0024 决策 6 | `SupervisorService.WatchStatus`（`main_healthy`）、`RuntimeEventSink` | AC-WS-017, FS-005 | MS-01 |
| FR-WS-018 | UC-005 | workspace | FAILED, T3/T5/T7 | — | `Workspace.conditions` | AC-WS-018, AC-WS-025, FS-003, AC-WS-024 | MS-01 |
| FR-WS-019 | 全部 | workspace, observability | 领域事件 | ADR-0004 | outbox 事件 `workspace.*` | AC-WS-019 | MS-01 |
| FR-WS-020 | UC-005 | workspace, runtime | workspace_events | — | `WorkspaceService.GetWorkspaceLogs` | AC-WS-020 | MS-01 |
| FR-WS-021 | UC-014 | workspace, runtime | SM-Workspace T8/T11 守卫（所绑定 Shard 的 Agent 连通性）, INV-WS-001, SMR-02/08 | ADR-0006, 0018 | `WorkspaceService.StartWorkspace`/`StopWorkspace`/`DeleteWorkspace` | AC-WS-021, AC-WS-024, AC-RT-017, FS-001, FS-034 | MS-01（拒绝）/MS-02（排队） |
| FR-WS-022 | UC-005 | workspace, gateway, CLI | Workspace.id / name | ADR-0008 | `WorkspaceService.UpdateWorkspace` | AC-WS-022 | MS-01 |
| FR-WS-023 | —（已删除，0.3.9） | — | — | — | — | — | — |
| FR-WS-024 | UC-030, UC-005（4b，0.6.0） | workspace, scm, tenancy | Workspace.source/settings, INV-WS-011 | ADR-0006（补充 0.3.9） | `WorkspaceService.UpdateWorkspaceSettings`（`workspace.settings.update`，0.4.0）、`WorkspaceCommands.UpdateSettings`、Config Resolver（workspace spec §5.4）、`ProjectService.UpdateProject`、`TeamSettingsService.UpdateSettings`、`WorkspaceImpactReader`（0.4.0）、`WorkspaceSettings.workspace_template_ref`/`ssh_host_key`、`Remedy`（0.6.0） | AC-WS-028, AC-WS-034, AC-SCM-003, AC-WS-026, AC-TEN-023 | MS-01（停止时修改自身设置 MS-03） |
| FR-WS-025 | UC-005, UC-031 | workspace, tenancy, scm | WorkspaceTemplate, WorkspaceTemplateVersion, SM-Template, INV-WS-015 | ADR-0025（含补充 0.6.0）, ADR-0017（补充 0.5.0）, ADR-0020（补充 0.6.0） | `WorkspaceTemplateService`（`PublishWorkspaceTemplateVersion.confirm_impact`、`WithdrawWorkspaceTemplateVersion` 需修复版本）、`WorkspaceTemplateClassValidator`、`WorkspaceSettings.workspace_template_ref`、`Remedy`、`TeamSettings.allowedWorkspaceTemplateIds`/`default_workspace_template_ref`、`CatalogReader`、`WorkspaceImpactReader.WorkspaceTemplateImpact` | AC-WS-031, AC-WS-032, AC-WS-033, AC-WS-034 | MS-01 |
| FR-WS-026 | UC-007（2b） | workspace | Workspace 活动 | ADR-0034 决策 7（补充 0.6.4） | `QuotaService.UpdateQuota`（`Quota.allow_background_activity`）、`SettingsReader.Effective`（`AllowBackgroundActivity`） | AC-WS-003（默认行为）、AC-WS-035 | MS-03 |
| FR-WS-027 | — | workspace | WorkspaceInstance | ADR-0034 决策 1 | `workspace.instanceHistoryRetention`（配置） | AC-WS-036 | MS-02 |
| FR-RT-001 | UC-017 | runtime | RuntimeProvider | ADR-0001 | `idekube.plugin.runtime.v1.RuntimeProvider` | AC-RT-001 | MS-01 |
| FR-RT-002 | UC-005 | runtime | MainContainerSpec, A-015, A-016 | ADR-0001, 0023, 0024 | `RuntimeProvider`（kubernetes 实现）、镜像契约（runtime spec §5.7） | AC-RT-002, AC-RT-030 | MS-01 |
| FR-RT-003 | UC-003 | runtime | Cluster（管理生命周期 + 派生健康）, SM-Cluster, Shard(default, providerScope) | ADR-0001, 0011, 0018 | `ClusterService.CreateCluster`、`AgentRegistrationService.Register`（0.4.0 自 `RuntimeAgentService` 拆出） | AC-RT-003 | MS-01 |
| FR-RT-004 | UC-005, 006 | workspace(scheduler), runtime | INV-RT-003/004, INV-WS-005, ShardCapacity | ADR-0003, 0018 | `scheduler.scorer.v1`（`PlacementCandidate`）、`ClusterRegistry` | AC-RT-004, AC-NFR-ISO-003, AC-RT-028 | MS-01/02 |
| FR-RT-005 | UC-005 | runtime | INV-RT-005/011 | ADR-0003, 0018 | `CreateInstanceRequest.isolation` | AC-RT-005, AC-RT-016 | MS-01 |
| FR-RT-006 | UC-005 | runtime, gateway | INV-RT-007/008, INV-WS-013/016 | ADR-0024（取代 0016）, 0028, 0029, 0019（补充 0.5.0） | `SupervisorSpec`、`SupervisorService`（`SHARD_AGENT`）、`SnapshotHelperService`、`WorkloadIdentityService`、`VerifyWorkloadAttestation`、Supervisor 入口（gateway interfaces §7） | AC-RT-006, AC-RT-013, AC-RT-031, AC-NET-019 | MS-01 |
| FR-RT-007 | UC-005 | runtime | RegistryCredential | — | `RegistryCredentialService`（按 scope 判定权限，0.3.8） | AC-RT-007, AC-TEN-023 (8) | MS-01 |
| FR-RT-008 | UC-014 | runtime, workspace, storage | INV-RT-001/002/010 | ADR-0006, 0018 | `RuntimeProvider.ListInstances`/`WatchInstances`、`RuntimeEventSink.OnResync` | AC-RT-008, AC-RT-015, FS-006, FS-012, FS-041（卷见 FR-STO-008） | MS-01 |
| FR-RT-009 | UC-014, 026 | runtime | SM-Cluster | ADR-0018（补充 0.3.9） | `ClusterService.DrainCluster`（只写 Cluster 与 Shard 的 `DRAINING`）/`UncordonCluster`/`DecommissionCluster`、`UncordonShard`（0.4.0 起 P1） | AC-RT-009, AC-RT-021, AC-RT-029 | MS-02 |
| FR-RT-010 | — | runtime | WorkspaceClass.extendedResources | — | `ResourceSpec.extended` | **缺 AC（P2）** | MS-03 |
| FR-RT-011 | — | runtime | Capabilities（scopedManagement=false） | ADR-0001, 0018, 0024, 0028 | `RuntimeProvider`（docker 实现：sidecar 容器、`VerifyWorkloadAttestation` 的等价证据） | AC-RT-011, AC-RT-013 (9) | MS-02 |
| FR-RT-012 | UC-003, 014 | runtime | Shard.agentConnectivity, SMR-02 | ADR-0001, 0018 | `RuntimeAgentService.Connect` | AC-RT-012, FS-001 | MS-01 |
| FR-RT-013 | UC-003, 014, 018 | runtime, identity, workspace | Shard（Agent 字段）, ServiceIdentity(AGENT→shardId), INV-RT-009, INV-IAM-006 | ADR-0018, ADR-0035 | `RuntimeAgentService.Connect`（`Hello`/epoch）、`RuntimeProvider.AcquireLeadership`、`ClusterService.RotateShardAgentCredential` | AC-RT-014, AC-RT-019, AC-RT-022, AC-RT-024, AC-RT-025, AC-INV-RT-002, FS-002, FS-035~039 | MS-01（P0；0.6.3 含中继与撤销推送，T-RT-17）/MS-02（备用、多 Shard，0.6.3） |
| FR-RT-014 | UC-003, 017 | runtime, storage | Shard.providerScope, OWN-13, INV-RT-010/011 | ADR-0018 | `RuntimeProvider.Configure`/`ListUnownedObjects`、`ClusterService.CreateShard` | AC-RT-003, AC-RT-015, AC-RT-016, FS-040, FS-041, FS-043 | MS-01 |
| FR-RT-015 | UC-026 | runtime, workspace | SM-Shard（DRAINING、强制退役）, SMR-09, T15, T24 | ADR-0018（补充 0.3.9） | `ClusterService.DrainShard`（只写 Shard）/`UncordonShard`/`DecommissionShard`/`ForceDecommissionShard`、`WorkspaceAdminService.ListShardWorkspaces`/`ArchiveShardWorkspaces`/`PurgeShardDeletedWorkspaces`（0.4.0）、`ShardLossHandler`（回调接口）、`ClusterRegistry.LockForBinding`/`LockShardStatus` | AC-RT-018, AC-RT-029, AC-WS-029, FS-044, FS-057 | MS-02（管理员迁出路径与 Shard 级 uncordon，0.4.0，DQ-24；多 Shard 的排空、退役与强制退役，0.6.3） |
| FR-RT-016 | UC-014 | runtime, workspace | SM-Cluster、SMR-05/09、T24/T25 | ADR-0018（补充 0.3.6、0.3.7）, ADR-0020 | `ClusterService.ForceDecommissionCluster`、`ShardLossHandler`（回调接口） | AC-RT-020, AC-OBS-010, FS-022 | MS-01 |
| FR-NET-001 | UC-005 | gateway, runtime | Shard.workspaceDomain, INV-WS-013/016 | ADR-0005, 0011, 0026, 0029 | `GatewayService.WatchRoutes`（0.6.3 经 Agent 中继，`upstream_token` 删除；`entry_path`、`reserved_ports`、`instance_id`）、Envoy `ext_authz` 与上游 TLS（`workload_ca_bundle`）、Supervisor 入口 | AC-NET-001, AC-NET-018, AC-NET-019 | MS-01 |
| FR-NET-002 | — | gateway | Shard.pathHost | ADR-0005, 0011, 0021 | `GatewayService.GetShardConfig` | AC-NET-002, AC-NET-014 | MS-02 |
| FR-NET-003 | UC-005, 009 | gateway, identity, tenancy | INV-WS-010, INV-WS-013 | ADR-0005, 0009, 0012, 0021 | `/auth/workspace-access`、`GatewayService.ExchangeToken`、`WorkspaceAccessDecider`、`WorkspaceAccessIssuer`（gateway 模块，0.3.8） | AC-NET-003, AC-WS-009, AC-NET-014 | MS-01 |
| FR-NET-004 | UC-009 | gateway, workspace | C-016, INV-WS-013 | ADR-0012 | Gateway 入口行为契约（gateway interfaces §1） | AC-NET-004 | MS-01 |
| FR-NET-005 | UC-010 | gateway, runtime, workspace | SSHPublicKey, Workspace.sshHostPublicKey | ADR-0026 决策 5 与补充 0.6.0 §6, ADR-0029 | `/_idk/ssh`（gateway interfaces §1）、Supervisor 入口 `ssh`、`idekube ws ssh-config`/`ssh-proxy`、`ExchangeToken`、`GetWorkspaceSSHHostKey`、`WorkspaceSecrets.ssh_host_key` | AC-NET-005 | MS-01 |
| FR-NET-006 | UC-010 | gateway, runtime, CLI | — | ADR-0005, ADR-0029 | `/_idk/tunnel`、Supervisor 入口 `tunnel:<n>` | AC-NET-006 | MS-02 |
| FR-NET-007 | UC-003 | gateway | — | ADR-0005 | Gateway 配置 `tls` | AC-NET-007 | MS-01 |
| FR-NET-008 | UC-003 | gateway, runtime | Shard（0.6.1 删除 `gatewayMode`/`tunnelHost`/`tunnelEndpoints`） | ADR-0031（取代 ADR-0005 G2、ADR-0011 决策 7、ADR-0026 的隧道部分）, ADR-0029 | Gateway → `<Pod IP>:22998` 直连（gateway interfaces §7） | AC-NET-008, AC-NET-011 | MS-01 |
| FR-NET-009 | — | gateway | — | — | Gateway 配置 `limits` | AC-NET-009 | MS-02 |
| FR-NET-010 | UC-005 | gateway | — | ADR-0005 | `GatewayService.WatchRoutes`（本地缓存） | AC-NET-010, FS-013 | MS-01 |
| FR-NET-011 | UC-003, 005 | runtime（Shard 所有者）, gateway, workspace(scheduler), identity | Shard, SM-Shard, OWN-13, INV-WS-014, INV-IAM-006 | ADR-0011, 0018, 0035 | `ClusterService.CreateShard`、`GatewayService.GetShardConfig` | AC-NET-011, FS-028 | MS-01（default）/MS-02（多 Shard，0.6.3，OQ-045 decided） |
| FR-NET-012 | —（技术） | gateway, observability | — | ADR-0026 决策 8 | Envoy 访问日志格式模板（插件下发）、字段名常量（observability 库） | AC-NET-012 | MS-03（P2，默认关闭，0.6.3，OQ-035） |
| FR-NET-013 | UC-009 | gateway | INV-WS-013 | ADR-0026 决策 6（补充 0.6.4） | `ext_authz` 的 Fetch Metadata/`Origin` 检查（gateway spec §5.10）、host-only `idk_ws` | AC-NET-013 | MS-01（subdomain 模式，OQ-062 decided，0.6.4） |
| FR-NET-014 | UC-010 | gateway | — | ADR-0026 决策 4 | Envoy 443/80 监听、`/_idk/ssh`、`/_idk/tunnel` | AC-NET-015 | MS-01 |
| FR-NET-015 | UC-010 | gateway, runtime, identity | INV-IAM-003 | ADR-0026 决策 9 与补充 0.6.0 §4, ADR-0029 决策 5 | Supervisor 入口的 `X-IDK-Session`（gateway interfaces §7）与 `SupervisorService.ApplyRevocations`（0.6.3，Agent leader 推送）、`max_stream_duration`、`WatchRevocations` | AC-NET-016, AC-NET-017, FS-014, FS-063 | MS-01 |
| FR-STO-001 | UC-005 | storage, runtime | Volume, INV-STO-001 | ADR-0001 | `RuntimeProvider.CreateVolume`、`VolumeRegistry` | AC-STO-001 | MS-01 |
| FR-STO-002 | UC-008 | storage, runtime | Snapshot | — | `RuntimeProvider.ExecSnapshot`、`SnapshotStore.PresignUpload` | AC-STO-002 | MS-02 |
| FR-STO-003 | UC-020 | storage, workspace | INV-WS-007 | — | `RuntimeProvider.RestoreVolume` | AC-STO-003 | MS-02 |
| FR-STO-004 | UC-017 | storage, plugin-framework | SnapshotStore | ADR-0007 | `idekube.plugin.snapshotstore.v1.SnapshotStore` | AC-STO-004 | MS-02 |
| FR-STO-005 | UC-016 | storage | INV-STO-003, INV-STO-006/007 | ADR-0027 | `SnapshotStore.List`/`Delete`、删除检查（`db.RecoveryState.Snapshot` + `snapshot_stores.reconciled_generation`，0.6.0）、`UnrecordedSnapshotObjectAdminService` | AC-STO-005, AC-STO-010 | MS-02 |
| FR-STO-006 | UC-011 | storage, observability | UsageRecord | — | `StorageUsageService` | AC-STO-006 | MS-02 |
| FR-STO-007 | — | storage | — | — | `PutMeta.sse` | AC-STO-007（含归档原子性） | MS-02 |
| FR-STO-008 | —（技术） | storage, runtime | OrphanVolume, SM-OrphanVolume, INV-STO-005/006/007, INV-RT-010 | ADR-0006, 0018, 0027 | `OrphanVolumeAdminService`、`OrphanVolumeGC`（完整列表）、`WorkspaceReader`、删除检查（0.6.0） | AC-STO-008, AC-STO-009, AC-RT-008, FS-012, FS-058~061 | MS-01/MS-02（删除前保存） |
| FR-STO-009 | UC-032 | storage, workspace | UnrecordedSnapshotObject, OrphanVolume, condition RecoveryReviewRequired | ADR-0030 决策 8, ADR-0027（含补充 0.6.0） | `AdoptOrphanVolume{recreate}`、`UnrecordedSnapshotObjectAdminService`（`AdoptSnapshotObject{recreate}`）、`WorkspaceCommands.AdoptVolume`/`RecreateForAdoption`/`MarkRecoveryReview` | AC-STO-010, AC-NFR-OPS-004 (5) | MS-02 |
| FR-SCM-001 | UC-005 | scm | SCMConnection | ADR-0007 | `idekube.plugin.scm.v1.SCMProvider` | AC-SCM-001 | MS-01 |
| FR-SCM-002 | UC-005 | scm, runtime(supervisor) | SCMAuthorization | — | `SCMAuthorizationService`、`SCMProvider.GetGitCredential` | AC-SCM-002, FS-017 | MS-01 |
| FR-SCM-003 | UC-030 | scm, workspace | Project, Workspace.source | ADR-0006（补充 0.3.9） | `ProjectService`、Config Resolver | AC-SCM-003, AC-WS-028 | MS-01 |
| FR-SCM-004 | UC-005 | scm | StartContext | — | `ContextService.ResolveContext`、`SCMProvider.ParseContextURL` | AC-SCM-004 | MS-01 |
| FR-SCM-005 | — | scm | — | — | `SCMProvider.RegisterWebhook`/`ParseWebhook` | AC-SCM-005 | MS-02 |
| FR-SCM-006 | — | scm | DeployKey | — | `DeployKeyService` | AC-SCM-006 | MS-02 |
| FR-OBS-001 | UC-012 | observability | AuditEvent, INV-OBS-001/002 | ADR-0004, 0014 | `Auditor`、db `outbox`（`category = AUDIT`；0.3.9 起取代 `audit_outbox`，0.4.0 更正此处旧名，ARCH-078） | AC-OBS-001, FS-018 | MS-01 |
| FR-OBS-002 | —（技术） | 全部 | — | — | `/metrics`、`Metrics()` | AC-OBS-002 | MS-01 |
| FR-OBS-003 | 全部（横切，0.3.7 补标） | 全部 | — | — | `Logger`、`RedactAttr` | AC-OBS-003, AC-NET-012（共享字段与脱敏） | MS-01 |
| FR-OBS-004 | — | 全部 | — | ADR-0001 | `Tracer` | AC-OBS-004 | MS-02 |
| FR-OBS-005 | UC-011 | observability | UsageRecord, INV-OBS-004 | — | `UsageService`、`UsageRecorder` | AC-OBS-005 | MS-02 |
| FR-OBS-006 | UC-012 | observability | — | ADR-0009 | `AuditService` | AC-OBS-006 | MS-02 |
| FR-OBS-007 | UC-001, 018 | 全部 | — | — | `/healthz`、`/readyz` | AC-OBS-007 | MS-01 |
| FR-OBS-008 | UC-007 | observability, workspace | — | ADR-0007 | `notify.notifier.v1`（email）、控制台通知、`IDENotificationQueue`（workspace，best-effort） | AC-OBS-008 | MS-01/02 |
| FR-OBS-009 | UC-005, 012 | observability, gateway | INV-OBS-005 | ADR-0014 | `LocalAuditLog`、`GatewayService.ReportAuditEvents` | AC-OBS-009, AC-ADM-008, FS-013, FS-030 | MS-01 |
| FR-OBS-010 | UC-002, 013, 014 | observability（服务部分）, identity, workspace | NotificationRule、`notification_deliveries` | ADR-0020（补充 0.3.7/0.3.8）, ADR-0017（补充 0.3.7/0.3.8） | `notify.notifier.v1`（内置 `email`）、`UserDirectory.VerifiedEmail`、`NotificationAdminService`（含 `ListTeamDeliveries`/`ListPlatformDeliveries`）、db `OutboxCursor`（0.3.9） | AC-OBS-010, AC-RT-020, AC-IAM-018, AC-IAM-022（0.7.0 迁移通知；AC-IAM-003/016 的关联通知删除）, FS-053 | MS-01 |
| FR-PLG-001 | UC-017 | plugin-framework | ExtensionPoint | ADR-0007 | `PluginInfo`、`Point` | AC-PLG-001 | MS-01 |
| FR-PLG-002 | —（技术） | plugin-framework, 各进程组装层 | INV-PLG-001/002 | ADR-0007, 0015 | `Point.Register`/`Build` | AC-PLG-002, AC-PLG-007（0.7.2 按部分：MS-00 内置插件、MS-01 依赖 Agent、MS-02 外部 fake Provider） | MS-00/MS-01/MS-02 |
| FR-PLG-003 | UC-013, 017 | plugin-framework | SM-Plugin | ADR-0007 | `PluginInfo.Describe`（握手） | AC-PLG-003 | MS-02 |
| FR-PLG-004 | UC-017 | plugin-framework | — | ADR-0007, 0015 | 配置 `plugins:`（字段按 plugin-framework spec §7，0.7.1；`methodTimeouts` 0.7.2 decided，OQ-091）；审计 Sink 在 `observability.audit.sinks[]` | AC-PLG-004 | MS-01 |
| FR-PLG-005 | UC-013 | plugin-framework | INV-PLG-002/003 | ADR-0007 | `PluginInfo.Health` | AC-PLG-005, FS-019 | MS-02 |
| FR-PLG-006 | UC-017 | plugin-framework | — | ADR-0007 | `pkg/plugin/sdk`、`idekube plugin conformance` | AC-PLG-006 | MS-02 |
| FR-ADM-001 | UC-001 | 全部 | — | — | `idekube-platform config validate` | AC-ADM-001 | MS-01 |
| FR-ADM-002 | UC-028 | workspace, tenancy, scm | WorkspaceClass, INV-WS-011 | — | `WorkspaceClassService`（`DeprecateWorkspaceClass` 返回受影响的引用） | AC-ADM-002 | MS-01 |
| FR-ADM-003 | UC-004, 011 | tenancy | platform_policies | — | `PlatformAdminService` | AC-ADM-003 | MS-01 |
| FR-ADM-004 | 全部 | console | — | ADR-0008 | 公共 API（Connect） | AC-ADM-004 | MS-01/02 |
| FR-ADM-005 | UC-010 | CLI | — | ADR-0008 | `idekube` CLI（含 `ws ssh-config`/`ws ssh-proxy`，Linux/macOS/Windows） | AC-ADM-005, AC-NET-005 | MS-01 |
| FR-ADM-006 | UC-015, 024 | identity, tenancy | SM-User, User, INV-TEN-017 | ADR-0017, ADR-0037 | `UserAdminService`（0.7.0 含 `MigrateUserRealm`、`ListUsers{realm}`） | AC-ADM-006, AC-TEN-021/022, AC-IAM-022 | MS-01（platform-admin 执行）/MS-03（委派）；迁移 MS-02 |
| FR-ADM-007 | UC-018 | 全部 | — | ADR-0004, 0019 | `idekube-platform migrate` | AC-ADM-007, AC-ADM-009 | MS-01（P0）/MS-02（N-1） |
| FR-ADM-008 | UC-018, UC-027, UC-032 | 全部（`idekube-platform`）、observability, db | AuditEvent（actor `OPERATOR`） | ADR-0014（补充）, ADR-0019（补充）, ADR-0022 | `idekube-platform migrate`/`admin keys rotate`/`admin preflight`/`admin outbox unregister-consumer`/`admin recovery *`（0.5.0）、`LocalAuditLog` | AC-ADM-008, AC-ADM-010 | MS-01 |
| FR-ADM-009 | UC-032 | db, runtime, storage, identity, gateway, workspace | PlatformRecovery（db_identity）, SM-PlatformRecovery, INV-STO-007, INV-OBS-006 | ADR-0030, ADR-0027（补充 0.6.0）, ADR-0022（决策 1~3） | `db.RecoveryState`（`Snapshot`/`ReportEvidence`）、`db.GenerationChangeHook`、连接建立钩子、`admin recovery begin\|report\|hold\|release\|dismiss-evidence`、`admin recovery revoke-sessions`（ADR-0033）、`GatewayService.ReportLostRevocations`、`iam.RevocationReapplier`、`ClusterRegistry.ReconciledGeneration` | AC-ADM-010, AC-ADM-011, AC-NFR-OPS-004, FS-051 | MS-01（身份检测、世代变更、按范围暂停）/MS-02（回灌、收养并重建） |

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
| NFR-AVL-002 | P0 / MS-01 | ADR-0026（插件缓存、Envoy 保留配置、最长连接时长）、ADR-0031（0.6.1 删除 tunnel 模式）、ADR-0028（证书续签不依赖控制面）、ADR-0014（降级期审计） | AC-NET-010、AC-NET-016 (4)、AC-NET-017 (7)、AC-OBS-009、FS-013 |
| NFR-AVL-003 | P0 / MS-01 | ADR-0001、0018 | AC-RT-012、AC-RT-017、FS-001、FS-034 |
| NFR-AVL-004 | P1 / MS-02 | ADR-0004、0006 | AC-NFR-AVL-004 |
| NFR-AVL-005 | P0 / MS-01 | ADR-0006（幂等） | AC-NFR-AVL-005、FS-008 |
| NFR-AVL-006 | P0 / MS-01 | INV-WS-007 | AC-NFR-AVL-006（MS-01）、AC-STO-007（归档原子性，MS-02）、FS-010 |
| NFR-AVL-007 | P0 / MS-01 | INV-WS-008、state-machines §1.5 | AC-NFR-AVL-007、AC-WS-024、FS-004 |
| NFR-AVL-008 | P1 / MS-02 | ADR-0018 §4/§5 与补充 §1、INV-RT-009 | AC-RT-014、AC-RT-024、AC-NFR-AVL-008、FS-002、FS-035、FS-038、FS-039 |
| NFR-SEC-001 | P0 / MS-01 | system-context §3、FR-NET-007、ADR-0028、ADR-0029 决策 4（Gateway → Supervisor TLS，OQ-033 关闭） | AC-NFR-SEC-001、AC-NET-019 (1) |
| NFR-SEC-002 | P0 / MS-01 | 信封加密、KeyProvider、Helm `maxUnavailable: 0` + 启动中进程 fail-closed（ADR-0019 补充 0.3.7） | AC-NFR-SEC-002、FS-047 |
| NFR-SEC-003 | P0 / MS-01 | ADR-0009、ADR-0017（含补充） | AC-TEN-003、AC-TEN-020、AC-TEN-021、AC-TEN-023、AC-NET-003 |
| NFR-SEC-004 | P0 / MS-01 | ADR-0003、ADR-0023 决策 3、ADR-0029 决策 2、runtime §5.2 | AC-NFR-SEC-004、AC-NET-019、AC-RT-002、AC-RT-005、AC-RT-027 |
| NFR-SEC-005 | P0 / MS-01 | identity spec、ADR-0011/0018（按 Shard 的凭据与轮换协议）、ADR-0028（工作负载证书）、ADR-0033（管理员 `revoke-sessions` 的全局撤销）、INV-IAM-007 | AC-IAM-012、AC-NET-011、AC-RT-013、AC-RT-019、AC-RT-025、AC-WS-009、AC-ADM-010 (3) |
| NFR-SEC-006 | P1 / MS-02 | 发布流程 | AC-NFR-SEC-006 |
| NFR-SEC-007 | P1 / MS-02 | identity/gateway 限流 | AC-NFR-SEC-007 |
| NFR-SEC-008 | P0 / MS-01 | observability 脱敏 | AC-OBS-003 |
| NFR-SEC-009 | P0 / MS-01 | ADR-0005（cookie 作用域；工作空间之间的隔离不在本 NFR，见 FR-NET-013）、ADR-0021（控制台与工作空间入口不重叠，0.3.8）、INV-IAM-008 | AC-NFR-SEC-009、AC-NET-003、AC-NET-014、FS-052 |
| NFR-SEC-010 | P0 / MS-01 | ADR-0024 决策 5 与补充 0.6.0、ADR-0028、runtime spec §5.2/§5.3、data-flow §2、storage spec §5.1 | AC-NFR-SEC-010、AC-RT-013、AC-RT-032、AC-SCM-002、AC-WS-008、FS-031 |
| NFR-SEC-011 | P0 / MS-01 | ADR-0018 §11 与补充 0.5.0、ADR-0028 决策 6、ADR-0035 决策 6、runtime spec §5.2（只有 namespace 内权限、无 Secret list/watch、`issuer` 分离，OQ-044 decided，0.6.3） | AC-NFR-SEC-011、AC-RT-019 |
| NFR-OBS-001 | P0 / MS-01 | observability §6 | AC-NFR-OBS-001 |
| NFR-OBS-002 | P0 / MS-01 | observability §3（Logging、Tracing） | AC-NFR-OBS-002 |
| NFR-OBS-003 | P0 / MS-01 | ADR-0014、ADR-0004（补充 0.4.0：消费者三类） | AC-OBS-001、AC-OBS-009、AC-ADM-008、AC-OBS-011 |
| NFR-OBS-004 | P1 / MS-02 | 状态订阅 | AC-WS-010 |
| NFR-OBS-005 | P1 / MS-02 | observability §6（数据面 SLI） | AC-NFR-OBS-005（目标值待 OQ-059） |
| NFR-ISO-001 | P0 / MS-01 | ADR-0003、ADR-0020（`db.TenantScope`） | AC-NFR-ISO-001 |
| NFR-ISO-002 | P0 / MS-01 | tenancy §5.2 | AC-TEN-006、FS-007 |
| NFR-ISO-003 | P1 / MS-02 | ADR-0003（补充 0.3.7、0.3.8：删除 `dedicated-cluster`）、ADR-0018 §10 与补充 0.3.8 §3 | AC-NFR-ISO-003、AC-RT-016、FS-043 |
| NFR-ISO-004 | P1 / MS-02 | gateway 限流、class limits、API 限流 | AC-NFR-ISO-004、AC-NET-009 |
| NFR-PERF-001 | P0 / MS-01 | — | AC-NFR-PERF-001 |
| NFR-PERF-002 | P0 / MS-01 | — | AC-NFR-PERF-002 |
| NFR-PERF-003 | P1 / MS-02 | — | AC-NFR-PERF-003 |
| NFR-PERF-004 | P1 / MS-02 | ADR-0005、ADR-0029 决策 7 | AC-NFR-PERF-004 |
| NFR-PERF-005 | P1 / MS-02 | — | AC-NFR-PERF-005 |
| NFR-PERF-006 | P1 / MS-02 | — | AC-NFR-PERF-006 |
| NFR-OPS-001 | P0 / MS-01（Helm + 二进制）、P1 / MS-02（Compose） | ADR-0019；db spec §4.5（安装文档：共享 PostgreSQL 实例的影响与会话超时，0.4.0） | AC-NFR-OPS-001（MS-01：Helm 与单二进制安装后 UC-005 冒烟；MS-02：Compose 与 `make dev-up` 计时；0.3.7 补齐，PR-033）、AC-OBS-011 (6)、FS-056 |
| NFR-OPS-002 | P0 / MS-01 | ADR-0019 | AC-ADM-001 |
| NFR-OPS-003 | P0 / MS-01 | ADR-0019 | AC-ADM-009、AC-ADM-007 |
| NFR-OPS-004 | P1 / MS-02（身份检测、世代变更与按范围暂停 P0 / MS-01） | ADR-0022（决策 1~3；补充 0.6.1：档 A，OQ-066 decided）、ADR-0030、ADR-0033、ADR-0027（补充 0.6.0）、db spec §4.1/§4.7、data-flow §13、UC-032 | AC-NFR-OPS-004、AC-ADM-010、AC-ADM-011、AC-STO-009、FS-051、FS-058 |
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
| INV-IAM-* | identity；INV-IAM-006 的 Gateway 部分由 gateway 子系统的 GatewayService 鉴权执行（0.6.1 删除 TunnelService），Agent 部分由 runtime 的 Agent Endpoint 执行（0.3.4）；INV-IAM-007 由签发端点（tenancy `WorkspaceAccessScope`）与 Gateway 端口策略执行（0.3.6）；INV-IAM-008 由 runtime 的 Shard 写入校验、server/Gateway 的启动校验（规范化比较）、server 的会话 cookie 主机检查与 Gateway 转发管线执行（0.3.8/0.3.9）；INV-IAM-009 deprecated（0.7.0）；INV-IAM-002/010 由 `identities.UNIQUE(user_id)` 与 `users` 的部分唯一索引执行，INV-IAM-011 由迁移的单一事务与 `users` → `identities` 加锁顺序执行（0.7.0，ADR-0037） | AC-INV-IAM-001, AC-IAM-003, AC-IAM-021, AC-IAM-022, AC-IAM-012, AC-NET-011, AC-NET-014, AC-RT-019, AC-WS-009, AC-TEN-022, AC-TEN-024 |
| INV-WS-* | workspace（Reconciler 守卫 + DB 部分唯一索引 + Shard 绑定双向守卫 + 按 Shard 的累计失联顺延）、gateway（INV-WS-013 无匿名旁路）；0.5.0：INV-WS-015 由 workspace 的 `WorkspaceTemplateClassValidator` 执行，INV-WS-016 由 API 校验、Supervisor 端口发现与 Gateway 认证插件执行 | AC-INV-WS-001, AC-WS-031, AC-WS-032, AC-NET-018, AC-WS-012, AC-WS-021, AC-NET-004, AC-NET-011, AC-RT-017 |
| INV-RT-* | runtime（Resync）+ workspace Scheduler；INV-RT-007/008 由 Agent、Provider 与一致性测试执行；INV-RT-009 由本地选主 + `shard_leases` epoch 执行；INV-RT-012 由获取语句的 `GREATEST` 规则执行（0.3.6）；INV-RT-010/011 由 Provider 前置条件、控制面全局 ID 查找与一致性测试执行（0.3.4） | AC-INV-RT-001, AC-INV-RT-002, AC-RT-005/008/013~016/019/024, AC-NFR-SEC-010 |
| INV-STO-* | storage（含孤儿卷 GC 与快照对象 GC；0.5.0：INV-STO-006 只依据墓碑记录删除；0.6.0：INV-STO-007 为按范围的世代对账与 `deletion_not_before`，由 db 的 `RecoveryState.Snapshot` 与各范围的已对账世代提供） | AC-INV-STO-001, AC-STO-005, AC-STO-008, AC-STO-009, AC-STO-010, AC-ADM-010 |
| INV-OBS-* | observability（中间件、本地审计文件库）、gateway（INV-OBS-005）、db（INV-OBS-006：`WatermarkPredicate` 与 `OutboxCursor`，0.4.0 | AC-INV-OBS-001, AC-OBS-009, AC-OBS-011, AC-IAM-019 |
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
| UC-015 | FS-014, FS-055 |
| UC-016 | FS-012 |
| UC-018 | FS-008, 021, 039, 045, 047, 050, 056 |
| UC-027 | FS-013 |
| UC-020 | FS-010, FS-054 |
| UC-021 | FS-027 |
| UC-022 | FS-026 |
| UC-023 | FS-029, 049 |
| UC-024 | FS-032 |
| UC-025 | FS-033 |
| UC-026 | FS-044, FS-054, FS-057 |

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

## 5.11 0.3.9 变更影响（2026-10-18 三份复审与用户裁决）

| 变更 | 受影响 ID |
|---|---|
| 邮箱的已验证状态：外部 IdP 一律视为已验证，local 只有 platform-admin 或部署配置写入时为已验证；自动关联要求目标邮箱已验证（用户裁决 1；PR-048、REL-060、DQ-17；OQ-063 decided） | FR-IAM-015（新）、FR-IAM-003、FR-OBS-010、domain-model（User、Identity）、identity spec/interfaces（`primary_email_verified`）、data-flow §1、UC-002/013、AC-IAM-016、AC-IAM-018（新）、AC-OBS-010 (7)、README §5/§7 |
| 自动关联对映射之后的状态求值，并与平台角色授予在 `users` 行上串行化（ARCH-067、REL-059） | FR-IAM-003、INV-IAM-009（新）、ADR-0020（补充 0.3.9 §5/§6）、identity spec/interfaces（`PlatformRoleReader`）、tenancy spec/interfaces、data-flow §1、AC-IAM-016 (7)(8)、§6 序列化点 |
| 取消待定归档为独立 RPC 与权限，`stop` 对已停止的工作空间纯幂等（用户裁决 2；PR-045、DQ-14） | FR-WS-006/014、FR-TEN-003、SM-Workspace §1.4/T12/T14、domain-model §4、ADR-0006（补充 0.3.9）、ADR-0017（补充 0.3.9）、workspace spec §10 与 interfaces、UC-020、AC-WS-027、AC-TEN-023 (9) |
| 归档与 Shard 无关：删除排空归档、排空通知与相关字段/事件/错误码；增加立即归档、管理员的 `ArchiveShardWorkspaces`；恢复不选 `CORDONED`/`DRAINING`；重试耗尽后的 `RetryArchive` 与 `archiveAttempts` 清零（用户裁决 3 及补充；REL-061、ARCH-063、PR-046/051、DQ-15） | FR-WS-006、FR-WS-023（删除）、FR-RT-009/015、FR-OBS-010 (2)（删除）、FR-TEN-003/020、SM-Workspace T8/T11/T12/T14/T15/T25、SM-Shard、SM-Cluster、SMR-05、domain-model（Workspace、Cluster、Shard、condition、事件、§7）、INV-WS-009、ADR-0006/0018（补充 0.3.9）、runtime spec/interfaces、workspace spec/interfaces、observability spec、gateway spec §5.8、data-flow §6/§12、UC-020/026、AC-RT-018/021、AC-WS-027/029（新）、FS-054、milestones、implementation-plan |
| 工作空间来源不可变、设置只在停止时修改、Team/Project 侧修改在下次启动时生效（用户裁决 4；PR-047、DQ-16） | FR-WS-024（新）、FR-WS-007/008、FR-SCM-003、INV-WS-011、domain-model（Workspace、Project）、ADR-0006（补充 0.3.9）、workspace spec §4/§5.4/§10 与 interfaces、scm spec/interfaces、UC-030、AC-WS-026/028（新）、AC-SCM-003 |
| 内置邮件事件分优先级（用户裁决 5；REL-062） | FR-OBS-010、observability spec §3/§4/§9、AC-OBS-010 (10)、FS-053 |
| 控制台与工作空间同源的直接修正：规范化比较、只在控制台主机上签发与接受会话 cookie、按主机分流、`Authorization` 识别规则，删除"三层互相独立"（用户裁决 6；REL-058、ARCH-070） | ADR-0021（补充 0.3.9 与删除线）、NFR-SEC-009、INV-IAM-008、identity spec §6、gateway spec §5.3/§5.8 与 interfaces、architecture §3、system-context §4、data-flow §1/§3、AC-NET-014、FS-052 |
| 每个 RPC 恰好一个权限，拆分按字段或作用域取权限的 RPC（用户裁决 7；ARCH-068） | FR-TEN-020、ADR-0017（补充 0.3.9）、identity/runtime/observability/workspace/storage interfaces、§6.1、AC-TEN-023、AC-ADM-006 |
| SMTP 无幂等键的例外：重试次数统一、参数归宿主、确定的 `Message-ID`（用户裁决 8；ARCH-069） | FR-OBS-010、observability spec/interfaces、AC-OBS-010 (3)(11) |
| outbox 提交水位游标、单表归 db（ARCH-065、REL-063） | ADR-0004/0014（补充 0.3.9）、04-subsystems/db（新）、observability spec、data-flow §7/§11、architecture §6、AC-OBS-010 (10)(12)、FS-053 |
| db 的 04 层规格与跨模块边界类型；`LockForBinding` 与统一加锁顺序（ARCH-066、ARCH-064） | 04-subsystems/db（新）、ADR-0018/0020（补充 0.3.9）、全部 interfaces 的类型补齐、SMR-09、runtime spec §5.1/§10、workspace spec §5.2/§10、AC-RT-020、§6 检查 |
| WorkspaceClass 弃用的连带影响（PR-044）；验收与里程碑对齐（PR-049）；`ArchiveUnavailable` 的呈现（PR-050）；归档删卷无法确认与 T12 的命令入口（REL-064）；文本残留（ARCH-071 (2)(3)） | FR-ADM-002、UC-028、tenancy spec/interfaces、AC-ADM-002、AC-NFR-ISO-003、FR-WS-008 优先级、milestones MS-01、SM-Workspace T12/T13/§1.5、INV-WS-008、storage spec、AC-WS-024、ADR-0020（补充 0.3.9 §3/§4）、architecture §5 |

## 5.12 0.4.0 变更影响（2026-10-19 三份 Round 5 复审与用户裁决）

| 变更 | 受影响 ID |
|---|---|
| 工作空间设置拆出 `workspace.settings.update`，运维与职能角色不持有；只有 owner 本人的固定取消待定归档；非 owner 写入的 `envOverrides` 受受限名单约束（用户裁决 1；PR-052、REL-066、PR-057 (3)、DQ-21） | FR-TEN-003/022、FR-WS-008/014/024、ADR-0017（补充 0.4.0）、workspace spec §5.3/§5.4/§10 与 interfaces、domain-model（`pinnedBy`）、INV-WS-009、UC-020/025/030、AC-TEN-023 (10)、AC-WS-026/027、§6.1 |
| 计划内退役必须能完成：管理员归档不可由 owner 取消、停止后归档、`FAILED` 归档（T27）、提前清除持卷的 `DELETED`、按 Shard 列出剩余工作空间；断开 Agent 再强制退役不是退役手段（用户裁决 2 及补充；REL-070、PR-054、DQ-22） | FR-WS-006、FR-RT-015、FR-TEN-020（`workspace.purge.shard`）、SM-Workspace T8/T11/T12/T22/T27、SM-Shard、ADR-0006/0017/0018（补充 0.4.0）、workspace spec §5.7 与 interfaces、runtime spec §5.4/§9 与 runbook、data-flow §11/§12、UC-026、AC-WS-029、AC-RT-029（新）、FS-057（新） |
| 撤销同事务写入、提交水位读取与周期全量校正；数据库会话超时；共享 PostgreSQL 实例的安装说明（用户裁决 3；REL-065、ARCH-073、REL-069） | FR-IAM-008、INV-IAM-003、INV-OBS-006（新）、NFR-OPS-001、ADR-0004/0020（补充 0.4.0）、identity spec/interfaces（`RevocationWriter`/`RevocationReader`）、tenancy spec §5.8 与 interfaces、gateway spec/interfaces、db spec §4.1/§4.5、data-flow §1、AC-IAM-019（新）、AC-OBS-011（新）、FS-055/056（新）、§6 新检查 |
| 批量管理操作每个工作空间一个短事务（"一个 RPC 一个事务"的明文例外）（用户裁决 4；REL-069） | ADR-0004（补充 0.4.0 第 4 条）、db spec §4.6 与 interfaces（`BatchRunner`）、workspace spec §10 与 interfaces（`WorkspaceBatchResponse`）、architecture §9、AC-WS-029 (5) |
| 每个 RPC 恰好一个授权声明（用户 `permission` / 服务 `principal`）；全部 RPC 在定义行声明权限（用户裁决 5；ARCH-076、架构 DQ） | ADR-0017（补充 0.4.0 第 1 条）、FR-TEN-020、全部 interfaces（`AgentRegistrationService` 拆出）、architecture §9、AC-TEN-023 (1)、§6 检查 |
| `MoveTeam` 与 `TransferWorkspace` 拆为发送与接收（用户裁决 6；OQ-065 decided） | FR-TEN-003/016、FR-WS-013、domain-model（TeamMove、WorkspaceTransfer、OWN-16）、SM-TeamMove/SM-WorkspaceTransfer（新）、tenancy spec §5.10 与 interfaces、workspace spec §5.8 与 interfaces、AC-TEN-016、AC-WS-030（新） |
| RPC 命名 `<Verb><My\|Team\|Platform><Noun>`（用户裁决 7；ARCH-078） | ADR-0008（补充 0.4.0）、tenancy/workspace/observability interfaces、FR-TEN-020/021、AC、implementation-plan |
| DQ-18 维持 `own`；DQ-19 `workspace.archive.shard`/`.retry` 加入 `platform-workspace-operator`；DQ-23 退役提示的呈现面与地址变更；DQ-24 退役能力提前到 MS-02（用户裁决 8、9、11、12；PR-053、PR-056） | FR-TEN-020/022、FR-RT-009/015、FR-WS-006、workspace interfaces（`shard_retiring`、`archive_available`、`EndpointChanged`）、gateway 404 文案、UC-026、milestones、implementation-plan（T-WS-16、T-RT-10/15） |
| IdP 的 `emailVerifiedPolicy`（用户裁决 10；OQ-064 decided；0.6.4：运行时动态配置项、修改即时生效） | FR-IAM-003/015、domain-model（Identity.emailVerifiedClaim）、identity spec/interfaces、ADR-0017（补充 0.4.0 第 5 条、补充 0.6.4）、AC-IAM-016 (1)、AC-IAM-018 (5)、README §7 |
| outbox 消费者三类与登记表、广播读取、分批清理、配置驱动消费者的注销（ARCH-072、ARCH-075、REL-068） | db spec §3/§4.1/§4.3/§4.4 与 interfaces、ADR-0004（补充 0.4.0）、observability spec/interfaces、gateway interfaces、FR-ADM-008（`admin outbox unregister-consumer`）、AC-OBS-011、AC-ADM-008、§6 新检查 |
| 子树作用域由 tenancy 解析（ARCH-074）；写回先锁工作空间行、统一加锁顺序加入 `workspaces`/`volumes`（REL-069、ARCH-075 (5)）；`LockShardStatus`（ARCH-080）；授予先锁 `users` 行（REL-071） | db spec §4.2、ADR-0018/0020（补充 0.4.0）、tenancy interfaces（`TeamTree.SubtreeScope`）、runtime spec/interfaces、workspace spec §5.1、INV-TEN-008、AC-INV-TEN-001、AC-RT-020、§6 序列化点表 |
| 系统路径改经 `CancelArchive`（REL-067）；内容初始化标记（REL-073）；有效设置的来源、影响确认与恢复卷大小（PR-055、REL-074）；可信代理（REL-072） | SM-Workspace T14/T15/T18、SMR-09、workspace spec/interfaces、tenancy §5.11、scm interfaces、storage spec、ADR-0006/0021（补充 0.4.0）、NFR-SEC-009、AC-WS-027/028、AC-RT-018、AC-NET-014 (9) |
| proto 判据与协议帧（ARCH-077）；data-flow §11 加锁顺序与 NOTIFY 通道（ARCH-079）；文本残留与 AC 里程碑标注（PR-057、PR-058） | runtime/gateway/observability interfaces、data-flow §11、AC-OBS-010 (2)、AC-TEN-023 (9)、AC-WS-026、README §7、implementation-plan T-BASE-12 |

## 5.13 0.5.0 变更影响（所有者 issue #1~#7，2026-10-16）

| 变更 | 受影响 ID |
|---|---|
| #5 不使用 CRD；数据库灾备档位、回退迹象、恢复模式、安全状态重建与收紧事件重放、派生资源对账与放行条件 | C-005、A-004、AP-1、ADR-0022（新）、ADR-0004（补充 0.5.0）、NFR-OPS-004、FR-ADM-008/009（新）、FR-STO-009（新）、SM-PlatformRecovery（新）、SM-Workspace T28（新）、INV-STO-007（新）、db spec §4.7 与 interfaces、data-flow §13（新）、UC-032（新）、AC-ADM-010/011（新）、AC-NFR-OPS-004、FS-051、FS-058（新）、T-BASE-13（新）、T-OPS-01、OQ-053（decided）、OQ-066/067（新） |
| #1 idekube-container 镜像契约 v1、支持范围、PSS baseline 主容器、资源要求、平台入口端口、JetBrains 经 SSH | A-006、A-007（被取代）、A-015/016（新）、C-003、ADR-0023（新）、FR-RT-002/005、FR-WS-002/009/015、NFR-SEC-004、NFR-PORT-004、INV-WS-016（新）、runtime spec §5.2/§5.7（新）/§12、AC-RT-002/006/030（新）、AC-NET-018（新）、AC-WS-015、FS-064（新）、T-RT-05、T-QA-05（新）、OQ-004、OQ-070/071（新） |
| #2 Supervisor 原生 sidecar（带外数据操作）、Agent 主动连接与新形式的实例身份证明、Agent 无集群级权限、工作空间机密按类型投递 | ADR-0024（新）、ADR-0016（superseded）、ADR-0018/0019（补充 0.5.0）、FR-RT-006/011、FR-IAM-012、FR-WS-003/008/017/020、FR-OBS-008、NFR-SEC-010/011、NFR-OPS-005、A-017（新）、INV-RT-007/008、INV-IAM-006、runtime spec §5.1~§5.3/§9/§12 与 interfaces §1/§3、storage spec §5.1、data-flow §2/§4/§6、system-context §3、AC-IAM-012、AC-RT-013/019/027/031（新）/032（新）、AC-NFR-SEC-010/011、AC-WS-017/020、FS-005/031/038、FS-062（新）、T-RT-04/06/09、OQ-032、OQ-044/055（open，新默认） |
| #3 模板（暂定名）与 WorkspaceClass 的组合、两阶段配置解析、版本/撤回/弃用、能力校验、`template.manage` | ADR-0025（新）、ADR-0017（补充 0.5.0）、FR-WS-001/007/011/015/024、FR-WS-025（新）、FR-TEN-008/019/020、FR-ADM-003、FR-SCM（`GetFile`）、domain-model（Template、TemplateVersion、WorkspaceClass、TeamSettings、Project、Workspace）、SM-Template（新）、INV-WS-015（新）、workspace spec §5.4/§5.9（新）与 interfaces、UC-005/031（新）、AC-WS-011/031~033（新）、T-WS-07/10/18（新）、§6.1、OQ-068/069/077（新） |
| #4 Gateway：Envoy + 认证插件、本地 xDS、只经 443、SSH over WebSocket、浏览器隔离、凭据转发、会话守卫与最长连接时长、隧道 token | ADR-0026（新）、ADR-0005/0011（superseded 部分与补充）、ADR-0014（补充 0.5.0）、FR-NET-001~013、FR-NET-014/015（新）、FR-IAM-008/011、NFR-AVL-002、NFR-OPS-001、NFR-PERF-004、NFR-SCA-004、NFR-SEC-001/005、INV-IAM-003、INV-WS-013、gateway spec 与 interfaces（重写）、identity spec、data-flow §3、architecture §2/§3/§8/§10、system-context、UC-010、AC-NET-001/002/004/005/008/010/012/013、AC-NET-015~017（新）、FS-013/014/025、FS-063（新）、T-NET-01~13、T-NET-15/16（新）、T-CLI-02、OQ-016/018（decided）、OQ-033/034/035/047/054（open）、OQ-072/073/075/076（新） |
| #6 资源 GC：墓碑记录为唯一删除依据、无记录对象不自动删除、ID 高水位改为回退检测、完整列表、删除前一致性复核、删除闸门、响应丢失 | ADR-0027（新）、FR-STO-005/008、FR-RT-008、SM-OrphanVolume（改写）、INV-RT-002、INV-STO-003/005、INV-STO-006（新）、storage spec §5.3/§5.5/§5.6（新）与 interfaces、runtime interfaces（`ListPageMeta`）、data-flow §10、AC-STO-008、AC-STO-009/010（新）、FS-012、FS-059~061（新）、T-STO-05/06/08（新）、OQ-021、OQ-074（新） |
| #7 七项术语确认与用法统一 | README §7（本地审计文件、强制审计层、目录同步、孤儿卷、卷 ID 高水位、运维访问日志、实例身份证明）；全层统一"强制审计层"（不再简称"强制层"，ADR 原文除外）、"实例身份证明"（不使用"实例凭据"）、"卷 ID 高水位/快照 ID 高水位/实例 ID 高水位"（不裸用"高水位"）、"运维访问日志"；OQ-048 增补 0.5.0 名称 |

## 5.14 0.6.0 变更影响（2026-10-20 三份评审与所有者 2026-10-21 裁决 1~9）

| 变更 | 受影响 ID |
|---|---|
| 裁决 1：Shard 工作负载 CA + 投射 ServiceAccount token 离线证明 + 短期证书 + mTLS；删除每实例身份 Secret、Agent 访问令牌、工作空间 token；Agent 的 Secret 权限如实表述 | ADR-0028（新）、ADR-0024（补充 0.6.0）、ADR-0016（状态）、ADR-0017（补充 0.6.0 principal）、FR-RT-006/011、FR-IAM-012、NFR-SEC-005/010/011、INV-RT-007/008、domain-model（WorkloadIdentity、OWN-17）、runtime spec §2~§6/§9/§11/§12 与 interfaces §1~§3/§5、system-context §3、data-flow §2/§5/§6、AC-RT-013/032、AC-NFR-SEC-010/011、FS-031/038、FS-065（新）、T-RT-04/05/06、OQ-044 |
| 裁决 7：Supervisor 作为工作空间入口代理；主容器服务只经 loopback；保留端口不依赖模板；会话守卫在 Supervisor；Gateway → Supervisor TLS 与实例身份确认 | ADR-0029（新）、ADR-0023/0026（补充 0.6.0）、FR-NET-001/005/006/015、FR-RT-006、FR-WS-003/009、NFR-SEC-001/004、NFR-PERF-004、INV-WS-013/016、INV-IAM-003、gateway spec 与 interfaces（§7 新增）、runtime spec §5.2/§5.3、data-flow §3、architecture、AC-NET-005/016/018、AC-NET-019（新）、AC-RT-031、AC-NFR-PERF-004、FS-005/014/062/063、T-RT-06、T-NET-16、OQ-033（decided）、OQ-075、OQ-080（新） |
| 裁决 2、9：tunnel 模式经集群内部网络发现副本、无隧道的副本不就绪、隧道 token 只用于建立；最长连接 24 h + 抖动 | ADR-0026（补充 0.6.0 §2~§4）、FR-NET-008/015、NFR-AVL-002、runtime interfaces（`TunnelEndpoints`）、gateway spec §5.11/§5.13 与 interfaces §3、AC-NET-016/017、FS-025、OQ-072（取值 decided）、OQ-079（新） |
| 裁决 3：事件与 outbox 不含凭据 | INV-OBS-007（新）、ADR-0004/0030（补充/决策 9）、NFR-SEC-002、db spec §4.3、gateway interfaces §2、data-flow §2、AC-NFR-SEC-002、§6 常设检查（新） |
| 裁决 4：数据库世代与自动处置；审计丢失为已接受风险；回灌取代重放；按范围对账与 `deletion_not_before`；收养并重建；逻辑恢复 | ADR-0030（新）、ADR-0022（决策 4~7 superseded）、ADR-0014/0027（补充 0.6.0）、NFR-OPS-004、FR-ADM-009、FR-STO-005/008/009、FR-RT-008、FR-IAM-008、INV-IAM-003、INV-OBS-006、INV-RT-002、INV-STO-003/006/007、SM-PlatformRecovery（改写）、SMR-10、SM-Workspace T22/T28、domain-model（PlatformRecovery）、db spec §3/§4.1/§4.7 与 interfaces、identity spec 与 interfaces、storage spec §5.3/§5.5/§5.6/§10 与 interfaces、workspace spec §5.5/§5.11、data-flow §10/§13、UC-032、AC-ADM-010/011、AC-NFR-OPS-004、AC-STO-005/009/010、FS-051/058、T-BASE-13、A-018（新）、OQ-066/067/081（新） |
| 裁决 5：SSH host key 由用户可设、sidecar 在启动前安装、不轮换 | ADR-0026（补充 0.6.0 §6）、ADR-0023（补充 0.6.0 §5）、FR-NET-005、FR-WS-024、workspace spec §5.10 与 interfaces、runtime spec §5.2/§5.3/§5.7、UC-010、AC-NET-005、AC-RT-030 (17) |
| 裁决 6：新依赖获批 | C-001、implementation-plan §6.1（新）、T-NET-15/16 |
| 裁决 8：模板引用（GitHub Actions 式）、语义化版本只增不减、不降级、撤回需修复版本、首次启动任选、自助出口、设置修改提前到 MS-01 | ADR-0025（补充 0.6.0）、ADR-0020（补充 0.6.0）、FR-WS-011/024/025、domain-model（Workspace、TemplateVersion）、SM-Template（改写）、INV-WS-015、workspace spec §5.4/§5.9 与 interfaces、tenancy/scm interfaces（`CatalogReader`）、UC-005/031、AC-WS-031~033、AC-WS-034（新）、milestones MS-01、T-WS-18、OQ-069 |
| 其余评审发现（MEDIUM/LOW） | 见 `reviews/review-dispositions-v0.5.0.md` |

## 5.15 0.6.1 变更影响（所有者裁决 10~12）

| 变更 | 受影响 ID |
|---|---|
| 裁决 10：删除 tunnel 模式；Gateway 部署在 Shard 所在集群并直连 Supervisor 入口；用户到 Gateway 的入站路径由部署方提供；C-006 只约束向外拨号 | ADR-0031（新）、ADR-0005/0011/0017/0018/0019/0020/0026/0029（补充 0.6.1）、C-006（影响列与推论）、C-007 推论、FR-NET-008（改写）、FR-NET-011/014/015、FR-RT-013、FR 权限表与信任锚说明、NFR-AVL-002/008、NFR-PERF-004、NFR-SEC-001/005、INV-IAM-006、INV-WS-013、INV-RT-009、INV-TEN-016、domain-model（Shard、RuntimeProvider）、architecture、system-context、data-flow §3/§6、runtime spec/interfaces、gateway spec（§5.13 删除）与 interfaces（§3 删除）、identity interfaces、workspace interfaces、UC-003、UC-014、AC-NET-001/008/015/017、AC-NFR-AVL-008、AC-NFR-SEC-001、FS-001/025（删除）/035/063、T-NET-08（删除）、T-NET-01/11/15、T-RT-04/13/14、OQ-079（作废） |
| 裁决 11 与 13：删除 `admin db expect-switchover`；同版本内新增的无丢失判定（ADR-0032）按裁决 13 撤回；世代变更不自动作废会话，改为管理员 `admin recovery revoke-sessions` | ADR-0033（新）、ADR-0032（superseded）、ADR-0030（补充 0.6.1 与 0.6.1 二）、NFR-OPS-004 (3)(4)、NFR-SEC-005、FR-ADM-009 (1)(2)(5)、FR-IAM-008、INV-IAM-003、SM-PlatformRecovery、db spec §4.7 与 interfaces、identity spec 与 interfaces、gateway spec/interfaces、data-flow §13、UC-032、AC-ADM-010、AC-NFR-OPS-004、FS-051、T-BASE-13；同版本内新增后删除的 ID：INV-OBS-008、AC-ADM-012、FS-066 |
| 裁决 14：不保留 Gateway 上游可达性探测；所有者确认运行时集群必须接受用户网络到 Gateway 的入站（ADR-0031 写法不变） | ADR-0031（补充 0.6.1 二）、FR-NET-008、domain-model、runtime spec/interfaces、gateway spec/interfaces、AC-NET-008、T-NET-01/15 |
| 裁决 12：采用档 A，RPO ≤ 5 min、RTO ≤ 4 h；档 B deferred；OQ-066 decided | ADR-0022（补充 0.6.1）、NFR-OPS-004 (2)、A-018、architecture 灾备行、AC-NFR-OPS-004 (1)(7)、FS-051 残余、milestones、OQ-066 |

## 5.16 0.6.3 变更影响（所有者 2026-10-17 裁决 1~6 与 2026-10-23 三份复审）

| 变更 | 受影响 ID |
|---|---|
| 裁决 1：OQ-073 decided——path 模式保留、无工作空间之间的浏览器隔离、删除确认门槛 | ADR-0026（补充 0.6.3）、FR-NET-002/013、domain-model（Shard）、runtime spec/interfaces（`acknowledge_no_browser_isolation` 删除）、gateway spec/interfaces、system-context TB3、data-flow §3、AC-NET-002/013、T-NET-01/09、milestones 依赖表 |
| 裁决 2：OQ-067 decided——对账前拒绝新建/启动/恢复；对账包含无记录实例的处置（ARCH-105、REL-099） | ADR-0036（新）、ADR-0030/0033（状态与补充）、FR-ADM-009 (4)、NFR-OPS-004 (4)、SM-Workspace 启动守卫 (2)、SM-PlatformRecovery、workspace spec §9 与 interfaces（`SHARD_RECONCILING`）、runtime spec（对账完成标记）、data-flow §13、UC-032、AC-ADM-010 (4)、AC-NFR-OPS-004 (4)、FS-051 |
| 裁决 3：Gateway 经本 Shard Agent（中继、Gateway 证书、mTLS、撤销推送移到 Agent leader）；Agent 只有 namespace 内权限（ARCH-101/103/106、REL-094/096/097） | ADR-0035（新）、ADR-0017/0018/0024/0026/0028/0029/0031/0034（状态与补充）、C-006、FR-IAM-012、FR-NET-008/011/015、FR-RT-013、NFR-AVL-002/008、NFR-SEC-005/010/011、INV-IAM-006、INV-RT-007/008/009、domain-model（ServiceIdentity、WorkspaceInstance）、system-context、architecture、data-flow §2/§3/§7、gateway/runtime/identity/workspace 的 spec 与 interfaces、AC-NET-011/016/017/019、AC-RT-013/019、AC-NFR-SEC-011、FS-063/065/067（新）、T-NET-01/16、T-RT-04/06/13/17（新）/18（新）、T-IAM-06 |
| 裁决 4：下游同步——WorkspaceTemplate 与 LATEST（PR-073、ARCH-102）、多 Shard 前移 MS-02（PR-074、ARCH-107 (5)）、`primaryEmail`（PR-075）、各类残留（PR-076~079、ARCH-107、REL-101） | ADR-0025（补充 0.6.3 与改名清单）、FR-WS-011/025、FR-IAM-015、FR-ADM-006、FR-STO-008、FR-RT-015、FR-WS-026/027（新）、NFR-SCA-006、UC-003/007/026/031/032、domain-model §8、state-machines §14、workspace spec/interfaces、storage spec、db spec、AC-WS-003/032/034/035（新）/036（新）、AC-ADM-006/010/011、AC-NET-011/012、AC-RT-015/017/018、AC-STO-008、milestones（MS-01 依赖表、MS-02/03）、implementation-plan、OQ-083/084（新） |
| 裁决 5：Supervisor 不保存依赖数据库的观察值（ARCH-104） | ADR-0035 决策 5、INV-RT-008/009/012、runtime spec §5.1/§5.3 与 interfaces §3（删除 `idk-epoch`、`STALE_EPOCH`，`SESSION_SUPERSEDED`）、AC-RT-013 (8) |
| 裁决 6：自主方案——命令日志不含机密（REL-092）、Shard CA 保护（REL-093）、撤销交错（REL-095）、sidecar 自愈与快照隔离（REL-098）、`revoke-sessions` 持久性（REL-100） | ADR-0030/0029/0033（补充 0.6.3）、ADR-0035 决策 4/7、INV-OBS-007、NFR-SEC-010、runtime spec（`runtime_commands`、livenessProbe、`reset-shard-workload-ca`、指标）、identity spec（`revocations` 保留）、AC-NFR-SEC-002、AC-RT-031 (11)、AC-RT-033（新）、AC-NET-016 (3)(7)、AC-ADM-010 (3)、AC-NFR-PERF-004、FS-068（新） |

## 5.24 0.7.4 变更影响（MS-00 迭代复审与所有者架构授权）

| 变更 | 受影响工件 |
|---|---|
| 租约获取/续约/置失效在锁后按数据库实际时间判定，写回用 `MATERIALIZED` 锁定 CTE 后再检查；过期 `<=` / 有效 `>` | ADR-0004/0018 补充 0.7.4、db spec §4.2 与 interfaces、runtime spec §5.1、state-machines §1、data-flow §11、AC-RT-024 (11)~(14)、T-BASE-04d |
| 配置 schema 的机密标记覆盖组合/条件/静态引用；If 选择器保密扫描不改变标准已求值判定；动态引用及旧 draft 的 `$ref` 同级子 schema 应用关键字在编译阶段拒绝 | ADR-0007 补充 0.7.4、plugin-framework spec §7 与 interfaces、AC-PLG-004、T-BASE-07a |
| file KeyProvider 轮换使用稳定派生锁文件跨实例/进程串行；持锁读盘、分配版本与原子持久化后才确认，保留旧 KEK | ADR-0007 补充 0.7.4、plugin-framework spec §7 与 interfaces §5、AC-NFR-SEC-002 的 MS-00 file 原语部分、T-BASE-05 |
| 任务范围 | MS-00 验证现有 db/plugin/crypto 原语，MS-01 的 Agent、业务与故障演练断言不提前；不新增需求 ID、依赖或 schema 迁移 |

### 6.K 0.7.4 针对性一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 时钟与加锁顺序 | 对照 ADR 补充、db spec §4.2、interfaces 与 `internal/core/db/{lease,shard_lease}.go` | 先锁后实际时间判定；fence 使用 `MATERIALIZED` 屏障；staleAfter 边界为 `<=`；既有锁顺序不变 |
| 活跃文档的旧时间表达式 | 检索租约的 `expires_at` / `renewed_at` 与 `now()` | db/runtime spec、interfaces、state-machines、data-flow 已同步；历史 ADR 原文保留并由补充明确取代；与租约无关的 TTL 不改 |
| 插件机密契约 | 对照 plugin-framework spec/interfaces、ADR-0007 与 schema 编译器 | 静态引用、组合与条件的机密传播已声明；ARCH-115 补充选择器保密扫描不改变标准已求值语义；动态引用在实际 schema 节点拒绝，不误拒同名配置字段 |
| KEK 轮换确认 | 对照 ADR-0007、file 接口与回归验收 | 明确按 `filepath.EvalSymlinks(keyFile)` 规范化目标派生稳定 `0600` 普通锁文件、不同符号链接别名共享锁域、非阻塞 `ABORTED`、持锁重读、版本唯一和确认后重启仍可解包；跨进程证据由实现验收提供 |
| 标识与范围 | 比对本轮 diff | 复用既有 AC/任务 ID，无新需求或 schema；MS-00 原语与 MS-01 端到端分列，未改未决 OQ 的状态 |
| 检查命令 | `make prd-proto-check`、`git diff --check` | 通过：`make prd-proto-check` 为 0 个协议帧缺口、0 个基线外缺口、0 个过期条目、35 个已知缺口；`git diff --check` 通过。实现行为仍由实现验收报告提供证据 |
| 状态 | README 状态表与相关文档头 | 受影响文件为 Review 0.7.4，待针对性架构/可靠性/验收复审 |

## 5.23 0.7.3 变更影响（所有者 2026-10-31 批准 OQ-096~102；集成收尾的同步）

| 变更 | 受影响工件 |
|---|---|
| OQ-096 decided；附加条件：AC-ADM-010 (8) 须在支持的每个 PostgreSQL 大版本上通过，否则按退路实现（写入前单独执行 `LOCK TABLE … IN ROW EXCLUSIVE MODE`） | ADR-0030 补充 0.7.3、db spec §3/§4.1/§4.7/§7/§8/§9/§11 与 interfaces、identity interfaces、gateway spec 与 interfaces、INV-OBS-006、FR-ADM-009 (1)、domain-model、state-machines、data-flow §13、AC-ADM-010 (8)~(10)、T-BASE-13a、milestones MS-01 依赖表、README §7 |
| OQ-097 decided | db spec §4.1/§5/§9、observability spec §6、AC-OBS-012、T-BASE-14d |
| OQ-098 decided；附加实现要求：subject 解析器对一条消息中同一种类的全部值批量查询 | ADR-0017 补充 0.7.3、architecture §9、identity spec §5、INV-IAM-006、AC-TEN-025 (5)~(7)、T-BASE-15a |
| OQ-099 decided | ADR-0008 补充 0.7.3、db spec §2/§3、architecture §9、AC-ADM-013 (4)~(6)、T-BASE-15b |
| OQ-100 decided：ADR-0039 accepted，名称照用，INV-OBS-001 按写单元理解 | ADR-0039（状态与补充 0.7.3）、ADR 索引、INV-OBS-001、architecture §9、observability spec §3 与 interfaces、runtime spec 与 interfaces、AC-OBS-013、T-BASE-15c、T-RT-01、T-OBS-03、README §7 |
| OQ-101 decided；T-OPS-03 发布 `idekube-agent` 的 linux/darwin（amd64/arm64）二进制，此前安装文档写 `docker run` 用法与 `exec` 认证插件的限制 | ADR-0019 补充 0.7.3、architecture §3、runtime spec §6、T-RT-09、T-OPS-01、T-OPS-03 |
| OQ-102 decided：接受多报，作为残余风险 | ADR-0014 补充 0.7.3、observability spec §9/§13、implementation-plan T-NET-12、T-OPS-01、§6 |
| 按实现同步：leader 停止领导即释放 `global_lease`，`idekube_db_lease_holder` 随即为 0；db interfaces 哨兵错误清单补 `ErrOutboxEventExists`；迁移逐个执行、`Up` 返回最后一个成功执行的版本、最终读取失败按完整区间记 FAILURE；只由 leader 导出的 gauge（含审计 sink 延迟）是 AC-OBS-002 的例外；L1 记录路径把已存在的事件视为已记录 | db spec §4.2/§4.5/§9 与 interfaces §2、FR-ADM-007、AC-ADM-009 (e)、observability spec §9/§11、AC-OBS-002 |
| 新 OQ-103（open，无默认值）：运维动作的提交结果未知时是否应记 FAILURE | README §5、observability spec §13、milestones、implementation-plan §7 |

### 6.J 0.7.3 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 残留的 proposed 标记 | 检索 `proposed` 与 OQ-096~102 | 通过：与 OQ-096~101 相关的剩余命中只在各文档 0.7.2 及更早的变更记录、ADR 补充 0.7.2 原文（只追加，已标注"0.7.2 proposed；0.7.3 decided"）与本文 §5.22/§6.I 的历史表中；仍为 proposed 的只有 ADR-0038（OQ-090） |
| OQ 状态 | README §5、milestones 依赖表与开放问题、implementation-plan §7、db/observability spec §11/§13 中 OQ-096~102 的状态 | 通过：均为 decided；OQ-103 为 open |
| proto 判据 | `make prd-proto-check` | 0 个协议帧缺口、0 个基线外缺口、0 个过期基线条目、35 个已知缺口 |
| 新增标识 | OQ-103、AC-TEN-025 (7)、AC-ADM-009 (e) 各在其权威文件中定义一次 | 通过；AC 总数不变（231 条） |
| 常设检查新增判据 | §6.I 记录的四项判据（带世代的表只经列默认值写入世代列、外部位置只经 `DecodeOutboxPosition` 产生、`(idekube.subject)` 标注与例外清单、流式方法恰好声明一种写模式）随 OQ-096/098/100 decided 生效 | 记录，未以脚本运行 |
| 状态 | 记录性修订，文档状态不变（Review 保持 Review，Stable 保持 Stable）；受影响文档版本记为 0.7.3 | 本轮按请求不发起评审 |

## 5.22 0.7.2 变更影响（所有者 2026-10-31 裁决 A1~A10；作者补设计 B1~B4 与流式写模型；已批准的 MS-00 审查修复 C 组与修复任务 F1~F3 的同步）

| 变更 | 受影响工件 |
|---|---|
| A1 OQ-087 decided（协议帧、`RuntimeProvider` 的 `extension_point` 与截止时间、`TailLogs` 保活） | gateway/runtime interfaces、README §5、milestones MS-01 依赖表、T-NET-01、T-RT-01 |
| A2 OQ-088 选项 B：删除 `ReportUpstreamHealth`、`AuthorizeWorkspaceAccess`、`AuthorizeRequest`/`AuthorizeResponse`、事件 `gateway.upstream.unhealthy`（`WorkspaceAccessScope` 保留） | ADR-0035 补充 0.7.2、ADR-0017/0020 状态行、gateway spec §7/§9 与 interfaces §2/§5、tenancy spec §5.9、db spec §4.3 登记表、T-NET-01/07、milestones |
| A3 OQ-089 decided，proto 块已改写：`RevocationEvent.Kind`、`InstanceStatus.Phase`、`VolumeStatus.Phase`、`OrphanVolume.Status`、`WorkspaceSource.Type`、`WorkspaceBatchItem.Outcome`、`ShardWorkspaceItem.RetirementBlocker`；`WorkspaceInstance.phase` 写全限定名 | gateway/runtime/storage/workspace/identity interfaces、`prd-proto-check` 基线（待删一行，§6.I） |
| A4 OQ-090 保持 open（MS-02 开工前） | ADR-0038 补充 0.7.2、README §5 |
| A5 OQ-091/092/093/095 decided | plugin-framework spec §6/§7、db spec §4.5、ADR-0008/0020 补充 0.7.2、T-PLG-05、T-BASE-08/11 |
| A6 OQ-094 decided；`db.listenDsn` → `db.directDsn`（env `IDEKUBE_DB_DIRECT_DSN`） | ADR-0004 补充 0.7.2、db spec §4.5/§5 与 interfaces、architecture §9.1、T-BASE-14a |
| A7 AC-PLG-007 按里程碑拆分 | acceptance-criteria、milestones MS-00/01/02 退出条件、本表 FR-PLG-002 行 |
| A8 已批准的新依赖 | implementation-plan §6.1 |
| A9 控制台 `embed`、模板镜像 digest 由发布者给出、不用 UI 组件库、CLI 只粘贴 PAT、Envoy distroless 按 digest、NetworkPolicy 探测用平台镜像、安装自检由安装者的子命令执行（位置 proposed，OQ-101）、SMTP 两种 TLS | ADR-0019 补充 0.7.2、architecture §3/§8、workspace spec §5.9 与 interfaces、gateway spec §7、runtime spec §6/§10、observability spec §7、T-UI-01、T-CLI-01、T-NET-15、T-WS-18、T-QA-05、T-RT-09、T-OBS-09、T-OPS-03 |
| A10 `auth.trustedProxyHeader`、`observability.audit.localFile.appendTimeout` | ADR-0021 补充 0.7.2、ADR-0014 补充 0.7.2、identity spec §6、architecture §9.1、gateway spec §5.3/§7、observability spec §7/§9、NFR-SEC-001/009、AC-NET-014 (9)、AC-OBS-009 (9) |
| B1 世代变更等待在途写事务、世代号跨时间线唯一、外部位置不触发世代变更（proposed，OQ-096） | ADR-0030 补充 0.7.2、db spec §3/§4.1/§4.7/§7/§9 与 interfaces（`OutboxPosition.External`）、identity interfaces、gateway spec 与 interfaces、INV-OBS-006、FR-ADM-009 (1)、domain-model、state-machines、data-flow §13、AC-ADM-010 (8)~(10)、T-BASE-13a |
| B2 审计积压告警与 outbox 指标的定义（proposed，OQ-097） | db spec §4.1/§5/§9、observability spec §6、AC-OBS-012、T-BASE-14d |
| B3 声明式 subject 作用域（proposed，OQ-098） | ADR-0017 补充 0.7.2 第 3 条、architecture §9、identity spec §5、INV-IAM-006、AC-TEN-025 (5)(6)、T-BASE-15a |
| B4 幂等指纹含机密字段（proposed，OQ-099） | ADR-0008 补充 0.7.2 第 4 条、db spec §2/§3、architecture §9、AC-ADM-013 (4)~(6)、T-BASE-15b |
| 流式方法中写操作的事务与审计模型（proposed，OQ-100，ADR-0039 新增） | ADR-0039、ADR-0038 补充 0.7.2、observability spec §3 与 interfaces、runtime interfaces §2、INV-OBS-001（写单元）、AC-OBS-013、T-BASE-15c、T-RT-03、T-OBS-03 |
| C 已批准的审查修复（F1 审计管道：迁移审计、运维子命令的失败事件、多副本共用目录、就绪经写探测恢复、提交结果未知时追加 L0、事务接线规则；F2 RPC 中间件：可信代理一族、资源解析器、`Principal.Kind`/`Unrestricted`、subject 兜底、授权完成之前的失败审计、流式方法注册规则、映射错误日志、幂等键不含 `/`、提交结果未知；F3 db 与 controller：清理每批一个事务与注册锁、`Next` 越过边界报错、标量子查询、`GlobalScope` 读写事务、gauge 只由 leader 导出、leader 任务按本地时钟停止、listener ping 超时、`Release` 带 epoch、幂等键按主体、迁移 000006 的 N-1 例外） | ADR-0008/0014/0017/0020/0021/0038 补充 0.7.2、architecture §9、db spec §2/§3/§4.1/§4.2/§4.4~§4.6/§5/§7/§8/§9 与 interfaces、observability spec §3/§6/§7/§9 与 interfaces、identity spec §5/§6 与 interfaces、tenancy spec、runtime spec §4、FR-IAM-005、FR-ADM-007/008、NFR-OPS-003、UC-018、INV-IAM-006、INV-OBS-001、AC-ADM-008/009、AC-OBS-001/009/011、AC-RT-024、AC-TEN-025、AC-ADM-013、T-BASE-04/06/08/11 |
| 残余风险：gateway 本地审计追加的超时与崩溃语义（OQ-102）；迁移在 `outbox` 创建之前失败只有 L0 | ADR-0014 补充 0.7.2 第 7 条、observability spec §9/§13、implementation-plan §6、T-NET-12 |

### 6.I 0.7.2 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 被删除的 RPC | 检索 `AuthorizeWorkspaceAccess`、`AuthorizeRequest`、`ReportUpstreamHealth`、`gateway.upstream.unhealthy` | 通过：剩余命中只在 README §5/§5.1、ADR 原文与补充、各文档的变更记录与删除说明中 |
| 配置键改名 | 检索 `listenDsn`、`LISTEN_DSN` | 通过：剩余命中只在变更记录、ADR-0004 原文与补充 0.7.2、"原名/代码改名待 T-BASE-14a"的说明中 |
| 枚举取值重名 | 以脚本按 proto 包汇总全部 interfaces 中顶层枚举的取值 | 通过：没有任何包内重名 |
| proto 判据 | `make prd-proto-check` | 0 个协议帧缺口、0 个基线外缺口、1 个过期基线条目（`scripts/prdprotocheck/baseline.txt` 中 `unqualified idekube.workspace.v1 InstancePhase`，因 OQ-089 的改写而消除，须由编排者删除；本轮不改 `scripts/`）、35 个已知缺口；命令因过期条目以非零状态退出 |
| 新增标识 | ADR-0039、OQ-096~102、AC-TEN-025、AC-ADM-013、AC-OBS-012/013、T-BASE-14d、T-BASE-15、扩展号 51106~51108 各在其权威文件中定义一次 | 通过；扩展号与已有的 51101~51105 不重复 |
| 常设检查新增判据（随 proposed 设计裁决后生效） | "增量游标必须基于提交水位"增加：带世代的表只经列默认值写入世代列；外部位置只经 `DecodeOutboxPosition` 产生（OQ-096）。新增：服务身份请求字段的 `(idekube.subject)` 标注与例外清单（OQ-098）；每个流式方法恰好声明 `NO_SIDE_EFFECTS` 或 `(idekube.stream)`（OQ-100） | 记录，未以脚本运行 |
| 状态 | 含 proposed 内容的文档为 `Review` 0.7.2；只做已批准同步的 Stable 文档（NFR、runtime spec、storage interfaces、observability interfaces）保持 Stable；db interfaces 因 `OutboxPosition.External`（proposed）由 Stable 转为 Review | 本轮按请求不发起评审 |

## 5.21 0.7.1 变更影响（MS-00 收尾：所有者 2026-10-31 裁决 A1~A8、B1~B5；作者补设计 C1~C5）

| 变更 | 受影响工件 |
|---|---|
| A1 错误码：`FAILED_PRECONDITION` → HTTP 400（标准映射，不做自定义改写），客户端按 reason 区分；选码规则；`generation` CAS 失败为 `ABORTED`；业务错误写作 `CODE/REASON`；code/reason 对照表（其中需取舍的归类为 proposed，OQ-095） | ADR-0008 补充 0.7.1、architecture §9、state-machines、invariants（INV-TEN-002）、domain-model、data-flow、FR、UC、NFR、runtime/storage/tenancy/workspace spec、workspace interfaces §5、db interfaces §2、AC（AC-TEN-001、AC-WS-012/028、AC-ADM-010 等断言错误的条目）、FS、milestones、T-BASE-08 |
| A2 会话超时：每个事务开头以事务级 `set_config` 设置；PgBouncer ≥ 1.21 与 `max_prepared_statements`；待实现（MS-01 早期）；迁移连接走直连（proposed，OQ-094） | ADR-0004 补充 0.7.1、db spec §4.5/§5、db interfaces（`NewMigrator`）、T-BASE-14a、T-OPS-01 |
| A3 `tracing.enabled` 默认 `false`，开启时 `otlpEndpoint` 必填、无默认值 | observability spec §3/§7、T-BASE-14b（schema 默认值待删除） |
| A4 本地审计卷：默认 `emptyDir`，可选 PVC，删除 hostPath | ADR-0014 补充 0.7.1、observability spec §4/§7/§13、gateway spec §8、FS §F、README §5 OQ-031 行、T-BASE-09、T-BASE-14c、T-OPS-01 |
| A5 镜像 tag `vX.Y.Z` 与 chart `version`/`appVersion` 同步；`image.tag` 为空回落到 `appVersion` | ADR-0019 补充 0.7.1、architecture §3、T-BASE-09、T-OPS-03 |
| A6 删除 `observability.logging.redact`（脱敏恒开） | observability spec §3/§7 |
| A7 注解 `(idekube.authz).permission`、`(idekube.audit_action)`、`(idekube.service_authz).principal`、`(idekube.secret)`；principal 集合不含 `GATEWAY_UPSTREAM` | ADR-0008 补充 0.7.1 第 8 条、ADR-0017 补充 0.7.1、README §7（授权声明）、FR（每个 RPC 恰好一个授权声明）、gateway/runtime interfaces 的 service 注释、T-BASE-08 |
| A8 已实现的配置键与行为（`server.*`、`auth.trustedProxies`、`controller.globalLease.*`、`db.listener.*`、`db.migration.auto`、`db.outbox.sampleInterval`、`db.idempotency.purgeInterval`、`observability.health.checkTimeout`、`observability.audit.localFile.queueSize`、运维监听、实例名、SIGHUP、Sink 与 dispatcher 的配置位置；0.7.2 增加 `auth.trustedProxyHeader` 与 `observability.audit.localFile.appendTimeout`，`db.listenDsn` 改名为 `db.directDsn`，见 §5.22） | architecture §9/§9.1、db spec §5、observability spec §3/§7、identity spec §6 |
| B1 `idekube-agent run`/`issuer` | ADR-0019 补充 0.7.1、architecture §3 |
| B2 插件绑定包 `<point>v1plugin` 归 plugin 层 | ADR-0020 补充 0.7.1 第 1 条、T-BASE-07 |
| B3 db 同步：`outbox_cleanup_boundary`、超前判定、`CurrentPosition` 的调用顺序、新指标、三元组位置、Go 块补齐 | db spec §3/§4.1/§4.3/§7/§9、db interfaces、README §7（提交水位游标）、workspace spec（`workspace_events.generation`）与 interfaces、gateway spec §4、observability spec §10、data-flow §1/§7、FS-055、T-BASE-04、T-NET-03 |
| B4 `audit_events` 主键 `(id, time)`、触发器保证只追加、`audit.dispatcher` 的零位置游标 | ADR-0014 补充 0.7.1、observability spec §3/§4/§9、db spec §4.3/§4.4、INV-OBS-002、AC-INV-OBS-001、data-flow §7 |
| B5 FR-PLG-004 的配置字段 | FR-PLG-004、plugin-framework spec §7、本表 FR-PLG-004 行 |
| C1 协议帧（gateway：`ListRoutes`、`AuthorizeWorkspaceAccess`、`ExchangeToken`；runtime：`Delete/Describe/List/Watch Instances`、`Delete/Describe/List/Resize Volume`）、选项全名、`RuntimeProvider` 的 `extension_point` 与 `default_deadline`、`TailLogs` 保活（proposed，OQ-087）；删除 `ReportUpstreamHealth`（proposed，OQ-088）；枚举取值重名（OQ-089） | gateway/runtime interfaces、gateway spec §7/§9、db spec §4.3、ADR-0035 补充 0.7.1、T-NET-01、T-RT-01、T-BASE-12、milestones MS-01 依赖表 |
| C2 批量 RPC 的中间件模式（proposed，OQ-090） | ADR-0038（新增）、db spec §4.6、workspace spec 与 interfaces、architecture §9、T-BASE-08、milestones MS-02 |
| C3 按方法覆盖插件截止时间 `plugins[].methodTimeouts`（proposed，OQ-091） | plugin-framework spec §6/§7、runtime interfaces §1、T-PLG-05、本表 FR-PLG-004 行 |
| C4 删除"`migrate status` 报告预计的最长单事务"（proposed，OQ-092） | db spec §4.5 |
| C5 幂等中间件位于 `internal/apiserver`（proposed，OQ-093） | ADR-0020 补充 0.7.1 第 2 条、db spec §2、db interfaces、architecture §9、T-BASE-08 |

### 6.H 0.7.1 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 业务错误不再写 HTTP 码 | 检索非 ADR、非评审文档中的 `409`、`400 <REASON>`、`403 <REASON>`、`503 <REASON>` | 通过：剩余命中只在 Gateway 数据面错误页（gateway interfaces §6 等）、`/auth/*` 登录端点（JIT 首登的 `403 IAM_USERNAME_UNRESOLVABLE`、`409 IAM_PRIMARY_EMAIL_TAKEN` 等）、README §5/§5.1 的历史记录与 ADR 原文中（ADR-0008 补充 0.7.1 第 4、9 条）；RPC 的通用 401/403 未逐条改写（映射不变） |
| 注解名称 | 检索 `(idekube.authz).principal`、`(idekube.audit)`、`GATEWAY_UPSTREAM`、`idekube.plugin.long_lived_stream`、`idekube.plugin.keepalive_interval` | 通过：剩余命中只在变更记录、ADR 原文与删除说明中 |
| proto 判据 | `make prd-proto-check` | 0 个协议帧缺口、0 个基线外缺口、0 个过期基线条目、36 个已知缺口；`-v` 不再列出未定义的 `*Request`/`*Response` 协议帧 |
| 新增标识 | ADR-0038、OQ-087~095、T-BASE-14、T-PLG-05、T-OPS-03 各在其权威文件中定义一次 | 通过 |
| 状态 | 含 proposed 内容的文档转为 `Review` 0.7.1（gateway spec/interfaces、runtime interfaces、plugin-framework spec、workspace spec/interfaces）；只做已批准同步的 Stable 文档保持 Stable、版本 0.7.1 | 本轮按请求不发起评审 |

## 5.20 0.7.0 变更影响（所有者 2026-10-18 裁决：身份按 realm 隔离，ADR-0037）

| 变更 | 受影响工件 |
|---|---|
| 每个身份源一个 realm（slug 即 IdP `id`，local 为 `local`，不可变、删除后不复用）；User 属于且只属于一个 realm、恰有一个 Identity；`username`/`primaryEmail` 只在 realm 内（非 `DEACTIVATED` 用户之间）唯一；限定用户名 `username@realm` | ADR-0037 决策 1/2/6、FR-IAM-001/003/006、domain-model（User/Identity/IdentityProvider/OWN-06/ER）、INV-IAM-001/002/010、identity spec §4/§5/§8 与 interfaces（`User.realm`/`qualified_username`、`ListUsers{realm}`）、UC-002、AC-IAM-003、AC-IAM-020 (3)、README §7 |
| 删除跨身份源自动关联与手动关联/解绑（`linkByEmail`、`emailAuthoritative`、`AUTO_EMAIL`/`MANUAL`、`IAM_LINK_REQUIRES_MANUAL`、`IAM_LAST_IDENTITY`、`RelinkRequired`、`IdentityLinkGuard`、`PlatformRoleReader`、INV-IAM-009、FR-OBS-010 (3)(4)、AC-IAM-016） | ADR-0037 决策 3、ADR-0002/0013/0017/0020 状态栏、FR-IAM-003/015、FR-OBS-010、INV-IAM-009、data-flow §1、architecture §5、identity/tenancy spec 与 interfaces、observability spec、db spec §事务、AC-IAM-016（删除）、AC-IAM-018 (3)、AC-OBS-010 (6)、AC-ADM-006、FS-032、T-IAM-02、T-TEN-17、T-OBS-09、本表 FR-IAM-003/015、FR-OBS-010 行与 §1/§4 |
| JIT 用户名：IdP `usernameClaim`（默认 `preferred_username`）、规范化为 DNS label、realm 内冲突加数字后缀（`identity.jit.usernameSuffixLimit`）、`IAM_USERNAME_UNRESOLVABLE`、首登邮箱冲突 `IAM_PRIMARY_EMAIL_TAKEN` | ADR-0037 决策 5、FR-IAM-007、domain-model IdentityProvider、identity spec §5/§6/§9/§10 与 interfaces（`username_claim`、`raw_claims` 契约）、data-flow §1、UC-001/002、AC-IAM-021、T-IAM-02、本表 FR-IAM-007 行 |
| 跨 realm 迁移 `MigrateUserRealm`（`user.realm.migrate`：platform-admin 与内置 `platform-user-admin`，不可委派，映射绑定中剔除）；原地改挂、单一事务、幂等；撤销会话与 PAT、删除源 realm 映射行（`MappingApplier.RemoveProviderMappings`）、告警级审计与邮件通知 | ADR-0037 决策 7/8、FR-IAM-016（新）、FR-TEN-020/022、FR-ADM-006、FR-OBS-010 (6)、system-prd R-PUA、SM-User、INV-IAM-011（新）、INV-TEN-014/016、data-flow §14（新）、identity/tenancy spec 与 interfaces、observability spec、UC-013（改写）、UC-024 3b、AC-IAM-015 (9)、AC-IAM-022（新）、AC-INV-IAM-001、FS-069（新）、T-IAM-15（新）、T-TEN-12、milestones MS-02、OQ-085/086（新） |
| IdP 删除改为 realm 为空时的软删除（`IAM_REALM_NOT_EMPTY`、`IAM_REALM_SLUG_TAKEN`） | ADR-0037 决策 9、FR-IAM-001、identity spec/interfaces、AC-IAM-021 (8)(9)、T-IAM-15 |
| 统一加锁顺序 `users` → `identities`（→ `memberships`/`role_bindings`） | ADR-0037 决策 7.7、identity spec §10、tenancy spec §10、db spec §事务、data-flow §1/§14 |
| 不受影响（已核对）：工作空间路由、SSH 用户名与 CLI 只用 `wsId`（FR-WS-022），个人 Team slug 为 `u-<userId>`（FR-TEN-007），审计以 `actor_id` 记录 | workspace、gateway、runtime、storage、scm、plugin-framework 的 spec 与 interfaces 不变（保持 Stable 0.6.6） |

### 6.G 0.7.0 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 未定义引用 | 脚本检索全部非评审文档中的 FR/NFR/UC/AC/FS/INV/OQ/ADR/T 引用并与定义行或 ADR 文件比对 | 通过：0 个未定义引用（含新增 FR-IAM-016、INV-IAM-010/011、AC-IAM-021/022、FS-069、T-IAM-15、OQ-085/086、ADR-0037） |
| ID 唯一 | 在各权威文件中统计定义行的重复 | 通过：FR 136（含已删除行）、NFR 52、UC 32、AC 227（含 7 个已删除行）、FS 69、INV 75、OQ 86、T 135、ADR 37 个定义，无重复；AC-IAM-016、INV-IAM-009 保留为已删除/deprecated 行，ID 不复用 |
| 术语唯一 | 新术语 realm、限定用户名（`qualified_username`）、跨 realm 迁移（`MigrateUserRealm`/`user.realm.migrate`）、`usernameClaim`/`username_claim`、`identity.jit.usernameSuffixLimit`、`REALM_MIGRATION`、`RemoveProviderMappings` 各只有一种写法；领域事件 `iam.user.realm_migrated` 与审计动作 `user.realm.migrated` 的区分沿用 `iam.user.created`/`user.created` 的既有约定；未出现 `realmSlug`、`usernameTemplate` 等同义写法 | 通过 |
| 残留"全局唯一 username / linkByEmail" | 检索 `linkByEmail`、`emailAuthoritative`、`自动关联`、`AUTO_EMAIL`、`RelinkRequired`、`IdentityLinkGuard`、`PlatformRoleReader`、`IAM_LINK_REQUIRES_MANUAL`、`BeginLinkIdentity`、`LAST_IDENTITY`、`UNIQUE(username)`、"`username`（全局唯一" | 通过：剩余命中只在变更记录、历史版本的变更影响表与一致性检查表、ADR 原文、已删除/deprecated 标注与 proto `reserved` 注释中；README §5 中已 decided/closed 的 OQ-040/060/063/064/083 行保留原文并对 OQ-040/060 追加 0.7.0 注记 |
| 每个 RPC 一个权限 | `MigrateUserRealm` 只声明 `user.realm.migrate`；权限表中该权限只覆盖该 RPC | 通过 |
| 不可委派一致 | `user.realm.migrate` 在权限表标"否"、FR-TEN-020 说明、INV-TEN-016 (d)、ADR-0037 决策 8 与 README §7 写明唯一持有例外；映射剔除在 tenancy spec §5.1、INV-TEN-014、AC-IAM-015 (9) 一致；§6.1 不列（只列可委派写权限） | 通过 |
| 状态 | 受影响文档转为 `Review` 0.7.0，未受影响者保持 `Stable` 0.6.6；ADR-0037 为 accepted（所有者 2026-10-18 批准），OQ-085/086 decided | 待三位审查者评审 |

## 5.19 0.6.7 变更影响（所有者 2026-10-18 批准补齐 `CreateLocalUser` 缺口）

| 变更 | 受影响工件 |
|---|---|
| 管理员创建 local 账号：`CreateLocalUser`（`user.create`，不可委派，接管类），参数含 `primaryEmail` 与 `primaryEmailTrust`（控制台默认 `TRUSTED`，API 默认 `UNSET`）；不接受初始密码，返回与 `ResetLocalPassword` 共用的一次性设置密码链接（`identity.local.passwordLinkTTL`）；无首次登录改密状态 | ADR-0017 补充 0.6.7、ADR 索引、FR-IAM-006、FR-ADM-006、FR-TEN-020 权限表与 `platform-user-admin` 不含项、domain-model（User 创建来源）、identity spec（`local_credentials`、配置、审计 `user.created.method`）/interfaces（RPC、消息、错误码）、AC-IAM-020、T-IAM-08、本表 FR-IAM-006 行、README §3/§5.1 |

### 6.F 0.6.7 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 未定义引用 | 检索本轮新增引用（AC-IAM-020、ADR-0017 补充 0.6.7、`user.create`、`CreateLocalUser`、`passwordLinkTTL`、三个新错误码）在定义处是否存在 | 通过 |
| ID 唯一 | AC 定义行重复检查 | 通过：AC 225 个定义行，AC-IAM-020 唯一 |
| 每个 RPC 一个权限 | `CreateLocalUser` 只声明 `user.create`；权限表 `user.create` 只覆盖该 RPC | 通过 |
| 不可委派一致 | `user.create` 在权限表标"否"、`platform-user-admin` 不含、§6.1 不列（只列可委派写权限）、AC-IAM-020 (4) 覆盖 `PERMISSION_NOT_DELEGABLE` | 通过 |
| 术语唯一 | `primaryEmailTrust`/`primary_email_trust` 沿用 0.6.6 定义，未新增同义词；一次性链接只有 `password_setup_url` 一个字段名，创建与重置共用 | 通过 |

## 5.18 0.6.6 变更影响（所有者 2026-10-18 追加裁决）

| 变更 | 受影响工件 |
|---|---|
| 邮箱三级判定（管理员 `primaryEmailTrust` > 全局 `emailVerifiedPolicy` > IdP 声明）；local/bootstrap admin 的信任只来自管理员设置；用户不能改邮箱；备用邮箱只预留（PR-080 定论） | ADR-0017 补充 0.6.6、FR-IAM-003/015、FR-ADM-006、权限表（`idp.read`/`idp.manage`/`user.email.update`）、UC-002、domain-model（User、Identity、IdentityProvider、IdentitySettings）、identity spec/interfaces、AC-IAM-016/018、AC-ADM-006、implementation-plan T-IAM-08、milestones、README §7 |
| 配额与设置统一采用组织层级策略继承模型（PR-081） | ADR-0034 补充 0.6.6、ADR-0010 状态行、FR-TEN-015/019、domain-model OWN-12、tenancy spec、AC-TEN-019 |
| 全部 ADR accepted（ADR-0016/0032 保持 superseded） | 各 ADR 状态行、ADR 索引、milestones MS-00 |
| 全部文档 Stable | 各文档头部、README §3 |

### 6.E 0.6.6 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| 未定义引用 | 在非评审文档中检索 FR/NFR/UC/AC/FS/INV/OQ/G/MS/ADR 引用并与定义行或 ADR 文件比对（脚本） | 通过：0 个未定义引用 |
| ID 唯一 | 在各权威文件中统计定义行的重复 | 通过：FR 135（含已删除行）、NFR 52、UC 32、AC 224、FS 68、INV 73、OQ 84、T 134 个定义行，无重复（constraints §3 推论表对 C-xxx 的引用行不是定义） |
| 术语唯一（本轮新增） | `primaryEmailTrust`/`primary_email_trust`、`IdentitySettings`/`identity_settings`、`emailVerifiedPolicy` 只有全局一处定义；检索 `REQUIRE_VERIFIED_CLAIM`、`EXPLICIT_FALSE_UNVERIFIED`、"该 IdP 的 `emailVerifiedPolicy`" 在非历史上下文中无命中 | 通过（只剩变更记录、ADR 原文与字段 reserved 注释） |

## 5.17 0.6.5 变更影响（2026-10-18 三份 v0.6.4 复审）

| 变更 | 受影响工件 |
|---|---|
| local 用户无修改邮箱入口；AC-IAM-018 (2) 与 AC-ADM-006 一致；UC-002 按 `emailVerifiedPolicy`（PR-080） | FR-IAM-015、UC-002、AC-IAM-018 |
| 配额空值解析（子取父有效、根取平台默认）与按上限逐级钳制（PR-081、ARCH-111） | ADR-0034 补充 0.6.5、FR-TEN-015、FR-WS-026、domain-model Quota/OWN-12、tenancy spec/interfaces、AC-WS-035、AC-TEN-015、milestones MS-02、本表 FR-TEN-006 行 |
| 无记录实例处置不受删除暂停约束、判定标签、`strayStopTimeout` 与按工作空间阻塞、通知 owner（ARCH-108、REL-102） | ADR-0036 补充 0.6.5、ADR-0030 状态行、runtime spec §5.6/§6/指标/审计、db spec §4.7、data-flow §13、SM-PlatformRecovery、FR-OBS-010 (5)、observability spec、FS-051、AC-ADM-010 (4) |
| 信任集 DB 唯一权威、ConfigMap 投影为信任锚、distrust 集（ARCH-109、REL-103） | ADR-0035 补充 0.6.5 §A/§B、ADR-0028/0029 状态行、runtime spec（`shards`、`trustProjectionBudget`）与 interfaces（`distrusted_ca_fingerprints`）、gateway spec（`trustBundle`）与 interfaces（字段 14）、FS-068、AC-RT-013 (11)~(13)、AC-RT-033 |
| 自我隔离只由本地 Lease 或控制面明确拒绝触发、调用点单调时钟检查（ARCH-110、REL-105） | ADR-0035 补充 0.6.5 §C、INV-RT-009、NFR-AVL-003、FR-RT-012、runtime spec §5.5/失败表、FS-021、AC-RT-012、AC-RT-013 (14)、AC-RT-024 (2)(5) |
| 快照内存预算与 OOM 后退让（REL-104） | ADR-0029 补充 0.6.5、runtime spec、storage spec 配置、AC-RT-031 (11) |
| 残留清理（ARCH-112、PR-082、INV-IAM-003 LOW） | domain-model User、INV-RT-009、milestones（OQ-048、风险行）、gateway spec（OQ-035/047）、INV-IAM-003、runtime spec 指标 |

### 6.D 0.6.5 轻量一致性检查（作者自查）

| 检查 | 方法 | 结果 |
|---|---|---|
| PR-080 残留 | 在 01/05 层检索"本人设置中修改"、"不论 ID token"、"`UpdateUserPrimaryEmail` 写入的邮箱" | 通过：0 处 |
| ARCH-112 残留（新增为常设检索词） | 检索"须为该用户某个 `ACTIVE`、已验证 Identity 的邮箱"、"Supervisor `Register`"、"（open）"（过滤变更记录、ADR 原文、README OQ 表与本文件历史小节） | 通过：只剩变更记录与历史小节 |
| ARCH-110 措辞（新增为常设检索词） | 检索"继续中继 Supervisor"/"继续中继本 Shard 的 Supervisor"（过滤 ADR 原文） | 通过：0 处（ADR-0018 原文保留，由 ADR-0035 补充 0.6.5 §C.5 标注） |
| REL-104 论断 | 检索"OOM 选中" | 只剩 ADR-0029 补充 0.6.3 原文与补充 0.6.5 的撤回说明 |
| ADR-0030 决策 5 暂停列表与 ADR-0036 对账步骤无交集（常设，ARCH-108） | 核对 ADR-0030 状态行、db spec §4.7 适用范围、runtime spec §5.6 | 通过 |
| Gateway 信任锚单一来源（ARCH-109） | 检索"信任锚为 `ShardConfig"（过滤 ADR 原文） | 通过：0 处 |
| 新增指标、审计事件、配置键有定义 | 人工核对 runtime spec 指标表与审计列表、storage/runtime 配置 | 通过：`idekube_runtime_shard_reconcile_*`、`idekube_runtime_revocation_watch_connected`、`idekube_runtime_snapshot_subprocess_memory_peak_bytes`、`idekube_runtime_sidecar_oomkill_total`；`runtime.reconcile.strayStopTimeout`、`runtime.workloadIdentity.trustProjectionBudget`、`storage.snapshot.runningOomFailureLimit` |
| 其余常设检查（计数、引用定义、RPC 命名、proto 判据等） | 同 0.6.3 | **未重跑**（本轮未新增 RPC；新增 proto 字段 `ShardConfig`/`Hello.distrusted_ca_fingerprints = 14`） |

## 6. 一致性检查结果（本轮，0.6.3）

> 0.6.3：处理三份 0.6.2 复审并纳入所有者 2026-10-17 裁决，未经复审；以下为作者以脚本自查的结果（脚本按"方法"列可复跑）。

| 检查 | 方法 | 结果（0.6.3 作者自查） |
|---|---|---|
| 计数一致性 | 按定义行统计 | FR 135 个定义行（含已删除的 FR-WS-023 行，有效 134；新增 FR-WS-026/027）、NFR 52、UC 32、AC 224（新增 AC-WS-035/036、AC-RT-033；AC-ADM-012 行保留为"已删除"）、FS 68（新增 FS-067/068；FS-025、FS-066 行保留为"已删除"）、INV 73、ADR 36（新增 ADR-0035/0036）、OQ 84（OQ-001~084 连续；新增 OQ-083/084）、实施任务 134 行（新增 T-RT-17/18）、A 19，与 README §3 一致 |
| 引用的 ID 均有定义 | 在全部非评审文档中检索 FR/NFR/UC/AC/FS/INV/ADR/OQ/A/T 引用并与定义比对 | 通过：0 个未定义引用 |
| **删除或改名的标识符无残留**（常设检查；0.6.3 扩展，ARCH-102/107、REL-101） | 检索 `acknowledgeNoBrowserIsolation`/`acknowledge_no_browser_isolation`、`BROWSER_ISOLATION_NOT_ACKNOWLEDGED`、`upstream_token`/`upstreamToken`、`X-Idekube-Upstream-Token`、`GATEWAY_UPSTREAM`、"上游访问令牌"、`idk-epoch`、`RotateShardGatewayCredential`/`rotate-gateway-credential`、`GatewayCredential`、`IDEKUBE_GW_CREDENTIAL`、`readNodes`、`/_idk/v1/revocations`、`pushConcurrency`、`revocation_pushed`、`IDENTITY_CHANGED_LOSSLESS`、"短期凭据失效"、`IAM_PRIMARY_EMAIL_NOT_LINKED`、`USE_FLOATING_REF`、"Agent 隧道"、"Agent 到 `22998`"，以及模板旧名（`TemplateService`、`templates`、`template_ref`/`templateRef`、`template.manage`、`TEMPLATE_*`、`workspace.template.*` 等，ADR-0025 补充 0.6.3 的清单）；过滤变更记录、ADR 原文、README 的 OQ 与变更表、traceability 的历史小节后，对上下文不含删除/改名/取代说明的命中逐条核对 | 通过：剩余 4 处均为有意保留——gateway spec §5.3 与 AC-NET-019 (3) 中对客户端伪造的 `X-Idekube-Upstream-Token` 的剥离、AC-NET-019 (6) 中把 `/_idk/v1/revocations` 当作普通路径的验证、ADR 索引中 ADR-0025 的原文摘要；0.6.1 删除的标识符同上一轮结论 |
| 事件载荷与持久化数据不含凭据（常设，INV-OBS-007；0.6.3 扩展到命令日志与 `resolved_config`，REL-092） | 检索 04 层领域事件表、`outbox(...)` 载荷、各表定义（含 `runtime_commands`、`workspace_instances`）中是否出现 token、secret、credential、private key、presigned 字段 | 通过：`runtime_commands.payload/result` 写明写入前脱敏；`workspace_instances.upstream_token_enc` 删除；事件载荷 0 处；proto lint 的扩展规则待 T-BASE-12 实现 |
| 指标名有定义且子系统合法（常设，ARCH-049） | `idekube_[a-z0-9_]+`（排除变更记录与 ADR 示例）都应在某个 04 层 spec 定义 | 通过：本轮新增 `idekube_runtime_revocation_push_lag_seconds`、`idekube_runtime_revocation_push_failures_total`、`idekube_runtime_workload_ca_fingerprints`、`idekube_runtime_gateway_relay_streams`、`idekube_gateway_upstream_cert_min_remaining_seconds` 均已定义；删除 `idekube_gateway_revocation_pushes_total`/`…_push_failures_total`；未定义 0（剩余命中为 ADR-0019 的改名示例与 ADR-0031 的删除说明） |
| 每个 RPC 恰好一个授权声明 | 人工核对本轮变化 | `GatewayService` 的 service 级 principal 由 `GATEWAY` 改为 `AGENT`（仍为一个）；新增 `SupervisorService.ApplyRevocations`（service 级 `SHARD_AGENT`）与 `ClusterService.ResetShardWorkloadCA`（`perm: cluster.trust.manage`）；删除 `RotateShardGatewayCredential`；Agent 中继监听器与 Supervisor 入口的 `GATEWAY` 为传输层校验（ADR-0017 补充 0.6.3）；**未以脚本重跑** |
| 表的单一拥有者 | 人工核对 | 新增列 `shards.workload_ca_reset_requested_at`/`workload_ca_distrust_before`（runtime）；删除 `workspace_instances.upstream_token_enc`（workspace）；无跨模块写入 |
| 其余常设检查（模块依赖方向、增量游标、outbox 消费者登记、RPC 命名、proto 判据、可委派写权限的信任锚审查） | 同 0.6.0 | **未重跑**；本轮新增的 RPC 与消息（`ApplyRevocations`、`ResetShardWorkloadCA`、`WorkloadKind.GATEWAY`）与按清单改名的模板 RPC 须在复审前以脚本重跑 RPC 命名与 proto 判据 |

### 6.C 0.6.1 一致性检查结果（历史）

> 0.6.1：落实所有者裁决 10~12，未经复审；以下为作者以脚本自查的结果（脚本按"方法"列可复跑）。

| 检查 | 方法 | 结果（0.6.1 作者自查） |
|---|---|---|
| 计数一致性 | 按定义行统计 | FR 132（另有已删除的 FR-WS-023 行）、NFR 52、UC 32、AC 221（AC-ADM-012 同版本内新增后删除，行保留；AC-NET-008 改写，无重复 ID）、FS 66（FS-025、FS-066 行保留为"已删除"）、INV 73（INV-OBS-008 同版本内新增后删除，行保留）、ADR 33（新增 ADR-0031/0032/0033，ADR-0032 superseded by ADR-0033）、OQ 82 条（OQ-001~082 连续；OQ-066 decided，OQ-079 作废）、实施任务 132 行（T-NET-08 行保留为"已删除"）、A 19，与 README §3 一致 |
| 引用的 ID 均有定义 | 在全部非评审文档中检索 FR/NFR/UC/AC/FS/INV/ADR/OQ/A/T 引用并与定义比对 | 通过：0 个未定义引用 |
| **0.6.1 删除的标识符无残留**（常设检查） | 检索 `gatewayMode`、`gateway_mode`、`tunnelHost`、`tunnel_host`、`tunnel_endpoints`、`tunnelEndpoints`、`TunnelService`、`IssueTunnelToken`、`AGENT_TUNNEL`、`SHARD_TUNNEL_DOWN`、`ConnectMode`、`relay` 集群、"tunnel 模式"、"Agent 隧道"、"隧道 token"、`expect-switchover`、`ExpectSwitchover`、`SkipCredentialInvalidation`、"档 B"，过滤变更记录、ADR 原文（已由补充与状态栏标注取代）、历史变更表与评审报告后逐条核对 | 通过：剩余命中全部为删除说明、字段号 `reserved` 注释或历史记录；"CLI 隧道"（`/_idk/tunnel`、`X-IDK-Target: tunnel:<n>`、指标 `kind=tunnel`）按裁决保留 |
| 事件载荷不含凭据（常设，INV-OBS-007） | 同 0.6.0 | 通过：0 处 |
| 每个 RPC 恰好一个授权声明 | 人工核对本轮变化 | `TunnelService` 与 `IssueTunnelToken` 删除，服务身份 RPC 减少 2 个 service/RPC；未新增 RPC（`ReportUpstreamHealth` 只增加字段）；**未以脚本重跑** |
| 表的单一拥有者 | 人工核对 | 0.6.1 没有新增表（同版本内曾新增的 `db_writers` 等随 ADR-0032 撤回删除）；无跨模块写入 |
| 其余常设检查（模块依赖方向、指标定义、增量游标、outbox 消费者登记、RPC 命名、proto 判据、可委派写权限的信任锚审查） | 同 0.6.0 | **未重跑**；本轮删除的指标（`idekube_gateway_tunnels`、`idekube_gateway_tunnel_unreachable_replicas`）与新增的审计事件 `platform.recovery.sessions_revoked` 须在评审前重跑指标与事件定义检查 |

### 6.B 0.6.0 一致性检查结果（历史）

> 0.6.0：本轮处理对 0.5.0 的三份评审并纳入所有者裁决，未经复审；以下为作者以脚本自查的结果（脚本按"方法"列可复跑）。

| 检查 | 方法 | 结果（0.6.0 作者自查） |
|---|---|---|
| 计数一致性 | 按定义行统计 | FR 132（另有已删除的 FR-WS-023 行）、NFR 52、UC 32、AC 220（新增 AC-NET-019、AC-WS-034，无重复 ID）、FS 65、INV 72、ADR 30、OQ 82 条（OQ-001~082 连续无空缺）、实施任务 132 行（新增 T-IAM-14、T-WS-19、T-WS-20）、A 19，与 README §3 一致 |
| 引用的 ID 均有定义 | 在全部非评审文档中检索 FR/NFR/UC/AC/FS/INV/ADR/OQ/A/T 引用并与定义比对 | 通过：0 个未定义引用 |
| 每条 FR 有 ≥ 1 AC | AC 表"需求"列 | 同 0.5.0：仍缺 AC 的只有 FR-IAM-010、FR-RT-010（P2） |
| **0.6.0 删除的标识符无残留**（新增常设检查，ARCH-091 的建议） | 检索 `instance_identity_proof`、`InstanceIdentityProof`、`workspace_token`、`agent_token`、`idk-sup-<`、`DeletionGate`、`ErrDeletionGateClosed`、`ReportRollbackEvidence`、`platform_recovery`、`PLATFORM_RECOVERING`、`TemplateVersionPolicy`/`templateVersionPolicy`、`pinned_template_version`、`ResolveLaunch`、`LaunchSpec`、`IDEProvider`、`sessionGuardModule`、`TEMPLATE_LAST_ACTIVE_VERSION`、`SUSPECTED`/`RECOVERING`/`RECONCILED`、"证书固定"、"工作空间 token"、"删除闸门" | 通过：剩余命中只在变更说明、删除/取代说明、OQ 历史裁决文本、被取代的 ADR 原文、新 ADR 的备选方案表与本文档历史行（§5.x）；`idk-sup-run` 是 0.6.0 新增的 sidecar 专属 tmpfs 名称，不是残留 |
| **事件载荷不含凭据**（新增常设检查，INV-OBS-007） | 检索 04 层各 interfaces 的领域事件表与 data-flow 的 `outbox(...)` 载荷中是否出现 token、secret、credential、private key、presigned 字段 | 通过：0 处（`route.upsert` 载荷已删除上游访问令牌）；proto lint（`x-idekube-secret` 字段不得出现在 `events.proto`）待 T-BASE-12 实现 |
| 术语统一（issue #7 与 0.6.0 新术语） | 检索"强制层""实例凭据"、裸用的"高水位"；新术语"工作空间入口""Shard 工作负载 CA""数据库世代""撤销回灌""模板引用""需复核的主体"在 §7 有定义 | 通过 |
| 其余 0.4.0 常设检查（模块依赖方向、表的单一拥有者、每个 RPC 恰好一个授权声明、指标定义、增量游标、outbox 消费者登记、RPC 命名、proto 判据） | 同 0.4.0 | **部分人工核对，未以脚本重跑**：新增 `WorkloadIdentityService`（principal `WORKLOAD`）、`ReportLostRevocations`（`GATEWAY`）、`GetWorkspaceSSHHostKey`（`workspace.access`）、`TunnelService`（`AGENT_TUNNEL`）、`SupervisorService`/`SnapshotHelperService`（`SHARD_AGENT`）均有恰好一个授权声明；新增表 `db_identity`（db）、`shards.reconciled_generation`（runtime）、`snapshot_stores.reconciled_generation`（storage）各有单一拥有者；新增依赖边 tenancy/scm → `CatalogReader`（回调，workspace 实现）与 db → `GenerationChangeHook`（回调，iam 实现）符合 ADR-0020；增量位置全部改为 `(generation, txid, id)`；其余项在复审前以脚本重跑 |

### 6.A 0.5.0 一致性检查结果（历史）

> 0.5.0：本轮是落实所有者 issue 的设计修订，未经评审；以下为作者以脚本自查的结果（脚本按"方法"列可复跑）。0.4.0 的常设检查中与本轮无关的项沿用 0.4.0 结论，未重跑的在"结果"列注明。

| 检查 | 方法 | 结果（0.5.0 作者自查） |
|---|---|---|
| 计数一致性 | 同 0.4.0 | FR 132（另有已删除的 FR-WS-023）、NFR 52、UC 32、AC 218（新增 14 条，无重复 ID）、FS 64、INV 71、ADR 27、OQ 77 条（OQ-001~077 连续无空缺；OQ-061 登记在 OQ-065 之后）、实施任务 129 行（含已删除、编号保留的 T-RT-07），与 README §3 一致 |
| 引用的 ID 均有定义 | 在全部非评审文档中检索 AC/FS/INV/OQ/ADR/UC/FR/NFR/T 引用并与定义比对 | 通过：0 个未定义引用 |
| 每条 FR 有 ≥ 1 AC | AC 表"需求"列 | 新增 5 条 FR 均有 AC；仍缺 AC 的只有 FR-IAM-010、FR-RT-010（P2，同 0.4.0） |
| 0.5.0 删除的契约无残留 | 检索 `LookupSSHKey`、`VerifyInstancePeer`、`InstanceSpec`、`TokenReview`、`idk-workspace`、`sshHost`、`sshPort`、`ssh_endpoint`、`instance_token`、`IDEKUBE-GW`、`registerConcurrency` | 通过：剩余命中只在变更说明、删除/取代说明、OQ 历史裁决文本、被取代的 ADR 原文与本文档历史行（§5.x） |
| 术语统一（issue #7） | 检索"强制层""实例凭据"、裸用的"高水位""访问日志"、"孤儿 PVC" | 通过：非 ADR 原文中 0 处 |
| 其余 0.4.0 常设检查（模块依赖方向、表的单一拥有者、每个 RPC 恰好一个授权声明、指标定义、增量游标、outbox 消费者登记、RPC 命名、proto 判据） | 同 0.4.0 | **未重跑**（本轮新增的 proto 消息、RPC 与指标须在评审前重跑：新增 `TemplateService`、`UnrecordedSnapshotObjectAdminService`、`SupervisorService`（重写）、`SnapshotHelperService`、`ReportActivity`、`IssueTunnelToken`、`UpdateInstanceSecrets`；新增表 `templates`、`template_versions`、`unrecorded_snapshot_objects`、`platform_recovery`） |

以下为 0.4.0 的检查记录（保留）：

### 6.0 0.4.0 一致性检查结果（历史）

> 0.4.0：全部常设检查以脚本实际运行（方法写在"方法"列；脚本为本轮重写，按方法列可复跑）。新增四条常设检查：**增量游标必须基于提交水位**（用户裁决 3，REL-065）、**outbox 事件 → 消费者登记**（ARCH-072）、**RPC 命名与旧名残留**（ARCH-078）、**proto 判据**（ARCH-077）、**db 包不写出非 db 表名**（ARCH-074）；"每个 RPC 恰好一个权限注解"改为"每个 RPC 恰好一个授权声明"并写明统计口径（用户裁决 5，ARCH-076）；§6.1 改为逐字段比对（用户裁决 1，REL-066）。本轮按用户要求修复后不再复审，以下结果未经评审者独立复跑。

| 检查 | 方法 | 结果（0.4.0 实际运行） |
|---|---|---|
| 计数一致性（常设，PR-027） | 解析 FR/NFR 表行（描述以"**已删除**"开头的 FR 不计）、UC 与 FS 标题、AC 表行，与 README §3 比对 | 通过：FR 127（另有已删除的 FR-WS-023）、NFR 52、UC 30、AC 204（新增 AC-IAM-019、AC-WS-030、AC-RT-029、AC-OBS-011）、FS 57（新增 FS-055~057），无重复 AC ID，与 README §3 一致 |
| **每条 P0 FR 在某个 UC 的正文中被引用**（常设；0.3.8 判据，PR-036） | 只计 UC 正文（不计"关联"行与变更说明），展开斜杠与 `~` 区间；P0 取优先级列首项为 P0 者，另加 FR-TEN-013 | 通过：P0 FR 88 条，80 条在正文中被引用；未引用的 8 条为已分类的运维/技术需求（FR-NET-012、FR-OBS-002、FR-STO-008、FR-PLG-002）与横切需求（FR-TEN-010、FR-WS-019、FR-OBS-003、FR-ADM-004），与 §6.2 一致 |
| 每条 P0 FR 有 ≥ 1 AC | AC 表"需求"列引用（展开简写） | 通过（88/88） |
| 每条 P1/P2 FR 有 AC | 同上 | **2 条 P2 缺 AC**：FR-IAM-010、FR-RT-010（FR-WS-013 已由 AC-WS-030 覆盖）；FR-NET-013 的 AC-NET-013 依赖 OQ-054 |
| AC 不引用已删除的 FR | 同上 | 通过 |
| §2 的 AC 列完整（常设，PR-033） | 每条 FR 被哪些 AC（不含 AC-INV-*）引用，就应出现在 §2 该行 | 通过：0 缺口；§2 无缺行 |
| 每条 P0 NFR 的 AC 位于 MS-01（常设，PR-033） | 引用它的 AC ∪ §3 所列 AC，至少一个位于 MS-01 | 通过（29/29） |
| AC 引用的 FR/NFR 都存在；§2/§3 引用的 AC 都存在 | 解析 | 通过：0 悬空引用 |
| 每个 ADR 被 ≥ 1 FR/NFR 或 §2/§3 引用 | 检索 01 层与本文档 §2/§3 | 通过 |
| 每条 INV 有执行层与 AC | 解析 invariants 表；AC 或本文档 §4 引用 | 通过（67 条；新增 INV-OBS-006 → AC-IAM-019、AC-OBS-011） |
| 既有常设检索（Cluster → Shard 术语、0.3.1 之前的残留、Supervisor 控制面身份、`dedicated-nodes`、`gracePeriodSeconds=0`） | 模式 `ClusterUnreachable\|CLUSTER_UNAVAILABLE\|cluster_leases\|CLUSTER_TUNNEL_DOWN\|instance_token_ref\|peer_address\|supervisorToken\|kind: SUPERVISOR\|dedicated-nodes\|dedicatedTeamIds\|gracePeriodSeconds=0`，过滤变更记录后逐条核对 | 通过：剩余命中全部为否定表述、删除/取代说明、"禁止 `gracePeriodSeconds=0`"的规则本身或 ADR 原文 |
| **`dedicated-cluster` 与隔离级别的删除**（常设，0.3.8） | 同 0.3.8 模式 | 通过：剩余命中全部为删除说明、ADR 原文、矛盾登记或 AC-NFR-ISO-003 的"不存在"检查 |
| **`ShardDrainHandler` 残留**（常设，0.3.8） | `ShardDrainHandler` | 通过：只命中变更记录、删除说明与 ADR 原文 |
| **排空归档与排空通知的删除**（常设，0.3.9） | 同 0.3.9 模式 | 通过：命中只在删除说明、ADR 原文与合法的 `ShardStatus.SHARD_DRAINING` 枚举 |
| **期望/观察状态写入规则**（常设，0.3.8；0.4.0 增加"系统路径不得依赖幂等命令改变状态"，REL-067） | 0.3.8 模式；另检索 `Stop(…ArchiveRetryExhausted`、`StopArchiveRetryExhausted`、"经 `WorkspaceCommands` 写 `STOPPED`"（SMR-09 旧写法） | 通过：0 命中；T14 与 SMR-09 改经 `CancelArchive`，命令 × 状态矩阵见 workspace spec §10 |
| **模块依赖方向与类型解析**（常设；0.3.9 判据） | 04 层各模块 Go 块：类型位置的未限定标识符须在本模块 Go/proto 块中定义；限定名须解析到目标模块并符合 ADR-0020 层次；排除方法名与组装层示例代码 | **通过**：上行引用 0；限定名未解析 0；未限定且未定义 0（脚本原始输出 8 个，均为方法名 `Encode`/`Predicate`/`Register`/`Build`/`Get`/`All`/`One` 与组装层示例中的 `Config`）；模块边 11 条全部向下（新增 workspace → identity 的 `RevocationWriter` 经 iam 限定名出现在散文与 Go 注释中）；散文接口名 `RevocationWriter`、`RevocationReader`、`WorkspaceImpactReader`、`LockShardStatus`、`BatchRunner`、`WatermarkPredicate`、`SubtreeScope` 均有 Go 签名 |
| **每张表只有一个拥有模块**（常设；0.3.8 判据） | 收集各 spec"拥有的数据"表名；在 04 层全部文档中检索 `FROM`/`UPDATE`/`INSERT INTO`/`JOIN`/`DELETE FROM` 后的表名 | 通过：58 张表（新增 `team_moves`、`workspace_transfers`），无重复拥有；跨模块 SQL 0（首次运行发现 db spec §4.2 写回模式中写出 `FROM workspaces`，已改为由 workspace 仓储执行的说明） |
| **db 包不写出非 db 表名**（常设，0.4.0 新增，ARCH-074） | db spec/interfaces 中 SQL 语句的表名只能是 db 拥有的 `outbox`、`outbox_cursors`、`leases`、`shard_leases`、`idempotency_keys`；`TenantScope` 片段只引用调用方传入的列 | 通过：SQL 中 0 处；散文提及（全局加锁顺序、写回模式说明）不计 |
| **每个 RPC 恰好一个授权声明**（常设；0.4.0 改写，用户裁决 5，ARCH-076） | 解析 04 层全部 proto `service`/`rpc`：`idekube.plugin.*` 包为插件接口，排除；其余每个 RPC 须在定义行（或紧随的续行注释）恰有一个 `perm:`（不得含 `\|`、`/`、"或"、`AND`、"另需"），或其 service 恰有一个 service 级 `principal`；两者都没有或同时出现即失败；service 注释中的 `perm:` 不计入 | **通过**：全部 288 个 `rpc`，排除插件接口 11 个 service 的 69 个；其余 38 个 service：用户主体 RPC 204 个，全部恰有一个 RPC 级 `perm:`；服务身份 RPC 15 个（`AgentRegistrationService`=AGENT_REGISTRATION、`RuntimeAgentService`=AGENT、`GatewayService`=GATEWAY、`SupervisorService`=INSTANCE、`TunnelService`=AGENT）；仍在 service 注释中承载权限的 service 0；使用的 75 个权限字符串全部在 FR-TEN-003/020 目录中，`team.move` 不再出现。首次运行发现 plugin-framework §3~§6 的 proto 块缺包名而被误计为平台 RPC，已补包名。（与 0.3.9 的 204/架构评审的 194 口径差异：本轮把服务身份 RPC 单列、插件接口按包名排除） |
| **跨模块不变量的序列化点**（常设，0.3.8） | 对执行层含 TX、且涉及两个模块表的不变量，逐条写明锁或序列化点及其具名方法 | 通过，见下表（0.4.0 增加 `LockShardStatus`、decommission 计数、`users` → `role_bindings` 顺序、`SubtreeScope`、写回加锁） |
| **指标名有定义且子系统合法**（常设，ARCH-049） | `idekube_[a-z0-9_]+`（排除变更记录与 ADR-0019 改名示例）都应在某个 04 层 spec 定义；`<subsystem>` 合法；gauge 不以 `_total` 结尾 | 通过：134 个指标名，未定义 0（0.3.8 结论中作为改名示例的旧指标名已随本表重写移除）；0.4.0 新增 `idekube_db_*`、`idekube_iam_revocation_*`、`idekube_gateway_revocation_*`、`idekube_workspace_shard_retirement_blockers`、`…_batch_items_total`、`…_archive_desired_mismatch` 均已定义；删除 `idekube_observability_audit_outbox_backlog` |
| **可委派写权限的信任锚审查**（常设，REL-038；0.4.0 改为逐字段比对，用户裁决 1） | 见 §6.1 的方法：对每个声明可委派写权限的 RPC 解析请求消息的可写字段（展开一层同包消息），逐个在 §6.1 该权限行中核对 | 首次运行：`team.archive` 缺行，`CreatePlatformRootTeam`/`CreateChildTeam` 的 `slug`/`display_name`、`UpdateSettings` 的 7 个字段、`CreateWorkspace` 的 8 个字段、`StartWorkspace.recovery_source` 未在表中列出——均已补入；复跑：已定义请求消息的 39 个可写字段全部有理由，缺项 0；`UpdateWorkspaceSettings.settings.env_overrides` 列在新的 `workspace.settings.update` 行。**另有 70 个 RPC 的请求消息尚未定义**，无法逐字段核对（如 `UpdateWorkspaceRequest`、`UpdateClusterRequest`、`CreateRoleRequest`、`UpdatePlatformPoliciesRequest`），按其注释列出的字段核对，消息补齐前列为 §7 待补齐项 |
| **增量游标必须基于提交水位**（常设，0.4.0 新增，用户裁决 3，REL-065） | 检索 04 层与 data-flow 中的 `resume_token`、增量读取、游标、`serial`、`id >` 等，逐个归类读取者并核对其位置是否为 `(txid, id)` 且使用 `WatermarkPredicate` | 逐个归类后：outbox 持久游标（Dispatcher、各 Sink、Notifier、Usage Meter、`workspace.lifecycle`）与广播读取者（`WatchRoutes`、授权缓存失效、SSE）—— `(txid, id)` + 提交水位 ✓；`revocations` 的 `WatchRevocations` 与 server 撤销缓存 ✓（0.4.0 改写）；**`workspace_events` 的 `GetWorkspaceLogs(follow)` 未定义位置**——已补 `txid` 与按 `(txid, id)` 的水位读取；Gateway 本地审计文件的补传游标为本地单写者文件偏移，不是 DB 增量读取（不适用）；`notification_deliveries`、`ide_notifications` 为 `SKIP LOCKED` 认领式队列（不适用）；分页 `page_token` 为查询分页（不适用）。复跑：违反 0 |
| **outbox 事件 → 消费者登记**（常设，0.4.0 新增，ARCH-072） | 从 04 层各 interfaces 的领域事件节提取事件名，逐个匹配 db spec §4.3 登记表的事件模式；持久游标类消费者名须在表中 | 通过：72 个事件名全部匹配登记表（`notification.sent\|failed` 只出现在删除说明中）；持久游标消费者 5 个：`audit.dispatcher`、`audit.sink.<name>`、`notifier`、`usage.meter`、`workspace.lifecycle`；`gateway.routes` 已改为广播读取者 |
| **RPC 命名与旧名残留**（常设，0.4.0 新增，ARCH-078） | 按作用域拆分的 RPC 名符合 `<Verb><My\|Team\|Platform><Noun>`；`Ide[A-Z]` 在 proto 与 RPC 名中 0 处；旧名（`ListUserEnvVars` 等、`SetEnvVar`、`QueryAuditEvents` 等、`ListAllTeams`、`AdminCreateRootTeam`、`CreateRootTeam`、`ListTeams`、`GetEffectiveRole`、`ExportUsage`、`ListDeliveries`、`TransferWorkspace`、`MoveTeam`、`audit_outbox`）只出现在变更记录、改名或删除说明、ADR 原文与本文档历史行 | 修订过程中把 01/05/06 层残留的 `GetEffectiveRole`、`ListAllTeams`、`AdminCreateRootTeam`、`SetEnvVar`、`ListDeliveries` 等旧名改为新名；复跑：`Ide[A-Z]` 0；旧名的剩余 6 处命中为 ADR-0017 原文、本文档变更记录与 §7 历史行、README OQ-065 裁决记录，以及 `CreateMyRootTeam`/`ListTeamsResponse` 的子串误报 |
| **proto 判据**（常设，0.4.0 新增，ARCH-077） | 实体与协议帧消息（非 `*Request`/`*Response`）必须在某个模块的 proto 块中定义；跨包引用必须写全限定名 | **未全部通过（如实记录）**：Agent/Supervisor 协议帧与 Gateway 隧道帧未定义 **0**（0.4.0 补齐 `Ack`、`CommandResult`、`Ping`/`Pong`、`Status`、`Log`、`PortOpened`、`Notify`、`Shutdown`、`ConfigUpdate`、`RefreshCredential`、`Source`、`GitCredential`、`IDESpec`、`SSHAuthorizedKey`、`Heartbeat`、`ImagePullCredential`、`ExecInput`/`ExecOutput`、`Capacity`、`Health`、`Condition`、`RegistryCredential`、`TunnelFrame`、`RouteSnapshot` 等）；**其余实体消息未定义 34 个**（identity 2、observability 6、plugin-framework 7、scm 6、storage 2、tenancy 4、workspace 6、另有 `rpc ValidateConfig(...)` 占位 1）；**跨包未限定引用 6 处**（iam `HealthStatus`、scm `StartContext`/`ProviderDescriptor`、storage `SnapshotStore`、workspace `InstancePhase`/`Snapshot`）。按 ARCH-077 的建议，这些在各模块任务卡开始前补齐（T-BASE-12，§7） |
| 状态机转换 ↔ FR | — | 通过（SM-Workspace T1–T27：新增 T27 ↔ FR-WS-006/FR-RT-015；新增 SM-TeamMove ↔ FR-TEN-016、SM-WorkspaceTransfer ↔ FR-WS-013） |
| 矛盾检查 | — | 0.4.0 新增矛盾及解决见 domain-model §7（退役依赖 owner 行动、`workspace.update` 覆盖设置、"一个权限"与两侧同意和服务身份、`stop` 幂等与系统路径）；未决语义集中在 OQ-002/004/014/016/018/040/045~052/056、058~061（OQ-033~035、OQ-044、OQ-053~055、OQ-062 为 deferred；OQ-057 不再适用；OQ-063~065 decided） |

**跨模块不变量的序列化点**（0.3.8；0.3.9 增加执行方法；0.4.0 更新）：

| 不变量 | 涉及的表（模块） | 序列化点 | 执行该锁的具名方法 |
|---|---|---|---|
| INV-TEN-007、INV-TEN-011 | `teams`/`quotas`（tenancy）、`workspaces`（workspace） | 在调用方事务中按 `depth ASC, id ASC` 对祖先链的 Team 行 `FOR UPDATE`，再在同一事务计数（0.4.0：计数接收 tenancy 解析的子树 Team ID 列表） | `tenancy.QuotaReserver.Reserve(ctx, tx, …)` → `tenancy.WorkspaceUsageCounter.CountForReservation(ctx, tx, subtreeTeamIDs, userID)` |
| INV-TEN-008（子树作用域，0.4.0） | `teams`（tenancy）、各租户表 | 子树查询在调用方事务中先 `FOR SHARE` 子树根行再读子树 ID，与 `ReceiveTeam` 的 `FOR UPDATE` 串行化 | `tenancy.TeamTree.SubtreeScope(ctx, tx, rootTeamID)` → `db.SubtreeScope(teamIDs)` |
| INV-TEN-009（Team 移动，0.4.0） | `teams`、`team_moves`（tenancy） | 接收、取消、拒绝、过期先 `FOR UPDATE` `team_moves` 行；接收按 `depth ASC, id ASC` 锁源与目标祖先链及被移子树根 | `ReceiveTeam` 事务（tenancy spec §5.10） |
| INV-WS-014、INV-RT-003 | `workspaces`（workspace）、`shards`/`clusters`（runtime）、`shard_leases`（db） | 绑定事务以 `FOR SHARE` 读取 Cluster 与 Shard 行并复核 `ACTIVE`；强制退役按 `clusters` → `shards` → `workspaces`（`ApplyShardLoss`）→ `shard_leases`（`Invalidate`）加锁并同事务吊销凭据（0.4.0 调整顺序）；计划内 decommission 在 `FOR UPDATE` 锁定 Shard 行之后计数绑定（REL-071 (b)）；T24 以 `global_lease` 谓词写回 | `runtime.ClusterRegistry.LockForBinding(ctx, tx, shardID)`；强制退役 RPC 内的 `db.ShardLeaseStore.Invalidate(ctx, tx, shardID)`；`DecommissionShard` 事务；`db.GlobalLeaseFence.Predicate()` |
| 管理员批量归档的 `DRAINING` 前提（0.4.0，ARCH-080） | `shards`（runtime）、`workspaces`（workspace） | 每个子事务以 `FOR SHARE` 读取 Shard 行复核 `DRAINING`，与 `UncordonShard`/decommission 的 `FOR UPDATE` 串行化 | `runtime.ClusterRegistry.LockShardStatus(ctx, tx, shardID)` |
| INV-RT-009、INV-RT-012 | `shards`（runtime）、`shard_leases`（db） | 获取事务先 `FOR SHARE` 读 `shards`（凭据代、非 `DECOMMISSIONED`），再执行获取语句；写回事务先锁工作空间行、最后以写回谓词 `FOR SHARE` 读租约行（0.4.0，REL-069） | runtime Agent Endpoint 内的 `db.ShardLeaseStore.Acquire(ctx, tx, …)`；`db.ShardLeaseFence.Predicate()` |
| INV-TEN-017 | `role_bindings`（tenancy）、`users`（iam） | 挂起、注销、撤销与目录同步停用在同一事务中锁住全部 `platform-admin` 绑定行后计数 | `iam.PlatformAdminGuard.EnsureNotLastPlatformAdmin(ctx, tx, userID)`（tenancy 实现） |
| INV-IAM-009 | `role_bindings`（tenancy）、`users`/`identities`/`sessions`（iam） | 自动关联判定与平台角色授予都先以 `FOR UPDATE` 锁定目标 `users` 行；0.4.0：授予路径在写入绑定之前调用，统一顺序 `users` → `role_bindings`（REL-071 (a)） | 登录事务内 iam 自行锁定后调用 `iam.PlatformRoleReader.HasPlatformRoleBinding(ctx, tx, userID)`；授予事务内先调用 `iam.IdentityLinkGuard.DisableAutoLinked(ctx, tx, userID)` |
| INV-IAM-003（0.4.0） | tenancy 的授权数据、`revocations`（iam） | 撤销条目与授权变更同一事务写入 | `iam.RevocationWriter.Write(ctx, tx, entries)` |
| 所有权转移（0.4.0） | `workspace_transfers`、`workspaces`（workspace）、`revocations`（iam） | 先 `FOR UPDATE` 转移行，再以 `generation` CAS 写工作空间，同一事务写撤销条目 | `ReceiveWorkspace` → `WorkspaceCommands.Transfer` |
| INV-RT-004 | `team_settings`（tenancy）、`clusters`（runtime） | 只约束调度决策（读取），不需要序列化点 | — |
| INV-WS-011 | `team_settings`（tenancy）、`workspaces`/`workspace_classes`（workspace）、`projects`（scm） | 只在写入新引用时判定；0.4.0 的影响计数（`WorkspaceImpactReader`）在设置写入事务内读取，只用于提示与确认，不需要序列化点 | — |

### 6.1 可委派写权限的信任锚审查（常设，0.3.7，REL-038）

信任锚类权限的定义见 ADR-0017 补充 0.3.6 §A.1：能改变平台的认证来源、组件凭据、在工作空间内执行的代码，或把数据发往平台外部。下表逐个列出可委派的写权限、其 RPC 的可写字段，以及不属于信任锚的理由。新增可委派写权限或在其 RPC 中新增可写字段时，必须先在本表中给出理由，否则按信任锚处理（ADR-0017 补充 0.3.7 §5）。**0.4.0 修正检查方法**（用户裁决 1，REL-066、PR-052）：0.3.9 的复跑按权限逐行叙述，没有逐个列出新 RPC 的可写字段，因而漏掉了 `UpdateWorkspaceSettings.envOverrides`；此后的检查以脚本从 proto 中为每个声明可委派写权限的 RPC 解析其请求消息的可写字段（去掉资源 ID、`expected_generation`、`update_mask` 与 `Idempotency-Key`，并展开一层同包的消息类型字段，如 `settings` → `workspace_class_id`、`ide_id`、`env_overrides`），逐个核对本表该权限行的"RPC / 可写字段"列中是否出现该字段名（snake_case 或 camelCase），缺项即失败；请求消息尚未定义的 RPC 单列为"无法逐字段核对"，计入 §6 结果并在消息补齐前按其注释列出的字段核对。

| 权限 | RPC / 可写字段 | 不属于信任锚的理由 |
|---|---|---|
| `user.update` | `UpdateUser`：`display_name`、`avatar_url`（0.3.9 起 `primary_email` 经独立的 `UpdateUserPrimaryEmail`） | 只是展示信息；`primary_email`（通知与一次性链接的收件地址；0.7.0 起不再是关联键）另属不可委派的 `user.email.update` |
| `user.suspend` / `user.deactivate` / `user.session.revoke` | 挂起、恢复、注销、撤销会话 | 只减少目标用户的访问，受目标规则约束（不能操作权限更高的用户）与最后一个平台管理员守卫；不能授予访问或改变认证来源 |
| `role.manage` | 自定义角色的权限项、描述 | 受授予上界约束，不能放入不可委派权限（`PERMISSION_NOT_DELEGABLE`），INV-TEN-016 |
| `role.assign` | 授予/撤销平台角色绑定 | 受授予上界约束，只有 platform-admin 能授予 platform-admin；不可经 IdP 映射获得 |
| `idp.sync` | 触发目录同步、确认挂起的停用 | 只按 IdP 的现有结果执行同步，不修改 IdP 定义、映射或 `usernameClaim`（这些属 `idp.manage`；0.7.0 删除 `linkByEmail`） |
| `cluster.manage` | `UpdateCluster`：`labels`、`region`、`boundTeamIds`、`snapshotStoreId`；`UpdateShard`：`providerHints`（0.3.9 起二者不能写 `providerConfig`、入口字段与 `gatewayMode`，它们在 `cluster.trust.manage` 的独立 RPC 中）；cordon/uncordon/drain/decommission/强制退役 | 标签、区域、放置提示只影响调度与放置；`boundTeamIds` 只决定此后哪些 Team 的工作空间可以调度到该 Cluster（调度范围，0.3.8 删除 `dedicated-cluster` 后不构成任何隔离承诺）；`providerHints` 的键限于 Provider 声明的白名单并与 class 扩展字段按键合并（0.3.8，REL-055 (b)），残余：白名单中的 `runtimeClassName` 等键可改变整个 Shard 的容器运行时隔离强度，记为隔离强度风险；`snapshotStoreId` 只能在 platform-admin 以 `storage.manage` 登记过的 Store 中选择；生命周期操作影响可用性与数据（drain 只停止新的放置，0.3.9 起不写任何工作空间；强制退役有失联时长与确认守卫），不改变认证来源、凭据、执行的代码或外发路径。入口字段与 `gatewayMode` 已移出（`cluster.trust.manage`） |
| `workspaceclass.manage` | CPU/内存/存储、`extendedResources`、`providerExtensions`（Provider 声明的键白名单：K8s 为 `nodeSelector`、`tolerations`、`runtimeClassName`、`priorityClassName`）、`status`、`priceHint` | 只影响资源与放置；白名单之外的键被拒，Provider 不得据此放宽 `restricted` 安全上下文；不涉及镜像、凭据或外发。残余：`runtimeClassName` 可选择隔离强度不同的容器运行时，记为隔离强度风险而非信任锚 |
| `policy.update` | `UpdatePlatformPolicies`：`inactivityTimeout` 默认与上限、镜像仓库白名单、是否允许用户创建 Team、是否启用个人 Team、默认配额、`maintenanceMode`（FR-ADM-003；环境变量受限名单 `workspace.envPolicy` 只能经平台配置文件修改，不在本 RPC 中） | 镜像白名单只限制用户在**自己的**工作空间中能用哪些镜像，放宽它不会让操作者在他人工作空间中执行代码；其余为配额与可用性策略。认证、映射平台角色开关与 KEK 等只能经静态配置修改，不在本 RPC 中 |
| `team.create.root` | `CreatePlatformRootTeam`：`slug`、`display_name`（0.4.0 改名，请求不含 `parent_team_id`） | 创建者成为该 Team 的 owner，不获得其他 Team 或平台的权限 |
| `notification.manage` | IDE 内渠道的规则：`event_pattern`、收件人（owner 或平台用户 ID）、`enabled`（0.3.8 起不能选择 email 渠道） | 收件人只能是平台用户本人的 IDE，不能填写任意地址，因此不构成外发路径；**读取范围**（0.3.8，REL-051）：投递时按每个收件人对事件所涉资源的读权限过滤（不满足即 `DROPPED/RECIPIENT_NOT_AUTHORIZED`），Team 作用域规则只匹配该 Team 子树的事件，因此不能把无权读取的事件元数据路由给他人；邮件只用于平台内置事件、只发给事件所涉的用户本人；发往外部端点的 webhook 规则属不可委派的 `notification.webhook.manage` |
| TEAM 类：`team.update` | `UpdateTeam`；`UpdateSettings` 的 TeamSettings 全部字段：`default_workspace_class_id`、`allowed_workspace_class_ids`、`cluster_selector`、`bound_cluster_ids`、`inactivity_timeout`、`max_running_duration`、`allow_admin_access`、`workspace_retention_days`、`archive_after_stopped_days`、`member_removal_policy`、`member_inheritance`（0.3.8 删除 `isolationLevel`），以及 0.4.0 的 `confirm_unsupported`（确认修改 class 后不被支持的已有工作空间数）；`RegistryCredentialService` 的 `…TeamRegistryCredential…`（0.3.8，REL-055 (a)；0.3.9 按作用域拆分） | 作用域限于本 Team 子树；Cluster 选择只能在平台允许该 Team 使用的 Cluster 中收窄（调度范围）；Team 级镜像仓库凭据只用于本 Team 工作空间的镜像拉取，不改变平台的认证来源、组件凭据或平台范围执行的代码；共享节点上已缓存的私有镜像可被其他 Team 的实例使用（REL-055 (c)），用户 2026-10-17 裁决忽略，记为已知残余；0.5.0：`default_workspace_template_id`、`allowed_workspace_template_ids` 只能在平台已发布的模板中选择默认值或收窄范围，不改变任何模板的内容（修改模板属不可委派的 `workspacetemplate.manage`），因此不属于信任锚 |
| IMPLICIT：`self.manage` 中的 `RegistryCredentialService` 的 `…MyRegistryCredential…`（0.3.8；0.3.9 按作用域拆分） | 本人的镜像仓库凭据 | 只作用于本人的工作空间 |
| `workspace.archive.retry`、`workspace.archive.shard`（PLATFORM，0.3.9；0.4.0 加入 `platform-workspace-operator`，用户裁决 9） | `RetryArchive`：`workspace_id` 或 `shard_id`（只作用于 `RetryExhausted` 者）；`ArchiveShardWorkspaces`：`shard_id`、`stop_running`（0.4.0：只对 `DRAINING` 的 Shard；已停止者、保留卷的 `FAILED` 者，`stop_running` 时先停止运行中的工作空间；写入的意图 owner 不能取消） | 只把工作空间的数据移入归档快照（先确认快照 `READY` 再删卷，NFR-AVL-006），用户启动即在其他 Shard 恢复，不读取内容；不改变认证来源、组件凭据、执行的代码或外发路径。残余：`stop_running` 会中断会话（可用性影响，与该角色已持有的对所有 Team 的 `workspace.stop` 同级）；恢复后访问地址改变（`EndpointChanged`）；owner 在归档完成前不能启动该工作空间 |
| `workspace.purge.shard`（PLATFORM，0.4.0，用户裁决 2；只属于 platform-admin，不加入任何预定义职能角色） | `PurgeShardDeletedWorkspaces`：`shard_id`、`confirm_shard_id`、`reason` | 只提前删除 owner 已删除、仍在保留期内持有卷的工作空间的数据，不授予任何访问、不改变认证来源、凭据、执行的代码或外发路径。残余：破坏性且不可逆（之后不能 `RestoreDeletedWorkspace`），因此要求显式确认、只对 `DRAINING` 的 Shard、告警级审计，并不放入职能角色 |
| TEAM 类：`team.archive` | `ArchiveTeam`/`UnarchiveTeam`：`team_id`（级联到子树） | 只影响可用性（停止子树中的工作空间、禁止新建），不授予访问、不改变认证来源、凭据、执行的代码或外发路径；0.4.0 补入本表（逐字段检查发现缺行） |
| TEAM 类：`member.*`、`quota.update`、`team.create_child`、`team.move.send`/`team.move.receive`（0.4.0 取代 `team.move`） | 成员与基础角色、配额、子 Team（`CreateChildTeam`：`parent_team_id`、`slug`、`display_name`）；`SendTeam`：`team_id`、`target_parent_team_id`；`ReceiveTeam`/`DeclineTeamMove`/`CancelTeamMove`：`move_id` | 受授予上界、配额上限与树守卫约束；移动需要源与目标两侧各自在自己的资源上同意，接收时重新校验环、深度与配额；`team.transfer`、`team.delete` 另属不可委派 |
| TEAM 类：`envvar.team.manage`、`project.create/update/delete` | Team 级环境变量；Project 的仓库与配置覆盖 | 会在本 Team 成员的工作空间中生效，用户裁决（REL-044）明确它**不是**安全边界，残余影响包括成员工作空间内的个人凭据（SCM token、个人 SSH 密钥、用户级变量，0.3.8 用户裁决"写明"，REL-054），作用域限于本 Team 的工作空间；变量名受平台受限名单约束（不区分大小写，FR-WS-008）；`project.update` 修改仓库不受名单约束，但工作空间的来源在创建时固定、不可更改，Project 的覆盖在成员工作空间下次启动时生效（FR-WS-024，0.3.9 用户裁决）；平台范围的代码执行面（supervisor 镜像覆盖、IDE 注册）不在这些权限中（前者属 `cluster.trust.manage`，后者只经平台配置）；0.5.0：Project 的 `workspace_template_id`、`workspace_template_parameters` 覆盖只能选择平台已发布的模板与模板声明为 PROJECT 可覆盖的参数，同属"不是安全边界"的 Team 级配置 |
| TEAM 类：`workspace.update` | `UpdateWorkspace`：`name`、`description`、`pinned`（0.4.0：记录 `pinned_by`，只有 owner 本人的固定取消待定归档） | 展示信息与"不因停止超时归档"的标记，不进入工作空间、不改变其执行环境；职能角色持有它不会改动 owner 已有的归档安排（用户裁决 1） |
| TEAM 类：`workspace.settings.update`（0.4.0 自 `workspace.update` 拆出，用户裁决 1；owner/admin 全部、member `own`；`workspace-operator`、`platform-workspace-operator` 与其他职能角色不持有） | `UpdateWorkspaceSettings`：`settings.workspace_class_id`、`settings.ide_id`、`settings.env_overrides`（另有 `workspace_id`、`expected_generation`、`update_mask`） | `workspace_class_id`、`ide_id` 只能在 Team 允许列表与平台注册的 IDE 中选择，影响资源与开发环境；`env_overrides` 会进入该工作空间进程的环境——它与 Team 级环境变量同一信任级别（FR-WS-008：Team 管理员写入的配置不是安全边界，用户裁决），因此只授予 owner 本人与 Team owner/admin，非 owner 写入受平台受限名单约束，运维职能角色不持有（UC-025"不进入内容"）；不改变平台的认证来源、组件凭据或外发路径。残余：Team owner/admin 可在成员工作空间中注入非受限变量（同 FR-WS-008 已接受的残余）；0.5.0：`settings.workspace_template_id`、`template_version_policy`、`pinned_template_version`、`workspace_template_parameters` 同样只在平台已发布、Team 允许的模板与模板声明为 WORKSPACE 可覆盖的参数中选择 |
| TEAM 类：`workspace.create`/`start`/`stop`/`delete`/`snapshot`、`workspace.archive`/`workspace.archive.cancel`（默认 `own`）、`workspace.port.update`、`snapshot.delete`、`envvar.own.manage` | 工作空间生命周期、立即归档与取消（0.3.9）、端口可见性（默认 `own`）、快照、个人变量；`CreateWorkspace`：`team_id`、`source`（`type`、`project_id`、`context_url`、`snapshot_id`）、`workspace_class_id`、`ide_id`、`name`、`cluster_selector`、`start`、`env_overrides`（由创建者即 owner 写入）；`StartWorkspace`：`recovery_source`（`snapshot_id`、`empty`） | 作用于具体工作空间或本人；端口可见性的修改默认只限本人的工作空间（ADR-0017 补充 0.3.6 §B）；创建时的 `env_overrides` 与用户级变量同一信任级别 |
| TEAM 类：`workspace.transfer.send`、`workspace.transfer.receive`（0.4.0，用户裁决 6） | `SendWorkspace`：`workspace_id`、`to_user_id`；`ReceiveWorkspace`/`DeclineWorkspaceTransfer`/`CancelWorkspaceTransfer`：`transfer_id` | 只改变工作空间的 owner，需要接收人本人同意；接收要求已停止并清空 `envOverrides`，同事务撤销原 owner 的访问 token；不改变认证来源、凭据、执行的代码或外发路径。残余：卷中原 owner 的文件随工作空间转给接收人（控制台提示） |

### 6.2 P0 FR ↔ UC 步骤核对表（0.3.8，PR-036；0.3.9 增加 FR-IAM-015、FR-WS-024）

脚本给出每条 P0 FR 在用例正文中首次出现的步骤（最多列 3 处）；0.3.8 新增的引用逐条人工核对过步骤内容。

| FR | UC 步骤 |
|---|---|
| FR-IAM-001 | UC-001 4 |
| FR-IAM-002 | UC-013 1 |
| FR-IAM-003 | UC-002 3、UC-002 3a（0.7.0：不关联）、UC-013 2 |
| FR-IAM-004 | UC-002 5 |
| FR-IAM-005 | UC-010 4 |
| FR-IAM-006 | UC-001 3 |
| FR-IAM-007 | UC-002 3、UC-002 3d/3e（0.7.0：用户名生成与冲突） |
| FR-IAM-008 | UC-015 2、UC-023 3、UC-027 3a |
| FR-IAM-011 | UC-010 1 |
| FR-IAM-012 | UC-003 4、UC-003 6 |
| FR-IAM-013 | UC-002 5 |
| FR-IAM-015 | UC-002 2、UC-013 1（0.3.9；0.7.0 删除 UC-002 3a 的关联条件） |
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
| FR-WS-024 | UC-030 3、UC-030 4a、UC-030 4b（0.3.9）、UC-005 4b、UC-005 1b（0.6.0） |
| FR-WS-025 | UC-005 1、UC-005 4、UC-031 1（0.5.0） |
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
| FR-NET-014 | UC-010 3（0.5.0） |
| FR-NET-015 | UC-010 3d（0.5.0） |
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
| FR-OBS-010 | UC-013 3（0.7.0：迁移通知；原 UC-002 3a、UC-013 2 的关联通知删除）、UC-014 4b… |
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
| FR-ADM-009 | UC-032 0-2、UC-032 0-3（0.6.1）、UC-032 A2、UC-032 A3、UC-032 A4、UC-032 B3（0.6.0） |

## 7. 待补齐清单

| 项 | 负责层 | 目标里程碑 |
|---|---|---|
| AC for FR-IAM-010 / FR-RT-010（0.4.0：FR-WS-013 已有 AC-WS-030） | 05 | MS-03 规划时 |
| ~~AC for NFR-ISO-003 dedicated-cluster~~ | 05 | 0.3.4 已补 AC-NFR-ISO-003 |
| AC for NFR-OPS-004 备份/恢复演练 | 05 | MS-02 |
| ~~OQ-003（Organization）决策后对 02/03 的影响分析~~ | 02/03 | 已于 0.2.0 完成 |
| ~~OQ-028~031 裁决后的影响分析~~ | 01/02/03/04 | 0.3.6 已完成 |
| ~~NFR-OPS-001 MS-01 部分（Helm + 二进制安装）的独立 AC~~ | 05 | 0.3.7 已补（AC-NFR-OPS-001 的 MS-01 部分） |
| ~~OQ-053（CRD 决策）裁决后：NFR-OPS-004 的 RPO/RTO、DR 后安全状态重建流程与 AC-NFR-OPS-004 补全~~ 0.5.0 已完成设计（ADR-0022）；剩余为 OQ-066/067 的目标值与策略确认 | 01/03/05 | 所有者确认 OQ-066/067 后 |
| ~~OQ-054/055（Gateway 重审、Supervisor 复核）后的设计与 FS/AC~~ 0.5.0 已完成（ADR-0026/0024）；剩余为 OQ-072/073/075/076 与会话守卫 PoC（T-NET-16） | 03/04/05 | 所有者确认与 MS-02 |
| ~~OQ-040 裁决后对 identity（`UpdateUserPrimaryEmail` 的 `primaryEmail` 约束）的影响分析~~ | 01/02/04 | 0.6.3 已完成（FR-IAM-015、FR-ADM-006、AC-ADM-006）；0.6.4：OQ-083 decided，不提供邮箱验证流程 |
| ~~OQ-044 随 Supervisor 身份设计复核后的 Agent 权限下限~~ | 01/03/04 | 0.6.3 已完成（所有者裁决"Agent 只有 namespace 内的权限"，ADR-0035） |
| OQ-045~052 裁决后的影响分析（多 Shard 里程碑、Agent 与工作空间是否分 namespace、Gateway 耦合条款、新术语、ResourceQuota、C-015 措辞、新角色、Shard 级 boundTeamIds） | 00/01/04/06 | 用户裁决后 |
| T-RT-15（多 Shard 启用）的 04-subsystems/runtime 设计补充 | 04 | MS-02 规划时（0.6.3，OQ-045） |
| 开启多 Shard 前 FS-034~045 的故障注入用例落地（对应评审建议 REL-T01~T17） | 05/QA | MS-02（0.6.3，OQ-045） |
| PR-031：MS-01 依赖表补入 OQ-002/016/018/060（用户裁决"下一轮解决"） | 06 | 下一轮 |
| ~~OQ-062（team 端口与浏览器隔离的告知或控制，0.3.8）裁决后：可能新增 MS-01 交付物、平台策略项与 AC~~ | 01/04/05/06 | 0.6.4 已完成：subdomain 模式的隔离提前到 MS-01（FR-NET-013、AC-NET-013、ADR-0026 补充 0.6.4），不新增平台开关或提示 |
| ~~OQ-063（local 账号的邮箱验证语义）裁决后的修订~~ | 01/04/05 | 0.3.9 已完成（FR-IAM-015） |
| ~~OQ-064（OIDC 显式 `email_verified=false`）、OQ-065（`MoveTeam` 的双资源授权写法）裁决后的修订~~ | 01/04/05 | 0.4.0 已完成（`emailVerifiedPolicy`；发送与接收） |
| ~~模块依赖方向常设检查发现的本模块未定义类型（§6，0.3.8 首次运行）~~ | 04 | 0.3.9 已补齐（ARCH-066，§6 复跑为 0）；字段在 MS-00 接口冻结前可补充 |
| OQ-061（应急运维子命令的 L0 旁路）裁决后对 FR-ADM-008 与 AC-ADM-008 的修订 | 01/05 | 用户裁决后 |
| proto 判据未通过项（0.4.0，ARCH-077）：34 个实体消息未定义、6 处跨包未限定引用（§6 proto 判据行列出） | 04 | 各模块任务卡开始前（T-BASE-12）；协议帧已为 0 |
| §6.1 逐字段核对：70 个 RPC 的请求消息尚未定义，暂按注释核对（0.4.0） | 04 | MS-00 接口冻结前 |
| 本轮（0.4.0）修订未经三位审查者复审（用户要求修复后直接收工）；结论与常设检查结果均为作者自查 | 全部 | 用户决定是否复审时 |
| 0.5.0 新设计（ADR-0022~0027 与相应各层修订）未经三位审查者评审；§6 中 0.4.0 的部分常设检查未对本轮新增契约重跑 | 全部 | 下一轮评审前 |
| ~~0.5.0 新依赖待批准~~ 0.6.0：所有者 2026-10-21 裁决 6 批准，登记于 C-001 与 implementation-plan §6.1；git 客户端的许可证扫描（GPL-2.0，聚合分发）待 T-BASE 核实 | 06 | 相应任务开始前 |
| 0.6.0 修订（ADR-0028~0030 与各层修订）未经三位审查者复审 | 全部 | 下一轮评审 |
| 契约扩展 C12（服务只监听 loopback）需要 idekube-container 配合（OQ-080） | 00/03/04 | 所有者裁决后 |
| A-018（数据库身份函数可执行）、A-019（Envoy 按请求 SNI/SAN）由 AC-NFR-OPS-004 与 AC-NET-019 核实 | 05 | MS-01 开工后 |
| idekube-container 契约中的未核实假设（`/health` 在服务不健康时的状态码、钩子时点、主容器中的 shell 工具、path 模式下的服务可用性、S3 用户元数据）由 T-QA-05 与 AC-RT-030 核实 | 04/05 | MS-01 开工后 |
| 0.6.3 修订（ADR-0035/0036、ADR-0025 补充 0.6.3 与各层修订）与 0.6.4 修订（OQ-083/084 decided，ADR-0034 补充 0.6.4）未经三位审查者复审；0.6.4 追加：`emailVerifiedPolicy` 运行时生效（ADR-0017 补充 0.6.4）、OQ-062 decided（ADR-0026 补充 0.6.4）；§5 已无 open 或 deferred 的 OQ | 全部 | 下一轮评审 |
