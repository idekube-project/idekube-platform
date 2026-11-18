# docker buildx bake            build both images for the host platform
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
  default = "golang:1.26-bookworm"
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
  targets = ["apiserver", "frontend"]
}

target "_common" {
  platforms = PLATFORMS == "" ? [] : split(",", PLATFORMS)
  args = {
    VERSION = VERSION
  }
  labels = {
    "org.opencontainers.image.source"  = "https://github.com/idekube-project/idekube-platform"
    "org.opencontainers.image.version" = VERSION
  }
}

target "apiserver" {
  inherits   = ["_common"]
  context    = "backend"
  dockerfile = "../deploy/docker/backend.Dockerfile"
  tags       = tags("apiserver")
  args = {
    GO_IMAGE      = GO_IMAGE
    RUNTIME_IMAGE = RUNTIME_IMAGE
  }
}

target "frontend" {
  inherits   = ["_common"]
  context    = "frontend"
  dockerfile = "../deploy/docker/frontend.Dockerfile"
  tags       = tags("frontend")
  contexts = {
    nginx-conf = "deploy/docker"
  }
  args = {
    NODE_IMAGE  = NODE_IMAGE
    NGINX_IMAGE = NGINX_IMAGE
  }
}
