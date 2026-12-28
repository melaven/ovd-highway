package onramp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"ovd/internal/domain"
	"ovd/internal/metrics"
	"ovd/internal/pkg/breaker"
)

func TestSanitizeChannelInput(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"Clean URL", "https://t.me/frilancetest", "https://t.me/frilancetest"},
		{"Markdown Link", "[Channel](https://t.me/frilancetest)", "https://t.me/frilancetest"},
		{"With Newlines", " \n t.me/frilancetest \t ", "t.me/frilancetest"},
		{"Invisible Chars", "t.me/frilancetest\u0000", "t.me/frilancetest"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeChannelInput(tt.input); got != tt.expected {
				t.Errorf("SanitizeChannelInput() = %q, want %q", got, tt.expected)
			}
		})
	}
}

func TestNormalizeTargetName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain username", "channel", "channel"},
		{"at prefix", "@channel", "channel"},
		{"t.me URL", "t.me/channel", "channel"},
		{"https t.me URL", "https://t.me/channel", "channel"},
		{"www.t.me URL", "www.t.me/channel", "channel"},
		{"https www.t.me URL", "https://www.t.me/channel", "channel"},
		{"telegram.me URL", "telegram.me/channel", "channel"},
		{"https telegram.me URL", "https://telegram.me/channel", "channel"},
		{"www.telegram.me URL", "www.telegram.me/channel", "channel"},
		{"t.me/s preview", "t.me/s/channel", "channel"},
		{"https t.me/s preview", "https://t.me/s/channel", "channel"},
		{"telegram.me/s preview", "telegram.me/s/channel", "channel"},
		{"query params", "t.me/channel?start=abc123", "channel"},
		{"https query params", "https://t.me/channel?start=abc123", "channel"},
		{"trailing slash", "t.me/channel/", "channel"},
		{"uppercase URL", "HTTPS://T.ME/Channel", "channel"},
		{"markdown link", "[chan](https://t.me/channel)", "channel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeTargetName(tt.input); got != tt.want {
				t.Errorf("normalizeTargetName(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseTargetChannelsSanitizesMarkdownLinks(t *testing.T) {
	got := parseTargetChannels("[Channel](https://t.me/frilancetest), t.me/another\u0000")
	want := []string{"frilancetest", "another"}
	if len(got) != len(want) {
		t.Fatalf("parseTargetChannels() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("parseTargetChannels()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func newTestMTProtoSource(t *testing.T) *MTProtoSource {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := NewMTProtoSource(1, "hash", "+10000000000", "session.test.json", log)
	m.allowedMu.Lock()
	m.allowed[12345] = "testchan"
	m.allowedMu.Unlock()
	return m
}

func albumMsg(text string, gid int64) *tg.Message {
	msg := &tg.Message{
		ID:      1,
		PeerID:  &tg.PeerChannel{ChannelID: 12345},
		Message: text,
	}
	if gid != 0 {
		msg.SetGroupedID(gid)
	}
	return msg
}

func TestHandleMessageDropsEmptyMediaPost(t *testing.T) {
	m := newTestMTProtoSource(t)
	out := make(chan domain.RawSignal, 1)

	m.handleMessage(context.Background(), albumMsg("", 0), out)
	m.handleMessage(context.Background(), albumMsg("   ", 0), out)

	if len(out) != 0 {
		t.Fatalf("empty media posts emitted %d signals, want 0", len(out))
	}
}

func TestHandleMessageAlbumDedup(t *testing.T) {
	m := newTestMTProtoSource(t)
	out := make(chan domain.RawSignal, 4)
	ctx := context.Background()

	// First album frame has no caption: dropped AND must not reserve gid.
	m.handleMessage(ctx, albumMsg("", 7), out)
	// Second frame carries the caption: emitted.
	m.handleMessage(ctx, albumMsg("real caption", 7), out)
	// Third frame in the same album: duplicate text/frame, dropped.
	m.handleMessage(ctx, albumMsg("another caption", 7), out)
	// A different album id is independent.
	m.handleMessage(ctx, albumMsg("other album", 9), out)

	if len(out) != 2 {
		t.Fatalf("album dedup emitted %d signals, want 2", len(out))
	}
	first := <-out
	second := <-out
	if first.Text != "real caption" || second.Text != "other album" {
		t.Fatalf("unexpected signals: %q, %q", first.Text, second.Text)
	}
}

var fixedOnrampTime = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func TestGroupedSeenCacheTTL(t *testing.T) {
	c := newGroupedSeenCache(50*time.Millisecond, 8)
	now := fixedOnrampTime

	if c.checkAndRecord(1, now) {
		t.Fatal("first record should return false")
	}
	if !c.checkAndRecord(1, now.Add(10*time.Millisecond)) {
		t.Fatal("second record within TTL should return true")
	}
	if c.checkAndRecord(1, now.Add(100*time.Millisecond)) {
		t.Fatal("record after TTL expiry should return false")
	}
}

func TestGroupedSeenCacheBounded(t *testing.T) {
	c := newGroupedSeenCache(time.Hour, 4)
	now := fixedOnrampTime
	for i := int64(0); i < 10; i++ {
		c.checkAndRecord(i, now)
	}
	c.mu.Lock()
	n := len(c.items)
	c.mu.Unlock()
	if n != 4 {
		t.Fatalf("cache size = %d, want bounded at 4", n)
	}
}

func prometheusCounter(t *testing.T, name string) uint64 {
	t.Helper()
	var buf bytes.Buffer
	if err := metrics.Default().WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.HasPrefix(line, name+" ") {
			var n uint64
			if _, err := fmt.Sscanf(line, name+" %d", &n); err == nil {
				return n
			}
		}
	}
	t.Fatalf("counter %s not found in exposition", name)
	return 0
}

func TestHandleMessageDropMetrics(t *testing.T) {
	m := newTestMTProtoSource(t)
	out := make(chan domain.RawSignal, 4)
	ctx := context.Background()

	emptyBefore := prometheusCounter(t, "ovd_tg_empty_media_dropped_total")
	dupBefore := prometheusCounter(t, "ovd_tg_album_duplicates_dropped_total")

	m.handleMessage(ctx, albumMsg("", 0), out)
	m.handleMessage(ctx, albumMsg("first caption", 42), out)
	m.handleMessage(ctx, albumMsg("duplicate frame", 42), out)

	if got := prometheusCounter(t, "ovd_tg_empty_media_dropped_total"); got != emptyBefore+1 {
		t.Fatalf("empty media counter = %d, want %d", got, emptyBefore+1)
	}
	if got := prometheusCounter(t, "ovd_tg_album_duplicates_dropped_total"); got != dupBefore+1 {
		t.Fatalf("album dup counter = %d, want %d", got, dupBefore+1)
	}
}

func TestGroupedSeenCacheConcurrent(t *testing.T) {
	const (
		goroutines   = 8
		overlapGids  = 10
		uniquePerGid = 20
	)
	c := newGroupedSeenCache(time.Hour, 4096)

	type result struct {
		gid  int64
		seen bool
	}
	results := make(chan result, goroutines*(overlapGids+uniquePerGid))
	now := fixedOnrampTime

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < overlapGids; i++ {
				gid := int64(i)
				results <- result{gid, c.checkAndRecord(gid, now)}
			}
			for i := 0; i < uniquePerGid; i++ {
				gid := int64(10000 + g*uniquePerGid + i)
				results <- result{gid, c.checkAndRecord(gid, now)}
			}
		}(g)
	}
	wg.Wait()
	close(results)

	firstSeen := make(map[int64]int)
	for r := range results {
		if r.gid < 10000 {
			if !r.seen {
				firstSeen[r.gid]++
			}
		} else if r.seen {
			t.Errorf("unique gid %d reported as already seen", r.gid)
		}
	}
	for gid := int64(0); gid < overlapGids; gid++ {
		if firstSeen[gid] != 1 {
			t.Errorf("overlapping gid %d recorded %d times, want exactly 1", gid, firstSeen[gid])
		}
	}

	c.mu.Lock()
	size := len(c.items)
	c.mu.Unlock()
	wantSize := overlapGids + goroutines*uniquePerGid
	if size != wantSize {
		t.Fatalf("cache size = %d, want %d", size, wantSize)
	}
	if size > c.max {
		t.Fatalf("cache size %d exceeds max %d", size, c.max)
	}
}

func TestAddTargetAndRemoveTargetNotReady(t *testing.T) {
	m := newTestMTProtoSource(t)
	ctx := context.Background()

	if id, err := m.AddTarget(ctx, "testchan"); err == nil || id != 0 || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("AddTarget with nil tgAPI = (%d, %v), want (0, not ready error)", id, err)
	}
	if removed, err := m.RemoveTarget(ctx, "testchan"); err == nil || removed || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("RemoveTarget with nil tgAPI = (%v, %v), want (false, not ready error)", removed, err)
	}

	m.tgAPI.Store(&tg.Client{})
	m.tgAPI.Store(nil)

	if id, err := m.AddTarget(ctx, "testchan"); err == nil || id != 0 || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("AddTarget after Store(nil) = (%d, %v), want (0, not ready error)", id, err)
	}
	if removed, err := m.RemoveTarget(ctx, "testchan"); err == nil || removed || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("RemoveTarget after Store(nil) = (%v, %v), want (false, not ready error)", removed, err)
	}
}

func TestRunSessionClearsTGAPIOnExit(t *testing.T) {
	m := newTestMTProtoSource(t)
	m.tgAPI.Store(&tg.Client{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := telegram.NewClient(1, "hash", telegram.Options{})
	out := make(chan domain.RawSignal, 1)

	_ = m.runSession(ctx, client, out)

	if got := m.tgAPI.Load(); got != nil {
		t.Fatalf("m.tgAPI.Load() after runSession exit = %v, want nil", got)
	}
}

func TestRunWithBreakerDeadlineExceeded(t *testing.T) {
	m := newTestMTProtoSource(t)
	m.breaker = breaker.New(breaker.Options{FailureThreshold: 1})
	m.runSessionFn = func(context.Context, *telegram.Client, chan<- domain.RawSignal) error {
		return context.DeadlineExceeded
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- m.runWithBreaker(ctx, nil, nil)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for m.breaker.State() != breaker.Open {
		if time.Now().After(deadline) {
			t.Fatalf("breaker did not open on context.DeadlineExceeded; failures=%d state=%s", m.breaker.ConsecutiveFailures(), m.breaker.State())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	if err := <-done; err != nil {
		t.Fatalf("runWithBreaker() error = %v, want nil", err)
	}
	if got := m.breaker.ConsecutiveFailures(); got != 1 {
		t.Fatalf("ConsecutiveFailures() = %d, want 1", got)
	}
}

func TestRunWithBreakerParentCanceled(t *testing.T) {
	m := newTestMTProtoSource(t)
	m.breaker = breaker.New(breaker.Options{FailureThreshold: 1})

	ctx, cancel := context.WithCancel(context.Background())
	m.runSessionFn = func(context.Context, *telegram.Client, chan<- domain.RawSignal) error {
		cancel()
		return context.Canceled
	}

	if err := m.runWithBreaker(ctx, nil, nil); err != nil {
		t.Fatalf("runWithBreaker() error = %v, want nil", err)
	}
	if got := m.breaker.ConsecutiveFailures(); got != 0 {
		t.Fatalf("ConsecutiveFailures() = %d, want 0", got)
	}
	if got := m.breaker.State(); got != breaker.Closed {
		t.Fatalf("breaker.State() = %s, want closed", got)
	}
}
