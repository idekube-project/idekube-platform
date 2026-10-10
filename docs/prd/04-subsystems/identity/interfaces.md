# 子系统接口：身份与认证（identity）

| 项目 | 值 |
|---|---|
| 标题 | identity 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0008](../../03-architecture/adr/ADR-0008-api-style.md), [ADR-0013](../../03-architecture/adr/ADR-0013-idp-one-way-sync.md), [ADR-0017](../../03-architecture/adr/ADR-0017-authorization-model-v2.md) |

> 0.3.3 变更（ADR-0017）：UserAdminService 每个 RPC 声明具体 `user.*` 权限，删除 `GrantPlatformRole` 门面（平台角色只经 tenancy `RoleBindingService`），新增 `UpdateUser`；IdP 管理 RPC 声明 `idp.*` 权限；`GroupMapping` 增加 `additional_roles`，新增 `platform_role_mappings`；`TokenIssuer` 改用 `AccessSnapshot`；新增错误码。

## 1. 公共 HTTP 端点（非 Connect，浏览器重定向流）

| 方法 | 路径 | 说明 | 认证 |
|---|---|---|---|
| GET | `/auth/providers` | 列出启用且健康的 IdP（登录页用） | 无 |
| GET | `/auth/login/{providerId}?redirect_to=` | 开始登录；重定向流返回 302；凭据流返回表单描述 | 无 |
| POST | `/auth/login/{providerId}` | 凭据流提交（local/LDAP）：`{username, password, otp?}` | 无（限流） |
| GET | `/auth/callback/{providerId}` | IdP 回调 | 无 |
| POST | `/auth/refresh` | 用 refresh cookie 换新 access | refresh cookie |
| POST | `/auth/logout` | 撤销当前 session；清 cookie；若 IdP 支持 RP-initiated logout 则 302 | session |
| GET | `/auth/workspace-access?ws={wsId}&redirect={url}` | 签发工作空间访问 token 并 302 到 Gateway 回调（ADR-0005）；`redirect` 主机必须是该工作空间所绑定 Shard 的工作空间主机（ADR-0011），否则 400 | session |
| GET | `/.well-known/jwks.json` | 签名公钥集 | 无 |
| GET | `/.well-known/openid-configuration` | （P2）平台自身作为 OIDC Provider 供第三方工具 | 无 |

## 2. Connect/gRPC 服务 `idekube.iam.v1`

```protobuf
syntax = "proto3";
package idekube.iam.v1;

service UserService {
  rpc GetSelf(GetSelfRequest) returns (User);                              // perm: (authenticated)
  rpc UpdateSelf(UpdateSelfRequest) returns (User);
  rpc ListIdentities(ListIdentitiesRequest) returns (ListIdentitiesResponse);
  rpc BeginLinkIdentity(BeginLinkIdentityRequest) returns (BeginLinkIdentityResponse); // 返回 redirectUrl
  rpc UnlinkIdentity(UnlinkIdentityRequest) returns (google.protobuf.Empty);           // 拒绝解绑最后一个: FAILED_PRECONDITION/LAST_IDENTITY
  rpc ListSessions(ListSessionsRequest) returns (ListSessionsResponse);
  rpc RevokeSession(RevokeSessionRequest) returns (google.protobuf.Empty);
  rpc ChangePassword(ChangePasswordRequest) returns (google.protobuf.Empty);           // local only
}

service TokenService {
  rpc CreatePersonalAccessToken(CreatePATRequest) returns (CreatePATResponse);        // 明文 token 仅此一次
  rpc ListPersonalAccessTokens(ListPATRequest) returns (ListPATResponse);
  rpc RevokePersonalAccessToken(RevokePATRequest) returns (google.protobuf.Empty);
}

service SSHKeyService {
  rpc AddSSHKey(AddSSHKeyRequest) returns (SSHPublicKey);
  rpc ListSSHKeys(ListSSHKeysRequest) returns (ListSSHKeysResponse);
  rpc DeleteSSHKey(DeleteSSHKeyRequest) returns (google.protobuf.Empty);
}

// 平台管理（权限见 FR-TEN-020；非 platform-admin 的写操作经 tenancy GrantGuard.CheckTarget 执行目标规则 → TARGET_PRIVILEGE_EXCEEDS_ACTOR）
// 平台角色的授予/撤销不在此服务：见 tenancy RoleBindingService（perm: role.assign）
service UserAdminService {
  rpc ListUsers(ListUsersRequest) returns (ListUsersResponse);              // perm: user.read; 过滤: status, query, teamId
  rpc GetUser(GetUserRequest) returns (User);                               // perm: user.read
  rpc UpdateUser(UpdateUserRequest) returns (User);                         // perm: user.update (display_name, avatar_url); primary_email 另需 user.email.update (仅 platform-admin), 新值须为该用户某个 ACTIVE 且已验证 Identity 的邮箱, 否则 IAM_PRIMARY_EMAIL_NOT_LINKED [Assumption, OQ-040]; update_mask
  rpc SuspendUser(SuspendUserRequest) returns (User);                       // perm: user.suspend; reason 必填; LAST_PLATFORM_ADMIN
  rpc UnsuspendUser(UnsuspendUserRequest) returns (User);                   // perm: user.suspend
  rpc DeactivateUser(DeactivateUserRequest) returns (User);                 // perm: user.deactivate; LAST_PLATFORM_ADMIN
  rpc RevokeAllSessions(RevokeAllSessionsRequest) returns (google.protobuf.Empty); // perm: user.session.revoke
  rpc ResetLocalPassword(ResetLocalPasswordRequest) returns (ResetLocalPasswordResponse); // perm: user.password.reset (不可委派, 仅 platform-admin); 返回一次性链接
}
message UpdateUserRequest { string user_id = 1; string display_name = 2; string avatar_url = 3; string primary_email = 4; google.protobuf.FieldMask update_mask = 5; }

service IdentityProviderAdminService {
  rpc ListIdentityProviders(ListIdPRequest) returns (ListIdPResponse);      // perm: idp.read
  rpc CreateIdentityProvider(CreateIdPRequest) returns (IdentityProvider);  // perm: idp.manage; 调用插件 ValidateConfig; 校验映射 (见 GroupMapping / PlatformRoleMapping)
  rpc UpdateIdentityProvider(UpdateIdPRequest) returns (IdentityProvider);  // perm: idp.manage; 同上
  rpc DeleteIdentityProvider(DeleteIdPRequest) returns (google.protobuf.Empty); // perm: idp.manage; 存在 identities 时需 force 并指定迁移策略
  rpc TestIdentityProvider(TestIdPRequest) returns (TestIdPResponse);        // perm: idp.manage; discovery/bind 测试
  rpc TriggerDirectorySync(TriggerDirectorySyncRequest) returns (DirectorySyncRun);          // perm: idp.sync; 已有运行: FAILED_PRECONDITION/IAM_DIRECTORY_SYNC_IN_PROGRESS
  rpc ListDirectorySyncRuns(ListDirectorySyncRunsRequest) returns (ListDirectorySyncRunsResponse); // perm: idp.read
  rpc ConfirmDirectoryDeprovision(ConfirmDirectoryDeprovisionRequest) returns (DirectorySyncRun); // perm: idp.sync; 仅对 DEPROVISION_HELD 的运行；reason 必填；审计
}

message User {
  string id = 1; string username = 2; string primary_email = 3; string display_name = 4;
  string avatar_url = 5; UserStatus status = 6; string personal_team_id = 7;
  google.protobuf.Timestamp created_at = 8; google.protobuf.Timestamp last_login_at = 9;
  repeated string platform_roles = 10;   // 平台角色 slug（来自 tenancy RoleBinding，含来源为 IDP_MAPPING 且当前生效的）
}
enum UserStatus { USER_STATUS_UNSPECIFIED = 0; ACTIVE = 1; SUSPENDED = 2; DEACTIVATED = 3; }

message Identity { string id = 1; string provider_id = 2; string subject = 3; string email = 4; bool email_verified = 5; google.protobuf.Timestamp last_used_at = 6;
  IdentityStatus status = 7; repeated string groups = 8; google.protobuf.Timestamp last_synced_at = 9; }
enum IdentityStatus { IDENTITY_STATUS_UNSPECIFIED = 0; IDENTITY_ACTIVE = 1; IDENTITY_DISABLED = 2; }

message CreatePATRequest { string name = 1; repeated string scopes = 2; google.protobuf.Timestamp expires_at = 3; }
message CreatePATResponse { PersonalAccessToken token = 1; string plaintext = 2; }

message IdentityProvider {
  string id = 1; string type = 2; string display_name = 3; bool enabled = 4; int32 order = 5;
  google.protobuf.Struct config = 6;         // 机密字段返回时脱敏为 "***"
  bool link_by_email = 7; bool allow_signup = 8; repeated string allowed_email_domains = 9;
  repeated GroupMapping group_mappings = 10; HealthStatus health = 11;
  DirectorySyncConfig directory_sync = 12;   // 仅当插件 supports_directory_sync
  google.protobuf.Duration session_max_age = 13; // 空 = 全局 refreshAbsoluteTTL
  repeated PlatformRoleMapping platform_role_mappings = 14; // P2; 仅当静态配置 identity.groupMapping.allowPlatformRoles=true 时可写 (否则 FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED)
}
message GroupMapping { string group = 1; string team_slug = 2; string role = 3; /* 基础角色: admin | member | auditor；owner → INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED */
  repeated string additional_roles = 4; /* P2; TEAM 作用域非基础角色 slug；否则 IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED */ }
message PlatformRoleMapping { string group = 1; string role = 2; /* PLATFORM 作用域角色 slug；platform-admin 或含 role.assign / role.manage → INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED (OQ-039) */ }
message DirectorySyncConfig { bool enabled = 1; google.protobuf.Duration interval = 2; double max_deprovision_ratio = 3; }
message DirectorySyncRun {
  string id = 1; string provider_id = 2; SyncTrigger trigger = 3; SyncRunStatus status = 4;
  google.protobuf.Timestamp started_at = 5; google.protobuf.Timestamp finished_at = 6;
  int32 entries_seen = 7; int32 identities_updated = 8; int32 memberships_changed = 9; int32 conflicts = 10;
  int32 deprovision_candidates = 11; int32 deprovisioned = 12; string error = 13;
}
enum SyncTrigger { SYNC_TRIGGER_UNSPECIFIED = 0; SCHEDULED = 1; MANUAL = 2; }
enum SyncRunStatus { SYNC_RUN_STATUS_UNSPECIFIED = 0; SYNC_RUNNING = 1; SYNC_SUCCEEDED = 2; SYNC_FAILED = 3; DEPROVISION_HELD = 4; }
```

REST 别名示例：`GET /api/v1/users/me`、`POST /api/v1/tokens`、`GET /api/v1/admin/users?status=ACTIVE`、`POST /api/v1/admin/identity-providers`、`POST /api/v1/admin/identity-providers/{id}:sync`、`GET /api/v1/admin/identity-providers/{id}/sync-runs`、`POST /api/v1/admin/identity-providers/{id}/sync-runs/{runId}:confirm-deprovision`。

## 3. 内部接口（供其他子系统，Go 接口，同进程）

```go
type PrincipalResolver interface {
    // 从 HTTP 请求解析 Principal；未认证返回 Anonymous，不报错
    Resolve(ctx context.Context, r *http.Request) (Principal, error)
}
type Principal struct {
    Type      PrincipalType // USER | SERVICE | ANONYMOUS
    ID        string        // userId 或 serviceIdentityId
    SessionID string
    Scopes    []string      // PAT/服务身份时非空；nil 表示不受限（会话）
    Status    UserStatus
    SubjectRef string       // 服务身份: AGENT → shardId（0.3.4，ADR-0018）/ GATEWAY → shardId / SUPERVISOR → instanceId
}

type TokenIssuer interface {
    IssueWorkspaceAccessToken(ctx, p Principal, ws WorkspaceRef, snap tenancy.AccessSnapshot, ttl time.Duration) (string, error) // claims 见 gateway/interfaces.md §4（roles[]）
    IssueInstanceToken(ctx, instanceID string, ttl time.Duration) (string, error)
    IssueAgentCredential(ctx, shardID string) (AgentCredential, error)    // 0.3.4：subjectRef = shardId（ADR-0018）
    RotateAgentCredential(ctx, shardID string) (AgentCredential, error)
    IssueGatewayCredential(ctx, shardID string) (GatewayCredential, error)   // subjectRef = shardId（ADR-0011）
    RotateGatewayCredential(ctx, shardID string) (GatewayCredential, error)
}

type UserLifecycle interface {
    // 事件: iam.user.created / iam.user.status.changed
    Subscribe(handler func(evt UserEvent)) 
}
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
}
message ListDirectoryRequest { string provider_id = 1; google.protobuf.Struct config = 2; }
message DirectoryEntry {
  string subject = 1;                   // 与 ExternalIdentity.subject 同一命名空间
  string email = 2; bool email_verified = 3; string display_name = 4;
  repeated string groups = 5;
  bool disabled = 6;                    // IdP 中已禁用
}
```

**契约**：
- 插件**不得**持久化任何用户数据；`config` 每次调用传入（宿主解密后传）。
- `CompleteAuth` 必须校验 `nonce`（REDIRECT 流）与 `state` 对应性由宿主负责。
- 错误码：`UNAUTHENTICATED`（凭据错误）、`PERMISSION_DENIED`（IdP 拒绝）、`UNAVAILABLE`（IdP 不可达）、`INVALID_ARGUMENT`（配置错误）。
- `ListDirectory` 必须流式返回 IdP 中**全部**用户（插件内部处理分页）；任何分页失败必须以错误结束流，不得返回部分结果后正常结束——宿主只把正常结束的流视为完整拉取（停用检测的前提，ADR-0013）。目录中不存在的用户不得出现在流中；`disabled=true` 表示用户存在但已被 IdP 禁用。插件对 IdP 只读。

## 5. 领域事件

| 事件 | payload |
|---|---|
| `iam.user.created` | `{userId, username, email, providerId}` |
| `iam.user.status.changed` | `{userId, from, to, reason, actorId}` |
| `iam.session.revoked` | `{userId, sessionId, reason}` |
| `iam.identity.linked` / `iam.identity.unlinked` | `{userId, identityId, providerId}` |
| `iam.user.logged_in` | `{userId, providerId}`（组映射已在登录事务内由 identity 调用 tenancy `MappingSyncer` 同步应用，不再依赖事件订阅） |
| `iam.identity.status.changed` | `{userId, identityId, providerId, from, to, reason}` |
| `iam.directory.sync.completed` | `{providerId, runId, status, counts}` |

## 6. 错误码（reason）

`IAM_SIGNUP_NOT_ALLOWED`, `IAM_EMAIL_DOMAIN_NOT_ALLOWED`, `IAM_USER_SUSPENDED`, `IAM_USER_DEACTIVATED`, `IAM_INVALID_CREDENTIALS`, `IAM_ACCOUNT_LOCKED`, `IAM_LAST_IDENTITY`, `IAM_PROVIDER_UNAVAILABLE`, `IAM_TOKEN_EXPIRED`, `IAM_TOKEN_REVOKED`, `IAM_SCOPE_INSUFFICIENT`, `IAM_IDENTITY_DISABLED`, `IAM_DIRECTORY_SYNC_UNSUPPORTED`, `IAM_DIRECTORY_SYNC_IN_PROGRESS`, `IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`, `IAM_PLATFORM_ROLE_MAPPING_DISABLED`, `IAM_PRIMARY_EMAIL_NOT_LINKED`, `TARGET_PRIVILEGE_EXCEEDS_ACTOR`, `LAST_PLATFORM_ADMIN`（经 tenancy `GrantGuard`）.
