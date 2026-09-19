# User Guide

## Installation

```bash
# Build from source (requires Go 1.25+)
make build
# Binary: ./agents
```

Or install to `$GOPATH/bin`:

```bash
go install ./cmd/agents
```

## Initialization

```bash
agents init --data-dir ./data
```

Creates:
- `./data/` — root directory (0700)
- `./data/config.yaml` — v1 config (0600)
- `./data/key` — 32-byte AES-256-GCM key (0600)
- `./data/db/agents.db` — SQLite database
- `./data/logs/`, `./data/artifacts/`, `./data/state/` — subdirectories (0700)

If `--data-dir` is omitted, the `ORCHESTRATOR_DATA_DIR` environment variable is
used, then `~/.agents` as fallback.

## Configuration

The config is a single v1 YAML file. Unknown fields and legacy keys
(`tasks_branch`, `pipeline`, `watchdog`, `approvals`, `agent_profiles`,
`cli_profiles`, `worktree`) are rejected.

```yaml
version: 1
node:
  operator: local          # only "local" is supported (single-user)
runner:
  type: container          # container | shell | tmux; container is the generated default
  timeout: 1h              # Go duration: 30m, 2h, 90s, etc.
  container:
    binary: docker
    image: ghcr.io/friz-zy/agents-orchestrator-sandbox-min@sha256:1c8f178497d7b2912f2dc1dfb2b7cdfc030a366532b85a0377bcac56510b053b
    mount_target: /workspace
    # optional absolute host dir; empty uses data-dir/sandbox-config
    # config_dir: /absolute/path/to/sandbox-config
    storage_volume: podman-storage
    network_mode: bridge       # bridge default; host requires allow_host_network: true
    userns_mode: host          # Docker default; Podman defaults to keep-id
    agentapi_port: 3284
    agentapi_host_port: 3284
policy:
  approval_required: false # true = require approval before every session spawn
```

### Validation

```bash
agents config validate --data-dir ./data
```

Validates: strict YAML decode (unknown fields rejected) → legacy key check →
business rules (version, operator, runner type, timeout) → JSON Schema.

### Schema Generation

```bash
agents schema-gen
# Prints the generated JSON Schema to stdout
```

The checked-in artifact is at `docs/schema/config.v1.json`. Run `make schema` to
regenerate; `make schema-check` to verify it is current.

## Projects

### Register a project

```bash
agents project register \
  --name my-project \
  --resource-type git_repo \
  --resource-uri /absolute/path/to/repo \
  --resource-name my-repo \
  --description "Project description" \
  --actor alice \
  --data-dir ./data
```

- `--resource-type`: `git_repo` (executable), `local_dir`, `mcp_server`,
  `data_source` (registered but not executed in current phase).
- `--resource-uri`: must be an absolute local path for local resources. Relative
  paths are resolved and canonicalized at registration, never at execution time.
- `--actor`: defaults to empty string if omitted.

Output includes the project ID (`proj_...`) and resource ID (`res_...`).

## Tasks

### Create a task

```bash
agents task create \
  --project proj_xxx \
  --title "Run integration tests" \
  --description "Full suite" \
  --actor alice \
  --data-dir ./data
```

Tasks start at status `triage`.

### Transition a task

```bash
agents task transition --id task_xxx --status ready --data-dir ./data
agents task transition --id task_xxx --status running --data-dir ./data
agents task transition --id task_xxx --status review --data-dir ./data
agents task transition --id task_xxx --status done --data-dir ./data
```

Valid transitions:
- `triage` → `ready`, `canceled`
- `ready` → `running`, `canceled`
- `running` → `review`, `blocked`, `canceled`
- `review` → `running`, `done`, `canceled`
- `blocked` → `ready`, `canceled`

Terminal: `done`, `canceled`. Invalid transitions are rejected. The application
also rejects no-op transitions (same status) to avoid version noise.

### Get a task

```bash
agents task get --id task_xxx --data-dir ./data
```

## Sessions

### Start a session

```bash
# Basic: echo hello in an isolated worktree
agents session start --task task_xxx -- echo hello --data-dir ./data

# With custom git refs
agents session start --task task_xxx --base-ref main --branch agents/feature -- make test --data-dir ./data

# With secret bindings (ENV_NAME=PROJECT_ID:SECRET_ID)
agents session start --task task_xxx --secret API_KEY=proj_xxx:secret_id -- ./run.sh --data-dir ./data

# With artifact collection
agents session start --task task_xxx --artifact coverage.out -- go test ./... --data-dir ./data
```

The `--` separator splits flags from the command argv. Everything after `--` is
the literal argv passed to the runner — no shell evaluation.

**Security constraints:**
- Argv is passed as separate tokens; no shell string evaluation.
- No caller-defined environment values (would risk plaintext secret exposure).
- NUL bytes in argv are rejected.
- Known secret variants (raw, base64, URL-base64, hex) in any persisted field
  are detected via keyed fingerprints and rejected before snapshot creation.
- If `policy.approval_required: true`, the session enters `waiting_approval`
  and never spawns until an approval decision is recorded.

### Start an existing queued session

```bash
agents session start --id sess_xxx --data-dir ./data
```

This launches a previously created (or retried) queued session from its
immutable snapshot. No new argv, branch, or secrets are accepted.

### Cancel a session

```bash
agents session cancel --id sess_xxx --actor alice --data-dir ./data
```

Cancels the whole process group. Valid from `queued`, `starting`, `running`.

### Retry a session

```bash
agents session retry --id sess_xxx --actor alice --data-dir ./data
```

Creates a new session attempt referencing its terminal predecessor. The
predecessor's logs, artifacts, and audit records are never overwritten. If the
predecessor was approval-gated, the retry receives a fresh pending approval.

### Get a session

```bash
agents session get --id sess_xxx --data-dir ./data
```

### Read session logs

```bash
# All logs
agents session logs --id sess_xxx --data-dir ./data

# Logs after a specific offset
agents session logs --id sess_xxx --after 42 --data-dir ./data
```

Logs are durable, redacted JSONL chunks with stream attribution (`stdout`/
`stderr`) and monotonic offsets. Redaction covers known secret values and their
encoded variants (base64, URL-safe base64, hex), including across ANSI escape
sequences and chunk boundaries.

### Attach to a tmux session

```bash
agents session attach --id sess_xxx --data-dir ./data
```

Available only for tmux runner sessions. Attaches the local terminal to the
running tmux pane. The session must be in `running` status.

## Approvals

### List approvals for a session

```bash
agents approval list --session sess_xxx --data-dir ./data
```

### Show an approval

```bash
agents approval show --id approval_xxx --data-dir ./data
```

### Decide an approval

```bash
# Approve
agents approval approve --id approval_xxx --actor alice --comment "looks good" --data-dir ./data

# Reject
agents approval reject --id approval_xxx --actor alice --comment "needs fixes" --data-dir ./data

# Feedback (non-blocking)
agents approval feedback --id approval_xxx --actor alice --comment "see comments" --data-dir ./data
```

A `rejected` or `feedback` decision blocks session launch. Only `approved`
permits spawn. The actor defaults to `local` if omitted.

## Artifacts

### List artifacts for a session

```bash
agents artifact list --session sess_xxx --data-dir ./data
```

Artifacts are collected after successful session completion. Each artifact has:
- `name` — relative path within the worktree
- `size_bytes` — bounded (max 10 MiB per file)
- `sha256` — content digest
- `preview` — redacted text preview (max 64 KiB)

Path safety: absolute paths, `..` traversal, symlinks (including parent
component and root replacement) are rejected using `O_NOFOLLOW` descriptor-safe
resolution.

## Audit

### Read audit trail

```bash
agents audit read --project proj_xxx --data-dir ./data
```

Returns all audit events for a project in monotonic sequence order. Each event
includes: sequence, timestamp, actor, action, detail, and optional task/session
scope. The audit ledger is append-only; UPDATE and DELETE are rejected by
database triggers.

## HTTP API Server

```bash
agents serve --addr 127.0.0.1:9191 --data-dir ./data
```

Starts the HTTP REST API. Binds loopback by default. Non-loopback binding logs a
warning (ensure network authorization exists before exposing).

### Example API calls

```bash
# Health check
curl http://127.0.0.1:9191/api/v1/health

# Create a project
curl -X POST http://127.0.0.1:9191/api/v1/projects \
  -H 'Content-Type: application/json' \
  -d '{"name":"test","resource":"/path/to/repo"}'

# Start a session
curl -X POST http://127.0.0.1:9191/api/v1/sessions \
  -H 'Content-Type: application/json' \
  -d '{"task_id":"task_xxx","argv":["echo","hello"]}'

# Stream logs via SSE
curl -N -H 'Accept: text/event-stream' \
  http://127.0.0.1:9191/api/v1/sessions/sess_xxx/logs?after=0
```

Error responses use a generic envelope and never expose secrets, argv, or vault
diagnostics. Unknown JSON fields are rejected. Request bodies are limited to
1 MiB.

## Vault (Secret Management)

Secrets are stored encrypted at rest (AES-256-GCM) in `state/vault.json`. The
vault uses keyed HMAC fingerprints for pre-persistence validation — it never
decrypts secrets during validation, only at spawn time after authorization.

```bash
# Store a secret for a project (the value is read from stdin; it is never
# echoed back, logged, or audited):
printf '%s' "$MY_TOKEN" | agents vault put --data-dir ./data \
  --project proj_xxx --id api-key

# List a project's secret references (scope + id only):
agents vault list --data-dir ./data --project proj_xxx

# Replace the value of an existing secret (fails if the reference is unknown):
printf '%s' "$NEW_TOKEN" | agents vault rotate --data-dir ./data \
  --project proj_xxx --id api-key
```

Management events `secret.stored` / `secret.rotated` are recorded in the audit
trail with reference metadata only. Secret values are injected into sessions
with `--secret NAME=proj_xxx:api-key` at `session start`.

## Container Runner

Sessions can execute inside docker/podman containers (ADR-016):

```yaml
runner:
  type: container         # shell | tmux | container
  timeout: 1h
  container:
    binary: docker       # or podman
    image: ghcr.io/friz-zy/agents-orchestrator-sandbox-min@sha256:1c8f178497d7b2912f2dc1dfb2b7cdfc030a366532b85a0377bcac56510b053b
    mount_target: /workspace
    # optional; bootstrap creates a dedicated data-dir/sandbox-config by default
    # config_dir: /absolute/path/to/sandbox-config
    storage_volume: podman-storage
    network_mode: bridge
    userns_mode: host     # Docker; use keep-id with Podman
    agentapi_port: 3284
    agentapi_host_port: 3284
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
      provider: opencode         # metadata only; no credential is stored
      model: free                # dynamic credentialless free catalog
```

A profile may select a named container image with `container_profile` or use a
validated `container_image` override. The generated `opencode-min` profile is
the default and runs `opencode run`; its provider/model values are non-secret
metadata and do not add an API key.

Exactly one host directory is mounted read-write at `/workspace`: the
provisioned self-contained Git worktree (isolated mode) or the project resource
directory (explicit current mode). The linked source repository's common Git
metadata is never required inside the helper; the `.git` admin/common paths
are materialized inside the mounted worktree. `/sandbox/config` is a separate
read-only config bind and `podman-storage` is the only storage volume. Bridge
mode publishes AgentAPI on loopback only; the explicit host-network fallback
publishes no port. Vault secrets are injected through a temporary 0600 env file
and never appear on the command line. Cancellation stops the container;
restart reconciliation inspects it directly.

The default helper uses the `coder-agentapi` protocol and supports the
OpenCode profiles generated by `agents init`; selected CLI images may expose
additional allowlisted profiles. This is a bounded helper runtime, not a
VM-grade jail or a multi-tenant boundary. Container session timeouts are capped
at 24 hours in the v1 contract.

## AI Provider Gateway (Stage 5.2)

Enable it in config:

```yaml
provider_proxy:
  enabled: true
  providers:
    - name: upstream-a
      base_url: https://api.upstream.example/v1   # https required (loopback http ok)
      credential_ref:
        scope: project:<project_id>               # key lives ONLY in the vault
        id: upstream-key
      models: ["m-1"]
  aliases:
    senior:
      candidates:
        - provider: upstream-a
          model: m-1
```

Issue a client key (plaintext shown exactly once):

```bash
agents proxy keys issue --data-dir ./data --principal opencode --alias senior
agents proxy providers --data-dir ./data     # credential states, no secrets
agents proxy keys list | revoke --id pkey_xxx
```

Point any OpenAI-compatible coding agent (opencode, kilocode, plain curl) at
the daemon:

```bash
export OPENAI_BASE_URL=http://127.0.0.1:9191/v1
export OPENAI_API_KEY=agentsk_<paste-once>
```

Requests authenticate via Bearer key, resolve aliases deterministically with
bounded failover across candidates, and every attempt lands in the audit
ledger as metadata only. Streaming responses are not served yet (Stage 5.3);
clients receive a documented 501 envelope.

## Fast Run (`agents run`)

Fast run resolves your current directory to a project and launches a session
through one configured execution profile — without losing any of the task,
approval, redaction, or audit guarantees:

```bash
# From inside a registered repository (or any directory beneath one):
agents run --data-dir ./data "fix the failing test"

# With an explicit profile or execution mode:
agents run --data-dir ./data --profile sh-current --mode current "run checks"
```

Behavior:
- Discovery uses the physical canonical current directory (not the `PWD`
  environment variable) and picks the longest matching local resource. With no
  match, a **dynamic Git project** rooted at the containing repository or a
  managed **non-Git local_dir project** rooted at the current directory is
  created and audited. Non-Git execution requires an explicit `--mode current`
  (or a profile that pins `current_worktree`); `--isolated` and an omitted mode
  are rejected rather than pretending the directory is Git.
- When `--task` is absent, a durable task is auto-created from the request and
  transitioned to running.
- Profiles come from config (`run.profiles`, `run.default_profile`). A profile
  pins the argv template, runner, optional execution mode, and interactive
  flag. Container profiles select the image before launch and the selected
  profile is retained in the immutable snapshot for retry/reconciliation.
  Unknown or incompatible profiles fail closed.
- The request text becomes the task title/description — it is metadata, never
  an executed command. Execution always goes through the same StartSession
  policy/snapshot/audit path as explicit sessions.

### Continuation (`agents run --continue`)

```bash
agents run --data-dir ./data --continue "summarize what happened"
agents run --data-dir ./data --continue --global "and then"
```

Profiles may omit `runner` to inherit the node default, or pin `shell` /
`tmux` individually (ADR-014). When you run `agents run` without choosing a
profile and exactly one interactive-capable profile exists, it is selected
automatically; ambiguous setups list the candidates and exit.

The newest terminal session of the discovered project (or any project with
`--global`) provides a bounded, already-redacted context tail delivered to the
agent as the final argument, together with your new request. An immutable
bundle links source and successor sessions.

**Important**: the final profile argument is DATA. Do not point continuation
profiles at templates that execute it as code (e.g. `["sh", "-c"]`); choose
prompt-taking commands or echo-style wrappers instead. Size is controlled by
`run.history_tail_limit` (default 16384 bytes, hard cap 65536).

The generated OpenCode profiles use `provider: opencode` and `model: free` as
non-secret metadata. OpenCode's credentialless behavior selects the currently
available free catalog; the exact model list is intentionally not hard-coded.

### CLI-agent profiles (coder/agentapi)

A profile with `agent_type` runs a coding CLI under an external
[coder/agentapi](https://github.com/coder/agentapi) server:

```yaml
run:
  default_profile: claude-current
  profiles:
    claude-current:
      runner: shell
      command: ["claude", "--dangerously-skip-permissions"]
      mode: current_worktree
      agent_type: claude        # upstream alias or "custom"
      agentapi_version: v0.4.2  # required pin; recorded in snapshot/audit
      provider: anthropic       # optional reference metadata (snapshot + audit)
      model: claude-sonnet-4    # optional reference metadata
```

The launch composes `agentapi server --port N --type claude -- <command> …`,
prints the loopback URL (`http://127.0.0.1:N`) plus attach instructions, and
records version/port in the immutable snapshot. All agent output is redacted
like any other session log; approvals still gate the spawn.

## Restart Reconciliation

At startup (`bootstrap.Open`), the system:
1. Verifies audit ledger integrity (hash chain).
2. Reconciles all active (non-terminal) sessions:
   - Running sessions with verified process identity → remains running (audited).
   - Running sessions with dead process → marked `failed` (audited).
   - Retained tmux panes with completion data → terminal state recorded (audited).
   - Queued sessions → attempt start or mark `failed` (audited).

Every reconciliation outcome produces a durable audit event.

## Version

```bash
agents version
# agents v1 (Phase 4)
```
