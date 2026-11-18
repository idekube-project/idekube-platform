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

**Routes ask for a permission, never a role.** An operation is registered with `api.Require("user:write")`, which checks that the caller's role grants it before the input is even read. A role is only a set of permissions, assembled at start-up from the `Grants` of every module, so adding a role or a permission is a change of data, not of route code. `super_admin` holds `*`, which satisfies every check.

The permissions and the built-in roles are listed under [Users and roles](../administration/users-and-roles.md#roles). `GET /v1/users/me` returns the caller's permissions, which is what the UI uses to decide what to show.

**Ownership comes first for user resources.** Workspace and volume routes need no permission: the service loads the row and admits the owner, or anyone holding `workspace:manage` or `storage:manage`. For everyone else the resource does not exist: the answer is `404`, which does not reveal other users' resources. In list endpoints `all=true` is honoured only with the manage permission.

**Managing accounts is bounded by the actor's own permissions.** An actor may create, change or delete a user only if the user's role, and any role being assigned, grants nothing the actor does not hold itself.

**Workspace traffic** is authorized separately, per request, by the ingress controller calling the API. See [Workspace access](workspace-access.md).
