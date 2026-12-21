SHELL := /bin/bash
.DEFAULT_GOAL := help

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
REGISTRY ?= ghcr.io/idekube-project
CHART    := deploy/helm/idekube-platform
# Embedded in the platform's chart, and published on its own for other clusters.
WORKER_CHART := $(CHART)/charts/idekube-worker
COMPOSE  := docker compose -f deploy/dev/compose.yaml
# Developer tools pinned in backend/tools.mod
TOOL     := go tool -modfile=tools.mod

# minikube; the DEV_* variables may come from the untracked .env.local (see
# .env.local.example), otherwise the installation is served on nip.io names.
-include .env.local
PROFILE    ?= idekube
NAMESPACE  ?= idekube
MINIKUBE   := minikube -p $(PROFILE)
DEV_SUBNET ?= 192.168.58.0/24

export VERSION REGISTRY

.PHONY: help
help: ## List targets
	@grep -hE '^[a-zA-Z0-9_.-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  \033[32m%-18s\033[0m %s\n", $$1, $$2}'

##@ Development

# The token of the local worker when the API server runs on this machine.
DEV_WORKER_TOKEN ?= idkw_local-development-token

.PHONY: dev.up dev.down backend.run agent.run frontend.run docs.run
dev.up: ## Start PostgreSQL and Valkey for local development
	$(COMPOSE) up -d --wait

dev.down: ## Stop them and drop their data
	$(COMPOSE) down -v

backend.run: ## Run the API server on :8080 against the dev services
	cd backend && export IDEKUBE_BOOTSTRAP_WORKER_TOKEN=$(DEV_WORKER_TOKEN) && \
		go run ./cmd/idekube migrate && go run ./cmd/idekube serve

agent.run: ## Run the local worker's agent against the kubeconfig's cluster
	cd backend && IDEKUBE_CONTROL_PLANE_URL=http://127.0.0.1:8080 IDEKUBE_WORKER_TOKEN=$(DEV_WORKER_TOKEN) \
		IDEKUBE_SCHEME=http go run ./cmd/idekube-agent

frontend.run: ## Run the web UI on :5173, proxying /v1 to :8080
	cd frontend && pnpm install && pnpm dev

docs.run: ## Serve the documentation site with live reload (LOCALE=<lang> for a translation)
	cd docs && pnpm install && pnpm start $(if $(LOCALE),--locale $(LOCALE))

##@ Generated code

.PHONY: gen gen.proto gen.sql gen.openapi gen.client gen.check
gen: gen.proto gen.sql gen.openapi gen.client ## Regenerate everything derived from proto/, SQL and the API

gen.proto: ## proto/ -> backend/gen
	cd backend && $(TOOL) buf generate ../proto --template buf.gen.yaml

gen.sql: ## backend/{modules,plugins}/*/queries.sql -> their store
	cd backend && $(TOOL) sqlc generate

gen.openapi: ## API routes -> backend/openapi.json, the sidecar's -> backend/sidecar.openapi.json
	cd backend && go run ./cmd/idekube openapi > openapi.json
	cd backend && go run ./cmd/idekube-sidecar openapi > sidecar.openapi.json

gen.client: ## backend/*openapi.json -> frontend/src/api/*.d.ts; the error codes -> frontend/src/api/errorCodes.ts
	cd frontend && pnpm install --frozen-lockfile && pnpm gen:api
	cd backend && go test ./archtest -run TestEveryErrorCodeIsListed -count=1 -update >/dev/null

# Untracked files count: a store package generated for a new module is stale too.
GENERATED = backend/gen backend/modules/*/store backend/plugins/*/store backend/openapi.json backend/sidecar.openapi.json frontend/src/api
gen.check: gen ## Fail when generated files are stale
	@changed=$$(git status --porcelain -- $(GENERATED)); test -z "$$changed" || { echo "$$changed"; echo "make gen changed the files above: commit them"; exit 1; }

##@ Quality

.PHONY: fmt lint lint.chart lint.compose chart.check test test.unit ci hooks
fmt: ## Format all sources
	cd backend && $(TOOL) golangci-lint fmt ./...
	cd frontend && pnpm format
	cd e2e && pnpm format

lint: lint.chart lint.compose ## Lint all sources, the charts and the Compose file
	cd backend && $(TOOL) golangci-lint run ./...
	cd backend && $(TOOL) buf lint ../proto
	cd backend && go mod tidy -diff
	cd frontend && pnpm lint && pnpm typecheck && pnpm format:check
	cd e2e && pnpm install --frozen-lockfile && pnpm typecheck && pnpm format:check

lint.chart: chart.check ## Lint the charts and render them with their defaults and with every option on
	helm lint $(CHART)
	helm lint $(WORKER_CHART) --set controlPlane.url=https://idekube.example.org --set token=idkw_lint
	helm template idekube $(CHART) > /dev/null
	helm template idekube $(CHART) --set prometheus.enabled=true --set filebeat.enabled=true \
		--set worker.workspaces.domain=ws.idekube.example.org --set worker.workspaces.tlsSecret=tls \
		--set apiserver.autoscaling.enabled=true --set frontend.autoscaling.enabled=true \
		--set externalDatabase.readUrl=postgresql://idekube:pass@replica:5432/idekube > /dev/null
	helm template idekube $(CHART) --set global.existingSecret=idekube-ext \
		--set externalDatabase.url=postgresql://idekube:pass@db:5432/idekube \
		--set postgresql.enabled=false --set valkey.enabled=false \
		--set externalValkey.url=valkey://valkey:6379/0 > /dev/null
	helm template w $(WORKER_CHART) --set controlPlane.url=https://idekube.example.org --set token=idkw_lint > /dev/null
	helm template w $(WORKER_CHART) --set controlPlane.url=https://idekube.example.org --set token=idkw_lint \
		--set prometheus.enabled=true --set filebeat.enabled=true \
		--set gateway.ingress.enabled=true --set workspaces.domain=ws.idekube.example.org > /dev/null
	helm template w $(WORKER_CHART) --set controlPlane.url=https://idekube.example.org --set token=idkw_lint \
		--set controlPlane.existingCASecret=cp-ca --set gateway.ingress.enabled=true \
		--set gateway.ingress.className=nginx --set networkPolicy.ingressNamespace=ingress-nginx \
		--set workspaces.domain=ws.idekube.example.org > /dev/null
	helm template w $(WORKER_CHART) --set controlPlane.url=https://idekube.example.org --set token=idkw_lint \
		--set gateway.service.type=LoadBalancer --set workspaces.domain=ws.idekube.example.org \
		--set workspaces.tlsSecret=ws-tls --set 'networkPolicy.gatewayFrom[0].ipBlock.cidr=0.0.0.0/0' > /dev/null

chart.check: ## Package charts into a temp dir and assert zero :dev tags or dev values
	@set -euo pipefail; \
	out=$$(mktemp -d); trap 'rm -rf "$$out"' EXIT; \
	$(MAKE) --no-print-directory chart VERSION=v0.0.1-check CHART_OUT="$$out" >/dev/null; \
	if tar -tzf "$$out/idekube-platform-0.0.1-check.tgz" | grep -q 'values-minikube\.yaml'; then \
		echo "packaged platform chart must not include values-minikube.yaml" >&2; exit 1; \
	fi; \
	rendered=$$(helm template idekube "$$out/idekube-platform-0.0.1-check.tgz"); \
	if printf '%s\n' "$$rendered" | grep -E 'image:.*:dev([^[:alnum:]_.-]|$$)'; then \
		echo "packaged platform chart references a :dev image tag" >&2; exit 1; \
	fi; \
	if printf '%s\n' "$$rendered" | grep -E 'app\.kubernetes\.io/version:[[:space:]]*"?dev"?$$|helm\.sh/chart:.*-0\.0\.0$$'; then \
		echo "packaged platform chart contains unstamped dev/0.0.0 metadata" >&2; exit 1; \
	fi; \
	worker_rendered=$$(helm template w "$$out/idekube-worker-0.0.1-check.tgz" \
		--set controlPlane.url=https://idekube.example.org --set token=idkw_lint); \
	if printf '%s\n' "$$worker_rendered" | grep -E 'image:.*:dev([^[:alnum:]_.-]|$$)'; then \
		echo "packaged worker chart references a :dev image tag" >&2; exit 1; \
	fi

# The values only satisfy the variables .env must set.
lint.compose: ## Check the Docker Compose deployment of the control plane
	IDEKUBE_DOMAIN=idekube.example.org IDEKUBE_VERSION=v0.0.1-check IDEKUBE_SECRET_KEY=lint \
		POSTGRES_PASSWORD=lint VALKEY_PASSWORD=lint \
		docker compose -f deploy/compose/compose.yaml --env-file deploy/compose/.env.example config -q

# GROUP narrows test/test.unit/e2e to one or more subsystems (scripts/test/groups.json,
# e.g. GROUP=auth or GROUP=auth,teams); TIER=extended includes extended tests (default: standard);
# NOCACHE=1 passes -count=1 to go test.
GROUP   ?= all
TIER    ?= standard
NOCACHE ?= 0

test: dev.up ## Run backend and frontend tests (GROUP=<name>, TIER=standard|extended, NOCACHE=1)
	docker exec idekube-dev-postgres-1 psql -U idekube -tc "SELECT 1 FROM pg_database WHERE datname = 'idekube_test'" \
		| grep -q 1 || docker exec idekube-dev-postgres-1 createdb -U idekube idekube_test
	GROUP=$(GROUP) TIER=$(TIER) NOCACHE=$(NOCACHE) scripts/test/run.sh

test.unit: ## Run backend and frontend unit tests without PostgreSQL or Valkey (GROUP=<name>)
	GROUP=$(GROUP) TIER=standard NOCACHE=$(NOCACHE) scripts/test/run.sh --unit-only

ci: TIER = extended
ci: NOCACHE = 1
ci: gen.check lint test docs ## Run what main CI runs (gen.check, lint, full uncached tests, docs)

hooks: ## Check commit messages as CI does, before each commit
	git config core.hooksPath scripts/git

##@ Build

CHART_OUT ?= dist

.PHONY: cli images images.push chart docs
cli: ## Build the idkctl client CLI into bin/idkctl
	cd backend && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/idekube-project/idekube-platform/backend/core/config.Version=$(VERSION)" -o ../bin/idkctl ./cmd/idkctl

images: ## Build the images for this machine and load them into docker
	docker buildx bake --load

images.push: ## Build multi-arch images and push them to $(REGISTRY)
	PLATFORMS=linux/amd64,linux/arm64 docker buildx bake --push

chart: ## Package the Helm charts into $(CHART_OUT)/
	@set -euo pipefail; \
	app_ver="$(VERSION)"; \
	chart_ver="$${app_ver#v}"; \
	stage=$$(mktemp -d); trap 'rm -rf "$$stage"' EXIT; \
	cp -R "$(CHART)" "$$stage/idekube-platform"; \
	for f in "$$stage/idekube-platform/Chart.yaml" "$$stage/idekube-platform/charts/idekube-worker/Chart.yaml"; do \
		sed -E \
			-e "s|^version: .*|version: $$chart_ver|" \
			-e "s|^appVersion: .*|appVersion: $$app_ver|" \
			-e "s|^([[:space:]]*version:) 0\.0\.0$$|\1 $$chart_ver|" \
			"$$f" > "$$f.tmp" && mv "$$f.tmp" "$$f"; \
	done; \
	mkdir -p "$(CHART_OUT)"; \
	helm package "$$stage/idekube-platform" --version "$$chart_ver" --app-version "$$app_ver" --destination "$(CHART_OUT)"; \
	helm package "$$stage/idekube-platform/charts/idekube-worker" --version "$$chart_ver" --app-version "$$app_ver" --destination "$(CHART_OUT)"

docs: ## Build the documentation site into docs/build
	cd docs && pnpm install --frozen-lockfile && pnpm build

##@ Local cluster

.PHONY: minikube.network minikube.up minikube.accounts minikube.services minikube.canvas minikube.zitadel minikube.worker minikube.certs minikube.down minikube.delete e2e docs.shots
# Docker's default gateway mode drops routed traffic to unpublished container
# ports; nat-unprotected lets other machines reach the node through a route to
# DEV_SUBNET (a NetBird network route, for example), which controls access.
minikube.network: ## Create the node's Docker network, reachable through a route
	@mode=$$(docker network inspect $(PROFILE) -f '{{index .Options "com.docker.network.bridge.gateway_mode_ipv4"}}' 2>/dev/null) || { \
		docker network create --subnet $(DEV_SUBNET) -o com.docker.network.bridge.gateway_mode_ipv4=nat-unprotected $(PROFILE) >/dev/null; \
		mode=nat-unprotected; }; \
	[ "$$mode" = nat-unprotected ] || { echo "the network $(PROFILE) drops routed traffic; run make minikube.delete first" >&2; exit 1; }

# A fresh tag per build, naming the commit it was built from (-dirty: with
# uncommitted changes), which GET /v1/meta answers as the version.
minikube.up: TAG := dev-$(shell date +%s)-$(shell git describe --always --dirty --exclude '*')
minikube.up: minikube.network ## Build, load and install everything into minikube
	@$(if $(DEV_HOST),,echo 'Serving on nip.io names; copy .env.local.example to .env.local to use your own domain.')
	$(MINIKUBE) status >/dev/null 2>&1 || $(MINIKUBE) start --addons=ingress --cni=calico --network=$(PROFILE)
	@kubectl --context $(PROFILE) -n kube-system get daemonset calico-node >/dev/null 2>&1 || \
		echo "warning: the cluster runs no Calico, so network policies are not enforced; recreate it with make minikube.delete" >&2
	VERSION=$(TAG) docker buildx bake --load
	# A fresh tag per build: the node keeps serving a tag it has already loaded.
	$(MINIKUBE) image load $(REGISTRY)/idekube-platform-apiserver:$(TAG) $(REGISTRY)/idekube-platform-agent:$(TAG) \
		$(REGISTRY)/idekube-platform-sidecar:$(TAG) $(REGISTRY)/idekube-platform-frontend:$(TAG)
	ip=$$($(MINIKUBE) ip) && helm upgrade --install idekube $(CHART) --namespace $(NAMESPACE) --create-namespace \
		--kube-context $(PROFILE) --values $(CHART)/values-minikube.yaml \
		--set ingress.className=nginx --set worker.gateway.ingress.className=nginx \
		--set networkPolicy.ingressNamespace=ingress-nginx \
		--set apiserver.image.tag=$(TAG) --set frontend.image.tag=$(TAG) --set worker.agent.image.tag=$(TAG) \
		--set sidecar.image.tag=$(TAG) \
		--set ingress.host=$(or $(DEV_HOST),idekube.$$ip.nip.io) \
		--set worker.workspaces.domain=$(or $(DEV_WS_DOMAIN),ws.$$ip.nip.io) \
		$(if $(DEV_TLS_SECRET),--set ingress.tls.enabled=true --set ingress.tls.secretName=$(DEV_TLS_SECRET) --set worker.workspaces.tlsSecret=$(DEV_TLS_SECRET),--set worker.workspaces.scheme=http) \
		--wait --timeout 5m
	# A second worker, where there is one, runs the same release.
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) REGISTRY=$(REGISTRY) TAG=$(TAG) scripts/cluster/worker.sh sync
	# Rolled out: earlier builds are no longer referenced, in the node or locally.
	$(MINIKUBE) image ls | grep -E '^$(REGISTRY)/idekube-platform-[a-z]+:dev-' | grep -v ':$(TAG)$$' | xargs -r $(MINIKUBE) image rm
	docker images --format '{{.Repository}}:{{.Tag}}' | grep -E '^$(REGISTRY)/idekube-platform-[a-z]+:dev-' | grep -v ':$(TAG)$$' | xargs -r docker rmi >/dev/null
	$(if $(and $(DEV_WS_DOMAIN),$(DEV_TLS_SECRET)),@if kubectl --context $(PROFILE) -n $(NAMESPACE) get secret $(DEV_TLS_SECRET) >/dev/null 2>&1; then \
		$(MAKE) PROFILE=$(PROFILE) NAMESPACE=$(NAMESPACE) minikube.zitadel; \
	else \
		echo "skipping Zitadel OIDC setup: secret $(DEV_TLS_SECRET) not found in $(NAMESPACE) (run make minikube.certs, then make minikube.zitadel)" >&2; \
	fi)
	@echo "open $$(kubectl --context $(PROFILE) -n $(NAMESPACE) get configmap idekube-settings -o jsonpath='{.data.settings\.yaml}' | sed -n 's/^ *external_url: //p')  (admin / $$(kubectl --context $(PROFILE) -n $(NAMESPACE) get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d))"

minikube.accounts: ## Make the minikube installation hold the test accounts of e2e/accounts.yaml (every e2e run does too)
	cd e2e && pnpm install --frozen-lockfile && KUBE_CONTEXT=$(PROFILE) KUBE_NAMESPACE=$(NAMESPACE) node lib/accounts.ts

minikube.services: ## Run what plugins talk to in development, in the idekube-dev namespace: a mail server, two Git forges and an object store
	kubectl --context $(PROFILE) apply -f scripts/cluster/dev-services/

CANVAS_SEED ?= $(if $(CANVAS_NAMESPACE),$(CURDIR)/tmp/$(CANVAS_NAMESPACE).json,$(CURDIR)/e2e/canvas.json)
export CANVAS_SEED

minikube.canvas: ## Run a Canvas LMS at canvas.DEV_WS_DOMAIN for the Canvas plugin, holding the Canvas accounts of e2e/accounts.yaml (needs DEV_WS_DOMAIN and DEV_TLS_SECRET)
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) WS_DOMAIN=$(DEV_WS_DOMAIN) SECRET=$(DEV_TLS_SECRET) scripts/cluster/canvas.sh up
	# The people and courses of e2e/accounts.yaml, and the key the plugin reads files with.
	@mkdir -p "$$(dirname "$(CANVAS_SEED)")"
	umask 077 && CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) scripts/cluster/canvas.sh seed \
		"$$(kubectl --context $(PROFILE) -n $(NAMESPACE) get configmap idekube-settings -o jsonpath='{.data.settings\.yaml}' | sed -n 's/^ *external_url: //p')" > "$(CANVAS_SEED)"

minikube.zitadel: ## Run a Zitadel OIDC provider at zitadel.DEV_WS_DOMAIN and register it in auth settings (needs DEV_WS_DOMAIN and DEV_TLS_SECRET)
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) WS_DOMAIN=$(DEV_WS_DOMAIN) SECRET=$(DEV_TLS_SECRET) scripts/cluster/zitadel.sh up
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) scripts/cluster/zitadel.sh seed \
		"$$(kubectl --context $(PROFILE) -n $(NAMESPACE) get configmap idekube-settings -o jsonpath='{.data.settings\.yaml}' | sed -n 's/^ *external_url: //p')" > e2e/zitadel.json.tmp \
		&& mv e2e/zitadel.json.tmp e2e/zitadel.json \
		|| { rm -f e2e/zitadel.json.tmp; exit 1; }

minikube.worker: ## Run a second worker, in the minikube profile PROFILE-plain, for @multi-worker specs
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) REGISTRY=$(REGISTRY) scripts/cluster/worker.sh up

minikube.certs: ## Issue DEV_TLS_SECRET for DEV_HOST and DEV_WS_DOMAIN in DEV_ZONE (needs CLOUDFLARE_API_TOKEN)
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) ZONE=$(DEV_ZONE) HOST=$(DEV_HOST) WS_DOMAIN=$(DEV_WS_DOMAIN) SECRET=$(DEV_TLS_SECRET) \
		scripts/cluster/cloudflare-certs.sh up

minikube.down: ## Remove the release and the workspaces it created
	helm uninstall idekube --namespace $(NAMESPACE) --kube-context $(PROFILE)
	kubectl --context $(PROFILE) delete namespace $(NAMESPACE)

minikube.delete: ## Delete the minikube node, a second worker's and their network
	CONTEXT=$(PROFILE) scripts/cluster/worker.sh down
	$(MINIKUBE) delete
	! docker network inspect $(PROFILE) >/dev/null 2>&1 || docker network rm $(PROFILE)

# GROUP narrows to one or more subsystems; TIER=extended adds slower and
# extra-infrastructure specs (@services, @multi-worker, @canvas, @zitadel, @chaos, @internet);
# SPECS narrows further to specific files, e.g. SPECS=specs/gateway.spec.ts.
e2e: cli ## Run the browser end-to-end suite against minikube (GROUP=<name>, TIER=standard|extended)
	cd e2e && pnpm install --frozen-lockfile && KUBE_CONTEXT=$(PROFILE) KUBE_NAMESPACE=$(NAMESPACE) \
		GROUP=$(GROUP) TIER=$(TIER) pnpm exec playwright test $(SPECS)

# SHOTS narrows to the pictures whose path under docs/docs matches, e.g.
# SHOTS=using/, and LOCALE to those of one language, e.g. LOCALE=zh; UPDATE=all
# retakes them even where they still match.
docs.shots: ## Retake the documentation's screenshots from minikube (SHOTS=<path>, LOCALE=<lang>, UPDATE=all)
	cd e2e && pnpm install --frozen-lockfile && KUBE_CONTEXT=$(PROFILE) KUBE_NAMESPACE=$(NAMESPACE) \
		pnpm exec playwright test -c shots.config.ts $(if $(SHOTS),--grep '$(SHOTS)') $(if $(LOCALE),--project $(LOCALE)) \
		$(if $(UPDATE),--update-snapshots=$(UPDATE))
