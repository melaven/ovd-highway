.PHONY: build test test-local test-race verify fmt fmt-check vet ui-lint ui-build run docker-up docker-down smoke

BINARY  := bin/engine
PKG     := ./cmd/engine

build:
	go build -o $(BINARY) $(PKG)

# Portable test path — no cgo/race toolchain required (Windows-safe).
test-local:
	go test ./...

# CI parity — requires gcc for -race.
test-race:
	go test -race ./...

test: test-race

fmt:
	gofmt -w cmd internal

# CI parity — fails on unformatted files, never modifies them.
fmt-check:
	@out="$$(gofmt -l cmd internal)"; \
	if [ -n "$$out" ]; then \
		echo "gofmt violations:" >&2; \
		echo "$$out" >&2; \
		exit 1; \
	fi

# -p 1 avoids OOM on memory-tight machines.
vet:
	go vet -p 1 ./...

ui-lint:
	cd ui && npm run lint

ui-build:
	cd ui && npm run build

verify: fmt-check vet test-local ui-lint ui-build

run:
	go run $(PKG)

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

smoke:
	powershell -ExecutionPolicy Bypass -File scripts/smoke.ps1
