# 子系统接口：身份与认证（identity）

| 项目 | 值 |
|---|---|
| 标题 | identity 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md), [ADR-0013](../../03-architecture/adr/ADR-0013-idp-one-way-sync.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md), [ADR-0037](../../03-architecture/adr/ADR-0037-realm-isolated-identity.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-096）：`RevocationReader.ReadFrom` 对外部位置超前只回退全量，注释由 proposed 改为 decided。
> 0.7.2 变更：`Principal` 增加 `Kind` 与 `Unrestricted`，`Scopes` 为空即无任何权限（所有者已批准的修复，修复任务 F2 已同步 Go 块，ADR-0017 补充 0.7.2 第 2、2a 条）；`RevocationKind` 的对应 proto 类型改为 `RevocationEvent.Kind`（OQ-089，所有者 2026-10-31 批准）；`RevocationReader.ReadFrom` 对外部位置（Gateway 的 `resume_token`）超前时只回退全量，不报告证据（proposed，OQ-096，ADR-0030 补充 0.7.2）。
> 0.7.0 变更（ADR-0037，身份按 realm 隔离）：删除 `UserService.BeginLinkIdentity`/`UnlinkIdentity`、`IdentityProvider.link_by_email`(7)/`email_authoritative`(15)（reserved）、`LinkMethod.MANUAL`/`AUTO_EMAIL`（reserved）、iam 的 `IdentityLinkGuard` 与回调接口 `PlatformRoleReader`、事件 `iam.identity.linked`/`unlinked`、错误码 `IAM_LINK_REQUIRES_MANUAL`/`IAM_LAST_IDENTITY`；新增 `UserAdminService.MigrateUserRealm`（`user.realm.migrate`）及消息、`User.realm`(15)/`qualified_username`(16)、`IdentityProvider.username_claim`(17)/`deleted_at`(18)、`LinkMethod.ADMIN`/`REALM_MIGRATION`、`ListUsersRequest.realm`、`MappingApplier.RemoveProviderMappings`、事件 `iam.user.realm_migrated`、错误码 `IAM_USERNAME_UNRESOLVABLE`、`IAM_REALM_*`；`DeleteIdentityProvider` 改为 realm 为空时软删除。
> 0.6.7 变更（ADR-0017 补充 0.6.7）：新增 `UserAdminService.CreateLocalUser`（`user.create`，不可委派）与 `CreateLocalUserRequest`/`CreateLocalUserResponse`、`ResetLocalPasswordResponse` 的链接字段；错误码 `IAM_LOCAL_PROVIDER_DISABLED`、`IAM_USERNAME_TAKEN`、`IAM_PRIMARY_EMAIL_TAKEN`；`iam.user.created` 的 `providerId` 对管理员创建为 local。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：`UpdateUserPrimaryEmailRequest.primary_email_trust`、`PrimaryEmailTrust`、`User.primary_email_trust = 13`（14 预留备用邮箱）、`Get/UpdateIdentitySettings`、`EmailVerifiedPolicy` 取值改为 `FOLLOW_IDP_CLAIM`/`ALWAYS_VERIFIED`/`NEVER_VERIFIED`，`IdentityProvider` 字段 16 reserved。
> 0.6.3 变更（ADR-0035、REL-100）：`Principal.SubjectRef` 删除 `GATEWAY` 取值；`revoke-sessions` 同事务撤销会话。
> 0.6.1 变更（所有者裁决 10、11）：`TokenIssuer.IssueTunnelToken` 删除（ADR-0031）；`ALL` 撤销条目只由管理员命令 `admin recovery revoke-sessions` 写入，世代变更不再自动写（ADR-0033）。
> 0.5.0 变更（所有者 issue #2/#4）：`TokenIssuer` 删除 `IssueInstanceToken`、增加 `IssueTunnelToken`（ADR-0024/0026）；`GatewayService.LookupSSHKey` 删除后，SSH 公钥只经 `SSHKeyService` 管理并由 workspace 下发到主容器（ADR-0026 决策 5）。
> 0.4.0 变更：每个 RPC 在定义行声明权限（ARCH-076）；`UpdateUserRequest` 删除残留的 `primary_email` 字段（字段号保留）；`IdentityProvider.email_verified_policy` 与插件消息的 `email_verified_present`（用户裁决 10，OQ-064）；新增 iam 的服务接口 `RevocationWriter` 与 `RevocationReader`，删除对 `tenancy.authz.changed` 的消费（用户裁决 3，ARCH-073、REL-065）。
> 0.3.9 变更：`UpdateUser` 拆出 `UpdateUserPrimaryEmail`（每个 RPC 一个权限，ARCH-068）；`User.primary_email_verified`（FR-IAM-015）；新增回调接口 `PlatformRoleReader`（ARCH-067）；`IdentityLinkGuard` 先锁定 `users` 行（REL-059）；补齐 `PrincipalType`、`AgentCredential`、`GatewayCredential`、`UserEvent`（ARCH-066）。
> 0.3.8 变更：新增 iam 的服务接口 `IdentityLinkGuard`（tenancy 在授予平台角色的事务内调用，ARCH-057）；`/auth/workspace-access` 删除 `DENY` 残留、处理器调用 gateway 模块的 `WorkspaceAccessIssuer`（ARCH-059 (5)、ARCH-062 (c)）；`iam.identity.linked` 载荷增加 `linkMethod`（PR-038）；会话 cookie 为 host-only 的 `__Host-` cookie（REL-049）。
> 0.3.7 变更：回调签名使用的映射类型、`AccessScope`、`UserStatusReader` 与 `BootstrapAdminGranter` 在本节定义（tenancy 删除同名类型，ADR-0020 补充 0.3.7，ARCH-043）；`Principal.SubjectRef` 删除 Supervisor 取值（ARCH-047）；`Identity.link_method`（REL-048）；`UserDirectory.VerifiedEmail` 供邮件通知解析收件人（FR-OBS-010）。
> 0.3.6 变更：本人相关 RPC 声明 IMPLICIT 权限 `self.manage`；`IdentityProvider.email_authoritative`、`DirectorySyncConfig.max_mapping_removal_ratio`、`SyncRunStatus.MAPPING_REMOVAL_HELD`、`User.suspension_source`；`ExternalIdentity`/`DirectoryEntry.groups_present`；`TokenIssuer` 改用 iam 自己的 `WorkspaceAccessClaims`（含 `scope`），不再引用 tenancy 类型；新增 iam 定义的回调接口（ADR-0020）；新错误码 `IAM_LINK_REQUIRES_MANUAL`；注销唯一 owner 返回 `LAST_OWNER`。
> 0.3.3 变更（ADR-0017）：UserAdminService 每个 RPC 声明具体 `user.*` 权限，删除 `GrantPlatformRole` 门面（平台角色只经 tenancy `RoleBindingService`），新增 `UpdateUser`；IdP 管理 RPC 声明 `idp.*` 权限；`GroupMapping` 增加 `additional_roles`，新增 `platform_role_mappings`；`TokenIssuer` 改用 `AccessSnapshot`；新增错误码。

## 1. 公共 HTTP 端点（非 Connect，浏览器重定向流）

| 方法 | 路径 | 说明 | 认证 |
|---|---|---|---|
| GET | `/auth/providers` | 列出启用且健康的 IdP（登录页用） | 无 |
| GET | `/auth/login/{providerId}?redirect_to=` | 开始登录；重定向流返回 302；凭据流返回表单描述 | 无 |
| POST | `/auth/login/{providerId}` | 凭据流提交（local/LDAP）：`{username, password, otp?}`；`providerId = local` 时 `username` 按用户名或邮箱只在 local realm 内解析（0.7.0） | 无（限流） |
| GET | `/auth/callback/{providerId}` | IdP 回调 | 无 |
| POST | `/auth/refresh` | 用 refresh cookie 换新 access | refresh cookie |
| POST | `/auth/logout` | 撤销当前 session；清 cookie；若 IdP 支持 RP-initiated logout 则 302 | session |
| GET | `/auth/workspace-access?ws={wsId}&redirect={url}` | 处理器调用 gateway 模块的 `WorkspaceAccessIssuer`（0.3.8）：按 tenancy `WorkspaceAccessScope` 签发 `scope=full` 或 `team-ports` 的工作空间访问 token 并 302 到 Gateway 回调（ADR-0005、ADR-0017 补充 0.3.6 §B），`ErrWorkspaceAccessDenied` 时 403；`redirect` 主机必须是该工作空间所绑定 Shard 的工作空间主机（ADR-0011），否则 400 | session（`__Host-idk_session`） |
| GET | `/.well-known/jwks.json` | 签名公钥集 | 无 |
| GET | `/.well-known/openid-configuration` | （P2）平台自身作为 OIDC Provider 供第三方工具 | 无 |

## 2. Connect/gRPC 服务 `idekube.iam.v1`

```protobuf
syntax = "proto3";
package idekube.iam.v1;

service UserService {   // 只作用于调用者本人（ADR-0017 补充 §E）；0.4.0 起权限写在每个 RPC 的定义行（ARCH-076）
  rpc GetSelf(GetSelfRequest) returns (User);                                          // perm: self.manage
  rpc UpdateSelf(UpdateSelfRequest) returns (User);                                    // perm: self.manage
  rpc ListIdentities(ListIdentitiesRequest) returns (ListIdentitiesResponse);          // perm: self.manage ; 0.7.0：恰返回本人唯一的 Identity
  // 0.7.0 删除 BeginLinkIdentity / UnlinkIdentity（ADR-0037：不同 realm 之间不做关联，每个用户只有一个 Identity）
  rpc ListSessions(ListSessionsRequest) returns (ListSessionsResponse);                // perm: self.manage
  rpc RevokeSession(RevokeSessionRequest) returns (google.protobuf.Empty);             // perm: self.manage
  rpc ChangePassword(ChangePasswordRequest) returns (google.protobuf.Empty);           // perm: self.manage ; local only
}

service TokenService {
  rpc CreatePersonalAccessToken(CreatePATRequest) returns (CreatePATResponse);        // perm: self.manage ; 明文 token 仅此一次
  rpc ListPersonalAccessTokens(ListPATRequest) returns (ListPATResponse);             // perm: self.manage
  rpc RevokePersonalAccessToken(RevokePATRequest) returns (google.protobuf.Empty);    // perm: self.manage
}

service SSHKeyService {
  rpc AddSSHKey(AddSSHKeyRequest) returns (SSHPublicKey);                             // perm: self.manage
  rpc ListSSHKeys(ListSSHKeysRequest) returns (ListSSHKeysResponse);                  // perm: self.manage
  rpc DeleteSSHKey(DeleteSSHKeyRequest) returns (google.protobuf.Empty);              // perm: self.manage
}

// 平台管理（权限见 FR-TEN-020；非 platform-admin 的写操作经 tenancy GrantGuard.CheckTarget 执行目标规则 → TARGET_PRIVILEGE_EXCEEDS_ACTOR）
// 平台角色的授予/撤销不在此服务：见 tenancy RoleBindingService（perm: role.assign）
service UserAdminService {
  rpc ListUsers(ListUsersRequest) returns (ListUsersResponse);              // perm: user.read; 过滤: status, query（匹配 username、限定用户名 username@realm 与邮箱）, teamId, realm（0.7.0）
  rpc GetUser(GetUserRequest) returns (User);                               // perm: user.read
  rpc CreateLocalUser(CreateLocalUserRequest) returns (CreateLocalUserResponse); // 0.6.7（ADR-0017 补充 0.6.7）: perm: user.create（不可委派, 仅 platform-admin）; 同一事务写 User、local Identity、空 password_hash 的 local_credentials、个人 Team、outbox iam.user.created、审计 user.created{method=ADMIN_LOCAL}; local 未启用 → FAILED_PRECONDITION/IAM_LOCAL_PROVIDER_DISABLED; 0.7.0：只在 local realm 创建，username 或 primary_email（不区分大小写）已被 local realm 的非 DEACTIVATED 用户使用 → ALREADY_EXISTS/IAM_USERNAME_TAKEN | IAM_PRIMARY_EMAIL_TAKEN
  rpc UpdateUser(UpdateUserRequest) returns (User);                         // perm: user.update ; update_mask 只能含 display_name、avatar_url（0.3.9：primary_email 移到独立 RPC，ARCH-068）
  rpc UpdateUserPrimaryEmail(UpdateUserPrimaryEmailRequest) returns (User); // 0.3.9 自 UpdateUser 拆出：perm: user.email.update（不可委派, 仅 platform-admin）; 0.6.3（OQ-040 decided，PR-075）：可写入任意邮箱，只改 primary_email、不改任何 Identity 的邮箱；响应的 primary_email_verified 按 FR-IAM-015 派生，未验证时响应带提示"邮件通知将不可达"；删除 IAM_PRIMARY_EMAIL_NOT_LINKED
  rpc SuspendUser(SuspendUserRequest) returns (User);                       // perm: user.suspend; reason 必填; LAST_PLATFORM_ADMIN
  rpc UnsuspendUser(UnsuspendUserRequest) returns (User);                   // perm: user.suspend
  rpc DeactivateUser(DeactivateUserRequest) returns (User);                 // perm: user.deactivate; LAST_PLATFORM_ADMIN; 唯一 owner → FAILED_PRECONDITION/LAST_OWNER, details.teamIds 列出受影响 Team（0.3.6，PR-021）
  rpc RevokeAllSessions(RevokeAllSessionsRequest) returns (google.protobuf.Empty); // perm: user.session.revoke
  rpc ResetLocalPassword(ResetLocalPasswordRequest) returns (ResetLocalPasswordResponse); // perm: user.password.reset (不可委派, 仅 platform-admin); 返回一次性链接
  rpc MigrateUserRealm(MigrateUserRealmRequest) returns (MigrateUserRealmResponse); // 0.7.0（ADR-0037 决策 7/8）: perm: user.realm.migrate（不可委派; platform-admin 与 MANUAL 来源的 platform-user-admin; 非 platform-admin 受目标规则 TARGET_PRIVILEGE_EXCEEDS_ACTOR）; 原地改挂, 单一事务; 本人 → FAILED_PRECONDITION/IAM_REALM_MIGRATION_SELF; DEACTIVATED → FAILED_PRECONDITION/IAM_USER_DEACTIVATED; 目标 realm 不存在或已删除 → NOT_FOUND/IAM_REALM_NOT_FOUND; local 未启用 → FAILED_PRECONDITION/IAM_LOCAL_PROVIDER_DISABLED; 外部目标缺 target_subject 或 local 目标给出 target_subject → INVALID_ARGUMENT; 目标 realm 中 username / primary_email 已被占用 → ALREADY_EXISTS/IAM_USERNAME_TAKEN | IAM_PRIMARY_EMAIL_TAKEN; (target_realm, target_subject) 已绑定 → ALREADY_EXISTS/IAM_REALM_MIGRATION_IDENTITY_TAKEN（details.userId）; 已在目标 realm 且 Identity 与 username 一致 → 成功, already_migrated=true, 无写入; 已在目标 realm 但不一致 → FAILED_PRECONDITION/IAM_REALM_MIGRATION_SAME_REALM; 审计 user.realm.migrated（告警级）, outbox iam.user.realm_migrated
}
message MigrateUserRealmRequest { string user_id = 1; string target_realm = 2; string target_subject = 3; /* 外部 realm 必填；local 必须为空 */ string target_username = 4; /* 空 = 保留当前 username */ string reason = 5; /* 必填，记入审计 */ }
message MigrateUserRealmResponse { User user = 1; bool already_migrated = 2;
  string password_setup_url = 3; google.protobuf.Timestamp password_setup_expires_at = 4; /* 仅目标为 local 且本次实际迁移时返回；一次性，不进入幂等缓存；丢失后由 platform-admin ResetLocalPassword 重新生成 */
  int32 revoked_sessions = 5; int32 revoked_personal_access_tokens = 6; int32 removed_mapped_memberships = 7; int32 removed_mapped_role_bindings = 8; }
message CreateLocalUserRequest { string username = 1; string primary_email = 2; PrimaryEmailTrust primary_email_trust = 3; /* UNSPECIFIED 按 UNSET；控制台默认显式发送 TRUSTED */ string display_name = 4; }
message CreateLocalUserResponse { User user = 1; string password_setup_url = 2; /* 一次性，与 ResetLocalPassword 同一机制，有效期 identity.local.passwordLinkTTL；不返回也不接受初始密码 */ google.protobuf.Timestamp password_setup_expires_at = 3; }
message ResetLocalPasswordRequest { string user_id = 1; }
message ResetLocalPasswordResponse { string password_setup_url = 1; google.protobuf.Timestamp password_setup_expires_at = 2; }   // 0.6.7 补齐消息定义：与 CreateLocalUserResponse 同一链接机制
message UpdateUserRequest { string user_id = 1; string display_name = 2; string avatar_url = 3; reserved 4; /* 0.4.0 删除 primary_email：经 UpdateUserPrimaryEmail */ google.protobuf.FieldMask update_mask = 5; }
message UpdateUserPrimaryEmailRequest { string user_id = 1; optional string primary_email = 2; optional PrimaryEmailTrust primary_email_trust = 3; /* 0.6.6：只改邮箱不给信任 → UNSET；审计 user.primary_email.updated */ }
enum PrimaryEmailTrust { PRIMARY_EMAIL_TRUST_UNSPECIFIED = 0; /* = UNSET */ UNSET = 1; TRUSTED = 2; UNTRUSTED = 3; }   // 0.6.6（FR-IAM-015）：管理员设置，三级判定的第一级
message IdentitySettings { EmailVerifiedPolicy email_verified_policy = 1; google.protobuf.Timestamp updated_at = 2; }   // 0.6.6：平台单例
message GetIdentitySettingsRequest {}
message UpdateIdentitySettingsRequest { EmailVerifiedPolicy email_verified_policy = 1; }

service IdentityProviderAdminService {
  rpc ListIdentityProviders(ListIdPRequest) returns (ListIdPResponse);      // perm: idp.read
  rpc CreateIdentityProvider(CreateIdPRequest) returns (IdentityProvider);  // perm: idp.manage（不可委派，信任锚）; 调用插件 ValidateConfig; 校验映射 (见 GroupMapping / PlatformRoleMapping)，并经回调接口 TargetGuard.CheckMappingGrant 执行授予上界（0.3.6）; 0.7.0：id 即 realm slug（DNS label 1~32 字符，不可变；local 保留 → INVALID_ARGUMENT；与现有或已删除 IdP 重复 → ALREADY_EXISTS/IAM_REALM_SLUG_TAKEN）; username_claim 空 = preferred_username
  rpc UpdateIdentityProvider(UpdateIdPRequest) returns (IdentityProvider);  // perm: idp.manage; 同上（id 不可修改）; username_claim 的修改只影响之后新建的用户
  rpc GetIdentitySettings(GetIdentitySettingsRequest) returns (IdentitySettings);     // 0.6.6: perm: idp.read
  rpc UpdateIdentitySettings(UpdateIdentitySettingsRequest) returns (IdentitySettings); // 0.6.6（ADR-0017 补充 0.6.6）: perm: idp.manage（信任锚，不可委派）; 提交即生效; 审计 identity.settings.updated 含新旧值
  rpc DeleteIdentityProvider(DeleteIdPRequest) returns (google.protobuf.Empty); // perm: idp.manage; 0.7.0（ADR-0037 决策 9）：该 realm 仍有非 DEACTIVATED 用户 → FAILED_PRECONDITION/IAM_REALM_NOT_EMPTY（details.userCount；先迁移或注销）; 否则软删除（deleted_at，slug 不复用）; local 不可删除
  rpc TestIdentityProvider(TestIdPRequest) returns (TestIdPResponse);        // perm: idp.manage; discovery/bind 测试
  rpc TriggerDirectorySync(TriggerDirectorySyncRequest) returns (DirectorySyncRun);          // perm: idp.sync; 已有运行: FAILED_PRECONDITION/IAM_DIRECTORY_SYNC_IN_PROGRESS
  rpc ListDirectorySyncRuns(ListDirectorySyncRunsRequest) returns (ListDirectorySyncRunsResponse); // perm: idp.read
  rpc ConfirmDirectoryDeprovision(ConfirmDirectoryDeprovisionRequest) returns (DirectorySyncRun); // perm: idp.sync; 对 DEPROVISION_HELD 或 MAPPING_REMOVAL_HELD 的运行（以及登录时移除的暂停）；reason 必填；审计
}

message User {
  string id = 1; string username = 2; string primary_email = 3; string display_name = 4;
  string avatar_url = 5; UserStatus status = 6; string personal_team_id = 7;
  google.protobuf.Timestamp created_at = 8; google.protobuf.Timestamp last_login_at = 9;
  repeated string platform_roles = 10;   // 平台角色 slug（来自 tenancy RoleBinding，含来源为 IDP_MAPPING 且当前生效的）
  SuspensionSource suspension_source = 11; // 0.3.6
  bool primary_email_verified = 12;          // 0.3.9（FR-IAM-015）：派生，primaryEmail 是否为已验证邮箱；false 时控制台标示"邮件通知不可达"；0.6.6 按三级判定
  PrimaryEmailTrust primary_email_trust = 13; // 0.6.6（FR-IAM-015）：管理员的信任设置
  // 预留（不实现，MS-01~MS-03 之外）：字段号 14 留给 repeated BackupEmail backup_emails（备用邮箱，须经邮件验证才可用，ADR-0017 补充 0.6.6）
  string realm = 15;              // 0.7.0（ADR-0037）：所属 realm slug（IdP id；local 为 "local"）
  string qualified_username = 16; // 0.7.0：派生，`username@realm`，全局用户标识的唯一写法（显示与搜索用）
}
enum SuspensionSource { SUSPENSION_SOURCE_UNSPECIFIED = 0; SUSPENSION_MANUAL = 1; SUSPENSION_IDP_DEPROVISIONED = 2; }
enum UserStatus { USER_STATUS_UNSPECIFIED = 0; ACTIVE = 1; SUSPENDED = 2; DEACTIVATED = 3; }

message Identity { string id = 1; string provider_id = 2; string subject = 3; string email = 4; bool email_verified = 5; /* 0.6.4：外部 IdP 按当前策略派生 */ google.protobuf.Timestamp last_used_at = 6;
  IdentityStatus status = 7; repeated string groups = 8; google.protobuf.Timestamp last_synced_at = 9;
  LinkMethod link_method = 10; string status_reason = 11; /* 如 IdpDeprovisioned；0.7.0 删除 RelinkRequired */ }
enum IdentityStatus { IDENTITY_STATUS_UNSPECIFIED = 0; IDENTITY_ACTIVE = 1; IDENTITY_DISABLED = 2; }
enum LinkMethod { LINK_METHOD_UNSPECIFIED = 0; JIT = 1; reserved 2, 3; reserved "MANUAL", "AUTO_EMAIL"; /* 0.7.0 删除（ADR-0037）*/ ADMIN = 4; /* CreateLocalUser、bootstrap admin */ REALM_MIGRATION = 5; }

message CreatePATRequest { string name = 1; repeated string scopes = 2; google.protobuf.Timestamp expires_at = 3; }
message CreatePATResponse { PersonalAccessToken token = 1; string plaintext = 2; }

message IdentityProvider {
  string id = 1; string type = 2; string display_name = 3; bool enabled = 4; int32 order = 5;
  google.protobuf.Struct config = 6;         // 机密字段返回时脱敏为 "***"
  reserved 7; /* 0.7.0 删除 link_by_email（ADR-0037）*/ bool allow_signup = 8; repeated string allowed_email_domains = 9;
  repeated GroupMapping group_mappings = 10; HealthStatus health = 11;
  DirectorySyncConfig directory_sync = 12;   // 仅当插件 supports_directory_sync
  google.protobuf.Duration session_max_age = 13; // 空 = 全局 refreshAbsoluteTTL
  repeated PlatformRoleMapping platform_role_mappings = 14; // P2; 仅当静态配置 identity.groupMapping.allowPlatformRoles=true 时可写 (否则 FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED)
  reserved 15;                               // 0.7.0 删除 email_authoritative（ADR-0037）
  reserved 16;                               // 0.6.6 删除 email_verified_policy：改为全局 IdentitySettings（ADR-0017 补充 0.6.6）
  string username_claim = 17;                // 0.7.0（ADR-0037 决策 5）：JIT 用户名来源声明名，空 = "preferred_username"；local 不适用
  google.protobuf.Timestamp deleted_at = 18; // 0.7.0：软删除时间（列表默认不返回已删除者）
}
enum EmailVerifiedPolicy {                  // 0.6.6：全局（IdentitySettings），"是否信任 OIDC"
  EMAIL_VERIFIED_POLICY_UNSPECIFIED = 0;   // 按 FOLLOW_IDP_CLAIM 处理
  FOLLOW_IDP_CLAIM = 1;                    // 默认（原 EXPLICIT_FALSE_UNVERIFIED 的语义）：显式 email_verified=false → 未验证；true、未返回该声明或无此概念 → 已验证
  reserved 2;                              // 0.6.6 删除 REQUIRE_VERIFIED_CLAIM
  ALWAYS_VERIFIED = 3;                     // 信任：一律已验证
  NEVER_VERIFIED = 4;                      // 0.6.6：不信任：一律未验证（可由管理员按用户设为 TRUSTED）
}
message GroupMapping { string group = 1; string team_slug = 2; string role = 3; /* 基础角色: admin | member | auditor；owner → INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED */
  repeated string additional_roles = 4; /* P2; TEAM 作用域非基础角色 slug；否则 IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED */ }
message PlatformRoleMapping { string group = 1; string role = 2; /* PLATFORM 作用域角色 slug；platform-admin、含 role.assign / role.manage 或含任何不可委派权限 → INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED (OQ-039；0.3.6 扩展) */ }
message DirectorySyncConfig { bool enabled = 1; google.protobuf.Duration interval = 2; double max_deprovision_ratio = 3; double max_mapping_removal_ratio = 4; /* 0.3.6 */ }
message DirectorySyncRun {
  string id = 1; string provider_id = 2; SyncTrigger trigger = 3; SyncRunStatus status = 4;
  google.protobuf.Timestamp started_at = 5; google.protobuf.Timestamp finished_at = 6;
  int32 entries_seen = 7; int32 identities_updated = 8; int32 memberships_changed = 9; int32 conflicts = 10;
  int32 deprovision_candidates = 11; int32 deprovisioned = 12; string error = 13;
  int32 mapping_removal_candidates = 14;   // 0.3.6
}
enum SyncTrigger { SYNC_TRIGGER_UNSPECIFIED = 0; SCHEDULED = 1; MANUAL = 2; }
enum SyncRunStatus { SYNC_RUN_STATUS_UNSPECIFIED = 0; SYNC_RUNNING = 1; SYNC_SUCCEEDED = 2; SYNC_FAILED = 3; DEPROVISION_HELD = 4; MAPPING_REMOVAL_HELD = 5; /* 0.3.6 */ }
```

REST 别名示例：`GET /api/v1/users/me`、`POST /api/v1/tokens`、`GET /api/v1/admin/users?status=ACTIVE&realm=corp-oidc`、`POST /api/v1/admin/users/{id}:migrate-realm`（0.7.0）、`POST /api/v1/admin/identity-providers`、`POST /api/v1/admin/identity-providers/{id}:sync`、`GET /api/v1/admin/identity-providers/{id}/sync-runs`、`POST /api/v1/admin/identity-providers/{id}/sync-runs/{runId}:confirm-deprovision`。

## 3. 内部接口（供其他子系统，Go 接口，同进程）

```go
// 0.3.9（ARCH-066）：值类型
type PrincipalType string
const (
    PrincipalUser      PrincipalType = "USER"
    PrincipalService   PrincipalType = "SERVICE"
    PrincipalAnonymous PrincipalType = "ANONYMOUS"
)
type AgentCredential struct {
    ShardID, Token string   // Token 只在签发响应中出现一次，库中只存哈希
    Generation      int64
    ExpiresAt       time.Time
}
// 0.6.3 删除 GatewayCredential：Gateway 的身份改为 Shard CA 签发的证书（ADR-0035）
type UserEvent struct {
    UserID         string
    Kind           string       // created | status_changed
    Status         UserStatus
    SuspensionSource SuspensionSource
    At             time.Time
}
type PrincipalResolver interface {
    // 从 HTTP 请求解析 Principal；未认证返回 Anonymous，不报错
    Resolve(ctx context.Context, r *http.Request) (Principal, error)
}
type Principal struct {
    Type      PrincipalType // USER | SERVICE | ANONYMOUS
    Kind      idekube.Principal // 0.7.2：服务身份的凭据种类，即 service 以 (idekube.service_authz).principal 声明的取值；中间件只接受与所调用 service 声明一致者；用户为 PRINCIPAL_UNSPECIFIED
    ID        string        // userId 或 serviceIdentityId
    SessionID string
    Unrestricted bool       // 0.7.2：会话为 true：持有用户的全部权限，此时 Scopes 必须为空
    Scopes    []string      // Unrestricted 为 false 时限定可用的权限（PAT）；为空即不持有任何权限（含 IMPLICIT 权限）
    Status    UserStatus
    SubjectRef string       // 服务身份: AGENT → shardId（0.3.4，ADR-0018）（0.6.3 删除 GATEWAY 取值：Gateway 不持有控制面服务身份，ADR-0035；0.3.7 删除 SUPERVISOR 取值：Supervisor 不持有控制面服务身份，ARCH-047）
}

type TokenIssuer interface {
    IssueWorkspaceAccessToken(ctx, p Principal, ws WorkspaceRef, claims WorkspaceAccessClaims, ttl time.Duration) (string, error) // claims 见 gateway/interfaces.md §4；0.3.6 起不引用 tenancy 类型（ADR-0020）
    // 0.5.0 删除 IssueInstanceToken；0.6.3：容器访问令牌由 Agent 生成（ADR-0035 决策 3），不经 iam
    // 0.6.1 删除 IssueTunnelToken（tunnel 模式删除，ADR-0031）
    IssueAgentCredential(ctx, shardID string) (AgentCredential, error)    // 0.3.4：subjectRef = shardId（ADR-0018）
    RotateAgentCredential(ctx, shardID string) (AgentCredential, error)
    // 0.6.3 删除 IssueGatewayCredential / RotateGatewayCredential（ADR-0035）
}

type WorkspaceRef struct { WorkspaceID, TeamID, OwnerUserID string }   // iam 自己的值类型（0.3.7 写明，ADR-0020：iam 不引用 workspace 类型）
type WorkspaceAccessClaims struct { Roles []string; Own, Any bool; Scope AccessScope }
type AccessScope int   // 0.3.7：唯一定义（tenancy 的 WorkspaceAccessDecider 返回此类型，拒绝以 error 表示）
const ( AccessScopeFull AccessScope = iota + 1; AccessScopeTeamPorts )

// 回调接口：由 iam 定义并调用，tenancy 实现，组装层注入（ADR-0020）
type MappingApplier interface {
    SyncMappedMemberships(ctx context.Context, tx db.Tx, in MappingSyncInput) (MappingSyncResult, error)
    // 0.7.0（ADR-0037 决策 7.4）：跨 realm 迁移在调用方事务内删除该用户 source=IDP_MAPPING 且 sourceProviderId=providerID 的成员身份与角色绑定；
    // 不受 RemovalAllowed 安全阀约束（管理员显式操作）；DELETE 策略按 STOP；撤销条目同事务写入
    RemoveProviderMappings(ctx context.Context, tx db.Tx, userID, providerID string) (MappingSyncResult, error)
}
// 回调签名中的值类型归发起方 iam（0.3.7，ARCH-043；tenancy 直接使用，不另行定义）
type MappingSyncInput struct {
    UserID, ProviderID   string
    Groups               []string
    GroupsPresent        bool                    // IdP 未返回组声明时为 false → 不删除任何映射行（INV-TEN-018）
    RemovalAllowed       bool                    // 移除超过安全阀时为 false（ADR-0013 补充 0.3.6）
    TeamMappings         []GroupMapping
    PlatformRoleMappings []PlatformRoleMapping   // 仅在 allowPlatformRoles=true 时非空
}
type GroupMapping struct { Group, TeamSlug, Role string; AdditionalRoles []string }
type PlatformRoleMapping struct { Group, Role string }
type MappingIssue struct { TeamSlug, Reason string }
type MappingSyncResult struct { Added, Updated, Removed, BindingsAdded, BindingsRemoved, RemovalsHeld int; Conflicts, Skipped []MappingIssue }
type BootstrapAdminGranter interface { GrantBootstrapAdmin(ctx context.Context, tx db.Tx, userID string) error }   // 回调接口，tenancy 实现（ADR-0020 §3）
type TargetGuard interface {
    CheckTarget(ctx context.Context, actor Principal, targetUserID string) error
    CheckMappingGrant(ctx context.Context, actor Principal, teamMappings []GroupMapping, platformRoleMappings []PlatformRoleMapping) error
}
type PlatformAdminGuard interface { EnsureNotLastPlatformAdmin(ctx context.Context, tx db.Tx, affectedUserID string) error }
type PersonalTeamProvisioner interface { CreatePersonalTeam(ctx context.Context, tx db.Tx, userID string) (teamID string, err error) }
type SoleOwnerChecker interface { SoleOwnerTeams(ctx context.Context, tx db.Tx, userID string) ([]string, error) }   // 注销守卫（PR-021）

// iam 对外的只读服务接口（非回调；tenancy 与 observability 服务部分向下调用，ADR-0020 补充 0.3.7）
type UserStatusReader interface { Status(ctx context.Context, userID string) (UserStatus, error) }
// 0.7.0 删除 IdentityLinkGuard（0.3.8 引入）：跨身份源自动关联删除后，tenancy 授予平台角色时不再调用 iam（ADR-0037）
type UserDirectory interface {
    // 已验证邮箱 = primary_email_verified 为 true 时的 primaryEmail（FR-IAM-015 三级判定：primary_email_trust > IdentitySettings.email_verified_policy > IdP 声明）；否则 ok=false（FR-OBS-010）
    VerifiedEmail(ctx context.Context, userID string) (email string, ok bool, err error)
}

type UserLifecycle interface {
    // 事件: iam.user.created / iam.user.status.changed
    Subscribe(handler func(evt UserEvent))
}
// 0.4.0（用户裁决 3，ARCH-073、REL-065）：iam 的服务接口（非回调）。tenancy 在授权相关事件的同一事务中调用（L2 → L1 向下）；
// iam 自身的会话撤销、挂起/注销与跨 realm 迁移也经它写入（0.7.0 删除 DisableAutoLinked）。revocations 的写入代码只在 iam 中。
type RevocationKind string   // SESSION | PAT | USER | USER_TEAM | TEAM | WORKSPACE | ALL（0.6.0）（与 gateway proto 的 RevocationEvent.Kind 一一对应；0.7.2 由顶层 RevocationKind 移入，OQ-089）
type RevocationEntry struct {
    Kind         RevocationKind
    Ref, Ref2    string        // Ref2 只用于 USER_TEAM（teamId）
    IssuedBefore time.Time
    ID           string        // 0.6.0：回灌时保留原条目 ID 以去重
}
type RevocationWriter interface {
    Write(ctx context.Context, tx db.Tx, entries []RevocationEntry) error   // 插入 revocations；txid 由列默认值取本事务号
}
// 撤销的增量读取（server 的撤销缓存与 GatewayService.WatchRevocations 的实现使用）：位置为 (generation, txid, id)，只读旧世代或提交水位以下的行（db.WatermarkPredicate，0.6.0）
type RevocationReader interface {
    ReadFrom(ctx context.Context, pos db.OutboxPosition, max int) (entries []RevocationEntry, last db.OutboxPosition, err error)   // pos 早于保留期 → db.ErrPositionExpired，调用方全量重载；0.7.2 提出、0.7.3 decided（OQ-096）：超前的处理与 db 的 OutboxCursor.ReadFrom 相同——外部位置（pos.External）只回退全量，平台自持的位置报告 POSITION_AHEAD
    Snapshot(ctx context.Context) (entries []RevocationEntry, at db.OutboxPosition, err error)   // 保留期内的全量与其对应位置（同一快照）
}
// 0.6.0（ADR-0030 决策 4）：撤销回灌。只在世代变更后的 db.recovery.reapplyWindow 内接受；只接受撤销类种类（不含 ALL）、以 ID 去重、revoked_at 不早于恢复点估计减 2 个心跳间隔；
// PAT/SESSION 同时把对应 PAT 或会话置为已撤销；USER/USER_TEAM/TEAM 的条目写入恢复报告的"需复核的主体"；每条写审计 iam.revocation.reapplied
type RevocationReapplier interface {
    Reapply(ctx context.Context, source string /* gateway:<shardId>/<replica> | server:<replica> */, entries []RevocationEntry) (accepted, duplicates, rejected int, err error)
}
// 0.6.1（ADR-0033）：iam 不再实现 db.GenerationChangeHook；ALL 撤销条目只由平台侧运维子命令 admin recovery revoke-sessions（或 begin --revoke-sessions）经 RevocationWriter 写入；0.6.3（REL-100）：同一事务中把 created_at < issued_before 的未撤销会话置 revoked_at，refresh 因此不依赖 ALL 条目的保留期
// 0.7.0 删除回调接口 PlatformRoleReader（0.3.9 引入，只用于自动关联判定，ADR-0037）
```

## 4. 插件接口 `idekube.plugin.identity.v1`（ADR-0002）

```protobuf
package idekube.plugin.identity.v1;

service IdentityProvider {
  rpc Describe(google.protobuf.Empty) returns (ProviderDescriptor);
  rpc ValidateConfig(ValidateConfigRequest) returns (ValidateConfigResponse);
  rpc BeginAuth(BeginAuthRequest) returns (BeginAuthResponse);
  rpc CompleteAuth(CompleteAuthRequest) returns (CompleteAuthResponse);
  rpc Logout(LogoutRequest) returns (LogoutResponse);            // 可选: 返回 IdP 端登出 URL
  rpc Health(google.protobuf.Empty) returns (HealthResponse);
  rpc ListDirectory(ListDirectoryRequest) returns (stream DirectoryEntry); // 可选（interface 1.1）；仅 supports_directory_sync=true 时被调用
}

message ProviderDescriptor {
  string type = 1;                      // "oidc" | "ldap" | "saml" | ...
  string display_name = 2;
  Flow flow = 3;                        // REDIRECT | CREDENTIALS
  bool supports_groups = 4;
  bool supports_logout = 5;
  string config_json_schema = 6;
  repeated string supported_interface_versions = 7; // ["1.0", "1.1"]
  bool supports_directory_sync = 8;                 // 1.1 新增
}
enum Flow { FLOW_UNSPECIFIED = 0; REDIRECT = 1; CREDENTIALS = 2; }

message BeginAuthRequest { string provider_id = 1; google.protobuf.Struct config = 2; string callback_url = 3; string state = 4; string nonce = 5; string pkce_challenge = 6; }
message BeginAuthResponse { oneof result { string redirect_url = 1; CredentialForm form = 2; } }
message CredentialForm { repeated FormField fields = 1; }   // 如 username/password/otp
message CompleteAuthRequest {
  string provider_id = 1; google.protobuf.Struct config = 2; string state = 3; string nonce = 4; string pkce_verifier = 5;
  oneof input { google.protobuf.Struct callback_params = 6; google.protobuf.Struct credentials = 7; }
}
message CompleteAuthResponse { ExternalIdentity identity = 1; }
message ExternalIdentity {
  string subject = 1; string email = 2; bool email_verified = 3; string display_name = 4; string avatar_url = 5;
  repeated string groups = 6; google.protobuf.Struct raw_claims = 7; repeated string amr = 8;
  google.protobuf.Timestamp auth_time = 9;
  bool groups_present = 10;             // 0.3.6：IdP 是否返回了组声明；false 时宿主不移除任何映射行（INV-TEN-018）
  bool email_verified_present = 11;     // 0.4.0：IdP 是否返回了 email_verified 声明（FR-IAM-015）
}
message ListDirectoryRequest { string provider_id = 1; google.protobuf.Struct config = 2; }
message DirectoryEntry {
  string subject = 1;                   // 与 ExternalIdentity.subject 同一命名空间
  string email = 2; bool email_verified = 3; string display_name = 4;
  repeated string groups = 5;
  bool disabled = 6;                    // IdP 中已禁用
  bool groups_present = 7;              // 0.3.6
  bool email_verified_present = 8;      // 0.4.0（同 ExternalIdentity）
}
```

**契约**：
- 插件**不得**持久化任何用户数据；`config` 每次调用传入（宿主解密后传）。
- `email_verified` 与 `email_verified_present`（0.4.0，FR-IAM-015，OQ-064 decided）：插件如实转交 IdP 的声明——返回了该声明时 `email_verified_present=true` 并给出取值，未返回或该源没有此概念时 `email_verified_present=false`；宿主按全局 `IdentitySettings.email_verified_policy`（0.6.6）决定 Identity 的 `emailVerified`（默认 `FOLLOW_IDP_CLAIM`：显式 false 为未验证，未返回为已验证）；区分已验证与未验证邮箱的社交类插件（`github`、`gitlab`）只返回 IdP 标为已验证的邮箱并置 `email_verified=true` [Assumption]。
- `CompleteAuth` 必须校验 `nonce`（REDIRECT 流）与 `state` 对应性由宿主负责。
- `raw_claims`（0.7.0，ADR-0037 决策 5）：插件必须把源返回的声明或目录属性原样放入 `raw_claims`（含 OIDC 的 `preferred_username`、LDAP 条目属性、GitHub 的 `login`）；宿主按该 IdP 的 `username_claim` 从中取 JIT 用户名来源并负责规范化与 realm 内冲突处理，插件不生成用户名。
- 错误码：`UNAUTHENTICATED`（凭据错误）、`PERMISSION_DENIED`（IdP 拒绝）、`UNAVAILABLE`（IdP 不可达）、`INVALID_ARGUMENT`（配置错误）。
- `ListDirectory` 必须流式返回 IdP 中**全部**用户（插件内部处理分页）；任何分页失败必须以错误结束流，不得返回部分结果后正常结束——宿主只把正常结束的流视为完整拉取（停用检测的前提，ADR-0013）。目录中不存在的用户不得出现在流中；`disabled=true` 表示用户存在但已被 IdP 禁用。插件对 IdP 只读。

## 5. 领域事件

| 事件 | payload |
|---|---|
| `iam.user.created` | `{userId, realm, username, email, providerId}`（0.7.0 增加 `realm`；`providerId` 恒等于 `realm`，保留以兼容已定义载荷） |
| `iam.user.realm_migrated` | `{userId, fromRealm, toRealm, fromUsername, toUsername, actorId}`（0.7.0，ADR-0037：FR-OBS-010 的内置账号类邮件事件 (6)） |
| `iam.user.status.changed` | `{userId, from, to, reason, actorId}` |
| `iam.session.revoked` | `{userId, sessionId, reason}` |
| ~~`iam.identity.linked` / `iam.identity.unlinked`~~ | 0.7.0 删除（没有跨 realm 关联，ADR-0037） |
| `iam.user.logged_in` | `{userId, providerId}`（组映射已在登录事务内由 identity 调用 tenancy `MappingSyncer` 同步应用，不再依赖事件订阅） |
| `iam.identity.status.changed` | `{userId, identityId, providerId, from, to, reason}`（0.7.0：`RelinkRequired` 删除，本事件不再触发内置邮件） |
| `iam.directory.sync.completed` | `{providerId, runId, status, counts}` |

## 6. 错误码（reason）

`IAM_SIGNUP_NOT_ALLOWED`, `IAM_EMAIL_DOMAIN_NOT_ALLOWED`, `IAM_USER_SUSPENDED`, `IAM_USER_DEACTIVATED`, `IAM_INVALID_CREDENTIALS`, `IAM_ACCOUNT_LOCKED`, `IAM_PROVIDER_UNAVAILABLE`, `IAM_TOKEN_EXPIRED`, `IAM_TOKEN_REVOKED`, `IAM_SCOPE_INSUFFICIENT`, `IAM_IDENTITY_DISABLED`, `IAM_DIRECTORY_SYNC_UNSUPPORTED`, `IAM_DIRECTORY_SYNC_IN_PROGRESS`, `IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`, `IAM_PLATFORM_ROLE_MAPPING_DISABLED`, `IAM_LOCAL_PROVIDER_DISABLED`、`IAM_USERNAME_TAKEN`、`IAM_PRIMARY_EMAIL_TAKEN`（0.6.7；0.7.0 起唯一性在 realm 内，JIT 首登邮箱冲突也用 `IAM_PRIMARY_EMAIL_TAKEN`）, `IAM_USERNAME_UNRESOLVABLE`、`IAM_REALM_NOT_FOUND`、`IAM_REALM_NOT_EMPTY`、`IAM_REALM_SLUG_TAKEN`、`IAM_REALM_MIGRATION_SELF`、`IAM_REALM_MIGRATION_SAME_REALM`、`IAM_REALM_MIGRATION_IDENTITY_TAKEN`（0.7.0，ADR-0037）, `LAST_OWNER`（注销唯一 owner，经回调接口 `SoleOwnerChecker`）, `TARGET_PRIVILEGE_EXCEEDS_ACTOR`, `LAST_PLATFORM_ADMIN`（经 tenancy `GrantGuard`）.
