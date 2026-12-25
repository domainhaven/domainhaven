package manual

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func TestNewDomainAcceptsAValidEntry(t *testing.T) {
	t.Parallel()
	// Arrange
	in := Input{Account: "  Hetzner  Online ", Expires: "2027-03-01", Renewal: "12,5", Currency: "eur", Notes: "Billing\r\nyearly"}

	// Act
	d, err := NewDomain("beispiel.test", in, fixedNow)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if d.Source != model.SourceManual || d.Account != "Hetzner Online" || d.Notes != "Billing\nyearly" {
		t.Errorf("d = %+v", d)
	}
	if d.Cost == nil || d.Cost.Renewal != "12.5" || d.Cost.Currency != "EUR" {
		t.Errorf("cost = %+v", d.Cost)
	}
	if d.Expires == nil || d.Expires.Format(time.DateOnly) != "2027-03-01" || d.FetchedAt == nil {
		t.Errorf("expires = %v, fetched = %v", d.Expires, d.FetchedAt)
	}
}

func TestNewDomainReportsEveryInvalidField(t *testing.T) {
	t.Parallel()
	// Arrange
	in := Input{Account: "", Expires: "01.03.2027", Renewal: "12.505", Notes: "bell\a"}

	// Act
	_, err := NewDomain("beispiel.test", in, fixedNow)

	// Assert
	for _, field := range []string{"account:", "expires:", "renewal:", "notes:"} {
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("error %v does not mention %s", err, field)
		}
	}
	var verr *ValidationError
	if !errors.As(err, &verr) {
		t.Errorf("err is not a ValidationError: %v", err)
	}
}

func TestNewDomainRequiresACurrencyForACost(t *testing.T) {
	t.Parallel()
	// Act
	_, err := NewDomain("beispiel.test", Input{Account: "Hetzner", Renewal: "10", Currency: "€"}, fixedNow)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "currency:") {
		t.Errorf("err = %v", err)
	}
}

type fakeRDAP struct {
	mu      sync.Mutex
	results map[string]rdap.Result
	err     error
	calls   int
}

func (f *fakeRDAP) Domain(_ context.Context, name string) (rdap.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return rdap.Result{}, f.err
	}
	r, ok := f.results[name]
	if !ok {
		return rdap.Result{}, rdap.ErrNotFound
	}
	return r, nil
}

func TestEnrichStoresTheRDAPResult(t *testing.T) {
	t.Parallel()
	// Arrange
	exp := fixedNow.AddDate(1, 0, 0)
	e := Enricher{RDAP: &fakeRDAP{results: map[string]rdap.Result{"example-com.test": {Registrar: "Example Registrar", Expires: &exp, Server: "rdap.test"}}}, Now: func() time.Time { return fixedNow }}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "example-com.test"})

	// Assert
	if info.Registrar != "Example Registrar" || info.Expires == nil || info.LastSuccess == nil || info.Error != "" || !info.CheckedAt.Equal(fixedNow) {
		t.Errorf("info = %+v", info)
	}
}

func TestEnrichKeepsThePreviousDataWhenRDAPFails(t *testing.T) {
	t.Parallel()
	// Arrange
	before := fixedNow.AddDate(0, 0, -1)
	prev := &model.RDAPInfo{Registrar: "Old Registrar", CheckedAt: before, LastSuccess: &before}
	e := Enricher{RDAP: &fakeRDAP{err: errors.New("connection refused")}, Now: func() time.Time { return fixedNow }}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "example-com.test", RDAP: prev})

	// Assert
	if info.Registrar != "Old Registrar" || !info.LastSuccess.Equal(before) || !strings.Contains(info.Error, "connection refused") || !info.CheckedAt.Equal(fixedNow) {
		t.Errorf("info = %+v", info)
	}
	if prev.Error != "" {
		t.Error("previous data was modified")
	}
}

func TestEnrichExplainsATLDWithoutRDAP(t *testing.T) {
	t.Parallel()
	// Arrange
	e := Enricher{RDAP: &fakeRDAP{err: rdap.ErrNoServer}}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "beispiel.test"})

	// Assert
	if !strings.Contains(info.Error, "offers no RDAP service") {
		t.Errorf("error = %q", info.Error)
	}
}

// Dienst

type staticSuffixes struct{ list *domainname.SuffixList }

func (s staticSuffixes) Get(context.Context) (*domainname.SuffixList, error) { return s.list, nil }

type failingSuffixes struct{}

func (failingSuffixes) Get(context.Context) (*domainname.SuffixList, error) {
	return nil, errors.New("offline")
}

type recordingAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func suffixList(t *testing.T) *domainname.SuffixList {
	t.Helper()
	data, err := os.ReadFile("../../domainname/testdata/public_suffix_list.dat")
	if err != nil {
		t.Fatal(err)
	}
	l, err := domainname.ParseSuffixList(data)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func newService(t *testing.T, accountIDs ...string) (*Service, *store.JSONFile, *recordingAudit, *fakeRDAP) {
	t.Helper()
	var accts []model.RegistrarAccount
	for _, id := range accountIDs {
		accts = append(accts, model.RegistrarAccount{ID: id, Adapter: "fake", Label: strings.ToUpper(id)})
	}
	exp := fixedNow.AddDate(2, 0, 0)
	fake := &fakeRDAP{results: map[string]rdap.Result{"example-com.test": {Registrar: "Example Registrar", Expires: &exp, Server: "rdap.test"}}}
	st := store.NewJSONFile(t.TempDir())
	rec := &recordingAudit{}
	now := func() time.Time { return fixedNow }
	return &Service{
		Suffixes: staticSuffixes{suffixList(t)},
		Enricher: &Enricher{RDAP: fake, Now: now},
		Accounts: registrar.StaticAccounts(accts),
		Repo:     &dhsync.Repo{Store: st},
		Audit:    rec,
		Now:      now,
	}, st, rec, fake
}

func TestLookupAnswersTheAccountsFromTheLastSync(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, rec, _ := newService(t, "inwx-main", "inwx-other", "inwx-down", "inwx-new")
	synced := fixedNow.Add(-time.Hour)
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "example-com.test", Account: "inwx-main", Source: model.SourceRegistrar},
		{Name: "example-com.test", Account: "inwx-other", Source: model.SourceManual},
	}
	ds.Accounts = []model.AccountStatus{
		{ID: "inwx-main", LastSuccess: &synced},
		// Ein späterer Fehler lässt die Domains aus dem letzten Erfolg stehen
		{ID: "inwx-other", LastSuccess: &synced, Error: "timeout"},
		{ID: "inwx-down", Error: "login failed"},
	}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}

	// Act
	res, err := svc.Lookup(context.Background(), "Example-Com.TEST")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if res.Domain != "example-com.test" || len(res.Existing) != 2 || res.RDAP == nil || res.RDAP.Registrar != "Example Registrar" {
		t.Errorf("res = %+v", res)
	}
	want := []AccountCheck{
		{ID: "inwx-main", Label: "INWX-MAIN", Adapter: "fake", Managed: true, SyncedAt: &synced},
		{ID: "inwx-other", Label: "INWX-OTHER", Adapter: "fake", SyncedAt: &synced},
		{ID: "inwx-down", Label: "INWX-DOWN", Adapter: "fake", Error: "login failed"},
		{ID: "inwx-new", Label: "INWX-NEW", Adapter: "fake"},
	}
	if len(res.Accounts) != len(want) {
		t.Fatalf("accounts = %+v", res.Accounts)
	}
	for i, w := range want {
		g := res.Accounts[i]
		if g.ID != w.ID || g.Label != w.Label || g.Adapter != w.Adapter || g.Managed != w.Managed || g.Error != w.Error || (g.SyncedAt == nil) != (w.SyncedAt == nil) {
			t.Errorf("accounts[%d] = %+v, want %+v", i, g, w)
		}
	}
	after, _ := st.Load(context.Background())
	if len(after.Domains) != 2 {
		t.Errorf("lookup changed the domains: %+v", after.Domains)
	}
	if len(rec.events) != 1 || rec.events[0].Action != "domain.lookup" || !rec.events[0].Routine {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestAddRefusesMoreThanTheMaximumOfManualDomains(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, rec, fake := newService(t)
	ds := model.NewDataset()
	for i := range MaxManualDomains {
		ds.Domains = append(ds.Domains, model.Domain{Name: fmt.Sprintf("d%d.example", i), Account: "Hetzner", Source: model.SourceManual})
	}
	// Domains von Registrar-Konten zählen nicht mit
	ds.Domains = append(ds.Domains, model.Domain{Name: "registrar.example", Account: "inwx-main", Source: model.SourceRegistrar})
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "example-com.test", Account: "Hetzner"})

	// Assert
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v", err)
	}
	if fake.calls != 0 {
		t.Error("RDAP was asked although the limit was reached")
	}
	after, _ := st.Load(context.Background())
	if len(after.Domains) != MaxManualDomains+1 {
		t.Errorf("domains = %d", len(after.Domains))
	}
	if len(rec.events) != 0 {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestAddAcceptsTheLastFreePlace(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, _, _ := newService(t)
	ds := model.NewDataset()
	for i := range MaxManualDomains - 1 {
		ds.Domains = append(ds.Domains, model.Domain{Name: fmt.Sprintf("d%d.example", i), Account: "Hetzner", Source: model.SourceManual})
	}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "example-com.test", Account: "Hetzner"})
	_, again := svc.Add(context.Background(), Input{Domain: "beispiel.test", Account: "Hetzner"})

	// Assert
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(again, ErrLimit) {
		t.Errorf("second add: err = %v", again)
	}
}

func TestLookupRejectsSubdomainsWithAHint(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, _, _, fake := newService(t)

	// Act
	_, err := svc.Lookup(context.Background(), "www.example-com.test")

	// Assert
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != "domain" || !strings.Contains(verr.Message, "enter example-com.test instead") {
		t.Errorf("err = %v", err)
	}
	if fake.calls != 0 {
		t.Error("RDAP was asked for an invalid name")
	}
}

func TestLookupNeedsThePublicSuffixList(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, _, _, _ := newService(t)
	svc.Suffixes = failingSuffixes{}

	// Act
	_, err := svc.Lookup(context.Background(), "example-com.test")

	// Assert
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
}

func TestAddSavesANormalisedManualDomainWithRDAPData(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, rec, _ := newService(t)

	// Act
	d, err := svc.Add(context.Background(), Input{Domain: "EXAMPLE-com.test.", Account: "Hetzner", Renewal: "9.90", Currency: "EUR"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 1 || ds.Domains[0].Name != "example-com.test" || ds.Domains[0].Source != model.SourceManual || ds.Domains[0].RDAP == nil {
		t.Fatalf("domains = %+v", ds.Domains)
	}
	if d.RDAP.Registrar != "Example Registrar" {
		t.Errorf("rdap = %+v", d.RDAP)
	}
	if len(rec.events) != 1 || rec.events[0].Action != "domain.add" || rec.events[0].Outcome != audit.OutcomeSuccess || rec.events[0].Routine {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestAddRefusesADomainThatIsAlreadyThere(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, _, _ := newService(t)
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "xn--mnchen-3ya.test", Account: "inwx-main", Source: model.SourceRegistrar, Expires: ptr(fixedNow)}}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "münchen.test", Account: "Hetzner"})

	// Assert
	if !errors.Is(err, ErrExists) {
		t.Errorf("err = %v", err)
	}
	after, _ := st.Load(context.Background())
	if len(after.Domains) != 1 {
		t.Errorf("domains = %+v", after.Domains)
	}
}

func TestAddRefusesTheIDOfARegistrarAccountAsAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, _, _, _ := newService(t, "inwx-main")

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "beispiel.test", Account: "INWX-MAIN"})

	// Assert
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != "account" {
		t.Errorf("err = %v", err)
	}
}

func TestAccountsWithoutAPIAreNotQueriedAndSetTheSpelling(t *testing.T) {
	t.Parallel()
	// Arrange
	svc, st, _, _ := newService(t, "inwx-main")
	svc.Accounts = registrar.StaticAccounts{
		{ID: "inwx-main", Adapter: "fake"},
		{ID: "hetzner", Adapter: registrar.AdapterManual, Label: "Hetzner"},
	}

	// Act
	res, lookupErr := svc.Lookup(context.Background(), "example-com.test")
	d, addErr := svc.Add(context.Background(), Input{Domain: "example-com.test", Account: "HETZNER"})

	// Assert
	if lookupErr != nil || len(res.Accounts) != 1 || res.Accounts[0].ID != "inwx-main" {
		t.Fatalf("accounts = %+v, err = %v", res.Accounts, lookupErr)
	}
	if addErr != nil || d.Account != "Hetzner" {
		t.Fatalf("domain = %+v, err = %v", d, addErr)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 1 || ds.Domains[0].Account != "Hetzner" {
		t.Errorf("stored = %+v", ds.Domains)
	}
}
