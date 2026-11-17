SHELL := /bin/bash
.DEFAULT_GOAL := help

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
REGISTRY ?= ghcr.io/idekube-project
CHART    := deploy/helm/idekube-platform
COMPOSE  := docker compose -f deploy/dev/compose.yaml

# minikube
PROFILE   ?= idekube
NAMESPACE ?= idekube
MINIKUBE  := minikube -p $(PROFILE)

export VERSION REGISTRY

.PHONY: help
help: ## List targets
	@grep -hE '^[a-zA-Z0-9_.-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  \033[32m%-18s\033[0m %s\n", $$1, $$2}'

##@ Development

.PHONY: dev.up dev.down backend.run frontend.run docs.run
dev.up: ## Start PostgreSQL and Valkey for local development
	$(COMPOSE) up -d --wait

dev.down: ## Stop them and drop their data
	$(COMPOSE) down -v

backend.run: ## Run the API server on :8080 against the dev services
	cd backend && uv run idekube migrate && uv run idekube serve

frontend.run: ## Run the web UI on :5173, proxying /v1 to :8080
	cd frontend && pnpm install && pnpm dev

docs.run: ## Serve the documentation site with live reload
	cd docs && pnpm install && pnpm start

##@ Generated code

.PHONY: gen gen.proto gen.openapi gen.client gen.check
gen: gen.proto gen.openapi gen.client ## Regenerate everything derived from proto/ and the API

gen.proto: ## proto/ -> backend/idekube/gen
	cd backend && uv run python -m grpc_tools.protoc -I ../proto \
		--python_out=idekube/gen --pyi_out=idekube/gen $$(cd ../proto && find idekube -name '*.proto')

gen.openapi: ## API routes -> backend/openapi.json
	cd backend && uv run idekube openapi > openapi.json

gen.client: ## backend/openapi.json -> frontend/src/api/schema.d.ts
	cd frontend && pnpm install --frozen-lockfile && pnpm gen:api

gen.check: gen ## Fail when generated files are stale
	git diff --exit-code -- backend/idekube/gen backend/openapi.json frontend/src/api

##@ Quality

.PHONY: fmt lint test
fmt: ## Format all sources
	cd backend && uv run ruff format . && uv run ruff check --fix .
	cd frontend && pnpm format

lint: ## Lint all sources and the chart
	cd backend && uv run ruff format --check . && uv run ruff check .
	cd frontend && pnpm lint && pnpm typecheck
	helm lint $(CHART)

test: dev.up ## Run backend and frontend tests
	docker exec idekube-dev-postgres-1 psql -U idekube -tc "SELECT 1 FROM pg_database WHERE datname = 'idekube_test'" \
		| grep -q 1 || docker exec idekube-dev-postgres-1 createdb -U idekube idekube_test
	cd backend && uv run pytest
	cd frontend && pnpm test

##@ Build

.PHONY: images images.push chart docs
images: ## Build the images for this machine and load them into docker
	docker buildx bake --load

images.push: ## Build multi-arch images and push them to $(REGISTRY)
	PLATFORMS=linux/amd64,linux/arm64 docker buildx bake --push

chart: ## Package the Helm chart into dist/
	helm package $(CHART) --version $(VERSION:v%=%) --app-version $(VERSION) --destination dist

docs: ## Build the documentation site into docs/build
	cd docs && pnpm install --frozen-lockfile && pnpm build

##@ Local cluster

.PHONY: minikube.up minikube.down minikube.e2e
minikube.up: TAG := dev-$(shell date +%s)
minikube.up: ## Build, load and install everything into minikube
	$(MINIKUBE) status >/dev/null 2>&1 || $(MINIKUBE) start --addons=ingress
	VERSION=$(TAG) docker buildx bake --load
	# A fresh tag per build: the node keeps serving a tag it has already loaded.
	$(MINIKUBE) image load $(REGISTRY)/idekube-platform-apiserver:$(TAG) $(REGISTRY)/idekube-platform-frontend:$(TAG)
	helm upgrade --install idekube $(CHART) --namespace $(NAMESPACE) --create-namespace \
		--kube-context $(PROFILE) --values $(CHART)/values-minikube.yaml \
		--set apiserver.image.tag=$(TAG) --set frontend.image.tag=$(TAG) \
		--set ingress.host=idekube.$$($(MINIKUBE) ip).nip.io \
		--set workspaces.domain=ws.$$($(MINIKUBE) ip).nip.io \
		--wait --timeout 5m
	@echo "open http://idekube.$$($(MINIKUBE) ip).nip.io  (admin / $$(kubectl --context $(PROFILE) -n $(NAMESPACE) get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d))"

minikube.down: ## Remove the release and the workspaces it created
	helm uninstall idekube --namespace $(NAMESPACE) --kube-context $(PROFILE)
	kubectl --context $(PROFILE) delete namespace $(NAMESPACE)

minikube.e2e: ## Exercise the minikube installation end to end
	CONTEXT=$(PROFILE) NAMESPACE=$(NAMESPACE) hack/e2e.sh
