# Execution Control Plane Recovery Plan

Дата: 2026-07-13  
Статус: canonical implementation plan  
Заменяет: ADR 001–005, `plans/001-implementation-plan.md` и `plans/004-*` для всех новых работ

Этот план фиксирует clean break: checkpoint `23c5c66` остаётся архивным черновиком и документирует дивергенцию от целевой архитектуры. Миграция, compatibility layer и перенос данных/контрактов из этого черновика или заменённых ADR/планов не выполняются.

Примечание по трассируемости: ADR 001–005, plan 004 и checkpoint `23c5c66` являются только историческими источниками контекста; единственным нормативным источником для новых требований, реализации и acceptance evidence является этот plan 005.

## 1. Решение И Границы

Цель MVP: self-hosted, single-node execution control plane. Пользователь создаёт задачу, запускает изолированную execution session, видит redacted logs и artifacts, управляет cancel/retry/approval и получает полный durable audit trail.

Продукт не является workflow-canvas, CI/CD replacement, AI chat platform или PM-suite. PM integrations, Docker, Kubernetes, Scion, SSO/RBAC и UI не блокируют standalone execution MVP.

Архитектурные и security-контракты должны быть спроектированы заново. Существующий код может служить только источником идей и тестовых сценариев; он не является обязательным API, model, storage schema или trust boundary. Не добавлять compatibility layer для текущих конфигов, database schema, CLI commands либо package interfaces без доказанного внешнего потребителя.

## 2. Целевой Результат

MVP считается готовым только когда один исполняемый binary поддерживает следующий путь:

1. `agents init` создаёт валидный data directory, database, key material и example config.
2. `agents task create` создаёт durable work item.
3. `agents session start <task_id>` проверяет policy, создаёт immutable execution snapshot, isolated worktree и запускает shell либо tmux runner.
4. Секреты передаются только по scoped reference; known values redact-ятся до persistence и display.
5. Session status, logs, artifacts, approvals и audit переживают restart процесса.
6. `agents session logs`, cancel, retry и approval commands используют те же service APIs, что будущий HTTP transport.
7. Пользователь может ответить: кто запустил что, для какой задачи и проекта, на каком runner, какие policy/approval применились и чем завершилось выполнение.

## 3. Архитектура С Нуля

### 3.1 Process Boundaries

```text
CLI / HTTP API
        |
Application service
        |
Policy decision -> Execution planner -> Session coordinator
        |                    |                 |
        |                    |                 +-> Runner adapter
        |                    +-> Worktree provisioner
        |
Secret resolver -> Per-session redactor -> Log/artifact store
        |
Transactional state store + append-only audit ledger
```

- `domain`: immutable types, state machines and invariants; no filesystem, SQL, HTTP or subprocess calls.
- `application`: commands and use cases. Только этот слой может менять task/session/approval state.
- `ports`: interfaces for state store, audit ledger, runner, secret backend, worktree provisioner, log store and clock/ID generation.
- `adapters`: SQLite, filesystem, shell, tmux, CLI, HTTP. Adapters cannot bypass domain validation.
- `bootstrap`: explicit dependency composition. No package-global state and no implicit `$HOME` paths outside bootstrap configuration.

### 3.2 Source Of Truth

- SQLite is authoritative for structured state, optimistic versions, session attempts, approvals and audit records.
- Filesystem stores only immutable/redacted log chunks, private runtime state and artifacts under configured `data_dir`.
- Every execution has an immutable snapshot: task inputs, workflow/profile version, policy decision, runner request metadata, resource ref and secret identifiers. Plaintext secrets never enter snapshot, database, events or artifacts.
- The selected project resource stores a canonical absolute local path or explicit remote URI. Relative paths are resolved at project registration, never at execution time.

### 3.3 Minimal Domain

- `Project`: namespace and resource/policy owner.
- `Task`: durable user work item.
- `Session`: one execution attempt for a task.
- `Approval`: a binding gate for a task or session.
- `ExecutionSnapshot`: immutable input and policy record for a session.
- `Artifact`: metadata for a bounded, validated file reference.
- `AuditEvent`: immutable security-relevant fact, linked to project, task/session and actor.
- `SecretRef`: reference only; resolved just before runner launch.

Model delta относительно заменённых материалов: удалить `Plan` и `TaskLink`, состояние `backlog` у `Task` и состояние `waiting_for_input` у `Session`; ввести состояния `created` и `waiting_approval` у `Session`. Это новая v1-модель без миграции или compatibility mapping.

Do not implement generic DAG/workflow entities in the first vertical slice. A session profile may have a small ordered lifecycle: provision, launch, collect, complete, cleanup. General workflows are a later extension after this lifecycle is reliable.

### 3.4 State Machines

Task:

```text
triage -> ready -> running -> review -> done
                  |          |
                  v          v
                blocked    canceled
```

Session:

```text
created -> waiting_approval -> queued -> starting -> running -> succeeded | failed | timed_out
                                      |          |          |
                                      +----------+-----------> canceled
```

- A protected session cannot move from `waiting_approval` to `queued` before an authorized approval decision.
- `canceled` — terminal session state; в частности, отмена до запуска выполняет переход `queued -> canceled`.
- A terminal session never mutates task state implicitly except through an explicit application policy, recorded in audit.
- Retry creates a new session attempt referencing its predecessor; no logs, result or audit record are overwritten.

## 4. Security Baseline

### 4.1 Threat Model And Defaults

Before implementation, record trust boundaries and abuse cases for local user, untrusted agent prompt, compromised agent process, malicious artifact, hostile repository content and accidental operator error. Every design change affecting commands, mounts, artifacts, logs, secrets or terminal attach requires a threat-model update.

Default deny rules:

- No inherited host environment except an explicit allowlist.
- No host `$HOME`, credential directory, Docker socket, SSH agent or Git credential helper mount.
- No relative worktree repository path or unrestricted artifact path.
- No plaintext secret in config, command line, process title, event, audit record, result file, log, diagnostic or API response.
- No dynamic plugins, downloaded runners or arbitrary policy code in MVP.
- No agent authority to approve, mark a task done, widen secret scope or choose an unapproved runner.

### 4.2 Secret Protocol

1. Store encrypted secret values through a vault port using authenticated encryption and a versioned key identifier.
2. Resolve a `SecretRef` after policy authorization and immediately before process spawn.
3. Inject only into the child process environment or a `0600` runner-owned temporary file; never into worktree files.
4. Register values and safe encoded variants in a per-session streaming redactor before opening stdout/stderr/PTY collection.
5. Redact live response, durable log, artifact preview, structured result and error message before persistence.
6. Remove temporary material on completion/cancel/failure; zero byte buffers where practical.
7. Append an audit event containing only secret ID, scope, session, runner and decision.

Raw log retention is out of scope for MVP. If added later, it must require explicit operator configuration, distinct encryption/access controls and retention policy.

### 4.3 Audit Integrity

- State mutation and required audit event are one database transaction; failure rolls back both.
- Audit records are insert-only at application and database levels; no public delete/update operation exists.
- Event order uses a monotonic database sequence, not wall-clock ordering.
- A hash chain may detect offline modification but is not a substitute for filesystem/database access control. Document its threat-model limits.
- Startup verifies ledger integrity and refuses new execution on failure unless an explicit, audited recovery operation is invoked.

## 5. Work Breakdown

### Phase 0: Contract Freeze And Repository Cleanup

1. Write ADRs for clean architecture, state model, security threat model, storage/audit integrity and config schema.
2. Закрепить новую v1 config schema как единственный config contract. Генерировать YAML- и JSON-schema validation artifacts из неё; `agents init` генерирует YAML config, а `agents validate` валидирует этот YAML и JSON representation in-process до записи/принятия конфигурации.
3. Define stable CLI contract, включая единственное существительное `approval`: `agents approval list|show|approve|reject|feedback`. Phase 0 OpenAPI — только contract/spec document, производный от application commands; HTTP transport не реализуется до Phase 4.
4. Извлечь из legacy config только тестовые scenarios, затем явно удалить legacy root config implementation в `internal/config/` (исключая новую clean-room `internal/config/v1`) и `internal/config/v2`; новая non-legacy `internal/config/v1` остаётся единственным каноническим v1 config contract, а не compatibility layer. Identify old packages, obsolete docs, schemas and commands и удалить их или пометить historical. Do not run both models in parallel or migrate legacy configs/contracts.
5. Add a CI quality baseline: formatting, vet, unit, integration and race tests with executable temporary directory.

Exit criteria:

- A single canonical plan, pinned v1 schema and CLI vocabulary exist; plural CLI noun `approvals` is absent.
- `init -> validate` succeeds in a fresh isolated HOME.
- Fresh `init` YAML и его JSON representation проходят generated schema validation; legacy root config implementation в `internal/config/` (кроме clean-room canonical `internal/config/v1`) и `internal/config/v2` отсутствуют после извлечения scenarios; `internal/config/v1` остаётся единственным v1 config contract, не compatibility layer.
- No document promises a feature not present in the accepted phase.

### Phase 1: New Core And Durable Store

1. Create new bounded packages for domain, application and ports; do not refactor old internals in place.
2. Define task, session, approval, artifact, snapshot and audit models with explicit validation and version fields.
3. Create a new SQLite schema and migration strategy. For unreleased state, start with a fresh schema rather than transforming incompatible drafts.
4. Implement transactional repositories and state transition services.
5. Add immutable audit ledger with database triggers and transaction tests.
6. Implement project/resource registration with canonicalized resource URIs.

Exit criteria:

- All invalid state transitions are rejected.
- Concurrent transition tests prove no lost update.
- Every successful state transition has a project-scoped audit event.

### Phase 2: Secure Local Execution Vertical Slice

1. Implement shell runner behind the new runner port with argv-only execution, timeout, process-group cancellation and explicit environment allowlist.
2. Implement worktree provisioner from the selected canonical git resource. Validate branch names, base ref, destination containment and cleanup ownership.
3. Implement secret vault/key bootstrap and policy evaluation before runner launch.
4. Implement streaming redacted logs into durable storage; persist stdout/stderr attribution and monotonic offsets.
5. Implement `StartSession`, `CancelSession`, `RetrySession`, `GetSession` and `ReadLogs` application commands.
6. Connect CLI commands exclusively to these use cases.

Exit criteria:

- A shell command executes in its provisioned worktree.
- Cancel stops the whole process group.
- A printed injected test secret is absent from stored and displayed logs.
- Restart reconciliation returns each active session as running, failed or completed with an audit explanation.

### Phase 3: Approval, Artifacts And Tmux

1. Implement authorization-free local approval policy as an explicit single-user actor model; design authorization port now, but defer OIDC/RBAC.
2. Enforce approval gates in `StartSession` and test that protected processes are never spawned before approval.
3. Implement artifact collection: canonical containment, allowlist, size limits, symlink-safe resolution, metadata persistence and redacted preview.
4. Implement tmux runner only after shell lifecycle parity. Persist enough runner metadata for restart reconciliation.
5. Implement terminal attach as a local CLI capability first; HTTP/WebSocket transport follows only after explicit attach authorization exists.

Exit criteria:

- Reject/feedback decisions cannot launch a protected session.
- Artifact traversal and symlink escape tests fail safely.
- Shell and tmux satisfy the same lifecycle/cancel/log/reconcile contract.

### Phase 4: Service Transport And Observability

1. Add `agents serve` as a thin HTTP adapter over application services.
2. Implement health/readiness, task/session/approval/artifact/audit endpoints from OpenAPI.
3. Add SSE redacted log streaming with resume cursor.
4. Add terminal WebSocket only with short-lived, single-use, session-bound attach tokens and an authorization decision port.
5. Add metrics and structured operational logs that exclude prompts, secrets and raw command environment.

Exit criteria:

- CLI and HTTP exercise identical application use cases.
- Service restart does not lose state or permit duplicate execution.
- Live logs and downloads are equivalent redacted views.

### Phase 5: Hardening And Product Extensions

1. Add Docker runner with explicit read-only mounts, non-root default, dropped capabilities, resource limits and network policy.
2. Add workflow/DAG model only when it reuses the completed session lifecycle and its approval/retry/audit semantics.
3. Add project roles/OIDC and object-level authorization before multi-user server deployment.
4. Add PM integration through typed API/webhooks; PM layer receives summaries and references, never secret/runtime internals.
5. Add external secret backends, Kubernetes/Scion runners, schedules, MCP and provider proxy only through capability-reviewed ports.

## 6. Required Test Strategy

### Unit

- Domain transitions, policy decisions, config parsing, path validation, secret metadata validation and audit hashing.
- Runner command construction, cancellation and result interpretation using fake process ports where possible.

### Integration

- Fresh data directory: `init -> validate -> project -> task -> session`.
- Shell execution with stdout, stderr, timeout, cancellation and retry.
- Worktree creation/cleanup against a disposable git repository.
- Secret redaction for chunk boundaries, ANSI output, multiline content, encoded forms and artifact preview.
- Restart reconciliation with active, dead and completed runner processes.
- Audit transaction rollback and integrity verification.

### Security Regression

- Reject full-home, credential, Docker socket and traversal mounts.
- Reject output/artifact/result paths outside owned directories, including symlink escapes.
- Confirm plaintext secrets never appear in database dumps, snapshot JSON, log records, API responses or error strings.
- Fuzz config parsing, path normalization and result/artifact decoding.

### End-To-End Smoke

- One hermetic CI test starts the binary with an isolated `HOME` and `data_dir`, completes the primary flow, restarts it mid-session and verifies logs/audit/artifacts.
- Add the same smoke path to release validation. Do not accept manual-only validation for P0 security claims.

## 7. Documentation Rules

- README contains only working commands verified in CI.
- Getting-started is generated from, or tested against, the same fresh-environment smoke scenario.
- ADR status is explicit: proposed, accepted, superseded or historical.
- Each capability has a requirement ID, implementation owner/package, acceptance test and operational limitation.
- Примечание по трассируемости должно ссылаться на supersession ADR 001–005 и plan 004, а checkpoint `23c5c66` обозначать как archival divergence без migration path.
- Claims such as "isolated", "immutable" and "redacted" must state their boundary and known limitations.

## 8. Explicit Deferrals

- Full workflow DAG editor and scheduler.
- Docker, Kubernetes and Scion runners before shell/tmux vertical slice is complete.
- Browser UI, terminal iframe and PM product selection.
- Multi-user server mode, OIDC/SSO, fine-grained RBAC and remote workers.
- MCP gateway, AI provider proxy, token accounting and untrusted plugins.
- Raw log archival, external secret backends and SIEM export.

## 9. Definition Of Done

The first release candidate is accepted only if all Phase 0-4 exit criteria pass, all P0 requirements have automated evidence, no known plaintext-secret persistence path remains, and the documentation's primary flow is executed in CI against the released binary.
