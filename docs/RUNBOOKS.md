# Operational Runbooks — Provider Proxy (Phase 5.4)

Краткие процедуры реагирования. Все действия локальны (single-user модель);
аудит каждого шага виден в `agents audit read`.

## Credential expiry / provider rejects credentials

Симптом: `/v1/chat/completions` отвечает 502 с кодом `upstream_auth`;
`agents proxy providers` показывает state=unresolvable.

1. Проверить статус: `agents proxy providers --data-dir ./data`.
2. Обновить ключ провайдера у вендора.
3. Ротация в нашем vault: `printf '%s' "$NEW" | agents vault rotate
   --data-dir ./data --project <proj> --id <secret-id>` (fail-closed для
   неизвестных ссылок; событие `secret.rotated` в аудите).
4. Повторный вызов подтверждает state=configured. Перезапуск демона не
   требуется: креденшел резолвится на dispatch.

## Provider outage

Симптом: 502 `no_healthy_candidate`; в метриках растут
`agents_proxy_upstream_failures_total{provider=...}`.

1. Убедиться, что инцидент на стороне апстрима (их status page).
2. На время инцидента переключить алиас на другой candidate в config.yaml
   (`aliases.<name>.candidates` — ordered fallback) и перезапустить daemon:
   конфиг читается при старте, изменение аудируется фактом перезапуска.
3. После восстановления вернуть порядок кандидатов.

## Budget exhaustion

Симптом: 429/402-family ответ `budget_exhausted`; в аудите
`proxy.request_completed` перестают появляться для principal.

1. Посмотреть расход: `agents proxy usage --data-dir ./data`.
2a. Поднять лимит: `agents proxy keys issue` заново (ключи неизменяемы по
    дизайну) ЛБО расширить бюджет будущей версией команды (см. ROADMAP).
2b. Или выпустить новый ключ с большим `--budget-nano` (roadmap: параметр).
3. Событие `proxy.key_issued` фиксирует выдачу замены.

## Key rotation (client key compromise)

1. `agents proxy keys list` → найти id по prefix/principal.
2. `agents proxy keys revoke --id pkey_xxx` — мгновенно блокирует Bearer
   доступ (событие `proxy.key_revoked`).
3. Выдать замену: `agents proxy keys issue ...` и обновить ключ у клиента
   (opencode/kilocode: base_url не меняется, меняется только api key).

## Database recovery

SQLite single-file: восстановление из бэкапа = остановить daemon,
заменить `state/app.db`, запустить. Целостность аудита проверяется
автоматически при старте bootstrap (`VerifyAudit`); расхождение хеш-цепи —
стоп-условие, требующее разбора, а не автопродолжения.

## Metrics

`GET /metrics` (opt-in, `provider_proxy.metrics_enabled`) отдаёт counters в
Prometheus text format: requests/failures/tokens/quota rejections/latency
агрегаты. Кардинальность ограничена словарём провайдеров/моделей из конфига.
