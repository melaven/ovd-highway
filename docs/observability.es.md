# OVD // Highway — Observabilidad

[English](./observability.md) · [Русский](./observability.ru.md) · [Español](./observability.es.md) · [简体中文](./observability.zh-CN.md)

Cómo vigilar el engine: endpoints de probes, métricas de Prometheus, logs estructurados y sobre qué alertar. Las reacciones por síntoma están en el [runbook](./runbook.es.md).

## Endpoints de probes

Todos los probes se sirven en el mismo servidor HTTP (`WS_ADDR`, por defecto `:8080`) y son intencionadamente públicos para que los orquestadores puedan consultarlos. En producción, restringe `/metrics` en el proxy (ver [deployment](./deployment.es.md)).

| Endpoint | Propósito | Respuesta |
|---|---|---|
| `GET /healthz` | Liveness — el proceso está vivo | `200 {"status":"ok"}` |
| `GET /readyz` | Readiness — Postgres y Redis accesibles (timeout 2s) | `200 {"status":"ready","checks":{...}}` o `503` con errores por check |
| `GET /metrics` | Exposición de texto Prometheus (series `ovd_*`) | `200 text/plain` |

## Métricas

Todas las series llevan el prefijo `ovd_` y se exponen en `GET /metrics`:

| Métrica | Tipo | Significado |
|---|---|---|
| `ovd_uptime_seconds` | gauge | Uptime del proceso. |
| `ovd_goroutines` | gauge | Goroutines activas — vigila fugas durante los soak tests. |
| `ovd_mem_alloc_bytes`, `ovd_mem_sys_bytes` | gauge | Heap asignado / memoria total del SO. |
| `ovd_gc_cycles_total` | counter | Ciclos de GC completados. |
| `ovd_leads_dispatched_total` | counter | Leads procesados por el dispatcher. |
| `ovd_leads_saved_total` | counter | Leads persistidos en Postgres y emitidos. |
| `ovd_leads_dropped_total` | counter | Filtrados por relevancia/`min_score` — churn normal. |
| `ovd_dispatch_errors_total` | counter | Fallos de persistencia/broadcast — revisa Postgres/WS. |
| `ovd_dlq_retries_scheduled_total` | counter | Filas DLQ programadas para reintento. |
| `ovd_dlq_resolved_total` | counter | Filas DLQ reprocesadas con éxito. |
| `ovd_dlq_store_errors_total` | counter | Fallos de persistencia del DLQ — problema de Postgres. |
| `ovd_tg_empty_media_dropped_total` | counter | Publicaciones de Telegram descartadas por no tener texto (solo media). |
| `ovd_tg_album_duplicates_dropped_total` | counter | Frames de álbumes de Telegram descartados como duplicados de `GroupedID`. |

Ratios útiles: `ovd_dlq_resolved_total / ovd_dlq_retries_scheduled_total` muestra si la DLQ se está vaciando; un `ovd_leads_dispatched_total` plano con conectores activos apunta a problemas del qualifier LLM — revisa el crecimiento de la DLQ.

## Logs

El engine emite logs JSON estructurados en stdout (`LOG_LEVEL=info` por defecto, `debug` para verboso). Eventos clave para grep:

- `mtproto session authorized` — login MTProto correcto.
- `llm qualifier configured` — workers `LLM_CONCURRENCY` y timeout resueltos al arrancar.
- `dead letter retry scheduled` / `dead letter resolved` — actividad del worker DLQ.
- `qualify failed, signal dropped` — falló la evaluación LLM; la señal pasó a la DLQ.

## Alertas sugeridas

- `ovd_dlq_store_errors_total` creciendo → problema de Postgres.
- `readyz` != 200 durante >1 min → caída de dependencia.
- `ovd_goroutines` creciendo monótonamente durante horas → fuga de goroutines; captura un perfil antes del reinicio.
- `ovd_dispatch_errors_total` creciendo → fallos de persistencia o broadcast WebSocket.
