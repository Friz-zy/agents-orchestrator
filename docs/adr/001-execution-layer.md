# ADR-001: Execution Layer Architecture Decision

Дата: 2026-06-06  
Статус: **Accepted** (core decision stands; terminology, CLI surface, API, domain model, and storage backend superseded by later ADRs)  
Связанные документы: `PRODUCT_VISION.md`, `PRODUCT_REQUIREMENTS.md`, `VENDOR_COMPARISON_AND_FORK_OPTIONS.md`, `plans/001-implementation-plan.md`, `docs/adr/002-minimal-cli-surface.md`, `docs/adr/003-storage-backend.md`

> **Supersession notice (2026-06-13):** The following sections of this ADR have been superseded:
> - **Terminology, domain model, and entity relationships** → replaced by ADR-002 and ADR-003
> - **CLI surface and REST API** → replaced by ADR-002
> - **Run state machine** → replaced by separate Task and AgentSession state machines in ADR-002
> - **Storage backend** → finalized as SQLite (not BoltDB) in ADR-003
>
> The core decision — **build the execution layer from scratch** (Option A) — remains valid and unchanged. All analysis of Scion/Dagu/OpenASE options and the rationale for the build decision is preserved as historical context.

---

## Context

Agents Orchestrator состоит из двух разделённых слоёв:

- **PM Layer (Product Management):** владеет организациями, проектами, задачами (tickets), пользователями, RBAC, workflow-определениями, approvals — и отображает execution status на UI задачи.
- **Execution Layer:** владеет runners (CLI/tmux, Docker, Scion, Kubernetes), секретами, логами, TTY-прокси, audit events, approval-gate execution — это самостоятельный сервис, который может работать вообще без PM-части через CLI.

Ключевое требование: Execution Layer должен работать как standalone продукт — пользователь может через CLI запускать задачи, смотреть логи, управлять секретами, подключаться к терминалу, без какого-либо PM UI.

Необходимо принять фундаментальное решение: **как строить Execution Layer**?

---

## Decision Drivers

1. **License freedom.** Проект лицензирован под MPL-2.0. Любая форкнутая кодовая база должна быть совместима.
2. **Standalone CLI first.** Execution-часть должна работать через CLI независимо от PM-слоя — это P0-требование (`P0-12: Local mode`).
3. **TTY/PTY proxy.** Браузерный терминал через xterm.js + WebSocket — P1-требование (`P1-10: Terminal attach`).
4. **Security model.** Secret injection by reference, log redaction, approval gates, audit — P0 требования (`P0-6`–`P0-10`).
5. **Runner abstraction.** Единый интерфейс для CLI/tmux, Docker, Scion, Kubernetes адаптеров (`P0-2: Runner API abstraction`).
6. **Worktree model.** Каждый coding task должен работать в изолированном git worktree с собственной веткой (`P0-11`).
7. **MCP gateway.** Будущая поддержка проксирования MCP-серверов для агентов (P2-6).
8. **Integration with OpenASE.** Execution service должен легко интегрироваться с OpenASE как PM-слоем через чёткий API-контракт.
9. **Delivery timeline.** MVP execution service должен быть реализован за 8–12 недель.

---

## Options

### Option A: Build From Scratch

Построить собственный Execution Service на Go с нуля, используя существующий код (`internal/runner/`, `internal/worktree/`, `internal/manifest/`, `internal/tasksbranch/`) как фундамент.

### Option B: Build on Top of Scion

Использовать [GoogleCloudPlatform/scion](https://github.com/GoogleCloudPlatform/scion) (Apache 2.0, Go, 1.6k stars, 2823 коммита) как основу execution-слоя. Scion — multi-agent orchestration testbed: каждый агент в своём контейнере + git worktree, tmux attach/detach, OTEL telemetry, templates, Docker/Podman/K8s runtimes, Hub для multi-machine orchestration.

### Option C: Fork Dagu

Форкнуть [dagucloud/dagu](https://github.com/dagucloud/dagu) (GPL-3.0, Go, 3.5k stars) — зрелый local-first workflow engine с Web UI: single binary, YAML DAG definitions, shell/Docker/K8s/SSH executors, secret management с log masking, approvals, retry, scheduling, harness для AI coding agents, MCP server, RBAC, SSO, distributed workers.

---

## Options Analysis

### Updated Scion Assessment (June 2026)

При изучении GitHub Scion (2,823 коммита, 1.6k stars) подтверждается:

- Local mode: "relatively stable"
- Hub-based workflows: "~80% verified"
- Kubernetes runtime: "early, with known rough edges"
- Statус "experimental" явно сохраняется в README

**Дополнительные риски, выявленные при исследовании:**
- Scion запускает агентов в контейнерах (`docker run`, `podman`, Apple Container, K8s pod) — bare process/tmux без контейнера невозможен архитектурно
- Hub model (multi-machine orchestration) завязан на GCP infrastructure; локальный режим работает без Hub, но ограничен одной машиной
- Scion — это "agent runner" (параллельные независимые агенты), а не "run-centric execution service" с lifecycle, approvals, secrets vault, audit trail
- Нет approval gates, нет secret vault, нет log redaction — всё это нужно строить поверх
- Go 1.26+ required (badge на GitHub), vs. текущий проект на Go 1.22 — gap 4 major versions

**Вывод по Scion:** Scion остаётся ценным **reference implementation** для: worktree isolation strategy, agent harness templates, tmux attach/detach pattern, OTEL telemetry. Но не является foundation для execution service.

### Updated OpenASE Integration Context

При изучении [pacificstudio/openase](https://github.com/pacificstudio/openase) (Apache 2.0, Go 62.8% + Svelte, Postgres, ent schema):

- OpenASE имеет "Machine" модель для execution: агенты запускаются на зарегистрированных машинах (local, direct-connect, reverse-connect via WebSocket)
- OpenASE НЕ имеет: secret vault с scoped policy, log redaction, approval gates в execution, run lifecycle (queued/running/waiting_approval)
- OpenASE использует `--dangerously-skip-permissions` для Claude Code по умолчанию — "NOT designed for public-facing deployment"
- OpenASE "Workflow" = harness document (markdown), не DAG — execution service должен определить свой DAG-формат
- OpenASE имеет OIDC/RBAC, organization/project/ticket hierarchy, activity stream (SSE), WebSocket runtime contract
- Требует Go 1.26+ (не влияет на отдельный execution service)

**Вывод по OpenASE integration:** OpenASE НЕ должен "захватывать" execution layer через свою Machine модель. Execution Service — это отдельный процесс с собственным API, а OpenASE интегрируется через gRPC/webhooks как PM layer.

### Comparison Matrix (1–5, где 5 = лучший)

| Criterion | From Scratch | Build on Scion | Fork Dagu |
|---|---|---|---|
| Execution engine maturity | 2 | 4 | **5** |
| AI agent harness support | 3 | 4 | **5** |
| TTY / session management | 3 | **4** | 1 |
| Security model (secrets, redact, isolation) | 4 | 2 | **4** |
| Audit trail readiness | **4** | 2 | 4 |
| Worktree / git integration | 3 | **5** | 2 |
| MCP gateway potential | **4** | 1 | **4** |
| Extensibility (custom runner adapters) | **5** | 3 | 3 |
| Codebase quality & forkability | **5** | 3 | 4 |
| License compatibility (MPL-2.0) | **5** | **5** | **3** |
| PM layer integration complexity | **4** | 4 | 3 |
| Standalone CLI usability | 4 | 3 | **5** |
| Approval gates built-in | 3 | 1 | 4 |
| Secret vault built-in | 3 | 1 | 4 |
| **Weighted total** | **49** | **42** | **45** |

> Матрица пересмотрена: Scion получил более низкие оценки по Security model (2), Audit (2), MCP (1), Approval gates (1), Secret vault (1) — отражает реальные gap, не только экспериментальность. TTY оценка Dagu снижена с 2 до 1 — в Dagu нет PTY allocation принципиально.

### Key Risks Per Option

#### Build From Scratch — Key Risks

| Risk | Severity | Mitigation |
|---|---|---|
| Delivery timeline: 6–12 месяцев для полного execution-слоя | HIGH | Phase 1 только CLI/tmux + Docker + audit + secrets; Scion/K8s отложены на Phase 3. 8–12 недель на MVP. |
| Feature parity gap с Dagu (retry policies, scheduling, DAG parallelism) | MEDIUM | Изучать Dagu и Scion как reference implementations. Реализовать только P0/P1 требования. |
| Security hardening time | MEDIUM | AES-256-GCM для секретов, Aho-Corasick для log redaction, append-only audit log — строить с первого дня. |

#### Build on Scion — Key Risks

| Risk | Severity | Details |
|---|---|---|
| Container-only модель | **HIGH** | Scion всегда запускает агентов в контейнерах. CLI/tmux runner без Docker — архитектурный mismatch. |
| Экспериментальный статус | **HIGH** | "Many features may not be fully implemented, anything might break or change." Hub ~80% verified. |
| Go version gap | **HIGH** | Scion требует Go 1.26+. |
| Отсутствие security primitives | **HIGH** | Нет secret vault, log redaction, approval gates, audit trail — строить всё с нуля поверх Scion. |
| GCP coupling в Hub mode | MEDIUM | Hub использует GCP infrastructure. |
| Нет MCP-поддержки | MEDIUM | Нет MCP-протокола. |

#### Fork Dagu — Key Risks

| Risk | Severity | Details |
|---|---|---|
| **GPL-3.0 Dagu fork: copyleft boundary risk** | **HIGH** | MPL-2.0 совместим с GPL через Secondary Licenses (section 3.3), поэтому прямое линкование с Dagu GPL-3.0 технически возможно. Однако fork GPL-проекта всё равно накладывает GPL-обязательства на самого форка — это конфликтует с open-core стратегией и возможностью продавать enterprise-модули под commercial license. Альтернативы: (a) перелицензировать весь проект под GPL-3.0 (блокирует проприетарные фичи), (b) купить коммерческую лицензию у DaguCloud (vendor lock-in, не гарантировано), (c) запускать Dagu как отдельный процесс без линкования (теряет смысл форка). |
| Нет нативной поддержки TTY/PTY | **HIGH** | Dagu выполняет шаги как subprocesses и захватывает stdout/stderr. Нет PTY allocation, нет terminal attach/detach. |
| Workflow-centric модель, а не task-centric | MEDIUM | Dagu оперирует DAG-ами, а не задачами. |
| Нет worktree модели | MEDIUM | Git worktree не является first-class примитивом. |

---

## Decision

**Выбрана Option A: Build From Scratch.**

Execution Layer строится как самостоятельный Go-сервис с собственным REST API, gRPC API, CLI (через cobra) и embedded хранилищем (SQLite/BoltDB). Scion и Dagu используются исключительно как **reference implementations** и как **runner adapters**.

### Rationale

1. **License is non-negotiable.** MPL-2.0 совместим с GPL через Secondary Licenses, но fork GPL-проекта (Dagu) всё равно накладывает GPL-обязательства на сам форк. Перелицензирование всего проекта под GPL-3.0 блокирует open-core стратегию и возможность продавать enterprise-модули под commercial license.

2. **Scion lacks security primitives.** После детального исследования выяснилось: Scion не имеет secret vault, log redaction, approval gates, audit trail. Это не "gaps to fill" — это фундаментальный domain mismatch. Scion — это параллельный agent runner, не execution service с PM-интеграцией. Строить security layer поверх Scion = строить с нуля, но с ограничениями чужой архитектуры.

3. **From-scratch не означает "с нуля".** Существующий код в `internal/` уже содержит: `runner/`, `worktree/`, `manifest/`, `config/`, `transition/`, `tasksbranch/`, `watchdog/`, `watcher/`. Это фундамент Phase 1 без повторной разработки.

4. **Scope is well-defined.** P0/P1 требования — конкретные, измеримые и достижимые за 8–12 недель. Scion/K8s runners — Phase 3.

5. **Reference implementation strategy.** Читаем Dagu для retry policies, scheduling model, harness-адаптеров; читаем Scion для worktree isolation strategy, agent template design, OTEL telemetry.

---

## Consequences

### Positive

- Полный контроль над архитектурой, лицензированием, dependency graph и evolution path.
- Чистая runner-абстракция, спроектированная под конкретные требования.
- Standalone CLI — first-class citizen, не вторичный интерфейс.
- MPL-2.0 без компромиссов — file-level copyleft, совместимость с GPL, enterprise-friendly.
- Нет легаси-кода от чужих доменных моделей.

### Negative

- Дольше до первых фич по сравнению с форком зрелого продукта.
- Выше стоимость разработки runner-адаптеров.
- Меньше battle-testing на старте.

### Mitigations

| Risk | Mitigation Strategy |
|---|---|
| Slow delivery | Phase-based roadmap. Phase 1 (8–12 нед): только CLI/tmux runner + Docker runner + audit + secrets + TTY proxy. |
| Feature gaps vs Dagu | Читать код Dagu как reference для retry policies, scheduling model, harness-адаптеров. |
| Security bugs | AES-256-GCM encryption с первого дня, Aho-Corasick log redaction, append-only audit. Пентест перед production use. |
| Worktree complexity | Использовать Scion worktree strategy как reference; уже имеющийся `internal/worktree/` покрывает базовый сценарий. |

---

## Execution Layer Vision: Architecture

### Architectural Principles

1. **Execution service = separate process.** Слушает на порту 9191 (REST + gRPC + WebSocket). Не встраивается в PM layer.
2. **REST API для управления:** создание/запуск run, просмотр статуса, отмена, retry, логи, артефакты, audit.
3. **gRPC для PM layer:** стабильный typed API для OpenASE и других PM layer интеграций.
4. **WebSocket для TTY:** xterm.js в браузере проксирует сырой PTY через бинарные WebSocket-фреймы.
5. **SSE для log streaming:** Server-Sent Events для live logs без TTY.
6. **CLI через cobra:** единый бинарник `agents` с подкомандами. CLI вызывает REST API сервиса или работает в embedded mode.
7. **Embedded storage:** SQLite for all structured domain state (see ADR-003). Файловая система для логов сессий и артефактов. Восстановление state из файлов при старте.
8. **Workspace/project scoping:** все Run, Secret, Workflow привязаны к workspace_id + project_id (внешние ссылки на PM layer, не owned entities).

---

## Core Domain Entities

> **Superseded by ADR-002.** The original domain model below (Run/Step/Session/Workflow/ApprovalGate) has been replaced by Task/TaskLink/Plan/AgentSession/Approval/Event/AuditRecord. See `docs/adr/002-minimal-cli-surface.md` for the current model and `docs/adr/003-storage-backend.md` for the SQLite schema.

<details>
<summary>Original domain model (historical)</summary>

```
Workspace    — внешняя ссылка (UUID из PM layer). Scoping для secrets/runners/audit.
Project      — внешняя ссылка (UUID из PM layer). Scoping для workflow/runs.
Run          — конкретное выполнение workflow. Ссылается на TicketRef (UUID из PM layer).
Step         — единица workflow: agent_session | command | approval | gate | parallel
Session      — runtime процесс/контейнер/pod, созданный шагом run
Runner       — адаптер: shell, tmux, docker, scion, kubernetes. Имеет capabilities.
Workflow     — версионированное DAG-определение шагов, gates, approvals, runners, retry policy
WorkflowVersion — snapshot workflow в момент запуска run
Secret       — зашифрованное значение с метаданными (scope, allowed_roles, allowed_runners)
SecretRef    — URI-ссылка: secret://workspace/GH_TOKEN или secret://project/MY_DB_PASS
Artifact     — файл/результат run, привязанный к шагу
AuditEvent   — append-only событие: run.created, secret.used, approval.granted
ApprovalGate — ожидание решения человека в рамках workflow step
```

### Entity Relationships

```
Workspace (external ref)
  └── Project (external ref)
        └── Run
              ├── workflow_version_id → WorkflowVersion → Workflow
              ├── ticket_ref → PM layer ticket UUID (nullable)
              ├── Steps[]
              │     ├── type: agent_session → Session
              │     │         └── Artifacts[]
              │     ├── type: approval → ApprovalGate
              │     └── type: command → Session
              ├── Artifacts[]
              └── AuditEvents[]

Secret
  ├── workspace_id (required)
  ├── project_id (optional, narrows scope)
  └── allowed_runs / allowed_workflows / allowed_roles

Runner (global or workspace-scoped)
  └── capabilities: {tty, worktree, port_forward, max_concurrent}
```

### Run Status State Machine

```
                    ┌─────────┐
                    │ queued  │◄──────────────── created
                    └────┬────┘
                         │ runner available
                         ▼
                    ┌─────────┐
              ┌────►│ running │◄─────────────── retrying
              │     └────┬────┘
              │          │
              │     ┌────┴────────────────────────────────┐
              │     │                                      │
              │     ▼ (step requires approval)             ▼ (step fails)
              │  ┌──────────────────┐             ┌───────────────┐
              │  │ waiting_approval │             │    failing    │
              │  └────────┬─────────┘             └──────┬────────┘
              │           │                              │
              │     ┌─────┴───────┐                      │ retries left?
              │     │             │                       ├─ yes ──► retrying ──► running ◄──┘
              │     ▼ (approved)  ▼ (rejected)            │
              └──running      ┌──────────┐               │ no
                              │ rejected │               ▼
                              └──────────┘          ┌──────────┐
                                                     │  failed  │
                                                     └──────────┘

All states can transition to:
  ┌────────────┐
  │ cancelled  │◄── manual cancel (from queued, running, waiting_approval)
  └────────────┘

Terminal states: succeeded, failed, rejected, cancelled
```

</details>

---

## Standalone CLI Design: Server Management

> **Superseded by ADR-002.** The CLI surface below has been replaced. See `docs/adr/002-minimal-cli-surface.md` for the current CLI design. Key changes: `agents server start` → `agents serve`, `agents run` → `agents session`, step-bound approvals → first-class `agents approvals`, workflow/runner/artifact/audit CRUD removed from P0.

<details>
<summary>Original CLI design (historical)</summary>

Execution Service работает без PM layer. CLI покрывает весь lifecycle.

### Service Management

```
agents server start   [--port 9191] [--data-dir ~/.exec-service] [--log-level info]
agents server stop
agents server status              # версия, uptime, порт, активные run'ы
agents server health              # JSON health check для readiness probe
agents server migrate             # применить DB migrations
agents server export-audit        # экспортировать audit log в stdout (JSONL)
agents server backup              # создать backup БД и vault
```

### Run Commands (standalone)

```
agents run create    --workflow <id|file> --runner <name> [--task-ref <uuid>]
                   [--workspace <id>] [--project <id>] [--input KEY=VALUE] [--wait]
agents run list      [--status failed] [--task-ref <uuid>] [--limit 20] [--json]
agents run get       <run_id>                      # детали run + шаги
agents run cancel    <run_id>
agents run retry     <run_id> [--step <step_id>] [--from-beginning]
agents run watch     <run_id>                      # live TUI dashboard (bubbletea)
agents run approve   <run_id> --step <step_id> [--comment "LGTM"]
agents run reject    <run_id> --step <step_id> --comment "need changes"
```

### Session Commands

```
agents session list   --run <run_id>
agents session logs   <session_id>  [--follow] [-n 100] [--since 2026-06-01T10:00:00Z]
agents session attach <session_id>              # TTY attach через WebSocket
agents session kill   <session_id> [--signal SIGTERM]
agents session replay <session_id>              # replay recorded session (asciinema)
```

### Secret Commands

```
agents secret create  <name> --workspace <id> [--project <id>]
                    [--value-stdin] [--value-file ./token.txt]
                    [--allow-runner docker-claude] [--allow-workflow coding-agent]
agents secret list    [--workspace <id>] [--project <id>]           # только metadata
agents secret rotate  <name> [--value-stdin]
agents secret delete  <name>
agents secret policy  <name> --add-runner <runner> | --remove-runner <runner>
```

### Workflow Commands

```
agents workflow list   [--workspace <id>]
agents workflow get    <id>
agents workflow create --file ./workflow.yaml
agents workflow update <id> --file ./workflow.yaml
agents workflow validate --file ./workflow.yaml  # dry-run validation
agents workflow history <id>                     # версии
```

### Runner Commands

```
agents runner list   [--type docker] [--workspace <id>]
agents runner get    <name>
agents runner test   <name>                      # dry-run runner config test
agents runner create --file ./runner.yaml
```

### Artifact & Audit Commands

```
agents artifact list     --run <run_id>
agents artifact download <artifact_id> [--output ./downloads/]

agents audit list    [--resource run:<id>] [--since 2026-06-01] [--actor user:<uuid>]
                   [--event secret.used] [--limit 100] [--json]
agents audit export  [--since 2026-06-01] [--format jsonl|csv]      # для SIEM
```

</details>

---

## REST API (standalone, no PM layer)

> **Superseded by ADR-002.** The REST API below uses old terminology. See `docs/adr/002-minimal-cli-surface.md` for the current API design. Key changes: `/runs` → `/tasks` + `/sessions`, step-bound approvals → `/approvals`, `/workflows` CRUD removed from P0.

<details>
<summary>Original REST API (historical)</summary>

```
# Service
GET    /healthz                                  # health check
GET    /readyz                                   # readiness
GET    /api/v1/version                           # version info

# Runs
POST   /api/v1/runs                              # создать и запустить run
GET    /api/v1/runs                              # список run с фильтрами
GET    /api/v1/runs/{run_id}                     # детали run со статусом шагов
POST   /api/v1/runs/{run_id}/cancel
POST   /api/v1/runs/{run_id}/retry               # retry шага или всего run
GET    /api/v1/runs/{run_id}/steps               # шаги run
POST   /api/v1/runs/{run_id}/steps/{step_id}/approve
POST   /api/v1/runs/{run_id}/steps/{step_id}/reject

# Sessions & Logs
GET    /api/v1/runs/{run_id}/sessions            # сессии run
GET    /api/v1/sessions/{session_id}
GET    /api/v1/sessions/{session_id}/logs        # SSE или text/plain (plain: ?follow=true)
WS     /api/v1/sessions/{session_id}/tty         # WebSocket TTY attach
POST   /api/v1/sessions/{session_id}/kill

# Secrets (values NEVER returned after creation)
POST   /api/v1/secrets
GET    /api/v1/secrets                           # список + metadata, без значений
GET    /api/v1/secrets/{secret_id}               # metadata
PUT    /api/v1/secrets/{secret_id}               # rotate value
DELETE /api/v1/secrets/{secret_id}
PUT    /api/v1/secrets/{secret_id}/policy        # update allowed_roles/runners

# Runners
GET    /api/v1/runners
GET    /api/v1/runners/{runner_name}
POST   /api/v1/runners/{runner_name}/test        # dry-run test

# Workflows
GET    /api/v1/workflows
POST   /api/v1/workflows
GET    /api/v1/workflows/{workflow_id}
PUT    /api/v1/workflows/{workflow_id}
GET    /api/v1/workflows/{workflow_id}/versions
POST   /api/v1/workflows/validate                # dry-run validation

# Artifacts
GET    /api/v1/runs/{run_id}/artifacts
GET    /api/v1/artifacts/{artifact_id}/download

# Audit
GET    /api/v1/audit                             # audit events с фильтрацией

# Events (SSE stream)
GET    /api/v1/events                            # SSE: run/step/audit события
```

### Log Streaming Protocol (SSE)

```
GET /api/v1/sessions/{session_id}/logs?follow=true
Accept: text/event-stream

data: {"seq":1,"ts":"2026-06-06T14:00:01Z","src":"stdout","line":"Starting agent..."}
data: {"seq":2,"ts":"2026-06-06T14:00:02Z","src":"stdout","line":"Reading task file..."}
data: {"seq":3,"ts":"2026-06-06T14:00:05Z","src":"stdout","line":"[REDACTED]"}

event: session_completed
data: {"session_id":"sess-xxx","exit_code":0,"duration_ms":45231}
```

</details>

---

## Runner Interface (Go)

> **Note:** The runner interface contract remains valid. Field names in `StartRequest` (RunID, StepID) should be updated to match ADR-002 terminology (TaskID, SessionID). The `Session` struct here refers to the low-level runtime instance — in ADR-002 this is called `Process` internally.

Все runner adapters реализуют этот интерфейс:

```go
// Runner — абстракция запуска agent/command сессии.
// Каждый adapter (shell, tmux, docker, scion, k8s) реализует Runner.
type Runner interface {
    // Type возвращает уникальный идентификатор типа адаптера
    Type() RunnerType

    // Capabilities возвращает что поддерживает этот runner
    Capabilities() RunnerCapabilities

    // Start создаёт и запускает сессию для шага run
    Start(ctx context.Context, req *StartRequest) (*Session, error)

    // Status проверяет текущий статус сессии
    Status(ctx context.Context, sessionID string) (*SessionStatus, error)

    // Logs возвращает reader для логов сессии
    // follow=true: blocking stream; follow=false: completed log snapshot
    Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error)

    // Cancel завершает сессию. signal: SIGTERM | SIGKILL
    Cancel(ctx context.Context, sessionID string, signal string) error

    // Attach возвращает TTY connection для интерактивных сессий.
    // Возвращает ErrTTYNotSupported если Capabilities.SupportsTTY == false
    Attach(ctx context.Context, sessionID string) (TTYConn, error)

    // Cleanup удаляет ресурсы сессии (containers, worktrees, temp files)
    Cleanup(ctx context.Context, sessionID string) error
}

type RunnerType string

const (
    RunnerTypeShell      RunnerType = "shell"
    RunnerTypeTmux       RunnerType = "tmux"
    RunnerTypeDocker     RunnerType = "docker"
    RunnerTypeScion      RunnerType = "scion"
    RunnerTypeKubernetes RunnerType = "kubernetes"
)

type RunnerCapabilities struct {
    SupportsTTY         bool  // поддерживает PTY attach/detach
    SupportsWorktree    bool  // создаёт изолированный git worktree
    SupportsPortForward bool  // поддерживает port forwarding (K8s)
    SupportsReplay      bool  // записывает и может воспроизвести сессию
    MaxConcurrent       int   // 0 = unlimited
}

type StartRequest struct {
    SessionID   string
    RunID       string
    StepID      string
    WorkspaceID string
    ProjectID   string

    // Команда или образ для запуска
    Command     []string
    Image       string          // для docker/k8s
    WorktreeRef string          // путь к git worktree (если создан оркестратором)

    // Secrets инжектируются оркестратором ДО вызова Start
    // Runner получает уже разрешённые env vars с замаскированными значениями
    Env         map[string]string

    // Mounts для docker/k8s
    Mounts      []Mount

    // Resource limits
    Timeout     time.Duration
    CPULimit    string
    MemoryLimit string

    // Log storage
    LogPath     string
}

type Session struct {
    ID          string
    RunnerType  RunnerType
    Status      SessionStatus
    PID         int            // для shell/tmux
    ContainerID string         // для docker
    PodName     string         // для k8s
    StartedAt   time.Time
    LogPath     string
}

type TTYConn interface {
    Read(p []byte) (n int, err error)    // stdout/stderr → клиент
    Write(p []byte) (n int, err error)   // клиент → stdin
    Resize(cols, rows uint16) error
    Close() error
}
```

---

## Execution Workflow YAML Format

Workflow определяется в execution service (не в PM layer). PM layer ссылается на workflow по ID.

```yaml
id: coding-agent
version: "3"
name: "AI Coding Agent Workflow"
description: "Full lifecycle coding task with worktree isolation and review gate"

# Настройки retry по умолчанию для всех шагов (можно переопределить per-step)
defaults:
  retry:
    max_attempts: 2
    backoff: exponential      # linear | exponential | constant
    initial_delay_seconds: 60
    max_delay_seconds: 600
    retry_on:
      exit_codes: [1, 130]    # 130 = SIGINT
    never_retry_on:
      exit_codes: [5]         # custom permanent failure code

steps:
  - id: setup-worktree
    type: command
    runner_ref: shell
    command: |
      git worktree add "{{worktree_path}}" -b "{{branch}}"
      echo "Worktree created at {{worktree_path}}"
    on_failure: abort          # abort | continue | skip_to:<step_id>

  - id: run-agent
    type: agent_session
    runner_ref: docker-claude
    depends_on: [setup-worktree]
    timeout_seconds: 3600
    env:
      TASK_FILE: "{{task_file}}"
      WORKTREE_PATH: "{{worktree_path}}"
      BRANCH: "{{branch}}"
    secrets:
      - ref: "secret://workspace/GH_TOKEN"
        env_name: GITHUB_TOKEN
      - ref: "secret://project/ANTHROPIC_KEY"
        env_name: ANTHROPIC_API_KEY
    retry:
      max_attempts: 3
    artifacts:
      - path: "{{worktree_path}}/agent-summary.md"
        name: agent-summary
        on: [succeeded, failed]   # собирать даже при ошибке

  - id: run-tests
    type: command
    runner_ref: docker-test
    depends_on: [run-agent]
    command: "cd {{worktree_path}} && make test"
    timeout_seconds: 600

  - id: wait-review
    type: approval
    depends_on: [run-tests]
    message: |
      Агент завершил работу. Проверьте результаты и подтвердите готовность к merge.
    timeout_hours: 48
    on_timeout: reject          # reject | auto_approve
    # approvers опциональны; если не заданы — любой авторизованный пользователь
    # approvers:
    #   - role: tech_lead

  - id: cleanup
    type: command
    runner_ref: shell
    depends_on: [wait-review, run-tests]   # depends_on с run_on: always
    run_on: [succeeded, failed, rejected]  # всегда выполняется
    command: |
      git worktree remove "{{worktree_path}}" --force || true
      git branch -d "{{branch}}" || true

# Шаблонные переменные, доступные во всех шагах:
# {{run_id}}, {{task_ref}}, {{workspace_id}}, {{project_id}}
# {{worktree_path}}, {{branch}}, {{task_file}}, {{session_id}}
# {{input.<key>}} — inputs переданные при создании run
```

---

## Secret Injection Protocol

1. Секреты хранятся зашифрованными (AES-256-GCM) в SQLite vault. Мастер-ключ: из keyfile (local mode) или KMS (server mode).
2. Workflow steps ссылаются на секреты через `secret://scope/name` URI.
3. При старте сессии: execution service разрешает SecretRef → получает plaintext → проверяет policy (allowed_runners, allowed_workflows, workspace/project scope) → передаёт runner через `StartRequest.Env` как `EXEC_SECRET_<NAME>`.
4. Log redactor регистрирует plaintext значения для данной сессии → маскирует их в реальном времени через Aho-Corasick automaton.
5. После завершения сессии: Runner.Cleanup() удаляет temp files. Redactor values garbage-collected.
6. Секреты **НИКОГДА** не возвращаются через API после создания. Только metadata.
7. AuditEvent записывается: `secret.injected` с полями `{secret_id, run_id, step_id, runner_name}`, без plaintext.

---

## TTY Proxy Protocol (WebSocket)

```
Клиент: GET /api/v1/sessions/{id}/tty?token=<short-lived-token>  → Upgrade → agents-tty-v1

Control frames (JSON text):
  {"type":"resize","cols":120,"rows":40}
  {"type":"detach"}                              # отключиться, сессия живёт
  {"type":"kill","signal":"SIGTERM"}
  {"type":"ping"}

Data frames (binary, opcode 0x2):
  <raw stdin/stdout bytes с ANSI escape codes>

System frames (JSON text):
  {"type":"session_info","term":"xterm-256color","cols":120,"rows":40,"run_id":"..."}
  {"type":"system","event":"exited","exit_code":0}
  {"type":"system","event":"redacted","count":3}  # сколько значений замаскировано

Reconnection:
  ?reconnect=true&reconnect_token=rt_xxx
  → сервер переигрывает буферизованный вывод (последние 60s)
  → затем переключается в live-режим

Token lifecycle:
  - Генерируется через gRPC GetSessionTTYToken() с TTL 60 секунд
  - Single-use токен
  - Привязан к session_id + caller identity
```

---

## Integration With OpenASE (PM Layer)

> **Superseded by ADR-002.** The gRPC service, webhook payloads, and entity mapping below use old terminology (Run/Step). The integration contract (separate execution service, gRPC+webhooks, mTLS) remains valid. Update entity names per ADR-002: `StartRun` → `StartSession`, `ApproveStep` → `ApproveApproval`, etc.

<details>
<summary>Original integration design (historical)</summary>

### Why Not OpenASE Machine Model

OpenASE имеет "Machine" модель (agents execute on registered machines via WebSocket). Execution Service **не должен регистрироваться как Machine** в OpenASE по следующим причинам:

- Machine в OpenASE = dumb execution host, не смарт-сервис с secret vault и approvals
- OpenASE Machine model не поддерживает run lifecycle, approval gates, log redaction
- Machine WebSocket API предназначен для direct CLI execution, не для DAG workflow
- Mixing domains создаёт coupling: смена PM layer потребует переписать execution service

Правильная интеграция: **gRPC + Webhooks** с чистым API-контрактом.

### Communication Architecture

```
OpenASE (Go/Svelte/Postgres/ent)          Execution Service (Go/SQLite)
────────────────────────────────────      ──────────────────────────────
┌──────────────────────────────┐          ┌──────────────────────────────┐
│  Ticket UI                    │  gRPC    │  Run API                     │
│  (показывает run status,     │─────────►│  Session API                 │
│   logs link, artifacts,      │          │  Secret API                  │
│   terminal iframe)           │◄─────────│  Audit API                   │
│                              │ Webhooks │                              │
│  Workflow Editor             │  gRPC    │  Workflow Registry           │
│  (пушит DAG в exec service)  │─────────►│  (хранит executable DAG)    │
│                              │          │                              │
│  Agent Config                │  gRPC    │  Runner Registry             │
│  (runner_ref → runner name)  │─────────►│  (хранит adapter configs)    │
│                              │          │                              │
│  Secret Management UI        │  gRPC    │  Secret Vault                │
│  (name, scope, policy UI)    │─────────►│  (encrypted values)          │
│                              │          │                              │
│  Terminal Panel               │  WS/TTY  │  PTY Manager                 │
│  (xterm.js iframe)           │◄────────│  (tmux/docker/stdio sessions)│
└──────────────────────────────┘          └──────────────────────────────┘
```

### gRPC Services (Execution Service реализует)

```protobuf
service ExecutionService {
  // ─── Runs ─────────────────────────────────────────────────
  rpc StartRun(StartRunRequest) returns (Run);
  rpc GetRun(GetRunRequest) returns (Run);
  rpc ListRuns(ListRunsRequest) returns (ListRunsResponse);
  rpc CancelRun(CancelRunRequest) returns (Run);
  rpc RetryRun(RetryRunRequest) returns (Run);

  // ─── Approval Gates ───────────────────────────────────────
  rpc ApproveStep(ApproveStepRequest) returns (Run);
  rpc RejectStep(RejectStepRequest) returns (Run);
  rpc GetPendingApprovals(GetPendingApprovalsRequest) returns (GetPendingApprovalsResponse);

  // ─── Sessions & Logs ──────────────────────────────────────
  rpc ListSessions(ListSessionsRequest) returns (ListSessionsResponse);
  rpc GetSessionLogs(GetSessionLogsRequest) returns (stream LogLine);  // server streaming
  rpc GetSessionTTYToken(GetSessionTTYTokenRequest) returns (TTYToken); // short-lived, single-use

  // ─── Artifacts ────────────────────────────────────────────
  rpc ListArtifacts(ListArtifactsRequest) returns (ListArtifactsResponse);
  rpc GetArtifact(GetArtifactRequest) returns (stream ArtifactChunk); // server streaming

  // ─── Audit ────────────────────────────────────────────────
  rpc ListAuditEvents(ListAuditEventsRequest) returns (ListAuditEventsResponse);
  rpc ExportAuditEvents(ExportAuditEventsRequest) returns (stream AuditEvent);

  // ─── Workflow Sync ────────────────────────────────────────
  rpc PushWorkflow(PushWorkflowRequest) returns (WorkflowVersion);
  rpc ListWorkflows(ListWorkflowsRequest) returns (ListWorkflowsResponse);

  // ─── Webhook Registration ─────────────────────────────────
  rpc RegisterWebhook(RegisterWebhookRequest) returns (RegisterWebhookResponse);
  rpc DeregisterWebhook(DeregisterWebhookRequest) returns (google.protobuf.Empty);

  // ─── Secret Metadata ──────────────────────────────────────
  // PM layer может создавать/удалять секреты, но НЕ читать значения
  rpc CreateSecretMetadata(CreateSecretMetadataRequest) returns (SecretMetadata);
  rpc ListSecretMetadata(ListSecretMetadataRequest) returns (ListSecretMetadataResponse);
  rpc DeleteSecret(DeleteSecretRequest) returns (google.protobuf.Empty);
}

message StartRunRequest {
  string ticket_uuid       = 1;  // FK → OpenASE Ticket UUID
  string workflow_id       = 2;
  string workflow_version  = 3;  // "" = latest
  string workspace_id      = 4;  // FK → OpenASE Org UUID
  string project_id        = 5;  // FK → OpenASE Project UUID
  string initiated_by      = 6;  // FK → OpenASE User UUID
  map<string, string> inputs = 7;
}

message ApproveStepRequest {
  string run_id         = 1;
  string step_id        = 2;
  string approved_by    = 3;  // FK → OpenASE User UUID
  string comment        = 4;
}

message RejectStepRequest {
  string run_id         = 1;
  string step_id        = 2;
  string rejected_by    = 3;
  string reason         = 4;  // required
}
```

### Service Authentication (gRPC)

OpenASE → Execution Service: **mTLS** (mutual TLS) + per-request metadata headers:

```
grpc-metadata-org-id: <workspace_uuid>
grpc-metadata-project-id: <project_uuid>
grpc-metadata-user-id: <user_uuid>
grpc-metadata-user-roles: tech_lead,editor
```

Execution Service использует metadata для secret policy validation и audit events. Не доверяет только mTLS без metadata.

### Webhook Callbacks (Execution Service → OpenASE)

OpenASE регистрирует webhook URL; Execution Service вызывает его при изменениях:

```
POST https://openase/api/webhooks/execution
Authorization: Bearer <jwt-signed-by-exec-service-private-key>
Content-Type: application/json

{
  "event": "run.status_changed",
  "run_uuid": "0192f8a0-...",
  "ticket_uuid": "0192f8a0-...",      # null если standalone run
  "workspace_id": "org-uuid",
  "project_id": "proj-uuid",
  "status": "running",                # queued | running | waiting_approval | succeeded | failed | cancelled | rejected
  "step_id": "run-agent",             # текущий шаг
  "timestamp": "2026-06-06T14:00:05Z"
}

{
  "event": "approval.requested",
  "run_uuid": "...",
  "ticket_uuid": "...",
  "step_id": "wait-review",
  "message": "Агент завершил работу...",
  "timeout_at": "2026-06-08T14:00:00Z",
  "timestamp": "2026-06-06T14:00:00Z"
}

{
  "event": "run.completed",
  "run_uuid": "...",
  "ticket_uuid": "...",
  "status": "succeeded",
  "artifacts": [{"id": "art-001", "name": "agent-summary", "download_url": "..."}],
  "timestamp": "2026-06-06T14:45:00Z"
}
```

Webhook JWT подписан private key execution service (OpenASE верифицирует через `/.well-known/exec-service-jwks`).

### Entity Mapping (Foreign Keys)

| OpenASE Entity | Execution Entity | FK Direction | Notes |
|---|---|---|---|
| Organization (UUID) | Run.WorkspaceID | Run хранит внешний ref | Execution service не owns Organization |
| Project (UUID) | Run.ProjectID | Run хранит внешний ref | Execution service не owns Project |
| Ticket (UUID) | Run.TicketRef | Run хранит FK → Ticket | nullable (standalone run не имеет ticket) |
| Workflow (UUID + Version) | WorkflowVersion.PMRef | Execution Workflow хранит source ref | PM layer может push workflow через PushWorkflow |
| User (UUID) | AuditEvent.Actor / Run.InitiatedBy | UUID как actor ref | Execution service не owns User |
| Agent Profile (string) | Runner.RunnerName | Строковое соответствие | По соглашению именования |
| Secret (UUID in OpenASE UI) | Secret.ExternalRef | Двусторонняя ссылка | PM layer показывает metadata, exec service хранит значение |

### Key Integration Scenarios

**Создание run из ticket page:**

1. User нажимает "Start AI Run" на ticket page в OpenASE
2. OpenASE вызывает `ExecutionService.StartRun(ticket_uuid, workflow_id, workspace_id, project_id, user_id)`
3. Execution Service: создаёт Run → создаёт worktree → запускает runner → возвращает `{run_uuid, status: queued}`
4. Execution Service → webhook `run.status_changed` (queued → running) при переходе статуса
5. OpenASE обновляет ticket page: статус run, активный шаг, ссылка на логи

**Терминал агента в iframe:**

1. OpenASE UI: `<iframe src="http://exec:9191/terminal?session=xxx&token=yyy">`
2. Execution Service отдаёт HTML с xterm.js, который подключается к WebSocket `/api/v1/sessions/{id}/tty`
3. Token генерируется через `GetSessionTTYToken()` с TTL 60s, single-use

**Approval gate:**

1. Workflow достигает `type: approval` шага
2. Execution Service: run status → `waiting_approval`
3. Execution Service → webhook `approval.requested` → OpenASE
4. OpenASE: ticket page показывает approval prompt с `approve/reject` кнопками
5. User нажимает Approve с комментарием
6. OpenASE → `ExecutionService.ApproveStep(run_uuid, step_id, user_uuid, comment)`
7. Run продолжается; AuditEvent записывается

**Standalone run (без PM layer):**

```bash
# Запустить workflow без PM layer
agents run create --workflow coding-agent \
  --runner docker-claude \
  --input "task_description=Add JWT auth" \
  --wait

# Следить за логами
agents session logs RUN-abc-sess-1 --follow

# Подтвердить approval gate
agents run approve RUN-abc --step wait-review   --comment "Looks good"
```

</details>

---

## Workspace/Project Scoping

Execution service не owns workspace/project entities — он использует UUID как внешние ссылки:

```
Secret scope resolution:
  1. Проверить secret://run/<name>   → только этот run
  2. Проверить secret://project/<name> → этот project
  3. Проверить secret://workspace/<name> → этот workspace
  4. Проверить secret://global/<name>  → global (только для service accounts)

Runner scope:
  - global runners: доступны всем workspace
  - workspace runners: только для конкретного workspace
  - project runners: только для конкретного project

Audit scope:
  - Все AuditEvent содержат workspace_id + project_id
  - Запросы к /api/v1/audit фильтруются по workspace_id
  - Execution service НИКОГДА не смешивает данные разных workspace
```

Для local mode (одиночный пользователь): default workspace = `local`, project = `default`. Upgrade path: добавить реальные workspace_id без изменения схемы.

---

## Retry Policy Model

```go
type RetryPolicy struct {
    MaxAttempts         int           // max total attempts (1 = no retry)
    Backoff             BackoffType   // linear | exponential | constant
    InitialDelaySeconds int
    MaxDelaySeconds     int
    Multiplier          float64       // для exponential (default: 2.0)
    RetryOnExitCodes    []int         // nil = retry on any non-zero
    NeverRetryOnCodes   []int         // overrides RetryOnExitCodes
    RetryOnPatterns     []string      // regex patterns в stderr/stdout
}

type BackoffType string

const (
    BackoffLinear      BackoffType = "linear"
    BackoffExponential BackoffType = "exponential"
    BackoffConstant    BackoffType = "constant"
)

// Вычисление задержки для attempt N (0-indexed):
// linear:      delay = initial_delay * (attempt + 1)
// exponential: delay = min(initial_delay * multiplier^attempt, max_delay)
// constant:    delay = initial_delay
```

Retry strategy in ADR-002 applies at the **AgentSession** level, not to workflow steps. `agents session retry` создаёт новый AgentSession для того же Task.

---

## Delivery Phases

### Phase 1: Execution MVP (8–12 weeks)

Собственный execution service с:

- `Run` lifecycle: queued → running → waiting_approval → succeeded/failed/cancelled/rejected
- `Session` management: start, watch PID, kill, retry с RetryPolicy
- `Runner` adapters: CLI/shell (прямой вызов), tmux (detach-safe), Docker
- `Runner` interface полностью реализован для всех трёх адаптеров
- `Secret` vault: AES-256-GCM шифрование, injection через env vars, log redaction
- `Audit` events: append-only JSONL log, все lifecycle events
- `Workflow` execution: DAG steps, depends_on, run_on, approval gates, retry policies
- `Worktree` creation/cleanup: git worktree add/remove, symlink/copy deps
- `CLI` полный: `agents task`, `agents session`, `agents approvals`, `agents run`, `agents serve` (см. ADR-002)
- `REST API` полный по спецификации ADR-002
- `Log streaming` SSE protocol
- `TTY proxy`: xterm.js WebSocket для tmux и docker runner
- `Workspace/project scoping` в all entities

### Phase 2: Integration Adapters (4–6 weeks)

- Scion runner adapter через `scion start` как process executor (reference: Scion CLI)
- Kubernetes runner adapter
- Изучить Dagu `harness` executor для mapping флагов AI coding agents
- Изучить Dagu retry/scheduling model для hardening execution engine
- Изучить Scion worktree strategy для hardening worktree изоляции

### Phase 3: OpenASE Integration (вместе с PM-layer spike)

- gRPC service полностью реализован: `StartRun`, `ApproveStep`, `RejectStep`, `GetRun`, `ListRuns`, `CancelRun`, `GetSessionLogs`, `GetSessionTTYToken`
- Webhook callbacks: `run.status_changed`, `approval.requested`, `run.completed`
- Terminal iframe embedding: TTY token-based auth
- mTLS + metadata headers для service-to-service auth
- Webhook JWT signing + JWKS endpoint

### Phase 4: MCP Gateway + Enterprise (P2)

- MCP gateway для project-scoped MCP servers (reference: SwarmClaw, Dagu MCP patterns)
- AI provider proxy (OpenAI-compatible endpoint)
- Enterprise IAM (OIDC/RBAC/LDAP)
- External secret backends (Vault, AWS SSM, GCP Secret Manager)
- Audit export (SIEM/OTLP)
- Kubernetes runner

---

## Follow-Up Actions

| Action | Owner | Priority |
|---|---|---|
| Implement Phase 1 execution service MVP | Backend Engineer | P0 |
| Определить exact Go interface для `Runner` adapter (согласно spec выше) | Solution Architect | P0 |
| Реализовать Secret vault с AES-256-GCM encryption | Backend Engineer | P0 |
| Реализовать TTY WebSocket proxy с xterm.js | Frontend Engineer | P0 |
| Реализовать SSE log streaming protocol | Backend Engineer | P0 |
| Провести spike: Dagu reference study для retry/scheduling/harness | Solution Architect | P1 |
| Провести spike: Scion reference study для worktree isolation + OTEL | Solution Architect | P1 |
| Согласовать Protobuf contract с OpenASE integration team | Solution Architect + PM Layer | P1 |
| Написать интеграционные тесты для Run lifecycle state machine | QA Engineer | P1 |
| Определить mTLS certificate rotation strategy для gRPC | Platform Engineer | P1 |
| Пентест: secret injection + log redaction + TTY auth | Security Engineer | P1 |

---

## Open Questions

| Question | Impact | Decision Needed By |
|---|---|---|
| Должен ли execution service хранить Workflow definitions (master copy) или только их версии при старте run? | Среднее | Phase 1 start |
| Как обрабатывать OpenASE secret (GitHub Credentials) vs. execution service secret vault — один vault или два? | Высокое | Phase 3 start |
| Нужен ли embedded mode (exec service in-process с PM layer) или always separate process? | Высокое | Phase 1 design |
| Какой механизм distributed locking для multi-instance execution service (future)? | Среднее | Phase 4 |
| Поддерживать ли `agents run create` без workflow (ad-hoc command)? | Низкое | Phase 1 |

---

## References

- [Scion GitHub](https://github.com/GoogleCloudPlatform/scion) — multi-agent orchestration testbed, Apache 2.0, Go. Reference для: worktree isolation, agent templates, OTEL telemetry, tmux attach/detach.
- [Dagu GitHub](https://github.com/dagucloud/dagu) — workflow engine with Web UI, GPL-3.0, Go. Reference для: retry policies, scheduling model, DAG parallelism, harness executor patterns.
- [OpenASE GitHub](https://github.com/pacificstudio/openase) — ticket-driven ASE platform, Apache 2.0, Go+Svelte. PM Layer кандидат. Reference для: WebSocket runtime contract, IAM dual-mode, activity stream.
- `plans/001-implementation-plan.md` — consolidated implementation plan replacing the historical init, override and web UI plans
- `PRODUCT_VISION.md` — two-layer architecture strategy
- `PRODUCT_REQUIREMENTS.md` — P0/P1/P2 requirements for execution layer
- `VENDOR_COMPARISON_AND_FORK_OPTIONS.md` — PM-layer vendor comparison, execution-layer separation strategy
