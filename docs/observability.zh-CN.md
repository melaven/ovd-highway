# OVD // Highway — 可观测性

[English](./observability.md) · [Русский](./observability.ru.md) · [Español](./observability.es.md) · [简体中文](./observability.zh-CN.md)

如何监控引擎：探针端点、Prometheus 指标、结构化日志以及告警建议。按症状的应对流程见 [runbook](./runbook.zh-CN.md)。

## 探针端点

所有探针都由同一个 HTTP 服务器提供（`WS_ADDR`，默认 `:8080`），刻意不要求认证，以便编排器抓取。在生产环境中应在代理层限制 `/metrics`（见 [deployment](./deployment.zh-CN.md)）。

| 端点 | 用途 | 响应 |
|---|---|---|
| `GET /healthz` | Liveness — 进程存活 | `200 {"status":"ok"}` |
| `GET /readyz` | Readiness — Postgres 与 Redis 可达（超时 2s） | `200 {"status":"ready","checks":{...}}` 或 `503`（含各检查的错误） |
| `GET /metrics` | Prometheus 文本暴露（`ovd_*` 序列） | `200 text/plain` |

## 指标

所有序列均以 `ovd_` 为前缀，通过 `GET /metrics` 暴露：

| 指标 | 类型 | 含义 |
|---|---|---|
| `ovd_uptime_seconds` | gauge | 进程运行时长。 |
| `ovd_goroutines` | gauge | 活跃 goroutine 数——soak 测试期间注意泄漏。 |
| `ovd_mem_alloc_bytes`、`ovd_mem_sys_bytes` | gauge | 已分配堆内存 / OS 总内存。 |
| `ovd_gc_cycles_total` | counter | 已完成的 GC 周期数。 |
| `ovd_leads_dispatched_total` | counter | 调度器处理的线索数。 |
| `ovd_leads_saved_total` | counter | 已持久化到 Postgres 并广播的线索数。 |
| `ovd_leads_dropped_total` | counter | 因相关性/`min_score` 被过滤——正常损耗。 |
| `ovd_dispatch_errors_total` | counter | 持久化/广播失败——排查 Postgres/WS。 |
| `ovd_dlq_retries_scheduled_total` | counter | 已调度重试的死信行数。 |
| `ovd_dlq_resolved_total` | counter | 成功重新处理的死信行数。 |
| `ovd_dlq_store_errors_total` | counter | DLQ 持久化失败——Postgres 问题。 |
| `ovd_tg_empty_media_dropped_total` | counter | 因无文本（仅媒体）被丢弃的 Telegram 帖子数。 |
| `ovd_tg_album_duplicates_dropped_total` | counter | 因 `GroupedID` 重复被丢弃的 Telegram 相册帧数。 |

实用比率：`ovd_dlq_resolved_total / ovd_dlq_retries_scheduled_total` 可判断 DLQ 是否在排空；连接器运行而 `ovd_leads_dispatched_total` 持平，通常指向 LLM 资质评估问题——接着查看 DLQ 增长情况。

## 日志

引擎向 stdout 输出结构化 JSON 日志（默认 `LOG_LEVEL=info`，`debug` 为详细模式）。值得 grep 的关键事件：

- `mtproto session authorized` — MTProto 登录成功。
- `llm qualifier configured` — 启动时解析出的 `LLM_CONCURRENCY` worker 数与超时。
- `dead letter retry scheduled` / `dead letter resolved` — DLQ worker 活动。
- `qualify failed, signal dropped` — LLM 评估失败；信号已进入 DLQ。

## 建议告警

- `ovd_dlq_store_errors_total` 上升 → Postgres 故障。
- `readyz` != 200 持续超过 1 分钟 → 依赖中断。
- `ovd_goroutines` 数小时内单调增长 → goroutine 泄漏；重启前先抓取 profile。
- `ovd_dispatch_errors_total` 上升 → 持久化或 WebSocket 广播失败。
