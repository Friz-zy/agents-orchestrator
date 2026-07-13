# ADR-004: Project Configuration And AI CLI Runtime

Date: 2026-06-17
Status: Accepted
Related documents: `README.md`, `PRODUCT_REQUIREMENTS.md`, `USER_FLOWS_AND_STORIES.md`, `plans/001-implementation-plan.md`, `docs/adr/005-project-namespace.md`, `docs/adr/001-execution-layer.md`, `docs/adr/002-minimal-cli-surface.md`, `docs/adr/003-storage-backend.md`, `plans/004-configuration-and-agent-runtime-plan.md`, `docs/ai-agents.md`, `docs/terminology-migration.md`

---

## Context

Agents Orchestrator is a project-scoped execution control plane. The current architecture uses:

- `Project` as the organizing namespace. A project can contain many git repositories, local directories, MCP servers, data sources, tasks, and child projects.
- SQLite as the source of truth for structured domain state.
- Filesystem storage under `~/.agents/projects/<slug>/` for logs, artifacts, generated runtime files, worktrees, project config inputs, and temporary files.
- Git repositories only as source-code resources, with `.agents/project-id` as the marker file. Git is not the live task database.
- `Task` as the durable work item and `AgentSession` as an execution attempt.

The previous filesystem-oriented configuration concepts (`system.agents_root`, `tasks_branch`, `pipeline`, `watchdog`, repo-local runtime state) are legacy inputs only. They must not define the current configuration model.

This ADR decides:

1. The target project configuration model.
2. How desired config files relate to SQLite runtime snapshots.
3. How Kilo CLI and OpenCode CLI are launched and configured.
4. Whether agents receive an orchestrator API/tool or only return structured output.
5. How runner lifecycle, containers, stdin/stdout/stderr, logs, results, and status updates work.

## Current External CLI Findings

These findings were collected from current public documentation during the ADR review.

### Kilo CLI

Sources: `https://kilo.ai/cli`, `https://www.npmjs.com/package/@kilocode/cli`, `https://kilo.ai/docs/contributing/architecture/cli-runtime`, `https://kilo.ai/docs/contributing/architecture/config-schema`.

- Install package: `npm install -g @kilocode/cli`; command name is `kilo`.
- Basic one-off task command documented by npm: `kilo run "<task>"`.
- Kilo runtime includes interactive TUI (`kilo`), headless run (`kilo run`), explicit server (`kilo serve`), local daemon, and attach/run-against-server paths.
- Kilo config files use `kilo.json` or `kilo.jsonc`; editor schema is `https://app.kilo.ai/config.json`.
- Runtime config precedence includes global config, `KILO_CONFIG`, project config/directories, `KILO_CONFIG_DIR`, `KILO_CONFIG_CONTENT`, organization config, managed config, and runtime flag-derived behavior.
- Agent files can be defined in `.kilo/agent/*.md` or `.kilo/agents/*.md` with frontmatter such as `description`, `mode`, `model`, `steps`, `hidden`, `color`, and `permission`.
- Kilo has local `kilo serve` HTTP/SSE behavior and directory-keyed local runtime instances. It also has its own SQLite/session storage, which is not an Agents Orchestrator source of truth.

### OpenCode CLI

Sources: `https://open-code.ai/en/docs/cli`, `https://open-code.ai/en/docs/config`, `https://open-code.ai/en/docs/agents`.

- Default `opencode` starts the TUI; `opencode run [message..]` runs non-interactively.
- `opencode run` supports `--model`, `--agent`, `--file`, `--format default|json`, `--title`, `--attach`, `--dir`, `--continue`, `--session`, and `--dangerously-skip-permissions`.
- `opencode serve` starts a headless HTTP server; `opencode run --attach http://localhost:4096 ...` can reuse a running server.
- `opencode acp` starts an Agent Client Protocol server over stdin/stdout using NDJSON.
- `opencode export [sessionID] --sanitize` exports session JSON and can be captured as a sanitized artifact.
- OpenCode config files use `opencode.json` or `opencode.jsonc`; editor schema is `https://opencode.ai/config.json`.
- Config precedence includes remote `.well-known/opencode`, global config, `OPENCODE_CONFIG`, project config, `.opencode` directories, `OPENCODE_CONFIG_CONTENT`, managed config, and macOS managed preferences.
- Agent files can be defined in `.opencode/agents/*.md` with frontmatter such as `description`, `mode`, `model`, and `permission`.
- OpenCode defaults to allowing operations unless configured otherwise; Orchestrator policy must remain authoritative.

## Decision Drivers

- Preserve Project namespace and SQLite source-of-truth decisions.
- Keep config reviewable by humans but make execution snapshots immutable and queryable.
- Keep Kilo/OpenCode as external AI CLI runtimes, not as the orchestrator's task/session database.
- Support local-first execution quickly while allowing Docker, server, ACP, Scion, Kubernetes, and remote brokers later.
- Avoid live git task sync and status commits.
- Prevent secret leakage through logs, stdin, native CLI config, provider caches, worktrees, or container mounts.
- Make session lifecycle, retry, cancellation, reconciliation, result collection, and audit deterministic.
- Avoid user-facing terminology from legacy models: `tasks_branch`, `pipeline`, `watchdog`, `workspace`, and `run` as domain nouns.

## Decisions

### 1. Configuration Source Of Truth

Human-authored config files are desired-state inputs. SQLite stores the effective runtime truth.

- Project config is read from the project data directory, not from the source repo by default.
- Repo-local config imports may be added later, but imported files become config sources and are snapshotted before execution.
- Every session references an immutable effective config snapshot stored in SQLite.
- A running session never depends on live config files after start.
- Effective config snapshots never contain plaintext secret values.

### 2. Configuration Taxonomy

Configuration is split into typed domains:

- `project`: metadata, resource defaults, config inheritance behavior.
- `resources`: `git_repo`, `local_dir`, `mcp_server`, `data_source` bindings.
- `worktrees`: source isolation strategy, branch naming, base ref, dependency setup, cleanup, deny/copy/symlink rules.
- `workflows`: versioned YAML templates, defaults by task kind, validation rules, retry/approval/artifact behavior.
- `runner_profiles`: technical runtime substrate: shell, tmux, docker, scion, kubernetes, protocol adapters.
- `cli_profiles`: external AI CLI adapter details: Kilo, OpenCode, generic command, future Claude/Codex.
- `agent_profiles`: user-selectable profile combining a CLI profile, runner profile, role template, mode, permissions, secrets, and result contract.
- `agent_role_templates`: harness-agnostic prompt/persona/output templates.
- `result_collectors`: result-file, exit-code, JSON-stdout, protocol, export, and artifact collector policies.
- `policy`: permissions, approval gates, secret scope, log retention, mounts, env allowlist, concurrency, and deprecation handling.

`pipeline` is not a configuration noun. Use `workflows`.

### 3. Filesystem Layout

Default layout under the data dir:

```text
~/.agents/
  agents.db
  keyfile
  projects/
    <slug>/
      project.yaml
      config.yaml
      config-sources/
      generated-config/
        <session-id>/
          kilo/
          opencode/
      workflows/
      agent-roles/
      runner-profiles/
      agent-profiles/
      logs/<task-id>/<session-id>/
      artifacts/<artifact-id>/
      worktrees/<task-id>/
      state/<session-id>/
      tmp/<session-id>/
```

Git repositories store only `.agents/project-id` unless a later explicit config-import feature is enabled.

### 4. Worktree Policy

The orchestrator owns worktree lifecycle. Workflows do not create/remove git worktrees with arbitrary shell snippets.

Default coding sessions use project-owned worktrees under `~/.agents/projects/<slug>/worktrees/<task-id>/`.

Worktree policy must support:

- `strategy`: `none | project_worktree | direct_mount | clone`.
- selected project resource (`git_repo` name/id).
- `base_ref` and deterministic `branch_template`.
- `setup` commands after worktree creation.
- `cleanup_policy`: `keep | cleanup_on_success | cleanup_after_review | manual`.
- `reuse_policy`: `deny_dirty | warn_dirty | allow`.
- explicit `copy` and `symlink` allowlists.
- denied paths: `.env`, `secrets/`, `.ssh/`, `.aws/`, provider homes, full `$HOME` by default.

### 5. Runner, CLI Profile, Agent Profile, Role Template Boundaries

The layers are separate:

- `RunnerProfile`: how a process/container/protocol endpoint is started and supervised.
- `CLIProfile`: how a concrete AI CLI is invoked and configured.
- `AgentProfile`: selectable orchestrator profile combining role, CLI, runner, mode, secrets, policy, and result collector.
- `AgentRoleTemplate`: prompt/persona/output instructions that do not name images, local credential paths, or runner details.

This allows the same role template to run under Kilo, OpenCode, or another CLI, and the same CLI profile to run under shell, tmux, or Docker when capabilities match.

### 6. Agent API/Tool Versus Structured Output

Use both, but with strict authority partitioning.

Authoritative session completion is runner-owned:

1. protocol result event, when a protocol adapter is used;
2. direct `agents session complete` or local agent API call, when allowed;
3. private result file under runner-owned session state;
4. process exit code fallback;
5. stdout markers only for legacy compatibility/import.

Agents may receive a scoped orchestrator API/tool only for narrowly scoped session-local intents:

- publish artifact by allowlisted path;
- write progress/comment;
- request approval;
- propose task status;
- propose child tasks;
- request child session spawn when policy allows.

Agents must not directly:

- approve or reject approvals;
- mutate audit records;
- read plaintext secrets;
- mutate runner/profile/project config;
- delete artifacts;
- mark a task `done` unless explicit policy and Transition Service validation allow it.

All writes go through a Transition Service that validates state machines, policy, scope, idempotency, and audit events.

### 7. Kilo/OpenCode Adapter Strategy

Kilo and OpenCode are `cli_profile` adapter targets, not runner types.

MVP uses process-per-session launch:

- Kilo: launch with `kilo run "<task>"` or prompt-file/flag variants only after `agents doctor` verifies local CLI flags for the installed version.
- OpenCode: launch with `opencode run [message..] --format json --agent <name> --model <provider/model> --dir <worktree>` when configured.
- Interactive sessions use tmux/PTY and the CLI TUI when needed.
- Per-session native config is generated under `generated-config/<session-id>/` and injected through `KILO_CONFIG*` or `OPENCODE_CONFIG*` mechanisms.

Later adapters may use:

- `kilo serve` or Kilo daemon for warm local backends;
- `opencode serve` plus `opencode run --attach`;
- `opencode acp` NDJSON over stdin/stdout;
- sanitized `opencode export` or Kilo export paths as artifact collectors.

Native Kilo/OpenCode storage may be captured or exported as artifacts, but it is never authoritative for Agents Orchestrator task/session state.

### 8. Container Runtime

Docker/container runners must use an init/supervisor process as PID 1 by default. Running the AI CLI directly as PID 1 is allowed only for simple one-shot command steps that do not require child reaping, graceful cancel, TTY attach, secret cleanup, or result-file supervision.

Supervisor responsibilities:

- forward signals to child process groups;
- reap children;
- preserve child exit code;
- start log capture before child launch;
- materialize and clean up SecretRefs;
- create heartbeat/status markers;
- write result JSON and artifact manifest;
- enforce timeout and escalation;
- emit lifecycle events.

Default container policy:

- synthetic HOME;
- no full `$HOME`, `.ssh`, `.aws`, provider cache, Docker socket, privileged mode, host PID/IPC, or host network by default;
- explicit reviewed mounts;
- resource limits;
- rootless/unprivileged user where possible;
- tmpfs for transient secret files.

### 9. Standard IO And Log Contract

Every runner must produce normalized stream records.

For pipe-based runs:

- capture stdout and stderr separately;
- timestamp and sequence chunks;
- apply redaction before live stream and persistence;
- enforce max line/chunk/output sizes;
- close stdin unless explicitly configured.

For PTY/tmux runs:

- capture a `pty` stream; stdout/stderr separation is not guaranteed;
- use tmux pipe/recorder behavior, not only scrollback snapshots;
- terminal attach permission is separate from log view permission.

For protocol runs such as ACP:

- stdout is protocol transport, not human log output;
- capture protocol frames separately from process diagnostics;
- stderr remains process diagnostics.

Stdin/user input is not retained by default. If retention is enabled, it is treated as sensitive transcript data and redacted like logs.

## Target Configuration Example

```yaml
version: 1

project:
  max_parent_depth: 10
  default_task_kind: task

resources:
  git_repos:
    - id: backend
      name: backend-api
      uri: /repos/backend
    - id: frontend
      name: frontend-app
      uri: /repos/frontend

worktrees:
  default:
    strategy: project_worktree
    root: "${project_dir}/worktrees"
    resource_ref: backend
    base_ref: main
    branch_template: "agents/{task_id}-{slug}"
    setup:
      - id: deps
        command: ["make", "setup"]
        timeout_seconds: 600
    cleanup_policy: cleanup_after_review
    reuse_policy: deny_dirty
    deny_paths:
      - .env
      - secrets/
      - .ssh/
      - .aws/
      - ~/.config/kilo/
      - ~/.config/opencode/

workflows:
  paths:
    - workflows/*.yaml
  default_for_kind:
    task: coding-agent
    runbook: shell-runbook

runner_profiles:
  tmux-local:
    type: tmux
    capabilities: [tty, logs, cancel, replay, worktree, secrets_env, result_file]
    max_concurrent: 2
    timeout_seconds: 7200
    logs:
      mode: pty
      raw_retention: disabled

  shell-local:
    type: shell
    capabilities: [logs, cancel, worktree, secrets_env, result_file]
    max_concurrent: 2
    timeout_seconds: 3600
    logs:
      mode: split_stdout_stderr
      raw_retention: disabled

cli_profiles:
  kilo:
    kind: kilo
    binary: kilo
    argv:
      - run
      - "${prompt_file}"
    flag_probe:
      required: [run]
      optional: [--agent, --model, --attach]
    config_strategy:
      mode: generated_config_dir
      dir_env: KILO_CONFIG_DIR
      content_env: KILO_CONFIG_CONTENT
      output_subdir: generated-config/kilo

  opencode:
    kind: opencode
    binary: opencode
    argv:
      - run
      - --format
      - json
      - --dir
      - "${worktree_path}"
      - "${prompt_text}"
    flag_probe:
      required: [run, --format, --dir]
      optional: [--agent, --model, --attach]
    config_strategy:
      mode: generated_config_dir
      dir_env: OPENCODE_CONFIG_DIR
      content_env: OPENCODE_CONFIG_CONTENT
      output_subdir: generated-config/opencode

agent_role_templates:
  coder:
    path: agent-roles/coder.md
  reviewer:
    path: agent-roles/reviewer.md

agent_profiles:
  kilo-coder:
    cli_profile: kilo
    runner_profile: tmux-local
    role_template: coder
    default_mode: interactive
    model: "anthropic/claude-sonnet-4-5"
    permissions:
      child_task_create: draft
      child_session_spawn: approval_required
      task_status_update: propose
      artifact_upload: allow
    secret_refs:
      - secret://project/GITHUB_TOKEN
    result_collector: agent-result-file

  opencode-coder:
    cli_profile: opencode
    runner_profile: shell-local
    role_template: coder
    default_mode: autonomous
    model: "anthropic/claude-sonnet-4-5"
    native_agent: build
    permissions:
      child_task_create: draft
      child_session_spawn: approval_required
      task_status_update: propose
      artifact_upload: allow
    result_collector: opencode-json-plus-result-file

result_collectors:
  agent-result-file:
    type: result_file
    path: "${session_state_dir}/result.json"
    required_for_modes: [autonomous]
    optional_for_modes: [interactive]
    timeout_seconds: 30

  opencode-json-plus-result-file:
    type: chain
    collectors:
      - type: json_stdout
        format: opencode_events
        optional: true
      - type: result_file
        path: "${session_state_dir}/result.json"
        required: false
      - type: exit_code

policy:
  config:
    reject_unknown_keys: true
    reject_deprecated_keys: [tasks_branch, pipeline, watchdog]
    reject_missing_collector_for_autonomous: true
  mounts:
    deny_full_home: true
    deny_docker_socket: true
  logs:
    redact_known_secrets: true
    retain_raw_logs: false
  task_status:
    success_default: review
    allow_agent_done: false
```

## Result Contract

Preferred result JSON, written atomically to `AGENTS_RESULT_PATH` or equivalent private result file:

```json
{
  "schema_version": 1,
  "session_id": "sess_123",
  "task_id": "task_123",
  "status": "success",
  "summary": "Implemented the requested change and tests passed.",
  "outputs": {
    "tests": "passed"
  },
  "artifacts": [
    {
      "type": "summary",
      "name": "agent-summary",
      "path": "agent-summary.md"
    }
  ]
}
```

Validation rules:

- `session_id` and `task_id` must match the current session.
- `status` must be one of `success`, `failure`, `needs_input`, `approval_requested`, `canceled`, `timed_out`, `unknown`.
- artifact paths must stay under the session worktree or artifact directory.
- output size is bounded.
- duplicate result submissions are idempotent by session id and sequence/idempotency key.
- ambiguous or invalid results mark the session `failed` or `needs_review`, never `succeeded`.

## State Mapping

AgentSession state remains separate from Task state.

| Condition | AgentSession status | Default Task impact |
|---|---|---|
| queued by API | `queued` | unchanged or `running` by policy |
| runner accepted | `starting` | unchanged |
| process/tmux/container spawned | `running` | unchanged |
| agent or runner needs input | `waiting_for_input` | `blocked` only by policy |
| success result + valid collector | `succeeded` | `review` by default |
| failure result or non-zero exit without valid success | `failed` | unchanged or `blocked` by policy |
| user cancel | `canceled` | unchanged or `blocked` by policy |
| timeout | `timed_out` | unchanged or `blocked` by policy |
| reconciliation cannot verify state | `failed` or `running` with detail | event explains decision |

Agents may propose Task changes. The Transition Service applies or rejects them.

## Data Model Additions

Add these concepts to SQLite:

- `config_sources`: imported config files/templates with hash, validation status, and project id.
- `effective_config_snapshots`: merged config and policy used by a session, without plaintext secrets.
- `session_invocations`: argv, cwd, env key names, generated config refs, result contract, runner resource refs.
- `session_results`: normalized result collector outputs.
- `stream_records` or log metadata table: sequence, stream kind, byte offsets, redaction status, log refs.

`agent_sessions` should reference `effective_config_snapshot_id`, `worktree_ref`, `result_ref`, and detailed runner/agent status fields.

## Consequences

### Positive

- Config remains reviewable and typed while runtime remains durable and auditable.
- Kilo/OpenCode can be used quickly without making them the state store.
- Agent output is useful but not blindly trusted.
- Docker and protocol integrations can reuse the same snapshot/result contracts.
- Multi-repo projects and worktree isolation are first-class.
- Logs, artifacts, approvals, and status changes are tied to Tasks and AgentSessions.

### Negative

- More config concepts than the old single-file approach.
- Per-session generated native configs must be carefully implemented and validated.
- Two result channels (runner result and agent API) increase test surface.
- Kilo/OpenCode CLI flags can drift by version and require probing in `agents doctor`.
- Docker supervisor shim adds implementation cost later.

### Mitigations

- Provide generated defaults and `agents doctor` guidance.
- Start with process-per-session shell/tmux MVP.
- Add Docker/protocol adapters only after local runner semantics pass smoke tests.
- Reject unsafe/deprecated config keys in validation.
- Store every effective launch spec and config snapshot.
- Add fake CLI fixtures for deterministic tests and optional real Kilo/OpenCode smoke tests.

## Non-Goals

- No live task sync through Git branches or YAML commits.
- No user-facing `pipeline` or `watchdog` config.
- No broad agent write token to mutate arbitrary tasks.
- No full home/provider credential mounts by default.
- No custom AI chat UI in MVP.
- No requirement to check `.kilo/` or `.opencode/` into application repositories.
- No protocol-first dependency on `kilo serve`, `opencode serve`, or `opencode acp` for MVP.

## Follow-Up Actions

1. Implement `plans/004-configuration-and-agent-runtime-plan.md`.
2. Fixed ADR numbering collision by moving `plans/003-project-namespace.md` into the ADR directory as `docs/adr/005-project-namespace.md`.
3. Update storage schema documentation to include Project namespace FKs and config snapshot tables.
4. Refresh `docs/ai-agents.md` with current Kilo/OpenCode CLI/config docs.
5. Update README Quick Start and configuration docs after contracts are implemented.
