package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReadyzHandler(t *testing.T) {
	ok := func(context.Context) error { return nil }
	fail := func(context.Context) error { return errors.New("connection refused") }
	slow := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}

	tests := []struct {
		name         string
		checks       map[string]ReadinessChecker
		wantCode     int
		wantStatus   string
		wantCheckKey string
		wantCheckVal string
	}{
		{
			name: "all dependencies healthy",
			checks: map[string]ReadinessChecker{
				"postgres": ok,
				"redis":    ok,
			},
			wantCode:   http.StatusOK,
			wantStatus: "ready",
		},
		{
			name: "one dependency fails",
			checks: map[string]ReadinessChecker{
				"postgres": ok,
				"redis":    fail,
			},
			wantCode:     http.StatusServiceUnavailable,
			wantStatus:   "not_ready",
			wantCheckKey: "redis",
			wantCheckVal: "connection refused",
		},
		{
			name:         "empty checks map",
			checks:       map[string]ReadinessChecker{},
			wantCode:     http.StatusOK,
			wantStatus:   "ready",
			wantCheckKey: "",
		},
		{
			name: "slow dependency times out",
			checks: map[string]ReadinessChecker{
				"postgres": slow,
			},
			wantCode:     http.StatusServiceUnavailable,
			wantStatus:   "not_ready",
			wantCheckKey: "postgres",
			wantCheckVal: "context deadline exceeded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)

			ReadyzHandler(tt.checks)(rec, req)

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.wantCode, rec.Body.String())
			}
			var body readyResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body %q: %v", rec.Body.String(), err)
			}
			if body.Status != tt.wantStatus {
				t.Fatalf("status field = %q, want %q", body.Status, tt.wantStatus)
			}
			if tt.wantCheckKey != "" {
				if got := body.Checks[tt.wantCheckKey]; got != tt.wantCheckVal {
					t.Fatalf("checks[%q] = %q, want %q", tt.wantCheckKey, got, tt.wantCheckVal)
				}
			}
		})
	}
}

// A checker that ignores ctx must not hang the handler: after
// readyzResponseTimeout the response reports it as "timeout" with 503.
// The fake is unblocked in Cleanup so its goroutine exits cleanly.
func TestReadyzHandlerCheckerIgnoringCtx(t *testing.T) {
	old := readyzResponseTimeout
	readyzResponseTimeout = 50 * time.Millisecond
	defer func() { readyzResponseTimeout = old }()

	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	// Truly ignores ctx: only the cleanup channel releases it.
	stubborn := func(context.Context) error {
		<-unblock
		return nil
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	ReadyzHandler(map[string]ReadinessChecker{"postgres": stubborn})(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	var body readyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Status != "not_ready" {
		t.Fatalf("status field = %q, want not_ready", body.Status)
	}
	if got := body.Checks["postgres"]; got != "timeout" {
		t.Fatalf("checks[postgres] = %q, want timeout", got)
	}
}
