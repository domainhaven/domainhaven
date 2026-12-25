package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestLoadMissingFileReturnsEmptyDataset(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewJSONFile(t.TempDir())

	// Act
	ds, err := s.Load(context.Background())

	// Assert
	if err != nil || ds.SchemaVersion != model.CurrentSchemaVersion || ds.Domains == nil || len(ds.Domains) != 0 {
		t.Fatalf("ds = %+v, err = %v", ds, err)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewJSONFile(t.TempDir())
	expires := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	locked := true
	want := model.Dataset{
		SchemaVersion: model.CurrentSchemaVersion,
		Domains: []model.Domain{{
			Name: "xn--bcher-kva.example", Account: "inwx-main", Locked: &locked, Expires: &expires,
			Cost: &model.Cost{Renewal: "12.50", Currency: "EUR"}, Source: model.SourceManual,
		}},
	}

	// Act
	if err := s.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(context.Background())

	// Assert
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, err = %v\nwant %+v", got, err, want)
	}
}

func TestSaveLeavesNoTempFiles(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	s := NewJSONFile(dir)

	// Act
	for range 3 {
		if err := s.Save(context.Background(), model.NewDataset()); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != DomainsFile {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}
}

func TestFailedSaveKeepsPreviousFile(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	s := NewJSONFile(dir)
	if err := s.Save(context.Background(), model.NewDataset()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, DomainsFile))
	invalid := model.Dataset{SchemaVersion: 99}

	// Act
	err := s.Save(context.Background(), invalid)

	// Assert
	after, _ := os.ReadFile(filepath.Join(dir, DomainsFile))
	if !errors.Is(err, ErrSchemaVersion) || !bytes.Equal(before, after) {
		t.Fatalf("err = %v, file changed: %q -> %q", err, before, after)
	}
}

func TestSaveFailsWhenDirectoryIsMissing(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewJSONFile(filepath.Join(t.TempDir(), "missing"))

	// Act
	err := s.Save(context.Background(), model.NewDataset())

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestLoadRejectsUnknownSchemaVersion(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DomainsFile), []byte(`{"schema_version": 3, "domains": []}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewJSONFile(dir).Load(context.Background())

	// Assert
	if !errors.Is(err, ErrSchemaVersion) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRejectsBrokenJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DomainsFile), []byte(`{"schema_version":`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewJSONFile(dir).Load(context.Background())

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestConcurrentSaveAndLoadAlwaysSeeCompleteFile(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewJSONFile(t.TempDir())
	ds := model.NewDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "example-org.test", Source: model.SourceManual})
	var wg sync.WaitGroup
	errs := make(chan error, 40)

	// Act
	for range 20 {
		wg.Go(func() { errs <- s.Save(context.Background(), ds) })
		wg.Go(func() {
			_, err := s.Load(context.Background())
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	// Assert
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadMigratesVersion1AndSeedsTheManualCost(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	v1 := `{"schema_version": 1, "domains": [
	  {"name": "beispiel.test", "account": "Hetzner", "source": "manual", "fetched_at": "2026-03-01T10:00:00Z", "cost": {"renewal": "9.9", "currency": "EUR"}},
	  {"name": "ohne.test", "account": "Hetzner", "source": "manual"},
	  {"name": "example-org.test", "account": "inwx-main", "source": "registrar"}]}`
	if err := os.WriteFile(filepath.Join(dir, DomainsFile), []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	ds, err := NewJSONFile(dir).Load(context.Background())

	// Assert
	if err != nil || ds.SchemaVersion != model.CurrentSchemaVersion || len(ds.Domains) != 3 {
		t.Fatalf("ds = %+v, err = %v", ds, err)
	}
	want := map[string][]model.PriceSnapshot{"beispiel.test": {{
		At: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), Event: model.PriceAdded, Kind: model.PriceRenewal,
		Amount: "9.90", Currency: "EUR", Source: model.SourceManual, Account: "Hetzner",
	}}}
	if !reflect.DeepEqual(ds.Prices, want) {
		t.Errorf("prices = %+v, want %+v", ds.Prices, want)
	}
}

func TestArchivedAtSurvivesSaveAndLoadAndIsOptional(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewJSONFile(t.TempDir())
	at := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "archived.example", Source: model.SourceManual, ArchivedAt: &at},
		{Name: "active.example", Source: model.SourceManual},
	}

	// Act
	if err := s.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(context.Background())
	raw, _ := os.ReadFile(s.path)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 2 || !got.Domains[0].Archived() || !got.Domains[0].ArchivedAt.Equal(at) || got.Domains[1].Archived() {
		t.Errorf("domains = %+v", got.Domains)
	}
	if n := strings.Count(string(raw), `"archived_at"`); n != 1 {
		t.Errorf("archived_at written %d times, want only for the archived domain", n)
	}
}

func TestWriteFileIfChangedSkipsTheSameContent(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		current string
		want    bool
	}{
		"same content":             {current: "new", want: false},
		"same length, other bytes": {current: "old", want: true},
		"other length":             {current: "older", want: true},
		"empty file after a crash": {current: "", want: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			path := filepath.Join(t.TempDir(), "page.md")
			if err := os.WriteFile(path, []byte(tc.current), 0o600); err != nil {
				t.Fatal(err)
			}

			// Act
			written, err := WriteFileIfChanged(path, []byte("new"))

			// Assert
			got, readErr := os.ReadFile(path)
			if err != nil || readErr != nil || written != tc.want || string(got) != "new" {
				t.Fatalf("written = %v, err = %v, content = %q, %v", written, err, got, readErr)
			}
		})
	}
}

func TestWriteFileIfChangedCreatesAMissingFile(t *testing.T) {
	t.Parallel()
	// Arrange
	path := filepath.Join(t.TempDir(), "page.md")

	// Act
	written, err := WriteFileIfChanged(path, []byte("new"))

	// Assert
	got, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || !written || string(got) != "new" {
		t.Fatalf("written = %v, err = %v, content = %q, %v", written, err, got, readErr)
	}
}

func TestWriteFileIfChangedReplacesASymlink(t *testing.T) {
	t.Parallel()
	// Arrange: Das Ziel hat schon den Inhalt, die Seite selbst ist nur ein Link
	dir := t.TempDir()
	target, path := filepath.Join(dir, "target"), filepath.Join(dir, "page.md")
	if err := os.WriteFile(target, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	// Act
	written, err := WriteFileIfChanged(path, []byte("new"))

	// Assert
	info, statErr := os.Lstat(path)
	if err != nil || statErr != nil || !written || !info.Mode().IsRegular() {
		t.Fatalf("written = %v, err = %v, info = %v, %v", written, err, info, statErr)
	}
}
