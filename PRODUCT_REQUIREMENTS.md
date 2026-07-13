# Product Requirements: Agents Orchestrator

Дата: 2026-06-06  
Статус: initial PRD  
Связанные материалы: `PRODUCT_VISION.md`, `USER_FLOWS_AND_STORIES.md`, `VENDOR_COMPARISON_AND_FORK_OPTIONS.md`, `plans/001-implementation-plan.md`

## Problem Statement

AI agents and automation runners can change code, run commands, access services and produce artifacts, but current project management systems usually only track human task status. Execution happens outside the task system, often in local terminals or CI logs, with weak links to approvals, secrets, workspace isolation and audit history.

Agents Orchestrator must make execution a first-class part of task/project management: every task can define and run controlled AI/command workflows with clear ownership, state, logs, artifacts, approvals and security boundaries.

## Goals

| Goal | Success Criteria |
|---|---|
| Make tasks executable | A task can start a workflow run through a configured runner and show status/logs/artifacts. |
| Preserve operator control | Users can approve, cancel, retry and inspect runs from task context. |
| Improve safety | Secrets are injected by reference, logs are redacted, risky actions can require approval. |
| Support multiple execution backends | Architecture supports CLI/tmux, Docker, Scion and Kubernetes runners through adapters. |
| Enable fork/integration strategy | Product can be implemented over OpenASE, Plane/OpenProject or own PM layer with separate execution service. |

## Non-Goals

| Non-Goal | Rationale |
|---|---|
| Full Jira clone in MVP | We can fork/integrate existing PM systems instead of rebuilding all PM features. |
| Full CI/CD replacement | Quality gates are needed, but GitHub Actions/GitLab CI can remain external systems. |
| Full AI chat platform | Existing AI CLIs and terminal sessions remain the primary interaction model. |
| Full MCP gateway in MVP | MCP is important, but execution/task foundation must come first. |
| Full enterprise SaaS in first release | Local/self-hosted single-node mode validates product before multi-tenant hardening. |

## Domain Model

| Entity | Description |
|---|---|
| Project | Organizing namespace with parent_id tree. Aggregates resources, tasks, configs. |
| ProjectResource | Attached resource: `git_repo`, `mcp_server`, `local_dir`, `data_source`. |
| Task | Work item with description, status, priority, assignee, acceptance criteria, linked to a project. |
| Workflow | Ordered or DAG-like definition of steps, gates, approvals, runners and retry policy. |
| AgentSession | Runtime process/container/pod/Scion agent created by a run step. |
| Runner | Adapter for shell, CLI, tmux, Docker, Scion, Kubernetes or external executor. |
| Secret | Named AES-256-GCM encrypted secret scoped to project. Inherited from parent projects. |
| Artifact | File/result produced by a run, linked to task and run step. |
| AuditRecord | Append-only event for task transition, run lifecycle, secret use, approval and policy decision. |

## P0 Requirements: Product Foundation

| ID | Requirement | Acceptance Criteria |
|---|---|---|
| P0-1 | Tasks can own execution runs | Given a task, when a user starts a configured workflow, then a run is created and linked to the task. |
| P0-2 | Runner API abstraction | A runner supports start, status, cancel, logs and result reporting through a stable interface. |
| P0-3 | CLI/tmux runner | A local runner can execute shell/AI CLI commands and stream logs. |
| P0-4 | Run status lifecycle | Runs expose queued, running, waiting_approval, failed, cancelled, succeeded and blocked statuses. |
| P0-5 | Log collection | stdout/stderr are captured and linked to run/session/task. |
| P0-6 | Secret references | Workflows reference secrets by name/scope, not by plaintext values. |
| P0-7 | Known-secret redaction | Injected secret values are masked in logs before display/download. |
| P0-8 | Human approval gate | A workflow step can pause until an authorized user approves or rejects. |
| P0-9 | Retry and rerun | Failed command gate can be retried according to policy or manually rerun. |
| P0-10 | Audit trail | Runner lifecycle, approvals, failures and secret use emit append-only audit events. |
| P0-11 | Worktree support for coding tasks | Coding task runs can create/use isolated git worktree and branch. |
| P0-12 | Local mode | Product works for a single user/project without enterprise auth. |

## P1 Requirements: Usable Product

| ID | Requirement | Acceptance Criteria |
|---|---|---|
| P1-1 | Web task/run UI | Task page shows runs, sessions, logs, artifacts, approvals and retry actions. |
| P1-2 | Project templates | Users can create workflow/task/runner templates per project. |
| P1-3 | Docker runner | A workflow step can execute inside a configured container with explicit mounts/env. |
| P1-4 | File/manual/schedule triggers | Workflows can start manually, by file event or by schedule. |
| P1-5 | Artifacts | Runs can publish artifacts visible from task page. |
| P1-6 | Runner pools and concurrency | Admin can limit concurrent runs by project/runner/provider. |
| P1-7 | Basic role model | Owner/editor/viewer roles control who can start, cancel, approve and view logs. |
| P1-8 | External PM integration | Execution service can attach run state to a task from Plane/OpenProject/OpenASE integration. |
| P1-9 | Agent CLI profiles | Claude Code, Codex, Kilo, Gemini/OpenCode-style CLIs can be configured as runner profiles. |
| P1-10 | Terminal attach | User can attach/detach/re-attach to active tmux/PTY session when runner supports it. |

## P2 Requirements: Enterprise And Advanced Runtime

| ID | Requirement | Acceptance Criteria |
|---|---|---|
| P2-1 | Server-mode auth | OIDC/SSO login and session management are available in server mode. |
| P2-2 | Enterprise IAM extensions | LDAP/SAML/SCIM support or documented integration path exists. |
| P2-3 | Fine-grained RBAC | Policy controls task/run/secret/log/approval/runner/admin actions. |
| P2-4 | Scion runner | Scion runtime can be selected for isolated AI agent execution. |
| P2-5 | Kubernetes runner | A workflow step can run as pod/job with namespace/resource policy. |
| P2-6 | MCP gateway | Agents can access project-scoped MCP servers through audited proxy. |
| P2-7 | AI provider proxy | AI CLIs can route through proxy for credentials, rate limits and model policy. |
| P2-8 | External secret backends | Vault, cloud secret stores or Kubernetes secrets can back SecretRef resolution. |
| P2-9 | Immutable audit export | Audit events can be exported to file/SIEM/OTLP. |
| P2-10 | Visual workflow editor | Users can edit workflows visually while preserving declarative source. |

## Security Requirements

| ID | Requirement |
|---|---|
| S-1 | Do not copy `.env`, `secrets/` or local credential directories into worktrees by default. |
| S-2 | Runner mounts must be explicit and reviewable. |
| S-3 | Secret use must record secret identifier, scope, run, step and actor, never plaintext. |
| S-4 | Log redaction must apply to stored logs, live streams and downloads where technically possible. |
| S-5 | Risky actions can require approval before execution. |
| S-6 | Server mode must not trust reverse-proxy auth alone for object-level authorization. |
| S-7 | Plugins/runners from untrusted sources are not loaded dynamically in MVP. |

## Technical Requirements

| ID | Requirement |
|---|---|
| T-1 | Execution service has a stable API independent from selected PM layer. |
| T-2 | Product layer can be OpenASE fork, Plane integration, OpenProject plugin or custom UI. |
| T-3 | Runner adapters are isolated modules with explicit capabilities. |
| T-4 | Run state is durable enough to recover after process restart. |
| T-5 | Task/run links are stable across PM-layer imports or sync. |
| T-6 | Workflow definitions are versioned. |
| T-7 | File and DB indexes are rebuildable or reconcilable after crash. |

## Initial Delivery Phases

| Phase | Scope |
|---|---|
| Phase 0: Decision Spikes | Compare OpenASE fork, Plane integration and OpenProject plugin with a minimal execution run proof. |
| Phase 1: Execution MVP | Build execution service with CLI/tmux runner, logs, secret refs, approvals, audit and task-link API. |
| Phase 2: Product UI MVP | Attach execution service to selected PM layer and expose runs/logs/artifacts on task pages. |
| Phase 3: Runtime Expansion | Add Docker, Scion and stronger runner pools. |
| Phase 4: Enterprise | Add OIDC/RBAC hardening, LDAP/SAML/SCIM path, audit export, external secret backends. |

## Decision Criteria For Product Base

| Criterion | Weight | Notes |
|---|---:|---|
| Jira-like workspace/project/task maturity | High | We should not rebuild this unless needed. |
| Extension/API/plugin model | High | Needed for adding execution runs with minimal fork. |
| Enterprise auth/RBAC | High | Important for server mode and procurement. |
| Runtime/agent proximity | Medium | Helps but should not override PM maturity. |
| Codebase maintainability | High | Fork must be sustainable. |
| License/edition clarity | High | OSS vs enterprise boundaries must be clear. |
| UI fit | Medium | Modern task UX reduces product work. |

## Blocking Open Questions

1. Should the first product base be OpenASE, Plane, OpenProject, or custom?
2. Is enterprise SSO/RBAC a launch requirement or Phase 4 requirement?
3. Does Scion need to be in MVP, or is CLI/tmux/Docker enough for validation?
4. Should YAML filesystem task state remain source of truth when using external PM systems?
5. Which workflows are first-class: coding-agent workflow, script/runbook workflow, or both?
