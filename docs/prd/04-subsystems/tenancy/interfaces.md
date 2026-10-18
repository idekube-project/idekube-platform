# 子系统接口：租户、团队、RBAC 与配额（tenancy）

| 项目 | 值 |
|---|---|
| 标题 | tenancy 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.0 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md), [ADR-0009](../../03-architecture/adr/ADR-0009-authorization-model.md), [ADR-0010](../../03-architecture/adr/ADR-0010-team-hierarchy.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md) |

> 0.7.0 变更（ADR-0037）：`GrantPlatformRole` 不再调用 iam 的 `IdentityLinkGuard`；删除 `PlatformRoleBindingReader`（iam 的 `PlatformRoleReader` 删除）；`MappingSyncer` 增加 `RemoveProviderMappings`。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：`Quota.allow_background_activity` 注释写明解析时钳制（ARCH-111）。
> 0.6.4 变更（OQ-084 decided）：`Quota` 增加 `allow_background_activity`（FR-WS-026，由 `UpdateQuota` 写入，owner 专有、platform-admin 为 owner 等价）；`EffectiveSettings` 增加 `AllowBackgroundActivity`（取自有效配额）。
> 0.6.0 变更（ARCH-086，ADR-0020 补充 0.6.0；ADR-0025 补充 0.6.0）：回调接口 `ClassCatalogReader` 扩展并改名为 `CatalogReader`（增加 `TemplateStatus`、`TemplateParameterSpec`，scm 共用），`WorkspaceImpactReader` 增加 `TemplateImpact`；`TeamSettings` 的模板字段改为模板引用 `default_template_ref`（语法见 ADR-0025 补充 0.6.0 §2），允许列表仍按模板 ID；修改允许列表或默认模板时返回受影响的工作空间数并在其大于 0 时要求确认（`SETTING_CONFIRMATION_REQUIRED`）。
> 0.5.0 变更（所有者 issue #3）：`TeamSettings` 增加 `default_template_id`、`allowed_template_ids`（ADR-0025）；`UpdateSettings` 对新引用的模板校验非 `DEPRECATED`（只校验 update_mask 中的字段）。
> 0.4.0 变更（2026-10-19 Round 5 复审与用户裁决）：`MoveTeam` 拆为 `SendTeam`/`ReceiveTeam`/`CancelTeamMove`/`DeclineTeamMove`/`ListIncomingTeamMoves`（权限 `team.move.send`/`team.move.receive`，用户裁决 6，OQ-065 decided）；按作用域拆分的 RPC 统一为 `<Verb><My|Team|Platform><Noun>`——`CreateRootTeam` → `CreateMyRootTeam`、`AdminCreateRootTeam` → `CreatePlatformRootTeam`、`ListTeams` → `ListMyTeams`、`ListAllTeams` → `ListPlatformTeams`、`GetEffectiveRole` → `GetTeamEffectiveRole`，两个根 Team RPC 使用不含 `parent_team_id` 的请求消息（用户裁决 7，ARCH-078）；`TeamTree.SubtreeScope` 与 `WorkspaceUsageCounter.CountForReservation` 改收 Team ID 列表（ARCH-074）；新增回调接口 `WorkspaceImpactReader` 与 `UpdateSettings` 的确认字段（PR-055、REL-074）；`tenancy.authz.changed` 只用于缓存失效，撤销经 iam 的 `RevocationWriter` 同事务写入（用户裁决 3）。
> 0.3.9 变更：删除 0.3.8 残留的 `IsolationCommitments` 方法片段；新增 `PlatformRoleBindingReader`（实现 iam 的 `PlatformRoleReader`，ARCH-067）；补齐 `Permission`、`PermissionSet`、`ClassStatus`、`ReservationKind`、`EffectiveSettings`（ARCH-066）；`UpdateSettings` 的 class 校验只针对改动字段（PR-044）。
> 0.3.8 变更：`TeamSettings.isolation_level` 与 `IsolationLevel` 枚举、`IsolationCommitments`、错误码 `SETTING_ISOLATION_CLUSTER_MISMATCH`/`ISOLATION_COMMITMENT_VIOLATION` 删除，新增 `SETTING_CLUSTER_NOT_AVAILABLE`（用户裁决删除 `dedicated-cluster`）；`ClusterBindingReader` 只用于 `boundClusterIds` 的写入校验；`QuotaReserver.Reserve` 改收 `ClassResources`（ARCH-058）；`GrantPlatformRole` 在同一事务中调用 iam 的 `IdentityLinkGuard`（ARCH-057）。
> 0.3.7 变更：回调签名中的映射类型与 `AccessScope` 只在 iam 定义，tenancy 删除同名类型，`WorkspaceAccessDecider` 以 error 表示拒绝（ARCH-043）；补齐回调接口 `ClassCatalogReader`、`ClusterBindingReader` 的定义，新增 `IsolationCommitments`（ARCH-043、REL-043）；`Quota` 删除 `allowed_workspace_class_ids`，`IsolationLevel` 删除 `DEDICATED_NODES`（PR-032）；撤销条目只由 identity 消费 `tenancy.authz.changed` 写入，事件表删除 gateway 的写入（ARCH-048）；错误码删除 `SETTING_ISOLATION_CLASS_MISMATCH`、新增 `ISOLATION_COMMITMENT_VIOLATION`。
> 0.3.6 变更：`TenantScope` 移到 `internal/core/db`；`GrantGuard`、`MappingSyncer` 改为实现 iam 定义的回调接口，新增 `CheckMappingGrant`；新增回调接口 `WorkspaceUsageCounter`、`WorkspaceAccessScope` 判定、事件 `tenancy.authz.changed`、错误码 `SETTING_ISOLATION_*`；RPC 注解：`ListRoles`/`GetRole`/`GetPermissionMatrix` 为 `catalog.read`，`AcceptInvitation` 为 `self.manage`（ADR-0020，ADR-0017 补充 0.3.6）。
> 0.3.3 变更（ADR-0017）：新增 RoleBindingService（附加角色与平台角色绑定，平台角色唯一写入口）与 RoleService 的自定义角色 CRUD；PlatformAdminService 只保留平台策略；`EffectiveRole` 增加授予来源；内部 `RoleSnapshot` 改为 `AccessSnapshot`，新增 `GrantGuard`；`MappingSyncer` 改为由调用方传入映射配置；新增事件与错误码；所有原注释为 platform-admin 的 RPC 改为具体权限。

## 1. 公共 API `idekube.tenancy.v1`

```protobuf
package idekube.tenancy.v1;

service TeamService {
  // 0.3.9：每个 RPC 恰好一个权限（ARCH-068 同一规则）；0.4.0：按作用域拆分的 RPC 统一命名为 <Verb><My|Team|Platform><Noun>（ADR-0008 补充 0.4.0）
  rpc CreateMyRootTeam(CreateMyRootTeamRequest) returns (Team);     // perm: self.manage (IMPLICIT) ; 业务守卫：平台策略 allowUserTeamCreation 为 true，否则 FAILED_PRECONDITION/TEAM_CREATION_DISABLED（0.4.0 由 CreateRootTeam 改名）
  rpc CreatePlatformRootTeam(CreatePlatformRootTeamRequest) returns (Team); // perm: team.create.root ; 不受 allowUserTeamCreation 限制（0.4.0 由 AdminCreateRootTeam 改名）
  rpc CreateChildTeam(CreateChildTeamRequest) returns (Team);       // perm: team.create_child（父 Team）
  rpc GetTeam(GetTeamRequest) returns (Team);                       // perm: team.read
  rpc ListMyTeams(ListMyTeamsRequest) returns (ListTeamsResponse);  // perm: self.manage (IMPLICIT) ; 调用者（直接+继承）所属的 Team ; filter: parent_team_id, roots_only（0.4.0 由 ListTeams 改名）
  rpc ListPlatformTeams(ListPlatformTeamsRequest) returns (ListTeamsResponse); // perm: team.read.all（0.4.0 由 ListAllTeams 改名）
  rpc GetTeamTree(GetTeamTreeRequest) returns (TeamTree);           // perm: team.read.subtree ; 以 team_id 为根的子树 (max_depth 可限)
  rpc ListAncestors(ListAncestorsRequest) returns (ListAncestorsResponse); // perm: team.read ; 面包屑
  rpc UpdateTeam(UpdateTeamRequest) returns (Team);                 // perm: team.update
  rpc ArchiveTeam(ArchiveTeamRequest) returns (ArchiveTeamResponse);// perm: team.archive ; 级联, 返回受影响 team_ids
  rpc UnarchiveTeam(UnarchiveTeamRequest) returns (Team);           // perm: team.archive ; 守卫 parent ACTIVE
  rpc DeleteTeam(DeleteTeamRequest) returns (google.protobuf.Empty);// perm: team.delete; 需 ARCHIVED 且无未删除子 Team
  rpc TransferOwnership(TransferOwnershipRequest) returns (Team);   // perm: team.transfer
  // 0.4.0（用户裁决 6，OQ-065 decided；spec §5.10，SM-TeamMove）：Team 移动拆为发送与接收两步，每个 RPC 恰好一个权限；删除 MoveTeam 与 team.move
  rpc SendTeam(SendTeamRequest) returns (TeamMove);                 // P2 ; perm: team.move.send（资源：被移动的 Team）; 已有待接收移动 → TEAM_MOVE_PENDING ; 成环 / 超深 / 目标非 ACTIVE 或 PERSONAL → TEAM_CYCLE / TEAM_DEPTH_EXCEEDED / PARENT_TEAM_NOT_ACTIVE / PERSONAL_TEAM_NO_CHILDREN
  rpc ReceiveTeam(ReceiveTeamRequest) returns (Team);               // P2 ; perm: team.move.receive（资源：目标父 Team）; 过期 / 非 PENDING / 发送后树已变化 → TEAM_MOVE_EXPIRED / TEAM_MOVE_NOT_PENDING / TEAM_MOVE_STALE ; 配额重校验 QUOTA_EXCEEDED
  rpc CancelTeamMove(TeamMoveIdRequest) returns (TeamMove);         // P2 ; perm: team.move.send（资源：被移动的 Team）
  rpc DeclineTeamMove(TeamMoveIdRequest) returns (TeamMove);        // P2 ; perm: team.move.receive（资源：目标父 Team）
  rpc ListIncomingTeamMoves(ListIncomingTeamMovesRequest) returns (ListTeamMovesResponse); // P2 ; perm: team.move.receive（资源：目标父 Team）; 只含 PENDING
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
  rpc GetTeamEffectiveRole(GetTeamEffectiveRoleRequest) returns (EffectiveRole);   // perm: member.list ; 指定用户（0.3.9 与 GetMyEffectiveRole 拆分；0.4.0 由 GetEffectiveRole 改名）
}

service QuotaService {
  rpc GetQuota(GetQuotaRequest) returns (QuotaView);          // perm: quota.read; effective + override + parent_effective + usage(self) + subtree_usage
  rpc UpdateQuota(UpdateQuotaRequest) returns (QuotaView);    // perm: quota.update (owner, ≤ parent effective / 根 ≤ ceiling); platform-admin 为 owner 等价 (ADR-0017 Q1)
}

service TeamSettingsService {
  rpc GetSettings(GetSettingsRequest) returns (TeamSettingsView);   // perm: team.read ; effective + override + inherited_from(每字段)
  rpc UpdateSettings(UpdateSettingsRequest) returns (TeamSettingsView);  // perm: team.update ; 校验 ≤ 父有效 / ⊆ 父；boundClusterIds 所列 Cluster 可用（SETTING_CLUSTER_NOT_AVAILABLE，0.3.8：只是调度范围）；class 校验只针对 update_mask 中的字段与新增引用（0.3.9，PR-044）；0.4.0（spec §5.11）：修改 defaultWorkspaceClassId/allowedWorkspaceClassIds 时返回 class_impact，有已有工作空间将不被支持且未带 confirm_unsupported → SETTING_CONFIRMATION_REQUIRED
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
  rpc GrantPlatformRole(GrantPlatformRoleRequest) returns (RoleBinding);     // perm: role.assign; 角色须 scope=PLATFORM (ROLE_SCOPE_MISMATCH); 授予上界 (只有 platform-admin 能授予 platform-admin); 幂等; 0.7.0：不再调用 iam（IdentityLinkGuard 删除，ADR-0037）
  rpc RevokePlatformRole(RevokePlatformRoleRequest) returns (google.protobuf.Empty); // perm: role.assign; 授予上界; LAST_PLATFORM_ADMIN; IDP_MAPPING → ROLE_BINDING_MANAGED_BY_IDP
}

service PlatformAdminService {
  rpc GetPlatformPolicies(google.protobuf.Empty) returns (PlatformPolicies);            // perm: policy.read
  rpc UpdatePlatformPolicies(UpdatePlatformPoliciesRequest) returns (PlatformPolicies); // perm: policy.update; FR-ADM-003
}

message CreateMyRootTeamRequest { string slug = 1; string display_name = 2; }         // 0.4.0：取代复用 CreateTeamRequest（不含 parent_team_id，ARCH-078）
message CreatePlatformRootTeamRequest { string slug = 1; string display_name = 2; }
message CreateChildTeamRequest { string parent_team_id = 1; string slug = 2; string display_name = 3; }
message ListMyTeamsRequest { string parent_team_id = 1; bool roots_only = 2; int32 page_size = 3; string page_token = 4; }
message ListPlatformTeamsRequest { string parent_team_id = 1; bool roots_only = 2; string query = 3; int32 page_size = 4; string page_token = 5; }
message UpdateSettingsRequest { string team_id = 1; TeamSettings settings = 2; google.protobuf.FieldMask update_mask = 3; bool confirm_unsupported = 4; /* 0.4.0 */ }
message ClassImpact { int32 affected = 1; int32 unsupported = 2; repeated string sample_workspace_ids = 3; }   // 0.4.0（spec §5.11）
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
  TeamMove pending_move = 17;               // 0.4.0：以本 Team 为被移动对象的 PENDING 移动（可空）
}
enum TeamKind { TEAM_KIND_UNSPECIFIED = 0; ORGANIZATIONAL = 1; PERSONAL = 2; }
enum TeamStatus { TEAM_STATUS_UNSPECIFIED = 0; ACTIVE = 1; ARCHIVED = 2; DELETING = 3; DELETED = 4; }
enum ArchivedReason { ARCHIVED_REASON_UNSPECIFIED = 0; USER = 1; PARENT_ARCHIVED = 2; USER_DEACTIVATED = 3; }
message TeamTree { Team team = 1; repeated TeamTree children = 2; }
message ArchiveTeamResponse { Team team = 1; repeated string cascaded_team_ids = 2; }
// 0.4.0 删除 MoveTeamRequest（含"空 = 变为根"）；Team 移动见 SendTeam/ReceiveTeam
message TeamMove {
  string id = 1; string team_id = 2; string source_parent_team_id = 3; string target_parent_team_id = 4;
  TeamMoveStatus status = 5; string status_reason = 6; string requested_by = 7;
  google.protobuf.Timestamp requested_at = 8; google.protobuf.Timestamp expires_at = 9;
  string decided_by = 10; google.protobuf.Timestamp decided_at = 11;
}
enum TeamMoveStatus { TEAM_MOVE_STATUS_UNSPECIFIED = 0; TEAM_MOVE_PENDING = 1; TEAM_MOVE_ACCEPTED = 2; TEAM_MOVE_DECLINED = 3; TEAM_MOVE_CANCELLED = 4; TEAM_MOVE_EXPIRED = 5; }
message SendTeamRequest { string team_id = 1; string target_parent_team_id = 2; }
message ReceiveTeamRequest { string move_id = 1; }
message TeamMoveIdRequest { string move_id = 1; }
message ListIncomingTeamMovesRequest { string target_parent_team_id = 1; int32 page_size = 2; string page_token = 3; }
message ListTeamMovesResponse { repeated TeamMove moves = 1; string next_page_token = 2; }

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
  optional bool allow_background_activity = 11;   // 0.6.4（FR-WS-026，OQ-084，P2）：后台活动能力；上限语义为 false < true，子 ≤ 父有效 / 根 ≤ 平台上限；0.6.5：有效值在解析时逐级钳制（effective = min(override ?? parent_effective, parent_effective)），见 tenancy spec Quota Service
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
  reserved 14; /* 0.6.0 删除 default_workspace_template_id */ repeated string allowed_workspace_template_ids = 15;   // 0.5.0（ADR-0025，FR-TEN-008）：只能在平台已发布的模板中选择；继承只能收窄（FR-TEN-019）；写入时经 CatalogReader.WorkspaceTemplateStatus 校验非 DEPRECATED
  string default_workspace_template_ref = 16;          // 0.6.0：<slug>[@MAJOR[.MINOR[.PATCH]]]，模板须在有效允许列表内；写入时经 CatalogReader 校验
}
message TeamSettingsView { TeamSettings effective = 1; TeamSettings override = 2; map<string,string> inherited_from = 3; /* field → team_id|"platform" */ ClassImpact class_impact = 4; /* 0.4.0：仅 UpdateSettings 的响应 */ }
// 0.3.8 删除 enum IsolationLevel（0.3.7 已删除 DEDICATED_NODES，0.3.8 删除 DEDICATED_CLUSTER 后只剩 SHARED）
enum MemberRemovalPolicy { MEMBER_REMOVAL_POLICY_UNSPECIFIED = 0; STOP = 1; DELETE = 2; TRANSFER_TO_OWNER = 3; }
enum MemberInheritance { MEMBER_INHERITANCE_UNSPECIFIED = 0; INHERIT = 1; NONE = 2; }
```

REST 别名：`GET /api/v1/roles`、`POST|PATCH|DELETE /api/v1/admin/roles/{roleId}`、`GET|POST /api/v1/teams/{teamId}/members/{userId}/roles`、`DELETE /api/v1/teams/{teamId}/members/{userId}/roles/{roleId}`、`GET|POST /api/v1/admin/role-bindings`、`DELETE /api/v1/admin/role-bindings/{bindingId}`、`POST /api/v1/me/teams`（`CreateMyRootTeam`）、`POST /api/v1/admin/teams`（`CreatePlatformRootTeam`）、`GET /api/v1/me/teams`、`GET /api/v1/admin/teams`、`POST /api/v1/teams/{teamId}/children`、`GET /api/v1/teams/{teamId}/tree?maxDepth=`、`GET /api/v1/teams/{teamId}/ancestors`、`POST /api/v1/teams/{teamId}:send`、`GET /api/v1/teams/{teamId}/incoming-moves`、`POST /api/v1/team-moves/{moveId}:receive|:cancel|:decline`（0.4.0）、`GET /api/v1/teams/{teamId}/members?includeInherited=true`、`GET /api/v1/teams/{teamId}/members/{userId}/effective-role`、`PATCH /api/v1/teams/{teamId}/quota`、`GET /api/v1/teams/{teamId}/settings`、`GET /api/v1/admin/policies`。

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
    CountForReservation(ctx context.Context, tx db.Tx, subtreeTeamIDs []string, userID string) (QuotaUsage, error)   // 0.4.0（ARCH-074）：Team ID 列表由 tenancy 在已锁定祖先链的同一事务中给出，workspace 不读 teams
}
// 回调接口（0.4.0，spec §5.11，PR-055、REL-074）：由 tenancy 定义、workspace 实现；scm 的 UpdateProject 使用同一接口
type WorkspaceImpactReader interface {
    // 继承该设置（teamIDs 中的 Team 默认 class，或 projectID 的覆盖）的非删除工作空间数，及其所绑定 Cluster 的 Provider 不支持 newClassID 的数量
    ClassImpact(ctx context.Context, tx db.Tx, scope ClassImpactScope, newClassID string) (ClassImpactResult, error)
    // 0.6.0（ARCH-086）：修改默认模板引用或允许列表时，继承它的非删除工作空间数，及其中将因模板移出允许列表而不能再被选择、或新默认引用与其 class 不兼容的数量
    WorkspaceTemplateImpact(ctx context.Context, tx db.Tx, scope ClassImpactScope, change WorkspaceTemplateSettingChange) (ClassImpactResult, error)
}
type WorkspaceTemplateSettingChange struct { NewDefaultRef string; NewAllowedWorkspaceTemplateIDs []string }
type ClassImpactScope struct {
    TeamIDs   []string   // Team 默认 class 变更：该 Team 及继承该字段的子 Team
    ProjectID string     // Project 覆盖变更（与 TeamIDs 二选一）
}
type ClassImpactResult struct {
    Affected, Unsupported int
    SampleWorkspaceIDs    []string   // 至多 20 个，Unsupported 优先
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
    // 0.4.0（ARCH-074）：子树作用域的唯一构造者。在调用方事务中 FOR SHARE 根行后读取子树 Team ID（含根），返回 db.SubtreeScope(ids)；
    // 与 ReceiveTeam 的 FOR UPDATE 串行化，结果不含已移出子树的 Team；db 不读 teams 表
    SubtreeScope(ctx context.Context, tx db.Tx, rootTeamID string) (db.TenantScope, error)
}

// 租户作用域：0.3.6 起由 internal/core/db 提供（ADR-0020），tenancy 只是使用者：
//   db.TeamScope(teamID) / db.SubtreeScope(teamIDs)（只经 TeamTree.SubtreeScope 构造，0.4.0）/ db.GlobalScope(reason string, actor db.Actor)  // GlobalScope 产生审计 audit.global_scope.used

// 组映射：实现 iam 定义的回调接口 iam.MappingApplier（identity 在登录事务与目录同步的单用户事务中调用；spec §5.4）。
// 0.3.7（ARCH-043）：输入与结果类型 iam.MappingSyncInput / iam.MappingSyncResult / iam.GroupMapping / iam.PlatformRoleMapping / iam.MappingIssue
// 只在 identity interfaces §3 定义，tenancy 不再定义同名类型
type MappingSyncer interface {
    SyncMappedMemberships(ctx context.Context, tx db.Tx, in iam.MappingSyncInput) (iam.MappingSyncResult, error)
    RemoveProviderMappings(ctx context.Context, tx db.Tx, userID, providerID string) (iam.MappingSyncResult, error)   // 0.7.0：跨 realm 迁移（tenancy spec §5.4）
}

// 回调接口（tenancy 定义，ADR-0020 §3；0.3.7 补齐定义，ARCH-043）
type CatalogReader interface {   // 0.6.0 由 ClassCatalogReader 扩展并改名（ARCH-086，ADR-0020 补充 0.6.0）；workspace 实现，tenancy 与 scm 共用：设置与 Project 覆盖写入时校验
    ClassStatus(ctx context.Context, classIDs []string) (map[string]ClassStatus, error)   // 缺失的 ID 不出现在结果中
    WorkspaceTemplateStatus(ctx context.Context, workspaceTemplateIDs []string) (map[string]WorkspaceTemplateCatalogStatus, error)   // 0.6.0：status（ACTIVE|DEPRECATED）与最高 ACTIVE 版本
    WorkspaceTemplateParameterSpec(ctx context.Context, workspaceTemplateRef string) ([]WorkspaceTemplateParameterSpec, error)   // 0.6.0：按引用解析后的参数声明（含 overridableBy），供 Project 覆盖与 Team 设置校验参数
}
type WorkspaceTemplateCatalogStatus struct { Status string; LatestVersion string }
type WorkspaceTemplateParameterSpec struct { Name, Type, Default string; AllowedValues []string; OverridableBy []string /* PROJECT | REPO_CONFIG | WORKSPACE */ }
type ClusterBindingReader interface { // runtime 实现：Team 设置写入时校验 boundClusterIds 所列 Cluster 可用（只是调度范围的写入校验，0.3.8）；缺失或已退役的 Cluster 不出现在结果中
    BoundTeamIDs(ctx context.Context, clusterIDs []string) (map[string][]string, error)
}

// 0.3.8 删除 IsolationCommitments（用户裁决删除 dedicated-cluster；ADR-0003/0020 补充 0.3.8）；0.3.9 删除此处残留的方法片段

// 0.7.0 删除 PlatformRoleBindingReader（实现的 iam.PlatformRoleReader 随自动关联删除，ADR-0037）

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
    AllowBackgroundActivity    bool                // 0.6.4：取自有效配额（FR-WS-026），供 workspace 的不活动计时读取
    InheritedFrom              map[string]string   // 字段名 → 提供该值的 Team ID（或 "platform"）
}
```

## 3. 领域事件

| 事件 | payload | 消费者 |
|---|---|---|
| `tenancy.team.created` | `{teamId, slug, kind, ownerUserId, parentTeamId?, depth}` | observability |
| `tenancy.team.status.changed` | `{teamId, from, to, reason, cascadedFromTeamId?}` | workspace（持久游标消费者 `workspace.lifecycle`：ARCHIVED → 停止全部；DELETING → 删除全部，每个工作空间一个短事务，db spec §4.6）；对级联的每个子 Team 各发一条 |
| `tenancy.team.moved` | `{teamId, fromParentId, toParentId, affectedTeamIds[]}` | authz 缓存失效（广播读取者）、observability |
| `tenancy.team.move.sent` / `.cancelled` / `.declined` / `.expired`（0.4.0） | `{moveId, teamId, sourceParentTeamId, targetParentTeamId}` | 控制台与 SSE 推送（广播读取者）；接收成功只产生 `tenancy.team.moved` |
| `tenancy.membership.changed` | `{teamId, userId, from?, to?, source, sourceProviderId?, policy?, affectedSubtreeTeamIds[]}` | workspace（持久游标消费者 `workspace.lifecycle`：移除时按 policy 处理，仅直接成员）、authz 缓存失效（整棵子树，广播读取者）。撤销不由本事件触发：同一事务经 iam 的 `RevocationWriter` 写撤销条目（0.4.0） |
| `tenancy.role_binding.changed` | `{bindingId, userId, roleId, teamId?, change: GRANTED\|REVOKED, source, sourceProviderId?, affectedSubtreeTeamIds[]}` | authz 缓存失效（Team 绑定按子树；平台绑定按用户）、observability（平台作用域告警级审计）；撤销条目在同一事务经 `RevocationWriter` 写入（0.4.0）；本事件只用于缓存失效与审计（0.7.0 删除授予时经 iam `IdentityLinkGuard` 的停用，ADR-0037） |
| `tenancy.authz.changed`（0.3.6） | `{scope: USER\|USER_TEAM\|TEAM\|WORKSPACE, userId?, teamIds[], workspaceId?, issuedBefore, cause}` | 各副本授权缓存失效（广播读取者，db spec §4.3）。0.4.0（用户裁决 3）：不再是撤销条目的写入路径——撤销条目由产生本事件的同一事务经 iam 的 `RevocationWriter` 写入；`revocations` 的写入代码仍只在 iam 中 |
| `tenancy.role.changed` | `{roleId, epoch, change: CREATED\|UPDATED\|DELETED, removedPermissions[]}` | 所有副本重载角色目录并清空授权缓存（广播读取者）；`removedPermissions` 非空时同一事务经 `RevocationWriter` 为每个持有者写 `USER` 撤销条目（0.4.0） |
| `tenancy.quota.updated` | `{teamId, quota}` | — |
| `tenancy.settings.updated` | `{teamId, changedKeys[], affectedSubtreeTeamIds[]}` | workspace（重算 inactivity 计时，含继承该值的子 Team） |

## 4. 错误码

`TEAM_MOVE_PENDING`、`TEAM_MOVE_NOT_PENDING`、`TEAM_MOVE_EXPIRED`、`TEAM_MOVE_STALE`、`SETTING_CONFIRMATION_REQUIRED`（0.4.0）, `TEAM_SLUG_TAKEN`, `TEAM_SLUG_RESERVED`, `TEAM_CREATION_DISABLED`, `TEAM_NOT_ARCHIVED`, `TEAM_HAS_CHILDREN`, `TEAM_DEPTH_EXCEEDED`, `TEAM_CYCLE`, `PARENT_TEAM_NOT_ACTIVE`, `PERSONAL_TEAM_NO_CHILDREN`, `PERSONAL_TEAM_IMMUTABLE`, `LAST_OWNER`, `MEMBER_ALREADY_EXISTS`, `MEMBER_NOT_DIRECT`（试图移除/修改继承成员）, `MEMBERSHIP_MANAGED_BY_IDP`（试图修改/移除 IdP 映射产生的成员身份）, `INVITATION_EXPIRED`, `ROLE_ESCALATION_DENIED`（以直接成员身份降低继承基础角色）, `GRANT_EXCEEDS_GRANTOR`, `MEMBERSHIP_REQUIRED`, `ROLE_NOT_ASSIGNABLE`, `ROLE_SCOPE_MISMATCH`, `ROLE_IN_USE`, `ROLE_BUILTIN_IMMUTABLE`, `PERMISSION_NOT_DELEGABLE`, `CUSTOM_ROLE_LIMIT_EXCEEDED`, `ROLE_BINDING_MANAGED_BY_IDP`, `LAST_PLATFORM_ADMIN`, `TARGET_PRIVILEGE_EXCEEDS_ACTOR`（由 identity 返回，判定在 `GrantGuard`）, `QUOTA_EXCEEDED{scope: self|ancestor}`, `QUOTA_EXCEEDS_PLATFORM_LIMIT`, `QUOTA_EXCEEDS_PARENT_LIMIT`, `SETTING_EXCEEDS_PLATFORM_LIMIT`, `SETTING_EXCEEDS_PARENT_LIMIT`, `SETTING_NOT_SUBSET_OF_PARENT`, `SETTING_CLUSTER_NOT_AVAILABLE`（0.3.8）, `WORKSPACE_CLASS_NOT_ALLOWED`。0.3.7 删除 `SETTING_ISOLATION_CLASS_MISMATCH`（随 `dedicated-nodes` 删除）；0.3.8 删除 `SETTING_ISOLATION_CLUSTER_MISMATCH` 与 `ISOLATION_COMMITMENT_VIOLATION`（随 `dedicated-cluster` 删除）.
