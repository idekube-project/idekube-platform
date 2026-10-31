# Web console (web/): dependencies and type checking. Only the generated API client exists so far.

WEB_DIR := $(ROOT_DIR)/web

# pnpm writes node_modules/.modules.yaml on every install; it doubles as the install stamp.
WEB_DEPS_STAMP := $(WEB_DIR)/node_modules/.modules.yaml

##@ Web

.PHONY: web-deps web-typecheck web-clean

setup: web-deps
clean-all: web-clean

web-deps: $(WEB_DEPS_STAMP) ## install web dependencies with pnpm

$(WEB_DEPS_STAMP): $(WEB_DIR)/package.json $(WEB_DIR)/pnpm-lock.yaml
	@echo "===========> Installing web dependencies"
	@node_major="$$(node --version | sed 's/^v\([0-9]*\).*/\1/')"; \
	if [ "$$node_major" != "$(NODE_VERSION)" ]; then \
		echo "===========> Warning: Node $$node_major differs from the pinned Node $(NODE_VERSION) (web/.nvmrc) that CI uses"; \
	fi
	@cd $(WEB_DIR) && $(PNPM) install --frozen-lockfile
	@touch $@

web-typecheck: web-deps ## type-check web/ with tsc
	@echo "===========> Type-checking web/"
	@cd $(WEB_DIR) && $(PNPM) run typecheck

web-clean: ## remove web dependencies
	@echo "===========> Cleaning web dependencies"
	@rm -rf $(WEB_DIR)/node_modules
