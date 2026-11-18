---
title: Worker contract and Kubernetes driver
sidebar_label: Worker and driver
---

## The contract

The control plane does not speak Kubernetes. It builds messages defined in `proto/idekube/worker/v1/worker.proto` and hands them to a driver:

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
  string signin_url = 18;             // where a visitor without a session is sent
  repeated string public_paths = 19;  // served without authentication
  repeated string networks = 20;      // Multus networks the worker offers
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

The caller converges by calling again until the observation is the one it wants. This is exactly what the [reconciler](reconciliation.md) does.

Drivers are registered per cluster name. Every workspace and volume row has a `cluster` column; today the only registered cluster is `default`, served by the in-process Kubernetes driver.

:::note[Roadmap]
The proto file also defines `Command` and `Result` envelopes for workers reached over a stream instead of in-process. They exist so that remote worker agents can speak the same messages later. No remote worker is implemented yet.
:::

## What a workspace becomes

`worker/manifests.go` is a pure function from a spec and the `cluster` settings to Kubernetes objects. Only a running workspace has any: a stopped one keeps nothing in the cluster but its volumes, so the number of objects grows with what runs, not with how many workspaces exist. For a running workspace with id `abc`:

| Object | Name | Notes |
|---|---|---|
| Secret | `ws-abc` | Environment that may change while the workspace runs, such as the creator's SSH keys; read at the next start. |
| Deployment | `ws-abc` | 1 replica. Strategy `Recreate`, because volumes are `ReadWriteOnce`. |
| Service | `ws-abc` | Port 80 to the container's port. |
| Ingress | `ws-abc` | Host `abc.<domain>`, path `/`, with the external authentication annotations. Only when a workspace domain is set. |
| Ingress | `ws-abc-public` | The template's public and SSH endpoints, without authentication. Only when there are any. |

A volume with id `xyz` becomes a PersistentVolumeClaim `vol-xyz`, in the StorageClass its volume class names.

The pod has one container named `workspace` with:

- the image, rewritten through `cluster.registry_mirrors`;
- CPU and memory limits from the workspace, and requests that are `cluster.cpu_request_percent` and `cluster.memory_request_percent` of the limits;
- devices as a limit on the extended resource of their class in `cluster.accelerators`, with the class's node selector, tolerations and RuntimeClass;
- the template's runtime as the RuntimeClass, when it names one;
- the template's networks in the `k8s.v1.cni.cncf.io/networks` annotation of the pod, for Multus (reserved, not yet tested);
- an HTTP readiness probe on the template's health path, or a TCP probe on the port when it has none;
- the environment of the `ws-abc` Secret;
- one mount per attached volume, and a memory-backed `/dev/shm` of the template's size when it sets one;
- no service account token and no service links.

Objects are labelled `app.kubernetes.io/managed-by: idekube`, plus `idekube.io/workspace: <id>` and `idekube.io/team: <team id>` for workspace objects and `idekube.io/volume: <id>` for claims.

Workspace Ingresses also set `proxy-body-size: 0` and one-hour read and send timeouts, for uploads and long-lived connections.

## The Kubernetes driver

`worker/kubernetes` applies those objects with server-side apply under the field manager `idekube`, forcing conflicts, and deletes Ingresses the current spec no longer produces. For a stopped workspace it deletes the Deployment, the Service, the Secret and the Ingresses, and keeps the claims. A spec asking for a device class, runtime, network or volume class the `cluster` settings do not offer is `FAILED` without touching the cluster.

It reports:

| Observation | When |
|---|---|
| `READY` | The Deployment has rolled out the current spec and has a ready replica. |
| `STOPPED` | The workspace should not run, and its Deployment, Service, Ingresses and pods are gone. |
| `PENDING` | Anything still converging. The message carries the scheduler's reason when the pod cannot be scheduled. |
| `FAILED` | A container waits with `ImagePullBackOff`, `ErrImagePull`, `InvalidImageName`, `CrashLoopBackOff`, `CreateContainerConfigError` or `RunContainerError`; the cluster rejected the object itself (HTTP 400, 403 or 422); or a claim is `Lost`. |
| `ABSENT` | After a delete, once the Deployment and its pods, or the claim, are gone. |

Other cluster errors are raised, shown as the status message and retried by the reconciler.

**Credentials.** The driver uses the pod's service account inside a cluster and falls back to the local kubeconfig otherwise. The namespace is `cluster.namespace`, or the pod's own namespace, or `default` outside a cluster.

**Permissions.** The chart binds the API server's service account to a Role in the workspaces namespace that covers exactly these objects: Deployments, Services, Secrets, PersistentVolumeClaims and Ingresses (get, list, watch, create, patch, delete) and Pods (get, list, watch). It needs no cluster-wide permission.
