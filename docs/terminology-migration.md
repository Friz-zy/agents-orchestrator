# Terminology Migration

This table maps legacy terms from earlier versions of the configuration model to their current equivalents. Deprecated keys are rejected by the config validator (see `policy.config.reject_deprecated_keys`).

| Legacy Term | Current Term | Notes |
|---|---|---|
| `tasks_branch` | *removed* | Task state lives in SQLite only. Git branches are source-code resources managed by worktree policy, not task state. |
| `pipeline` | `workflow` | Configuration noun is `workflows` in project config. Template paths go under `workflows.paths`. |
| `watchdog` | reconciler / session liveness supervisor | Process liveness and stale-session cleanup is handled by the reconciler, not a user-facing configuration concept. |
| `workspace` | project | Internal grouping is `Project`. The term `workspace` may appear in external PM/IAM contexts but is not an internal domain concept. |
| `run` | AgentSession | `run` is a CLI shortcut verb only (`agents session start`). The domain entity is `AgentSession` (an execution attempt of a `Task`). |
| `workspace_id` | `project_id` | Database columns and API fields use `project_id`. Some deprecated `workspace_id` columns are retained as internal compatibility fields in SQLite but are not exposed in APIs or config. |

## Config Validation

The config resolver rejects these deprecated keys by default:

```yaml
policy:
  config:
    reject_deprecated_keys: [tasks_branch, pipeline, watchdog]
```

Any config file containing these keys will fail validation with an error message referencing this migration table.