# Agents Orchestrator

Self-hosted, single-node execution control plane. Users create tasks, run
isolated execution sessions in git worktrees, view redacted logs and artifacts,
manage cancel/retry/approval gates, and get a full durable audit trail.

## What it does

- **`agents init`** — creates a secure data directory, AES-256-GCM key material,
  and a validated v1 config.
- **`agents task create/transition/get`** — durable work items with optimistic
  concurrency (CAS) and atomic audit.
- **`agents session start/cancel/retry/get/logs/attach`** — isolated shell or
  tmux execution in a git worktree with argv-only commands, process-group
  cancellation, streaming redacted logs, and restart reconciliation.
- **`agents approval list/show/approve/reject/feedback`** — binding single-user
  approval gates that block execution before spawn.
- **`agents artifact list`** — bounded, symlink-safe artifact collection with
  redacted previews.
- **`agents vault put/list/rotate`** — audited project-scoped secret management
  (stdin-only values; never echoed, logged, or stored in plaintext).
- **`agents run`** — fast-run entry point: resolves the physical canonical
  current directory to a project (dynamic Git or managed non-Git projects
  included), auto-creates the task, and launches a session through configured
  profiles.
- **`agents audit read`** — append-only, hash-chained audit ledger.
- **`agents serve`** — HTTP REST API (loopback) with SSE log streaming.

## Quick start

```bash
# Build
make build

# Initialize a data directory
./agents init --data-dir ./data

# Validate config
./agents config validate --data-dir ./data

# Register a project with a local git repo
./agents project register --name my-project \
  --resource-type git_repo \
  --resource-uri /path/to/your/repo \
  --data-dir ./data

# Create a task
./agents task create --project proj_xxx --title "run tests" --data-dir ./data

# Transition to ready, then running
./agents task transition --id task_xxx --status ready --data-dir ./data
./agents task transition --id task_xxx --status running --data-dir ./data

# Start a session (echo hello in an isolated worktree)
./agents session start --task task_xxx -- echo hello --data-dir ./data

# Read session logs
./agents session logs --id sess_xxx --data-dir ./data

# Read the audit trail
./agents audit read --project proj_xxx --data-dir ./data

# Start the HTTP API server
./agents serve --addr 127.0.0.1:9191 --data-dir ./data
```

## Build and verify

```bash
# Run all CI checks (non-mutating): fmt-check, vet, unit, integration, race, smoke
make ci
```

## Documentation

| Document | Description |
|---|---|
| [docs/USER_GUIDE.md](docs/USER_GUIDE.md) | Detailed user guide: all commands, flags, config, security model |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Architecture: layers, domain model, state machines, audit, security |
| [docs/DEVELOPER.md](docs/DEVELOPER.md) | Developer guide: repo structure, modules, dependencies, testing, conventions |
| [CHANGELOG.md](CHANGELOG.md) | Completed features history |
| [ROADMAP.md](ROADMAP.md) | Planned but unimplemented features |
| [plans/005-execution-control-plane-recovery.md](plans/005-execution-control-plane-recovery.md) | Canonical implementation plan |
| [docs/adr/006-010](docs/adr/) | Accepted architecture decision records |
| [docs/openapi/v1.yaml](docs/openapi/v1.yaml) | HTTP API contract (OpenAPI 3.0) |
| [docs/schema/config.v1.json](docs/schema/config.v1.json) | Generated JSON Schema for v1 config |

## Data directory layout

```
<data_dir>/
├── config.yaml   # v1 config (0600)
├── key           # AES-256-GCM key material (0600)
├── db/
│   └── agents.db # SQLite — structured state, sessions, audit ledger
├── logs/         # redacted log chunks (JSONL, per-session)
├── artifacts/    # bounded, validated file references with redacted previews
└── state/
    └── vault.json # encrypted secrets (AES-256-GCM, keyed fingerprints)
```

All directories are `0700`; the config, key, and vault files are `0600`.

## Configuration (v1)

```yaml
version: 1
node:
  operator: local          # single-user; multi-user OIDC/RBAC is deferred
runner:
  type: container           # shell | tmux | container
  timeout: 1h               # Go duration string per session attempt
  container:
    binary: docker
    image: ghcr.io/friz-zy/agents-orchestrator-sandbox-min@sha256:1c8f178497d7b2912f2dc1dfb2b7cdfc030a366532b85a0377bcac56510b053b
    profiles:
      min:
        image: ghcr.io/friz-zy/agents-orchestrator-sandbox-min@sha256:1c8f178497d7b2912f2dc1dfb2b7cdfc030a366532b85a0377bcac56510b053b
      max:
        image: ghcr.io/friz-zy/agents-orchestrator-sandbox-all@sha256:b9ec971a2a9e3d3a9b395f86ec8ce5ee5a2d1fac1341f5354cd214a0d85e5903
run:
  default_profile: opencode-min
  profiles:
    opencode-min:
      runner: container
      command: ["opencode", "run"]
      mode: isolated_worktree
      container_profile: min
      provider: opencode       # metadata only; no credential is stored
      model: free               # OpenCode resolves the current free catalog
    opencode-max:
      runner: container
      command: ["opencode", "run"]
      mode: isolated_worktree
      container_profile: max
      provider: opencode
      model: free
policy:
  approval_required: false # set true to require approval before every spawn
```

`agents init` emits these defaults, so a fresh configuration has a selected
Docker/OpenCode profile. Container image references must include an approved
immutable digest; mutable tags are rejected before launch. OpenCode free-mode
metadata does not create or contain an API credential.

Run `agents schema-gen` to print the generated JSON Schema. Run `make schema`
to regenerate the checked-in artifact.

## License

MPL-2.0
