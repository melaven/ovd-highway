package onramp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// recordedMessage captures one sendMessage call hitting the fake Bot API.
type recordedMessage struct {
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
}

// fakeBotAPI returns an httptest server that answers Bot API calls and
// records sendMessage payloads.
func fakeBotAPI(t *testing.T) (*httptest.Server, func() []recordedMessage) {
	t.Helper()
	var mu sync.Mutex
	var sent []recordedMessage

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Bot API calls are multipart/form-data.
		_ = r.ParseMultipartForm(1 << 20)
		var rec recordedMessage
		if v := r.FormValue("chat_id"); v != "" {
			var id int64
			if _, err := fmt.Sscanf(v, "%d", &id); err == nil {
				rec.ChatID = id
			}
		}
		rec.Text = r.FormValue("text")
		mu.Lock()
		sent = append(sent, rec)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1,"date":0,"chat":{"id":99,"type":"private"},"text":"ok"}}`))
	}))
	t.Cleanup(srv.Close)

	return srv, func() []recordedMessage {
		mu.Lock()
		defer mu.Unlock()
		out := make([]recordedMessage, len(sent))
		copy(out, sent)
		return out
	}
}

func newTestControlBot(t *testing.T, adminID int64) (*ControlBot, func() []recordedMessage) {
	t.Helper()
	srv, sent := fakeBotAPI(t)
	b, err := bot.New("12345:test-token",
		bot.WithSkipGetMe(),
		bot.WithServerURL(srv.URL),
	)
	if err != nil {
		t.Fatalf("bot.New: %v", err)
	}
	src := NewMTProtoSource(1, "hash", "+10000000000", "", testLogger())
	return &ControlBot{
		b:       b,
		adminID: adminID,
		source:  src,
		log:     testLogger(),
	}, sent
}

func adminUpdate(text string) *models.Update {
	return &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 99, Type: "private"},
			Text: text,
		},
	}
}

func TestNewControlBotValidation(t *testing.T) {
	log := testLogger()
	src := NewMTProtoSource(1, "hash", "+10000000000", "", log)

	if _, err := NewControlBot("", 42, src, log); err == nil {
		t.Error("NewControlBot with empty token succeeded")
	}
	if _, err := NewControlBot("123:abc", 0, src, log); err == nil {
		t.Error("NewControlBot with zero admin id succeeded")
	}
	if _, err := NewControlBot("123:abc", 42, nil, log); err == nil {
		t.Error("NewControlBot with nil source succeeded")
	}
	if _, err := NewControlBot("123:abc", 42, src, nil); err == nil {
		t.Error("NewControlBot with nil logger succeeded")
	}
}

func TestControlCommandRe(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{"/add mychannel", true},
		// The registration regex is case-insensitive so mixed-case commands
		// reach handleUpdate (which lowercases the command name itself).
		{"/ADD mychannel", true},
		{"/List", true},
		{"/ReMoVe chan", true},
		{"/remove mychannel", true},
		{"/list", true},
		{"/remove@mybot mychannel", true},
		{"/listing", false},
		{"/addr", false},
		{"/add", true},
		{"hello /add x", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := controlCommandRe.MatchString(tt.text); got != tt.want {
			t.Errorf("controlCommandRe.MatchString(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestHandleUpdateIgnoresNonAdmin(t *testing.T) {
	c, sent := newTestControlBot(t, 99)

	foreign := &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 1, Type: "private"},
			Text: "/list",
		},
	}
	c.handleUpdate(context.Background(), c.b, foreign)

	// Group chat from the admin id is also ignored? No — gate is chat id
	// equality only; this documents that behavior.
	if got := sent(); len(got) != 0 {
		t.Fatalf("non-admin message produced replies: %+v", got)
	}
}

func TestHandleUpdateIgnoresMalformed(t *testing.T) {
	c, sent := newTestControlBot(t, 99)

	c.handleUpdate(context.Background(), c.b, &models.Update{})
	c.handleUpdate(context.Background(), c.b, &models.Update{
		Message: &models.Message{Chat: models.Chat{ID: 99, Type: "private"}, Text: ""},
	})
	c.handleUpdate(context.Background(), c.b, &models.Update{
		Message: &models.Message{Chat: models.Chat{ID: 99, Type: "private"}, Text: "just chatter"},
	})

	if got := sent(); len(got) != 0 {
		t.Fatalf("non-command messages produced replies: %+v", got)
	}
}

func TestCmdListEmptyWhitelist(t *testing.T) {
	c, sent := newTestControlBot(t, 99)
	c.cmdList(context.Background(), c.b, 99)

	got := sent()
	if len(got) != 1 {
		t.Fatalf("replies = %d, want 1", len(got))
	}
	if got[0].Text != "whitelist is empty" {
		t.Fatalf("reply = %q", got[0].Text)
	}
}

func TestCmdAddRequiresArgument(t *testing.T) {
	c, sent := newTestControlBot(t, 99)
	c.cmdAdd(context.Background(), c.b, 99, nil)

	got := sent()
	if len(got) != 1 || !strings.Contains(got[0].Text, "usage: /add") {
		t.Fatalf("replies = %+v", got)
	}
}

func TestCmdRemoveRequiresArgument(t *testing.T) {
	c, sent := newTestControlBot(t, 99)
	c.cmdRemove(context.Background(), c.b, 99, nil)

	got := sent()
	if len(got) != 1 || !strings.Contains(got[0].Text, "usage: /remove") {
		t.Fatalf("replies = %+v", got)
	}
}

func TestCmdAddFailsWhenClientNotReady(t *testing.T) {
	c, sent := newTestControlBot(t, 99)
	c.cmdAdd(context.Background(), c.b, 99, []string{"somechannel"})

	got := sent()
	if len(got) != 1 || !strings.HasPrefix(got[0].Text, "failed:") {
		t.Fatalf("replies = %+v", got)
	}
	if !strings.Contains(got[0].Text, "not ready") {
		t.Fatalf("reply = %q, want not-ready error", got[0].Text)
	}
}

func TestCmdRemoveFailsWhenClientNotReady(t *testing.T) {
	c, sent := newTestControlBot(t, 99)
	c.cmdRemove(context.Background(), c.b, 99, []string{"somechannel"})

	got := sent()
	if len(got) != 1 || !strings.HasPrefix(got[0].Text, "failed:") {
		t.Fatalf("replies = %+v", got)
	}
}

func TestHandleUpdateDispatchesAdminCommands(t *testing.T) {
	c, sent := newTestControlBot(t, 99)

	c.handleUpdate(context.Background(), c.b, adminUpdate("/list"))
	// handleUpdate itself lowercases the command, so mixed case works once
	// the (case-sensitive) registration regex has let it through.
	c.handleUpdate(context.Background(), c.b, adminUpdate("/Add"))

	got := sent()
	if len(got) != 2 {
		t.Fatalf("replies = %d, want 2", len(got))
	}
	if got[0].Text != "whitelist is empty" {
		t.Fatalf("first reply = %q", got[0].Text)
	}
	if !strings.Contains(got[1].Text, "usage: /add") {
		t.Fatalf("second reply = %q", got[1].Text)
	}
}
