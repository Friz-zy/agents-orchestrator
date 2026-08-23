# Vendor Comparison And Fork Options

Дата: 2026-06-06 (initial vendor-selection baseline), 2026-07-14 (updated with resolution)
Статус: historical analysis with resolved decision
Связанные материалы: [PRODUCT_VISION.md](PRODUCT_VISION.md), [PRODUCT_REQUIREMENTS.md](PRODUCT_REQUIREMENTS.md)

---

> **Decision resolved.** The project proceeded with Option D (own execution control
> plane, no PM fork). The CLI + HTTP API is the product surface. This document is
> retained as historical product-owner analysis that informed the decision.

## Source Code Links

- Plane: https://github.com/makeplane/plane
- OpenProject: https://github.com/opf/openproject
- Stoneforge: https://github.com/stoneforge-ai/stoneforge
- SwarmClaw: https://github.com/swarmclawai/swarmclaw
- OpenASE: https://github.com/PacificStudio/openase

## Two-Layer Decision

There are two different decisions:

1. **Product/task layer**: where tasks, workspaces, boards, users, permissions and task pages live.
2. **Execution layer**: where commands, shell, Docker, Scion, k8s, logs, TTY, secrets and audit live.

The product should not force one system to solve both layers if that creates a worse architecture.

## Evaluation Criteria

| Criterion | Why It Matters |
|---|---|
| Jira-like task/project maturity | We need workspace/project/task management, not just run history. |
| AI/agent workflow fit | We need task-linked runs, worktrees, sessions and gates. |
| Runner extensibility | We need shell/tmux/Docker/Scion/k8s adapters. |
| Enterprise auth/RBAC | Server mode needs admins/users, OIDC/SSO/LDAP/SAML/SCIM path. |
| Workspace isolation | Workspaces should contain many projects. |
| Code quality/forkability | Fork must be maintainable and extensible. |
| Secrets/log security | Secrets, masking and audit must be designed into execution. |
| OSS/edition risk | Some enterprise features may be paid or unavailable in community edition. |

## AI-Native Candidates

| Project | Strengths | Gaps | Outcome |
|---|---|---|---|
| OpenASE | Go backend, Svelte UI, Postgres schema, organizations/projects/tickets/workflows/agents/machines/secrets/RBAC, OIDC, scheduler, PTY/websocket. | No confirmed LDAP/SAML/SCIM, k8s not implemented, Docker/Scion not first-class, secret masking not fully proven. | Not forked. Borrowed schema/workflow concepts. |
| Stoneforge | Strong AI coding-agent model, tasks/plans/workflows, worktrees, PTY, Director/Worker/Steward, merge steward, agent pools. | Weak enterprise auth/RBAC, no Docker/k8s/Scion, weak secret/masking, repo-local model. | Reference for worktree/session UX. |
| SwarmClaw | Rich agent runtime, MCP concepts, task queue, retries, quality gates, shell/Docker, many providers. | Next.js monolith, access-key auth, no enterprise SSO/RBAC, no true Jira base, no k8s/Scion. | Reference for MCP/agent runtime ideas. |

## Project Management Candidates

| Project | Strengths | Gaps | Outcome |
|---|---|---|---|
| Plane | Modern Jira-like UX, workspaces/projects/work items, epics/initiatives/pages/custom fields, self-host. | Enterprise SSO/RBAC/SCIM availability must be checked by edition; execution UI must be built. | Not selected; PM integration deferred. |
| OpenProject | Mature self-host PM, work packages, hierarchy, roles/permissions, LDAP/OIDC/SAML/SCIM, plugins, API, webhooks. | Heavier Rails/Angular codebase; less AI-native; some enterprise features may be paid. | Not selected; PM integration deferred. |
| GitLab CE | Issues/work items, repos, CI runners, logs, variables/secrets, webhooks, LDAP/OAuth/SAML. | Code forge first, PM UX less Jira-like; forking heavy. | Not selected as PM base. |

## Fit Matrix

Scores: 1 low, 5 high.

| Candidate | PM/Jira Fit | AI Fit | Runner Fit | Enterprise Fit | Forkability | Overall |
|---|---:|---:|---:|---:|---:|---:|
| OpenASE | 4 | 5 | 3 | 3 | 4 | 4.0 |
| Plane | 5 | 2 | 1 | 3 | 3 | 3.6 |
| OpenProject | 5 | 1 | 1 | 5 | 3 | 3.6 |
| Stoneforge | 3 | 5 | 2 | 1 | 3 | 3.2 |
| SwarmClaw | 2 | 5 | 3 | 1 | 2 | 2.8 |
| GitLab CE | 3 | 2 | 5 | 4 | 1 | 3.0 |
| **Own (chosen)** | **3** | **4** | **4** | **2** | **5** | **3.6** |

## Fork/Integration Options Evaluated

### Option A: OpenASE Fork

Keep org/project/ticket/workflow UI and schema, replace runner layer, add Scion/Docker/k8s adapters, harden secrets/log redaction/audit.

**Pros:** Closest AI-native control plane. Go backend. Already has ticket/workflow/agent concepts.
**Cons:** Not production-hard enterprise foundation. Backend replacement is expensive. Runtime/security hardening required.

**Outcome: Not chosen.** Borrowed schema/workflow concepts but did not fork.

### Option B: Plane + Execution Service

Workspaces/projects/tasks/modern PM UX, execution service plugin/panel/API integration, runs/logs/artifacts/approvals linked to Plane issues.

**Pros:** Best modern Jira-like UX. Avoids building task/project UI early.
**Cons:** Need to verify OSS vs enterprise feature boundaries. AI/runner UI must be added.

**Outcome: Not chosen.** PM integration deferred to Phase 5+.

### Option C: OpenProject + Execution Service

Enterprise PM/RBAC/SSO/plugins/API/webhooks, execution service attached to work packages.

**Pros:** Strongest enterprise self-host posture. Mature permissions, LDAP/OIDC/SAML/SCIM.
**Cons:** Heavier Rails/Angular/plugin development. Less AI-native.

**Outcome: Not chosen.** PM integration deferred to Phase 5+.

### Option D: Own Execution Control Plane (Chosen)

Own CLI + HTTP API control plane with clean architecture. Borrow ideas from Stoneforge (worktree/session UX), SwarmClaw (MCP/provider/task queue), OpenASE (schema/workflow concepts).

**Pros:**
- Maximum control. No upstream constraints. Exact fit to execution/security model.
- Go single binary, pure-Go SQLite, no cgo.
- Clean architecture: domain → application → ports → adapters → bootstrap.
- CLI and HTTP share identical application use cases.

**Cons:**
- Highest delivery cost (but justified by security requirements).
- No pre-built PM UI (CLI + HTTP API is the surface).
- Rebuilds some task management primitives.

**Outcome: Chosen.** Implemented as plan 005 (execution control plane recovery).

## What Was Borrowed

| Source | Borrowed Concept | How It Manifests |
|---|---|---|
| Stoneforge | Git worktree isolation, PTY session UX, terminal attach | Worktree provisioner, tmux runner with attach |
| SwarmClaw | Task queue, retry/dead-letter patterns, quality gates | Retry session with predecessor reference, approval gates |
| OpenASE | Schema/workflow concepts, secret scoping | Project/resource/task/session model, SecretRef scoping |

## Resolution

The project proceeded with Option D. The canonical implementation plan
(`plans/005-execution-control-plane-recovery.md`) defines a clean-slate
execution control plane with:

- Single Go binary, pure-Go SQLite, no external services.
- CLI + HTTP API as the product surface (no browser UI in MVP).
- Shell and tmux runners (Docker/K8s/Scion deferred to Phase 5+).
- Keyed-fingerprint vault (no plaintext decryption during validation).
- Append-only audit ledger with hash chain.
- Single-user local trust model (OIDC/RBAC deferred to Phase 5+).

PM integration (Plane, OpenProject, or external) remains a Phase 5+ option
through typed API/webhooks. The PM layer would receive summaries and references,
never secret/runtime internals.
