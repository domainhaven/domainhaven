package render

import (
	"html"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// FuzzText prüft die Maskierung für Markdown und HTML: Im Ergebnis stehen
// außer Buchstaben, Ziffern und Leerzeichen nur numerische Entitäten, und
// dekodiert ergibt es wieder den Eingabewert ohne Steuer- und Formatzeichen.
func FuzzText(f *testing.F) {
	for _, seed := range []string{
		"", "example-com.test", "Müller GmbH", "<script>alert(1)</script>",
		"[x](javascript:alert(1))", "| a | b |", "**bold** _it_ :smile:",
		"a\u202eb\u200bc", "line\r\nbreak\ttab", "&#60;", "\xff\xfe", "€ 12,50",
		"![img](x \"onerror=alert(1)\")", "<!-- -->", "\x00\x1b[31m",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Text(s)

		if !utf8.ValidString(got) {
			t.Fatalf("Text(%q) = %q is not valid UTF-8", s, got)
		}
		for i, r := range got {
			if r < 0x80 && !strings.ContainsRune(" &#;", r) && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				t.Fatalf("Text(%q) = %q has %q at %d", s, got, r, i)
			}
			if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("Text(%q) = %q has control or format character %U", s, got, r)
			}
		}
		// Jedes & beginnt eine vollständige numerische Entität &#Ziffern;
		for rest := got; ; {
			i := strings.IndexByte(rest, '&')
			if i < 0 {
				break
			}
			rest = rest[i+1:]
			end := strings.IndexByte(rest, ';')
			if !strings.HasPrefix(rest, "#") || end < 2 || strings.Trim(rest[1:end], "0123456789") != "" {
				t.Fatalf("Text(%q) = %q has an incomplete entity", s, got)
			}
		}

		want := strings.Map(func(r rune) rune {
			switch {
			case r == '\n' || r == '\r' || r == '\t':
				return ' '
			case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError:
				return -1
			}
			return r
		}, s)
		if want == "" {
			want = "–"
		}
		if decoded := html.UnescapeString(got); decoded != want {
			t.Fatalf("Text(%q) = %q decodes to %q, want %q", s, got, decoded, want)
		}
	})
}
