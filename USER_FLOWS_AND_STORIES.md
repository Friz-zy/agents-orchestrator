# User Flows And User Stories

Дата: 2026-06-06  
Статус: initial product-owner baseline  
Связанные материалы: `PRODUCT_VISION.md`, `PRODUCT_REQUIREMENTS.md`, `VENDOR_COMPARISON_AND_FORK_OPTIONS.md`

## Personas

| Persona | Description |
|---|---|
| Developer | Uses AI agents and scripts to implement tasks. Needs fast local workflow and readable logs. |
| Tech Lead | Needs visibility into task progress, gates, retries, fix tasks and merge readiness. |
| DevOps/Platform Engineer | Defines safe command runners, runbooks, secrets and runtime isolation. |
| Project Manager | Needs Jira-like task/project visibility and execution status without reading terminal logs. |
| Security/Admin | Manages users, policies, secret access, audit and risky action approvals. |

## Flow 1: Create Project And Link Resources

1. User opens product UI or runs `agents project init`.
2. User creates a project with name, description, and optional parent.
3. User links resources: git repos, MCP servers, local directories, data sources.
4. System validates resource access, runner availability and secret policy.
5. User defines default workflow templates and runner profiles (optional, inherited from parent).
6. Project is ready to create executable tasks.

Acceptance criteria:

- Project can contain many resources of different types.
- Project can define allowed runners, workflows and secret scopes.
- Config is inherited from parent projects through deep merge.
- Project creation does not require plaintext secrets.

## Flow 2: Create Executable Task

1. User creates a task with title, description, priority and acceptance criteria.
2. User selects task type: coding, script, runbook, deploy, analysis or custom.
3. System suggests workflow template based on task type.
4. User confirms workflow and optional inputs.
5. Task page shows planned steps, required approvals and runtime requirements.

Acceptance criteria:

- Task can exist without execution run.
- Task can have one or more execution runs.
- Workflow selection is explicit and auditable.

## Flow 3: Run AI Coding Agent

1. Developer opens task and clicks `Start AI Run`.
2. System creates run linked to task and workflow version.
3. System creates or assigns isolated worktree.
4. Runner starts AI CLI session through tmux/PTY or future Scion runtime.
5. Logs stream to task page and are redacted.
6. Agent completes, fails or requests human review.
7. Workflow moves to test gate, merge gate or blocked state.

Acceptance criteria:

- Worktree path and branch are visible.
- Logs are linked to task and run.
- Run result is not accepted unless completion protocol or exit policy passes.

## Flow 4: Run Script Or Runbook

1. DevOps user opens a task or runbook task template.
2. User fills typed parameters.
3. System resolves secret refs and validates runner policy.
4. If required, workflow waits for approval.
5. Runner executes shell/Docker/k8s/Scion step.
6. Logs, artifacts and exit code are attached to the task.

Acceptance criteria:

- User can see exact command template and resolved non-secret inputs.
- Secret values are never shown.
- Failed command can be retried according to policy.

## Flow 5: Human Approval Gate

1. Workflow reaches step that requires approval.
2. Approver receives task context, run history, diff/artifacts and requested action.
3. Approver approves or rejects with comment.
4. System records audit event.
5. Approved run continues; rejected run becomes blocked or failed.

Acceptance criteria:

- Approval decision includes actor, time, reason and workflow step.
- Approval can be scoped to project/task type.
- Runner does not start protected step before approval.

## Flow 6: Inspect Failure And Rerun

1. User opens failed task run.
2. User sees failed step, logs, exit code, artifacts and prior attempts.
3. User chooses retry same step, rerun from previous step, or create fix task.
4. System records retry event and starts new attempt.
5. Task history preserves all attempts.

Acceptance criteria:

- Retry does not overwrite prior logs.
- Retry policy limits automatic attempts.
- Manual rerun requires permission.

## Flow 7: Configure Runner Profile

1. Admin opens project settings.
2. Admin creates runner profile: type, command/image/runtime, timeout, mounts, env allowlist, concurrency.
3. Admin defines which workflows/tasks can use it.
4. System validates runner with dry run.
5. Runner becomes selectable in workflows.

Acceptance criteria:

- Full host `$HOME` is not mounted by default.
- Runner config has explicit capability labels.
- Dangerous configs require elevated permission.

## Flow 8: Configure Secrets

1. Admin creates secret in project scope.
2. Admin assigns allowed workflows, runners and roles.
3. Workflow references secret by `secret://scope/name`.
4. Execution service injects secret for allowed step only.
5. Secret use is audited and redacted in logs.

Acceptance criteria:

- Plaintext is never stored in task/workflow documents.
- Secret access denied if runner/workflow/scope does not match policy.
- Cleanup runs after session completion where injection creates temp files.

## Flow 9: Attach To Terminal Session

1. User opens active run session.
2. UI connects to terminal stream if runner supports TTY/PTY.
3. User observes or interacts depending on permission.
4. User detaches without killing session.
5. Later user reattaches or downloads redacted log.

Acceptance criteria:

- Attach permission is separate from log view permission.
- Detach does not stop the process.
- Completed sessions remain available as logs or replay artifacts.

## Flow 10: External PM Integration

1. Task exists in Plane/OpenProject/OpenASE.
2. User starts AI/command execution through plugin/panel/button.
3. External PM task receives run link, status and summary.
4. Execution service owns logs, secrets, runners and audit.
5. PM layer displays run state without owning secret/runtime internals.

Acceptance criteria:

- Execution service can survive PM UI restart.
- PM task can show latest run status.
- PM layer never receives plaintext secrets.

## User Stories: Developer

- As a developer, I want to start an AI coding agent from a task so that the work is traceable to the task.
- As a developer, I want each coding run to use an isolated worktree so that agent changes do not corrupt my main checkout.
- As a developer, I want to attach to the running terminal so that I can guide or inspect the agent.
- As a developer, I want to rerun a failed gate so that transient failures do not require a new task.
- As a developer, I want logs and artifacts in the task so that I can review results later.

## User Stories: Tech Lead

- As a tech lead, I want to see all AI/command runs for a task so that I can judge progress and risk.
- As a tech lead, I want quality gates to block merge-ready status so that untested agent work does not pass silently.
- As a tech lead, I want failed runs to create fix tasks or retry attempts so that failures are actionable.
- As a tech lead, I want workflow templates per project so that teams follow consistent processes.

## User Stories: DevOps/Platform Engineer

- As a platform engineer, I want runner profiles with explicit mounts and env allowlists so that execution is controlled.
- As a platform engineer, I want Docker/Scion/k8s runners behind one interface so that workflows are portable.
- As a platform engineer, I want schedules and file triggers so that recurring automation can be task-linked.
- As a platform engineer, I want concurrency limits so that agents do not exhaust API, CPU or runner capacity.

## User Stories: Project Manager

- As a project manager, I want tasks to show execution status so that I know whether work is actually progressing.
- As a project manager, I want approvals to be visible in task history so that process blockers are explicit.
- As a project manager, I want artifacts and summaries attached to task runs so that outcomes are easy to inspect.
- As a project manager, I want projects to organize many teams and repositories via parent-child hierarchy.

## User Stories: Security/Admin

- As an admin, I want OIDC/RBAC in server mode so that enterprise users authenticate through approved identity providers.
- As an admin, I want secret refs and audit events so that I know which run used which secret.
- As an admin, I want log redaction so that known secrets are not exposed in UI or downloads.
- As an admin, I want risky commands to require approval so that agents cannot execute sensitive operations unchecked.
- As an admin, I want policy by project/runner/action so that access is least-privilege.

## Edge Cases

| Case | Expected Behavior |
|---|---|
| Runner process dies | Session becomes failed or retrying; stale lock is cleared; audit event emitted. |
| Orchestrator restarts | Pending/running tasks are reconciled; no task is silently lost. |
| Secret is rotated mid-run | Existing session continues with injected value or fails according to policy; new sessions use latest secret. |
| Log contains known secret | Secret is masked in live stream, stored log and download. |
| User lacks attach permission | User can see permitted status/log summary but cannot interact with terminal. |
| Workflow changes during run | Running run keeps workflow version; future runs use new version. |
| External PM task deleted | Execution history remains in execution service with orphaned/external reference marker. |
