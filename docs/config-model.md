# Configuration Model

## Desired Config vs Effective Snapshots

### Desired Config (Human-authored inputs)

- YAML files: `config.yaml` in `~/.agents/projects/<slug>/`
- Project chain inheritance: parent -> child deep merge
- Typed sub-configs can be inlined or referenced via `$ref`:
  - `worktree.yaml`
  - `runner.yaml`
  - `cli.yaml`
  - `agent.yaml`

### Effective Snapshots (SQLite authoritative records)

- Immutable snapshot captured before each AgentSession starts
- Contains the fully resolved, validated config
- Referenced by `effective_config_snapshot_id` in `agent_sessions`
- Never contains plaintext secrets

## Key Principle

Human-authored config files are **inputs** only. The authoritative record of what ran is the effective snapshot in SQLite. If a config file changes after session start, the running session is unaffected.

## Configuration Taxonomy

Configuration is split into typed domains (ADR-004 Section 2):

| Domain | Description | Key Fields |
|---|---|---|
| `project` | Metadata, resource defaults, config inheritance | `name`, `description`, `max_parent_depth`, `default_task_kind` |
| `resources` | git_repo, local_dir, mcp_server, data_source bindings | `git_repos[]`, `local_dirs[]`, `mcp_servers[]` |
| `worktrees` | Source isolation strategy, branch naming, cleanup | `strategy`, `resource_ref`, `base_ref`, `branch_template`, `setup[]`, `cleanup_policy`, `deny_paths[]` |
| `workflows` | Versioned YAML templates, defaults by task kind | `paths[]`, `default_for_kind` |
| `runner_profiles` | Technical runtime substrate: shell, tmux, docker, etc. | `type`, `capabilities[]`, `max_concurrent`, `timeout_seconds`, `logs.mode`, `logs.raw_retention` |
| `cli_profiles` | External AI CLI adapter: kilo, opencode, generic | `kind`, `binary`, `argv[]`, `flag_probe`, `config_strategy` |
| `agent_profiles` | User-selectable profile combining CLI, runner, role, mode, permissions | `cli_profile`, `runner_profile`, `role_template`, `default_mode`, `model`, `permissions`, `secret_refs[]`, `result_collector` |
| `agent_role_templates` | Harness-agnostic prompt/persona/output templates | `path` |
| `result_collectors` | Result-file, exit-code, JSON-stdout, protocol, export collectors | `type`, `path`, `required_for_modes[]`, `collectors[]` |
| `policy` | Permissions, approval gates, secret scope, log retention, deprecation | `config`, `mounts`, `logs`, `task_status` |

## Filesystem Layout

```text
~/.agents/
  agents.db                    # SQLite database
  keyfile                       # Encryption key
  projects/
    <slug>/
      project.yaml              # Project metadata and resource declarations
      config.yaml               # Main config with $ref references
      config-sources/           # Imported config files (snapshotted)
      generated-config/
        <session-id>/
          kilo/                  # Per-session generated Kilo config
          opencode/              # Per-session generated OpenCode config
      workflows/                 # Workflow YAML templates
      agent-roles/               # Agent role template Markdown files
      runner-profiles/           # (optional) separate runner profile files
      agent-profiles/            # (optional) separate agent profile files
      logs/<task-id>/<session-id>/
      artifacts/<artifact-id>/
      worktrees/<task-id>/
      state/<session-id>/        # Per-session state, result files, heartbeats
      tmp/<session-id>/          # Ephemeral per-session temp files
```

Git repositories store only `.agents/project-id` unless a later explicit config-import feature is enabled.

## Config Chain Resolution

1. Load root-to-leaf project chain via `parent_id`
2. Load `config.yaml` and referenced typed configs per project
3. Deep-merge with child override semantics
4. Reject loops and depth > 10
5. Record source ids and hashes

## Validation Rules

- Unknown keys rejected by default (`policy.config.reject_unknown_keys: true`)
- Deprecated keys rejected: `tasks_branch`, `pipeline`, `watchdog`, repo-local runtime paths
- Empty binaries, missing runner/CLI/profile references rejected
- Autonomous profiles without result collector rejected
- Implicit full-home mounts and known credential directories rejected

## Result Contract

Preferred result JSON written to `AGENTS_RESULT_PATH` (or equivalent private result file):

```json
{
  "schema_version": 1,
  "session_id": "sess_123",
  "task_id": "task_123",
  "status": "success",
  "summary": "Implemented the requested change and tests passed.",
  "outputs": { "tests": "passed" },
  "artifacts": [
    { "type": "summary", "name": "agent-summary", "path": "agent-summary.md" }
  ]
}
```

Validation rules:
- `session_id` and `task_id` must match the current session
- `status` must be one of: `success`, `failure`, `needs_input`, `approval_requested`, `canceled`, `timed_out`, `unknown`
- Artifact paths must stay under the session worktree or artifact directory
- Duplicate result submissions are idempotent by session id and sequence
- Ambiguous or invalid results mark the session `failed` or `needs_review`, never `succeeded`

## State Mapping

AgentSession state is separate from Task state:

| Condition | AgentSession status | Default Task impact |
|---|---|---|
| queued by API | `queued` | unchanged or `running` by policy |
| runner accepted | `starting` | unchanged |
| process/tmux/container spawned | `running` | unchanged |
| agent or runner needs input | `waiting_for_input` | `blocked` only by policy |
| success result + valid collector | `succeeded` | `review` by default |
| failure result or non-zero exit | `failed` | unchanged or `blocked` by policy |
| user cancel | `canceled` | unchanged or `blocked` by policy |
| timeout | `timed_out` | unchanged or `blocked` by policy |
| reconciliation cannot verify state | `failed` or `running` with detail | event explains decision |

Agents may propose Task changes. Only the Transition Service applies or rejects them.