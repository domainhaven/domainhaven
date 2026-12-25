package logsafe

import (
	"errors"
	"slices"
	"testing"
)

func TestString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in, want string
	}{
		{"plain", "example-org.test", "example-org.test"},
		{"printable unicode", "bücher.example /pfad?x=1", "bücher.example /pfad?x=1"},
		{"empty", "", ""},
		{"line breaks", "a\r\nlevel=ERROR msg=forged", `a\r\nlevel=ERROR msg=forged`},
		{"other controls", "a\tb\x00c\x1b[31m", `a\u0009b\u0000c\u001b[31m`},
		{"delete and C1", "a\x7fb\u0085c", `a\u007fb\u0085c`},
		{"unicode separators", "a\u2028b\u2029c", `a\u2028b\u2029c`},
		{"bidi overrides", "a\u202eb\u2066c", `a\u202eb\u2066c`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := String(tt.in); got != tt.want {
				t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestStrings(t *testing.T) {
	t.Parallel()
	got := Strings([]string{"Accept", "X-Evil\nHeader"})
	want := []string{"Accept", `X-Evil\nHeader`}
	if !slices.Equal(got, want) {
		t.Errorf("Strings() = %q, want %q", got, want)
	}
}

func TestErr(t *testing.T) {
	t.Parallel()
	if got := Err(nil); got != "" {
		t.Errorf("Err(nil) = %q, want empty", got)
	}
	if got, want := Err(errors.New("bad\nline")), `bad\nline`; got != want {
		t.Errorf("Err() = %q, want %q", got, want)
	}
}
