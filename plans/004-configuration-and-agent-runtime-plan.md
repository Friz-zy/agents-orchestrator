# Plan 004: Configuration Model And AI CLI Runtime

Status: implementation plan
Date: 2026-06-17
Depends on: `docs/adr/004-configuration-and-agent-runtime.md`, `docs/adr/002-minimal-cli-surface.md`, `docs/adr/003-storage-backend.md`, `docs/adr/005-project-namespace.md`

## Goal

Implement the configuration and runtime model needed to run Kilo CLI, OpenCode CLI, and future AI CLIs as controlled `AgentSession` attempts under Agents Orchestrator.

The plan must preserve:

- Project namespace as the organizing model.
- SQLite as structured source of truth.
- Files under `~/.agents/projects/<slug>/` for runtime artifacts and desired config inputs.
- Git repos as source resources only, with no live task state sync.
- Task/AgentSession separation.
- Safe worktree, secret, log, approval, and audit defaults.

## Implementation Principles

- Human-authored config files are inputs; effective runtime snapshots in SQLite are authoritative for what ran.
- The orchestrator owns task/session status. Kilo/OpenCode native session stores are artifacts or projections only.
- The runner starts, supervises, logs, cancels, attaches, and cleans up. It does not understand Kilo/OpenCode semantics.
- The AI CLI harness renders argv/env/native config/prompt/result contract for Kilo/OpenCode/generic CLIs.
- Result collectors normalize completion from protocol events, direct API, private result files, JSON stdout, exports, and exit codes.
- Stdout/stderr are logs, not control-plane authority. Private result files or scoped API calls are preferred.
- Agents may request/propose changes through a scoped API; the Transition Service validates and applies or rejects.
- Containers must use an init/supervisor shim as PID 1 once Docker is implemented.

## Phase 0 - Documentation And Decision Cleanup

Owner roles: Tech Lead, Solution Architect, Technical Writer

- [x] Moved `plans/003-project-namespace.md` to `docs/adr/005-project-namespace.md`, resolving the duplicate `ADR-003` numbering.
- [x] Keep this plan linked from `plans/001-implementation-plan.md` after ADR-004 is accepted.
- [x] Add a terminology migration table to current docs:
  - `tasks_branch` -> removed; SQLite/Event/Audit state only.
  - `pipeline` -> `workflow`.
  - `watchdog` -> reconciler/session liveness supervisor.
  - `workspace` -> external PM/IAM term only; internal grouping is Project.
  - `run` -> CLI shortcut verb only; domain entity is AgentSession.
- [x] Refresh `ai-agents.md` from current Kilo/OpenCode docs:
  - Kilo CLI package `@kilocode/cli`, `kilo run`, `kilo serve`, `kilo daemon`, `KILO_CONFIG`, `KILO_CONFIG_DIR`, `KILO_CONFIG_CONTENT`, `.kilo/agent(s)/*.md`.
  - OpenCode `opencode run --format json`, `--agent`, `--model`, `--dir`, `--attach`, `opencode serve`, `opencode acp`, `opencode export --sanitize`, `OPENCODE_CONFIG`, `OPENCODE_CONFIG_DIR`, `OPENCODE_CONFIG_CONTENT`, `.opencode/agents/*.md`.
- [x] Add operator docs for the new config model: desired config files vs effective SQLite snapshots.
- [x] Add examples under `examples/`, not active `.opencode/` config in the repo.

Exit criteria:

- [x] New ADR and this plan are reviewed.
- [x] Docs do not present legacy config sections as current behavior.
- [x] Kilo/OpenCode docs references are captured in `ai-agents.md` or a dedicated integration doc.

## Phase 1 - Config Schema And Effective Snapshots

Owner roles: Backend Engineer, Tech Lead

### Schema

- [x] Add SQLite migrations for:
  - `config_sources`.
  - `effective_config_snapshots`.
  - `session_invocations`.
  - `session_results`.
  - optional `stream_records` metadata if log metadata is not already represented.
- [x] Add `effective_config_snapshot_id`, `worktree_ref`, `result_ref`, `runner_phase`, `agent_activity`, and `status_detail` to `agent_sessions` if not already present.
- [x] Add `project_id` to all structured tables that still lack it: tasks, agent_sessions, approvals, plans, artifacts, events, audit records, config sources, snapshots, results.
- [x] Keep deprecated `workspace_id` fields only as internal compatibility fields where unavoidable. Do not expose them in new config/API examples.

### Resolver

- [x] Implement project-chain config resolver:
  - load root-to-leaf project chain;
  - load `config.yaml` and referenced typed config files;
  - deep-merge with child override semantics;
  - reject loops and depth over 10;
  - record source ids and hashes.
- [x] Implement strict validation:
  - reject unknown keys by default;
  - reject deprecated keys: `tasks_branch`, `pipeline`, `watchdog`, repo-local runtime paths;
  - reject empty binaries;
  - reject missing runner/CLI/profile references;
  - reject autonomous profiles without a result collector;
  - reject implicit full-home mounts and known credential directories.
- [x] Persist effective config snapshots before `AgentSession` start.
- [x] Ensure snapshots contain no plaintext secrets.

### Config Model

- [x] Add typed Go structs or equivalent schema for:
  - `ProjectConfig`.
  - `ResourceConfig`.
  - `WorktreePolicy`.
  - `WorkflowConfig`.
  - `RunnerProfile`.
  - `CLIProfile`.
  - `AgentProfile`.
  - `AgentRoleTemplateRef`.
  - `ResultCollectorConfig`.
  - `PolicyConfig`.
- [x] Add `agents config validate <project>` or equivalent command/API.
- [x] Add `agents config effective <project>` output that shows inherited values, source ids, overrides, and warnings without secrets.

Verification:

- [x] Unit tests for parent/child config merge and override order.
- [x] Unit tests for deprecation rejection.
- [x] Unit tests proving snapshots are immutable when config files change after session start.
- [x] Unit tests proving secret values are not present in snapshot JSON.

## Phase 2 - Worktree Policy Implementation

Owner roles: Backend Engineer, DevOps/Platform Engineer

- [x] Implement orchestrator-owned worktree creation before agent launch.
- [x] Support `strategy: none | project_worktree | direct_mount | clone` with only `none` and `project_worktree` enabled in MVP.
- [x] Support selected `git_repo` resource and deterministic branch template.
- [x] Implement setup commands after worktree creation with timeout and logs.
- [x] Implement cleanup policy: `keep`, `cleanup_on_success`, `cleanup_after_review`, `manual`.
- [x] Implement deny/copy/symlink path rules.
- [x] Persist worktree path, resource id, branch name, base ref, and cleanup status on session invocation/artifacts.
- [x] Show worktree path/branch in `agents task show --with-sessions`.

Verification:

- [x] Smoke test creates worktree outside repo data paths.
- [x] `.env`, `.ssh`, `.aws`, `secrets/`, provider homes, and full home are not copied/mounted by default.
- [x] Failed setup leaves worktree available for inspection and marks session/task with clear status.
- [x] Cleanup policy is honored and audited.

## Phase 3 - Runner And Harness Split

Owner roles: Backend Engineer, DevOps/Platform Engineer

### Interfaces

- [x] Define `Runner` as process/runtime lifecycle only:
  - `Start(ctx, StartRequest)`.
  - `Status(ctx, sessionID)`.
  - `Logs(ctx, sessionID, follow)`.
  - `Cancel(ctx, sessionID, signal)`.
  - `Attach(ctx, sessionID)`.
  - `Cleanup(ctx, sessionID)`.
- [x] Remove or deprecate runner request fields such as `RunID`, `StepID`, and `WorkspaceID` in favor of `TaskID`, `SessionID`, and `ProjectID`.
- [x] Define `AgentHarness`:
  - `Prepare(ctx, HarnessPrepareRequest) (*HarnessInvocation, error)`.
  - `ResultCollectors() []ResultCollector`.
- [x] Define `ResultCollector`:
  - `Collect(ctx, session, invocation) (*SessionResult, error)`.

### Host Shell Runner

- [x] Launch argv arrays directly; avoid shell-string interpolation unless explicitly configured.
- [x] Start process groups for cancellation.
- [x] Capture stdout/stderr separately with sequence/timestamps.
- [x] Close stdin by default or feed from explicit prompt file.
- [x] Write wrapper heartbeat and process metadata.

### Tmux Runner

- [x] Create named tmux sessions using orchestrator session id.
- [x] Start in worktree cwd.
- [x] Capture PTY transcript through `pipe-pane` or equivalent durable recorder.
- [x] Support attach/detach for local CLI and future WebSocket terminal.
- [x] Cancel by sending interrupt, then terminating process group/session.
- [x] Reconcile by tmux session existence, heartbeat, and result file.

Verification:

- [x] Fake command smoke test: stdout/stderr captured and redacted.
- [x] Long-running command canceled cleanly.
- [x] Tmux session survives orchestrator restart and is reconciled.
- [x] Unsupported attach returns explicit error for shell runner.

## Phase 4 - Kilo CLI Profile Adapter

Owner roles: Backend Engineer, Tech Lead

- [ ] Add `cli_profile.kind = kilo` adapter.
- [ ] Add binary detection and version capture: `kilo --version` where available.
- [ ] Add flag probing through `kilo --help` / `kilo run --help` and store supported capabilities.
- [ ] Support basic documented launch: `kilo run "<task>"`.
- [ ] Support optional flags only after probing: model, agent, attach, prompt-file, output/json if available in installed version.
- [ ] Generate isolated Kilo config under project data dir:
  - `kilo.jsonc` or `kilo.json` as needed;
  - `.kilo/agent/*.md` generated per session or per project source;
  - `KILO_CONFIG`, `KILO_CONFIG_DIR`, or `KILO_CONFIG_CONTENT` injection.
- [ ] Do not mutate user global Kilo config.
- [ ] Do not trust repo `.kilo/` config unless config import/trust policy explicitly allows it.
- [ ] Map orchestrator `AgentProfile` permissions to Kilo permission shape.
- [ ] Persist generated Kilo config refs and hashes in `session_invocations`.
- [ ] Collect results through result file and exit code in MVP; add native export/session capture later if stable.

Verification:

- [ ] Fake `kilo` binary tests for argv/env rendering.
- [ ] Optional real Kilo smoke test guarded by environment flag and local auth availability.
- [ ] `agents doctor` reports missing Kilo binary, unsupported flags, missing auth/config, and unsafe generated permissions.

## Phase 5 - OpenCode CLI Profile Adapter

Owner roles: Backend Engineer, Tech Lead

- [ ] Add `cli_profile.kind = opencode` adapter.
- [ ] Add binary detection and version capture: `opencode --version`.
- [ ] Support documented launch:
  - `opencode run [message..] --format json --agent <name> --model <provider/model> --dir <worktree>`.
- [ ] Support `opencode run --attach <url>` only in later server mode.
- [ ] Generate isolated OpenCode config under project data dir:
  - `opencode.jsonc` or `opencode.json`;
  - `.opencode/agents/*.md` generated per session or per project source;
  - `OPENCODE_CONFIG`, `OPENCODE_CONFIG_DIR`, or `OPENCODE_CONFIG_CONTENT` injection.
- [ ] Do not mutate user global OpenCode config.
- [ ] Do not trust repo `opencode.json` or `.opencode/` config unless config import/trust policy explicitly allows it.
- [ ] Map orchestrator `AgentProfile` permissions to OpenCode `permission` shape.
- [ ] Parse `--format json` output as evidence and transcript/result metadata, not as uncontrolled state mutation.
- [ ] Capture `opencode export [sessionID] --sanitize` as optional artifact once session id is available and version behavior is validated.

Verification:

- [ ] Fake `opencode` binary tests for argv/env rendering and JSON event parsing.
- [ ] Invalid JSON output fails the session or marks it needs review, never succeeded.
- [ ] Optional real OpenCode smoke test guarded by environment flag and local auth availability.
- [ ] `agents doctor` reports missing OpenCode binary, unsupported flags, missing auth/config, and unsafe generated permissions.

## Phase 6 - Agent-To-Orchestrator API And Result Channels

Owner roles: Backend Engineer, Security Engineer

### Scoped Agent API

- [ ] Issue short-lived per-session token with task id, session id, runner id, agent profile id, expiry, jti, and scopes.
- [ ] Prefer Unix socket or credential helper over env token where practical.
- [ ] If token materialization is needed, write a `0600` file outside worktree and redact the value.
- [ ] Implement endpoints or local CLI helpers:
  - `POST /v1/agent/session/result`.
  - `POST /v1/agent/artifacts`.
  - `POST /v1/agent/comments`.
  - `POST /v1/agent/tasks/propose`.
  - `POST /v1/agent/sessions/spawn`.
- [ ] Enforce policy scopes:
  - `child_task_create: deny | draft | allow`.
  - `child_session_spawn: deny | approval_required | allow`.
  - `task_status_update: deny | propose | allow`.
  - `artifact_upload: allow | deny`.
- [ ] All agent requests become events: requested, applied, rejected.

### Result File

- [ ] Inject `AGENTS_RESULT_PATH` pointing to a runner-owned path outside repo/worktree when possible.
- [ ] Add session nonce or HMAC if the result path is writable from the worktree/container.
- [ ] Validate JSON schema, size limits, artifact path boundaries, session id, task id, and final status enum.
- [ ] Make duplicate result submission idempotent.
- [ ] Define result collector priority:
  1. protocol structured result;
  2. direct API or completion command;
  3. private result file;
  4. exit code;
  5. legacy stdout marker.

### Transition Service

- [ ] Centralize Task, AgentSession, Approval, Event, AuditRecord mutations behind Transition Service.
- [ ] Validate state transitions.
- [ ] Prevent agent approval decisions.
- [ ] Default successful autonomous sessions to Task `review`, not `done`, unless explicit policy allows auto-done.

Verification:

- [ ] Prompt-injection fixtures that try to forge `done`, approve gates, create privileged tasks, or leak tokens are rejected.
- [ ] Agent-created artifacts cannot reference paths outside worktree/artifact dirs.
- [ ] Token is revoked on session end and rejected after expiry.
- [ ] Audit records distinguish agent requested vs system applied transitions.

## Phase 7 - Standard IO, Logs, Redaction, Artifacts

Owner roles: Backend Engineer, Security Engineer, QA Engineer

- [ ] Implement normalized stream records for stdout, stderr, pty, stdin, protocol, diagnostics.
- [ ] Redact before live stream and persistence.
- [ ] Register known secrets and common encodings before process launch.
- [ ] Store redacted logs as default; raw logs only if retention policy allows.
- [ ] Treat stdin retention as disabled by default.
- [ ] Split protocol stdout from human logs for ACP/server adapters.
- [ ] Add artifact collector with allowlisted globs and size limits.
- [ ] Add `agents session logs <session_id> --follow` using stored stream sequence.
- [ ] Add `agents artifacts list --task <task_id>` and download behavior if not already done.

Verification:

- [ ] Secret printed to stdout is redacted in live, stored, downloaded logs.
- [ ] Secret in stderr and JSON event output is redacted.
- [ ] PTY output with ANSI sequences is redacted.
- [ ] Stdin is not retained unless policy enables it.
- [ ] Artifact preview redacts known secrets.

## Phase 8 - Session Lifecycle, Retry, Reconciliation

Owner roles: Backend Engineer, DevOps/Platform Engineer, QA Engineer

- [ ] Implement status mapping from process/result/reconciliation to AgentSession status.
- [ ] Preserve Task and AgentSession state machine separation.
- [ ] Retry creates a new AgentSession attempt and preserves all prior logs/artifacts/results.
- [ ] Implement startup reconciliation:
  - shell process group/pid + start time + heartbeat;
  - tmux session existence + heartbeat/result file;
  - future container id + inspect + result file.
- [ ] Emit events for reconciliation decisions.
- [ ] Implement stale lock/session cleanup without a legacy user-facing watchdog config.
- [ ] Add `runner_phase`, `agent_activity`, and `status_detail` for user-readable diagnosis.

Verification:

- [ ] Orchestrator restart during running shell command reconciles state.
- [ ] Orchestrator restart during tmux session keeps session attachable or marks clear failure.
- [ ] Retry does not overwrite previous attempt logs.
- [ ] Failed session does not automatically fail the Task.

## Phase 9 - Docker Runner With Init/Supervisor Shim

Owner roles: DevOps/Platform Engineer, Backend Engineer, Security Engineer

Do not start this phase until Phases 1-8 pass smoke tests.

- [ ] Define container runner profile schema:
  - image/digest;
  - user/uid/gid;
  - mounts;
  - env allowlist;
  - resource limits;
  - network policy;
  - result/artifact mount;
  - synthetic HOME.
- [ ] Implement init/supervisor shim as PID 1:
  - signal forwarding;
  - child reaping;
  - heartbeat;
  - stdout/stderr/PTY capture;
  - result JSON writing;
  - secret cleanup;
  - artifact manifest.
- [ ] Deny raw AI CLI as PID 1 for agent sessions by default.
- [ ] Deny Docker socket, privileged containers, host PID/IPC, host network by default.
- [ ] Add cleanup by orchestrator labels.

Verification:

- [ ] Containerized agent handles SIGTERM and escalates to SIGKILL.
- [ ] Zombie child processes are reaped.
- [ ] Full home mount is rejected.
- [ ] Secret temp files are cleaned up.
- [ ] Container state reconciles after orchestrator restart.

## Phase 10 - Native Server And Protocol Adapters

Owner roles: Backend Engineer, DevOps/Platform Engineer, Tech Lead

Do not start this phase until process-per-session Kilo/OpenCode adapters are stable.

- [ ] Spike Kilo `serve`/daemon adapter:
  - owned server process;
  - port allocation;
  - auth handling;
  - directory/worktree isolation;
  - session start/status/cancel mapping;
  - event/SSE capture if available.
- [ ] Spike OpenCode `serve` adapter:
  - owned server process;
  - `opencode run --attach`;
  - HTTP event/session mapping;
  - sanitized export as artifact.
- [ ] Spike OpenCode ACP adapter:
  - NDJSON client;
  - request/response correlation;
  - protocol transcript capture;
  - cancellation mapping;
  - restart behavior definition.
- [ ] Keep process-per-session adapter as fallback.

Verification:

- [ ] Protocol adapter conformance tests with recorded fixtures.
- [ ] Server adapter does not share state across unrelated projects by default.
- [ ] Owned servers are cleaned up without stopping user-managed daemons.

## Phase 11 - CLI, Doctor, UX, Documentation

Owner roles: Product Manager, Tech Lead, Technical Writer, Backend Engineer

- [ ] Add or update commands:
  - `agents init` generates default project config and detects Kilo/OpenCode.
  - `agents doctor` validates data dir, SQLite, worktree policy, secrets, Kilo/OpenCode binaries, supported flags, and generated config.
  - `agents config effective <project>` shows inherited config and warnings.
  - `agents agent profile list` lists available agent profiles.
  - `agents session start <task_id> --agent <profile>` starts with selected AgentProfile.
  - `agents task show <id> --with-sessions --with-artifacts` shows status/result/log/worktree summary.
- [ ] Add first-run docs:
  - initialize from repo;
  - run Kilo profile;
  - run OpenCode profile;
  - inspect logs;
  - inspect worktree;
  - retry session;
  - review artifacts.
- [ ] Add safe-to-commit/safe-to-backup table.
- [ ] Add multi-repo project example.
- [ ] Add generated config examples under `examples/`.
- [ ] Update README only after implementation and CLI flags are validated.

Verification:

- [ ] First local executable task under 15 minutes from install.
- [ ] Doctor reports actionable fixes for missing Kilo/OpenCode binary/auth/config.
- [ ] Docs avoid legacy nouns except in migration notes.

## Cross-Phase Test Matrix

- [ ] Unit: config merge, schema validation, deprecated key rejection.
- [ ] Unit: Kilo/OpenCode argv/env rendering with fake binaries.
- [ ] Unit: result JSON validation and invalid stdout rejection.
- [ ] Unit: Transition Service state machine validation.
- [ ] Integration: shell runner success/failure/cancel/logs.
- [ ] Integration: tmux runner attach/detach/reconcile.
- [ ] Integration: worktree create/setup/cleanup.
- [ ] Integration: log redaction across stdout/stderr/pty/json/artifacts.
- [ ] Security: prompt injection attempts to forge status/approval/child tasks fail.
- [ ] Optional smoke: real Kilo CLI if `AGENTS_SMOKE_KILO=1` and auth/binary available.
- [ ] Optional smoke: real OpenCode CLI if `AGENTS_SMOKE_OPENCODE=1` and auth/binary available.
- [ ] Later smoke: Docker shim lifecycle.
- [ ] Later smoke: OpenCode serve/ACP adapters.

## Acceptance Criteria

- [ ] Project config resolves through parent chain and stores immutable effective snapshot per session.
- [ ] Repo stores only `.agents/project-id` by default.
- [ ] Kilo/OpenCode are selectable AgentProfiles with generated per-session native config.
- [ ] Orchestrator task/session state does not depend on Kilo/OpenCode native DBs.
- [ ] AgentSession lifecycle is durable and reconcilable after restart.
- [ ] Logs are captured, redacted, sequenced, and linked to Task/AgentSession.
- [ ] Result collectors are deterministic and stdout is not authoritative for new sessions.
- [ ] Agents can propose or request actions through scoped API, but Transition Service is the only mutator.
- [ ] Docker uses init/supervisor as PID 1 when implemented.
- [ ] Legacy config fields are rejected or migration-only.
