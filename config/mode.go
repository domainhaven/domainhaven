package config

import (
	"fmt"
	"log/slog"
	"strings"
)

// Mode ist die Umgebung, in der eine Instanz läuft. prod stellt Sicherheit
// vor Bequemlichkeit, dev Bequemlichkeit beim Entwickeln vor Sicherheit.
// Jede Stelle, die sich je nach Umgebung anders verhält, fragt eine der
// Methoden unten, statt den Wert selbst zu vergleichen; so steht an einer
// Stelle, was dev erlaubt.
type Mode string

const (
	// ModeProd ist der Default: nur HTTPS nach außen, Version nur mit
	// Anmeldung, allgemeine Fehlermeldungen.
	ModeProd Mode = "prod"
	// ModeDev ist für die Entwicklung auf dem eigenen Rechner, nicht für
	// eine Instanz, die andere erreichen.
	ModeDev Mode = "dev"
)

// ParseMode akzeptiert prod und dev ohne Rücksicht auf Groß- und
// Kleinschreibung. Leer bedeutet prod. Jeder andere Wert ist ein Fehler:
// ein Tippfehler soll nicht still in dev landen.
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", string(ModeProd):
		return ModeProd, nil
	case string(ModeDev):
		return ModeDev, nil
	}
	return ModeProd, fmt.Errorf("%s: unknown value %q (use prod or dev)", EnvMode, s)
}

// Dev meldet, ob die Instanz in der Entwicklungsumgebung läuft.
func (m Mode) Dev() bool { return m == ModeDev }

// AllowsPlainHTTP meldet, ob eingestellte Ziele wie der ntfy-Server auch
// über http:// erreichbar sein dürfen, etwa ein lokaler ntfy ohne TLS.
func (m Mode) AllowsPlainHTTP() bool { return m.Dev() }

// ShowsVersionWithoutSignIn meldet, ob die Oberfläche Version und Commit
// auch ohne Anmeldung (DOMAINHAVEN_AUTH=none) zeigt.
func (m Mode) ShowsVersionWithoutSignIn() bool { return m.Dev() }

// ShowsInstanceDetails meldet, ob die Oberfläche Angaben über die Instanz
// selbst zeigt: Version und Commit, Hinweise auf Updates und
// Sicherheitsmeldungen. Mit Anmeldung immer; ohne Anmeldung
// (DOMAINHAVEN_AUTH=none) nur in dev, denn in prod sähe sonst jeder, der die
// Adresse erreicht, welche Version läuft und welche Schwächen sie hat. Das
// ist die eine Stelle für diese Entscheidung; Fußleiste und Hinweise fragen
// sie.
func ShowsInstanceDetails(auth AuthMode, mode Mode) bool {
	return auth != AuthNone || mode.ShowsVersionWithoutSignIn()
}

// ShowsInstanceDetails ist ShowsInstanceDetails mit Anmeldung und Umgebung
// dieser Konfiguration.
func (c Config) ShowsInstanceDetails() bool { return ShowsInstanceDetails(c.Auth, c.Mode) }

// DetailedErrors meldet, ob Antworten mit Status 500 den Grund nennen. In
// prod steht er nur im Log.
func (m Mode) DetailedErrors() bool { return m.Dev() }

// MinPasswordLength ist die Mindestlänge des Anmelde-Passworts in Zeichen.
// In prod startet serve mit einem kürzeren Passwort nicht; dev nimmt jedes,
// das nicht leer ist.
func (m Mode) MinPasswordLength() int {
	if m.Dev() {
		return 1
	}
	return prodMinPasswordLength
}

// prodMinPasswordLength ist die Mindestlänge des Anmelde-Passworts in prod.
const prodMinPasswordLength = 12

// DefaultLogLevel ist die Stufe der Logs, solange DOMAINHAVEN_LOG_LEVEL
// nichts anderes sagt.
func (m Mode) DefaultLogLevel() slog.Level {
	if m.Dev() {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}
