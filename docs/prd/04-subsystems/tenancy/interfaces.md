# 子系统接口：租户、团队、RBAC 与配额（tenancy）

| 项目 | 值 |
|---|---|
| 标题 | tenancy 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.9 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0010](../../03-architecture/adr/ADR-0010-team-hierarchy.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md) |

> 0.3.9 变更：删除 0.3.8 残留的 `IsolationCommitments` 方法片段；新增 `PlatformRoleBindingReader`（实现 iam 的 `PlatformRoleReader`，ARCH-067）；补齐 `Permission`、`PermissionSet`、`ClassStatus`、`ReservationKind`、`EffectiveSettings`（ARCH-066）；`UpdateSettings` 的 class 校验只针对改动字段（PR-044）。
> 0.3.8 变更：`TeamSettings.isolation_level` 与 `IsolationLevel` 枚举、`IsolationCommitments`、错误码 `SETTING_ISOLATION_CLUSTER_MISMATCH`/`ISOLATION_COMMITMENT_VIOLATION` 删除，新增 `SETTING_CLUSTER_NOT_AVAILABLE`（用户裁决删除 `dedicated-cluster`）；`ClusterBindingReader` 只用于 `boundClusterIds` 的写入校验；`QuotaReserver.Reserve` 改收 `ClassResources`（ARCH-058）；`GrantPlatformRole` 在同一事务中调用 iam 的 `IdentityLinkGuard`（ARCH-057）。
> 0.3.7 变更：回调签名中的映射类型与 `AccessScope` 只在 iam 定义，tenancy 删除同名类型，`WorkspaceAccessDecider` 以 error 表示拒绝（ARCH-043）；补齐回调接口 `ClassCatalogReader`、`ClusterBindingReader` 的定义，新增 `IsolationCommitments`（ARCH-043、REL-043）；`Quota` 删除 `allowed_workspace_class_ids`，`IsolationLevel` 删除 `DEDICATED_NODES`（PR-032）；撤销条目只由 identity 消费 `tenancy.authz.changed` 写入，事件表删除 gateway 的写入（ARCH-048）；错误码删除 `SETTING_ISOLATION_CLASS_MISMATCH`、新增 `ISOLATION_COMMITMENT_VIOLATION`。
> 0.3.6 变更：`TenantScope` 移到 `internal/core/db`；`GrantGuard`、`MappingSyncer` 改为实现 iam 定义的回调接口，新增 `CheckMappingGrant`；新增回调接口 `WorkspaceUsageCounter`、`WorkspaceAccessScope` 判定、事件 `tenancy.authz.changed`、错误码 `SETTING_ISOLATION_*`；RPC 注解：`ListRoles`/`GetRole`/`GetPermissionMatrix` 为 `catalog.read`，`AcceptInvitation` 为 `self.manage`（ADR-0020，ADR-0017 补充 0.3.6）。
> 0.3.3 变更（ADR-0017）：新增 RoleBindingService（附加角色与平台角色绑定，平台角色唯一写入口）与 RoleService 的自定义角色 CRUD；PlatformAdminService 只保留平台策略；`EffectiveRole` 增加授予来源；内部 `RoleSnapshot` 改为 `AccessSnapshot`，新增 `GrantGuard`；`MappingSyncer` 改为由调用方传入映射配置；新增事件与错误码；所有原注释为 platform-admin 的 RPC 改为具体权限。

## 1. 公共 API `idekube.tenancy.v1`

```protobuf
package idekube.tenancy.v1;

service TeamService {
  // 0.3.9：每个 RPC 恰好一个权限（ARCH-068 同一规则），原 CreateTeam / ListTeams / GetEffectiveRole 按权限拆分
  rpc CreateRootTeam(CreateTeamRequest) returns (Team);             // perm: self.manage (IMPLICIT) ; 业务守卫：平台策略 allowUserTeamCreation 为 true，否则 FAILED_PRECONDITION/TEAM_CREATION_DISABLED
  rpc AdminCreateRootTeam(CreateTeamRequest) returns (Team);        // perm: team.create.root ; 不受 allowUserTeamCreation 限制
  rpc CreateChildTeam(CreateChildTeamRequest) returns (Team);       // perm: team.create_child（父 Team）
  rpc GetTeam(GetTeamRequest) returns (Team);                       // perm: team.read
  rpc ListTeams(ListTeamsRequest) returns (ListTeamsResponse);      // perm: self.manage (IMPLICIT) ; 调用者（直接+继承）所属的 Team ; filter: parent_team_id, roots_only
  rpc ListAllTeams(ListTeamsRequest) returns (ListTeamsResponse);   // perm: team.read.all（0.3.9 自 ListTeams(all=true) 拆出）
  rpc GetTeamTree(GetTeamTreeRequest) returns (TeamTree);           // perm: team.read.subtree ; 以 team_id 为根的子树 (max_depth 可限)
  rpc ListAncestors(ListAncestorsRequest) returns (ListAncestorsResponse); // perm: team.read ; 面包屑
  rpc UpdateTeam(UpdateTeamRequest) returns (Team);                 // perm: team.update
  rpc ArchiveTeam(ArchiveTeamRequest) returns (ArchiveTeamResponse);// perm: team.archive ; 级联, 返回受影响 team_ids
  rpc UnarchiveTeam(UnarchiveTeamRequest) returns (Team);           // perm: team.archive ; 守卫 parent ACTIVE
  rpc DeleteTeam(DeleteTeamRequest) returns (google.protobuf.Empty);// perm: team.delete; 需 ARCHIVED 且无未删除子 Team
  rpc TransferOwnership(TransferOwnershipRequest) returns (Team);   // perm: team.transfer
  rpc MoveTeam(MoveTeamRequest) returns (Team);                     // P2 ; perm: team.move(self) AND team.create_child(new parent)
}

service MembershipService {
  rpc ListMembers(ListMembersRequest) returns (ListMembersResponse);              // perm: member.list ; include_inherited
  rpc AddMember(AddMemberRequest) returns (Membership);                            // perm: member.invite; 已存在用户直接加入; 基础角色受授予上界约束 (GRANT_EXCEEDS_GRANTOR)
  rpc InviteMember(InviteMemberRequest) returns (Invitation);                      // perm: member.invite; 按 email; 基础角色受授予上界约束
  rpc AcceptInvitation(AcceptInvitationRequest) returns (Membership);             // perm: self.manage (IMPLICIT); token
  rpc RevokeInvitation(RevokeInvitationRequest) returns (google.protobuf.Empty);   // perm: member.invite
  rpc UpdateMemberRole(UpdateMemberRoleRequest) returns (Membership);              // perm: member.role.update; 只改基础角色; 授予上界: 旧/新基础角色 ⊆ 调用者有效权限 (GRANT_EXCEEDS_GRANTOR; 因此 admin 不可涉及 owner); 不可低于该用户的继承基础角色 (ROLE_ESCALATION_DENIED); IDP_MAPPING 行 → MEMBERSHIP_MANAGED_BY_IDP
  rpc RemoveMember(RemoveMemberRequest) returns (google.protobuf.Empty);           // perm: member.remove; 仅直接成员; 授予上界: 被移除者的基础角色与附加角色 ⊆ 调用者有效权限 (GRANT_EXCEEDS_GRANTOR); 附加角色绑定级联删除; IDP_MAPPING 行 → MEMBERSHIP_MANAGED_BY_IDP; body: workspacePolicy override?
  rpc LeaveTeam(LeaveTeamRequest) returns (google.protobuf.Empty);                 // perm: self.manage (IMPLICIT) ; LAST_OWNER 保护
  rpc GetMyEffectiveRole(GetMyEffectiveRoleRequest) returns (EffectiveRole);       // perm: self.manage (IMPLICIT) ; 调用者在某 Team 的有效基础角色、全部授予来源与有效权限 (FR-TEN-021)
  rpc GetEffectiveRole(GetEffectiveRoleRequest) returns (EffectiveRole);           // perm: member.list ; 指定用户（0.3.9 与 GetMyEffectiveRole 拆分）
}

service QuotaService {
  rpc GetQuota(GetQuotaRequest) returns (QuotaView);          // perm: quota.read; effective + override + parent_effective + usage(self) + subtree_usage
  rpc UpdateQuota(UpdateQuotaRequest) returns (QuotaView);    // perm: quota.update (owner, ≤ parent effective / 根 ≤ ceiling); platform-admin 为 owner 等价 (ADR-0017 Q1)
}

service TeamSettingsService {
  rpc GetSettings(GetSettingsRequest) returns (TeamSettingsView);   // perm: team.read ; effective + override + inherited_from(每字段)
  rpc UpdateSettings(UpdateSettingsRequest) returns (TeamSettingsView);  // perm: team.update ; 校验 ≤ 父有效 / ⊆ 父；boundClusterIds 所列 Cluster 可用（SETTING_CLUSTER_NOT_AVAILABLE，0.3.8：只是调度范围）；class 校验只针对 update_mask 中的字段与新增引用（0.3.9，PR-044）
}

service RoleService {
  rpc ListRoles(ListRolesRequest) returns (ListRolesResponse);       // perm: catalog.read (IMPLICIT); 内置 + 自定义(P2); filter: scope
  rpc GetRole(GetRoleRequest) returns (Role);                        // perm: catalog.read (IMPLICIT)
  rpc CreateRole(CreateRoleRequest) returns (Role);                  // P2; perm: role.manage; 授予上界 (§spec 5.5); PERMISSION_NOT_DELEGABLE; CUSTOM_ROLE_LIMIT_EXCEEDED
  rpc UpdateRole(UpdateRoleRequest) returns (Role);                  // P2; perm: role.manage; 旧/新定义均受授予上界; 内置 → ROLE_BUILTIN_IMMUTABLE; 移除权限 → 撤销持有者的工作空间访问令牌
  rpc DeleteRole(DeleteRoleRequest) returns (google.protobuf.Empty); // P2; perm: role.manage; 有绑定或被 IdP 映射引用 → ROLE_IN_USE
  rpc GetPermissionMatrix(google.protobuf.Empty) returns (PermissionMatrix); // perm: catalog.read (IMPLICIT); 权限目录 (TEAM/PLATFORM/IMPLICIT 类、可委派标记、信任锚标记) + 内置角色矩阵
}

service RoleBindingService {
  // 附加角色 (Team 作用域; P2)
  rpc ListTeamRoleBindings(ListTeamRoleBindingsRequest) returns (ListTeamRoleBindingsResponse); // perm: member.list; filter: user_id, include_inherited
  rpc GrantTeamRole(GrantTeamRoleRequest) returns (RoleBinding);     // perm: member.role.update; 角色须 scope=TEAM 且非基础角色 (ROLE_NOT_ASSIGNABLE); 目标须为直接成员 (MEMBERSHIP_REQUIRED); 授予上界; 幂等
  rpc RevokeTeamRole(RevokeTeamRoleRequest) returns (google.protobuf.Empty); // perm: member.role.update; 授予上界; IDP_MAPPING → ROLE_BINDING_MANAGED_BY_IDP
  // 平台角色 (平台角色的唯一写入口; MS-01 起)
  rpc ListPlatformRoleBindings(ListPlatformRoleBindingsRequest) returns (ListPlatformRoleBindingsResponse); // perm: role.read; filter: user_id, role, source
  rpc GrantPlatformRole(GrantPlatformRoleRequest) returns (RoleBinding);     // perm: role.assign; 角色须 scope=PLATFORM (ROLE_SCOPE_MISMATCH); 授予上界 (只有 platform-admin 能授予 platform-admin); 幂等; 同一事务调用 iam.IdentityLinkGuard.DisableAutoLinked（0.3.8，ARCH-057）
  rpc RevokePlatformRole(RevokePlatformRoleRequest) returns (google.protobuf.Empty); // perm: role.assign; 授予上界; LAST_PLATFORM_ADMIN; IDP_MAPPING → ROLE_BINDING_MANAGED_BY_IDP
}

service PlatformAdminService {
  rpc GetPlatformPolicies(google.protobuf.Empty) returns (PlatformPolicies);            // perm: policy.read
  rpc UpdatePlatformPolicies(UpdatePlatformPoliciesRequest) returns (PlatformPolicies); // perm: policy.update; FR-ADM-003
}

message CreateTeamRequest { string slug = 1; string display_name = 2; string parent_team_id = 3; /* 空 = 根 */ }
message Team {
  string id = 1; string slug = 2; string display_name = 3; TeamKind kind = 4; TeamStatus status = 5;
  string owner_user_id = 6; google.protobuf.Timestamp created_at = 7; google.protobuf.Timestamp archived_at = 8;
  string my_role = 9;                 // 调用者在此 Team 的有效角色
  bool my_role_inherited = 10;        // 有效角色是否来自祖先
  string parent_team_id = 11;         // 空 = 根
  repeated string ancestor_ids = 12;  // root → parent
  int32 depth = 13;
  int32 child_count = 14;
  ArchivedReason archived_reason = 15;
  repeated string my_additional_roles = 16; // 调用者在此 Team 的附加角色 slug（含继承）与平台角色中对所有 Team 生效的角色
}
enum TeamKind { TEAM_KIND_UNSPECIFIED = 0; ORGANIZATIONAL = 1; PERSONAL = 2; }
enum TeamStatus { TEAM_STATUS_UNSPECIFIED = 0; ACTIVE = 1; ARCHIVED = 2; DELETING = 3; DELETED = 4; }
enum ArchivedReason { ARCHIVED_REASON_UNSPECIFIED = 0; USER = 1; PARENT_ARCHIVED = 2; USER_DEACTIVATED = 3; }
message TeamTree { Team team = 1; repeated TeamTree children = 2; }
message ArchiveTeamResponse { Team team = 1; repeated string cascaded_team_ids = 2; }
message MoveTeamRequest { string team_id = 1; string new_parent_team_id = 2; /* 空 = 变为根 (需 allowUserTeamCreation 或 perm team.create.root) */ }

message Membership { string id = 1; string team_id = 2; string user_id = 3; string role = 4; MembershipSource source = 5; google.protobuf.Timestamp joined_at = 6; UserSummary user = 7;
  bool inherited = 8; string inherited_from_team_id = 9; string effective_role = 10;
  string source_provider_id = 11;     // source=IDP_MAPPING 时为产生该行的 IdP；只读行 (INV-TEN-014)
}
enum MembershipSource { MEMBERSHIP_SOURCE_UNSPECIFIED = 0; MANUAL = 1; IDP_MAPPING = 2; }
message ListMembersRequest { string team_id = 1; bool include_inherited = 2; int32 page_size = 3; string page_token = 4; }
message EffectiveRole {
  string role = 1;                    // 有效基础角色
  bool inherited = 2; string via_team_id = 3;
  repeated string permissions = 4;    // 有效权限（并集；own 项以 "<perm>:own" 表示）
  repeated Grant grants = 5;          // 全部授予来源 (FR-TEN-021)
}
message Grant {
  GrantKind kind = 1; string role = 2;  // role slug
  string team_id = 3;                   // kind=BINDING 时为绑定所在 Team; BASE 时为基础角色来源 Team
  bool inherited = 4; MembershipSource source = 5; string binding_id = 6;
}
enum GrantKind { GRANT_KIND_UNSPECIFIED = 0; GRANT_KIND_BASE = 1; GRANT_KIND_BINDING = 2; GRANT_KIND_PLATFORM = 3; }

message Role {
  string id = 1; string slug = 2; RoleScope scope = 3; repeated PermissionItem permissions = 4;
  bool builtin = 5; int32 rank = 6; /* 0 = 非基础角色 */ string description = 7;
  google.protobuf.Timestamp updated_at = 8;
}
message PermissionItem { string permission = 1; bool own = 2; }
enum RoleScope { ROLE_SCOPE_UNSPECIFIED = 0; ROLE_SCOPE_TEAM = 1; ROLE_SCOPE_PLATFORM = 2; }
message RoleBinding {
  string id = 1; string user_id = 2; string role_id = 3; string role_slug = 4;
  string team_id = 5;                   // 空 = 平台角色绑定
  MembershipSource source = 6; string source_provider_id = 7;   // 与 Membership 共用来源枚举
  string granted_by = 8; google.protobuf.Timestamp granted_at = 9;
}

message Quota {
  optional int32 max_workspaces = 1; optional int32 max_running_workspaces = 2;
  optional int32 max_workspaces_per_user = 3; optional int32 max_running_per_user = 4;
  optional double max_cpu_cores = 5; optional double max_memory_gib = 6;
  optional double max_storage_gib = 7; optional double max_snapshot_storage_gib = 8;
  optional int32 max_pinned_workspaces = 9; reserved 10; /* 0.3.7 删除 allowed_workspace_class_ids：只在 TeamSettings 中定义（PR-032） */
}
message QuotaUsage { int32 workspaces = 1; int32 running_workspaces = 2; double cpu_cores = 3; double memory_gib = 4; double storage_gib = 5; double snapshot_storage_gib = 6; int32 pinned = 7; }
message QuotaView { Quota effective = 1; Quota override = 2; Quota ceiling = 3; /* 根: 平台 ceiling; 子: 父有效 */ QuotaUsage usage = 4; /* 自身直接 */ QuotaUsage subtree_usage = 5; }

message TeamSettings {
  string default_workspace_class_id = 1; repeated string allowed_workspace_class_ids = 2;
  reserved 3; /* 0.3.8 删除 isolation_level（用户裁决删除 dedicated-cluster） */ map<string,string> cluster_selector = 4; repeated string bound_cluster_ids = 5;   // bound_cluster_ids 只是调度范围
  google.protobuf.Duration inactivity_timeout = 6; google.protobuf.Duration max_running_duration = 7;
  bool allow_admin_access = 9;        // 0.3.0：删除 allow_public_ports（C-016, ADR-0012）
  int32 workspace_retention_days = 10; int32 archive_after_stopped_days = 11;
  MemberRemovalPolicy member_removal_policy = 12;
  MemberInheritance member_inheritance = 13;
}
message TeamSettingsView { TeamSettings effective = 1; TeamSettings override = 2; map<string,string> inherited_from = 3; /* field → team_id|"platform" */ }
// 0.3.8 删除 enum IsolationLevel（0.3.7 已删除 DEDICATED_NODES，0.3.8 删除 DEDICATED_CLUSTER 后只剩 SHARED）
enum MemberRemovalPolicy { MEMBER_REMOVAL_POLICY_UNSPECIFIED = 0; STOP = 1; DELETE = 2; TRANSFER_TO_OWNER = 3; }
enum MemberInheritance { MEMBER_INHERITANCE_UNSPECIFIED = 0; INHERIT = 1; NONE = 2; }
```

REST 别名：`GET /api/v1/roles`、`POST|PATCH|DELETE /api/v1/admin/roles/{roleId}`、`GET|POST /api/v1/teams/{teamId}/members/{userId}/roles`、`DELETE /api/v1/teams/{teamId}/members/{userId}/roles/{roleId}`、`GET|POST /api/v1/admin/role-bindings`、`DELETE /api/v1/admin/role-bindings/{bindingId}`、`POST /api/v1/teams`（body 可含 `parentTeamId`）、`POST /api/v1/teams/{teamId}/children`、`GET /api/v1/teams/{teamId}/tree?maxDepth=`、`GET /api/v1/teams/{teamId}/ancestors`、`POST /api/v1/teams/{teamId}:move`、`GET /api/v1/teams/{teamId}/members?includeInherited=true`、`GET /api/v1/teams/{teamId}/members/{userId}/effective-role`、`PATCH /api/v1/teams/{teamId}/quota`、`GET /api/v1/teams/{teamId}/settings`、`GET /api/v1/admin/policies`。

## 2. 内部接口（Go，同进程）

```go
// 授权
type Authorizer interface {
    Authorize(ctx context.Context, p iam.Principal, perm Permission, res ResourceRef) error   // PermissionDenied{Reason}
    AccessSnapshot(ctx context.Context, userID, teamID string) (AccessSnapshot, error)            // 有效基础角色 + 授予来源 + 权限并集（spec §5.1）
    PlatformAccess(ctx context.Context, userID string) (PlatformAccess, error)                     // 平台角色绑定的授予来源与 PLATFORM 类权限
}
type ResourceRef struct { Type string; ID string; TeamID string; OwnerUserID string }
type AccessSnapshot struct { TeamID, BaseRole string; BaseInherited bool; ViaTeamID string; Grants []Grant; Permissions PermissionSet; IsPlatformAdmin bool }
type PlatformAccess struct { Grants []Grant; Permissions PermissionSet; IsPlatformAdmin bool }

// 授予守卫：实现 iam 定义的回调接口 iam.TargetGuard 与 iam.PlatformAdminGuard（ADR-0020；spec §5.5、§5.7）
type GrantGuard interface {
    CheckTarget(ctx context.Context, actor iam.Principal, targetUserID string) error   // TargetPrivilegeExceedsActor
    CheckMappingGrant(ctx context.Context, actor iam.Principal, teamMappings []iam.GroupMapping, platformRoleMappings []iam.PlatformRoleMapping) error // 0.3.6：GrantExceedsGrantor / GroupMappingRoleNotAllowed（REL-018）；0.3.7：参数类型归 iam（ARCH-043）
    EnsureNotLastPlatformAdmin(ctx context.Context, tx db.Tx, affectedUserID string) error      // 在调用方事务中锁定 platform-admin 绑定并计数; LastPlatformAdmin
}

// 工作空间访问 scope（spec §5.9；由组装层 internal/server 的签发处理器与 GatewayService 处理器调用，0.3.7）
type WorkspaceAccessDecider interface {
    WorkspaceAccessScope(ctx context.Context, userID string, ws ResourceRef) (iam.AccessScope, error)   // iam.AccessScopeFull | iam.AccessScopeTeamPorts；拒绝返回 ErrWorkspaceAccessDenied（0.3.7：不再有 DENY 取值，ARCH-043）
}

// 回调接口：由 tenancy 定义、workspace 实现，在调用方事务中计数（ADR-0020，spec §5.2）
type WorkspaceUsageCounter interface {
    CountForReservation(ctx context.Context, tx db.Tx, teamPathPrefix string, userID string) (QuotaUsage, error)
}

// 配额（在调用方事务中执行；内部按 depth ASC 锁定祖先链）
type QuotaReserver interface {
    Reserve(ctx context.Context, tx db.Tx, teamID, userID string, kind ReservationKind, res ClassResources) error // QuotaExceededError{Field, Limit, Current, Scope: "self"|"ancestor", TeamID}
}
// 0.3.8（ARCH-058）：配额只需要资源量，不引用 workspace 的 WorkspaceClass 类型
type ClassResources struct {
    CPUCores, MemoryGiB, StorageGiB float64
}

// 设置（有效值，已含继承与上限裁剪）
type SettingsReader interface {
    Effective(ctx context.Context, teamID string) (EffectiveSettings, error)
}

// 树
type TeamTree interface {
    Ancestors(ctx context.Context, teamID string) ([]string, error)     // root → parent
    Descendants(ctx context.Context, teamID string) ([]string, error)   // 不含自身
    IsAncestor(ctx context.Context, maybeAncestor, teamID string) (bool, error)
}

// 租户作用域：0.3.6 起由 internal/core/db 提供（ADR-0020），tenancy 只是使用者：
//   db.TeamScope(teamID) / db.SubtreeScope(rootTeamID) / db.GlobalScope(reason string, actor db.Actor)  // GlobalScope 产生审计 audit.global_scope.used

// 组映射：实现 iam 定义的回调接口 iam.MappingApplier（identity 在登录事务与目录同步的单用户事务中调用；spec §5.4）。
// 0.3.7（ARCH-043）：输入与结果类型 iam.MappingSyncInput / iam.MappingSyncResult / iam.GroupMapping / iam.PlatformRoleMapping / iam.MappingIssue
// 只在 identity interfaces §3 定义，tenancy 不再定义同名类型
type MappingSyncer interface {
    SyncMappedMemberships(ctx context.Context, tx db.Tx, in iam.MappingSyncInput) (iam.MappingSyncResult, error)
}

// 回调接口（tenancy 定义，ADR-0020 §3；0.3.7 补齐定义，ARCH-043）
type ClassCatalogReader interface {   // workspace 实现：设置校验读取 class 是否存在、是否 DEPRECATED
    ClassStatus(ctx context.Context, classIDs []string) (map[string]ClassStatus, error)   // 缺失的 ID 不出现在结果中
}
type ClusterBindingReader interface { // runtime 实现：Team 设置写入时校验 boundClusterIds 所列 Cluster 可用（只是调度范围的写入校验，0.3.8）；缺失或已退役的 Cluster 不出现在结果中
    BoundTeamIDs(ctx context.Context, clusterIDs []string) (map[string][]string, error)
}

// 0.3.8 删除 IsolationCommitments（用户裁决删除 dedicated-cluster；ADR-0003/0020 补充 0.3.8）；0.3.9 删除此处残留的方法片段

// 实现 iam 定义的回调接口 iam.PlatformRoleReader（0.3.9，ARCH-067）：在调用方事务中读取，调用方已锁定 users 行
type PlatformRoleBindingReader interface {
    HasPlatformRoleBinding(ctx context.Context, tx db.Tx, userID string) (bool, error)
}

// 0.3.9（ARCH-066）：值类型
type Permission string                      // 权限目录中的字符串，如 "workspace.start"（FR-TEN-003/020）
type PermissionSet struct {
    All map[Permission]bool                 // 对该作用域内全部资源成立
    Own map[Permission]bool                 // 只对调用者拥有的资源成立（`own` 限定）
}
type ClassStatus string
const (
    ClassActive     ClassStatus = "ACTIVE"
    ClassDeprecated ClassStatus = "DEPRECATED"
)
type ReservationKind string
const (
    ReserveCreate ReservationKind = "CREATE"   // maxWorkspaces 与存储
    ReserveStart  ReservationKind = "START"    // maxRunning、CPU 与内存（按本次启动的有效 class，FR-WS-024）
)
type EffectiveSettings struct {
    TeamID                     string
    DefaultWorkspaceClassID    string
    AllowedWorkspaceClassIDs   []string
    ClusterSelector            map[string]string
    BoundClusterIDs            []string
    InactivityTimeout          time.Duration
    MaxRunningDuration         time.Duration
    AllowAdminAccess           bool
    WorkspaceRetentionDays     int
    ArchiveAfterStoppedDays    int
    MemberRemovalPolicy        MemberRemovalPolicy
    InheritedFrom              map[string]string   // 字段名 → 提供该值的 Team ID（或 "platform"）
}
```

## 3. 领域事件

| 事件 | payload | 消费者 |
|---|---|---|
| `tenancy.team.created` | `{teamId, slug, kind, ownerUserId, parentTeamId?, depth}` | observability |
| `tenancy.team.status.changed` | `{teamId, from, to, reason, cascadedFromTeamId?}` | workspace（ARCHIVED → 停止全部；DELETING → 删除全部）；对级联的每个子 Team 各发一条 |
| `tenancy.team.moved` | `{teamId, fromParentId, toParentId, affectedTeamIds[]}` | authz 缓存失效、observability |
| `tenancy.membership.changed` | `{teamId, userId, from?, to?, source, sourceProviderId?, policy?, affectedSubtreeTeamIds[]}` | workspace（移除时按 policy 处理，仅直接成员）、authz 缓存失效（整棵子树）。撤销不由本事件触发：同一事务另写 `tenancy.authz.changed`，由 identity 写撤销条目（0.3.7，ARCH-048） |
| `tenancy.role_binding.changed` | `{bindingId, userId, roleId, teamId?, change: GRANTED\|REVOKED, source, sourceProviderId?, affectedSubtreeTeamIds[]}` | authz 缓存失效（Team 绑定按子树；平台绑定按用户）、observability（平台作用域告警级审计）；撤销经同一事务写的 `tenancy.authz.changed` 由 identity 处理（0.3.7，ARCH-048）；授予平台角色时的停用已在授予事务内经 iam 的 `IdentityLinkGuard` 完成（0.3.8，ARCH-057），本事件只用于缓存失效与审计 |
| `tenancy.authz.changed`（0.3.6） | `{scope: USER\|USER_TEAM\|TEAM\|WORKSPACE, userId?, teamIds[], workspaceId?, issuedBefore, cause}` | 各副本授权缓存失效；identity 写 `revocations`（经 WatchRevocations 推给 gateway）（spec §5.8）。**`revocations` 的唯一写入路径**（0.3.7，ARCH-048）：一次授权相关事件只产生一组撤销条目 |
| `tenancy.role.changed` | `{roleId, epoch, change: CREATED\|UPDATED\|DELETED, removedPermissions[]}` | 所有副本重载角色目录并清空授权缓存；`removedPermissions` 非空时同一事务另写 `tenancy.authz.changed{scope: USER}`（每个持有者），由 identity 写撤销条目（0.3.7，ARCH-048） |
| `tenancy.quota.updated` | `{teamId, quota}` | — |
| `tenancy.settings.updated` | `{teamId, changedKeys[], affectedSubtreeTeamIds[]}` | workspace（重算 inactivity 计时，含继承该值的子 Team） |

## 4. 错误码

`TEAM_SLUG_TAKEN`, `TEAM_SLUG_RESERVED`, `TEAM_CREATION_DISABLED`, `TEAM_NOT_ARCHIVED`, `TEAM_HAS_CHILDREN`, `TEAM_DEPTH_EXCEEDED`, `TEAM_CYCLE`, `PARENT_TEAM_NOT_ACTIVE`, `PERSONAL_TEAM_NO_CHILDREN`, `PERSONAL_TEAM_IMMUTABLE`, `LAST_OWNER`, `MEMBER_ALREADY_EXISTS`, `MEMBER_NOT_DIRECT`（试图移除/修改继承成员）, `MEMBERSHIP_MANAGED_BY_IDP`（试图修改/移除 IdP 映射产生的成员身份）, `INVITATION_EXPIRED`, `ROLE_ESCALATION_DENIED`（以直接成员身份降低继承基础角色）, `GRANT_EXCEEDS_GRANTOR`, `MEMBERSHIP_REQUIRED`, `ROLE_NOT_ASSIGNABLE`, `ROLE_SCOPE_MISMATCH`, `ROLE_IN_USE`, `ROLE_BUILTIN_IMMUTABLE`, `PERMISSION_NOT_DELEGABLE`, `CUSTOM_ROLE_LIMIT_EXCEEDED`, `ROLE_BINDING_MANAGED_BY_IDP`, `LAST_PLATFORM_ADMIN`, `TARGET_PRIVILEGE_EXCEEDS_ACTOR`（由 identity 返回，判定在 `GrantGuard`）, `QUOTA_EXCEEDED{scope: self|ancestor}`, `QUOTA_EXCEEDS_PLATFORM_LIMIT`, `QUOTA_EXCEEDS_PARENT_LIMIT`, `SETTING_EXCEEDS_PLATFORM_LIMIT`, `SETTING_EXCEEDS_PARENT_LIMIT`, `SETTING_NOT_SUBSET_OF_PARENT`, `SETTING_CLUSTER_NOT_AVAILABLE`（0.3.8）, `WORKSPACE_CLASS_NOT_ALLOWED`。0.3.7 删除 `SETTING_ISOLATION_CLASS_MISMATCH`（随 `dedicated-nodes` 删除）；0.3.8 删除 `SETTING_ISOLATION_CLUSTER_MISMATCH` 与 `ISOLATION_COMMITMENT_VIOLATION`（随 `dedicated-cluster` 删除）.
