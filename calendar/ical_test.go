package calendar

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// unfold kehrt das Falten um (RFC 5545 3.1).
func unfold(s string) string { return strings.ReplaceAll(s, "\r\n ", "") }

func TestFoldKeepsLinesWithin75Octets(t *testing.T) {
	t.Parallel()
	// Arrange
	value := strings.Repeat("abcdefghij", 20)
	var w writer

	// Act
	w.line("DESCRIPTION", value)

	// Assert
	out := w.b.String()
	if !strings.HasSuffix(out, "\r\n") {
		t.Fatalf("line does not end with CRLF: %q", out)
	}
	for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
		if len(l) > maxLineOctets {
			t.Errorf("line has %d octets: %q", len(l), l)
		}
	}
	if got := unfold(out); got != "DESCRIPTION:"+value+"\r\n" {
		t.Errorf("unfolded = %q", got)
	}
}

func TestFoldNeverSplitsAMultibyteCharacter(t *testing.T) {
	t.Parallel()
	// Arrange: "ü" hat zwei Oktette, "€" drei; jede Grenze kommt einmal vor
	for _, r := range []string{"ü", "€", "😀"} {
		value := strings.Repeat(r, 80)
		var w writer

		// Act
		w.text("SUMMARY", value)

		// Assert
		out := w.b.String()
		for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
			if len(l) > maxLineOctets {
				t.Errorf("%s: line has %d octets", r, len(l))
			}
			if !utf8.ValidString(l) {
				t.Errorf("%s: line splits a character: %q", r, l)
			}
		}
		if got := unfold(out); got != "SUMMARY:"+value+"\r\n" {
			t.Errorf("%s: unfolded = %q", r, got)
		}
	}
}

func TestShortLineIsNotFolded(t *testing.T) {
	t.Parallel()
	var w writer
	w.line("VERSION", "2.0")
	if got := w.b.String(); got != "VERSION:2.0\r\n" {
		t.Errorf("got %q", got)
	}
}

func TestEscapeText(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"plain text", "plain text"},
		{`a\b`, `a\\b`},
		{"a;b,c", `a\;b\,c`},
		{"line one\nline two", `line one\nline two`},
		{"windows\r\nbreak", `windows\nbreak`},
		{"bell\x07 and del\x7f and tab\t", "bell and del and tab\t"},
		{"stray\rreturn", "strayreturn"},
	}
	for _, tt := range tests {
		if got := escapeText(tt.in); got != tt.want {
			t.Errorf("escapeText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
