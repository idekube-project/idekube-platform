# Platform configuration JSON Schema, generated from the Go model in internal/config by scripts/configschema.

CONFIG_SCHEMA       := $(ROOT_DIR)/deploy/config/idekube-platform.schema.json
CONFIG_SCHEMA_BUILD := $(OUTPUT_DIR)/config/idekube-platform.schema.json

CODEGEN_PATHS += internal/config deploy/config/idekube-platform.schema.json
codegen: config-schema
codegen-check: config-schema-check

##@ Config

.PHONY: config-schema config-schema-check config-schema-build

config-schema: config-schema-build ## regenerate deploy/config/idekube-platform.schema.json from the Go config model
	@echo "===========> Writing $(CONFIG_SCHEMA)"
	@cp $(CONFIG_SCHEMA_BUILD) $(CONFIG_SCHEMA)

config-schema-check: config-schema-build ## fail when deploy/config/idekube-platform.schema.json is stale
	@echo "===========> Checking $(CONFIG_SCHEMA)"
	@diff -u $(CONFIG_SCHEMA) $(CONFIG_SCHEMA_BUILD) || { echo "$(CONFIG_SCHEMA) is stale; run 'make config-schema'" >&2; exit 1; }

config-schema-build:
	@mkdir -p $(dir $(CONFIG_SCHEMA_BUILD))
	@$(GO) run $(ROOT_DIR)/scripts/configschema > $(CONFIG_SCHEMA_BUILD)
