# ADR-009: Storage And Audit Integrity

Дата: 2026-07-13
Статус: **Accepted**
Связанные документы: `plans/005-execution-control-plane-recovery.md` (нормативный источник, §3.2, §4.3), `docs/adr/006-clean-architecture-boundaries.md`, `docs/adr/007-domain-and-state-model.md`, `docs/adr/008-security-threat-model.md`

> **Примечание по трассируемости.** Принят в рамках canonical plan 005 и заменяет storage/audit-контракты ADR-001–005 (включая ADR-003 SQLite-схему) для всех новых работ. ADR-001–005 и `plans/004-*` — только исторический контекст. Checkpoint `23c5c66` — archival divergence без migration path: миграция данных/схемы из черновика не выполняется.

---

## Context

Plan 005 §3.2 задаёт source of truth, а §4.3 — целостность audit. Это новый контракт с нуля: прежняя SQLite-схема из ADR-003 (Run/Step/Session/Workflow и её последующие варианты) — только исторический источник идей, не совместимая схема. Для unreleased state plan 005 явно требует начать с fresh schema, а не преобразовывать несовместимые drafts.

---

## Decision

### Source Of Truth

- **SQLite authoritative** для structured state, optimistic versions, session attempts, approvals и audit records.
- **Filesystem** хранит только immutable/redacted log chunks, private runtime state и artifacts под настроенным `data_dir`.
- Каждый execution имеет immutable snapshot: task inputs, workflow/profile version, policy decision, runner request metadata, resource ref и secret identifiers. Plaintext secrets никогда не попадают в snapshot, database, events или artifacts.
- Выбранный project resource хранит canonical absolute local path или явный remote URI. Relative paths разрешаются при project registration, никогда во время execution.

### Audit Integrity

- Мутация состояния и требуемый audit event — одна database transaction; сбой откатывает оба.
- Audit records insert-only на application и database уровнях; публичной операции delete/update не существует.
- Порядок событий использует monotonic database sequence, а не wall-clock ordering.
- Startup проверяет целостность ledger и отказывается запускать новый execution при сбое, пока не вызвана явная audited recovery operation.

### Hash Chain — Назначение И Границы

Hash chain может обнаружить офлайн-модификацию, но **не заменяет** filesystem/database access control.

- Назначение: детекция целостности последовательности audit records (offline tamper detection).
- Граница: hash chain не защищает от атакующего, имеющего доступ на запись к БД/файлам; он только фиксирует факт модификации цепочки при последующей проверке.
- Граница: это single-node embedded SQLite; распределённый/реплицированный audit trail не входит в MVP.

---

## Boundaries And Limitations

- **«Immutable» snapshot.** Snapshot неизменяем как запись в БД в рамках session. Граница — содержимое поля записи; она не гарантирует неизменности исходных файлов ресурса в worktree после старта session.
- **Insert-only audit.** Гарантия insert-only обеспечивается на двух уровнях: application (нет публичного API delete/update) и database (триггеры/ограничения). Гарантия не распространяется на прямое административное вмешательство в файл БД в обход приложения.
- **Transaction atomicity.** «Сбой откатывает оба» — гарантия уровня database transaction для state mutation + audit event. Это не гарантирует атомарности между БД и side-effect файлами runner (логи/artifacts) — те записываются через log/artifact store с собственной redaction-guarantee.
- **Clean break / no migration.** Контракт не описывает перенос данных из прежней схемы ADR-003 или checkpoint `23c5c66`. Для unreleased state начинается fresh schema.
- **Single-node.** Восстановление при старте и integrity verification — локальные операции одного процесса. Multi-instance coordination и remote audit replication — deferral.

---

## Consequences

### Positive

- State mutation и audit атомарны в одной транзакции — нельзя получить изменение состояния без audit-следа.
- Insert-only + monotonic sequence дают достоверный порядок событий внутри одного узла.
- Startup integrity check блокирует выполнение при повреждённом ledger.

### Negative

- Fresh schema означает, что любые прежние данные/тесты из drafts не переносятся автоматически.
- Hash chain имеет явное ограничение threat model и не должен подаваться как криптографическая гарантия целостности против привилегированного атакующего.

### Mitigations

- Phase 1 exit criteria (plan 005 §5 Phase 1): все невалидные переходы отклоняются; concurrent transition tests доказывают отсутствие lost update; каждый успешный переход имеет project-scoped audit event.
- Phase 1: immutable audit ledger с database triggers и transaction tests.
- Интеграционные тесты (plan 005 §6): audit transaction rollback и integrity verification; restart reconciliation с active, dead и completed runner processes.

---

## Follow-Up

1. Phase 1: новая SQLite schema и migration strategy; для unreleased state начать с fresh schema, не трансформируя несовместимые drafts.
2. Phase 1: transactional repositories и state transition services с optimistic version fields.
3. Phase 1: immutable audit ledger с database triggers; тест, что rollback отменяет и state, и audit event совместно.
4. Документировать, что hash chain — дополнение к, а не замена access control; обновлять при любых изменениях storage/audit.
