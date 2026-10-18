# 子系统规格：项目与代码仓库集成（scm）

| 项目 | 值 |
|---|---|
| 标题 | scm 子系统规格 |
| 状态 | Stable |
| 版本 | 0.6.6 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [FR-SCM-*](../../01-requirements/functional-requirements.md#scm-项目与代码仓库), [FR-WS-001/011](../../01-requirements/functional-requirements.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [domain-model §SCM](../../02-domain/domain-model.md) |

> 0.6.0 变更：Project 覆盖的模板改为模板引用 `template_ref`，写入时经 tenancy 定义、workspace 实现的 `CatalogReader` 校验模板状态与参数的 `overridableBy`（ARCH-086，ADR-0020 补充 0.6.0）。
> 0.5.0 变更（所有者 issue #2/#3）：Project 的配置覆盖增加模板与模板参数（ADR-0025）；git 凭据经实例作用域的 Secret 投递并在到期前续期（ADR-0024 决策 5）；可选能力 `getFile` 用于创建时预读 `.idekube.yaml` 的仓库偏好（P1）。
## 1. 目的

> 0.4.0 变更：`UpdateProject` 修改覆盖 class 时经 tenancy 定义的回调接口 `WorkspaceImpactReader`（workspace 实现）返回对已有工作空间的影响，有不被支持者时要求确认（`SETTING_CONFIRMATION_REQUIRED`，PR-055、REL-074，规则同 tenancy spec §5.11）；RPC 权限写在定义行（ARCH-076）。
> 0.3.9 变更（用户 2026-10-18 裁决，PR-047）：Project 的 `repository_url`/`default_branch` 只在创建工作空间时复制到其不可变的 `source`（只用于第一次启动时拉取代码）；`overrides`（class、IDE）与 Project 级环境变量在工作空间每次启动时由 workspace 的 Config Resolver 重新解析，修改在下次启动时生效（FR-SCM-003、FR-WS-024）。本文档自 0.2.0 起未改动的部分不变。

拥有 Project、SCMConnection、SCMAuthorization、DeployKey；定义 `scm.provider.v1` 插件接口；解析上下文 URL；为工作空间派生短期 git 凭据。实现 FR-SCM-001 ~ FR-SCM-006。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| SCM 连接配置（平台级）与用户 OAuth 授权（用户级） | 用户登录（identity；GitHub 作为 IdP 与作为 SCM 是两个独立配置，可共用 OAuth App [Assumption]） |
| 上下文 URL 解析 → StartContext | 克隆仓库（Supervisor） |
| Project CRUD、Project 级配置覆盖 | Project 级 env（workspace EnvVar scope=PROJECT 的存储；scm 只提供 projectId） |
| 短期 git 凭据派生与刷新（供 Supervisor credential helper） | 凭据加密原语（crypto） |
| Webhook 注册与接收（P1，预留 Prebuild） | Prebuild（NG-003） |
| Deploy Key / Team 级 SSH 凭据 | — |

**宿主进程**：server。

## 3. 内部组件

| 组件 | 职责 |
|---|---|
| Connection Registry | 加载连接配置，匹配 host → 连接 → provider 插件 |
| Context Parser | 调用 provider `ParseContextURL`；未知 host → `generic-git` 兜底（仅 URL） |
| Authorization Service | OAuth 授权码流程（state 绑定 userId + connectionId）；token 加密存储；刷新 |
| Credential Broker | `IssueGitCredential(userId, repoUrl)` → 选择 SCMAuthorization 或 DeployKey → 派生短期凭据（GitHub：直接用用户 token（已短期）或 GitHub App installation token（P2）；GitLab：refresh 后的 access token）；返回 `{username, password, expiresAt}`，Supervisor 以 credential helper 内存提供 |
| Project Service | CRUD、默认分支获取、权限校验 |
| Webhook Receiver | `POST /webhooks/scm/{connectionId}`，验签，发事件 `scm.push`（P1） |

## 4. 拥有的数据

| 表 | 关键列 | 约束 |
|---|---|---|
| `scm_connections` | id, type, host, display_name, oauth_client_id, oauth_client_secret_enc, api_base_url, enabled, config jsonb | `UNIQUE(host)` |
| `scm_authorizations` | id, user_id, connection_id, scm_user_id, scm_username, access_token_enc, refresh_token_enc, expires_at, scopes[], created_at, last_used_at | `UNIQUE(user_id, connection_id)` |
| `projects` | id, team_id, name, repository_url, normalized_repo, default_branch, connection_id, overrides jsonb, webhook_id, created_by, created_at | `UNIQUE(team_id, name)`, `INDEX(team_id, normalized_repo)` |
| `deploy_keys` | id, team_id, name, private_key_enc, public_key, host_pattern | — |
| `scm_oauth_states` | state, user_id, connection_id, redirect_to, expires_at | TTL 10 min |

## 5. 上下文解析规则（FR-SCM-004）

| 输入 | 输出 |
|---|---|
| `https://github.com/o/r` | `{repo: https://github.com/o/r.git, ref: <default>, refType: branch}` |
| `https://github.com/o/r/tree/feat/x` | `{ref: feat/x, refType: branch}`（含 `/` 的分支需向 API 校验最长匹配） |
| `https://github.com/o/r/commit/<sha>` | `{ref: sha, refType: commit, checkoutStrategy: detached}` |
| `https://github.com/o/r/pull/42` | `{ref: refs/pull/42/head, refType: pull-request, prNumber: 42, checkoutStrategy: pr-head}`（可配置 merge） |
| `https://gitlab.corp/g/sub/r/-/tree/main` | GitLab 嵌套组 |
| `https://gitlab.corp/g/r/-/merge_requests/7` | `{refType: merge-request}` |
| `git@github.com:o/r.git` / `ssh://` | 转换为 HTTPS 形式用于 API；克隆可用 SSH（DeployKey） |
| 未知 host 的 `.git` URL | `generic-git`，仅 `{repo, ref: HEAD}`，需 DeployKey 或匿名 |

解析结果缓存 60 s（按 URL + userId）。私有仓库解析需要用户授权，否则返回 `SCM_AUTHORIZATION_REQUIRED{connectionId, authorizeUrl}`。

## 6. 配置项

```yaml
scm:
  connections:
    - id: github-com
      type: github
      host: github.com
      displayName: GitHub
      oauth: { clientId: ..., clientSecret: ${env:GH_CLIENT_SECRET}, scopes: [repo, read:user, user:email] }
    - id: gitlab-corp
      type: gitlab
      host: gitlab.corp.example.com
      apiBaseUrl: https://gitlab.corp.example.com/api/v4
      oauth: { clientId: ..., clientSecret: ${env:GL_CLIENT_SECRET}, scopes: [read_api, read_repository, write_repository] }
    - id: generic
      type: generic-git
      host: "*"
  contextCacheTTL: 60s
  gitCredentialTTL: 1h
  webhooks: { enabled: false, publicBaseUrl: https://console.example.com }
```

## 7. 依赖

identity（Principal、OAuth 回调会话）、tenancy（project 权限）、workspace（消费 StartContext、调用 Credential Broker）、crypto、plugin-framework、observability。

## 8. 失败行为

| 失败 | 行为 |
|---|---|
| SCM API 不可达 | 上下文解析降级为 URL 规则解析（不校验存在性）并附 warning；OAuth 流程失败返回 `SCM_UNAVAILABLE` |
| token 过期且刷新失败 | 标记授权 `invalid`，工作空间启动 `FAILED(RepositoryAccessDenied)` 并提示重新授权 |
| 仓库不存在/无权限 | `SCM_REPOSITORY_NOT_FOUND` / `SCM_ACCESS_DENIED` |
| Webhook 验签失败 | 401，审计 |

## 9. 并发规则

- token 刷新用 `scm_authorizations` 行锁，避免并发刷新导致旧 refresh token 失效。
- OAuth state 一次性消费。

## 10. 可观测性

`idekube_scm_context_parse_total{type, outcome}`、`idekube_scm_api_latency_seconds{type}`、`idekube_scm_authorizations_total{type, status}`、`idekube_scm_credential_issued_total{type}`。
审计：`scm.authorization.granted|revoked|refresh_failed`、`project.created|updated|deleted`、`scm.connection.created|updated|deleted`、`deploy_key.created|deleted`。

## 11. 验收标准（指针）

AC-SCM-*、FS-017。
