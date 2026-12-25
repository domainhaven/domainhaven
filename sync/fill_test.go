package sync

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/store"
)

// fakeRDAP antwortet aus einer Tabelle und zählt die Abfragen je Domain.
type fakeRDAP struct {
	mu      gosync.Mutex
	results map[string]rdap.Result
	errs    map[string]error
	calls   map[string]int
}

func (f *fakeRDAP) Domain(_ context.Context, name string) (rdap.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
	if err := f.errs[name]; err != nil {
		return rdap.Result{}, err
	}
	return f.results[name], nil
}

func (f *fakeRDAP) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

var (
	registrarExpiry = time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	rdapRegistered  = time.Date(2009, 5, 4, 12, 0, 0, 0, time.UTC)
	rdapExpiry      = time.Date(2027, 5, 4, 12, 0, 0, 0, time.UTC)
)

func rdapAnswer(name string) rdap.Result {
	return rdap.Result{Name: name, Registered: &rdapRegistered, Expires: &rdapExpiry, Status: []string{"client transfer prohibited", "active"}, Server: "rdap.registry.test"}
}

func newFillSyncer(t *testing.T, domains []model.Domain, lookup *fakeRDAP) (*Syncer, store.Store) {
	t.Helper()
	st := store.NewJSONFile(t.TempDir())
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": domains}}, accounts("a"), st)
	s.Fill = lookup
	return s, st
}

func loadDomain(t *testing.T, st store.Store, name string) model.Domain {
	t.Helper()
	ds, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds.Domains {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("%s not in %+v", name, ds.Domains)
	return model.Domain{}
}

func TestFillKeepsRegistrarValuesAndFillsOnlyEmptyFields(t *testing.T) {
	t.Parallel()
	// Arrange
	exp := registrarExpiry
	lookup := &fakeRDAP{results: map[string]rdap.Result{"partial.example": rdapAnswer("partial.example")}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "partial.example", Expires: &exp}}, lookup)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	d := loadDomain(t, st, "partial.example")
	if !d.Expires.Equal(registrarExpiry) || d.FilledBy(model.FieldExpires) != "" {
		t.Errorf("registrar expiry overwritten: %v, from %q", d.Expires, d.FilledBy(model.FieldExpires))
	}
	if d.Created == nil || !d.Created.Equal(rdapRegistered) || d.FilledBy(model.FieldCreated) != model.SourceRDAP {
		t.Errorf("created = %v, from %q", d.Created, d.FilledBy(model.FieldCreated))
	}
	if d.Status != "client transfer prohibited, active" || d.FilledBy(model.FieldStatus) != model.SourceRDAP {
		t.Errorf("status = %q, from %q", d.Status, d.FilledBy(model.FieldStatus))
	}
	if d.RDAPCheckedAt == nil || !d.RDAPCheckedAt.Equal(fixedNow) {
		t.Errorf("rdap_checked_at = %v", d.RDAPCheckedAt)
	}
}

func TestFillDoesNotAskForCompleteRegistrarData(t *testing.T) {
	t.Parallel()
	// Arrange
	exp, created := registrarExpiry, rdapRegistered.AddDate(1, 0, 0)
	lookup := &fakeRDAP{results: map[string]rdap.Result{"full.example": rdapAnswer("full.example")}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "full.example", Expires: &exp, Created: &created, Status: "ok"}}, lookup)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if n := lookup.count("full.example"); n != 0 {
		t.Errorf("RDAP asked %d times", n)
	}
	if d := loadDomain(t, st, "full.example"); d.FilledFrom != nil || d.RDAPCheckedAt != nil {
		t.Errorf("provenance recorded for registrar data: %+v", d)
	}
}

func TestFillAsksForTheRegistrationDateOnlyOnce(t *testing.T) {
	t.Parallel()
	// Arrange
	exp := registrarExpiry
	lookup := &fakeRDAP{results: map[string]rdap.Result{"ionos.example": rdapAnswer("ionos.example")}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "ionos.example", Expires: &exp, Status: "ACTIVE"}}, lookup)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return fixedNow.Add(30 * 24 * time.Hour) }

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if n := lookup.count("ionos.example"); n != 1 {
		t.Errorf("RDAP asked %d times, want 1", n)
	}
	d := loadDomain(t, st, "ionos.example")
	if d.Created == nil || !d.Created.Equal(rdapRegistered) || d.FilledBy(model.FieldCreated) != model.SourceRDAP {
		t.Errorf("registration date not kept: %v, from %q", d.Created, d.FilledBy(model.FieldCreated))
	}
}

func TestFillRefreshesAFilledExpiryOnlyAfterTheTTL(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{results: map[string]rdap.Result{"noexpiry.example": rdapAnswer("noexpiry.example")}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "noexpiry.example", Status: "ok"}}, lookup)
	for _, offset := range []time.Duration{0, time.Hour, 23 * time.Hour} {
		s.Now = func() time.Time { return fixedNow.Add(offset) }
		if _, err := s.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	asked := lookup.count("noexpiry.example")
	s.Now = func() time.Time { return fixedNow.Add(DefaultFillTTL) }

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 || lookup.count("noexpiry.example") != 2 {
		t.Errorf("RDAP asked %d times within the TTL and %d in all, want 1 and 2", asked, lookup.count("noexpiry.example"))
	}
	d := loadDomain(t, st, "noexpiry.example")
	if exp, src := d.ExpiryDate(); exp == nil || !exp.Equal(rdapExpiry) || src != model.SourceRDAP {
		t.Errorf("expiry = %v from %q", exp, src)
	}
}

func TestFillSkipsTopLevelDomainsWithoutRDAPQuietly(t *testing.T) {
	t.Parallel()
	// Arrange
	var logs bytes.Buffer
	lookup := &fakeRDAP{errs: map[string]error{"beispiel.test": rdap.ErrNoServer}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "beispiel.test", Status: "ok"}}, lookup)
	s.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 0 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if d := loadDomain(t, st, "beispiel.test"); d.FilledFrom != nil || d.RDAPCheckedAt != nil || d.Created != nil {
		t.Errorf("domain changed: %+v", d)
	}
	if strings.Contains(logs.String(), "rdap") {
		t.Errorf("logged above DEBUG:\n%s", logs.String())
	}
}

func TestFillTriesAgainAtTheNextSyncAfterARateLimit(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{errs: map[string]error{"busy.example": rdap.ErrRateLimited}, results: map[string]rdap.Result{"busy.example": rdapAnswer("busy.example")}}
	s, st := newFillSyncer(t, []model.Domain{{Name: "busy.example", Status: "ok"}}, lookup)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	lookup.errs = nil
	s.Now = func() time.Time { return fixedNow.Add(time.Hour) }

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if n := lookup.count("busy.example"); n != 2 {
		t.Errorf("RDAP asked %d times, want 2", n)
	}
	if d := loadDomain(t, st, "busy.example"); d.FilledBy(model.FieldCreated) != model.SourceRDAP {
		t.Errorf("not filled after the pause: %+v", d)
	}
}

func TestFillIsOffWithoutALookup(t *testing.T) {
	t.Parallel()
	// Arrange
	s, st := newFillSyncer(t, []model.Domain{{Name: "partial.example"}}, nil)
	s.Fill = nil

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if d := loadDomain(t, st, "partial.example"); d.Created != nil || d.FilledFrom != nil {
		t.Errorf("filled without RDAP: %+v", d)
	}
}

func TestFilledFieldsDoNotCountAsChanges(t *testing.T) {
	t.Parallel()
	// Arrange
	var logs bytes.Buffer
	exp := registrarExpiry
	lookup := &fakeRDAP{results: map[string]rdap.Result{"ionos.example": rdapAnswer("ionos.example")}}
	s, _ := newFillSyncer(t, []model.Domain{{Name: "ionos.example", Expires: &exp, Status: "ACTIVE"}}, lookup)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "change=unchanged") {
		t.Errorf("filled registration date logged as a change:\n%s", logs.String())
	}
}
