// Package logsafe bereitet Werte aus Anfragen und Antworten für das Log auf.
//
// Der Text-Handler von log/slog setzt Werte mit Leerzeichen oder Steuerzeichen
// zwar in Anführungszeichen, aber nicht jeder Handler tut das, und wer die
// Docker-Logs mit grep oder einem Sammler liest, sieht sonst Zeilen, die eine
// fremde Eingabe vorgetäuscht hat. Deshalb gehen Werte, die von außen kommen
// (Pfade, Domainnamen, Fehlertexte mit Server-Antworten), durch String.
package logsafe

import (
	"fmt"
	"strings"
	"unicode"
)

// String macht s für eine Log-Zeile unschädlich: \r und \n werden zu den
// sichtbaren Escapes `\r` und `\n`, alle anderen Steuerzeichen (siehe
// isControl) zu `\uXXXX`. Druckbarer Text bleibt, wie
// er ist, damit das Log lesbar bleibt.
func String(s string) string {
	// Die beiden ReplaceAll stehen bewusst vorne: so erkennt auch die
	// statische Analyse, dass hier keine Zeilenumbrüche durchkommen.
	s = strings.ReplaceAll(s, "\r", `\r`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	if !strings.ContainsFunc(s, isControl) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if isControl(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Strings wendet String auf jedes Element an.
func Strings(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = String(s)
	}
	return out
}

// Err ist der Fehlertext von err, aufbereitet wie bei String; nil ergibt "".
func Err(err error) string {
	if err == nil {
		return ""
	}
	return String(err.Error())
}

// isControl erfasst neben den Steuerzeichen die Zeilen- und Absatztrenner
// und die Bidi-Steuerzeichen, mit denen sich die Anzeige einer Zeile
// verdrehen lässt.
func isControl(r rune) bool {
	switch {
	case unicode.IsControl(r), r == 0x2028, r == 0x2029:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
