# HELIOS developer entry points.
# Run `make help` for the list.
#
# Every value this file needs — image names, ports, credentials, limits — comes
# from .env. Nothing is duplicated here; if a target needs a new knob, it goes
# into .env.example first.

SHELL := /bin/bash

ENV_FILE     ?= .env
ENV_TEMPLATE := .env.example

# Read .env into make variables so recipes can use $(CLICKHOUSE_USER) and
# friends. Deliberately not `export`ed: the container-side values (a host of
# `clickhouse`, say) would then leak into `go test` and break every test that
# talks to the stack over the published host ports.
-include $(ENV_FILE)

COMPOSE      := docker compose --env-file $(ENV_FILE) -f docker-compose.yml
COMPOSE_DEMO := $(COMPOSE) -f docker-compose.demo.yml

# Roles started by the demo overlay, in the order they are useful in logs.
DEMO_SERVICES := collector loadgen edge-gateway checkout payment inventory auth notification

# The console: built by npm in web/console, then copied into the directory
# cmd/helios embeds. Two paths rather than one because the embed directory is
# generated and the source tree is not.
NPM          := npm --prefix web/console
CONSOLE_SRC  := web/console
CONSOLE_OUT  := cmd/helios/webdist

# The landing page: a separate bundle with its own dependencies, built for a
# static host rather than embedded. It shares the design tokens with the
# console and nothing else, on purpose — the marketing site must not be able
# to break the app's build.
LANDING_NPM  := npm --prefix web/landing
LANDING_SRC  := web/landing

VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
GO_PACKAGES := ./...

CH_EXEC := docker exec $(CLICKHOUSE_CONTAINER_NAME) clickhouse-client \
	--user $(CLICKHOUSE_USER) --password $(CLICKHOUSE_PASSWORD) --database $(CLICKHOUSE_DB)
PG_EXEC := docker exec $(POSTGRES_CONTAINER_NAME) psql -U $(POSTGRES_USER) -d $(POSTGRES_DB)

# Host-side coordinates for the binaries when they run outside Docker. Inside
# Compose the services reach each other by service name; from the host they are
# only reachable on the published ports, so those two views are kept apart.
LOCAL_ENV := \
	HELIOS_CLICKHOUSE_ADDR=$(HELIOS_LOCALHOST):$(CLICKHOUSE_NATIVE_HOST_PORT) \
	HELIOS_CLICKHOUSE_DATABASE=$(CLICKHOUSE_DB) \
	HELIOS_CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
	HELIOS_CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
	HELIOS_POSTGRES_HOST=$(HELIOS_LOCALHOST) \
	HELIOS_POSTGRES_PORT=$(POSTGRES_HOST_PORT) \
	HELIOS_POSTGRES_DATABASE=$(POSTGRES_DB) \
	HELIOS_POSTGRES_USER=$(POSTGRES_USER) \
	HELIOS_POSTGRES_PASSWORD=$(POSTGRES_PASSWORD) \
	HELIOS_POSTGRES_SSLMODE=$(POSTGRES_SSLMODE) \
	HELIOS_REDIS_ADDR=$(HELIOS_LOCALHOST):$(REDIS_HOST_PORT) \
	HELIOS_REDIS_PASSWORD=$(REDIS_PASSWORD) \
	HELIOS_API_ADDR=:$(HELIOS_API_HOST_PORT) \
	HELIOS_CONSOLE_ADDR=:$(HELIOS_CONSOLE_HOST_PORT) \
	HELIOS_API_CORS_ORIGINS='$(HELIOS_API_CORS_ORIGINS)' \
	HELIOS_OTLP_GRPC_ADDR=:$(HELIOS_OTLP_GRPC_HOST_PORT) \
	HELIOS_OTLP_HTTP_ADDR=:$(HELIOS_OTLP_HTTP_HOST_PORT) \
	HELIOS_LOG_LEVEL=$(HELIOS_LOG_LEVEL) \
	HELIOS_LOG_FORMAT=$(HELIOS_LOG_FORMAT)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

## ------------------------------------------------------------------ env ----

.PHONY: env
env: ## Create .env from .env.example if it does not exist yet
	@if [ -f $(ENV_FILE) ]; then \
		echo "$(ENV_FILE) already exists, leaving it alone"; \
	else \
		cp $(ENV_TEMPLATE) $(ENV_FILE) && echo "created $(ENV_FILE) from $(ENV_TEMPLATE)"; \
	fi

.PHONY: check-env
check-env: ## Fail if .env is missing any key that .env.example defines
	@test -f $(ENV_FILE) || { echo "$(ENV_FILE) is missing; run 'make env'"; exit 1; }
	@missing=$$(comm -23 \
		<(grep -oE '^[A-Za-z_][A-Za-z0-9_]*=' $(ENV_TEMPLATE) | sort -u) \
		<(grep -oE '^[A-Za-z_][A-Za-z0-9_]*=' $(ENV_FILE) | sort -u)); \
	if [ -n "$$missing" ]; then \
		echo "$(ENV_FILE) is missing keys defined in $(ENV_TEMPLATE):"; \
		echo "$$missing" | sed 's/=$$//; s/^/  /'; exit 1; \
	fi
	@echo "$(ENV_FILE) defines every key in $(ENV_TEMPLATE)"

.PHONY: config
config: check-env ## Print the fully interpolated compose configuration
	$(COMPOSE_DEMO) config

## ---------------------------------------------------------------- stack ----

.PHONY: image
image: check-env ## Build the HELIOS image every service runs
	$(COMPOSE) build

.PHONY: up
up: image ## Build and start the whole stack: storage, migrations, collector, API
	$(COMPOSE) up -d
	@echo "waiting for services (ClickHouse takes a few minutes on a cold, busy host)"
	@$(MAKE) --no-print-directory wait
	@echo "console on http://$(HELIOS_LOCALHOST):$(HELIOS_CONSOLE_HOST_PORT)"
	@echo "api     on http://$(HELIOS_LOCALHOST):$(HELIOS_API_HOST_PORT)"
	@echo "otlp    on http://$(HELIOS_LOCALHOST):$(HELIOS_OTLP_HTTP_HOST_PORT)"
	@echo "published on $(HELIOS_BIND_IP); from another machine use this host's address"

.PHONY: wait
wait: ## Block until every stack service answers
	@timeout 300 bash -c 'until $(CH_EXEC) --query "SELECT 1" >/dev/null 2>&1; \
		do sleep 3; done' && echo "clickhouse ready" || { echo "clickhouse did not become ready"; exit 1; }
	@docker exec $(POSTGRES_CONTAINER_NAME) pg_isready -p $(POSTGRES_PORT) -U $(POSTGRES_USER) -d $(POSTGRES_DB) >/dev/null && echo "postgres ready"
	@docker exec $(REDIS_CONTAINER_NAME) redis-cli -p $(REDIS_PORT) ping >/dev/null && echo "redis ready"

.PHONY: down
down: ## Stop the stack, keep data
	$(COMPOSE_DEMO) down

.PHONY: reset
reset: ## Stop everything and DELETE all telemetry and control-plane data
	$(COMPOSE_DEMO) down -v

.PHONY: logs
logs: ## Tail stack logs
	$(COMPOSE) logs -f --tail 100

.PHONY: ps
ps: ## Show stack status
	$(COMPOSE) ps

.PHONY: migrate
migrate: check-env ## Re-run the ClickHouse and PostgreSQL migrations
	$(COMPOSE) run --rm migrate

.PHONY: bootstrap
bootstrap: check-env ## Create the first owner from HELIOS_BOOTSTRAP_EMAIL and _PASSWORD
	$(COMPOSE) exec api helios bootstrap

.PHONY: reset-password
reset-password: check-env ## Reset HELIOS_BOOTSTRAP_EMAIL's password; the recovery from a lost owner login
	$(COMPOSE) exec api helios bootstrap --reset-password

## ------------------------------------------------------------- operations ---

.PHONY: backup
backup: check-env ## Dump PostgreSQL and ClickHouse to HELIOS_BACKUP_DIR
	@# The credentials are exported for this recipe only. They are container-side
	@# values and exporting them globally would break every test that talks to the
	@# stack over the published host ports.
	@COMPOSE="$(COMPOSE)" \
		POSTGRES_DB=$(POSTGRES_DB) POSTGRES_USER=$(POSTGRES_USER) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/backup.sh "$(HELIOS_BACKUP_DIR)"

.PHONY: restore
restore: check-env ## Restore a backup: make restore FROM=/var/backups/helios/<stamp> [FORCE=--force]
	@test -n "$(FROM)" || { echo "FROM=<backup directory> is required; see make backup"; exit 1; }
	@COMPOSE="$(COMPOSE)" \
		POSTGRES_DB=$(POSTGRES_DB) POSTGRES_USER=$(POSTGRES_USER) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/restore.sh "$(FROM)" "$(FORCE)"

.PHONY: ch-budget
ch-budget: check-env ## Sample ClickHouse CPU, merges and query cost over a window
	@COMPOSE="$(COMPOSE)" \
		CLICKHOUSE_CONTAINER_NAME=$(CLICKHOUSE_CONTAINER_NAME) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/ch-budget.sh "$(SECONDS_TO_SAMPLE)"

.PHONY: helm-lint
helm-lint: ## Lint and render the Kubernetes chart (needs helm on PATH)
	@command -v helm >/dev/null || { echo "helm is not installed; see https://helm.sh/docs/intro/install/"; exit 1; }
	helm lint deploy/helm/helios
	@# Rendering with the defaults is the other half: lint checks the chart,
	@# template checks that the manifests it produces are actually valid.
	helm template helios deploy/helm/helios >/dev/null
	@echo "chart ok"

## ------------------------------------------------------------------ demo ---

.PHONY: demo
demo: image ## Start the demo topology and load generator on top of the stack
	$(COMPOSE_DEMO) up -d
	@echo "demo topology started; the load generator drives it on the compose network"
	@echo "watch it arrive on http://$(HELIOS_LOCALHOST):$(HELIOS_CONSOLE_HOST_PORT)"

.PHONY: demo-down
demo-down: ## Stop the demo, keep the stack
	$(COMPOSE_DEMO) rm -sf loadgen edge-gateway checkout payment inventory auth notification demo-db-init

.PHONY: demo-logs
demo-logs: ## Tail demo logs
	$(COMPOSE_DEMO) logs -f --tail 100 $(DEMO_SERVICES)

.PHONY: demo-ps
demo-ps: ## Show demo status
	$(COMPOSE_DEMO) ps

.PHONY: demo-traffic
demo-traffic: ## Show what has arrived in ClickHouse over the last 5 minutes
	@$(CH_EXEC) --query "\
		SELECT service_name, span_name, count() AS calls, \
		       countIf(status_code = 'error') AS errors, \
		       round(quantile(0.99)(duration_ns) / 1e6, 1) AS p99_ms \
		FROM spans WHERE timestamp > now() - INTERVAL 5 MINUTE \
		GROUP BY service_name, span_name ORDER BY calls DESC FORMAT PrettyCompact"

.PHONY: demo-graph
demo-graph: ## Show the discovered service graph
	@$(CH_EXEC) --query "\
		SELECT client_service, server_service, connection_type, sum(calls) AS calls, sum(errors) AS errors \
		FROM service_edges_1m WHERE ts > now() - INTERVAL 15 MINUTE \
		GROUP BY 1, 2, 3 ORDER BY calls DESC FORMAT PrettyCompact"

.PHONY: api-smoke
api-smoke: ## Hit every read endpoint against the running API
	@set -e; base=http://$(HELIOS_LOCALHOST):$(HELIOS_API_HOST_PORT)/api/v1; \
	jar=$$(mktemp); trap 'rm -f "$$jar"' EXIT; \
	if [ -n "$(HELIOS_BOOTSTRAP_EMAIL)" ]; then \
		curl -s -c "$$jar" -o /dev/null -H 'Content-Type: application/json' \
			-d "{\"email\":\"$(HELIOS_BOOTSTRAP_EMAIL)\",\"password\":\"$(HELIOS_BOOTSTRAP_PASSWORD)\"}" \
			"$$base/auth/login" || true; \
	fi; \
	for path in health services topology "traces?limit=1" "metrics/red?service=checkout" \
		alerts alert-rules silences channels notifications slos \
		"logs?limit=1" "logs/patterns?limit=1" metrics/names \
		"incidents?status=unresolved" annotations \
		profiles/types "analysis/heatmap?service=checkout" \
		issues anomalies predictions; do \
		printf '%-34s %s\n' "$$path" "$$(curl -s -b "$$jar" -o /dev/null -w '%{http_code}' "$$base/$$path")"; \
	done
	@echo "401 on everything but health means the smoke test could not log in: check HELIOS_BOOTSTRAP_*"

.PHONY: signals-smoke
signals-smoke: ## Send one OTLP log and one metric, then read both back
	@jar=$$(mktemp); trap 'rm -f "$$jar"' EXIT; \
	if [ -n "$(HELIOS_BOOTSTRAP_EMAIL)" ]; then \
		curl -s -c "$$jar" -o /dev/null -H 'Content-Type: application/json' \
			-d "{\"email\":\"$(HELIOS_BOOTSTRAP_EMAIL)\",\"password\":\"$(HELIOS_BOOTSTRAP_PASSWORD)\"}" \
			"http://$(HELIOS_LOCALHOST):$(HELIOS_API_HOST_PORT)/api/v1/auth/login" || true; \
	fi; \
	SMOKE_JAR="$$jar" scripts/signals-smoke.sh \
		"http://$(HELIOS_LOCALHOST):$(HELIOS_OTLP_HTTP_HOST_PORT)" \
		"http://$(HELIOS_LOCALHOST):$(HELIOS_API_HOST_PORT)/api/v1"

.PHONY: console-smoke
console-smoke: ## Check the console port serves the app and the API beside it
	@printf '%-34s %s\n' "/" \
		"$$(curl -s -o /dev/null -w '%{http_code}' http://$(HELIOS_LOCALHOST):$(HELIOS_CONSOLE_HOST_PORT)/)"
	@printf '%-34s %s\n' "/api/v1/health" \
		"$$(curl -s -o /dev/null -w '%{http_code}' http://$(HELIOS_LOCALHOST):$(HELIOS_CONSOLE_HOST_PORT)/api/v1/health)"

## -------------------------------------------------------------- console ----

.PHONY: console-deps
console-deps: ## Install the console's node dependencies from its lock file
	$(NPM) ci --no-audit --no-fund

.PHONY: console
console: ## Build the console into the directory the helios binary embeds
	$(NPM) run build
	@find $(CONSOLE_OUT) -mindepth 1 ! -name .gitkeep -delete
	@cp -R $(CONSOLE_SRC)/dist/. $(CONSOLE_OUT)/
	@echo "console embedded into $(CONSOLE_OUT); rebuild the binary to pick it up"

.PHONY: console-dev
console-dev: ## Run the console dev server, proxying /api to a local `helios serve`
	$(NPM) run dev

.PHONY: console-test
console-test: ## Run the console unit tests
	$(NPM) test

.PHONY: console-check
console-check: ## Typecheck and test the console
	$(NPM) run typecheck
	$(NPM) test

## -------------------------------------------------------------- landing ----

.PHONY: landing-deps
landing-deps: ## Install the landing page's node dependencies from its lock file
	$(LANDING_NPM) ci --no-audit --no-fund

.PHONY: landing
landing: ## Build the landing page into web/landing/dist for a static host
	$(LANDING_NPM) run build
	@echo "landing built into $(LANDING_SRC)/dist; copy it to whatever serves the site"

.PHONY: landing-dev
landing-dev: ## Run the landing page dev server on :5174
	$(LANDING_NPM) run dev

.PHONY: landing-preview
landing-preview: ## Serve the built landing page as a static host would
	$(LANDING_NPM) run preview

.PHONY: landing-test
landing-test: ## Run the landing page unit tests
	$(LANDING_NPM) test

.PHONY: landing-check
landing-check: ## Typecheck and test the landing page
	$(LANDING_NPM) run typecheck
	$(LANDING_NPM) test

## ------------------------------------------------------------------ go -----

.PHONY: build
build: ## Build all binaries into bin/ (run `make console` first to embed the UI)
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/helios ./cmd/helios
	go build -ldflags "$(LDFLAGS)" -o bin/helios-collector ./cmd/helios-collector
	@ls -1 bin/

.PHONY: test
test: ## Run unit tests
	go test -race -count=1 $(GO_PACKAGES)

.PHONY: test-integration
test-integration: ## Run tests that need the stack (uses the published host ports)
	env $(LOCAL_ENV) go test -race -count=1 -tags=integration $(GO_PACKAGES)

.PHONY: cover
cover: ## Run tests with a coverage summary
	go test -count=1 -coverprofile=coverage.out $(GO_PACKAGES)
	go tool cover -func=coverage.out | tail -1

.PHONY: bench
bench: ## Run the benchmarks (a comparison against a baseline, not a claim)
	@echo "stop the demo stack first: a loaded host measures the scheduler"
	go test -run '^$$' -bench . -benchmem $(GO_PACKAGES)

.PHONY: vet
vet: ## Run go vet
	go vet $(GO_PACKAGES)

.PHONY: fmt
fmt: ## Format Go sources
	gofmt -w .

.PHONY: fmt-check
fmt-check: ## Fail if any Go source is unformatted
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then echo "unformatted:"; echo "$$files"; exit 1; fi

.PHONY: tidy
tidy: ## Tidy go.mod
	go mod tidy

.PHONY: check
check: fmt-check vet test ## Everything the Go CI job runs

.PHONY: check-all
check-all: check console-check landing-check ## The Go checks and both web checks

## ------------------------------------------------- run without docker ------
# The stack is the supported way to run HELIOS; these exist for step-debugging
# a single binary against containerised storage.

.PHONY: serve-local
serve-local: build ## Run the API on the host against the containerised stores
	env $(LOCAL_ENV) ./bin/helios serve

.PHONY: collector-local
collector-local: build ## Run the collector on the host against the containerised stores
	env $(LOCAL_ENV) ./bin/helios-collector

.PHONY: migrate-local
migrate-local: build ## Apply migrations from the host
	env $(LOCAL_ENV) ./bin/helios migrate

## -------------------------------------------------------------- schema ------

.PHONY: schema
schema: ## Print the current ClickHouse and PostgreSQL objects
	@echo "-- clickhouse --"
	@$(CH_EXEC) --query "SELECT name, engine FROM system.tables WHERE database = '$(CLICKHOUSE_DB)' ORDER BY name"
	@echo "-- postgres --"
	@$(PG_EXEC) -tAc "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"

## -------------------------------------------------------------- misc -------

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist coverage.out $(CONSOLE_SRC)/dist $(LANDING_SRC)/dist
	@find $(CONSOLE_OUT) -mindepth 1 ! -name .gitkeep -delete
