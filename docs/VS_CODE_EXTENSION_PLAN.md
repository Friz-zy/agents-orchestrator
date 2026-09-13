# VS Code Extension Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven development or executing-plans to implement this plan task-by-task. Steps use checkbox syntax for tracking.

**Goal:** Build a secure, desktop-first VS Code client for `agents-orchestrator` that exposes project/task/session observability and approved control actions without moving agent execution or policy into the extension.

**Architecture:** The extension is a separate repository, `agents-orchestrator-vscode`, outside this Go workspace. Its `package.json`, lockfile, CI, and VSIX artifacts never enter the Go repository or Go CI. The VS Code Extension Host owns the HTTP/SSE client, credentials, DTO validation, retries, cancellation, and command authorization checks. Native VS Code surfaces (`TreeDataProvider`, `OutputChannel`, `StatusBarItem`, Command Palette, and `QuickPick`) are used before introducing a webview; the Go daemon remains the source of truth for state, policy, approvals, audit, logs, and execution.

**Tech Stack:** VS Code Extension API, TypeScript, Node `fetch` or a small reviewed HTTP client, SSE parser with `AbortSignal`, VS Code `SecretStorage`, native tree/output/status APIs, extension-host tests, fake HTTP/SSE server, and VSIX packaging. The extension may use its own package manager in the separate repository; this Go repository and its CI remain free of a JS toolchain.

---

## 1. Scope and product boundary

### 1.1 Target users

- **Solo developer:** starts or inspects a controlled run from the current workspace.
- **Team lead/operator:** monitors sessions and performs authorized cancel, retry, or approval actions.
- **Security/platform operator:** sees safe status and approval information without provider credentials, vault values, raw argv, or raw environment.

### 1.2 MVP user stories

1. As a developer, I can connect the extension to the local daemon and see a clear connected, offline, unauthorized, or incompatible state.
2. As a developer, I can see authorized `Projects → Tasks → Sessions` for the current workspace.
3. As an operator, I can open a session and inspect safe metadata plus redacted live logs.
4. As an approver, I can approve or reject a pending approval through the server API.
5. As an operator, I can cancel a non-terminal session and retry a terminal session without creating a second competing client-side state machine.
6. As a developer, I can submit a workspace-aware `Run here` request only after the server exposes a versioned run contract.

### 1.3 Explicit non-goals

- Full KiloCode clone: autonomous agent loop, tool execution, inline completion, browser automation, diff workflow, marketplace, and provider credential editing.
- Full OpenCode clone: local runtime, TUI control, terminal/PTY bridge, or a second session implementation.
- Arbitrary local shell execution from commands, workspace settings, or webviews.
- Raw terminal attach, proprietary WebSocket, or automatic port forwarding.
- Remote multi-user tenancy, collaboration, RBAC administration, or server lifecycle management in the first release.
- Dynamic MCP/plugin installation.

The deliberate ceiling is a secure local control and observability client. A future chat surface is an additive phase, not a prerequisite for the MVP.

## 2. Findings from KiloCode and OpenCode

### 2.1 KiloCode patterns to reuse selectively

Observed in [`packages/kilo-vscode/src/extension.ts`](https://github.com/Kilo-Org/kilocode/blob/main/packages/kilo-vscode/src/extension.ts) and [`KiloProvider.ts`](https://github.com/Kilo-Org/kilocode/blob/main/packages/kilo-vscode/src/KiloProvider.ts):

- One shared connection service can serve multiple UI surfaces.
- Activation, connection, event subscriptions, and disposal are coordinated by the Extension Host.
- Webview messages are routed through a host-side provider rather than granting every UI surface independent authority.
- Session state is cached and synchronized after reconnect or panel restoration.

Use these as host/service patterns. Do **not** copy KiloCode's webview-first product scope, local agent loop, provider implementation, autocomplete, marketplace, or broad settings surface.

### 2.2 OpenCode patterns to reuse selectively

Observed in the [OpenCode VS Code extension](https://github.com/anomalyco/opencode/blob/dev/sdks/vscode/src/extension.ts), [IDE documentation](https://opencode.ai/docs/ide/), and [server documentation](https://opencode.ai/docs/server/):

- The current IDE integration is intentionally small and command-first.
- It derives a safe reference to the active file and selection, then sends context to a local server/TUI surface.
- The server exposes a documented HTTP/OpenAPI surface and SSE events so multiple clients can share one runtime.
- A separate server allows terminal, web, and IDE clients to remain replaceable.

Use the client/server separation and active-editor context pattern. Do **not** copy random-port CLI startup, `/tui` control, local terminal ownership, or OpenCode's runtime/session semantics. `agents-orchestrator` is already the control plane.

### 2.3 Recommended product decision

Start with native VS Code UI, not a webview chat panel:

```text
VS Code Tree / Commands / OutputChannel / StatusBar
                         |
              Extension Host services
       typed API client + auth + SSE + state
                         |
              versioned HTTP/JSON + SSE
                         |
              agents-orchestrator daemon
```

This is the smallest surface that delivers value and avoids exposing credentials or untrusted server content to a renderer. Add a webview only after the native client passes the pilot and its message/CSP/retention threat model is approved.

## 3. Release gates before extension implementation

These are server-contract prerequisites, not assumptions the extension may work around.

### Gate A — Control-plane authentication and authorization

The current server applies generic recovery/logging middleware but the listed control-plane handlers use `actor` from request bodies with a local fallback. Existing `agentsk_` credentials are documented for the provider gateway, not automatically for project/task/session control. Before any state-changing extension command:

- Define a versioned control-plane credential or explicit loopback OS-trust policy.
- Authenticate before reading or mutating protected resources.
- Derive actor identity from the authenticated request, never from a client body field.
- Enforce object-level project/session/approval authorization and roles server-side.
- Return stable `401`, `403`, `404`, `409`, `429`, and sanitized `5xx` semantics.
- Decide whether restricted/untrusted workspaces may use read-only commands and whether mutation commands require Workspace Trust.

Recommended MVP boundary: desktop VS Code plus a loopback daemon, with a dedicated scoped control credential stored in `SecretStorage`; remote exposure remains disabled until a separate TLS/identity/tenancy review. This recommendation must be recorded as an approved server ADR before implementation.

### Gate B — Canonical API and compatibility contract

`docs/openapi/v1.yaml` does not currently describe the complete UI surface. Publish a versioned contract covering:

| Capability | Required contract |
|---|---|
| Health | `GET /api/v1/health`, `GET /api/v1/readiness` |
| Lists | projects, tasks by project, sessions by project, pending approvals |
| Details | task, session, approval, safe artifacts, optional audit references |
| Control | cancel, retry, approval decision with idempotency/version behavior |
| Run | dedicated workspace-aware request endpoint, or remove Run here from the release |
| Provider view | authorized aliases/health only; never credentials |
| Errors | stable sanitized envelope and status mapping |

Add a deterministic compatibility handshake, preferably `GET /api/v1/capabilities`, returning a bounded DTO with `api_version`, `server_version`, supported capabilities, and maximum limits. Define the supported client/server range and behavior for older, newer, and unknown versions. The extension must check this before rendering mutation commands; a health response containing only `{status:"ok"}` is not sufficient to establish compatibility.

The current server has list, session, approval, artifact, audit, and provider routes, but `POST /api/v1/run` is not registered. Do not synthesize `Run here` by sending arbitrary `argv` from the extension.

### Gate C — Resumable log stream

The current `GET /api/v1/sessions/{id}/logs/stream` starts at offset `-1`, does not accept a client cursor, and ends after a bounded window; the JSON logs route has different cursor semantics. Retain one canonical client-facing log mechanism and retire or explicitly mark the other as internal. The contract must define:

- default cursor `-1`, monotonic `id`/`offset`, query-versus-`Last-Event-ID` precedence, gap/restart behavior, terminal/error events, bounds, and reconnect behavior; or
- a documented JSON `GET .../logs?after=<offset>` polling fallback for the first release, with an explicit `-1` default so the first entry cannot be skipped.

The extension must persist only the last rendered numeric offset in in-memory session state, deduplicate by session/offset, bound reconnect backoff, and stop all work on disposal. It must never persist raw log content or credentials.

### Gate D — Workspace and remote policy

Document the first-release support matrix as **Desktop VS Code, local daemon, local filesystem workspace**. Explicitly reject or explain Remote SSH, WSL, Dev Containers, Codespaces, browser VS Code, multi-root ambiguity, and non-file workspace URIs until their daemon location and trust model are designed.

## 4. Planned repository layout

The following files belong to the separate `agents-orchestrator-vscode` repository. They are not added to the Go module, current workspace, or Go CI.

```text
agents-orchestrator-vscode/
  package.json
  tsconfig.json
  eslint.config.*
  README.md
  src/
    extension.ts
    api/
      agentsClient.ts
      apiTypes.ts
      apiErrors.ts
      sseLogStream.ts
    auth/
      credentialStore.ts
      endpointSettings.ts
    state/
      connectionState.ts
      sessionStore.ts
    tree/
      agentsTreeProvider.ts
      treeItems.ts
    commands/
      connect.ts
      refresh.ts
      openSession.ts
      cancelSession.ts
      approvalDecision.ts
      retrySession.ts
      runHere.ts
    views/
      sessionDetail.ts
      logOutput.ts
      statusBar.ts
      providerStatus.ts
      providerSelector.ts
    safety/
      safeDisplay.ts
      workspacePolicy.ts
    test/
      api/
      commands/
      tree/
      host/
      fixtures/
  .github/workflows/ci.yml
```

Responsibilities are intentionally narrow:

- `agentsClient.ts`: typed HTTP requests, URL validation, bounded response handling, auth injection, status mapping, and cancellation.
- `sseLogStream.ts`: frame parsing, cursor, deduplication, reconnect, terminal event, and abort behavior.
- `credentialStore.ts`: `SecretStorage` only; no credential values in settings, workspace state, logs, or telemetry.
- `sessionStore.ts`: bounded in-memory snapshots and connection state; no SQLite replica.
- `agentsTreeProvider.ts`: presentation of server-owned data and refresh events.
- `commands/*`: precondition checks and calls to server transitions; no local state transitions that can diverge from the daemon.
- `safeDisplay.ts`: allowlisted metadata projection and bounded rendering of untrusted strings.
- `extension.ts`: activation wiring, dependency construction, command registration, and disposal only.

## 5. Phased implementation plan

### Phase 0 — Contract, ADR, and fixture server

**Executor:** `solution-architect-senior` with `backend-engineer-senior` and `security-architect-senior`.

**Files in Go repository:**

- Modify: `docs/openapi/v1.yaml` — publish the actual versioned control-plane surface.
- Add: `docs/adr/019-vscode-extension-boundary.md` — trust boundary, local/remote policy, credential ownership, webview deferral, and rollback.
- Modify: `internal/adapters/httpapi/server.go`, `handlers.go`, `api_lists.go`, and `sse.go` only as needed to implement the approved contract.
- Add/modify: authorization composition in `internal/bootstrap/bootstrap.go`, control-plane application/port code under `internal/application/` and `internal/ports/`, and their focused tests; exact new file names follow the approved ADR.
- Add/modify: focused HTTP contract and authorization tests next to existing `internal/adapters/httpapi/*_test.go`.

**Steps:**

- [ ] Enumerate every extension request with method, path, query, body, response DTO, maximum size, and status mapping.
- [ ] Add a version/capabilities handshake and compatibility policy for older, newer, and unknown daemon versions; cover it with contract tests.
- [ ] Decide the control-plane auth mechanism and actor derivation; reject body-supplied identity in tests.
- [ ] Decide whether `Run here` is in the first release; if yes, define server-side path discovery, profile selection, idempotency, approval, and response semantics.
- [ ] Add the SSE cursor/event contract and tests for reconnect, duplicate offsets, gaps, terminal events, and cancellation.
- [ ] Reconcile OpenAPI, `UI_PLAN.md`, `ARCHITECTURE.md`, and registered routes so one document is authoritative.
- [ ] Run `go test ./internal/adapters/httpapi/...` and `go test ./...`.

**Exit criteria:** auth/RBAC, API schemas, compatibility handshake, run decision, one canonical log/resume mechanism, workspace support matrix, and negative tests are approved. No extension mutation command starts before this gate passes.

### Phase 1 — Extension skeleton and safe connection

**Executor:** `software-engineer-middle`.

**Files:** `package.json`, `tsconfig.json`, `src/extension.ts`, `src/api/agentsClient.ts`, `src/api/apiTypes.ts`, `src/api/apiErrors.ts`, `src/auth/credentialStore.ts`, `src/auth/endpointSettings.ts`, `src/state/connectionState.ts`, and unit tests under `src/test/api/` and `src/test/host/`.

**Steps:**

- [ ] Create the isolated extension project with pinned VS Code engine, deterministic lockfile, compile/lint/test/package scripts, and no runtime downloads or postinstall behavior.
- [ ] Register commands lazily and make activation occur on the view/commands required by the MVP rather than starting processes automatically.
- [ ] Implement endpoint validation: supported scheme, loopback policy, normalized base URL, bounded path joining, and rejection of credentials embedded in URLs.
- [ ] Implement `SecretStorage` get/store/delete for the approved credential type; store only non-secret endpoint and display settings in configuration.
- [ ] Implement health/readiness connection checks with sanitized errors for offline, unauthorized, incompatible, timeout, and malformed responses.
- [ ] Add `AbortController` to every request and dispose all controllers, timers, and event emitters on deactivation.
- [ ] Test malformed JSON, unexpected content type, oversized responses, URL traversal, secret-store failures, and authorization header exclusion from diagnostics.

**Exit criteria:** a clean Extension Development Host can connect to a fixture server and reports safe connection state without writing source credentials to any visible or persisted surface.

### Phase 2 — Read-only native observability

**Executor:** `frontend-engineer-middle`; independent gate: `qa-engineer-senior`.

**Files:** `src/tree/treeItems.ts`, `src/tree/agentsTreeProvider.ts`, `src/state/sessionStore.ts`, `src/views/sessionDetail.ts`, `src/views/logOutput.ts`, `src/views/statusBar.ts`, `src/commands/refresh.ts`, `src/commands/openSession.ts`, and tests under `src/test/tree/`, `src/test/commands/`, and `src/test/host/`.

**Steps:**

- [ ] Map server DTOs into allowlisted tree models: project, task, session, approval marker, status icon, tooltip, and stable item identity.
- [ ] Render `Projects → Tasks → Sessions` with empty, loading, offline, unauthorized, incompatible, partial, unknown-status, and server-error states.
- [ ] Implement refresh with request coalescing and stale-result protection; do not create an extension-side lifecycle state machine.
- [ ] Implement native session detail with `QuickPick` or a bounded read-only view containing ID, project/task references, state, timestamps, runner/profile label, predecessor, and available actions.
- [ ] Create one `OutputChannel` per extension instance or a clearly named shared channel; initially render only server-redacted, bounded historical logs. Live streaming belongs to Phase 3.
- [ ] Implement status bar state for connection and pending approval count without exposing provider secrets or raw errors.
- [ ] Add accessibility checks: keyboard/Command Palette access, useful labels/tooltips, high-contrast status distinction, and no color-only meaning.

**Exit criteria:** read-only connect → tree → session detail → bounded historical log output works against a hermetic server, including empty and failure states, with no secret/raw payload leakage.

### Phase 3 — Live resumable logs and lifecycle reliability

**Executor:** `software-engineer-middle`; independent gate: `qa-engineer-senior`.

**Files:** `src/api/sseLogStream.ts`, `src/state/sessionStore.ts`, `src/views/logOutput.ts`, and `src/test/api/sseLogStream.test.ts` plus integration fixtures.

**Steps:**

- [ ] Parse fragmented UTF-8/SSE frames, multiline data, `event`, `id`, and terminal events without assuming one network chunk equals one event.
- [ ] Track the last durably rendered session offset and deduplicate repeated/out-of-order events according to the server contract.
- [ ] Reconnect with bounded exponential backoff and jitter, honoring cancellation, extension deactivation, session terminal state, and the server's retry policy.
- [ ] Refresh session metadata after reconnect and on terminal event; never claim completion from a client timeout alone.
- [ ] Test disconnect before headers, mid-frame disconnect, malformed event, duplicate event, offset gap, server restart, 401/403/404/409/429/5xx, ten-minute server end, and cancellation during reconnect.
- [ ] Give each live stream an explicit owner and stop path (session change, refresh, cancel command, terminal event, or extension deactivation); do not rely on an OutputChannel close event that the VS Code API does not guarantee.
- [ ] Confirm all listener, timer, and stream resources are disposed through those explicit stop paths.

**Exit criteria:** every contract test demonstrates no visible duplicate or lost log entries under the approved cursor semantics, and no retry storm occurs.

### Phase 4 — Safe control actions

**Executor:** `software-engineer-middle`; server review: `backend-engineer-senior`; security gate: `security-engineer-senior`.

**Files:** `src/commands/cancelSession.ts`, `src/commands/approvalDecision.ts`, `src/commands/retrySession.ts`, `src/views/sessionDetail.ts`, `src/api/agentsClient.ts`, and command/integration tests.

**Steps:**

- [ ] Derive command enablement from the latest server state: cancel only for allowed non-terminal states, approve/reject only for pending approvals, retry only for server-declared retryable terminal states.
- [ ] Require confirmation for cancel, reject, and retry; disable the command while the same request is in flight.
- [ ] Send only the server-approved DTO and credential through the approved authentication transport; the server derives actor identity, and the DTO contains no client-provided actor field. Do not send arbitrary argv, environment, or secret references.
- [ ] Treat `409`, stale version, already-decided approval, terminal session, and concurrent mutation as server truth; refresh instead of showing false success.
- [ ] After a successful transition, refresh the affected session/tree and restart or stop its log stream as appropriate.
- [ ] Verify retry creates a new server attempt/predecessor and never reuses an earlier approval.
- [ ] Test double click, stale tree item, revoked/insufficient credential, missing resource, network timeout, and extension deactivation during mutation.

**Exit criteria:** all mutations are authorized by the daemon, idempotency/concurrency behavior is visible, and audit actor attribution comes from the server authentication layer.

### Phase 5 — Workspace-aware Run here

**Executor:** `backend-engineer-senior` for the server contract, then `software-engineer-middle` for the extension.

This phase is blocked until Gate B approves a dedicated run endpoint. The current `POST /api/v1/sessions` accepts execution metadata and is not a safe substitute for a user-facing request endpoint.

**Files:** server contract/handler and tests; extension `src/commands/runHere.ts`, `src/safety/workspacePolicy.ts`, API DTOs, and integration tests.

**Steps:**

- [ ] Resolve the active file's workspace folder explicitly; reject no-folder, non-file, ambiguous multi-root, remote URI, and unsupported workspace cases rather than guessing.
- [ ] Pass a bounded user request and canonical workspace identifier to the server; let the server perform project/path matching, profile selection, policy, approval, task creation, and session creation.
- [ ] Require Workspace Trust for mutation unless the approved policy explicitly permits a narrower read-only operation.
- [ ] Show the returned project/task/session IDs and open the session log; never execute a local shell command from the extension.
- [ ] Test symlinked paths, nested/overlapping project roots, non-Git directories, dynamic project policy, invalid request size, cancellation, and server rejection before spawn.

**Exit criteria:** the extension can submit one controlled run through the versioned server API without local execution authority or path ambiguity.

### Phase 6 — Provider visibility and pilot hardening

**Executor:** `software-engineer-middle`; product gate: `product-manager-middle`; security/quality gate: `security-engineer-senior` and `qa-engineer-senior`.

**Files:** `src/views/providerStatus.ts`, `src/commands/selectProvider.ts`, telemetry adapter if approved, packaging metadata, README, and release tests.

**Steps:**

- [ ] Consume only an authorized provider/model alias and health DTO; make credential editing unavailable.
- [ ] Add optional status-bar provider breaker/availability state only when the server exposes a stable, non-secret contract.
- [ ] Instrument aggregate event names (`connect`, `tree_open`, `run_submit`, `session_open`, `approval_decision`, `cancel`, `retry`, `error_class`) without prompts, raw logs, API keys, provider error bodies, or unnecessary PII.
- [ ] Run a limited pilot and establish baseline before comparing targets; treat activation, controlled-run completion, approval success, SSE continuity, and unsafe disclosure as separate metrics.
- [ ] Decide whether a webview chat panel is justified. If approved, create a separate design/security gate; do not add it as a hidden extension to Phase 6.

**Exit criteria:** the native MVP is stable in the declared support matrix, all P0 security gates pass, and P1 work is prioritized from observed failures rather than feature parity.

## 6. Test and release matrix

### Automated tests

- **Unit:** DTO validation, URL policy, error mapping, SecretStorage wrapper, state projection, command preconditions, safe display bounds, SSE frame parser, offset deduplication, and reconnect backoff.
- **Integration:** hermetic fake server verifies exact method/path/query/body/headers for every request; no production credentials or data.
- **Daemon contract:** run against `agents serve` and compare extension-visible state with CLI/server state for lists, details, cancel, approval, retry, and logs.
- **Extension host:** activation, registration, disposal, tree rendering, multi-root behavior, SecretStorage round trip, trusted/restricted mode, and clean profile installation.
- **Security:** absent/malformed/revoked/wrong-scope credentials, unauthorized mutations, log secret sentinels including encoded/chunk-boundary forms, malicious task/log text, unsafe URL/config input, and unsupported remote topology.
- **Regression:** existing `go test ./...`, `go test -race ./...`, schema checks, and extension CI must remain independent; Go CI must not install the extension toolchain.

### Manual smoke checklist

1. Install the VSIX into a clean VS Code profile.
2. Connect to a local test daemon.
3. Open tree, session detail, and live logs.
4. Disconnect/reconnect and verify cursor behavior.
5. Cancel a running session and approve/reject a pending gate.
6. Retry a terminal session and verify a new predecessor-linked attempt.
7. Test offline, unauthorized, stale, terminal, and empty states.
8. Confirm no secret sentinel appears in OutputChannel, notifications, error messages, telemetry, settings, package contents, or test artifacts.

### Packaging gates

- `engines.vscode` matches the oldest tested API.
- VSIX contents are inspected and exclude credentials, fixtures, unnecessary source maps, and development artifacts.
- Dependency/license/security scan passes from the lockfile.
- Stable and Insiders smoke tests pass for the declared desktop support policy.
- Marketplace credentials, if publishing is later approved, exist only as CI secret references.

## 7. Acceptance criteria for the first release

- [ ] Extension activates lazily and disposes all resources cleanly.
- [ ] Connection state clearly distinguishes healthy, offline, unauthorized, incompatible, and malformed-server responses.
- [ ] Tree shows only authorized `Projects → Tasks → Sessions` and handles empty/error/unknown states.
- [ ] Session detail exposes only allowlisted safe metadata.
- [ ] Logs are server-redacted, bounded, cancellable, resumable according to the approved contract, and deduplicated.
- [ ] Cancel, approval decision, and retry are disabled when stale or invalid and are always enforced again by the server.
- [ ] Run here is absent or disabled until the dedicated endpoint and Workspace Trust policy exist.
- [ ] No extension path exposes or persists plaintext credentials, raw argv, raw environment, vault values, unredacted logs, or provider diagnostics.
- [ ] Desktop/local support boundaries are explicit; unsupported remote/browser environments fail closed with an actionable message.
- [ ] Existing Go tests and independent extension CI pass.

## 8. Deferred upgrades

- Webview chat with nonce CSP, strict message schema, sanitized rendering, no direct daemon credential access, and a separate retention/threat-model review.
- Remote SSH/WSL/Dev Container support after daemon placement, port security, identity, and workspace trust are designed.
- Multi-root orchestration after server project selection and UI context rules are explicit.
- Usage/cost dashboard, checkpoints, continuation UI, and artifact viewers after stable server read models exist.
- Marketplace, dynamic MCP, inline completion, browser automation, and raw PTY only through separate product and security decisions.

## 9. Evidence and references

- Local product direction: `docs/UI_PLAN.md`, `docs/ARCHITECTURE.md`, `ROADMAP.md`, `docs/adr/008-security-threat-model.md`, `docs/adr/015-websocket-superseded-by-agentapi.md`.
- Current routes: `internal/adapters/httpapi/server.go`.
- Current list/SSE implementation: `internal/adapters/httpapi/api_lists.go`.
- Current control handlers and body actor fallback: `internal/adapters/httpapi/handlers.go`.
- KiloCode extension host/provider: <https://github.com/Kilo-Org/kilocode/blob/main/packages/kilo-vscode/src/extension.ts>, <https://github.com/Kilo-Org/kilocode/blob/main/packages/kilo-vscode/src/KiloProvider.ts>.
- OpenCode IDE extension: <https://github.com/anomalyco/opencode/blob/dev/sdks/vscode/src/extension.ts>.
- OpenCode server/client model: <https://opencode.ai/docs/server/>, <https://opencode.ai/docs/ide/>.
- VS Code Tree View: <https://code.visualstudio.com/api/extension-guides/tree-view>.
- VS Code Webview security: <https://code.visualstudio.com/api/extension-guides/webview>.
- VS Code remote extensions and secrets: <https://code.visualstudio.com/api/advanced-topics/remote-extensions>.
