// Package calendar liefert die Ablaufdaten als Kalender-Abo nach RFC 5545:
// ein ganztägiger Termin je aktiver Domain mit Erinnerungen, abrufbar über
// einen geheimen Link, den Kalender-Apps ohne Basic Auth abonnieren können.
package calendar

import (
	"bytes"
	"strings"
	"time"
	"unicode/utf8"
)

// maxLineOctets ist die Länge einer Inhaltszeile ohne CRLF (RFC 5545 3.1).
const maxLineOctets = 75

// Formate für Datum und UTC-Zeitpunkt (RFC 5545 3.3.4 und 3.3.5).
const (
	dateLayout     = "20060102"
	dateTimeLayout = "20060102T150405Z"
)

// writer schreibt Inhaltszeilen mit CRLF und faltet sie nach 75 Oktetten.
type writer struct {
	b bytes.Buffer
}

// line schreibt name:value. value muss schon maskiert sein (siehe text);
// name darf Parameter enthalten wie "DTSTART;VALUE=DATE".
func (w *writer) line(name, value string) {
	w.fold(name + ":" + value)
}

// text schreibt eine Eigenschaft vom Typ TEXT.
func (w *writer) text(name, value string) {
	w.line(name, escapeText(value))
}

// fold bricht die Zeile so um, dass keine Zeile mehr als 75 Oktette hat;
// Folgezeilen beginnen mit einem Leerzeichen, das mitzählt. Mehrbytige
// UTF-8-Zeichen werden nie geteilt.
func (w *writer) fold(s string) {
	limit := maxLineOctets
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		w.b.WriteString(s[:cut])
		w.b.WriteString("\r\n ")
		s = s[cut:]
		limit = maxLineOctets - 1
	}
	w.b.WriteString(s)
	w.b.WriteString("\r\n")
}

// escapeText maskiert einen Wert vom Typ TEXT (RFC 5545 3.3.11): Backslash,
// Semikolon und Komma bekommen einen Backslash, Zeilenumbrüche werden zu
// \n. Andere Steuerzeichen sind in TEXT nicht erlaubt und fallen weg.
func escapeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == ';':
			b.WriteString(`\;`)
		case r == ',':
			b.WriteString(`\,`)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 && r != '\t', r == 0x7f:
			// Steuerzeichen weglassen
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func formatDate(t time.Time) string     { return t.UTC().Format(dateLayout) }
func formatDateTime(t time.Time) string { return t.UTC().Format(dateTimeLayout) }
