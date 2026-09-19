# Developer Guide

## Repository Structure

```
agents-orchestrator/
├── cmd/agents/              # CLI entry point (single binary)
│   ├── main.go              # Command dispatch + global flags (--data-dir)
│   ├── phase1.go            # Project/task/session/approval/artifact/audit CLI handlers
│   └── serve.go             # HTTP server command (Phase 4)
├── internal/
│   ├── domain/              # Pure domain model (no I/O dependencies)
│   │   ├── domain.go        # Entity types: Project, Task, Session, Approval, Snapshot, etc.
│   │   ├── transition.go    # Task and Session state machines
│   │   ├── validate.go      # Domain invariants (ValidateProject, ValidateTask, etc.)
│   │   └── redact.go        # Streaming redactor (ANSI-aware, chunk-boundary safe)
│   ├── application/         # Use cases (the ONLY layer that mutates state)
│   │   ├── project.go       # RegisterProject
│   │   ├── task.go          # CreateTask, TransitionTask, GetTask
│   │   ├── session.go       # CreateSession, CancelSession, RetrySession, GetSession
│   │   ├── execution.go     # StartSession, StartExisting, ReadLogs, ReconcileSessions
│   │   ├── approval.go      # DecideApproval, GetApproval, ListApprovals, ListArtifacts
│   │   ├── audit.go         # ReadAudit, VerifyAudit
│   │   ├── init.go          # InitDataDir
│   │   ├── validate.go      # ValidateConfig, ValidateYAML pipeline
│   │   └── errors.go        # Sentinel application errors
│   ├── ports/               # Interfaces owned by application, implemented by adapters
│   │   └── ports.go         # Store, Tx, Reader, StateWriter, AuditWriter, Runner,
│   │                        #   SecretVault, WorktreeProvisioner, LogStore, etc.
│   ├── adapters/            # Concrete implementations of ports
│   │   ├── sqlite/          # SQLite store + audit ledger (modernc.org/sqlite, pure-Go)
│   │   │   ├── store.go     # Store, Atomic, CAS updates
│   │   │   ├── audit.go     # Hash-chain computation, VerifyAudit
│   │   │   ├── migrate.go   # Forward-only migrations
│   │   │   ├── schema_v1.sql # Phase 1: projects, tasks, sessions, audit
│   │   │   ├── schema_v2.sql # Phase 2: runtime metadata, snapshot fields
│   │   │   ├── schema_v3.sql # Phase 2: process identity
│   │   │   └── schema_v4.sql # Phase 3: artifacts, tmux session handle
│   │   ├── shell/           # Shell runner: argv-only, process-group, timeout, cancel
│   │   ├── tmux/            # Tmux runner: async launch, attach, completion reconciliation
│   │   ├── vault/           # AES-256-GCM vault with keyed-fingerprint validation
│   │   ├── worktree/        # Git worktree provisioner (O_NOFOLLOW, containment)
│   │   ├── logstore/        # Durable redacted log chunks (JSONL, per-session)
│   │   ├── artifacts/       # Symlink-safe bounded artifact collection
│   │   ├── datadir/         # Secure 0700/0600 filesystem layout
│   │   ├── httpapi/         # HTTP REST adapter (server, handlers, SSE, metrics, tokens)
│   │   ├── idgen/           # UUID-based typed domain identifiers
│   │   └── pathcanon/       # Canonical absolute path resolution
│   ├── bootstrap/           # Explicit dependency composition (no global state)
│   │   └── bootstrap.go     # New(), Container.Open(), Phase1 struct, config validation
│   └── config/v1/           # Single v1 config contract
│       ├── config.go        # Config struct, Default(), YAML/JSON marshal
│       ├── validate.go      # Business rules, legacy key rejection
│       ├── schema.go        # Reflection-based JSON Schema generation
│       ├── jsonvalidate.go  # In-process JSON Schema validator
│       └── example.go       # Example YAML generation for `agents init`
├── test/integration/        # Cross-phase security regression tests
├── docs/                    # Documentation
│   ├── adr/                 # Architecture Decision Records (006–010 accepted)
│   ├── openapi/v1.yaml      # HTTP API contract (OpenAPI 3.0)
│   └── schema/config.v1.json # Generated JSON Schema artifact
├── plans/                   # Canonical implementation plan (005)
├── .github/workflows/ci.yml # CI pipeline
├── Makefile                 # Build and check targets
├── go.mod / go.sum          # Go module (github.com/rzv/agents-orchestrator)
└── .gitignore               # Ignores .gotmp/, .gotest/, .tmp-test/, agents binary
```

## Dependencies

| Dependency | Purpose | Direct? |
|---|---|---|
| `gopkg.in/yaml.v3` | YAML config parsing and generation | Yes |
| `modernc.org/sqlite` | Pure-Go SQLite driver (no cgo) | Yes |
| `github.com/google/uuid` | UUID generation for domain IDs | Indirect (via sqlite) |
| `golang.org/x/sys` | syscall (O_NOFOLLOW for worktree/artifacts) | Indirect |

No CLI framework, no HTTP framework, no ORM. The CLI uses stdlib `flag` and a
minimal `--key value` parser. HTTP uses stdlib `net/http` with Go 1.22+ pattern
routing (`http.ServeMux` with method+path patterns).

## Key Design Decisions

### Why pure-Go SQLite?

`modernc.org/sqlite` is a transpiled C-free SQLite. It eliminates the cgo
build dependency, making the binary fully static and cross-compilable. The trade
off is slightly lower performance vs the cgo binding, which is acceptable for a
single-node control plane.

### Why keyed fingerprints instead of plaintext comparison?

The original vault validator decrypted secrets during request validation (before
approval/persistence), violating plan 005 §4.2. The accepted design (ADR-008)
uses HKDF-derived HMAC fingerprints computed at `Put` time. Validation scans
candidate fields against these fingerprints without decryption, so plaintext
secret bytes exist only in the bounded approved-launch window (between
authorization and `Runner.Run`).

### Why no environment values from the caller?

Caller-defined environment values (`--env KEY=value`) would be plaintext input
that could contain secrets. Phase 2 rejects all caller environment values; the
runner uses a fixed allowlist (`PATH`, `LANG`, `LC_ALL`) plus vault-resolved
secret bindings. A future extension needs typed, non-secret config values and a
redaction review before this restriction can be relaxed.

### Why O_NOFOLLOW for worktree/artifact root?

A hostile runner can replace the worktree root with a symlink before artifact
collection. `O_NOFOLLOW` on the root directory descriptor prevents following
that symlink; all subsequent path resolution is relative to the verified
descriptor.

## Testing

### Test layers

| Layer | What it covers | Location |
|---|---|---|
| Domain unit | State machine transitions, invariants, redaction | `internal/domain/*_test.go` |
| Application unit | Use case logic with fakes | `internal/application/*_test.go` |
| Adapter unit | SQLite, shell, vault, worktree, artifacts, tmux, httpapi | `internal/adapters/**/*_test.go` |
| Config unit | Strict decode, legacy keys, schema round-trip | `internal/config/v1/*_test.go` |
| Integration | Cross-phase flows (init→validate, project→task→session→audit) | `internal/application/*_test.go` |
| Security regression | State machines, CAS, audit tamper, redaction, path safety, shell security, vault fingerprints | `test/integration/security_regression_test.go` |
| CLI | Binary-level smoke (init→validate) | `cmd/agents/main_test.go` |

### Running tests

```bash
make test-unit          # internal/... only
make test-integration   # integration-tagged tests
make race               # all tests with -race
make ci                 # everything: fmt-check, vet, unit, integration, race, schema-check, smoke
```

Tests use `t.TempDir()` for hermetic isolation. SQLite tests use file-based
databases in temp dirs (not `:memory:`) to exercise real file I/O. Git tests
create disposable repos via `exec.Command("git", "-C", dir, ...)`.

### GOTMPDIR

The Makefile sets `GOTMPDIR` to `$(CURDIR)/.gotmp` because the default `/tmp`
may have `noexec` mounted in some environments, causing Go test binaries to fail.
This directory is gitignored.

## Code Conventions

- **No third-party CLI framework.** The CLI uses stdlib `flag` and a minimal
  `--key value` parser (`flagSet` in `phase1.go`). This avoids dependencies and
  keeps the binary small.
- **No package-global state.** All dependencies are composed in `bootstrap.New()`
  and `Container.Open()`. The `ORCHESTRATOR_DATA_DIR` environment variable is the
  only implicit resolution, and it lives in bootstrap.
- **Strict YAML.** Config decoding uses `yaml.Decoder.KnownFields(true)`. Legacy
  keys produce descriptive errors via `CheckLegacyKeys`.
- **Error messages never leak secrets.** Application errors that originate from
  vault or execution paths are collapsed to generic messages at the HTTP
  boundary. CLI errors print the application message but the application layer
  already ensures no secret material is in the message.
- **Audit detail is redacted free-text.** It contains context like "runner
  completed with exit code 0" or "session policy allowed; secret references=2"
  but never secret values, argv, or environment.
- **Schema migrations are append-only.** Never edit an existing `schema_vN.sql`.
  Add a new `schema_v{N+1}.sql` and append to the `migrations` slice in
  `migrate.go`.

## Adding a New Feature

1. **Domain types**: add or modify types in `internal/domain/domain.go`. Add
   validation in `validate.go`. Add or modify transitions in `transition.go`.
2. **Ports**: if a new adapter capability is needed, add an interface to
   `internal/ports/ports.go`.
3. **Application**: add a use case in `internal/application/`. It must use
   `store.Atomic()` for mutations and append a project-scoped audit event in the
   same transaction.
4. **Adapter**: implement the port in `internal/adapters/`. The adapter must not
   bypass domain validation.
5. **Bootstrap**: wire the new adapter/use case in `bootstrap.go`.
6. **CLI**: add a handler in `cmd/agents/phase1.go` (or `serve.go` for HTTP).
7. **Tests**: add unit tests at each layer. Add security regression tests if the
   feature touches secrets, paths, or state transitions.
8. **CI**: run `make ci` to verify everything passes.
