---
title: Workspace access
---

A workspace is an ordinary web application behind an Ingress. It knows nothing about platform users. The platform protects it with ingress-nginx's external authentication: before proxying a request, the ingress controller asks the API server whether it may pass.

## The flow

```mermaid
sequenceDiagram
  actor B as Browser
  participant UI as Platform UI and API
  participant N as ingress-nginx
  participant A as API server (auth endpoint)
  participant W as Workspace
  B->>UI: POST /v1/workspaces/{id}/session
  UI-->>B: URL on the workspace host with ?idekube_ticket=...
  B->>N: GET that URL
  N->>A: GET /v1/auth/workspace (X-Original-URL, cookies)
  A-->>N: 200 + Set-Cookie idekube_ws
  N->>W: proxy the request
  W-->>B: response, with the session cookie
  B->>N: later requests, with the cookie
  N->>A: GET /v1/auth/workspace (unless cached)
  A-->>N: 200
  N->>W: proxy
```

1. **Ticket.** The UI calls `POST /v1/workspaces/{id}/session` with the path to land on. The API checks that the caller may access the workspace and returns the workspace URL with a ticket in the `idekube_ticket` query parameter. The ticket is a signed token for the audience `ws:<id>`, valid for 60 seconds.
2. **Authorization request.** For every request to the workspace host, the worker's ingress-nginx calls `GET /v1/auth/workspace` on the API server's address as the worker reaches it (`worker.auth_url`) and passes the original URL and the cookies.
3. **Decision.** The API server takes the workspace id from the first label of the host name and looks for a token: the ticket in the query string, or else the `idekube_ws` cookie. It admits the request when the token is valid for this workspace, the user is active, the workspace exists and is not being deleted, and the user owns it or holds `workspace:manage`.
4. **Session cookie.** When the request was admitted with a ticket, the response sets the `idekube_ws` cookie: a token for the same audience that lasts `auth.workspace_session_ttl_s`. It is `HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS, and scoped to that workspace's host. The ingress controller forwards it to the browser.
5. **Without a session**, the API server answers `401` and the ingress controller redirects the browser to `<external_url>/workspaces/<id>/open` with the original URL in the `rd` parameter. That page of the UI, which requires a platform sign-in, requests a new ticket for the same path and sends the browser back.

## Properties

- **A session is bound to one workspace.** The token's audience is `ws:<id>`. A cookie from one workspace is rejected on another, and neither a ticket nor a workspace cookie is accepted by the API, whose access tokens have a different audience.
- **Workspaces cannot read each other's cookies**: the cookie is host-only and each workspace has its own host.
- **Decisions are cached for one minute** by the ingress controller, keyed by host, session cookie and ticket. Revoking access (disabling a user, deleting a workspace) therefore takes up to a minute to reach requests that are already authorized.
- **Every decision that reaches the API server counts as activity.** The timestamp is buffered in Valkey, not written to PostgreSQL, because this is on the path of proxied requests. The `workspace.sweep_idle` job persists the buffer once a minute and stops workspaces that have been idle for longer than their timeout.
- **Public paths bypass all of this.** Prefixes listed in a template's `public_paths` are served by a second Ingress without authentication annotations.
- All tokens are signed with `IDEKUBE_SECRET_KEY` (HS256). Rotating the key ends every workspace session.

## Requirements this places on the cluster

- The ingress controller must be ingress-nginx, with the wildcard workspace domain routed to it.
- `worker.auth_url` must be reachable from the worker's ingress controller. For the local worker it is a fully qualified Service name, because the controller does not apply the cluster's DNS search domains; the chart sets it to `http://<release>-apiserver.<namespace>.svc.cluster.local:8080`. A worker in another cluster overrides it with the control plane's public URL.
- `platform.external_url` must be set, or visitors without a session get an error instead of a redirect to sign in.
