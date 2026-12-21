---
title: Git
---

Git 插件将仓库带入工作空间。用户可以连接他们在 GitHub、GitLab 或 Gitea（Forgejo 也可以，作为 `gitea` 主机）上的账号，也可以为任意 Git 主机保存令牌；工作空间会克隆其模板指定的仓库以及创建者选择的仓库；工作空间中的 git 使用创建者的凭据拉取和推送。在 **插件** 页面开启它。

## 提供方 {#providers}

用户可以通过提供方一键连接账号；提供方是在 Git 主机上注册的 OAuth 应用。在每台主机上注册一个应用，以 `<external URL>/v1/git/callback` 作为回调 URL，然后在管理后台的 **Git 平台** 页面添加它。该页面会显示可直接复制的回调 URL，并说明各类主机应在哪里注册应用。页面编辑的是 `git` 设置区，也可以通过设置文件进行设置：

```yaml
settings:
  git:
    allow_insecure_http: false # Leave false outside isolated development environments
    providers:
      - {name: github, kind: github, title: GitHub, base_url: https://github.com, client_id: ..., client_secret: ...}
      - {name: lab, kind: gitlab, title: GitLab, base_url: https://gitlab.example.org, client_id: ..., client_secret: ...}
```

| 类型 | 注册位置 | 读写权限范围 | 只读权限范围 |
|---|---|---|---|
| `github` | Settings → Developer settings → OAuth Apps。GitHub Enterprise 使用自己的 `base_url`。 | `repo`, `read:user`, `user:email` | GitHub 经典 OAuth 不提供 |
| `gitlab` | 用户或群组设置 → Applications，或整个实例的管理区域。 | `read_user`, `read_api`, `read_repository`, `write_repository` | `read_user`, `read_api`, `read_repository` |
| `gitea`（Gitea 和 Forgejo） | 用户设置 → 应用 → OAuth2 应用，作为机密客户端。 | `write:repository`, `read:user` | `read:repository`, `read:user` |

提供方地址、个人访问令牌主机和仓库 URL 默认必须使用 `https://`，且绝不可内嵌凭据（`user:password@`，会以 `git_url_userinfo` 拒绝）。除非管理员显式启用 `git.allow_insecure_http`，否则明文 `http://` URL 会被拒绝（`git_insecure_url`）。

必须设置平台的外部访问地址，因为提供方会将用户重定向回该地址。对于令牌会过期的提供方（包括 GitLab 和 Gitea），任务 `git.refresh` 会在令牌到期前更新令牌（如果工作空间或仓库列表请求令牌时它已过期，则按需刷新）；刷新令牌只能使用一次，因此只有一个副本会更新给定账号。

## 账号 {#accounts}

在个人资料的 **Git** 下，用户可以看到每个提供方以及自己是否通过它连接，一键连接（在 GitLab 和 Gitea/Forgejo 上选择读写或只读权限范围）或断开，还可以通过地址和用户名，为任何其他主机添加令牌。每台主机保留一个账号：再次连接同一主机会替换原账号。令牌在数据库中密封保存，绝不再显示。连接和移除账号分别审计为 `git.connect` 和 `git.disconnect`。

断开 GitHub 或 GitLab OAuth 账号时，会先在上游吊销令牌，再移除本地令牌（GitHub 上使用 `DELETE /applications/{client_id}/grant`；GitLab 上对刷新令牌和访问令牌使用 `POST /oauth/revoke`）。如果上游吊销失败，断开会失败并保留本地连接（`502 git_revoke_failed`），除非用户明确确认强制在本地解除关联（`?force=true`）。Gitea/Forgejo OAuth 应用和个人访问令牌仅在本地移除，同时提示用户在 Git 主机上撤销授权或令牌。

**只有用户个人团队中的工作空间才会使用该用户的账号。** 团队成员可以打开团队的工作空间，因此这些工作空间不会获得任何人的凭据，只能克隆公开仓库。

账号处于 `revoking` 时会暂停刷新和下发凭据。如果断开操作中断，可在 45 秒租约到期后重试。并发请求可能返回 `409`。如果提供方拒绝刷新令牌，账号会进入 `reauth_required`。重新连接后，该主机上所有仓库的访问权限都会恢复。账号 API 的 `last_error` 仅显示预定义的错误类别。

## 工作空间中的仓库 {#repositories-in-workspaces}

模板指定每个工作空间都要克隆的仓库：

```yaml
git:
  - url: https://github.com/example/course.git
    ref: v2            # a branch or tag; the default branch when left out
    dir: course        # relative to $HOME, or an absolute path under a mounted volume (e.g. /data/course)
    mode: ro           # rw (default), ro (push disabled locally), or clone_only (no runtime credentials)
    shallow: true      # optional: --depth 1
```

每个仓库支持三种凭据模式和一个可选的浅克隆标志：

- **`rw`（默认）：** 拉取和推送该附加仓库时，可使用范围限定于该仓库的凭据。
- **`ro`：** 克隆后将 `remote.origin.pushurl` 配置为 `no_push`，使意外推送立即失败；如可用，请搭配只读的 GitLab 或 Gitea 账号。请注意，GitHub 经典 OAuth 不提供私有仓库只读权限范围；在 GitHub 上需要严格的无写入隔离时，请使用 `clone_only`。
- **`clone_only`：** 在初始置备期间使用一次凭据，随后立即从 sidecar 内存中清除，因此工作空间内运行时的 `git` 命令不会获得该仓库的凭据。
- **`shallow`：** 使用 `--depth 1` 克隆（设置 `ref` 时还使用 `--single-branch`）。

创建工作空间时，或之后在其详情面板或编辑页面中，用户总共最多可以添加八个仓库（包括模板的仓库）；仓库可以从其账号可访问的仓库中选择，也可以通过 URL 指定。用户还可以选择或编辑每个仓库的目标挂载点、目录（`$HOME` 或任何挂载到工作空间的可写卷；`/etc`、`/run`、`/var`、`/usr`、`/bin`、`/proc` 和 `/sys` 等系统目录会被拒绝）、模式和浅克隆设置。每个仓库都在模板任务运行前克隆，各仓库依次克隆，目录由先占用它的仓库使用。在运行中的工作空间上添加仓库或更改其目标目录，会立即克隆该仓库，无需重启工作空间或重新运行模板任务；移除仓库会停止同步它，并保留磁盘上的所有现有文件。克隆只发生一次：目录存在即视为完成；失败的克隆不会留下任何内容，并会在下一修订或下次启动时重试。工作空间的详情和编辑页面会显示每个仓库是否已克隆，其任务列表会列出每次克隆，名称为 `git-<directory>`，并显示输出。更新工作空间的仓库会审计为 `git.repositories_update`。

在附加了仓库的个人工作空间中，凭据仅保存在 sidecar 内存中，绝不写入磁盘或 `.git/config`，并通过 Unix 域套接字（`/run/idekube/git.sock`，使用 `SO_PEERCRED` 验证以拒绝 `nobody`）提供。Git 配置了 `credential.useHttpPath=true`，因此每份凭据都严格限定于精确附加的 `(scheme, host, repository path)`；没有仓库的工作空间不会获得凭据，同一主机上未附加的仓库也不会获得凭据。如果用户未在 `~/.gitconfig` 或 `.git/config` 中设置自己的提交身份，工作空间还会从已连接的 Git 账号或 IDEKube 个人资料获得默认提交身份（`user.name` 和 `user.email`）。凭据和身份都会随账号变更和令牌续期而更新，无需重启。

## 关闭插件 {#turning-it-off}

工作空间会立即失去凭据，也不再克隆任何仓库；已克隆的内容保留。账号和仓库信息会保留，供再次开启插件时使用。
