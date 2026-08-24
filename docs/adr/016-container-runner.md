# ADR 016: Container Runner Via External Engine CLI

Статус: accepted (2026-08-24)
Контекст: ROADMAP P1-5 «Docker runner»; plans/006 Фаза 11.
Связанные: ADR-006 (ports), ADR-014 (RunnerResolver), ADR-012 (external
process pattern).

> **Примечание по трассируемости.** Принят в рамках plans/006. Расширяет
> список локальных раннеров; не меняет trust boundaries за пределами
> описанного bind-mount.

## Decision

1. **Zero SDK dependency.** The runner drives `docker` / `podman` through
   their CLIs as external processes — the established integration pattern of
   this codebase (tmux, git, agentapi). No container Go SDK is added, so the
   supply-chain review surface reduces to: engine CLI supplied by the
   operator (both engines are validated names), and the image reference,
   which is charset-validated at config load and SHOULD be digest-pinned by
   the operator for reproducibility.
2. **Single bind mount.** Exactly one host directory is mounted read-write:
   the provisioned worktree in isolated mode or the resource directory in
   current mode, at a configurable in-container target (default /workspace).
   The whole filesystem is not exposed.
3. **Secret transport.** Vault-resolved bindings and allowlisted environment
   names reach the container via a 0600 temporary `--env-file`; values never
   enter argv, logs or the snapshot. The file lives only until the engine
   client has started the container and is removed unconditionally.
4. **Lifecycle.** The attached client runs in its own process group;
   cancellation issues `stop --time 10 <name>` and reconciliation probes
   `inspect -f {{.State.Running}}` — both keyed on the container name stored
   in the runtime's opaque `RunnerSession` handle (no schema migration). An
   orchestrator crash mid-run therefore reconciles the surviving container
   correctly even though our client process died with it.
5. **Policy.** `container` joins shell/tmux in the approved runner set; agent
   profiles still require the shell runner (agentapi owns its PTY);
   interactive profiles remain tmux-only.

## Consequences

- Environments whose sandbox forbids container creation (nested CI) skip the
  lifecycle tests via an explicit create-probe instead of failing them; the
  composition/validation suite always runs.
- Rejected alternative: docker SDK for Go — a very large dependency tree for
  functionality the CLI already exposes, contradicting the minimal-deps
  principle that shaped ADR-012.
- Future work (non-blocking): `--read-only` rootfs profile flag, non-root
  `--user` default evaluation, per-profile images.
