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
