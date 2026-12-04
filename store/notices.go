package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// NoticesFile ist der Dateiname der weggeklickten Hinweise im Datenverzeichnis.
const NoticesFile = "notices.json"

// NoticesSchemaVersion ist die Version des Formats von notices.json.
const NoticesSchemaVersion = 1

// NoticeState merkt sich, welche Hinweise der Oberfläche weggeklickt sind:
// Kennung und Zeitpunkt. Die Hinweise selbst entstehen bei jedem Abruf neu
// aus dem Bestand und dem Update-Check.
type NoticeState struct {
	SchemaVersion int                  `json:"schema_version"`
	Dismissed     map[string]time.Time `json:"dismissed"`
}

// NoticeStore lädt und speichert den Zustand der Hinweise.
type NoticeStore interface {
	LoadNoticeState(ctx context.Context) (NoticeState, error)
	SaveNoticeState(ctx context.Context, s NoticeState) error
}

// NoticesJSON speichert den Zustand der Hinweise als eigene Datei neben
// domains.json.
type NoticesJSON struct {
	path string
	mu   sync.RWMutex
}

// NewNoticesJSON liefert einen Store für dataDir/notices.json.
func NewNoticesJSON(dataDir string) *NoticesJSON {
	return &NoticesJSON{path: filepath.Join(dataDir, NoticesFile)}
}

// LoadNoticeState liest die Datei. Fehlt sie, ist nichts weggeklickt.
func (s *NoticesJSON) LoadNoticeState(_ context.Context) (NoticeState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return NoticeState{SchemaVersion: NoticesSchemaVersion, Dismissed: map[string]time.Time{}}, nil
	}
	if err != nil {
		return NoticeState{}, fmt.Errorf("read %s: %w", NoticesFile, err)
	}
	var st NoticeState
	if err := json.Unmarshal(data, &st); err != nil {
		return NoticeState{}, fmt.Errorf("parse %s: %w", NoticesFile, err)
	}
	if st.SchemaVersion != NoticesSchemaVersion {
		return NoticeState{}, fmt.Errorf("%s: %w %d (want %d)", NoticesFile, ErrSchemaVersion, st.SchemaVersion, NoticesSchemaVersion)
	}
	if st.Dismissed == nil {
		st.Dismissed = map[string]time.Time{}
	}
	return st, nil
}

// SaveNoticeState schreibt den Zustand atomar.
func (s *NoticesJSON) SaveNoticeState(_ context.Context, st NoticeState) error {
	st.SchemaVersion = NoticesSchemaVersion
	if st.Dismissed == nil {
		st.Dismissed = map[string]time.Time{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", NoticesFile, err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.path, data)
}
