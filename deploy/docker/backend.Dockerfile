# syntax=docker/dockerfile:1
# Base images are arguments so that an air-gapped build can point at a mirror.
ARG GO_IMAGE=golang:1.26.10-bookworm
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

# Cross-compiles on the build machine: a multi-arch build needs no emulation.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH VERSION=dev
ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# Every command at once: the images below share this stage.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/idekube-project/idekube-platform/backend/core/config.Version=${VERSION}" \
    -o /out/ ./cmd/...

# The control plane.
FROM ${RUNTIME_IMAGE} AS apiserver
COPY --from=build /out/idekube /usr/local/bin/idekube
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["idekube"]
CMD ["serve"]

# The agent of a worker, in the worker's cluster.
FROM ${RUNTIME_IMAGE} AS agent
COPY --from=build /out/idekube-agent /usr/local/bin/idekube-agent
USER 10001:10001
EXPOSE 8081
ENTRYPOINT ["idekube-agent"]

# Next to every workspace; it runs as the workspace's user.
FROM ${RUNTIME_IMAGE} AS sidecar
COPY --from=build /out/idekube-sidecar /usr/local/bin/idekube-sidecar
EXPOSE 7070
ENTRYPOINT ["idekube-sidecar"]
