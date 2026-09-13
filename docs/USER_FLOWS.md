# User Flows And User Stories

Дата: 2026-06-06 (initial baseline), 2026-07-14 (updated to reflect implemented state)
Статус: accepted
Связанные материалы: [PRODUCT_VISION.md](PRODUCT_VISION.md), [PRODUCT_REQUIREMENTS.md](PRODUCT_REQUIREMENTS.md)

---

## Personas

| Persona | Description |
|---|---|
| Developer | Uses AI agents and scripts to implement tasks. Needs fast local workflow and readable logs. |
| Tech Lead | Needs visibility into task progress, gates, retries, fix tasks and audit. |
| DevOps/Platform Engineer | Defines safe command runners, runbooks, secrets and runtime isolation. |
| Security/Admin | Manages policies, secret access, audit and risky action approvals. |

## Flow 1: Initialize And Register A Project

1. User runs `agents init --data-dir ./data`.
2. System creates secure data directory (0700), key material (0600), SQLite database, and validated v1 config.
3. User validates config: `agents config validate --data-dir ./data`.
4. User registers a project: `agents project register --name my-project --resource-type git_repo --resource-uri /path/to/repo`.
5. System canonicalizes the resource URI to an absolute path and persists project + resource + audit event atomically.

**Acceptance criteria:**
- Data directory has restrictive permissions (0700/0600).
- Config is validated in-process before write.
- Resource URI is canonical absolute; relative paths rejected.
- Project creation emits a project-scoped audit event.

**Status: Implemented.**

## Flow 2: Create And Transition A Task

1. User creates a task: `agents task create --project proj_xxx --title "Run integration tests"`.
2. Task starts at `triage`.
3. User transitions: `agents task transition --id task_xxx --status ready`.
4. User transitions to `running`: `agents task transition --id task_xxx --status running`.
5. Each transition is atomic with CAS and audit.

**Acceptance criteria:**
- Invalid transitions are rejected.
- Concurrent transitions: exactly one succeeds (CAS).
- Every transition has a project-scoped audit event.

**Status: Implemented.**

## Flow 3: Start A Shell Session

1. Developer starts a session: `agents session start --task task_xxx -- echo hello`.
2. System validates input (argv, secrets, artifacts, policy).
3. System creates an immutable snapshot with argv, env names, secret refs, resource ref.
4. System provisions an isolated git worktree.
5. System resolves secrets (only after policy + worktree success).
6. Runner executes argv as separate tokens (no shell evaluation).
7. Logs stream through a per-session redactor to durable storage.
8. On completion, system records terminal state and audit event.
9. System cleans up worktree.

**Acceptance criteria:**
- Worktree path and branch are persisted.
- Logs are linked to session and task with monotonic offsets.
- Known secret variants are rejected before snapshot persistence.
- No plaintext secret in snapshot, database, audit, or logs.
- Process-group cancellation kills the whole tree.

**Status: Implemented.**

## Flow 4: Start A Tmux Session And Attach

1. Developer starts a tmux session: `agents session start --task task_xxx -- make test` (config: `runner.type: tmux`).
2. System creates the session, provisions worktree, resolves secrets, launches tmux.
3. Session enters `running` and returns immediately (non-blocking).
4. Developer attaches: `agents session attach --id sess_xxx`.
5. Developer observes or interacts with the terminal.
6. Developer detaches (process continues).
7. On completion, system reconciles the retained tmux pane and records terminal state.

**Acceptance criteria:**
- Session ID is available before blocking.
- Attach works only for tmux sessions in `running` status.
- Detach does not stop the process.
- Completion is reconciled even if the CLI process exits.

**Status: Implemented.**

## Flow 5: Human Approval Gate

1. Config has `policy.approval_required: true`.
2. User starts a session: system creates it in `waiting_approval` with a pending approval record.
3. No process spawns. No secrets are resolved.
4. Approver decides: `agents approval approve --id approval_xxx --comment "looks good"`.
5. System records the decision in an audit event.
6. User launches the approved session: `agents session start --id sess_xxx`.
7. System verifies the approval, then provisions, resolves, and spawns.

**Acceptance criteria:**
- Protected session never spawns before `approved` decision.
- Rejected and feedback decisions block launch.
- Retry of an approval-gated session creates a fresh pending approval.
- Known secrets are validated (via fingerprints, no decryption) before snapshot persistence.

**Status: Implemented.**

## Flow 6: Inspect Failure And Retry

1. User opens a failed session: `agents session get --id sess_xxx`.
2. User reads logs: `agents session logs --id sess_xxx`.
3. User retries: `agents session retry --id sess_xxx`.
4. System creates a new session attempt referencing the predecessor.
5. Predecessor's logs, artifacts, and audit records are never overwritten.
6. If predecessor was approval-gated, retry receives a fresh pending approval.
7. User starts the retried session: `agents session start --id sess_new`.

**Acceptance criteria:**
- Retry creates a new session ID with `PredecessorID` set.
- Predecessor state is immutable.
- Retry of a canceled session is valid (the only terminal state reachable without a runner in Phase 1).

**Status: Implemented.**

## Flow 7: Read Audit Trail

1. User reads the audit trail: `agents audit read --project proj_xxx`.
2. System returns all events in monotonic sequence order.
3. Each event includes: sequence, timestamp, actor, action, detail, and optional task/session scope.
4. User can answer: who ran what, where, with which runner, and what happened.

**Acceptance criteria:**
- Audit is append-only (UPDATE/DELETE rejected by triggers).
- Hash chain verifies integrity at startup.
- Events are project-scoped.

**Status: Implemented.**

## Flow 8: Cancel A Running Session

1. User cancels: `agents session cancel --id sess_xxx`.
2. System signals the process group (not just the PID).
3. Session transitions to `canceled`.
4. Audit event records the cancellation.
5. Worktree is cleaned up.

**Acceptance criteria:**
- Cancel kills the whole process group, not just the parent.
- Cancel is valid from `queued`, `starting`, `running`.
- Terminal sessions are not re-enterable after cancel.

**Status: Implemented.**

## Flow 9: Restart Reconciliation

1. Orchestrator restarts (process crash, machine reboot).
2. At startup, system verifies audit ledger integrity (hash chain).
3. System reconciles all active (non-terminal) sessions:
   - Running with verified process identity → remains running (audited).
   - Running with dead process → marked `failed` (audited).
   - Retained tmux pane with completion → terminal state recorded (audited).
   - Queued → attempt start or mark `failed` (audited).
4. Every reconciliation outcome produces a durable audit event.

**Acceptance criteria:**
- No active session is silently lost.
- PID reuse is detected via process identity (start time), not PID alone.
- Reconciliation is auditable.

**Status: Implemented.**

## Flow 10: Use The HTTP API

1. User starts the server: `agents serve --addr 127.0.0.1:9191`.
2. User creates a project via HTTP: `POST /api/v1/projects`.
3. User creates a task: `POST /api/v1/tasks`.
4. User starts a session: `POST /api/v1/sessions`.
5. User streams logs via SSE: `GET /api/v1/sessions/{id}/logs` with `Accept: text/event-stream`.
6. User reads audit: `GET /api/v1/audit-events?project_id=...`.
7. All operations use the same application use cases as the CLI.

**Acceptance criteria:**
- CLI and HTTP exercise identical use cases.
- Unknown JSON fields rejected.
- Error responses never leak secrets, argv, or vault diagnostics.
- SSE streaming supports resume cursor.

**Status: Implemented.**

## Flow 11: Collect Artifacts

1. Session completes successfully with `--artifact coverage.out`.
2. System collects the artifact from the worktree using O_NOFOLLOW descriptor-safe resolution.
3. Artifact metadata (name, size, SHA-256, redacted preview) is persisted.
4. User lists artifacts: `agents artifact list --session sess_xxx`.

**Acceptance criteria:**
- Absolute paths, `..` traversal, and symlinks (including root replacement) are rejected.
- File size is bounded (10 MiB max).
- Preview is redacted (max 64 KiB).

**Status: Implemented.**

## Flow 12: Быстрый запуск из текущего каталога

Цель сценария — дать быстрый CLI entry point, похожий на современные coding
agent CLIs, без потери существующих security и audit guarantees.

### Запуск

```bash
# Git PWD: isolated worktree by default
agents run "исправь падающий тест"

# Явно выбрать изолированный Git worktree
agents run --isolated "реализуй endpoint"

# Использовать уже существующую задачу
agents run --task task_xxx "продолжи работу"
```

1. User запускает `agents run <request>` из текущего каталога.
2. System получает physical canonical cwd, не доверяя spoofed `PWD`, и
   определяет git repository root, если он существует.
3. System ищет project resource, содержащий текущий путь:
   - один match — использует его;
   - несколько matches — выбирает самый специфичный resource (наиболее длинный
     canonical path); при равенстве выбирает первый в стабильном порядке ID;
    - нет matches — создаёт dynamic project и resource:
      - canonical local path остаётся execution source of truth;
      - git `origin`, если доступен, сохраняется только как display/integration
        metadata, не заменяет локальный путь;
      - вне git repository создаётся честный `local_dir` resource.
4. Если `--task` не указан, System создаёт task из `<request>` и переводит его
   в состояние, необходимое для запуска.
5. System выбирает configured execution profile: CLI, provider, model, runner,
   timeout, approval policy и допустимые SecretRef bindings.
6. System uses the selected profile's runner/capabilities and returns the
   durable session identity; interactive tmux profiles remain attachable.
7. Для Git execution по умолчанию создаётся owned isolated worktree через
   approved `worktree-first` setup contract. Для non-Git directory execution
   явно фиксируется как validated `current_worktree`; `--isolated` отклоняется
   без masquerading as Git.
8. Все созданные project/task/session/profile decisions фиксируются в audit.

### Acceptance criteria

- Dynamic project creation не добавляет current path сразу во все совпавшие
  projects; выбор resource детерминирован и auditable.
- Local canonical path используется runner'ом; git origin не является execution
  path и не влияет на containment checks.
- `agents run` не передаёт plaintext secrets в dynamic project, task, snapshot,
  audit или history.
- Default profile не обходит approval gate: protected session остаётся
  `waiting_approval` до решения.
- Current-worktree mode и isolated-worktree mode записываются в immutable
  session snapshot/audit.

**Status: Implemented.** HTTP-клиенты используют `POST /api/v1/run` и передают
daemon-visible `working_dir`; транспорт не подменяет cwd клиента.

## Flow 13: Продолжение последней session с import history (Planned)

```bash
# Предпочитает последнюю совместимую session для текущего пути/project
agents run --continue

# Разрешает поиск последней совместимой session глобально
agents run --continue --global
```

1. User запускает `agents run --continue` из текущего каталога.
2. System ищет source session в порядке:
   1. session текущего project resource, содержащего текущий путь;
   2. последняя совместимая session того же project;
   3. только при `--global` — последняя совместимая session текущего actor
      независимо от project.
3. System проверяет compatibility source snapshot и выбранного profile:
   runner/CLI/provider/model поддерживают continuation, source session не
   находится в несовместимом состоянии, а policy допускает новый attempt.
4. System всегда создаёт **новую** session с `predecessor_id`; source session и
   её snapshot неизменяемы.
5. System создаёт immutable redacted `HistoryBundle`/handoff для новой session.
   Bundle доступен и agent, и user через session inspection/API. Он содержит
   source session references, user request, task context, redacted bounded log
   summary/tail и artifact metadata; не содержит plaintext secrets, raw argv,
   raw environment, unredacted logs или vault material.
6. Если source session была protected, новая session получает fresh pending
   approval. Старое approval никогда не авторизует continuation.
7. После policy checks System запускает interactive session по умолчанию либо
   `--non-interactive` session при явном флаге.

### Acceptance criteria

- Continuation не изменяет source session, её logs, snapshot, approval или audit.
- HistoryBundle имеет bounded size/retention, source references и redaction до
  persistence/display.
- Agent получает bundle только через configured profile adapter; user видит ту
  же redacted history через CLI/HTTP API.
- Несовместимый profile, отсутствующая resume capability или запрещённый policy
  приводят к явной ошибке или созданию новой обычной session только по явному
  выбору user.
- `--continue --global` никогда не пересекает project/actor authorization
  boundary после появления multi-user mode.

## User Stories: Developer

- As a developer, I want to start a command from a task so that the work is traceable.
- As a developer, I want each run to use an isolated worktree so that changes don't corrupt my main checkout.
- As a developer, I want to attach to the running terminal (tmux) so that I can guide or inspect.
- As a developer, I want to rerun a failed session so that transient failures don't require a new task.
- As a developer, I want logs and artifacts in the task so that I can review results later.
- As a developer, I want `agents run "request"` to start an interactive session
  from my current directory by default, so that I do not need to manually create
  a project, task, and tmux session first.
- As a developer, I want `--non-interactive` when I need a scriptable command,
  so that automation does not open an interactive terminal.
- As a developer, I want `agents run --continue` to create a new session with
  redacted context from the relevant previous session, so that both I and the
  agent can continue work without manually copying history.

## User Stories: Tech Lead

- As a tech lead, I want to see all runs for a task so that I can judge progress and risk.
- As a tech lead, I want approvals to be visible in audit so that process blockers are explicit.
- As a tech lead, I want failed runs to be retryable so that failures are actionable.
- As a tech lead, I want the audit trail to answer "who ran what, where, and what happened."

## User Stories: DevOps/Platform Engineer

- As a platform engineer, I want runner config with explicit env allowlists so that execution is controlled.
- As a platform engineer, I want Docker/K8s runners behind one interface so that workflows are portable (deferred).
- As a platform engineer, I want concurrency limits so that agents don't exhaust capacity (deferred).

## User Stories: Security/Admin

- As an admin, I want secret refs and audit events so that I know which run used which secret.
- As an admin, I want log redaction so that known secrets are not exposed in logs or downloads.
- As an admin, I want risky commands to require approval so that agents cannot execute unchecked.
- As an admin, I want validation to never decrypt secrets so that plaintext exposure is minimized.
- As an admin, I want OIDC/RBAC in server mode (deferred to Phase 5+).

## Edge Cases

| Case | Expected Behavior | Status |
|---|---|---|
| Runner process dies | Session becomes `failed`; audit event emitted; worktree cleaned up. | Done |
| Orchestrator restarts | Active sessions reconciled with audit per outcome; no session silently lost. | Done |
| Secret is rotated mid-run | Existing session continues with injected value; new sessions use latest. | Done (rotation changes fingerprints; old value no longer detected) |
| Log contains known secret | Secret is masked in live stream, stored log, and API response. | Done |
| User lacks attach capability | Attach rejected; status/logs still available. | Done (local single-user; RBAC deferred) |
| PID reuse after restart | Process identity (start time) detects reuse; session marked `failed`. | Done |
| Symlink escape in artifacts | O_NOFOLLOW on every path component; root replacement rejected. | Done |
| ANSI-obfuscated secret in output | ANSI sequences stripped before matching; secret redacted. | Done |
| Secret split across log chunks | Bounded look-behind buffer catches cross-boundary secrets. | Done |
| Audit tamper attempt | Hash chain detects modification; startup blocks execution. | Done |
| Concurrent task transition | CAS ensures exactly one succeeds; others get `ErrVersionConflict`. | Done |
