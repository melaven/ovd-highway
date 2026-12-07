package lane

import (
	"testing"

	"ovd/internal/domain"
)

func TestDedupKeyDeterministic(t *testing.T) {
	a := domain.RawSignal{Source: "reddit", Text: "Need a  Go\n developer for API work"}
	b := domain.RawSignal{Source: "reddit", Text: "need a go developer for api work"}
	if DedupKey(a) != DedupKey(b) {
		t.Error("case/whitespace variants produced different keys")
	}
}

func TestDedupKeyDiffersBySourceAndText(t *testing.T) {
	base := domain.RawSignal{Source: "reddit", Text: "same text here"}
	otherSource := base
	otherSource.Source = "hh"
	otherText := base
	otherText.Text = "different text here"

	if DedupKey(base) == DedupKey(otherSource) {
		t.Error("different sources produced same key")
	}
	if DedupKey(base) == DedupKey(otherText) {
		t.Error("different texts produced same key")
	}
}

// strings.Fields splits on any unicode whitespace, so NBSP and
// ideographic space normalize identically to ASCII space.
func TestDedupKeyUnicodeWhitespace(t *testing.T) {
	ascii := domain.RawSignal{Source: "reddit", Text: "need a go developer"}
	nbsp := domain.RawSignal{Source: "reddit", Text: "need a go developer"}
	ideo := domain.RawSignal{Source: "reddit", Text: "need a　go　developer"}
	tabs := domain.RawSignal{Source: "reddit", Text: "need\ta\ngo\ndeveloper"}

	if DedupKey(ascii) != DedupKey(nbsp) {
		t.Error("NBSP variant produced a different key")
	}
	if DedupKey(ascii) != DedupKey(ideo) {
		t.Error("ideographic-space variant produced a different key")
	}
	if DedupKey(ascii) != DedupKey(tabs) {
		t.Error("tab/newline variant produced a different key")
	}
}

// Normalization lowercases and collapses whitespace but does NOT strip
// punctuation: "go," and "go" are distinct keys by design.
func TestDedupKeyKeepsPunctuation(t *testing.T) {
	a := domain.RawSignal{Source: "reddit", Text: "need a go developer,"}
	b := domain.RawSignal{Source: "reddit", Text: "need a go developer"}
	if DedupKey(a) == DedupKey(b) {
		t.Error("punctuation variant produced same key, want distinct")
	}
}

// Unicode case folding applies before hashing.
func TestDedupKeyUnicodeCaseFolding(t *testing.T) {
	upper := domain.RawSignal{Source: "reddit", Text: "НУЖЕН GO РАЗРАБОТЧИК"}
	lower := domain.RawSignal{Source: "reddit", Text: "нужен go разработчик"}
	if DedupKey(upper) != DedupKey(lower) {
		t.Error("Cyrillic/Latin case variants produced different keys")
	}
}

// Empty text still yields a stable, well-formed key.
func TestDedupKeyEmptyText(t *testing.T) {
	a := DedupKey(domain.RawSignal{Source: "reddit", Text: ""})
	b := DedupKey(domain.RawSignal{Source: "reddit", Text: "   "})
	if a == "" {
		t.Error("empty text produced empty key")
	}
	if a != b {
		t.Error("empty and whitespace-only texts produced different keys")
	}
}
