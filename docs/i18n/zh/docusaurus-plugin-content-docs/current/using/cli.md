---
title: 命令行
---

`idkctl` 是平台的命令行客户端。它可以从终端登录，管理工作空间、存储卷、集群、模板和团队，通过 SSH 连接工作空间，在工作空间与本地之间复制文件，并为你的机器上的 [AI 智能体](mcp.md)提供服务。

## 安装 {#install}

每个版本都会在其 [GitHub 发布页](https://github.com/idekube-project/idekube-platform/releases)上附带适用于 Linux、macOS 和 Windows 的 amd64 与 arm64 版 `idkctl`，文件名格式为 `idkctl_<version>_<os>_<arch>`（Windows 上带 `.exe`），SHA-256 校验和位于 `checksums.txt`。IDEKube 处于 `0.x` 阶段时，API 可能会在次版本之间发生变化，因此请选择与你所登录的安装实例相同的版本。

### Linux 和 macOS {#linux-and-macos}

```shell
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
version=$(curl -fsSLo /dev/null -w '%{url_effective}' https://github.com/idekube-project/idekube-platform/releases/latest | sed 's|.*/||')
file=idkctl_${version}_${os}_${arch}
curl -fsSLO "https://github.com/idekube-project/idekube-platform/releases/download/$version/$file"
curl -fsSLO "https://github.com/idekube-project/idekube-platform/releases/download/$version/checksums.txt"
grep " $file\$" checksums.txt | shasum -a 256 -c    # or sha256sum -c
sudo install -m 0755 "$file" /usr/local/bin/idkctl
idkctl version
```

第三行会查找最新版本；如需其他版本，请将 `version` 设置为某个标签，例如 `v0.1.0`。没有 `sudo` 时，可以安装到 `PATH` 中的其他目录，例如 `~/.local/bin`。macOS 会隔离并拒绝运行通过浏览器下载的文件；`curl` 下载的文件不会被隔离，而 `xattr -d com.apple.quarantine idkctl` 可以解除隔离。

### Windows {#windows}

下载 `idkctl_<version>_windows_amd64.exe`（ARM 上则下载 `_arm64.exe`），将其重命名为 `idkctl.exe`，然后放入 `PATH` 中的某个文件夹。在 PowerShell 中，`Get-FileHash idkctl.exe` 会输出其 SHA-256 校验和，可与 `checksums.txt` 中该文件对应的行进行比较。

### 使用 Go 或从源码检出安装 {#with-go-or-from-a-checkout}

```shell
go install github.com/idekube-project/idekube-platform/backend/cmd/idkctl@latest
```

这会使用 `backend/go.mod` 指定的 Go 版本或更新版本，将最新发布版安装到 `$(go env GOPATH)/bin`；`@v0.1.0` 会安装对应版本。在仓库的源码检出中，`make cli` 会将其构建到 `bin/idkctl`。

### 来源证明 {#provenance}

发布工作流会为其构建的每个二进制文件提供来源证明。[GitHub CLI](https://cli.github.com) 可以验证你的二进制文件是否由此仓库构建：

```shell
gh attestation verify "$file" --repo idekube-project/idekube-platform
```

### Shell 补全 {#shell-completion}

`idkctl completion bash`、`zsh` 或 `fish` 会输出为其命令提供补全的脚本。请从 Shell 的启动文件加载该脚本：

| Shell | 配置行 |
|---|---|
| bash，在 `~/.bashrc` 中 | `source <(idkctl completion bash)` |
| zsh，在 `~/.zshrc` 中的 `compinit` 之后 | `source <(idkctl completion zsh)` |
| fish，在 `~/.config/fish/config.fish` 中 | `idkctl completion fish \| source` |

如需升级，按相同方式重新安装即可。

## 登录 {#sign-in}

```shell
idkctl login https://idekube.example.org
```

`idkctl` 会输出一个代码，并在浏览器中打开平台的**设备登录授权**页面。如果尚未登录，请先登录；核对页面显示的代码是否一致，然后选择**批准授权**；平台会先要求你[确认是你本人](account.md#confirming-it-is-you)。选择**拒绝**会拒绝授权。代码有效期为 10 分钟。

随后，`idkctl` 会持有一个以你的机器命名的 [API 令牌](account.md#api-tokens)，它会像其他令牌一样列在个人资料的**开发者**标签页中：

- `--scopes workspaces:write,volumes:read` 请求一个仅限这些范围的令牌；不指定时，令牌拥有全部权限。
- `--days` 设置令牌的有效期，默认 90 天；`0` 表示永不过期。
- `--no-browser` 只输出页面地址，适用于没有浏览器的机器。
- `--token idk_…` 使用你自行创建的令牌登录。当平台要求每次登录都完成终端无法应答的[人机验证](../administration/security.md#human-verification)时，这是唯一的登录方式。

你登录的每个安装实例都是一个上下文，以其主机名命名，保存在用户配置目录（Linux 上为 `~/.config`）下的 `idekube/config.json` 中，或保存在 `IDEKUBE_CONFIG` 指定的文件中。`idkctl context ls` 列出上下文，`idkctl context use <name>` 在上下文之间切换。`idkctl logout` 会忘记当前上下文；其令牌仍然有效，直到你在开发者标签页或通过 `idkctl token rm` 删除它。`--url`、`--token`、`--context` 和 `--team` 标志，或 `IDEKUBE_URL`、`IDEKUBE_TOKEN`、`IDEKUBE_CONTEXT` 和 `IDEKUBE_TEAM` 环境变量，可以代替上下文中保存的值，例如在 CI 作业中使用。

`idkctl whoami` 显示你以哪个身份登录，以及令牌的范围。

## 指定资源 {#naming-things}

命令可以通过名称、ID 或 `team/name` 指定工作空间、存储卷、集群或模板。单独使用名称时，会在默认团队中查找；默认团队由 `--team`（`-t`）或 `IDEKUBE_TEAM` 指定，也可以在登录时通过 `--team` 随上下文保存。未指定默认团队时，会在你的所有团队中查找；如果多个团队都有同名资源，则优先使用个人团队中的资源。`personal` 表示你的个人团队。

列表以表格输出；`-o json` 和 `-o yaml` 输出 API 的应答，`-q` 只输出 ID，便于脚本使用。`idkctl help` 列出命令，在命令后加 `-h` 会列出其标志。

## 工作空间 {#workspaces}

```shell
idkctl ws ls
idkctl ws create --template python --cpu 2000 --memory 4096 --wait thesis
idkctl ws stop thesis
idkctl ws open thesis
```

命令的标志必须放在参数之前：`idkctl ws create thesis --template python` 会被拒绝。`idkctl ws` 还可以编辑、启动、重启、删除和等待工作空间，并显示工作空间当前的用量（`idkctl ws usage`）。`idkctl vol`、`idkctl cluster`、`idkctl team` 和 `idkctl var` 分别管理存储卷、集群、团队和[变量](account.md#environment-variables)。

## SSH {#ssh}

工作空间的模板在 `/ssh` 上具有 [SSH 端点](templates.md#endpoints)时，`idkctl` 会通过平台连接该端点，除 OpenSSH 的 `ssh` 外不需要其他工具：

```shell
idkctl ssh thesis                  # a shell
idkctl ssh thesis -- nvidia-smi    # one command
idkctl config-ssh                  # then ssh idekube.thesis, scp, rsync or VS Code's Remote-SSH
```

工作空间接受[个人资料中的 SSH 密钥](account.md#ssh-keys)。已停止的工作空间会先启动，除非你传入 `--no-autostart`。

`idkctl config-ssh` 会在 `~/.ssh/config` 的 `# --- BEGIN IDEKUBE ---` 和 `# --- END IDEKUBE ---` 之间，为你的每个工作空间添加主机 `idekube.<name>`，并添加 `idekube.*` 以覆盖之后创建的工作空间；每个主机都以 `idkctl` 作为其 `ProxyCommand`。再次运行会替换该配置块；`--remove` 会将其移除，`--dry-run` 则只输出配置。

这个 `ProxyCommand` 是 `idkctl ssh --stdio <workspace>`，它会通过工作空间的隧道传输 ssh 连接。如果改为提供隧道地址 `wss://<id>.<workspace domain>/ssh/`（如[工作空间页面](workspaces.md#connect-over-ssh)显示的配置块），则无需 `idkctl login` 即可工作：它既不查找也不启动工作空间，仅凭你的 SSH 密钥即可登录。

`idkctl port-forward thesis 8888:8888`（`idkctl pf`）会将本地端口转发到工作空间中的端口，`8080:db:5432` 则会转发到工作空间可以访问的主机，直到你停止转发。它使用你的 SSH agent 以及 `~/.ssh/id_ed25519`、`id_ecdsa` 和 `id_rsa` 中的密钥登录，也可以使用 `--identity` 指定的文件替代这三个文件。

## 文件 {#files}

```shell
idkctl ls thesis:/home/idekube
idkctl cp ./data.csv thesis:/home/idekube/
idkctl cp thesis:/home/idekube/results ./
```

这些命令与[文件面板](workspaces.md#files-and-tasks)一样，访问运行中工作空间的存储卷：路径必须是绝对路径，`idkctl ls thesis` 会列出存储卷。文件夹会下载为 zip 压缩包；上传则一次只能上传一个文件。只有指定 `--overwrite` 才会替换已有文件。`idkctl mkdir` 和 `idkctl rm-file` 用于创建和删除文件夹及文件。`idkctl tasks thesis` 列出工作空间的[任务](templates.md#tasks)及其状态，`idkctl tasks thesis <task>` 输出某个任务的内容。

如果无法检查某个挂载点，`idkctl ls thesis` 会将对应路径标为 `error`，并继续列出其他挂载点。JSON 输出中该条目包含 `error` 消息。

## 模板 {#templates}

```shell
idkctl template pull python python.yaml
idkctl template check python.yaml
idkctl template push --template python --submit python.yaml
```

`check` 会报告编辑器将发现的问题。`push` 将文件保存为模板的下一个草稿；未指定 `--template` 时，则保存为默认团队或个人团队中的新模板。`--submit` 会将其提交[审核](templates.md#from-draft-to-published)。

## 管理 {#administration}

`idkctl admin` 可以访问管理员管理的内容：工作节点、用户、角色、设置、插件、后台任务、备份、审计日志和用量；每项操作能进行到什么程度取决于令牌的权限。
