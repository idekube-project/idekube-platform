---
title: Command line
---

`idkctl` is the platform's command-line client. It signs in from a terminal, manages workspaces, volumes, clusters, templates and teams, connects to workspaces over SSH, copies files to and from them, and serves [AI agents](mcp.md) on your machine.

## Install

Each release attaches `idkctl` to its [GitHub release](https://github.com/idekube-project/idekube-platform/releases) for Linux, macOS and Windows on amd64 and arm64, as `idkctl_<version>_<os>_<arch>` (`.exe` on Windows), with their SHA-256 sums in `checksums.txt`. While IDEKube is at `0.x` its API may change between minor releases, so take the release of the installation you sign in to.

### Linux and macOS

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

The third line finds the latest release; set `version` to a tag, such as `v0.1.0`, for another. Without `sudo`, install it into another directory on your `PATH`, such as `~/.local/bin`. macOS refuses to run a file downloaded with a browser, which it quarantines; `curl` does not, and `xattr -d com.apple.quarantine idkctl` lifts it.

### Windows

Download `idkctl_<version>_windows_amd64.exe`, or `_arm64.exe` on ARM, rename it to `idkctl.exe` and put it in a folder on your `PATH`. In PowerShell, `Get-FileHash idkctl.exe` prints its SHA-256 sum, to compare with the file's line in `checksums.txt`.

### With Go, or from a checkout

```shell
go install github.com/idekube-project/idekube-platform/backend/cmd/idkctl@latest
```

installs the latest release into `$(go env GOPATH)/bin`, with the Go of `backend/go.mod` or a newer one; `@v0.1.0` installs that release. From a checkout of the repository, `make cli` builds it into `bin/idkctl`.

### Provenance

The release workflow attests every binary it builds. [GitHub's CLI](https://cli.github.com) checks that yours was built from this repository:

```shell
gh attestation verify "$file" --repo idekube-project/idekube-platform
```

### Shell completion

`idkctl completion bash`, `zsh` or `fish` prints a script that completes its commands. Load it from your shell's startup file:

| Shell | Line |
|---|---|
| bash, in `~/.bashrc` | `source <(idkctl completion bash)` |
| zsh, in `~/.zshrc` after `compinit` | `source <(idkctl completion zsh)` |
| fish, in `~/.config/fish/config.fish` | `idkctl completion fish \| source` |

To upgrade, install it again the same way.

## Sign in

```shell
idkctl login https://idekube.example.org
```

`idkctl` prints a code and opens the platform's **Authorize device** page in your browser. Sign in there if you are not, check that the page shows the same code, and choose **Authorize**; the platform first asks you to [confirm who you are](account.md#confirming-it-is-you). **Deny** refuses it. The code is valid for 10 minutes.

`idkctl` then holds an [API token](account.md#api-tokens) named after your machine, listed on the **Developer** tab of your profile like any other:

- `--scopes workspaces:write,volumes:read` asks for a token limited to those scopes; without it, the token has full access.
- `--days` sets how long it lasts, 90 days unless you say otherwise; `0` never expires.
- `--no-browser` only prints the page's address, for a machine without a browser.
- `--token idk_…` signs in with a token you made yourself. It is the only way when the platform asks for a [challenge](../administration/security.md#human-verification) at every sign-in, which a terminal cannot answer.

Each installation you sign in to is a context, named after its host and kept in `idekube/config.json` in your user configuration directory (`~/.config` on Linux), or in the file `IDEKUBE_CONFIG` names. `idkctl context ls` lists the contexts and `idkctl context use <name>` switches between them. `idkctl logout` forgets the current one; its token works until you delete it, on the Developer tab or with `idkctl token rm`. The flags `--url`, `--token`, `--context` and `--team`, or `IDEKUBE_URL`, `IDEKUBE_TOKEN`, `IDEKUBE_CONTEXT` and `IDEKUBE_TEAM`, take the place of what the context holds, in a CI job for example.

`idkctl whoami` shows who you are signed in as, and the scopes of your token.

## Naming things

A command takes a workspace, volume, cluster or template by its name, its ID, or as `team/name`. A name alone is looked up in the default team, given by `--team` (`-t`) or `IDEKUBE_TEAM`, or saved with the context when you sign in with `--team`; without one, in all your teams, and in your personal team first when several have it. `personal` names your personal team.

Lists print a table; `-o json` and `-o yaml` print what the API answers, and `-q` only the IDs, for scripts. `idkctl help` lists the commands, and `-h` after one lists its flags.

## Workspaces

```shell
idkctl ws ls
idkctl ws create --template python --cpu 2000 --memory 4096 --wait thesis
idkctl ws stop thesis
idkctl ws open thesis
```

The flags of a command come before its arguments: `idkctl ws create thesis --template python` is refused. `idkctl ws` also edits, starts, restarts, deletes and waits for workspaces, and shows what one uses now (`idkctl ws usage`). `idkctl vol`, `idkctl cluster`, `idkctl team` and `idkctl var` manage volumes, clusters, teams and [variables](account.md#environment-variables).

## SSH

When the workspace's template has an [SSH endpoint](templates.md#endpoints) at `/ssh`, `idkctl` connects to it through the platform, with no other tool than OpenSSH's `ssh`:

```shell
idkctl ssh thesis                  # a shell
idkctl ssh thesis -- nvidia-smi    # one command
idkctl config-ssh                  # then ssh idekube.thesis, scp, rsync or VS Code's Remote-SSH
```

The workspace accepts the [SSH keys of your profile](account.md#ssh-keys). A stopped workspace is started first, unless you pass `--no-autostart`.

`idkctl config-ssh` adds to `~/.ssh/config`, between `# --- BEGIN IDEKUBE ---` and `# --- END IDEKUBE ---`, a host `idekube.<name>` for each of your workspaces and `idekube.*` for the ones you make later, each with `idkctl` as its `ProxyCommand`. Running it again replaces that block; `--remove` takes it out, and `--dry-run` prints it instead.

That `ProxyCommand` is `idkctl ssh --stdio <workspace>`, which carries ssh's connection through the workspace's tunnel. Given the tunnel's address instead, `wss://<id>.<workspace domain>/ssh/`, as in the block the [workspace page](workspaces.md#connect-over-ssh) shows, it works without `idkctl login`: it neither looks up nor starts the workspace, and your SSH key alone lets you in.

`idkctl port-forward thesis 8888:8888` (`idkctl pf`) forwards a local port to one in the workspace, and `8080:db:5432` to a host the workspace reaches, until you stop it. It signs in with the keys of your SSH agent and of `~/.ssh/id_ed25519`, `id_ecdsa` and `id_rsa`, or of the file `--identity` names instead of those three.

## Files

```shell
idkctl ls thesis:/home/idekube
idkctl cp ./data.csv thesis:/home/idekube/
idkctl cp thesis:/home/idekube/results ./
```

These reach the volumes of a running workspace, as its [files panel](workspaces.md#files-and-tasks) does: paths are absolute, and `idkctl ls thesis` lists the volumes. A folder downloads as a zip archive; an upload is one file. An existing file is replaced only with `--overwrite`. `idkctl mkdir` and `idkctl rm-file` make and delete folders and files. `idkctl tasks thesis` lists the workspace's [tasks](templates.md#tasks) and their state, and `idkctl tasks thesis <task>` prints the output of one.

If a mount cannot be inspected, `idkctl ls thesis` marks that path as `error` and lists the other mounts. In JSON output the entry carries an `error` message.

## Templates

```shell
idkctl template pull python python.yaml
idkctl template check python.yaml
idkctl template push --template python --submit python.yaml
```

`check` reports the problems the editor would. `push` saves the file as the template's next draft, or, without `--template`, as a new template of the default team or of your personal team; `--submit` submits it for [review](templates.md#from-draft-to-published).

## Administration

`idkctl admin` reaches what administrators manage: workers, users, roles, settings, plugins, jobs, backups, the audit log and usage, each as far as the token's permissions go.
