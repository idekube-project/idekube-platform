---
title: Volumes
---

A volume is a persistent disk. Its content survives stopping, restarting and resizing the workspace it is mounted in.

## Home volumes

When a template defines a home path, each workspace created from it gets a home volume mounted there. It is named after the workspace, sized by the template unless you chose otherwise, and deleted together with the workspace.

## Additional volumes

Create a volume with a name and a size (at least 64 MiB). If the administrator offers several storage classes you can choose one; otherwise the default is used.

Attach it to one of your workspaces at a mount path:

- the path is absolute and contains no whitespace, for example `/data`;
- a path can be used by only one volume of a workspace;
- a volume is attached to at most one workspace at a time.

Attaching or detaching restarts a running workspace.

Detaching keeps the volume and its data, so it can be attached to another workspace later. Detaching a home volume turns it into an ordinary volume: it is no longer deleted with its workspace.

## Phases

| Phase | Meaning |
|---|---|
| `pending` | The disk is not provisioned yet. Some storage only provisions it when a workspace first uses it. |
| `ready` | Provisioned. |
| `failed` | The cluster refused or lost the disk; the status message carries the reason. |
| `deleting` | Being removed. |

## Grow

A volume can grow but never shrink. The increase is checked against your storage [quota](../administration/quotas.md).

## Delete

Detach a volume before deleting it. Deleting is permanent.
