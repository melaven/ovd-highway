# Changelog

All notable changes to OVD // Highway are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `LLM_CONCURRENCY` env var controls parallel LLM qualification workers (default `3`, clamped to `1..10`); the resolved value is logged at startup and can be set in `docker-compose.yml` (`${LLM_CONCURRENCY:-3}`).
- `GET /api/v1/dlq` lists dead-letter queue rows (`count` + latest items with payload preview) and accepts an optional `?limit=N` parameter (default `50`, clamped to `1..100`); `POST /api/v1/dlq/retry` re-queues all unresolved rows for immediate reprocessing.
- Dashboard bottom status bar shows a `DLQ: N` counter with a popover of recent failures and a "Retry all" action.
- Telegram target normalization now accepts `www.t.me/`, `telegram.me/`, `www.telegram.me/`, `t.me/s/` preview URLs and query/trailing-slash variants.
- Prometheus counters `ovd_tg_empty_media_dropped_total` and `ovd_tg_album_duplicates_dropped_total` track Telegram posts dropped before qualification.
- Engine container healthcheck on `/healthz` in `docker-compose.yml`.
- `TG_SESSION_PATH` env var configures the MTProto session file location (default `session.json`).
- v1.0.0 release smoke-check and soak-test runbook in `docs/runbook*.md`.
- 4-language documentation sync: `TG_SESSION_PATH` and native (no-Docker) execution documented in all `deployment*.md` guides; `observability` guide localized to RU/ES/ZH-CN and linked from all doc indexes.
- `.gitattributes` enforces LF line endings for source/docs and CRLF for `*.ps1`, eliminating Windows CRLF/`gofmt` drift; repo renormalized.
- Unit test coverage expanded across `internal/`: WebSocket hub lifecycle/broadcast/origin checks (`api`), prompt builder edge cases (`lane`), mock source lifecycle and connector helpers (`onramp`), Redis DLQ validation plus retry worker backoff/cancel/store-error branches (`dlq`), and lead model JSON/status validation (`domain`).
- Backend edge-case test coverage expanded: env config validation (`cmd/engine`), HTTP decode/error paths (`api`), lead repository query errors via sqlmock (`store`), LLM output parsing/normalize/retry classification (`lane`), and control-bot command parsing/auth (`onramp`).
- RSS/Atom onramp connector (`rss` source type): polls public RSS 2.0 / Atom 1.0 feeds every 60s with circuit-breaker protection; manageable via the Control Plane (`POST /api/v1/sources` with an `http(s)` feed URL, validated at the API layer) and the dashboard Sources view; `sources.type` CHECK constraint widened with an idempotent boot migration.

### Changed

- LLM HTTP client and qualifier context timeouts aligned to 60s so slow OpenAI-compatible models no longer get cut at 15s.
- Startup config validation hardened: `TG_API_ID` must now be a positive integer (0/negative rejected) and `WS_ADDR` is parsed and port-validated (`1..65535`) before any external dependency is contacted.
- `GET /readyz` bounds its total response time: a checker that ignores the per-check context can no longer hang the handler — unfinished checks report `"timeout"` and the endpoint returns `503`; results are encoded from a mutex-guarded snapshot so late checkers cannot race JSON encoding.
- `store.Init` sets `SetConnMaxIdleTime(2m)` so idle pooled connections recycle ahead of the 5m lifetime cap.
- `apiFetch` enforces a 15s timeout via an internal `AbortController` (caller-supplied `init.signal` aborts are forwarded), so a hung request can no longer pin UI mutation buttons disabled.
- `Dockerfile` gains a `HEALTHCHECK` on `/healthz` (busybox `wget`, same probe as compose) for non-compose `docker run` usage; `docker-compose.yml` adds `restart: unless-stopped` to `engine`, `postgres`, and `redis`; `.dockerignore` now excludes `.vscode/`, `*.log`, `tmp/`, and `.env.*` variants (keeping `!.env.example`).

### Fixed

- DLQ admin SQL hardened: `List` clamps `limit` to `1..100`, selected columns are `COALESCE`-guarded against NULLs, and empty result sets serialize as `[]`.
- `DLQBadge` polling lifecycle cleaned up (no synchronous `setState` in effects, interval/timeout cleanup on unmount, retry button guarded against double-clicks, API errors surfaced in the popover).
- All `react(set-state-in-effect)` oxlint warnings eliminated in `TokenLockModal`, `RulesView`, `StreamView`, and `App` via keyed remounts and derived loading state — 0 warnings, React Compiler friendly.
- Media-only Telegram posts (empty text) are dropped before LLM qualification.
- Album posts sharing `GroupedID` are deduplicated: only the first captioned frame becomes a signal, and empty leading frames no longer reserve the group ID.
- `MockSource.Start` now checks `ctx.Err()` before emitting the first canned signal, so a pre-cancelled context can no longer leak a signal through Go `select` randomness.
- Telegram control-bot commands (`/add`, `/remove`, `/list`) now match case-insensitively, so `/ADD` or `/List` reach the command handler instead of being dropped by the pre-filter regex.
- `requireEnv` and `filterNonEmpty` now reject whitespace-only values, so `"   "` in `.env` is treated as missing instead of silently passing validation.
- UI hardening without visual changes: pending flash timers in `SourcesView`/`RulesView` are cleared on unmount, the in-memory lead list is capped at 500 entries, non-string WebSocket frames are ignored, the admin token is trimmed on read, `wsUrl` no longer duplicates a pre-set `token=` param, malformed `/sources` and `/dlq` payloads degrade to an offline state instead of crashing render, flat leads are field-coerced before rendering, and `formatRelativeTime` handles invalid timestamps.
- `scripts/smoke.ps1` distinguishes request vs. validation failures, reports HTTP status codes, validates `BaseUrl`, asserts `/api/v1/sources` returns a JSON array, and trims parameters.
- CI parity: frontend job now runs `npm ci` + `npm run lint` before build; backend job gates on `gofmt -l` and `go vet ./...`; `docker-compose.yml` treats `.env` as optional (`required: false`).
- README package trees (EN/RU/ES/ZH-CN) updated to include `internal/controlplane` and `internal/metrics`; all relative doc links verified.
- WebSocket hub shutdown race: `register`/`unregister` sends are now select-guarded against hub shutdown and `closeAll` is coordinated via a `done` channel, so a client connecting during shutdown can no longer leak a goroutine; `qualifier` runtime dependency swapped to `atomic.Pointer` with nil-safe getters to close a pre-`Run` data race.
- DLQ worker `nextRetryAt` clamps negative `retry_count` to 0 — a corrupt negative value previously caused a negative bit-shift panic that silently killed the retry worker.
- `PreFilter` budget parsing now strips all Unicode whitespace (`unicode.IsSpace`) and the capture class includes `\p{Zs}`, closing evasion via tab/NBSP-separated amounts like `"4\t000 руб"` or `"4 000 руб"`; Atoi-overflow still passes as non-low-budget.
- `SourceManager.start()` double-checks the `running` map under `mu` before invoking the connector factory, so `SetEnabled(true)` on an already-running source no longer builds and discards a connector.
- UI hardening: inspector lead URLs are validated to `http(s)` only (no `javascript:`/empty `href` injection from scraped payloads), source create/toggle/delete handlers use a synchronous in-flight ref guard against same-tick double submits, and dead `utils/constants.ts` was removed.
- Test coverage expanded: WS hub shutdown rejection (`api`), DLQ worker ordering/backoff/cancel/negative-count (`dlq`), breaker HalfOpen visibility/cooldown boundary/concurrent stress (`pkg/breaker`), prefilter unicode/budget edge cases and dedup key normalization plus dead-Redis `Run` (`lane`), source-manager and settings-store concurrency/error-injection (`controlplane`), engine env/listen-addr validation (`cmd/engine`), readyz ctx-ignoring checker timeout (`api`), and RSS/HH/Reddit malformed-payload/HTTP-error/cancel paths (`onramp`).

## [1.0.0] — 2026-11-23

First stable release of the zero-blocking multi-protocol ingestion and AI qualification engine.

### Added

#### Web Control Plane

- React 19 + Vite + Tailwind dashboard (`ui/`) with a live WebSocket lead stream, inspector, and track/source/score/status filters.
- Control Plane REST API under `/api/v1/*` protected by `Authorization: Bearer` (`ADMIN_API_TOKEN`): dynamic source lifecycle (`GET/POST/PATCH/DELETE /sources`) and hot-reloadable engine settings (`GET/PUT /settings`).
- Lead triage via `PATCH /api/v1/leads/{id}` — `status` (`new`/`contacted`/`archived`) and editable `draft_proposal` persisted into the `payload` JSONB.
- "Copy Pitch & Open" workflow in the inspector: opens the source post, copies the pitch, and marks the lead `contacted` in one action; archive/restore quick actions included.
- WebSocket auth via `?token=` query param with close-code `4401` signaling auth-required to the UI Token Lock modal.

#### Multi-Protocol Dispatch

- Onramp connectors for Telegram (MTProto userbot via gotd, persistent `session.json`, runtime channel whitelist), Reddit (OAuth2), HeadHunter public API, and an opt-in mock source (`MOCK_ONRAMP=1`).
- `controlplane.SourceManager` reconciles enabled `sources` rows with running connector goroutines on every mutation and at boot.
- Buffered-channel pipeline: onramps → dedup (Redis, 72h TTL) → prefilter → LLM qualifier (4 workers, 45s timeout, OpenRouter or OpenAI-compatible via `LLM_BASE_URL`) → dispatcher.
- Dispatcher fans out each qualified lead to PostgreSQL (`highway_leads`), the WebSocket hub, and Prometheus metrics; `min_score` threshold applied before persistence.
- PostgreSQL persistence with idempotent boot-time schema (`highway_leads`, `sources`, `engine_settings`, `dead_letter_signals`) and SQL migrations in `migrations/`.

#### Observability

- Prometheus metrics endpoint `GET /metrics` (`ovd_*` series: uptime, goroutines, memory, GC, lead dispatch/save/drop/error counters, DLQ retry/resolve/store-error counters).
- Probe endpoints `GET /healthz` (liveness) and `GET /readyz` (postgres + redis checks, 2s timeout, `200`/`503`).
- Structured JSON logs with `LOG_LEVEL=debug` support; CORS wrapper for local development.

#### Dead Letter Queue

- Failed LLM evaluations (HTTP 429/5xx) archived to `dead_letter_signals` with dedup keys released for retry.
- Background DLQ worker re-evaluates due rows (`next_retry_at` backoff, `retry_count`) and owns row lifecycle; resolved leads re-enter the dispatcher.

#### Docker packaging

- `Dockerfile`, `docker-compose.yml`, and `.dockerignore` for containerized deployment; `session.json` persistence for the MTProto session.
- `Makefile` targets (`build`, `test`, `run`, `fmt`, `docker-up`, `docker-down`, `smoke`) and `scripts/smoke.ps1` stack verification script.
- Documentation: `docs/architecture.md`, `docs/deployment.md`, `docs/runbook.md` localized in English, Русский, Español, and 简体中文.

### Security

- Bearer-token auth on all `/api/v1/*` routes and `/ws` upgrades; constant-time token comparison.
- WebSocket origin allowlist (`WS_ALLOWED_ORIGINS`) with localhost defaults.
- `.env.example` documents every supported environment variable; secrets never committed.
