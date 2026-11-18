---
title: Volumes
---

A volume is a persistent disk. Its content survives stopping, restarting and resizing the workspace it is mounted in.

## Home volumes

When a template defines a home path, each workspace created from it gets a home volume mounted there. It is named after the workspace, sized by the template and in the default class unless you chose otherwise, and deleted together with the workspace.

## Additional volumes

Create a volume with a name, a size (at least 64 MiB) and a class. The administrator decides which classes there are, for example fast SSDs and cheaper bulk disks; the first is the default. When there are several [workers](../administration/workers.md#placement), you may also choose the one it is made on; only workspaces on that worker can mount it.

Attach it to one of your workspaces at a mount path:

- the path is absolute and contains no whitespace, for example `/data`;
- a path can be used by only one volume of a workspace;
- a volume is attached to at most one workspace at a time.

Volumes can also be chosen when a workspace is created. Attaching or detaching later restarts a running workspace: Kubernetes cannot add a disk to a running container.

The volume list shows when a running workspace last used each volume.

Detaching keeps the volume and its data, so it can be attached to another workspace later. Detaching a home volume turns it into an ordinary volume: it is no longer deleted with its workspace.

## Phases

| Phase | Meaning |
|---|---|
| `pending` | The disk is not provisioned yet. Some storage only provisions it when a workspace first uses it. |
| `ready` | Provisioned. |
| `failed` | The cluster refused or lost the disk; the status message carries the reason. |
| `deleting` | Being removed. |

## Grow

A volume can grow but never shrink, and only in a class that allows it. The increase is checked against your storage [quota](../administration/quotas.md).

## Delete

Detach a volume before deleting it. Deleting is permanent.
