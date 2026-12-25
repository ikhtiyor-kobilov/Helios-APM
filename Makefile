# SIRIUS developer entry points.
# Run `make help` for the list.
#
# Every value this file needs — image names, ports, credentials, limits — comes
# from .env, the tracked file compose reads on its own. Nothing is duplicated
# here; if a target needs a new knob, it goes into .env first.
#
# None of this is required to run SIRIUS: `docker compose up -d` brings up the
# whole stack by itself. These targets are the development conveniences on top.

SHELL := /bin/bash

ENV_FILE     ?= .env

# Read .env into make variables so recipes can use $(CLICKHOUSE_USER) and
# friends. Deliberately not `export`ed: the container-side values (a host of
# `clickhouse`, say) would then leak into `go test` and break every test that
# talks to the stack over the published host ports.
-include $(ENV_FILE)

COMPOSE      := docker compose --env-file $(ENV_FILE) -f docker-compose.yml

# The console: a bundle built by npm in web/console and shipped in an image
# of its own (web/console/Dockerfile), nginx in front of the API.
NPM          := npm --prefix web/console
CONSOLE_SRC  := web/console

# The landing page: a separate bundle with its own dependencies, built for a
# static host rather than embedded. It shares the design tokens with the
# console and nothing else, on purpose — the marketing site must not be able
# to break the app's build.
LANDING_NPM  := npm --prefix web/landing
LANDING_SRC  := web/landing

VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
GO_PACKAGES := ./...
# Pinned so a new release cannot fail a build that changed nothing.
DEADCODE_VERSION := v0.51.0
GOVULNCHECK_VERSION := v1.11.0
GITLEAKS_VERSION := v8.21.2
# By digest and not by tag: a scanner is handed the image and the source, and a
# tag can be moved to point at something else.
TRIVY_IMAGE := aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36
TRIVY_CACHE ?= $(CURDIR)/.cache/trivy
TRIVY       := docker run --rm -v "$(TRIVY_CACHE):/root/.cache" -v "$(CURDIR):/src:ro" $(TRIVY_IMAGE)
SCAN_IMAGES ?= $(SIRIUS_IMAGE_NAME):$(SIRIUS_IMAGE_TAG) $(SIRIUS_CONSOLE_IMAGE_NAME):$(SIRIUS_IMAGE_TAG)
SBOM_DIR    ?= .cache/sbom

CH_EXEC := docker exec $(CLICKHOUSE_CONTAINER_NAME) clickhouse-client \
	--user $(CLICKHOUSE_USER) --password $(CLICKHOUSE_PASSWORD) --database $(CLICKHOUSE_DB)
PG_EXEC := docker exec $(POSTGRES_CONTAINER_NAME) psql -U $(POSTGRES_USER) -d $(POSTGRES_DB)

# Host-side coordinates for the binaries when they run outside Docker. Inside
# Compose the services reach each other by service name; from the host they are
# only reachable on the published ports, so those two views are kept apart.
#
# One host per store, both the local host by default. CI overrides them: its
# ClickHouse and PostgreSQL are separate containers with names of their own.
LOCAL_CLICKHOUSE_HOST ?= $(SIRIUS_LOCALHOST)
LOCAL_POSTGRES_HOST   ?= $(SIRIUS_LOCALHOST)
LOCAL_ENV := \
	SIRIUS_CLICKHOUSE_ADDR=$(LOCAL_CLICKHOUSE_HOST):$(CLICKHOUSE_NATIVE_HOST_PORT) \
	SIRIUS_CLICKHOUSE_DATABASE=$(CLICKHOUSE_DB) \
	SIRIUS_CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
	SIRIUS_CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
	SIRIUS_POSTGRES_HOST=$(LOCAL_POSTGRES_HOST) \
	SIRIUS_POSTGRES_PORT=$(POSTGRES_HOST_PORT) \
	SIRIUS_POSTGRES_DATABASE=$(POSTGRES_DB) \
	SIRIUS_POSTGRES_USER=$(POSTGRES_USER) \
	SIRIUS_POSTGRES_PASSWORD=$(POSTGRES_PASSWORD) \
	SIRIUS_POSTGRES_SSLMODE=$(POSTGRES_SSLMODE) \
	SIRIUS_API_ADDR=:$(SIRIUS_API_HOST_PORT) \
	SIRIUS_API_CORS_ORIGINS='$(SIRIUS_API_CORS_ORIGINS)' \
	SIRIUS_OTLP_GRPC_ADDR=:$(SIRIUS_OTLP_GRPC_HOST_PORT) \
	SIRIUS_OTLP_HTTP_ADDR=:$(SIRIUS_OTLP_HTTP_HOST_PORT) \
	SIRIUS_LOG_LEVEL=$(SIRIUS_LOG_LEVEL) \
	SIRIUS_LOG_FORMAT=$(SIRIUS_LOG_FORMAT)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

## ---------------------------------------------------------------- stack ----

.PHONY: config
config: ## Print the fully interpolated compose configuration
	$(COMPOSE) config

.PHONY: image
image: ## Build both images: the Go binaries' and the console's
	$(COMPOSE) build

.PHONY: up
up: image ## Build and start the whole stack: storage, migrations, collector, API
	$(COMPOSE) up -d
	@echo "waiting for services (ClickHouse takes a few minutes on a cold, busy host)"
	@$(MAKE) --no-print-directory wait
	@echo "console on http://$(SIRIUS_LOCALHOST):$(SIRIUS_CONSOLE_HOST_PORT)"
	@echo "api     on http://$(SIRIUS_LOCALHOST):$(SIRIUS_API_HOST_PORT)"
	@echo "otlp    on http://$(SIRIUS_LOCALHOST):$(SIRIUS_OTLP_HTTP_HOST_PORT)"
	@echo "published on $(SIRIUS_BIND_IP); from another machine use this host's address"

.PHONY: wait
wait: ## Block until every stack service answers
	@timeout 300 bash -c 'until $(CH_EXEC) --query "SELECT 1" >/dev/null 2>&1; \
		do sleep 3; done' && echo "clickhouse ready" || { echo "clickhouse did not become ready"; exit 1; }
	@docker exec $(POSTGRES_CONTAINER_NAME) pg_isready -p $(POSTGRES_PORT) -U $(POSTGRES_USER) -d $(POSTGRES_DB) >/dev/null && echo "postgres ready"

.PHONY: down
down: ## Stop the stack, keep data
	$(COMPOSE) down

.PHONY: reset
reset: ## Stop everything and DELETE all telemetry and control-plane data
	$(COMPOSE) down -v

.PHONY: logs
logs: ## Tail stack logs
	$(COMPOSE) logs -f --tail 100

.PHONY: ps
ps: ## Show stack status
	$(COMPOSE) ps

# --- machine-local targets ---------------------------------------------------
#
# local.mk is not tracked: targets for things that exist on one machine only
# go there, and a checkout without one is unaffected.
-include local.mk

.PHONY: migrate
migrate: ## Re-run the ClickHouse and PostgreSQL migrations
	$(COMPOSE) run --rm migrate

.PHONY: bootstrap
bootstrap: ## Create the first owner from SIRIUS_BOOTSTRAP_EMAIL and _PASSWORD
	$(COMPOSE) exec api sirius bootstrap

.PHONY: reset-password
reset-password: ## Reset SIRIUS_BOOTSTRAP_EMAIL's password; the recovery from a lost owner login
	$(COMPOSE) exec api sirius bootstrap --reset-password

## ------------------------------------------------------------- operations ---

# The highest migration this checkout ships. `make restore` compares these
# against the manifest so a backup taken on a newer schema is refused rather
# than restored under a binary that cannot serve it.
CODE_CLICKHOUSE_MIGRATIONS := $(shell ls internal/storage/clickhouse/migrations/*.sql 2>/dev/null | \
	sed 's#.*/##; s/_.*//' | sed 's/^0*//' | sort -n | tail -1)
CODE_POSTGRES_MIGRATIONS   := $(shell ls internal/storage/postgres/migrations/*.sql 2>/dev/null | \
	sed 's#.*/##; s/_.*//' | sed 's/^0*//' | sort -n | tail -1)

.PHONY: backup
backup: ## Dump PostgreSQL and ClickHouse to SIRIUS_BACKUP_DIR
	@# The credentials are exported for this recipe only. They are container-side
	@# values and exporting them globally would break every test that talks to the
	@# stack over the published host ports.
	@COMPOSE="$(COMPOSE)" \
		POSTGRES_DB=$(POSTGRES_DB) POSTGRES_USER=$(POSTGRES_USER) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/backup.sh "$(SIRIUS_BACKUP_DIR)"

.PHONY: restore
restore: ## Restore a backup: make restore FROM=/var/backups/sirius/<stamp> [FORCE=--force]
	@test -n "$(FROM)" || { echo "FROM=<backup directory> is required; see make backup"; exit 1; }
	@COMPOSE="$(COMPOSE)" \
		POSTGRES_DB=$(POSTGRES_DB) POSTGRES_USER=$(POSTGRES_USER) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		CODE_CLICKHOUSE_MIGRATIONS=$(CODE_CLICKHOUSE_MIGRATIONS) \
		CODE_POSTGRES_MIGRATIONS=$(CODE_POSTGRES_MIGRATIONS) \
		scripts/restore.sh "$(FROM)" "$(FORCE)"

.PHONY: backup-verify
backup-verify: ## Restore a backup into throwaway databases and diff the row counts
	@test -n "$(FROM)" || { echo "FROM=<backup directory> is required; see make backups"; exit 1; }
	@COMPOSE="$(COMPOSE)" \
		POSTGRES_DB=$(POSTGRES_DB) POSTGRES_USER=$(POSTGRES_USER) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/backup-verify.sh "$(FROM)"

.PHONY: backups
backups: ## List the backups in SIRIUS_BACKUP_DIR, newest last
	@ls -1 "$(SIRIUS_BACKUP_DIR)" 2>/dev/null || echo "no backups yet in $(SIRIUS_BACKUP_DIR)"

.PHONY: ch-budget
ch-budget: ## Sample ClickHouse CPU, merges and query cost over a window
	@COMPOSE="$(COMPOSE)" \
		CLICKHOUSE_CONTAINER_NAME=$(CLICKHOUSE_CONTAINER_NAME) \
		CLICKHOUSE_DB=$(CLICKHOUSE_DB) CLICKHOUSE_USER=$(CLICKHOUSE_USER) \
		CLICKHOUSE_PASSWORD=$(CLICKHOUSE_PASSWORD) \
		scripts/ch-budget.sh "$(SECONDS_TO_SAMPLE)"

.PHONY: helm-lint
helm-lint: ## Lint and render the Kubernetes chart (needs helm on PATH)
	@command -v helm >/dev/null || { echo "helm is not installed; see https://helm.sh/docs/intro/install/"; exit 1; }
	helm lint deploy/helm/sirius
	@# Rendering with the defaults is the other half: lint checks the chart,
	@# template checks that the manifests it produces are actually valid.
	helm template sirius deploy/helm/sirius >/dev/null
	@# And with every optional object on, which the defaults never render.
	helm template sirius deploy/helm/sirius \
		--set ingress.enabled=true,ingress.otlp.enabled=true,ingress.hosts[0]=sirius.example.com \
		--set networkPolicy.enabled=true,networkPolicy.egress.restrict=true \
		--set api.autoscaling.enabled=true,collector.persistence.enabled=true \
		--set 'api.trustedProxies={10.244.0.0/16}' >/dev/null
	@echo "chart ok"

.PHONY: traffic
traffic: ## Show what has arrived in ClickHouse over the last 5 minutes
	@$(CH_EXEC) --query "\
		SELECT service_name, span_name, count() AS calls, \
		       countIf(status_code = 'error') AS errors, \
		       round(quantile(0.99)(duration_ns) / 1e6, 1) AS p99_ms \
		FROM spans WHERE timestamp > now() - INTERVAL 5 MINUTE \
		GROUP BY service_name, span_name ORDER BY calls DESC FORMAT PrettyCompact"

.PHONY: graph
graph: ## Show the service graph the collector has inferred
	@$(CH_EXEC) --query "\
		SELECT client_service, server_service, connection_type, sum(calls) AS calls, sum(errors) AS errors \
		FROM service_edges_1m WHERE ts > now() - INTERVAL 15 MINUTE \
		GROUP BY 1, 2, 3 ORDER BY calls DESC FORMAT PrettyCompact"

## -------------------------------------------------------------- console ----

.PHONY: console-deps
console-deps: ## Install the console's node dependencies from its lock file
	$(NPM) ci --no-audit --no-fund

.PHONY: console
console: ## Build the console bundle into web/console/dist
	$(NPM) run build

.PHONY: console-image
console-image: ## Build the console image alone; the API keeps running as it is
	$(COMPOSE) build console

# The image, not the bundle: headers, the SPA fallback and the /api/ proxy are
# nginx's, so they are tested against the nginx that ships.
.PHONY: console-image-test
console-image-test: console-image ## Drive the console image against a stub API (needs docker)
	CONSOLE_IMAGE=$(SIRIUS_CONSOLE_IMAGE_NAME):$(SIRIUS_IMAGE_TAG) sh scripts/console-image.test.sh

.PHONY: console-dev
console-dev: ## Run the console dev server, proxying /api to a local `sirius serve`
	$(NPM) run dev

.PHONY: console-test
console-test: ## Run the console unit tests
	$(NPM) test

.PHONY: server-catalog
server-catalog: ## Copy the catalogue keys the server speaks into internal/i18n/catalog
	UPDATE_SERVER_CATALOG=1 $(NPM) test -- src/i18n/serverCatalog.test.ts

.PHONY: console-check
console-check: ## Typecheck, look for unused code, and test the console
	$(NPM) run typecheck
	$(NPM) run unused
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
build: ## Build all binaries into bin/
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/sirius ./cmd/sirius
	go build -ldflags "$(LDFLAGS)" -o bin/sirius-collector ./cmd/sirius-collector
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
	@echo "run this on an idle host: a loaded box measures the scheduler"
	go test -run '^$$' -bench . -benchmem $(GO_PACKAGES)

.PHONY: vet
vet: ## Run go vet
	go vet $(GO_PACKAGES)

.PHONY: fmt
fmt: ## Format Go sources
	gofmt -w .

.PHONY: fmt-check
fmt-check: ## Fail if any Go source is unformatted
	@# Tracked files only: CI keeps its module cache inside the checkout
	@# (.cache/go-mod), and `gofmt -l .` would judge every dependency too.
	@files=$$(git ls-files -z '*.go' | xargs -0 gofmt -l); \
	if [ -n "$$files" ]; then echo "unformatted:"; echo "$$files"; exit 1; fi

.PHONY: deadcode
deadcode: ## Fail if a Go function is reachable from nothing, not even a test
	@# deadcode reports and exits 0, so the output is the verdict. -test keeps
	@# the helpers only tests call (rbac's lists, a receiver's Verify).
	@out=$$(go run golang.org/x/tools/cmd/deadcode@$(DEADCODE_VERSION) -test $(GO_PACKAGES)); 	if [ -n "$$out" ]; then echo "$$out"; exit 1; fi

.PHONY: vulncheck
vulncheck: ## Fail if the code calls a Go module with a known vulnerability
	@# Reachability, not presence: govulncheck fails only when a vulnerable
	@# function is actually called, so it is a gate rather than a nag.
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

.PHONY: secrets-scan
secrets-scan: ## Fail if a credential is in the git history (gitleaks, rules in .gitleaks.toml)
	docker run --rm -v "$(CURDIR):/repo" zricethezav/gitleaks:$(GITLEAKS_VERSION) git /repo --config /repo/.gitleaks.toml --redact --no-banner

.PHONY: config-scan
config-scan: ## Fail on a HIGH misconfiguration in the Dockerfiles or the chart (Trivy)
	@mkdir -p "$(TRIVY_CACHE)"
	$(TRIVY) config --quiet --severity HIGH,CRITICAL --exit-code 1 \
		--skip-dirs practice --skip-dirs scripts/testbeds --skip-dirs '**/node_modules' /src

.PHONY: image-scan
image-scan: ## Fail on a HIGH vulnerability with a fix in the built images (Trivy)
	@# The image goes in as a file, so the scanner never holds the Docker socket,
	@# which is root on the host. A finding nobody has fixed yet is not a gate.
	@mkdir -p "$(TRIVY_CACHE)"
	@for image in $(SCAN_IMAGES); do \
		echo "scan $$image"; \
		docker save "$$image" -o "$(TRIVY_CACHE)/image.tar" || exit 1; \
		$(TRIVY) image --quiet --input /root/.cache/image.tar \
			--severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 || exit 1; \
	done

.PHONY: sbom
sbom: ## Write a CycloneDX bill of materials for each built image to SBOM_DIR
	@mkdir -p "$(TRIVY_CACHE)" "$(SBOM_DIR)"
	@for image in $(SCAN_IMAGES); do \
		out="$(SBOM_DIR)/$$(echo "$$image" | tr ':/' '__').cdx.json"; \
		docker save "$$image" -o "$(TRIVY_CACHE)/image.tar" || exit 1; \
		$(TRIVY) image --quiet --input /root/.cache/image.tar --format cyclonedx > "$$out" || exit 1; \
		echo "$$out"; \
	done

.PHONY: fuzz
fuzz: ## Run each fuzz target for FUZZTIME (default 30s); a finding is a failing test case
	@for target in otlp:FuzzHTTPReceiver causal:FuzzRedactValue causal:FuzzNormalizeMessage; do \
		pkg=$${target%%:*}; name=$${target##*:}; \
		echo "fuzz $$name"; \
		go test ./internal/$$pkg -run '^$$' -fuzz "^$$name$$" -fuzztime $(or $(FUZZTIME),30s) || exit 1; \
	done

.PHONY: tidy
tidy: ## Tidy go.mod
	go mod tidy

.PHONY: check
check: fmt-check vet deadcode test ## Everything the Go CI job runs

.PHONY: failure-drill
failure-drill: ## Kill and pause throwaway stores and a collector mid-ingest, and count what was stored
	bash scripts/failure-drill.sh

.PHONY: soak
soak: ## Throwaway stores + collector under steady load for hours: SOAK_SECONDS=7200 SOAK_RATE=50 make soak
	bash scripts/soak.sh

.PHONY: e2e
e2e: ## Drive the console in Chromium against a running stack: E2E_EMAIL=.. E2E_PASSWORD=.. make e2e [E2E_ARGS=--write]
	python3 scripts/e2e.py $(E2E_ARGS)

.PHONY: test-scripts
test-scripts: ## Test the shell scripts a pipeline runs (needs python3)
	sh scripts/whats-new-reminder.test.sh

.PHONY: check-all
check-all: check console-check landing-check test-scripts ## The Go checks, both web checks and the scripts

## ------------------------------------------------- run without docker ------
# The stack is the supported way to run SIRIUS; these exist for step-debugging
# a single binary against containerised storage.

.PHONY: serve-local
serve-local: build ## Run the API on the host against the containerised stores
	env $(LOCAL_ENV) ./bin/sirius serve

.PHONY: collector-local
collector-local: build ## Run the collector on the host against the containerised stores
	env $(LOCAL_ENV) ./bin/sirius-collector

.PHONY: migrate-local
migrate-local: build ## Apply migrations from the host
	env $(LOCAL_ENV) ./bin/sirius migrate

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
