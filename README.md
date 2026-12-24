# OVD // HIGHWAY

**Multi-source lead ingestion and LLM qualification service**

[![CI](https://github.com/melaven/ovd-highway/actions/workflows/ci.yml/badge.svg)](https://github.com/melaven/ovd-highway/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go)](https://go.dev)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react)](https://react.dev)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql)](https://postgresql.org)
[![Redis](https://img.shields.io/badge/Redis-latest-DC382D?logo=redis)](https://redis.io)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](./LICENSE)

## Overview

OVD HIGHWAY collects and qualifies leads from **Telegram (MTProto)**, **Reddit (OAuth2)**, **HeadHunter API**, and **RSS/Atom feeds**, paired with a WebSocket-backed React operator dashboard.

It uses a decoupled, non-blocking pipeline: ingestion connectors do not stall on downstream LLM calls, failed LLM requests are sent to a dead-letter queue for retry, and qualified leads are persisted to PostgreSQL and streamed to the UI over WebSockets.

![OVD Highway Preview](./docs/preview.png)

## System Architecture

![OVD Highway Architecture](./docs/architecture.svg)

- **Onramp** — ingestion entry points: Telegram MTProto listener, Reddit OAuth2 poller, HeadHunter vacancies API, RSS/Atom feed poller
- **Lane** — deterministic pre-filter, Redis deduplication (`SHA-256 SETNX`), LLM triage, circuit breaker
- **Exit** — PostgreSQL persistence, WebSocket broadcast to the React telemetry shell, Telegram alerts & pitch actions

See the full diagram in [`docs/architecture.svg`](./docs/architecture.svg).

## Core Engineering Highlights

- **Decoupled Backpressure** — buffered Go channels separate ingestion connectors from the LLM lane so slow consumers do not block ingestion.
- **Official API Protocols** — clean `net/http` clients only: Reddit `client_credentials` OAuth2 with cached token refresh, HeadHunter direct-ISP routing (`Proxy: nil`) with official `HH-User-Agent` headers. No browser spoofing.
- **Circuit Breaker** (`internal/pkg/breaker`) — `Closed → Open → HalfOpen` state machine with single-probe admission and stale-request protection, safe under `-race`.
- **Pre-LLM Filter** (`internal/pipeline`) — deterministic keyword gate that drops spam and low-value signals before they consume LLM tokens.
- **Dead Letter Queue** (`internal/pipeline/dlq` + `migrations/`) — PostgreSQL-backed archive for LLM failures (429/5xx) with `dedupe_key` idempotency and Redis rollback so signals are re-ingested, never silently lost.
- **Live Dashboard Updates** — WebSocket hub streaming qualified leads to the React 19 + TypeScript operator UI.

## Repository Structure

```
ovd-highway/
├── cmd/engine/          # Go engine entrypoint
├── internal/
│   ├── onramp/          # Connectors: mtproto, reddit (OAuth2), hh, rss
│   ├── lane/            # Processing: dedup, prefilter, LLM triage
│   ├── exit/            # Output: Telegram notifier
│   ├── pipeline/        # prefilter + dlq packages
│   ├── pkg/breaker/     # Circuit breaker
│   ├── store/           # PostgreSQL persistence (pgx)
│   ├── controlplane/    # Control Plane REST API (/api/v1/*)
│   ├── metrics/         # Prometheus metrics
│   ├── api/             # HTTP/WebSocket API
│   └── domain/          # Shared types (RawSignal, QualifiedLead)
├── migrations/          # SQL migrations (dead_letter_signals, ...)
├── ui/                  # React 19 + Vite + Tailwind dashboard
├── docs/                # Architecture, deployment, observability, and runbook docs
└── .github/workflows/   # CI: race-detector tests, linux build, ui build
```

## Quick Start

### Backend

```bash
go mod tidy
go run ./cmd/engine
```

Required environment variables are documented in [`.env.example`](./.env.example) (database, Redis, LLM, Telegram, Reddit OAuth2 credentials).

### Frontend

```bash
cd ui
npm install
npm run dev    # Development on http://localhost:5173
npm run build  # Production build
```

See also [`ui/README.md`](./ui/README.md) for dashboard details.

### Tests & CI

```bash
make verify          # fmt-check, vet, test-local, ui-lint, ui-build
make test-local      # go test ./... (no -race / gcc required)
make test-race       # go test -race ./... (CI parity; requires gcc)
make smoke           # scripts/smoke.ps1 against a running engine
```

On Windows without a CGO/`gcc` toolchain (or on memory-constrained machines), run the backend checks directly without `-race`:

```powershell
gofmt -l cmd internal
go vet -p 1 ./...
$env:GOGC="30"; go test -p 1 -count=1 ./...
```

Frontend checks can also be run individually (`make ui-lint`, `make ui-build`):

```bash
cd ui
npm run lint     # oxlint
npm run build    # tsc -b && vite build
```

GitHub Actions runs backend tests with the race detector, cross-compiles the Linux binary, and builds the UI on every push/PR to `main` — see [`.github/workflows/ci.yml`](./.github/workflows/ci.yml).

### Health & Readiness Probes

The engine exposes two unauthenticated probe endpoints on the same HTTP server as the WebSocket (`WS_ADDR`, default `:8080`):

- `GET /healthz` — process liveness. Always returns `200 OK` with `{"status":"ok"}` while the process is running.
- `GET /readyz` — dependency readiness. Pings PostgreSQL and Redis (2s timeout per check). Returns `200 OK` with `{"status":"ready","checks":{"postgres":"ok","redis":"ok"}}` when all dependencies are healthy, or `503 Service Unavailable` with `{"status":"not_ready","checks":{...}}` where a failing check maps to its error text.

## API Authentication & Environment Notes

- **Control Plane auth** — all `/api/v1/*` routes and the `/ws` upgrade require `Authorization: Bearer <ADMIN_API_TOKEN>` (WebSocket clients pass it as `?token=`; missing/invalid tokens get `401`, and WS closes with code `4401`). Comparison is constant-time. Leave `ADMIN_API_TOKEN` empty only for local development — never in production.
- **Unauthenticated endpoints** — `/healthz`, `/readyz`, and `/metrics` are intentionally public for probes and scraping.
- **LLM qualifier** — `LLM_API_KEY` is required; `LLM_BASE_URL` switches from the default OpenRouter endpoint to any OpenAI-compatible API, and `LLM_MODEL` overrides the default model slug.
- **HTTP server** — `WS_ADDR` sets the listen address (default `:8080`); `WS_ALLOWED_ORIGINS` extends the WebSocket origin allowlist beyond localhost.
- **Secrets** — copy `.env.example` to `.env` and fill in real values; `.env`, `session.json`, and `*.session` are git-ignored and must never be committed.

## Documentation

- [Architecture](./docs/architecture.md) — pipeline stages, connectors, deduplication, and DLQ
- [Deployment](./docs/deployment.md) — local, Docker, and production setup
- [Observability](./docs/observability.md) — metrics, health probes, and logging
- [Runbook](./docs/runbook.md) — restarts, DLQ inspection, and credential rotation

## License

This project is licensed under the [MIT License](./LICENSE) — © 2026 Maxim (melaven).

## Author

**Maxim (melaven)** — Full-Stack & Infrastructure Engineer

- Website: https://melaven-dev.vercel.app/
- GitHub: https://github.com/melaven
- 𝕏: https://x.com/melaven3i
- Discord: `@melaven`
- Email: work.melaven@gmail.com

## Self-Hosting (Docker)

Tested on low-spec Linux hardware (Debian, 2 vCPU, 3 GB RAM + 3 GB swap).

### Quick Start

```bash
git clone https://github.com/melaven/ovd-highway.git
cd ovd-highway
docker compose up -d --build
```

### Notes

- On hosts with restricted access to Docker Hub, configure `registry-mirrors` in `/etc/docker/daemon.json`.
