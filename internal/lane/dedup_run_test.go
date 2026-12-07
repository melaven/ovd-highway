package lane

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"ovd/internal/domain"
)

func discardDedupLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// unreachableRedis returns a client pointed at a port that was bound and
// immediately released, so every command fails fast with connection
// refused. MaxRetries -1 disables go-redis's retry backoff.
func unreachableRedis(t *testing.T) *redis.Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return redis.NewClient(&redis.Options{
		Addr:         addr,
		MaxRetries:   -1,
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
	})
}

// When Redis is unreachable the dedup check fails and Run must bypass:
// the signal is forwarded downstream rather than dropped.
func TestDeduplicatorRunBypassesOnRedisError(t *testing.T) {
	rdb := unreachableRedis(t)
	defer rdb.Close()

	d := NewDeduplicator(rdb, time.Minute, discardDedupLog())
	in := make(chan domain.RawSignal, 1)
	out := make(chan domain.RawSignal, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx, in, out) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	sig := domain.RawSignal{ID: "s1", Source: "reddit", Text: "need a go developer for api work"}
	select {
	case in <- sig:
	case <-time.After(2 * time.Second):
		t.Fatal("could not enqueue signal")
	}

	select {
	case got := <-out:
		if got.ID != "s1" {
			t.Fatalf("forwarded signal ID = %q, want s1", got.ID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("signal was not forwarded on redis error")
	}
}

// Release and MarkSeen surface Redis errors to their callers.
func TestDeduplicatorStoreOpsReturnErrorOnDeadRedis(t *testing.T) {
	rdb := unreachableRedis(t)
	defer rdb.Close()

	d := NewDeduplicator(rdb, time.Minute, discardDedupLog())
	sig := domain.RawSignal{ID: "s1", Source: "reddit", Text: "need a go developer for api work"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := d.Release(ctx, sig); err == nil {
		t.Error("Release on dead redis returned nil, want error")
	}
	if err := d.MarkSeen(ctx, sig); err == nil {
		t.Error("MarkSeen on dead redis returned nil, want error")
	}
}

// Run drains a closed input channel and returns nil.
func TestDeduplicatorRunReturnsOnClosedInput(t *testing.T) {
	rdb := unreachableRedis(t)
	defer rdb.Close()

	d := NewDeduplicator(rdb, time.Minute, discardDedupLog())
	in := make(chan domain.RawSignal)
	out := make(chan domain.RawSignal, 1)
	close(in)

	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(context.Background(), in, out) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after input channel closed")
	}
}
