---
title: Release process
sidebar_label: Releases
---

A release is a version tag `vX.Y.Z` (together with a matching Go subdirectory module tag `backend/vX.Y.Z`) and the artifacts built from it:

| Artifact | Reference |
|---|---|
| API server image | `ghcr.io/idekube-project/idekube-platform-apiserver:vX.Y.Z` |
| Worker agent image | `ghcr.io/idekube-project/idekube-platform-agent:vX.Y.Z` |
| Workspace sidecar image | `ghcr.io/idekube-project/idekube-platform-sidecar:vX.Y.Z` |
| Frontend image | `ghcr.io/idekube-project/idekube-platform-frontend:vX.Y.Z` |
| Platform Helm chart | `oci://ghcr.io/idekube-project/charts/idekube-platform`, version `X.Y.Z` |
| Worker Helm chart | `oci://ghcr.io/idekube-project/charts/idekube-worker`, version `X.Y.Z` |
| [`idkctl`](../using/cli.md) | Assets of the GitHub release: `idkctl_vX.Y.Z_<os>_<arch>` for `linux`, `darwin` and `windows` (`.exe`) on `amd64` and `arm64`, and their `checksums.txt` |

The images are built for `linux/amd64` and `linux/arm64`. Both charts' versions are the tag without the `v` and their `appVersion` is the tag (including the embedded `idekube-worker` subchart inside `idekube-platform`), so a chart version always deploys the images of the same release. Because the Go module lives in the `backend/` subdirectory (`github.com/idekube-project/idekube-platform/backend`), tag **both** `vX.Y.Z` and `backend/vX.Y.Z` on the release commit so `go get .../backend/client@vX.Y.Z` and `go install .../backend/cmd/idkctl@vX.Y.Z` resolve cleanly.

## Publishing

Publishing a GitHub release for `vX.Y.Z` (alongside the `backend/vX.Y.Z` tag on the same commit) runs the `release` workflow, which:

1. builds all four images (`apiserver`, `agent`, `sidecar`, `frontend`) with `docker buildx bake` and pushes them, also as `latest` unless the release is a pre-release;
2. packages both Helm charts (`idekube-platform` and `idekube-worker`) with `make chart` (verifying no `:dev` tags remain) and pushes them with `helm push`;
3. builds `idkctl` for each system and attaches it to the release, with the SHA-256 sums in `checksums.txt`.

The workflow can also be started manually with a version; it checks out that tag and builds the artifacts cleanly.

## By hand

The same steps from a checkout of the tag, after `docker login ghcr.io` and `helm registry login ghcr.io`:

```shell
git tag v1.2.3 && git tag backend/v1.2.3
make images.push VERSION=v1.2.3
make chart VERSION=v1.2.3
helm push dist/idekube-platform-1.2.3.tgz oci://ghcr.io/idekube-project/charts
helm push dist/idekube-worker-1.2.3.tgz oci://ghcr.io/idekube-project/charts
```

The version is baked into the API server, agent, sidecar and `idkctl` binaries and reported by `GET /v1/meta`.

## Before tagging

- `make fmt lint test` passes and `make gen.check` reports nothing stale.
- The [security guardrails](security.md) hold, with no open P0/P1 finding; their required adversarial and failure-interleaving tests pass.
- New schema changes have a migration that the previous release can run against during a rolling upgrade.
- `TIER=extended make e2e` passes against a `make minikube.up` installation with the development services, Canvas, Zitadel and a second worker.

## Websites

The project's site at `idekube.io` and this documentation are Cloudflare Workers that serve static files. Cloudflare's Workers Builds pulls this repository and deploys a Worker when a commit that changes its directory reaches `main`; a commit on another branch is built as a preview, at a URL of its own. A Worker's `wrangler.jsonc`, in its directory, names it and says which files it serves and on which domains.

| Worker | Directory | Domains | Build command | Build watch paths |
|---|---|---|---|---|
| `idekube-landing` | `sites/landing/` | `idekube.io`; `www.idekube.io` redirects there, with the same path | none: `public/` is served as it is | `sites/landing/*` |
| `idekube-docs` | `docs/` | `docs.idekube.io` | `pnpm build` | `docs/*` |

To connect one, in the Cloudflare account that holds the `idekube.io` zone: **Workers & Pages**, **Create application**, then the GitHub repository. Name the Worker as its `wrangler.jsonc` does, or its builds fail; set the root directory to its directory, the build command, and the deploy command `npx wrangler deploy`. Under the Worker's **Settings**, **Build**, set the build watch paths and enable preview builds. Cloudflare installs the dependencies with the pnpm of `package.json`'s `packageManager`. The first deployment adds the Worker's domains, with their DNS records and certificates; a hostname that already has a CNAME record must be freed first.

By hand, after `pnpm exec wrangler login`: `pnpm install && pnpm build && pnpm exec wrangler deploy` in `docs/`, `pnpm install && pnpm exec wrangler deploy` in `sites/landing/`.
