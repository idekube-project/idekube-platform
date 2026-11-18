---
title: Workers
---

A **worker** is where workspaces run: a Kubernetes cluster, or a namespace of one, with an **agent** installed in it. The agent dials the control plane and keeps a WebSocket open to it, so a worker may sit in another network, behind a firewall or NAT, as long as it reaches the control plane's URL. How it works is described in [Workers, agents and the link](../architecture/worker.md).

The platform's chart installs one worker in its own cluster, named `local`. The Workers page under Administration lists every worker: whether its agents are connected, the domain its workspaces are served on, how many run there, and what its nodes can hold.

## Enroll a worker

1. On the Workers page, choose **Enroll worker** and give it a name, for example `gpu-lab`.
2. The page shows the worker's token once, in a `helm install` command. Run it against the worker's cluster, with the wildcard domain its workspaces will be served on:

   ```shell
   helm install gpu-lab oci://ghcr.io/idekube-project/charts/idekube-worker \
     --namespace idekube-gpu-lab --create-namespace \
     --set controlPlane.url=https://idekube.example.org \
     --set token=idkw_... \
     --set workspaces.domain=ws.gpu-lab.example.org
   ```

3. The worker shows as online within seconds.

The worker's cluster needs what the platform's cluster needs for workspaces: an ingress controller with the wildcard domain routed to it, and for HTTPS a wildcard certificate in the workspaces namespace (see [Install with Helm](../getting-started/install.md#requirements)). Its ingress controller calls the control plane to authorize workspace traffic, so set the worker's `auth_url` override to the control plane's URL, for example `https://idekube.example.org`.

### Values of the worker chart

| Value | Default | Meaning |
|---|---|---|
| `controlPlane.url` | required | Where the agent reaches the control plane. |
| `controlPlane.caBundle` | `""` | PEM bundle to trust, for a control plane whose certificate comes from a private CA. |
| `token` or `existingSecret` | required | The worker's token, or a Secret holding it under the key `token`. |
| `workspaces.namespace` | release namespace | Namespace workspaces run in; created by the chart when it differs. |
| `workspaces.domain` | `""` | Workspaces are served on `<id>.<domain>`. Empty leaves them unreachable. |
| `workspaces.scheme` | `https` | Scheme of workspace URLs. |
| `agent.replicas` | `1` | See [Agents](#agents). |
| `global.imageRegistry` | `""` | Registry of the agent image, for air-gapped clusters. |

Two workers cannot serve the same domain: the second agent is refused until its domain is changed.

## Settings of a worker

A worker runs workspaces with the `worker` [settings](settings.md#worker): device classes, runtimes, volume classes, networks, registry mirrors, pull policy and secrets, request percentages, node selector, and how its ingress authorizes requests. On a worker's page, **Settings** overrides any of these fields for that worker alone; a field left empty inherits the defaults. A device class or volume class is offered by the platform when any active worker offers it, and a workspace that asks for it is placed on a worker that does.

Changes reach the agents within seconds.

## Placement

A new workspace or volume is placed on a worker:

- A workspace that mounts existing volumes goes to their worker. Volumes on different workers cannot be mounted together, and a volume of another worker cannot be attached later: a workspace and its volumes always share a worker.
- Otherwise the candidates are the **active** workers that offer what the workspace asks for (its device class, runtime, networks and volume class) and, for devices, still have enough of them free according to what their nodes report.
- An online worker is preferred to one that is not. Among those left, the one with the least CPU of running workspaces relative to its nodes' CPU and its **weight** is chosen; volumes go to the worker with the fewest volumes relative to its weight.

Placement spreads load; it reserves nothing. Two workspaces created at the same moment may both land on the last free device, and the cluster's scheduler then keeps one pending until the device is free.

A worker is **cordoned** from its page: it keeps what it has, its workspaces still start and stop, but it takes nothing new. Moving a workspace and its volumes to another worker is not possible yet.

## When a worker is offline

A worker none of whose agents was heard from for 90 seconds is **offline**. Nothing of it can be changed in its cluster until it is back: a workspace stopped meanwhile keeps running there, and stops once the agent reconnects. After five minutes, its running workspaces are shown as **unreachable** and their compute is no longer charged; they keep their quota.

## Agents

An agent is stateless: everything it does is level-triggered against the control plane's database and its cluster's objects. Several agents may run for one worker, each connected to whichever control-plane replica the load balancer picks; set `agent.replicas` to 2 to keep the worker reachable while one restarts.

An agent removes the Deployments of workspaces the control plane no longer has, every ten minutes. It never removes a volume's claim on its own.

## Tokens and removal

- **Rotate token** on a worker's page issues a new token and disconnects the agents that use the old one within seconds. Reinstall or upgrade the worker's chart with the new token. The local worker's token is the deployment's: rotate it by changing the release secret's `worker-token` and redeploying.
- **Remove worker** forgets a worker that has no workspaces and no volumes. To forget a worker whose cluster is gone, check **Also forget its workspaces and volumes**: they are deleted from the control plane, and nothing is removed from the cluster. Uninstall its chart yourself.

The worker permissions are `worker:read`, held by operators, monitors and administrators, and `worker:manage`, held by administrators.
