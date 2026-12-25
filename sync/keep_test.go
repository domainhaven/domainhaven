package sync

import (
	"context"
	"errors"
	"reflect"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
)

// Tests zu #126: Kein Sync leert den Bestand, nur weil ein Konto fehlt oder
// scheitert; ins Archiv kommt nur, was ein abgerufenes Konto nicht mehr meldet.

var laterNow = fixedNow.Add(6 * time.Hour)

func names(domains []model.Domain) string {
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		out = append(out, d.Account+"/"+d.Name)
	}
	return strings.Join(out, ",")
}

func statusOf(t *testing.T, ds model.Dataset, id string) model.AccountStatus {
	t.Helper()
	for _, st := range ds.Accounts {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("no status for %q in %+v", id, ds.Accounts)
	return model.AccountStatus{}
}

func recordOf(t *testing.T, ds model.Dataset, account, name string) model.Domain {
	t.Helper()
	for _, d := range ds.Domains {
		if d.Account == account && d.Name == name {
			return d
		}
	}
	t.Fatalf("no record %s/%s in %s", account, name, names(ds.Domains))
	return model.Domain{}
}

// twoAccounts synct a und b einmal und liefert den Syncer, sein Konto-Set
// und den Bestand danach.
func twoAccounts(t *testing.T) (*Syncer, *registrar.AccountSet, store.Store, model.Dataset) {
	t.Helper()
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example")},
		"b": {domain("b1.example"), domain("b2.example")},
	}}
	set := registrar.NewAccountSet([]model.RegistrarAccount{
		{ID: "a", Adapter: "fake"},
		{ID: "b", Adapter: "fake", Label: "Main", Origin: model.OriginDetected},
	})
	s, _, _ := newSyncer(t, readers, nil, st)
	s.Accounts = set
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return laterNow }
	return s, set, st, before
}

func TestRunKeepsTheDomainsOfAnAccountThatIsNoLongerConfigured(t *testing.T) {
	t.Parallel()
	// Arrange: b verschwindet aus der Konfiguration, etwa durch einen
	// umbenannten Variablennamen
	s, set, st, before := twoAccounts(t)
	set.Set(accounts("a"))

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 0 || res.Domains != 3 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	if got := names(ds.Domains); got != "a/a1.example,b/b1.example,b/b2.example" {
		t.Fatalf("domains = %s", got)
	}
	for _, name := range []string{"b1.example", "b2.example"} {
		if got, want := recordOf(t, ds, "b", name), recordOf(t, before, "b", name); !reflect.DeepEqual(got, want) {
			t.Errorf("%s changed:\n got %+v\nwant %+v", name, got, want)
		}
	}
	b := statusOf(t, ds, "b")
	if !b.NotConfigured || b.Error != "" || b.Domains != 2 || b.Label != "Main" || b.Origin != model.OriginDetected ||
		b.LastSuccess == nil || !b.LastSuccess.Equal(fixedNow) || !b.LastAttempt.Equal(fixedNow) {
		t.Errorf("status b = %+v", b)
	}
	if a := statusOf(t, ds, "a"); a.NotConfigured || !a.LastSuccess.Equal(laterNow) {
		t.Errorf("status a = %+v", a)
	}
}

func TestRunKeepsTheDomainsOfAnAccountWithoutStatus(t *testing.T) {
	t.Parallel()
	// Arrange: Daten einer älteren Version ohne Status für das Konto
	st := store.NewJSONFile(t.TempDir())
	old := domain("old.example")
	old.Account, old.Source = "gone", model.SourceRegistrar
	saveDomains(t, st, old)
	s, _, _ := newSyncer(t, fakeReaders{}, nil, st)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || names(ds.Domains) != "gone/old.example" {
		t.Fatalf("domains = %s, err = %v", names(ds.Domains), err)
	}
	if got := statusOf(t, ds, "gone"); !got.NotConfigured || got.Domains != 1 || got.LastSuccess != nil {
		t.Errorf("status = %+v", got)
	}
}

func TestRunKeepsTheDomainsOfAFailingAccountUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _, st, before := twoAccounts(t)
	s.Registry = fakeReaders{
		domains: map[string][]model.Domain{"a": {domain("a1.example")}},
		errs:    map[string]error{"b": errors.New("login failed")},
	}.registry(t)

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	for _, name := range []string{"b1.example", "b2.example"} {
		if got, want := recordOf(t, ds, "b", name), recordOf(t, before, "b", name); !reflect.DeepEqual(got, want) {
			t.Errorf("%s changed:\n got %+v\nwant %+v", name, got, want)
		}
	}
	b := statusOf(t, ds, "b")
	if b.NotConfigured || b.Error != "login failed" || b.Domains != 2 || !b.LastSuccess.Equal(fixedNow) {
		t.Errorf("status b = %+v", b)
	}
}

func TestRunArchivesADomainItsAccountNoLongerLists(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _, st, _ := twoAccounts(t)
	s.Registry = fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example")},
		"b": {domain("b1.example")},
	}}.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := st.Load(context.Background())
	lost := recordOf(t, ds, "b", "b2.example")
	if lost.ArchivedAt == nil || !lost.ArchivedAt.Equal(laterNow) || lost.LostAt == nil || !lost.LostAt.Equal(laterNow) {
		t.Errorf("b2.example = %+v, want archived and lost at %v", lost, laterNow)
	}
	if kept := recordOf(t, ds, "b", "b1.example"); kept.Archived() {
		t.Errorf("b1.example archived: %+v", kept)
	}
	if b := statusOf(t, ds, "b"); b.Domains != 2 || b.NotConfigured {
		t.Errorf("status b = %+v", b)
	}
	if !hasChange(ds, "b2.example", model.ChangeArchived) {
		t.Errorf("changes = %+v, want archived for b2.example", ds.Changes["b2.example"])
	}

	// Act: ein weiterer Lauf verschiebt den Zeitpunkt nicht
	s.Now = func() time.Time { return laterNow.Add(time.Hour) }
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ = st.Load(context.Background())
	if again := recordOf(t, ds, "b", "b2.example"); !again.ArchivedAt.Equal(laterNow) || !again.LostAt.Equal(laterNow) {
		t.Errorf("b2.example after a second run = %+v", again)
	}
}

func hasChange(ds model.Dataset, name string, event model.ChangeEvent) bool {
	for _, c := range ds.Changes[name] {
		if c.Event == event {
			return true
		}
	}
	return false
}

func TestRunRestoresALostDomainWhenItsAccountListsItAgain(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _, st, _ := twoAccounts(t)
	s.Registry = fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example")}, "b": {domain("b1.example")}}}.registry(t)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Registry = fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example")}, "b": {domain("b1.example"), domain("b2.example")}}}.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || names(ds.Domains) != "a/a1.example,b/b1.example,b/b2.example" {
		t.Fatalf("domains = %s, err = %v", names(ds.Domains), err)
	}
	if back := recordOf(t, ds, "b", "b2.example"); back.Archived() || back.LostAt != nil {
		t.Errorf("b2.example = %+v, want active", back)
	}
}

func TestRunKeepsADomainTheUserArchivedArchivedWhenItIsLost(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("x.example", "a"))
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {}}}, accounts("a"), st)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	got := recordOf(t, ds, "a", "x.example")
	if err != nil || got.ArchivedAt == nil || !got.ArchivedAt.Equal(archivedAt) || got.LostAt != nil {
		t.Errorf("x.example = %+v, err = %v", got, err)
	}
}

func TestRunReAddingAnAccountRestoresItsDomainsWithoutDuplicates(t *testing.T) {
	t.Parallel()
	// Arrange
	s, set, st, before := twoAccounts(t)
	set.Set(accounts("a"))
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	set.Set(accounts("a", "b"))

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Domains != 3 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	if got := names(ds.Domains); got != names(before.Domains) {
		t.Errorf("domains = %s, want %s", got, names(before.Domains))
	}
	for _, d := range ds.Domains {
		if d.Archived() {
			t.Errorf("%s archived", d.Name)
		}
	}
	if len(ds.Accounts) != 2 {
		t.Fatalf("accounts = %+v", ds.Accounts)
	}
	if b := statusOf(t, ds, "b"); b.NotConfigured || b.Error != "" || b.Domains != 2 || !b.LastSuccess.Equal(laterNow) {
		t.Errorf("status b = %+v", b)
	}
	for _, name := range []string{"b1.example", "b2.example"} {
		if hasChange(ds, name, model.ChangeRemoved) || hasChange(ds, name, model.ChangeAdded) {
			t.Errorf("changes of %s = %+v", name, ds.Changes[name])
		}
	}
}

func TestRunTreatsADomainListedByAnotherAccountAsMoved(t *testing.T) {
	t.Parallel()
	// Arrange: b2.example zieht von b zu a um
	s, _, st, _ := twoAccounts(t)
	s.Registry = fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example"), domain("b2.example")},
		"b": {domain("b1.example")},
	}}.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || names(ds.Domains) != "a/a1.example,b/b1.example,a/b2.example" {
		t.Fatalf("domains = %s, err = %v", names(ds.Domains), err)
	}
	if recordOf(t, ds, "a", "b2.example").Archived() {
		t.Error("moved domain archived")
	}
	if !hasChange(ds, "b2.example", model.ChangeUpdated) || hasChange(ds, "b2.example", model.ChangeArchived) {
		t.Errorf("changes = %+v, want an account change", ds.Changes["b2.example"])
	}
}

func TestRunDropsARecordOfAnUnconfiguredAccountWhenAnotherAccountListsTheDomain(t *testing.T) {
	t.Parallel()
	// Arrange: das Konto b heißt jetzt c
	s, set, st, _ := twoAccounts(t)
	set.Set(accounts("a", "c"))
	s.Registry = fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example")},
		"c": {domain("b1.example"), domain("b2.example")},
	}}.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || names(ds.Domains) != "a/a1.example,c/b1.example,c/b2.example" {
		t.Fatalf("domains = %s, err = %v", names(ds.Domains), err)
	}
	for _, st := range ds.Accounts {
		if st.ID == "b" {
			t.Errorf("status of b left: %+v", ds.Accounts)
		}
	}
}

func TestRemoveAccountDomainsRemovesOnlyTheUnconfiguredAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	s, set, st, _ := twoAccounts(t)
	set.Set(accounts("a"))
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec := &recordingAudit{}
	a := &Archiver{Repo: s.Repo, Accounts: set, Audit: rec, Now: func() time.Time { return laterNow }}

	// Act
	res, err := a.RemoveAccountDomains(context.Background(), "b")

	// Assert
	if err != nil || res != (AccountDomainsResult{Account: "b", Domains: 2}) {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	if names(ds.Domains) != "a/a1.example" || len(ds.Accounts) != 1 || ds.Accounts[0].ID != "a" {
		t.Errorf("domains = %s, accounts = %+v", names(ds.Domains), ds.Accounts)
	}
	if len(rec.events) != 1 || rec.events[0].Action != "account.domains.remove" || rec.events[0].Outcome != audit.OutcomeSuccess ||
		rec.events[0].Account != "b" || rec.events[0].Detail["domains"] != 2 {
		t.Errorf("audit = %+v", rec.events)
	}

	// Act: der nächste Sync bringt sie nicht zurück
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ = st.Load(context.Background())
	if names(ds.Domains) != "a/a1.example" || len(ds.Accounts) != 1 {
		t.Errorf("after sync: domains = %s, accounts = %+v", names(ds.Domains), ds.Accounts)
	}
}

func TestRemoveAccountDomainsRefusesAConfiguredOrUnknownAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	s, set, st, before := twoAccounts(t)
	rec := &recordingAudit{}
	a := &Archiver{Repo: s.Repo, Accounts: set, Audit: rec}

	// Act
	_, errConfigured := a.RemoveAccountDomains(context.Background(), "b")
	_, errUnknown := a.RemoveAccountDomains(context.Background(), "nobody")

	// Assert
	if !errors.Is(errConfigured, ErrAccountConfigured) || !errors.Is(errUnknown, ErrAccountNotFound) {
		t.Fatalf("errs = %v, %v", errConfigured, errUnknown)
	}
	ds, _ := st.Load(context.Background())
	if names(ds.Domains) != names(before.Domains) || len(ds.Accounts) != 2 {
		t.Errorf("dataset changed: %s, %+v", names(ds.Domains), ds.Accounts)
	}
	if len(rec.events) != 2 || rec.events[0].Outcome != audit.OutcomeFailure || rec.events[1].Outcome != audit.OutcomeFailure {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestSetArchivedRestoreClearsLost(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	lost := archivedRegistrarDomain("x.example", "a")
	lost.LostAt = lost.ArchivedAt
	saveDomains(t, st, lost)
	a := &Archiver{Repo: &Repo{Store: st}}

	// Act
	_, err := a.SetArchived(context.Background(), "x.example", false)

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || ds.Domains[0].ArchivedAt != nil || ds.Domains[0].LostAt != nil {
		t.Errorf("x.example = %+v, err = %v", ds.Domains[0], err)
	}
}

// blockingReaders hält den Abruf von a an, bis release geschlossen ist.
type blockingReaders struct {
	started chan struct{}
	release chan struct{}
	once    stdsync.Once
}

func (b *blockingReaders) registry(t *testing.T) *registrar.Registry {
	t.Helper()
	r := registrar.NewRegistry()
	err := r.Register("fake", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		b.once.Do(func() { close(b.started) })
		<-b.release
		return fakeReader{domains: []model.Domain{domain("a1.example")}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunDoesNotBringBackDomainsRemovedDuringTheSync(t *testing.T) {
	t.Parallel()
	// Arrange
	s, set, st, _ := twoAccounts(t)
	set.Set(accounts("a"))
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	readers := &blockingReaders{started: make(chan struct{}), release: make(chan struct{})}
	s.Registry = readers.registry(t)
	a := &Archiver{Repo: s.Repo, Accounts: set}
	done := make(chan error, 1)

	// Act: die Domains von b werden entfernt, während der Sync abruft
	go func() {
		_, err := s.Run(context.Background())
		done <- err
	}()
	<-readers.started
	_, removeErr := a.RemoveAccountDomains(context.Background(), "b")
	close(readers.release)
	runErr := <-done

	// Assert
	if removeErr != nil || runErr != nil {
		t.Fatalf("errs = %v, %v", removeErr, runErr)
	}
	ds, _ := st.Load(context.Background())
	if names(ds.Domains) != "a/a1.example" || len(ds.Accounts) != 1 {
		t.Errorf("domains = %s, accounts = %+v", names(ds.Domains), ds.Accounts)
	}
}
