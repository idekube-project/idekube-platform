---
title: Git
---

The Git plugin brings repositories into workspaces. People connect their accounts on GitHub, GitLab or Gitea (Forgejo too, as a `gitea` host), or keep a token for any Git host; a workspace clones the repositories its template names and those its creator picks; and git in the workspace fetches and pushes with the creator's credentials. Turn it on on the **Plugins** page.

## Providers

People connect an account in a click through a provider: an OAuth application registered on a Git host. Register one on each host, with `<external URL>/v1/git/callback` as its callback URL, and add it on the **Git** page of the administration, which shows that URL ready to copy and says where each kind of host registers applications. The page edits the `git` settings section, which a settings file may set as well:

```yaml
settings:
  git:
    providers:
      - {name: github, kind: github, title: GitHub, base_url: https://github.com, client_id: ..., client_secret: ...}
      - {name: lab, kind: gitlab, title: GitLab, base_url: https://gitlab.example.org, client_id: ..., client_secret: ...}
```

| Kind | Registered at | Scopes asked |
|---|---|---|
| `github` | Settings → Developer settings → OAuth Apps. GitHub Enterprise works with its own `base_url`. | `repo`, `read:user`, `user:email` |
| `gitlab` | User or group settings → Applications, or the admin area for the whole instance. | `read_user`, `read_api`, `read_repository`, `write_repository` |
| `gitea` (Gitea and Forgejo) | User settings → Applications → OAuth2 applications, as a confidential client. | `write:repository`, `read:user` |

The platform's external URL must be set, since providers send people back to it. Tokens of providers that make them expire, GitLab and Gitea among them, are renewed before they run out by the job `git.refresh` (and refreshed on demand if already expired when a workspace or repository listing asks for them); a refresh token is spent once, so only one replica renews a given account.

## Accounts

On their profile, under **Git**, people see each provider and whether they are connected through it, connect or disconnect in a click, and add a token for any other host with its address and their username there. An account is kept per host: connecting the same host again replaces it. Tokens are sealed in the database and never shown again. Connecting and removing accounts is audited as `git.connect` and `git.disconnect`.

**Only workspaces of someone's personal team use their accounts.** Members of a team may open the team's workspaces, so those get nobody's credentials and clone public repositories only.

## Repositories in workspaces

A template names the repositories every workspace clones:

```yaml
git:
  - url: https://github.com/example/course.git
    ref: v2            # a branch or tag; the default branch when left out
    dir: course        # relative to $HOME, or an absolute path under a mounted volume (e.g. /data/course)
```

When creating a workspace—or later from its details panel or edit page—people can add up to eight repositories in all (including the template's), picked from those their accounts reach or given by URL, and choose or edit each repository's target mount point and directory (`$HOME` or any writable volume mounted on the workspace; system directories such as `/etc`, `/run`, `/var`, `/usr`, `/bin`, `/proc`, and `/sys` are rejected). Each repository is cloned before the template's tasks run, one after the other, the first one to take a directory winning. Adding a repository or changing its target directory on a running workspace clones it live without restarting the workspace or re-running template tasks; removing a repository stops syncing it and leaves all existing files on disk untouched. A clone happens once: it is done when its directory exists, and one that fails leaves nothing behind and is tried again on the next revision or start. The workspace's details and edit page show whether each repository is cloned, and its tasks list each clone, named `git-<directory>`, with its output. Updating a workspace's repositories is audited as `git.repositories_update`.

In a personal workspace, git authenticates fetches and pushes through a read-only credential helper the sidecar installs (without embedding tokens in `.git/config`), and receives a default commit identity (`user.name` and `user.email`) from the connected Git account or IDEKube profile whenever the user has not set their own in `~/.gitconfig` or `.git/config`. Both credentials and identity follow account changes and token renewals without a restart.

## Turning it off

Workspaces lose the credentials at once and clone nothing more; what they cloned stays. Accounts and repositories are kept for when the plugin is turned on again.
