package sync

import (
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// maxSnapshotsPerDomain begrenzt den Verlauf einer Domain. Da nur
// Änderungen gespeichert werden, ist das eine Sicherung gegen einen
// Registrar, dessen Preise bei jedem Abruf schwanken.
const maxSnapshotsPerDomain = 200

// minRenewalShift ist die kleinste Verschiebung des Ablaufdatums, die als
// Verlängerung zählt; kleinere sind Korrekturen, etwa der Uhrzeit.
const minRenewalShift = 24 * time.Hour

// TrackPrices ergänzt den Preisverlauf in ds anhand des Bestands vor der
// Änderung (before):
//
//   - "added": der erste bekannte Preis einer Art für einen Domainnamen,
//   - "renewed": das Ablaufdatum ist gegenüber before nach vorn gerückt; es
//     wird der Verlängerungspreis gespeichert, der vorher galt,
//   - "changed": nur mit recordChanges, wenn ein Preis vom letzten Eintrag
//     derselben Art abweicht.
//
// Unveränderte Preise erzeugen keinen Eintrag, deshalb bleibt der Verlauf
// klein. Domains ohne Preis hinterlassen nichts.
func TrackPrices(ds *model.Dataset, before []model.Domain, now time.Time, recordChanges bool) {
	type key struct {
		name, account string
		source        model.Source
	}
	prev := make(map[key]model.Domain, len(before))
	for _, d := range before {
		prev[key{d.Name, d.Account, d.Source}] = d
	}
	now = now.UTC()
	for _, d := range ds.Domains {
		history := ds.Prices[d.Name]
		n := len(history)
		snap := func(event model.PriceEvent, p model.Price) model.PriceSnapshot {
			return model.PriceSnapshot{At: now, Event: event, Kind: p.Kind, Amount: p.Amount, Currency: p.Currency,
				Source: d.PriceSource(), Account: d.Account, VAT: p.VAT}
		}

		if old, ok := prev[key{d.Name, d.Account, d.Source}]; ok {
			if expires, renewed := renewal(old, d); renewed {
				price, known := old.RenewalPrice()
				if !known {
					price, known = d.RenewalPrice()
				}
				if known {
					s := snap(model.PriceRenewed, price)
					s.Expires = &expires
					history = append(history, s)
				}
			}
		}
		for _, p := range d.CurrentPrices() {
			last, found := latest(history, p.Kind)
			switch {
			case !found:
				history = append(history, snap(model.PriceAdded, p))
			case recordChanges && (last.Amount != p.Amount || last.Currency != p.Currency || last.VAT != p.VAT):
				history = append(history, snap(model.PriceChanged, p))
			}
		}

		if len(history) == n {
			continue
		}
		if len(history) > maxSnapshotsPerDomain {
			// Der erste Eintrag bleibt: er ist der Preis bei der Aufnahme
			history = append(history[:1], history[len(history)-maxSnapshotsPerDomain+1:]...)
		}
		if ds.Prices == nil {
			ds.Prices = map[string][]model.PriceSnapshot{}
		}
		ds.Prices[d.Name] = history
	}
}

// renewal meldet, ob das Ablaufdatum von old nach d nach vorn gerückt ist,
// mit dem neuen Datum. Ein Datum aus einer anderen Quelle (etwa RDAP statt
// von Hand) zählt nicht, weil die beiden Daten nicht vergleichbar sind.
func renewal(old, d model.Domain) (time.Time, bool) {
	before, srcBefore := old.ExpiryDate()
	after, srcAfter := d.ExpiryDate()
	if before == nil || after == nil || srcBefore != srcAfter {
		return time.Time{}, false
	}
	return after.UTC(), after.Sub(*before) >= minRenewalShift
}

// latest ist der jüngste Eintrag einer Art, gleich welches Ereignis.
func latest(history []model.PriceSnapshot, kind model.PriceKind) (model.PriceSnapshot, bool) {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Kind == kind {
			return history[i], true
		}
	}
	return model.PriceSnapshot{}, false
}
