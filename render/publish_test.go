package render

import (
	"bytes"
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

func TestSyncWithoutDataChangeRewritesNoDomainPage(t *testing.T) {
	t.Parallel()
	// Arrange: dieselben Daten, nur die Abrufzeiten sind neuer
	at := func(ds model.Dataset, when time.Time) model.Dataset {
		for i := range ds.Domains {
			d := &ds.Domains[i]
			d.FetchedAt = ptr(when)
			// Ein Handeintrag behält seinen Zeitpunkt
			if d.Source == model.SourceManual {
				d.FetchedAt = ptr(fixedNow)
			}
			d.RDAPCheckedAt = ptr(when)
			if d.RDAP != nil {
				d.RDAP.CheckedAt = when
				if d.RDAP.LastSuccess != nil {
					d.RDAP.LastSuccess = ptr(when)
				}
			}
		}
		return ds
	}
	contacts := func(when time.Time) map[string]model.ContactRecord {
		return contactsFor("late.example", model.ContactRecord{CheckedAt: when, LastSuccess: ptr(when), Server: "rdap.example"})
	}
	later := fixedNow.Add(8 * time.Hour)
	dir := publishedDir(t, at(manualDataset(), fixedNow))

	// Act
	publishAt(t, dir, at(manualDataset(), later), later)
	before := PagesWithContacts(at(manualDataset(), fixedNow), contacts(fixedNow), fixedNow)
	after := PagesWithContacts(at(manualDataset(), later), contacts(later), later)

	// Assert
	for _, name := range changedFiles(t, dir) {
		if strings.HasPrefix(name, domainPagePrefix) {
			t.Errorf("rewritten without a data change: %s", name)
		}
	}
	for name, content := range after {
		if strings.HasPrefix(name, domainPagePrefix) && !bytes.Equal(content, before[name]) {
			t.Errorf("%s differs without a data change:\n%s", name, content)
		}
	}
}

// datedDataset enthält Domains auf beiden Seiten jeder Grenze, an der sich die
// Anzeige mit dem Datum ändert: abgelaufen, bald fällig, bevorstehend, später,
// dazu ein Handeintrag, eine entsperrte und eine archivierte Domain.
func datedDataset() model.Dataset {
	ds := manualDataset()
	for _, c := range []struct {
		name string
		days int
	}{{"today.example", 0}, {"limit.example", ImminentDays}, {"coming.example", ImminentDays + 1}, {"later.example", ComingDays + 1}} {
		ds.Domains = append(ds.Domains, model.Domain{Name: c.name, Account: "inwx-main", Source: model.SourceRegistrar,
			Expires: ptr(fixedNow.AddDate(0, 0, c.days).Add(90 * time.Minute)), Locked: ptr(c.days != 0), AutoRenew: ptr(true)})
	}
	ds.Domains = append(ds.Domains, model.Domain{Name: "archived.example", Account: "inwx-main", Source: model.SourceRegistrar,
		Expires: ptr(fixedNow.AddDate(0, 0, 3)), ArchivedAt: ptr(fixedNow)})
	return ds
}

// clockPages sind die Seiten, die mit dem Datum rechnen: Befunde, Balken und
// Zeitleiste der Übersicht, Monate und Alter der Statistik.
var clockPages = []string{PageOverview, PageStats}

func TestOnlyOverviewAndStatsChangeWithTheDate(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := datedDataset()
	before := Pages(ds, fixedNow)

	for _, later := range []time.Duration{time.Hour, 24 * time.Hour, 5 * 24 * time.Hour, 45 * 24 * time.Hour, 400 * 24 * time.Hour} {
		// Act
		after := Pages(ds, fixedNow.Add(later))

		// Assert
		if len(after) != len(before) {
			t.Fatalf("after %s: %d pages, want %d", later, len(after), len(before))
		}
		for name, content := range after {
			if !slices.Contains(clockPages, name) && !bytes.Equal(content, before[name]) {
				t.Errorf("after %s: %s differs although no data changed:\n%s", later, name, content)
			}
		}
	}
}

func TestADayLaterPublishRewritesNoDomainOrListPage(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := publishedDir(t, datedDataset())

	// Act
	publishAt(t, dir, datedDataset(), fixedNow.Add(24*time.Hour))

	// Assert
	got := changedFiles(t, dir)
	slices.Sort(got)
	if want := []string{PageOverview + ".md", PageStats + ".md", updatedPage + ".md"}; !slices.Equal(got, want) {
		t.Errorf("rewritten a day later: %v, want %v", got, want)
	}
}
