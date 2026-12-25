package sync

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
)

// Ein Sync darf den Bestand nicht leeren, nur weil ein Konto fehlt oder
// scheitert; archiviert wird nur, was ein abgerufenes Konto nicht mehr nennt.

// syncTwice ruft erst mit first und dann mit second ab und liefert den
// gespeicherten Bestand und das Ergebnis des zweiten Laufs.
func syncTwice(t *testing.T, first, second fakeReaders, firstAccounts, secondAccounts []model.RegistrarAccount) (model.Dataset, Result) {
	t.Helper()
	st := store.NewJSONFile(t.TempDir())
	s, _, _ := newSyncer(t, first, firstAccounts, st)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Registry = second.registry(t)
	s.Accounts = registrar.StaticAccounts(secondAccounts)
	res, err := s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ds, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ds, res
}

func namesOf(domains []model.Domain, account string) []string {
	var out []string
	for _, d := range domains {
		if d.Account == account {
			out = append(out, d.Name)
		}
	}
	slices.Sort(out)
	return out
}

func statusOf(t *testing.T, accounts []model.AccountStatus, id string) model.AccountStatus {
	t.Helper()
	for _, st := range accounts {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("no status for %s in %+v", id, accounts)
	return model.AccountStatus{}
}

func TestRunKeepsTheDomainsOfAnAccountThatIsNoLongerConfigured(t *testing.T) {
	t.Parallel()
	// Arrange
	both := fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example"), domain("a2.example")},
		"b": {domain("b1.example")},
	}}

	// Act: a fehlt in der Konfiguration, etwa wegen einer umbenannten Variable
	ds, res := syncTwice(t, both, both, accounts("a", "b"), accounts("b"))

	// Assert
	if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"a1.example", "a2.example"}) {
		t.Errorf("domains of a = %v", got)
	}
	for _, d := range ds.Domains {
		if d.Archived() {
			t.Errorf("%s archived", d.Name)
		}
	}
	st := statusOf(t, ds.Accounts, "a")
	if !st.NotConfigured || st.Error != NotConfiguredError || st.Domains != 2 || st.LastSuccess == nil || !st.LastSuccess.Equal(fixedNow) {
		t.Errorf("status of a = %+v", st)
	}
	if res.Failed() != 1 || res.Domains != 3 {
		t.Errorf("result = %+v", res)
	}
}

func TestRunKeepsTheDomainsOfAFailingAccount(t *testing.T) {
	t.Parallel()
	cases := map[string]fakeReaders{
		"error":                {errs: map[string]error{"a": errors.New("timeout")}},
		"error and empty list": {domains: map[string][]model.Domain{"a": {}}, errs: map[string]error{"a": errors.New("login failed")}},
		"empty list":           {domains: map[string][]model.Domain{"a": {}}},
	}
	for name, second := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			first := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example"), domain("a2.example")}}}

			// Act
			ds, res := syncTwice(t, first, second, accounts("a"), accounts("a"))

			// Assert
			if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"a1.example", "a2.example"}) || slices.ContainsFunc(ds.Domains, model.Domain.Archived) {
				t.Errorf("domains = %+v", ds.Domains)
			}
			st := statusOf(t, ds.Accounts, "a")
			if st.Error == "" || st.NotConfigured || st.LastSuccess == nil || !st.LastSuccess.Equal(fixedNow) || res.Failed() != 1 {
				t.Errorf("status of a = %+v", st)
			}
		})
	}
}

func TestRunAcceptsAnEmptyListWhenEveryDomainWasArchived(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("old.example", "a"))
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {}}}, accounts("a"), st)

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 0 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

func TestRunArchivesADomainItsAccountNoLongerLists(t *testing.T) {
	t.Parallel()
	// Arrange
	first := fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example"), domain("left.example")}}}
	second := fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example")}}}

	// Act
	ds, res := syncTwice(t, first, second, accounts("a"), accounts("a"))

	// Assert
	if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"kept.example", "left.example"}) {
		t.Fatalf("domains = %v", got)
	}
	for _, d := range ds.Domains {
		archived := d.Name == "left.example"
		if d.Archived() != archived || (archived && !d.ArchivedAt.Equal(fixedNow)) {
			t.Errorf("%s archived_at = %v", d.Name, d.ArchivedAt)
		}
	}
	if res.Failed() != 0 || statusOf(t, ds.Accounts, "a").Domains != 2 {
		t.Errorf("result = %+v", res)
	}
	changes := ds.Changes["left.example"]
	if len(changes) == 0 || changes[len(changes)-1].Event != model.ChangeArchived {
		t.Errorf("changes of left.example = %+v", changes)
	}
}

func TestRunDropsTheOldRecordOfADomainThatMovedToAnotherAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	first := fakeReaders{domains: map[string][]model.Domain{"a": {domain("moved.example")}, "b": {domain("b.example")}}}
	second := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a.example")}, "b": {domain("b.example"), domain("moved.example")}}}

	// Act
	ds, _ := syncTwice(t, first, second, accounts("a", "b"), accounts("a", "b"))

	// Assert
	if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"a.example"}) {
		t.Errorf("domains of a = %v", got)
	}
	if got := namesOf(ds.Domains, "b"); !slices.Equal(got, []string{"b.example", "moved.example"}) {
		t.Errorf("domains of b = %v", got)
	}
}

func TestRunBringsTheDomainsBackWhenTheAccountIsConfiguredAgain(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example")}, "b": {domain("b1.example")}}}
	s, _, _ := newSyncer(t, readers, accounts("a", "b"), st)
	set := registrar.NewAccountSet(accounts("a", "b"))
	s.Accounts = set
	run := func() {
		t.Helper()
		if _, err := s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	set.Set(accounts("b"))
	run()

	// Act
	set.Set(accounts("a", "b"))
	run()

	// Assert
	ds, _ := st.Load(context.Background())
	if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"a1.example"}) || len(ds.Domains) != 2 {
		t.Errorf("domains = %+v", ds.Domains)
	}
	if st := statusOf(t, ds.Accounts, "a"); st.NotConfigured || st.Error != "" || len(ds.Accounts) != 2 {
		t.Errorf("accounts = %+v", ds.Accounts)
	}
}

func TestRunForgetsTheStatusOfARemovedAccountOnceItsDomainsAreArchived(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("old.example", "gone"))
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example")}}}, accounts("a"), st)

	// Act
	res, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || len(res.Accounts) != 1 || res.Accounts[0].ID != "a" {
		t.Errorf("result = %+v, err = %v", res, err)
	}
	if got := namesOf(ds.Domains, "gone"); !slices.Equal(got, []string{"old.example"}) {
		t.Errorf("archived domain of the removed account = %v", got)
	}
}

func TestRunKeepsTheDomainsOfAConfiguredAccountWithoutAPI(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, model.Domain{Name: "old.example", Account: "hetzner", Source: model.SourceRegistrar})
	s, _, _ := newSyncer(t, fakeReaders{}, []model.RegistrarAccount{{ID: "hetzner", Adapter: registrar.AdapterManual}}, st)

	// Act
	res, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || len(res.Accounts) != 0 || len(ds.Domains) != 1 {
		t.Errorf("result = %+v, domains = %+v, err = %v", res, ds.Domains, err)
	}
}

func TestFailureHintNamesTheArchiveForAnEmptyList(t *testing.T) {
	t.Parallel()
	if hint := FailureHint(ErrNoDomainsListed); hint == FailureHint(errors.New("other")) {
		t.Errorf("hint = %q", hint)
	}
}

func TestRunMarksADomainItArchivedAsLostAndRestoresItWhenListedAgain(t *testing.T) {
	t.Parallel()
	// Arrange: ein Abruf meldet left.example kurz nicht, etwa eine
	// unvollständige Liste des Registrars
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example"), domain("left.example")}}}
	s, _, _ := newSyncer(t, readers, accounts("a"), st)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Registry = fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example")}}}.registry(t)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	lost, _ := st.Load(context.Background())
	s.Registry = readers.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	for _, d := range lost.Domains {
		if d.Name == "left.example" && (d.LostAt == nil || !d.LostAt.Equal(fixedNow) || d.ArchivedAt == nil) {
			t.Errorf("after the gap: %+v", d)
		}
	}
	if err != nil || len(ds.Domains) != 2 {
		t.Fatalf("domains = %+v, err = %v", ds.Domains, err)
	}
	for _, d := range ds.Domains {
		if d.Archived() || d.LostAt != nil {
			t.Errorf("%s still archived: %+v", d.Name, d)
		}
	}
	// Der Änderungsverlauf nennt beides: archiviert, als die Domain fehlte,
	// und wiederhergestellt, als der Registrar sie wieder nannte
	var events []model.ChangeEvent
	for _, c := range ds.Changes["left.example"] {
		events = append(events, c.Event)
	}
	if !slices.Equal(events, []model.ChangeEvent{model.ChangeArchived, model.ChangeRestored}) {
		t.Errorf("changes of left.example = %+v", ds.Changes["left.example"])
	}
}

func TestRunKeepsADomainTheUserArchivedArchivedWhenItIsListedAgainOrLost(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	saveDomains(t, st, archivedRegistrarDomain("user.example", "a"), archivedRegistrarDomain("gone.example", "a"))
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {domain("user.example")}}}, accounts("a"), st)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	ds, _ := st.Load(context.Background())
	if err != nil || len(ds.Domains) != 2 {
		t.Fatalf("domains = %+v, err = %v", ds.Domains, err)
	}
	for _, d := range ds.Domains {
		if d.ArchivedAt == nil || !d.ArchivedAt.Equal(archivedAt) || d.LostAt != nil {
			t.Errorf("%s = %+v, want archived by the user as before", d.Name, d)
		}
	}
}

func TestRunDropsTheRecordsOfARenamedAccountWithoutDuplicates(t *testing.T) {
	t.Parallel()
	// Arrange: das Konto b heißt jetzt c, etwa nach einer umbenannten Variable
	first := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a.example")}, "b": {domain("b1.example"), domain("b2.example")}}}
	second := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a.example")}, "c": {domain("b1.example"), domain("b2.example")}}}

	// Act
	ds, _ := syncTwice(t, first, second, accounts("a", "b"), accounts("a", "c"))

	// Assert
	if got := namesOf(ds.Domains, "c"); !slices.Equal(got, []string{"b1.example", "b2.example"}) || len(ds.Domains) != 3 {
		t.Errorf("domains = %+v", ds.Domains)
	}
	for _, st := range ds.Accounts {
		if st.ID == "b" {
			t.Errorf("status of b left: %+v", ds.Accounts)
		}
	}
}

func TestRunArchivesInsteadOfDroppingWhenOnlyStaleDataNamesTheDomain(t *testing.T) {
	t.Parallel()
	// Arrange: b scheitert und hat x.example noch im alten Stand; a nennt
	// x.example nicht mehr. Der alte Stand von b ist kein Umzug.
	first := fakeReaders{domains: map[string][]model.Domain{"a": {domain("x.example")}, "b": {domain("x.example")}}}
	second := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a.example")}}, errs: map[string]error{"b": errors.New("timeout")}}

	// Act
	ds, _ := syncTwice(t, first, second, accounts("a", "b"), accounts("a", "b"))

	// Assert
	if got := namesOf(ds.Domains, "a"); !slices.Equal(got, []string{"a.example", "x.example"}) {
		t.Fatalf("domains of a = %v", got)
	}
	for _, d := range ds.Domains {
		if d.Account == "a" && d.Name == "x.example" && (!d.Archived() || d.LostAt == nil) {
			t.Errorf("x.example of a = %+v, want archived as lost", d)
		}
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
