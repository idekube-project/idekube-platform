---
title: Git
---

The Git plugin brings repositories into workspaces. People connect their accounts on GitHub, GitLab or Gitea, or keep a token for any Git host; a workspace clones the repositories its template names and those its creator picks; and git in the workspace fetches and pushes with the creator's credentials. Turn it on on the **Plugins** page.

## Providers

People connect an account in a click through a provider: an OAuth application registered on a Git host. Register one on each host, with `<external_url>/v1/git/callback` as its callback URL, and list it in the `git` settings section:

```yaml
settings:
  git:
    providers:
      - {name: github, kind: github, title: GitHub, base_url: https://github.com, client_id: ..., client_secret: ...}
      - {name: lab, kind: gitlab, title: GitLab, base_url: https://gitlab.example.org, client_id: ..., client_secret: ...}
```

| Kind | Registered at | Scopes asked |
|---|---|---|
| `github` | Settings → Developer settings → OAuth Apps. GitHub Enterprise works with its own `base_url`. | `repo` |
| `gitlab` | User or group settings → Applications, or the admin area for the whole instance. | `read_user`, `read_repository`, `write_repository` |
| `gitea` | User settings → Applications → OAuth2 applications, as a confidential client. | none: the application may do what the user may |

The platform's external URL must be set, since providers send people back to it. Tokens of providers that make them expire, GitLab and Gitea among them, are renewed before they run out by the job `git.refresh`; a refresh token is spent once, so only one replica renews a given account.

## Accounts

On their profile, under **Git**, people connect an account through a provider, or add a token for any host with its address and their username there. An account is kept per host: connecting the same host again replaces it. Tokens are sealed in the database and never shown again. Connecting and removing accounts is audited as `git.connect` and `git.disconnect`.

**Only workspaces of someone's personal team use their accounts.** Members of a team may open the team's workspaces, so those get nobody's credentials and clone public repositories only.

## Repositories in workspaces

A template names the repositories every workspace clones:

```yaml
git:
  - url: https://github.com/example/course.git
    ref: v2          # a branch or tag; the default branch when left out
    dir: course      # where in the home directory; the repository's name when left out
```

When creating a workspace, people add up to eight repositories in all, picked from those their accounts reach or given by URL. Each is cloned into the home directory before the template's tasks run, one after the other, the first one to take a directory winning. A clone happens once: it is done when its directory exists, and one that fails leaves nothing behind and is tried again at the next start. The workspace's tasks list each clone with its output.

In the workspace, git uses the credentials through a helper the platform installs; they follow what the person connects and removes without a restart.

## Turning it off

Workspaces lose the credentials at once and clone nothing more; what they cloned stays. Accounts and repositories are kept for when the plugin is turned on again.
