package main

import (
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/registrar"
)

// logUnknownVariables meldet jede gesetzte Variable mit dem Präfix
// DOMAINHAVEN_, die das Programm nicht liest: weder eine Einstellung der
// Instanz noch Zugangsdaten eines Registrars noch ein Name aus config.json.
// Meist ist das ein Tippfehler, und die Einstellung, die gemeint war, gilt
// dann nicht. Die Zeile nennt den ähnlichsten bekannten Namen und nie den
// Wert der Variable.
//
// Variablen mit dem Präfix eines Adapters, aus denen sich kein Konto ergibt,
// meldet logDetection.
func logUnknownVariables(log *slog.Logger, m registrar.Merged) {
	known := config.KnownEnv()
	for _, name := range m.Unknown {
		if slices.Contains(known, name) || slices.Contains(config.ComposeEnv, name) {
			continue
		}
		log.Warn("unknown variable; it has no effect, check the name",
			"variable", logsafe.String(name), "similar", similarName(name, known),
			"known", "see the settings table in README.md")
	}
}

// similarName ist der Name aus known, der name am ähnlichsten ist, ohne
// Rücksicht auf Groß- und Kleinschreibung. Verglichen wird der Teil hinter
// dem Präfix, und der Abstand zählt im Verhältnis zur Länge: so liegt LISTEN
// näher an LISTEN_ADDR als an AUTH, obwohl beide gleich viele Änderungen
// brauchen. Bei gleichem Verhältnis gewinnt der erste Name nach dem
// Alphabet. Leer, wenn known leer ist.
func similarName(name string, known []string) string {
	suffix := func(s string) string { return strings.TrimPrefix(strings.ToUpper(s), config.EnvPrefix) }
	a := suffix(name)
	best, bestScore := "", 0.0
	for _, k := range slices.Sorted(slices.Values(known)) {
		b := suffix(k)
		longest := max(utf8.RuneCountInString(a), utf8.RuneCountInString(b), 1)
		if score := float64(editDistance(a, b)) / float64(longest); best == "" || score < bestScore {
			best, bestScore = k, score
		}
	}
	return best
}

// editDistance zählt die Änderungen, die a zu b machen: ein Zeichen
// einfügen, löschen oder ersetzen, oder zwei benachbarte vertauschen. So
// liegt ein Dreher wie AUHT so nah an AUTH wie ein fehlender Buchstabe.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	// Drei Zeilen der Tabelle genügen: die aktuelle und die zwei davor
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}
