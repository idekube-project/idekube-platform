# syntax=docker/dockerfile:1
# Base images are arguments so that an air-gapped build can point at a mirror.
ARG GO_IMAGE=golang:1.26-bookworm
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

# Cross-compiles on the build machine: a multi-arch build needs no emulation.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/idekube-project/idekube-platform/backend/core/config.Version=${VERSION}" \
    -o /out/idekube ./cmd/idekube

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/idekube /usr/local/bin/idekube
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["idekube"]
CMD ["serve"]
