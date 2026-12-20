package config

import (
	"fmt"
	"strings"
)

// UpdateCheckMode legt fest, wonach eine Instanz bei GitHub fragt. Jede
// Stelle fragt Version oder Security, statt den Wert selbst zu vergleichen;
// so kommen weitere Quellen an einer Stelle dazu.
type UpdateCheckMode string

const (
	// UpdateCheckOff ist der Default: keine Verbindung zu GitHub.
	UpdateCheckOff UpdateCheckMode = "off"
	// UpdateCheckVersion meldet eine neuere Version.
	UpdateCheckVersion UpdateCheckMode = "version"
	// UpdateCheckSecurity meldet Sicherheitshinweise und bekannte
	// Schwachstellen der laufenden Version.
	UpdateCheckSecurity UpdateCheckMode = "security"
	// UpdateCheckAll meldet beides.
	UpdateCheckAll UpdateCheckMode = "all"
)

// UpdateCheckModes sind die erlaubten Werte in der Reihenfolge der Doku.
var UpdateCheckModes = []UpdateCheckMode{UpdateCheckOff, UpdateCheckVersion, UpdateCheckSecurity, UpdateCheckAll}

// ParseUpdateCheck akzeptiert off, version, security und all ohne Rücksicht
// auf Groß- und Kleinschreibung. Jeder andere Wert ist ein Fehler, auch
// true und false: ein Tippfehler soll nicht still eine Verbindung öffnen
// oder schließen.
func ParseUpdateCheck(s string) (UpdateCheckMode, error) {
	v := UpdateCheckMode(strings.ToLower(strings.TrimSpace(s)))
	for _, m := range UpdateCheckModes {
		if v == m {
			return m, nil
		}
	}
	return "", fmt.Errorf("must be off, version, security or all, not %q", s)
}

// Version meldet, ob die Instanz nach einer neueren Version fragt.
func (m UpdateCheckMode) Version() bool {
	return m == UpdateCheckVersion || m == UpdateCheckAll
}

// Security meldet, ob die Instanz nach Sicherheitshinweisen und bekannten
// Schwachstellen fragt.
func (m UpdateCheckMode) Security() bool {
	return m == UpdateCheckSecurity || m == UpdateCheckAll
}

// On meldet, ob die Instanz überhaupt bei GitHub fragt.
func (m UpdateCheckMode) On() bool {
	return m.Version() || m.Security()
}
