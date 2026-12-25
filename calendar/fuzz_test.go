package calendar

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// unescapeText kehrt escapeText um (RFC 5545 3.3.11).
func unescapeText(t *testing.T, s string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			t.Fatalf("%q ends with a lone backslash", s)
		}
		switch s[i] {
		case '\\', ';', ',':
			b.WriteByte(s[i])
		case 'n':
			b.WriteByte('\n')
		default:
			t.Fatalf("%q has the unknown escape \\%c", s, s[i])
		}
	}
	return b.String()
}

// FuzzEscapeText prüft, dass ein Wert die Zeile nie verlassen kann: kein
// Zeilenumbruch, kein Steuerzeichen außer Tab, jedes ; , \ maskiert, und
// zurückgewandelt entsteht der Wert ohne die entfernten Steuerzeichen.
func FuzzEscapeText(f *testing.F) {
	for _, seed := range []string{
		"", "example-com.test", "a;b,c\\d", "line\r\nbreak\nnext\rcr",
		"END:VEVENT\r\nBEGIN:VEVENT", "\x00\x07\x1b\x7f", "Ä€😀", "\\n", "\xff",
		"SUMMARY:x\r\n ATTACH:http://example.test",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := escapeText(s)

		for i, r := range got {
			if r == '\r' || r == '\n' || (r < 0x20 && r != '\t') || r == 0x7f {
				t.Fatalf("escapeText(%q) = %q has control character %U at %d", s, got, r, i)
			}
		}
		if !utf8.ValidString(got) {
			t.Fatalf("escapeText(%q) = %q is not valid UTF-8", s, got)
		}
		back := unescapeText(t, got)
		if utf8.ValidString(s) {
			want := strings.Map(func(r rune) rune {
				if (r < 0x20 && r != '\t' && r != '\n') || r == 0x7f {
					return -1
				}
				return r
			}, strings.ReplaceAll(s, "\r\n", "\n"))
			if back != want {
				t.Fatalf("escapeText(%q) = %q unescapes to %q, want %q", s, got, back, want)
			}
		}

		// Gefaltet bleibt jede Zeile in 75 Oktetten, und entfaltet ergibt
		// sich genau eine Inhaltszeile mit dem maskierten Wert.
		var w writer
		w.text("DESCRIPTION", s)
		out := w.b.String()
		if !strings.HasSuffix(out, "\r\n") {
			t.Fatalf("line does not end with CRLF: %q", out)
		}
		for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
			if len(l) > maxLineOctets {
				t.Fatalf("line has %d octets: %q", len(l), l)
			}
			if !utf8.ValidString(l) {
				t.Fatalf("folding split a character: %q", l)
			}
		}
		if unfolded := unfold(out); unfolded != "DESCRIPTION:"+got+"\r\n" {
			t.Fatalf("unfolded = %q, want %q", unfolded, "DESCRIPTION:"+got+"\r\n")
		}
	})
}
