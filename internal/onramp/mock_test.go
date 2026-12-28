package onramp

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"ovd/internal/domain"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func fixedMockClock() time.Time { return fixedOnrampTime }

func fastMock() *MockSource {
	return newMockSource(testLogger(), time.Millisecond, fixedMockClock)
}

func TestMockSourceName(t *testing.T) {
	if got := NewMockSource(testLogger()).Name(); got != "mock" {
		t.Fatalf("Name() = %q, want %q", got, "mock")
	}
}

func TestMockSourceEmitsFirstSignalImmediately(t *testing.T) {
	out := make(chan domain.RawSignal, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- newMockSource(testLogger(), 20*time.Second, fixedMockClock).Start(ctx, out)
	}()

	select {
	case sig := <-out:
		assertMockSignal(t, sig, "mock_freelance", "freelance")
	case <-time.After(2 * time.Second):
		t.Fatal("first mock signal was not emitted promptly")
	}
}

func TestMockSourceEmitsAllSignals(t *testing.T) {
	m := fastMock()
	out := make(chan domain.RawSignal, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- m.Start(ctx, out) }()

	wantSources := []string{"mock_freelance", "mock_vacancy", "mock_freelance"}
	wantJobTypes := []string{"freelance", "vacancy", "freelance"}
	seen := make(map[string]bool)

	deadline := time.After(5 * time.Second)
	for i := 0; i < 3; i++ {
		select {
		case sig := <-out:
			assertMockSignal(t, sig, wantSources[i], wantJobTypes[i])
			seen[sig.Source+":"+sig.JobType] = true
		case <-deadline:
			t.Fatalf("timed out waiting for signal %d", i)
		}
	}

	// Sources must be distinct enough to exercise dedup/qualification paths.
	if !seen["mock_freelance:freelance"] || !seen["mock_vacancy:vacancy"] {
		t.Fatalf("expected canned source/job_type combinations, got %v", seen)
	}
}

func TestMockSourceSignalsAreUnique(t *testing.T) {
	m := fastMock()
	out := make(chan domain.RawSignal, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() { _ = m.Start(ctx, out) }()

	ids := make(map[string]bool)
	for i := 0; i < 3; i++ {
		select {
		case sig := <-out:
			if ids[sig.ID] {
				t.Fatalf("duplicate signal ID %q", sig.ID)
			}
			ids[sig.ID] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for signal %d", i)
		}
	}
}

func TestMockSourceCancelBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	out := make(chan domain.RawSignal, 8)
	done := make(chan error, 1)
	go func() { done <- fastMock().Start(ctx, out) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned error on canceled ctx: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return after context cancellation")
	}

	// Start must return before emitting anything: both select cases would be
	// ready on a pre-cancelled context, so without an explicit ctx.Err() guard
	// a signal could leak nondeterministically.
	select {
	case sig := <-out:
		t.Fatalf("unexpected signal emitted after cancel: %+v", sig)
	default:
	}
}

func TestMockSourceCancelDuringIdle(t *testing.T) {
	m := fastMock()
	out := make(chan domain.RawSignal, 8)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- m.Start(ctx, out) }()

	// Drain all three canned signals; the source then idles on ctx.Done().
	for i := 0; i < 3; i++ {
		select {
		case <-out:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for signal %d", i)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned error on cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return after cancel while idling")
	}
}

func assertMockSignal(t *testing.T, sig domain.RawSignal, wantSource, wantJobType string) {
	t.Helper()

	if _, err := uuid.Parse(sig.ID); err != nil {
		t.Fatalf("signal ID %q is not a valid UUID: %v", sig.ID, err)
	}
	if sig.Source != wantSource {
		t.Fatalf("Source = %q, want %q", sig.Source, wantSource)
	}
	if sig.JobType != wantJobType {
		t.Fatalf("JobType = %q, want %q", sig.JobType, wantJobType)
	}
	if sig.URL == "" {
		t.Fatal("signal URL is empty")
	}
	if sig.Text == "" {
		t.Fatal("signal Text is empty")
	}
	if sig.ReceivedAt.IsZero() {
		t.Fatal("signal ReceivedAt is zero")
	}
	if !sig.ReceivedAt.Equal(fixedOnrampTime) {
		t.Fatalf("signal ReceivedAt = %v, want %v", sig.ReceivedAt, fixedOnrampTime)
	}
}
