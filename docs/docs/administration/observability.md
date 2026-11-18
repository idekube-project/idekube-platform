---
title: Observability
---

## Health

| Endpoint | Meaning |
|---|---|
| `GET /healthz` | The process is up. |
| `GET /readyz` | PostgreSQL and Valkey are reachable. |

`GET /v1/system` (`settings:read`) returns the version and the replica name.

## Metrics

Each API server exposes Prometheus metrics on `/metrics`, port 8080. The platform Ingress only routes `/v1`, so `/metrics` is reachable inside the cluster only.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `idekube_http_requests_total` | counter | `method`, `route`, `status` | HTTP requests. `route` is the route template, not the path. |
| `idekube_http_request_duration_seconds` | histogram | `method`, `route` | HTTP request duration. |
| `idekube_objects` | gauge | `kind`, `phase` | Number of rows by kind (`workspace`, `volume`) and phase. |

The standard process (`process_*`) and Go runtime (`go_*`) metrics of the Prometheus client library are exposed as well.

`idekube_objects` is read from the database on every scrape, so every replica reports the same values. Aggregate it with `max`, not `sum`.

### Scraping

The API server pods carry the annotations `prometheus.io/scrape: "true"`, `prometheus.io/port: "8080"` and `prometheus.io/path: /metrics`. A Prometheus that discovers pods by annotation picks them up without further configuration.

For clusters without one, `prometheus.enabled: true` deploys a small Prometheus that scrapes every API server replica every 30 seconds:

```yaml title="values.yaml"
prometheus:
  enabled: true
  retention: 15d
  storage:
    size: 20Gi
```

Reach it with `kubectl -n idekube port-forward pod/idekube-prometheus-0 9090`.

## Logs

The API server logs to standard output only; shipping and retention belong to the cluster. The chart turns on JSON logging: one object per line with `time`, `level`, `logger` and `message`, followed by the fields of the event, such as `error`, and the `request_id` of the request it happened in. `apiserver.logLevel` sets the level the server starts with.

How much is logged is a runtime setting, so a long-running installation is quietened or made verbose without a restart:

| `logging.` | Default | |
|---|---|---|
| `level` | empty | `debug`, `info`, `warn` or `error`; empty keeps the level the server started with. |
| `access_log` | `errors` | Which API requests get a line from the `access` logger: `off`, `errors` (failed and slow ones) or `all`. |
| `slow_request_ms` | `2000` | A request taking longer is logged as slow. |

A request line has the method, the route template, the path without its query (which may carry codes and tickets), the status, the duration, the client address and whether it was slow.

`filebeat.enabled: true` deploys Filebeat as a DaemonSet that ships the container logs of the release namespace and of the workspaces namespace, that is, both the control plane and the workspaces. The JSON lines of the API servers are decoded into the `idekube` field. `filebeat.output` is rendered verbatim as the `output` section of `filebeat.yml`:

```yaml title="values.yaml"
filebeat:
  enabled: true
  output:
    elasticsearch:
      hosts: ["http://elasticsearch:9200"]
```

Filebeat runs as root with host paths mounted, and the chart creates a ClusterRole for it to read pod, namespace and node metadata.

## Audit log

The actions listed below are recorded in the `audit_logs` table, each in the same database transaction as the change it describes: the record commits with the change or not at all.

A record has the time (`at`), the actor (`actor_id`, `actor_name`), the `action`, the `target`, the client `ip` and a `detail` object. Actions the platform takes on its own, such as stopping an idle workspace, have the actor name `system`.

| Area | Actions |
|---|---|
| Sign-in | `auth.login`, `auth.login_failed`, `auth.mfa_failed` |
| Users | `user.create`, `user.update`, `user.delete`, `user.password_change`, `user.unblock`, and the `user.mfa_*`, `user.token_*`, `user.ssh_key_*` and `user.identity_*` changes of accounts |
| Teams | `team.create`, `team.update`, `team.delete`, `team.member_*`, `team.credit` |
| Templates | `template.create`, `template.update`, `template.delete`, `template.submit`, `template.withdraw`, `template.approve`, `template.reject` |
| Workspaces | `workspace.create`, `workspace.update`, `workspace.start`, `workspace.stop`, `workspace.delete`, `workspace.attach`, `workspace.detach` |
| Volumes | `volume.create`, `volume.update`, `volume.delete` |
| Settings | `settings.update` |
| Jobs | `job.create`, `job.run`, `job.retry`, `job.cancel`, `job.schedule` |
| Audit | `audit.export` |

Read it on the Audit page or with `GET /v1/audit` (`audit:read`). The endpoint filters by `q` (actor name or target), `action` (prefix, so `workspace.` matches all workspace actions), `since` and `until`.

Records older than `audit.retention_days` (default 180) are deleted by the hourly `audit.prune` job, a few thousand at a time so that years of records go without one long transaction. To keep them longer, export them first: **Export** on the Audit page, or `GET /v1/audit/export` with the same filters, streams every selected record, oldest first, as JSON Lines. Each export is itself recorded as `audit.export`.
