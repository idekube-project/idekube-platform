---
title: Local cluster
---

`make minikube.up` builds both images, loads them into a minikube node and installs the chart. It is the quickest way to see the whole system running.

## Prerequisites

Docker with Buildx, `minikube`, `helm`, `kubectl` and `make`. The end-to-end check also needs `curl` and `python3`.

## Bring it up

```shell
make minikube.up
```

The target:

1. starts a minikube profile named `idekube` with the `ingress` addon, unless it is already running;
2. builds the `apiserver` and `frontend` images with a fresh `dev-<timestamp>` tag and loads them into the node;
3. installs or upgrades the release `idekube` in the namespace `idekube` with `deploy/helm/idekube-platform/values-minikube.yaml` (two API server replicas, debug logging, the bundled Prometheus);
4. sets `ingress.host` to `idekube.<minikube ip>.nip.io` and `workspaces.domain` to `ws.<minikube ip>.nip.io`;
5. prints the URL and the administrator's credentials.

The `nip.io` names resolve to the minikube node IP, so that IP must be reachable from your machine.

The profile and namespace can be changed with `PROFILE` and `NAMESPACE`, for example `make minikube.up PROFILE=dev`.

## Check it end to end

```shell
scripts/test/e2e.sh
```

The script signs in as `admin`, creates a template and a workspace, waits for it to run, reaches it through the ingress (redirect without a session, access with a ticket, access with the session cookie), stops it, resizes it, starts it again and deletes it. It ends with `all checks passed`.

It targets the `make minikube.up` installation by default. To run it against another installation:

```shell
CONTEXT=prod NAMESPACE=idekube BASE_URL=https://idekube.example.org scripts/test/e2e.sh
```

`PASSWORD` overrides the administrator password, which is otherwise read from the release secret.

## Tear it down

```shell
make minikube.down
```

This uninstalls the release and deletes the namespace, including the workspaces it contains. The minikube profile itself keeps running; remove it with `minikube -p idekube delete`.
