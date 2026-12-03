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

	"github.com/domainhaven/domainhaven/model"
)

// NotifyFile ist der Dateiname des Benachrichtigungszustands im Datenverzeichnis.
const NotifyFile = "notifications.json"

// NotifyStore lädt und speichert den Benachrichtigungszustand.
type NotifyStore interface {
	LoadNotifyState(ctx context.Context) (model.NotifyState, error)
	SaveNotifyState(ctx context.Context, s model.NotifyState) error
}

// NotifyJSON speichert den Benachrichtigungszustand als eigene Datei neben
// domains.json.
type NotifyJSON struct {
	path string
	mu   sync.RWMutex
}

// NewNotifyJSON liefert einen Store für dataDir/notifications.json.
func NewNotifyJSON(dataDir string) *NotifyJSON {
	return &NotifyJSON{path: filepath.Join(dataDir, NotifyFile)}
}

// LoadNotifyState liest die Datei. Fehlt sie, ist noch nichts verschickt.
func (s *NotifyJSON) LoadNotifyState(_ context.Context) (model.NotifyState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return model.NewNotifyState(), nil
	}
	if err != nil {
		return model.NotifyState{}, fmt.Errorf("read %s: %w", NotifyFile, err)
	}
	var st model.NotifyState
	if err := json.Unmarshal(data, &st); err != nil {
		return model.NotifyState{}, fmt.Errorf("parse %s: %w", NotifyFile, err)
	}
	if st.SchemaVersion != model.NotifySchemaVersion {
		return model.NotifyState{}, fmt.Errorf("%s: %w %d (want %d)", NotifyFile, ErrSchemaVersion, st.SchemaVersion, model.NotifySchemaVersion)
	}
	if st.Expiry == nil {
		st.Expiry = map[string]model.ExpiryReminder{}
	}
	if st.Accounts == nil {
		st.Accounts = map[string]model.SyncAlert{}
	}
	return st, nil
}

// SaveNotifyState schreibt den Zustand atomar.
func (s *NotifyJSON) SaveNotifyState(_ context.Context, st model.NotifyState) error {
	st.SchemaVersion = model.NotifySchemaVersion
	if st.Expiry == nil {
		st.Expiry = map[string]model.ExpiryReminder{}
	}
	if st.Accounts == nil {
		st.Accounts = map[string]model.SyncAlert{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", NotifyFile, err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.path, data)
}
