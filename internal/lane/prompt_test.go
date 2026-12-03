package lane

import (
	"strings"
	"testing"
)

func TestDefaultSystemPrompt(t *testing.T) {
	if DefaultSystemPrompt == "" {
		t.Fatal("DefaultSystemPrompt is empty")
	}
	if DefaultSystemPrompt != systemPrompt {
		t.Fatal("DefaultSystemPrompt must alias systemPrompt")
	}
	for _, marker := range []string{
		"<order>",
		"job_type",
		"detected_job_type",
		"draft_proposal",
		"is_relevant",
	} {
		if !strings.Contains(DefaultSystemPrompt, marker) {
			t.Errorf("system prompt missing %q marker", marker)
		}
	}
}

func TestUserMessageWrapsOrder(t *testing.T) {
	msg := userMessage("Нужен парсер на Go", "freelance")

	wantPrefix := "job_type: freelance\n<order>\n"
	if !strings.HasPrefix(msg, wantPrefix) {
		t.Fatalf("message missing job_type/order prefix, got: %q", msg)
	}
	if !strings.HasSuffix(msg, "\n</order>") {
		t.Fatalf("message missing closing </order> tag, got: %q", msg)
	}
	if !strings.Contains(msg, "Нужен парсер на Go") {
		t.Fatal("order text not interpolated into message")
	}
}

func TestUserMessageDefaultsJobType(t *testing.T) {
	msg := userMessage("some text", "")
	if !strings.HasPrefix(msg, "job_type: unknown\n") {
		t.Fatalf("empty jobType must default to 'unknown', got: %q", msg)
	}
}

func TestUserMessagePreservesSpecialCharacters(t *testing.T) {
	text := "Price: $500 <b>urgent</b> & \"quotes\"\nnewline\ttab"
	msg := userMessage(text, "vacancy")

	// The order body must be passed through verbatim between the tags.
	start := strings.Index(msg, "<order>\n") + len("<order>\n")
	end := strings.LastIndex(msg, "\n</order>")
	if got := msg[start:end]; got != text {
		t.Fatalf("order body mutated:\n got: %q\nwant: %q", got, text)
	}
}

func TestUserMessageEmptyText(t *testing.T) {
	msg := userMessage("", "freelance")
	want := "job_type: freelance\n<order>\n\n</order>"
	if msg != want {
		t.Fatalf("empty text: got %q, want %q", msg, want)
	}
}

func TestUserMessageLongTextNotTruncated(t *testing.T) {
	long := strings.Repeat("x", 10000)
	msg := userMessage(long, "freelance")
	if !strings.Contains(msg, long) {
		t.Fatal("long order text was truncated or altered")
	}
}
