---
title: Credits and billing
sidebar_label: Billing
---

The platform meters what every [team](teams.md) holds and charges it in **credits**. It is not connected to a payment system: credits are granted by administrators or by periodic allowances, and spending can be capped per period.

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

- **Grants.** `billing.initial_credits` is granted once when a team is created. Holders of `billing:credit` grant more, or take credits back with a negative amount, on the team's Credits tab or with `POST /v1/teams/{team_id}/credits`.
- **Validity and expiration.** Positive grants default to `permanent` and may instead be time-limited to `7d` (7 days) or `1m` (1 month). When a team has a negative balance (accrued debt), a new grant pays that debt off first before expiring balance remains. Usage debits and negative clawbacks consume active expiring grants in first-expiring, first-out (FEFO) order before deducting permanent credit. The `team.expire_credits` job runs every minute, zeroes any expired lots, writes an `expire` ledger entry for the unused amount, and applies enforcement if the team's balance drops to zero or below.
- **Allowances** are granted at the start of every day, week (Monday) or month, in UTC. Unspent credit carries over. The `team.allowances` job grants them; each allowance has a key per period, so it is never granted twice.
- **Limits** cap what a team may spend in a day, week or month, whatever its balance.

Allowances and limits form the **credit policy**. `billing.personal_policy` and `billing.team_policy` are the defaults; a team may have its own, set with `team:manage`:

```json
{"credit_policy": {"allowances": [{"period": "week", "credits": 50}], "limits": [{"period": "day", "credits": 20}]}}
```

## Plans

A plan is a preset of a [quota](quotas.md), a credit policy and (for personal or general plans) an optional limit on how many shared teams an account may own (`max_owned_teams`), which billing administrators (`billing:manage`, held by the `billing_admin` and `admin` roles) make on the **Billing** page. A plan that leaves any of these unset inherits the default for the team's kind.

A team has, in this order: its own quota or policy, set with `team:manage`; that of the plan it was given; that of the plan that is the default of its kind, personal or shared; the platform's `teams.personal_quota` and `teams.team_quota`, and `billing.personal_policy` and `billing.team_policy`. For an account's shared-team limit, the order on its personal team is: its own `max_owned_teams` override (`team:manage`); that of its assigned plan; that of the default `personal` plan; and finally the platform setting `teams.max_owned_teams`. One plan at most is the default of each kind, so that every new account, or every new course team, starts with it without anyone giving it. Changing a plan changes what every team that has it has at once.

Billing administrators give a team a plan on its Credits tab, or with `PUT /v1/teams/{team_id}/plan`. A plan given to teams cannot be deleted until they have another.

## Requests

Admins of a team ask for more on its Credits tab: another plan, a quota of its own (including a higher `max_owned_teams` limit on a personal team), or credits (with an optional validity: `permanent`, `7d`, or `1m`), saying why. A team has one request waiting at a time. Billing administrators are told, decide on the **Requests** tab of the Billing page, may choose or override the validity when approving a credit request, and may say why; approved, the team has what it asked for in the same step, and whoever asked is told either way. Whoever asked, or an admin of the team, may withdraw a request still waiting.

| Endpoint | |
|---|---|
| `GET /v1/plans` | The plans, for everyone to see what to ask for. |
| `POST /v1/plans`, `PUT`, `DELETE /v1/plans/{plan_id}` | Make, change and delete plans (`billing:manage`). |
| `POST /v1/teams/{team_id}/requests` | Ask, as an admin of the team. |
| `GET /v1/requests?status=pending` | What waits for a decision (`billing:read`). |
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
