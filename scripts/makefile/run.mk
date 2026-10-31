# Local development run: idekube-platform all-in-one against the test PostgreSQL of db.mk, with the config and KEK key
# file that scripts/dev-config.sh writes under _output/dev/.

DEV_DIR            := $(OUTPUT_DIR)/dev
RUN_LISTEN         ?= 127.0.0.1:8080
RUN_METRICS_LISTEN ?= 127.0.0.1:9090

##@ Run

.PHONY: run

# db-up runs only when DB_TEST_DSN keeps its default, i.e. points at the container.
run: PKG := idekube-platform
run: build-pkg $(if $(filter file,$(origin DB_TEST_DSN)),db-up) ## run all-in-one against the test PostgreSQL with a dev config and KEK under _output/dev/ (RUN_LISTEN, RUN_METRICS_LISTEN, DB_TEST_DSN)
	@$(ROOT_DIR)/scripts/dev-config.sh $(DEV_DIR)
	@echo "===========> Running idekube-platform all-in-one: API on $(RUN_LISTEN), /metrics /healthz /readyz on $(RUN_METRICS_LISTEN)"
	@IDEKUBE_DB_DSN='$(DB_TEST_DSN)' exec $(GO_BIN_DIR)/idekube-platform all-in-one --config $(DEV_DIR)/idekube-platform.yaml \
		--set server.listen=$(RUN_LISTEN) --set observability.metrics.listen=$(RUN_METRICS_LISTEN)
