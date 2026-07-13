# Agents Orchestrator

Self-hosted execution control plane for AI agent tasks. Each task runs AI/CLI/script execution in an isolated session with logs, approvals, secret handling, and immutable audit trail.

## Architecture: Project Namespace

The organizing entity is a **project** — a namespace that can contain git repositories, MCP servers, local directories, data sources, and tasks. Projects form a tree via `parent_id` (e.g. `my-saas → backend`, `my-saas → frontend`). No separate workspace entity.

**SQLite is the source of truth** for all structured data. File artifacts (logs, worktrees, configs) live under `~/.agents/projects/<slug>/` in a flat directory structure. Git repositories store only a `.agents/project-id` marker file — no runtime artifacts in the repo.

### Global `~/.agents/`

Created by `agents init`. Holds the SQLite database, master encryption key, project file artifacts, and global skills/plugins.

```
~/.agents/
├── keyfile                       # hex-encoded AES-256 master key (64 hex chars)
├── agents.db                     # SQLite database (WAL mode, foreign keys enforced)
├── skills/                       # global agent skills
│   └── <name>/
│       └── SKILL.md
├── plugins/                      # global plugins
├── projects/                     # ★ project file artifacts (flat by slug)
│   └── <project-slug>/
│       ├── project.yaml          # metadata: id, name, parent_id, description, resources
│       ├── config.yaml           # agents.yaml for this project
│       ├── secrets/              # per-project encrypted secrets
│       ├── logs/
│       │   └── <task-id>/
│       ├── artifacts/
│       │   └── <artifact-id>/
│       ├── worktrees/            # git worktrees (NOT in the repo)
│       │   └── <task-id>/
│       ├── state/                # runtime state
│       └── tmp/
├── logs/                         # service-level logs
└── state/                        # service-level runtime state
```

Override `~/.agents` with `--data-dir` on `agents serve` or set `AGENTS_MASTER_KEY` to skip the keyfile.

### Project Hierarchy (DB only, not filesystem)

Projects form arbitrary-depth tree via `parent_id` in SQLite. File directories remain flat.

```
SQLite:
  my-saas (parent)
  ├── my-saas--backend  (child, parent_id=my-saas)
  ├── my-saas--frontend (child, parent_id=my-saas)
  └── my-saas--gitops   (child)
      └── my-saas--gitops--envs--dev (grandchild)

Filesystem (flat):
  ~/.agents/projects/my-saas/
  ~/.agents/projects/my-saas--backend/
  ~/.agents/projects/my-saas--frontend/
  ~/.agents/projects/my-saas--gitops--envs--dev/
```

### Git Repository → Project Discovery

A git repo finds its project via:

1. `.agents/project-id` marker file (one line: slug)
2. `git config agents.projectId`
3. DB lookup: `project_resources WHERE type='git_repo' AND uri=<cwd>`
4. Auto-create project derived from repo directory name

The repo stores **only** `.agents/project-id`. All runtime data (logs, worktrees, configs, artifacts) lives under `~/.agents/projects/<slug>/`.

### Config Inheritance

`config.yaml` values are resolved by walking the `parent_id` chain bottom-up. Child overrides parent. Missing keys inherit from the nearest ancestor that defines them. Max depth: 10.

### Single-user = Multi-user

Same schema, same filesystem layout. Difference: single-user has one implicit admin with no auth layer; multi-user adds OIDC/SSO and per-workspace RBAC. Server mode sets `--data-dir` to a shared path like `/var/lib/agents`.

### Project Resources

Projects can attach heterogeneous resources:

```yaml
# project.yaml resources:
resources:
  - type: git_repo
    name: "backend-api"
    uri: "/home/user/repos/backend"
  - type: git_repo
    name: "frontend-app"
    uri: "/home/user/repos/frontend"
  - type: mcp_server
    name: "jira"
    uri: "https://jira.example.com"
  - type: local_dir
    name: "docs"
    uri: "/home/user/docs"
```

## Terminology Migration

Legacy config fields are rejected in new config validation. The following table maps legacy terms to their current equivalents:

| Legacy Term | New Term | Notes |
|-------------|----------|-------|
| `tasks_branch` | Removed | SQLite/Event/Audit state only |
| `pipeline` | `workflow` | Workflow YAML manifests |
| `watchdog` | Reconciler / session liveness supervisor | Startup and periodic reconciliation |
| `workspace_id` | External PM/IAM term only | Internal grouping is Project via `parent_id` |
| `run` | CLI shortcut verb only | Domain entity is `AgentSession` |

Legacy config fields (`tasks_branch`, `pipeline`, `watchdog`, repo-local runtime paths) are rejected in new config validation.

## Quick Start

```bash
# Build
make build

# Initialize project (detects kilo/opencode)
./agents init --project my-project

# Inside a git repo directory, init with default name
./agents init

# Diagnostic check
./agents doctor

# View config
./agents config effective <project-id>
./agents config validate <project-id>

# List available agent profiles
./agents agent profile list

# Create a task (via SQLite API/CLI)
# Start a session for an existing task
./agents session start <task_id> --agent kilo-default

# View task with sessions
./agents task show <task_id> --with-sessions

# View session logs
./agents session logs <session-id>
./agents session logs <session-id> --follow

# List artifacts
./agents artifacts list --task <task-id>
```

## Documentation

- [Getting Started](docs/getting-started.md) — first-run walkthrough
- [Configuration Model](docs/config-model.md) — desired config vs effective snapshots
- [Safety & Security](docs/safety.md) — safe-to-commit, safe-to-backup, deny paths
- [AI Agents Reference](docs/ai-agents.md) — Kilo, OpenCode, and other AI CLI profiles
- [Examples](examples/) — reference config files

## CLI Reference

### `agents init`

Creates the data directory (`~/.agents/`), initializes a project in SQLite, generates `config.yaml`, and detects installed AI CLIs (kilo, opencode).

```bash
agents init                    # auto-detect project name from CWD
agents init --project my-app   # explicit project name
```

### `agents doctor`

Runs diagnostic checks: data dir, SQLite database, migrations, Kilo/OpenCode binary detection with version probes, and project configuration status.

```bash
agents doctor
```

### `agents config`

Validate or display resolved project configuration.

```bash
agents config validate <project-id>    # validate config.yaml
agents config effective <project-id>   # show inherited effective config
```

### `agents task`

View task details and associated sessions.

```bash
agents task show <task-id>               # task details
agents task show <task-id> --with-sessions  # include worktree/session info
```

### `agents session`

Start sessions and view logs.

```bash
agents session start <task-id> --agent <profile>  # start new session
agents session logs <session-id>                  # view stored logs
agents session logs <session-id> --follow         # tail logs live
```

### `agents agent`

List available agent profiles.

```bash
agents agent profile list
```

### `agents artifacts`

List artifacts associated with a task.

```bash
agents artifacts list --task <task-id>
```

## Domain Model

### Project — The Organizing Namespace

Projects form a tree via `parent_id`. A project aggregates git repositories, MCP servers, local directories, and other resources. Tasks, sessions, and artifacts belong to exactly one project.

Config is resolved by merging the parent chain (bottom-up). Secrets, runners, and workflow templates inherit from parent projects.

### Task — The Durable Work Item

Tasks live in Kanban, have status, relationships, and execution history. One table covers epic, story, task, and subtask via `kind`. Every task belongs to a project.

**Status State Machine:**

```
triage ──► backlog ──► ready ──► running ──┬──► blocked ──► ready
   │          │           │          │       ├──► review ───► running
   │          │           │          │       ├──► done (terminal)
   │          │           │          │       └──► canceled (terminal)
   └──────────┴───────────┴──────────┘
```

**Status values:** `triage` | `backlog` | `ready` | `running` | `blocked` | `review` | `done` | `canceled`

**Kinds:** `intake` | `epic` | `story` | `task` | `subtask`

**TaskLink types:** `parent` | `depends_on` | `related` | `blocks` | `spawned_from` | `duplicates`

### AgentSession — Execution Attempt

A session is an execution attempt for a task, not the work item itself. A failed session does not imply a failed task. The same task can be attempted interactively, then autonomously.

**Status State Machine:**

```
queued ──► starting ──► running ──┬──► waiting_for_input ──► running
                                   ├──► succeeded (terminal)
                                   ├──► failed (terminal)
                                   ├──► canceled (terminal)
                                   └──► timed_out (terminal)
```

**Modes:** `interactive` (user in terminal) | `autonomous` (unattended background)

### Approval

First-class human decision gate. Polymorphic: blocks a task before execution OR pauses a session mid-execution.

**Statuses:** `pending` | `approved` | `rejected` | `feedback`

### Other Entities

| Entity | Purpose |
|--------|---------|
| **Project** | Organizing namespace. Tree via `parent_id`. Aggregates resources, tasks, configs. |
| **ProjectResource** | Attached resource: `git_repo`, `mcp_server`, `local_dir`, `data_source` |
| **Plan** | Proposed decomposition of a task into sub-tasks. Statuses: `proposed`, `accepted`, `rejected`, `superseded` |
| **AgentProfile** | Named runnable agent configuration (config-file-based) |
| **Runner** | Technical adapter for executing commands: `shell`, `tmux`, `docker`, `scion`, `kubernetes` |
| **Artifact** | Output file/report/diff/summary produced by a session |
| **Event** | Append-only domain event with SHA-256 hash chain integrity |
| **AuditRecord** | Security projection derived from important events. Immutable |
| **Secret** | Named AES-256-GCM encrypted secret with agent/runner ACL. Scoped to project. |

## Runner Types

### Shell Runner

Executes commands via `os/exec`. Captures stdout/stderr to a secure temp directory (0700) with automatic cleanup.

- **TTY:** Not supported
- **Use case:** Scripts, runbooks, one-shot commands

### Tmux Runner

Creates tmux sessions for detach-safe process execution.

- **TTY:** Supported
- **Replay:** Supported
- **Use case:** Interactive AI agent sessions, long-running processes

### Docker Runner (planned)

Container-isolated execution.

### Scion Runner (planned)

Secure sandboxed runtime with capability-based isolation.
