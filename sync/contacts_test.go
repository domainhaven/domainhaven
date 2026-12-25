package sync

import (
	"context"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/store"
)

func newContactsSyncer(t *testing.T, names []string, lookup *fakeRDAP) (*Syncer, *store.ContactsJSON) {
	t.Helper()
	dir := t.TempDir()
	// Vollständige Registrar-Daten, damit das Ergänzen nicht mitzählt
	var domains []model.Domain
	for _, n := range names {
		d := domain(n)
		d.Created, d.Status = &rdapRegistered, "ok"
		domains = append(domains, d)
	}
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": domains}}, accounts("a"), store.NewJSONFile(dir))
	s.Fill = lookup
	contacts := store.NewContactsJSON(dir)
	s.Contacts = contacts
	return s, contacts
}

func loadContacts(t *testing.T, c *store.ContactsJSON) model.ContactCache {
	t.Helper()
	cache, err := c.LoadContacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return cache
}

func TestContactsAreFetchedAndCachedWithNameservers(t *testing.T) {
	t.Parallel()
	// Arrange
	answer := rdapAnswer("a.example")
	answer.Nameservers = []string{"ns1.example-net.test"}
	answer.Contacts = []model.Contact{{Role: model.RoleRegistrant, Redacted: []string{model.ContactName}}}
	lookup := &fakeRDAP{results: map[string]rdap.Result{"a.example": answer}}
	s, contacts := newContactsSyncer(t, []string{"a.example"}, lookup)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	rec := loadContacts(t, contacts).Domains["a.example"]
	if rec.LastSuccess == nil || !rec.CheckedAt.Equal(fixedNow) || rec.Server != "rdap.registry.test" {
		t.Errorf("record = %+v", rec)
	}
	if len(rec.Nameservers) != 1 || len(rec.Contacts) != 1 || rec.Contacts[0].Redacted[0] != model.ContactName {
		t.Errorf("record = %+v", rec)
	}
}

func TestContactsAreNotAskedAgainWithinTheTTL(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{results: map[string]rdap.Result{"a.example": rdapAnswer("a.example")}}
	s, _ := newContactsSyncer(t, []string{"a.example"}, lookup)
	now := fixedNow
	s.Now = func() time.Time { return now }
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Act
	now = fixedNow.Add(DefaultContactsTTL - time.Hour)
	_, _ = s.Run(context.Background())
	inTTL := lookup.count("a.example")
	now = fixedNow.Add(DefaultContactsTTL)
	_, _ = s.Run(context.Background())

	// Assert
	if inTTL != 1 || lookup.count("a.example") != 2 {
		t.Errorf("lookups within TTL = %d, after = %d; want 1 and 2", inTTL, lookup.count("a.example"))
	}
}

func TestContactsRecordRegistriesWithoutRDAPAndKeepDataAfterAPause(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{
		results: map[string]rdap.Result{"kept.example": rdapAnswer("kept.example")},
		errs:    map[string]error{"beispiel.test": rdap.ErrNoServer, "slow.example": rdap.ErrRateLimited},
	}
	s, contacts := newContactsSyncer(t, []string{"beispiel.test", "kept.example", "slow.example"}, lookup)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	lookup.errs["kept.example"] = rdap.ErrRateLimited
	s.ContactsTTL = time.Nanosecond

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	cache := loadContacts(t, contacts)
	if !cache.Domains["beispiel.test"].NoService {
		t.Errorf("beispiel.test = %+v, want no_service", cache.Domains["beispiel.test"])
	}
	if cache.Domains["kept.example"].LastSuccess == nil {
		t.Errorf("kept.example lost its data after a rate limit: %+v", cache.Domains["kept.example"])
	}
	if _, ok := cache.Domains["slow.example"]; ok {
		t.Errorf("slow.example cached although it was never answered")
	}
}

func TestContactsOfLostDomainsStayUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	lookup := &fakeRDAP{results: map[string]rdap.Result{"a.example": rdapAnswer("a.example"), "b.example": rdapAnswer("b.example")}}
	s, contacts := newContactsSyncer(t, []string{"a.example", "b.example"}, lookup)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	kept := domain("a.example")
	kept.Created, kept.Status = &rdapRegistered, "ok"
	s.Registry = fakeReaders{domains: map[string][]model.Domain{"a": {kept}}}.registry(t)

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	// b.example ist jetzt archiviert: seine Kontakte bleiben, wie sie waren
	cache := loadContacts(t, contacts)
	if got, ok := cache.Domains["b.example"]; !ok || got.LastSuccess == nil || len(cache.Domains) != 2 {
		t.Errorf("cache = %v, want a.example and b.example", cache.Domains)
	}
}

func TestContactsNeedRDAP(t *testing.T) {
	t.Parallel()
	// Arrange
	s, contacts := newContactsSyncer(t, []string{"a.example"}, nil)
	s.Fill = nil

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got := loadContacts(t, contacts).Domains; len(got) != 0 {
		t.Errorf("contacts without RDAP = %v", got)
	}
}
