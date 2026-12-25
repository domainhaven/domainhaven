package registrar

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxErrorBytes begrenzt, was von einer Fehlerantwort gelesen wird.
const MaxErrorBytes = 64 << 10

// ACEName ist ein Domainname in Punycode: nur Buchstaben, Ziffern,
// Bindestriche und mindestens ein Punkt. Die Länge prüft der Aufrufer.
var ACEName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// ReadErrorBody liest höchstens MaxErrorBytes einer Fehlerantwort, ohne
// Leerraum am Rand. Ein Lesefehler liefert, was bis dahin ankam.
func ReadErrorBody(r io.Reader) []byte {
	body, _ := io.ReadAll(io.LimitReader(r, MaxErrorBytes))
	return bytes.TrimSpace(body)
}

// CleanText kürzt Text aus Antworten auf höchstens limit Bytes und ersetzt
// Steuer- und Formatzeichen (auch C1 und Bidi-Overrides) durch Leerzeichen,
// bevor er in Logs und domains.json landet. Gekürzt wird nur an einer
// Zeichengrenze; ungültiges UTF-8 wird zu U+FFFD.
func CleanText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}
