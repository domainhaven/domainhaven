package registrar_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/registrar"
)

func TestCleanTextRemovesControlAndFormatCharacters(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		in    string
		limit int
		want  string
	}{
		"C0":              {"ok\x00\x1bx", 64, "ok  x"},
		"C1":              {"ok\u0080\u009fx", 64, "ok  x"},
		"bidi override":   {"ok\u202ex", 64, "ok x"},
		"zero width":      {"ok\u200bx", 64, "ok x"},
		"trimmed":         {"  ok  ", 64, "ok"},
		"invalid UTF-8":   {"ok\xffx", 64, "ok\ufffdx"},
		"letters stay":    {"Bücher ä€", 64, "Bücher ä€"},
		"cut at boundary": {"aaa€", 5, "aaa…"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			got := registrar.CleanText(tt.in, tt.limit)

			// Assert
			if got != tt.want || !utf8.ValidString(got) {
				t.Errorf("CleanText(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
			}
		})
	}
}

func TestReadErrorBodyIsTrimmedAndLimited(t *testing.T) {
	t.Parallel()
	// Act
	short := registrar.ReadErrorBody(strings.NewReader("  {\"message\":\"x\"}\n"))
	long := registrar.ReadErrorBody(strings.NewReader(strings.Repeat("a", registrar.MaxErrorBytes+1)))

	// Assert
	if string(short) != `{"message":"x"}` {
		t.Errorf("short = %q", short)
	}
	if len(long) != registrar.MaxErrorBytes {
		t.Errorf("len(long) = %d, want %d", len(long), registrar.MaxErrorBytes)
	}
}

func TestACEName(t *testing.T) {
	t.Parallel()
	tests := map[string]bool{
		"portfolio.test":                  true,
		"xn--bcher-kva.test":              true,
		"a.b.test":                        true,
		"":                                false,
		"test":                            false,
		"Portfolio.test":                  false,
		"portfolio.test.":                 false,
		"-portfolio.test":                 false,
		"bücher.test":                     false,
		"portfolio.test/other":            false,
		strings.Repeat("a", 64) + ".test": false,
	}
	for name, want := range tests {
		// Act
		got := registrar.ACEName.MatchString(name)

		// Assert
		if got != want {
			t.Errorf("ACEName.MatchString(%q) = %v, want %v", name, got, want)
		}
	}
}
