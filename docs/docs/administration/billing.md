---
title: Credits and billing
sidebar_label: Billing
---

The platform meters what every [team](teams.md) holds and charges it in **credits** (consumption currency, distinct from concurrent resource [quotas](quotas.md)). It is not connected to a payment system: credits are granted by administrators, periodic plan allowances, or recurring cron schedules, and spending can be capped per period.

## Permissions

Billing and quota capabilities are separated by permission rather than bundled into full team administration (`team:manage`):

| Permission | Grants |
|---|---|
| `billing:read` | Inspect plans, pending and historical requests, credit schedules, and every team’s billing view (`GET /v1/teams?all=true`, `GET /v1/teams/{team_id}`, `GET /v1/teams/{team_id}/ledger`). |
| `billing:credit` | Manually grant or claw back credits on any team (`POST /v1/teams/{team_id}/credits`) and create, edit or delete cron credit schedules (`/v1/billing/schedules`). |
| `billing:quota` | Directly set or clear a team’s baseline quota, `max_owned_teams`, and credit policy (`PATCH /v1/teams/{team_id}`), and manage temporary quota overrides (`PUT`/`DELETE /v1/teams/{team_id}/quota-override`), without gaining `team:manage` workspace or membership control. |
| `billing:manage` | Create, update and delete plans, assign plans to teams, and approve or reject team requests. |

The built-in `billing_admin` and `admin` roles hold all four billing permissions; custom roles may grant any subset.

## Prices

`billing.prices` sets the price of each resource in credits per unit and hour:

| Price | Unit | Charged |
|---|---|---|
| `cpu_core` | vCPU | While the workspace runs: from when it is ready until it stops. |
| `memory_gib` | GiB of memory | Same. |
| `gpu` | device | Same, for devices of a class without a price of its own. |
| `accelerators.<class>` | device of the class | Same. See [GPU tiers](#gpu-tiers). |
| `storage_gib` | GiB of volume | Always, attached or not. |
| `archive_gib` | GiB an archived volume's archive holds, compressed | While it is archived, instead of `storage_gib`. |
| `network_gib` | GiB a workspace sends or receives | As its worker measures it, every minute, from the traffic of its pod. Charged at the rate of the last sample while it is fresh, so a worker that stops telling charges no more. |

Compute is charged only while a workspace actually runs. A workspace waiting to be scheduled, for example for a free GPU, pulling its image or failing to start is not charged, although it holds its [quota](quotas.md) from the moment it is asked to run.

The `team.meter` job runs every minute. It samples what each team holds and charges it for the time since it was last metered, at most 15 minutes, so an outage of the platform is not charged. Charges of one day are summed in a single ledger entry with a breakdown per resource. Because holdings are sampled, a change is charged from the previous metering on: the error is at most one interval per change.

## GPU tiers

Devices are priced by their [accelerator class](templates.md#device-classes-and-runtimes), so a fleet with several kinds of GPU or NPU charges each kind at its own rate:

```yaml
billing:
  prices:
    gpu: 1              # any class not listed below
    accelerators:
      t4: 0.5
      a100: 8
      h100: 20
```

The usage entries of the ledger break devices down by class, as `gpu:<class>`. Templates may offer several classes for users to choose from; together with [per-class quotas](quotas.md#per-class-device-limits), tiers let an installation give everyone cheap devices and keep the expensive ones for some teams.

## Credit

A team's balance is the sum of its ledger: grants, allowances, usage and expirations.

- **Grants.** `billing.initial_credits` is granted once when a team is created. Holders of `billing:credit` grant more, or take credits back with a negative amount, on the team's **Credits** tab or with `POST /v1/teams/{team_id}/credits`.
- **Validity and expiration.** Positive grants default to permanent and may instead specify either a relative duration (`expires_in`, supporting common presets such as `24h`, `7d`, `14d`, `30d`, `90d`, `1y` or any `<N><h|d|w|m|y>` duration) or an exact future RFC 3339 timestamp (`expires_at`). `expires_in` and `expires_at` are mutually exclusive and are not accepted on negative clawbacks. When a team has a negative balance (accrued debt), a new grant pays that debt off first before expiring balance remains. Usage debits and negative clawbacks consume active expiring grants in first-expiring, first-out (FEFO) order before deducting permanent credit. The `team.expire_credits` job runs every minute, zeroes any expired lots, writes an `expire` ledger entry for the unused amount, and applies enforcement if the team's balance drops to zero or below.
- **Policy allowances.** Granted at the start of every day, week (Monday) or month, in UTC, by `team.allowances`. Unspent credit carries over; each allowance has a key per period, so it is never granted twice.
- **Limits** cap what a team may spend in a day, week or month, whatever its balance.

Allowances and limits form the **credit policy**. `billing.personal_policy` and `billing.team_policy` are the defaults; a team may have its own on its **Credits** tab (`billing:quota` or `team:manage`):

```json
{"credit_policy": {"allowances": [{"period": "week", "credits": 50}], "limits": [{"period": "day", "credits": 20}]}}
```

## Scheduled credit grants

In addition to per-team credit policies, holders of `billing:credit` can create unlimited cron-scheduled credit grant rules on the **Billing → Schedules** tab or via `/v1/billing/schedules`:

- **Targets:** a specific team (`team`), every team on a plan (`plan`, including teams inheriting that plan as their kind's default), `all_personal`, `all_shared`, or `all_teams`.
- **Cadence & timezone:** any standard 5-field cron expression (or `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`; `@every` is rejected) evaluated in an IANA timezone such as `UTC` or `Asia/Shanghai`. `GET /v1/billing/schedules/preview` returns the next scheduled run timestamps before saving.
- **Per-lot expiration:** each schedule may grant permanent credits or attach a relative `validity_spec` (such as `7d`, `30d`, `3m`) to every lot it creates.
- **Multi-replica idempotency:** `team.credit_schedules` runs every minute, claims due rules with `FOR UPDATE SKIP LOCKED`, advances `next_run_at` past the current time (skipping missed slots after an outage rather than backfilling), and enqueues `team.credit_schedule_run` keyed per `(schedule_id, slot)`. Each ledger insert carries key `sched:<schedule_id>:<slot_unix>` with `ON CONFLICT DO NOTHING`, so retries never double-grant.

| Endpoint | |
|---|---|
| `GET /v1/billing/schedules` | List all credit schedules (`billing:read`, `billing:credit`, or `billing:manage`). |
| `GET /v1/billing/schedules/preview` | Validate a cron expression and timezone and preview upcoming runs. |
| `POST /v1/billing/schedules`, `PUT`, `DELETE /v1/billing/schedules/{schedule_id}` | Create, edit and delete credit schedules (`billing:credit`). |

Schedule changes are audited as `team.credit_schedule_create`, `team.credit_schedule_update`, and `team.credit_schedule_delete`. A plan referenced by a credit schedule cannot be deleted (`plan_in_schedule`) until those schedules are retargeted or deleted.

## Plans

A plan is a preset of a [quota](quotas.md), a credit policy and (for personal or general plans) an optional limit on how many shared teams an account may own (`max_owned_teams`), which billing administrators (`billing:manage`) make on the **Billing** page. A plan that leaves any of these unset inherits the default for the team's kind.

A team's effective quota is resolved in order: any active [temporary quota override](quotas.md#temporary-quota-overrides); its own permanent baseline quota (`billing:quota` or `team:manage`); that of the plan it was given; that of the plan that is the default of its kind, personal or shared; and finally `teams.personal_quota` or `teams.team_quota`. Credit policies follow the same baseline precedence (own policy, assigned plan, default plan, `billing.personal_policy`/`billing.team_policy`), and `max_owned_teams` follows active temporary override, own baseline override, assigned plan, default `personal` plan, and `teams.max_owned_teams`. One plan at most is the default of each kind. Changing a plan changes what every team that inherits from it has at once.

Billing administrators give a team a plan on its **Quota & Plan** tab, or with `PUT /v1/teams/{team_id}/plan`. A plan given to teams cannot be deleted until they have another.

## Requests

Admins of a team submit requests from its **Quota & Plan** tab (or click **Request credits** on the **Credits** tab): another plan, a larger quota (including a higher `max_owned_teams` limit on a personal team), or credits, saying why. Requesters do **not** pick credit validity — only the approver sets expiration when approving. A team has one request waiting at a time.

Billing administrators decide on **Billing → Requests**:

- **Credit requests:** leave expiration as Permanent, or pick any preset/custom duration (`expires_in`) or exact timestamp (`expires_at`).
- **Quota requests:** leave expiration as Permanent to update the team's permanent baseline quota, or pick an expiration (`expires_in` or `expires_at`) to approve it as a [temporary quota override](quotas.md#temporary-quota-overrides) that automatically reverts when it expires.
- **Plan requests:** assigns the requested plan immediately.

Whoever asked, or an admin of the team, may withdraw a request still waiting.

| Endpoint | |
|---|---|
| `GET /v1/plans` | The plans, for everyone to see what to ask for. |
| `POST /v1/plans`, `PUT`, `DELETE /v1/plans/{plan_id}` | Make, change and delete plans (`billing:manage`). |
| `POST /v1/teams/{team_id}/requests` | Ask, as an admin of the team. |
| `GET /v1/requests?status=pending` | What waits for a decision (`billing:read` or `billing:manage`). |
| `POST /v1/requests/{request_id}/approve`, `.../reject` | Decide (`billing:manage`). |
| `POST /v1/requests/{request_id}/withdraw` | Withdraw. |

Plans and requests are audited as `team.plan_*` and `team.request*`.

## Enforcement

With `billing.enforce` on, a team whose balance is zero or below, or that spent one of its limits:

- cannot create a running workspace, start one, or grow a running one: the request fails with `402` and the code `insufficient_credit`;
- has its running workspaces stopped by the next `team.meter` run.

Volumes are kept and still charged, so nobody loses data for lack of credit, and the balance goes on falling below zero: a later grant first pays that off. With enforcement off, usage is still metered and shown.

As a team's credit runs out, its owners are told, once each time, and its page says how it fares:

| State | When | What changes |
|---|---|---|
| Low | Its credit lasts less than `billing.warn_hours` (24 by default) at what it spends now. | Nothing yet. |
| Exhausted | Its balance is zero or below, or it spent one of its limits. | Its compute is stopped and none starts. |
| Frozen | Its balance has been zero or below for `billing.storage_grace_days` (14 by default; 0 never). | No volume of it is created or grown (`storage_frozen`); they are kept and charged. |

A team with credit again is fine at the next metering, within a minute.
