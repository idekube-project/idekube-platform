# Protobuf: buf lint and format, code generation (Go, OpenAPI, TypeScript client), and descriptor checks.
# Tools are pinned in tools/go.mod. buf runs from ROOT_DIR because the generation templates use relative paths.

BUF := $(GO) tool -modfile=$(ROOT_DIR)/tools/go.mod buf

PROTO_OUTPUT_DIR := $(OUTPUT_DIR)/proto
PROTO_IMAGE      := $(PROTO_OUTPUT_DIR)/image.binpb
PROTO_CHECK_DIR  := $(PROTO_OUTPUT_DIR)/codegen-check

# One template per output set: all Go code, the public API's OpenAPI and TypeScript client, the test-only example
# service, and the test-only fake extension point. scripts/protoc-gen-idekube-plugin is the in-repo plugin generator.
PROTO_GEN_TEMPLATES := buf.gen.yaml buf.gen.public.yaml internal/apitest/buf.gen.yaml internal/core/plugin/plugintest/buf.gen.yaml
PROTO_GEN_OUTPUTS   := internal/gen internal/apitest/gen internal/core/plugin/plugintest/gen docs/api web/src/gen
PROTO_GEN_SOURCES   := proto internal/apitest/proto internal/core/plugin/plugintest/proto scripts/protoc-gen-idekube-plugin buf.yaml buf.lock $(PROTO_GEN_TEMPLATES)

CODEGEN_PATHS += $(PROTO_GEN_SOURCES) $(PROTO_GEN_OUTPUTS)

##@ Proto

.PHONY: proto-codegen proto-codegen-check proto-lint proto-fmt proto-check

codegen: proto-codegen
codegen-check: proto-codegen-check
lint: proto-lint proto-check
fmt: proto-fmt

proto-codegen: web-deps ## generate internal/gen, docs/api/openapi.yaml, and web/src/gen from protos
	@echo "===========> Generating code from protos"
	@cd $(ROOT_DIR) && for template in $(PROTO_GEN_TEMPLATES); do $(BUF) generate --template $$template || exit 1; done

proto-codegen-check: web-deps ## regenerate protos into _output/ and diff against the committed generated code
	@echo "===========> Checking generated proto code"
	@rm -rf $(PROTO_CHECK_DIR)
	@cd $(ROOT_DIR) && for template in $(PROTO_GEN_TEMPLATES); do $(BUF) generate --template $$template -o $(PROTO_CHECK_DIR) || exit 1; done
	@cd $(ROOT_DIR) && scripts/diff-generated.sh $(PROTO_CHECK_DIR) $(PROTO_GEN_OUTPUTS)

proto-lint: ## lint protos with buf
	@echo "===========> Linting protos"
	@cd $(ROOT_DIR) && $(BUF) lint

proto-fmt: ## format protos with buf
	@echo "===========> Formatting protos"
	@cd $(ROOT_DIR) && $(BUF) format -w

proto-check: ## check that every non-plugin RPC declares exactly one authorization (permission xor service principal)
	@echo "===========> Checking proto authorization declarations"
	@mkdir -p $(PROTO_OUTPUT_DIR)
	@cd $(ROOT_DIR) && $(BUF) build -o $(PROTO_IMAGE)
	@cd $(ROOT_DIR) && $(GO) run ./scripts/protocheck $(PROTO_IMAGE)
