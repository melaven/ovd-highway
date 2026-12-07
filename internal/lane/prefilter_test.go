package lane

import (
	"strings"
	"testing"
)

func TestPassesPreFilter(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{name: "empty", text: "", want: false},
		{name: "whitespace", text: " \n\t ", want: false},
		{name: "too short", text: "Need a developer", want: false},
		{name: "blacklisted term", text: "We need a WordPress developer for this project.", want: false},
		{name: "low budget", text: "Build a website for 3000 руб.", want: false},
		{name: "valid request", text: "We need an experienced Go engineer to build a data integration service with PostgreSQL.", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PassesPreFilter(tt.text); got != tt.want {
				t.Errorf("PassesPreFilter(%q) = %t, want %t", tt.text, got, tt.want)
			}
		})
	}
}

func TestPassesPreFilterBudgetBoundaries(t *testing.T) {
	pad := "Нужен опытный инженер для разработки внутреннего сервиса. " // >40 runes
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"budget 4999 rejected", pad + "Бюджет 4999 руб.", false},
		{"budget 5000 accepted", pad + "Бюджет 5000 руб.", true},
		{"budget 100000 accepted", pad + "Оплата 100000 RUR", true},
		{"ruble sign variant", pad + "Оплата 3000 ₽", false},
		{"rub latin variant", pad + "Оплата 3000 rub", false},
		{"amount without currency ignored", pad + "Проект оценивается в 3000, детали позже", true},
		{"zero budget ignored", pad + "Бюджет 0 руб., детали позже", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PassesPreFilter(tt.text); got != tt.want {
				t.Errorf("PassesPreFilter(%q) = %t, want %t", tt.text, got, tt.want)
			}
		})
	}
}

func TestPassesPreFilterLengthBoundary(t *testing.T) {
	// Exactly 40 runes passes the length gate (subject to other rules).
	exact := strings.Repeat("a", 40)
	if !PassesPreFilter(exact) {
		t.Error("40-rune text rejected, want pass")
	}
	if PassesPreFilter(strings.Repeat("a", 39)) {
		t.Error("39-rune text accepted, want reject")
	}
}

// The length gate counts runes, not bytes: 40 Cyrillic runes are 80 bytes
// and must pass, 39 must fail.
func TestPassesPreFilterMultibyteLengthBoundary(t *testing.T) {
	if !PassesPreFilter(strings.Repeat("я", 40)) {
		t.Error("40 Cyrillic runes rejected, want pass")
	}
	if PassesPreFilter(strings.Repeat("я", 39)) {
		t.Error("39 Cyrillic runes accepted, want reject")
	}
}

// Stop-word matching is case-insensitive across scripts.
func TestPassesPreFilterCaseInsensitiveStopWords(t *testing.T) {
	pad := "Нужен опытный инженер для разработки внутреннего сервиса. "
	for _, word := range []string{"WORDPRESS", "WordPress", "БИТРИКС", "Тильда", "1С"} {
		text := pad + "Ищем специалиста: " + word + " для проекта."
		if PassesPreFilter(text) {
			t.Errorf("stop word %q in mixed case accepted, want reject", word)
		}
	}
}

// Malformed UTF-8 must not panic; invalid bytes count as runes for the
// length gate and pass through the keyword checks untouched.
func TestPassesPreFilterMalformedUTF8(t *testing.T) {
	text := "Need a Go developer for API integration work. " + string([]byte{0xff, 0xfe, 0x80})
	if !PassesPreFilter(text) {
		t.Error("malformed UTF-8 text rejected, want pass")
	}
	short := "short" + string([]byte{0xff, 0xfe})
	if PassesPreFilter(short) {
		t.Error("short malformed UTF-8 text accepted, want reject")
	}
}

// The prefilter is keyword/length-only: non-Latin scripts with no
// stop words pass once long enough.
func TestPassesPreFilterUnicodeOnlyText(t *testing.T) {
	if !PassesPreFilter(strings.Repeat("🔥🚀", 25)) {
		t.Error("emoji-only text of 50 runes rejected, want pass")
	}
	if !PassesPreFilter(strings.Repeat("д", 40)) {
		t.Error("Cyrillic-only text of 40 runes rejected, want pass")
	}
}

func TestPassesPreFilterBudgetEdgeCases(t *testing.T) {
	pad := "Нужен опытный инженер для разработки внутреннего сервиса. "
	tests := []struct {
		name string
		text string
		want bool
	}{
		// Atoi overflow yields budget 0 -> amount ignored -> passes.
		// (Semantically fine: an astronomically large budget is attractive.)
		{"huge amount overflow", pad + "Бюджет 99999999999999999999 руб.", true},
		// Leading zeros still parse to the real amount -> rejected.
		{"leading zeros", pad + "Бюджет 00003000 руб.", false},
		// Amount embedded in a longer digit run is a different number.
		{"large valid amount", pad + "Бюджет 150000 руб.", true},
		// Whitespace-obfuscated low budgets must still parse and reject:
		// tab inside the digits, NBSP inside the digits, NBSP before
		// the currency token.
		{"tab inside digits", pad + "Бюджет 4\t000 руб.", false},
		{"nbsp inside digits", pad + "Бюджет 4\u00a0000 руб.", false},
		{"nbsp before currency", pad + "Бюджет 4\u00a0000\u00a0руб.", false},
		// Same obfuscation on a high budget still passes.
		{"tab high budget", pad + "Бюджет 50\t000 руб.", true},
		{"nbsp high budget", pad + "Бюджет 50\u00a0000\u00a0руб.", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PassesPreFilter(tt.text); got != tt.want {
				t.Errorf("PassesPreFilter(%q) = %t, want %t", tt.text, got, tt.want)
			}
		})
	}
}
