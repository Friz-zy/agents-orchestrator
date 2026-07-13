# Getting Started

First-run guide for Agents Orchestrator.

## 1. Initialize from repo

The `agents init` flow bootstraps a project by discovering the repository you
are currently in and registering it as the project's primary resource. Run it
from the root of the git repository you want the orchestrator to work on:

```bash
cd path/to/your-repo
agents init --project my-project
```

During init the orchestrator:

1. Creates the data directory at `~/.agents/`.
2. Probes the environment for AI CLI binaries (`kilo`, `opencode`) and records
   which ones are available. Detected CLIs are wired into `cli_profiles` in the
   generated config so you do not have to edit them by hand.
3. Discovers the current working directory as a `git_repo` resource named
   `main` (the `uri: "."` form means "the repo I ran init from").
4. Writes a starter `config.yaml` at
   `~/.agents/projects/<project>/config.yaml` with a safe worktree policy
   (deny paths for `.env`, `.ssh`, `.aws`, `secrets`).
5. Initializes the SQLite database at `~/.agents/agents.db` and registers the
   project + resource records.

You can re-run `agents init --project <name>` safely; if a config already
exists it will not be overwritten, and it will re-report which binaries were
detected. To register a different repository, point `uri` at a remote URL or
an absolute path in the generated `config.yaml`.

## 2. Run Doctor

```bash
agents doctor
```

Verifies data dir, SQLite, Kilo/OpenCode binaries, worktree policy validity,
secrets keyfile, supported CLI flags, and generated config safety.

## 3. Configure a Project

Edit `~/.agents/projects/<slug>/config.yaml`:

```yaml
project:
  name: my-project
  description: ""

resources:
  - type: git_repo
    name: main
    uri: "https://github.com/org/repo.git"

worktree:
  strategy: project_worktree
  resource: main
  branch_template: "agents/{{.TaskID}}-{{.Timestamp}}"
  cleanup: cleanup_after_review
  paths:
    deny:
      - ".env"
      - ".ssh"
      - ".aws"
      - "secrets"

cli_profiles:
  - kind: kilo
    binary: kilo
    launch:
      template: 'kilo run "{{.Prompt}}"'
      supported_flags:
        - "--agent {{.AgentName}}"
        - "--dir {{.Worktree}}"

runner_profile:
  type: shell
  timeout: 30m
  heartbeat_interval: 30s

agent_profile:
  permissions:
    - read:allow
    - write:allow
    - bash:ask
```

## 4. Create a Task

```bash
agents task show <task-id>
```

## 5. Start a Session

A session binds a task to an agent profile and produces a worktree + generated
native config. The `--agent` flag selects which CLI harness runs.

### Run Kilo profile

```bash
agents session start <task-id> --agent kilo-default
```

This resolves the effective config, snapshots it, creates a worktree under
`~/.agents/projects/<project>/worktrees/<task-id>/`, generates a per-session
Kilo config at `~/.agents/projects/<project>/kilo-configs/<session-id>/kilo.jsonc`,
and records the session invocation. The JSON output reports the `session_id`,
`snapshot_id`, worktree path, and chosen `agent_profile`.

### Run OpenCode profile

```bash
agents session start <task-id> --agent opencode-default
```

Same flow as the Kilo profile, but the harness writes the per-session
OpenCode config at
`~/.agents/projects/<project>/opencode-configs/<session-id>/opencode.json`
and launches the `opencode` binary with `--format json --agent
orchestrator-agent`.

## 6. Inspect worktree

Each session records its worktree path in the invocation. To find it, view the
task with its sessions:

```bash
agents task show <task-id> --with-sessions
```

The `worktree_path` field in each session entry points at the on-disk
worktree, e.g. `~/.agents/projects/<project>/worktrees/<task-id>/`. You can
inspect it directly:

```bash
ls ~/.agents/projects/<project>/worktrees/<task-id>/
git -C ~/.agents/projects/<project>/worktrees/<task-id>/ status
git -C ~/.agents/projects/<project>/worktrees/<task-id>/ log --oneline -10
```

The generated native config for the session lives alongside the worktree
under the `kilo-configs/` or `opencode-configs/` directory of the project and
is named after the session id, so you can audit exactly what the harness
passed to the CLI.

## 7. Review artifacts

Sessions emit artifacts (result files, logs, generated outputs). List them
for a task:

```bash
agents artifacts list --task <task-id>
```

Download a specific artifact to the current directory (or a custom path):

```bash
agents artifacts download <artifact-id>
agents artifacts download <artifact-id> --output ./results/
```

For a quick preview, pipe a downloaded text artifact to your pager, or read
JSON results with `jq`:

```bash
agents artifacts download <artifact-id> --output /tmp/result.json
jq . /tmp/result.json | less
```

Pair artifact review with the session log stream to understand what the agent
did and why:

```bash
agents session logs <session-id>
agents session logs <session-id> --follow
```

## 8. Retry a Session

```bash
agents session start <task-id> --agent kilo-default
```

A new session attempt is created, preserving all previous logs/artifacts/results.

## 9. Review & Cleanup

Worktrees are created under `~/.agents/projects/<slug>/worktrees/`.
Cleanup policy controls when they're removed.

```bash
agents config effective <project-id>
agents config validate <project-id>
agents agent profile list
```
