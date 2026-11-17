---
title: Users, roles and permissions
sidebar_label: Users and roles
---

## Users

A user has a `username` (unique, case-insensitive), an optional `email` and `display_name`, one `role`, a `status` and an optional individual `quota`.

- Usernames start with a letter or digit and may contain letters, digits, `.`, `_`, `@` and `-`, up to 64 characters.
- Passwords have at least 8 characters. An account created without a password can only sign in through an identity provider.
- `status` is `active` or `disabled`. A disabled user cannot sign in, existing tokens stop working, and access to workspaces is refused. Disabling does not stop the user's workspaces.

Deleting a user schedules everything the user owns for deletion: workspaces first, then volumes. The account disappears from lists at once and its row is removed when nothing references it any more.

Users are managed on the Users page or through `/v1/users`. `POST /v1/users/batch` enables, disables or deletes up to 500 users in one request and reports the outcome per user.

## Roles

Authorization is by permission. A role is a named set of permissions; routes never check the role itself. The built-in roles and what the built-in modules grant them:

| Permission | Allows | `user` | `admin` | `super_admin` |
|---|---|:-:|:-:|:-:|
| `template:read` | Browse templates. | yes | yes | yes |
| `template:write` | Create, edit, disable and delete templates; see disabled ones. | | yes | yes |
| `user:read` | List users and read their usage. | | yes | yes |
| `user:write` | Create, edit, disable and delete users; set roles and quotas. | | yes | yes |
| `workspace:manage` | See, change and open every user's workspaces; create workspaces for others. | | yes | yes |
| `storage:manage` | See and change every user's volumes; create volumes for others. | | yes | yes |
| `audit:read` | Read the audit log. | | yes | yes |
| `settings:read` | Read runtime settings and system information. | | yes | yes |
| `settings:write` | Change runtime settings. | | | yes |

`super_admin` holds the wildcard `*`, which covers every permission, including those of modules added later.

Every signed-in user can manage their own workspaces, volumes and profile; that needs no permission.

Roles are defined in code by the modules that are loaded. There is no API to create or edit a role.

## Rules for managing accounts

- **An actor only manages roles that grant nothing beyond its own permissions.** An `admin` can create, edit and delete `user` and `admin` accounts, but cannot touch a `super_admin` or promote anyone to it.
- Nobody can change their own role or status, or delete themselves.
- Resources of other users that the caller may not manage are reported as `404`, not `403`.

## Signing in with a password when single sign-on is enforced

With `auth.password_login` turned off, only accounts that hold `settings:write` can still sign in with a password. This keeps a `super_admin` able to repair a broken identity provider configuration.
