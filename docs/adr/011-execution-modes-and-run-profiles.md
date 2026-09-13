# ADR 011: Execution Modes And Run Profiles Foundation

Статус: accepted (2026-08-23)
Контекст: plans/006-project-completion-plan.md Фаза 4; ROADMAP Fast Run CLI.
Связанные: ADR-007 (state model), ADR-008 (threat model), plan 005 §3.4/§4.1.

> **Примечание по трассируемости.** Принят в рамках canonical plan 005 и
> плана завершения plans/006. Расширяет доменную модель ADR-007 без изменения
> state machines; обновляет trust-boundary заметки ADR-008 для
> current_worktree режима.

## Decision

1. **ExecutionMode** — обязательное поле execution snapshot:
   - `isolated_worktree` (default; legacy rows without value): provisioned,
     owned git worktree below `data_dir/state/worktrees`; cleanup on
     completion/cancel; existing semantics unchanged.
   - `current_worktree`: the canonical project resource directory itself.
     Opt-in per launch (`session start --mode current`, CLI aliases
     `isolated`/`current`). No provisioning; no cleanup ever touches the
     operator's tree.
2. **Validation boundary.** Current mode validates the resource directory via
   a symlink-safe `O_NOFOLLOW` component walk
   (`WorktreeProvisioner.ValidateDir`) and fails closed before spawn on
   missing/non-directory/swapped paths. The directory must be canonical and
   absolute. Data-dir containment does NOT apply — executing inside the
   operator's tree is the feature's explicit purpose.
3. **Policy unchanged.** Both modes keep: one canonical local git_repo
   resource, argv-only commands, fixed environment allowlist plus
   vault-resolved bindings, approval gates, redaction, artifact allowlist
   resolved against the effective worktree root, CAS transitions and audit
   coupling.
4. **Threat-model delta (ADR-008 addendum).** In current mode the child
   process can modify operator files by design; the operator explicitly chose
   this per launch, the audit records the mode, and no secret material is
   written to the tree (secrets remain env-injected only). Artifact collection
   still resolves against the same root with O_NOFOLLOW containment.
5. **Run profiles (config v1, additive)** are named profiles with runner type,
   argv template, interactive capability, container image/profile selection,
   provider/model metadata and execution mode. They are resolved
   deterministically and validated strictly before secret resolution.

6. **Projectless/worktree-first resolution.** `agents run` defaults Git-backed
    launches to `isolated_worktree` and records the approved `worktree-first`
    setup contract. A projectless non-Git cwd is registered as `local_dir` only
    after the caller or selected profile explicitly chooses
    `current_worktree`; an omitted mode and an explicit `--isolated` are both
    rejected rather than treating the directory as a Git repository. The
    physical cwd is canonicalized independently of `PWD`.

## Consequences

- Snapshot schema gains `execution_mode` (migration v5, default isolated).
- `agents run` (Phase 5 of plans/006) builds on these semantics; its default
  profile may select current mode only through explicit configuration, never
  implicitly.
- Rejected alternative: implementing current-mode by pointing the worktree
  provisioner at the resource dir — that would conflate provisioning/cleanup
  ownership with validation-only semantics.
