# Docs tooling: browse docs/prd locally with VitePress and leave comments (dev only).
# Comments are written to docs/prd/reviews/comments/<page>.json by docs/.vitepress/comments/server.ts.

DOCS_DIR  := $(ROOT_DIR)/docs
DOCS_HOST ?= 127.0.0.1
DOCS_PORT ?= 5173
PNPM      ?= pnpm

# pnpm writes node_modules/.modules.yaml on every install; it doubles as the install stamp.
DOCS_DEPS_STAMP := $(DOCS_DIR)/node_modules/.modules.yaml

##@ Docs

.PHONY: docs docs-deps docs-clean

docs: docs-deps ## serve docs/prd locally with inline comments (DOCS_HOST, DOCS_PORT)
	@echo "===========> Serving docs/prd at http://$(DOCS_HOST):$(DOCS_PORT)/"
	@cd $(DOCS_DIR) && $(PNPM) run dev --host $(DOCS_HOST) --port $(DOCS_PORT)

docs-deps: $(DOCS_DEPS_STAMP) ## install docs tooling dependencies

$(DOCS_DEPS_STAMP): $(DOCS_DIR)/package.json $(DOCS_DIR)/pnpm-lock.yaml
	@echo "===========> Installing docs dependencies"
	@cd $(DOCS_DIR) && $(PNPM) install --frozen-lockfile
	@touch $@

docs-clean: ## remove docs tooling dependencies and caches
	@echo "===========> Cleaning docs tooling"
	@rm -rf $(DOCS_DIR)/node_modules $(DOCS_DIR)/.vitepress/cache $(DOCS_DIR)/.vitepress/dist
