---
title: Development setup
sidebar_label: Setup
---

## Repository layout

```text
backend/    Python 3.12, FastAPI, SQLAlchemy 2 (async) + Alembic, PostgreSQL, Valkey
frontend/   Vue 3 + TypeScript + Vite single-page application
proto/      Control plane to worker contract (protobuf)
deploy/     Helm chart, Dockerfiles, local development stack
docs/       This site (Docusaurus)
hack/       One-off cluster scripts, not part of the product
```

`AGENTS.md` at the root states the conventions for code, comments and commits. Read it before a first change.

## Tools

Python 3.12 with [uv](https://docs.astral.sh/uv/), Node.js 22 with pnpm, Docker with Compose and Buildx, Helm, and `make`. Everything goes through the root `Makefile`; `make help` lists the targets.

## Run it locally

```shell
make dev.up         # PostgreSQL and Valkey in Docker, on 127.0.0.1:5432 and :6379
make backend.run    # apply migrations, then the API server on :8080
make frontend.run   # Vite dev server on :5173, proxying /v1 to :8080
```

Open `http://localhost:5173`. The first `make backend.run` creates the user `admin` and logs its generated password once (`created 'admin' with password ...`). Set `IDEKUBE_BOOTSTRAP_ADMIN_PASSWORD` beforehand to choose it.

The API server serves interactive API documentation at `http://127.0.0.1:8080/docs`.

:::caution
Outside a cluster the Kubernetes driver uses your kubeconfig's current context and the namespace `default` (or `cluster.namespace`). A locally running backend really creates Deployments and claims there. Point your context at a disposable cluster such as minikube, or expect workspaces to stay in `starting` with a connection error as their status message.
:::

To give the local backend deployment-level settings, write a YAML file keyed by section and set `IDEKUBE_SETTINGS_FILE` to its path. The other variables are listed under [Process configuration](../administration/settings.md#process-configuration).

`make dev.down` stops the two services and drops their data.

For the complete system, images and chart included, use [`make minikube.up`](../getting-started/local-cluster.md).

## Make targets

| Target | Does |
|---|---|
| `dev.up`, `dev.down` | Start, or stop and wipe, PostgreSQL and Valkey for development. |
| `backend.run` | Migrate, then run the API server on `:8080`. |
| `frontend.run` | Run the web UI on `:5173`. |
| `docs.run` | Serve this site with live reload. |
| `gen` | Regenerate everything derived from `proto/` and the API (`gen.proto`, `gen.openapi`, `gen.client`). |
| `gen.check` | Regenerate and fail when the committed files are stale. |
| `fmt` | Format the backend (ruff) and the frontend (prettier). |
| `lint` | Lint the backend and the frontend, type-check the frontend, `helm lint` the chart. |
| `test` | Run backend and frontend tests. |
| `images` | Build both images for this machine and load them into Docker. |
| `images.push` | Build `linux/amd64` and `linux/arm64` images and push them to `REGISTRY`. |
| `chart` | Package the Helm chart into `dist/`. |
| `docs` | Build this site into `docs/build`. |
| `minikube.up`, `minikube.down` | Install into, or remove from, a local minikube. |

`VERSION` defaults to `git describe`; `REGISTRY` defaults to `ghcr.io/idekube-project`.

## Tests

```shell
make test
```

This starts the development services, creates the database `idekube_test` if needed, and runs `pytest` in `backend/` and `vitest` in `frontend/`.

Backend tests run against real PostgreSQL (database `idekube_test`) and Valkey (database 15), and replace the Kubernetes driver with a fake that converges instantly or reports what a test tells it to. No cluster is needed. To run a subset:

```shell
cd backend && uv run pytest tests/test_reconcile.py
cd backend && uv run pytest -k quota
```

Against a running installation, `hack/e2e.sh` exercises the real driver and the ingress; see [Local cluster](../getting-started/local-cluster.md#check-it-end-to-end).

## Generated code

Three artifacts are generated and committed:

| Target | From | To |
|---|---|---|
| `make gen.proto` | `proto/` | `backend/idekube/gen/` |
| `make gen.openapi` | The API routes and schemas | `backend/openapi.json` |
| `make gen.client` | `backend/openapi.json` | `frontend/src/api/schema.d.ts` |

Run `make gen` after touching `proto/`, an API schema or a route, and commit the result. CI runs `make gen.check` and fails when the output is stale. Never edit the generated files, and never hand-write a request or response type in the frontend.
