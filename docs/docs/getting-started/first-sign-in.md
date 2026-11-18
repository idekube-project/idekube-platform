---
title: First sign-in
---

## Get the administrator password

The first administrator is created by `idekube migrate` with the username from `admin.username` (default `admin`) and the role `super_admin`. Unless you set `admin.password`, the password is generated at install time and stored in the release secret:

```shell
kubectl -n idekube get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d
```

`helm install` prints the same command with your release name and namespace.

Open the platform host in a browser and sign in.

:::note
The secret is only used to create the account. Changing the password later, in the UI or by changing `admin.password`, does not update the other side. If the account already exists, `admin.password` has no effect.
:::

## Then

1. **Change the password** on the Profile page.
2. **Check the settings** on the Settings page. With the chart, the platform URL and workspace domain are already filled in from your values. See [Runtime settings](../administration/settings.md).
3. **Publish a few templates.** On the Templates page, start a new template from one of the `idekube-container` examples, submit it, approve it on the Review tab and share it with everyone. Users cannot create workspaces without one. See [Templates](../administration/templates.md).
4. **Add users** on the Users page, or [configure single sign-on](../administration/single-sign-on.md) so that accounts are created on first sign-in.
5. **Adjust the default quota** if the built-in one does not fit. See [Quotas](../administration/quotas.md).

## The web UI

| Page | Visible to | Purpose |
|---|---|---|
| Workspaces | everyone | Create, open, start, stop, resize and delete workspaces. |
| Volumes | everyone | Create, grow, attach and delete volumes. |
| Templates | everyone | Browse templates, write your own, and review submissions with `template:review`. |
| Users | `user:read` | Accounts, roles, quotas. |
| Audit | `audit:read` | The audit log. |
| Settings | `settings:read` | Runtime settings; editing needs `settings:write`. |
| Profile | everyone | Own display name, email and password. |

The UI is available in English, Chinese and French, with a light and a dark theme.
