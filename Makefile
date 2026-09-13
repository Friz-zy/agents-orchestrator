GOTMPDIR ?= $(CURDIR)/.gotmp
BINARY ?= agents
CMD ?= ./cmd/agents
SCHEMA_ARTIFACT ?= docs/schema/config.v1.json
SANDBOX_IMAGE ?= agents-orchestrator-sandbox
SANDBOX_DOCKERFILE ?= Dockerfile.sandbox-min
SANDBOX_REFRESH_WEEK ?= $(shell date -u +%G-W%V)

# Non-mutating check targets: fmt-check, vet, test, test-integration, race, smoke.
# The "fmt" target (which writes) is intentionally excluded from CI checks.
.PHONY: help tmp tidy fmt fmt-check vet test test-unit test-integration race smoke schema schema-check sandbox-static sandbox-build build clean

help:
	@printf '%s\n' 'Non-mutating checks (CI-safe):'
	@printf '%s\n' '  make fmt-check       - verify gofmt (does not modify files)'
	@printf '%s\n' '  make vet             - run go vet'
	@printf '%s\n' '  make test-unit       - run unit tests'
	@printf '%s\n' '  make test-integration - run integration tests'
	@printf '%s\n' '  make race            - run tests with race detector'
	@printf '%s\n' '  make smoke           - build binary and run init->validate in a temp dir'
	@printf '%s\n' '  make schema-check    - verify generated JSON schema artifact is up to date'
	@printf '%s\n' '  make sandbox-static  - validate sandbox shell, Compose, and pinning contracts'
	@printf '%s\n' '  make sandbox-build   - build the pinned sandbox image with a weekly refresh label'
	@printf '%s\n' '  make ci              - run all CI checks'
	@printf '%s\n' ''
	@printf '%s\n' 'Mutating targets (not in CI):'
	@printf '%s\n' '  make tidy            - go mod tidy'
	@printf '%s\n' '  make fmt             - format Go code (writes files)'
	@printf '%s\n' '  make schema          - regenerate JSON schema artifact'
	@printf '%s\n' '  make build           - build ./agents binary'

tmp:
	mkdir -p "$(GOTMPDIR)"

# --- Mutating (not part of CI) ---

tidy: tmp
	GOTMPDIR="$(GOTMPDIR)" go mod tidy

fmt: tmp
	gofmt -w cmd internal

schema: tmp
	GOTMPDIR="$(GOTMPDIR)" go run "$(CMD)" schema-gen > "$(SCHEMA_ARTIFACT)"

build: tmp
	GOTMPDIR="$(GOTMPDIR)" go build -o "$(BINARY)" "$(CMD)"

# --- Non-mutating checks (CI) ---

fmt-check: tmp
	@unformatted=$$(gofmt -l cmd internal); \
	if [ -n "$$unformatted" ]; then \
		echo "Files need gofmt:"; echo "$$unformatted"; exit 1; \
	fi

vet: tmp
	GOTMPDIR="$(GOTMPDIR)" go vet ./...

test-unit: tmp
	GOTMPDIR="$(GOTMPDIR)" go test ./internal/...

test-integration: tmp
	GOTMPDIR="$(GOTMPDIR)" go test -run 'Init|Validate|Integration|Smoke' ./...

race: tmp
	GOTMPDIR="$(GOTMPDIR)" go test -race ./...

schema-check: tmp
	@current=$$(GOTMPDIR="$(GOTMPDIR)" go run "$(CMD)" schema-gen); \
	on_disk=$$(cat "$(SCHEMA_ARTIFACT)" 2>/dev/null || echo ""); \
	if [ "$$current" != "$$on_disk" ]; then \
		echo "JSON schema artifact is out of date. Run: make schema"; exit 1; \
	fi

sandbox-static:
	./scripts/sandbox-static-check.sh

sandbox-build: sandbox-static
	docker build \
		--file "$(SANDBOX_DOCKERFILE)" \
		--build-arg "SANDBOX_REFRESH_WEEK=$(SANDBOX_REFRESH_WEEK)" \
		--tag "$(SANDBOX_IMAGE):sandbox" \
		.

# Smoke: build the binary and run init->validate in a hermetic temp dir.
smoke: tmp
	GOTMPDIR="$(GOTMPDIR)" go build -o "$(BINARY)" "$(CMD)"; \
	tmpdir=$$(mktemp -d); \
	trap 'rm -rf $$tmpdir' EXIT; \
	echo "=== Smoke: init -> validate (data dir: $$tmpdir/data) ==="; \
	./"$(BINARY)" init --data-dir "$$tmpdir/data" || exit 1; \
	./"$(BINARY)" config validate --data-dir "$$tmpdir/data" || exit 1; \
	echo "=== Smoke: PASS ==="

ci: sandbox-static fmt-check vet test-unit test-integration race schema-check smoke
	@echo "=== All CI checks passed ==="
	@$(MAKE) deps-audit

deps-audit:
	./scripts/deps-audit.sh

clean:
	rm -rf "$(GOTMPDIR)" "$(BINARY)"
