# Safety & Security

## Safe to Commit to Git

| Path | Safe? | Notes |
|------|-------|-------|
| `.agents/project-id` | ✅ | Single-line text file with project slug |
| `examples/` | ✅ | Reference config examples (no secrets) |
| `docs/` | ✅ | Documentation only |
| `*.go`, `go.mod`, `go.sum` | ✅ | Source code |

## Safe to Backup

| Path | Safe? | Notes |
|------|-------|-------|
| `~/.agents/agents.db` | ✅ | Core state — backup regularly |
| `~/.agents/keyfile` | ⚠️ | AES-256 master key — backup SECURELY, never commit |
| `~/.agents/projects/<slug>/config.yaml` | ✅ | User-authored config (no secrets inline) |
| `~/.agents/projects/<slug>/logs/` | ⚠️ | May contain redacted logs — backup only if needed |
| `~/.agents/projects/<slug>/worktrees/` | ❌ | Ephemeral git worktrees — do not backup |
| `~/.agents/projects/<slug>/tmp/` | ❌ | Temporary files |

## Never Commit

| Path | Reason |
|------|--------|
| `~/.agents/agents.db` | Binary database |
| `~/.agents/keyfile` | Encryption key |
| `~/.agents/projects/*/secrets/` | Encrypted secrets |
| `.env` | Environment secrets |
| `.ssh/`, `.aws/`, `.gcloud/`, `.docker/` | Credential directories |
| `secrets/` (repo-level) | Plaintext secrets |
| `~/.config/kilo/` | Kilo global config (contains auth) |
| `~/.config/opencode/` | OpenCode global config (contains auth) |

## Default Deny Paths (Worktree)

The orchestrator denies copying/symlinking these paths into worktrees by default:

- `.env`
- `.ssh/`
- `.aws/`
- `.gcloud/`
- `.azure/`
- `.docker/`
- `.gnupg/`
- `.gitconfig`
- `.git-credentials`
- `secrets/`
- `.config/gh/`

## Config Security

- Generated Kilo/OpenCode configs are isolated per session under `~/.agents/projects/<slug>/<cli>-configs/<session-id>/`
- User global config is never mutated
- Repo `.kilo/` or `.opencode/` config is not trusted unless explicitly imported
- Effective config snapshots in SQLite contain no plaintext secrets
- Session logs are redacted before persistence (API keys, Bearer tokens, JWTs, private keys)

## Agent API Security

- Per-session tokens with HMAC-SHA256 signing
- Short-lived tokens with expiry
- Agents cannot self-approve task completion
- Result files are HMAC-signed to prevent tampering
- Artifact paths are validated against path traversal attacks
