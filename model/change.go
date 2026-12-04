package model

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// ChangeEvent sagt, was einer Domain passiert ist.
type ChangeEvent string

const (
	// ChangeAdded: der Datensatz ist neu im Bestand.
	ChangeAdded ChangeEvent = "added"
	// ChangeRemoved: der Registrar meldet die Domain nicht mehr.
	ChangeRemoved ChangeEvent = "removed"
	// ChangeArchived und ChangeRestored: der Benutzer hat die Domain
	// archiviert oder wiederhergestellt.
	ChangeArchived ChangeEvent = "archived"
	ChangeRestored ChangeEvent = "restored"
	// ChangeUpdated: ein Feld hat einen neuen Wert (Field, Old, New).
	ChangeUpdated ChangeEvent = "changed"
)

// Felder, deren Änderungen im Verlauf stehen. Preise stehen nicht darin:
// sie hat der Preisverlauf (PriceSnapshot).
const (
	ChangeFieldExpires     = "expires"
	ChangeFieldCreated     = "created"
	ChangeFieldLocked      = "locked"
	ChangeFieldAutoRenew   = "auto_renew"
	ChangeFieldStatus      = "status"
	ChangeFieldAccount     = "account"
	ChangeFieldNotes       = "notes"
	ChangeFieldNameservers = "nameservers"
	ChangeFieldContacts    = "contacts"
)

// Change ist ein Eintrag im Änderungsverlauf einer Domain. Old und New
// sind Text in fester Form: Zeitpunkte als RFC 3339 in UTC, Wahrheitswerte
// als "true" oder "false", Listen mit ", " getrennt; leer heißt unbekannt.
// Bei Kontakten stehen nur die Rollen darin, nie Namen oder Adressen, weil
// domains.json über die API ausgeliefert wird.
type Change struct {
	At      time.Time   `json:"at"`
	Event   ChangeEvent `json:"event"`
	Field   string      `json:"field,omitempty"`
	Old     string      `json:"old,omitempty"`
	New     string      `json:"new,omitempty"`
	Account string      `json:"account,omitempty"`
	Source  Source      `json:"source,omitempty"`
}

// MaxChangesPerDomain begrenzt den Änderungsverlauf eines Domainnamens.
// Es werden nur Änderungen gespeichert; die Grenze schützt vor einem
// Registrar, dessen Werte bei jedem Abruf schwanken.
const MaxChangesPerDomain = 200

// AppendChanges hängt changes an den Verlauf von name an und kürzt ihn auf
// MaxChangesPerDomain; der erste Eintrag bleibt, weil er meist die
// Aufnahme ist. Vor dem Beginn des Verlaufs (HistorySince) passiert
// nichts: der erste Lauf nach einem Update ist der Ausgangsstand.
func (ds *Dataset) AppendChanges(name string, changes ...Change) {
	if ds.HistorySince == nil || len(changes) == 0 {
		return
	}
	history := slices.Concat(ds.Changes[name], changes)
	if len(history) > MaxChangesPerDomain {
		history = append(history[:1], history[len(history)-MaxChangesPerDomain+1:]...)
	}
	if ds.Changes == nil {
		ds.Changes = map[string][]Change{}
	}
	ds.Changes[name] = history
}

// FormatTime ist die feste Form eines Zeitpunkts in Change.Old und New.
func FormatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// FormatBool ist die feste Form eines Wahrheitswerts in Change.Old und New.
func FormatBool(b *bool) string {
	switch {
	case b == nil:
		return ""
	case *b:
		return "true"
	}
	return "false"
}

// FormatList ist die feste Form einer Liste: klein geschrieben, sortiert,
// ohne Doppelte, mit ", " getrennt.
func FormatList(items []string) string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), ", ")
}

// HistoryEntry ist ein Eintrag der Zeitleiste einer Domain: entweder eine
// Änderung oder ein Eintrag im Preisverlauf. Beide liegen getrennt in
// domains.json, die Zeitleiste zeigt sie zusammen.
type HistoryEntry struct {
	Domain string
	Change *Change
	Price  *PriceSnapshot
	// PriceBefore ist bei einem Preis der vorige Eintrag derselben Art,
	// damit die Zeitleiste alten und neuen Betrag zeigen kann.
	PriceBefore *PriceSnapshot
}

// At ist der Zeitpunkt des Eintrags.
func (e HistoryEntry) At() time.Time {
	if e.Change != nil {
		return e.Change.At
	}
	return e.Price.At
}

// DomainHistory liefert Änderungen und Preisverlauf von name, neueste
// zuerst. Bei gleichem Zeitpunkt steht die Änderung vor dem Preis, und
// innerhalb einer Art bleibt die gespeicherte Reihenfolge umgekehrt.
func (ds Dataset) DomainHistory(name string) []HistoryEntry {
	changes, prices := ds.Changes[name], ds.Prices[name]
	out := make([]HistoryEntry, 0, len(changes)+len(prices))
	for i := len(changes) - 1; i >= 0; i-- {
		out = append(out, HistoryEntry{Domain: name, Change: &changes[i]})
	}
	last := map[PriceKind]*PriceSnapshot{}
	byPrice := make([]HistoryEntry, len(prices))
	for i := range prices {
		p := &prices[i]
		byPrice[len(prices)-1-i] = HistoryEntry{Domain: name, Price: p, PriceBefore: last[p.Kind]}
		last[p.Kind] = p
	}
	out = append(out, byPrice...)
	slices.SortStableFunc(out, func(a, b HistoryEntry) int { return b.At().Compare(a.At()) })
	return out
}

// RecentChanges liefert die jüngsten Änderungen aller Domains seit since,
// neueste zuerst, höchstens limit. Preise fehlen hier, weil der erste Sync
// für jede Domain einen Preis aufnimmt und die Liste damit füllen würde.
func (ds Dataset) RecentChanges(since time.Time, limit int) []HistoryEntry {
	var out []HistoryEntry
	for name, changes := range ds.Changes {
		for i := range changes {
			if !changes[i].At.Before(since) {
				out = append(out, HistoryEntry{Domain: name, Change: &changes[i]})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b HistoryEntry) int {
		return cmp.Or(b.At().Compare(a.At()), strings.Compare(a.Domain, b.Domain))
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
