---
title: Workspace access
---

A workspace is an ordinary web application. It knows nothing about platform users. Each [worker](worker.md) runs a **gateway**, an Envoy next to its agent in the agent's pod, that serves every workspace of the worker on `<id>.<domain>` and has the agent authorize every request before passing it on. The agent asks the control plane over its link, and remembers the answer for a minute.

## The flow

```mermaid
sequenceDiagram
  actor B as Browser
  participant UI as Platform UI and API
  participant E as Gateway (Envoy)
  participant G as Agent
  participant W as Workspace
  B->>UI: POST /v1/workspaces/{id}/session
  UI-->>B: URL on the workspace host with ?idekube_ticket=...
  B->>E: GET that URL
  E->>G: ext_authz Check (host, path, cookies)
  G->>UI: Authorize over the link
  UI-->>G: allowed, Set-Cookie idekube_ws
  G-->>E: OK, add Set-Cookie
  E->>W: the request, with the workspace's access token
  W-->>B: response, with the session cookie
  B->>E: later requests, with the cookie
  E->>G: Check
  G-->>E: OK (remembered)
  E->>W: proxy
```

1. **Ticket.** The UI calls `POST /v1/workspaces/{id}/session` with the path to land on. The API checks that the caller may access the workspace and returns the workspace URL with a ticket in the `idekube_ticket` query parameter. The ticket is a signed token for the audience `ws:<id>`, valid for 60 seconds.
2. **Check.** For every request to a workspace host, Envoy calls the agent's ext_authz service. The agent takes the workspace id from the first label of the host. A workspace that does not run sends the visitor to `<external_url>/workspaces/<id>/open`, which says why and offers to start it. A request without any credential is refused there and then.
3. **Decision.** Otherwise the agent asks the control plane with every credential the request carries: the ticket, the `idekube_ws` cookie, and the `X-Idekube-Token` header. Any one of them admits the request when it is a valid token for this workspace, of an active user who owns it or holds `workspace:manage`, the workspace is not being deleted, and it runs on the worker that asks. A worker cannot vouch for another worker's workspaces.
4. **Session cookie.** When a ticket admitted the request, the response sets the `idekube_ws` cookie: a token for the same audience that lasts `access.session_ttl_s`. It is `HttpOnly`, `Secure` when the worker serves over HTTPS, scoped to that workspace's host, and `SameSite=Lax` by default (`access.cookie_same_site`). Setting `access.cookie_same_site` to `none` emits `SameSite=None; Secure; Partitioned` (CHIPS) on HTTPS workers so workspaces can run inside cross-origin iframes; non-HTTPS workers still fall back to `SameSite=Lax`.
5. **Without a session**, a page request is redirected to `<external_url>/workspaces/<id>/open` with the original path in the `rd` parameter. That page of the UI, which requires a platform sign-in, requests a new ticket for the same path and sends the browser back. Anything else, such as a script's request or a WebSocket, gets `401`.

## Properties

- **A session is bound to one workspace.** The token's audience is `ws:<id>`. A cookie from one workspace is rejected on another, and neither a ticket nor a workspace cookie is accepted by the API, whose access tokens have a different audience.
- **Workspaces cannot read each other's cookies**: the cookie is host-only and each workspace has its own host.
- **Pages of other sites cannot use them.** All workspaces are hosts of one domain, and so of one site to a browser, which sends a user's cookie for a workspace with a request another workspace's page makes. The gateway refuses with `403` state-changing requests (`POST`, `PUT`, `PATCH`, `DELETE`), requests to the sidecar (`/.idekube/`), and WebSocket upgrades whose `Origin` scheme and host match neither the workspace's own origin nor the platform's; a request without an `Origin`, which no browser makes for cross-origin requests, is not concerned. The gateway also strips the workspace session cookie before forwarding requests upstream to the workspace container so workspace code cannot read it.
- **Parent credentials.** Tickets, session cookies and sidecar tokens carry the parent sign-in session or API token and the account's credentials version. An API token must still belong to the active account and be unexpired. A gateway grant based on an API token applies only to the current request. Reopen a workspace to replace an older credential that lacks this binding.
- **Browser session decisions are remembered for one minute**, refusals for ten seconds, per workspace and set of credentials. Revoking access (disabling a user, deleting a workspace) therefore takes up to a minute to reach requests that are already authorized.
- **The control plane out of reach**, e.g. as it is upgraded, means that what was allowed in the last quarter of an hour still stands, so that a user's session is not cut off, and anything new is answered with `503`. Nothing is allowed by default when no decision was made.
- **Guessing is held back.** The gateway rate-limits new uncached credentials per client address and workspace, answering `429` above the limit. Envoy extracts the client address from `X-Forwarded-For`, trusting as many proxies in front of it as the worker chart's `gateway.trustedHops` says, by default the ingress controller when there is one.
- **Public paths bypass all of this.** Prefixes listed in a template's `public_paths`, such as the SSH tunnel, are served without authorization. They match whole path segments (`/pub` covers `/pub/x`, not `/public`), and paths are normalized before they are matched: `/pub/../admin` and `/pub/..%2Fadmin` are not public.
- **Nothing reaches a workspace but through its gateway.** Each start draws a new random **access token**. The workspace's container gets it as `IDEKUBE_ACCESS_TOKEN`, which makes the image's nginx refuse every request without it, except `/health` and the SSH tunnel; the gateway adds it to every request it passes on. Another pod that reaches the workspace's address directly gets `401`. The token is never sent to a browser.
- All tokens are signed with `IDEKUBE_SECRET_KEY` (HS256). Replacing `secretKey` without listing the previous key in `previousSecretKeys` ends every workspace session at once; [rotating the key](../administration/security.md#rotating-the-secret-key) with `previousSecretKeys` keeps existing sessions valid until they expire.

## The platform's pages and the sidecar

Under `/.idekube/` on its host, a workspace's gateway routes to the workspace's [sidecar](worker.md#the-sidecar), which serves its files and the state of its tasks to the platform's pages, and to [`idkctl`](../using/cli.md) and the [MCP server](../using/mcp.md), which ask for them the same way. These requests are authorized like any other. The pages send a token for the workspace, from `POST /v1/workspaces/{id}/token`, valid for a quarter of an hour, in the `X-Idekube-Token` header, which the gateway removes before passing the request on; the gateway answers their CORS preflights for the platform's origin before anything asks for credentials. A download is a navigation instead: the page asks for a session URL of the file, whose ticket admits it, and the browser saves what the workspace sends.

The sidecar serves only requests that carry the workspace's access token, which only the gateway adds, and confines every path to the workspace's volumes, through which no symbolic link leads out. The platform's pages may call workspace hosts: the frontend's Content-Security-Policy allows the local worker's domain, and those listed in the chart's `frontend.connectSources`.

## Activity

Every half a minute the agent reads from Envoy how many bytes each workspace's upstreams, the workspace and its sidecar, received and sent, and reports them. A workspace that exchanged at least `access.activity_bytes` (8 KiB by default) counts as in use. This covers page loads, the long-lived WebSockets of editors and terminals, and SSH through the tunnel alike, while the keep-alives of a tab nobody looks at stay below it.

The timestamps are buffered in Valkey. The `access.sweep_idle` job persists them once a minute and stops workspaces that have been idle for longer than their timeout.

## Requirements this places on a worker's cluster

- The wildcard workspace domain must reach the gateway: through the cluster's ingress controller (`gateway.ingress.enabled`, which any controller that passes WebSockets and forwards `X-Forwarded-For` can serve), or through the gateway's own Service of type `LoadBalancer` or `NodePort`, in which case the gateway terminates TLS itself with `workspaces.tlsSecret`.
- `platform.external_url` must be set, or visitors without a session are sent nowhere useful.
