# Product Requirements: Agents Orchestrator

Дата: 2026-06-06 (initial PRD), 2026-07-14 (updated to reflect implemented state)
Статус: accepted PRD
Связанные материалы: [PRODUCT_VISION.md](PRODUCT_VISION.md), [USER_FLOWS.md](USER_FLOWS.md), [VENDOR_ANALYSIS.md](VENDOR_ANALYSIS.md), [../plans/005-execution-control-plane-recovery.md](../plans/005-execution-control-plane-recovery.md)

---

## Problem Statement

AI agents and automation runners can change code, run commands, access services and produce artifacts, but current project management systems usually only track human task status. Execution happens outside the task system, often in local terminals or CI logs, with weak links to approvals, secrets, workspace isolation and audit history.

Agents Orchestrator makes execution a first-class part of task management: every task can start controlled command workflows with clear ownership, state, logs, artifacts, approvals and security boundaries.

## Goals

| Goal | Success Criteria | Status |
|---|---|---|
| Make tasks executable | A task can start a session through a configured runner and show status/logs/artifacts. | Done |
| Preserve operator control | Users can approve, cancel, retry and inspect runs from task context. | Done |
| Improve safety | Secrets are injected by reference, logs are redacted, risky actions require approval. | Done |
| Support multiple execution backends | Architecture supports shell, tmux, and Docker helper execution through adapters. | Shell + tmux + Docker/Podman helper done; K8s/Scion deferred |
| HTTP API parity | CLI and HTTP exercise identical application use cases. | Done |

## Non-Goals

| Non-Goal | Rationale |
|---|---|
| Full Jira clone | CLI + HTTP API is the product surface; PM integration is deferred. |
| Full CI/CD replacement | Quality gates are needed, but CI systems can remain external. |
| Full AI chat platform | Existing AI CLIs and terminal sessions remain the primary interaction model. |
| Full MCP gateway | Execution/task foundation must come first. |
| Full enterprise SaaS | Local/self-hosted single-node mode validates product before multi-tenant hardening. |
| Workflow DAG editor | Session lifecycle is first; DAG is a Phase 5+ extension. |

## Domain Model (Implemented)

| Entity | Description |
|---|---|
| **Project** | Namespace and resource/policy owner. Has a canonical executable local resource (`git_repo` or managed `local_dir`). |
| **Resource** | Attached resource: `git_repo` (executable), `local_dir`, `mcp_server`, `data_source`. |
| **Task** | Durable work item with title, description, status, and optimistic version. |
| **Session** | One execution attempt for a task. Has an immutable snapshot. |
| **Approval** | Binding gate for a session. Blocks spawn until decided. |
| **ExecutionSnapshot** | Immutable input record: argv, env names, secret refs, resource ref, policy. No plaintext secrets. |
| **Artifact** | Metadata for a bounded, validated file reference with redacted preview. |
| **AuditEvent** | Append-only security-relevant fact with monotonic sequence and hash chain. |
| **SecretRef** | Reference only (ID + scope); resolved at spawn time, never persisted as plaintext. |

## P0 Requirements: Product Foundation

| ID | Requirement | Acceptance Criteria | Status |
|---|---|---|---|
| P0-1 | Tasks can own execution runs | Given a task, when a user starts a session, then a session is created and linked to the task. | Done |
| P0-2 | Runner API abstraction | A runner supports start, cancel, logs and result reporting through `ports.Runner`. | Done |
| P0-3 | Shell runner | A local runner executes argv-only commands and streams redacted logs. | Done |
| P0-4 | Session status lifecycle | Sessions expose queued, starting, running, waiting_approval, succeeded, failed, timed_out, canceled. | Done |
| P0-5 | Log collection | stdout/stderr are captured, redacted, and linked to session/task. | Done |
| P0-6 | Secret references | Sessions reference secrets by SecretRef (ID + scope), not by plaintext values. | Done |
| P0-7 | Known-secret redaction | Injected secret values are masked in logs before display/persistence via keyed fingerprints. | Done |
| P0-8 | Human approval gate | A session can pause in `waiting_approval` until an authorized user approves or rejects. | Done |
| P0-9 | Retry and rerun | Failed/canceled session can be retried as a new attempt referencing its predecessor. | Done |
| P0-10 | Audit trail | Session lifecycle, approvals, failures and secret use emit append-only audit events. | Done |
| P0-11 | Worktree support | Sessions create isolated git worktrees with branch/ref validation and cleanup. | Done |
| P0-12 | Local mode | Product works for a single user without enterprise auth. | Done |
| P0-13 | HTTP API | CLI and HTTP exercise identical application use cases. | Done |
| P0-14 | Tmux runner | Async terminal runner with attach, completion reconciliation, same lifecycle contract. | Done |
| P0-15 | Artifact collection | Bounded, symlink-safe artifact collection with redacted previews. | Done |
| P0-16 | Restart reconciliation | Active sessions reconciled at startup with audit per outcome. | Done |

## P1 Requirements: Planned But Not Yet Implemented

| ID | Requirement | Acceptance Criteria |
|---|---|---|
| P1-1 | Vault CLI commands | `agents vault put/list/rotate` for secret management (implemented 2026-08-23: project-scoped refs, stdin-only values, audited put/rotate). |
| P1-2 | Terminal WebSocket | Live terminal attach via WebSocket with single-use session-bound tokens. |
| P1-3 | External secret backends | HashiCorp Vault, AWS Secrets Manager, Kubernetes secrets through `ports.SecretVault`. |
| P1-4 | Schedules | Scheduled session execution with same audit/retry/approval semantics. |
| P1-5 | Docker runner | Container execution with read-only rootfs, non-root helper images, dropped capabilities, bridge network and bounded resources. Done as an auxiliary single-node runtime; it is not a VM-grade or multi-tenant jail. |

## P2 Requirements: Enterprise And Advanced Runtime

| ID | Requirement | Acceptance Criteria |
|---|---|---|
| P2-1 | Server-mode auth | OIDC/SSO login and session management in server mode. |
| P2-2 | Fine-grained RBAC | Policy controls task/run/secret/log/approval/runner/admin actions. |
| P2-3 | Kubernetes runner | Session runs as pod/job with namespace/resource policy. |
| P2-4 | Scion runner | Scion runtime for isolated AI agent execution. |
| P2-5 | MCP gateway | Agents access project-scoped MCP servers through audited proxy. |
| P2-6 | AI provider proxy | AI CLIs route through proxy for credentials, rate limits and model policy. |
| P2-7 | Workflow DAG model | Ordered step graph reusing session lifecycle, approval/retry/audit. |
| P2-8 | External audit export | Audit events exportable to SIEM/OTLP. |
| P2-9 | PM integration | Typed API/webhooks to external PM systems (summaries only, no secrets). |

## Security Requirements

| ID | Requirement | Status |
|---|---|---|
| S-1 | Do not copy `.env`, `secrets/` or credential directories into worktrees. | Done: no host `$HOME`, credential directory, Docker socket, SSH agent, or Git credential helper mount. |
| S-2 | Runner mounts must be explicit and reviewable. | Done: no caller-defined environment values; fixed allowlist only. |
| S-3 | Secret use records secret identifier, scope, session, actor — never plaintext. | Done: audit contains only SecretRef metadata. |
| S-4 | Log redaction applies to stored logs, live streams, and downloads. | Done: streaming redactor covers raw, base64, URL-base64, hex, ANSI, chunk boundaries. |
| S-5 | Risky actions can require approval before execution. | Done: `policy.approval_required` gate. |
| S-6 | Validation never decrypts secrets. | Done: keyed-fingerprint validation, zero AEAD Open calls. |
| S-7 | No dynamic plugins or untrusted code in MVP. | Done: no dynamic plugins, downloaded runners, or arbitrary policy code. |
| S-8 | Path safety: reject traversal, symlinks, root replacement. | Done: O_NOFOLLOW descriptor-safe resolution for worktree and artifacts. |
| S-9 | Audit is insert-only at database level. | Done: BEFORE UPDATE/DELETE triggers abort modification. |

## Technical Requirements

| ID | Requirement | Status |
|---|---|---|
| T-1 | Execution service has a stable API independent of transport. | Done: application use cases; CLI and HTTP are thin adapters. |
| T-2 | Runner adapters are isolated modules with explicit capabilities. | Done: `ports.Runner` interface; shell and tmux implementations. |
| T-3 | Run state is durable enough to recover after process restart. | Done: SQLite + process identity reconciliation. |
| T-4 | Task/run links are stable. | Done: project-scoped entities with foreign keys. |
| T-5 | File and DB state is reconcilable after crash. | Done: audit hash-chain verification at startup. |
| T-6 | Configuration is schema-first and strict. | Done: v1 config with generated JSON Schema, legacy-key rejection. |
