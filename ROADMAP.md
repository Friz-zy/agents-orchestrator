# Roadmap

Planned but unimplemented features. These are explicit deferrals from plan 005
§8 and Phase 5+, not broken or missing functionality.

## Workspace Control Plane Initiative (Coder-like self-hosted control plane)

**Priority:** High; phased, security-gated initiative. **Status:** Planned; no
implementation status is implied below.

### Baseline and boundary

- **Current baseline:** a local, single-node server with durable tasks/sessions,
  SQLite state, approvals, redacted logs, audit, worktrees, shell/tmux runners,
  and a partial container runner. The container runner is not multi-tenant-safe
  and is not yet a hardened workspace platform.
- Existing AI provider gateway and static MCP support are reusable building
  blocks, not a Workspace Control Plane. Existing identity, tenancy, desired
  state, workspace access, and reconciliation contracts remain to be defined.
- **Boundary:** this initiative owns authenticated multi-tenant workspace
  lifecycle, workspace access, runtime reconciliation, and operations. It does
  not replace the task/session control plane, provider APIs, or an external
  Kubernetes control plane.

### Phased plan

#### Phase 0 — Architecture and security gates

- [Executor: Staff Platform Architect] Record the target context/container
  boundary, trust model, tenancy model, failure modes, and API/data ownership.
- [Executor: Staff Security Engineer] Define threat model, isolation invariants,
  secret handling, audit requirements, abuse limits, and security test plan.
- [Executor: Senior Backend Engineer] Freeze versioned contracts for identity,
  workspace lifecycle, desired/observed state, runtime adapters, access proxy,
  and migrations/rollback; reject unsupported fields by default.
- **Gate:** approved architecture/security review, ADR set, schema/API contract,
  migration and rollback plan, and evidence criteria before multi-user state or
  runtime credentials are persisted.

#### Phase 1 — Identity, OIDC, RBAC, and tenancy

- [Executor: Senior Identity Engineer] Implement OIDC authentication with
  validated issuer/audience/claims and safe session lifecycle.
- [Executor: Senior Backend Engineer] Add tenant, user, membership, role, and
  project/workspace authorization boundaries; enforce object-level checks on
  every read, mutation, log, artifact, secret, and proxy operation.
- [Executor: Senior Security Engineer] Add deny-by-default role/policy tests,
  tenant isolation tests, rate limits, audit events, and membership-oracle
  protections.
- **Dependency:** Phase 0 contracts; reuse existing project-scoped audit and
  SecretRef model. **Gate:** cross-tenant access is denied by tests and all
  authenticated mutations are attributable to an actor.

#### Phase 2 — Workspace, Template, desired/observed state, and persistence

- [Executor: Senior Domain Engineer] Define Workspace and Template entities,
  immutable template revisions, lifecycle states, ownership, quotas, and
  workspace-to-project/task/session links.
- [Executor: Staff Platform Architect] Specify the versioned Template contract
  (contract only; not a current implementation): `apiVersion`, template
  metadata, runtime/backend, immutable image reference, resource limits,
  repository/ref, IDE and agent declarations, allowed `SecretRef`s, network
  egress policy, persistence, and TTL. Validate references and policy before
  persistence; permit only safe, bounded parameter substitution; allow
  inheritance only when explicitly policy-controlled; reject privileged or
  unknown fields by default.
- [Executor: Senior Backend Engineer] Persist desired state separately from
  observed state with optimistic versions, status conditions, event history,
  and crash/restart recovery semantics.
- [Executor: Senior Data Engineer] Add forward-only migrations, indexes,
  retention rules, and redaction/secret-reference validation before durable
  persistence.
- **Dependency:** Phase 1 tenancy and Phase 0 schema gate. **Gate:** state
  transitions are idempotent, auditable, tenant-scoped, and recoverable.

#### Phase 3 — Reconciler and provisioner contract

- [Executor: Staff Platform Engineer] Define idempotent reconcile semantics,
  ownership/finalizers, retry/backoff, cancellation, drift detection, and
  desired-to-observed condition reporting.
- [Executor: Senior Backend Engineer] Define the provisioner contract for
  create/update/delete/status/logs/exec-capabilities, bounded timeouts, and
  sanitized errors; add a fake adapter and contract tests.
- [Executor: Senior Reliability Engineer] Specify leader/single-worker
  behavior, restart recovery, concurrency limits, and metrics/runbook signals.
- **Dependency:** Phase 2 state model. **Gate:** repeated reconciliation cannot
  duplicate resources or cross tenant boundaries; crash and retry tests pass.

#### Phase 4 — Hardened single-backend vertical slice

- **Approved backend for this slice:** Docker Engine through the existing
  container-runner boundary. Kubernetes is not part of this phase; Podman
  compatibility is not an acceptance claim for the slice.
- [Executor: Senior Runtime Engineer] Harden the Docker path with non-root or
  rootless/user-namespace execution where applicable, read-only root filesystem
  where compatible, dropped capabilities, restricted seccomp/AppArmor or an
  equivalent profile, CPU/memory/PID limits, ephemeral-storage and process
  limits, controlled workspace-scoped mounts only, and network deny-by-default
  policy.
- [Executor: Staff Security Engineer] Make the sandbox invariants explicit:
  privileged mode, host PID/IPC/network namespaces, host devices, host mounts,
  Docker/Podman sockets, and equivalent container-engine authority are
  prohibited. Workload/service-account identity must be narrowly scoped and
  cannot grant host, engine, or cross-workspace authority; only signed,
  digest-pinned images may pass the image policy.
- [Executor: Senior Backend Engineer] Connect Workspace desired state to the
  Docker provisioner and persist observed container identity/status, logs,
  bounded artifacts, cleanup, and audit correlation.
- [Executor: Senior Runtime Engineer] Define the approved workspace image or
  image contract and bootstrap flow: the image must provide the workspace
  agent, git/project tooling, code-server, and Kilo/OpenCode as declared
  components; bootstrap must checkout the declared repository/ref and expose
  health/readiness probes. Define image build, signing, digest, and provenance
  policy. These are roadmap requirements, not claims that the current image,
  bootstrap, probes, or signing pipeline are implemented now.
- [Executor: Staff Security Engineer] Review image provenance/digest policy,
  host-socket exposure, filesystem containment, resource exhaustion, and escape
  tests before enabling server-mode workspaces. These controls are roadmap
  requirements and release gates, not claims that the current runner already
  implements them.
- **Dependency:** Phases 0–3. **Gate:** one end-to-end tenant-scoped
  create/reconcile/use/stop/cleanup path with isolation and restart evidence.

#### Phase 5 — Authenticated workspace access proxy

- **Protocol decision:** the initial protocol is authenticated HTTP(S) reverse
  proxying to workspace services. Generic TCP, SSH, and terminal/PTY protocols
  are not included silently; any raw terminal transport requires a separate
  design and security gate.
- [Executor: Senior Platform Engineer] Define the workspace service/port model:
  immutable template revisions declare the allowed services and their target
  ports/protocol metadata; allocation is explicit, bounded, tenant-scoped, and
  rejects collisions rather than guessing or reusing another workspace's
  allocation. Make code-server the first concrete HTTP(S) service/access
  target, including readiness verification and an authenticated browser route,
  while keeping generic services explicitly declared and allowlisted. Arbitrary
  ports remain declaration- and allowlist-only; undeclared services, ports, and
  protocols are unreachable.
- [Executor: Senior Backend Engineer] Record service and port ownership as
  workspace-scoped state, issue routes only for live owned services, and revoke
  route credentials and mappings on stop, delete, failed finalization, and
  ownership/authorization change. Cleanup must release allocations and remove
  stale routes idempotently, including after restart and orphan recovery.
- [Executor: Senior Network Engineer] Bind proxy routes to actor, tenant,
  workspace, and service identity; enforce authorization on every request,
  bounded headers/body/timeouts, protocol parsing and header/body size limits,
  safe upstream lifecycle handling, and the exposure allowlist.
- [Executor: Senior Security Engineer] Add short-lived access tokens/session
  binding, origin/CSRF policy as applicable, redacted access audit, and denial
  tests for stale, cross-tenant, cross-workspace, unauthorized service/port,
  stopped, and deleted workspace routes. Tests must also prove revoked routes
  cannot be replayed, allocations cannot collide or cross ownership
  boundaries, and cleanup removes routes after stop/delete.
- **Dependency:** Phase 1 identity and Phase 4 observed endpoints. **Gate:** an
  authenticated user can reach only an authorized live workspace service over
  the selected HTTP protocol, with revocation and cleanup verified.

#### Phase 6 — Persistence, TTL, cleanup, snapshots, and operations

- [Executor: Senior Backend Engineer] Add explicit TTL/idle policies, deletion
  finalization, orphan cleanup, bounded snapshot/restore semantics, and
  idempotent retries without data loss.
- [Executor: Senior SRE] Add readiness/health, metrics, alerts, backups,
  recovery/upgrade runbooks, quota enforcement, and operator workflows for
  stuck reconciles and leaked runtimes.
- [Executor: Senior Security Engineer] Validate retention, snapshot encryption,
  tenant-scoped restore authorization, and no-secret/no-raw-log guarantees.
- **Dependency:** Phases 2–5. **Gate:** restart, expiry, deletion, backup/restore,
  and orphan-recovery exercises meet documented RTO/RPO assumptions.

#### Phase 7 — AI gateway and MCP integration

- [Executor: Senior AI Platform Engineer] Bind existing provider-gateway
  credentials, model policy, usage, and audit to workspace identity and tenant;
  never expose provider secrets to a workspace.
- [Executor: Senior AI Platform Engineer] Implement the AI gateway virtual-key
  lifecycle for workspace agent use: create a short-lived virtual key at agent/
  workspace operation start; bind it to tenant, project, workspace, declared
  agent, and allowed aliases/models; enforce per-workspace, per-user, and
  per-project budget, rate, and concurrency limits; inject it only as a runtime
  secret, never into the image, template, logs, status, or audit; revoke it on
  agent stop/cancel, workspace stop/delete, authorization change, or expiration;
  audit issuance, use, and revocation without plaintext; and reconcile usage and
  cost to the workspace and actor. The existing provider gateway is reusable,
  but its current client keys are not yet this workspace-scoped capability.
- [Executor: Senior MCP Engineer] Reuse the static MCP allowlist only through
  workspace-scoped identity, capability declarations, vault access, rate
  limits, and audit; dynamic plugin loading remains excluded.
- [Executor: Senior AI Platform Engineer] Add a workspace-scoped agent
  orchestration operation equivalent to `POST /workspaces/:id/agents` for
  declared Kilo/OpenCode agents only. Launch through the existing
  session/task machinery or workspace agent, recording prompt metadata and mode
  safely, correlating audit and usage, and enforcing actor/workspace policy;
  do not reimplement agent logic. Provide status and cancellation operations.
  Retain no secrets or raw prompts; store only bounded, redacted metadata and
  references needed for audit/usage correlation.
- [Executor: Senior Security Engineer] Test prompt/tool payload boundaries,
  confused-deputy cases, egress policy, redaction, and cross-workspace access.
- **Dependency:** Phases 1, 5, and 6 plus existing provider proxy/static MCP
  contracts and the workspace-scoped virtual-key lifecycle. **Gate:** AI/MCP
  calls are attributable to the workspace actor; virtual-key issuance, runtime
  injection, limits, revocation, non-plaintext audit, and usage/cost
  reconciliation are verified; and calls cannot widen workspace, tenant,
  secret, or runtime authority.

#### Phase 8 — Kubernetes adapter and platform operations

- [Executor: Staff Kubernetes Engineer] Implement Kubernetes as a separate
  provisioner adapter with namespace/pod/job isolation, resource policy,
  network policy, service identity, and capability contract parity.
- [Executor: Senior SRE] Add cluster credentials as scoped SecretRefs, rollout,
  upgrade, capacity, failure, and multi-cluster operational runbooks.
- [Executor: Staff Security Engineer] Complete cluster threat model and
  admission/policy review before enabling the adapter for any tenant.
- **Dependency:** stable Phase 3 contract and evidence from Phases 4–6. **Gate:**
  Kubernetes is optional and cannot weaken the Docker slice's isolation rules.

#### Later — VM runtimes, collaboration, and advanced IDEs

- [Executor: Staff Platform Architect] Define VM/microVM runtime boundary only
  after the adapter contract and operational evidence are stable.
- [Executor: Senior Collaboration Engineer] Design shared workspace membership,
  presence, handoff, and conflict semantics as a separately gated capability.
- [Executor: Senior IDE/Frontend Engineer] Evaluate browser IDE, terminal, and
  advanced editor integrations only after authenticated proxy and audit are
  production-ready.
- **Design gates:** each Later capability requires an approved scope, versioned
  contract, threat model, abuse model, failure/recovery model, and explicit
  compatibility boundary before implementation.
- **Security gates:** each capability requires an independent security review,
  authorization and tenant-isolation tests, data/secret/redaction review, and
  adversarial testing for its trust boundaries. VM runtimes additionally require
  runtime isolation and escape evidence; collaboration and IDEs require review
  of shared state, session/control actions, and browser/extension boundaries.
- **Operational gates:** each capability requires ownership, observability,
  quotas/limits, migration and rollback notes, backup/recovery or cleanup
  procedures, incident runbooks, and load/failure/restart test evidence.
- **Release rule:** VM runtimes, collaboration, and advanced IDEs make no
  production-support or production-readiness claim until their design,
  security, and operational gates pass documented tests and receive owner and
  security sign-off.

### Dependencies, non-goals, and delivery envelope

- Critical order: Phase 0 → Phase 1 → Phase 2 → Phase 3 → Phase 4 → Phase 5;
  Phase 6 is required before broad operations, Phase 7 depends on identity and
  access, and Phase 8 follows adapter-contract evidence.
- Non-goals for this slice: multi-cluster Kubernetes before Phase 8, VM runtime
  before Later, arbitrary code/plugin marketplaces, raw log archival, generic
  workflow/DAG scheduling, full CI/CD or PM replacement, and hosted SaaS. The
  ceiling is one self-hosted control plane with one hardened Docker backend and
  one approved workspace image/template, code-server as the first access target,
  one authenticated HTTP workspace-access protocol, and generic agent spawn
  only for declared Kilo/OpenCode components. SSH, arbitrary TCP, and live
  collaboration are outside the initial slice; the upgrade path is the
  Kubernetes/VM/collaboration/IDE work listed above.
- **Indicative effort:** approximately 20–36 engineer-weeks for Phases 0–6 and
  6–12 additional engineer-weeks for Phase 7; Phase 8 and Later are separate.
  Assumes two senior/staff engineers, existing SQLite/audit/vault foundations,
  one Docker environment, an available OIDC provider, and no UI redesign or
  multi-region availability requirement. This is an estimate, not a schedule.
- **Release gates:** each phase requires contract tests, threat-model review,
  redacted/auditable evidence, migration/rollback notes, and owner sign-off; no
  phase may claim multi-tenancy or backend support beyond its tested scope.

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

**Workspace Control Plane reconciliation:** the delivered provider proxy and
static MCP capability are reused by Initiative Phase 7. They do not provide
workspace identity, tenancy, lifecycle reconciliation, or access proxying.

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

**Workspace Control Plane reconciliation:** this is a Phase 6 operational
dependency, not a separate workspace identity or tenancy mechanism.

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
reconciliation. The hardening items below remain as follow-ups. **Workspace
Control Plane reconciliation:** this item is absorbed as Initiative Phase 4;
the existing runner remains partial and is not multi-tenant-safe until its
hardening and isolation gate passes.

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

**Workspace Control Plane reconciliation:** absorbed into Initiative Phase 1;
this item remains the dependency and is not a second implementation track.

### PM Integration (Phase 5)

- Typed API/webhooks to project management systems.
- PM layer receives summaries and references only — never secret/runtime
  internals.

## Lower Priority

### Kubernetes and Scion Runners (Phase 5+)

**Workspace Control Plane reconciliation:** Kubernetes is Initiative Phase 8;
Scion remains deferred and is not part of the approved Phase 4 backend slice.
- Kubernetes pod-based execution with namespace isolation, through the
  provisioner contract.
- Scion network-isolated execution remains a later adapter decision.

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
- The legacy terminal-iframe/tmux-attach path is deferred and superseded; it is
  not a prerequisite for the Phase 5 authenticated HTTP(S) workspace proxy.
- If raw PTY access is later needed, it requires a separately designed,
  authenticated transport with its own authorization, lifecycle, and security
  gates; this does not reopen WebSocket as a current requirement.

**Workspace Control Plane reconciliation:** deferred to Initiative Later;
Phase 5 standardizes authenticated HTTP(S) workspace access, not the deferred
terminal iframe or proprietary WebSocket support.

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
