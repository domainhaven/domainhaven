package calendar

import (
	"path/filepath"
	"time"

	"github.com/domainhaven/domainhaven/accesskey"
)

// TokenFile ist der Dateiname des Tokens im Datenverzeichnis.
const TokenFile = "calendar.json"

// ResetCommand ist der Unterbefehl, der ein neues Token erzeugt.
const ResetCommand = "calendar-reset"

// Tokens verwaltet das Token des Kalender-Abos in calendar.json.
type Tokens = accesskey.File

// NewTokens liefert die Verwaltung für dataDir/calendar.json. now darf nil
// sein.
func NewTokens(dataDir string, now func() time.Time) *Tokens {
	return accesskey.New(filepath.Join(dataDir, TokenFile), ResetCommand, now)
}
