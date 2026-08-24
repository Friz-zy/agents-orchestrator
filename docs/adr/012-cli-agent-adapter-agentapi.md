# ADR 012: CLI Agent Adapter via External coder/agentapi

Статус: accepted (2026-08-24)
Контекст: plans/006 Фаза 6; ROADMAP «CLI Agent Adapter».
Связанные: ADR-008 (threat model §4.1 update), ADR-011 (modes/profiles).

> **Примечание по трассируемости.** Принят в рамках plans/006. Обновляет
> trust-boundary заметки ADR-008 для внешнего процесса agentapi.

## Decision

1. **External process mode only.** The session argv is composed as
   `agentapi server --port N --type T -- <agent argv>` and executed by the
   existing shell runner (argv-only, environment allowlist, process-group
   cancel). Embedding agentapi as a Go library is rejected until a separate
   capability review of its dependency tree.
2. **Loopback surface.** The port is allocated as a free loopback port by the
   CLI before spawn and passed explicitly via `--port`. agentapi's default
   host allowlist (localhost / 127.0.0.1 / ::1) stays in place; we do not
   widen it. Known ceiling: the small bind-race window after releasing the
   reserved port is accepted for the single-user local model; the port is
   recorded in snapshot tool metadata and printed to the operator.
3. **Redaction unchanged and mandatory.** All agent terminal output flows
   through the per-session streaming redactor before persistence/display;
   secrets injected into the child environment must never appear in stored
   logs — proven per release by the fake-agentapi e2e test.
4. **No privilege escalation.** agentapi receives no approval authority: the
   approval gate still blocks spawn of protected sessions before composition
   reaches any process, and conversation APIs cannot widen secret scope or
   mark tasks done.
5. **Version pinning.** `agentapi_version` is REQUIRED for agent profiles,
   recorded with agent type and port in immutable snapshot tool metadata
   (migration v6) so every execution names the exact tool that ran.
6. **Profile contract (config v1).** `agent_type` selects one of the upstream
   aliases (or explicit `custom`); requires shell runner (agentapi owns its
   PTY), forbids `interactive`, requires non-empty agent argv. The request
   string is appended as the final agent argument — metadata, never a shell
   command line.

## Consequences

- Snapshots gain opaque non-secret `tool_metadata` JSON (bounded keys/values).
- Per-agent prompt conventions are expressed through the profile argv
  template today (e.g. `["aider", "--message"]`); richer typed prompt fields
  are deferred until a second adapter proves the shape.
- Rejected alternative: native PTY supervision inside our runner — duplicates
  agentapi's terminal emulation without its per-agent formatting knowledge.
