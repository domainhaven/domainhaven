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

// ContactsFile ist der Dateiname des Kontakt-Caches im Datenverzeichnis.
const ContactsFile = "contacts.json"

// ContactStore lädt und speichert den Kontakt-Cache.
type ContactStore interface {
	LoadContacts(ctx context.Context) (model.ContactCache, error)
	SaveContacts(ctx context.Context, c model.ContactCache) error
}

// ContactsJSON speichert den Kontakt-Cache als eigene Datei neben
// domains.json. Er ist ein Cache: Fehlt die Datei, wird sie beim nächsten
// Sync neu gefüllt. Er liegt getrennt, damit die Kontaktdaten nicht über
// GET /api/domains mit dem Bestand ausgeliefert werden.
type ContactsJSON struct {
	path string
	mu   sync.RWMutex
}

// NewContactsJSON liefert einen Store für dataDir/contacts.json.
func NewContactsJSON(dataDir string) *ContactsJSON {
	return &ContactsJSON{path: filepath.Join(dataDir, ContactsFile)}
}

// LoadContacts liest die Datei. Fehlt sie, ist das Ergebnis ein leerer Cache.
func (s *ContactsJSON) LoadContacts(_ context.Context) (model.ContactCache, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return model.NewContactCache(), nil
	}
	if err != nil {
		return model.ContactCache{}, fmt.Errorf("read %s: %w", ContactsFile, err)
	}
	var c model.ContactCache
	if err := json.Unmarshal(data, &c); err != nil {
		return model.ContactCache{}, fmt.Errorf("parse %s: %w", ContactsFile, err)
	}
	if c.SchemaVersion != model.ContactsSchemaVersion {
		return model.ContactCache{}, fmt.Errorf("%s: %w %d (want %d)", ContactsFile, ErrSchemaVersion, c.SchemaVersion, model.ContactsSchemaVersion)
	}
	if c.Domains == nil {
		c.Domains = map[string]model.ContactRecord{}
	}
	return c, nil
}

// SaveContacts schreibt den Cache atomar.
func (s *ContactsJSON) SaveContacts(_ context.Context, c model.ContactCache) error {
	c.SchemaVersion = model.ContactsSchemaVersion
	if c.Domains == nil {
		c.Domains = map[string]model.ContactRecord{}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", ContactsFile, err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.path, data)
}
