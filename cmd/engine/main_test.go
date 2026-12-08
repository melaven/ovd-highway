package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLLMConcurrency(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{"empty uses default", "", defaultQualifierWorkers},
		{"valid value", "5", 5},
		{"minimum clamp", "1", 1},
		{"above ceiling clamps", "50", maxQualifierWorkers},
		{"non-numeric uses default", "abc", defaultQualifierWorkers},
		{"zero uses default", "0", defaultQualifierWorkers},
		{"negative uses default", "-2", defaultQualifierWorkers},
		{"whitespace trimmed", " 7 ", 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LLM_CONCURRENCY", tt.value)
			if got := llmConcurrency(); got != tt.want {
				t.Errorf("llmConcurrency() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTGSessionPath(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"unset uses default", "", "session.json"},
		{"custom path", "/data/tg.session", "/data/tg.session"},
		{"relative custom path", "state/session.json", "state/session.json"},
		{"whitespace falls back to default", "   ", "session.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TG_SESSION_PATH", tt.value)
			if got := tgSessionPath(); got != tt.want {
				t.Errorf("tgSessionPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPositiveAPIID(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{"valid", "12345", 12345, false},
		{"minimum positive", "1", 1, false},
		{"zero rejected", "0", 0, true},
		{"negative rejected", "-5", 0, true},
		{"non-numeric rejected", "abc", 0, true},
		{"empty rejected", "", 0, true},
		{"whitespace trimmed by caller", "  42  ", 42, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := positiveAPIID(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("positiveAPIID(%q) = %d, want error", tt.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("positiveAPIID(%q): %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("positiveAPIID(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

func TestListenAddr(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{"unset uses default", "", ":8080", false},
		{"whitespace uses default", "   ", ":8080", false},
		{"explicit port", ":9090", ":9090", false},
		{"host and port", "127.0.0.1:8080", "127.0.0.1:8080", false},
		{"non-numeric port rejected", "foo:bar", "", true},
		{"zero port rejected", ":0", "", true},
		{"out-of-range port rejected", ":99999", "", true},
		{"missing port rejected", "localhost", "", true},
		{"empty port rejected", "localhost:", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WS_ADDR", tt.value)
			got, err := listenAddr()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("listenAddr() = %q, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("listenAddr(): %v", err)
			}
			if got != tt.want {
				t.Errorf("listenAddr() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequireEnvAllPresent(t *testing.T) {
	t.Setenv("TEST_ENV_A", "alpha")
	t.Setenv("TEST_ENV_B", "beta")

	env, err := requireEnv("TEST_ENV_A", "TEST_ENV_B")
	if err != nil {
		t.Fatalf("requireEnv: %v", err)
	}
	if env["TEST_ENV_A"] != "alpha" || env["TEST_ENV_B"] != "beta" {
		t.Fatalf("env = %v", env)
	}
}

func TestRequireEnvMissing(t *testing.T) {
	t.Setenv("TEST_ENV_PRESENT", "yes")

	_, err := requireEnv("TEST_ENV_PRESENT", "TEST_ENV_MISSING_A", "TEST_ENV_MISSING_B")
	if err == nil {
		t.Fatal("requireEnv succeeded with missing vars, want error")
	}
	if !strings.Contains(err.Error(), "TEST_ENV_MISSING_A") ||
		!strings.Contains(err.Error(), "TEST_ENV_MISSING_B") {
		t.Fatalf("error %q does not name missing vars", err)
	}
	if strings.Contains(err.Error(), "TEST_ENV_PRESENT") {
		t.Fatalf("error %q wrongly names a present var", err)
	}
}

func TestRequireEnvEmptyValueCountsAsMissing(t *testing.T) {
	t.Setenv("TEST_ENV_EMPTY", "")

	_, err := requireEnv("TEST_ENV_EMPTY")
	if err == nil {
		t.Fatal("requireEnv accepted empty value, want error")
	}
}

func TestRequireEnvWhitespaceOnlyCountsAsMissing(t *testing.T) {
	t.Setenv("TEST_ENV_WS", "   \t  ")

	_, err := requireEnv("TEST_ENV_WS")
	if err == nil {
		t.Fatal("requireEnv accepted whitespace-only value, want error")
	}
}

func TestRequireEnvTrimsSurroundingWhitespace(t *testing.T) {
	t.Setenv("TEST_ENV_PADDED", "  padded-value  ")

	env, err := requireEnv("TEST_ENV_PADDED")
	if err != nil {
		t.Fatalf("requireEnv: %v", err)
	}
	if env["TEST_ENV_PADDED"] != "padded-value" {
		t.Fatalf("env value = %q, want trimmed %q", env["TEST_ENV_PADDED"], "padded-value")
	}
}

func TestRequireEnvDuplicateKeys(t *testing.T) {
	t.Setenv("TEST_ENV_DUP", "value")

	env, err := requireEnv("TEST_ENV_DUP", "TEST_ENV_DUP")
	if err != nil {
		t.Fatalf("requireEnv with duplicate key: %v", err)
	}
	if env["TEST_ENV_DUP"] != "value" {
		t.Fatalf("env = %v", env)
	}
}

func TestStageClosesOutputOnReturn(t *testing.T) {
	out := make(chan int, 4)
	fn := stage(out, func() error {
		out <- 1 // stage must not interfere with in-flight sends
		return nil
	})

	done := make(chan error, 1)
	go func() { done <- fn() }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stage fn: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stage did not return")
	}

	// The deferred close must have run: buffered value drains, then closed.
	if v := <-out; v != 1 {
		t.Fatalf("out value = %d, want 1", v)
	}
	if _, ok := <-out; ok {
		t.Fatal("out channel still open after stage returned")
	}
}

func TestStagePropagatesError(t *testing.T) {
	out := make(chan int)
	want := errors.New("pipeline boom")
	fn := stage(out, func() error { return want })

	if err := fn(); !errors.Is(err, want) {
		t.Fatalf("stage err = %v, want %v", err, want)
	}
	if _, ok := <-out; ok {
		t.Fatal("out channel still open after error return")
	}
}

func TestStageWaitsForFn(t *testing.T) {
	out := make(chan int)
	release := make(chan struct{})
	fn := stage(out, func() error {
		<-release
		return nil
	})

	done := make(chan struct{})
	go func() { defer close(done); _ = fn() }()

	select {
	case <-done:
		t.Fatal("stage returned before fn completed")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stage did not return after fn completed")
	}
}
