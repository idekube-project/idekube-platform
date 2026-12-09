---
title: First sign-in
---

## Get the administrator password

The first administrator is created by `idekube migrate` with the username from `admin.username` (default `admin`) and the role `super_admin`. Unless you set `admin.password`, the password is generated at install time and stored in the release secret:

```shell
kubectl -n idekube get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d
```

`helm install` prints the same command with your release name and namespace.

With [Docker Compose](install-docker.md), the username and password are `IDEKUBE_ADMIN_USERNAME` and `IDEKUBE_ADMIN_PASSWORD` of `.env`. Without a password, the first `migrate` generated one and wrote it, in plain text, to its log:

```shell
docker compose logs migrate | grep 'bootstrap administrator'
```

Note it at once: the log goes when `migrate` is recreated, as an upgrade does.

Open the platform host in a browser and sign in.

:::note
The secret is only used to create the account. Changing the password later, in the UI or by changing `admin.password` (`IDEKUBE_ADMIN_PASSWORD`), does not update the other side. If the account already exists, `admin.password` has no effect.
:::

## Then

1. **Change the password** on the **Security** tab of the **Profile** page (open the account menu at the bottom of the sidebar).
2. **Check the settings and local worker.** Confirm the platform URL (`platform.external_url`) on the **Settings** page (under Platform) and verify that the `local` worker is online with your workspace domain on the **Workers** page (under Operations). On a Docker Compose installation, `local` stays offline: [add a worker](install-docker.md#add-a-worker) and remove `local`. See [Runtime settings](../administration/settings.md) and [Workers](../administration/workers.md).
3. **Publish a few templates.** On the **Templates** page, start a new template from one of the `idekube-container` examples, submit it, open it from the **Review** tab to click **Approve**, and then choose **Share with everyone** from the **More actions** (`…`) menu at the top right of the template page. Users cannot create workspaces without one. See [Templates](../administration/templates.md).
4. **Add users** on the Users page, or [configure single sign-on](../administration/single-sign-on.md) so that accounts are created on first sign-in.
5. **Adjust the default quota** if the built-in one does not fit. See [Quotas](../administration/quotas.md).

## The web UI

| Page | Sidebar group | Visible to | Purpose |
|---|---|---|---|
| **Workspaces** | main | everyone | Create, open, start, stop, resize and delete workspaces. |
| **Clusters** | main | everyone | Create and manage multi-node workspace clusters. |
| **Volumes** | main | everyone | Create, grow, clone, archive, share, attach and delete volumes. |
| **Templates** | main | everyone | Browse templates, author revisions (`template:author`) and review submissions (`template:review`). |
| **Teams** | main | everyone | View personal and shared teams, members, quotas and spending. |
| **Users** | People and billing | `user:read` | Manage accounts, roles, tags and sessions. |
| **Roles** | People and billing | `role:read` | Inspect built-in roles and manage custom roles. |
| **Billing** | People and billing | `billing:read`, `billing:manage`, `billing:credit` or `billing:quota` | Billing plans, team credits, quotas and quota requests. |
| **Announcements** | People and billing | `notification:send` | Send announcements and test email/webhook delivery. |
| **Audit log** | Operations | `audit:read` | Search and export the audit log. |
| **Background jobs** | Operations | `job:read` | Inspect, retry, cancel and reschedule background jobs. |
| **Workers** | Operations | `worker:read` | Enroll, configure, cordon, drain, resume and monitor workers. |
| **Metrics** | Operations | `worker:read` | Cluster, node, workspace and volume resource utilization. |
| **Network** | Operations | `settings:write` | Platform and worker workspace network policies and CNI enforcement status. |
| **Backups** | Operations | `backup:manage` | Take, inspect and download database backups. |
| **Plugins** | Platform | `settings:read` | Enable or disable compiled-in plugins (`settings:write` to toggle). |
| **Settings** | Platform | `settings:read` | Runtime settings (`settings:write` to edit). |
| **Profile** | account menu (bottom of sidebar) | everyone | Own display name, email, password, two-step verification, SSH keys, API tokens and notification preferences. |

The UI is available in English, Chinese and French, with a light and a dark theme.
