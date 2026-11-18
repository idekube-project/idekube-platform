---
title: Authentication and authorization
sidebar_label: Authorization
---

## Authentication

Signing in, with a password (`POST /v1/auth/login`) or through an identity provider, yields a pair of tokens:

| Token | Form | Lifetime | Notes |
|---|---|---|---|
| Access token | Signed JWT (HS256), audience `access`. | `auth.access_token_ttl_s`, 15 minutes by default. | Sent as `Authorization: Bearer <token>`. Verified without a database lookup of the token itself. |
| Refresh token | Opaque random string. Only its SHA-256 hash is stored, in Valkey. | `auth.refresh_token_ttl_s`, 7 days by default. | Single use: `POST /v1/auth/refresh` consumes it atomically and returns a new pair. `POST /v1/auth/logout` deletes it. |

On every request the user is loaded from the database and must be `active`, so disabling or deleting a user takes effect immediately even though the access token is still valid.

Passwords are hashed with Argon2. A login for an unknown account still verifies a hash, so the response time does not reveal whether the account exists.

### Identity providers

The provider flow never puts tokens in a URL:

1. The browser navigates to `GET /v1/auth/oidc/{name}/login`. The API stores a state and a PKCE verifier in Valkey for 10 minutes and redirects to the provider.
2. The provider redirects back to `/v1/auth/oidc/{name}/callback`. The API exchanges the code, reads the userinfo, applies the filter and [matches the account](../administration/single-sign-on.md#how-accounts-are-matched).
3. The API redirects to the UI at `/login/callback` with a single-use ticket that is valid for 60 seconds.
4. The UI trades the ticket for tokens with `POST /v1/auth/exchange`.

## Authorization

**Routes ask for a permission, never a role.** An operation is registered with `api.Require("user:write")`, which checks the caller's permissions before the input is even read. The caller's permissions are the union of what its roles grant, resolved on every request: built-in roles take theirs from the `Grants` of the loaded modules, custom roles from their row. Adding a role is therefore a change of data, and a new module's permissions reach the built-in roles on upgrade. `super_admin` holds `*`, which satisfies every check.

The permissions and roles are listed under [Users and roles](../administration/users-and-roles.md). `GET /v1/users/me` returns the caller's permissions, which is what the UI uses to decide what to show.

**Team membership comes first for team resources.** Workspace and volume routes need no platform permission: the service loads the row and asks `team.Authorize`, which admits

- for reading, any member of the resource's team, or a holder of the `:read` or `:manage` permission of that kind of resource;
- for changing or opening, the resource's creator if a `member`, any `admin` or `owner` of the team, or a holder of the `:manage` permission.

For everyone else the resource does not exist: the answer is `404`. In list endpoints `all=true` is honoured only with the `:read` or `:manage` permission.

**Nobody hands out more than they hold.** An actor may assign a role, write a custom role, or manage an account only if it holds every permission involved. In a team, nobody gives a role above their own.

**Workspace traffic** is authorized separately, per request, by the ingress controller calling the API, with the same rule as opening a workspace. See [Workspace access](workspace-access.md).
