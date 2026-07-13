# ADR-005: Project Namespace Architecture

Date: 2026-06-15
Status: accepted
Supersedes: implicit file-system-only project model in ADR-001

## Context

Current architecture uses `repo/.agents/` for per-repository file artifacts (tasks, locks, logs, state, tmp) and `~/.agents/agents.db` for structured data. This model:

- Cannot represent projects without git repositories
- Cannot group multiple git repositories under one project
- Cannot attach non-git resources (MCP servers, data sources, file sets) to a project
- Has no workspace/project hierarchy for team organization
- Puts runtime artifacts (logs, worktrees, tmp) inside the git repository

## Decision

Introduce a `project` namespace as the organizing entity with the following properties:

### 1. One Entity: `projects` table with `parent_id`

No separate `workspaces` table. Hierarchy is modeled via `parent_id`:

```sql
CREATE TABLE projects (
    id          TEXT PRIMARY KEY,              -- unique slug: "my-saas--backend"
    name        TEXT NOT NULL,                 -- display name: "Backend"
    parent_id   TEXT REFERENCES projects(id),  -- tree root if NULL
    description TEXT,
    created_by  TEXT NOT NULL,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);
```

### 2. Resources attached to projects

```sql
CREATE TABLE project_resources (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id),
    type        TEXT NOT NULL,    -- git_repo | mcp_server | local_dir | data_source
    name        TEXT NOT NULL,
    uri         TEXT NOT NULL,    -- path/URL/connection string
    config      TEXT,             -- JSON: type-specific settings
    created_at  TEXT NOT NULL
);
```

### 3. Existing tables gain project_id FK

```sql
ALTER TABLE tasks ADD COLUMN project_id TEXT REFERENCES projects(id);
ALTER TABLE agent_sessions ADD COLUMN project_id TEXT REFERENCES projects(id);
ALTER TABLE artifacts ADD COLUMN project_id TEXT REFERENCES projects(id);
ALTER TABLE approvals ADD COLUMN project_id TEXT REFERENCES projects(id);
ALTER TABLE plans ADD COLUMN project_id TEXT REFERENCES projects(id);
ALTER TABLE events ADD COLUMN project_id TEXT;
ALTER TABLE audit_records ADD COLUMN project_id TEXT;
```

### 4. Flat filesystem by slug

All project file artifacts live under `~/.agents/projects/<slug>/`, regardless of parent tree depth:

```
~/.agents/projects/
├── my-saas/                    # slug = "my-saas"
│   ├── project.yaml            # metadata: id, name, parent_id, description
│   ├── config.yaml             # agents.yaml for this project
│   ├── secrets/                # per-project encrypted secrets
│   ├── logs/<task-id>/
│   ├── artifacts/<artifact-id>/
│   ├── worktrees/<task-id>/    # git worktrees (NOT in the repo)
│   ├── state/                  # runtime state
│   └── tmp/
├── my-saas--backend/           # slug = "my-saas--backend", parent_id = "my-saas"
│   ├── project.yaml
│   ├── config.yaml             # inherits from parent, overrides specific keys
│   └── worktrees/<task-id>/
├── my-saas--frontend/
│   └── ...
└── my-saas--gitops--envs--dev/
    └── ...
```

Flat directories. Tree relationship is only in SQLite via `parent_id`.

### 5. Config inheritance

`config.yaml` values are resolved bottom-up:
1. Load project's own `config.yaml`
2. Walk `parent_id` chain to root
3. Deep-merge: child values override parent values
4. Missing keys inherit from nearest ancestor that defines them

```go
func ResolveConfig(store Store, projectID string) (*Config, error) {
    cfg := &Config{}
    chain, err := store.GetProjectChain(projectID) // root to leaf
    for _, p := range chain {
        projectCfg, _ := loadConfigYAML(p.ID)
        deepMerge(cfg, projectCfg)
    }
    return cfg, nil
}
```

### 6. Discovery: git repo → project

```
1. Read .agents/project-id → slug → DB lookup
2. git config agents.projectId → slug → DB lookup
3. DB search: project_resources WHERE type='git_repo' AND uri=<cwd>
4. Auto-create: new project with slug derived from directory basename
```

Git repo stores only `.agents/project-id` (one-line text file with slug). No runtime artifacts in the repo.

### 7. Single-user = Multi-user

Same schema, same filesystem layout. Difference:
- Single-user: one implicit admin user, no auth layer, `workspace_id` defaults to `"default"`
- Multi-user: OIDC/SSO auth, multiple workspaces, RBAC per project

## Consequences

### Positive

- Projects unify git repos, MCP servers, local dirs, and data sources under one namespace
- Multiple git repos can belong to one project
- Non-git projects (runbooks, scripts) are first-class
- Git repos stay clean of runtime artifacts
- Flat filesystem simplifies backups, migrations, and renaming
- Single schema supports local dev and server mode without branching

### Negative

- Additional migration complexity (adding project_id to existing tables)
- Discovery requires either marker file, git config, or DB scan
- Config inheritance adds resolution overhead (cached after first load)

### Mitigations

- Migration adds `project_id` with default value `"default"` for existing rows
- Discovery caches project-slug mapping after first resolution
- Config inheritance result cached per session
- `MaxParentDepth = 10` prevents accidental infinite loops
