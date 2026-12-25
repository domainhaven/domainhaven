package sync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
)

var archivedAt = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

// saveDomains legt einen Bestand mit domains an.
func saveDomains(t *testing.T, st store.Store, domains ...model.Domain) {
	t.Helper()
	ds := model.NewDataset()
	ds.Domains = domains
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
}

func archivedRegistrarDomain(name, account string) model.Domain {
	d := domain(name)
	d.Account, d.Source = account, model.SourceRegistrar
	at := archivedAt
	d.ArchivedAt = &at
	return d
}

func TestSetArchivedArchivesAllRecordsOfANameAndKeepsTheirData(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	a, b := domain("shared.example"), domain("shared.example")
	a.Account, a.Source = "a", model.SourceRegistrar
	b.Account, b.Source = "b", model.SourceRegistrar
	other := domain("other.example")
	other.Source = model.SourceManual
	saveDomains(t, st, a, b, other)
	rec := &recordingAudit{}
	archiver := &Archiver{Repo: &Repo{Store: st}, Audit: rec, Now: func() time.Time { return fixedNow }}

	// Act
	res, err := archiver.SetArchived(context.Background(), " Shared.Example ", true)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if res.Domain != "shared.example" || !res.Archived || res.Records != 2 || res.ArchivedAt == nil || !res.ArchivedAt.Equal(fixedNow) {
		t.Errorf("result = %+v", res)
	}
	ds, _ := st.Load(context.Background())
	for _, d := range ds.Domains {
		if d.Archived() != (d.Name == "shared.example") {
			t.Errorf("%s/%s archived = %v", d.Name, d.Account, d.ArchivedAt)
		}
		if d.Expires == nil {
			t.Errorf("%s lost its expiry date", d.Name)
		}
	}
	if len(rec.events) != 1 || rec.events[0].Action != "domain.archive" || rec.events[0].Outcome != "success" || rec.events[0].Routine {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestSetArchivedKeepsTheFirstTimeAndRestoreClearsIt(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("old.example", "a"))
	archiver := &Archiver{Repo: &Repo{Store: st}, Now: func() time.Time { return fixedNow }}

	// Act
	again, err := archiver.SetArchived(context.Background(), "old.example", true)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := archiver.SetArchived(context.Background(), "old.example", false)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if again.ArchivedAt == nil || !again.ArchivedAt.Equal(archivedAt) {
		t.Errorf("archiving again moved the time: %+v", again)
	}
	if restored.Archived || restored.ArchivedAt != nil || restored.Records != 1 {
		t.Errorf("restore result = %+v", restored)
	}
	if loadDomain(t, st, "old.example").Archived() {
		t.Error("domain is still archived after restore")
	}
}

func TestSetArchivedReportsAnUnknownName(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, domain("known.example"))
	rec := &recordingAudit{}
	archiver := &Archiver{Repo: &Repo{Store: st}, Audit: rec}

	// Act
	_, err := archiver.SetArchived(context.Background(), "unknown.example", false)

	// Assert
	if !errors.Is(err, ErrDomainNotFound) {
		t.Errorf("err = %v, want ErrDomainNotFound", err)
	}
	if len(rec.events) != 1 || rec.events[0].Action != "domain.restore" || rec.events[0].Outcome != "failure" {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestRunKeepsAnArchivedDomainArchivedAndUpdatesItsData(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("gone.example", "a"), archivedRegistrarDomain("gone.example", "b"))
	later := fixedNow.AddDate(2, 0, 0)
	fresh := domain("gone.example")
	fresh.Expires = &later
	readers := fakeReaders{
		domains: map[string][]model.Domain{"a": {fresh}},
		errs:    map[string]error{"b": errors.New("timeout")},
	}
	s, _, _ := newSyncer(t, readers, accounts("a", "b"), st)

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 2 {
		t.Fatalf("domains = %+v", ds.Domains)
	}
	for _, d := range ds.Domains {
		if d.ArchivedAt == nil || !d.ArchivedAt.Equal(archivedAt) {
			t.Errorf("%s/%s archived_at = %v, want %v", d.Name, d.Account, d.ArchivedAt, archivedAt)
		}
	}
	if d := ds.Domains[0]; d.Account != "a" || !d.Expires.Equal(later) {
		t.Errorf("data of the archived domain not updated: %+v", d)
	}
}

func TestRunDoesNotArchiveADomainOfTheSameNameInAnotherAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("moved.example", "a"))
	readers := fakeReaders{domains: map[string][]model.Domain{"b": {domain("moved.example")}}}
	s, _, _ := newSyncer(t, readers, accounts("a", "b"), st)

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 1 || ds.Domains[0].Account != "b" || ds.Domains[0].Archived() {
		t.Errorf("domains = %+v", ds.Domains)
	}
}

// archivingReader archiviert während des Abrufs, wie es
// POST /api/domains/{name}/archive während eines laufenden Syncs täte.
type archivingReader struct {
	archiver *Archiver
}

func (r archivingReader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	_, err := r.archiver.SetArchived(ctx, "busy.example", true)
	return []model.Domain{domain("busy.example")}, err
}

func TestRunKeepsAnArchiveMadeWhileItRuns(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	busy := domain("busy.example")
	busy.Account, busy.Source = "a", model.SourceRegistrar
	saveDomains(t, st, busy)
	s, _, _ := newSyncer(t, fakeReaders{}, accounts("a"), st)
	archiver := &Archiver{Repo: s.Repo, Now: func() time.Time { return fixedNow }}
	reg := registrar.NewRegistry()
	_ = reg.Register("fake", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return archivingReader{archiver: archiver}, nil
	})
	s.Registry = reg

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	if !loadDomain(t, st, "busy.example").Archived() {
		t.Error("the archive made during the sync was lost")
	}
}

func TestRunAsksRDAPNothingAboutArchivedDomainsAndKeepsTheirContacts(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{results: map[string]rdap.Result{"active.example": rdapAnswer("active.example"), "archived.example": rdapAnswer("archived.example")}}
	s, contacts := newContactsSyncer(t, []string{"active.example"}, lookup)
	st := s.Repo.Store
	old := model.ContactRecord{CheckedAt: fixedNow.AddDate(-1, 0, 0), Server: "rdap.old.test"}
	cache := model.NewContactCache()
	cache.Domains["archived.example"] = old
	if err := contacts.SaveContacts(context.Background(), cache); err != nil {
		t.Fatal(err)
	}
	// Ohne Ablaufdatum und Status: eine aktive Domain würde ergänzt
	archived := archivedRegistrarDomain("archived.example", "a")
	archived.Expires = nil
	manual := model.Domain{Name: "manual.example", Account: "Hetzner", Source: model.SourceManual, ArchivedAt: archived.ArchivedAt,
		RDAP: &model.RDAPInfo{Registrar: "old", CheckedAt: archivedAt}}
	saveDomains(t, st, archived, manual)
	active := domain("active.example")
	active.Created, active.Status = &rdapRegistered, "ok"
	fetchedArchived := domain("archived.example")
	fetchedArchived.Expires = nil
	s.Registry = fakeReaders{domains: map[string][]model.Domain{"a": {active, fetchedArchived}}}.registry(t)
	enricher := &fakeEnricher{}
	s.Manual = enricher

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	if n := lookup.count("archived.example"); n != 0 {
		t.Errorf("RDAP asked %d times about the archived domain", n)
	}
	if len(enricher.seen) != 0 {
		t.Errorf("archived manual domain enriched: %v", enricher.seen)
	}
	if got := loadDomain(t, st, "manual.example"); got.RDAP == nil || got.RDAP.Registrar != "old" {
		t.Errorf("manual RDAP data = %+v, want the old data", got.RDAP)
	}
	cache = loadContacts(t, contacts)
	if rec, ok := cache.Domains["archived.example"]; !ok || rec.Server != "rdap.old.test" {
		t.Errorf("contacts of the archived domain = %+v, %v; want the old entry", rec, ok)
	}
	if _, ok := cache.Domains["active.example"]; !ok {
		t.Error("contacts of the active domain were not fetched")
	}
}

// unconfiguredDataset hat ein nicht mehr konfiguriertes Konto "old" mit zwei
// aktiven und einer schon archivierten Domain.
func unconfiguredDataset(t *testing.T, st store.Store) {
	t.Helper()
	a, b, manual := domain("a.example"), domain("b.example"), domain("m.example")
	a.Account, a.Source = "old", model.SourceRegistrar
	b.Account, b.Source = "old", model.SourceRegistrar
	manual.Account, manual.Source = "old", model.SourceManual
	ds := model.NewDataset()
	since := archivedAt
	ds.HistorySince = &since
	ds.Domains = []model.Domain{a, b, manual, archivedRegistrarDomain("gone.example", "old")}
	ds.Accounts = []model.AccountStatus{{ID: "old", NotConfigured: true, Error: NotConfiguredError, Domains: 3}}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveAccountArchivesItsActiveDomainsAndRecordsTheHistory(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	unconfiguredDataset(t, st)
	rec := &recordingAudit{}
	archiver := &Archiver{Repo: &Repo{Store: st}, Audit: rec, Accounts: registrar.NewAccountSet(nil), Now: func() time.Time { return fixedNow }}

	// Act
	res, err := archiver.ArchiveAccount(context.Background(), "old")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if res.Account != "old" || res.Domains != 2 {
		t.Errorf("result = %+v", res)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Accounts) != 0 {
		t.Errorf("accounts = %+v", ds.Accounts)
	}
	for _, d := range ds.Domains {
		if d.Archived() == (d.Source == model.SourceManual) || d.LostAt != nil {
			t.Errorf("%s archived = %v, lost = %v", d.Name, d.ArchivedAt, d.LostAt)
		}
	}
	for _, name := range []string{"a.example", "b.example"} {
		if h := ds.Changes[name]; len(h) != 1 || h[0].Event != model.ChangeArchived {
			t.Errorf("history of %s = %+v", name, h)
		}
	}
	if len(rec.events) != 1 || rec.events[0].Action != "account.archive" || rec.events[0].Outcome != "success" || rec.events[0].Account != "old" {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestArchiveAccountRefusesConfiguredAndUnknownAccounts(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		id   string
		want error
	}{
		"configured again, not synced yet": {"old", ErrAccountConfigured},
		"unknown":                          {"nope", ErrNoUnconfiguredAccount},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			st := store.NewJSONFile(t.TempDir())
			unconfiguredDataset(t, st)
			accounts := registrar.NewAccountSet([]model.RegistrarAccount{{ID: "old", Adapter: "inwx"}})
			rec := &recordingAudit{}
			archiver := &Archiver{Repo: &Repo{Store: st}, Audit: rec, Accounts: accounts}

			// Act
			_, err := archiver.ArchiveAccount(context.Background(), c.id)

			// Assert
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			ds, _ := st.Load(context.Background())
			if len(ds.Accounts) != 1 || ds.Domains[0].Archived() {
				t.Errorf("data changed: %+v", ds)
			}
			if len(rec.events) != 1 || rec.events[0].Outcome != "failure" {
				t.Errorf("audit = %+v", rec.events)
			}
		})
	}
}
