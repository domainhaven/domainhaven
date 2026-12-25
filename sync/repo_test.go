package sync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
)

type fakeEnricher struct{ seen []string }

func (f *fakeEnricher) Enrich(_ context.Context, d model.Domain) *model.RDAPInfo {
	f.seen = append(f.seen, d.Name)
	return &model.RDAPInfo{Registrar: "RDAP for " + d.Name, CheckedAt: fixedNow}
}

func TestRunEnrichesManualDomainsOnly(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	prev := model.NewDataset()
	prev.Domains = []model.Domain{{Name: "manual.example", Account: "Hetzner", Source: model.SourceManual}}
	if err := st.Save(context.Background(), prev); err != nil {
		t.Fatal(err)
	}
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("api.example")}}}
	s, audit, _ := newSyncer(t, readers, accounts("a"), st)
	enricher := &fakeEnricher{}
	s.Manual = enricher

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	if len(enricher.seen) != 1 || enricher.seen[0] != "manual.example" {
		t.Errorf("enriched = %v", enricher.seen)
	}
	for _, d := range ds.Domains {
		if (d.RDAP != nil) != (d.Source == model.SourceManual) {
			t.Errorf("%s (%s): rdap = %+v", d.Name, d.Source, d.RDAP)
		}
	}
	found := false
	for _, e := range audit.events {
		found = found || e.Action == "sync.manual"
	}
	if !found {
		t.Error("no sync.manual audit event")
	}
}

// addingReader fügt während des Abrufs eine manuelle Domain hinzu, wie es
// POST /api/domains während eines laufenden Syncs täte.
type addingReader struct {
	repo *Repo
}

func (r addingReader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	_, err := r.repo.Update(ctx, func(ds *model.Dataset) error {
		ds.Domains = append(ds.Domains, model.Domain{Name: "added.example", Source: model.SourceManual})
		return nil
	})
	return []model.Domain{domain("api.example")}, err
}

func TestRunKeepsADomainAddedWhileItRuns(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	s, _, _ := newSyncer(t, fakeReaders{}, accounts("a"), st)
	reg := registrar.NewRegistry()
	_ = reg.Register("fake", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return addingReader{repo: s.Repo}, nil
	})
	s.Registry = reg

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 2 || ds.Domains[0].Name != "added.example" || ds.Domains[1].Name != "api.example" {
		t.Errorf("domains = %+v", ds.Domains)
	}
}

func TestUpdateLeavesTheDataUnchangedWhenFnFails(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	pub := &recordingPublisher{}
	repo := &Repo{Store: st, Publisher: pub}

	// Act
	_, err := repo.Update(context.Background(), func(ds *model.Dataset) error {
		ds.Domains = append(ds.Domains, model.Domain{Name: "x.example"})
		return errors.New("refused")
	})

	// Assert
	ds, _ := st.Load(context.Background())
	if err == nil || len(ds.Domains) != 0 || len(pub.published) != 0 {
		t.Errorf("err = %v, domains = %v, published = %d", err, ds.Domains, len(pub.published))
	}
}

func TestRepublishRendersTheStoredData(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	ds := model.NewDataset()
	exp := fixedNow.Add(24 * time.Hour)
	ds.Domains = []model.Domain{{Name: "x.example", Expires: &exp, Source: model.SourceManual}}
	if err := st.Save(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	pub := &recordingPublisher{}

	// Act
	err := (&Repo{Store: st, Publisher: pub}).Republish(context.Background())

	// Assert
	if err != nil || len(pub.published) != 1 || len(pub.published[0].Domains) != 1 {
		t.Errorf("err = %v, published = %+v", err, pub.published)
	}
}
