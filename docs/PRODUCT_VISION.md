# Product Vision: Agents Orchestrator

Дата: 2026-06-06 (initial baseline), 2026-07-14 (updated to reflect implemented state)
Статус: accepted product vision
Связанные материалы: [PRODUCT_REQUIREMENTS.md](PRODUCT_REQUIREMENTS.md), [USER_FLOWS.md](USER_FLOWS.md), [VENDOR_ANALYSIS.md](VENDOR_ANALYSIS.md), [../plans/005-execution-control-plane-recovery.md](../plans/005-execution-control-plane-recovery.md)

---

## One-Liner

Agents Orchestrator — self-hosted control plane для задач и command execution, где каждая задача может безопасно запускать shell/CLI/script execution в изолированном git worktree с redacted logs, approvals, secret handling и append-only audit trail.

## Product Thesis

Команды уже используют AI coding agents, shell scripts, Docker jobs, MCP tools и ручные runbooks, но эти действия часто живут в разных системах: Jira/Linear для задач, терминал для AI, CI для проверок, секреты в отдельных vault, логи в файлах, approvals в чате. В результате сложно понять, кто что запустил, в каком workspace, с какими секретами, по какой задаче, какие gate прошли, где логи и можно ли безопасно повторить выполнение.

Agents Orchestrator связывает task management и execution plane: задача становится не только описанием работы, но и контролируемой точкой запуска commands, с воспроизводимым execution, изоляцией, логами, approvals и audit.

## Vision Statement

Мы строим open/self-hosted платформу, которая превращает task management в executable workspace: каждая задача может иметь execution sessions, command runs, worktrees, artifacts, approvals и audit history. Пользователь видит не только статус задачи, но и все действия, которые были выполнены для её решения.

## Core Positioning

Agents Orchestrator не является:

- generic automation canvas уровня n8n;
- data pipeline scheduler уровня Airflow/DolphinScheduler;
- только runbook UI уровня Rundeck;
- только AI chat/runtime уровня SwarmClaw;
- полной заменой GitHub Actions/GitLab CI;
- workflow DAG editor или scheduler (deferred).

Agents Orchestrator является:

- task control plane для command execution;
- системой наблюдаемости и управления script/agent runs;
- платформой для безопасной инжекции секретов, log redaction, approvals и audit;
- local-first/self-hosted продуктом, который может вырасти в enterprise server mode.

## Target Users

| Persona | Problem | Desired Outcome |
|---|---|---|
| Solo developer/power user | Команды запускаются вручную, состояние теряется, логи разбросаны. | Создать задачу, запустить команду, видеть logs, rerun/approve, получить результат. |
| Engineering team lead | Нужно контролировать automated work, gates, review и retry. | Видеть задачи, worktrees, runs, test gates, failures, fix tasks и audit. |
| Platform/DevOps engineer | Runbooks/scripts требуют параметров, секретов, approvals, логов. | Запускать shell/tmux runners из задач с policy и audit. |
| Security/Admin | Нельзя давать agents raw secrets и неконтролируемый shell. | Scoped secrets, log redaction, approvals, immutable audit. |

## Product Principles

1. **Task is the control point.** Все execution runs привязаны к задаче, проекту и пользователю.
2. **Execution plane is separate.** Product/task layer не выполняет shell напрямую; execution layer владеет runners, secrets, logs и isolation.
3. **Bring your own runner.** Runtime backend поддерживает shell, tmux и future adapters (Docker, K8s, Scion).
4. **Human-in-the-loop by default for risky actions.** Approvals являются workflow primitive, не ручной workaround.
5. **Secrets never become project files.** Секреты передаются через scoped secret refs, временную injection и cleanup.
6. **Logs are redacted before display and persistence.** Известные секреты маскируются системно через keyed fingerprints.
7. **Audit is append-only.** Переходы задач, approvals, runner starts, secret use и failures трассируемы.
8. **Local-first, server-ready.** Продукт работает локально, но architecture не блокирует enterprise mode.
9. **Do not reinvent AI chat.** Существующие AI CLIs и terminal/TTY UX остаются основным интерфейсом.
10. **Clean break over compatibility.** План 005 — clean-slate переработка без legacy migration.

## Product Layers (Implemented)

```text
Product Layer (CLI + HTTP API)
  Project (namespace + canonical resource)
  Task (durable work item with state machine)
  Session (one execution attempt with immutable snapshot)
  Approval (binding gate)
  Artifact (bounded, validated file reference)

Execution Layer
  Shell runner (argv-only, process-group, timeout)
  Tmux runner (async, attachable, completion reconciliation)
  Secret vault (AES-256-GCM, keyed-fingerprint validation)
  Worktree provisioner (git, O_NOFOLLOW containment)
  Streaming redacted logs (ANSI-aware, chunk-boundary safe)
  Restart reconciliation (process identity verification)
  Append-only audit ledger (hash chain, insert-only triggers)
```

## North-Star Metric

Number of tasks completed through controlled execution with complete run history: task state, runner session, logs, artifacts, approvals and audit events.

## Success Metrics

| Metric | Target | Status |
|---|---|---|
| Time to first local executable task | Under 15 minutes from install to first successful run. | Achieved: `init → project register → task create → session start` in seconds. |
| Task state recovery | No lost active task after orchestrator restart. | Achieved: restart reconciliation with process identity verification. |
| Run trace completeness | 100% of runner starts/stops/failures linked to task and project. | Achieved: every mutation has a project-scoped audit event. |
| Log redaction baseline | Known injected secrets masked in stored and displayed logs. | Achieved: keyed-fingerprint validation + streaming redactor. |
| Approval coverage | Risky workflows can block on human approval before execution. | Achieved: single-user approval gate, fresh approval on retry. |
| Rerun reliability | Failed gate can be rerun without recreating the task. | Achieved: retry creates new session attempt with predecessor reference. |
| User comprehension | Operator can answer: who ran what, where, with which runner, and what happened. | Achieved: `agents audit read` returns full trail. |

## Strategic Non-Goals (Deferred)

- Full AI provider proxy and token accounting.
- Full MCP gateway with per-tool enterprise policy.
- Kubernetes/Scion/Docker runners (Phase 5+).
- Workflow DAG editor and scheduler (Phase 5+).
- Full enterprise multi-tenant SaaS mode.
- Browser UI, terminal iframe, PM product selection.
- Marketplace/dynamic untrusted plugins.
- Complete Jira clone.
- Complete CI/CD replacement.

## Resolved Open Questions

| Area | Original Question | Resolution |
|---|---|---|
| Product base | Own PM layer or fork (OpenASE, Plane, OpenProject)? | Resolved: own execution control plane, no PM fork. CLI + HTTP API is the product surface. |
| Execution boundary | Is execution service separate from PM layer? | Resolved: yes — single binary, but clean architecture boundaries (domain → application → ports → adapters). |
| Runtime | Is Scion required in MVP? | Resolved: no. Shell and tmux runners prove the model. |
| Security | Server-mode RBAC in MVP? | Resolved: no. Local single-user trust model; OIDC/RBAC deferred to Phase 5+. |
| Data model | External PM DB or filesystem? | Resolved: SQLite is authoritative for structured state; filesystem for logs/artifacts/vault. |
| Workflow model | DAG/workflow first-class? | Resolved: no. Session lifecycle (provision → launch → collect → complete) first; DAG is Phase 5+. |
