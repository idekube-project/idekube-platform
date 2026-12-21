---
title: Security
---

The API defends itself against floods and guessing. Its counters live in Valkey, so every replica enforces the same limits. The `security` settings section tunes it.

## The client's address

Limits and the audit log need the address of the real client, not of the ingress in front of the API. The API follows `X-Forwarded-For` from its peer backwards through up to `security.trusted_proxy_hops` hops (default `1`; `0` follows every consecutive trusted proxy) while each address belongs to `security.trusted_proxies`, and takes the resulting client address. By default `security.trusted_proxies` trusts loopback only (`127.0.0.0/8`, `::1/128`), so an unconfigured deployment never trusts forged `X-Forwarded-For` headers from private/VPN/campus clients.

When running behind a Kubernetes ingress controller or reverse proxy, explicitly configure its pod or proxy CIDR(s) via `ingress.trustedProxies` in Helm (or `settings.security.trusted_proxies`) and keep `ingress.trustedProxyHops` / `security.trusted_proxy_hops` set to the number of proxies in front of the API that append to `X-Forwarded-For` (typically `1` for an ingress controller alone, or `2` behind an external load balancer or CDN plus an ingress controller). Keeping `trusted_proxy_hops: 1` ensures that even if a real client connects from an internal or VPN address, the API stops after unwrapping the ingress proxy and does not read client-forged entries further left.

A [Docker Compose](../getting-started/install-docker.md) installation sets `security.trusted_proxies` to the subnet of the network between Caddy and the API server (`IDEKUBE_EDGE_SUBNET`) and `security.trusted_proxy_hops` to `1`. Caddy replaces the `X-Forwarded-For` a client sends with the client's address.

The chart gives the API servers a network policy that admits only the ingress controller (`networkPolicy.ingressNamespace`), the bundled worker's agents and the bundled Prometheus, and lets only the API servers and dedicated restore jobs (`app.kubernetes.io/component: restore`) reach PostgreSQL and Valkey; add other peers, such as your own Prometheus, under `networkPolicy.apiserverFrom`. Policies only hold where the cluster's network enforces them (see [Network](../administration/network.md#enforcement)): elsewhere, keep `trusted_proxies` narrowed strictly to the ingress controller's addresses. Valkey requires a password either way.

A Docker Compose installation publishes Caddy's ports alone. PostgreSQL and Valkey are on a Docker network with no route out that only the API server and `migrate` join, and the API server's ports, `8080` and the ops port `9090`, are reachable from the `idekube_edge` network only.

Behind Cloudflare or another proxy outside the cluster, either add its address ranges to `trusted_proxies` (and raise `trusted_proxy_hops` to match the proxy count), or set `security.client_ip_source` to a preset (`cf_connecting_ip`, `x_real_ip`, `true_client_ip`) or `custom` with `security.client_ip_header` (for example `Fly-Client-IP`; `X-Forwarded-For` is rejected as a custom header—use `x_forwarded_for` instead). Set a single-value header only if nothing can reach the ingress around that proxy: anyone who can is believed.

For workspace traffic through a worker's Envoy gateway behind an external load balancer or CDN, also set `worker.gateway.trustedHops` (or `gateway.trustedHops` on standalone workers) to the total number of proxies in front of Envoy that append to `X-Forwarded-For` (for example `2` for Cloudflare plus an ingress controller). Otherwise Envoy uses the external proxy's IP as the client address for its miss rate limiter.

## Request rates

| Setting | Default | Limits |
|---|---|---|
| `address_requests_per_minute` | `3000` | Requests of one client address. Many people may share an address, a classroom behind NAT for example. |
| `credential_requests_per_minute` | `600` | Requests made with one access or API token. |

A request over the limit is answered with `429`, the code `too_many_requests` and a `Retry-After` header. `0` turns a limit off. Workspace traffic is authorized by each worker's Envoy gateway through its agent's WebSocket link rather than through an API HTTP route, and uses the gateway's own miss limiter (see [Workspace access](../architecture/workspace-access.md#properties)).

## Guessing passwords and codes

Every password sign-in, every second-factor code and every password confirmation (changing the password, removing a second factor) takes one of the account's guesses before it is checked, so that concurrent attempts cannot slip under the limit. A complete sign-in gives the account its guesses back; knowing the password alone does not, so a second factor cannot be guessed by signing in again and again.

| Setting | Default | |
|---|---|---|
| `account_failures` | `5` | Guesses of one account within the window. |
| `address_failures` | `30` | Failed guesses from one address within the window, whichever account. |
| `failure_window_s` | `900` | The window. Afterwards one more guess is allowed every window divided by the limit: every three minutes by default. |

An address over its limit waits (`429`, `too_many_attempts`). An account over its limit waits too, unless Cloudflare Turnstile is on, in which case signing in asks for a challenge instead. Anybody may make an account wait by guessing its password; with Turnstile, its owner solves a challenge and signs in at once. Accounts that sign in through an identity provider are not affected.

An administrator sees on a user's page whether the account is blocked, and **Unblock sign-in** gives it its guesses back (`DELETE /v1/users/{user_id}/sign-in/failures`, recorded as `user.unblock`).

## Human verification

Human verification protects password sign-in, password reset, and device sign-in against automated guessing. Providers are configured under `security.captcha`; [Cloudflare Turnstile](https://developers.cloudflare.com/turnstile/) is supported first. Create a widget for the platform's host name in the Cloudflare dashboard, then:

```yaml title="values.yaml"
settings:
  security:
    captcha:
      provider: turnstile    # off or turnstile
      mode: failures         # failures or always
      turnstile:
        site_key: 0x4AAAAAAA...
        secret_key: 0x4AAAAAAA...
```

| Setting | Meaning |
|---|---|
| `provider: off` | Disabled. Accounts guessed at wait instead. |
| `provider: turnstile` + `mode: failures` | Password sign-in asks for a challenge once the account has used its guesses. |
| `provider: turnstile` + `mode: always` | Password sign-in, forgot-password, and device sign-in always ask for a challenge. |

The API checks each token with the configured provider, bound to the action (`login`, `forgot`, or `device`). When the verifier cannot be reached, the attempt is refused with `503` and `captcha_unavailable`: a challenge that cannot be checked was not passed. Sign-in through identity providers never asks for one. For Turnstile, the sign-in page loads the widget from `challenges.cloudflare.com`, which browsers must be able to reach.

With `always`, a command-line client that starts a [device sign-in](../using/cli.md#sign-in) (`POST /v1/auth/device`) is asked for one too, bound to the action `device`. `idkctl login` cannot answer it: its users sign in with an API token they made (`idkctl login --token`).

## Headers

Every API response carries `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store` unless the endpoint caches on purpose, and an `X-Request-ID` (the ingress's, when it sends one) that also appears in the API's logs.

The web UI is served with a Content Security Policy that allows scripts and frames only from the platform itself and from Cloudflare Turnstile, and with `X-Frame-Options: DENY`, `Strict-Transport-Security` and a `Permissions-Policy` that turns off the camera, microphone, location and payments.

## Git credentials and transport

When the [Git plugin](../plugins/git.md) is enabled, workspace credentials follow least privilege and stay off disk:

- **HTTPS by default, never embedded userinfo:** Provider URLs, token hosts, and repository URLs reject embedded credentials (`user:password@`) unconditionally and require `https://` unless an administrator explicitly enables `git.allow_insecure_http`.
- **In-memory Unix socket IPC:** The sidecar holds credentials strictly in memory (never writing a plaintext credentials file into `/run/idekube`) and serves them over `/run/idekube/git.sock` with `SO_PEERCRED` peer-UID verification rejecting `nobody` (UID `65534`).
- **Repository-scoped and mode-restricted:** Only workspaces in a user's personal team with attached repositories receive credentials, scoped via `credential.useHttpPath=true` to the exact attached `(scheme, host, path)`. Workspaces with zero repositories receive none, and `clone_only` credentials are purged from sidecar memory immediately after initial clone.
- **Upstream revocation on unlink:** Disconnecting a GitHub or GitLab account revokes the upstream OAuth grant or tokens outside any database transaction before removing the local record, failing closed unless the user explicitly confirms a forced local disconnect.

## Workspace network isolation

With workspace isolation enabled (the default), workspace `NetworkPolicy` rules block ingress from other workspaces and block default egress to private/internal networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`), CGNAT and internal cluster ranges (`100.64.0.0/10`, which also covers Alibaba Cloud metadata at `100.100.100.200/32`), link-local ranges (`169.254.0.0/16`, including IPv4 cloud metadata at `169.254.169.254/32`, and `fe80::/10`), and AWS IPv6 instance metadata (`fd00:ec2::254/128`), while always allowing essential platform connectivity (the worker's agent on its control/transfer port and configured cluster DNS on port 53) and any explicit administrator `allow` rules. See [Network](network.md) for rule precedence and CNI enforcement checks.

The platform seals workspace access and sidecar tokens with the installation key. When upgrading from plaintext storage, pause workspace creation and restarts until all API replicas have upgraded. Run `idekube reseal` to convert existing tokens before resuming. Earlier replicas cannot read newly sealed credentials.

## Rotating the secret key

`IDEKUBE_SECRET_KEY` signs tokens (access tokens, workspace tickets and workspace session cookies) and seals sensitive database columns at rest:

- worker sidecar mTLS CA private keys (`workers.ca_key`);
- two-step verification TOTP seeds (`users.totp_secret`);
- user and workspace environment variables (`variables.value`);
- cluster inter-node SSH private keys (`clusters.ssh_key`);
- user notification webhook URLs (`notification_user_webhooks.url_sealed`);
- Git plugin OAuth and personal access tokens (`git_accounts`);
- Canvas plugin LTI private keys, API client secrets and OAuth tokens (`canvas_keys`, `canvas_platforms`, `canvas_tokens`).

Release builds check both the current key and all previous keys. Each must contain at least 32 bytes and differ from the development fallback. The list of previous keys ignores blank entries and trims surrounding whitespace. Generate a strong key with `openssl rand -base64 36` and back it up outside the cluster on day one: without it, sealed data in database [backups](backups.md) cannot be opened.

To replace the key without downtime or data loss:

1. Generate a new key, set it as `secretKey`, and move the old key to `previousSecretKeys` (newest first):

   ```yaml title="values.yaml"
   secretKey: <new key>
   previousSecretKeys: [<old key>]
   ```

   Back the new key up outside the cluster or host, as the old one. With Docker Compose, set `IDEKUBE_SECRET_KEY` in `.env`, and `IDEKUBE_PREVIOUS_SECRET_KEYS`, whose line comes commented out, to the old key (comma-separated, newest first) instead.

2. Upgrade the release so all API server replicas load both keys. With Docker Compose, `docker compose up -d` restarts the one API server, which interrupts the platform for some seconds. Tokens and sealed values record which key made them: the platform signs and seals new values with `secretKey` while still verifying and opening values made with `previousSecretKeys`, so nobody is signed out and nothing sealed is lost. Values derived from the key, such as pseudonyms, follow the new key at once.
3. Re-encrypt every sealed database row under the new key by running `idekube reseal` (from a one-off pod or Kubernetes Job carrying the release's `IDEKUBE_DATABASE_URL`, `IDEKUBE_SECRET_KEY`, and `IDEKUBE_PREVIOUS_SECRET_KEYS`; with Docker Compose, `docker compose run --rm --no-deps apiserver reseal`), and confirm it exits cleanly. It prints how many rows of each module it sealed again, then the `total`; a second run prints `total: 0`.
4. Once `idekube reseal` has completed and existing tokens signed by the old key have expired (at most `auth.access_token_ttl_s` and `access.session_ttl_s`, typically a day), remove the old key from `previousSecretKeys` and upgrade again.

:::danger
Do **not** remove an old key from `previousSecretKeys` until `idekube reseal` has completed successfully. Dropping the old key while rows remain sealed under it permanently breaks worker sidecar mTLS CAs, locks out two-step verification users, and renders sealed variables, cluster SSH keys, user webhooks, and Git/Canvas credentials unreadable.
:::

