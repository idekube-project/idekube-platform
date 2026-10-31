# check=skip=InvalidDefaultArgInFrom
# One image per binary under cmd/ except the CLI; docker-bake.hcl selects the final stage named after the binary and
# passes GO_VERSION, the go directive of go.mod. The build and certs stages run on the build platform, so a
# multi-platform build needs no emulation.

ARG GO_VERSION
ARG UBUNTU_VERSION=24.04

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG GIT_VERSION
ARG GIT_COMMIT
ARG GIT_TREE_STATE
ARG BUILD_DATE
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    make build BIN_DIR=/out GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
        VERSION="${GIT_VERSION}" GIT_COMMIT="${GIT_COMMIT}" GIT_TREE_STATE="${GIT_TREE_STATE}" BUILD_DATE="${BUILD_DATE}"

FROM --platform=$BUILDPLATFORM ubuntu:${UBUNTU_VERSION} AS certs
ARG CA_CERTIFICATES_VERSION=20260816ubuntu0.24.04.1
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates="${CA_CERTIFICATES_VERSION}" \
    && rm -rf /var/lib/apt/lists/*

FROM ubuntu:${UBUNTU_VERSION} AS runtime
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 65532:65532

FROM runtime AS idekube-platform
ARG TARGETOS
ARG TARGETARCH
COPY --from=build /out/${TARGETOS}_${TARGETARCH}/idekube-platform /usr/local/bin/idekube-platform
ENTRYPOINT ["/usr/local/bin/idekube-platform"]

FROM runtime AS idekube-agent
ARG TARGETOS
ARG TARGETARCH
COPY --from=build /out/${TARGETOS}_${TARGETARCH}/idekube-agent /usr/local/bin/idekube-agent
ENTRYPOINT ["/usr/local/bin/idekube-agent"]

FROM runtime AS idekube-supervisor
ARG TARGETOS
ARG TARGETARCH
COPY --from=build /out/${TARGETOS}_${TARGETARCH}/idekube-supervisor /usr/local/bin/idekube-supervisor
ENTRYPOINT ["/usr/local/bin/idekube-supervisor"]
