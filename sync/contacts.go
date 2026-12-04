package sync

import (
	"context"
	"errors"
	"slices"
	gosync "sync"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/store"
)

// DefaultContactsTTL ist das Alter, ab dem Kontakte und Nameserver einer
// Domain neu aus RDAP geholt werden. Sie ändern sich selten; eine Woche
// hält die Zahl der Anfragen an die Registries klein.
const DefaultContactsTTL = 7 * 24 * time.Hour

// refreshContacts holt für jede Domain in names Kontakte und Nameserver
// aus RDAP, wenn der Eintrag im Cache fehlt oder älter als die TTL ist, und
// entfernt Einträge von Domains, die es nicht mehr gibt. Einträge der
// archivierten Domains in keep bleiben unverändert stehen. Eine Domain, die
// beim Ergänzen gerade abgefragt wurde, kommt aus dem Speicher des
// RDAP-Clients, ohne neue Anfrage.
//
// Das Ergebnis sind die geänderten Nameserver und Kontakte je Domain für
// den Änderungsverlauf, nur wenn der Cache gespeichert wurde; sonst käme
// dieselbe Änderung beim nächsten Sync noch einmal.
func (s *Syncer) refreshContacts(ctx context.Context, names, keep []string, now time.Time) map[string][]model.Change {
	if s.Contacts == nil || s.Fill == nil {
		return nil
	}
	log := s.logger()
	cache, err := s.Contacts.LoadContacts(ctx)
	if err != nil {
		// Ein Cache: lieber neu füllen als den Sync scheitern lassen
		log.Warn("contacts cache unreadable, starting a new one", "file", store.ContactsFile, "err", err)
		cache = model.NewContactCache()
	}
	slices.Sort(names)
	names = slices.Compact(names)

	var due []string
	for _, name := range names {
		rec, ok := cache.Domains[name]
		if !ok || now.Sub(rec.CheckedAt) >= s.contactsTTL() {
			due = append(due, name)
		}
	}
	slices.Sort(keep)
	for name := range cache.Domains {
		_, found := slices.BinarySearch(names, name)
		_, kept := slices.BinarySearch(keep, name)
		if !found && !kept {
			delete(cache.Domains, name)
		}
	}

	var mu gosync.Mutex
	changes := map[string][]model.Change{}
	queue := make(chan string)
	var wg gosync.WaitGroup
	for range min(fillWorkers, len(due)) {
		wg.Go(func() {
			for name := range queue {
				mu.Lock()
				old, had := cache.Domains[name]
				mu.Unlock()
				rec, keep := s.lookupContacts(ctx, name, old, had, now)
				if !keep {
					continue
				}
				mu.Lock()
				cache.Domains[name] = rec
				if c := contactChanges(old, rec, now); had && len(c) > 0 {
					changes[name] = c
				}
				mu.Unlock()
			}
		})
	}
	for _, name := range due {
		if ctx.Err() != nil {
			break
		}
		queue <- name
	}
	close(queue)
	wg.Wait()

	if err := s.Contacts.SaveContacts(ctx, cache); err != nil {
		log.Warn("contacts cache not saved", "file", store.ContactsFile, "err", err)
		return nil
	}
	log.Debug("contacts refreshed", "domains", len(cache.Domains), "looked_up", len(due))
	return changes
}

// lookupContacts fragt RDAP für name ab. keep ist false, wenn der alte
// Eintrag unverändert bleiben soll, etwa nach einer Bitte um Pause.
func (s *Syncer) lookupContacts(ctx context.Context, name string, old model.ContactRecord, had bool, now time.Time) (rec model.ContactRecord, keep bool) {
	timeout := s.FillTimeout
	if timeout <= 0 {
		timeout = DefaultFillTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := s.Fill.Domain(ctx, name)
	// Die Kontaktdaten selbst nie loggen, nur ihre Zahl
	log := s.logger()
	switch {
	case errors.Is(err, rdap.ErrRateLimited), errors.Is(err, context.Canceled):
		log.Debug("rdap contacts postponed", "domain", name, "err", err)
		return old, had
	case errors.Is(err, rdap.ErrNoServer):
		return model.ContactRecord{CheckedAt: now, NoService: true}, true
	case errors.Is(err, rdap.ErrNotFound):
		return model.ContactRecord{CheckedAt: now, NotFound: true}, true
	case err != nil:
		log.Warn("rdap contacts failed", "domain", name, "err", err)
		rec = old
		rec.CheckedAt = now
		rec.Error = shorten(err.Error())
		return rec, true
	}
	success := now
	log.Debug("rdap contacts", "domain", name, "server", res.Server, "contacts", len(res.Contacts), "nameservers", len(res.Nameservers))
	return model.ContactRecord{
		CheckedAt:   now,
		LastSuccess: &success,
		Server:      res.Server,
		Nameservers: res.Nameservers,
		LastChanged: res.LastChanged,
		Contacts:    res.Contacts,
	}, true
}

func (s *Syncer) contactsTTL() time.Duration {
	if s.ContactsTTL > 0 {
		return s.ContactsTTL
	}
	return DefaultContactsTTL
}
