# 子系统接口：项目与代码仓库集成（scm）

| 项目 | 值 |
|---|---|
| 标题 | scm 子系统接口 |
| 状态 | Draft |
| 版本 | 0.3.9 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [spec.md](spec.md) |

> 0.3.9 变更（用户 2026-10-18 裁决，PR-047）：`UpdateProject` 的修改对已有工作空间的影响按 FR-WS-024——`repository_url`/`default_branch` 只在创建工作空间时复制到其不可变的 `source`，`overrides` 与 Project 级环境变量在工作空间下次启动时生效；删除 0.3.8 的"`repositoryUrl` 修改只影响此后创建"专门规则与创建时显示仓库 URL 的要求（由来源不可变自然得出）。
> 0.3.8 变更：`ProjectReader.Get` 的 `scope` 改为限定名 `db.TenantScope`（ADR-0020 补充 0.3.8 §10，ARCH-058）；Project 的 `repositoryUrl` 修改只影响此后创建的工作空间（FR-WS-008，REL-054）。

## 1. 插件接口 `idekube.plugin.scm.v1`

```protobuf
package idekube.plugin.scm.v1;

service SCMProvider {
  rpc Describe(google.protobuf.Empty) returns (ProviderDescriptor);     // type, hosts pattern, capabilities{oauth, webhooks, pullRequests, deployKeys}
  rpc ValidateConfig(ValidateConfigRequest) returns (ValidateConfigResponse);
  rpc ParseContextURL(ParseContextURLRequest) returns (StartContext);   // url, optional user token (校验/补全 default branch)
  rpc GetRepository(GetRepositoryRequest) returns (Repository);         // clone_url, default_branch, private, web_url
  rpc GetAuthorizationURL(GetAuthorizationURLRequest) returns (GetAuthorizationURLResponse); // oauth: state, redirect_uri → url
  rpc ExchangeCode(ExchangeCodeRequest) returns (TokenSet);             // code → access/refresh/expires/scm_user
  rpc RefreshToken(RefreshTokenRequest) returns (TokenSet);
  rpc GetGitCredential(GetGitCredentialRequest) returns (GitCredential); // token set → {username, password, expires_at} 供 credential helper
  rpc ListBranches(ListBranchesRequest) returns (ListBranchesResponse); // 可选
  rpc RegisterWebhook(RegisterWebhookRequest) returns (Webhook);        // 可选 P1
  rpc ParseWebhook(ParseWebhookRequest) returns (WebhookEvent);         // 验签 + 归一化 push/pr 事件
  rpc Health(google.protobuf.Empty) returns (HealthResponse);
}
message StartContext { string repository_url = 1; string ref = 2; RefType ref_type = 3; int32 pr_number = 4; string checkout_strategy = 5; string web_url = 6; repeated string warnings = 7; }
enum RefType { REF_TYPE_UNSPECIFIED = 0; BRANCH = 1; TAG = 2; COMMIT = 3; PULL_REQUEST = 4; MERGE_REQUEST = 5; }
message GitCredential { string username = 1; string password = 2; google.protobuf.Timestamp expires_at = 3; string host = 4; string protocol = 5; }
```

## 2. 公共 API `idekube.scm.v1`

```protobuf
service ProjectService {
  rpc CreateProject(CreateProjectRequest) returns (Project);        // perm: project.create ; 校验仓库可访问 (用调用者授权或 deploy key)
  rpc GetProject(GetProjectRequest) returns (Project);              // perm: project.read
  rpc ListProjects(ListProjectsRequest) returns (ListProjectsResponse);   // perm: project.read
  rpc UpdateProject(UpdateProjectRequest) returns (Project);        // perm: project.update ; 0.3.9（FR-WS-024）：已有工作空间的 source 不变，overrides 在其下次启动时生效；新引用的 class 须在 Team 允许列表且非 DEPRECATED（只校验 update_mask 中的字段，PR-044）；审计 project.updated{changedKeys}
  rpc DeleteProject(DeleteProjectRequest) returns (google.protobuf.Empty); // perm: project.delete ; 工作空间保留但 project_id 置空
}
service SCMAuthorizationService {
  rpc ListConnections(google.protobuf.Empty) returns (ListConnectionsResponse);     // perm: catalog.read (IMPLICIT，0.3.6); 含我的授权状态
  rpc BeginAuthorization(BeginAuthorizationRequest) returns (BeginAuthorizationResponse); // perm: self.manage (IMPLICIT) ; connection_id, redirect_to → url
  rpc RevokeAuthorization(RevokeAuthorizationRequest) returns (google.protobuf.Empty);   // perm: self.manage (IMPLICIT)
}
service ContextService {
  rpc ResolveContext(ResolveContextRequest) returns (StartContext);  // perm: catalog.read (IMPLICIT，0.3.6); url → context (供 UI 预览)
}
service SCMAdminService {   // perm: scm.read（ListConnections）/ scm.manage（其余；不可委派，信任锚，0.3.6）（FR-TEN-020）
  rpc CreateConnection(...) returns (SCMConnection); rpc UpdateConnection(...); rpc DeleteConnection(...); rpc ListConnections(...);
}
service DeployKeyService {  // perm: project.update (team)
  rpc CreateDeployKey(...) returns (DeployKey);  // 返回 public_key 供用户配置到 SCM
  rpc ListDeployKeys(...); rpc DeleteDeployKey(...);
}
message Project { string id = 1; string team_id = 2; string name = 3; string repository_url = 4; string default_branch = 5; string connection_id = 6; ProjectOverrides overrides = 7; google.protobuf.Timestamp created_at = 8; }
message ProjectOverrides { string workspace_class_id = 1; string ide_id = 2; }
```

HTTP 回调：`GET /scm/callback/{connectionId}?code&state`；Webhook：`POST /webhooks/scm/{connectionId}`。

REST 别名：`POST /api/v1/teams/{teamId}/projects`、`GET /api/v1/scm/connections`、`POST /api/v1/scm/connections/{id}:authorize`、`GET /api/v1/scm/context?url=`。

## 3. 内部接口（Go）

```go
type ContextResolver interface { Resolve(ctx, userID, url string) (StartContext, error) }
type CredentialBroker interface {
    // 供 workspace 子系统在下发 InstanceSpec 与 RefreshCredential 时调用
    IssueGitCredential(ctx, userID, teamID, repoURL string, ttl time.Duration) (GitCredential, error)
}
type ProjectReader interface { Get(ctx context.Context, scope db.TenantScope, projectID string) (Project, error) }   // 0.3.8：TenantScope 归 internal/core/db，限定名（ARCH-058）
```

## 4. 领域事件

`scm.authorization.granted|revoked|invalidated{userId, connectionId}`、`scm.project.created|updated|deleted{projectId, teamId}`、`scm.push{connectionId, repo, ref, sha}`（P1）。

## 5. 错误码

`INVALID_CONTEXT_URL`, `SCM_AUTHORIZATION_REQUIRED`, `SCM_ACCESS_DENIED`, `SCM_REPOSITORY_NOT_FOUND`, `SCM_UNAVAILABLE`, `SCM_CONNECTION_DISABLED`, `PROJECT_NAME_TAKEN`, `WEBHOOK_SIGNATURE_INVALID`.
