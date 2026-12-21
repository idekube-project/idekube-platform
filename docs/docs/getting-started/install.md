---
title: Install with Helm
---

The chart is published as an OCI artifact at `oci://ghcr.io/idekube-project/charts/idekube-platform`. The images are `ghcr.io/idekube-project/idekube-platform-apiserver`, `-agent`, `-sidecar` and `-frontend` (plus `docker.io/envoyproxy/envoy:distroless-v1.40.2` for the worker gateway). The chart's `appVersion` selects the matching image tag.

The chart installs the control plane and, in the same cluster, one [worker](../administration/workers.md) named `local` where workspaces run. Workers in other clusters are added later with the `idekube-worker` chart.

## Requirements

- **Kubernetes `>= 1.29` and Helm `>= 3.8`** (workspaces run a native sidecar container; charts are published to an OCI registry).
- **A CNI that enforces Kubernetes `NetworkPolicy`**, such as Calico, Cilium or Antrea.
- **An ingress controller** for the platform host and, by default, the wildcard workspace domain, which routes workspace traffic to the local worker's gateway. Any controller that passes WebSockets and forwards `X-Forwarded-For` works; the chart's defaults assume ingress-nginx (`ingress.className`, `worker.gateway.ingress.className`).
  - Configure WebSocket idle timeouts of **`>= 3600s`** on **both** the platform host (for `/v1/workers/connect` agent links) and the workspace domain (for editors, terminals and SSH tunnels).
  - Set request body-size limits to **unlimited (`0`)** on the workspace ingress (for workspace file uploads) and at least **`16m`** on the platform ingress (otherwise uploads fail with `413`).
  - Set `ingress.trustedProxies` (wired into `security.trusted_proxies`) to your ingress controller's pod or proxy CIDR(s) so rate limits and audit logs record real client IPs (the API defaults to trusting loopback only and unwrapping `1` hop via `security.trusted_proxy_hops`). Behind an external load balancer or CDN such as Cloudflare, also configure `ingress.trustedProxyHops` / `security.client_ip_source` for the API and `worker.gateway.trustedHops` for the workspace gateway; see [Security](../administration/security.md#the-clients-address).
- **Two DNS records pointing at the ingress controller:**
  - the platform host, for example `idekube.example.org`;
  - a wildcard for the workspace domain, for example `*.ws.example.org`. Each workspace is served on `<id>.ws.example.org`.
- **TLS secrets (recommended for production):** a TLS secret for the platform host and a wildcard TLS secret for the workspace domain, both in the release namespace. Supply these public certificates separately from the internal API certificate.
  - Let's Encrypt wildcard certificates require a DNS-01 challenge.
  - A wildcard certificate for `*.example.org` matches only one subdomain level and does **not** cover `*.ws.example.org`; issue a certificate covering `*.ws.example.org` (or serve workspaces one level below the apex).
  - Serve workspaces over HTTPS whenever the platform is served over HTTPS: plain HTTP workspaces are blocked by browser Mixed Content rules, breaking file browsing and task logs from the platform UI.
- **A StorageClass** for PostgreSQL, Valkey and workspace volumes (the cluster default is used unless you choose one):
  - Must support **dynamic provisioning** and **`allowVolumeExpansion: true`** (the default `standard` volume class has `expandable: true`).
  - Shared volumes and multi-node clusters require a **`ReadWriteMany`**-capable StorageClass.
  - Review the StorageClass `reclaimPolicy` (`Delete` vs `Retain`) so deleting a claim or uninstalling a test release does not cause unexpected data loss.
- **Baseline sizing and overcommit:** reserve at least 2 vCPU and 4 GiB RAM for the control plane and local worker before user workspaces. By default `worker.memory_overcommit` is `4` (workspace pods request a quarter of their memory limit), which increases density but allows memory contention to OOM-kill workspaces; lower it towards `1` where OOM kills are unacceptable.
- **Cluster-scoped RBAC:** installing the chart creates the workspaces `Namespace` (`<release>-workspaces`, annotated `helm.sh/resource-policy: keep`) and a `ClusterRole` for the worker agent granting read-only `nodes`, `storageclasses` and `runtimeclasses` (for inventory) plus least-privilege `nodes/stats` and `nodes/metrics` (instead of `nodes/proxy`) when `worker.agent.usage: true`. `agent.selfUpgrade` grants `deployments` updates only on standalone remote workers in their own namespace, never on the bundled local worker. The API server itself holds no Kubernetes API permissions (`automountServiceAccountToken: false`).

:::caution CNI NetworkPolicy enforcement
On CNIs that do not enforce `NetworkPolicy` (such as Flannel or default `kind`), `networkPolicy.enabled: true` and workspace network isolation are silent no-ops — leaving PostgreSQL, Valkey, the API server (including trusted-proxy `X-Forwarded-For` handling), sidecar ports and cross-tenant workspace traffic exposed. Check the **Workers** or **Network** page after install to confirm enforcement; see [Network](../administration/network.md#enforcement).
:::

:::caution Ingress namespace
Set `networkPolicy.ingressNamespace` to the controller's namespace, for example `ingress-nginx`. The empty default allows ingress from any namespace except the workspaces namespace. Set `ingress.className` explicitly if your controller is not ingress-nginx.
:::

:::caution Bundled PostgreSQL and Valkey are not HA
The bundled PostgreSQL and Valkey are single-replica instances intended for evaluation and small deployments. For production high availability, disable them and connect external managed or replicated services; see [High availability](../administration/high-availability.md).
:::

The local worker connects over HTTPS to `<release>-apiserver-tls.<namespace>.svc.cluster.local:8443`. Allow this traffic in any extra network policies. For remote workers, enable public TLS and protect the upstream hop from the ingress controller. With the default class or `nginx`, the chart assumes ingress-nginx. A separate Ingress routes exactly `/v1/workers/connect` over HTTPS and validates the upstream hostname and certificate. The web UI and other API paths keep their existing routes.

For another controller, set its class name and configure an equivalent verified HTTPS upstream for the worker path. Set `ingress.workerTLS.enabled=true` with controller-specific `ingress.workerTLS.annotations` when supported, or provide this exact route externally. With the route disabled the general `/v1` ingress forwards HTTP.

## Install

Create a values file:

```yaml title="values.yaml"
ingress:
  host: idekube.example.org
  tls:
    enabled: true
    secretName: idekube-tls

worker:
  workspaces:
    domain: ws.example.org
    tlsSecret: idekube-ws-tls
```

Install a released version (chart versions have no `v` prefix):

```shell
helm install idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> \
  --namespace idekube --create-namespace \
  --values values.yaml
```

Every API server pod runs `idekube migrate` in an init container before it serves: this applies database migrations and creates the first administrator. Then continue with [First sign-in](first-sign-in.md).

## Main values

| Value | Default | Meaning |
|---|---|---|
| `ingress.enabled` | `true` | Create the Ingress for the platform host. |
| `ingress.className` | `""` | Ingress class of the platform Ingress. Set `worker.gateway.ingress.className` for workspaces. |
| `ingress.host` | `idekube.example.org` | Where users reach the platform. |
| `ingress.trustedProxies`, `.trustedProxyHops` | `[]`, `""` (backend default `1`) | CIDRs of proxies in front of the API (`security.trusted_proxies`) and maximum `X-Forwarded-For` hops (`security.trusted_proxy_hops`); see [Security](../administration/security.md#the-clients-address). |
| `ingress.annotations` | `{}` | Annotations on the platform Ingress. |
| `ingress.tls.enabled`, `ingress.tls.secretName` | `false`, `""` | Serve the platform over HTTPS with this secret. |
| `global.controlPlaneTLS.enabled` | `true` | Serve HTTPS internally. Set to `false` only in development to allow the bundled agent to send credentials in plaintext. |
| `global.controlPlaneTLS.existingSecret`, `.existingCASecret` | `""`, `""` | Optional existing Secrets for the API server key pair and CA bundle. Supply both together. |
| `ingress.workerTLS.enabled`, `.annotations` | automatic, `{}` | Route worker connections through an HTTPS upstream. Enabled automatically with internal TLS for the empty or `nginx` class. |
| `worker.enabled` | `true` | Install the worker `local` in this cluster. Without it, enroll a worker before anyone can create a workspace. |
| `worker.workspaces.namespace` | `""` | Namespace workspaces run in. Empty is `<release>-workspaces`, apart from the agent, whose permissions there never reach the platform's own objects; the chart creates it unless it is the release namespace. |
| `worker.workspaces.domain` | `""` | Workspace domain. Empty leaves workspaces running but unreachable. |
| `worker.workspaces.scheme` | `https` | Scheme of workspace URLs. |
| `worker.workspaces.tlsSecret` | `""` | Secret in the release namespace with a certificate for `*.<domain>`. Empty serves workspaces over plain HTTP. |
| `worker.gateway.ingress.enabled`, `.className` | `true`, `nginx` | Route the workspace domain to the gateway through this ingress class. |
| `frontend.connectSources` | `[]` | Workspace domains of other workers, e.g. `https://*.ws.gpu.example.org`, which the platform's pages call for files and tasks. The local worker's is included. |
| `worker.agent.replicas` | `2` | Agents of the local worker; see [Workers](../administration/workers.md#agents). |
| `admin.username`, `admin.password` | `admin`, `""` | First administrator. The password is generated when empty. |
| `secretKey` | `""` | Key (`>= 32` bytes) that signs tokens and seals stored secrets. Generated when empty; generate with `openssl rand -base64 36`. |
| `previousSecretKeys` | `[]` | Keys `secretKey` replaced, newest first; see [Security](../administration/security.md#rotating-the-secret-key). |
| `settings` | `{}` | Deployment-level [runtime settings](../administration/settings.md). |
| `apiserver.replicas` | `1` | See [High availability](../administration/high-availability.md). |
| `apiserver.logLevel` | `INFO` | Log level of the API server. |
| `postgresql.enabled`, `externalDatabase.url` | `true`, `""` | Bundled PostgreSQL, or an external one. |
| `valkey.enabled`, `externalValkey.url` | `true`, `""` | Bundled Valkey, or an external one. |
| `prometheus.enabled`, `filebeat.enabled` | `false` | See [Observability](../administration/observability.md). |
| `networkPolicy.enabled`, `.ingressNamespace`, `.apiserverFrom` | `true`, `""`, `[]` | Network policies that admit only the ingress controller and the platform's own pods to the API servers, PostgreSQL and Valkey; see [Security](../administration/security.md#the-clients-address). Set the namespace of your ingress controller. |
| `global.imageRegistry`, `global.imagePullSecrets` | `""`, `[]` | See [Air-gapped installs](../administration/air-gapped.md). |

`deploy/helm/idekube-platform/values.yaml` in the repository lists every value.

The chart turns `ingress.host` and `ingress.tls.enabled` into the runtime setting `platform.external_url`. The workspace domain and scheme are reported by the local worker's agent.

## Generated secrets

Helm creates a private CA and a matching API certificate valid for 3,650 days. Helm reuses two Secrets on upgrade. `<release>-apiserver-tls` holds `tls.crt` and `tls.key` for the API server alone. `<release>-apiserver-tls-ca` holds only `ca.crt` for the agent and the ingress controller. The CA signing key is discarded. For GitOps, use the two existing Secret settings and issue the certificate for the internal service hostname above. Monitor expiry and rotate the certificate before it expires. When changing the CA, first deploy a bundle containing both CAs and restart the agents. Then update the serving certificate and restart the API pods. Remove the previous CA from the bundle and restart the agents once all API pods use the new certificate.

The release secret (named after the release, `idekube` above) holds `secret-key`, `admin-password`, `postgres-password`, `valkey-password`, `worker-token` (the local worker's), `database-url` and `valkey-url`. Generated values are read back from the existing secret on every upgrade, so they stay stable.

:::danger Back up `secretKey` outside the cluster on Day 1
Generate `secretKey` yourself with `openssl rand -base64 36` — or read the generated `secret-key` from the release secret immediately after install — and store a copy in an external vault or password manager. `secretKey` is **not** included in database [backups](../administration/backups.md); losing it makes sealed worker mTLS CAs, 2FA seeds, environment variables, cluster SSH keys, user webhooks, and Git/Canvas tokens unrecoverable.
:::

:::caution GitOps and `helm template`
Reading the secret back relies on Helm's `lookup`, which returns nothing when templates are rendered without cluster access (`helm template`, Argo CD, Flux). In that case either reference a pre-created Secret with `global.existingSecret`, or set `secretKey`, `admin.password`, `postgresql.password`, `valkey.password` and `worker.token` explicitly (or use `externalDatabase.url`, `externalValkey.url` and `worker.enabled=false` with a standalone `idekube-worker` release referencing `existingSecret`), otherwise every sync regenerates credentials and breaks Valkey authentication and the local worker link.
:::

Changing `secretKey` alone invalidates every access token and workspace session, and leaves what it sealed unreadable; [rotate it](../administration/security.md#rotating-the-secret-key) with `previousSecretKeys` and `idekube reseal` instead.

## Upgrade

```shell
helm upgrade idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> --namespace idekube --values values.yaml
```

During an upgrade from an HTTP-only release, the existing API service on port 8080 remains available to older agents. The HTTPS service selects only updated API replicas. To avoid a gap for remote agents, keep `ingress.workerTLS.enabled=false` on the first upgrade and enable the verified ingress route once the TLS service is ready.

Migrations run automatically when the new pods start. Concurrent replicas serialize the migration in the database.
