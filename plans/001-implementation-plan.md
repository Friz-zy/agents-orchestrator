# Agents Orchestrator Implementation Plan

> **Superseded (2026-07-13).** This historical plan is retained for context only. The authoritative recovery and delivery plan is [`plans/005-execution-control-plane-recovery.md`](005-execution-control-plane-recovery.md). Do not implement new work from this document.

> **⚠️ Partially superseded by ADR-005** (`docs/adr/005-project-namespace.md`). ADR-003 replaces the separate workspace/project entity model with a unified project namespace using `parent_id` tree. References to `workspace_id` and `project_id` as separate external identifiers in this document should be read as `project_id` only. File-system paths changed from `repo/.agents/` to `~/.agents/projects/<slug>/`.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build Agents Orchestrator as a standalone execution control plane first, then integrate that proven execution layer with PM/task products.

**Architecture:** The execution layer is an independent Go service and CLI that owns tasks, sessions, runners, approvals, secrets, logs, artifacts and audit. PM systems such as OpenASE, Plane or OpenProject integrate later through typed APIs, webhooks and external references; they do not own shell execution, secrets, runner lifecycle or audit internals.

**Tech Stack:** Go 1.24+, Cobra CLI, SQLite (modernc.org/sqlite pure-Go) for local durable state, filesystem logs/artifacts, REST/SSE/WebSocket APIs, shell/tmux/Docker runners first, Scion and Kubernetes adapters later.

---

## 1. Source Inputs

This consolidated plan replaces the previous three plan files and is based on:

- Root docs: `PRODUCT_VISION.md`, `PRODUCT_REQUIREMENTS.md`, `USER_FLOWS_AND_STORIES.md`, `VENDOR_COMPARISON_AND_FORK_OPTIONS.md`, `ai-agents.md`, `AGENTS.md`
- ADR: `docs/adr/001-execution-layer.md`, `docs/adr/002-minimal-cli-surface.md`, `docs/adr/003-storage-backend.md`
- Replaced plans: `plans/001-init.md`, `plans/002-override.md`, `plans/002-web-ui-projects.md`
- Dagu docs reviewed as reference only: durable execution, approval gates, tools, queues, harness steps, secrets, outputs, artifacts, scheduling and distributed workers.
- Scion docs reviewed as reference only: concepts, templates and harness configs, workspace strategy, tmux sessions, runtime broker, observability and harness authentication.

## 2. Consolidated Decisions

- Build the execution layer from scratch in Go, using existing repo concepts such as runner, worktree, manifest, transition, tasks branch and watchdog as inputs where they fit.
- Do not fork Dagu into this MPL-2.0 project. Use Dagu only as a reference for DAG execution, retries, scheduling, approvals, log masking and AI harness patterns.
- Do not build on Scion as the foundation. Use Scion as a reference for worktree isolation, agent templates, tmux attach/detach patterns, containerized agent runtime and OTEL telemetry, then add Scion as a later adapter.
- Keep execution standalone. A user must be able to run workflows, inspect logs, approve gates, manage secrets and recover state without OpenASE, Plane, OpenProject or any PM UI.
- Treat PM-layer entities as external refs in execution state: `workspace_id`, `project_id`, `task_ref`, `user_ref`, `workflow_ref`.
- Use terminal/TTY and existing AI CLIs instead of building a custom AI chat UI in early phases.
- Store secrets by reference only. Do not copy `.env`, `secrets/`, provider caches or credential directories into worktrees by default.
- Make scheduler validation deterministic. Agents may request route changes; scheduler validates graph rules, dependencies, stage order, gates, limits and policy.

Reference ideas to borrow clean-room from Dagu:

- Use a two-level retry model: step-level retries with backoff and optional exit-code filters, plus whole-run retry attempts that preserve previous attempt history.
- Treat queues as a first-class concurrency primitive. Default local queues should prevent overlapping runs for the same workflow/workspace unless policy allows it.
- Split small structured outputs from large artifacts. Outputs are bounded metadata for downstream steps; artifacts hold large reports, logs, diffs, screenshots and terminal recordings with retention controls.
- Add approval push-back, not only approve/reject. Reviewer feedback should be recorded, passed to the rerun step, and optionally rewind to an earlier dependency.
- Add pinned tool/action concepts later for reproducible reusable steps, but keep early AI CLIs as runner prerequisites when they need local login state.
- Use scheduling, catch-up windows, overlap policy and zombie detection only after local run semantics are stable.
- Use distributed workers with labels only after the standalone runner, queue, secret and artifact contracts are proven.

Reference ideas to borrow clean-room from Scion:

- Keep agent roles/templates separate from harness/runtime mechanics so a code-reviewer role can run under different AI CLIs or runner profiles.
- Use per-agent workspace isolation as the default: local git worktrees first, clone-based provisioning for remote/broker mode later, direct shared mounts only when explicit.
- Make tmux attach/detach/reconnect a stable local session contract, but expose it through our runner interface rather than making tmux the only backend.
- Use runtime profiles for shell, tmux, Docker, Podman, Apple Container and Kubernetes-style backends later, with normalized mounts, env, secrets, logs and cleanup.
- Borrow Scion's phase/activity/detail state split for session observability so infrastructure lifecycle and agent activity are not collapsed into one status string.
- Plan a broker/control-channel model for remote compute later, with project-scoped authorization and no source-code storage in the control plane by default.
- Add telemetry with privacy controls: structured lifecycle logs and OTEL spans should exclude prompts and redact/hide sensitive attributes by default.

## 3. Resolved Conflicts From Old Plans

- Domain model per ADR-002: Task is the durable work item, Session is an execution attempt. One Task entity with `kind` covers epic/story/task/subtask. Separate state machines for Task and Session. Approvals are first-class, not step-bound.
- Status folders can exist only for local task-board compatibility mode. They must not replace the Task/Session state machines defined in ADR-002.
- Web UI and PM integration are no longer Phase 1 blockers. They start after standalone execution MVP proves runner, logs, approvals, secrets, audit, retry and recovery.
- Agent API is not P0 for completion. CLI and process-exit completion are P0; Agent API, AI proxy and MCP gateway are later capability layers.
- Interactive TTY attach is important but follows reliable log streaming and run lifecycle. Minimal P0 observability is stored logs plus SSE log streaming.
- Scion is not a first runtime. Shell/tmux and Docker prove the model first; Scion comes after core abstractions are stable.

## 4. Target Architecture

```text
CLI / Standalone UI / PM Adapter
  -> REST API / gRPC API / Webhooks
      -> Execution Service
          -> Task Manager (durable work items, Kanban state machine)
          -> Session Manager (execution attempts, interactive/autonomous)
          -> Approval Engine (first-class human decisions)
          -> Runner Registry
          -> Secret Resolver (AES-256-GCM, agent/runner ACL)
          -> Event Log (append-only with SHA-256 hash chain)
          -> Audit Trail (immutable security projection)
          -> Artifact Store
              -> shell runner
              -> tmux runner
              -> docker runner
              -> scion runner later
              -> kubernetes runner later
```

Execution service owns:

- `Task`: durable work item with kind (epic/story/task/subtask), status state machine, parent/child relationships.
- `AgentSession`: execution attempt for a task in interactive or autonomous mode.
- `Approval`: first-class human decision gate, polymorphic to task or session.
- `Event`: append-only domain event with hash chain integrity.
- `AuditRecord`: immutable security projection from events.
- `Runner`: adapter with explicit capabilities.
- `WorkflowVersion`: immutable snapshot used by a run.
- `SecretRef`: scoped reference, never plaintext in workflow/task docs.
- `AuditEvent`: append-only lifecycle, secret, approval, policy and runner event.
- `Output`: bounded structured step data for downstream steps and summaries.
- `Queue`: named concurrency boundary for runner, workflow, workspace, provider and project limits.

## 5. Runner Interface Contract

**Files:**

- Create: `internal/execution/domain.go`
- Create: `internal/runner/runner.go`
- Create: `internal/runner/registry.go`
- Create: `internal/runner/shell.go`
- Create: `internal/runner/tmux.go`
- Create: `internal/runner/docker.go`
- Create later: `internal/runner/scion.go`
- Create later: `internal/runner/kubernetes.go`

Required runner operations:

- `Start(ctx, StartRequest) (*Session, error)`
- `Status(ctx, sessionID) (*SessionStatus, error)`
- `Logs(ctx, sessionID, follow bool) (io.ReadCloser, error)`
- `Cancel(ctx, sessionID, signal string) error`
- `Attach(ctx, sessionID) (TTYConn, error)`
- `Cleanup(ctx, sessionID) error`

Required capabilities:

- `SupportsTTY`
- `SupportsWorktree`
- `SupportsReplay`
- `SupportsPortForward`
- `SupportsSecretsEnv`
- `SupportsResultFile`
- `SupportsToolInstall`
- `MaxConcurrent`

Acceptance gate:

- [ ] A shell runner and tmux runner implement the same interface.
- [ ] Runner tests prove `start`, `status`, `logs`, `cancel` and `cleanup` for both runners.
- [ ] Unsupported TTY attach returns an explicit `ErrTTYNotSupported`, not a silent failure.

## 6. Workflow Model

**Files:**

- Create: `internal/workflow/model.go`
- Create: `internal/workflow/parser.go`
- Create: `internal/workflow/validator.go`
- Create: `internal/execution/engine.go`
- Create: `examples/workflows/smoke-shell.yaml`
- Create: `examples/workflows/coding-agent.yaml`

Workflow requirements:

- Versioned YAML workflow definitions.
- DAG-like `steps` with `depends_on`.
- Step types: `command`, `agent_session`, `approval`, `gate`, `parallel`.
- Retry policy per workflow and per step.
- Step attempts are explicit records; retries never overwrite previous stdout, stderr, result files, outputs or artifacts.
- Queues and concurrency limits can be assigned per workflow, workspace, runner and provider.
- Bounded structured outputs can feed downstream steps; large files are artifacts, not inline outputs.
- Approval steps support approve, reject and push-back with reviewer inputs and iteration history.
- `run_on` for cleanup steps.
- Immutable `WorkflowVersion` snapshot stored when a run starts.
- Scheduler validates graph, dependencies, retries, gates and policy. It does not infer semantic task meaning.

Dagu ideas to borrow without code copying:

- Step retry, workflow retry, retry backoff and attempt history.
- Queue assignment and local default concurrency of one for collision-prone runs.
- Scheduling, catch-up and overlap policy after MVP.
- DAG validation, parallel step ordering and dependency-safe reruns.
- Approval gates with push-back feedback and optional rewind to an upstream step.
- Log masking before display, persistence, artifact preview and LLM/provider calls.
- AI harness patterns for CLI agent invocation, fallback providers and deterministic argv generation.
- Pinned tools/actions as a later reproducibility layer for portable binaries and reusable workflow packages.

Scion ideas to borrow without making Scion the foundation:

- Role templates are harness-agnostic; harness profiles own concrete AI CLI, model, image and auth mechanics.
- Workspace strategy distinguishes isolated worktrees, explicit direct mounts and remote clone-based provisioning.
- Session status separates infrastructure phase, agent activity and human-readable detail.
- Tmux attach/detach/reconnect semantics are local-session behavior exposed through the generic runner contract.

Acceptance gate:

- [ ] `agents workflow validate --file examples/workflows/smoke-shell.yaml` rejects invalid graph edges and cycles.
- [ ] `agents run create --workflow examples/workflows/smoke-shell.yaml --wait` executes a command step, stores logs and exits successfully.
- [ ] Failed command steps retry according to policy and preserve attempt history.

## 7. State And Storage

**Files:**

- Create: `internal/storage/store.go`
- Create: `internal/storage/sqlite/store.go`
- Create: `internal/storage/sqlite/migrations/001_initial.sql`
- Create: `internal/audit/audit.go`
- Create: `internal/artifact/store.go`
- Create: `internal/reconcile/reconcile.go`

P0 storage model:

- SQLite stores runs, steps, sessions, workflow versions, secret metadata, audit events and artifact metadata.
- SQLite stores step attempts, bounded outputs, approval iterations, queue leases and persistent small state/checkpoints.
- Filesystem stores raw logs and artifacts under a data directory.
- Filesystem artifact layout separates redacted previews from raw private artifacts when raw retention is explicitly enabled.
- Reconciliation runs on service start before accepting new work.
- Active sessions are reconciled using runner-specific status checks.
- Indexes are rebuildable from durable run/session/workflow/log metadata where possible.

Acceptance gate:

- [ ] If the service restarts during a running command, startup reconciliation marks the session correctly as running, failed or cancelled.
- [ ] Step retries preserve every attempt and expose the latest result without deleting previous attempts.
- [ ] Structured outputs are size-limited and large files must be attached as artifacts.
- [ ] Audit events remain append-only and queryable by run, session, secret, actor and event type.
- [ ] No active run disappears from `agents run list` after restart.

## 8. Secrets, Redaction And Policy

**Files:**

- Create: `internal/secret/vault.go`
- Create: `internal/secret/policy.go`
- Create: `internal/redaction/redactor.go`
- Create: `internal/policy/policy.go`

P0 behavior:

- Workflow references secrets by URI such as `secret://workspace/GH_TOKEN`.
- Secret values are encrypted in local storage with AES-256-GCM.
- Secrets are resolved only immediately before session start.
- Known secret values are registered in a per-session redactor before log streaming starts.
- Stored logs, live logs and downloads use redacted output where technically possible.
- Secret values are masked before artifact preview, structured output persistence and AI-provider/harness feedback where technically possible.
- Secret APIs never return plaintext after creation.
- Secret use emits audit events without plaintext.

Security rules:

- [ ] Do not copy `.env`, `secrets/`, `.ssh`, `.aws`, provider homes or credential directories into worktrees by default.
- [ ] Docker mounts must be explicit and reviewable.
- [ ] Direct provider config mounting is opt-in per provider profile and never mounts full `$HOME` by default.
- [ ] Provider credential files are mounted or materialized only from explicit secret references or approved provider profiles.
- [ ] Child/sub-agent secret access is least-privilege and does not inherit all parent/project secrets by default.
- [ ] Risky commands can require approval before execution.

Acceptance gate:

- [ ] A test secret printed by a command is masked in live stream, stored log and downloaded log.
- [ ] Audit shows `secret.injected` with secret identifier, run, step and runner, without plaintext.
- [ ] Policy rejects an unapproved dangerous command pattern when approval is required.

## 9. CLI And API Surface

**Updated per ADR-002 (2026-06-13):** Task is the primary user-facing noun. Session is an execution attempt. Approvals are first-class, not step-bound. CLI opinionated shortcuts over REST API.

P0 CLI commands (ADR-002):

```text
# Init & diagnostics
agents init
agents doctor

# Server
agents serve --port 9191 --data-dir ~/.agents

# Primary user flow
agents run "Fix failing auth tests"
agents run "Add OAuth" --agent kilo --mode autonomous --plan
agents run <task_id> --agent kilo

# Tasks (durable work items)
agents task list [--status <status>] [--kind <kind>] [--json]
agents task show <task_id> [--with-sessions] [--with-artifacts] [--json]
agents task create --title "..." [--kind task] [--parent <id>]
agents task link <id> --type depends_on|related|blocks --target <id>
agents task board

# Plans
agents plan show <plan_id>
agents plan accept <plan_id>
agents plan reject <plan_id>

# Sessions (execution attempts)
agents session start <task_id> --agent <profile>
agents session list --task <task_id> [--json]
agents session show <session_id> [--json]
agents session logs <session_id> [--follow]
agents session attach <session_id>
agents session cancel <session_id>

# Approvals (first-class, not step-bound)
agents approvals list [--task <task_id>] [--status pending]
agents approvals approve <approval_id> --comment "LGTM"
agents approvals reject <approval_id> --comment "needs work"
agents approvals feedback <approval_id> --input "add more tests"

# Artifacts
agents artifacts list --task <task_id>
agents artifacts download <artifact_id> --output <path>

# Secrets
agents secrets set <name> --value-stdin
agents secrets list
agents secrets remove <name>

# Events (read-only timeline)
agents events list --task <task_id> [--json]
agents events list --session <session_id> [--json]
```

P0 REST endpoints (ADR-002):

- `GET /healthz`
- `GET /readyz`
- `GET /v1/version`
- `POST /v1/tasks`, `GET /v1/tasks`, `GET /v1/tasks/{id}`, `PATCH /v1/tasks/{id}`, `DELETE /v1/tasks/{id}`
- `POST /v1/tasks/{id}/links`, `DELETE /v1/tasks/{id}/links/{id}`
- `POST /v1/tasks/{id}/sessions`, `GET /v1/tasks/{id}/sessions`
- `GET /api/v1/runs/{run_id}`
- `POST /api/v1/runs/{run_id}/cancel`
- `POST /api/v1/runs/{run_id}/retry`
- `POST /api/v1/runs/{run_id}/steps/{step_id}/approve`
- `POST /api/v1/runs/{run_id}/steps/{step_id}/reject`
- `POST /api/v1/runs/{run_id}/steps/{step_id}/push-back`
- `GET /api/v1/sessions/{session_id}/logs`
- `GET /api/v1/events`
- `GET /api/v1/audit`

Acceptance gate:

- [ ] CLI can use embedded/local mode and service REST mode.
- [ ] REST API responses contain stable run/session IDs and status fields.
- [ ] `agents run create --wait --json` exits non-zero when the run fails.

## 10. Completion Models

P0 completion modes:

- Direct CLI completion for local host runners.
- Process-exit completion for Docker and other isolated runners. Scion uses this contract only when its later adapter is implemented.

Direct CLI completion:

```text
agent process -> agents run complete <run_id> --step <step_id> --result success
```

Process-exit completion:

```text
isolated process writes result file -> exits -> host runner reads result -> execution engine transitions state
```

Acceptance gate:

- [ ] Shell/tmux runners can complete through direct CLI completion.
- [ ] Docker-compatible process-exit result files are implemented before Docker runner release.
- [ ] Agents never need host git credentials or host filesystem mutation rights just to complete an isolated step.

## 11. Phase 0 - Contract And Scope Lock

**Goal:** Freeze the execution-first architecture before implementation starts.

**Files:**

- Modify: `docs/adr/001-execution-layer.md` only if the contract changes.
- Keep: `plans/001-implementation-plan.md` as the single implementation plan.

- [ ] Confirm binary naming: keep one `agents` binary with `server`, `run`, `session`, `secret`, `workflow`, `audit` subcommands.
- [ ] Freeze runner interface and run/session state machine.
- [ ] Freeze local storage layout and migration strategy.
- [ ] Freeze workflow YAML schema for P0 commands, approvals, retries and cleanup.
- [ ] Decide whether workflow definitions are master records in execution service or imported snapshots from PM layer. For P0, execution service stores both definitions and run snapshots.
- [ ] Decide local master-key source. For P0, support keyfile/env and leave OS keyring for a later hardening task.
- [ ] Confirm PM integration is not a blocker for execution MVP.

Exit gate:

- [ ] A developer can read this plan and implement Phase 1 without consulting the deleted old plan files.

## 12. Phase 1 - Standalone Execution Core

**Goal:** A standalone service can run a simple workflow without PM UI.

- [ ] Create core domain structs: `Run`, `Step`, `Session`, `Runner`, `Workflow`, `WorkflowVersion`, `SecretRef`, `Artifact`, `AuditEvent`.
- [ ] Implement SQLite migrations for runs, steps, sessions, workflow versions, audit events and artifact metadata.
- [ ] Implement explicit step-attempt records, bounded outputs and artifact metadata from the start.
- [ ] Implement service lifecycle commands: `agents server start`, `status`, `health`.
- [ ] Implement run lifecycle: `queued`, `running`, `waiting_approval`, `succeeded`, `failed`, `cancelled`, `rejected`.
- [ ] Implement session status as `phase`, `activity` and `detail` fields for clearer runner and agent observability.
- [ ] Implement shell runner with stdout/stderr capture.
- [ ] Implement tmux runner with detach-safe process tracking.
- [ ] Implement run create/list/get/cancel/retry CLI and REST endpoints.
- [ ] Implement stored logs and `agents session logs`.
- [ ] Implement default queue/concurrency leases for workflow, workspace, runner and provider limits.
- [ ] Implement small persistent state/checkpoint records for cursor-like workflow data.
- [ ] Implement reconciliation on startup.

Verification:

- [ ] Run `go test ./...`.
- [ ] Run `agents server start --data-dir /tmp/agents-exec-smoke --port 9191`.
- [ ] Run `agents run create --workflow examples/workflows/smoke-shell.yaml --wait --json`.
- [ ] Stop and restart the service during a long-running smoke run; verify run state is reconciled.
- [ ] Start two runs targeting the same default workspace queue; verify only one runs at a time unless policy allows overlap.

## 13. Phase 2 - Safety, Docker And TTY Runner MVP

**Goal:** The execution MVP satisfies PRD P0 and ADR-001 Phase 1: shell/tmux/Docker runners, logs, approvals, secrets, redaction, retry/rerun, audit, worktrees, TTY proxy and local mode.

- [ ] Implement workflow parser and validator.
- [ ] Implement approval steps, `waiting_approval` transitions and approve/reject/push-back APIs.
- [ ] Implement push-back iteration history, reviewer inputs and optional rewind to an upstream dependency.
- [ ] Implement retry policy with linear, exponential and constant backoff, including step-level retry and whole-run retry attempts.
- [ ] Implement SecretRef metadata, AES-256-GCM local vault and secret policy checks.
- [ ] Implement known-secret redaction before log persistence and display.
- [ ] Implement redaction tests for live logs, stored logs, downloads, structured outputs and artifact previews.
- [ ] Implement append-only audit events for run, step, session, approval, secret and policy events.
- [ ] Implement worktree creation, deterministic branch naming and cleanup for coding-agent workflows.
- [ ] Implement artifact metadata, filesystem artifact storage, retention policy and preview/download boundaries.
- [ ] Implement Docker runner with explicit mounts, env allowlist, resource limits and process-exit completion.
- [ ] Implement SSE log streaming with sequence numbers and resume from sequence.
- [ ] Implement WebSocket TTY attach for tmux and Docker when supported.
- [ ] Implement short-lived single-use attach tokens for TTY sessions.
- [ ] Implement concurrency limits by runner and workspace/project.
- [ ] Implement global local orchestrator lock to prevent two local service instances using the same data directory.

Verification:

- [ ] A coding-agent workflow creates a worktree, runs a command, stores artifacts and cleans up according to workflow policy.
- [ ] A risky command pauses for approval and does not start before approval.
- [ ] Approval push-back reruns the selected step or rewind target with reviewer inputs and records iteration history.
- [ ] Secret redaction test passes for live logs, stored logs and downloads.
- [ ] Docker runner starts a container with explicit mounts and records a process-exit result.
- [ ] TTY attach works for a tmux session and detach does not kill the session.
- [ ] Audit can answer who started what, where, with which runner, and what happened.

## 14. Phase 3 - Dagu And Scion-Inspired Runtime Hardening

**Goal:** Improve runtime quality using the best ideas from Dagu and Scion while preserving our own Apache-compatible architecture.

Dagu-inspired tasks:

- [ ] Add stronger DAG validation and parallel-step execution where dependencies allow it.
- [ ] Add scheduling, one-off schedule, file trigger and manual trigger primitives as execution-service features, not PM features.
- [ ] Add catch-up windows and overlap policy (`skip`, `all`, `latest` or equivalent) with missed-run caps and provider quota awareness.
- [ ] Add dead-letter or blocked-run handling after retry exhaustion.
- [ ] Add reusable AI harness profiles for Claude Code, Codex, Kilo, Gemini and OpenCode-style CLIs with deterministic prompt placement, env policy and fallback provider order.
- [ ] Add pinned tool declarations for reproducible portable CLIs, while keeping credentialed AI CLIs as explicit runner/profile prerequisites.
- [ ] Add reusable action/package format with schema validation, explicit capabilities, signed or pinned versions and no implicit network access.
- [ ] Add log masking tests against multiline logs and structured JSONL output.
- [ ] Add zombie/stalled session detection through runner heartbeats and reconciliation.

Scion-inspired tasks:

- [ ] Harden worktree isolation, branch naming, worktree reuse warnings and cleanup using Scion's local workspace strategy as reference.
- [ ] Add clone-based workspace provisioning for future remote/broker mode so remote runners do not depend on host SSH credentials or local checkout paths.
- [ ] Add agent template rendering for repeatable multi-agent sessions with role templates separate from harness/runtime profiles.
- [ ] Add model-size aliases and harness-specific auth/profile resolution so templates stay portable across AI CLIs.
- [ ] Add OTEL telemetry for run, step and session lifecycle.
- [ ] Add privacy controls for telemetry: prompt exclusion by default, sensitive attribute redaction or hashing, and opt-in exporters.
- [ ] Add tmux attach/detach/reconnect patterns for local interactive sessions, including multiple attachers and terminal size synchronization where supported.
- [ ] Add shared scratch/artifact directories with explicit mounts and permissions, separate from source worktrees.

Advanced runner and TTY hardening tasks:

- [ ] Implement terminal recording or replay artifact for completed interactive sessions.
- [ ] Add reconnect buffering for TTY sessions.
- [ ] Add Docker image/profile validation and dry-run checks.
- [ ] Add runner profiles for AI CLIs based on `ai-agents.md` provider/config knowledge.

Verification:

- [ ] Docker runner cannot mount full `$HOME` unless explicit policy allows it.
- [ ] Terminal attach permission is separate from log view permission.
- [ ] Parallel workflow steps execute only when dependency and concurrency policy allows them.
- [ ] OTEL trace spans or structured telemetry records exist for run, step and session events.
- [ ] Template/harness separation allows the same role template to run under at least two AI CLI profiles without editing the role template.

## 15. Phase 4 - Standalone Usability Layer

**Goal:** Make the execution service usable locally without committing to a PM base.

- [ ] Add a minimal local run dashboard for runs, sessions, logs, approvals and artifacts.
- [ ] Add task-ref input fields but keep tasks external to execution state.
- [ ] Add project/workspace config screens only for runner, workflow and secret metadata.
- [ ] Add terminal page with xterm.js only for sessions that support TTY.
- [ ] Add local templates for coding-agent workflow and script/runbook workflow.
- [ ] Add local role templates and harness/runtime profiles browser; role templates must not store concrete credential material.

Non-goals:

- [ ] Do not build a full Jira clone.
- [ ] Do not implement enterprise RBAC here.
- [ ] Do not implement a custom AI chat UI.
- [ ] Do not make UI required for CLI workflows.

Verification:

- [ ] A local user can complete the first executable task in under 15 minutes from install.
- [ ] UI restart does not affect active runs.
- [ ] CLI and UI show the same run status and audit history.

## 16. Phase 5 - PM Integration Adapter Spikes

**Goal:** Integrate only after execution service is independently useful.

Spike order:

- [ ] OpenASE adapter spike for AI-native ticket/workflow product speed.
- [ ] Plane adapter spike for modern Jira-like UX validation.
- [ ] OpenProject adapter spike for enterprise PM/RBAC/plugin validation.

Integration contract:

- PM layer calls execution service through REST/gRPC.
- Execution service calls PM layer through signed webhooks.
- PM layer stores run links, status summaries and artifact/log links.
- Execution service stores logs, secrets, runner lifecycle, audit and workflow snapshots.
- PM layer never receives plaintext secrets.

OpenASE-specific rule:

- [ ] Do not use OpenASE Machine model as the execution boundary. Integrate through typed API/webhooks instead.

Verification:

- [ ] PM task page can start a run, cancel it, retry a failed step, approve a gate and open logs.
- [ ] Execution service survives PM UI restart.
- [ ] Orphaned external tasks leave execution history intact with an external-ref marker.
- [ ] License, edition, object authorization, extension API and frontend customization risks are documented before choosing a PM base.

## 17. Phase 6 - Product UI Commitment

**Goal:** Choose the PM/product layer based on spike evidence.

Decision criteria:

- Jira-like workspace/project/task maturity.
- Extension API or plugin path.
- Enterprise auth/RBAC availability by OSS or paid edition.
- License and long-term forkability.
- Ability to show runs, logs, artifacts, approvals and terminal links without coupling runtime internals.
- Development cost of schema and frontend customization.

Candidate outcomes:

- OpenASE fork if AI-native task execution speed matters most.
- Plane integration if modern PM UX matters most.
- OpenProject integration if enterprise self-host and RBAC matter most.
- Custom PM only if all spikes fail material extension, license or UX gates.

## 18. Phase 7 - Advanced Runtime And Enterprise

**Goal:** Add enterprise runtime controls after product-market and architecture validation.

- [ ] Add Scion runner adapter.
- [ ] Add remote broker/control-channel model before broad distributed execution; brokers are project-scoped and explicitly authorized.
- [ ] Add Kubernetes runner with namespace/resource/network policy.
- [ ] Add distributed worker labels/capabilities for placement, such as region, GPU, OS, network zone and runner type.
- [ ] Add external secret backends: Vault, AWS SSM, GCP Secret Manager or Kubernetes Secrets.
- [ ] Add MCP gateway with per-tool policy and audit.
- [ ] Add AI provider proxy with provider adapters, rate limits and token/cost accounting.
- [ ] Add OIDC/SSO and object-level RBAC in server mode.
- [ ] Add audit export to JSONL, SIEM or OTLP.
- [ ] Add retention, quotas, backups and multi-instance locking.

Verification:

- [ ] Server mode does not trust reverse-proxy auth alone for object-level authorization.
- [ ] Remote brokers cannot receive work for a project unless explicitly authorized for that project.
- [ ] Kubernetes runner denies privileged containers by default.
- [ ] External secret use is audited without plaintext exposure.
- [ ] Audit export is immutable enough for compliance review.

## 19. Smoke Tests

Create and keep these smoke workflows:

- `examples/workflows/smoke-shell.yaml`: one command step, logs, success.
- `examples/workflows/smoke-approval.yaml`: command -> approval -> command.
- `examples/workflows/smoke-pushback.yaml`: command -> approval push-back -> rerun with reviewer input.
- `examples/workflows/smoke-secret-redaction.yaml`: inject test secret, print it, verify redaction.
- `examples/workflows/smoke-worktree.yaml`: create worktree, run command in worktree, cleanup.
- `examples/workflows/smoke-docker.yaml`: Docker runner with explicit mounts and process-exit completion.
- `examples/workflows/smoke-queue.yaml`: two runs contend for the same workspace queue and do not overlap.

Required commands:

```bash
go test ./...
agents workflow validate --file examples/workflows/smoke-shell.yaml
agents run create --workflow examples/workflows/smoke-shell.yaml --wait --json
agents run create --workflow examples/workflows/smoke-approval.yaml --json
agents run approve <run_id> --step <step_id> --comment "smoke approval"
agents run push-back <run_id> --step <step_id> --input FEEDBACK="smoke revision"
agents audit list --run <run_id> --json
```

## 20. Must Not Do In Early Phases

- Do not fork Dagu or copy GPL-3.0 code into this repository.
- Do not make Scion the core execution engine.
- Do not make OpenASE, Plane, OpenProject or custom PM selection a blocker for execution MVP.
- Do not let PM layer own shell execution, secrets, logs, runner lifecycle or audit internals.
- Do not copy `.env`, `secrets/`, credential directories or full `$HOME` into worktrees by default.
- Do not build a custom AI chat UI.
- Do not dynamically load untrusted marketplace plugins or runners in MVP.
- Do not make MCP gateway, AI proxy, Kubernetes, enterprise RBAC or visual workflow editor P0.
- Do not replace CI/CD in MVP; task-linked gates and external CI references are enough.
- Do not hide failures by overwriting logs or run attempts.

## 21. Definition Of Done For The Execution MVP

Execution MVP is done when all of the following are true:

- [ ] A user can run a workflow through CLI with no PM UI installed.
- [ ] Run lifecycle is durable and survives service restart.
- [ ] Shell, tmux and Docker runners support start, status, cancel, logs and cleanup.
- [ ] Workflow validation supports dependencies, retries, approvals and cleanup steps.
- [ ] Known injected secrets are redacted in live and stored logs.
- [ ] SSE log streaming and WebSocket TTY proxy work for supported runners.
- [ ] Worktree isolation works for coding task workflows.
- [ ] Audit events link runner starts/stops/failures, approvals and secret use to run/workspace/project refs.
- [ ] Failed steps can be retried without deleting prior attempts.
- [ ] All P0 security requirements from `PRODUCT_REQUIREMENTS.md` are covered by tests or explicit gates.

## 22. Migration Notes From Replaced Plans

- Preserve from `plans/001-init.md`: filesystem observability, worktree isolation, watcher/watchdog lessons, direct CLI completion, process-exit completion and repo-local local-mode simplicity.
- Preserve from `plans/002-override.md`: status is separate from role, scheduler validates instead of reasoning, Transition Service is the only state mutator, role configs and workflow configs are separate, credentials are proxy-first later.
- Preserve from `plans/002-web-ui-projects.md`: TTY through xterm.js, SQLite as index/cache for UI, local/server modes, AI CLI integration details and provider profile knowledge.
- Override all three old plans where they make Web UI, PM layer, MCP, AI proxy, Kubernetes or enterprise RBAC earlier than the standalone execution MVP.
