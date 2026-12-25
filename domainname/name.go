// Package domainname prüft und normalisiert Domainnamen: IDN nach Punycode
// und die Prüfung gegen die Public Suffix List.
//
// Die Standardbibliothek kennt weder IDNA noch Unicode-Normalisierung.
// Deshalb nimmt ToASCII neben ASCII nur lateinische Buchstaben aus
// Latin-1 und Latin Extended-A an (etwa ä, ö, ü, ß, é, ñ, ł, ő). Für diese
// Zeichen stimmen einfache Kleinschreibung und NFC mit IDNA2008 und UTS #46
// (nicht transitional) überein; Kombinationszeichen, andere Schriften und
// Sonderfälle wie İ oder ſ werden abgelehnt statt geraten.
package domainname

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Grenzen nach RFC 1035 und RFC 5890.
const (
	maxNameLength  = 253
	maxLabelLength = 63
	maxInputBytes  = 1024
	acePrefix      = "xn--"
)

// ErrInvalid meldet einen Namen, der kein gültiger Domainname ist.
var ErrInvalid = errors.New("invalid domain name")

// Name ist ein geprüfter Domainname.
type Name struct {
	// ASCII ist die Form in Punycode, in Kleinbuchstaben und ohne Punkt am Ende.
	ASCII string
	// Unicode ist die lesbare Form; bei reinen ASCII-Namen gleich ASCII.
	Unicode string
}

// Labels liefert die ASCII-Labels von links nach rechts.
func (n Name) Labels() []string { return strings.Split(n.ASCII, ".") }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// ToASCII prüft input und wandelt ihn in Punycode um. Erlaubt sind ASCII,
// die lateinischen Buchstaben aus dem Paketkommentar und bereits kodierte
// Labels (xn--), deren Inhalt dieselbe Regel erfüllt.
func ToASCII(input string) (Name, error) {
	s := strings.TrimSpace(input)
	switch {
	case s == "":
		return Name{}, invalid("the domain name is empty")
	case len(s) > maxInputBytes || !utf8.ValidString(s):
		return Name{}, invalid("the domain name is too long or not valid UTF-8")
	case strings.Contains(s, "://") || strings.ContainsAny(s, "/@:?#"):
		return Name{}, invalid("enter only the domain name, without scheme, path or port")
	}
	// UTS #46 bildet diese Punkte auf "." ab
	s = strings.NewReplacer("。", ".", "．", ".", "｡", ".").Replace(s)
	s = strings.TrimSuffix(s, ".")

	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return Name{}, invalid("a domain name needs at least two labels, for example portfolio.example")
	}
	ascii := make([]string, len(labels))
	unicodeLabels := make([]string, len(labels))
	for i, label := range labels {
		a, u, err := convertLabel(label)
		if err != nil {
			return Name{}, err
		}
		ascii[i], unicodeLabels[i] = a, u
	}
	if tld := ascii[len(ascii)-1]; !validTLD(tld) {
		return Name{}, invalid("%q is not a valid top-level domain", tld)
	}
	name := Name{ASCII: strings.Join(ascii, "."), Unicode: strings.Join(unicodeLabels, ".")}
	if len(name.ASCII) > maxNameLength {
		return Name{}, invalid("the domain name is longer than %d characters", maxNameLength)
	}
	return name, nil
}

// ToUnicode liefert die lesbare Form eines ASCII-Namens. Labels, die nicht
// dekodiert werden können oder Zeichen außerhalb der erlaubten enthalten,
// bleiben in Punycode; so zeigt die Oberfläche keine Zeichen aus fremden
// Schriften, die einem lateinischen Namen zum Verwechseln ähnlich sehen.
func ToUnicode(ascii string) string {
	labels := strings.Split(ascii, ".")
	for i, label := range labels {
		if _, u, err := convertLabel(label); err == nil {
			labels[i] = u
		}
	}
	return strings.Join(labels, ".")
}

func convertLabel(raw string) (ascii, display string, err error) {
	if raw == "" {
		return "", "", invalid("the domain name contains an empty label")
	}
	for _, r := range raw {
		if r >= utf8.RuneSelf && !allowedInput(r) {
			return "", "", invalid("%q contains %q; only ASCII and Latin letters are supported, enter the punycode form (xn--) instead", raw, r)
		}
	}
	label := strings.ToLower(raw)

	if strings.HasPrefix(label, acePrefix) {
		if !isLDH(label) {
			return "", "", invalid("%q is not a valid punycode label", raw)
		}
		decoded, err := punyDecode(label[len(acePrefix):])
		if err != nil || isASCII(decoded) {
			return "", "", invalid("%q is not a valid punycode label", raw)
		}
		if err := checkULabel(decoded); err != nil {
			return "", "", err
		}
		// Nur die kanonische Kodierung zählt, sonst gäbe es zwei ASCII-Formen desselben Namens
		if again, err := punyEncode(decoded); err != nil || again != label[len(acePrefix):] {
			return "", "", invalid("%q is not a valid punycode label", raw)
		}
		if err := checkLength(label); err != nil {
			return "", "", err
		}
		return label, decoded, nil
	}

	if isASCII(label) {
		if !isLDH(label) {
			return "", "", invalid("%q may only contain letters, digits and hyphens", raw)
		}
		if err := checkHyphens(label); err != nil {
			return "", "", err
		}
		return label, label, checkLength(label)
	}

	if err := checkULabel(label); err != nil {
		return "", "", err
	}
	encoded, err := punyEncode(label)
	if err != nil {
		return "", "", invalid("%q cannot be encoded", raw)
	}
	ascii = acePrefix + encoded
	return ascii, label, checkLength(ascii)
}

// checkULabel prüft ein Unicode-Label in Kleinbuchstaben.
func checkULabel(label string) error {
	for _, r := range label {
		if (r >= utf8.RuneSelf || !isLDHByte(byte(r))) && !allowedLower(r) { //nolint:gosec // G115: r < utf8.RuneSelf ist geprüft, passt in ein Byte
			return invalid("%q contains %q; only ASCII and Latin letters are supported", label, r)
		}
	}
	return checkHyphens(label)
}

func checkHyphens(label string) error {
	switch {
	case strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-"):
		return invalid("%q must not start or end with a hyphen", label)
	case len(label) >= 4 && label[2:4] == "--":
		// Reserviert für Präfixe wie xn-- (RFC 5891, Abschnitt 4.2.3.1)
		return invalid("%q must not have hyphens in the third and fourth position", label)
	}
	return nil
}

func checkLength(ascii string) error {
	if len(ascii) > maxLabelLength {
		return invalid("the label %q is longer than %d characters", ascii, maxLabelLength)
	}
	return nil
}

// allowedInput sind die Nicht-ASCII-Zeichen, die vor der Kleinschreibung
// angenommen werden. İ (U+0130) fehlt, weil strings.ToLower daraus "i"
// macht, UTS #46 aber "i̇".
func allowedInput(r rune) bool {
	switch {
	case r >= 0xC0 && r <= 0xFF:
		return r != 0xD7 && r != 0xF7
	case r >= 0x100 && r <= 0x17F:
		return r != 0x130 && r != 0x13F && r != 0x140 && r != 0x149 && r != 0x17F
	}
	return false
}

// allowedLower sind die Nicht-ASCII-Zeichen, die nach der Kleinschreibung
// in einem Label stehen dürfen. Sie sind in IDNA2008 PVALID und schon in NFC.
func allowedLower(r rune) bool {
	switch {
	case r >= 0xDF && r <= 0xFF:
		return r != 0xF7
	case r >= 0x100 && r <= 0x17F:
		return allowedInput(r) && unicode.IsLower(r)
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func isLDHByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
}

func isLDH(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isLDHByte(s[i]) {
			return false
		}
	}
	return s != ""
}

// validTLD lässt nur Buchstaben oder ein Punycode-Label zu, keine Ziffern
// (sonst wäre 192.0.2.1 ein Domainname).
func validTLD(tld string) bool {
	if strings.HasPrefix(tld, acePrefix) {
		return true
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return false
		}
	}
	return len(tld) >= 2
}
