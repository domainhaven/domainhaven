// Package store speichert den Datenbestand. Die Standardimplementierung ist
// eine JSON-Datei mit atomaren Schreibvorgängen.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// DomainsFile ist der Dateiname des Datenbestands im Datenverzeichnis.
const DomainsFile = "domains.json"

// Store lädt und speichert den Datenbestand.
type Store interface {
	Load(ctx context.Context) (model.Dataset, error)
	Save(ctx context.Context, ds model.Dataset) error
}

// ErrSchemaVersion meldet eine Datei, deren Schemaversion nicht unterstützt wird.
var ErrSchemaVersion = errors.New("unsupported schema_version")

// JSONFile speichert den Datenbestand als eine JSON-Datei. Der Mutex
// serialisiert Zugriffe innerhalb des Prozesses; das Umbenennen der
// temporären Datei sorgt dafür, dass Leser nie eine halbe Datei sehen.
type JSONFile struct {
	path string
	mu   sync.RWMutex
}

// NewJSONFile liefert einen Store für dataDir/domains.json.
func NewJSONFile(dataDir string) *JSONFile {
	return &JSONFile{path: filepath.Join(dataDir, DomainsFile)}
}

// Load liest die Datei. Fehlt sie, ist das Ergebnis ein leerer Datenbestand.
func (s *JSONFile) Load(_ context.Context) (model.Dataset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return model.NewDataset(), nil
	}
	if err != nil {
		return model.Dataset{}, fmt.Errorf("read %s: %w", DomainsFile, err)
	}
	var ds model.Dataset
	if err := json.Unmarshal(data, &ds); err != nil {
		return model.Dataset{}, fmt.Errorf("parse %s: %w", DomainsFile, err)
	}
	if ds.SchemaVersion == 1 {
		Migrate1To2(&ds)
	}
	if ds.SchemaVersion != model.CurrentSchemaVersion {
		return model.Dataset{}, fmt.Errorf("%s: %w %d (want %d)", DomainsFile, ErrSchemaVersion, ds.SchemaVersion, model.CurrentSchemaVersion)
	}
	if ds.Domains == nil {
		ds.Domains = []model.Domain{}
	}
	return ds, nil
}

// Migrate1To2 hebt einen Bestand von Version 1 auf Version 2. Version 1
// kannte nur den von Hand eingetragenen Verlängerungspreis; er wird der
// erste Eintrag im Preisverlauf, mit dem Zeitpunkt, zu dem die Domain
// eingetragen wurde. Die Datei selbst wird erst beim nächsten Speichern
// neu geschrieben.
func Migrate1To2(ds *model.Dataset) {
	for _, d := range ds.Domains {
		if d.Source != model.SourceManual || len(ds.Prices[d.Name]) > 0 {
			continue
		}
		p, ok := d.RenewalPrice()
		if !ok {
			continue
		}
		var at time.Time
		if d.FetchedAt != nil {
			at = d.FetchedAt.UTC()
		}
		if ds.Prices == nil {
			ds.Prices = map[string][]model.PriceSnapshot{}
		}
		ds.Prices[d.Name] = []model.PriceSnapshot{{
			At: at, Event: model.PriceAdded, Kind: p.Kind, Amount: p.Amount,
			Currency: p.Currency, Source: model.SourceManual, Account: d.Account,
		}}
	}
	ds.SchemaVersion = 2
}

// Save schreibt ds atomar: erst in eine temporäre Datei im selben
// Verzeichnis, dann Umbenennen über die Zieldatei.
func (s *JSONFile) Save(_ context.Context, ds model.Dataset) error {
	if ds.SchemaVersion != model.CurrentSchemaVersion {
		return fmt.Errorf("save: %w %d (want %d)", ErrSchemaVersion, ds.SchemaVersion, model.CurrentSchemaVersion)
	}
	if ds.Domains == nil {
		ds.Domains = []model.Domain{}
	}
	data, err := json.MarshalIndent(ds, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", DomainsFile, err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.path, data)
}

// WriteFileAtomic schreibt data atomar nach path, wie Save es für
// domains.json tut. Gedacht für andere erzeugte Dateien wie die Seiten.
func WriteFileAtomic(path string, data []byte) error {
	return writeAtomic(path, data)
}

// WriteFileIfChanged schreibt data wie WriteFileAtomic, aber nur, wenn path
// nicht schon genau diesen Inhalt hat. Verglichen wird mit der Datei auf der
// Platte statt mit einem gemerkten Hash: So wird auch eine von außen
// geänderte oder beschädigte Datei ersetzt.
func WriteFileIfChanged(path string, data []byte) (written bool, err error) {
	if sameContent(path, data) {
		return false, nil
	}
	return true, writeAtomic(path, data)
}

// sameContent ist bei jedem Lesefehler false; der Fehler zeigt sich dann beim
// Schreiben. Lstat, damit ein Symlink ersetzt und nicht verfolgt wird.
func sameContent(path string, data []byte) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
		return false
	}
	current, err := os.ReadFile(path)
	return err == nil && bytes.Equal(current, data)
}

func writeAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	// Erst auf die Platte, dann umbenennen, sonst kann nach einem Absturz eine leere Datei übrig bleiben
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	syncDir(dir)
	return nil
}

// syncDir macht das Umbenennen dauerhaft. Nicht jedes System erlaubt Sync
// auf Verzeichnissen, deshalb ist ein Fehler hier nicht fatal.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
