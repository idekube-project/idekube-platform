# End-to-end tests against the kind cluster of dev.mk. The tests live in internal/e2e and reach the cluster through
# internal/testsupport/devcluster, which uses only the dev kubeconfig and refuses one whose current context is not the
# dev cluster's. Without IDEKUBE_E2E=1 (plain make test) they skip.

E2E_PKGS          ?= ./internal/e2e/...
E2E_TEST_FLAGS    ?= -count=1 -v
E2E_TIMEOUT       ?= 1m
E2E_ARTIFACTS_DIR ?= $(OUTPUT_DIR)/e2e

##@ End-to-end tests

.PHONY: test-e2e e2e

test-e2e: ## run the end-to-end tests against the running make dev-up cluster; failed tests leave pod logs in E2E_ARTIFACTS_DIR/tests (E2E_PKGS, E2E_TIMEOUT)
	@test -f '$(DEV_KIND_DIR)/kubeconfig' || { echo "no kubeconfig at $(DEV_KIND_DIR)/kubeconfig: run make dev-up first, or make e2e" >&2; exit 1; }
	@rm -rf '$(E2E_ARTIFACTS_DIR)/tests'
	@echo "===========> Running end-to-end tests against kind cluster $(DEV_CLUSTER): $(E2E_PKGS)"
	@cd $(ROOT_DIR) && IDEKUBE_E2E=1 IDEKUBE_E2E_KUBECONFIG='$(DEV_KIND_DIR)/kubeconfig' IDEKUBE_E2E_CONTEXT='kind-$(DEV_CLUSTER)' \
		IDEKUBE_E2E_NAMESPACE='$(DEV_NAMESPACE)' IDEKUBE_E2E_RELEASE='$(DEV_RELEASE)' IDEKUBE_E2E_KUBECTL='$(KUBECTL)' \
		IDEKUBE_E2E_ARTIFACTS_DIR='$(E2E_ARTIFACTS_DIR)/tests' IDEKUBE_E2E_TIMEOUT='$(E2E_TIMEOUT)' \
		$(GO) test $(GO_TEST_FLAGS) $(E2E_TEST_FLAGS) $(E2E_PKGS)

# The cluster is deleted whatever happened before; after a failure the namespace state and logs are kept in
# E2E_ARTIFACTS_DIR/cluster first.
e2e: ## dev-up, then test-e2e, then dev-down even when a step failed; exits with the status of the first failed step
	@status=0; \
	$(MAKE) --no-print-directory dev-up || status=$$?; \
	if [ $$status -eq 0 ]; then $(MAKE) --no-print-directory test-e2e || status=$$?; fi; \
	if [ $$status -ne 0 ]; then \
		$(MAKE) --no-print-directory dev-logs DEV_LOGS_DIR='$(E2E_ARTIFACTS_DIR)/cluster' || echo "collecting the cluster logs failed" >&2; \
	fi; \
	$(MAKE) --no-print-directory dev-down || { [ $$status -ne 0 ] || status=$$?; }; \
	exit $$status
