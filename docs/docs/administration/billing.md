---
title: Credits and billing
sidebar_label: Billing
---

The platform meters what every [team](teams.md) holds and charges it in **credits**. It is not connected to a payment system: credits are granted by administrators or by periodic allowances, and spending can be capped per period.

## Prices

`billing.prices` sets the price of each resource in credits per unit and hour:

| Price | Unit | Charged |
|---|---|---|
| `cpu_core` | vCPU | While the workspace's desired state is running. |
| `memory_gib` | GiB of memory | Same. |
| `gpu` | GPU | Same. |
| `network_mbps` | Mbit/s of bandwidth | Same. |
| `storage_gib` | GiB of volume | Always, attached or not. |

The `team.meter` job runs every minute. It samples what each team holds and charges it for the time since it was last metered, at most 15 minutes, so an outage of the platform is not charged. Charges of one day are summed in a single ledger entry with a breakdown per resource. Because holdings are sampled, a change is charged from the previous metering on: the error is at most one interval per change.

## Credit

A team's balance is the sum of its ledger: grants, allowances and usage.

- **Grants.** `billing.initial_credits` is granted once when a team is created. Holders of `billing:credit` grant more, or take credits back with a negative amount, on the team's Credits tab or with `POST /v1/teams/{team_id}/credits`.
- **Allowances** are granted at the start of every day, week (Monday) or month, in UTC. Unspent credit carries over. The `team.allowances` job grants them; each allowance has a key per period, so it is never granted twice.
- **Limits** cap what a team may spend in a day, week or month, whatever its balance.

Allowances and limits form the **credit policy**. `billing.personal_policy` and `billing.team_policy` are the defaults; a team may have its own, set with `team:manage`:

```json
{"credit_policy": {"allowances": [{"period": "week", "credits": 50}], "limits": [{"period": "day", "credits": 20}]}}
```

## Enforcement

With `billing.enforce` on, a team whose balance is zero or below, or that spent one of its limits:

- cannot create a running workspace, start one, or grow a running one: the request fails with `402` and the code `insufficient_credit`;
- has its running workspaces stopped by the next `team.meter` run.

Volumes are kept and can still be created, so nobody loses data for lack of credit. With enforcement off, usage is still metered and shown.
