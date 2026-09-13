# Architecture

## Overview

Agents Orchestrator is a self-hosted, single-node execution control plane. It
provides durable task management, isolated session execution in git worktrees,
secret protection with keyed-fingerprint validation, append-only audit, and an
HTTP API — all behind clean architecture boundaries.

## Layered Architecture (ADR-006)

```
cmd/agents (CLI)
  └─ internal/bootstrap (explicit dependency composition, no global state)
       ├─ internal/application (use cases: the ONLY layer that mutates state)
       │    └─ internal/domain (pure types, state machines, invariants)
       └─ internal/adapters (concrete implementations)
            ├─ sqlite       — authoritative state store + audit ledger
            ├─ shell         — argv-only process runner with process-group cancel
            ├─ tmux          — async terminal runner with attach
            ├─ vault         — AES-256-GCM encrypted secrets + keyed fingerprints
            ├─ worktree      — git worktree provisioner with O_NOFOLLOW containment
            ├─ logstore      — durable redacted log chunks (JSONL)
            ├─ artifacts     — symlink-safe bounded artifact collection
            ├─ datadir       — secure 0700/0600 filesystem layout
            ├─ httpapi       — thin HTTP REST adapter + SSE + metrics
            ├─ idgen         — UUID-based typed domain identifiers
            └─ pathcanon     — canonical absolute path resolution
       └─ internal/ports (interfaces owned by application, implemented by adapters)
```

**Dependency rule:** dependencies point inward toward `domain`. The domain layer
has no filesystem, SQL, HTTP, or subprocess dependencies. Adapters cannot bypass
domain validation.

## Domain Model (ADR-007)

### Entities

| Entity | Description |
|---|---|
| **Project** | Namespace and resource/policy owner. Has a canonical executable local resource (`git_repo` or managed `local_dir`). |
| **Task** | Durable user work item. Transitions through a state machine. |
| **Session** | One execution attempt for a task. Has an immutable snapshot. |
| **Approval** | Binding gate for a task or session. Blocks spawn until decided. |
| **ExecutionSnapshot** | Immutable input record: argv, env names, secret refs, resource ref, policy. No plaintext secrets. |
| **Artifact** | Metadata for a bounded, validated file reference with redacted preview. |
| **AuditEvent** | Immutable security-relevant fact with monotonic sequence and hash chain. |
| **SecretRef** | Reference only (ID + scope); resolved at spawn time, never persisted as plaintext. |

### Task State Machine

```
triage → ready → running → review → done
                   |          |
                   v          v
                 blocked    canceled

blocked → ready (recoverable)
```

Terminal states: `done`, `canceled`. Same-state transitions are allowed by the
domain; the application layer rejects no-ops to avoid version noise.

### Session State Machine

```
created → waiting_approval → queued → starting → running → succeeded | failed | timed_out
                                  |          |          |
                                  +----------+----------→ canceled
```

Terminal states: `succeeded`, `failed`, `timed_out`, `canceled`. A protected
session (one that entered `waiting_approval`) cannot move to `queued` without an
authorized approval decision. Retry creates a new session attempt referencing its
predecessor; no logs, results, or audit records are overwritten.

## Source of Truth (ADR-009)

- **SQLite** (`db/agents.db`) is authoritative for structured state, optimistic
  versions, sessions, approvals, and audit records.
- **Filesystem** stores only immutable/redacted log chunks, private runtime
  state, encrypted vault, and artifacts under `data_dir`.
- Every execution has an **immutable snapshot**: task inputs, runner type,
  resource ref, secret identifiers, and policy decision. Plaintext secrets never
  enter the snapshot, database, events, or artifacts.

## Audit Integrity (ADR-009)

- State mutation and required audit event commit in **one database transaction**.
  Failure rolls back both.
- Audit records are **insert-only** at both application and database levels:
  `BEFORE UPDATE` and `BEFORE DELETE` triggers abort any modification.
- Event order uses a **monotonic database sequence** (AUTOINCREMENT), not
  wall-clock ordering.
- A **SHA-256 hash chain** links each event to its predecessor. Startup verifies
  the chain; a mismatch blocks new execution until an explicit, audited recovery
  operation is invoked.
- Limitation: the hash chain detects offline modification but is not a substitute
  for filesystem/database access control.

## Security Baseline (ADR-008)

### Default Deny

- No inherited host environment except an explicit allowlist.
- No host `$HOME`, credential directory, Docker socket, SSH agent, or Git
  credential helper mount.
- No relative worktree repository path or unrestricted artifact path.
- Projectless Git launches resolve to an isolated owned worktree; projectless
  non-Git launches use a validated `local_dir` in explicit current-directory
  mode and never masquerade as Git.
- No plaintext secret in config, command line, process title, event, audit
  record, result file, log, diagnostic, or API response.
- No dynamic plugins, downloaded runners, or arbitrary policy code.
- The default container runner is worktree-first: isolated Git sessions use a
  standalone clone with self-contained linked-worktree-style metadata so the
  helper does not need the source repository's common `.git` metadata. Its typed mounts are `/workspace` (read-write),
  `/sandbox/config` (read-only), and the fixed `podman-storage` volume.
- Bridge networking and loopback-only AgentAPI publication are the default;
  host networking is an explicit fallback and the effective network/userns
  contract is persisted and checked on retry. Resource limits, read-only root,
  dropped capabilities, and no-new-privileges make this a bounded helper
  runtime, not a VM-grade jail or multi-tenant boundary.

### Secret Protocol

1. Secret values are stored encrypted at rest (AES-256-GCM) via the vault port.
2. `SecretRef` (ID + scope only) is resolved **after** policy authorization and
   **immediately before** process spawn.
3. Values are injected only into the child process environment; never into
   worktree files.
4. Values and encoded variants (raw, base64, URL-safe base64, hex) are registered
   in a per-session streaming redactor before output collection opens.
5. Redaction applies to live response, durable log, artifact preview, structured
   result, and error messages before persistence.
6. Temporary material is removed on completion/cancel/failure; byte buffers are
   zeroed where practical.
7. Audit records contain only secret ID, scope, session, runner, and decision.

### Keyed Fingerprint Validation

Pre-persistence validation of known-secret material uses **keyed HMAC
fingerprints** computed at `Put` time. `ValidateNoSecretMaterial` never calls
`Resolve`, AEAD Open, or any function that creates plaintext secret bytes.

- `K_fingerprint` and `K_manifest` are derived from the vault root key via
  HKDF-SHA-256 with distinct versioned info strings. Never persisted.
- Each variant gets an HMAC-SHA-256 fingerprint scoped per `SecretRef`.
- A manifest MAC covers ciphertext, nonce, key ID, and fingerprint records.
- Validation scans candidate-field byte windows against fingerprints using
  constant-time comparison, with deterministic work limits (32 SecretRefs, 64 KiB
  candidate bytes, 262 144 windows, 64 MiB HMAC bytes).
- Records lacking fingerprint metadata fail closed; recovery is explicit
  re-entry via `Put`.

## SQLite Schema

Four forward-only migrations applied at startup:

| Version | Scope | Key additions |
|---|---|---|
| v1 | Phase 1 | projects, resources, tasks, sessions, approvals, snapshots, audit (insert-only triggers) |
| v2 | Phase 2 | session runtime (PID, PGID, worktree path), snapshot command/env/base_ref/branch/policy |
| v3 | Phase 2 | session runtime_identity (process start time, not PID alone) |
| v4 | Phase 3 | session runtime_session (tmux handle), snapshot artifact_paths, artifacts table |

## HTTP API (Phase 4)

The HTTP adapter is a thin transport over the same application use cases the CLI
uses. It binds loopback by default (`127.0.0.1:9191`).

| Endpoint | Method | Description |
|---|---|---|
| `/api/v1/health` | GET | Liveness check |
| `/api/v1/readiness` | GET | Readiness check (store open) |
| `/api/v1/projects` | POST | Register a project |
| `/api/v1/tasks` | POST | Create a task |
| `/api/v1/tasks/{id}` | GET | Get a task |
| `/api/v1/tasks/{id}/transitions` | POST | Transition task status |
| `/api/v1/sessions` | POST | Start a session |
| `/api/v1/sessions/{id}` | GET | Get a session |
| `/api/v1/sessions/{id}/cancel` | POST | Cancel a session |
| `/api/v1/sessions/{id}/retry` | POST | Retry a terminal session |
| `/api/v1/sessions/{id}/logs` | GET | Read logs (JSON or SSE with `Accept: text/event-stream`) |
| `/api/v1/sessions/{id}/artifacts` | GET | List artifacts |
| `/api/v1/approvals/{id}` | GET | Get an approval |
| `/api/v1/approvals/{id}/decision` | POST | Decide an approval |
| `/api/v1/audit-events` | GET | List audit events (requires `?project_id=`) |
| `/api/v1/metrics` | GET | Basic metrics snapshot |

Error responses use a generic `{\"error\":\"...\"}` envelope that never includes
argv, environment, secret references, or vault diagnostics. Unknown JSON fields
are rejected. Request bodies are limited to 1 MiB.

## CI Pipeline

GitHub Actions (`.github/workflows/ci.yml`) runs on every push/PR to main:

1. `fmt-check` — non-mutating gofmt verification
2. `vet` — `go vet ./...`
3. `test-unit` — `go test ./internal/...`
4. `test-integration` — integration-tagged tests
5. `race` — `go test -race ./...`
6. `schema-check` — generated JSON Schema is current
7. `smoke` — build binary, run `init → config validate` in a fresh temp dir
