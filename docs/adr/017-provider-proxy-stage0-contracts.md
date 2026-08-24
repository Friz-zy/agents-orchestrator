# ADR 017: Provider Proxy — Stage 5.0 Contracts, Trust Model And Lifecycle

Статус: accepted (2026-08-24)
Контекст: ROADMAP «AI Provider Proxy and MCP Gateway» Phase 5.0; plans/006
Фаза 12.
Связанные: ADR-008 (threat model), ADR-010 (config contract), ADR-012
(external capability pattern), plan 005 §4.2 (secret protocol).

> **Примечание по трассируемости.** Принят в рамках plans/006 как Stage 5.0
> эпика: контракты и safety baseline ДО реализации (этап 5.1+ — отдельные
> гейтированные фазы).

## Decision

1. **Lifecycle — embedded-first.** Шлюз встраивается в существующий `agents
   serve` (единый bootstrap: data dir, SQLite, vault, audit, redaction,
   lifecycle). Standalone-режим — тот же код с отдельным конфигом/data dir;
   HTTP round trip между daemon и шлюзом запрещён. Совместимый API пинируется
   как OpenAI-compatible подмножество `/v1` с явной compatibility matrix;
   версия контракта фиксируется в OpenAPI артефакте до кода адаптеров.
2. **Credentials.** Ключи провайдеров и refresh-токены живут ТОЛЬКО как
   scoped SecretRef в ports.SecretVault; резолвинг — CredentialResolver'ом
   немедленно перед dispatch. Конфигурационная схема не содержит полей для
   ключей вовсе (строгий декодер отвергает их как unknown fields — покрыто
   тестом), а также в request bodies, snapshots, logs, audit detail, metrics.
3. **Trust model / threat model (кратко; полное обновление ADR-008 перед
   5.2):**
   - gateway client ≠ administrator: разные principals, ключи клиентов
     хранят только verifier material, plaintext показывается один раз;
   - креденшелы провайдеров никогда не раскрываются клиентам;
   - ответы провайдеров и MCP payloads — недоверенный ввод: domain validation
     + streaming redactor до persistence/fan-out; сырой архив выключен по
     умолчанию (`retain_content=false`);
   - после первого байта стрима клиенту failover запрещён — документированная
     ошибка interrupted-stream c correlation id;
   - loopback-only bind на этапе embedded; сетевая экспозиция требует
     отдельного auth решения и не входит в Stage 0–1.
4. **Retry/failover semantics.** Детерминированный resolve alias → первый
   healthy candidate в политике провайдера и клиента; ограниченные retry на
   retryable pre-response отказы; каждая попытка аудируется с сохранением
   client request id; терминальная ошибка — только sanitized
   ProxyTerminalError из стабильной таксономии домена.
5. **Retention defaults.** По умолчанию хранится минимальные redacted
   метаданные (audit/accounting/diagnostics); полный контент — opt-in per
   scope, отключаем администратором полностью.

## Artifacts of this stage

- `internal/ports/providerproxy.go`: контракты Discovery / Invoker /
  StreamingInvoker / CredentialResolver / AliasRoutingPolicy / UsageAccounting
  / ProxySessionRecords (+ нормализованные request/result/event типы).
- `internal/domain/providerproxy.go`: стабильная таксономия
  ProxyTerminalError + ProxyUsageRecord с invariants (est-honesty, NUL,
  sign checks) — покрыты тестами.
- `provider_proxy:` блок config v1 (строгий decode, schema regen): providers
  (https base_url, vault credential_ref, allowlist моделей), aliases с
  ordered candidates, bounds, retention default.

## Consequences

- Этапы 5.1+ реализуются поверх этих портов; ни один адаптер не может
  обойти domain validation или vault по построению.
- Rejected alternative: сразу реализовать 5.1 без контрактов — нарушило бы
  собственные delivery gates эпика (contract tests невозможны без контракта).
