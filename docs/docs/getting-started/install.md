---
title: Install with Helm
---

The chart is published as an OCI artifact at `oci://ghcr.io/idekube-project/charts/idekube-platform`. The images are `ghcr.io/idekube-project/idekube-platform-apiserver`, `-agent` and `-frontend`. The chart's `appVersion` selects the matching image tag.

The chart installs the control plane and, in the same cluster, one [worker](../administration/workers.md) named `local` where workspaces run. Workers in other clusters are added later with the `idekube-worker` chart.

## Requirements

- A Kubernetes cluster and Helm 3 with OCI support.
- **ingress-nginx.** Workspaces are protected with its external authentication annotations (`nginx.ingress.kubernetes.io/auth-url` and related). Another ingress controller can route the platform itself but will not protect workspaces.
- **Two DNS records pointing at the ingress controller:**
  - the platform host, for example `idekube.example.org`;
  - a wildcard for the workspace domain, for example `*.ws.example.org`. Each workspace is served on `<id>.ws.example.org`.
- A StorageClass for PostgreSQL, Valkey and workspace volumes. The cluster default is used unless you choose one.
- For HTTPS: a TLS secret for the platform host in the release namespace, and a wildcard TLS secret for the workspace domain in the workspaces namespace. The chart does not create certificates.

The ingress controller calls the API server's Service inside the cluster to authorize every workspace request, and the local worker's agent dials it, so network policies must allow that traffic.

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
| `worker.workspaces.namespace` | `""` | Namespace workspaces run in. Empty uses the release namespace; any other namespace is created by the chart. |
| `worker.workspaces.domain` | `""` | Workspace domain. Empty leaves workspaces running but unreachable. |
| `worker.workspaces.scheme` | `https` | Scheme of workspace URLs. |
| `worker.workspaces.tlsSecret` | `""` | Secret in the workspaces namespace with a certificate for `*.<domain>`. Empty serves workspaces over plain HTTP. |
| `worker.agent.replicas` | `1` | Agents of the local worker; see [Workers](../administration/workers.md#agents). |
| `admin.username`, `admin.password` | `admin`, `""` | First administrator. The password is generated when empty. |
| `secretKey` | `""` | Key that signs tokens. Generated when empty. |
| `settings` | `{}` | Deployment-level [runtime settings](../administration/settings.md). |
| `apiserver.replicas` | `1` | See [High availability](../administration/high-availability.md). |
| `apiserver.logLevel` | `INFO` | Log level of the API server. |
| `postgresql.enabled`, `externalDatabase.url` | `true`, `""` | Bundled PostgreSQL, or an external one. |
| `valkey.enabled`, `externalValkey.url` | `true`, `""` | Bundled Valkey, or an external one. |
| `prometheus.enabled`, `filebeat.enabled` | `false` | See [Observability](../administration/observability.md). |
| `global.imageRegistry`, `global.imagePullSecrets` | `""`, `[]` | See [Air-gapped installs](../administration/air-gapped.md). |

`deploy/helm/idekube-platform/values.yaml` in the repository lists every value.

The chart turns some of these values into runtime settings: `platform.external_url` from `ingress.host` and `ingress.tls.enabled`; `worker.ingress_class`, `worker.tls_secret` and `worker.auth_url` from the ingress class, the workspace TLS secret and the API server's Service name. The workspace domain and scheme are reported by the local worker's agent.

## Generated secrets

The release secret (named after the release, `idekube` above) holds `secret-key`, `admin-password`, `postgres-password`, `worker-token` (the local worker's), `database-url` and `valkey-url`. Generated values are read back from the existing secret on every upgrade, so they stay stable.

:::caution
Reading the secret back relies on Helm's `lookup`, which returns nothing when templates are rendered without cluster access (`helm template`, some GitOps tools). In that case set `secretKey`, `admin.password` and `postgresql.password` explicitly, otherwise each render produces new values.
:::

Changing `secretKey` invalidates every access token and workspace session.

## Upgrade

```shell
helm upgrade idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --version <version> --namespace idekube --values values.yaml
```

Migrations run automatically when the new pods start. Concurrent replicas serialize the migration in the database.
