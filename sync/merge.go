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
//     nicht mehr nennt, wird archiviert (LostAt: abgegeben oder übertragen),
//     es sei denn, ein anderes in diesem Lauf abgerufenes Konto nennt sie;
//     dann ist sie umgezogen und ihr alter Datensatz entfällt.
//   - Ein fehlgeschlagenes Konto behält seine Domains unverändert.
//   - Ein Konto, das nicht mehr konfiguriert ist, behält seine Domains. Hat
//     es noch nicht archivierte, steht es mit NotConfigured im Status. Nennt
//     ein abgerufenes Konto eine davon, ist sie umgezogen (etwa nach einer
//     umbenannten Konto-ID), und ihr alter Datensatz entfällt.
//   - Datensätze eines Kontos, das konfiguriert ist, aber nichts abzurufen
//     hat (ohne API), bleiben ohne Status stehen.
//
// Als umgezogen zählt nur, was ein abgerufenes Konto meldet, nicht der alte
// Stand eines fehlgeschlagenen Kontos oder ein manueller Eintrag: sonst
// verschwände ein Datensatz wegen veralteter Daten.
func mergeAccounts(results []accountResult, cur []model.Domain, configured map[string]bool, prevStatus map[string]model.AccountStatus, now time.Time) ([]model.Domain, []model.AccountStatus) {
	fetchedIDs := make(map[string]bool, len(results))
	// listedBy nennt je Name die abgerufenen Konten, die ihn melden
	listedBy := map[string]map[string]bool{}
	for _, r := range results {
		fetchedIDs[r.status.ID] = true
		if r.failed {
			continue
		}
		for _, d := range r.domains {
			if listedBy[d.Name] == nil {
				listedBy[d.Name] = map[string]bool{}
			}
			listedBy[d.Name][r.status.ID] = true
		}
	}
	movedAway := func(d model.Domain) bool {
		for id := range listedBy[d.Name] {
			if id != d.Account {
				return true
			}
		}
		return false
	}

	missing := map[string][]model.Domain{}
	for _, d := range cur {
		if d.Source == model.SourceRegistrar && !fetchedIDs[d.Account] && !movedAway(d) {
			missing[d.Account] = append(missing[d.Account], d)
		}
	}

	var domains []model.Domain
	statuses := make([]model.AccountStatus, 0, len(results)+len(missing))
	for _, r := range results {
		own := previousDomains(cur, r.status.ID)
		if !r.failed {
			own = slices.Concat(r.domains, gone(own, listedBy, movedAway, now))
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
// nicht mehr nennt. Nennt ein anderes abgerufenes Konto den Namen, ist die
// Domain umgezogen und der Datensatz entfällt. Sonst bleibt er archiviert:
// ein schon archivierter wie er ist, ein anderer ab jetzt mit LostAt, damit
// der Sync ihn zurückholt, sobald der Registrar ihn wieder nennt.
func gone(before []model.Domain, listedBy map[string]map[string]bool, movedAway func(model.Domain) bool, now time.Time) []model.Domain {
	var out []model.Domain
	for _, d := range before {
		if listedBy[d.Name][d.Account] || movedAway(d) {
			continue
		}
		if !d.Archived() {
			at := now
			d.ArchivedAt, d.LostAt = &at, &at
		}
		out = append(out, d)
	}
	return out
}
