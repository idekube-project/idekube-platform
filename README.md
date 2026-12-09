# IDEKube Platform

[![CI](https://github.com/idekube-project/idekube-platform/actions/workflows/ci.yml/badge.svg)](https://github.com/idekube-project/idekube-platform/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/idekube-project/idekube-platform)](https://github.com/idekube-project/idekube-platform/releases)
[![Docs](https://img.shields.io/badge/docs-docs.idekube.io-26707f)](https://docs.idekube.io)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

**Browser-based development workspaces on your own Kubernetes cluster.**

IDEKube Platform is the control plane for the
[idekube-container](https://github.com/idekube-project/idekube-container) image
family: VS Code, JupyterLab, a full Linux desktop or an AI-agent shell, one per
user, on shared CPUs, GPUs and NPUs. Users sign in, pick a template and get a
workspace on its own hostname; the platform takes care of quotas, storage,
access control, idle shutdown and the audit trail.

[Website](https://idekube.io) · [Documentation](https://docs.idekube.io) ·
[Releases](https://github.com/idekube-project/idekube-platform/releases) ·
[Changelog](CHANGELOG.md)

![The Workspaces page: a team's quota and its workspaces, running and stopped](docs/docs/using/img/workspaces.png)

<table>
  <tr>
    <td width="50%"><img src="docs/docs/using/img/workspace-create.png" alt="Create workspace: the templates to choose from, and the team's quota after creating it" /></td>
    <td width="50%"><img src="docs/docs/using/img/volumes.png" alt="The Volumes page: a team's volumes, where each is mounted and whether it is placed" /></td>
  </tr>
  <tr>
    <td align="center">A workspace from a reviewed template, within the team's quota</td>
    <td align="center">Volumes that outlive their workspaces, shared and archived</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/docs/administration/img/workers.png" alt="The Workers page: each cluster's status, workspace domain, capacity and agent version" /></td>
    <td width="50%"><img src="docs/docs/administration/img/settings.png" alt="The Settings page: sections in groups, one shown as a form" /></td>
  </tr>
  <tr>
    <td align="center">Several clusters, each a worker whose agent dials out</td>
    <td align="center">Settings changed at runtime, as forms</td>
  </tr>
</table>

## Highlights

- **Self-service workspaces** from reviewed, versioned templates, with
  resources that can be changed after creation and an idle stop.
- **Volumes that outlive a workspace**: shared with a team, cloned, grown,
  archived to S3-compatible storage and restored.
- **Multi-node clusters** of workspaces that start together and reach each
  other by name, for MPI and distributed training.
- **Quotas that hold**: workspaces, CPU, memory, storage and accelerators per
  team, enforced under concurrency; GPUs and slices of them by class, priced
  per tier, with credit plans.
- **Sign-in your way**: local accounts with authenticator apps and passkeys,
  any number of OIDC / OAuth 2.0 providers, permission-based roles and scoped
  API tokens.
- **Many clusters, one console**: each worker's agent dials out to the control
  plane, which holds no Kubernetes credentials.
- **Runs itself**: desired state lives in PostgreSQL and every API replica
  reconciles the clusters towards it. Replicas are interchangeable; kill one
  and nothing is lost.
- **Operable**: settings change at runtime without a restart, Prometheus
  metrics, JSON logs, a searchable audit log, backups, air-gapped installs.
- **From a terminal and from AI agents**: the `idkctl` command line (SSH, port
  forwarding, files, templates) and a Model Context Protocol server.
- **Plugins** for Git hosts, Canvas and any LTI 1.3 LMS, branding and usage
  analysis.
- **A modern console** in English, Chinese and French, light and dark.

```mermaid
flowchart LR
    user([User]) --> ui[Web UI] --> api
    user -->|"&lt;id&gt;.ws.example.org"| gw[Worker gateway] --> ws[Workspaces]
    gw -. authorize .-> agent[Worker agent]
    agent <==>|link| api
    agent -->|apply| ws
    subgraph control plane
        api[API servers] --- pg[(PostgreSQL)]
        api --- vk[(Valkey)]
    end
```

## Try it

With Docker, [minikube](https://minikube.sigs.k8s.io), Helm and `make`:

```shell
make minikube.up     # builds the images and installs the chart, prints the URL and password
make e2e             # optional: the browser end-to-end suite
```

## Install

For a quick HTTP evaluation install:

```shell
helm install idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --namespace idekube --create-namespace \
  --set ingress.host=idekube.example.org \
  --set worker.workspaces.domain=ws.example.org \
  --set worker.workspaces.scheme=http
```

You need an ingress controller (the defaults assume ingress-nginx), a CNI that
enforces `NetworkPolicy` (such as Calico, Cilium or Antrea), and a wildcard DNS
record for the workspace domain pointing at the ingress controller. For
production, serve both hosts over HTTPS by passing `ingress.tls.enabled=true`,
`ingress.tls.secretName`, and `worker.workspaces.tlsSecret` (with the default
`worker.workspaces.scheme=https`). The [documentation](https://docs.idekube.io)
covers TLS, single sign-on, high availability, backups and air-gapped clusters.

The control plane alone also runs on one host with Docker Compose
(`deploy/compose`), with workers in Kubernetes clusters of their own; see
[Install with Docker Compose](https://docs.idekube.io/getting-started/install-docker/).

## Command line

`idkctl` is attached to every release for Linux, macOS and Windows. On Linux
or macOS:

```shell
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
version=$(curl -fsSLo /dev/null -w '%{url_effective}' https://github.com/idekube-project/idekube-platform/releases/latest | sed 's|.*/||')
curl -fsSL "https://github.com/idekube-project/idekube-platform/releases/download/$version/idkctl_${version}_${os}_${arch}" -o idkctl
sudo install -m 0755 idkctl /usr/local/bin/idkctl
idkctl login https://idekube.example.org
```

or `go install github.com/idekube-project/idekube-platform/backend/cmd/idkctl@latest`.
[Command line](https://docs.idekube.io/using/cli/) covers Windows, checksums,
provenance, shell completion and every command.

## Support Matrix

| Component | Supported version |
|---|---|
| Kubernetes | `>= 1.29` (native sidecar containers) |
| PostgreSQL | `17` |
| Valkey | `8` |
| Helm | `>= 3.8` (OCI registry support) |
| Docker Compose (control plane on one host) | `>= 2.24` |
| Go (development / Go client) | `1.26` |
| Node.js (development) | `22` (`pnpm 12.8`) |

## Stability (`v0.x`)

While IDEKube Platform is in `v0.x`, the `/v1` HTTP API, worker protobuf
contract (`proto/idekube/worker/v1`), Helm chart `values.yaml` keys, `idkctl`
CLI flags, `IDEKUBE_*` environment variables and `idekube.io/*` Kubernetes
labels and annotations may change between minor releases (`0.y.0`). Breaking
changes are called out in the release notes; strict stability guarantees begin
at `v1.0.0`.

## Develop

```shell
make dev.up          # PostgreSQL and Valkey
make backend.run     # API on :8080
make frontend.run    # UI on :5173
make help            # everything else
```

The repository layout and the rules of the codebase are in [AGENTS.md](AGENTS.md);
how to propose a change is in [CONTRIBUTING.md](CONTRIBUTING.md). Report
vulnerabilities privately, as [SECURITY.md](SECURITY.md) says. Questions are
welcome in [Discussions](https://github.com/idekube-project/idekube-platform/discussions).

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
