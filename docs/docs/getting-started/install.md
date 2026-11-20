---
title: Install with Helm
---

The chart is published as an OCI artifact at `oci://ghcr.io/idekube-project/charts/idekube-platform`. The images are `ghcr.io/idekube-project/idekube-platform-apiserver`, `-agent` and `-frontend`. The chart's `appVersion` selects the matching image tag.

The chart installs the control plane and, in the same cluster, one [worker](../administration/workers.md) named `local` where workspaces run. Workers in other clusters are added later with the `idekube-worker` chart.

## Requirements

- A Kubernetes cluster of version 1.29 or later (workspaces run a native sidecar), and Helm 3 with OCI support.
- An ingress controller for the platform host and, by default, the wildcard workspace domain, which it routes to the local worker's gateway. Any controller that passes WebSockets and forwards `X-Forwarded-For` will do; the chart's defaults assume ingress-nginx (`ingress.className`, `worker.gateway.ingress.className`).
- **Two DNS records pointing at the ingress controller:**
  - the platform host, for example `idekube.example.org`;
  - a wildcard for the workspace domain, for example `*.ws.example.org`. Each workspace is served on `<id>.ws.example.org`.
- A StorageClass for PostgreSQL, Valkey and workspace volumes. The cluster default is used unless you choose one.
- For HTTPS: a TLS secret for the platform host and a wildcard TLS secret for the workspace domain, both in the release namespace. The chart does not create certificates.

The local worker's agent dials the API server's Service inside the cluster, so network policies must allow that traffic.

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
| `ingress.className` | `nginx` | Ingress class of the platform and of workspaces. |
| `ingress.host` | `idekube.example.org` | Where users reach the platform. |
| `ingress.annotations` | `{}` | Extra annotations on the platform Ingress. |
| `ingress.tls.enabled`, `ingress.tls.secretName` | `false`, `""` | Serve the platform over HTTPS with this secret. |
| `worker.enabled` | `true` | Install the worker `local` in this cluster. Without it, enroll a worker before anyone can create a workspace. |
| `worker.workspaces.namespace` | `""` | Namespace workspaces run in. Empty is `<release>-workspaces`, apart from the agent, whose permissions there never reach the platform's own objects; the chart creates it unless it is the release namespace. |
| `worker.workspaces.domain` | `""` | Workspace domain. Empty leaves workspaces running but unreachable. |
| `worker.workspaces.scheme` | `https` | Scheme of workspace URLs. |
| `worker.workspaces.tlsSecret` | `""` | Secret in the release namespace with a certificate for `*.<domain>`. Empty serves workspaces over plain HTTP. |
| `worker.gateway.ingress.enabled`, `.className` | `true`, `nginx` | Route the workspace domain to the gateway through this ingress class. |
| `frontend.connectSources` | `[]` | Workspace domains of other workers, e.g. `https://*.ws.gpu.example.org`, which the platform's pages call for files and tasks. The local worker's is included. |
| `worker.agent.replicas` | `1` | Agents of the local worker; see [Workers](../administration/workers.md#agents). |
| `admin.username`, `admin.password` | `admin`, `""` | First administrator. The password is generated when empty. |
| `secretKey` | `""` | Key that signs tokens and seals stored secrets. Generated when empty. |
| `previousSecretKeys` | `[]` | Keys `secretKey` replaced, newest first; see [Security](../administration/security.md#rotating-the-secret-key). |
| `settings` | `{}` | Deployment-level [runtime settings](../administration/settings.md). |
| `apiserver.replicas` | `1` | See [High availability](../administration/high-availability.md). |
| `apiserver.logLevel` | `INFO` | Log level of the API server. |
| `postgresql.enabled`, `externalDatabase.url` | `true`, `""` | Bundled PostgreSQL, or an external one. |
| `valkey.enabled`, `externalValkey.url` | `true`, `""` | Bundled Valkey, or an external one. |
| `prometheus.enabled`, `filebeat.enabled` | `false` | See [Observability](../administration/observability.md). |
| `networkPolicy.enabled`, `.ingressNamespace`, `.apiserverFrom` | `true`, `ingress-nginx`, `[]` | Network policies that admit only the ingress controller and the platform's own pods to the API servers, PostgreSQL and Valkey; see [Security](../administration/security.md#the-clients-address). Set the namespace of your ingress controller. |
| `global.imageRegistry`, `global.imagePullSecrets` | `""`, `[]` | See [Air-gapped installs](../administration/air-gapped.md). |

`deploy/helm/idekube-platform/values.yaml` in the repository lists every value.

The chart turns `ingress.host` and `ingress.tls.enabled` into the runtime setting `platform.external_url`. The workspace domain and scheme are reported by the local worker's agent.

## Generated secrets

The release secret (named after the release, `idekube` above) holds `secret-key`, `admin-password`, `postgres-password`, `valkey-password`, `worker-token` (the local worker's), `database-url` and `valkey-url`. Generated values are read back from the existing secret on every upgrade, so they stay stable.

:::caution
Reading the secret back relies on Helm's `lookup`, which returns nothing when templates are rendered without cluster access (`helm template`, some GitOps tools). In that case set `secretKey`, `admin.password` and `postgresql.password` explicitly, otherwise each render produces new values.
:::

Changing `secretKey` alone invalidates every access token and workspace session, and leaves what it sealed unreadable; [rotate it](../administration/security.md#rotating-the-secret-key) instead.

## Upgrade

```shell
helm upgrade idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> --namespace idekube --values values.yaml
```

Migrations run automatically when the new pods start. Concurrent replicas serialize the migration in the database.
