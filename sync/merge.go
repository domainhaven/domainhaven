package sync

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// ErrNoDomainsListed meldet ein Konto, das bisher Domains hatte und nun
// ohne Fehler keine mehr nennt. Der Sync behandelt das wie einen Fehler und
// behält die Domains: eine leere Antwort ist eher eine Störung beim
// Registrar als ein Konto, das alle Domains auf einmal abgegeben hat.
var ErrNoDomainsListed = errors.New("the registrar listed no domains for this account; the domains from the last successful sync are kept")

// NotConfiguredError steht im Status eines Kontos, das nicht mehr
// konfiguriert ist, dessen Domains aber noch im Bestand stehen.
const NotConfiguredError = "this account is no longer configured; its domains from the last successful sync are kept"

// mergeAccounts führt die Registrar-Datensätze von cur mit den Ergebnissen
// dieses Laufs zusammen und liefert sie mit den Status der Konten:
//
//   - Ein abgerufenes Konto liefert seine Domains neu. Eine Domain, die es
//     nicht mehr nennt, wird archiviert (abgegeben oder übertragen), es sei
//     denn, sie steht in diesem Lauf aktiv unter einem anderen Konto oder als
//     anderer Datensatz; dann ist sie umgezogen und ihr alter Datensatz
//     entfällt.
//   - Ein fehlgeschlagenes Konto behält seine Domains unverändert.
//   - Ein Konto, das nicht mehr konfiguriert ist, behält seine Domains. Hat
//     es noch nicht archivierte, steht es mit NotConfigured im Status.
//   - Datensätze eines Kontos, das konfiguriert ist, aber nichts abzurufen
//     hat (ohne API), bleiben ohne Status stehen.
//
// cur enthält alle Datensätze; Nicht-Registrar-Datensätze zählen nur, um
// Umzüge zu erkennen, und sind nicht im Ergebnis.
func mergeAccounts(results []accountResult, cur []model.Domain, configured map[string]bool, prevStatus map[string]model.AccountStatus, now time.Time) ([]model.Domain, []model.AccountStatus) {
	fetchedIDs := make(map[string]bool, len(results))
	for _, r := range results {
		fetchedIDs[r.status.ID] = true
	}
	missing := map[string][]model.Domain{}
	for _, d := range cur {
		if d.Source == model.SourceRegistrar && !fetchedIDs[d.Account] {
			missing[d.Account] = append(missing[d.Account], d)
		}
	}

	kept := make([][]model.Domain, len(results))
	active := map[string]bool{}
	markActive := func(domains []model.Domain) {
		for _, d := range domains {
			if !d.Archived() {
				active[d.Name] = true
			}
		}
	}
	for i, r := range results {
		kept[i] = r.domains
		if r.failed {
			kept[i] = previousDomains(cur, r.status.ID)
		}
		markActive(kept[i])
	}
	for _, domains := range missing {
		markActive(domains)
	}
	for _, d := range cur {
		if d.Source != model.SourceRegistrar && !d.Archived() {
			active[d.Name] = true
		}
	}

	var domains []model.Domain
	statuses := make([]model.AccountStatus, 0, len(results)+len(missing))
	for i, r := range results {
		own := kept[i]
		if !r.failed {
			own = slices.Concat(own, gone(r.domains, previousDomains(cur, r.status.ID), active, now))
		}
		r.status.Domains = len(own)
		domains = append(domains, own...)
		statuses = append(statuses, r.status)
	}
	for _, id := range slices.Sorted(maps.Keys(missing)) {
		records := missing[id]
		domains = append(domains, records...)
		if configured[id] || !hasActive(records) {
			continue
		}
		st, ok := prevStatus[id]
		if !ok {
			st = model.AccountStatus{ID: id}
		}
		st.Error = NotConfiguredError
		st.NotConfigured = true
		st.Domains = len(records)
		statuses = append(statuses, st)
	}
	return domains, statuses
}

// gone sind die bisherigen Datensätze eines abgerufenen Kontos, die es
// nicht mehr nennt. Ist der Name in diesem Lauf anderswo aktiv, ist die
// Domain umgezogen und der Datensatz entfällt. Sonst bleibt er archiviert:
// ein schon archivierter wie er ist, ein anderer ab jetzt.
func gone(fetched, before []model.Domain, active map[string]bool, now time.Time) []model.Domain {
	listed := make(map[string]bool, len(fetched))
	for _, d := range fetched {
		listed[d.Name] = true
	}
	var out []model.Domain
	for _, d := range before {
		if listed[d.Name] || active[d.Name] {
			continue
		}
		if !d.Archived() {
			at := now
			d.ArchivedAt = &at
		}
		out = append(out, d)
	}
	return out
}
