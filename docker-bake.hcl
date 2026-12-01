# docker buildx bake            build every image for the host platform
# docker buildx bake --push     with PLATFORMS=linux/amd64,linux/arm64 for a release

variable "REGISTRY" {
  default = "ghcr.io/idekube-project"
}

variable "VERSION" {
  default = "dev"
}

# Comma-separated; empty builds for the host platform only.
variable "PLATFORMS" {
  default = ""
}

# Also tag the build as "latest".
variable "LATEST" {
  default = false
}

# Base images, overridable for air-gapped builds.
variable "GO_IMAGE" {
  default = "golang:1.26.10-bookworm"
}
variable "RUNTIME_IMAGE" {
  default = "gcr.io/distroless/static-debian12:nonroot"
}
variable "NODE_IMAGE" {
  default = "node:22-alpine"
}
variable "NGINX_IMAGE" {
  default = "nginxinc/nginx-unprivileged:1.27-alpine"
}

function "tags" {
  params = [name]
  result = concat(
    ["${REGISTRY}/idekube-platform-${name}:${VERSION}"],
    LATEST ? ["${REGISTRY}/idekube-platform-${name}:latest"] : [],
  )
}

group "default" {
  targets = ["apiserver", "agent", "sidecar", "frontend"]
}

target "_common" {
  platforms = PLATFORMS == "" ? [] : split(",", PLATFORMS)
  args = {
    VERSION = VERSION
  }
  labels = {
    "org.opencontainers.image.url"           = "https://idekube.io"
    "org.opencontainers.image.documentation" = "https://docs.idekube.io"
    "org.opencontainers.image.source"        = "https://github.com/idekube-project/idekube-platform"
    "org.opencontainers.image.version"       = VERSION
    "org.opencontainers.image.licenses"      = "Apache-2.0"
    "org.opencontainers.image.vendor"        = "IDEKube Project"
  }
}

target "_backend" {
  inherits   = ["_common"]
  context    = "backend"
  dockerfile = "../deploy/docker/backend.Dockerfile"
  args = {
    GO_IMAGE      = GO_IMAGE
    RUNTIME_IMAGE = RUNTIME_IMAGE
  }
}

target "apiserver" {
  inherits = ["_backend"]
  target   = "apiserver"
  tags     = tags("apiserver")
  labels = {
    "org.opencontainers.image.title"       = "IDEKube Platform API server"
    "org.opencontainers.image.description" = "The control plane of IDEKube Platform: API, reconcilers and jobs; also runs its migrations"
  }
}

target "agent" {
  inherits = ["_backend"]
  target   = "agent"
  tags     = tags("agent")
  labels = {
    "org.opencontainers.image.title"       = "IDEKube Platform worker agent"
    "org.opencontainers.image.description" = "The agent of an IDEKube worker: it applies workspaces and volumes in its cluster and configures its gateway"
  }
}

target "sidecar" {
  inherits = ["_backend"]
  target   = "sidecar"
  tags     = tags("sidecar")
  labels = {
    "org.opencontainers.image.title"       = "IDEKube Platform workspace sidecar"
    "org.opencontainers.image.description" = "The native sidecar container of every IDEKube workspace"
  }
}

target "frontend" {
  inherits   = ["_common"]
  context    = "frontend"
  dockerfile = "../deploy/docker/frontend.Dockerfile"
  tags       = tags("frontend")
  labels = {
    "org.opencontainers.image.title"       = "IDEKube Platform web console"
    "org.opencontainers.image.description" = "The web console of IDEKube Platform, served by nginx"
  }
  contexts = {
    nginx-conf = "deploy/docker"
  }
  args = {
    NODE_IMAGE  = NODE_IMAGE
    NGINX_IMAGE = NGINX_IMAGE
  }
}
