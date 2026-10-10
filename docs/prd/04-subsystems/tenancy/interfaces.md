# 子系统接口：租户、团队、RBAC 与配额（tenancy）

| 项目 | 值 |
|---|---|
| 标题 | tenancy 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0010](../../03-architecture/adr/ADR-0010-team-hierarchy.md) |

## 1. 公共 API `idekube.tenancy.v1`

```protobuf
package idekube.tenancy.v1;

service TeamService {
  rpc CreateTeam(CreateTeamRequest) returns (Team);                 // parent_team_id 空: perm policy allowUserTeamCreation 或 platform-admin; 非空: perm team.create_child(parent)
  rpc GetTeam(GetTeamRequest) returns (Team);                       // perm: team.read
  rpc ListTeams(ListTeamsRequest) returns (ListTeamsResponse);      // 自己(直接+继承)所属; filter: parent_team_id, roots_only; platform-admin 可 all=true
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
  rpc AddMember(AddMemberRequest) returns (Membership);                            // perm: member.invite; 已存在用户直接加入
  rpc InviteMember(InviteMemberRequest) returns (Invitation);                      // perm: member.invite; 按 email
  rpc AcceptInvitation(AcceptInvitationRequest) returns (Membership);             // authenticated; token
  rpc RevokeInvitation(RevokeInvitationRequest) returns (google.protobuf.Empty);
  rpc UpdateMemberRole(UpdateMemberRoleRequest) returns (Membership);              // perm: member.role.update; admin 不可涉及 owner; 不可低于该用户的继承角色 (ROLE_ESCALATION_DENIED); IDP_MAPPING 行 → MEMBERSHIP_MANAGED_BY_IDP
  rpc RemoveMember(RemoveMemberRequest) returns (google.protobuf.Empty);           // perm: member.remove; 仅直接成员; IDP_MAPPING 行 → MEMBERSHIP_MANAGED_BY_IDP; body: workspacePolicy override?
  rpc LeaveTeam(LeaveTeamRequest) returns (google.protobuf.Empty);                 // self; LAST_OWNER 保护
  rpc GetEffectiveRole(GetEffectiveRoleRequest) returns (EffectiveRole);           // 调用者或 (member.list) 指定用户在某 Team 的有效角色与来源
}

service QuotaService {
  rpc GetQuota(GetQuotaRequest) returns (QuotaView);          // perm: quota.read; effective + override + parent_effective + usage(self) + subtree_usage
  rpc UpdateQuota(UpdateQuotaRequest) returns (QuotaView);    // perm: quota.update (owner, ≤ parent effective / 根 ≤ ceiling) 或 platform-admin
}

service TeamSettingsService {
  rpc GetSettings(GetSettingsRequest) returns (TeamSettingsView);   // perm: team.read ; effective + override + inherited_from(每字段)
  rpc UpdateSettings(UpdateSettingsRequest) returns (TeamSettingsView);  // perm: team.update ; 校验 ≤ 父有效 / ⊆ 父
}

service RoleService {
  rpc ListRoles(ListRolesRequest) returns (ListRolesResponse);       // 内置 + 自定义(P2)
  rpc GetPermissionMatrix(google.protobuf.Empty) returns (PermissionMatrix);
}

service PlatformAdminService {
  rpc ListPlatformRoleBindings(ListPlatformRoleBindingsRequest) returns (ListPlatformRoleBindingsResponse);
  rpc GrantPlatformRole(GrantPlatformRoleRequest) returns (google.protobuf.Empty);  // perm: platform-admin
  rpc RevokePlatformRole(RevokePlatformRoleRequest) returns (google.protobuf.Empty);
  rpc GetPlatformPolicies(google.protobuf.Empty) returns (PlatformPolicies);
  rpc UpdatePlatformPolicies(UpdatePlatformPoliciesRequest) returns (PlatformPolicies); // FR-ADM-003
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
}
enum TeamKind { TEAM_KIND_UNSPECIFIED = 0; ORGANIZATIONAL = 1; PERSONAL = 2; }
enum TeamStatus { TEAM_STATUS_UNSPECIFIED = 0; ACTIVE = 1; ARCHIVED = 2; DELETING = 3; DELETED = 4; }
enum ArchivedReason { ARCHIVED_REASON_UNSPECIFIED = 0; USER = 1; PARENT_ARCHIVED = 2; USER_DEACTIVATED = 3; }
message TeamTree { Team team = 1; repeated TeamTree children = 2; }
message ArchiveTeamResponse { Team team = 1; repeated string cascaded_team_ids = 2; }
message MoveTeamRequest { string team_id = 1; string new_parent_team_id = 2; /* 空 = 变为根 (需 allowUserTeamCreation 或 platform-admin) */ }

message Membership { string id = 1; string team_id = 2; string user_id = 3; string role = 4; MembershipSource source = 5; google.protobuf.Timestamp joined_at = 6; UserSummary user = 7;
  bool inherited = 8; string inherited_from_team_id = 9; string effective_role = 10;
  string source_provider_id = 11;     // source=IDP_MAPPING 时为产生该行的 IdP；只读行 (INV-TEN-014)
}
enum MembershipSource { MEMBERSHIP_SOURCE_UNSPECIFIED = 0; MANUAL = 1; IDP_MAPPING = 2; }
message ListMembersRequest { string team_id = 1; bool include_inherited = 2; int32 page_size = 3; string page_token = 4; }
message EffectiveRole { string role = 1; bool inherited = 2; string via_team_id = 3; repeated string permissions = 4; }

message Quota {
  optional int32 max_workspaces = 1; optional int32 max_running_workspaces = 2;
  optional int32 max_workspaces_per_user = 3; optional int32 max_running_per_user = 4;
  optional double max_cpu_cores = 5; optional double max_memory_gib = 6;
  optional double max_storage_gib = 7; optional double max_snapshot_storage_gib = 8;
  optional int32 max_pinned_workspaces = 9; repeated string allowed_workspace_class_ids = 10;
}
message QuotaUsage { int32 workspaces = 1; int32 running_workspaces = 2; double cpu_cores = 3; double memory_gib = 4; double storage_gib = 5; double snapshot_storage_gib = 6; int32 pinned = 7; }
message QuotaView { Quota effective = 1; Quota override = 2; Quota ceiling = 3; /* 根: 平台 ceiling; 子: 父有效 */ QuotaUsage usage = 4; /* 自身直接 */ QuotaUsage subtree_usage = 5; }

message TeamSettings {
  string default_workspace_class_id = 1; repeated string allowed_workspace_class_ids = 2;
  IsolationLevel isolation_level = 3; map<string,string> cluster_selector = 4; repeated string bound_cluster_ids = 5;
  google.protobuf.Duration inactivity_timeout = 6; google.protobuf.Duration max_running_duration = 7;
  bool allow_admin_access = 9;        // 0.3.0：删除 allow_public_ports（C-016, ADR-0012）
  int32 workspace_retention_days = 10; int32 archive_after_stopped_days = 11;
  MemberRemovalPolicy member_removal_policy = 12;
  MemberInheritance member_inheritance = 13;
}
message TeamSettingsView { TeamSettings effective = 1; TeamSettings override = 2; map<string,string> inherited_from = 3; /* field → team_id|"platform" */ }
enum IsolationLevel { ISOLATION_LEVEL_UNSPECIFIED = 0; SHARED = 1; DEDICATED_NODES = 2; DEDICATED_CLUSTER = 3; }
enum MemberRemovalPolicy { MEMBER_REMOVAL_POLICY_UNSPECIFIED = 0; STOP = 1; DELETE = 2; TRANSFER_TO_OWNER = 3; }
enum MemberInheritance { MEMBER_INHERITANCE_UNSPECIFIED = 0; INHERIT = 1; NONE = 2; }
```

REST 别名：`POST /api/v1/teams`（body 可含 `parentTeamId`）、`POST /api/v1/teams/{teamId}/children`、`GET /api/v1/teams/{teamId}/tree?maxDepth=`、`GET /api/v1/teams/{teamId}/ancestors`、`POST /api/v1/teams/{teamId}:move`、`GET /api/v1/teams/{teamId}/members?includeInherited=true`、`GET /api/v1/teams/{teamId}/members/{userId}/effective-role`、`PATCH /api/v1/teams/{teamId}/quota`、`GET /api/v1/teams/{teamId}/settings`、`GET /api/v1/admin/policies`。

## 2. 内部接口（Go，同进程）

```go
// 授权
type Authorizer interface {
    Authorize(ctx context.Context, p identity.Principal, perm Permission, res ResourceRef) error   // PermissionDenied{Reason}
    RoleSnapshot(ctx context.Context, userID, teamID string) (RoleSnapshot, error)                // 有效角色（含继承）
}
type ResourceRef struct { Type string; ID string; TeamID string; OwnerUserID string }
type RoleSnapshot struct { TeamID, Role string; Inherited bool; ViaTeamID string; Permissions []Permission; IsPlatformAdmin bool }

// 配额（在调用方事务中执行；内部按 depth ASC 锁定祖先链）
type QuotaReserver interface {
    Reserve(ctx context.Context, tx Tx, teamID, userID string, kind ReservationKind, class *WorkspaceClass) error // QuotaExceededError{Field, Limit, Current, Scope: "self"|"ancestor", TeamID}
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

// 租户作用域（全平台 Repository 基类使用）
type TenantScope interface{ isScope() }
func TeamScope(teamID string) TenantScope
func SubtreeScope(rootTeamID string) TenantScope        // 祖先 owner/admin/auditor 的子树只读查询；展开为 team_id IN (descendants ∪ root)
func GlobalScope(reason string, actor identity.Principal) TenantScope   // 产生审计 audit.global_scope.used

// 组映射（identity 在登录事务与目录同步的单用户事务中调用；spec §5.4）
type MappingSyncer interface {
    SyncMappedMemberships(ctx context.Context, tx Tx, userID, providerID string, groups []string) (MappingSyncResult, error)
}
type MappingSyncResult struct { Added, Updated, Removed int; Conflicts, Skipped []MappingIssue }
```

## 3. 领域事件

| 事件 | payload | 消费者 |
|---|---|---|
| `tenancy.team.created` | `{teamId, slug, kind, ownerUserId, parentTeamId?, depth}` | observability |
| `tenancy.team.status.changed` | `{teamId, from, to, reason, cascadedFromTeamId?}` | workspace（ARCHIVED → 停止全部；DELETING → 删除全部）；对级联的每个子 Team 各发一条 |
| `tenancy.team.moved` | `{teamId, fromParentId, toParentId, affectedTeamIds[]}` | authz 缓存失效、observability |
| `tenancy.membership.changed` | `{teamId, userId, from?, to?, source, sourceProviderId?, policy?, affectedSubtreeTeamIds[]}` | workspace（移除时按 policy 处理，仅直接成员）、authz 缓存失效（整棵子树）、gateway（撤销 ws token：写 revocations，含子树工作空间） |
| `tenancy.quota.updated` | `{teamId, quota}` | — |
| `tenancy.settings.updated` | `{teamId, changedKeys[], affectedSubtreeTeamIds[]}` | workspace（重算 inactivity 计时，含继承该值的子 Team） |

## 4. 错误码

`TEAM_SLUG_TAKEN`, `TEAM_SLUG_RESERVED`, `TEAM_CREATION_DISABLED`, `TEAM_NOT_ARCHIVED`, `TEAM_HAS_CHILDREN`, `TEAM_DEPTH_EXCEEDED`, `TEAM_CYCLE`, `PARENT_TEAM_NOT_ACTIVE`, `PERSONAL_TEAM_NO_CHILDREN`, `PERSONAL_TEAM_IMMUTABLE`, `LAST_OWNER`, `MEMBER_ALREADY_EXISTS`, `MEMBER_NOT_DIRECT`（试图移除/修改继承成员）, `MEMBERSHIP_MANAGED_BY_IDP`（试图修改/移除 IdP 映射产生的成员身份）, `INVITATION_EXPIRED`, `ROLE_ESCALATION_DENIED`, `QUOTA_EXCEEDED{scope: self|ancestor}`, `QUOTA_EXCEEDS_PLATFORM_LIMIT`, `QUOTA_EXCEEDS_PARENT_LIMIT`, `SETTING_EXCEEDS_PLATFORM_LIMIT`, `SETTING_EXCEEDS_PARENT_LIMIT`, `SETTING_NOT_SUBSET_OF_PARENT`, `WORKSPACE_CLASS_NOT_ALLOWED`.
