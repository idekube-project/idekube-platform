# Disposable PostgreSQL for DB-backed tests, and the tenant SQL static check. The container listens on 127.0.0.1 only
# and trusts local connections; it holds no data worth keeping. Pass DB_TEST_DSN to use an existing server instead.

DB_TEST_IMAGE         ?= postgres:14
DB_TEST_CONTAINER     ?= idekube-platform-test-db
DB_TEST_PORT          ?= 55432
DB_TEST_READY_TIMEOUT ?= 60
DB_TEST_DSN           ?= postgres://postgres@127.0.0.1:$(DB_TEST_PORT)/postgres?sslmode=disable
DB_TEST_PKGS          ?= ./...

DB_MIGRATIONS_DIR := $(ROOT_DIR)/internal/core/db/migrations

##@ Database

.PHONY: db-up db-down test-db tenant-sql-check

db-up: ## start the test PostgreSQL container (DB_TEST_IMAGE, DB_TEST_CONTAINER, DB_TEST_PORT)
	@echo "===========> Starting $(DB_TEST_IMAGE) as $(DB_TEST_CONTAINER) on 127.0.0.1:$(DB_TEST_PORT)"
	@$(ROOT_DIR)/scripts/test-db.sh up '$(DB_TEST_CONTAINER)' '$(DB_TEST_IMAGE)' '$(DB_TEST_PORT)' '$(DB_TEST_READY_TIMEOUT)'

db-down: ## remove the test PostgreSQL container and its data
	@echo "===========> Removing $(DB_TEST_CONTAINER)"
	@$(ROOT_DIR)/scripts/test-db.sh down '$(DB_TEST_CONTAINER)'

# db-up runs only when DB_TEST_DSN keeps its default, i.e. points at the container.
test-db: $(if $(filter file,$(origin DB_TEST_DSN)),db-up) ## run Go tests with DB-backed tests enabled (DB_TEST_PKGS, DB_TEST_DSN)
	@echo "===========> Running tests against PostgreSQL: $(DB_TEST_PKGS)"
	@cd $(ROOT_DIR) && IDEKUBE_TEST_DB_DSN='$(DB_TEST_DSN)' $(GO) test $(GO_TEST_FLAGS) $(DB_TEST_PKGS)

tenant-sql-check: ## reject tenant-table SQL that bypasses db.Repository scoping (part of lint)
	@echo "===========> Checking tenant-table SQL"
	@cd $(ROOT_DIR) && $(GO) run ./scripts/tenantsqlcheck -migrations $(DB_MIGRATIONS_DIR) $(ROOT_DIR)

lint: tenant-sql-check
