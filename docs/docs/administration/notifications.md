---
title: Notifications
---

The platform tells people what concerns them: in an inbox and, for what matters, by email. Administrators also make announcements. Without a mail server everything still reaches the inbox, and people's profiles say that no email is sent.

## What people are told

The bell in the page header counts unread notifications and lists the latest; **See all notifications** opens the inbox. A notification links to what it is about.

| Kind | When | By email, unless someone chooses otherwise |
|---|---|---|
| Announcements | An administrator announces something. | Yes, if the announcement asks for it. |
| A workspace stopped for idleness | The platform stopped a workspace nobody used. | No |
| A workspace stopped for want of credit | The platform stopped a workspace because its team ran out of credit. | Yes |
| A workspace failed to start | A workspace that was starting failed, for example because its image cannot be pulled. Once per start, however often it fails again. | Yes |
| A workspace cannot be reached | The worker of a running workspace has not been heard from for five minutes. Once per start. | Yes |
| A volume was lost | A volume that held data is gone from its worker's cluster; see [Workers](workers.md#maintenance). Its creator and its team's owners. | Yes |
| A worker went silent | No agent of a worker was heard from for five minutes. Those who hold `worker:manage`, once each time. | Yes |
| A template was approved or rejected | A reviewer decided about a revision someone submitted, with the reviewer's note. | Yes |

Each kind is declared by the part of the platform it is about, so a release may have more than these. People are told about the workspaces they created and the templates they wrote; what concerns a workspace or a cluster whose creator's account is gone goes to the owners of its team. On their profile, under **Notifications**, they choose kind by kind which also reach them by email; everything reaches the inbox. Emails are written in the language they last read the platform in.

## Announcements

**Announcements**, under Administration, takes `notification:send`, which admins, operators and HR hold. An announcement goes to everyone, to the members of teams, to the holders of roles, or to people chosen by name, and reaches each of them once. Its words are delivered as written. Announcements are audited as `notification.announce`.

## Email

Set the mail server in the `notification` settings section:

| Field | Meaning |
|---|---|
| `smtp_host`, `smtp_port` | The mail server. Without a host, no email is sent. |
| `smtp_security` | `starttls` upgrades a plain connection and refuses to go on without encryption; `tls` connects with TLS from the start, usually on port 465; `none` is for a server on a trusted network. |
| `smtp_username`, `smtp_password` | Leave the username empty to send without signing in. |
| `from` | The sender, for example `IDEKube <noreply@example.org>`. |
| `emails_per_minute` | At most this many emails leave each minute, across the replicas. |
| `retention_days` | Notifications older than this are deleted, read or not. |

**Send a test email** on the Announcements page sends one to the caller, to try the settings. An email is only sent to an account with an email address.

The job `notification.email` sends the emails owed, within seconds of a notification and then every minute. A failed email is retried at the next run and given up on after five failures, or once it is a day old; the job's result and the warnings in the log say why. An email may be sent twice if a replica dies while sending.

## Turning it off

Its pages and the bell disappear, and nothing is told meanwhile. The inbox and the preferences are kept for when it is turned on again; notifications older than `retention_days` are only deleted while it is on.
