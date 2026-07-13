# ADR-003: Storage Backend — SQLite

Дата: 2026-06-13
Статус: **Accepted**
Связанные документы: `docs/adr/001-execution-layer.md`, `docs/adr/002-minimal-cli-surface.md`, `PRODUCT_REQUIREMENTS.md`

---

## Context

ADR-002 определил доменную модель: Task, TaskLink, Plan, AgentSession, AgentProfile, Runner, Approval, Artifact, Event, AuditRecord, Secret. Эта модель содержит 10 типов сущностей с foreign key, junction-таблицами, state machine с частыми переходами, полиморфными связями (Approval→Task OR Session) и append-only event stream.

Параллельно в кодовой базе уже существует `internal/storage/sqlite/` с полной имплементацией SQLite-хранилища (store.go, 966 строк, 10 таблиц, 10 индексов, embedded migration), реализующего более старую модель Run/Step/Session/Workflow.

Необходимо формально закрепить выбор storage backend и определить стратегию миграции под ADR-002 модель.

---

## Decision Drivers

1. **Domain model is relational.** Task, TaskLink, AgentSession, Approval, Event — все содержат FKs, typed relationships и multi-dimensional query patterns.
2. **Concurrent writes from autonomous sessions.** 10+ сессий в день, каждая меняет статус 5–6 раз. Параллельные записи требуют сериализации.
3. **Append-only event stream.** Требуется integrity guarantee для audit trail. События не должны быть перемешаны с mutable state updates.
4. **Secrets encryption.** AES-256-GCM значения никогда не возвращаются как plaintext через API. Хранилище должно исключать случайную утечку.
5. **Local-first, single-node.** Нет распределённых требований. Embedded database без отдельного процесса.
6. **Existing implementation.** SQLite код уже написан и протестирован. Переход на файлы — это rewrite, не shortcut.

---

## Options

### Option A: SQLite (embedded, pure-Go)

`modernc.org/sqlite` — single-file database, zero CGO dependency.

### Option B: Filesystem + YAML + Git

Хранить каждую сущность как YAML-файл в директории `.agents/`, коммитить state changes в git-ветку `tasks`. Этот подход использовался в legacy filesystem orchestrator.

---

## Options Analysis

### 1. Domain Model Fit

ADR-002 модель реляционная:

| Сущность | Реляционные свойства |
|---|---|
| Task | self-referencing `parent_id`, status filter, kind filter, board query (`GROUP BY status, kind`) |
| TaskLink | junction table: `from→to`, type enum. JOIN-native операция |
| Plan | FK на Task. 1:N |
| AgentSession | FKs: task_id, parent_session_id, agent_profile_ref. Фильтры по статусу, задаче, mode |
| Approval | Полиморфный FK: task_id OR session_id. Запрос "все pending approvals" — cross-table |
| Artifact | Полиморфный FK: task_id OR session_id |
| Event | Полиморфный subject: subject_type + subject_id. Фильтр по subject+типу+времени+actor |
| AuditRecord | FK на Event. Фильтр по actor, action, risk_level, времени |
| Secret | FK на workspace. BLOB-колонки для encrypted_value/nonce |

Каждый тип запроса требует `WHERE`, `JOIN`, `GROUP BY`, `ORDER BY`, `LIMIT/OFFSET` с составными индексами. В файловой модели эти запросы превращаются в directory scan + YAML parse + in-memory join — операция O(N * M) против O(log N) в SQLite.

### 2. Git Churn

Сценарий: 10 автономных сессий/день × 5–6 status transitions = ~50–60 записей/день.

В файловой модели каждая запись:
- Модифицирует 1–2 YAML-файла
- Требует `git add + git commit`

За 30 дней: ~3,000 коммитов. За год: ~36,000 коммитов. Git-репозиторий становится unmanageable: `git log` забит status-update commits, каждый коммит — полный снимок YAML-дерева, merge conflicts постоянны при параллельных сессиях.

В SQLite: ~50 UPDATE-записей/день. Никакого коммит-оверхеда. Данные хранятся как WAL-страницы, а не полные снэпшоты.

### 3. Concurrency

Файловая модель с Git: два одновременных `git commit` на одной ветке требуют rebase. При 10 параллельных автономных сессиях все записи должны идти через глобальный лок + git add + commit (~100ms на запись). Git merge не умеет разрешать конкурентные in-place изменения YAML для shared state (task status, approval).

SQLite: single-writer модель с `sync.Mutex` или `sqlite3_busy_timeout`. WAL mode позволяет concurrent reads при активном writer. Читатели не блокируются. 50–60 записей/день для SQLite — тривиальная нагрузка.

### 4. Event/Audit Integrity

В SQLite: events таблица с convention `INSERT-only`, `DELETE`/`UPDATE` запрещены через триггеры. Hash chain: каждый event row содержит `prev_hash = SHA-256(prev.id || prev.type || prev.subject_id || prev.prev_hash)`. Проверка — последовательное сканирование O(N). Events изолированы от mutable state других таблиц.

В Git: Merkle tree коммитов даёт целостность, но включает весь tree state — невозможно отделить immutable events от mutable status-файлов. Чистый event stream требует пост-обработки истории коммитов.

### 5. Secret Encryption

В SQLite: BLOB-колонки `encrypted_value` и `nonce`. `GetSecretMetadata` возвращает только metadata-колонки на уровне SQL — plaintext физически не покидает базу. Rotation = `UPDATE` одной строки.

В YAML-файлах: encrypted bytes и nonce должны быть base64-encoded внутри YAML. YAML-парсер может залогировать значения. Нет query-level защиты от возврата encrypted value через metadata endpoint — нужно полагаться на struct tags `yaml:"-"`.

### 6. Reference Implementations

| Проект | Storage | Примечание |
|---|---|---|
| **Dagu** | bolt (bbolt) для state, YAML только для workflow definitions | Даже YAML-first Dagu использует KV-store для runtime state |
| **Scion** | SQLite для agent session state | Подтверждает embedded-DB паттерн |
| **OpenASE** | PostgreSQL (ent ORM) | Реляционная БД для structured data |

Ни один референс не использует файловую систему для runtime state management.

### 7. Migration Cost

Файловая модель сейчас: не реализована. Кодовая база уже содержит полную SQLite-имплементацию. Переход на файлы — это rewrite с нуля.

SQLite сейчас: реализован, но под старую модель Run/Step/Session. Миграция под ADR-002 — это новый migration SQL файл + рефакторинг Store interface. Уже существует паттерн `migrations/001_initial.sql`.

Файловая модель → SQLite позже: 3–5 дней на миграционный скрипт (YAML parse → SQLite insert с сохранением ID/timestamps) + риски data loss + двойная поддержка в переходный период.

---

## Decision

**Option A: SQLite (modernc.org/sqlite, pure-Go) как единственный structured storage backend.**

Файловая система продолжает хранить логи сессий и артефакты (large objects), но не structured domain state.

### Schema

Текущая миграция `001_initial.sql` (Run/Step/Session/Workflow/QueueLease) должна быть заменена или дополнена миграцией `002_task_model.sql`, реализующей ADR-002 доменную модель:

```sql
-- Tasks
CREATE TABLE tasks (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'task',  -- intake|epic|story|task|subtask
    title TEXT NOT NULL,
    description TEXT,
    acceptance_criteria TEXT,
    status TEXT NOT NULL DEFAULT 'backlog',
    parent_id TEXT REFERENCES tasks(id),
    source TEXT NOT NULL DEFAULT 'cli',
    origin_text TEXT,
    priority TEXT,
    labels TEXT,                         -- JSON array
    assignee TEXT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_tasks_status ON tasks(status);
CREATE INDEX idx_tasks_kind ON tasks(kind);
CREATE INDEX idx_tasks_parent ON tasks(parent_id);

-- Task Links
CREATE TABLE task_links (
    id TEXT PRIMARY KEY,
    from_task_id TEXT NOT NULL REFERENCES tasks(id),
    to_task_id TEXT NOT NULL REFERENCES tasks(id),
    type TEXT NOT NULL,                 -- depends_on|related|blocks|spawned_from|duplicates
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_task_links_from ON task_links(from_task_id);
CREATE INDEX idx_task_links_to ON task_links(to_task_id);

-- Plans
CREATE TABLE plans (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    status TEXT NOT NULL DEFAULT 'proposed',
    items TEXT,                         -- JSON
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);

-- Agent Sessions
CREATE TABLE agent_sessions (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    parent_session_id TEXT REFERENCES agent_sessions(id),
    agent_profile_ref TEXT NOT NULL,
    runner_ref TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'interactive',
    status TEXT NOT NULL DEFAULT 'queued',
    command TEXT NOT NULL,
    cwd TEXT,
    log_ref TEXT,
    transcript_ref TEXT,
    exit_code INTEGER,
    started_at TEXT,
    ended_at TEXT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_task ON agent_sessions(task_id);
CREATE INDEX idx_sessions_status ON agent_sessions(status);

-- Approvals
CREATE TABLE approvals (
    id TEXT PRIMARY KEY,
    task_id TEXT REFERENCES tasks(id),
    session_id TEXT REFERENCES agent_sessions(id),
    status TEXT NOT NULL DEFAULT 'pending',
    comment TEXT,
    feedback_input TEXT,
    actor TEXT,
    created_at TEXT NOT NULL,
    decided_at TEXT,
    CHECK (task_id IS NOT NULL OR session_id IS NOT NULL)
);
CREATE INDEX idx_approvals_status ON approvals(status);
CREATE INDEX idx_approvals_task ON approvals(task_id);

-- Artifacts
CREATE TABLE artifacts (
    id TEXT PRIMARY KEY,
    task_id TEXT REFERENCES tasks(id),
    session_id TEXT REFERENCES agent_sessions(id),
    type TEXT NOT NULL,
    name TEXT NOT NULL,
    path_or_uri TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_artifacts_task ON artifacts(task_id);
CREATE INDEX idx_artifacts_session ON artifacts(session_id);

-- Events (append-only)
CREATE TABLE events (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL,
    subject_type TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    actor_type TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    payload TEXT,                       -- JSON
    prev_hash TEXT                      -- SHA-256 hash chain for integrity
);
CREATE INDEX idx_events_subject ON events(subject_type, subject_id);
CREATE INDEX idx_events_type ON events(type);
CREATE INDEX idx_events_actor ON events(actor_type, actor_id);
CREATE INDEX idx_events_time ON events(occurred_at);

-- Audit Records (security projection from events)
CREATE TABLE audit_records (
    id TEXT PRIMARY KEY,
    event_id TEXT NOT NULL REFERENCES events(id),
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL,
    authority TEXT NOT NULL,
    result TEXT NOT NULL,
    risk_level TEXT NOT NULL DEFAULT 'low',
    created_at TEXT NOT NULL
);
CREATE INDEX idx_audit_actor ON audit_records(actor);
CREATE INDEX idx_audit_action ON audit_records(action);
CREATE INDEX idx_audit_risk ON audit_records(risk_level);

-- Secrets
CREATE TABLE secrets (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    encrypted_value BLOB NOT NULL,
    nonce BLOB NOT NULL,
    workspace_id TEXT NOT NULL DEFAULT 'local',
    project_id TEXT,
    allowed_agents TEXT,                -- JSON array
    allowed_runners TEXT,               -- JSON array
    created_at TEXT NOT NULL,
    rotated_at TEXT
);
CREATE INDEX idx_secrets_workspace ON secrets(workspace_id);
```

### Concurrency Model

- `sync.Mutex` на уровне store (1 writer)
- WAL journal mode для concurrent reads
- `SetMaxOpenConns(1)` для сериализации writes
- Upgrade path: connection pool с N reader connections при росте нагрузки

### Event Integrity

- `prev_hash` колонка: `SHA-256(id || type || subject_type || subject_id || prev_hash предыдущего события)`
- Триггеры SQLite для запрета UPDATE/DELETE на events
- Периодическая проверка целостности цепочки хешей при cold start

### Secret Encryption

- AES-256-GCM, ключ из keyfile (`~/.agents/keyfile`) или `AGENTS_MASTER_KEY` env var
- `encrypted_value` и `nonce` хранятся как BLOB
- `GetSecretMetadata` и `ListSecrets` возвращают только metadata-колонки (name, scope, allowed_agents, timestamps)
- Rotation: `UPDATE secrets SET encrypted_value=..., nonce=..., rotated_at=...`

---

## Consequences

### Positive

- SQLite native-поддерживает все query patterns ADR-002 модели (JOIN, GROUP BY, compound indexes, recursive CTE для task graph)
- Concurrent reads + serialized writes через WAL mode
- Event integrity через hash chain в dedicated таблице
- Secret encryption с BLOB-колонками и query-level защитой от утечки
- Zero migration overhead: SQLite уже реализован в коде
- Никакого git churn, merge conflicts или раздувания репозитория
- Референс-имплементации (Dagu, Scion, OpenASE) подтверждают паттерн

### Negative

- Требуется миграция существующей схемы (Run/Step → Task/AgentSession/Approval)
- CGO-free SQLite (modernc.org/sqlite) может иметь subtle behavioral differences от C-SQLite
- Single-mutex модель ограничивает write concurrency (приемлемо для MVP, требует upgrade path для 100+ сессий/день)

### Mitigations

| Risk | Mitigation |
|---|---|
| Schema migration от старой модели | Новый `migrations/002_task_model.sql`, тесты на совместимость |
| CGO-free SQLite различия | Интеграционные тесты покрывают все store операции |
| Write concurrency под нагрузкой | WAL mode + connection pool; мониторинг перед оптимизацией |
| SQLite file corruption при crash | WAL mode crash-safe; periodic backup (`VACUUM INTO`) |

---

## Follow-Up Actions

1. ✅ Создан `internal/storage/sqlite/migrations/002_task_model.sql` — 10 таблиц, 20+ индексов, CHECK constraint.
2. ✅ Рефакторинг `internal/storage/store.go` — Store interface (42 метода) под ADR-002 сущности.
3. ✅ WAL journal mode: `PRAGMA journal_mode=WAL` в `Open()`.
4. ✅ Hash chain для events: SHA-256 всех 9 полей, `VerifyEventIntegrity` при cold start.
5. ✅ Тесты: 117 тестов (CRUD, фильтры, FK violations, конкурентность, хеш-чейн, триггеры).
6. ⬜ Документировать backup/export формат (JSONL dump) для git-friendly архивирования.
