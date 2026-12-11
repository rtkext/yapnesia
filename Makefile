PREFIX ?= /usr/local

.PHONY: help build build-binary install run demo daemon test test-terminal test-bekko bench clean up down logs restart rebuild purge all pure-all generate-env env-docs env-docs-md docs cli-help

help: ## Show this help message
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

build-binary: ## Build the application binary
	@echo "Building yapnesia..."
	go build -mod=readonly \
		-ldflags="-w -s" \
		-trimpath \
		-o yapnesia \
		./cmd/yapnesia
	@echo "Build complete: ./yapnesia"

install: build-binary ## Install yapnesia (default: /usr/local/bin)
	@set -eu; \
		bin="$(DESTDIR)$(PREFIX)/bin"; \
		notices="$(DESTDIR)$(PREFIX)/share/licenses/yapnesia"; \
		elevate=; \
		if [ -z "$(DESTDIR)" ]; then \
			for dir in "$$bin" "$$notices"; do \
				while [ ! -e "$$dir" ] && [ ! -L "$$dir" ]; do dir=$$(dirname "$$dir"); done; \
				if [ -d "$$dir" ] && { [ ! -w "$$dir" ] || [ ! -x "$$dir" ]; }; then \
					elevate=sudo; \
					break; \
				fi; \
			done; \
		fi; \
		if [ -n "$$elevate" ] && ! command -v sudo >/dev/null 2>&1; then \
			printf '%s\n' 'Install requires sudo. For a user install, run: make install PREFIX="$$HOME/.local"' >&2; \
			exit 1; \
		fi; \
		$$elevate /usr/bin/install -d "$$bin" "$$notices"; \
		$$elevate /usr/bin/install -m 0755 ./yapnesia "$$bin/yapnesia"; \
		$$elevate /usr/bin/install -m 0644 LICENSE internal/infrastructure/LOGO_NOTICES.txt "$$notices/"

run: ## Run the application locally
	@echo "Starting yapnesia..."
	@go run ./cmd/yapnesia

demo: ## Open the TUI with synthetic sessions for screenshots (requires Python 3)
	@set -eu; bin=$$(mktemp "$${TMPDIR:-/tmp}/yapnesia-demo.XXXXXX"); \
		trap 'unlink "$$bin"' EXIT; \
		go build -mod=readonly -o "$$bin" ./cmd/yapnesia; \
		python3 scripts/demo.py "$$bin"

daemon: ## Start the detached macOS quota widget
	@go run ./cmd/yapnesia daemon start
test: ## Run tests
	@echo "Running tests..."
	@go test -v ./...

test-terminal: ## Test the CLI in a headless POSIX terminal (requires Python 3)
	@set -eu; bin=$$(mktemp "$${TMPDIR:-/tmp}/yapnesia-pty.XXXXXX"); \
		trap 'unlink "$$bin"' EXIT; \
		go build -mod=readonly -o "$$bin" ./cmd/yapnesia; \
		python3 scripts/test_terminal.py "$$bin"

test-bekko: ## Compare the local Bekko INT8 64d and 128d exports (opt-in)
	@test -n "$$BEKKO_MODEL_DIR" || { echo "Set BEKKO_MODEL_DIR (see README)"; exit 1; }
	@go test -mod=readonly ./internal/infrastructure/sessionindex -run '^TestBekkoSemanticIndex$$' -count=1 -v

bench: ## Benchmark session rendering and the SQLite index
	@go test -mod=readonly -run '^$$' -bench . -benchmem $(BENCHFLAGS) \
		./internal/entrypoint/tui ./internal/infrastructure/sessionindex

test-integration: ## Run integration tests with pretty output (only failures shown)
	@echo "Running integration tests..."
	@gotestsum --format pkgname-and-test-fails -- ./internal/test/integration/... -count=1

test-integration-all: ## Run integration tests showing all test names
	@echo "Running integration tests..."
	@gotestsum --format testname -- ./internal/test/integration/... -count=1

test-integration-verbose: ## Run integration tests with full output
	@echo "Running integration tests (verbose)..."
	@gotestsum --format standard-verbose -- ./internal/test/integration/... -count=1

test-cover: ## Run tests with coverage
	@echo "Running tests with coverage..."
	@go test -cover -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

clean: ## Clean build artifacts
	@echo "Cleaning..."
	@rm -f yapnesia coverage.out coverage.html
	@echo "Clean complete"

build: ## Build Docker images
	@echo "Building Docker images..."
	@docker-compose build --parallel

rebuild: ## Uncached rebuild of Docker images
	@echo "Rebuilding Docker images (no cache)..."
	@docker-compose build --no-cache --parallel

up: ## Start all services with docker-compose
	@echo "Starting services..."
	@docker-compose up -d

down: ## Stop all services
	@echo "Stopping services..."
	@docker-compose down --remove-orphans

logs: ## Show docker-compose logs
	@docker-compose logs --tail=25 -f

restart: ## Restart containers with no rebuilding (to load new env vars)
	@$(MAKE) down
	@$(MAKE) up

purge: ## Down containers with remove images and volumes
	@echo "Purging all containers, images, and volumes..."
	@docker-compose down -v --rmi all

all: ## Recreate containers (down, build, up)
	@$(MAKE) down
	@$(MAKE) build
	@$(MAKE) up

pure-all: ## Recreate clean containers (purge, rebuild, up)
	@$(MAKE) purge
	@$(MAKE) rebuild
	@$(MAKE) up

##@ CLI

cli-help: ## Show CLI help
	@go run ./cmd/yapnesia --help

generate-env: ## Generate .env.example from config struct
	@echo "Generating .env.example..."
	@go run ./cmd/yapnesia generate-env
	@echo ".env.example generated successfully"

env-docs: ## Show environment variables documentation
	@go run ./cmd/yapnesia env-docs

env-docs-md: ## Generate Markdown documentation for environment variables
	@go run ./cmd/yapnesia env-docs-md
docs: env-docs-md ## Generate all documentation (env docs)

deps: ## Download dependencies
	@echo "Downloading dependencies..."
	@go mod download
	@go mod tidy

fmt: ## Format code
	@echo "Formatting code..."
	@go fmt ./...

lint: ## Run linter (or just format if golangci-lint not available)
	@which golangci-lint > /dev/null && golangci-lint run || go fmt ./...

dev: run ## Run the application locally

build-tags:
	@grep -R -n --include="*.go" "//go:build" . \
	| while IFS=: read -r file line content; do \
	  expr=$$(echo "$$content" | sed 's/.*\/\/go:build[[:space:]]*//'); \
	  docs=$$(awk -v start=$$((line+1)) ' \
	    NR==start, /^package/ { \
	      if ($$0 ~ /^\/\//) print $$0; \
	      else if ($$0 ~ /^package/) exit; \
	    }' "$$file"); \
	  printf "\n%s:%s\n" "$$file" "$$line"; \
	  printf "flags: %s\n" "$$expr"; \
	  printf "\n%s\n" "$$docs"; \
	done

.DEFAULT_GOAL := help
