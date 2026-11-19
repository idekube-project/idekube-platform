---
title: Release process
sidebar_label: Releases
---

A release is a version tag `vX.Y.Z` and the artifacts built from it:

| Artifact | Reference |
|---|---|
| API server image | `ghcr.io/idekube-project/idekube-platform-apiserver:vX.Y.Z` |
| Frontend image | `ghcr.io/idekube-project/idekube-platform-frontend:vX.Y.Z` |
| Helm chart | `oci://ghcr.io/idekube-project/charts/idekube-platform`, version `X.Y.Z` |

The images are built for `linux/amd64` and `linux/arm64`. The chart's version is the tag without the `v`; its `appVersion` is the tag, which is also the default image tag, so a chart version always deploys the images of the same release.

## Publishing

Publishing a GitHub release for the tag runs the `release` workflow, which:

1. builds both images with `docker buildx bake` and pushes them, also as `latest` unless the release is a pre-release;
2. packages the chart with `make chart` and pushes it with `helm push`.

The workflow can also be started manually with a version.

## By hand

The same steps from a checkout of the tag, after `docker login ghcr.io` and `helm registry login ghcr.io`:

```shell
make images.push VERSION=v1.2.3
make chart VERSION=v1.2.3
helm push dist/idekube-platform-1.2.3.tgz oci://ghcr.io/idekube-project/charts
```

The version is baked into the API server image and reported by `GET /v1/meta`.

## Before tagging

- `make fmt lint test` passes and `make gen.check` reports nothing stale.
- New schema changes have a migration that the previous release can run against during a rolling upgrade.
- `E2E_ALL=1 make e2e` passes against a `make minikube.up` installation with the development services, Canvas and a second worker.

## Documentation

This site is built from `docs/` and deployed to GitHub Pages when a change under `docs/` reaches `main`.
