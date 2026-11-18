---
title: Quotas
---

A quota limits what one [team](teams.md) may hold at once. It has six dimensions, and optional limits per device class:

| Dimension | Unit | What counts |
|---|---|---|
| `workspaces` | count | Every workspace of the team that is not being deleted, running or stopped. |
| `cpu_m` | millicores | CPU limits of workspaces whose desired state is running. |
| `memory_mb` | MiB | Memory limits of workspaces whose desired state is running. |
| `gpu` | devices | GPUs and NPUs, of any class, of workspaces whose desired state is running. |
| `storage_mb` | MiB | Size of every volume of the team that is not being deleted, attached or not, including home volumes. |
| `network_mbps` | Mbit/s | Bandwidth of workspaces whose desired state is running. |

Stopping a workspace releases its CPU, memory, GPU and bandwidth. It still counts as a workspace and its volumes still count as storage.

## Default and individual quotas

- `teams.personal_quota` and `teams.team_quota` in the [runtime settings](settings.md) apply to personal and shared teams without a quota of their own.
- A team's own quota replaces the default entirely. Fields left out take the built-in defaults: 10 workspaces, 8000 millicores, 16384 MiB memory, 51200 MiB storage, 0 GPUs, 1000 Mbit/s.
- Setting it to `null` returns the team to the default.

Set a team's quota on its Settings tab, or with `PATCH /v1/teams/{team_id}` and `team:manage`:

```json
{"quota": {"workspaces": 20, "cpu_m": 32000, "memory_mb": 65536, "storage_mb": 204800, "gpu": 2, "network_mbps": 2000}}
```

## Per-class device limits

`accelerators` caps the devices of individual [accelerator classes](templates.md#device-classes-and-runtimes) within `gpu`. A class not listed is limited by `gpu` alone; `0` keeps a team off a class entirely:

```json
{"quota": {"gpu": 4, "accelerators": {"a100": 1, "h100": 0}}}
```

This team runs up to four devices, at most one of them an A100 and none an H100. The check fails with `quota_exceeded.gpu:<class>`. The usage under `GET /v1/teams/{team_id}` lists the devices in use per class.

## When it is checked

| Action | Checked |
|---|---|
| Create a workspace | `workspaces`, `storage_mb` for the home volume, and compute if it starts immediately. |
| Start a workspace | Compute. |
| Resize a workspace whose desired state is running, or change its device class | The increase of compute, per class for devices. |
| Create a volume | `storage_mb`. |
| Grow a volume | The increase of `storage_mb`. |

A request that would exceed a limit fails with `422` and the code `quota_exceeded.<dimension>`. The check locks the team's row, so concurrent requests cannot overspend.

Only additions are checked. Lowering a quota below current usage stops nothing; it only blocks further growth.

`GET /v1/teams/{team_id}` returns the team's effective quota and current usage under `usage`.
