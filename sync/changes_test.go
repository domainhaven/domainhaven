package sync

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/store"
)

var (
	changeT0 = time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	changeT1 = time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
)

func boolPtr(b bool) *bool { return &b }

// startedDataset ist ein Bestand, dessen Verlauf schon begonnen hat.
func startedDataset(domains ...model.Domain) model.Dataset {
	since := changeT0
	return model.Dataset{Domains: domains, HistorySince: &since}
}

func trackedDomain() model.Domain {
	expires := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	return model.Domain{Name: "example-org.test", Account: "inwx-main", Source: model.SourceRegistrar,
		Expires: &expires, Locked: boolPtr(true), AutoRenew: boolPtr(true), Status: "ok"}
}

func TestTrackChangesStartsWithABaselineAndRecordsNothing(t *testing.T) {
	t.Parallel()
	// Arrange
	before := trackedDomain()
	after := trackedDomain()
	after.Locked = boolPtr(false)
	ds := model.Dataset{Domains: []model.Domain{after, {Name: "new.example", Account: "inwx-main", Source: model.SourceRegistrar}}}

	// Act
	TrackChanges(&ds, []model.Domain{before}, changeT1)

	// Assert
	if ds.HistorySince == nil || !ds.HistorySince.Equal(changeT1) {
		t.Errorf("history_since = %v, want %v", ds.HistorySince, changeT1)
	}
	if len(ds.Changes) != 0 {
		t.Errorf("baseline recorded changes: %+v", ds.Changes)
	}
}

func TestTrackChangesRecordsEachChangedFieldWithOldAndNewValue(t *testing.T) {
	t.Parallel()
	// Arrange
	before := trackedDomain()
	after := trackedDomain()
	renewed := before.Expires.AddDate(1, 0, 0)
	created := time.Date(2009, 5, 4, 0, 0, 0, 0, time.UTC)
	after.Expires, after.Created, after.Locked, after.AutoRenew, after.Status = &renewed, &created, boolPtr(false), nil, "clientHold"
	ds := startedDataset(after)

	// Act
	TrackChanges(&ds, []model.Domain{before}, changeT1)

	// Assert
	want := []model.Change{
		{At: changeT1, Event: model.ChangeUpdated, Field: "expires", Old: "2027-03-01T00:00:00Z", New: "2028-03-01T00:00:00Z", Account: "inwx-main", Source: model.SourceRegistrar},
		{At: changeT1, Event: model.ChangeUpdated, Field: "created", New: "2009-05-04T00:00:00Z", Account: "inwx-main", Source: model.SourceRegistrar},
		{At: changeT1, Event: model.ChangeUpdated, Field: "locked", Old: "true", New: "false", Account: "inwx-main", Source: model.SourceRegistrar},
		{At: changeT1, Event: model.ChangeUpdated, Field: "auto_renew", Old: "true", Account: "inwx-main", Source: model.SourceRegistrar},
		{At: changeT1, Event: model.ChangeUpdated, Field: "status", Old: "ok", New: "clientHold", Account: "inwx-main", Source: model.SourceRegistrar},
	}
	if got := ds.Changes["example-org.test"]; !reflect.DeepEqual(got, want) {
		t.Errorf("changes =\n%+v\nwant\n%+v", got, want)
	}
}

func TestTrackChangesRecordsNothingWhenNothingChanged(t *testing.T) {
	t.Parallel()
	// Arrange
	d := trackedDomain()
	fetched := changeT1
	after := d
	after.FetchedAt = &fetched
	after.Prices = []model.Price{{Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR"}}
	ds := startedDataset(after)

	// Act
	TrackChanges(&ds, []model.Domain{d}, changeT1)

	// Assert
	if len(ds.Changes) != 0 {
		t.Errorf("changes = %+v, want none (prices belong to the price history)", ds.Changes)
	}
}

func TestTrackChangesRecordsAddedAndRemovedRecords(t *testing.T) {
	t.Parallel()
	// Arrange
	gone := model.Domain{Name: "gone.example", Account: "inwx-main", Source: model.SourceRegistrar}
	added := model.Domain{Name: "new.example", Source: model.SourceManual, Account: "Hetzner"}
	ds := startedDataset(added)

	// Act
	TrackChanges(&ds, []model.Domain{gone}, changeT1)

	// Assert
	if got := ds.Changes["gone.example"]; len(got) != 1 || got[0].Event != model.ChangeRemoved || got[0].Account != "inwx-main" {
		t.Errorf("gone.example = %+v", got)
	}
	if got := ds.Changes["new.example"]; len(got) != 1 || got[0].Event != model.ChangeAdded || got[0].Source != model.SourceManual {
		t.Errorf("new.example = %+v", got)
	}
}

func TestTrackChangesRecordsAMoveBetweenAccountsAsOneChange(t *testing.T) {
	t.Parallel()
	// Arrange
	before := trackedDomain()
	after := trackedDomain()
	after.Account = "ionos"
	ds := startedDataset(after)

	// Act
	TrackChanges(&ds, []model.Domain{before}, changeT1)

	// Assert
	got := ds.Changes["example-org.test"]
	if len(got) != 1 || got[0].Field != model.ChangeFieldAccount || got[0].Old != "inwx-main" || got[0].New != "ionos" {
		t.Errorf("changes = %+v, want one account change", got)
	}
}

func TestTrackChangesRecordsArchivingOncePerName(t *testing.T) {
	t.Parallel()
	// Arrange
	manual := model.Domain{Name: "example-org.test", Source: model.SourceManual, Account: "Hetzner"}
	registrar := trackedDomain()
	at := changeT1
	archivedManual, archivedRegistrar := manual, registrar
	archivedManual.ArchivedAt, archivedRegistrar.ArchivedAt = &at, &at
	ds := startedDataset(archivedManual, archivedRegistrar)

	// Act
	TrackChanges(&ds, []model.Domain{manual, registrar}, changeT1)
	restored := startedDataset(manual, registrar)
	restored.Changes = ds.Changes
	TrackChanges(&restored, []model.Domain{archivedManual, archivedRegistrar}, changeT1.Add(time.Hour))

	// Assert
	got := restored.Changes["example-org.test"]
	if len(got) != 2 || got[0].Event != model.ChangeArchived || got[1].Event != model.ChangeRestored {
		t.Errorf("changes = %+v, want archived then restored", got)
	}
}

func TestTrackChangesShortensLongNotes(t *testing.T) {
	t.Parallel()
	// Arrange
	before := model.Domain{Name: "example-org.test", Source: model.SourceManual, Notes: "old"}
	after := before
	after.Notes = strings.Repeat("ä", maxNoteLength+5)
	ds := startedDataset(after)

	// Act
	TrackChanges(&ds, []model.Domain{before}, changeT1)

	// Assert
	got := ds.Changes["example-org.test"]
	if len(got) != 1 || got[0].Old != "old" || got[0].New != strings.Repeat("ä", maxNoteLength)+"…" {
		t.Errorf("changes = %+v", got)
	}
}

func TestRepoUpdateRecordsChangesFromTheSecondUpdateOn(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	now := changeT0
	repo := &Repo{Store: st, Now: func() time.Time { return now }}
	add := func(ds *model.Dataset) error {
		ds.Domains = append(ds.Domains, model.Domain{Name: "example-org.test", Source: model.SourceManual})
		return nil
	}

	// Act
	if _, err := repo.Update(context.Background(), func(*model.Dataset) error { return nil }); err != nil {
		t.Fatal(err)
	}
	now = changeT1
	ds, err := repo.Update(context.Background(), add)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if ds.HistorySince == nil || !ds.HistorySince.Equal(changeT0) {
		t.Errorf("history_since = %v, want the first update", ds.HistorySince)
	}
	saved, _ := st.Load(context.Background())
	if got := saved.Changes["example-org.test"]; len(got) != 1 || got[0].Event != model.ChangeAdded || !got[0].At.Equal(changeT1) {
		t.Errorf("saved changes = %+v", got)
	}
}

func TestContactChangesNameServersAndRolesOnly(t *testing.T) {
	t.Parallel()
	// Arrange
	then, now := changeT0, changeT1
	old := model.ContactRecord{CheckedAt: then, LastSuccess: &then, Nameservers: []string{"NS2.example-net.test", "ns1.example-net.test"},
		Contacts: []model.Contact{{Role: "registrant", Name: "Jane Doe"}, {Role: "technical", Email: "tech@example-net.test"}}}
	rec := model.ContactRecord{CheckedAt: now, LastSuccess: &now, Nameservers: []string{"ns1.other.test"},
		Contacts: []model.Contact{{Role: "registrant", Name: "Jane Doe"}, {Role: "administrative", Name: "Admin"}}}

	// Act
	got := contactChanges(old, rec, now)

	// Assert
	want := []model.Change{
		{At: now, Event: model.ChangeUpdated, Field: "nameservers", Old: "ns1.example-net.test, ns2.example-net.test", New: "ns1.other.test"},
		{At: now, Event: model.ChangeUpdated, Field: "contacts", New: "administrative, technical"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changes =\n%+v\nwant\n%+v", got, want)
	}
	for _, c := range got {
		if strings.Contains(c.Old+c.New, "Jane") || strings.Contains(c.Old+c.New, "@") {
			t.Errorf("change carries personal data: %+v", c)
		}
	}
}

func TestContactChangesIgnoreAFailedLookup(t *testing.T) {
	t.Parallel()
	// Arrange
	then, now := changeT0, changeT1
	old := model.ContactRecord{CheckedAt: then, LastSuccess: &then, Nameservers: []string{"ns1.example-net.test"}}
	failed := model.ContactRecord{CheckedAt: now, LastSuccess: &then, Error: "timeout"}

	// Act
	got := contactChanges(old, failed, now)

	// Assert
	if got != nil {
		t.Errorf("changes = %+v, want none", got)
	}
}

func TestRunRecordsChangedNameServersFromTheContactsCache(t *testing.T) {
	t.Parallel()
	// Arrange
	answer := rdapAnswer("a.example")
	answer.Nameservers = []string{"ns1.example-net.test"}
	lookup := &fakeRDAP{results: map[string]rdap.Result{"a.example": answer}}
	s, _ := newContactsSyncer(t, []string{"a.example"}, lookup)
	s.ContactsTTL = time.Nanosecond
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	answer.Nameservers = []string{"ns1.other.test"}
	lookup.mu.Lock()
	lookup.results["a.example"] = answer
	lookup.mu.Unlock()
	later := fixedNow.Add(time.Hour)
	s.Now = func() time.Time { return later }

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := s.Repo.Load(context.Background())
	got := saved.Changes["a.example"]
	if len(got) != 1 || got[0].Field != model.ChangeFieldNameservers || got[0].Old != "ns1.example-net.test" || got[0].New != "ns1.other.test" {
		t.Errorf("changes = %+v", got)
	}
}
