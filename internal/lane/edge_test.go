package lane

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"ovd/internal/domain"
)

func TestParseQualification(t *testing.T) {
	valid := `{"is_relevant":true,"score":8,"estimated_budget":"50k","pain_points":"x","draft_proposal":"y","tech_stack":["Go"],"detected_job_type":"freelance"}`

	tests := []struct {
		name    string
		raw     string
		wantErr string
		want    domain.Qualification
	}{
		{
			name: "bare json",
			raw:  valid,
			want: domain.Qualification{IsRelevant: true, Score: 8, EstimatedBudget: "50k", DraftProposal: "y", TechStack: []string{"Go"}, DetectedJobType: "freelance"},
		},
		{
			name: "json wrapped in prose",
			raw:  "Here is the result: " + valid + " hope this helps",
			want: domain.Qualification{IsRelevant: true, Score: 8, EstimatedBudget: "50k", DraftProposal: "y", TechStack: []string{"Go"}, DetectedJobType: "freelance"},
		},
		{
			name:    "empty output",
			raw:     "",
			wantErr: "no JSON object",
		},
		{
			name:    "no braces",
			raw:     "the model refused to answer",
			wantErr: "no JSON object",
		},
		{
			name:    "unbalanced braces",
			raw:     `{"score": 5`,
			wantErr: "no JSON object",
		},
		{
			name:    "invalid json inside braces",
			raw:     `{score: 5}`,
			wantErr: "unmarshal",
		},
		{
			name:    "score zero rejected",
			raw:     `{"is_relevant":false,"score":0}`,
			wantErr: "score out of range",
		},
		{
			name:    "score eleven rejected",
			raw:     `{"is_relevant":true,"score":11}`,
			wantErr: "score out of range",
		},
		{
			name: "score bounds accepted",
			raw:  `{"is_relevant":true,"score":1}`,
			want: domain.Qualification{IsRelevant: true, Score: 1},
		},
		{
			name: "score ten accepted",
			raw:  `{"is_relevant":true,"score":10}`,
			want: domain.Qualification{IsRelevant: true, Score: 10},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseQualification(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseQualification(%q) err = %v, want containing %q", tt.raw, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseQualification(%q): %v", tt.raw, err)
			}
			if got.Score != tt.want.Score || got.IsRelevant != tt.want.IsRelevant ||
				got.EstimatedBudget != tt.want.EstimatedBudget || got.DraftProposal != tt.want.DraftProposal ||
				got.DetectedJobType != tt.want.DetectedJobType {
				t.Fatalf("parseQualification = %+v, want %+v", got, tt.want)
			}
			if len(got.TechStack) != len(tt.want.TechStack) {
				t.Fatalf("tech_stack = %v, want %v", got.TechStack, tt.want.TechStack)
			}
		})
	}
}

func TestNormalizeEnforcesInvariants(t *testing.T) {
	t.Run("low score forces irrelevant", func(t *testing.T) {
		got := normalize(domain.Qualification{IsRelevant: true, Score: 3, DraftProposal: "pitch"}, 7)
		if got.IsRelevant {
			t.Error("score 3 must force IsRelevant=false")
		}
		if got.DraftProposal != "" {
			t.Error("irrelevant lead must not keep draft_proposal")
		}
	})

	t.Run("relevant below proposal threshold clears draft", func(t *testing.T) {
		got := normalize(domain.Qualification{IsRelevant: true, Score: 6, DraftProposal: "pitch"}, 7)
		if got.DraftProposal != "" {
			t.Error("score below proposal threshold must clear draft_proposal")
		}
		if !got.IsRelevant {
			t.Error("score 6 >= minRelevant must stay relevant")
		}
	})

	t.Run("relevant at threshold keeps draft", func(t *testing.T) {
		got := normalize(domain.Qualification{IsRelevant: true, Score: 7, DraftProposal: "pitch"}, 7)
		if got.DraftProposal != "pitch" {
			t.Error("score at threshold must keep draft_proposal")
		}
	})

	t.Run("blank budget defaults", func(t *testing.T) {
		got := normalize(domain.Qualification{IsRelevant: true, Score: 8, EstimatedBudget: "   "}, 7)
		if got.EstimatedBudget != "Не указан" {
			t.Errorf("EstimatedBudget = %q, want default", got.EstimatedBudget)
		}
	})

	t.Run("nil tech stack becomes empty slice", func(t *testing.T) {
		got := normalize(domain.Qualification{IsRelevant: true, Score: 8}, 7)
		if got.TechStack == nil {
			t.Error("TechStack is nil, want empty slice")
		}
	})
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("короткий", 100); got != "короткий" {
		t.Errorf("short string changed: %q", got)
	}
	if got := truncateRunes("abcdef", 3); got != "abc" {
		t.Errorf("truncateRunes = %q, want abc", got)
	}
	// Multi-byte runes must not be split mid-character.
	long := strings.Repeat("Я", 10)
	got := truncateRunes(long, 4)
	if got != "ЯЯЯЯ" {
		t.Errorf("truncateRunes multibyte = %q, want 4 runes", got)
	}
	if got := truncateRunes("", 5); got != "" {
		t.Errorf("empty string = %q", got)
	}
}

func TestIsRetryableClassification(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"context canceled permanent", context.Canceled, false},
		{"deadline exceeded retryable", context.DeadlineExceeded, true},
		{"io eof retryable", io.EOF, true},
		{"unexpected eof retryable", io.ErrUnexpectedEOF, true},
		{"status 429 retryable", &StatusError{Code: 429}, true},
		{"status 500 retryable", &StatusError{Code: 500}, true},
		{"status 503 retryable", &StatusError{Code: 503}, true},
		{"status 400 permanent", &StatusError{Code: 400}, false},
		{"status 404 permanent", &StatusError{Code: 404}, false},
		{"generic error permanent", errors.New("boom"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRetryable(tt.err); got != tt.want {
				t.Errorf("isRetryable(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
