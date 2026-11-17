---
title: Quotas
---

A quota limits what one user may hold. It has five dimensions:

| Dimension | Unit | What counts |
|---|---|---|
| `workspaces` | count | Every workspace of the user that is not being deleted, running or stopped. |
| `cpu_m` | millicores | CPU limits of workspaces whose desired state is running. |
| `memory_mb` | MiB | Memory limits of workspaces whose desired state is running. |
| `gpu` | devices | GPUs of workspaces whose desired state is running. |
| `storage_mb` | MiB | Size of every volume of the user that is not being deleted, attached or not, including home volumes. |

Stopping a workspace releases its CPU, memory and GPU. It still counts as a workspace and its volumes still count as storage.

## Default and individual quotas

- `users.default_quota` in the [runtime settings](settings.md#users) applies to every user without an individual quota. Built-in default: 10 workspaces, 8000 millicores, 16384 MiB memory, 51200 MiB storage, 0 GPUs.
- A user's `quota` replaces the default entirely for that user. Fields left out of an individual quota take the built-in defaults above, not the platform default.
- Setting a user's `quota` to `null` returns the user to the platform default.

Set an individual quota on the Users page or with `PATCH /v1/users/{user_id}`:

```json
{"quota": {"workspaces": 20, "cpu_m": 32000, "memory_mb": 65536, "storage_mb": 204800, "gpu": 2}}
```

## When it is checked

| Action | Checked |
|---|---|
| Create a workspace | `workspaces`, `storage_mb` for the home volume, and CPU, memory and GPU if it starts immediately. |
| Start a workspace | CPU, memory, GPU. |
| Resize a workspace whose desired state is running | The increase of CPU, memory, GPU. |
| Create a volume | `storage_mb`. |
| Grow a volume | The increase of `storage_mb`. |

A request that would exceed a limit fails with `422` and the code `quota_exceeded.<dimension>`. The check locks the owner's row, so concurrent requests cannot overspend. When an administrator creates a resource for someone else, the owner's quota applies.

Only additions are checked. Lowering a quota below current usage stops nothing; it only blocks further growth.

## Reading usage

`GET /v1/users/me/usage` returns the caller's effective quota and current usage. `GET /v1/users/{user_id}/usage` does the same for any user and needs `user:read`.
