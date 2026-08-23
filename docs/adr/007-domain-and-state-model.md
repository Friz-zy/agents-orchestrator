# ADR-007: Domain And State Model

Дата: 2026-07-13
Статус: **Accepted**
Связанные документы: `plans/005-execution-control-plane-recovery.md` (нормативный источник, §3.2–3.4, §3.3 model delta), `docs/adr/006-clean-architecture-boundaries.md`, `docs/adr/009-storage-and-audit-integrity.md`

> **Примечание по трассируемости.** Принят в рамках canonical plan 005 и заменяет доменную модель ADR-001–005 для всех новых работ. ADR-001–005 и `plans/004-*` — только исторический контекст. Checkpoint `23c5c66` — archival divergence без migration path. Это новая v1-модель без миграции или compatibility mapping.

---

## Context

ADR-002 и ADR-005 зафиксировали модель Task/TaskLink/Plan/AgentSession с состояниями `backlog` (Task) и `waiting_for_input` (Session). Plan 005 объявляет clean break и задаёт явный model delta относительно заменённых материалов: ряд сущностей и состояний удаляется, часть вводится заново. Контракт ниже — это v1-модель, которая единственно нормативна для Phase 1+.

---

## Decision

### Минимальный домен (v1)

- **Project**: namespace и владелец resource/policy.
- **Task**: durable user work item.
- **Session**: одна попытка выполнения задачи.
- **Approval**: binding gate для task или session.
- **ExecutionSnapshot**: immutable input и policy record для session.
- **Artifact**: metadata для bounded, validated file reference.
- **AuditEvent**: immutable security-relevant fact, связанный с project, task/session и actor.
- **SecretRef**: только ссылка; разрешается непосредственно перед runner launch.

### Model delta относительно заменённых материалов

- **Удалить:** `Plan` и `TaskLink`; состояние `backlog` у `Task`; состояние `waiting_for_input` у `Session`.
- **Ввести:** состояния `created` и `waiting_approval` у `Session`.
- Это новая v1-модель **без миграции или compatibility mapping**.

Generic DAG/workflow сущности не реализуются в первом vertical slice. Session profile может иметь небольшой упорядоченный lifecycle: provision, launch, collect, complete, cleanup. General workflows — более позднее расширение, только после того, как этот lifecycle станет надёжным.

### State machine — Task

```text
triage -> ready -> running -> review -> done
                  |          |
                  v          v
                blocked    canceled
```

### State machine — Session

```text
created -> waiting_approval -> queued -> starting -> running -> succeeded | failed | timed_out
                                      |          |          |
                                      +----------+-----------> canceled
```

### Правила переходов

- Защищённая session не может перейти из `waiting_approval` в `queued` до авторизованного approval decision.
- `canceled` — terminal session state; в частности, отмена до запуска выполняет переход `queued -> canceled`.
- Terminal session никогда не мутирует task state неявно — только через явную application policy, зафиксированную в audit.
- Retry создаёт новую session attempt со ссылкой на предшественника; никакие logs, result или audit record не перезаписываются.

---

## Boundaries And Limitations

- **«Immutable» snapshot.** ExecutionSnapshot неизменяем в рамках одной session и хранит task inputs, workflow/profile version, policy decision, runner request metadata, resource ref и secret identifiers. Граница неизменяемости — поле записи; она не гарантирует неизменности исходных файлов ресурса в worktree после старта.
- **No plaintext secrets.** Plaintext secrets никогда не попадают в snapshot, database, events или artifacts. Хранятся и передаются только `SecretRef`; значение разрешается после policy authorization и сразу перед spawn (см. ADR-008).
- **Resource path.** Выбранный project resource хранит canonical absolute local path или явный remote URI. Relative paths разрешаются при project registration, никогда во время execution.
- **Clean break / no migration.** Совпадение имён полей со старой моделью не означает совместимой схемы. Версии полей и валидация вводятся заново.
- **No DAG.** «Нет generic workflow в первом slice» означает: упорядоченный session lifecycle существует, но произвольные пользовательские DAG, scheduler и параллельные шаги — явное deferral (Phase 5+).

---

## Consequences

### Positive

- Модель меньше и сфокусирована на primary flow: task → session → snapshot → audit.
- Разделение Task/Session state сохраняется: failed session не означает failed task.
- Retry идемпотентен на уровне audit: каждая попытка — отдельная session.

### Negative

- Ранее спроектированные Plan/TaskLink исчезают; любой код или тест, рассчитанный на них, переписывается, а не мигрируется.
- Состояния `created`/`waiting_approval` требуют явной approval-gate логики в `application`.

### Mitigations

- Phase 1 exit criteria: все невалидные переходы отклоняются; каждый успешный переход имеет project-scoped audit event; concurrent transition tests доказывают отсутствие lost update.

---

## Follow-Up

1. Phase 1: определить task, session, approval, artifact, snapshot и audit модели с явной валидацией и version fields.
2. Тесты переходов покрывают каждое запрещённое ребро обеих state machines, включая `waiting_approval -> queued` без approval.
