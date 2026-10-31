# Source of truth for the container images: one image per binary, ghcr.io/idekube-project/<binary>:<version>.
# make image / make image-push pass VERSION, the build metadata, and the platforms; see scripts/makefile/image.mk.

variable "REGISTRY" {
  default = "ghcr.io/idekube-project"
}

variable "VERSION" {
  default = "dev"
}

variable "GIT_COMMIT" {
  default = ""
}

variable "GIT_TREE_STATE" {
  default = ""
}

variable "BUILD_DATE" {
  default = ""
}

variable "GO_VERSION" {
  default = "1.27"
}

group "default" {
  targets = ["image"]
}

target "image" {
  name       = binary
  matrix     = { binary = ["idekube-platform", "idekube-agent", "idekube-supervisor"] }
  context    = "."
  dockerfile = "Dockerfile"
  target     = binary
  platforms  = ["linux/amd64", "linux/arm64"]
  args = {
    GO_VERSION     = GO_VERSION
    GIT_VERSION    = VERSION
    GIT_COMMIT     = GIT_COMMIT
    GIT_TREE_STATE = GIT_TREE_STATE
    BUILD_DATE     = BUILD_DATE
  }
  tags = ["${REGISTRY}/${binary}:${VERSION}"]
  labels = {
    "org.opencontainers.image.title"    = binary
    "org.opencontainers.image.source"   = "https://github.com/idekube-project/idekube-platform"
    "org.opencontainers.image.licenses" = "Apache-2.0"
    "org.opencontainers.image.version"  = VERSION
    "org.opencontainers.image.revision" = GIT_COMMIT
    "org.opencontainers.image.created"  = BUILD_DATE
  }
}
