package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestCheckOrigin(t *testing.T) {
	tests := []struct {
		name    string
		origin  string
		allowed string
		want    bool
	}{
		{"empty origin allowed", "", "", true},
		{"localhost http", "http://localhost:5173", "", true},
		{"localhost https", "https://localhost:3000", "", true},
		{"localhost without port", "http://localhost", "", true},
		{"127.0.0.1", "http://127.0.0.1:8080", "", true},
		{"127.0.0.1 https without port", "https://127.0.0.1", "", true},
		{"ipv6 loopback", "http://[::1]:5173", "", true},
		{"ipv6 loopback without port", "http://[::1]", "", true},
		{"userinfo rejected", "http://user@localhost:8080", "", false},
		{"non-http scheme rejected", "ftp://localhost:8080", "", false},
		{"spoofed port suffix rejected", "http://localhost:8080.evil.com", "", false},
		{"foreign origin rejected", "https://evil.example.com", "", false},
		{"allowlist exact match", "https://app.example.com", "https://app.example.com", true},
		{"allowlist no partial match", "https://app.example.com.evil.com", "https://app.example.com", false},
		{"allowlist ignores whitespace", "https://app.example.com", " https://app.example.com , https://other.example ", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WS_ALLOWED_ORIGINS", tt.allowed)
			req := httptest.NewRequest(http.MethodGet, "/ws", nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if got := checkOrigin(req); got != tt.want {
				t.Errorf("checkOrigin(%q) = %v, want %v", tt.origin, got, tt.want)
			}
		})
	}
}

func startHub(t *testing.T) (*Hub, context.CancelFunc) {
	t.Helper()
	h := NewHub(testLogger())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return h, cancel
}

func TestHubBroadcastDeliversToRegisteredClient(t *testing.T) {
	h, _ := startHub(t)

	c := &wsClient{hub: h, send: make(chan []byte, sendBufSize)}
	registerAndSync(t, h, c)

	h.Broadcast(map[string]string{"type": "lead", "id": "l1"})

	// Stray probe broadcasts from registerAndSync may still be in flight;
	// skip them until the lead payload arrives.
	deadline := time.Now().Add(2 * time.Second)
	for {
		select {
		case msg := <-c.send:
			var decoded map[string]string
			if err := json.Unmarshal(msg, &decoded); err != nil {
				t.Fatalf("broadcast payload is not JSON: %v", err)
			}
			if decoded["type"] != "lead" {
				continue
			}
			if decoded["id"] != "l1" {
				t.Fatalf("unexpected payload: %v", decoded)
			}
			return
		case <-time.After(50 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("client did not receive broadcast")
			}
		}
	}
}

// registerAndSync registers c with the hub and waits until the hub has
// actually processed the registration (proven by a probe broadcast being
// delivered into c.send). Hub.Run's select may process a broadcast before a
// pending register, so the probe is retried until it lands.
func registerAndSync(t *testing.T, h *Hub, c *wsClient) {
	t.Helper()
	h.register <- c
	deadline := time.Now().Add(2 * time.Second)
probeLoop:
	for {
		h.Broadcast(map[string]string{"type": "probe"})
		select {
		case <-c.send:
			break probeLoop
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("hub did not deliver probe to registered client")
		}
	}

	// Broadcasts enqueued before the register was processed may still be in
	// flight; drain c.send until it stays empty so callers observe only the
	// messages they send afterwards.
	for {
		select {
		case _, ok := <-c.send:
			if !ok {
				return
			}
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func TestHubUnregisterClosesSendChannel(t *testing.T) {
	h, _ := startHub(t)

	c := &wsClient{hub: h, send: make(chan []byte, sendBufSize)}
	registerAndSync(t, h, c)
	h.unregister <- c

	// Skip any stray probe messages; the channel must eventually close.
	deadline := time.Now().Add(2 * time.Second)
	for {
		select {
		case _, ok := <-c.send:
			if !ok {
				return
			}
		case <-time.After(50 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("send channel was not closed after unregister")
			}
		}
	}
}

func TestHubDropsSlowConsumer(t *testing.T) {
	h, _ := startHub(t)

	c := &wsClient{hub: h, send: make(chan []byte, sendBufSize)}
	registerAndSync(t, h, c)

	// Fill the send buffer completely without reading: the consumer must stay
	// "slow" until the hub evaluates the broadcast, otherwise draining frees
	// the slot and the message is delivered instead of dropped.
	fillSendBuffer(c)
	h.Broadcast(map[string]string{"type": "lead"})

	// Do not read yet: draining would free slots before the hub evaluates the
	// broadcast and the message would be delivered instead of dropped. Wait
	// for Run to process the broadcast against the still-full buffer.
	time.Sleep(300 * time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for {
		select {
		case _, ok := <-c.send:
			if !ok {
				return
			}
		case <-time.After(50 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("slow consumer send channel was not closed")
			}
		}
	}
}

// fillSendBuffer pushes messages until c.send is full. A stray broadcast
// processed while the buffer is full closes the channel, which would make a
// send panic; that is recovered and treated as "already full/closed".
func fillSendBuffer(c *wsClient) {
	defer func() { _ = recover() }()
	for {
		select {
		case c.send <- []byte("filler"):
		default:
			return
		}
	}
}

func TestHubBroadcastUnmarshalableValueIsSkipped(t *testing.T) {
	h, _ := startHub(t)

	c := &wsClient{hub: h, send: make(chan []byte, sendBufSize)}
	h.register <- c

	// json.Marshal of a func value fails; Broadcast must not panic or
	// deliver anything.
	h.Broadcast(func() {})

	select {
	case msg := <-c.send:
		t.Fatalf("unexpected message delivered: %s", msg)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestServeWSDeliversBroadcastOverWebSocket(t *testing.T) {
	h, _ := startHub(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeWS(h, w, r)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("websocket dial: %v (status %v)", err, resp)
	}
	defer conn.Close()

	// The server registers the client asynchronously after the upgrade, and
	// broadcasts sent before that are dropped. Keep broadcasting until the
	// client receives one; a single read deadline is used because a read
	// timeout corrupts the connection for all future reads.
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				h.Broadcast(map[string]string{"type": "probe"})
			}
		}
	}()
	defer close(stop)

	// Skip non-probe frames (e.g. an initial history snapshot); the deadline
	// only fires after 5s of complete silence.
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		mt, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("client never received a broadcast: %v", err)
		}
		if mt == websocket.TextMessage && strings.Contains(string(msg), "probe") {
			return
		}
	}
}

func TestServeWSRejectsPlainHTTP(t *testing.T) {
	h, _ := startHub(t)
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	rec := httptest.NewRecorder()
	ServeWS(h, rec, req)
	if rec.Code == http.StatusSwitchingProtocols {
		t.Fatal("plain HTTP request was upgraded")
	}
}

// After Hub.Run returns, a new WebSocket client must be rejected promptly:
// register is unbuffered and done is closed, so ServeWS closes the conn
// instead of queueing a client that no one will ever service.
func TestServeWSRejectsClientAfterHubShutdown(t *testing.T) {
	h := NewHub(testLogger())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Run(ctx)
	}()
	cancel()
	<-done

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeWS(h, w, r)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer conn.Close()

	// The upgrade itself succeeds; the server must then close the connection
	// because the hub is gone. A leaked client would keep the conn open.
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected connection to be closed after hub shutdown")
	}
}
