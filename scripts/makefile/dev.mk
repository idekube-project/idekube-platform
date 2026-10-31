# Local Kubernetes development environment: a kind cluster running a dev-only PostgreSQL and the idekube-platform
# chart, driven by scripts/dev/cluster.sh. kind is pinned in tools/go.mod. Every kind, kubectl, and helm call uses the
# kubeconfig under DEV_KIND_DIR; the user's kubeconfig and contexts are never read or changed.

DEV_CLUSTER        ?= idekube-dev
DEV_NAMESPACE      ?= idekube-system
DEV_RELEASE        ?= idekube
DEV_READY_TIMEOUT  ?= 5m
DEV_POSTGRES_IMAGE ?= $(DB_TEST_IMAGE)
KIND_NODE_IMAGE    ?= kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
KUBECTL            ?= kubectl

DEV_KIND_DIR := $(OUTPUT_DIR)/dev/kind
KIND         := $(TOOLS_BIN)/kind
DEV_CLUSTER_SCRIPT = DEV_CLUSTER='$(DEV_CLUSTER)' DEV_NAMESPACE='$(DEV_NAMESPACE)' DEV_RELEASE='$(DEV_RELEASE)' \
                     DEV_KIND_DIR='$(DEV_KIND_DIR)' DEV_READY_TIMEOUT='$(DEV_READY_TIMEOUT)' \
                     KIND='$(KIND)' KUBECTL='$(KUBECTL)' HELM='$(HELM)' DOCKER='$(DOCKER)' \
                     KIND_NODE_IMAGE='$(KIND_NODE_IMAGE)' POSTGRES_IMAGE='$(DEV_POSTGRES_IMAGE)' \
                     PLATFORM_IMAGE_REPOSITORY='$(REGISTRY)/idekube-platform' PLATFORM_IMAGE_TAG='$(VERSION)' \
                     $(ROOT_DIR)/scripts/dev/cluster.sh

##@ Dev cluster

.PHONY: dev-up dev-down dev-status tools.kind

dev-up: IMAGES := idekube-platform
dev-up: image tools.kind tools.helm ## create or reuse the kind cluster DEV_CLUSTER, deploy PostgreSQL and the platform chart, and check /readyz (kubeconfig: _output/dev/kind/kubeconfig)
	@$(DEV_CLUSTER_SCRIPT) up

dev-down: tools.kind ## delete the kind cluster DEV_CLUSTER and _output/dev/kind
	@$(DEV_CLUSTER_SCRIPT) down

dev-status: tools.kind tools.helm ## show the nodes, workloads, and Helm releases of the kind cluster DEV_CLUSTER
	@$(DEV_CLUSTER_SCRIPT) status

tools.kind:
	@mkdir -p $(TOOLS_BIN)
	@cd $(ROOT_DIR) && $(GO) build -modfile=tools/go.mod -o $(KIND) sigs.k8s.io/kind
