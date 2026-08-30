# HELIOS developer entry points.
# Run `make help` for the list.

SHELL       := /bin/bash
COMPOSE     := docker compose -f deploy/docker-compose.yml
COMPOSE_DEMO := $(COMPOSE) -f deploy/docker-compose.demo.yml
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
GO_PACKAGES := ./...

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

## ---------------------------------------------------------------- infra ----

.PHONY: up
up: ## Start ClickHouse, PostgreSQL and Redis
	$(COMPOSE) up -d
	@echo "waiting for services (ClickHouse takes a few minutes on a cold, busy host)"
	@$(MAKE) --no-print-directory wait

.PHONY: wait
wait: ## Block until every infra service answers
	@timeout 300 bash -c 'until docker exec helios-clickhouse clickhouse-client \
		--user helios --password helios_dev --query "SELECT 1" >/dev/null 2>&1; \
		do sleep 3; done' && echo "clickhouse ready" || { echo "clickhouse did not become ready"; exit 1; }
	@docker exec helios-postgres pg_isready -U helios -d helios >/dev/null && echo "postgres ready"
	@docker exec helios-redis redis-cli ping >/dev/null && echo "redis ready"

.PHONY: down
down: ## Stop infra, keep data
	$(COMPOSE) down

.PHONY: reset
reset: ## Stop infra and DELETE all telemetry and control-plane data
	$(COMPOSE) down -v

.PHONY: logs
logs: ## Tail infra logs
	$(COMPOSE) logs -f --tail 100

.PHONY: ps
ps: ## Show infra status
	$(COMPOSE) ps

## ------------------------------------------------------------------ demo ---

.PHONY: demo
demo: ## Build and start the collector, demo topology and load generator
	$(COMPOSE_DEMO) build
	$(COMPOSE_DEMO) up -d
	@echo "edge-gateway on http://localhost:8081  collector on http://localhost:4318"

.PHONY: demo-down
demo-down: ## Stop the demo, keep the infra stack
	$(COMPOSE_DEMO) rm -sf collector loadgen edge-gateway checkout payment inventory auth notification demo-db-init

.PHONY: demo-logs
demo-logs: ## Tail demo logs
	$(COMPOSE_DEMO) logs -f --tail 100 collector loadgen edge-gateway checkout payment inventory auth notification

.PHONY: demo-ps
demo-ps: ## Show demo status
	$(COMPOSE_DEMO) ps

.PHONY: demo-traffic
demo-traffic: ## Show what has arrived in ClickHouse over the last 5 minutes
	@docker exec helios-clickhouse clickhouse-client --user helios --password helios_dev --query "\
		SELECT service_name, span_name, count() AS calls, \
		       countIf(status_code = 'error') AS errors, \
		       round(quantile(0.99)(duration_ns) / 1e6, 1) AS p99_ms \
		FROM helios.spans WHERE timestamp > now() - INTERVAL 5 MINUTE \
		GROUP BY service_name, span_name ORDER BY calls DESC FORMAT PrettyCompact"

.PHONY: demo-graph
demo-graph: ## Show the discovered service graph
	@docker exec helios-clickhouse clickhouse-client --user helios --password helios_dev --query "\
		SELECT client_service, server_service, connection_type, sum(calls) AS calls, sum(errors) AS errors \
		FROM helios.service_edges_1m WHERE ts > now() - INTERVAL 15 MINUTE \
		GROUP BY 1, 2, 3 ORDER BY calls DESC FORMAT PrettyCompact"

## ------------------------------------------------------------------ go -----

.PHONY: build
build: ## Build all binaries into bin/
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/helios ./cmd/helios
	go build -ldflags "$(LDFLAGS)" -o bin/helios-collector ./cmd/helios-collector
	@ls -1 bin/

.PHONY: test
test: ## Run unit tests
	go test -race -count=1 $(GO_PACKAGES)

.PHONY: test-integration
test-integration: ## Run tests that need the infra stack
	go test -race -count=1 -tags=integration $(GO_PACKAGES)

.PHONY: cover
cover: ## Run tests with a coverage summary
	go test -count=1 -coverprofile=coverage.out $(GO_PACKAGES)
	go tool cover -func=coverage.out | tail -1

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
check: fmt-check vet test ## Everything CI runs

## ------------------------------------------------------------- schema ------

.PHONY: migrate
migrate: build ## Apply ClickHouse and PostgreSQL migrations
	./bin/helios migrate

.PHONY: collector
collector: build ## Run the OTLP collector in the foreground
	./bin/helios-collector

.PHONY: schema
schema: ## Print the current ClickHouse and PostgreSQL objects
	@echo "-- clickhouse --"
	@docker exec helios-clickhouse clickhouse-client --user helios --password helios_dev \
		--query "SELECT name, engine FROM system.tables WHERE database = 'helios' ORDER BY name"
	@echo "-- postgres --"
	@docker exec helios-postgres psql -U helios -d helios -tAc \
		"SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"

## -------------------------------------------------------------- misc -------

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist coverage.out
