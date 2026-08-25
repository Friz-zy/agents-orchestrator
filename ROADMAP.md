# Roadmap

Planned but unimplemented features. These are explicit deferrals from plan 005
§8 and Phase 5+, not broken or missing functionality.

## High Priority

### Fast Run CLI and Continuation History

Add a Codex-style fast entry point that makes the current directory the natural
starting context while preserving project/session/audit/security boundaries.

**Implemented (2026-08-24, plans/006 Фаза 5):** `agents run <request>` with
current-path discovery, longest-prefix resource matching, dynamic projects,
auto task creation, config-defined execution profiles (`run.profiles`), and
both execution modes through ADR-011. See docs/USER_GUIDE.md §Fast Run.

**Implemented additionally (2026-08-24):** continuation with imported
redacted history (`--continue`, ADR-013); per-profile runners with
interactive-by-default selection (ADR-014); provider/model profile references
recorded in snapshots and audit.

The Fast Run feature set described above is fully implemented.

#### Product behavior to implement

```bash
# Interactive is the default
agents run "исправь падающий тест"

# Explicitly disable interactive mode
agents run --non-interactive "запусти проверку"

# Use an isolated worktree instead of the current worktree
agents run --isolated "реализуй endpoint"

# Continue in a new session with imported redacted history
agents run --continue
agents run --continue --global
```

#### Ordered implementation steps

1. **Contracts and ADR**
   - Add an ADR for fast-run resolution, execution-mode selection,
     dynamic-project lifecycle, profile selection, continuation compatibility,
     HistoryBundle retention, and rollback behavior.
   - Extend the domain with an immutable `HistoryBundle`/handoff record linked
     to the new session and source session IDs. It must contain source
     references, user request/task context, redacted bounded log summary/tail,
     and artifact metadata only.
   - Prohibit plaintext secrets, raw argv, raw environment, vault ciphertext,
     and unredacted logs in HistoryBundle, audit details, CLI output, and API
     responses.

2. **CLI surface**
   - Implement `agents run <request> [--task ID] [--isolated]
     [--non-interactive]`.
   - Implement `agents run --continue [--global] [--non-interactive]
     [--isolated]`.
   - Interactive mode is the default. `--non-interactive` is the explicit opt-out.
   - Return session ID, selected project/task/profile, execution mode, and safe
     attach/log instructions before an interactive session blocks.

3. **Current-path project discovery and dynamic projects**
   - Canonicalize current directory and discover git root/origin without treating
     origin as an execution path.
   - Find resources containing current path. Choose the longest matching
     canonical path; break equal-length ties in stable ID order. Do not silently
     attach the directory to every matching project.
   - If no project matches, create a dynamic project/resource. Local canonical
     path remains source of truth; git origin is optional metadata only.
   - Add dynamic-project lifecycle metadata, naming, retention/cleanup policy,
     and audit events for discovery/creation/selection.

4. **Execution profile configuration**
   - Add strict schema-first configuration for named execution profiles:
     CLI adapter, provider/model reference, runner, interactive capability,
     continuation capability, timeout, approval policy, and allowed SecretRefs.
   - Resolve the profile deterministically from project/path/default policy.
   - Validate profile and all fallible launch metadata before secret resolution.

5. **Task auto-creation and execution modes**
   - When `--task` is absent, create a durable task from the request, preserve
     the original request as redacted user input, and transition it through the
     documented launch state.
   - Add immutable snapshot/audit fields for `current_worktree` versus
     `isolated_worktree` mode.
   - Default to current worktree. `--isolated` provisions the existing owned git
     worktree flow and is rejected outside a supported git repository.

6. **Continuation and history import**
   - Select source session in order: current-path project resource, same project,
     then only with `--global` the last compatible session for the actor.
   - Always create a new session with `predecessor_id`; never mutate source
     snapshot/logs/approval/audit.
   - Build HistoryBundle only from redacted bounded source data before
     persistence. Configure size and retention limits; record source references
     and truncation in audit.
   - Deliver the same redacted bundle to the configured agent adapter and to the
     user through CLI/HTTP inspection.
   - Require a fresh pending approval for protected continuation; prior approval
     can never authorize a new attempt.

7. **Interactive/PTY behavior**
   - Define profile capability for interactive shell/tmux/CLI adapters.
   - Default `agents run` to an interactive-capable profile; return a clear
     error when no such profile exists instead of silently falling back.
   - Ensure `--non-interactive` selects only an explicitly compatible profile.
   - Keep local tmux attach semantics; future WebSocket attach remains governed
     by single-use session-bound tokens and authorization.

8. **Security and quality gates**
   - Test nested/overlapping path resolution, equal-path ties, git/non-git
     dynamic project creation, origin metadata, and current versus isolated mode.
   - Test auto-task creation, profile resolution, interactive default,
     `--non-interactive`, and all failure paths before spawn.
   - Test continuation source ordering, compatibility rejection, new-session
     predecessor linkage, fresh approval, HistoryBundle bounds, redaction,
     retention, and actor/project authorization boundaries.
   - Prove no plaintext secret/raw environment/unredacted log reaches dynamic
     project state, task, snapshot, history bundle, audit, logs, CLI, or HTTP.

### CLI Agent Adapter (coder/agentapi)

**Implemented (2026-08-24, plans/006 Фаза 6, ADR-012):** `agents run` with an
`agent_type` profile launches Claude Code, Codex, Gemini, Aider, Goose, Amp,
Cursor CLI and others under an external `agentapi server` process through the
argv-only shell runner; loopback port + pinned version land in snapshot tool
metadata; conversation output is redacted like any other session log.
Embedding agentapi as a library remains deferred until a capability review.

### AI Provider Proxy and MCP Gateway (Phase 5)

Provide a self-hosted AI gateway, comparable in role to OpenRouter or Kilo Code,
that centralizes provider credentials, compatible model APIs, routing, accounting,
and safe session records. It must run both as a standalone service and as an
optional component of the `agents` daemon. The MCP gateway shares the same
identity, policy, audit, and secret boundaries, but is delivered after the
provider-proxy core is usable.

**Stage status:** Phase 5.0 contracts/safety baseline delivered on
2026-08-24 ([ADR-017](docs/adr/017-provider-proxy-stage0-contracts.md)):
ports, strict config contract (no credential fields possible), normalized
error/usage taxonomy with invariants, trust-model summary. Stages 5.1+
follow as separately gated phases.

**Stage status update (2026-08-24):** Phase 5.1 delivered — provider
registry (credential lifecycle states, audited registration,
vault-backed dispatch resolution), stdlib-only OpenAI-compatible adapter
(invoke/stream/discover, sanitized taxonomy classification), and the
`agents proxy providers` administrative surface. **Phase 5.2 delivered** —
/v1/models + non-streaming /v1/chat/completions behind scoped agentsk_
client keys (verifier-only storage, once-shown plaintext, audited
issue/revoke), alias-scoped authorization, per-key rate limiting, OpenAI
error envelopes. **Phase 5.3 delivered** — SSE streaming in canonical chunk
format with the interrupted-stream contract, append-only usage accounting
and client spend budgets. **Follow-ups delivered (2026-08-24):** OpenRouter-sourced pricing catalog
with atomic budget reservations, provider-side token-window/concurrency
quotas, circuit breakers with an operator health view
(/api/v1/proxy/admin/providers), and runbook reset hooks. **Phase 5.1 follow-up delivered (2026-08-24): OAuth engine** — device-flow
and code+PKCE interactive logins with vault-only token storage, auto-refresh
on upstream auth rejections, and kind-based provider templates enabling any
number of instances of any OpenAI-compatible vendor (architecture reference:
sst/opencode + KiloCode provider tables). Phase 5.1 follow-up delivered the same day: OAuth engine (device + code/
PKCE browser flows, vault-only token storage, auto-refresh on 401) and
any-provider support via kind templates with N instances each and live
model discovery. The Provider Proxy epic now includes ALL Phase 5.0–5.5
stages plus their follow-ups. RBAC delivered alongside: role-scoped gateway
keys (viewer/operator/admin) with httpapi enforcement and matrix tests;
networked multi-user admin plane (OIDC AuthN + full tenancy) remains a
separately-gated stage. UI track planned: htmx web console + VS Code
extension MVP (docs/UI_PLAN.md, no npm toolchain per product constraint). Remaining deferrals: cost reconciliation
against async provider reports; dynamic MCP plugin loading stays out of
scope by threat model.

**Build-vs-adopt decision (2026-08-24,
[ADR-018](docs/adr/018-proxy-build-vs-adopt.md)):** evaluated litellm (MIT),
new-api (AGPL-3.0), one-api (MIT), portkey/gateway (MIT), glide (Apache-2.0)
— verified licenses/stars via GitHub API and LICENSE files. None satisfies
our vault-only secrets, hash-chain audit, principal integration, redaction
pipeline and embedded lifecycle invariants; none is an importable Go
library. Decision: continue the staged build; sidecars remain an allowed
operator-run experimental upstream behind a capability-reviewed port with
digest-pinned images.

#### Product boundary and rollout

1. **Phase 5.0 — contracts and safety baseline**
   - Define application-owned ports for provider discovery, model invocation,
     streaming, credential resolution, usage accounting, routing, and session
     records; adapters must not bypass domain validation or the vault.
   - Define strict, schema-first configuration for provider connections, their
     optional model allowlists, aliases, ordered fallback candidates, client
     credentials, quotas, retention, and metrics exposure. Reject unknown
     fields and plaintext credentials.
   - Persist provider API keys, refresh tokens, and OIDC-derived credentials as
     scoped `SecretRef` values in `ports.SecretVault`; never place them in
     configuration, request bodies, snapshots, logs, audit detail, or metrics.
   - Specify the trust model and threat model before implementation: a gateway
     client is distinct from an administrator; provider credentials are never
     disclosed to clients; provider responses and plugin/MCP payloads are
     untrusted; raw unredacted archival remains disabled by default.
   - Record an ADR for standalone versus embedded lifecycle, data ownership,
     compatible API versions, retry/failover semantics, and retention defaults.

2. **Phase 5.1 — provider registry and credential lifecycle**
   - Support explicitly configured upstream providers with API-key credentials
     and optional configured model lists. A model list is a policy/UX allowlist,
     not an assurance that the upstream provider currently offers the model.
   - Add provider adapters incrementally, beginning with OpenAI-compatible
     request/streaming APIs. Provider-specific adapters follow only where their
     authentication or protocol cannot be represented safely by that contract.
   - Support operator-initiated OIDC/device/browser login flows and renewable
     token storage for approved integrations such as Codex and Claude Code.
     Do not emulate, scrape, or reuse interactive credentials outside each
     provider's supported authorization method and terms.
   - Expose credential status (configured, expired, refresh required, disabled)
     without exposing secret values, token claims, or provider error bodies.
   - Audit provider creation, credential replacement/rotation, login completion,
     routing-policy changes, and admin access.

3. **Phase 5.2 — compatible client API and client access control**
   - Serve versioned, documented OpenAI-compatible discovery and inference
     endpoints, including `/v1/models` and supported chat/responses-style
     streaming endpoints. Publish an explicit compatibility matrix rather than
     claiming universal provider compatibility.
   - Let administrators issue, revoke, rotate, and scope gateway client API
     keys. Store only verifier material; show a plaintext key once at creation.
     Bind each key to a client principal, allowed aliases/models, project scope,
     rate limits, concurrency limits, and token/cost budgets.
   - Authenticate every request before model routing; authorize model aliases
     and requested features; apply bounded request and response sizes, deadlines,
     cancellation propagation, and per-client rate/concurrency enforcement.
   - Keep the standalone service independently configurable and runnable. In
     embedded mode, reuse daemon bootstrap, data directory, vault, SQLite,
     audit, and lifecycle wiring without requiring an HTTP round trip.

4. **Phase 5.3 — aliases, routing, accounting, and resilient execution**
   - Allow aliases such as `senior` to map to an ordered list of provider/model
     candidates. A candidate can name the same underlying model through multiple
     providers or different equivalent models selected by the administrator.
   - Resolve aliases deterministically: authorize the alias, select the first
     healthy candidate within provider and client policy, then record the
     selected provider/model and routing reason. Never silently route a request
     to a model outside the alias policy.
   - Track request, input, output, cached/reasoning tokens when reported,
     estimated versus provider-confirmed cost, latency, status, provider/model,
     alias, client, and session correlation. Mark estimates explicitly and
     reconcile them when authoritative provider usage arrives.
   - Enforce provider-level and client-level requests-per-window, tokens-per-
     window, concurrent-request, and spend-budget limits before dispatch;
     reserve budget atomically and release/reconcile it on completion.
   - On a retryable pre-response failure, provider overload, authentication
     expiry that can be refreshed, or configured quota/rate-limit rejection,
     retry under a bounded policy and proceed through remaining candidates.
     Preserve the client request ID and record each attempt. Never replay an
     already-visible streaming response as though it were seamless: once bytes
     have reached the client, return a documented interrupted-stream error with
     correlation ID unless the compatible protocol supports an explicit resumable
     continuation.
   - Return a sanitized terminal error only after all eligible candidates and
     bounded retries are exhausted; include no upstream secrets or raw provider
     diagnostics.

5. **Phase 5.4 — secure records, visibility, and operations**
   - Store durable, access-controlled request/session metadata and redacted
     message/log records with retention and deletion policies. Reuse the
     streaming secret redactor for known gateway and provider credentials,
     including encoded forms and chunk boundaries; validate data before durable
     persistence.
   - Make full prompt/response retention opt-in and configurable per scope.
     The default retains the minimal redacted metadata needed for audit,
     accounting, diagnostics, and client-visible history; administrators can
     disable content retention entirely.
   - Provide administrator views/API for provider health, credential state,
     quotas, routing decisions, errors, costs, and aggregate usage. Provide
     client views/API only for that client's keys, sessions, requests, usage,
     limits, and redacted history.
   - Export opt-in Prometheus metrics at `/metrics` (separate from the existing
     `/api/v1/metrics` snapshot), with no labels containing API keys, prompts,
     session text, or high-cardinality request IDs. Include request totals,
     failures, latency, retries/failovers, token/cost counters, quota rejections,
     and provider health.
   - Add health/readiness endpoints, bounded queues/backpressure, circuit
     breakers, provider health checks, structured redacted diagnostics, and
     operational runbooks for credential expiry, provider outage, budget
     exhaustion, database recovery, and key rotation.

6. **Phase 5.5 — MCP gateway integration**
   - Proxy approved project-scoped MCP servers through the same client identity,
     authorization, vault, audit, rate-limit, logging, and observability model.
   - Start with a static allowlist and explicit capability declarations. Dynamic
     plugin loading, downloaded plugins, and arbitrary policy code remain out of
     scope until separately threat-modeled and capability-reviewed.

#### Delivery gates

- **Architecture/security gate:** approved ADR, threat model, configuration
  schema, API compatibility matrix, data-retention policy, and migration/rollback
  plan before storing provider or client state.
- **Provider conformance gate:** contract tests for discovery, non-streaming and
  streaming requests, cancellation, normalized errors, token usage, credential
  refresh, and retry classification for every adapter.
- **Isolation gate:** tests prove that clients cannot access another client's
  keys, history, limits, prompts, usage, or aliases; no plaintext secret reaches
  configuration, persistence, audit, logs, errors, or metrics.
- **Routing gate:** deterministic alias ordering, quota reservation/reconciliation,
  circuit-breaker behavior, failover boundaries, and terminal exhaustion errors
  are covered by unit and integration tests.
- **Operational gate:** standalone and embedded deployments pass the same
  compatibility, migration, restart-recovery, retention, and Prometheus scrape
  tests; load tests establish safe initial queue, timeout, and concurrency
  defaults before general availability.

### Terminal WebSocket Transport — CLOSED (superseded)

Closed on 2026-08-24 by [ADR-015](docs/adr/015-websocket-superseded-by-agentapi.md):
for AI CLI sessions the external agentapi surface already provides
observe+control (GET /messages, POST /message, GET /events SSE, built-in
chat UI, `agentapi attach`), making a proprietary WS layer redundant. For raw
shell/tmux sessions remote terminal control stays an explicit deferral with
no current consumer; local attach and log polling cover the MVP needs. The
attach token store remains in place for the local attach path and as the
extension point should this ever be revisited.

### External Secret Backends

The vault currently uses local AES-256-GCM file encryption. Future backends:

- HashiCorp Vault
- AWS Secrets Manager
- Kubernetes secrets
- Environment-provided secrets

All through the same `ports.SecretVault` interface; no change to application
logic.

## Medium Priority

### Docker Runner (Phase 5)

**Implemented (2026-08-24, ADR-016, renamed "container runner"):** sessions
execute inside docker/podman containers driven through the engine CLI — zero
SDK dependencies. Single read-write bind mount of the session directory,
secrets via 0600 env-file (never argv), name-keyed cancellation and
reconciliation. The hardening items below remain as follow-ups:

- Read-only root filesystem mounts.
- Non-root default user.
- Dropped Linux capabilities.
- Resource limits (CPU, memory, PIDs).
- Network policy (none by default; explicit allowlist).

### Workflow DAG Model (Phase 5)

- Reuses the completed session lifecycle (provision, launch, collect, complete).
- Inherits approval/retry/audit semantics.
- Ordered step graph, not a generic scheduler.

### Project Roles and OIDC/RBAC (Phase 5)

- Required before multi-user server deployment.
- Object-level authorization on projects, tasks, sessions.
- OIDC/SSO integration for identity.
- Rate limiting on fingerprint validation (membership-oracle mitigation).

### PM Integration (Phase 5)

- Typed API/webhooks to project management systems.
- PM layer receives summaries and references only — never secret/runtime
  internals.

## Lower Priority

### Kubernetes and Scion Runners (Phase 5+)

- Kubernetes pod-based execution with namespace isolation.
- Scion network-isolated execution.
- Both through the `ports.Runner` interface.

### Schedules and Cron

- Scheduled session execution.
- Requires audit, retry, and approval semantics identical to manual sessions.

### Raw Log Archival

- MVP does not store raw (un-redacted) logs.
- If added: requires explicit operator configuration, distinct encryption/access
  controls, and retention policy.

### Browser UI

- Terminal iframe for tmux attach.
- Session dashboard.
- Requires the WebSocket transport and explicit attach authorization first.

### SIEM Export

- Export audit events to external SIEM systems.
- Requires structured export format and retention policy.

## Fuzzing

Plan 005 §6 calls for fuzz testing of:

- Config parsing
- Path normalization
- Result/artifact decoding

Go's native fuzzer (`go test -fuzz`) can be applied to these areas. Not yet
implemented.
