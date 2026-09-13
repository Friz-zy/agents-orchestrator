# ADR 014: Per-Profile Runners And Interactive Default

Статус: accepted (2026-08-24)
Контекст: plans/006 Фаза 8; ROADMAP Fast Run steps 4/7.
Связанные: ADR-011 (profiles/modes), ADR-012 (agentapi shell requirement),
ADR-009 (reconcile/cancel semantics).

> **Примечание по трассируемости.** Принят в рамках plans/006. Заменяет
> неявное ограничение «профиль наследует единственный глобальный раннер».

## Decision

1. **RunnerResolver port.** `ports.RunnerResolver { RunnerFor(t) (Runner,
   error); Default() Runner }` replaces the single-runner constructor argument
   of StartSession, CancelSessionWithRunner and ReconcileSessions. Bootstrap
   constructs BOTH local runners (shell, tmux — construction is side-effect-
   free) and wires a StaticRunnerResolver whose default comes from
   `runner.type`. Unknown types fail closed everywhere.
2. **Launch-time selection.** `StartSessionInput.RunnerType` (empty = node
   default) names the requested runner; the resolved instance executes, and
   its type lands in session + immutable snapshot. Retry (`StartExisting`)
   resolves by the SNAPSHOT's persisted type: a node that no longer provides
   that runner refuses the retry instead of silently substituting another.
   Reconcile resolves per active session; a missing runner fails the session
   with an auditable reason rather than misclassifying liveness.
3. **Profile contract.** `profiles[].runner` becomes optional: empty inherits
   the node default at composition time. Explicit values are validated at
    config load (shell|tmux|container); inherited combinations (e.g. interactive over an
   inherited tmux default) are checked where the default is known — in the CLI.
   Agent profiles still require the resolved runner to be shell.
 4. **Interactive default (ROADMAP step 7).** With no `--profile` and no
    `run.default_profile`, exactly one interactive-capable profile (resolved
    tmux + interactive) is auto-selected; zero or several candidates fail with
    the candidate list instead of guessing.
 5. **Container profile identity.** A container run profile may select a named
    image from `runner.container.profiles` (or a validated direct override).
    Bootstrap materializes that runner before launch, and the profile identity
    is retained in the immutable snapshot so retries and reconciliation cannot
    silently fall back to another image.

## Consequences

- Cancellation resolves the process-group owner from the session's recorded
  runner type; mixed-type active sessions reconcile correctly after restart.
- The tmux adapter is constructed even when unused; spawning remains lazy.
- Rejected alternative: one StartSession instance per runner — duplicates
  policy/snapshot wiring and leaves retry/reconcile ambiguous.
