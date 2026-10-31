# Architecture checks beyond depguard: core module layering, module cycles, blank imports of plugins, callers of
# db.ShardLeaseStore, and provider SDKs that the idekube-platform binary must not link.

BINARY_DEPS_CHECK_DIR      := $(OUTPUT_DIR)/binary-deps-check
PLATFORM_FORBIDDEN_MODULES ?= k8s.io/client-go

##@ Architecture

.PHONY: arch-check binary-deps-check

lint: arch-check binary-deps-check

arch-check: ## check core module layering and cycles, blank imports of plugins, and db.ShardLeaseStore callers (part of lint)
	@echo "===========> Checking module layering and import rules"
	@cd $(ROOT_DIR) && $(GO) run ./scripts/archcheck $(ROOT_DIR)

binary-deps-check: ## fail when idekube-platform links a module in PLATFORM_FORBIDDEN_MODULES (part of lint)
	@echo "===========> Checking the modules linked into idekube-platform"
	@mkdir -p $(BINARY_DEPS_CHECK_DIR)
	@cd $(ROOT_DIR) && CGO_ENABLED=0 $(GO) build -o $(BINARY_DEPS_CHECK_DIR)/idekube-platform ./cmd/idekube-platform
	@GO=$(GO) $(ROOT_DIR)/scripts/binary-deps-check.sh $(BINARY_DEPS_CHECK_DIR)/idekube-platform $(PLATFORM_FORBIDDEN_MODULES)
