package calendar

import (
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

	"github.com/domainhaven/domainhaven/store"
)

// TokenFile ist der Dateiname des Tokens im Datenverzeichnis.
const TokenFile = "calendar.json"

// tokenSchemaVersion ist die Version von calendar.json.
const tokenSchemaVersion = 1

// tokenBytes ist die Länge des Tokens vor der Kodierung: 256 Bit.
const tokenBytes = 32

// encoding kodiert das Token ohne Zeichen, die in einer URL maskiert
// werden müssten.
var encoding = base64.RawURLEncoding

// tokenRecord ist der Inhalt von calendar.json.
type tokenRecord struct {
	SchemaVersion int       `json:"schema_version"`
	Token         string    `json:"token"`
	CreatedAt     time.Time `json:"created_at"`
}

// Tokens verwaltet das Token des Kalender-Abos in calendar.json im
// Datenverzeichnis. Die Datei wird bei jeder Prüfung neu gelesen, damit ein
// neues Token von domainhaven calendar-reset sofort gilt, auch wenn der
// Server dabei läuft.
type Tokens struct {
	path string
	now  func() time.Time
	mu   sync.Mutex
}

// NewTokens liefert die Verwaltung für dataDir/calendar.json. now darf nil
// sein.
func NewTokens(dataDir string, now func() time.Time) *Tokens {
	if now == nil {
		now = time.Now
	}
	return &Tokens{path: filepath.Join(dataDir, TokenFile), now: now}
}

// Token liefert das Token und erzeugt es beim ersten Aufruf.
func (t *Tokens) Token() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tok, err := t.load()
	if err != nil || tok != "" {
		return tok, err
	}
	return t.create()
}

// Reset ersetzt das Token; der alte Link gilt danach nicht mehr.
func (t *Tokens) Reset() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.create()
}

// Check vergleicht candidate in konstanter Zeit mit dem Token. Ohne Token,
// etwa bevor jemand den Link geöffnet hat, gilt keiner.
func (t *Tokens) Check(candidate string) (bool, error) {
	t.mu.Lock()
	tok, err := t.load()
	t.mu.Unlock()
	if err != nil || tok == "" {
		return false, err
	}
	// Über die Hashes sind beide Werte gleich lang; die Laufzeit verrät so
	// nicht einmal die Länge des Kandidaten
	want := sha256.Sum256([]byte(tok))
	got := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1, nil
}

// load liest das Token; fehlt die Datei, ist es "".
func (t *Tokens) load() (string, error) {
	data, err := os.ReadFile(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", TokenFile, err)
	}
	var rec tokenRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return "", fmt.Errorf("parse %s: %w", TokenFile, err)
	}
	if rec.SchemaVersion != tokenSchemaVersion {
		return "", fmt.Errorf("%s: %w %d (want %d)", TokenFile, store.ErrSchemaVersion, rec.SchemaVersion, tokenSchemaVersion)
	}
	raw, err := encoding.DecodeString(rec.Token)
	if err != nil || len(raw) != tokenBytes {
		return "", fmt.Errorf("%s: invalid token; run domainhaven calendar-reset to create a new one", TokenFile)
	}
	return rec.Token, nil
}

// create erzeugt ein neues Token und schreibt es atomar mit den Rechten
// 0600 (os.CreateTemp in store.WriteFileAtomic).
func (t *Tokens) create() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	rec := tokenRecord{SchemaVersion: tokenSchemaVersion, Token: encoding.EncodeToString(raw), CreatedAt: t.now().UTC()}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	if err := store.WriteFileAtomic(t.path, append(data, '\n')); err != nil {
		return "", fmt.Errorf("write %s: %w", TokenFile, err)
	}
	return rec.Token, nil
}
