# ADR 013: History Bundles And Fast-Run Continuation

Статус: accepted (2026-08-24)
Контекст: plans/006 Фаза 7; ROADMAP Fast Run §Continuation.
Связанные: ADR-008 (redaction), ADR-011 (profiles/modes), ADR-009 (insert-only storage).

> **Примечание по трассируемости.** Принят в рамках plans/006. Не меняет
> trust boundaries; уточняет delivery contract для профилей.

## Research Summary

Delivery options evaluated: (A) final argv element, (B) child stdin via new
runner plumbing, (C) post-launch POST /message for agentapi profiles only,
(D) file handoff inside the worktree. Mainline CLIs (Claude Code `-p`,
Codex CLI exec, Aider `--message`) accept a positional final argument, so
(A) works universally today; (B) requires per-runner stdin semantics with
divergent tmux behavior; (C) fragments the feature across profile kinds;
(D) pollutes the operator tree and still needs a transport channel.

## Decision

1. **Delivery = final argv element (A).** The continuation prompt is
   `<history header>\n<bounded tail>\n<history footer>\n\n<request>` and
   replaces/appends as the LAST composed argument. Delivered bytes are part
   of the immutable execution snapshot — perfect audit fidelity. Exposure in
   process listings is limited to already-redacted content and matches the
   existing request-as-argv exposure on a single-user local host.
2. **DATA-not-CODE contract.** Profiles MUST treat the final argument as
   data. A template like `["/bin/sh", "-c"]` would execute context lines;
   this is the operator's explicit choice, identical in kind to passing any
   request through such a profile. Documented loudly in USER_GUIDE.
3. **Durable record.** `history_bundles` table (migration v7) is insert-only
   at the database level (triggers), links source→target sessions 1:1
   (UNIQUE target), and stores bounded redacted tail plus artifact count.
   Ceiling: the row is written after launch; a crash in between still leaves
   the delivered bytes inside the successor snapshot.
4. **Bounds.** Default tail 16 KiB, config `history_tail_limit` up to hard
   cap 64 KiB; boundary trimming drops a partial leading line, falling back
   to the raw cut when no interior newline exists.
5. **Selection order.** Newest terminal session with readable logs within
   the discovered project; `--global` widens to all projects; otherwise an
   actionable error. `--continue` rejects combination with `--task` and with
   interactive tmux profiles.

## Consequences

- New store read method ListRecentSessions; bundle writes go through Atomic.
- Redaction is inherited by construction: bundles are built exclusively from
  stored (already redacted) log bytes; e2e proves no plaintext secret flows
  into successor logs or snapshots.
