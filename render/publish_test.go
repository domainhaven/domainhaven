package render

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// publishedDir enthält die Seiten von ds zum Zeitpunkt fixedNow. Alle Dateien
// tragen danach eine alte Änderungszeit, an der changedFiles sie erkennt.
func publishedDir(t *testing.T, ds model.Dataset) string {
	t.Helper()
	dir := t.TempDir()
	publishAt(t, dir, ds, fixedNow)
	for _, name := range fileNames(t, dir) {
		if err := os.Chtimes(filepath.Join(dir, name), time.Unix(0, 0), time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func publishAt(t *testing.T, dir string, ds model.Dataset, now time.Time) {
	t.Helper()
	r := Renderer{Dir: dir, Now: func() time.Time { return now }}
	if err := r.Publish(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
}

func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// changedFiles sind die Dateien, die seit publishedDir geschrieben wurden.
func changedFiles(t *testing.T, dir string) []string {
	t.Helper()
	return slices.DeleteFunc(fileNames(t, dir), func(name string) bool {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime().Equal(time.Unix(0, 0))
	})
}

func readUpdated(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "updated.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUnchangedPublishWritesNoFile(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := publishedDir(t, sampleDataset())

	// Act: später am selben Tag; die Resttage sind dieselben
	publishAt(t, dir, sampleDataset(), fixedNow.Add(8*time.Hour))

	// Assert
	if got := changedFiles(t, dir); len(got) != 0 {
		t.Errorf("written although nothing changed: %v", got)
	}
	if got := readUpdated(t, dir); got != "updated 28 Nov 2026, 09:00 UTC\n" {
		t.Errorf("updated.md = %q", got)
	}
}

func TestChangedDomainWritesOnlyItsPagesAndTheTime(t *testing.T) {
	t.Parallel()
	// Arrange: late.example verliert die Transfersperre
	dir := publishedDir(t, sampleDataset())
	ds := sampleDataset()
	ds.Domains[0].Locked = ptr(false)

	// Act
	publishAt(t, dir, ds, fixedNow.Add(5*time.Minute))

	// Assert
	want := []string{"account-inwx-main.md", "deadlines.md", "domain-late.example.md", "domains.md", "overview.md", "stats.md", "updated.md"}
	if got := changedFiles(t, dir); !slices.Equal(got, want) {
		t.Errorf("written = %v, want %v", got, want)
	}
	if got := readUpdated(t, dir); got != "updated 28 Nov 2026, 09:05 UTC\n" {
		t.Errorf("updated.md = %q", got)
	}
}

func TestPublishReplacesADamagedPage(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := publishedDir(t, sampleDataset())
	page := filepath.Join(dir, "domains.md")
	if err := os.WriteFile(page, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	publishAt(t, dir, sampleDataset(), fixedNow)

	// Assert
	data, err := os.ReadFile(page)
	if err != nil || !strings.Contains(string(data), "late&#46;example") {
		t.Errorf("domains.md = %q, %v", data, err)
	}
}

func TestPublishRestoresAMissingUpdateTime(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := publishedDir(t, sampleDataset())
	if err := os.Remove(filepath.Join(dir, "updated.md")); err != nil {
		t.Fatal(err)
	}

	// Act
	publishAt(t, dir, sampleDataset(), fixedNow)

	// Assert
	if got := changedFiles(t, dir); !slices.Equal(got, []string{"updated.md"}) {
		t.Errorf("written = %v", got)
	}
}

func TestEveryPageLeavesRoomForTheUpdateTime(t *testing.T) {
	t.Parallel()
	for name, content := range Pages(manualDataset(), fixedNow) {
		if strings.Count(string(content), "data-dh-updated") != 1 {
			t.Errorf("%s: no single place for the update time", name)
		}
	}
}
