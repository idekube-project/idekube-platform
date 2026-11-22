# IDEKube Platform

**Browser-based development workspaces on your own Kubernetes cluster.**

IDEKube Platform is the control plane for the
[idekube-container](https://github.com/idekube-project/idekube-container) image
family: VS Code, JupyterLab, a full Linux desktop or an AI-agent shell, one per
user, on shared CPUs, GPUs and NPUs. Users sign in, pick a template and get a
workspace on its own hostname; the platform takes care of quotas, storage,
access control, idle shutdown and the audit trail.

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

## Highlights

- **Self-service workspaces** from admin-curated templates, with resources that
  can be changed after creation and volumes that outlive a workspace.
- **Quotas that hold**: workspaces, CPU, memory, storage and GPUs per team,
  devices per accelerator class, enforced under concurrency.
- **Sign-in your way**: local accounts and any number of OIDC / OAuth 2.0
  providers; permission-based roles.
- **Runs itself**: desired state lives in PostgreSQL and every API replica
  reconciles the cluster towards it. Replicas are interchangeable; kill one and
  nothing is lost.
- **Operable**: settings change at runtime without a restart, Prometheus
  metrics, JSON logs, a searchable audit log, air-gapped installs.
- **A modern console** in English, Chinese and French, light and dark.

## Try it

With Docker, [minikube](https://minikube.sigs.k8s.io), Helm and `make`:

```shell
make minikube.up     # builds the images and installs the chart, prints the URL and password
make e2e             # optional: the browser end-to-end suite
```

## Install

```shell
helm install idekube oci://ghcr.io/idekube-project/charts/idekube-platform \
  --namespace idekube --create-namespace \
  --set ingress.host=idekube.example.org \
  --set worker.workspaces.domain=ws.example.org
```

You need an ingress controller (the defaults assume ingress-nginx) and a
wildcard DNS record for the workspace domain, pointing at it. The [documentation](https://idekube-project.github.io/idekube-platform/)
covers TLS, single sign-on, high availability and air-gapped clusters.

## Develop

```shell
make dev.up          # PostgreSQL and Valkey
make backend.run     # API on :8080
make frontend.run    # UI on :5173
make help            # everything else
```

The repository layout and the rules of the codebase are in [AGENTS.md](AGENTS.md).
