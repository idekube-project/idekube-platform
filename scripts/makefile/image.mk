# Container images. docker-bake.hcl is the source of truth (targets, platforms, tags); these targets wrap
# docker buildx bake and pass it the version and build metadata. Every binary under cmd/ except the CLI is one image,
# $(REGISTRY)/<binary>:$(VERSION).

DOCKER          ?= docker
REGISTRY        ?= ghcr.io/idekube-project
IMAGES          ?=
IMAGE_PLATFORMS ?= linux/$(GOARCH)
IMAGE_OUTPUT    ?= type=docker
BUILDX_BUILDER  ?=

IMAGE_BINARIES := $(filter-out idekube,$(notdir $(wildcard $(ROOT_DIR)/cmd/*)))
IMAGE_BAKE      = cd $(ROOT_DIR) && REGISTRY='$(REGISTRY)' VERSION='$(VERSION)' GIT_COMMIT='$(GIT_COMMIT)' \
                  GIT_TREE_STATE='$(GIT_TREE_STATE)' BUILD_DATE='$(BUILD_DATE)' GO_VERSION='$(GO_VERSION)' \
                  $(DOCKER) buildx bake $(if $(BUILDX_BUILDER),--builder '$(BUILDX_BUILDER)')

##@ Images

.PHONY: image image-check image-push

image: ## build images for IMAGE_PLATFORMS (default: this machine's architecture) and load them into Docker (IMAGES, IMAGE_OUTPUT, BUILDX_BUILDER)
	@echo "===========> Building $(or $(IMAGES),every image) $(VERSION) for $(IMAGE_PLATFORMS)"
	@$(IMAGE_BAKE) --set '*.platform=$(IMAGE_PLATFORMS)' --set '*.output=$(IMAGE_OUTPUT)' $(IMAGES)

image-check: ## check that each loaded image's version command prints the version injected at build time (IMAGES)
	@for binary in $(or $(IMAGES),$(IMAGE_BINARIES)); do \
		image='$(REGISTRY)'/$$binary:'$(VERSION)'; \
		echo "===========> Checking the version of $$image"; \
		info=$$($(DOCKER) run --rm "$$image" version) || exit 1; \
		echo "$$info"; \
		version=$$(awk '$$1 == "GitVersion:" { print $$2 }' <<<"$$info"); \
		[ "$$version" = '$(VERSION)' ] || { echo "$$image reports GitVersion '$$version', want '$(VERSION)'" >&2; exit 1; }; \
	done

image-push: ## build and push every platform of docker-bake.hcl; needs an explicit REGISTRY and a registry login (IMAGES, BUILDX_BUILDER)
	@case '$(origin REGISTRY)' in 'command line'|environment) ;; \
		*) echo "image-push needs an explicit REGISTRY, e.g. make image-push REGISTRY=ghcr.io/idekube-project" >&2; exit 1 ;; esac
	@echo "===========> Building and pushing $(or $(IMAGES),every image) $(VERSION) to $(REGISTRY)"
	@$(IMAGE_BAKE) --push $(IMAGES)
