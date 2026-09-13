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
   which is charset-validated and required to be digest-pinned at config load
   for reproducibility.
2. **Single bind mount.** Exactly one host directory is mounted read-write:
   the provisioned worktree in isolated mode or the resource directory in
   current mode, at the fixed allowlisted `/workspace` target. The whole
   filesystem is not exposed.
3. **Explicit Git setup.** Isolated sessions use a standalone clone setup
   (`--no-local --no-hardlinks`) and materialize linked-worktree-style common
   metadata inside the mounted directory. The `.git` file uses a relative path
   to the local `.git-common/worktrees/<session>` admin directory, so it never
   depends on a host path from the source checkout. A physical canonical path
   is returned only after setup and is the path passed to the engine.
4. **Typed sandbox mounts.** The adapter composes only three mount classes:
   the generated workspace bind at `/workspace` (read-write), an operator or
   bootstrap-owned config bind at `/sandbox/config` (read-only), and the fixed
   named `podman-storage` volume at
   `/home/podman/.local/share/containers`. No caller-supplied mount or raw
   engine argument is accepted.
5. **Network and user namespaces.** Bridge networking is the default and the
   effective mode is recorded in snapshot metadata. Host networking is a
   separately validated fallback (`allow_host_network: true`) and publishes no
   port. Docker defaults to explicit `userns=host` with the fixed non-root
   `1000:1000` container user; Podman defaults to `userns=keep-id`. The selected
   user namespace mode is also recorded and checked on retry.
6. **AgentAPI publication.** The helper follows the Compose contract: bridge
   mode publishes loopback-only `127.0.0.1:host_port:container_port`, while
   host fallback uses the container port directly. The `coder-agentapi`
   protocol and `--` separator remain owned by the helper entrypoint.
7. **Secret transport.** Vault-resolved bindings and allowlisted environment
   names reach the container via a 0600 temporary `--env-file`; values never
   enter argv, logs or the snapshot. The file lives only until the engine
   client has started the container and is removed unconditionally.
8. **Lifecycle.** The attached client runs in its own process group;
   cancellation issues `stop --time 10 <name>` and reconciliation probes
   `inspect -f {{.State.Running}}` — both keyed on the container name stored
   in the runtime's opaque `RunnerSession` handle (no schema migration). An
   orchestrator crash mid-run therefore reconciles the surviving container
   correctly even though our client process died with it.
9. **Policy.** `container` joins shell/tmux in the approved runner set; agent
   profiles still require the shell runner (agentapi owns its PTY);
   interactive profiles remain tmux-only.

10. **Helper image profiles.** The node config may declare named min/max helper
   images and a run profile selects one without changing the persisted runner
   type. The selected profile is recorded as non-secret snapshot metadata;
   OpenCode `free` is metadata for credentialless catalog selection, not a
   stored provider credential.

## Consequences

- Environments whose sandbox forbids container creation (nested CI) skip the
  lifecycle tests via an explicit create-probe instead of failing them; the
  composition/validation suite always runs.
- Rejected alternative: docker SDK for Go — a very large dependency tree for
  functionality the CLI already exposes, contradicting the minimal-deps
  principle that shaped ADR-012.
- The helper runtime applies bounded resources (read-only root, dropped
  capabilities, no-new-privileges, PID/memory/CPU/tmpfs limits, and bounded
  nested storage). It is an auxiliary helper runtime, not a VM-grade jail or a
  multi-tenant boundary; the outer engine, kernel, cgroups, and network remain
  in the trust boundary.
