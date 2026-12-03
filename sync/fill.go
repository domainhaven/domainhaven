package sync

import (
	"context"
	"errors"
	"strings"
	gosync "sync"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
)

// Grenzen beim Ergänzen von Registrar-Domains aus RDAP.
const (
	// DefaultFillTTL ist das Alter, ab dem Ablaufdatum und Status aus RDAP
	// neu abgefragt werden. Das Registrierungsdatum ändert sich nie und wird
	// nach dem ersten Fund nicht mehr abgefragt.
	DefaultFillTTL = 24 * time.Hour
	// DefaultFillTimeout begrenzt eine RDAP-Abfrage.
	DefaultFillTimeout = 15 * time.Second
	// fillWorkers begrenzt die gleichzeitigen Abfragen; je RDAP-Server sorgt
	// der Ratenbegrenzer des Clients zusätzlich für Abstand.
	fillWorkers = 4
)

// RDAPLookup fragt Domaindaten über RDAP ab; rdap.Client erfüllt das.
type RDAPLookup interface {
	Domain(ctx context.Context, name string) (rdap.Result, error)
}

// fillJob ist eine Registrar-Domain, für die RDAP gefragt wird.
type fillJob struct {
	domain *model.Domain
}

// fillFromRDAP ergänzt in den abgerufenen Domains die Felder, die der
// Registrar leer ließ. Werte des Registrars gelten immer. Bekannte Werte aus
// dem letzten Bestand werden übernommen, damit nur gefragt wird, wo etwas
// fehlt: das Registrierungsdatum einmal, Ablaufdatum und Status nach TTL.
func (s *Syncer) fillFromRDAP(ctx context.Context, results []accountResult, prev []model.Domain, now time.Time) {
	if s.Fill == nil {
		return
	}
	known := make(map[string]model.Domain, len(prev))
	for _, d := range prev {
		if d.Source == model.SourceRegistrar {
			known[d.Account+"\x00"+d.Name] = d
		}
	}
	var jobs []fillJob
	for i := range results {
		if results[i].failed {
			continue
		}
		for j := range results[i].domains {
			d := &results[i].domains[j]
			carryFilled(d, known[d.Account+"\x00"+d.Name])
			// Archivierte Domains behalten die ergänzten Werte, ohne neue Abfrage
			if !d.Archived() && s.needsLookup(*d, now) {
				jobs = append(jobs, fillJob{domain: d})
			}
		}
	}
	if len(jobs) == 0 {
		return
	}
	s.logger().Debug("rdap fill", "domains", len(jobs))

	queue := make(chan fillJob)
	var wg gosync.WaitGroup
	for range min(fillWorkers, len(jobs)) {
		wg.Go(func() {
			for job := range queue {
				s.fillOne(ctx, job.domain, now)
			}
		})
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		queue <- job
	}
	close(queue)
	wg.Wait()
}

// carryFilled übernimmt ergänzte Werte aus dem letzten Bestand für Felder,
// die der Registrar auch diesmal leer ließ.
func carryFilled(d *model.Domain, old model.Domain) {
	d.FilledFrom, d.RDAPCheckedAt = nil, old.RDAPCheckedAt
	if d.Created == nil && old.FilledBy(model.FieldCreated) != "" && old.Created != nil {
		d.Created = old.Created
		markFilled(d, model.FieldCreated, old.FilledBy(model.FieldCreated))
	}
	if d.Expires == nil && old.FilledBy(model.FieldExpires) != "" && old.Expires != nil {
		d.Expires = old.Expires
		markFilled(d, model.FieldExpires, old.FilledBy(model.FieldExpires))
	}
	if d.Status == "" && old.FilledBy(model.FieldStatus) != "" && old.Status != "" {
		d.Status = old.Status
		markFilled(d, model.FieldStatus, old.FilledBy(model.FieldStatus))
	}
}

// needsLookup meldet, ob für d eine RDAP-Abfrage nötig ist: ein Feld fehlt
// und die letzte Abfrage ist älter als die TTL, oder ein aus RDAP
// übernommenes Ablaufdatum oder ein Status ist veraltet.
func (s *Syncer) needsLookup(d model.Domain, now time.Time) bool {
	missing := d.Created == nil || d.Expires == nil || d.Status == ""
	refreshable := d.FilledBy(model.FieldExpires) != "" || d.FilledBy(model.FieldStatus) != ""
	if !missing && !refreshable {
		return false
	}
	return d.RDAPCheckedAt == nil || now.Sub(*d.RDAPCheckedAt) >= s.fillTTL()
}

func (s *Syncer) fillOne(ctx context.Context, d *model.Domain, now time.Time) {
	timeout := s.FillTimeout
	if timeout <= 0 {
		timeout = DefaultFillTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := s.Fill.Domain(ctx, d.Name)
	log := s.logger()
	switch {
	case errors.Is(err, rdap.ErrNoServer):
		// Ohne Server im Bootstrap (etwa .de, .eu) gibt es nichts abzufragen;
		// die Prüfung ist lokal, deshalb kein Zeitstempel
		log.Debug("rdap fill skipped, no RDAP service for this top-level domain", "domain", d.Name, "account", d.Account)
		return
	case errors.Is(err, rdap.ErrRateLimited), errors.Is(err, context.Canceled):
		// Beim nächsten Sync erneut versuchen, nicht erst nach der TTL
		log.Debug("rdap fill postponed", "domain", d.Name, "account", d.Account, "err", err)
		return
	case errors.Is(err, rdap.ErrNotFound):
		log.Debug("rdap fill found nothing", "domain", d.Name, "account", d.Account)
	case err != nil:
		log.Warn("rdap fill failed", "domain", d.Name, "account", d.Account, "err", err)
	}
	checked := now
	d.RDAPCheckedAt = &checked
	if err != nil {
		return
	}

	var filled []string
	if d.Created == nil && res.Registered != nil {
		d.Created = res.Registered
		markFilled(d, model.FieldCreated, model.SourceRDAP)
		filled = append(filled, model.FieldCreated)
	}
	if (d.Expires == nil || d.FilledBy(model.FieldExpires) != "") && res.Expires != nil {
		d.Expires = res.Expires
		markFilled(d, model.FieldExpires, model.SourceRDAP)
		filled = append(filled, model.FieldExpires)
	}
	if status := strings.Join(res.Status, ", "); (d.Status == "" || d.FilledBy(model.FieldStatus) != "") && status != "" {
		d.Status = status
		markFilled(d, model.FieldStatus, model.SourceRDAP)
		filled = append(filled, model.FieldStatus)
	}
	log.Debug("rdap fill", "domain", d.Name, "account", d.Account, "server", res.Server, "fields", filled)
}

func markFilled(d *model.Domain, field string, src model.Source) {
	if d.FilledFrom == nil {
		d.FilledFrom = map[string]model.Source{}
	}
	d.FilledFrom[field] = src
}

func (s *Syncer) fillTTL() time.Duration {
	if s.FillTTL > 0 {
		return s.FillTTL
	}
	return DefaultFillTTL
}
