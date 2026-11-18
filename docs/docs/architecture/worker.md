---
title: Workers, agents and the link
sidebar_label: Workers and agents
---

The control plane does not speak Kubernetes. Workspaces run on **workers**: a cluster, or a namespace of one, with one or more **agents** installed in it. An agent dials the control plane, keeps a WebSocket open to it, and carries out what the control plane asks of its cluster. Because the agent dials, a worker may sit behind a firewall or NAT; it only needs to reach the control plane's URL.

```mermaid
flowchart LR
  subgraph cp[Control plane]
    A1[API server replica 1]
    A2[API server replica 2]
    DB[(PostgreSQL)]
  end
  subgraph w1[Worker local]
    G1[agent] --> K1[(Kubernetes API)]
  end
  subgraph w2[Worker gpu]
    G2[agent] --> K2[(Kubernetes API)]
  end
  G1 -- WebSocket --> A1
  G2 -- WebSocket --> A2
  A1 --- DB
  A2 --- DB
```

The chart of the control plane installs one worker in its own cluster, named `local`. Others are enrolled on the Workers page and installed with the `idekube-worker` chart; see [Workers](../administration/workers.md).

## The contract

The control plane builds messages defined in `proto/idekube/worker/v1/worker.proto` and an agent hands them to its driver:

```protobuf
message WorkspaceSpec {
  string id = 1;
  bool running = 2;
  string image = 3;
  uint32 port = 4;
  repeated string command = 5;
  repeated string args = 6;
  map<string, string> env = 7;
  map<string, string> secret_env = 8; // applies at the next start, without a restart
  uint32 cpu_m = 9;
  uint32 memory_mb = 10;
  uint32 shm_mb = 11;                 // 0 keeps the runtime's /dev/shm
  Accelerator accelerator = 12;       // class, count; absent without devices
  string runtime = 13;                // a runtime the worker offers
  repeated Mount mounts = 14;         // volume_id, path
  string health_path = 15;            // empty probes the port
  string host = 16;                   // empty disables exposure
  map<string, string> labels = 17;
  repeated string public_paths = 19;  // served without authentication
  repeated string networks = 20;      // Multus networks the worker offers
  string access_token = 21;           // drawn at every start; see Workspace access
}

message VolumeSpec {
  string id = 1;
  uint64 size_mb = 2;
  string class = 3;                  // a volume class the worker offers
}

message Observation {
  Phase phase = 1;                   // PENDING, READY, STOPPED, FAILED, ABSENT
  string message = 2;
}
```

A driver implements four idempotent methods (`worker.Driver`):

| Method | Returns |
|---|---|
| `apply_workspace(WorkspaceSpec)` | What it observes after acting. Never `ABSENT`. |
| `delete_workspace(id)` | `ABSENT` once nothing is left. |
| `apply_volume(VolumeSpec)` | What it observes after acting. Never `ABSENT`. |
| `delete_volume(id)` | `ABSENT` once nothing is left. |

The caller converges by calling again until the observation is the one it wants. This is exactly what the [reconciler](reconciliation.md) does: on the control plane, the driver of a worker is the link to one of its agents, and the agent runs the Kubernetes driver.

## The link

`worker/link` carries one protobuf `Frame` per WebSocket binary message, in both directions. A request carries an `id`; its reply carries `reply_to` with either a body or an error. A notice carries neither and is not answered. A body a peer does not know is answered with an error at once, so that the caller does not wait for its deadline.

| Frame | From | Meaning |
|---|---|---|
| `Hello` → `Configure` | agent | First request: the agent's version and protocol, and the domain and scheme its workspaces are served on. The answer is the worker's settings. |
| `Configure` | control plane | The worker's settings changed. |
| `Command` → `Observation` | control plane | One driver call. |
| `Authorize` → `Authorized` | agent | Whether a request to a workspace may pass, for the [gateway](workspace-access.md). |
| `Activity` | agent | Bytes the gateway passed to and from each workspace in the last half a minute. |
| `Inventory` | agent | What the worker's ready, schedulable nodes can allocate: CPU, memory, devices per accelerator class, storage and runtime classes. Sent on connect and every minute. |
| `Changed` | agent | Workspaces and volumes whose objects changed in the cluster. Their rows are made due, so that the reconciler looks at them now rather than at its next visit. Sent for every object right after `Hello`, which covers whatever changed while the link was down. |
| `Sweep` → `Sweep` | agent | Every ten minutes, the workspaces the agent has objects for. The answer names those the control plane has no row for, and the agent removes their objects. Claims are never removed this way. |

- **Authentication.** The agent sends its worker's token as a bearer token on the upgrade request to `GET /v1/workers/connect`. Tokens start with `idkw_`; the control plane keeps their SHA-256 digest.
- **Liveness.** Each end pings every 20 seconds and closes a link whose pong does not come within 10 seconds. The agent reconnects with a jittered backoff from one to 30 seconds.
- **Versions.** The control plane accepts the current protocol and the one before it. Upgrade the control plane first, then the workers.
- **Commands** time out after 30 seconds. They are cancelled on the agent when the link ends, so that a command cannot outlive the link it came on.

### Several replicas, several agents

An agent's link ends on one API server replica. That replica holds the worker in its **registry**, and only it reconciles the worker's rows: each replica claims the due rows of the workers it holds and leaves the others to the replicas that hold them (see [Reconciliation](reconciliation.md#workers)). A worker may run several agents, each connected to whichever replica the load balancer picked; commands are idempotent, so the replicas holding the same worker need no coordination.

Every replica checks its links every 30 seconds: it marks their workers as seen, sends settings that changed, and closes the link of an agent whose token was rotated or whose worker was removed. A worker none of whose agents was seen for 90 seconds is offline. When a replica shuts down, it closes its links with `going away` and the agents reconnect to another one.

## Settings

A worker's settings are the `worker` [settings section](../administration/settings.md#worker), with the worker's own overrides replacing top-level fields. The control plane sends them to the agent, which builds the cluster objects from them. What a worker serves on (its domain, scheme and namespace) is set where the worker is installed, and its agents report it in `Hello`.

## What a workspace becomes

`worker/kubernetes/manifests.go` is a pure function from a spec and the worker's settings to Kubernetes objects. Only a running workspace has any: a stopped one keeps nothing in the cluster but its volumes, so the number of objects grows with what runs, not with how many workspaces exist. For a running workspace with id `abc`:

| Object | Name | Notes |
|---|---|---|
| Secret | `ws-abc` | Environment that may change while the workspace runs, such as the creator's SSH keys; read at the next start. |
| Deployment | `ws-abc` | 1 replica. Strategy `Recreate`, because volumes are `ReadWriteOnce`. Its annotations tell the gateway how to serve it: `idekube.io/host`, `idekube.io/port`, `idekube.io/public-paths` and `idekube.io/access-token`. They are on the Deployment rather than its pod template, so that changing them restarts nothing. |

There is no Service and no Ingress per workspace: the worker's [gateway](workspace-access.md) routes each workspace's host to its pod's address.

A volume with id `xyz` becomes a PersistentVolumeClaim `vol-xyz`, in the StorageClass its volume class names.

The pod has one container named `workspace` with:

- the image, rewritten through `worker.registry_mirrors`;
- CPU and memory limits from the workspace, and requests that are `worker.cpu_request_percent` and `worker.memory_request_percent` of the limits;
- devices as a limit on the extended resource of their class in `worker.accelerators`, with the class's node selector, tolerations and RuntimeClass;
- the template's runtime as the RuntimeClass, when it names one;
- the template's networks in the `k8s.v1.cni.cncf.io/networks` annotation of the pod, for Multus (reserved, not yet tested);
- an HTTP readiness probe on the template's health path, or a TCP probe on the port when it has none;
- the environment of the `ws-abc` Secret, the template's environment, and `IDEKUBE_ACCESS_TOKEN`, which a template cannot set;
- one mount per attached volume, and a memory-backed `/dev/shm` of the template's size when it sets one;
- no service account token and no service links.

Objects are labelled `app.kubernetes.io/managed-by: idekube`, plus `idekube.io/workspace: <id>` and `idekube.io/team: <team id>` for workspace objects and `idekube.io/volume: <id>` for claims.

## The gateway

An agent's pod also runs Envoy, configured by the agent through xDS (`worker/gateway`). Listener, TLS and filters are static, in the bootstrap the worker chart renders; the agent serves the routes and the upstream clusters, and answers Envoy's authorization checks. Both talk over `127.0.0.1` inside the pod, and Envoy's admin interface listens there too, so that nothing outside the pod can read the routes and the access tokens in them.

From its informers, the agent knows each workspace's Deployment and ready pod. Every running workspace with a ready pod becomes a virtual host for its host name, routing to the pod's address; public paths are routes of their own without authorization. Any other host falls through to a route that only the authorization filter answers. The configuration's version is a hash of the routes, so that every agent of a worker serves the same one, and Envoy keeps serving the last one while its agent restarts.

## The Kubernetes driver

`worker/kubernetes` applies those objects with server-side apply under the field manager `idekube`, forcing conflicts. For a stopped workspace it deletes the Deployment and the Secret, and keeps the claims. A spec asking for a device class, runtime, network or volume class the worker's settings do not offer is `FAILED` without touching the cluster.

It reports:

| Observation | When |
|---|---|
| `READY` | The Deployment has rolled out the current spec and has a ready replica. |
| `STOPPED` | The workspace should not run, and its Deployment and pods are gone. |
| `PENDING` | Anything still converging. The message carries the scheduler's reason when the pod cannot be scheduled. |
| `FAILED` | A container waits with `ImagePullBackOff`, `ErrImagePull`, `InvalidImageName`, `CrashLoopBackOff`, `CreateContainerConfigError` or `RunContainerError`; the cluster rejected the object itself (HTTP 400, 403 or 422); or a claim is `Lost`. |
| `ABSENT` | After a delete, once the Deployment and its pods, or the claim, are gone. |

Other cluster errors are raised, shown as the status message and retried by the reconciler. The driver watches Deployments, pods and claims labelled `app.kubernetes.io/managed-by: idekube` with informers and reports every change as `Changed`.

**Credentials.** The agent uses its pod's service account inside a cluster and falls back to the local kubeconfig otherwise (`make agent.run`). Workspaces run in the agent's own namespace unless the chart names another.

**Permissions.** The `idekube-worker` chart binds the agent's service account to a Role in the workspaces namespace that covers exactly these objects: Deployments, Secrets and PersistentVolumeClaims (get, list, watch, create, patch, delete) and Pods (get, list, watch). A ClusterRole lets it list nodes, StorageClasses and RuntimeClasses for its inventory; without it, the agent reports an empty inventory and works all the same. The API server has no Kubernetes permission at all.
