package sync

import (
	"cmp"
	"context"
	"slices"
	"strings"
	stdsync "sync"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
)

// Repo serialisiert alle Änderungen an domains.json und erzeugt danach die
// Seiten. Sync und das Hinzufügen einer Domain ändern den Bestand nur über
// Update, damit keiner die Änderung des anderen überschreibt.
type Repo struct {
	Store     store.Store
	Publisher Publisher // optional
	// RecordPriceChanges speichert geänderte Preise im Verlauf
	// (price_history in config.json). Aufnahme und Verlängerung werden
	// immer gespeichert.
	RecordPriceChanges bool
	// Now ist die Uhr für den Preisverlauf; nil heißt time.Now.
	Now func() time.Time

	mu stdsync.Mutex
}

// Load liest den aktuellen Bestand.
func (r *Repo) Load(ctx context.Context) (model.Dataset, error) {
	return r.Store.Load(ctx)
}

// Update lädt den Bestand, wendet fn an, speichert ihn und erzeugt die
// Seiten, alles unter einer Sperre. Gibt fn einen Fehler zurück, bleibt der
// Bestand unverändert.
func (r *Repo) Update(ctx context.Context, fn func(ds *model.Dataset) error) (model.Dataset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, err := r.Store.Load(ctx)
	if err != nil {
		return model.Dataset{}, err
	}
	before := slices.Clone(ds.Domains)
	if err := fn(&ds); err != nil {
		return model.Dataset{}, err
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	at := now()
	TrackPrices(&ds, before, at, r.RecordPriceChanges)
	TrackChanges(&ds, before, at)
	ds.SchemaVersion = model.CurrentSchemaVersion
	if ds.Domains == nil {
		ds.Domains = []model.Domain{}
	}
	SortDomains(ds.Domains)
	if err := r.Store.Save(ctx, ds); err != nil {
		return ds, err
	}
	if r.Publisher != nil {
		return ds, r.Publisher.Publish(ctx, ds)
	}
	return ds, nil
}

// Republish erzeugt die Seiten aus dem gespeicherten Bestand neu.
func (r *Repo) Republish(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Publisher == nil {
		return nil
	}
	ds, err := r.Store.Load(ctx)
	if err != nil {
		return err
	}
	return r.Publisher.Publish(ctx, ds)
}

// SortDomains sortiert nach Name, Konto und Quelle.
func SortDomains(domains []model.Domain) {
	slices.SortFunc(domains, func(a, b model.Domain) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Account, b.Account), strings.Compare(string(a.Source), string(b.Source)))
	})
}
