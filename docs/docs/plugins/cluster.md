---
title: Clusters
---

The cluster plugin runs several workspaces as the nodes of one cluster, for work that spans machines: MPI, distributed training, a database with replicas. Turn it on on the **Plugins** page; the **Clusters** page then appears for everyone.

## A cluster

A cluster is 2 to 16 nodes (the `cluster` settings' `max_size`, at most 64), each a workspace of the same template with the same resources, on one worker. It is created, started, stopped and deleted as a whole:

- **All or none.** It is admitted whole: every node counts against the team's quota, and its worker must have room for all of them at once, besides what its running workspaces request, with a node large enough for one. The cluster's scheduler then holds every node's pod back until all of them exist, and lets them go together.
- **In time, or not at all.** A cluster whose nodes do not all run within `start_timeout_s` (5 minutes by default), because something else took the room in the meantime, is stopped whole and shows **Unschedulable**.
- **Idle together.** A cluster stops once none of its nodes has been used for its idle timeout, the platform's default for workspaces unless set. Its nodes have none of their own.
- **One by one, never.** Starting, stopping, changing, remounting or deleting a node alone is refused with `cluster_member`; the workspaces list marks each node with its cluster. When the platform stops a node by itself, for instance when its team runs out of credit, the whole cluster stops.

## What the nodes know

Each node is `node-<rank>`, from `node-0`, and gets:

| Variable | Value |
|---|---|
| `IDEKUBE_CLUSTER_ID` | The cluster's ID. |
| `IDEKUBE_CLUSTER_SIZE` | How many nodes it has. |
| `IDEKUBE_CLUSTER_RANK` | This node's rank. |
| `IDEKUBE_CLUSTER_NODES` | Every node's DNS name, by rank, separated by commas: a hostfile, or the address of rank 0 for `torchrun`. |

The names resolve within the worker's workspaces namespace while the nodes start, before they are ready.

Every node accepts the cluster's own SSH key, and its ssh client reaches the others as `node-0`, `node-1` and so on: `ssh node-2 hostname` works as the workspace's user, without a password or a known-hosts prompt. The images' sshd must listen on port 22, as those of the idekube-container family do; the template needs no SSH endpoint for it.

## Shared volume

A cluster may mount one volume on every node, for the data they work on together, at a path of your choice and read-only if you like. It must be of a [shared](../administration/storage.md#volumes-are-persistentvolumeclaims) class, on the cluster's worker or on none yet. It can be replaced or removed later from the cluster's panel; running nodes restart together to mount the new one.

## Network

Where the [network plugin](network.md) restricts traffic, the nodes of a cluster reach each other on every port, whatever the rules say: a cluster is useless otherwise. They are reached by other workspaces only as the rules allow.

## Administration

- The plugin cannot be turned off while clusters exist (`cluster_exists`): without it, their nodes would restart as workspaces of their own.
- Each node is an ordinary workspace for quotas, billing and the audit log; the cluster's own actions are audited as `cluster.create`, `cluster.update`, `cluster.start`, `cluster.stop` and `cluster.delete`. A cluster stopped for lack of room publishes `cluster.unschedulable`.
- The worker's agent needs to patch pods and to create Services in the workspaces namespace; the chart grants both.
- Gang scheduling here is the platform's own, so it works on any Kubernetes. Room is checked against what the worker reports, not against other pods of its cluster: under contention some nodes may be scheduled while others wait, until the timeout stops them all.
