# ADR-006: Clean Architecture Boundaries

Дата: 2026-07-13
Статус: **Accepted**
Связанные документы: `plans/005-execution-control-plane-recovery.md` (нормативный источник, §3.1), `docs/adr/007-domain-and-state-model.md`, `docs/adr/008-security-threat-model.md`, `docs/adr/009-storage-and-audit-integrity.md`, `docs/adr/010-configuration-and-data-directory-v1.md`

> **Примечание по трассируемости.** Этот ADR принят в рамках canonical plan 005 и заменяет архитектурные части ADR-001–005 для всех новых работ. ADR-001–005 и `plans/004-*` являются только историческими источниками контекста. Checkpoint `23c5c66` — archival divergence без migration path: миграция, compatibility layer и перенос данных/контрактов из черновика не выполняются.

---

## Context

Plan 005 фиксирует clean break: существующий код является только источником идей и тестовых сценариев, а не обязательным API, моделью, storage schema или trust boundary. Architecture и security-контракты проектируются заново. Не добавляется compatibility layer для текущих конфигов, database schema, CLI commands или package interfaces без доказанного внешнего потребителя.

Цель MVP: self-hosted, single-node execution control plane. Продукт не является workflow-canvas, CI/CD replacement, AI chat platform или PM-suite.

---

## Decision

Слои и направление зависимостей (зависимости направлены внутрь, к `domain`):

```text
CLI / HTTP API
        |
application service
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

### Слои

- **`domain`**: immutable типы, state machines и инварианты. Никаких обращений к filesystem, SQL, HTTP или subprocess. Чистая логика переходов и валидации.
- **`application`**: команды и use cases. Только этот слой может менять task/session/approval state — через доменные переходы, а не в обход их.
- **`ports`**: интерфейсы для state store, audit ledger, runner, secret backend, worktree provisioner, log store, clock и ID generation. Порты принадлежат приложению; адаптеры их реализуют.
- **`adapters`**: SQLite, filesystem, shell, tmux, CLI, HTTP. Адаптеры не могут обойти доменную валидацию: каждый мутатор состояния проходит через `application` и `domain`.
- **`bootstrap`**: явная композиция зависимостей. Нет package-global state и нет неявных путей `$HOME` вне конфигурации bootstrap.

### Dependency rule

`adapters` и `bootstrap` зависят от `ports` и `application`; `application` зависит от `domain` и `ports`; `domain` не зависит ни от какого внешнего слоя. Транзитивная зависимость адаптера прямо в мутацию состояния без прохождения `application` запрещена.

---

## Boundaries And Limitations

- **Single-node.** MVP работает одним процессом на одной машине. Distribution, remote workers и multi-instance coordination не проектируются в этом контракте.
- **Clean break / no migration.** Контракт не описывает перенос данных из checkpoint `23c5c66` или заменённых ADR. Любое совпадение с прежним кодом — совпадение идей, не совместимость.
- **SQLite authority.** Structured state, optimistic versions, approvals и audit живут в SQLite (см. ADR-009). Filesystem — только immutable/redacted логи, private runtime state и artifacts под настроенным `data_dir`.
- **No bypass.** Термин «адаптер не может обойти доменную валидацию» означает: ни один мутатор состояния записи БД или файла artefact/log не минует слой `application` и инварианты `domain`. Контракт соблюдается кодом; гарантируется тестами переходов (Phase 1) и security-regression тестами (см. ADR-008).
- **Phase scope.** HTTP adapter (`agents serve`, SSE, WebSocket terminal) относится к Phase 4 и не входит в Phase 0 contract freeze. В Phase 0 CLI — единственный транспорт поверх application use cases.

---

## Consequences

### Positive

- Доменные инварианты локализованы и тестируются без I/O.
- Замена адаптера (shell → tmux → будущий Docker) не затрагивает `domain` и `application`.
- Чёткая граница доверия: `application` — единственный авторитет изменений состояния.

### Negative

- Больше пакетов и явной композиции, чем в монолитном legacy.
- Адаптеры должны осознанно не дублировать доменную логику.

### Mitigations

- CI quality baseline (formatting, vet, unit, integration, race tests) защищает dependency rule.
- Architecture gate пройден до начала Phase 1 реализации.

---

## Follow-Up

1. Phase 1: создать bounded packages `domain`, `application`, `ports`; не рефакторить старые internals in place.
2. Контракт layer boundaries ревьюируется при каждом изменении, затрагивающем mounts, artifacts, logs, secrets или terminal attach (см. ADR-008).
