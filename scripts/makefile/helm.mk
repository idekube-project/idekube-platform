# Helm charts under deploy/helm/, checked with the pinned Helm. Each chart is linted and rendered with its default
# values, with every values file in its ci/ directory, and with deploy/dev/<chart>-values.yaml when that exists.
# Not part of lint: lint needs only the Go toolchain, while Helm is a release binary downloaded from get.helm.sh.

HELM            := $(TOOLS_BIN)/helm
HELM_CHARTS     := $(notdir $(wildcard $(ROOT_DIR)/deploy/helm/*))
HELM_DEV_VALUES := $(ROOT_DIR)/deploy/dev

##@ Helm

.PHONY: helm-lint tools.helm

setup: tools.helm

helm-lint: tools.helm ## lint and render every chart under deploy/helm/ with its default, ci/, and deploy/dev/ values
	@set -e; for chart in $(HELM_CHARTS); do \
		dir=$(ROOT_DIR)/deploy/helm/$$chart; \
		for values in "" $$dir/ci/*-values.yaml $(HELM_DEV_VALUES)/$$chart-values.yaml; do \
			if [ -n "$$values" ] && [ ! -f "$$values" ]; then continue; fi; \
			label=$${values#$(ROOT_DIR)/}; \
			echo "===========> Linting and rendering $$chart with $${label:-its default values}"; \
			$(HELM) lint --quiet --strict $$dir $${values:+--values $$values}; \
			$(HELM) template $$chart $$dir --namespace idekube-helm-lint $${values:+--values $$values} >/dev/null; \
		done; \
	done

tools.helm:
	@installed="$$($(HELM) version --template '{{.Version}}' 2>/dev/null)"; \
	if [ "$${installed#v}" != "$(HELM_VERSION)" ]; then \
		echo "===========> Installing Helm v$(HELM_VERSION) into $(TOOLS_BIN)"; \
		$(ROOT_DIR)/scripts/install-helm.sh $(HELM_VERSION) $(TOOLS_BIN); \
	fi
