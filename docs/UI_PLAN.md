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

Отдельный репозиторий/каталог `extension/` c TypeScript (это ВНЕ ограничения
npm — ограничение действует только внутри Go-репозитория/сетапа; если его
нужно распространить и на extension — реализация переносится на LSP-style
или откладывается). Минимальные экраны по тому же маппингу:

1. Tree view: Projects → Tasks → Sessions (иконки статусов), команды:
   Cancel session, Approve gate.
2. Session log channel: SSE `logs/stream` → OutputChannel.
3. «Run here»: fast-run discovery по workspace folder + agentsk_ ключ из
   SecretStorage → POST /api/v1/run (после HTTP-parity run endpoint).
4. Status bar: pending approvals count + provider breaker state.

Оценка MVP: tree+logs+cancel ≈ 2–3 дня; chat-панель поверх /v1/completions
≈ ещё 2–3 дня. Блокеры отсутствуют: всё поверх готового HTTP.

## 4. Что нужно ДО старта любой реализации

1. Vendore htmx (один файл, pin версии, checksum) — единственный внешний
   артефакт веба.
2. `GET /api/v1/projects` уже есть; добавить HTML-варианты по мере экранов.
3. Решить авторизацию веб-консоли: loopback-only без пароля (как serve)
   ИЛИ agentsk_ admin-ключ (RBAC уже готов). Рекомендация: admin-ключ,
   т.к. RBAC enforcement уже в httpapi.
