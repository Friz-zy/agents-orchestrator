# ADR 015: Terminal WebSocket Transport Superseded By The AgentAPI Surface

Статус: accepted (2026-08-24)
Контекст: ROADMAP P1-2 «Terminal WebSocket Transport»; plans/006 §Границы.
Связанные: ADR-012 (CLI Agent Adapter), ADR-008 (threat model), plan 005 §5
Phase 4 step 4 (attach tokens).

> **Примечание по трассируемости.** Принят в рамках plans/006. Закрывает
> роадмап-пункт P1-2 как superseded для AI-CLI сессий и как explicit deferral
> без потребителя — для raw shell/tmux.

## Context

P1-2 был сформулирован до интеграции coder/agentapi и предполагал
собственный WS-транспорт к tmux-панелям поверх attach-токенов. С момента
ADR-012 интерактивные AI CLI сессии запускаются под внешним `agentapi
server`, который уже предоставляет полный observe+control слой:

| Возможность | agentapi surface |
|---|---|
| История взаимодействия | GET /messages |
| Ввод агенту | POST /message |
| Живой поток событий | GET /events (SSE) |
| Браузерный UI | /chat (built-in) |
| Терминальный клиент | `agentapi attach --url localhost:N` |

Собственная реализация WS дала бы то же самое хуже (пришлось бы строить
PTY-мост к tmux, санитизацию ввода, origin/token механику) при сохранении
всей стоимости: новая зависимость, upgrade-handshake поверхность,
race-чувствительные стриминговые тесты.

## Decision

1. **Для AI-CLI сессий P1-2 закрывается как superseded**: канонические пути
   интерактива — loopback HTTP/SSE agentapi, встроенный chat UI и
   `agentapi attach`. Наш собственный WS не строится.
2. **Для raw shell/tmux сессий P1-2 переводится в explicit deferral без
   потребителя**: локальный интерактив покрывает `agents session attach`;
   удалённое наблюдение покрывает polling `GET /sessions/{id}/logs`;
   удалённый сырой терминал к произвольным командам — наивысшая по риску
   поверхность из возможных, и на неё нет ни одного текущего сценария.
   Условие возврата к вопросу: появление browser UI epic или конкретного
   требования удалённого tmux-интерактива — только через свежий threat model.
3. **Attach token store сохраняется**: он остаётся механизмом авторизации
   локального `session attach` и готовой точкой расширения, если deferred
   сценарий когда-либо материализуется.

## Honest boundary note (consequence of external-process mode)

При external-process режиме разговор агента живёт внутри PTY, эмулируемого
agentapi: содержимое /messages персистится на стороне agentapi (loopback +
host-allowlist), а НЕ через наш log store. Наши durable логи фиксируют
process-level вывод (slog самого agentapi, а также всё, что агент печатает в
унаследованный stdout в не-PTY конфигурациях — как в фейковом e2e Фазы 6).
Redaction-конвейер применяется ко всему, что проходит через наш store;
конфиденциальность разговора обеспечивается границами agentapi. Это
осознанное следствие выбора внешнего режима и условие, которое придётся
пересмотреть, если появится требование хранить/redactить сами разговоры.

## Consequences

- ROADMAP: P1-2 удаляется из High Priority; ссылка на этот ADR.
- Экономия: зависимость WebSocket, upgrade-поверхность и связанные тесты не
  вводятся до появления реального потребителя.
- Rejected alternative: реализовать WS «на будущее» без потребителя —
  усложнение поверхности без ценности, противоречит minimal-deps принципу.
