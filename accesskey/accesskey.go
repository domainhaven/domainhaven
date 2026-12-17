// Package accesskey verwaltet Schlüssel, die eine einzelne Route ohne die
// Anmeldung der Oberfläche öffnen: den Link zum Kalender-Abo und den
// Schlüssel für Dashboards. Jeder Schlüssel liegt in einer eigenen Datei im
// Datenverzeichnis.
package accesskey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/store"
)

// schemaVersion ist die Version der Schlüsseldateien.
const schemaVersion = 1

// keyBytes ist die Länge des Schlüssels vor der Kodierung: 256 Bit.
const keyBytes = 32

// encoding kodiert den Schlüssel ohne Zeichen, die in einer URL oder einem
// Header maskiert werden müssten.
var encoding = base64.RawURLEncoding

// record ist der Inhalt einer Schlüsseldatei. Das Feld heißt "token", wie
// in calendar.json seit der ersten Version.
type record struct {
	SchemaVersion int       `json:"schema_version"`
	Token         string    `json:"token"`
	CreatedAt     time.Time `json:"created_at"`
}

// File verwaltet einen Schlüssel in einer Datei. Die Datei wird bei jeder
// Prüfung neu gelesen, damit ein neuer Schlüssel aus dem Unterbefehl zum
// Erneuern sofort gilt, auch wenn der Server dabei läuft.
type File struct {
	path string
	// resetCommand nennt die Fehlermeldung einer kaputten Datei
	resetCommand string
	now          func() time.Time
	mu           sync.Mutex
}

// New liefert die Verwaltung für den Schlüssel in path. resetCommand ist
// der Unterbefehl von domainhaven, der einen neuen Schlüssel erzeugt. now
// darf nil sein.
func New(path, resetCommand string, now func() time.Time) *File {
	if now == nil {
		now = time.Now
	}
	return &File{path: path, resetCommand: resetCommand, now: now}
}

// Current liefert den Schlüssel, ohne einen anzulegen; gibt es keinen, ist
// er "". So legt eine lesende Anfrage keinen Zustand an.
func (f *File) Current() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load()
}

// Token liefert den Schlüssel und erzeugt ihn beim ersten Aufruf.
func (f *File) Token() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok, err := f.load()
	if err != nil || tok != "" {
		return tok, err
	}
	return f.create()
}

// Reset ersetzt den Schlüssel; der alte gilt danach nicht mehr.
func (f *File) Reset() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.create()
}

// ResetAudited ist Reset mit einer Zeile action im Audit-Log, ohne den
// Schlüssel. em darf nil sein; dann steht nichts im Audit-Log.
func (f *File) ResetAudited(ctx context.Context, em audit.Emitter, action string) (string, error) {
	tok, err := f.Reset()
	if em != nil {
		ev := audit.Event{Time: f.now(), Action: action, Outcome: audit.OutcomeSuccess}
		if err != nil {
			ev.Outcome = audit.OutcomeFailure
			ev.Detail = map[string]any{"error": err}
		}
		em.Emit(ctx, ev)
	}
	return tok, err
}

// Check vergleicht candidate in konstanter Zeit mit dem Schlüssel. Ohne
// Schlüssel, etwa bevor jemand einen erzeugt hat, gilt keiner.
func (f *File) Check(candidate string) (bool, error) {
	f.mu.Lock()
	tok, err := f.load()
	f.mu.Unlock()
	if err != nil || tok == "" {
		return false, err
	}
	// Über die Hashes sind beide Werte gleich lang; die Laufzeit verrät so
	// nicht einmal die Länge des Kandidaten
	want := sha256.Sum256([]byte(tok))
	got := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1, nil
}

// name ist der Dateiname für Fehlermeldungen, ohne Verzeichnis.
func (f *File) name() string { return filepath.Base(f.path) }

// load liest den Schlüssel; fehlt die Datei, ist er "".
func (f *File) load() (string, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", f.name(), err)
	}
	var rec record
	if err := json.Unmarshal(data, &rec); err != nil {
		return "", fmt.Errorf("parse %s: %w", f.name(), err)
	}
	if rec.SchemaVersion != schemaVersion {
		return "", fmt.Errorf("%s: %w %d (want %d)", f.name(), store.ErrSchemaVersion, rec.SchemaVersion, schemaVersion)
	}
	raw, err := encoding.DecodeString(rec.Token)
	if err != nil || len(raw) != keyBytes {
		return "", fmt.Errorf("%s: invalid token; run domainhaven %s to create a new one", f.name(), f.resetCommand)
	}
	return rec.Token, nil
}

// create erzeugt einen neuen Schlüssel und schreibt ihn atomar mit den
// Rechten 0600 (os.CreateTemp in store.WriteFileAtomic).
func (f *File) create() (string, error) {
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	rec := record{SchemaVersion: schemaVersion, Token: encoding.EncodeToString(raw), CreatedAt: f.now().UTC()}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	if err := store.WriteFileAtomic(f.path, append(data, '\n')); err != nil {
		return "", fmt.Errorf("write %s: %w", f.name(), err)
	}
	return rec.Token, nil
}
