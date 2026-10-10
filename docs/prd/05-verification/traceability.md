# 追溯矩阵

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 追溯矩阵 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | 全部上游文档（00 → 05） |

> 追溯链：用户目标 UG → 目标 G → 功能/非功能需求 FR/NFR → 用例 UC → 领域（实体/SM/INV）→ 架构 ADR → 子系统 → 接口 → 验收 AC / 失败场景 FS → 里程碑 MS。
> 本文档由人工维护，每次需求变更后重跑一致性检查（§6）。

## 1. 目标 → 需求

| 目标 | UG | 主要 FR | 主要 NFR |
|---|---|---|---|
| G-001 水平可扩展控制面 | UG-06 | FR-ADM-007, FR-RT-013（按 Shard 分散协调） | NFR-SCA-001~006, NFR-AVL-004/005/008 |
| G-002 可插拔身份源 | UG-03 | FR-IAM-001~003, 007, 009, 014 | NFR-SEC-007 |
| G-003 完整生命周期 | UG-01, 02 | FR-WS-001~006, 012, 014, 016~018, 021~023, FR-STO-008 | NFR-PERF-001/002/005/006, NFR-AVL-006/007 |
| G-004 RuntimeProvider 抽象 | UG-03, 07 | FR-RT-001~015 | NFR-PORT-001/004, NFR-SCA-006, NFR-SEC-011, NFR-ISO-003 |
| G-005 多 Team RBAC | UG-04 | FR-TEN-001~022, FR-ADM-006 | NFR-ISO-001~004, NFR-SEC-003 |
| G-006 模块化可插拔 | UG-07 | FR-PLG-001~006, FR-IAM-002, FR-RT-001, FR-STO-004, FR-SCM-001, FR-OBS-001 | NFR-PORT-001 |
| G-007 安全接入 | UG-01 | FR-NET-001~012, FR-WS-009（C-016） | NFR-SEC-001/004/005/009, NFR-AVL-002 |
| G-008 可审计 | UG-05 | FR-OBS-001, 006, 009, FR-IAM-013, FR-TEN-012, FR-WS-019 | NFR-OBS-003 |
| G-009 一键本地 | 社区 | FR-RT-011, FR-ADM-001 | NFR-OPS-001 |
| G-010 声明式项目配置 | UG-01 | FR-WS-011, FR-SCM-003/004 | — |
| G-011 气隙友好 | UG-03 | FR-ADM-001, FR-RT-007, FR-STO-004 | NFR-PORT-002 |

## 2. 功能需求 → 用例 → 子系统 → ADR → 验收 → 里程碑

| FR | UC | 子系统 | 领域 | ADR | AC | MS |
|---|---|---|---|---|---|---|
| FR-IAM-001 | UC-001, 013 | identity | IdentityProvider | ADR-0002 | AC-IAM-001 | MS-01 |
| FR-IAM-002 | UC-013, 017 | identity, plugin-framework | — | ADR-0002, 0007 | AC-IAM-002 | MS-01 |
| FR-IAM-003 | UC-002, 013 | identity | Identity, INV-IAM-001/002 | ADR-0002 | AC-IAM-003 | MS-01 |
| FR-IAM-004 | UC-002 | identity, tenancy | Session, INV-IAM-005 | ADR-0004, 0016 | AC-IAM-004, AC-TEN-021 | MS-01 |
| FR-IAM-005 | UC-010 | identity | PAT | ADR-0009 | AC-IAM-005 | MS-01 |
| FR-IAM-006 | UC-001 | identity | — | ADR-0002, 0016 | AC-IAM-006, AC-TEN-022 | MS-01 |
| FR-IAM-007 | UC-002 | identity | User | ADR-0002 | AC-IAM-007 | MS-01 |
| FR-IAM-008 | UC-015 | identity, tenancy, workspace, gateway | SM-User, INV-IAM-003 | — | AC-IAM-008, FS-014 | MS-01 |
| FR-IAM-009 | UC-002, 023, 024 | identity, tenancy | Membership(source, sourceProviderId), RoleBinding(source), INV-TEN-014 | ADR-0002, 0013, 0016 | AC-IAM-009, AC-IAM-015, AC-INV-TEN-003, FS-032 | MS-02（基础角色映射）/MS-03（附加/平台角色映射） |
| FR-IAM-010 | — | identity | — | — | **缺 AC（P2）** | MS-03 |
| FR-IAM-011 | UC-010 | identity, gateway | SSHPublicKey | ADR-0005 | AC-IAM-011 | MS-01 |
| FR-IAM-012 | UC-003 | identity, runtime | ServiceIdentity, INV-IAM-006 | ADR-0001 | AC-IAM-012 | MS-01 |
| FR-IAM-013 | UC-002 | identity, observability | AuditEvent | — | AC-IAM-013 | MS-01 |
| FR-IAM-014 | UC-023 | identity, tenancy, plugin-framework | Identity.status, SM-User, `idp_sync_runs` | ADR-0013, 0007(补充) | AC-IAM-014, FS-029 | MS-02 |
| FR-TEN-001 | UC-004 | tenancy | Team, SM-Team | ADR-0003 | AC-TEN-001 | MS-01 |
| FR-TEN-002 | UC-004 | tenancy, workspace | Membership, INV-TEN-002 | ADR-0003 | AC-TEN-002 | MS-01 |
| FR-TEN-003 | UC-004, 005, 009, 012 | tenancy | Role（基础角色） | ADR-0009, 0016 | AC-TEN-003 | MS-01 |
| FR-TEN-004 | UC-001, 012, 015 | tenancy | Role, RoleBinding（平台）, INV-TEN-017 | ADR-0009, 0016 | AC-TEN-004 | MS-01 |
| FR-TEN-005 | UC-004, 025 | tenancy | INV-TEN-001, RoleBinding | ADR-0003, 0016 | AC-TEN-005, AC-TEN-021 | MS-01（基础角色）/MS-03（附加角色） |
| FR-TEN-006 | UC-011 | tenancy, workspace | Quota, INV-TEN-007 | ADR-0003, 0004 | AC-TEN-006, FS-007 | MS-01 |
| FR-TEN-007 | UC-002 | tenancy, identity | INV-TEN-005/006 | ADR-0003 | AC-TEN-007 | MS-01 |
| FR-TEN-008 | UC-004, 007 | tenancy | TeamSettings（0.3.0 删 allowPublicPorts） | ADR-0003, 0012 | AC-TEN-008, AC-WS-003 | MS-01 |
| FR-TEN-009 | UC-025 | tenancy | Role, INV-TEN-016 | ADR-0017 | AC-TEN-009, FS-033 | MS-03 |
| FR-TEN-010 | 全部 | tenancy | INV-TEN-003 | ADR-0003 | AC-TEN-010 | MS-01 |
| FR-TEN-011 | UC-019 | tenancy, workspace | SM-Team | — | AC-TEN-011 | MS-02 |
| FR-TEN-012 | UC-004 | tenancy, observability | — | — | AC-TEN-012 | MS-01 |
| FR-TEN-013 | UC-021 | tenancy | Team(parent/path/depth), INV-TEN-009/010, SM-Team | ADR-0010 | AC-TEN-013 | MS-01(schema)/MS-02 |
| FR-TEN-014 | UC-021, 025 | tenancy | INV-TEN-013 | ADR-0009(补充), ADR-0010, ADR-0017 | AC-TEN-014, AC-TEN-021 | MS-02 |
| FR-TEN-015 | UC-022 | tenancy, workspace | INV-TEN-011 | ADR-0010 | AC-TEN-015, FS-026 | MS-02 |
| FR-TEN-016 | — | tenancy | INV-TEN-009 | ADR-0010 | AC-TEN-016, FS-026 | MS-03 |
| FR-TEN-017 | UC-021 | tenancy, observability | OWN-11 | ADR-0010 | AC-TEN-017 | MS-02 |
| FR-TEN-018 | UC-019, 021 | tenancy, workspace | INV-TEN-012, SM-Team | ADR-0010 | AC-TEN-018, FS-027 | MS-02 |
| FR-TEN-019 | UC-021 | tenancy, workspace(scheduler) | OWN-12 | ADR-0010 | AC-TEN-019 | MS-02 |
| FR-TEN-020 | UC-015, 024 | tenancy, 全部子系统（RPC 注解） | Role（平台）, 权限目录 | ADR-0017 | AC-TEN-004, AC-TEN-020 | MS-01（目录与 platform-admin/auditor）/MS-03（职能角色） |
| FR-TEN-021 | UC-024, 025 | tenancy, identity | RoleBinding, INV-TEN-015/016/017 | ADR-0017 | AC-TEN-003, AC-TEN-021, AC-INV-TEN-004 | MS-01（基础/平台角色的授予上界）/MS-03 |
| FR-TEN-022 | UC-024, 025 | tenancy | Role（内置职能角色） | ADR-0017 | AC-TEN-022 | MS-03 |
| FR-WS-001 | UC-005, 008 | workspace, scm, tenancy | Workspace, SM-Workspace T1 | ADR-0006, 0008 | AC-WS-001 | MS-01 |
| FR-WS-002 | UC-006 | workspace, runtime | T8/T10/T11 | ADR-0006 | AC-WS-002 | MS-01 |
| FR-WS-003 | UC-007 | workspace | T8, FR-WS-017 | ADR-0006 | AC-WS-003 | MS-01 |
| FR-WS-004 | UC-016 | workspace, storage | T19–T22 | — | AC-WS-004 | MS-01 |
| FR-WS-005 | UC-008 | workspace, storage, runtime | Snapshot, SM-Snapshot | — | AC-WS-005 | MS-02 |
| FR-WS-006 | UC-020 | workspace, storage | T12–T17, INV-WS-006/007 | — | AC-WS-006, FS-010 | MS-02 |
| FR-WS-007 | UC-005 | workspace, tenancy | WorkspaceClass, INV-WS-011 | — | AC-WS-007 | MS-01 |
| FR-WS-008 | UC-005 | workspace | EnvVar | — | AC-WS-008 | MS-01 |
| FR-WS-009 | UC-009 | workspace, gateway | PortExposure（private/team）, INV-WS-013 | ADR-0005, 0012 | AC-WS-009, AC-NET-004 | MS-01（private）/MS-02（team） |
| FR-WS-010 | UC-005 | workspace | — | ADR-0004, 0008 | AC-WS-010 | MS-01 |
| FR-WS-011 | UC-005 | workspace, runtime(supervisor) | WorkspaceConfig | — | AC-WS-011 | MS-01 |
| FR-WS-012 | UC-006 | workspace | INV-WS-002/012 | ADR-0006 | AC-WS-012 | MS-01 |
| FR-WS-013 | — | workspace | — | — | **缺 AC（P2）** | MS-03 |
| FR-WS-014 | UC-020 | workspace | INV-WS-009 | — | AC-WS-014 | MS-02 |
| FR-WS-015 | UC-005 | workspace, plugin-framework | IDE | ADR-0007 | AC-WS-015 | MS-01 |
| FR-WS-016 | — | workspace | T8 | — | AC-WS-016 | MS-02 |
| FR-WS-017 | UC-007 | workspace, runtime | Condition Unreachable | ADR-0001 | AC-WS-017, FS-005 | MS-01 |
| FR-WS-018 | UC-005 | workspace | FAILED, T3/T5/T7 | — | AC-WS-018, FS-003 | MS-01 |
| FR-WS-019 | 全部 | workspace, observability | 领域事件 | ADR-0004 | AC-WS-019 | MS-01 |
| FR-WS-020 | UC-005 | workspace, runtime | workspace_events | — | AC-WS-020 | MS-01 |
| FR-WS-021 | UC-014 | workspace, runtime | SM-Workspace T8/T11 守卫（所绑定 Shard 的 Agent 连通性）, INV-WS-001, SMR-02/08 | ADR-0006, 0018 | AC-WS-021, AC-RT-017, FS-001, FS-034 | MS-01（拒绝）/MS-02（排队） |
| FR-WS-022 | UC-005 | workspace, gateway, CLI | Workspace.id / name | ADR-0008 | AC-WS-022 | MS-01 |
| FR-WS-023 | UC-026 | workspace, storage, runtime | SM-Workspace T12（系统触发）, SM-Shard DRAINING | ADR-0018 | AC-RT-018 | MS-03 |
| FR-RT-001 | UC-017 | runtime | RuntimeProvider | ADR-0001 | AC-RT-001 | MS-01 |
| FR-RT-002 | UC-005 | runtime | — | ADR-0001 | AC-RT-002 | MS-01 |
| FR-RT-003 | UC-003 | runtime | Cluster（管理生命周期 + 派生健康）, SM-Cluster, Shard(default, providerScope) | ADR-0001, 0011, 0018 | AC-RT-003 | MS-01 |
| FR-RT-004 | UC-005, 006 | workspace(scheduler), runtime | INV-RT-003/004, INV-WS-005, ShardCapacity | ADR-0003, 0018 | AC-RT-004 | MS-01/02 |
| FR-RT-005 | UC-005 | runtime | INV-RT-005/011 | ADR-0003, 0018 | AC-RT-005, AC-RT-016 | MS-01 |
| FR-RT-006 | UC-005 | runtime | INV-RT-007/008 | ADR-0001, 0016 | AC-RT-006, AC-RT-013 | MS-01 |
| FR-RT-007 | UC-005 | runtime | RegistryCredential | — | AC-RT-007 | MS-01 |
| FR-RT-008 | UC-014 | runtime, workspace, storage | INV-RT-001/002/010 | ADR-0006, 0018 | AC-RT-008, AC-RT-015, FS-006, FS-012, FS-041（卷见 FR-STO-008） | MS-01 |
| FR-RT-009 | UC-014 | runtime | SM-Cluster | — | AC-RT-009 | MS-02 |
| FR-RT-010 | — | runtime | WorkspaceClass.extendedResources | — | **缺 AC（P2）** | MS-03 |
| FR-RT-011 | — | runtime | Capabilities（scopedManagement=false） | ADR-0001, 0018 | AC-RT-011 | MS-02 |
| FR-RT-012 | UC-003, 014 | runtime | Shard.agentConnectivity, SMR-02 | ADR-0001, 0018 | AC-RT-012, FS-001 | MS-01 |
| FR-RT-013 | UC-003, 014, 018 | runtime, identity, workspace | Shard（Agent 字段）, ServiceIdentity(AGENT→shardId), INV-RT-009, INV-IAM-006 | ADR-0018 | AC-RT-014, AC-RT-019, AC-INV-RT-002, FS-002, FS-035~039 | MS-01（P0）/MS-02（备用）/MS-03（多 Shard） |
| FR-RT-014 | UC-003, 017 | runtime, storage | Shard.providerScope, OWN-13, INV-RT-010/011 | ADR-0018 | AC-RT-003, AC-RT-015, AC-RT-016, FS-040, FS-041, FS-043 | MS-01 |
| FR-RT-015 | UC-026 | runtime, workspace | SM-Shard（DRAINING、强制退役）, SMR-09, T24 | ADR-0018 | AC-RT-018, FS-044 | MS-03 |
| FR-NET-001 | UC-005 | gateway | Shard.workspaceDomain | ADR-0005, 0011 | AC-NET-001 | MS-01 |
| FR-NET-002 | — | gateway | Shard.pathHost | ADR-0005, 0011 | AC-NET-002 | MS-02 |
| FR-NET-003 | UC-005, 009 | gateway, identity, tenancy | INV-WS-010, INV-WS-013 | ADR-0005, 0009, 0012 | AC-NET-003 | MS-01 |
| FR-NET-004 | UC-009 | gateway, workspace | C-016, INV-WS-013 | ADR-0012 | AC-NET-004 | MS-01 |
| FR-NET-005 | UC-010 | gateway, runtime(supervisor) | Shard.sshHost | ADR-0005, 0011 | AC-NET-005 | MS-01 |
| FR-NET-006 | UC-010 | gateway, CLI | — | ADR-0005 | AC-NET-006 | MS-02 |
| FR-NET-007 | UC-001 | gateway | — | ADR-0005 | AC-NET-007 | MS-01 |
| FR-NET-008 | UC-003 | gateway, runtime | Shard.gatewayMode, INV-IAM-006（隧道按 Shard） | ADR-0001, 0005, 0011, 0018 | AC-NET-008, AC-NET-011, FS-025 | MS-01/02 |
| FR-NET-009 | — | gateway | — | — | AC-NET-009 | MS-02 |
| FR-NET-010 | UC-014 | gateway | — | ADR-0005 | AC-NET-010, FS-013 | MS-01 |
| FR-NET-011 | UC-003, 005 | runtime（Shard 所有者）, gateway, workspace(scheduler), identity | Shard, SM-Shard, OWN-13, INV-WS-014, INV-IAM-006 | ADR-0011, 0018 | AC-NET-011, FS-028 | MS-01（default）/MS-03（多 Shard，OQ-045） |
| FR-NET-012 | UC-005 | gateway, observability | — | — | AC-NET-012 | MS-01 |
| FR-STO-001 | UC-005 | storage, runtime | Volume, INV-STO-001 | ADR-0001 | AC-STO-001 | MS-01 |
| FR-STO-002 | UC-008 | storage, runtime | Snapshot | — | AC-STO-002 | MS-02 |
| FR-STO-003 | UC-020 | storage, workspace | INV-WS-007 | — | AC-STO-003 | MS-02 |
| FR-STO-004 | UC-017 | storage, plugin-framework | SnapshotStore | ADR-0007 | AC-STO-004 | MS-02 |
| FR-STO-005 | UC-016 | storage | INV-STO-003 | — | AC-STO-005 | MS-02 |
| FR-STO-006 | UC-011 | storage, observability | UsageRecord | — | AC-STO-006 | MS-02 |
| FR-STO-007 | — | storage | — | — | AC-STO-007（含归档原子性） | MS-02 |
| FR-STO-008 | UC-016, 014 | storage, runtime | OrphanVolume（+shardId）, SM-OrphanVolume, INV-STO-005, INV-RT-010 | ADR-0006, 0018（按 Shard 租约） | AC-STO-008, AC-RT-008, FS-012 | MS-01/MS-02（删除前保存） |
| FR-SCM-001 | UC-005 | scm | SCMConnection | ADR-0007 | AC-SCM-001 | MS-01 |
| FR-SCM-002 | UC-005 | scm, runtime(supervisor) | SCMAuthorization | — | AC-SCM-002, FS-017 | MS-01 |
| FR-SCM-003 | UC-005 | scm | Project | — | AC-SCM-003 | MS-01 |
| FR-SCM-004 | UC-005 | scm | StartContext | — | AC-SCM-004 | MS-01 |
| FR-SCM-005 | — | scm | — | — | AC-SCM-005 | MS-02 |
| FR-SCM-006 | — | scm | DeployKey | — | AC-SCM-006 | MS-02 |
| FR-OBS-001 | UC-012 | observability | AuditEvent, INV-OBS-001/002 | ADR-0004, 0014 | AC-OBS-001, FS-018 | MS-01 |
| FR-OBS-002 | UC-014 | 全部 | — | — | AC-OBS-002 | MS-01 |
| FR-OBS-003 | — | 全部 | — | — | AC-OBS-003, AC-NET-012（共享字段与脱敏） | MS-01 |
| FR-OBS-004 | — | 全部 | — | ADR-0001 | AC-OBS-004 | MS-02 |
| FR-OBS-005 | UC-011 | observability | UsageRecord, INV-OBS-004 | — | AC-OBS-005 | MS-02 |
| FR-OBS-006 | UC-012 | observability | — | ADR-0009 | AC-OBS-006 | MS-02 |
| FR-OBS-007 | UC-001, 018 | 全部 | — | — | AC-OBS-007 | MS-01 |
| FR-OBS-008 | UC-007 | observability, workspace | — | ADR-0007 | AC-OBS-008 | MS-01/02 |
| FR-OBS-009 | UC-005, 012 | observability, gateway | INV-OBS-005 | ADR-0014 | AC-OBS-009, FS-013, FS-030 | MS-01 |
| FR-PLG-001 | UC-017 | plugin-framework | ExtensionPoint | ADR-0007 | AC-PLG-001 | MS-01 |
| FR-PLG-002 | UC-017 | plugin-framework, 各进程组装层 | INV-PLG-001/002 | ADR-0007, 0015 | AC-PLG-002, AC-PLG-007 | MS-01 |
| FR-PLG-003 | UC-013, 017 | plugin-framework | SM-Plugin | ADR-0007 | AC-PLG-003 | MS-02 |
| FR-PLG-004 | UC-001 | plugin-framework | — | ADR-0007 | AC-PLG-004 | MS-01 |
| FR-PLG-005 | UC-013 | plugin-framework | INV-PLG-002/003 | ADR-0007 | AC-PLG-005, FS-019 | MS-02 |
| FR-PLG-006 | UC-017 | plugin-framework | — | ADR-0007 | AC-PLG-006 | MS-02 |
| FR-ADM-001 | UC-001 | 全部 | — | — | AC-ADM-001 | MS-01 |
| FR-ADM-002 | UC-001 | workspace | WorkspaceClass | — | AC-ADM-002 | MS-01 |
| FR-ADM-003 | UC-004, 011 | tenancy | platform_policies | — | AC-ADM-003 | MS-01 |
| FR-ADM-004 | 全部 | console | — | ADR-0008 | AC-ADM-004 | MS-01/02 |
| FR-ADM-005 | UC-010 | CLI | — | ADR-0008 | AC-ADM-005 | MS-01 |
| FR-ADM-006 | UC-015, 024 | identity, tenancy | SM-User, User, INV-TEN-017 | ADR-0017 | AC-ADM-006, AC-TEN-021/022 | MS-01（platform-admin 执行）/MS-03（委派） |
| FR-ADM-007 | UC-018 | 全部 | — | ADR-0004, 0019 | AC-ADM-007 | MS-02 |

## 3. 非功能需求 → 架构 → 验收/失败场景

| NFR | ADR / 机制 | AC / FS |
|---|---|---|
| NFR-SCA-001 | ADR-0004（无状态）, ADR-0006（分片）, ADR-0011（每 Shard Gateway）, ADR-0014（Gateway 本地审计文件） | AC-NFR-SCA-001 |
| NFR-SCA-002 | ADR-0006 | AC-NFR-SCA-002 |
| NFR-SCA-003/004 | ADR-0005, 0008 | AC-NFR-PERF-003/004 |
| NFR-SCA-005 | ADR-0003（team_id 前导索引） | RV |
| NFR-SCA-006 | ADR-0018 §6、A-013 | AC-NFR-SCA-006 |
| NFR-AVL-001 | 部署文档 | 监控 |
| NFR-AVL-002 | ADR-0005（缓存）, ADR-0014（降级期审计） | AC-NET-010, AC-OBS-009, FS-013 |
| NFR-AVL-003 | ADR-0001, 0018 | AC-RT-012, AC-RT-017, FS-001, FS-034 |
| NFR-AVL-004 | ADR-0004, 0006 | AC-NFR-AVL-004 |
| NFR-AVL-005 | ADR-0006（幂等） | AC-NFR-AVL-005, FS-008 |
| NFR-AVL-006 | INV-WS-007 | AC-STO-007, FS-010 |
| NFR-AVL-007 | INV-WS-008 | AC-NFR-AVL-007, FS-004 |
| NFR-AVL-008 | ADR-0018 §4/§5, INV-RT-009 | AC-RT-014, AC-NFR-AVL-008, FS-002, FS-035, FS-038, FS-039 |
| NFR-SEC-001 | 架构 §3 信任边界；FR-NET-007（TLS 终止位置） | ST |
| NFR-SEC-002 | 信封加密, KeyProvider | AC-NFR-SEC-002 |
| NFR-SEC-003 | ADR-0009, ADR-0017 | AC-TEN-003, AC-TEN-020, AC-TEN-021, AC-NET-003 |
| NFR-SEC-004 | ADR-0003, runtime §5.2 | AC-NFR-SEC-004, AC-RT-005 |
| NFR-SEC-005 | identity spec, ADR-0011/0018（按 Shard 的 Gateway 与 Agent 凭据） | AC-IAM-012, AC-NET-011, AC-RT-019 |
| NFR-SEC-006 | 发布流程 | RV（MS-03） |
| NFR-SEC-007 | identity/gateway 限流 | AC-NFR-SEC-007 |
| NFR-SEC-008 | observability 脱敏 | AC-OBS-003 |
| NFR-SEC-009 | ADR-0005（cookie 作用域） | AC-NFR-SEC-009, AC-NET-003 |
| NFR-SEC-010 | runtime spec §5.2/§5.3、data-flow §2、storage spec §5.1、workspace spec §4（幂等缓存）、ADR-0016（实例身份证明） | AC-NFR-SEC-010, AC-RT-013, AC-SCM-002, AC-WS-008, FS-031 |
| NFR-SEC-011 | ADR-0018 §11, runtime spec §5.2（RBAC，下限待 OQ-044） | AC-NFR-SEC-011, AC-RT-019 |
| NFR-OBS-001~004 | observability, ADR-0014 | AC-OBS-001/002/009, AC-WS-010 |
| NFR-ISO-001 | ADR-0003 | AC-NFR-ISO-001 |
| NFR-ISO-002 | tenancy §5 | AC-TEN-006, FS-007 |
| NFR-ISO-003 | ADR-0003, ADR-0018 §10（Shard namespace 弱隔离） | AC-NFR-ISO-003, AC-RT-016, AC-RT-004（部分）, FS-043 |
| NFR-ISO-004 | gateway 限流, class limits | AC-NET-009 |
| NFR-PERF-001~006 | — | AC-NFR-PERF-*, AC-STO-002 |
| NFR-OPS-001~007 | ADR-0019（二进制、镜像、chart 命名与运维子命令归属） | AC-NFR-OPS-001/006, AC-ADM-001/007, **NFR-OPS-004 备份恢复缺 AC（MT, MS-02）** |
| NFR-PORT-001~005 | ADR-0001, 0007 | AC-NFR-PORT-001/002, AC-RT-002（OpenShift 为 P3，OQ-023，无 AC） |

## 4. 不变量 → 执行位置 → 验收

| INV 组 | 执行位置（子系统） | AC |
|---|---|---|
| INV-TEN-* | tenancy（DB 约束 + Reserve 事务 + 树操作事务 + 映射同步 + 授权判定 + 授予上界 + 平台管理员守卫） | AC-INV-TEN-001, AC-INV-TEN-002, AC-INV-TEN-003, AC-INV-TEN-004, AC-TEN-004/006/010/013/015/018/021, AC-IAM-009, AC-IAM-015 |
| INV-IAM-* | identity；INV-IAM-006 的 Gateway 部分由 gateway 子系统的 GatewayService 与 TunnelService 鉴权执行，Agent 部分由 runtime 的 Agent Endpoint 执行（0.3.4） | AC-INV-IAM-001, AC-IAM-012, AC-NET-011, AC-RT-019 |
| INV-WS-* | workspace（Reconciler 守卫 + DB 部分唯一索引 + Shard 绑定双向守卫 + 按 Shard 的累计失联顺延）、gateway（INV-WS-013 无匿名旁路） | AC-INV-WS-001, AC-WS-012, AC-WS-021, AC-NET-004, AC-NET-011, AC-RT-017 |
| INV-RT-* | runtime（Resync）+ workspace Scheduler；INV-RT-007/008 由 Agent、Provider 与一致性测试执行；INV-RT-009 由本地选主 + `shard_leases` epoch 执行；INV-RT-010/011 由 Provider 前置条件、控制面全局 ID 查找与一致性测试执行（0.3.4） | AC-INV-RT-001, AC-INV-RT-002, AC-RT-005/008/013~016/019, AC-NFR-SEC-010 |
| INV-STO-* | storage（含孤儿卷 GC） | AC-INV-STO-001, AC-STO-005, AC-STO-008 |
| INV-OBS-* | observability（中间件、本地审计文件库）、gateway（INV-OBS-005） | AC-INV-OBS-001, AC-OBS-009 |
| INV-PLG-* | plugin-framework（`Point` + 生成装饰器）+ CI | AC-INV-PLG-001, AC-PLG-007 |

## 5. 用例 → 失败场景覆盖

| UC | 相关 FS |
|---|---|
| UC-003 | FS-002, FS-040, FS-045 |
| UC-005 | FS-003, 004, 007, 008, 017, 028, 030, 031 |
| UC-006 | FS-009 |
| UC-007 | FS-005 |
| UC-008 | FS-015, 016 |
| UC-011 | FS-007, 023 |
| UC-013 | FS-019, 020 |
| UC-014 | FS-001, 011, 012, 022, 024, 025, 034~038, 041, 042 |
| UC-015 | FS-014 |
| UC-016 | FS-012 |
| UC-018 | FS-008, 021, 039, 045 |
| UC-020 | FS-010 |
| UC-021 | FS-027 |
| UC-022 | FS-026 |
| UC-023 | FS-029 |
| UC-024 | FS-032 |
| UC-025 | FS-033 |
| UC-026 | FS-044 |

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

## 6. 一致性检查结果（本轮，0.3.5）

| 检查 | 结果 |
|---|---|
| 每条 P0 FR 有 ≥ 1 UC | 通过（0.3.4 新增 P0：FR-RT-013 → UC-003/014/018，FR-RT-014 → UC-003/017；新增 P0：FR-WS-021/022、FR-NET-004/011、FR-STO-008、FR-OBS-009 均有 UC；FR-OBS-003、FR-ADM-001 等横切需求以"全部"标注） |
| 每条 P0 FR 有 ≥ 1 AC | 通过（新增 AC-WS-021/022、AC-NET-011、AC-STO-008、AC-OBS-009；AC-NET-004 改写为 MS-01；0.3.1 新增 FR-NET-012 → AC-NET-012；0.3.3 新增 P0 FR-TEN-020 → AC-TEN-020；0.3.4 新增 P0 FR-RT-013 → AC-RT-014/019，FR-RT-014 → AC-RT-003/015/016） |
| 每条 P1/P2 FR 有 AC | **3 条 P2 缺 AC**：FR-IAM-010, FR-WS-013, FR-RT-010（0.3.3：FR-TEN-009 → AC-TEN-009；新增 P2 FR-TEN-021/022 → AC-TEN-021/022）；新增 P1 FR-IAM-014 有 AC-IAM-014；0.3.4 新增 P2 FR-RT-015、FR-WS-023 → AC-RT-018 |
| 每条 NFR 有 AC/FS 或 RV | 0.3.1 新增 NFR-SEC-010 → AC-NFR-SEC-010；0.3.4 新增 NFR-SCA-006 → AC-NFR-SCA-006，NFR-AVL-008 → AC-NFR-AVL-008/AC-RT-014，NFR-SEC-011 → AC-NFR-SEC-011；NFR-ISO-003 由 AC-NFR-ISO-003 补齐；**1 处缺口**（未变）：NFR-OPS-004（备份恢复 MT；0.3.0 起该演练须包含"恢复后先暂停孤儿卷 GC"） |
| 每个 ADR 被 ≥ 1 FR/NFR 引用 | 通过（ADR-0011 ← FR-NET-011；ADR-0012 ← FR-NET-004；ADR-0013 ← FR-IAM-014；ADR-0014 ← FR-OBS-009；ADR-0015 ← FR-PLG-002；ADR-0016 ← NFR-SEC-010；ADR-0017 ← FR-TEN-004/005/009/020~022、FR-IAM-009、FR-ADM-006；ADR-0018 ← FR-RT-013~015、NFR-SCA-006、NFR-AVL-008、NFR-SEC-011；ADR-0019 ← FR-ADM-007、NFR-OPS-002） |
| 二进制与子命令命名（0.3.5，ADR-0019） | 通过：对 ADR-0019 §背景列出的旧写法（不存在的控制面二进制名、挂在 CLI 上的平台侧子命令、独立快照辅助镜像与配置、容器内改名路径、旧插件示例名）做全文检索，除 `reviews/` 与 ADR-0019 §背景/§备选方案的历史引用外无命中 |
| 每个子系统被 ≥ 1 FR 覆盖且无所有权重叠 | 通过；新增所有权声明：Shard 归 runtime（gateway 只消费）；孤儿卷的发现归 runtime、分类与删除归 storage；IdP 映射成员身份的规则归 tenancy、同步执行归 identity；本地审计文件库归 observability、Gateway 访问审计的单位归 gateway；0.3.3：角色目录、角色绑定与授予上界归 tenancy（平台角色唯一写入口为 `RoleBindingService`），用户管理 RPC 归 identity 但目标规则与最后一个平台管理员守卫的判定在 tenancy `GrantGuard`；映射规则归 tenancy、映射配置与同步执行归 identity |
| 每条 INV 有执行层与 AC | 通过（INV-TEN-014 → AC-INV-TEN-003；INV-WS-013/014 → AC-NET-004/011；INV-STO-005 → AC-STO-008；INV-OBS-005 → AC-OBS-009；0.3.1：INV-RT-007 → AC-NFR-SEC-010；INV-PLG-002 → AC-PLG-007；0.3.2：INV-RT-008 → AC-RT-013；0.3.3：INV-TEN-013 → AC-TEN-014/021、AC-INV-TEN-004；INV-TEN-015/016 → AC-TEN-021、AC-INV-TEN-004；INV-TEN-017 → AC-TEN-004、AC-ADM-006） |
| 状态机转换 ↔ FR | 通过（T1–T24：T23 ↔ FR-RT-004，T24 ↔ FR-RT-015；SM-Shard DRAINING/强制退役 ↔ FR-RT-015/FR-WS-023；SM-Shard ↔ FR-NET-011；SM-OrphanVolume ↔ FR-STO-008；SM-User 新增 IdP 停用触发 ↔ FR-IAM-014） |
| 矛盾检查 | 0.2.0 中 FS-001 与 UC-014 的 `stop` 语义矛盾已由 OQ-020 裁决与 FR-WS-021 解决；0.3.0 新增矛盾及解决见 domain-model §7；0.3.3：`max(roles)` 与自定义/附加角色、基于 rank 的"admin 不可授予 owner"与无序角色的矛盾由 ADR-0017 解决（domain-model §7）；0.3.4：ADR-0003 已否决的 R1（同 namespace）与 OQ-043 弱隔离的矛盾、FR-RT-005 与 NFR-ISO-003 中 `shared` 的二义已解决（domain-model §7、NFR-ISO-003）；未决语义集中在 OQ-028~031、OQ-040、OQ-045~052（OQ-033~035、OQ-044 为 deferred） |

## 7. 待补齐清单

| 项 | 负责层 | 目标里程碑 |
|---|---|---|
| AC for FR-IAM-010 / FR-WS-013 / FR-RT-010 | 05 | MS-03 规划时 |
| ~~AC for NFR-ISO-003 dedicated-cluster~~ | 05 | 0.3.4 已补 AC-NFR-ISO-003 |
| AC for NFR-OPS-004 备份/恢复演练 | 05 | MS-02 |
| ~~OQ-003（Organization）决策后对 02/03 的影响分析~~ | 02/03 | 已于 0.2.0 完成 |
| OQ-028~031 裁决后的影响分析（Shard 语义、IdP 停用处置、预创建/映射角色、审计卷类型） | 01/02/03/04 | 用户裁决后 |
| OQ-040 裁决后对 identity（`UpdateUser` 的 `primaryEmail` 约束）的影响分析 | 01/02/04 | 用户裁决后 |
| OQ-044（deferred）随 Supervisor 身份设计复核后的 Agent 权限下限与 ADR-0016 修订 | 01/03/04 | 用户发起复核时 |
| OQ-045~052 裁决后的影响分析（多 Shard 里程碑、Agent 与工作空间是否分 namespace、Gateway 耦合条款、新术语、ResourceQuota、C-015 措辞、新角色、Shard 级 boundTeamIds） | 00/01/04/06 | 用户裁决后 |
| T-RT-15（多 Shard 启用）的 04-subsystems/runtime 设计补充 | 04 | MS-03 规划时 |
| 开启多 Shard 前 FS-034~045 的故障注入用例落地（对应评审建议 REL-T01~T17） | 05/QA | MS-03 |
