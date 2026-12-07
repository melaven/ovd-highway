package dlq

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

type fakeRetryStore struct {
	mu             sync.Mutex
	due            []RetryRecord
	fetchErr       error
	resolveErr     error
	failErr        error
	resolved       []string
	failed         []failCall
	resolvedCh     chan string
	failedCh       chan failCall
	resolveAttempt chan struct{}
	fetchNow       time.Time
	maxRetries     int
	limit          int
}

type failCall struct {
	id         string
	retryCount int
	next       time.Time
	reason     string
}

func (f *fakeRetryStore) FetchDue(ctx context.Context, now time.Time, maxRetries, limit int) ([]RetryRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetchNow = now
	f.maxRetries = maxRetries
	f.limit = limit
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	return f.due, nil
}

func (f *fakeRetryStore) Resolve(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resolveAttempt != nil {
		select {
		case f.resolveAttempt <- struct{}{}:
		default:
		}
	}
	if f.resolveErr != nil {
		return f.resolveErr
	}
	f.resolved = append(f.resolved, id)
	if f.resolvedCh != nil {
		f.resolvedCh <- id
	}
	return nil
}

func (f *fakeRetryStore) Fail(ctx context.Context, id string, retryCount int, nextRetryAt time.Time, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return f.failErr
	}
	call := failCall{id: id, retryCount: retryCount, next: nextRetryAt, reason: reason}
	f.failed = append(f.failed, call)
	if f.failedCh != nil {
		f.failedCh <- call
	}
	return nil
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestWorkerResolvesSuccessfulRecord(t *testing.T) {
	store := &fakeRetryStore{
		due:        []RetryRecord{{ID: "r1", Source: "reddit", Payload: []byte(`{"id":"s1"}`), RetryCount: 1}},
		resolvedCh: make(chan string, 1),
	}
	processed := make(chan RetryRecord, 1)
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error {
		processed <- rec
		return nil
	}, WorkerOptions{Interval: time.Hour, BatchSize: 5, MaxRetries: 3, BaseBackoff: time.Minute}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = w.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case <-store.resolvedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not resolve the record")
	}
	cancel()
	<-done

	if got := <-processed; got.ID != "r1" {
		t.Fatalf("processed = %+v", got)
	}
	if len(store.resolved) != 1 || store.resolved[0] != "r1" {
		t.Fatalf("resolved = %v", store.resolved)
	}
	if len(store.failed) != 0 {
		t.Fatalf("failed = %+v", store.failed)
	}
	if store.maxRetries != 3 || store.limit != 5 {
		t.Errorf("FetchDue args maxRetries=%d limit=%d", store.maxRetries, store.limit)
	}
}

func TestWorkerSchedulesRetryWithBackoff(t *testing.T) {
	before := time.Now()
	store := &fakeRetryStore{
		due:      []RetryRecord{{ID: "r2", RetryCount: 2}},
		failedCh: make(chan failCall, 1),
	}
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error {
		return errors.New("llm still 429")
	}, WorkerOptions{Interval: time.Hour, BatchSize: 5, MaxRetries: 5, BaseBackoff: time.Minute, MaxBackoff: time.Hour}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = w.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-store.failedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not schedule the retry")
	}
	cancel()
	<-done

	if len(store.failed) != 1 {
		t.Fatalf("failed calls = %+v", store.failed)
	}
	fc := store.failed[0]
	if fc.retryCount != 3 {
		t.Errorf("retryCount = %d, want 3", fc.retryCount)
	}
	// base(1m) * 2^2 = 4m + jitter[0,1m) => between 4m and 5m
	minDelay := 4 * time.Minute
	maxDelay := 5 * time.Minute
	if fc.next.Before(before.Add(minDelay)) || fc.next.After(time.Now().Add(maxDelay)) {
		t.Errorf("next_retry_at = %v, want ~%v..%v from now", fc.next, minDelay, maxDelay)
	}
}

func TestWorkerFetchErrorDoesNotPanic(t *testing.T) {
	store := &fakeRetryStore{fetchErr: errors.New("db gone")}
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error { return nil },
		WorkerOptions{Interval: time.Hour}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// Run returns only on ctx cancel; fetch error is logged and skipped.
	_ = w.Run(ctx)
}

func TestNewWorkerRequiresArgs(t *testing.T) {
	log := testLogger()
	store := &fakeRetryStore{}
	proc := func(ctx context.Context, rec RetryRecord) error { return nil }

	if _, err := NewWorker(nil, proc, WorkerOptions{}, log); err == nil {
		t.Error("NewWorker(nil store) succeeded, want error")
	}
	if _, err := NewWorker(store, nil, WorkerOptions{}, log); err == nil {
		t.Error("NewWorker(nil processor) succeeded, want error")
	}
	if _, err := NewWorker(store, proc, WorkerOptions{}, nil); err == nil {
		t.Error("NewWorker(nil logger) succeeded, want error")
	}
}

func TestNewWorkerAppliesDefaults(t *testing.T) {
	store := &fakeRetryStore{}
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error { return nil },
		WorkerOptions{}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if w.opts.Interval != 30*time.Second {
		t.Errorf("Interval = %v, want 30s", w.opts.Interval)
	}
	if w.opts.BatchSize != 10 {
		t.Errorf("BatchSize = %d, want 10", w.opts.BatchSize)
	}
	if w.opts.MaxRetries != 5 {
		t.Errorf("MaxRetries = %d, want 5", w.opts.MaxRetries)
	}
	if w.opts.BaseBackoff != time.Minute {
		t.Errorf("BaseBackoff = %v, want 1m", w.opts.BaseBackoff)
	}
	if w.opts.MaxBackoff != time.Hour {
		t.Errorf("MaxBackoff = %v, want 1h", w.opts.MaxBackoff)
	}
}

func TestWorkerNextRetryAtCapsAtMaxBackoff(t *testing.T) {
	w, err := NewWorker(&fakeRetryStore{}, func(ctx context.Context, rec RetryRecord) error { return nil },
		WorkerOptions{BaseBackoff: time.Minute, MaxBackoff: 10 * time.Minute}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	before := time.Now()
	// retryCount 20 -> shift capped at 10 -> 1m<<10 overflows past MaxBackoff.
	next := w.nextRetryAt(20)
	maxDelay := 10*time.Minute + time.Minute // MaxBackoff + max jitter (BaseBackoff)
	if next.After(before.Add(maxDelay)) {
		t.Errorf("nextRetryAt(20) = %v, exceeds MaxBackoff+jitter bound %v", next, maxDelay)
	}
	if next.Before(before.Add(10 * time.Minute)) {
		t.Errorf("nextRetryAt(20) = %v, want at least MaxBackoff out", next)
	}
}

func TestWorkerStopsBatchOnCancel(t *testing.T) {
	processed := make(chan string, 4)
	store := &fakeRetryStore{
		due: []RetryRecord{
			{ID: "r1"}, {ID: "r2"}, {ID: "r3"},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error {
		processed <- rec.ID
		cancel() // cancel after the first record
		return nil
	}, WorkerOptions{Interval: time.Hour, BatchSize: 10}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	w.processBatch(ctx)

	select {
	case id := <-processed:
		if id != "r1" {
			t.Fatalf("first processed = %q, want r1", id)
		}
	case <-time.After(time.Second):
		t.Fatal("first record was not processed")
	}
	select {
	case id := <-processed:
		t.Fatalf("record %q processed after ctx cancel", id)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWorkerStoreErrorsDoNotStopWorker(t *testing.T) {
	store := &fakeRetryStore{
		due:            []RetryRecord{{ID: "r1"}},
		resolveErr:     errors.New("delete failed"),
		resolveAttempt: make(chan struct{}, 1),
	}
	w, err := NewWorker(store, func(ctx context.Context, rec RetryRecord) error { return nil },
		WorkerOptions{Interval: time.Hour}, testLogger())
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = w.Run(ctx) }()

	// Wait until the worker actually attempted Resolve (which fails), so the
	// assertion below exercises the error path instead of racing the timer.
	select {
	case <-store.resolveAttempt:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not attempt Resolve")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop on cancel")
	}
	if len(store.resolved) != 0 {
		t.Fatalf("resolved = %v, want none on Resolve error", store.resolved)
	}
}

func TestPostgresRetryStoreFetchDueResolveFail(t *testing.T) {
	store, mock := newMockStore(t)
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM dead_letter_signals`)).
		WithArgs(sqlmock.AnyArg(), 5, 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "source", "raw_payload", "error_reason", "retry_count", "dedupe_key"}).
			AddRow("11111111-1111-1111-1111-111111111111", "reddit", []byte(`{"id":"s1"}`), "boom", 1, "dk-1"))

	recs, err := store.FetchDue(context.Background(), now, 5, 10)
	if err != nil {
		t.Fatalf("FetchDue: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("FetchDue returned %d records, want 1", len(recs))
	}
	rec := recs[0]
	if rec.ID != "11111111-1111-1111-1111-111111111111" || rec.Source != "reddit" ||
		rec.RetryCount != 1 || rec.DedupeKey != "dk-1" || string(rec.Payload) != `{"id":"s1"}` {
		t.Fatalf("unexpected record: %+v", rec)
	}

	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM dead_letter_signals WHERE id = $1::uuid`)).
		WithArgs("11111111-1111-1111-1111-111111111111").
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.Resolve(context.Background(), rec.ID); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	next := now.Add(time.Minute)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE dead_letter_signals SET retry_count`)).
		WithArgs("11111111-1111-1111-1111-111111111111", 2, next, "still failing").
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.Fail(context.Background(), rec.ID, 2, next, "still failing"); err != nil {
		t.Fatalf("Fail: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}
