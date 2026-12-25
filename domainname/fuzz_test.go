package domainname

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

var (
	fuzzSuffixOnce sync.Once
	fuzzSuffixList *SuffixList
)

// suffixListForFuzz liest die Public Suffix List aus testdata einmal pro Lauf.
func suffixListForFuzz(t testing.TB) *SuffixList {
	t.Helper()
	fuzzSuffixOnce.Do(func() {
		data, err := os.ReadFile("testdata/public_suffix_list.dat")
		if err != nil {
			return
		}
		fuzzSuffixList, _ = ParseSuffixList(data)
	})
	if fuzzSuffixList == nil {
		t.Fatal("public suffix list from testdata not readable")
	}
	return fuzzSuffixList
}

// FuzzToASCII prüft die Normalisierung: Ein angenommener Name ist
// kanonisch (Kleinbuchstaben, LDH, Längen nach RFC 1035), und ASCII- und
// Unicode-Form führen wieder zu genau demselben Namen.
func FuzzToASCII(f *testing.F) {
	for _, seed := range []string{
		"example-com.test", "EXAMPLE-COM.TEST.", " bücher.test ", "xn--bcher-kva.test", "XN--BCHER-KVA.TEST",
		"straße.test", "münchen。de", "a.b", "-a.example", "a--b.example", "xn--.test", "xn--a.example",
		"192.0.2.1", "https://example-com.test/", "user@example-com.test", "ex ample.test",
		"İstanbul.test", "ſ.test", "e\u0301.test", "пример.рф", "xn--e1afmkfd.xn--p1ai",
		strings.Repeat("a", 64) + ".test", strings.Repeat("a.", 130) + "com", "\xff.test", "",
	} {
		f.Add(seed)
	}
	list := suffixListForFuzz(f)
	f.Fuzz(func(t *testing.T, input string) {
		n, err := ToASCII(input)
		if err != nil {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("ToASCII(%q) error %v does not wrap ErrInvalid", input, err)
			}
			return
		}

		if n.ASCII == "" || len(n.ASCII) > maxNameLength || !isASCII(n.ASCII) {
			t.Fatalf("ToASCII(%q).ASCII = %q", input, n.ASCII)
		}
		labels := n.Labels()
		if len(labels) < 2 {
			t.Fatalf("ToASCII(%q).ASCII = %q has fewer than two labels", input, n.ASCII)
		}
		for _, l := range labels {
			if !isLDH(l) || len(l) > maxLabelLength || strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
				t.Fatalf("ToASCII(%q).ASCII = %q has the label %q", input, n.ASCII, l)
			}
		}
		if !utf8.ValidString(n.Unicode) {
			t.Fatalf("ToASCII(%q).Unicode = %q is not valid UTF-8", input, n.Unicode)
		}

		for _, again := range []string{n.ASCII, n.Unicode} {
			m, err := ToASCII(again)
			if err != nil || m != n {
				t.Fatalf("ToASCII(%q) = %+v, but ToASCII(%q) = %+v, %v", input, n, again, m, err)
			}
		}
		if u := ToUnicode(n.ASCII); u != n.Unicode {
			t.Fatalf("ToUnicode(%q) = %q, want %q", n.ASCII, u, n.Unicode)
		}

		suffix, ok := list.PublicSuffix(n)
		if suffix < 0 || suffix > len(labels) || ok != (suffix > 0) {
			t.Fatalf("PublicSuffix(%q) = %d, %v", n.ASCII, suffix, ok)
		}
		_ = list.Registrable(n)
	})
}

// FuzzToUnicode prüft die Anzeige beliebiger ASCII-Namen aus Registrar-
// und RDAP-Antworten: kein Absturz, und nur erlaubte Zeichen werden
// dekodiert; der Rest bleibt in Punycode.
func FuzzToUnicode(f *testing.F) {
	for _, seed := range []string{"xn--bcher-kva.test", "xn--e1afmkfd.xn--p1ai", "xn--.test", "xn--zzzzzzzzzz.test", "a..b", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, ascii string) {
		got := ToUnicode(ascii)
		if strings.Count(got, ".") != strings.Count(ascii, ".") {
			t.Fatalf("ToUnicode(%q) = %q changes the number of labels", ascii, got)
		}
		for _, r := range got {
			if r >= utf8.RuneSelf && !allowedLower(r) && !strings.ContainsRune(ascii, r) {
				t.Fatalf("ToUnicode(%q) = %q decodes to %q", ascii, got, r)
			}
		}
	})
}

// FuzzPunycode prüft Kodierung und Dekodierung nach RFC 3492: kein
// Absturz, und was kodiert werden kann, wird wieder zum selben Text.
func FuzzPunycode(f *testing.F) {
	for _, seed := range []string{"bücher", "bcher-kva", "4ca0bs", "", "-", "99999999999", "a-", "\xff"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if decoded, err := punyDecode(s); err == nil && !utf8.ValidString(decoded) {
			t.Fatalf("punyDecode(%q) = %q is not valid UTF-8", s, decoded)
		}
		if !utf8.ValidString(s) {
			return
		}
		encoded, err := punyEncode(s)
		if err != nil {
			return
		}
		if !isASCII(encoded) {
			t.Fatalf("punyEncode(%q) = %q is not ASCII", s, encoded)
		}
		decoded, err := punyDecode(encoded)
		if err != nil || decoded != s {
			t.Fatalf("punyDecode(punyEncode(%q)) = %q, %v", s, decoded, err)
		}
	})
}
