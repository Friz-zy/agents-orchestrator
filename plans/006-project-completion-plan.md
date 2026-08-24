# Project Completion Plan: MVP DoD Closure And Roadmap Execution

Дата: 2026-08-23
Статус: active completion plan (derived from plan 005 §5–§6, §9 and ROADMAP.md)
Исполнение: прямое выполнение оркестратором по явному указанию пользователя
(без сабагентов); роли/уровни указаны для трассируемости компетенций.

## 1. Quality Gate: план/роадмап vs цели

Проверено: README.md, docs/PRODUCT_VISION.md, docs/PRODUCT_REQUIREMENTS.md,
docs/USER_FLOWS.md, plans/005, ROADMAP.md, CHANGELOG.md, Makefile, CI,
bootstrap/cmd/adapters код. Базовый `make ci` — зелёный (проверено запуском).

### Совпадения (подтверждено)

- Фазы 0–4 плана 005 реализованы и соответствуют целям PRD (P0-1…P0-16) и
  vision; CHANGELOG подтверждается структурой кода и зелёным CI.
- Роадмап корректно квалифицирует Phase 5+ как осознанные deferrals.
- Security-требования S-1…S-9 имеют код и тестовое покрытие
  (test/integration/security_regression_test.go).

### Находки гейта

| # | Серьёзность | Находка |
|---|---|---|
| G1 | P0 (functional) | `agents serve --data-dir X` игнорирует флаг: `main.go::extractDataDir` вырезает `--data-dir` до диспетчеризации, но в `runServe` не передаёт значение; bootstrap уходит в `$HOME/.agents/config.yaml`. README документирует ровно этот вызов → нарушены план §7 («README contains only working commands verified in CI») и DoD §9. Воспроизведено на собранном binary. |
| G2 | P0 (evidence) | DoD §9 требует исполнения «documentation's primary flow» в CI против собранного binary. Smoke покрывает только init→validate; поток project→task→session→logs→audit и HTTP API в CI не исполняются (что и скрыло G1). |
| G3 | P1 (test debt) | План §6 требует fuzzing config parsing / path normalization / result-artifact decoding. ROADMAP признаёт «Not yet implemented». |
| G4 | P2 (docs) | Приоритетный конфликт целей: ROADMAP ставит «AI Provider Proxy and MCP Gateway» в High Priority, тогда как PRODUCT_VISION относит provider proxy/MCP gateway к Strategic Non-Goals (deferred), а PRD — к P2 (enterprise). Требуется согласование формулировок. |
| G5 | P3 (cosmetic) | Дрейф меток в usage/version CLI («Phase 3»/«Phase 4»). |

### Оптимизации (принятые решения)

- Порядок High Priority переупорядочен по value/effort: сначала закрытие DoD
  (G1–G3), затем Vault CLI (маленький, разблокирует реальное использование
  секретов), затем Fast Run CLI. Provider Proxy остаётся отдельным эпиком со
  своими delivery gates и не входит в сессию завершения MVP.
- Terminal WebSocket (P1-2): закрыт по ADR-015 — superseded agentapi-surface
  для AI CLI сессий; для shell/tmux — deferral без потребителя (первичная
  причина больше не отсутствие библиотеки, а отсутствие сценария).
- E2E основного потока добавляется как Go integration test (имя содержит
  `Smoke`), а не хрупкий shell-парсинг в Makefile.

## 2. Gap-анализ: что не выполнено

1. G1 — баг `serve --data-dir` (P0).
2. G2 — CI не исполняет задокументированный основной поток и HTTP API.
3. G3 — отсутствуют fuzz-цели.
4. P1-1 Vault CLI — отсутствует (секреты только программно).
5. Fast Run CLI (`agents run`, топ роадмапа) — отсутствует полностью.
6. P1-2 Terminal WebSocket transport — закрыт как superseded/deferral
   (ADR-015); token store сохранён для локального attach.
7. P1-3 external secret backends, P1-4 schedules, P1-5 Docker runner, DAG,
   OIDC/RBAC, PM integration, K8s/Scion, SIEM, browser UI — Phase 5+ deferrals
   вне сессии завершения.

## 3. Пофазный план (каждая фаза: implement → gates → fix → re-gate → commit)

Гейты каждой фазы (обязательны, по порядку):
- **Код-гейт:** self-review diff против acceptance-критериев фазы
  (компетенция: tech-lead-senior; исполняется напрямую).
- **Тест-гейт:** `make ci` полностью зелёный (fmt-check, vet, unit,
  integration, race, schema-check, smoke) + новые тесты фазы.
- **Security-гейт:** прогон security regression suite + ручная проверка новых
  поверхностей (секреты/пути/argv/audit) по чек-листу плана 005 §4
  (компетенция: security-engineer-senior; исполняется напрямую).
Все находки гейтов исправляются до коммита; после исправлений гейты
перезапускаются целиком. Коммит — только после зелёных гейтов.

### Фаза 1 — Целостность MVP (G1+G2)

- Fix: передача data-dir в `runServe` (+ сохранение обеих позиций флага);
  регрессионный CLI-тест `serve --data-dir` с проверкой health/readiness.
- New: `TestSmokePrimaryFlowEndToEnd` в test/integration — собирает binary,
  изолированный HOME/data-dir, исполняет поток README:
  init → config validate → project register → task create → transitions →
  session start (echo) → session logs → audit read → serve health/readiness.
- Acceptance: `agents serve --data-dir X` работает; `make ci` включает
  исполнение основного потока; README-вызовы проходят без изменений.

### Фаза 2 — Fuzz-цели (G3) — выполнена

- Нативные Go fuzz-цели с seed corpus: `FuzzDecodeYAMLStrict` (config v1),
  `FuzzCanonicalLocalURI` (pathcanon), `FuzzRedactKnownSecrets` /
  `FuzzStreamingRedactorChunks` (domain redaction), `FuzzCleanRelative`
  (artifacts allowlist).
- Результаты фаззинга (реальные находки):
  - **Утечка в streaming redactor (исправлена):** одиночный восходящий проход
    с уменьшающимся release-offset в `flush` мог эммитить часть полного
    совпадения как обычный текст (8-байтовый прогон вокруг 4-байтового секрета
    давал 4 подряд байта секрета). `flush` переписан на жадную семантику:
    раннее совпадение → маркер, удержание ≤ keep; corpus-регрессии сохранены в
    testdata/fuzz.
  - **`cleanRelative` принимал пробельный путь** (`" /"` → `" "`): валидация
    перенесена после `filepath.Clean`; регрессионный unit-тест добавлен.
  - Методика верификации redaction-инварианта: маркеры заменяются на
    байт-сентинел, отсутствующий во входных данных, чтобы исключить
    сфабрикованные совпадения на стыках фрагментов.
- Короткие live-fuzz прогоны (-fuzztime) выполняются вручную как часть
  security gate; seed-corpus исполняется в CI как обычные тесты.
- Future hardening (не блокер): минимальная длина секрета на границе vault.Put.

### Фаза 3 — Vault CLI (P1-1) — выполнена

- `ports.SecretVault` расширен методом `List` (только scope+id).
- Application: `SecretManager.PutSecret/RotateSecret/ListSecrets`; rotate
  неизвестной ссылки падает по closed-world принципу; audit события
  `secret.stored` / `secret.rotated` содержат только метаданные ссылок.
- CLI: `agents vault put|rotate --project <id> --id <name>` (значение только
  через stdin, один завершающий \n отрезается), `agents vault list --project`.
  Идентификаторы секретов не могут содержать `:`.
- Хранилище vault переведено на версионированный документ с явным индексом
  ссылок; pre-release bare-map формат читается.
- Тесты: lifecycle + fail-closed rotation + plaintext-не-попадание (application),
  CLI e2e с redaction сессии, perms 0600, audit без plaintext.

### Фаза 4 — Fast Run CLI ядро (топ роадмапа)

Статус выполнения (по частям):
- **4a. Режимы исполнения (ADR-011) — выполнено**: ExecutionMode в snapshot
  (миграция v5), current_worktree с symlink-safe ValidateDir и без
  провижининга/очистки, CLI `session start --mode current|isolated`, тесты
  engine + e2e.
- **4b/5. Команда `agents run` — выполнено**: discovery (longest-prefix,
  tie-break по id), dynamic projects через RegisterProject с аудитом,
  авто-создание задачи (triage→ready→running), конфиг-профили `run.profiles`
  (strict decode + schema regen), запуск только через StartSession; аудит
  `run.resolved`.
- **7. Continuation/HistoryBundle — выполнено (ADR-013)**: `--continue`
  [--global], immutable history_bundles (миграция v7, триггеры insert-only),
  доставка финальным argv-элементом (данные, не код), bounds 16K/64K через
  `history_tail_limit`; e2e с доказательством redaction.
- **8. Per-profile runners — выполнено (ADR-014)**: ports.RunnerResolver,
  bootstrap держит оба локальных раннера, retry/reconcile резолвят по типу
  сессии, profiles[].runner опционален, интерактивный авто-выбор профиля;
  e2e на реальном tmux (async запуск, attach-инструкция, отмена).
- **9. Provider/model ссылки профилей — выполнено**: опциональные
  provider/model в профилях (reference tokens), персистенция в snapshot tool
  metadata и audit run.resolved; Fast Run полностью закрыт по роадмапу.
- Остатков Fast Run нет.
- **11. Container runner (Docker/Podman) — выполнено (ADR-016)**: внешний
  CLI-режим без SDK-зависимостей; один bind-mount каталога сессии;
  секреты через 0600 --env-file; отмена/реконсиляция по имени контейнера
  (RunnerSession); lifecycle-тесты со skip-probe для sandbox-сред.
- **12. Provider Proxy epic — Stage 5.0 выполнен (ADR-017)**: порты
  Discovery/Invoker/StreamingInvoker/CredentialResolver/RoutingPolicy/
  UsageAccounting/SessionRecords; таксономия ProxyTerminalError +
  ProxyUsageRecord с инвариантами в домене; строгий config-блок
  provider_proxy без credential-полей (plaintext отвергается декодером,
  тест); threat model кратко в ADR-017 (полное обновление ADR-008 перед
  5.2).
- **15. Proxy Stage 5.2 — выполнен**: /v1/models + /v1/chat/completions
  (non-streaming) на Bearer `agentsk_`-ключах (verifier-only, plaintext один
  раз), скоуп по алиасам/прямым парам, rate limit per-key, OpenAI error
  envelopes; совместимость-цель — клиенты opencode/kilocode через base_url
  override; streaming → 501 до 5.3.
- **16. Proxy Stage 5.3 — выполнен**: SSE-стриминг (канонические чанки +
  interrupted-stream контракт), append-only proxy_usage (миграция v9),
  бюджеты budget_nano с pre-dispatch проверкой; ceilings задокументированы
  (pricing-каталоги и provider-side квоты — следующие шаги).
- **17. Proxy Stage 5.4 — выполнен**: opt-in retention с redaction
  dispatch-креденшелов (миграция v10), /v1/usage + admin usage view +
  `agents proxy usage`, opt-in Prometheus /metrics с bounded labels,
  docs/RUNBOOKS.md.
- **18. Proxy Stage 5.5 — выполнен**: статический allowlist реестр MCP
  серверов (project-scoped), stdlib JSON-RPC клиент stdio/http, явные
  capability-декларации с фильтрацией на выдаче и положительным
  инструментовским allowlist на вызовах; аудит + метрики + rate limit как у
  моделей; CLI `agents proxy mcp list`. **Эпик AI Provider Proxy & MCP
  Gateway завершён полностью.**
- **19. Phase 5.3 follow-ups — выполнены**: pricing каталог OpenRouter
  (nano-USD, short-name match, snapshot retention при сбое refresh),
  атомарные резервы бюджета (миграция v11), provider-side квоты
  (tokens/min + concurrency semaphore), circuit breakers + admin health
  view. Осталось из категории 2: OIDC/device-flow движок — спецификация Фазы 20
  ниже; динамическая загрузка MCP плагинов остаётся вне скоупа по threat
  model (решение зафиксировано: runtime-регистрация через admin API возможна
  позже, скачиваемые плагины — никогда без отдельного ревью).
- **20. OAuth engine (спецификация для следующей фазы)**: config-driven
  profiles {grant: device|code_local_callback, auth_url, token_url,
  client_id, scopes}; refresh tokens ТОЛЬКО как SecretRef namespace
  "oauth:<provider>"; автопродление при upstream_auth c одним retry того же
  кандидата; статусы active/expired/refresh_required в providers view;
  конформанс против фейкового IdP (pending→approved→refresh). Конкретные
  client_id/endpoints Codex и Claude Code вносит оператор из документации
  вендора — хардкод чужих внутренних client_id недопустим.
- **20. OAuth engine + any-provider — выполнен** (см. выше); статусы и
  автопродление доступны через CLI и admin view.: device-flow + code/PKCE (loopback
  listener), токены только в vault namespace "oauth:<profile>", автопродление
  при 401 с одним retry, статусы active/login_required/unknown, CLI
  `agents proxy oauth status|login`, конформанс против фейкового IdP
  (pending→approved→refresh с ротацией).
- **21. Any-provider model support — выполнен**: `providers[].kind`
  шаблоны (openai/openrouter/groq/together/deepseek/mistral/xai/ollama/vllm)
  с дефолтными base URL, N инстансов на kind с независимыми креденшелами,
  живой discovery /models per provider (admin endpoint), архитектурный
  референс — таблицы провайдеров opencode/KiloCode.
- Остальной роадмап (schedules, external backends, DAG, RBAC/OIDC, PM
  integration, K8s/Scion, SIEM, browser UI) требует внешних сервисов либо
  отдельных продуктовых решений — остаётся deferred по ROADMAP. 5.1 provider
  registry+credentials, 5.2 client API+keys, 5.3 routing/accounting,
  5.4 records/metrics, 5.5 MCP gateway.
- **14. Proxy Stage 5.1 — выполнен**: ветка stage51-openaicompat-wip слита;
  openaicompat адаптер (invoke/SSE/models, sanitized классификация, size
  bounds) + provider registry (статусы креденшелов configured/unresolvable/
  disabled, аудит регистрации без секретов, dispatch-resolve через vault);
  CLI `agents proxy providers`; e2e с no-secret-leak проверками.
- **13. Build-vs-adopt ресерч прокси — выполнен (ADR-018)**: проверены
  лицензии/языки/популярность litellm, new-api, one-api, portkey gateway,
  glide по GitHub API и LICENSE-файлам; решение — продолжать staged build
  (инварианты vault/audit/redaction/embedded не покрываются готовыми),
  sidecar допускается позже только как экспериментальный upstream с
  digest-pinned образом. Stage 5.1 код сохранён в ветке
  `stage51-openaicompat-wip` и возобновляется следующей фазой.

### Фаза 6 — CLI Agent Adapter через coder/agentapi — выполнена

Реализация: внешние процессы (`agentapi server --port N --type T -- <argv>`)
через shell runner; порт из loopback-пула; версия пинируется в профиле и
попадает в snapshot tool metadata (миграция v6) и audit; redaction всего
вывода агента; e2e с фейковым agentapi-скриптом (успех+redaction+cancel).
ADR-012 фиксирует границы. Встраивание библиотеки — только после отдельного
capability review.

Исторический контекст плана: https://github.com/coder/agentapi (Go, MIT). HTTP API поверх PTY
для Claude Code, Codex, Gemini CLI, Aider, Goose, Amp, Cursor CLI и др.;
endpoint'ы GET /messages, POST /message, GET /status, GET /events (SSE);
по умолчанию слушает loopback с host-allowlist.

Режим интеграции (выбран): внешний процесс. Сессия запускает
`agentapi server --type=<agent> -- <argv агента>` через существующий shell
runner (argv-only, allowlist окружения, process-group cancel). Встраивание
agentapi как Go-библиотеки не выполняется до отдельного capability review.

Обязательные границы безопасности (план 005 §4.1 — threat-model update):
- Только loopback bind; случайный порт; порт/пид фиксируются в snapshot/audit,
  не в логах как секреты.
- Весь вывод агента проходит через пер-session streaming redactor до
  persistence/display; секреты из окружения не должны появляться ни в
  /messages-снимках, которые попадают в наши логи.
  Уточнение (ADR-015): при реальном agentapi разговор персистится на его
  loopback-поверхности; наш store получает process-level вывод и применяет
  redaction ко всему, что через него транзитирует.
- Approval gate продолжает блокировать spawn защищённых сессий; agentapi не
  получает права одобрять/расширять scope.
- Версия agentapi пинируется в конфигурации профиля и записывается в
  execution snapshot (воспроизводимость и аудит инструмента).

Acceptance: профиль `cli_agent` в config v1 (additive); e2e-тест с фейковым
агентом (echo-скрипт вместо реального AI CLI) доказывает: запуск через
runner, redaction, cancel process group, reconcile, audit. Реальные AI CLIs
в тестах не используются.

## 4. Явные границы этой сессии

- AI Provider Proxy / MCP Gateway (Phase 5 epic) — вне сессии; требует
  собственных ADR/threat-model/conformance gates из ROADMAP §Delivery gates.
- Terminal WebSocket — закрыт (ADR-015); external secret backends,
  Docker/K8s/Scion, schedules,
  RBAC/OIDC, browser UI, SIEM — остаются deferred с обоснованием.
