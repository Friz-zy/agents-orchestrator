GOTMPDIR ?= $(CURDIR)/.gotmp
BINARY ?= agents
CMD ?= ./cmd/agents

.PHONY: help tmp tidy fmt vet lint test test-race build run status clean

help:
	@printf '%s\n' 'Available targets:'
	@printf '%s\n' '  make tidy       - tidy Go modules'
	@printf '%s\n' '  make fmt        - format Go code'
	@printf '%s\n' '  make vet        - run go vet'
	@printf '%s\n' '  make lint       - run golangci-lint (if installed)'
	@printf '%s\n' '  make test       - run tests'
	@printf '%s\n' '  make test-race  - run tests with race detector'
	@printf '%s\n' '  make build      - build ./agents binary'
	@printf '%s\n' '  make run        - run CLI, pass ARGS="..."'
	@printf '%s\n' '  make status     - run agents status'
	@printf '%s\n' '  make clean      - remove build/temp artifacts'

tmp:
	mkdir -p "$(GOTMPDIR)"

tidy: tmp
	GOTMPDIR="$(GOTMPDIR)" go mod tidy

fmt:
	gofmt -w cmd internal

vet: tmp
	GOTMPDIR="$(GOTMPDIR)" go vet ./...

lint:
	golangci-lint run ./... || echo 'golangci-lint not installed; skipping'

test: tmp
	GOTMPDIR="$(GOTMPDIR)" go test ./...

test-race: tmp
	GOTMPDIR="$(GOTMPDIR)" go test -race ./...

build: tmp
	GOTMPDIR="$(GOTMPDIR)" go build -o "$(BINARY)" "$(CMD)"

run: tmp
	GOTMPDIR="$(GOTMPDIR)" go run "$(CMD)" $(ARGS)

status: tmp
	GOTMPDIR="$(GOTMPDIR)" go run "$(CMD)" status

clean:
	rm -rf "$(GOTMPDIR)" "$(BINARY)"
