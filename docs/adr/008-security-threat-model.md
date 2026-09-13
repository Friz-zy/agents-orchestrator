# ADR-008: Security Threat Model

Дата: 2026-07-13
Статус: **Accepted**
Связанные документы: `plans/005-execution-control-plane-recovery.md` (нормативный источник, §4.1–4.2, §6), `docs/adr/006-clean-architecture-boundaries.md`, `docs/adr/009-storage-and-audit-integrity.md`

> **Примечание по трассируемости.** Принят в рамках canonical plan 005 и заменяет security-контракты ADR-001–005 для всех новых работ. ADR-001–005 и `plans/004-*` — только исторический контекст. Checkpoint `23c5c66` — archival divergence без migration path.

---

## Context

Plan 005 §4.1 требует: до реализации зафиксировать trust boundaries и abuse cases и обновлять threat model при каждом изменении, затрагивающем commands, mounts, artifacts, logs, secrets или terminal attach. Этот ADR фиксирует baseline threat model, default-deny правила и secret protocol для MVP (single-node, clean break).

---

## Decision

### Trust Boundaries And Abuse Cases

| Актёр / вектор | Граница доверия | Рассматриваемый abuse case |
|---|---|---|
| Local user | Доверенный инициатор команд на единственной машине | Accidental operator error: неверный mount, путь, секрет; случайное расширение scope |
| Untrusted agent prompt | Текст задачи/промпта — не доверенный ввод | Prompt injection: попытка заставить orchestrator применить опасную конфигурацию или widen secret scope |
| Compromised agent process | Дочерний процесс агента — недоверенный до обратного | Попытка читать plaintext secret, писать в worktree/артефакт за пределами allowlist, менять task state без policy |
| Malicious artifact | Файл-артефакт — потенциально враждебный | Traversal/symlink escape; oversized или специально сформированный результат/превью |
| Hostile repository content | Содержимое выбранного git-ресурса — недоверенное | Враждебные файлы, скрытые пути, попытка влияния на runner через repo-local конфиг |
| Accidental operator error | Оператор может ошибочно задать опасный путь/mount | Относительный repo path, unrestricted artifact path, mount полного `$HOME` |

Каждое изменение дизайна, затрагивающее commands, mounts, artifacts, logs, secrets или terminal attach, требует обновления этого threat model.

### Default Deny Rules

- Нет унаследованного host environment, кроме явного allowlist.
- Нет host `$HOME`, credential directory, Docker socket, SSH agent или Git credential helper mount.
- Нет относительного worktree repository path или unrestricted artifact path.
- Нет plaintext secret в config, command line, process title, event, audit record, result file, log, diagnostic или API response.
- Нет dynamic plugins, downloaded runners или arbitrary policy code в MVP.
- Нет agent authority одобрять approval, отмечать task done, расширять secret scope или выбирать unapproved runner.

### Secret Protocol

1. Зашифрованные secret values хранятся через vault port с использованием authenticated encryption и versioned key identifier.
2. `SecretRef` разрешается после policy authorization и непосредственно перед spawn процесса.
3. Значение инжектируется только в окружение дочернего процесса или `0600` runner-owned временный файл; никогда в файлы worktree.
4. Значения и безопасные encoded-варианты регистрируются в per-session streaming redactor до открытия сбора stdout/stderr/PTY.
5. Redact применяется к live response, durable log, artifact preview, structured result и error message до persistence.
6. Временный материал удаляется на completion/cancel/failure; byte buffers зануляются там, где это практически выполнимо.
7. В audit фиксируется событие, содержащее только secret ID, scope, session, runner и decision — без значения.

---

## Boundaries And Limitations

- **«Redacted» — граница.** Redaction покрывает известные значения и их безопасные encoded-варианты, зарегистрированные в per-session redactor. Это не доказывает отсутствие всех возможных производных значений; безопасность redaction подтверждается security-regression тестами на chunk boundaries, ANSI, multiline и encoded forms (plan 005 §6).
- **Raw log retention — out of scope.** MVP не хранит raw (не-redacted) логи. Если raw retention добавляется позже, это требует явной operator-конфигурации, отдельных encryption/access controls и retention policy.
- **Container helper runtime.** The Docker/Podman runner is now available as an
  auxiliary single-node runtime. It applies the reviewed helper flags and
  delegates deeper preflight to the selected sandbox image; it is not a
  VM-grade jail or a multi-tenant boundary. Scion/Kubernetes remain deferred
  and require separate threat-model review.
- **Terminal attach.** Local CLI terminal attach относится к Phase 3. HTTP/WebSocket transport для terminal — только после существования explicit attach authorization; в Phase 0 не реализуется.
- **No dynamic policy code.** Запрет «no dynamic plugins / arbitrary policy code» означает, что вся policy evaluation выполняется скомпилированным кодом внутри `application`; загружаемые во время выполнения правила/скрипты исключены в MVP.

---

## Consequences

### Positive

- Default-deny уменьшает поверхность атаки от compromised agent и hostile repo content.
- Secret protocol изолирует plaintext значение от persistence и display на всех путях.
- Threat model обновляем явно, что соответствует требованию plan 005 «каждое изменение требует обновления».

### Negative

- Жёсткие deny-правила требуют явного allowlist; пользователь не может полагаться на унаследованное окружение.
- Per-session redactor и vault port увеличивают сложность Phase 2.

### Mitigations

- Security-regression тесты (plan 005 §6): reject full-home/credential/Docker-socket/traversal mounts; reject output/artifact/result пути вне owned directories, включая symlink escapes; подтверждение отсутствия plaintext secret в database dumps, snapshot JSON, log records, API responses и error strings; fuzz config parsing, path normalization, result/artifact decoding.
- End-to-end smoke в CI: secret печатается внутри session, затем проверяется отсутствие в stored и displayed логах.

---

## Follow-Up

1. Phase 2: реализовать shell runner за runner port с argv-only execution, timeout, process-group cancellation и explicit environment allowlist.
2. Phase 2: streaming redacted logs в durable storage; persist stdout/stderr attribution и monotonic offsets.
3. Фаза для threat-model update: любое изменение, затрагивающее commands/mounts/artifacts/logs/secrets/terminal attach, обновляет таблицу abuse cases этого ADR.

## Phase 2 Implementation Update

- Local shell launch accepts an argv vector only, creates a separate process
  group, applies a timeout, and exposes cancellation only through that group.
- The runner and local Git provisioner start with a fixed environment; no host
  environment, home, credential helper, SSH agent, Docker socket, or mount
  input is accepted. Caller-supplied environment values are rejected because a
  CLI value could be plaintext secret material.
- Worktrees are detached local Git worktrees below the owned data directory.
  Canonical absolute repositories, refs, branch names, containment, and an
  ownership marker are required before cleanup.
- Vault values are AES-GCM encrypted at rest using the local 0600 bootstrap
  key. Only project-scoped references enter snapshots/audit records. Values are
  resolved after policy and before spawn, then registered with the streaming
  redactor.
- Durable logs contain only redacted entries with stream attribution and
  monotonic offsets. Redaction covers known raw, base64, URL-base64, hex, ANSI,
  and chunk-boundary forms; it remains bounded to those known forms.

## Phase 3 Fingerprint Validation Update

Pre-persistence validation of known-secret material uses keyed HMAC
fingerprints computed at `Put` time. This removes the pre-spawn plaintext
decryption that an earlier validator performed via `Resolve`.

### Fingerprint Trust Boundary

- `K_fingerprint` and `K_manifest` are derived from the vault root key via
  HKDF-SHA-256 with distinct versioned info strings. They are never persisted
  or returned through any port.
- During `Put` or rotation, every deduplicated variant (raw, standard/raw
  Base64, URL-safe Base64, lower/upper hex) receives an HMAC-SHA-256
  fingerprint over a length-prefixed encoding of (version, scope, secretID,
  variant bytes). Fingerprints are scoped per `SecretRef` so identical values
  under different references are not correlatable.
- A manifest MAC covers (fingerprint version, SecretRef, keyID, nonce,
  ciphertext, sorted fingerprint records). It is verified without decryption.
- `ValidateNoSecretMaterial` NEVER calls `Resolve`, AEAD Open, or any function
  that creates plaintext secret bytes. It loads ciphertext and fingerprint
  metadata, verifies the manifest MAC, then scans candidate-field byte windows
  against scoped keyed fingerprints using constant-time comparison.

### Membership-Oracle Risk

Validation is a secret-membership oracle for authorized callers: a correct
guess of a known secret value is rejected. Mitigations: generic error messages,
scope and object authorization before lookup, and bounded work budgets. In a
future multi-user deployment, rate limiting and object-level authorization are
required.

### Work Budgets

Pre-persistence validation enforces deterministic fail-closed limits: at most
32 SecretRefs, 64 KiB aggregate candidate-field bytes, 262 144 candidate
windows, and 64 MiB aggregate bytes submitted to HMAC operations. Checked
arithmetic is mandatory; exceeding any limit fails closed without persistence,
approval, provisioning, resolution, or spawn.

### Clean-Break Behavior

Existing vault records lacking valid fingerprint metadata fail closed with a
generic validation-unavailable error. Recovery is explicit re-entry or rotation
through `Put`, not validation-time decryption or automatic migration.

### Bounded Approved-Launch Plaintext Window

Secret plaintext exists transiently only inside the approved-launch window:
after policy checks, snapshot validation, and successful worktree provisioning,
`Resolve` acquires values, the child environment is constructed, redactors are
initialized, and `Runner.Run` is called immediately. All owned plaintext
buffers are zeroed on spawn failure, cancellation, completion, and asynchronous
runner termination where practical. The unavoidable plaintext window is bounded
to this authorized launch adjacency.
