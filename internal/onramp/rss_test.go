package onramp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ovd/internal/domain"
)

func TestRSSConnectorPollRSS2(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Freelance Tasks</title>
    <item>
      <title>Go backend &amp; PostgreSQL</title>
      <link>https://example.com/tasks/1</link>
      <description><![CDATA[<p>Need a <b>Go</b> developer.</p><p>Budget:&nbsp;50k</p>]]></description>
    </item>
    <item>
      <title>   </title>
      <link>https://example.com/tasks/empty</link>
    </item>
    <item>
      <title>Content encoded fallback</title>
      <guid>https://example.com/tasks/2</guid>
      <content:encoded><![CDATA[<div>Build Telegram bot<br/>Fast turnaround</div>]]></content:encoded>
    </item>
  </channel>
</rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != rssUserAgent {
			t.Errorf("unexpected User-Agent: %q", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()

	c := NewRSSConnectorFor(srv.URL)
	if c.Name() != "rss" {
		t.Fatalf("Name() = %q, want rss", c.Name())
	}

	signals := make(chan domain.RawSignal, 4)
	if err := c.poll(context.Background(), signals); err != nil {
		t.Fatalf("poll failed: %v", err)
	}
	close(signals)

	var got []domain.RawSignal
	for sig := range signals {
		got = append(got, sig)
	}
	if len(got) != 2 {
		t.Fatalf("got %d signals, want 2", len(got))
	}

	if got[0].Source != "rss" || got[0].JobType != "freelance" {
		t.Fatalf("unexpected signal metadata: %+v", got[0])
	}
	if got[0].URL != "https://example.com/tasks/1" {
		t.Fatalf("URL = %q", got[0].URL)
	}
	wantText0 := "Go backend & PostgreSQL\nNeed a Go developer.\nBudget: 50k"
	if got[0].Text != wantText0 {
		t.Fatalf("Text = %q, want %q", got[0].Text, wantText0)
	}

	if got[1].URL != "https://example.com/tasks/2" {
		t.Fatalf("GUID fallback URL = %q", got[1].URL)
	}
	wantText1 := "Content encoded fallback\nBuild Telegram bot\nFast turnaround"
	if got[1].Text != wantText1 {
		t.Fatalf("Text = %q, want %q", got[1].Text, wantText1)
	}
}

func TestRSSConnectorPollAtom(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Feed</title>
  <entry>
    <title>React + TypeScript dashboard</title>
    <link rel="self" href="https://example.com/api/entries/10"/>
    <link rel="alternate" href="https://example.com/entries/10"/>
    <summary type="html">&lt;p&gt;Dark minimalist UI&lt;/p&gt;</summary>
  </entry>
</feed>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()

	c := NewRSSConnectorFor(srv.URL)
	signals := make(chan domain.RawSignal, 2)
	if err := c.poll(context.Background(), signals); err != nil {
		t.Fatalf("poll failed: %v", err)
	}
	close(signals)

	sig := <-signals
	if sig.URL != "https://example.com/entries/10" {
		t.Fatalf("URL = %q, want alternate link", sig.URL)
	}
	if sig.Text != "React + TypeScript dashboard\nDark minimalist UI" {
		t.Fatalf("Text = %q", sig.Text)
	}
}

func TestRSSConnectorPollErrors(t *testing.T) {
	t.Run("empty endpoint", func(t *testing.T) {
		c := NewRSSConnectorFor("   ")
		if err := c.poll(context.Background(), make(chan domain.RawSignal, 1)); err == nil {
			t.Fatal("expected error for empty URL")
		}
	})

	t.Run("http 500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream down", http.StatusInternalServerError)
		}))
		defer srv.Close()

		c := NewRSSConnectorFor(srv.URL)
		err := c.poll(context.Background(), make(chan domain.RawSignal, 1))
		if err == nil || !strings.Contains(err.Error(), "HTTP status 500") {
			t.Fatalf("expected HTTP 500 error, got %v", err)
		}
	})

	t.Run("invalid xml", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not xml at all"))
		}))
		defer srv.Close()

		c := NewRSSConnectorFor(srv.URL)
		if err := c.poll(context.Background(), make(chan domain.RawSignal, 1)); err == nil {
			t.Fatal("expected XML decode error")
		}
	})

	t.Run("valid feed with zero items", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Empty</title></channel></rss>`))
		}))
		defer srv.Close()

		c := NewRSSConnectorFor(srv.URL)
		signals := make(chan domain.RawSignal, 1)
		if err := c.poll(context.Background(), signals); err != nil {
			t.Fatalf("poll: %v", err)
		}
		select {
		case sig := <-signals:
			t.Fatalf("unexpected signal: %+v", sig)
		default:
		}
	})

	t.Run("pre-cancelled context", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel/></rss>`))
		}))
		defer srv.Close()

		c := NewRSSConnectorFor(srv.URL)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := c.poll(ctx, make(chan domain.RawSignal, 1)); err == nil {
			t.Fatal("expected error on cancelled context")
		}
	})

	// Mid-request cancellation: the handler blocks until the request
	// context ends so srv.Close() never waits on a live handler.
	t.Run("cancel mid-request", func(t *testing.T) {
		entered := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			<-r.Context().Done()
		}))
		defer srv.Close()

		c := NewRSSConnectorFor(srv.URL)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := make(chan error, 1)
		go func() {
			done <- c.poll(ctx, make(chan domain.RawSignal, 1))
		}()

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("server handler was not reached")
		}
		cancel()

		select {
		case err := <-done:
			if err == nil {
				t.Fatal("expected error after mid-request cancel")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("poll did not return after cancel")
		}
	})
}
