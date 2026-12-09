---
title: Install with Docker Compose
---

The control plane runs on one host with Docker Compose: the API server, the web UI, PostgreSQL, Valkey, and Caddy in front, which serves them over HTTPS with a certificate from Let's Encrypt. Workspaces still run on [workers](../administration/workers.md), Kubernetes clusters whose agents dial the control plane; the host needs no route to them.

```mermaid
flowchart LR
  people[Browsers] -->|443| caddy
  agents[Worker agents] -->|443, WebSocket| caddy
  subgraph host[The host]
    caddy[caddy] -->|/v1| apiserver[apiserver]
    caddy -->|/| frontend[frontend]
    apiserver --> postgres[(postgres)]
    apiserver --> valkey[(valkey)]
  end
```

What this gives up against the [Helm chart](install.md):

- **One host.** There is one API server and one PostgreSQL and Valkey each, on the host's disk. For [high availability](../administration/high-availability.md), install the chart.
- **No worker of its own.** The database starts with a worker named `local`, as the chart's does, but no agent ever connects to it. Enroll each worker and install it in its cluster, then remove `local` ([Add a worker](#add-a-worker)).

PostgreSQL and Valkey sit on a Docker network with no route out and no published port; only Caddy's ports 80 and 443 are published.

## Requirements

- **Docker Engine with Docker Compose v2.24 or later**, on Linux; see [Install Docker Engine](https://docs.docker.com/engine/install/).
- **At least 2 vCPU, 4 GB of memory and 20 GB of disk.**
- **Ports 80 and 443 open to the internet**, TCP, and UDP on 443 for HTTP/3. Caddy answers Let's Encrypt's challenges on them and redirects HTTP to HTTPS.
- **A DNS record for the platform host**, for example `idekube.example.org`, pointing at the host. Point it at the host itself, not through a CDN's proxy: the API then reads the client's address from Caddy alone (see [Security](../administration/security.md#the-clients-address)).

## Get the files

Run the commands of this page as root (`sudo -i`): they write to `/opt` and drive Docker.

Download `compose.yaml` and `.env.example` of the release you install into a directory of their own, and make `.env` from the example:

```shell
version=v0.1.0
mkdir -p /opt/idekube && cd /opt/idekube
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/compose.yaml
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/.env.example
cp .env.example .env && chmod 600 .env
```

The Compose project is named `idekube`: its containers, networks and volumes are prefixed with it.

## Configure

Fill in `.env`; it holds the secrets, and `docker compose` reads it from the directory of `compose.yaml`. The optional variables are commented out: remove the `#` to set one.

| Variable | Meaning |
|---|---|
| `IDEKUBE_DOMAIN` | The platform host, `idekube.example.org`. `platform.external_url` is `https://` followed by it. |
| `IDEKUBE_VERSION` | The release, with its `v`: `v0.1.0`. |
| `IDEKUBE_SECRET_KEY` | Signs tokens and seals stored secrets; at least 32 bytes. Generate it with `openssl rand -base64 36`. |
| `POSTGRES_PASSWORD`, `VALKEY_PASSWORD` | Generate each with `openssl rand -hex 32`. They are written into connection URLs, so keep to characters a URL carries as they are. |
| `IDEKUBE_ADMIN_USERNAME`, `IDEKUBE_ADMIN_PASSWORD` | The first administrator, `admin` by default. The password has 8 to 256 characters; without one, `migrate` generates one and logs it (see [First sign-in](first-sign-in.md)). |
| `IDEKUBE_CONNECT_SRC` | The workspace hosts of your workers, space-separated, such as `https://*.ws.example.org`. The platform's pages read workspaces' files and tasks there. Empty until you enroll a worker. |
| `IDEKUBE_REGISTRY` | Registry of the platform's images, `ghcr.io/idekube-project` by default; see [Air-gapped installs](../administration/air-gapped.md). |
| `IDEKUBE_LOG_LEVEL` | `INFO` by default. |
| `IDEKUBE_PREVIOUS_SECRET_KEYS` | Keys `IDEKUBE_SECRET_KEY` replaced, while they are [rotated](../administration/security.md#rotating-the-secret-key). |
| `IDEKUBE_EDGE_SUBNET` | Subnet of the Docker network between Caddy and the API server, `192.168.255.0/24` by default. Change it if it overlaps one the host already has. |

:::danger Back up `IDEKUBE_SECRET_KEY` outside the host
It is not in database [backups](../administration/backups.md). Without it, sealed worker mTLS CAs, 2FA seeds, environment variables, cluster SSH keys, user webhooks and Git and Canvas tokens cannot be opened.
:::

`compose.yaml` writes the [deployment settings file](../administration/settings.md#three-layers) from `.env`: `platform.external_url`, and `security.trusted_proxies` set to `IDEKUBE_EDGE_SUBNET` with `security.trusted_proxy_hops: 1`, so that the API believes Caddy alone about the client's address. Change other settings on the **Settings** page.

## Start

```shell
docker compose up -d
```

PostgreSQL and Valkey start first. Then `migrate` applies the database migrations, creates the first administrator and exits; it runs again on every `docker compose up`. The API server starts once it has exited successfully.

Caddy obtains the certificate within seconds of starting; until then, HTTPS requests fail with a TLS alert. `docker compose logs caddy | grep 'certificate obtained'` shows when it has it. If it never comes, check that the DNS record points at the host and that ports 80 and 443 are open.

Check that everything runs:

```shell
docker compose ps -a
docker compose exec caddy wget -qO- http://apiserver:9090/healthz/readiness
curl -fsS https://idekube.example.org/v1/meta
```

`migrate` shows as exited with code `0`, the others as running; the readiness check answers `{"status":"ok"}`, and `/v1/meta` the version. `docker compose logs <service>` shows what a service logged: the API server logs JSON. Each container keeps 5 files of 10 MB of logs.

Then continue with [First sign-in](first-sign-in.md).

## Add a worker

1. Enroll the worker and install its agent in its cluster as described in [Workers](../administration/workers.md#enroll-a-worker), with `controlPlane.url=https://idekube.example.org`, your `IDEKUBE_DOMAIN`. The worker shows as online on the **Workers** page within seconds.
2. Add its workspace domain to `IDEKUBE_CONNECT_SRC` in `.env`, for example `https://*.ws.example.org`, and apply it:

   ```shell
   docker compose up -d
   ```

3. Remove the worker `local`, which stays offline: **Remove worker** on its page. Until then, people creating a workspace see it among the workers to choose.

## Upgrade

Read the [release notes](https://github.com/idekube-project/idekube-platform/releases). Then, in the directory of `compose.yaml`, download the new release's `compose.yaml` and `.env.example` and set `IDEKUBE_VERSION` in `.env` to it:

```shell
version=v0.2.0
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/compose.yaml
curl -fsSLO https://raw.githubusercontent.com/idekube-project/idekube-platform/$version/deploy/compose/.env.example
sed -i "s/^IDEKUBE_VERSION=.*/IDEKUBE_VERSION=$version/" .env
docker compose config -q
```

`docker compose config -q` names any variable the new release requires that `.env` lacks; add it from the new `.env.example`, which also describes the optional ones. Then apply:

```shell
docker compose pull
docker compose run --rm migrate
docker compose up -d
```

`docker compose run --rm migrate` brings the database up to date while the previous release still serves: migrations only add to the schema, and the previous release runs against what they add. `up -d` then replaces the containers: the API is unreachable for a few seconds, and the web UI for about ten, while the previous API server finishes its requests. Agents reconnect on their own. Upgrade the control plane before the workers' agents; see [Workers](../administration/workers.md#upgrades).

## Operate

- **Backups.** Configure [object storage](../administration/storage.md#object-storage) and the platform backs its database up there; [Backups](../administration/backups.md#with-docker-compose) shows how to restore one with Compose.
- **Data.** PostgreSQL, Valkey and Caddy's certificates live in the volumes `idekube_postgres`, `idekube_valkey` and `idekube_caddy-data`. `docker compose down` keeps them; `docker compose down -v` deletes them, and with them everything the platform holds.
- **Metrics.** The API server serves Prometheus metrics on port `9090` of the `idekube_edge` network, at `http://apiserver:9090/metrics`; attach your Prometheus to that network, or publish the port on `127.0.0.1` in a `compose.override.yaml`. See [Observability](../administration/observability.md).
- **Changes of your own**, such as more deployment settings or other resource limits, go in a `compose.override.yaml` beside `compose.yaml`, which Docker Compose merges, so that the release's file can replace `compose.yaml` on upgrade.
