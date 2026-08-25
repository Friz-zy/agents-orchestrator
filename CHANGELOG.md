# Changelog

All notable completed features for the Agents Orchestrator execution control
plane. Dates are based on the canonical implementation plan
(`plans/005-execution-control-plane-recovery.md`).

## Phase 0 — Contract Freeze and Repository Cleanup

- **ADRs 006–010**: accepted architecture decisions for clean architecture
  boundaries, domain/state model, security threat model, storage/audit
  integrity, and configuration/data-directory v1.
- **Clean break**: all legacy packages, configs, schemas, examples, and ADRs
  001–005 superseded. Archival checkpoint: `23c5c66`.
- **v1 config schema**: single typed YAML contract with strict decode,
  business-rule validation, legacy-key rejection, and reflection-generated JSON
  Schema. Example config generated and validated before write.
- **CLI contracts**: `agents init`, `agents config validate`, `agents schema-gen`,
  `agents version`. Singular `approval` noun. No legacy command aliases.
- **OpenAPI v1 spec**: contract document only (no HTTP transport).
- **CI baseline**: GitHub Actions with non-mutating fmt-check, vet, unit,
  integration, race, schema-check, and hermetic init→validate smoke.
- **Secure data directory**: 0700 directories, 0600 key file (32 bytes
  crypto/rand), no implicit `$HOME` outside bootstrap.

## Phase 1 — New Core and Durable Store

- **Domain model**: Project, Task, Session, Approval, ExecutionSnapshot,
  Artifact, AuditEvent, SecretRef. Immutable value objects with explicit
  validation and version fields.
- **State machines**: Task (triage→ready→running→review→done|blocked|canceled)
  and Session (created→waiting_approval→queued→starting→running→
  succeeded|failed|timed_out|canceled). Invalid transitions rejected by domain.
- **SQLite store**: fresh schema (4 forward-only migrations), foreign keys, WAL,
  busy timeout, immediate write transactions.
- **Optimistic concurrency**: CAS updates via `WHERE id=? AND version=?`. Zero
  affected rows → `ErrVersionConflict`. Proven by 10-way concurrent transition
  tests (exactly 1 succeeds).
- **Append-only audit ledger**: insert-only via `BEFORE UPDATE` and `BEFORE
  DELETE` triggers. SHA-256 hash chain. Monotonic AUTOINCREMENT sequence.
  Transactional coupling: state mutation + audit event commit or roll back
  together.
- **Audit integrity verification**: startup recomputes hash chain; mismatch
  blocks execution.
- **Application use cases**: RegisterProject (canonical URI), CreateTask,
  TransitionTask, CreateSession, CancelSession, RetrySession, GetTask,
  GetSession, ReadAudit, VerifyAudit.
- **CLI commands**: `project register`, `task create/transition/get`,
  `session cancel/retry/get`, `audit read`. All routed exclusively through
  application use cases.

## Phase 2 — Secure Local Execution Vertical Slice

- **Shell runner**: argv-only execution (no shell string evaluation), separate
  process group, timeout enforcement, process-group cancellation. Fixed
  environment allowlist (PATH, LANG, LC_ALL); caller environment values rejected.
  NUL bytes in argv rejected.
- **Git worktree provisioner**: detached worktrees below owned data directory.
  Canonical absolute repositories, branch/ref validation, containment check,
  O_NOFOLLOW root descriptor, ownership marker. Cleanup on completion/cancel.
- **AES-256-GCM vault**: encrypted secret storage with versioned key identifier.
  Secrets resolved only after policy authorization and immediately before spawn.
  Values injected only into child environment; never into worktree files.
- **Keyed-fingerprint validation**: `ValidateNoSecretMaterial` uses HKDF-derived
  HMAC fingerprints computed at `Put` time. Zero AEAD Open calls during
  validation. Covers raw, base64, URL-safe base64, hex variants. Constant-time
  comparison. Work limits (32 refs, 64 KiB candidates, 262 144 windows). Tamper
  detection (manifest MAC). Missing metadata fails closed.
- **Streaming redacted logs**: per-session redactor initialized before output
  collection. ANSI-aware normalization (no secret reconstruction). Chunk-
  boundary safe. Covers raw, base64, URL-base64, hex, multiline. Durable JSONL
  with stream attribution and monotonic offsets.
- **Restart reconciliation**: verifies process identity (not PID alone — uses
  /proc start time). Every active session produces a durable audit outcome:
  remains-running, failed (dead process), or completed (retained tmux pane).
- **Application use cases**: StartSession, StartExisting, CancelSession,
  RetrySession, GetSession, ReadLogs, ReconcileSessions.
- **CLI commands**: `session start`, `session logs`.

## Phase 3 — Approval, Artifacts, and Tmux

- **Single-user approval gate**: protected sessions enter `waiting_approval` and
  never spawn before an authorized `approved` decision. Rejected and feedback
  decisions block launch. Approval-gated snapshots never persist known secrets
  (fingerprint validation before snapshot/approval/audit creation).
- **Retry with fresh approval**: retry of an approval-gated predecessor creates a
  new pending approval; an earlier approval never authorizes a new attempt.
- **Artifact collection**: canonical containment with explicit allowlist. Size
  limit (10 MiB per file). Symlink-safe resolution using `O_NOFOLLOW` on every
  path component including the worktree root. Redacted text preview (max 64 KiB).
  Traversal, absolute paths, and symlink escapes rejected.
- **Tmux runner**: async launch returns after durable running registration.
  Non-blocking session discovery via `session get`. Local terminal attach via
  `session attach`. Completion reconciliation for retained panes. Same
  lifecycle/cancel/log/reconcile contract as shell runner.
- **CLI commands**: `session attach`, `approval list/show/approve/reject/
  feedback`, `artifact list`.

## Phase 4 — Service Transport and Observability

- **HTTP REST API**: thin adapter over application use cases. Loopback binding
  by default (`127.0.0.1:9191`). Endpoints: health, readiness, projects, tasks,
  sessions (start/get/cancel/retry/logs), approvals (get/decide), artifacts,
  audit-events, metrics.
- **SSE log streaming**: `Accept: text/event-stream` triggers Server-Sent Events
  with resume cursor. Polls for new entries every 500ms. Falls back to JSON
  snapshot without SSE header.
- **Structured operational logging**: `log/slog` JSON handler. Logs method, path,
  status, bytes, duration. Excludes prompts, secrets, and raw command
  environment.
- **Request safety**: unknown JSON fields rejected (`DisallowUnknownFields`).
  Request body limit 1 MiB. Error responses use generic envelope — never expose
  argv, environment, secret references, or vault diagnostics.
- **Attach tokens**: short-lived (30s TTL), single-use, session-bound tokens for
  future terminal WebSocket authorization. Token store implemented; WebSocket
  transport itself is deferred.
- **Metrics**: basic in-process counters (requests, errors, uptime) at
  `/api/v1/metrics`.
- **CLI command**: `agents serve`.

## Provider Proxy Epic Stage 5.0 — Contracts (ADR-017)

- Application-owned ports for discovery, invocation, streaming, credential
  resolution, alias routing, usage accounting and session records; adapters
  cannot bypass domain validation or the vault by construction.
- Strict `provider_proxy` config contract: https-only upstreams, vault-backed
  credential refs, ordered alias candidates; plaintext credential fields are
  rejected by the decoder as unknown keys (tested), never by convention.
- Domain taxonomy: sanitized ProxyTerminalError codes and usage records with
  estimate-honesty invariants (unconfirmed cost must be flagged estimated).
- ADR-017 records the embedded-first lifecycle decision, trust/threat model
  summary, retry/failover semantics and retention defaults before any adapter
  implementation (stages 5.1+ follow as gated phases).

## Container Runner — Docker/Podman (ADR-016)

- **`runner.type: container`** with optional `container.binary`
  (docker|podman), required `container.image`, and `container.mount_target`
  (default /workspace); profiles may select it per launch through the
  ADR-014 resolver.
- **External CLI mode, zero SDK dependencies**: the engine binary is invoked
  exactly like tmux/git/agentapi; supply-chain review reduces to the
  operator's image pin (digest form recommended) — no new Go modules.
- **Security posture**: single read-write bind mount of the session
  directory only; vault secrets travel via a 0600 `--env-file` that never
  enters argv/logs/snapshots and is removed after start; cancellation stops
  the container by recorded name; restart reconciliation inspects the
  surviving container directly.
- Lifecycle tests probe the environment first and skip on sandboxes that
  forbid container creation; composition/validation coverage always runs.

## Terminal WebSocket Item Closed (ADR-015)

- ROADMAP P1-2 closed as superseded: the agentapi surface (messages/message/
  events SSE/chat/attach) covers interactive AI CLI workloads; remote raw-
  terminal control for plain shell/tmux has no consumer and stays deferred.
  The attach token store is kept for the local attach path.
- Documented the honest boundary of external-process mode: real agentapi
  conversations persist on agentapi's loopback surface, not through our log
  store; our redaction pipeline covers everything that transits our store.

## API Parity — Lists And Live Log Stream (UI prep)

- New read endpoints: GET /api/v1/projects, GET /api/v1/tasks?project=,
  GET /api/v1/sessions?project=&limit=, GET /api/v1/approvals (pending gates
  across sessions).
- GET /api/v1/sessions/{id}/logs/stream: Server-Sent Events live tail of the
  redacted log store (offset-correct from stream start, terminal end event).
  Prerequisite surface for TUI/web clients.

## RBAC — Role-Scoped Gateway Keys (Phase 5.2 follow-up)

- Client keys gain a role: viewer (read surfaces), operator (invocation),
  admin. Migration v12 backfills operator for existing keys.
- Enforcement lives in the httpapi layer: /v1/chat/completions and
  /v1/mcp/{server}/tools/call require operator rank; read surfaces
  (/v1/models, /v1/usage, mcp tools list) stay viewer-accessible; role
  checks precede resource-existence checks. CLI: `agents proxy keys issue
  --role …`; issuance audit carries the role.
- Ceiling documented: admin-plane authentication over the network remains
  the separately-gated OIDC stage; local CLI/admin trust is unchanged.

## UI Plan — htmx Console And VS Code Extension Analysis (Phase 24)

- docs/UI_PLAN.md: screen-by-screen mapping of KiloCode extension ideas onto
  our API surface, a minimal htmx web-console plan (no npm/js toolchain —
  vendored single-file htmx only), a VS Code extension MVP outline, and the
  auth recommendation (admin key; RBAC enforcement already in httpapi).

## TUI — Bubble Tea Operator Dashboard (Phase 23)

- New binary `agents-tui` (dependency: charmbracelet/bubbletea v1.3.10, MIT,
  checksums verified via sum.golang.org; govulncheck clean): tabs for
  sessions/tasks/pending approvals, log tail of the selected session, session
  cancel and approval decisions — all through existing use cases, so audit
  and CAS semantics are inherited.
- Headless model test drives Update/View against a real bootstrap container.

## Provider Proxy Stage 5.1 Follow-up — OAuth Engine And Any-Provider Model

- **Interactive login flows**: config-driven `oauth_profiles[]` supporting
  RFC 8628 device authorization AND authorization-code + PKCE with a loopback
  redirect listener; tokens land exclusively in the vault namespace
  "oauth:<profile>". Endpoints/client_id come from operator-provided vendor
  docs — no third-party internal client ids are hardcoded.
- **Auto-refresh on upstream auth rejection**: providers bound to an
  oauth_profile refresh once via their profile and retry the same candidate;
  statuses active/login_required/unknown surface in `agents proxy oauth
  status` (audit: started/stored/refresh_failed).
- **Any-provider model support**: `providers[].kind` selects built-in
  OpenAI-compatible templates (openai, openrouter, groq, together, deepseek,
  mistral, xai, ollama, vllm) filling default base URLs; ANY number of
  instances per kind with independent credentials is allowed; live /models
  discovery per provider at GET /api/v1/proxy/admin/providers/{name}/models.
- Architecture reference: sst/opencode + KiloCode data-driven provider tables.

## API Parity — Lists And Live Log Stream (UI prep)

- New read endpoints: GET /api/v1/projects, GET /api/v1/tasks?project=,
  GET /api/v1/sessions?project=&limit=, GET /api/v1/approvals (pending gates
  across sessions).
- GET /api/v1/sessions/{id}/logs/stream: Server-Sent Events live tail of the
  redacted log store (offset-correct from stream start, terminal end event).
  Prerequisite surface for TUI/web clients.

## RBAC — Role-Scoped Gateway Keys (Phase 5.2 follow-up)

- Client keys gain a role: viewer (read surfaces), operator (invocation),
  admin. Migration v12 backfills operator for existing keys.
- Enforcement lives in the httpapi layer: /v1/chat/completions and
  /v1/mcp/{server}/tools/call require operator rank; read surfaces
  (/v1/models, /v1/usage, mcp tools list) stay viewer-accessible; role
  checks precede resource-existence checks. CLI: `agents proxy keys issue
  --role …`; issuance audit carries the role.
- Ceiling documented: admin-plane authentication over the network remains
  the separately-gated OIDC stage; local CLI/admin trust is unchanged.

## UI Plan — htmx Console And VS Code Extension Analysis (Phase 24)

- docs/UI_PLAN.md: screen-by-screen mapping of KiloCode extension ideas onto
  our API surface, a minimal htmx web-console plan (no npm/js toolchain —
  vendored single-file htmx only), a VS Code extension MVP outline, and the
  auth recommendation (admin key; RBAC enforcement already in httpapi).

## TUI — Bubble Tea Operator Dashboard (Phase 23)

- New binary `agents-tui` (dependency: charmbracelet/bubbletea v1.3.10, MIT,
  checksums verified via sum.golang.org; govulncheck clean): tabs for
  sessions/tasks/pending approvals, log tail of the selected session, session
  cancel and approval decisions — all through existing use cases, so audit
  and CAS semantics are inherited.
- Headless model test drives Update/View against a real bootstrap container.

## Provider Proxy Stage 5.1 Follow-up + Any-Provider Model (Phase 20)

- **OAuth engine**: config-driven profiles with RFC 8628 device authorization
  and authorization-code + PKCE against a loopback listener; tokens stored
  exclusively in the vault namespace "oauth:<profile>"; refresh rotation
  persisted; statuses active/login_required/unknown; CLI `agents proxy oauth
  status|login`. Conformance-tested against a fake IdP including pending
  polls and rotated refresh tokens.
- **Auto-refresh on 401**: providers bound to an oauth_profile get ONE token
  refresh + same-candidate retry when the upstream rejects credentials.
- **Any-provider model support** (architecture reference: sst/opencode +
  KiloCode data-driven provider tables): `providers[].kind` templates
  (openai, openrouter, groq, together, deepseek, mistral, xai, ollama, vllm)
  fill default base URLs; ANY number of instances per kind with independent
  credentials is allowed; live /models discovery per provider at
  GET /api/v1/proxy/admin/providers/{name}/models.
- OAuth-aware credential resolver chains vault API keys with interactive
  sessions per provider.

## Provider Proxy — Phase 5.3 Follow-ups Delivered

- **Pricing catalog (OpenRouter)**: stdlib-only fetcher of the public
  /models endpoint with TTL-free explicit refresh, short-name matching for
  vendor-prefixed gateway references, integer nano-USD math; failed refreshes
  retain the previous snapshot.
- **Atomic budget reservations**: proxy_budget_reservations (migration v11)
  make the budget gate see in-flight estimates; Reserve re-evaluates spend +
  reservations inside one transaction, Confirm releases idempotently after
  the usage row lands.
- **Provider-side quotas**: max_tokens_per_min window and max_concurrent
  semaphore per provider with immediate retryable quota rejections enabling
  candidate failover.
- **Circuit breakers + health view**: per-provider open/half-open breakers
  (3-failure threshold, 30s cooldown), GET /api/v1/proxy/admin/providers
  merging credential states with breaker snapshots; manual reset hook.

## Provider Proxy Stage 5.5 — MCP Gateway (epic complete)

- **Static allowlist registry**: `provider_proxy.mcp_servers[]` declares
  approved servers with transport (stdio argv-only process | stateless http),
  optional project binding, and EXPLICIT capability declarations
  (`allowed_tools`; empty = list-only). Dynamic plugin loading stays out of
  scope per threat model.
- **JSON-RPC 2.0 client, stdlib-only**: stdio transport performs the full
  initialize handshake on an argv-only spawned process (process group kill on
  context cancel; process no longer bound to the init timeout — fixed by the
  conformance test); http transport posts single requests with vault-resolved
  Bearer credentials.
- **Client surface** (agentsk_ keys; wildcard keys do NOT cover mcp —
  explicit `mcp/<server>` grants required): GET /v1/mcp/{server}/tools with
  capability filtering applied server-side, POST /v1/mcp/{server}/tools/call
  with positive tool allowlisting; project-scope binding enforced; every call
  audited as metadata (`proxy.mcp_tool_called`).
- New error codes: mcp_server_unknown, mcp_tool_denied,
  mcp_upstream_failure. CLI: `agents proxy mcp list`.

## Provider Proxy Stage 5.4 — Records, Views, Metrics, Runbooks

- **Opt-in content retention** (`provider_proxy.retain_content`): retained
  prompt/response pairs pass a per-record streaming redactor seeded with the
  DISPATCH-TIME provider credential — upstream echoes of the key in any
  encoding or across chunk boundaries are scrubbed before persistence
  (migration v10, unique correlation id). Default stays metadata-only.
- **Visibility APIs**: client view GET /v1/usage (own records only), admin
  aggregate GET /api/v1/proxy/admin/usage, CLI `agents proxy usage`.
- **Opt-in Prometheus exposition** at GET /metrics
  (`provider_proxy.metrics_enabled`): request/failure/token/quota-rejection
  counters and latency aggregates with bounded label cardinality; absent
  from routing unless enabled.
- **docs/RUNBOOKS.md**: procedures for credential expiry, provider outage,
  budget exhaustion, client-key rotation and DB recovery.

## Provider Proxy Stage 5.3 — Streaming, Accounting, Budgets

- **SSE streaming**: POST /v1/chat/completions with stream:true emits
  canonical chat.completion.chunk deltas, a finish_reason=stop frame and
  [DONE]. Any upstream termination without [DONE] — malformed payload,
  transport break, hard abort — surfaces the documented stream_interrupted
  error event followed by [DONE]; no silent replay after the first byte
  (failover happens only while nothing was forwarded).
- **Durable accounting**: every attempt records provider/model/alias/
  principal/status/tokens/latency into append-only proxy_usage (migration
  v9); unpriced attempts carry zero cost with the estimate-honesty flag
  intact. Pricing catalogs and provider-side token-window/concurrency quotas
  are explicit follow-ups.
- **Client budgets**: keys gain budget_nano (0 = unlimited); the gateway
  rejects requests once cumulative recorded spend reaches the cap
  (budget_exhausted terminal). Known ceiling: without per-request price
  estimates there is nothing meaningful to reserve atomically yet — the
  concurrent-first-request overshoot window is documented in code.

## Provider Proxy Stage 5.2 — Client API And Keys

- **Gateway client keys**: `agentsk_…` credentials with verifier-only storage
  (SHA-256), plaintext shown once at `agents proxy keys issue`, scoped by
  alias list / direct "provider/model" grants and optional project binding;
  wildcard covers configured aliases but never grants direct upstream access;
  revocation is audited and immediately effective.
- **OpenAI-compatible endpoints on `agents serve`**: GET /v1/models (scoped
  listing) and POST /v1/chat/completions (non-streaming) with the standard
  wire shape and OpenAI error envelopes — consumable unchanged by coding
  agents such as opencode or kilocode via base_url override + Bearer key
  (the compatibility acceptance for this stage). Streaming arrives with
  Stage 5.3 and answers 501 until then, per the documented matrix.
- **Gateway orchestration**: deterministic alias routing with bounded
  candidate failover before any byte reaches the client, fixed-window
  per-key rate limiting, correlation ids in every sanitized terminal error,
  and metadata-only audit of each attempt (no message content).
- Ingress bound 4 MiB; unknown provider-specific client fields are tolerated
  on the wire while our own config contract stays strict.

## Provider Proxy Stage 5.1 — Registry And OpenAI-Compatible Adapter

- **`internal/adapters/openaicompat`**: stdlib-only adapter implementing
  invocation, SSE streaming and /models discovery against OpenAI-compatible
  upstreams; responses are size-bounded and untrusted — failures classify
  into the stable error taxonomy with sanitized messages (upstream bodies
  never reach errors or logs; credential values proven absent by tests).
- **Provider registry** (application): seeds from validated config, audits
  `proxy.provider_registered` per connection, reports credential lifecycle
  states (configured | unresolvable | disabled — disabled skips vault probes)
  without exposing values; duplicate registration fails closed; dispatch-time
  resolution via the vault-backed resolver.
- **CLI**: `agents proxy providers`; node-level registration events visible
  in `agents audit read` without --project (flag now optional).
- OIDC/device login flows remain deferred per ROADMAP Phase 5.1 wording.

## Provider Proxy: Build Vs Adopt Research (ADR-018)

- Verified licenses/languages/popularity of litellm, new-api, one-api,
  portkey/gateway and glide against GitHub API + LICENSE sources.
- Decision: continue the staged in-house build per ADR-017 invariants
  (vault-only secrets, hash-chain audit, principal/correlation integration,
  redaction pipeline, embedded lifecycle); no mature candidate is an
  importable Go library; sidecars remain an operator-run experimental path
  behind a capability-reviewed port with digest-pinned images.
- Stage 5.1 implementation (openaicompat adapter + provider registry) is
  preserved on the `stage51-openaicompat-wip` branch and resumes next phase.

## Profile Provider/Model References (Fast Run complete)

- `profiles[].provider` / `profiles[].model` — optional reference-token
  metadata (letters/digits/._-/ max 128) recorded in the immutable snapshot
  tool metadata and in the `run.resolved` audit detail, and echoed on launch.
  Closes the last "still planned" item of the ROADMAP Fast Run section.

## Per-Profile Runners (ADR-014)

- **`ports.RunnerResolver`**: bootstrap constructs both local runners (shell +
  tmux); StartSession, cancellation and restart reconciliation resolve the
  runner per session. Profiles may select either runner regardless of the
  node default; retries resolve by the persisted snapshot type and fail closed
  when the named runner is unavailable.
- **Interactive default**: with no explicit profile choice, exactly one
  interactive-capable profile is auto-selected for `agents run`; ambiguity
  lists candidates instead of guessing.
- **Config**: `profiles[].runner` is now optional (inherits `runner.type`);
  explicit non-tmux + interactive stays rejected at config load.
- e2e on a tmux host proves async launch, attach instructions, per-session
  runner recording, and cross-process cancellation.

## Continuation History (`agents run --continue`, ADR-013)

- **Selection**: newest terminal session with readable logs in the discovered
  project; `--global` widens across projects; actionable error otherwise.
  `--continue` rejects `--task` and interactive tmux profiles.
- **Delivery contract**: bounded redacted log tail + request travel as the
  FINAL argv element — recorded immutably in the successor snapshot. Profiles
  must treat that argument as data, not code.
- **Immutable record**: insert-only `history_bundles` table (migration v7)
  with DB triggers rejecting UPDATE/DELETE and a UNIQUE target constraint;
  bounds default 16 KiB / cap 64 KiB via `run.history_tail_limit`.
- **Redaction inherited by construction**: bundles are built only from stored
  redacted logs; e2e proves no plaintext secret reaches successor logs.

## CLI Agent Adapter (coder/agentapi, ADR-012)

- **`agent_type` profiles**: `agents run` launches coding CLIs (claude, codex,
  gemini, aider, goose, opencode, amp, cursor, copilot, q, amazonq, auggie,
  custom) under an external `agentapi server --port N --type T -- <agent>`
  process through the existing argv-only shell runner.
- **Loopback port** allocated per launch and recorded with the pinned
  `agentapi_version` in immutable snapshot tool metadata (migration v6) and
  printed to the operator with attach instructions.
- **Redaction proven by e2e**: vault-injected secrets echoed by the agent are
  `[REDACTED]` in durable logs; process-group cancellation of the composed
  command records `session.canceled`. Tests use a fake agentapi script — no
  real AI CLIs.

## Fast Run CLI (`agents run`)

- **Working-directory discovery**: resolves the current directory to a
  registered project via longest canonical git-resource prefix (ties break on
  the lowest project id); no match inside a git repository creates an audited
  **dynamic project**; outside git, fails with actionable guidance.
- **Auto task creation**: when `--task` is absent, a durable task is created
  from the request and transitioned triage → ready → running.
- **Execution profiles**: strict config block (`run.profiles`,
  `run.default_profile`) pinning argv template, runner, optional ADR-011 mode,
  and interactive flag; missing/unknown/mismatched profiles fail closed. The
  request is appended as the final argv element — metadata, never a shell
  string.
- **`run.resolved` audit event** records project/task/profile/kind per launch;
  execution still crosses the single StartSession policy/snapshot/audit path.
- Deferred with rationale: continuation (`--continue`) and HistoryBundle,
  interactive-by-default selection, per-profile runners.

## Execution Modes (ADR-011)

- **`current_worktree` execution mode**: sessions can run inside the canonical
  project resource directory via `session start --mode current` (aliases:
  `isolated`). No provisioning, no cleanup of the operator's tree; the mode is
  recorded in the immutable snapshot and in audit.
- **Symlink-safe validation** (`WorktreeProvisioner.ValidateDir`): O_NOFOLLOW
  component walk fails closed on missing paths, files, traversal, or swapped
  components before any spawn.
- **Snapshot migration v5**: `execution_mode` column; legacy rows read back as
  isolated worktree.
- Isolated worktree semantics are unchanged and remain the default.

## Vault CLI

- **`agents vault put|rotate`**: store or rotate a project-scoped secret with
  the value supplied on stdin only (single trailing newline stripped). The
  value is never echoed, logged, or audited; secret ids may not contain `:`.
- **`agents vault list`**: project-scoped reference listing (scope + id only).
- **Rotation fails closed** for unknown references so typos cannot create
  material under the rotation verb.
- **Audit events** `secret.stored` / `secret.rotated` carry reference metadata
  only. Known ceiling: the file-backed vault and SQLite audit cannot share one
  transaction; mutation is written first and documented in the use case.
- Vault storage upgraded to a versioned document with an explicit ref index;
  pre-release bare-map vaults still load.

## Security Regression Suite

- 15 cross-phase integration tests covering: exhaustive Task/Session transition
  matrices, CAS concurrent conflict (10 goroutines), audit hash-chain
  verification + insert-only triggers, secret redaction variants (ANSI, chunk
  boundary, encoded), shell argv-only/no-injection/timeout/NUL rejection, vault
  fingerprint zero-decrypt proof, artifact path traversal rejection, retry
  predecessor immutability, config legacy-key rejection, config insecure-default
  rejection.
- All tests pass under `-race`.

## Native Fuzz Targets

- Go native fuzzers with seed corpus for the plan 005 §6 surfaces:
  strict config decoding (`config/v1`), path canonicalization (`pathcanon`),
  artifact allowlist path validation (`artifacts`), and secret redaction
  (`domain`) — batch and chunked streaming variants.
- Fixed a streaming-redactor flush defect found by fuzzing: a complete known-
  secret occurrence could straddle two emissions and leak part of its bytes as
  plain text; flush now replaces every occurrence atomically and retains at
  most `keep` bytes. Regression corpora are locked under `testdata/fuzz`.
- Fixed `cleanRelative` accepting inputs that collapse to blank paths after
  cleaning; validation now runs on the cleaned form.
