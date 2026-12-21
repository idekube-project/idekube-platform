---
title: 工作空间访问
---

工作空间是一个普通的 Web 应用程序，对平台用户一无所知。每个[工作节点](worker.md)都运行一个**网关**，即 Agent 所在 Pod 中、位于 Agent 旁边的 Envoy。该网关在 `<id>.<domain>` 上为工作节点的所有工作空间提供服务，并在转发每个请求前让 Agent 对其进行授权。Agent 通过其连接询问控制平面，并将答案记住一分钟。

## 流程 {#the-flow}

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

1. **票据。** UI 调用 `POST /v1/workspaces/{id}/session`，并传入要到达的路径。API 检查调用方是否可访问该工作空间，并返回在 `idekube_ticket` 查询参数中带有票据的工作空间 URL。票据是受众为 `ws:<id>` 的签名令牌，有效期为 60 秒。
2. **检查。** 对于发往工作空间主机的每个请求，Envoy 都会调用 Agent 的 ext_authz 服务。Agent 从主机名的第一个标签中取得工作空间 ID。如果工作空间未运行，访客会被送到 `<external_url>/workspaces/<id>/open`，该页面会说明原因并提供启动方式。没有任何凭据的请求会被当场拒绝。
3. **决定。** 否则，Agent 会将请求携带的所有凭据发给控制平面：票据、`idekube_ws` Cookie 和 `X-Idekube-Token` 请求头。只要其中任意一个是此工作空间的有效令牌，且属于拥有该工作空间或持有 `workspace:manage` 的活跃用户，同时工作空间未被删除并运行在发起询问的工作节点上，请求就会获得许可。一个工作节点不能为另一个工作节点的工作空间作证。
4. **会话 Cookie。** 当票据允许请求通过时，响应会设置 `idekube_ws` Cookie：一个受众相同、有效期为 `access.session_ttl_s` 的令牌。它是 `HttpOnly`；当工作节点通过 HTTPS 提供服务时为 `Secure`；作用域限定在该工作空间的主机；默认为 `SameSite=Lax`（`access.cookie_same_site`）。将 `access.cookie_same_site` 设为 `none` 时，HTTPS 工作节点会发出 `SameSite=None; Secure; Partitioned`（CHIPS），使工作空间可以运行在跨源 iframe 中；非 HTTPS 工作节点仍回退到 `SameSite=Lax`。
5. **没有会话时**，页面请求会重定向到 `<external_url>/workspaces/<id>/open`，原始路径放在 `rd` 参数中。UI 的这个页面要求登录平台，它会为同一路径请求一张新票据，并让浏览器返回工作空间。其他请求（例如脚本请求或 WebSocket）会得到 `401`。

## 属性 {#properties}

- **会话绑定到一个工作空间。** 令牌的受众为 `ws:<id>`。一个工作空间的 Cookie 会在另一个工作空间上被拒绝；API 也不接受票据或工作空间 Cookie，因为 API 访问令牌的受众不同。
- **工作空间无法读取彼此的 Cookie**：Cookie 仅限主机，且每个工作空间都有自己的主机。
- **其他网站的页面无法使用这些 Cookie。** 所有工作空间都是同一个域下的主机，因此对浏览器而言属于同一个站点；一个工作空间的页面发出请求时，浏览器会附上用户在另一个工作空间的 Cookie。对于 `Origin` 的协议和主机既不与工作空间自身源匹配、也不与平台源匹配的请求，网关会以 `403` 拒绝其中的状态变更请求（`POST`、`PUT`、`PATCH`、`DELETE`）、发往 Sidecar 的请求（`/.idekube/`）和 WebSocket 升级请求。没有 `Origin` 的请求不受影响，因为浏览器不会为跨源请求省略该请求头。网关还会在向上游工作空间容器转发请求前移除工作空间会话 Cookie，使工作空间代码无法读取它。
- **父凭据。** 票据、会话 Cookie 和 Sidecar 令牌都绑定到签发时的登录会话或 API 令牌及账号凭据版本。API 令牌必须仍属于该活跃账号且未过期。通过 API 令牌获得的授权仅对本次请求有效。旧凭据缺少此绑定时，请重新打开工作空间。
- **浏览器会话的授权决定会记住一分钟**，拒绝决定会记住十秒，按工作空间和凭据集合分别缓存。因此，撤销访问（禁用用户、删除工作空间）最多需要一分钟才能影响已经获得授权的请求。
- **无法访问控制平面时**（例如控制平面升级期间），过去一刻钟内获得许可的请求仍可继续，以免用户的会话中断；任何新请求都会得到 `503`。没有作出决定时，默认不允许任何请求。
- **猜测行为会受到抑制。** 网关按客户端地址和工作空间，对新的未缓存凭据实施速率限制，超过限制时返回 `429`。Envoy 从 `X-Forwarded-For` 提取客户端地址，信任的其前方代理跳数由工作节点 chart 的 `gateway.trustedHops` 指定，默认信任入口控制器（如果存在）。
- **公共路径绕过上述所有机制。** 模板的 `public_paths` 中列出的前缀（例如 SSH 隧道）无需授权即可访问。它们匹配完整的路径段（`/pub` 涵盖 `/pub/x`，但不涵盖 `/public`），且路径在匹配前会规范化：`/pub/../admin` 和 `/pub/..%2Fadmin` 不是公共路径。
- **只有通过网关才能到达工作空间。** 每次启动都会生成新的随机**访问令牌**。工作空间容器通过 `IDEKUBE_ACCESS_TOKEN` 获得该令牌，镜像中的 nginx 会拒绝每个未携带它的请求，但 `/health` 和 SSH 隧道除外；网关会将它添加到每个转发的请求中。另一个直接访问工作空间地址的 Pod 会得到 `401`。该令牌绝不会发送给浏览器。
- 所有令牌都使用 `IDEKUBE_SECRET_KEY`（HS256）签名。如果替换 `secretKey` 时未在 `previousSecretKeys` 中列出旧密钥，所有工作空间会话会立即结束；使用 `previousSecretKeys` [轮换密钥](../administration/security.md#rotating-the-secret-key)可让现有会话在到期前保持有效。

## 平台页面与 Sidecar {#the-platforms-pages-and-the-sidecar}

在工作空间主机的 `/.idekube/` 下，其网关会路由到工作空间的 [Sidecar](worker.md#the-sidecar)，由后者向平台页面、[`idkctl`](../using/cli.md) 和 [MCP 服务器](../using/mcp.md)提供工作空间文件和任务状态，后两者以相同方式请求这些内容。这些请求的授权方式与其他请求相同。页面通过 `POST /v1/workspaces/{id}/token` 获取一个有效期为一刻钟的工作空间令牌，并将其放在 `X-Idekube-Token` 请求头中发送；网关会在转发前移除该请求头。网关会在任何环节要求凭据之前，响应这些页面针对平台源的 CORS 预检请求。下载则改用导航方式：页面请求文件的会话 URL，其中的票据允许请求通过，浏览器随后保存工作空间发送的内容。

Sidecar 只响应携带工作空间访问令牌的请求，而该令牌只由网关添加；它将所有路径限制在工作空间的存储卷内，任何符号链接都不能借此越界。平台页面可以调用工作空间主机：前端的 Content-Security-Policy 允许本地工作节点的域，以及 chart 的 `frontend.connectSources` 中列出的域。

## 活动 {#activity}

Agent 每半分钟从 Envoy 读取每个工作空间的上游（工作空间及其 Sidecar）接收和发送的字节数并上报。收发字节数至少达到 `access.activity_bytes`（默认 8 KiB）的工作空间计为正在使用。页面加载、编辑器和终端的长连接 WebSocket，以及通过隧道进行的 SSH 都涵盖在内，而无人查看的标签页所发送的保活流量低于该阈值。

时间戳缓冲在 Valkey 中。`access.sweep_idle` 任务每分钟将它们持久化，并停止空闲时间已超过其超时时间的工作空间。

## 这对工作节点集群的要求 {#requirements-this-places-on-a-workers-cluster}

- 工作空间通配域必须能够到达网关：可以通过集群的入口控制器（`gateway.ingress.enabled`，任何能传递 WebSocket 并转发 `X-Forwarded-For` 的控制器均可胜任），也可以通过网关自身类型为 `LoadBalancer` 或 `NodePort` 的 Service；后一种情况下，网关使用 `workspaces.tlsSecret` 自行终止 TLS。
- 必须设置 `platform.external_url`，否则没有会话的访客将无法被送到有用的地址。
