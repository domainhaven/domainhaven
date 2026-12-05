package manual

import (
	"context"
	"errors"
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
	// Arrange
	in := Input{Account: "  Hetzner  Online ", Expires: "2027-03-01", Renewal: "12,5", Currency: "eur", Notes: "Billing\r\nyearly"}

	// Act
	d, err := NewDomain("beispiel.de", in, fixedNow)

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
	// Arrange
	in := Input{Account: "", Expires: "01.03.2027", Renewal: "12.505", Notes: "bell\a"}

	// Act
	_, err := NewDomain("beispiel.de", in, fixedNow)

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
	// Act
	_, err := NewDomain("beispiel.de", Input{Account: "Hetzner", Renewal: "10", Currency: "€"}, fixedNow)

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
	// Arrange
	exp := fixedNow.AddDate(1, 0, 0)
	e := Enricher{RDAP: &fakeRDAP{results: map[string]rdap.Result{"example.com": {Registrar: "Example Registrar", Expires: &exp, Server: "rdap.test"}}}, Now: func() time.Time { return fixedNow }}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "example.com"})

	// Assert
	if info.Registrar != "Example Registrar" || info.Expires == nil || info.LastSuccess == nil || info.Error != "" || !info.CheckedAt.Equal(fixedNow) {
		t.Errorf("info = %+v", info)
	}
}

func TestEnrichKeepsThePreviousDataWhenRDAPFails(t *testing.T) {
	// Arrange
	before := fixedNow.AddDate(0, 0, -1)
	prev := &model.RDAPInfo{Registrar: "Old Registrar", CheckedAt: before, LastSuccess: &before}
	e := Enricher{RDAP: &fakeRDAP{err: errors.New("connection refused")}, Now: func() time.Time { return fixedNow }}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "example.com", RDAP: prev})

	// Assert
	if info.Registrar != "Old Registrar" || !info.LastSuccess.Equal(before) || !strings.Contains(info.Error, "connection refused") || !info.CheckedAt.Equal(fixedNow) {
		t.Errorf("info = %+v", info)
	}
	if prev.Error != "" {
		t.Error("previous data was modified")
	}
}

func TestEnrichExplainsATLDWithoutRDAP(t *testing.T) {
	// Arrange
	e := Enricher{RDAP: &fakeRDAP{err: rdap.ErrNoServer}}

	// Act
	info := e.Enrich(context.Background(), model.Domain{Name: "beispiel.de"})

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

type fakeReader struct {
	domains []model.Domain
	err     error
}

func (f fakeReader) ListDomains(context.Context) ([]model.Domain, error) { return f.domains, f.err }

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

func newService(t *testing.T, accounts map[string]fakeReader) (*Service, *store.JSONFile, *recordingAudit, *fakeRDAP) {
	t.Helper()
	reg := registrar.NewRegistry()
	err := reg.Register("fake", func(_ context.Context, a model.RegistrarAccount, _ registrar.Deps) (registrar.Reader, error) {
		return accounts[a.ID], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var accts []model.RegistrarAccount
	for _, id := range []string{"inwx-main", "inwx-down"} {
		if _, ok := accounts[id]; ok {
			accts = append(accts, model.RegistrarAccount{ID: id, Adapter: "fake", Label: strings.ToUpper(id)})
		}
	}
	exp := fixedNow.AddDate(2, 0, 0)
	fake := &fakeRDAP{results: map[string]rdap.Result{"example.com": {Registrar: "Example Registrar", Expires: &exp, Server: "rdap.test"}}}
	st := store.NewJSONFile(t.TempDir())
	rec := &recordingAudit{}
	now := func() time.Time { return fixedNow }
	return &Service{
		Suffixes: staticSuffixes{suffixList(t)},
		Enricher: &Enricher{RDAP: fake, Now: now},
		Accounts: registrar.StaticAccounts(accts),
		Registry: reg,
		Repo:     &dhsync.Repo{Store: st},
		Audit:    rec,
		Now:      now,
	}, st, rec, fake
}

func TestLookupChecksAccountsAndRDAPWithoutSaving(t *testing.T) {
	// Arrange
	svc, st, rec, _ := newService(t, map[string]fakeReader{
		"inwx-main": {domains: []model.Domain{{Name: "example.com"}}},
		"inwx-down": {err: errors.New("login failed")},
	})

	// Act
	res, err := svc.Lookup(context.Background(), "Example.COM")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if res.Domain != "example.com" || len(res.Existing) != 0 || res.RDAP == nil || res.RDAP.Registrar != "Example Registrar" {
		t.Errorf("res = %+v", res)
	}
	if len(res.Accounts) != 2 || !res.Accounts[0].Managed || res.Accounts[1].Managed || res.Accounts[1].Error != "login failed" {
		t.Errorf("accounts = %+v", res.Accounts)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 0 {
		t.Errorf("lookup saved %d domains", len(ds.Domains))
	}
	if len(rec.events) != 1 || rec.events[0].Action != "domain.lookup" || !rec.events[0].Routine {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestLookupRejectsSubdomainsWithAHint(t *testing.T) {
	// Arrange
	svc, _, _, fake := newService(t, nil)

	// Act
	_, err := svc.Lookup(context.Background(), "www.example.com")

	// Assert
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != "domain" || !strings.Contains(verr.Message, "enter example.com instead") {
		t.Errorf("err = %v", err)
	}
	if fake.calls != 0 {
		t.Error("RDAP was asked for an invalid name")
	}
}

func TestLookupNeedsThePublicSuffixList(t *testing.T) {
	// Arrange
	svc, _, _, _ := newService(t, nil)
	svc.Suffixes = failingSuffixes{}

	// Act
	_, err := svc.Lookup(context.Background(), "example.com")

	// Assert
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
}

func TestAddSavesANormalisedManualDomainWithRDAPData(t *testing.T) {
	// Arrange
	svc, st, rec, _ := newService(t, nil)

	// Act
	d, err := svc.Add(context.Background(), Input{Domain: "EXAMPLE.com.", Account: "Hetzner", Renewal: "9.90", Currency: "EUR"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 1 || ds.Domains[0].Name != "example.com" || ds.Domains[0].Source != model.SourceManual || ds.Domains[0].RDAP == nil {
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
	// Arrange
	svc, st, _, _ := newService(t, nil)
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "xn--mnchen-3ya.de", Account: "inwx-main", Source: model.SourceRegistrar, Expires: ptr(fixedNow)}}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "münchen.de", Account: "Hetzner"})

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
	// Arrange
	svc, _, _, _ := newService(t, map[string]fakeReader{"inwx-main": {}})

	// Act
	_, err := svc.Add(context.Background(), Input{Domain: "beispiel.de", Account: "INWX-MAIN"})

	// Assert
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != "account" {
		t.Errorf("err = %v", err)
	}
}

func TestAccountsWithoutAPIAreNotQueriedAndSetTheSpelling(t *testing.T) {
	// Arrange
	svc, st, _, _ := newService(t, map[string]fakeReader{"inwx-main": {}})
	svc.Accounts = registrar.StaticAccounts{
		{ID: "inwx-main", Adapter: "fake"},
		{ID: "hetzner", Adapter: registrar.AdapterManual, Label: "Hetzner"},
	}

	// Act
	res, lookupErr := svc.Lookup(context.Background(), "example.com")
	d, addErr := svc.Add(context.Background(), Input{Domain: "example.com", Account: "HETZNER"})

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
