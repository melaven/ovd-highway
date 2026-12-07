package onramp

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ovd/internal/domain"
)

// Compile-time assertions that all sources satisfy the Connector contract.
var (
	_ Connector = (*MockSource)(nil)
	_ Connector = (*HHConnector)(nil)
	_ Connector = (*RedditConnector)(nil)
	_ Connector = (*MTProtoSource)(nil)
	_ Connector = (*RSSConnector)(nil)
)

func TestConnectorNames(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name string
		c    Connector
		want string
	}{
		{"mock", NewMockSource(log), "mock"},
		{"hh", NewHHConnector(), "hh"},
		{"reddit", NewRedditConnector(), "reddit"},
		{"rss", NewRSSConnectorFor("https://example.com/feed.xml"), "rss"},
	}
	for _, tt := range tests {
		if got := tt.c.Name(); got != tt.want {
			t.Errorf("%s connector Name() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestNewHHConnectorForEndpoint(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{"default query", "", "https://api.hh.ru/vacancies?text=developer&per_page=10"},
		{"blank query", "   ", "https://api.hh.ru/vacancies?text=developer&per_page=10"},
		{"custom query", "golang", "https://api.hh.ru/vacancies?text=golang&per_page=10"},
		{"query is url-escaped", "c++ & rust", "https://api.hh.ru/vacancies?text=c%2B%2B+%26+rust&per_page=10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewHHConnectorFor(tt.query).endpoint; got != tt.want {
				t.Errorf("endpoint = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewRedditConnectorForEndpoint(t *testing.T) {
	if got := NewRedditConnector().endpoint; got != redditPostsURL {
		t.Errorf("default endpoint = %q, want %q", got, redditPostsURL)
	}
	got := NewRedditConnectorFor("golang").endpoint
	want := "https://oauth.reddit.com/r/golang/new.json"
	if got != want {
		t.Errorf("custom endpoint = %q, want %q", got, want)
	}
}

func TestNewRSSConnectorForEndpoint(t *testing.T) {
	feed := "https://example.com/feed.xml"
	got := NewRSSConnectorFor(feed)
	if got.endpoint != feed {
		t.Errorf("endpoint = %q, want %q", got.endpoint, feed)
	}
	if got.Name() != "rss" {
		t.Errorf("Name() = %q, want %q", got.Name(), "rss")
	}
	// Whitespace around the URL is trimmed.
	if padded := NewRSSConnectorFor("  " + feed + "  "); padded.endpoint != feed {
		t.Errorf("padded endpoint = %q, want %q", padded.endpoint, feed)
	}
}

func TestNormalizeSubreddit(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"bare name", "forhire", "forhire"},
		{"r/ prefix", "r/forhire", "forhire"},
		{"leading slash r/", "/r/forhire", "forhire"},
		{"full URL", "https://www.reddit.com/r/forhire", "forhire"},
		{"full URL with new.json", "https://www.reddit.com/r/forhire/new.json", "forhire"},
		{"trailing slash", "forhire/", "forhire"},
		{"surrounding whitespace", "  forhire  ", "forhire"},
		{"underscore ok", "test_sub", "test_sub"},
		{"empty", "", ""},
		{"whitespace only", "   ", ""},
		{"too long", strings.Repeat("a", 22), ""},
		{"exactly 21", strings.Repeat("a", 21), strings.Repeat("a", 21)},
		{"invalid char dash", "for-hire", ""},
		{"invalid char space inside", "for hire", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeSubreddit(tt.in); got != tt.want {
				t.Errorf("normalizeSubreddit(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCleanHHSnippet(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"strips highlight tags", "Requires <highlighttext>Go</highlighttext> experience", "Requires Go experience"},
		{"unescapes html entities", "Tom &amp; Jerry &lt;3", "Tom & Jerry <3"},
		{"trims whitespace", "  spaced  ", "spaced"},
		{"empty", "", ""},
		{"plain text unchanged", "no tags here", "no tags here"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanHHSnippet(tt.in); got != tt.want {
				t.Errorf("cleanHHSnippet(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestFilterNonEmpty(t *testing.T) {
	// Empty and whitespace-only strings are dropped.
	got := filterNonEmpty("a", "", "b")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("filterNonEmpty = %v, want [a b]", got)
	}
	got = filterNonEmpty("a", "  ", "b")
	if len(got) != 2 {
		t.Fatalf("filterNonEmpty kept whitespace-only value: %v", got)
	}
	if got := filterNonEmpty(); len(got) != 0 {
		t.Fatalf("filterNonEmpty() = %v, want empty", got)
	}
}

func TestFormatHHSalaryBranches(t *testing.T) {
	from, to := 100000, 150000
	tests := []struct {
		name   string
		salary *hhSalary
		want   string
	}{
		{"from only", &hhSalary{From: &from, Currency: "RUR"}, "from 100000 RUR"},
		{"to only", &hhSalary{To: &to}, "up to 150000"},
		{"range no currency", &hhSalary{From: &from, To: &to}, "100000 - 150000"},
		{"no amounts", &hhSalary{Currency: "USD"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatHHSalary(tt.salary); got != tt.want {
				t.Errorf("formatHHSalary() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRedditTokenManagerUserAgent(t *testing.T) {
	t.Setenv("REDDIT_USER", "")
	m := newRedditTokenManager(&http.Client{Timeout: time.Second})
	if got, want := m.userAgent(), "windows:ovd-highway:v1.0.0 (by /u/melaven)"; got != want {
		t.Errorf("userAgent() = %q, want %q", got, want)
	}

	t.Setenv("REDDIT_USER", "customuser")
	m = newRedditTokenManager(&http.Client{Timeout: time.Second})
	if got, want := m.userAgent(), "windows:ovd-highway:v1.0.0 (by /u/customuser)"; got != want {
		t.Errorf("userAgent() = %q, want %q", got, want)
	}
}

func TestRedditTokenManagerGetTokenCaches(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Method != http.MethodPost {
			t.Errorf("token method = %q, want POST", r.Method)
		}
		_, _ = w.Write([]byte(`{"access_token":"tok-123","expires_in":3600}`))
	}))
	defer server.Close()

	m := newRedditTokenManager(server.Client())
	m.tokenURL = server.URL
	m.clientID = "id"
	m.clientSecret = "secret"

	ctx := context.Background()
	tok1, err := m.getToken(ctx)
	if err != nil {
		t.Fatalf("getToken: %v", err)
	}
	tok2, err := m.getToken(ctx)
	if err != nil {
		t.Fatalf("getToken second call: %v", err)
	}
	if tok1 != "tok-123" || tok2 != "tok-123" {
		t.Fatalf("tokens = %q, %q; want cached tok-123", tok1, tok2)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("token endpoint called %d times, want 1 (cached)", got)
	}
}

func TestRedditTokenManagerGetTokenError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
	}))
	defer server.Close()

	m := newRedditTokenManager(server.Client())
	m.tokenURL = server.URL
	m.clientID = "bad"
	m.clientSecret = "bad"

	if _, err := m.getToken(context.Background()); err == nil {
		t.Fatal("getToken succeeded on 401, want error")
	}
}

func TestHHConnectorPollHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errors":[{"value":"forbidden"}]}`))
	}))
	defer server.Close()

	c := NewHHConnector()
	c.client = server.Client()
	c.endpoint = server.URL

	err := c.poll(context.Background(), make(chan domain.RawSignal))
	if err == nil {
		t.Fatal("poll succeeded on HTTP 403, want error")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("poll error = %v, want status 403 mentioned", err)
	}
}
