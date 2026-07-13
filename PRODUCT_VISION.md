# Product Vision: Agents Orchestrator

Дата: 2026-06-06  
Статус: initial product-owner baseline  
Связанные материалы: `plans/001-implementation-plan.md`, `ai-agents.md`, `PRODUCT_REQUIREMENTS.md`, `USER_FLOWS_AND_STORIES.md`, `VENDOR_COMPARISON_AND_FORK_OPTIONS.md`

## One-Liner

Agents Orchestrator - self-hosted control plane для задач, AI agents, командных раннеров и workflow, где каждая задача может безопасно запускать AI/CLI/script execution в изолированном runtime с логами, approvals, secret handling и audit trail.

## Product Thesis

Команды уже используют AI coding agents, shell scripts, Docker jobs, Kubernetes jobs, MCP tools, CI/CD checks и ручные runbooks, но эти действия часто живут в разных системах: Jira/Linear для задач, терминал для AI, CI для проверок, секреты в отдельных vault, логи в файлах, approvals в чате. В результате сложно понять, кто что запустил, в каком workspace, с какими секретами, по какой задаче, какие gate прошли, где логи и можно ли безопасно повторить выполнение.

Agents Orchestrator должен связать project/task management и execution plane: задача становится не только описанием работы, но и контролируемой точкой запуска AI agents и команд, с воспроизводимым workflow, изоляцией, логами, approvals и audit.

## Vision Statement

Мы строим open/self-hosted платформу, которая превращает task/project management в executable workspace: каждая задача может иметь workflow, агентные сессии, command runs, worktrees, artifacts, approvals и audit history. Пользователь видит не только статус задачи, но и все действия, которые были выполнены для ее решения.

## Core Positioning

Agents Orchestrator не является:

- generic automation canvas уровня n8n;
- data pipeline scheduler уровня Airflow/DolphinScheduler;
- только runbook UI уровня Rundeck;
- только AI chat/runtime уровня SwarmClaw;
- только coding-agent dashboard уровня Stoneforge;
- полной заменой GitHub Actions/GitLab CI в MVP.

Agents Orchestrator является:

- task/project control plane для AI и командного execution;
- bridge между Jira-like задачами и execution runtime;
- системой наблюдаемости и управления agent/script runs;
- платформой для безопасной инжекции секретов, log redaction, approvals и audit;
- local-first/self-hosted продуктом, который может вырасти в enterprise server mode.

## Target Users

| Persona | Problem | Desired Outcome |
|---|---|---|
| Solo AI power user | AI agents запускаются вручную, состояние теряется, логи разбросаны. | Создать задачу, запустить агента, видеть terminal/logs, rerun/approve, получить результат. |
| Engineering team lead | Нужно контролировать AI-generated work, gates, review и merge queue. | Видеть задачи, worktrees, agent runs, test gates, failures, fix tasks и audit. |
| Platform/DevOps engineer | Runbooks/scripts требуют параметров, секретов, approvals, логов и RBAC. | Запускать shell/docker/k8s/Scion runners из задач с policy и audit. |
| Security/Admin | Нельзя давать агентам raw secrets и неконтролируемый shell. | Scoped secrets, log redaction, approvals, RBAC, immutable audit. |
| Product/Project manager | Jira-like task UI не показывает реальное выполнение работы AI/commands. | Task page показывает workflow runs, artifacts, approvals, logs, status и результат. |

## Product Principles

1. Task is the control point. Все execution runs должны быть привязаны к задаче, проекту и пользователю/агенту.
2. Execution plane is separate. Product/task layer не должен напрямую выполнять shell; execution service владеет runners, secrets, logs и isolation.
3. Bring your own PM layer where practical. Нужно поддержать варианты fork/integration поверх OpenASE, Plane или OpenProject.
4. Bring your own runner. Runtime backend должен поддерживать CLI/tmux, Docker, Kubernetes, Scion и future adapters.
5. Human-in-the-loop by default for risky actions. Approvals являются workflow primitive, не ручной workaround.
6. Secrets never become project files by default. Секреты передаются через scoped secret refs, временную injection и cleanup.
7. Logs are redacted before display and persistence where possible. Неизвестные секреты не гарантируются, известные секреты маскируются системно.
8. Audit is append-only. Переходы задач, approvals, runner starts, secret use и failures должны быть трассируемыми.
9. Local-first, server-ready. Первый этап должен работать локально, но architecture не должна блокировать enterprise mode.
10. Do not reinvent AI chat in MVP. Существующие AI CLIs и terminal/TTY UX остаются основным интерфейсом взаимодействия с агентами.

## Product Layers

```text
Product / PM Layer
  Project (tree via parent_id)
  ProjectResource (git_repo, mcp_server, local_dir, data_source)
  Task
  Workflow definition
  Task run history
  Approvals
  Artifacts
  Config inheritance (parent chain deep-merge)

Execution Layer
  Runner API
  CLI/tmux runner
  Docker runner
  Scion runner
  Kubernetes runner
  Secret injection
  Log redaction
  TTY/session proxy
  Audit events

Integration Layer
  Git provider
  MCP gateway
  AI provider proxy
  Webhooks/schedules/file triggers
  External PM tools
```

## Strategic Decision

The strongest architecture is a two-layer architecture:

- Product/task layer: fork or integrate with OpenASE, Plane, or OpenProject.
- Execution layer: build our own service for runners, secrets, logs, TTY, audit, policy, Scion/tmux/docker/k8s.

This avoids forcing script scheduler tools like Dagu to become Jira replacements and avoids forcing AI-native projects like Stoneforge/SwarmClaw to become enterprise PM systems.

## Candidate Product Paths

| Path | Use When | Strategic Fit |
|---|---|---|
| OpenASE fork | We want AI-native tickets/workflows/agents quickly. | Best AI-native base. Needs runtime/security hardening. |
| Plane + execution service | We want modern Jira-like UX first. | Best product UX prototype path. Enterprise edition boundaries need verification. |
| OpenProject + execution service | We want enterprise self-host/RBAC/SSO first. | Best enterprise foundation. Heavier Rails/Angular/plugin path. |
| Own PM + own execution | We want total control. | Most flexible, highest delivery cost. |

## North-Star Metric

Number of tasks completed through controlled execution with complete run history: task state, runner session, logs, artifacts, approvals and audit events.

## Success Metrics

| Metric | Target For MVP Validation |
|---|---|
| Time to first local executable task | Under 15 minutes from install to first successful run. |
| Task state recovery | No lost active task after orchestrator restart in smoke tests. |
| Run trace completeness | 100% of runner starts/stops/failures linked to task and project. |
| Log redaction baseline | Known injected secrets masked in stored and displayed logs. |
| Approval coverage | Risky workflows can block on human approval before execution. |
| Rerun reliability | Failed gate can be rerun without recreating the task. |
| User comprehension | Operator can answer: who ran what, where, with which runner, and what happened. |

## Strategic Non-Goals For MVP

- Full AI provider proxy and token accounting.
- Full MCP gateway with per-tool enterprise policy.
- Kubernetes runner as the first runtime.
- Full enterprise multi-tenant SaaS mode.
- Marketplace/dynamic untrusted plugins.
- Complete Jira clone.
- Complete CI/CD replacement.
- Broad autonomous-agent social/memory/connector platform.

## Open Questions

| Area | Question | Blocking? |
|---|---|---|
| Product base | Do we choose OpenASE, Plane, OpenProject, or own PM layer? | Yes, before UI implementation. |
| License/edition | Which enterprise features are available in OSS vs paid editions for Plane/OpenProject? | Yes, before fork/integration commitment. |
| Execution boundary | Is execution service separate process/service from PM layer from day one? | Yes. |
| Runtime | Is Scion required in MVP or can tmux/docker prove the model first? | No, but affects architecture. |
| Security | Do we require server-mode RBAC in MVP or local trust policy first? | Yes for scope. |
| Data model | Are tasks source-of-truth in external PM DB or mirrored to filesystem/YAML? | Yes. |
