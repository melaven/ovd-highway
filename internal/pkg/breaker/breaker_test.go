package breaker

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

func failFunc() func() error {
	return func() error { return errBoom }
}

func okFunc() func() error {
	return func() error { return nil }
}

func TestClosedToOpenAfterThreshold(t *testing.T) {
	b := New(Options{FailureThreshold: 5, Cooldown: time.Minute})

	for i := 0; i < 4; i++ {
		if err := b.Execute(failFunc()); !errors.Is(err, errBoom) {
			t.Fatalf("call %d: expected errBoom, got %v", i, err)
		}
		if b.State() != Closed {
			t.Fatalf("call %d: state = %v, want closed", i, b.State())
		}
	}

	if err := b.Execute(failFunc()); !errors.Is(err, errBoom) {
		t.Fatalf("5th call: expected errBoom, got %v", err)
	}
	if b.State() != Open {
		t.Fatalf("state = %v, want open", b.State())
	}

	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("open circuit: expected ErrOpen, got %v", err)
	}
}

func TestSuccessResetsFailureCount(t *testing.T) {
	b := New(Options{FailureThreshold: 3, Cooldown: time.Minute})

	b.Execute(failFunc())
	b.Execute(failFunc())
	if err := b.Execute(okFunc()); err != nil {
		t.Fatalf("ok call: %v", err)
	}
	if got := b.ConsecutiveFailures(); got != 0 {
		t.Fatalf("failures = %d, want 0", got)
	}

	b.Execute(failFunc())
	b.Execute(failFunc())
	if b.State() != Closed {
		t.Fatalf("state = %v, want closed after reset", b.State())
	}
}

func TestOpenToHalfOpenToClosed(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{
		FailureThreshold: 2,
		Cooldown:         60 * time.Second,
		Now:              clock,
	})

	b.Execute(failFunc())
	b.Execute(failFunc())
	if b.State() != Open {
		t.Fatalf("state = %v, want open", b.State())
	}

	// Still inside cooldown: rejected.
	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("cooldown: expected ErrOpen, got %v", err)
	}

	// Advance past cooldown: half-open probe allowed.
	now.Add(int64(61 * time.Second))
	if err := b.Execute(okFunc()); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if b.State() != Closed {
		t.Fatalf("state = %v, want closed after successful probe", b.State())
	}
}

func TestHalfOpenProbeFailureReopens(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{
		FailureThreshold: 1,
		Cooldown:         10 * time.Second,
		Now:              clock,
	})

	b.Execute(failFunc())
	if b.State() != Open {
		t.Fatalf("state = %v, want open", b.State())
	}

	now.Add(int64(11 * time.Second))
	if err := b.Execute(failFunc()); !errors.Is(err, errBoom) {
		t.Fatalf("probe: expected errBoom, got %v", err)
	}
	if b.State() != Open {
		t.Fatalf("state = %v, want open after failed probe", b.State())
	}

	// Reopened: immediate calls rejected again until next cooldown.
	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("reopened: expected ErrOpen, got %v", err)
	}
}

func TestHalfOpenAllowsSingleProbe(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{
		FailureThreshold: 1,
		Cooldown:         time.Second,
		Now:              clock,
	})

	b.Execute(failFunc())
	now.Add(int64(2 * time.Second))

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = b.Execute(func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("concurrent probe: expected ErrOpen, got %v", err)
	}
	close(release)
	<-done
}

func TestStaleRequestDoesNotResolveHalfOpen(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{
		FailureThreshold: 1,
		Cooldown:         time.Second,
		Now:              clock,
	})

	// A request admitted in Closed that blocks inside req().
	staleEntered := make(chan struct{})
	staleRelease := make(chan struct{})
	staleDone := make(chan struct{})
	go func() {
		defer close(staleDone)
		_ = b.Execute(func() error {
			close(staleEntered)
			<-staleRelease
			return nil
		})
	}()
	<-staleEntered

	// Trip the circuit open, then move past cooldown.
	if err := b.Execute(failFunc()); !errors.Is(err, errBoom) {
		t.Fatalf("trip: %v", err)
	}
	if b.State() != Open {
		t.Fatalf("state = %v, want open", b.State())
	}
	now.Add(int64(2 * time.Second))

	// The half-open probe starts and blocks.
	probeEntered := make(chan struct{})
	probeRelease := make(chan struct{})
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		_ = b.Execute(func() error {
			close(probeEntered)
			<-probeRelease
			return nil
		})
	}()
	<-probeEntered

	// Stale Closed-admitted request finishes mid-probe: must be ignored.
	close(staleRelease)
	<-staleDone

	if got := b.State(); got != HalfOpen {
		t.Fatalf("state = %v, want half-open (stale result leaked)", got)
	}
	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("second probe while one in flight: expected ErrOpen, got %v", err)
	}

	// Probe completes successfully -> Closed.
	close(probeRelease)
	<-probeDone
	if got := b.State(); got != Closed {
		t.Fatalf("state = %v, want closed", got)
	}
}

func TestPanicCountsAsFailure(t *testing.T) {
	b := New(Options{FailureThreshold: 1, Cooldown: time.Minute})

	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected panic to propagate")
			}
		}()
		_ = b.Execute(func() error { panic("kaboom") })
	}()

	if b.State() != Open {
		t.Fatalf("state = %v, want open after panic", b.State())
	}
}

// While the half-open probe is blocked inside req, State must report
// HalfOpen — the transition is only observable during the probe window.
func TestOpenToHalfOpenStateVisible(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{FailureThreshold: 1, Cooldown: time.Second, Now: clock})
	b.Execute(failFunc())
	now.Add(int64(2 * time.Second))

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = b.Execute(func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if got := b.State(); got != HalfOpen {
		t.Fatalf("state during probe = %v, want half-open", got)
	}
	close(release)
	<-done
	if got := b.State(); got != Closed {
		t.Fatalf("state after probe = %v, want closed", got)
	}
}

// The cooldown check is `now.Sub(openedAt) < cooldown`: exactly at the
// boundary the probe must be admitted, one nanosecond earlier it must not.
func TestCooldownBoundaryExact(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{FailureThreshold: 1, Cooldown: 10 * time.Second, Now: clock})
	openedAt := now.Load()
	b.Execute(failFunc())

	// One nanosecond before cooldown expiry: still open.
	now.Store(openedAt + int64(10*time.Second) - 1)
	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("before cooldown: expected ErrOpen, got %v", err)
	}

	// Exactly at cooldown: the half-open probe is admitted.
	now.Store(openedAt + int64(10*time.Second))
	if err := b.Execute(okFunc()); err != nil {
		t.Fatalf("at cooldown boundary: %v", err)
	}
	if got := b.State(); got != Closed {
		t.Fatalf("state = %v, want closed after boundary probe", got)
	}
}

// Zero-value Options must fall back to the documented defaults:
// FailureThreshold 5 and Cooldown 60s.
func TestDefaultOptionsBehavior(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{Now: clock})

	for i := 0; i < 4; i++ {
		b.Execute(failFunc())
	}
	if got := b.State(); got != Closed {
		t.Fatalf("after 4 failures state = %v, want closed (default threshold 5)", got)
	}
	b.Execute(failFunc())
	if got := b.State(); got != Open {
		t.Fatalf("after 5 failures state = %v, want open", got)
	}

	// Default cooldown is 60s: 59s still rejects, 61s admits a probe.
	now.Add(int64(59 * time.Second))
	if err := b.Execute(okFunc()); !errors.Is(err, ErrOpen) {
		t.Fatalf("59s into 60s cooldown: expected ErrOpen, got %v", err)
	}
	now.Add(int64(2 * time.Second))
	if err := b.Execute(okFunc()); err != nil {
		t.Fatalf("past default cooldown: %v", err)
	}
	if got := b.State(); got != Closed {
		t.Fatalf("state = %v, want closed", got)
	}
}

// A failed probe reopens the circuit; after a second cooldown a new
// probe must be able to close it again — recovery is repeatable.
func TestReopenRecoveryCycle(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{FailureThreshold: 1, Cooldown: 10 * time.Second, Now: clock})

	b.Execute(failFunc())
	if got := b.State(); got != Open {
		t.Fatalf("state = %v, want open", got)
	}

	// First probe fails -> reopen.
	now.Add(int64(11 * time.Second))
	b.Execute(failFunc())
	if got := b.State(); got != Open {
		t.Fatalf("state after failed probe = %v, want open", got)
	}

	// Second cooldown elapses -> new probe succeeds -> closed.
	now.Add(int64(11 * time.Second))
	if err := b.Execute(okFunc()); err != nil {
		t.Fatalf("second probe: %v", err)
	}
	if got := b.State(); got != Closed {
		t.Fatalf("state = %v, want closed after recovery", got)
	}
}

// Stress: many goroutines Execute mixed outcomes while the clock
// advances and readers poll State/ConsecutiveFailures. Assertions are
// limited to invariants that must hold regardless of scheduling.
func TestConcurrentStressMixed(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	clock := func() time.Time { return time.Unix(0, now.Load()) }

	b := New(Options{
		FailureThreshold: 3,
		Cooldown:         time.Millisecond,
		Now:              clock,
	})

	const workers = 32
	const iters = 25

	stop := make(chan struct{})
	var clockWg sync.WaitGroup
	clockWg.Add(1)
	go func() {
		defer clockWg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				now.Add(int64(time.Millisecond))
				runtime.Gosched()
			}
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < iters; j++ {
				fail := (i+j)%3 == 0
				_ = b.Execute(func() error {
					if fail {
						return errBoom
					}
					return nil
				})
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < workers*iters; j++ {
				_ = b.State()
				_ = b.ConsecutiveFailures()
			}
		}()
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("concurrent stress deadlocked")
	}
	close(stop)
	clockWg.Wait()

	switch b.State() {
	case Closed, Open, HalfOpen:
	default:
		t.Fatalf("invalid final state %v", b.State())
	}
	if got := b.ConsecutiveFailures(); got < 0 {
		t.Fatalf("consecutiveFailures = %d, want >= 0", got)
	}
}

func TestConcurrentExecute(t *testing.T) {
	b := New(Options{FailureThreshold: 50, Cooldown: time.Minute})

	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = b.Execute(func() error {
					if i%2 == 0 {
						return errBoom
					}
					return nil
				})
			}
		}(i)
	}
	wg.Wait()

	// State must be consistent; no data race reported under -race.
	_ = b.State()
	_ = b.ConsecutiveFailures()
}
