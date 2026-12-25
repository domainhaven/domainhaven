package domainname

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestPunycodeMatchesKnownEncodings(t *testing.T) {
	t.Parallel()
	// Beispiele aus RFC 3492, Abschnitt 7.1, und bekannte deutsche IDNs
	cases := map[string]string{
		"bücher":            "bcher-kva",
		"münchen":           "mnchen-3ya",
		"straße":            "strae-oqa",
		"äöü":               "4ca0bs",
		"ليهمابتكلموشعربي؟": "egbpdaj6bu4bxfgehfvwxn",
		"他们为什么不说中文":         "ihqwcrb4cv8a8dqg056pqjye",
		"3年b組金八先生":          "3b-ww4c5e180e575a65lsy2b",
	}
	for unicode, puny := range cases {
		t.Run(unicode, func(t *testing.T) {
			// Act
			encoded, encErr := punyEncode(unicode)
			decoded, decErr := punyDecode(puny)

			// Assert
			if encErr != nil || encoded != puny {
				t.Errorf("encode = %q, %v; want %q", encoded, encErr, puny)
			}
			if decErr != nil || decoded != unicode {
				t.Errorf("decode = %q, %v; want %q", decoded, decErr, unicode)
			}
		})
	}
}

func TestPunyDecodeRejectsGarbage(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"!!", "zzzzzzzzzzzzzzzzzzzz", "ä-abc", "abc-9"} {
		t.Run(input, func(t *testing.T) {
			// Act
			_, err := punyDecode(input)

			// Assert
			if err == nil {
				t.Errorf("punyDecode(%q) succeeded", input)
			}
		})
	}
}

func TestToASCIINormalisesAcceptedNames(t *testing.T) {
	t.Parallel()
	cases := []struct{ input, ascii, unicode string }{
		{"Example-Com.TEST", "example-com.test", "example-com.test"},
		{"  example-org.test.  ", "example-org.test", "example-org.test"},
		{"münchen.de", "xn--mnchen-3ya.de", "münchen.de"},
		{"MÜNCHEN.DE", "xn--mnchen-3ya.de", "münchen.de"},
		{"straße.de", "xn--strae-oqa.de", "straße.de"},
		{"xn--mnchen-3ya.de", "xn--mnchen-3ya.de", "münchen.de"},
		{"XN--MNCHEN-3YA.DE", "xn--mnchen-3ya.de", "münchen.de"},
		{"Café.com", "xn--caf-dma.com", "café.com"},
		{"beispiel。de", "beispiel.de", "beispiel.de"},
		{"a-b.co.uk", "a-b.co.uk", "a-b.co.uk"},
	}
	for _, c := range cases {
		t.Run(c.input, func(t *testing.T) {
			// Act
			name, err := ToASCII(c.input)

			// Assert
			if err != nil || name.ASCII != c.ascii || name.Unicode != c.unicode {
				t.Errorf("ToASCII(%q) = %+v, %v; want %q / %q", c.input, name, err, c.ascii, c.unicode)
			}
		})
	}
}

func TestToASCIIRejectsWhatItCannotHandleCorrectly(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"empty":                   "",
		"single label":            "localhost",
		"url":                     "https://example-com.test/",
		"path":                    "example-com.test/path",
		"port":                    "example-com.test:443",
		"user":                    "user@example-com.test",
		"empty label":             "example..com",
		"underscore":              "ex_ample.com",
		"space inside":            "ex ample.com",
		"leading hyphen":          "-example-com.test",
		"trailing hyphen":         "example-.com",
		"reserved hyphens":        "ab--cd.com",
		"numeric tld":             "192.0.2.1",
		"long label":              strings.Repeat("a", 64) + ".com",
		"long name":               strings.Repeat("abcdefghi.", 26) + "com",
		"cyrillic":                "пример.рф",
		"greek":                   "παράδειγμα.gr",
		"combining mark":          "münchen.de",
		"dotted capital i":        "İstanbul.tr",
		"long s":                  "ſtadt.de",
		"emoji":                   "😀.com",
		"zero width joiner":       "ex\u200dample.com",
		"fake ace label":          "xn--example-com.test",
		"ace label with cyrillic": "xn--e1afmkfd.xn--p1ai",
		"ace label of ascii":      "xn--mnchen-3ya-.de",
	}
	for desc, input := range cases {
		t.Run(desc, func(t *testing.T) {
			// Act
			_, err := ToASCII(input)

			// Assert
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("ToASCII(%q) error = %v, want ErrInvalid", input, err)
			}
		})
	}
}

func TestToUnicodeKeepsForeignScriptsInPunycode(t *testing.T) {
	t.Parallel()
	// Act
	latin := ToUnicode("xn--mnchen-3ya.de")
	cyrillic := ToUnicode("xn--e1afmkfd.xn--p1ai")

	// Assert
	if latin != "münchen.de" {
		t.Errorf("latin = %q", latin)
	}
	if cyrillic != "xn--e1afmkfd.xn--p1ai" {
		t.Errorf("cyrillic = %q, want punycode", cyrillic)
	}
}

func loadSuffixList(t *testing.T) *SuffixList {
	t.Helper()
	data, err := os.ReadFile("testdata/public_suffix_list.dat")
	if err != nil {
		t.Fatal(err)
	}
	l, err := ParseSuffixList(data)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// Hier stehen echte Endungen wie co.uk und kawasaki.jp, weil die Regeln
// der Public Suffix List geprüft werden.
func TestRegistrableAcceptsOneLabelBelowAPublicSuffix(t *testing.T) {
	t.Parallel()
	l := loadSuffixList(t)
	for _, input := range []string{"example-com.test", "beispiel.de", "example.co.uk", "example.uk", "city.kawasaki.jp", "foo.bar.kawasaki.jp", "münchen.de"} {
		t.Run(input, func(t *testing.T) {
			// Arrange
			name, err := ToASCII(input)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			err = l.Registrable(name)

			// Assert
			if err != nil {
				t.Errorf("Registrable(%s) = %v", name.ASCII, err)
			}
		})
	}
}

func TestRegistrableRejectsSuffixesSubdomainsAndUnknownTLDs(t *testing.T) {
	t.Parallel()
	l := loadSuffixList(t)
	cases := map[string]error{
		"co.uk":                ErrPublicSuffix,
		"bar.kawasaki.jp":      ErrPublicSuffix,
		"www.example-com.test": ErrNotRegistered,
		"www.example.co.uk":    ErrNotRegistered,
		"www.city.kawasaki.jp": ErrNotRegistered,
		"example.invalidtld":   ErrUnknownTLD,
		"user.github.io":       ErrUnknownTLD,
	}
	for input, want := range cases {
		t.Run(input, func(t *testing.T) {
			// Arrange
			name, err := ToASCII(input)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			err = l.Registrable(name)

			// Assert
			if !errors.Is(err, want) {
				t.Errorf("Registrable(%s) = %v, want %v", input, err, want)
			}
		})
	}
}

func TestRegistrableNamesTheRegistrableDomainOfASubdomain(t *testing.T) {
	t.Parallel()
	// Arrange
	l := loadSuffixList(t)
	name, _ := ToASCII("shop.münchen.de")

	// Act
	err := l.Registrable(name)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "enter münchen.de instead") {
		t.Errorf("err = %v", err)
	}
}

func TestSuffixListEncodesUnicodeRules(t *testing.T) {
	t.Parallel()
	// Arrange
	l := loadSuffixList(t)
	encoded, err := punyEncode("香港")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	labels, ok := l.PublicSuffix(Name{ASCII: "beispiel.xn--" + encoded})

	// Assert
	if !ok || labels != 1 {
		t.Errorf("PublicSuffix = %d, %v", labels, ok)
	}
}

func TestParseSuffixListRequiresTheICANNSection(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseSuffixList([]byte("com\nnet\n"))

	// Assert
	if err == nil {
		t.Error("list without ICANN section accepted")
	}
}
