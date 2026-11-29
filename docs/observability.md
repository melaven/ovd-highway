# OVD // Highway — Observability

[English](./observability.md) · [Русский](./observability.ru.md) · [Español](./observability.es.md) · [简体中文](./observability.zh-CN.md)

How to watch the engine: probe endpoints, Prometheus metrics, structured logs, and what to alert on. Symptom-driven reactions live in the [runbook](./runbook.md).

## Probe endpoints

All probes are served on the same HTTP server (`WS_ADDR`, default `:8080`) and are intentionally unauthenticated so orchestrators can scrape them. Restrict `/metrics` at the proxy layer in production (see [deployment](./deployment.md#4-production-reverse-proxy-notes)).

| Endpoint | Purpose | Response |
|---|---|---|
| `GET /healthz` | Liveness — process is up | `200 {"status":"ok"}` |
| `GET /readyz` | Readiness — Postgres and Redis reachable (2s timeout) | `200 {"status":"ready","checks":{...}}` or `503` with per-check errors |
| `GET /metrics` | Prometheus text exposition (`ovd_*` series) | `200 text/plain` |

## Metrics

All series are prefixed `ovd_` and exposed by `GET /metrics`:

| Metric | Type | Meaning |
|---|---|---|
| `ovd_uptime_seconds` | gauge | Process uptime. |
| `ovd_goroutines` | gauge | Active goroutines — watch for leaks during soak tests. |
| `ovd_mem_alloc_bytes`, `ovd_mem_sys_bytes` | gauge | Heap allocated / total memory from the OS. |
| `ovd_gc_cycles_total` | counter | Completed GC cycles. |
| `ovd_leads_dispatched_total` | counter | Leads processed by the dispatcher. |
| `ovd_leads_saved_total` | counter | Leads persisted to Postgres and broadcast. |
| `ovd_leads_dropped_total` | counter | Filtered by relevance/`min_score` — normal churn. |
| `ovd_dispatch_errors_total` | counter | Persist/broadcast failures — investigate Postgres/WS. |
| `ovd_dlq_retries_scheduled_total` | counter | Dead-letter rows scheduled for retry. |
| `ovd_dlq_resolved_total` | counter | Dead-letter rows successfully reprocessed. |
| `ovd_dlq_store_errors_total` | counter | DLQ persistence failures — Postgres issue. |
| `ovd_tg_empty_media_dropped_total` | counter | Telegram posts dropped for having no text (media-only). |
| `ovd_tg_album_duplicates_dropped_total` | counter | Telegram album frames dropped as `GroupedID` duplicates. |

Useful ratios: `ovd_dlq_resolved_total / ovd_dlq_retries_scheduled_total` shows whether the DLQ is draining; a flat `ovd_leads_dispatched_total` while connectors run points at LLM qualifier trouble — check DLQ growth next.

## Logs

The engine emits structured JSON logs on stdout (`LOG_LEVEL=info` default, `debug` for verbose). Key events to grep:

- `mtproto session authorized` — MTProto login succeeded.
- `llm qualifier configured` — resolved `LLM_CONCURRENCY` workers and timeout at startup.
- `dead letter retry scheduled` / `dead letter resolved` — DLQ worker activity.
- `qualify failed, signal dropped` — LLM evaluation failed; the signal went to the DLQ.

## Suggested alerts

- `ovd_dlq_store_errors_total` increasing → Postgres problem.
- `readyz` != 200 for >1 min → dependency outage.
- `ovd_goroutines` monotonically growing over hours → goroutine leak; capture a profile before restart.
- `ovd_dispatch_errors_total` increasing → persistence or WebSocket broadcast failing.
