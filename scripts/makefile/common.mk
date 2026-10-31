# Shared variables, pins, and housekeeping targets. Pins are overridable: make lint GOLANGCI_LINT_VERSION=x.y.z

GO_VERSION            ?= $(shell sed -n 's/^go //p' $(ROOT_DIR)/go.mod)
NODE_VERSION          ?= 24
PNPM                  ?= pnpm
GOLANGCI_LINT_VERSION ?= 2.15.0
HELM_VERSION          ?= 4.3.1

OUTPUT_DIR := $(ROOT_DIR)/_output
BIN_DIR    := $(OUTPUT_DIR)/bin
TOOLS_BIN  := $(OUTPUT_DIR)/tools/bin
CACHE_DIR  := $(ROOT_DIR)/.cache

# ?= keeps command-line and environment overrides; the := re-assignment evaluates each $(shell) once per make run.
VERSION        ?= $(shell git -C $(ROOT_DIR) describe --tags --always --dirty 2>/dev/null)
GIT_COMMIT     ?= $(shell git -C $(ROOT_DIR) rev-parse HEAD 2>/dev/null)
GIT_TREE_STATE ?= $(if $(GIT_COMMIT),$(if $(shell git -C $(ROOT_DIR) status --porcelain --untracked-files=no 2>/dev/null),dirty,clean))
BUILD_DATE     ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION        := $(VERSION)
GIT_COMMIT     := $(GIT_COMMIT)
GIT_TREE_STATE := $(GIT_TREE_STATE)
BUILD_DATE     := $(BUILD_DATE)

.PHONY: setup clean clean-all

setup: tools.golangci-lint ## install pinned tools into _output/tools/bin, web dependencies, and the git hooks

clean: ## remove build outputs and installed tools (_output/)
	@echo "===========> Removing $(OUTPUT_DIR)"
	@rm -rf $(OUTPUT_DIR)

clean-all: clean docs-clean ## clean, plus local caches (.cache/), docs tooling, and web dependencies
	@echo "===========> Removing $(CACHE_DIR)"
	@rm -rf $(CACHE_DIR)
