---
title: Quotas
---

A quota limits what one [team](teams.md) may hold at once. It has eight dimensions, and optional limits per device class:

| Dimension | Unit | What counts |
|---|---|---|
| `workspaces` | count | Every workspace of the team that is not being deleted, running or stopped. |
| `cpu_m` | millicores | CPU limits of workspaces whose desired state is running. |
| `memory_mb` | MiB | Memory limits of workspaces whose desired state is running. |
| `gpu` | devices | GPUs and NPUs, of any class, of workspaces whose desired state is running. |
| `storage_mb` | MiB | Size of every volume of the team that is not being deleted, attached or not, including home volumes. |
| `archive_mb` | MiB | What the archives of its archived volumes hold, compressed. |
| `bandwidth_mbps` | Mbit/s | Bandwidth limits of workspaces whose desired state is running, where workspaces are limited (below). |

Stopping a workspace releases its CPU, memory, GPU and bandwidth. It still counts as a workspace and its volumes still count as storage.

## Default and individual quotas

- `teams.personal_quota` and `teams.team_quota` in the [runtime settings](settings.md) apply to personal and shared teams without a quota of their own.
- A team's own quota replaces the default entirely. Fields left out take the built-in defaults: 10 workspaces, 8000 millicores, 16384 MiB memory, 51200 MiB storage, 0 GPUs, 512000 MiB of archives, 10000 Mbit/s.
- Setting it to `null` returns the team to the default.

Set a team's quota on its Settings tab, or with `PATCH /v1/teams/{team_id}` and `team:manage`:

```json
{"quota": {"workspaces": 20, "cpu_m": 32000, "memory_mb": 65536, "storage_mb": 204800, "gpu": 2}}
```

## Bandwidth

`workspaces.bandwidth_mbps` in the runtime settings limits what each new workspace may send and receive, each way, in Mbit/s, unless it asks for less; a workspace's limit is changed on its page, and a running one restarts to take it. Where it is set, no workspace asks for none, and the limits of a team's running workspaces count against its `bandwidth_mbps`. Left at 0, workspaces are not limited unless they ask, and count nothing.

The limit reaches the cluster as the pod's `kubernetes.io/ingress-bandwidth` and `kubernetes.io/egress-bandwidth` annotations, which the CNI [bandwidth plugin](https://www.cni.dev/plugins/current/meta/bandwidth/) enforces: Calico and most other networks include it, or chain it in. A network without it lets the workspace through unlimited, though it still counts against the quota. Only agents of a release that knows bandwidth limits (`bandwidth.v1`) run a limited workspace; an older one refuses it as outdated until it is upgraded.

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

Only additions are checked. Lowering a quota or an account's `max_owned_teams` limit below current usage stops or deletes nothing; it only blocks further growth or creating new teams.

`GET /v1/teams/{team_id}` returns the team's effective quota and current usage under `usage`, and for personal teams returns `team_limit` with the account's owned shared teams count, effective limit, source (`custom`, `plan`, or `default`) and custom override.
