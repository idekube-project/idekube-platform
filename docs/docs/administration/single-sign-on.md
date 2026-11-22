---
title: Single sign-on
---

Users can sign in through any number of OpenID Connect or plain OAuth 2.0 identity providers. The platform uses the authorization code flow with PKCE and reads the user from the provider's userinfo endpoint.

## Set up a provider

1. Make sure `platform.external_url` is the public URL of the web UI. The chart sets it from `ingress.host`.
2. Register a client at the identity provider with this redirect URI, where `<name>` is the provider name you will choose below:

   ```text
   <external_url>/v1/auth/oidc/<name>/callback
   ```

3. Add the provider to `auth.providers` on the Settings page, or through the API:

   ```shell
   curl -X PATCH https://idekube.example.org/v1/settings/auth \
     -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
     -d '{"providers": [{
           "name": "sso",
           "display_name": "Company SSO",
           "issuer": "https://sso.example.org",
           "client_id": "idekube",
           "client_secret": "..."
         }]}'
   ```

The provider appears as a button on the sign-in page. `providers` is one field: a patch replaces the whole list, so include the existing providers, with their masked secrets left as returned.

:::caution
Providers can also be set in the chart's `settings.auth.providers`, but the deployment settings file is a ConfigMap, so the client secret would be stored in clear text there. Prefer the Settings page or the API, which store it in the database.
:::

## Provider fields

| Field | Default | Meaning |
|---|---|---|
| `name` | required | Identifier used in URLs: lower-case letters, digits and `-`, up to 32 characters. |
| `display_name` | `""` | Label of the sign-in button. Falls back to `name`. |
| `client_id`, `client_secret` | required | Client credentials. |
| `issuer` | `""` | OIDC issuer. Its discovery document (`/.well-known/openid-configuration`) supplies any endpoint left empty below. |
| `authorization_url`, `token_url`, `userinfo_url` | `""` | Explicit endpoints. Set all three and leave `issuer` empty for a plain OAuth 2.0 provider. |
| `scopes` | `["openid", "profile", "email"]` | Requested scopes. |
| `userinfo_path` | `$` | JSONPath of the user document inside the userinfo response, for providers that wrap it. |
| `subject_path` | `sub` | JSONPath of the stable user identifier. Falls back to the username when it yields nothing. |
| `username_path` | `preferred_username` | JSONPath of the username. |
| `email_path` | `email` | JSONPath of the email address. |
| `display_name_path` | `name` | JSONPath of the display name. |
| `user_filter` | `{}` | MongoDB-style query the user document must match for the sign-in to be accepted. |
| `auto_create` | `true` | Create an account on a first sign-in. Off, only accounts made for single sign-on and not used yet, or that linked this provider themselves, may sign in. |
| `default_roles` | `["user"]` | Roles of accounts created on a first sign-in. |

`subject_path`, `username_path`, `email_path`, `display_name_path` and `user_filter` are evaluated against the document selected by `userinfo_path`.

Example for a provider that wraps the user in `data` and should only admit one organization:

```json
{
  "userinfo_path": "$.data",
  "subject_path": "id",
  "username_path": "account",
  "user_filter": {"organization.id": "26000"}
}
```

## How accounts are matched

On every sign-in the platform looks up the pair (provider name, subject):

1. **Known identity**: the linked user signs in.
2. **Unknown identity, no user with that username**: with `auto_create`, a user is created with `default_roles`, a personal team and no password, and linked; otherwise the sign-in is refused with `oidc_no_account`.
3. **Unknown identity, a user with that username exists, has no password and has never signed in**: the identity is linked to that user. This is how an administrator pre-creates accounts, with a role or quota, for people who will arrive through single sign-on.
4. **Unknown identity, a user with that username exists and has a password or has signed in before**: the sign-in is refused with `oidc_username_taken`. Linking by name would hand an account someone already uses, locally or through another provider, to whoever holds that name at this one.

Usernames are compared case-insensitively and must satisfy the platform's [username rules](users-and-roles.md#users). A disabled user is refused.

A failed sign-in returns the browser to the sign-in page with an error code: `oidc_denied`, `oidc_state` (the attempt took longer than 10 minutes), `oidc_filtered`, `oidc_no_user`, `oidc_username_taken`, `account_inactive` or `oidc_failed`. The API server logs the cause.

Several providers can be configured at once; each gets its own button. A signed-in user can **link** further providers to the same account on their profile (Security tab): the platform sends them through the provider and attaches the returned identity instead of signing in. An identity already linked to another account is refused. A user may unlink a provider unless it is their only way to sign in.

Sign-ins through a provider skip the platform's [two-step verification](../using/account.md#two-step-verification); the provider's own protection applies.

## Enforcing single sign-on

Turn `auth.password_login` off to remove password sign-in. Accounts that hold `settings:write` can still sign in with a password; see [Users and roles](users-and-roles.md#signing-in-with-a-password-when-single-sign-on-is-enforced).
