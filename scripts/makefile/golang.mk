# Go build, format, lint, and test targets. Every directory under cmd/ is one binary.

GO     ?= go
GOOS   ?= $(shell $(GO) env GOOS)
GOARCH ?= $(shell $(GO) env GOARCH)
GOOS   := $(GOOS)
GOARCH := $(GOARCH)

GO_MODULE      := $(shell sed -n 's/^module //p' $(ROOT_DIR)/go.mod)
GO_BIN_DIR      = $(BIN_DIR)/$(GOOS)_$(GOARCH)
GO_BUILD_FLAGS ?= -trimpath
GO_TEST_FLAGS  ?= -race
GO_LDFLAGS      = -X $(GO_MODULE)/internal/version.gitVersion=$(VERSION) \
                  -X $(GO_MODULE)/internal/version.gitCommit=$(GIT_COMMIT) \
                  -X $(GO_MODULE)/internal/version.gitTreeState=$(GIT_TREE_STATE) \
                  -X $(GO_MODULE)/internal/version.buildDate=$(BUILD_DATE)

GOLANGCI_LINT       := $(TOOLS_BIN)/golangci-lint
GOLANGCI_LINT_CACHE := $(CACHE_DIR)/golangci-lint

# Subsystems whose core module directory differs from the subsystem name.
GO_SUBSYSTEM_MODULE.identity         := iam
GO_SUBSYSTEM_MODULE.plugin-framework := plugin

# Package patterns of one subsystem: its core module, its process assembly or leaf package under internal/, and its plugins.
go_subsystem_pkgs = $(patsubst $(ROOT_DIR)/%,./%/...,$(wildcard $(addprefix $(ROOT_DIR)/,internal/core/$(or $(GO_SUBSYSTEM_MODULE.$(1)),$(1)) internal/$(1) plugins/$(1))))

##@ Build

.PHONY: build build-pkg

build: ## build all binaries into _output/bin/<goos>_<goarch>/ (GOOS, GOARCH)
	@echo "===========> Building $(notdir $(wildcard $(ROOT_DIR)/cmd/*)) $(VERSION) for $(GOOS)/$(GOARCH)"
	@CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(GO_BIN_DIR)/ ./cmd/...

build-pkg: ## build one binary: make build-pkg PKG=<binary> (GOOS, GOARCH)
	@[ -n "$(PKG)" ] && [ -d "$(ROOT_DIR)/cmd/$(PKG)" ] || { echo "PKG must name a directory under cmd/, got '$(PKG)'" >&2; exit 1; }
	@echo "===========> Building $(PKG) $(VERSION) for $(GOOS)/$(GOARCH)"
	@CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(GO_BIN_DIR)/$(PKG) ./cmd/$(PKG)

##@ Verify

# Pattern rules cannot be .PHONY (make skips implicit rules for phony targets), so test-% depends on FORCE instead.
.PHONY: fmt lint test tools.golangci-lint FORCE

fmt: tools.golangci-lint ## format Go code (gofmt, goimports) and protos (proto-fmt)
	@echo "===========> Formatting Go code"
	@GOLANGCI_LINT_CACHE=$(GOLANGCI_LINT_CACHE) $(GOLANGCI_LINT) fmt

lint: tools.golangci-lint ## run golangci-lint (including depguard import rules), proto-lint, and proto-check
	@echo "===========> Running golangci-lint"
	@GOLANGCI_LINT_CACHE=$(GOLANGCI_LINT_CACHE) $(GOLANGCI_LINT) run ./...

test: ## run the fast test gate: go test ./... (GO_TEST_FLAGS)
	@echo "===========> Running fast tests"
	@$(GO) test $(GO_TEST_FLAGS) ./...

test-%: FORCE ## run one subsystem's tests: internal/core/<module>, internal/<sub>, plugins/<sub>
	@test -n "$(call go_subsystem_pkgs,$*)" || { echo "no packages for subsystem '$*'" >&2; exit 1; }
	@echo "===========> Running tests of $*: $(call go_subsystem_pkgs,$*)"
	@$(GO) test $(GO_TEST_FLAGS) $(call go_subsystem_pkgs,$*)

tools.golangci-lint:
	@installed="$$($(GOLANGCI_LINT) version --short 2>/dev/null)"; \
	if [ "$${installed#v}" != "$(GOLANGCI_LINT_VERSION)" ]; then \
		echo "===========> Installing golangci-lint v$(GOLANGCI_LINT_VERSION) into $(TOOLS_BIN)"; \
		GOBIN=$(TOOLS_BIN) $(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_LINT_VERSION); \
	fi

FORCE:
