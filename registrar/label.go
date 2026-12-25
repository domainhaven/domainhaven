package registrar

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLabelLength begrenzt das Label eines Kontos, wie bei manuellen Domains
// das Konto.
const MaxLabelLength = 64

// CleanLabel fasst Leerraum in einem Label zu einzelnen Leerzeichen zusammen.
// ok meldet, ob das Ergebnis höchstens MaxLabelLength druckbare Zeichen hat.
func CleanLabel(s string) (label string, ok bool) {
	label = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(label) > MaxLabelLength {
		return label, false
	}
	return label, !strings.ContainsFunc(label, func(r rune) bool { return !unicode.IsPrint(r) })
}
