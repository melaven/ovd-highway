package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var fixedLeadTestTime = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func TestValidLeadStatus(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"new", "new", true},
		{"contacted", "contacted", true},
		{"archived", "archived", true},
		{"uppercase accepted", "NEW", true},
		{"mixed case with spaces", "  Contacted  ", true},
		{"empty", "", false},
		{"unknown", "deleted", false},
		{"partial match", "newly", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidLeadStatus(tt.in); got != tt.want {
				t.Errorf("ValidLeadStatus(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestLeadStatusConstants(t *testing.T) {
	// Constants must stay lowercase single words: they are persisted and
	// compared case-insensitively via ValidLeadStatus.
	for _, s := range []string{LeadStatusNew, LeadStatusContacted, LeadStatusArchived} {
		if s != strings.ToLower(s) {
			t.Errorf("lead status %q is not lowercase", s)
		}
		if !ValidLeadStatus(s) {
			t.Errorf("lead status %q fails ValidLeadStatus", s)
		}
	}
}

func TestRawSignalJSONRoundTrip(t *testing.T) {
	now := fixedLeadTestTime
	in := RawSignal{
		ID:         "sig-1",
		Source:     "hh",
		URL:        "https://hh.ru/vacancy/1",
		Text:       "Нужен Go-разработчик",
		Budget:     "100000 - 150000 RUR",
		ReceivedAt: now,
		JobType:    "vacancy",
	}

	data, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var out RawSignal
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if out != in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", out, in)
	}
}

func TestRawSignalBudgetOmittedWhenEmpty(t *testing.T) {
	data, err := json.Marshal(RawSignal{ID: "s", Source: "x", Text: "t", ReceivedAt: fixedLeadTestTime, JobType: "freelance"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(data), "budget") {
		t.Fatalf("empty budget should be omitted, got %s", data)
	}
}

func TestQualificationJSONShape(t *testing.T) {
	q := Qualification{
		IsRelevant:      true,
		Score:           8,
		EstimatedBudget: "Не указан",
		PainPoints:      "Ручная обработка заказов",
		DraftProposal:   "Здравствуйте! ...",
		TechStack:       []string{"Go", "PostgreSQL"},
		DetectedJobType: "freelance",
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal to map: %v", err)
	}
	for _, key := range []string{"is_relevant", "score", "estimated_budget", "pain_points", "draft_proposal", "tech_stack", "detected_job_type"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("Qualification JSON missing key %q: %s", key, data)
		}
	}
}

func TestQualifiedLeadJSONRoundTrip(t *testing.T) {
	now := fixedLeadTestTime
	in := QualifiedLead{
		Signal: RawSignal{
			ID: "sig-9", Source: "reddit", URL: "https://reddit.com/x",
			Text: "Hiring Go dev", ReceivedAt: now, JobType: "freelance",
		},
		Qualification: Qualification{
			IsRelevant: true, Score: 7, DetectedJobType: "freelance",
			TechStack: []string{"Go"},
		},
		QualifiedAt: now,
		JobType:     "freelance",
		Status:      LeadStatusNew,
	}

	data, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var out QualifiedLead
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if out.Signal.ID != in.Signal.ID || out.Qualification.Score != 7 ||
		out.JobType != "freelance" || out.Status != LeadStatusNew {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", out, in)
	}
	if len(out.Qualification.TechStack) != 1 || out.Qualification.TechStack[0] != "Go" {
		t.Fatalf("tech_stack lost in round trip: %v", out.Qualification.TechStack)
	}
}

func TestQualifiedLeadStatusOmittedWhenEmpty(t *testing.T) {
	data, err := json.Marshal(QualifiedLead{
		Signal:        RawSignal{ID: "s", ReceivedAt: fixedLeadTestTime, JobType: "freelance"},
		Qualification: Qualification{},
		QualifiedAt:   fixedLeadTestTime,
		JobType:       "freelance",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(data), "status") {
		t.Fatalf("empty status should be omitted, got %s", data)
	}
}
