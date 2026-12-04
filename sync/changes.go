package sync

import (
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/model"
)

// maxNoteLength kürzt Notizen im Änderungsverlauf; die ganze Notiz steht
// am Datensatz.
const maxNoteLength = 200

// TrackChanges ergänzt den Änderungsverlauf in ds anhand des Bestands vor
// der Änderung (before). Datensätze werden wie beim Preisverlauf über Name,
// Konto und Quelle zugeordnet. Verschwindet ein Name unter einem Konto und
// taucht im selben Lauf unter genau einem anderen auf, ist das ein
// Kontowechsel, kein Entfernen und Hinzufügen.
//
// Ohne HistorySince ist dieser Lauf der Ausgangsstand: er setzt den Beginn
// und schreibt nichts.
func TrackChanges(ds *model.Dataset, before []model.Domain, now time.Time) {
	now = now.UTC()
	if ds.HistorySince == nil {
		ds.HistorySince = &now
		return
	}
	type key struct {
		name, account string
		source        model.Source
	}
	prev := make(map[key]model.Domain, len(before))
	for _, d := range before {
		prev[key{d.Name, d.Account, d.Source}] = d
	}
	type pair struct{ removed, added []model.Domain }
	unmatched := map[string]*pair{}
	at := func(name string) *pair {
		p := unmatched[name]
		if p == nil {
			p = &pair{}
			unmatched[name] = p
		}
		return p
	}
	archive := map[string]model.ChangeEvent{}

	for _, d := range ds.Domains {
		k := key{d.Name, d.Account, d.Source}
		old, ok := prev[k]
		if !ok {
			at(d.Name).added = append(at(d.Name).added, d)
			continue
		}
		delete(prev, k)
		ds.AppendChanges(d.Name, fieldChanges(old, d, now)...)
		switch {
		case !old.Archived() && d.Archived():
			archive[d.Name] = model.ChangeArchived
		case old.Archived() && !d.Archived():
			archive[d.Name] = model.ChangeRestored
		}
	}
	for _, d := range prev {
		at(d.Name).removed = append(at(d.Name).removed, d)
	}

	for _, name := range slices.Sorted(maps.Keys(unmatched)) {
		p := unmatched[name]
		if len(p.removed) == 1 && len(p.added) == 1 {
			old, d := p.removed[0], p.added[0]
			moved := change(d, now, model.ChangeUpdated)
			moved.Field, moved.Old, moved.New = model.ChangeFieldAccount, old.Account, d.Account
			ds.AppendChanges(name, moved)
			ds.AppendChanges(name, fieldChanges(old, d, now)...)
			continue
		}
		SortDomains(p.removed)
		for _, d := range p.removed {
			ds.AppendChanges(name, change(d, now, model.ChangeRemoved))
		}
		SortDomains(p.added)
		for _, d := range p.added {
			ds.AppendChanges(name, change(d, now, model.ChangeAdded))
		}
	}
	// Archivieren gilt für alle Datensätze eines Namens: ein Eintrag je Name
	for _, name := range slices.Sorted(maps.Keys(archive)) {
		ds.AppendChanges(name, model.Change{At: now, Event: archive[name]})
	}
}

func change(d model.Domain, now time.Time, event model.ChangeEvent) model.Change {
	return model.Change{At: now, Event: event, Account: d.Account, Source: d.Source}
}

// fieldChanges vergleicht die Felder zweier Datensätze desselben Namens.
// Das Ablaufdatum ist das wirksame (ExpiryDate), so wie es die Seiten
// zeigen. Preise fehlen, sie stehen im Preisverlauf.
func fieldChanges(old, d model.Domain, now time.Time) []model.Change {
	var out []model.Change
	add := func(field, from, to string) {
		if from == to {
			return
		}
		c := change(d, now, model.ChangeUpdated)
		c.Field, c.Old, c.New = field, from, to
		out = append(out, c)
	}
	oldExpires, _ := old.ExpiryDate()
	newExpires, _ := d.ExpiryDate()
	add(model.ChangeFieldExpires, model.FormatTime(oldExpires), model.FormatTime(newExpires))
	add(model.ChangeFieldCreated, model.FormatTime(old.Created), model.FormatTime(d.Created))
	add(model.ChangeFieldLocked, model.FormatBool(old.Locked), model.FormatBool(d.Locked))
	add(model.ChangeFieldAutoRenew, model.FormatBool(old.AutoRenew), model.FormatBool(d.AutoRenew))
	add(model.ChangeFieldStatus, strings.TrimSpace(old.Status), strings.TrimSpace(d.Status))
	add(model.ChangeFieldNotes, shortNote(old.Notes), shortNote(d.Notes))
	return out
}

func shortNote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxNoteLength {
		return s
	}
	return string([]rune(s)[:maxNoteLength]) + "…"
}

// contactChanges vergleicht zwei Stände des Kontakt-Caches einer Domain:
// Nameserver mit ihren Namen, Kontakte nur mit den Rollen, die sich
// geändert haben, damit keine persönlichen Daten in domains.json landen.
// Nur zwei erfolgreiche Abfragen sind vergleichbar.
func contactChanges(old, rec model.ContactRecord, now time.Time) []model.Change {
	if old.LastSuccess == nil || rec.LastSuccess == nil || !rec.LastSuccess.Equal(rec.CheckedAt) {
		return nil
	}
	var out []model.Change
	if from, to := model.FormatList(old.Nameservers), model.FormatList(rec.Nameservers); from != to {
		out = append(out, model.Change{At: now, Event: model.ChangeUpdated, Field: model.ChangeFieldNameservers, Old: from, New: to})
	}
	var roles []string
	for _, c := range append(slices.Clone(old.Contacts), rec.Contacts...) {
		a, _ := old.ContactFor(c.Role)
		b, _ := rec.ContactFor(c.Role)
		if !equalContact(a, b) {
			roles = append(roles, c.Role)
		}
	}
	if len(roles) > 0 {
		out = append(out, model.Change{At: now, Event: model.ChangeUpdated, Field: model.ChangeFieldContacts, New: model.FormatList(roles)})
	}
	return out
}

func equalContact(a, b model.Contact) bool {
	return a.Role == b.Role && a.Name == b.Name && a.Organization == b.Organization && a.Email == b.Email &&
		a.Phone == b.Phone && a.Address == b.Address && a.Country == b.Country && slices.Equal(a.Redacted, b.Redacted)
}
