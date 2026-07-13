# Vendor Comparison And Fork Options

Дата: 2026-06-06  
Статус: initial vendor-selection baseline  
Связанные материалы: `PRODUCT_VISION.md`, `PRODUCT_REQUIREMENTS.md`, `USER_FLOWS_AND_STORIES.md`

## Source Code Links

- Plane source code: https://github.com/makeplane/plane
- OpenProject source code: https://github.com/opf/openproject
- Stoneforge source code: https://github.com/stoneforge-ai/stoneforge
- SwarmClaw source code: https://github.com/swarmclawai/swarmclaw
- OpenASE source code: https://github.com/PacificStudio/openase

## Decision Summary

There are two different decisions:

1. Product/task/project layer: where tasks, workspaces, boards, users, permissions and task pages live.
2. Execution layer: where AI agents, shell commands, Docker, Scion, k8s, logs, TTY, secrets and audit live.

The product should not force one system to solve both layers if that creates a worse architecture. The recommended direction is a separate execution service that can integrate with or be embedded into a selected PM/control-plane base.

## Evaluation Criteria

| Criterion | Why It Matters |
|---|---|
| Jira-like task/project maturity | We need workspace/project/task management, not just run history. |
| AI/agent workflow fit | We need task-linked AI runs, worktrees, sessions and gates. |
| Runner extensibility | We need shell/tmux/Docker/Scion/k8s adapters. |
| Enterprise auth/RBAC | Server mode needs admins/users, OIDC/SSO/LDAP/SAML/SCIM path. |
| Workspace isolation | Workspaces should contain many projects and task configurations. |
| Code quality/forkability | Fork must be maintainable and extensible. |
| Secrets/log security | Secrets, masking and audit must be designed into execution. |
| OSS/edition risk | Some enterprise features may be paid or unavailable in community edition. |

## AI-Native Candidates

| Project | Strengths | Gaps | Recommendation |
|---|---|---|---|
| OpenASE | Go backend, Svelte UI, Postgres/ent schema, organizations/projects/tickets/workflows/agents/machines/secrets/RBAC, OIDC, scheduler, PTY/websocket runtime. | No confirmed LDAP/SAML/SCIM, k8s roadmap not implemented, Docker/Scion not first-class, secret masking not fully proven, warns not public-facing. | Best AI-native fork-base. Needs runner/security hardening. |
| Stoneforge | Strong AI coding-agent model, tasks/plans/workflows, worktrees, PTY, Director/Worker/Steward, merge steward, agent pools. | Weak enterprise auth/RBAC, no Docker/k8s/Scion, weak secret/masking, repo-local `.stoneforge` model. | Use as reference for worktree/agent UX, not enterprise foundation. |
| SwarmClaw | Rich agent runtime, MCP concepts, task queue, retries, quality gates, shell/Docker pieces, many providers. | Next.js monolith, access-key auth, workspace isolation scaffolding, no enterprise SSO/RBAC, no true Jira base, no k8s/Scion. | Use as reference for MCP/agent runtime ideas, not product base. |

## Project Management Candidates

| Project | Strengths | Gaps | Recommendation |
|---|---|---|---|
| Plane | Modern Jira-like UX, workspaces/projects/work items, epics/initiatives/pages/custom fields, self-host. | Enterprise SSO/RBAC/SCIM availability must be checked by edition; execution UI must be built. | Best modern PM prototype base. |
| OpenProject | Mature self-host PM, work packages, hierarchy, roles/permissions, LDAP/OIDC/SAML/SCIM path, plugins, API, webhooks. | Heavier Rails/Angular codebase; less AI-native; some enterprise features may be paid. | Best enterprise PM base. |
| GitLab CE | Issues/work items, repos, CI runners, logs, variables/secrets, webhooks, LDAP/OAuth/SAML path. | Code forge first, PM UX less Jira-like; forking heavy. | Good execution substrate/integration, not primary PM UI. |
| Redmine | Mature, flexible issues/workflows/custom fields, LDAP, REST API, plugin ecosystem. | Old UX; SSO often plugin-based; less modern workspace model. | Enterprise-compatible fallback if UI modernization acceptable. |
| Taiga | Agile PM, epics/stories/tasks/issues, API/webhooks. | Weaker enterprise IAM/workspace maturity. | Possible lightweight agile base, not top choice. |
| Huly | Modern workspace/collaboration product. | Younger, complex infra, enterprise auth less proven. | Watchlist, not first spike. |
| Leantime | Simple PM, tasks/Gantt/roles/plugins/OIDC/LDAP. | Less mature for enterprise execution platform. | Possible lightweight option, not first spike. |
| Wekan/AppFlowy/Focalboard | Kanban/Notion-like tools. | Not enough Jira-like hierarchy and enterprise execution fit. | Not recommended as base. |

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

## Fork/Integration Options

### Option A: OpenASE Fork

```text
OpenASE fork
  -> keep org/project/ticket/workflow UI and schema
  -> replace/extend runner layer
  -> add Scion/Docker/k8s adapters
  -> harden secrets/log redaction/audit
  -> strengthen enterprise IAM over time
```

Pros:

- Closest AI-native control plane.
- Go backend aligns with current project direction.
- Already has ticket/workflow/agent/machine concepts.
- Less product-model work than building PM from scratch.

Cons:

- Not production-hard enterprise foundation as-is.
- Backend replacement is expensive.
- Runtime/security hardening is required.

Use this if: first milestone should be AI-native task execution product.

### Option B: Plane + Execution Service

```text
Plane
  -> workspaces/projects/tasks/modern PM UX
  -> execution service plugin/panel/API integration
  -> runs/logs/artifacts/approvals linked to Plane issues
```

Pros:

- Best modern Jira-like user experience candidate.
- Lets us avoid building task/project UI early.
- Execution service remains independent and portable.

Cons:

- Need to verify OSS vs enterprise feature boundaries.
- AI/runner UI must be added.
- Deep UX may require fork, not only API integration.

Use this if: first milestone should feel like Jira/Linear replacement with AI execution.

### Option C: OpenProject + Execution Service

```text
OpenProject
  -> enterprise PM/RBAC/SSO/plugins/API/webhooks
  -> execution service attached to work packages
  -> audit/log/artifact links through plugin or external panel
```

Pros:

- Strongest enterprise self-host posture.
- Mature permissions, LDAP/OIDC/SAML/SCIM path, plugins and API.
- Better procurement story.

Cons:

- Heavier Rails/Angular/plugin development.
- Less AI-native workflow UX.
- More integration work for terminal/session experience.

Use this if: enterprise readiness matters more than AI-native speed.

### Option D: Own Product Layer + Borrow Ideas

```text
Own PM/control plane
  -> use existing plans as foundation
  -> borrow Stoneforge worktree/session UX
  -> borrow SwarmClaw MCP/provider/task queue ideas
  -> borrow OpenASE schema/workflow concepts
```

Pros:

- Maximum control.
- No upstream constraints.
- Exact fit to execution/security model.

Cons:

- Highest delivery cost.
- Rebuilds project/task management.
- Delays user-facing product.

Use this if: existing systems fail spike criteria.

## Recommended Spike Plan

| Spike | Goal | Pass Criteria |
|---|---|---|
| Spike 1: OpenASE fork | Add one custom runner adapter and show run on ticket. | Task starts run, logs stream, status updates, no core rewrite. |
| Spike 2: Plane integration | Attach execution run to Plane issue. | Issue has `Run AI/Command`, run status, logs link, artifact link. |
| Spike 3: OpenProject plugin/integration | Attach execution run to work package. | Work package can start run with RBAC-aware action and show result. |
| Spike 4: Execution service MVP | Standalone runner API with tmux/CLI, secret ref, log redaction. | Works independent of PM layer. |

## Recommended Direction

Start with an independent execution service and run two product-layer spikes in parallel:

1. OpenASE fork for AI-native speed.
2. Plane or OpenProject integration for PM/Jira replacement validation.

Do not fork Stoneforge or SwarmClaw as the main foundation. Use them as reference implementations for specific ideas:

- Stoneforge: git worktrees, PTY session UX, merge steward, agent pools, task handoff.
- SwarmClaw: MCP tool panels, agent runtime settings, quality gates, retry/dead-letter patterns.

## Due Diligence Checklist Before Fork

- Verify license and contributor license constraints.
- Verify which features are OSS vs enterprise/paid editions.
- Run full test/build pipeline locally.
- Review dependency vulnerabilities.
- Review auth and object-level authorization paths.
- Review secret storage, injection and redaction end-to-end.
- Review plugin/extensibility path and API stability.
- Estimate schema migration cost.
- Estimate frontend customization cost.
- Confirm project health: release cadence, maintainer activity, issue response.

## Current Recommendation

| If The Priority Is | Choose |
|---|---|
| AI-native ticket/workflow product fastest | OpenASE fork |
| Modern Jira-like UX fastest | Plane + execution service |
| Enterprise self-host/RBAC/SSO safest | OpenProject + execution service |
| Custom exact architecture | Own PM layer + independent execution service |
