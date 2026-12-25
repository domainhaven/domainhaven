package ovhcloud

import (
	"testing"
	"unicode/utf8"
)

func TestCleanRemovesControlAndFormatCharacters(t *testing.T) {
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
			got := clean(tt.in, tt.limit)

			// Assert
			if got != tt.want || !utf8.ValidString(got) {
				t.Errorf("clean(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
			}
		})
	}
}
