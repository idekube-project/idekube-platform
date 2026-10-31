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

# Messages persisted besides the outbox payloads declared in events.proto files; protocheck keeps (idekube.secret)
# fields out of both.
PROTO_PERSISTED_MESSAGES := idekube.audit.v1.AuditEvent

# The proto criterion over the proto blocks of the design baseline. Protocol frames are the types reachable from the
# Agent, Supervisor, and Gateway wire protocols and from the runtime provider calls that Agent commands carry: they
# cross a version boundary, so the baseline of known gaps never excuses them.
PRD_PROTO_DOCS           := docs/prd/04-subsystems/*/interfaces.md
PRD_PROTO_BASELINE       := scripts/prdprotocheck/baseline.txt
PRD_PROTO_FRAME_PACKAGES := idekube.runtime.agent.v1,idekube.runtime.supervisor.v1,idekube.gateway.v1,idekube.plugin.runtime.v1
PRD_PROTO_MODULE_FLAGS    = $(foreach v,$(filter GO_SUBSYSTEM_MODULE.%,$(.VARIABLES)),-module $(v:GO_SUBSYSTEM_MODULE.%=%)=$($(v)))
PRD_PROTO_CHECK_FLAGS    ?=

##@ Proto

.PHONY: proto-codegen proto-codegen-check proto-lint proto-fmt proto-image proto-check prd-proto-check

codegen: proto-codegen
codegen-check: proto-codegen-check
lint: proto-lint proto-check prd-proto-check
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

proto-image:
	@echo "===========> Building the proto image"
	@mkdir -p $(PROTO_OUTPUT_DIR)
	@cd $(ROOT_DIR) && $(BUF) build -o $(PROTO_IMAGE)

proto-check: proto-image ## check one authorization per RPC, no secret field in persisted messages, initialism casing, and scope-split RPC names (part of lint)
	@echo "===========> Checking proto rules"
	@cd $(ROOT_DIR) && $(GO) run ./scripts/protocheck -persisted-messages $(PROTO_PERSISTED_MESSAGES) $(PROTO_IMAGE)

prd-proto-check: proto-image ## check the docs/prd interfaces.md proto blocks: frames defined, other gaps only as baselined (part of lint; PRD_PROTO_CHECK_FLAGS=-v lists all)
	@echo "===========> Checking the proto blocks of the design baseline"
	@cd $(ROOT_DIR) && $(GO) run ./scripts/prdprotocheck -image $(PROTO_IMAGE) -baseline $(PRD_PROTO_BASELINE) \
		-frame-packages $(PRD_PROTO_FRAME_PACKAGES) $(PRD_PROTO_MODULE_FLAGS) $(PRD_PROTO_CHECK_FLAGS) $(PRD_PROTO_DOCS)
