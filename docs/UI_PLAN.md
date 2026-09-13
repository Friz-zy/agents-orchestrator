# UI Plan — htmx Web Console And VS Code Extension Analysis (Phase 24)

Дата: 2026-08-25
Ограничение от владельца продукта: **не использовать npm/js-экосистему** —
никаких сборщиков, пакетных менеджеров и исполняемых скриптов. Допустимый
путь для веба: server-rendered HTML из `agents serve` + **htmx** как один
статический `.js` файл, зак vendored в репозиторий (MIT, ~14 KB gzip) при
реализации; до этого момента UI остаётся планом.

## 1. Референс: что берём из KiloCode extension (анализ экранов)

KiloCode (форк Roo/Cline) ценен не кодом (VS Code/TS — вне нашего ограничения),
а проверенными экранами. Маппинг на наши сущности:

| Экран KiloCode | Наш аналог / источник данных | Статус API |
|---|---|---|
| Provider profiles (N аккаунтов, ключи, base URL override) | `providers[]` + kind/oauth_profile; CLI/admin view готов | ✅ есть |
| Chat panel (стрим ответов модели) | `/v1/chat/completions` SSE (Stage 5.3) | ✅ есть |
| Task timeline (история шагов агента) | sessions + logs + audit trail по correlation id | ⚠️ нужен агрегирующий view |
| Auto-approve settings | approval gates + policy config | ✅ есть |
| Checkpoints (снапшоты состояния задачи) | worktree snapshots/retry predecessor | ⚠️ частично |
| Cost/usage per task | proxy_usage + budgets (5.3) | ✅ есть |
| MCP marketplace/включение серверов | mcp_servers allowlist (5.5) | ✅ есть |

Вывод: все данные уже торчат через API/store; UI — чистая презентация.

## 2. Минимальный веб-консольный план (htmx, без сборки)

Архитектура: `agents serve` раздаёт server-rendered страницы; интерактив —
точечные hx-get/hx-post свопы фрагментов. Ноль JS-инфраструктуры.

Экраны MVP (по возрастанию):
1. **Dashboard**: счётчики сессий по статусам, последние сессии/задачи,
   pending approvals (hx-poll каждые 2с на список).
2. **Session detail**: метаданные + логи через SSE-эндпоинт
   (`logs/stream` уже есть) в `<pre>`, кнопки cancel/approve
   (hx-post → redirect back).
3. **Proxy**: providers health (admin/providers), usage таблица,
   /metrics iframe/link.
4. **Vault/MCP read-only списки** (без секретов).

Эндпоинты: переиспользуем существующие JSON (htmx умеет вставлять фрагменты
через hx-select) ЛБО добавляем 4–6 HTML-фрагментных хендлеров рядом —
механика та же, шаблоны html/template в бинарнике.
Оценка: экраны 1–3 ≈ 2–3 дня, включая vendoring htmx и тесты хендлеров.

Явно НЕ в этой стадии: редактирование конфига из UI, исполнение произвольных
команд, anything про npm.

## 3. VS Code extension — план минимальной реализации

Нормативный отдельный план: `docs/VS_CODE_EXTENSION_PLAN.md`. Extension живёт в
отдельном репозитории `agents-orchestrator-vscode`; `package.json`, lockfile,
CI и VSIX не добавляются в этот Go-репозиторий и его CI. Минимальные экраны по
тому же маппингу:

1. Tree view: Projects → Tasks → Sessions (иконки статусов), команды:
   Cancel session, Approve gate.
2. Session log channel: canonical resumable SSE → OutputChannel после фиксации
   cursor/resume-контракта; до этого допустим bounded JSON polling.
3. «Run here»: server-side fast-run discovery по workspace folder через
   отдельный versioned endpoint (после auth/API gate); не использовать
   `agentsk_` provider key как control-plane credential.
4. Status bar: pending approvals count + provider breaker state.

Предыдущая оценка была предварительной и больше не считается планом запуска.
Реализацию блокируют control-plane AuthN/AuthZ, compatibility handshake,
актуальный OpenAPI и resumable-log contract. Chat-панель остаётся отдельной
фазой после native MVP.

## 4. Что нужно ДО старта любой реализации

1. Vendore htmx (один файл, pin версии, checksum) — единственный внешний
   артефакт веба.
2. `GET /api/v1/projects` уже есть; добавить HTML-варианты по мере экранов.
3. Для web console и extension отдельно утвердить control-plane AuthN/AuthZ:
   loopback-only OS trust либо отдельный scoped control credential. Текущие
   `agentsk_` ключи и RBAC относятся к provider gateway, а не доказывают
   авторизацию project/task/session routes; actor должен выводиться сервером из
   authenticated request. См. Gate A в `docs/VS_CODE_EXTENSION_PLAN.md`.
