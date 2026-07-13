# ADR-002: Domain Model And CLI Surface

Дата: 2026-06-13
Статус: **Accepted** (replaces previous revision)
Связанные документы: `PRODUCT_VISION.md`, `PRODUCT_REQUIREMENTS.md`, `USER_FLOWS_AND_STORIES.md`, `README.md`, `plans/001-implementation-plan.md`, `docs/adr/001-execution-layer.md`

---

## Context

Agents Orchestrator строится как standalone execution control plane. Существующее CLI-предложение пытается сделать почти каждую сущность отдельной CLI-группой: `workspaces`, `projects`, `tasks`, `workflows`, `executions`, `runners`, `secrets`, `artifacts`, `audits`, `sessions`, а также сохраняет legacy-команды. Такой подход перегружает MVP, смешивает PM layer, execution layer и runner internals, и делает главным продуктовым объектом либо сессию, либо run — в то время как пользователи работают с задачами (tasks) и запускают агентные сессии для их выполнения.

Этот ADR фиксирует полную доменную модель и построенный на ней CLI/API surface.

---

## Decision Drivers

1. **Task is the durable work item.** Задача живёт в Kanban, имеет статус, связи, историю исполнения. Сессия — это попытка выполнения задачи, а не замена задачи.
2. **CLI is a user workflow, not a database explorer.** CLI не обязан зеркалить таблицы, REST endpoints или все доменные объекты. Он должен предлагать shortcuts для частых сценариев.
3. **API is resource-oriented.** API владеет стабильными ресурсными именами и операциями. CLI может быть opinionated поверх API.
4. **Not every user input is a durable entity.** Интерактивная сессия с агентом может содержать много conversational turns. Оркестратор не управляет каждым вопросом как отдельной сущностью.
5. **Subagents are internal by default.** Сабагенты внутри агентной сессии не становятся отдельными сущностями оркестратора, если только агент явно не вызывает orchestrator API для spawn независимой работы.
6. **One Task entity with kind, not separate tables.** epic/story/task/subtask — это один тип сущности с полем `kind`, не отдельные таблицы.
7. **Separate state machines.** Task state и Session state независимы. Failed session не означает failed task.
8. **No legacy namespace.** Старый filesystem orchestrator не должен оставаться в новом CLI.
9. **Local-first, server-ready.** CLI должен работать standalone и в service mode.

---

## Rejected Approaches

### Request as separate entity

Рассматривался `UserRequest` как отдельная durable сущность для raw user input. Отвергнут для v1:

- Большинство CLI-сценариев не требуют Request: пользователь сразу начинает работу.
- В интерактивной сессии пользователь задаст 5 вопросов — создавать 5 Request'ов семантически неверно.
- Intake-сценарии (импорт из PM, вебхуки) покрываются через `Task` с `kind: intake` и `status: triage`.
- Добавление отдельной таблицы, API и state machine для Request'а не оправдано до тех пор, пока асинхронный intake не станет частым сценарием.

### Session as primary product object

Рассматривалась модель, где главный CLI noun — `sessions`, а task — внешняя ссылка. Отвергнуто:

- Session может упасть, быть отменена, перезапущена. Нет durable work item для статуса и связей.
- Нельзя иметь задачу без сессии (backlog, planning).
- Для PM-интеграции задача — единица синхронизации. Без неё нечего синхронизировать.
- Task graph (parent, depends_on, related) не может жить на уровне session.

### Steps as user-facing entity

Рассматривалась модель с workflow steps как частью CLI/API. Отвергнуто:

- Steps — это детали workflow definition, не пользовательская навигация.
- В реальной агентной сессии границы между «шагами» размыты: агент сам решает, что делать.
- Approval gate — это решение, а не step ID. Approvals должны быть first-class, не привязанными к механизму steps.
- Для CLI и API достаточно approvals как отдельной сущности, а не `sessions approve <id> --step <step_id>`.

---

## Domain Model

### Entities

```
Task
  The durable unit of work. Lives in Kanban, has status and relationships.
  One table covers epic, story, task, and subtask via `kind`.

TaskLink
  Typed relationship between tasks.

Plan
  Proposed decomposition of a task into sub-tasks or an approach description.

AgentSession
  Runner-launched console command session. An execution attempt for a task.
  Mode: interactive or autonomous.

AgentProfile
  Named runnable agent configuration with command template and permissions.

Runner
  Technical adapter for executing commands.

Approval
  Human decision gate. Pauses task or session execution until approve/reject/feedback.

Secret
  Named secret reference scoped to workspace/project. Values never returned after creation.

Artifact
  Output file/report/diff/summary produced by a session or associated with a task.

Event
  Append-only domain event for state transitions and important milestones.

AuditRecord
  Security/provenance projection derived from important events.
```

### Cardinalities

```
Task 1 ─── 0..n Task           (via TaskLink)
Task 1 ─── 0..n Plan
Task 1 ─── 0..n AgentSession
AgentSession 0..n ─── 0..n Artifact
Task 0..n ─── 0..n Artifact
Task 1 ─── 0..n Approval
AgentSession 1 ─── 0..n Approval
AgentSession 0..n ─── 0..n Secret
Task 0..1 ─── 0..1 Task         (parent_id)
```

### Task

```
id
kind: intake | epic | story | task | subtask
title
description
acceptance_criteria
status: triage | backlog | ready | running | blocked | review | done | canceled
parent_id (nullable)
source: cli | api | pm | agent | webhook
origin_text (optional raw input)
priority
labels
assignee
created_by
created_at
updated_at
```

Kind `intake` covers imported/async items before triage. Status `triage` means the task needs decomposition or decision before it enters `backlog` or `ready`.

### TaskLink

```
id
from_task_id
to_task_id
type: parent | depends_on | blocks | related | spawned_from | duplicates
created_by
created_at
```

For v1: support `parent`, `depends_on`, and `related`.

### Plan

```
id
task_id
status: proposed | accepted | rejected | superseded
items (list of proposed sub-tasks or approach description)
created_by
created_at
```

### AgentSession

```
id
task_id
parent_session_id (optional, for explicit spawned child sessions)
agent_profile_ref
runner_ref
mode: interactive | autonomous
status: queued | starting | running | waiting_for_input | succeeded | failed | canceled | timed_out
command
cwd
log_ref
transcript_ref
exit_code
started_at
ended_at
created_by
```

Key rules:
- Session is never the primary work entity. It is an execution attempt for a task.
- Failed session does not imply failed task. Task status is set explicitly.
- Hidden subagents inside a session are part of transcript/logs, not separate entities.
- Explicit spawned child sessions use parent_session_id and create a separate task.

### AgentProfile

```
id
name
command_template
default_mode: interactive | autonomous
permissions
secret_refs
```

### Runner

```
id
type: shell | tmux | docker | scion | kubernetes
capabilities: tty | logs | cancel | artifacts | worktree
config
```

### Approval

```
id
task_id (optional)
session_id (optional)
status: pending | approved | rejected | feedback
comment
actor
created_at
decided_at
feedback_input (optional, for feedback decisions)
```

Approval may block a task before execution or pause a session mid-execution.

### Artifact

```
id
task_id (optional)
session_id (optional)
type: patch | report | summary | test_report | pr | file
name
path_or_uri
created_by
created_at
```

### Event

```
id
type
subject_type
subject_id
actor_type: user | agent | system | integration
actor_id
occurred_at
payload
```

Key event types: `task.created`, `task.status_changed`, `task.linked`, `plan.proposed`, `plan.accepted`, `session.started`, `session.completed`, `session.failed`, `session.child_requested`, `approval.requested`, `approval.approved`, `approval.rejected`, `artifact.created`.

### AuditRecord

```
id
event_id
actor
action
target
authority
result
risk_level
created_at
```

Generated for security-relevant events: session starts, secret access, autonomous task creation, child session spawn, approval decisions, PM sync, file mutation permission changes.

### Secret

```
id
name
value (encrypted, AES-256-GCM, never returned via API)
workspace_id
project_id (optional)
allowed_agents
allowed_runners
created_at
rotated_at
```

### State Machine Separation

Task status transitions:

```
triage -> backlog | ready | canceled
backlog -> ready | canceled
ready -> running | canceled
running -> blocked | review | done | canceled
blocked -> ready | running | canceled
review -> running | done | canceled
done -> (terminal)
canceled -> (terminal)
```

AgentSession status transitions:

```
queued -> starting
starting -> running
running -> waiting_for_input | succeeded | failed | canceled | timed_out
waiting_for_input -> running | canceled | timed_out
succeeded -> (terminal)
failed -> (terminal)
canceled -> (terminal)
timed_out -> (terminal)
```

Important boundary: a session status transition does not automatically change task status. The orchestrator evaluates task status based on active sessions, dependencies, and explicit decisions.

---

## CLI Surface

### Design Principles

1. **Shortcuts for common flows, explicit commands for advanced use.**
2. **Tasks are the primary noun.** Sessions are execution attempts, not work items.
3. **No step IDs in user-facing commands.** Approvals are first-class.
4. **Singular command names.** Natural language: `agents task`, `agents session`, not `agents tasks`.
5. **`run` as top-level convenience verb.** Starts interactive session by default. Creates a task from raw input when needed, delegates to `agents session start <task_id>` for existing tasks.

### P0 Commands

```
agents init
agents doctor

agents serve [--port 9191] [--data-dir ~/.agents]

agents run "raw request or task description"
           [--agent <profile>] [--mode interactive|autonomous]
           [--plan] [--wait] [--json]
agents run <task_id> [--agent <profile>] [--mode interactive|autonomous] [--wait]
agents task list [--status <status>] [--kind <kind>] [--json]
agents task show <task_id> [--with-sessions] [--with-artifacts] [--json]
agents task create --title "..." [--kind task] [--description "..."]
                  [--parent <task_id>] [--depends-on <task_id>]
agents task link <task_id> --type depends_on|related|blocks --target <task_id>
agents task board

agents plan show <plan_id>
agents plan accept <plan_id>
agents plan reject <plan_id>

agents session start <task_id> [--agent <profile>]
                         [--mode interactive|autonomous] [--wait]
agents session list --task <task_id> [--json]
agents session show <session_id> [--json]
agents session logs <session_id> [--follow]
agents session attach <session_id>
agents session cancel <session_id>
agents session retry <session_id>

agents approvals list [--task <task_id>] [--status pending]
agents approvals show <approval_id>
agents approvals approve <approval_id> [--comment "..."]
agents approvals reject <approval_id> --comment "..."
agents approvals feedback <approval_id> --input "..."

agents artifacts list --task <task_id>
agents artifacts download <artifact_id> [--output <path>]

agents secrets set <name> --value-stdin
agents secrets list
agents secrets remove <name>

agents events list --task <task_id> [--json]
agents events list --session <session_id> [--json]
```

### Command Semantics

`agents init` — bootstrap local config, data directory, and default scope. Validates runner availability.

`agents doctor` — diagnostic: config, data dir, SQLite, shell/tmux/docker availability, secret vault readiness.

`agents serve` — start execution service. Replaces `agents server start`.

`agents run "..."` — top-level convenience command for the primary user flow. Creates one task from raw input and starts an interactive session by default. This is the single entry point for simple cases.

`agents run <task_id>` — starts a session for an existing task. Delegates to `agents session start <task_id>`.

`agents session start <task_id>` — explicit execution command. Starts a session for a task that already exists.

`agents task` — CRUD for the durable work item. Board view for Kanban.

`agents plan` — inspect and decide on proposed decompositions.

`agents session` — manage execution attempts. Logs, attach, cancel, retry.

`agents approvals` — first-class approval decisions. Not tied to step IDs.

`agents artifacts` — download and list outputs.

`agents secrets` — minimal secret management for workflow references.

`agents events` — read-only timeline. Used for debugging and status history.

### What `agents run` Does

Default mode: **interactive**. The user is placed directly in the terminal with the agent.

```
agents run "Fix failing auth tests"
```

Internal flow:

1. Create Task (kind: task, status: ready, source: cli)
2. Resolve agent profile and runner
3. Create AgentSession (mode: interactive)
4. Runner launches console command
5. User interacts with agent in terminal

```
agents run <task_id> --agent kilo
```

Starts an interactive session for an already-created task. Delegates to `agents session start <task_id>`.

```
agents run "Add OAuth with GitHub and Google" --plan
```

Internal flow:

1. Create Task (kind: intake, status: triage)
2. Invoke planner agent to propose decomposition
3. Create Plan with proposed sub-tasks
4. Show plan to user
5. User applies plan with `agents plan accept <id>`
6. Sub-tasks are created

### Convenience Commands

`agents board` — Kanban view: columns by status, tasks grouped by kind.

`agents task show <id> --with-sessions --with-artifacts` — expanded view with execution history.

---

## REST API Surface

API is resource-oriented. CLI may shortcut multiple API calls.

### Tasks

```
POST   /v1/tasks
GET    /v1/tasks
GET    /v1/tasks/{task_id}
PATCH  /v1/tasks/{task_id}
DELETE /v1/tasks/{task_id}

POST   /v1/tasks/{task_id}/links
DELETE /v1/tasks/{task_id}/links/{link_id}

GET    /v1/tasks/{task_id}/sessions
POST   /v1/tasks/{task_id}/sessions

GET    /v1/tasks/{task_id}/plans
POST   /v1/tasks/{task_id}/plans

GET    /v1/tasks/{task_id}/approvals
POST   /v1/tasks/{task_id}/approvals

GET    /v1/tasks/{task_id}/artifacts
GET    /v1/tasks/{task_id}/events
```

### Sessions

```
POST   /v1/sessions
GET    /v1/sessions
GET    /v1/sessions/{session_id}

POST   /v1/sessions/{session_id}:cancel
POST   /v1/sessions/{session_id}:retry

GET    /v1/sessions/{session_id}/logs
GET    /v1/sessions/{session_id}/artifacts
GET    /v1/sessions/{session_id}/terminal-token
WS     /v1/sessions/{session_id}/terminal

GET    /v1/sessions/{session_id}/events
```

### Plans

```
GET    /v1/plans/{plan_id}
POST   /v1/plans/{plan_id}:accept
POST   /v1/plans/{plan_id}:reject
POST   /v1/plans/{plan_id}:supersede
```

### Approvals

```
GET    /v1/approvals
GET    /v1/approvals/{approval_id}
POST   /v1/approvals/{approval_id}:approve
POST   /v1/approvals/{approval_id}:reject
POST   /v1/approvals/{approval_id}:feedback
```

### Secrets

```
POST   /v1/secrets
GET    /v1/secrets
DELETE /v1/secrets/{secret_id}
```

### Artifacts

```
GET    /v1/artifacts
GET    /v1/artifacts/{artifact_id}
GET    /v1/artifacts/{artifact_id}/download
```

### Events

```
GET    /v1/events
```

### Service

```
GET    /healthz
GET    /readyz
GET    /v1/version
```

### Agent-To-Orchestrator API

For agents running inside a session that need to interact with the orchestrator:

```
POST   /v1/agent/tasks/propose
POST   /v1/agent/tasks
POST   /v1/agent/sessions/spawn
POST   /v1/agent/artifacts
POST   /v1/agent/comments
```

Runner injects scoped env vars: `AGENTS_API_URL`, `AGENTS_SESSION_ID`, `AGENTS_TASK_ID`, `AGENTS_TOKEN`.

Policy controls per agent profile:

```
child_task_create: deny | draft | allow
child_session_spawn: deny | approval_required | allow
task_status_update: deny | propose | allow
artifact_upload: allow | deny
```

---

## Naming Decisions

### Accepted: `Task` as primary work entity

Rationale:
- Matches Kanban/PM vocabulary: users understand tasks, epics, stories.
- Durable: survives session failures, retries, and cancellations.
- Supports relationships: parent, depends_on, blocks, related.
- Unified model: one table, `kind` field instead of separate Epic/Story/Task/Subtask tables.

### Accepted: `Session` as execution attempt

Rationale:
- Runner launches agent sessions as console commands.
- Users understand "agent session" as a period of agent work.
- Session is an attempt, not the work item itself.
- Supports both interactive (user in terminal) and autonomous (background) modes.

### Rejected: `Request` as separate entity

Intake is covered by Task with `kind: intake` and `status: triage`. Conversational turns inside an interactive session do not need durable entities.

### Rejected: `Run` as entity name

Generic and overloaded as both verb and noun. Creates awkward commands such as `run create`.

### Rejected: `Execution` as entity name

Correct architecture vocabulary but too formal for user-facing CLI. Used internally for Execution Service and Execution Layer.

### Rejected: `Job` as entity name

CI/scheduler/Kubernetes connotations weaken the task-linked agent work model.

### Rejected: `Step` as user-facing concept

Steps are workflow definition internals. Users interact with approvals, not step IDs.

### Renamed: Old runtime `Session` → `Process`

The previous low-level Session concept (PID, container ID) is now `Process` in implementation. Not exposed in CLI.

---

## Explicit Non-Goals

| What | Why |
|---|---|
| `agents workspaces` | PM-owned; local default is enough for v1 |
| `agents projects` | PM-owned; config default is enough for v1 |
| `agents requests` | Not a separate entity; intake tasks cover the use case |
| `agents executions / runs / jobs` | Rejected names |
| `agents runners` (CRUD) | Registry concern; config files and `--agent` flag cover v1 |
| `agents workflows` (CRUD) | Workflow definitions are YAML files in v1; validate only |
| `agents processes` | Runtime detail; not user-facing |
| `agents configs` (group) | Too broad; covered by `init`, `doctor`, config files |
| `agents audits` (separate group) | Read model under events; export later |
| `agents compat` | Legacy namespace must not survive |
| Step IDs in CLI or API actions | Approvals are first-class, not step-bound |
| Separate Epic/Story/Task/Subtask tables | Unified Task entity with `kind` |

---

## Agent Subagent Policy

### Default: Hidden

Subagents called by an AI agent inside a session are part of the session transcript and logs. They are not durable orchestrator entities.

### Explicit: Spawned Child Sessions

When an agent calls the orchestrator API to create independent work:

1. Agent calls `POST /v1/agent/tasks` or `POST /v1/agent/sessions/spawn`
2. Orchestrator applies policy from agent profile
3. If allowed, creates a child task with `spawned_from` link to current session
4. Optionally starts a child session

Policy modes:

```
deny               — agent cannot create child work
draft              — creates draft task, needs human approval to activate
allow              — creates task and optionally starts session immediately
approval_required  — creates spawn request, awaits human approval
```

---

## Interactive vs Autonomous Sessions

Both modes belong to `AgentSession.mode`, not to Task.

Default: **interactive**.

```
agents run "Почини тесты"
agents session start task_123
```

Both start an interactive session. The user is in the terminal with the agent.

Autonomous:

```
agents run "Запусти тесты" --mode autonomous
agents session start task_123 --mode autonomous --agent claude
```

The agent runs unattended. The user watches logs and inspects results.

The same task can be attempted interactively first, then autonomously after clarification.

---

## Migration From Current Drafts

| Current Draft | New CLI |
|---|---|
| `agents server start` | `agents serve` |
| `agents server status` | `agents doctor` for local diagnostics |
| `agents run create` | `agents session start --task <id>` |
| `agents run list` | `agents session list --task <id>` |
| `agents run get` | `agents session show <id>` |
| `agents run cancel` | `agents session cancel <id>` |
| `agents run retry` | `agents session retry <id>` |
| `agents run approve --step` | `agents approvals approve <id>` |
| `agents run reject --step` | `agents approvals reject <id>` |
| `agents run push-back --step` | `agents approvals feedback <id>` |
| `agents session list --run` | `agents session list --task <id>` |
| `agents session logs` | `agents session logs <id>` |
| `agents session attach` | `agents session attach <id>` |
| `agents workflow validate` | Keep as `agents workflow validate <file>` (not CRUD) |
| `agents secret create` | `agents secrets set` |
| `agents audit list --run` | `agents events list --session <id>` |
| `agents tasks` (PM-only) | `agents task` is first-class in execution CLI |
| Legacy top-level commands | Remove |
| `agents run` or `agents executions` | Rejected; use `agents task` + `agents session` |

---

## Consequences

### Positive

- Clear separation: Task is work, Session is execution attempt.
- Users think in tasks, not in runner sessions.
- Failed session does not break task — supports retry and multiple attempts.
- One Task entity covers epic/story/task/subtask without premature schema explosion.
- Approvals are first-class, not tied to internal step IDs.
- CLI shortcuts (`agents run`) for common flows, explicit commands for power users.
- Subagents hidden by default; agent-to-orchestrator API supports explicit fanout.
- No legacy namespace, no premature registry CRUD.

### Negative

- Migration from `run`/`execution`/old `session` to `task`/`session` terminology.
- `Session` in API may need disambiguation from auth session in server mode.
- Plan decomposition UX needs careful first-use design to avoid over-complication.
- Agent-to-orchestrator API adds surface that must be secured per agent profile policy.

### Mitigations

| Risk | Mitigation |
|---|---|
| Term migration | Update README, implementation plan, and code before public release |
| Auth session vs work session ambiguity | API uses `/v1/sessions` for work sessions; auth session is a separate concern |
| Plan complexity | Plan is optional. Simple tasks skip plan entirely |
| Agent API security | Scoped token per session. Policy per agent profile. Audit every spawn |

---

## Follow-Up Actions

1. Update `README.md` CLI reference to match this ADR.
2. Update `plans/001-implementation-plan.md` section 9: remove legacy, CRUD-heavy nouns, and step-bound approvals.
3. Update domain terminology in PRD: Task is primary work entity; Session is execution attempt; Process is low-level runtime instance.
4. Define agent profile policy schema for child task/session spawn controls.
5. Define REST API OpenAPI spec from the resource model in this ADR.
6. Do not implement legacy compatibility commands in the new CLI.
