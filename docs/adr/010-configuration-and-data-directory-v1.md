# ADR-010: Configuration And Data Directory v1

Дата: 2026-07-13
Статус: **Accepted**
Связанные документы: `plans/005-execution-control-plane-recovery.md` (нормативный источник, §3.2, Phase 0 §5), `docs/adr/006-clean-architecture-boundaries.md`, `docs/adr/008-security-threat-model.md`

> **Примечание по трассируемости.** Принят в рамках canonical plan 005 и заменяет configuration/data-directory контракты ADR-001–005 (включая ADR-004 project configuration и ADR-005 project namespace filesystem layout) для всех новых работ. ADR-001–005 и `plans/004-*` — только исторический контекст. Checkpoint `ff6319b` — archival divergence без migration path: миграция конфигов/схемы из черновика не выполняется.

---

## Context

Plan 005 Phase 0 §5 закрепляет новую v1 config schema в clean-room `internal/config/v1` как единственный config contract и определяет CLI/OpenAPI scope. Прежние config-модели (ADR-004 project configuration/runtime taxonomy, ADR-005 filesystem layout, legacy root config implementation в `internal/config/` и `internal/config/v2`) — исторические источники идей, не совместимые контракты. `internal/config/v1` — новый non-legacy канонический пакет, не compatibility layer. Этот ADR фиксирует v1 boundaries; конкретные поля schema детализируются производными YAML/JSON-schema artifacts.

---

## Decision

### v1 Config Contract

- **Едиственный config contract** — новая v1 schema в clean-room `internal/config/v1`. Это новый non-legacy канонический пакет, а не compatibility layer. Никакого параллельного запуска двух моделей (legacy и v1) и никакой миграции legacy config/contracts.
- Из v1 schema генерируются **YAML- и JSON-schema validation artifacts**.
- `agents init` генерирует YAML config.
- `agents validate` валидирует этот YAML и его JSON representation **in-process до записи/принятия** конфигурации.
- Нет неявных путей `$HOME` вне конфигурации bootstrap. `data_dir` настраивается явно; bootstrap отвечает за композицию зависимостей.

### Data Directory

- `data_dir` — настраиваемый корень для всех persistent artifacts одного узла.
- SQLite database хранит structured state (см. ADR-009).
- Filesystem под `data_dir` хранит только immutable/redacted log chunks, private runtime state и artifacts.
- Относительные пути ресурсов не разрешаются во время execution; project registration выполняет canonicalization (absolute local path или явный remote URI) — см. ADR-009.

### CLI Contract (Phase 0)

- Стабильный CLI vocabulary поверх application use cases.
- Единственное существительное для approval-операций: `agents approval list|show|approve|reject|feedback`. Множественное `approvals` отсутствует.
- CLI — единственный транспорт в Phase 0.

### OpenAPI (Phase 0)

- Phase 0 OpenAPI — **только contract/spec document**, производный от application commands.
- HTTP transport **не реализуется до Phase 4**. В Phase 0 HTTP-эндпоинты не запускаются.

### Legacy Cleanup (Phase 0)

- Из legacy config извлекаются только тестовые scenarios, затем legacy root config implementation в `internal/config/` (исключая новый clean-room `internal/config/v1`) и `internal/config/v2` явно удаляются. `internal/config/v1` остаётся единственным каноническим v1 config contract.
- Устаревшие packages, docs, schemas и commands удаляются или помечаются historical.
- Не запускать обе модели параллельно.

---

## Boundaries And Limitations

- **Phase-0 scope.** Этот ADR описывает config contract и data directory для single-node MVP. Серверный режим (`agents serve`), HTTP API, SSE, WebSocket terminal — Phase 4+ и не входят в Phase 0.
- **CI-verified commands only.** Активные документы могут обещать только команды, проверенные в CI. `init -> validate` в fresh isolated HOME — это acceptance-критерий Phase 0; прочие команды должны быть либо CI-проверены, либо явно помечены как запланированные/непроверенные.
- **No plaintext secrets in config.** Config и JSON representation не содержат plaintext secret values; хранятся и передаются только `SecretRef` (см. ADR-008).
- **No Phase-5-only features.** v1 config contract не описывает Docker/Scion/Kubernetes runners, workflow DAG, MCP gateway, AI provider proxy, schedules, OIDC/SSO/RBAC или PM integration. Эти возможности — явные deferrals (plan 005 §8).
- **Clean break / no migration.** Контракт не описывает перенос конфигов из ADR-004/005 или checkpoint `ff6319b`. Совпадение ключей — совпадение идей, не совместимость.

---

## Consequences

### Positive

- Один pinned v1 schema как точка истины для конфигурации; YAML и JSON representations валидируются одним производным artifact.
- CLI и будущий HTTP transport строятся над одними и теми же application use cases — расхождение контрактов исключено.
- Явное удаление legacy config устраняет риск параллельного выполнения двух моделей.

### Negative

- Поля конкретной v1 schema детализируются производными artifacts, а не этим ADR; до их генерации активные документы не должны обещать конкретные ключи.
- Удаление legacy root config implementation в `internal/config/` (исключая `internal/config/v1`) и `internal/config/v2` требует предварительного извлечения тестовых scenarios.

### Mitigations

- Phase 0 exit criteria (plan 005 §5): single canonical plan, pinned v1 schema в clean-room canonical `internal/config/v1` и CLI vocabulary существуют; множественное `approvals` отсутствует; `init -> validate` succeeds в fresh isolated HOME; fresh init YAML и его JSON representation проходят generated schema validation; legacy root config implementation в `internal/config/` (кроме `internal/config/v1`) и `internal/config/v2` отсутствуют после извлечения scenarios; `internal/config/v1` не является compatibility layer; ни один документ не обещает отсутствующую фичу.
- CI quality baseline: formatting, vet, unit, integration, race tests с executable temporary directory.

---

## Follow-Up

1. Phase 0: закрепить v1 config schema и сгенерировать YAML-/JSON-schema validation artifacts из неё.
2. Phase 0: реализовать `agents init` (генерация YAML) и `agents validate` (in-process валидация YAML и JSON).
3. Phase 0: извлечь тестовые scenarios из legacy config, затем удалить legacy root config implementation в `internal/config/` (исключая clean-room canonical `internal/config/v1`) и `internal/config/v2`; сохранить `internal/config/v1` как единственный v1 config contract без compatibility layer.
4. Phase 0: сгенерировать OpenAPI spec document как contract, производный от application commands (без HTTP-реализации).
5. Контролировать, что активные документы (README, getting-started и др.) не обещают команды/фичи, не проверенные в CI.
