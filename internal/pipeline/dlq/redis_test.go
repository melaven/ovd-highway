package dlq

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestNewRedisDedupRequiresClient(t *testing.T) {
	if _, err := NewRedisDedup(nil); err == nil {
		t.Fatal("NewRedisDedup(nil) succeeded, want error")
	}

	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { _ = rdb.Close() })

	d, err := NewRedisDedup(rdb)
	if err != nil {
		t.Fatalf("NewRedisDedup: %v", err)
	}
	if d == nil {
		t.Fatal("NewRedisDedup returned nil dedup store")
	}
}

// DeleteKey must surface Redis errors instead of swallowing them. The client
// points at a closed localhost port so the call fails fast without any live
// server.
func TestRedisDedupDeleteKeyPropagatesError(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 200 * time.Millisecond,
		MaxRetries:  -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })

	d, err := NewRedisDedup(rdb)
	if err != nil {
		t.Fatalf("NewRedisDedup: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := d.DeleteKey(ctx, "dedup:test-key"); err == nil {
		t.Fatal("DeleteKey succeeded against unreachable Redis, want error")
	}
}
