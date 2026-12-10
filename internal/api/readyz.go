package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// ReadinessChecker verifies a single dependency. It must respect ctx.
type ReadinessChecker func(ctx context.Context) error

type readyResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

const readyzCheckTimeout = 2 * time.Second

// readyzResponseTimeout bounds how long the handler waits for all
// checks to finish. It exceeds the per-check timeout so compliant
// checkers always complete in time; it only fires for checkers that
// ignore ctx. It is a var so tests can shrink it.
var readyzResponseTimeout = readyzCheckTimeout + time.Second

// ReadyzHandler runs every named check concurrently with a 2s timeout.
// It responds 200 "ready" when all checks pass, otherwise 503
// "not_ready" with each check's result ("ok" or the error text).
// A checker that ignores ctx cannot hang the response: after
// readyzResponseTimeout the handler reports it as "timeout".
func ReadyzHandler(checks map[string]ReadinessChecker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		results := make(map[string]string, len(checks))
		var mu sync.Mutex
		var wg sync.WaitGroup

		for name, check := range checks {
			wg.Add(1)
			go func(name string, check ReadinessChecker) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(r.Context(), readyzCheckTimeout)
				defer cancel()
				err := check(ctx)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					results[name] = err.Error()
				} else {
					results[name] = "ok"
				}
			}(name, check)
		}

		// Snapshot under mu: on timeout, late-finishing checkers may
		// still write results, so the response must encode a copy.
		snapshot := func() map[string]string {
			mu.Lock()
			defer mu.Unlock()
			out := make(map[string]string, len(results))
			for k, v := range results {
				out[k] = v
			}
			return out
		}

		wait := make(chan struct{})
		go func() {
			wg.Wait()
			close(wait)
		}()

		timer := time.NewTimer(readyzResponseTimeout)
		defer timer.Stop()

		var final map[string]string
		select {
		case <-wait:
			final = snapshot()
		case <-timer.C:
			mu.Lock()
			for name := range checks {
				if _, ok := results[name]; !ok {
					results[name] = "timeout"
				}
			}
			mu.Unlock()
			final = snapshot()
		}

		status := "ready"
		code := http.StatusOK
		for _, res := range final {
			if res != "ok" {
				status = "not_ready"
				code = http.StatusServiceUnavailable
				break
			}
		}
		WriteJSON(w, code, readyResponse{Status: status, Checks: final})
	}
}
