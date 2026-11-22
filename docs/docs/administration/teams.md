---
title: Teams
---

Workspaces and volumes belong to a **team**, not to a person. Every account has a **personal team** that only it belongs to; anyone holding `team:create` may also create **shared teams** and invite others. The team pays for what it holds and is the unit of [quota](quotas.md) and [credit](billing.md).

The team switcher at the top of the sidebar picks the team the Workspaces and Volumes pages work in. A new workspace or volume goes to that team unless another one is chosen in the form.

## Roles in a team

| Role | May |
|---|---|
| `viewer` | See the team, its members and everything it holds. |
| `member` | Also create workspaces and volumes, and change, open or delete those it created. |
| `admin` | Also act on every resource of the team, and add, change and remove members up to `admin`. |
| `owner` | Also appoint and remove owners, and delete the team. |

- A team always keeps at least one owner: the last owner can neither leave nor step down until another owner is appointed.
- Nobody gives a role above their own, or changes a member whose role is above their own.
- Anyone may leave a team, except its last owner.
- A personal team has no other members. It goes when its account is deleted.

Platform permissions reach across teams: `team:manage` acts as an owner of every team, `workspace:manage` and `storage:manage` act on every team's resources, and the `:read` permissions show them. Those who hold `workspace:read` or `workspace:manage` find **All teams** in the team switcher, which nobody else sees: the Workspaces, Volumes and Clusters pages then list every team's, with the team of each, as `all=true` does in the API. What they create still goes to the team they last chose.

## Deleting a team

Deleting a shared team deletes every workspace and volume in it. The team disappears at once and its row is removed by the `team.collect_deleted` job once nothing it held remains.

## API

| Endpoint | Purpose |
|---|---|
| `GET /v1/teams` | The caller's teams, personal team first. With `all=true` and `team:read`, every team. |
| `POST /v1/teams` | Create a shared team; the caller becomes its owner. |
| `GET`, `PATCH`, `DELETE /v1/teams/{team_id}` | A team with its usage and credit; rename it; set its quota and credit policy (`team:manage`); delete it. |
| `/v1/teams/{team_id}/members` | List, add (by username), change and remove members. |
| `GET /v1/teams/{team_id}/ledger` | The credit ledger. |
| `POST /v1/teams/{team_id}/credits` | Grant credits (`billing:credit`). |
