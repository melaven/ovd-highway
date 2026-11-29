# OVD // Highway — Наблюдаемость

[English](./observability.md) · [Русский](./observability.ru.md) · [Español](./observability.es.md) · [简体中文](./observability.zh-CN.md)

Как наблюдать за engine: probe-эндпоинты, метрики Prometheus, структурированные логи и на что ставить алерты. Реакция по симптомам — в [runbook](./runbook.ru.md).

## Probe-эндпоинты

Все probes отдаются тем же HTTP-сервером (`WS_ADDR`, по умолчанию `:8080`) и намеренно не требуют авторизации, чтобы оркестраторы могли их опрашивать. В продакшене ограничьте `/metrics` на уровне прокси (см. [deployment](./deployment.ru.md)).

| Эндпоинт | Назначение | Ответ |
|---|---|---|
| `GET /healthz` | Liveness — процесс жив | `200 {"status":"ok"}` |
| `GET /readyz` | Readiness — Postgres и Redis доступны (таймаут 2с) | `200 {"status":"ready","checks":{...}}` или `503` с ошибками по каждому check |
| `GET /metrics` | Prometheus text exposition (серии `ovd_*`) | `200 text/plain` |

## Метрики

Все серии имеют префикс `ovd_` и отдаются через `GET /metrics`:

| Метрика | Тип | Значение |
|---|---|---|
| `ovd_uptime_seconds` | gauge | Время работы процесса. |
| `ovd_goroutines` | gauge | Активные горутины — следите за утечками во время soak-тестов. |
| `ovd_mem_alloc_bytes`, `ovd_mem_sys_bytes` | gauge | Выделенная куча / всего памяти от OS. |
| `ovd_gc_cycles_total` | counter | Завершённые циклы GC. |
| `ovd_leads_dispatched_total` | counter | Лиды, обработанные диспетчером. |
| `ovd_leads_saved_total` | counter | Лиды, сохранённые в Postgres и разосланные. |
| `ovd_leads_dropped_total` | counter | Отфильтрованы по релевантности/`min_score` — нормальный фон. |
| `ovd_dispatch_errors_total` | counter | Ошибки persist/broadcast — проверяйте Postgres/WS. |
| `ovd_dlq_retries_scheduled_total` | counter | Строки DLQ, поставленные на повтор. |
| `ovd_dlq_resolved_total` | counter | Строки DLQ, успешно переобработанные. |
| `ovd_dlq_store_errors_total` | counter | Ошибки персистентности DLQ — проблема Postgres. |
| `ovd_tg_empty_media_dropped_total` | counter | Посты Telegram, отброшенные за отсутствие текста (только медиа). |
| `ovd_tg_album_duplicates_dropped_total` | counter | Кадры альбомов Telegram, отброшенные как дубли `GroupedID`. |

Полезные соотношения: `ovd_dlq_resolved_total / ovd_dlq_retries_scheduled_total` показывает, рассасывается ли DLQ; плоский `ovd_leads_dispatched_total` при работающих коннекторах указывает на проблемы LLM-квалификатора — смотрите рост DLQ.

## Логи

Engine пишет структурированные JSON-логи в stdout (`LOG_LEVEL=info` по умолчанию, `debug` для подробного вывода). Ключевые события для grep:

- `mtproto session authorized` — MTProto-логин успешен.
- `llm qualifier configured` — итоговые `LLM_CONCURRENCY` воркеры и таймаут при старте.
- `dead letter retry scheduled` / `dead letter resolved` — активность DLQ-воркера.
- `qualify failed, signal dropped` — оценка LLM не удалась; сигнал ушёл в DLQ.

## Рекомендуемые алерты

- Рост `ovd_dlq_store_errors_total` → проблема Postgres.
- `readyz` != 200 дольше 1 минуты → отказ зависимости.
- Монотонный рост `ovd_goroutines` на протяжении часов → утечка горутин; снимите профиль до рестарта.
- Рост `ovd_dispatch_errors_total` → сбой персистентности или WebSocket-рассылки.
