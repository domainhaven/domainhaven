package domainname

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// SuffixListURL ist die Public Suffix List. DomainHaven lädt sie nur von hier.
const SuffixListURL = "https://publicsuffix.org/list/public_suffix_list.dat"

// Markierungen des ICANN-Abschnitts. Der private Abschnitt (etwa github.io)
// gilt nicht: Dort registriert niemand Domains bei einem Registrar.
const (
	icannBegin = "// ===BEGIN ICANN DOMAINS==="
	icannEnd   = "// ===END ICANN DOMAINS==="
)

// Fehler der Prüfung gegen die Public Suffix List.
var (
	ErrUnknownTLD    = errors.New("unknown top-level domain")
	ErrPublicSuffix  = errors.New("public suffix")
	ErrNotRegistered = errors.New("not a registrable domain")
)

// SuffixList sind die Regeln aus dem ICANN-Abschnitt der Public Suffix
// List, alle Labels in Punycode.
type SuffixList struct {
	rules      map[string]bool
	wildcards  map[string]bool // Regel "*.x", gespeichert als "x"
	exceptions map[string]bool // Regel "!x", gespeichert als "x"
}

// ParseSuffixList liest die Datei im Format von publicsuffix.org.
func ParseSuffixList(data []byte) (*SuffixList, error) {
	l := &SuffixList{rules: map[string]bool{}, wildcards: map[string]bool{}, exceptions: map[string]bool{}}
	inICANN, sawEnd := false, false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, icannBegin):
			inICANN = true
			continue
		case strings.HasPrefix(line, icannEnd):
			inICANN, sawEnd = false, true
			continue
		case !inICANN || line == "" || strings.HasPrefix(line, "//"):
			continue
		}
		rule := strings.ToLower(strings.Fields(line)[0])
		target := l.rules
		switch {
		case strings.HasPrefix(rule, "!"):
			rule, target = rule[1:], l.exceptions
		case strings.HasPrefix(rule, "*."):
			rule, target = rule[2:], l.wildcards
		}
		if ascii, ok := ruleToASCII(rule); ok {
			target[ascii] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("public suffix list: %w", err)
	}
	if !sawEnd || len(l.rules) == 0 {
		return nil, errors.New("public suffix list: ICANN section missing")
	}
	return l, nil
}

// ruleToASCII kodiert die Labels einer Regel. Regeln mit Zeichen, die
// nicht kodiert werden können, entfallen.
func ruleToASCII(rule string) (string, bool) {
	labels := strings.Split(rule, ".")
	for i, label := range labels {
		if label == "" || strings.Contains(label, "*") {
			return "", false
		}
		if isASCII(label) {
			continue
		}
		encoded, err := punyEncode(label)
		if err != nil {
			return "", false
		}
		labels[i] = acePrefix + encoded
	}
	return strings.Join(labels, "."), true
}

// PublicSuffix liefert die Anzahl der Labels der öffentlichen Endung von
// name nach dem Algorithmus von publicsuffix.org. ok ist false, wenn keine
// Regel passt, die Endung also unbekannt ist.
func (l *SuffixList) PublicSuffix(name Name) (labels int, ok bool) {
	parts := name.Labels()
	n := len(parts)
	for i := 0; i < n; i++ {
		if l.exceptions[strings.Join(parts[i:], ".")] {
			return n - i - 1, true
		}
	}
	best := 0
	for i := 0; i < n; i++ {
		suffix := strings.Join(parts[i:], ".")
		if l.rules[suffix] {
			best = max(best, n-i)
		}
		if i > 0 && l.wildcards[suffix] {
			best = max(best, n-i+1)
		}
	}
	return best, best > 0
}

// Registrable prüft, ob name genau eine registrierbare Domain ist: ein
// Label unter einer öffentlichen Endung. Für eine Subdomain nennt der
// Fehler die registrierbare Domain.
func (l *SuffixList) Registrable(name Name) error {
	suffix, ok := l.PublicSuffix(name)
	parts := name.Labels()
	switch {
	case !ok:
		return fmt.Errorf("%w %q", ErrUnknownTLD, parts[len(parts)-1])
	case len(parts) <= suffix:
		return fmt.Errorf("%w: %s is a public suffix; enter a domain registered under it", ErrPublicSuffix, name.ASCII)
	case len(parts) > suffix+1:
		registrable := strings.Join(parts[len(parts)-suffix-1:], ".")
		return fmt.Errorf("%w: %s is a subdomain; enter %s instead", ErrNotRegistered, name.ASCII, ToUnicode(registrable))
	}
	return nil
}
