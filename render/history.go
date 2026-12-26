package render

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Der Änderungsverlauf: auf der Detailseite die ganze Zeitleiste einer
// Domain (Änderungen und Preise zusammen), auf der Übersicht die jüngsten
// Änderungen aller Domains. Beides sind schlichte Zeilen ohne Farbe: eine
// Änderung ist ein Hinweis, kein Befund.

// recentDays und recentMax begrenzen "// recent changes" auf der Übersicht.
const (
	recentDays = 30
	recentMax  = 8
)

// writeHistory schreibt die Zeitleiste einer Domain, neueste zuerst.
func writeHistory(b *bytes.Buffer, ds model.Dataset, name string) {
	t := msg.History
	entries := ds.DomainHistory(name)
	// Ohne Eintrag genügt eine gedämpfte Zeile ohne Überschrift
	if len(entries) == 0 {
		if ds.HistorySince == nil {
			fmt.Fprintf(b, "<p class=\"dh-empty dh-prose dh-missing\">%s</p>\n\n", t.NotStarted)
		} else {
			fmt.Fprintf(b, "<p class=\"dh-empty dh-prose dh-missing\">"+t.NoneSince+"</p>\n\n", mono(date(ds.HistorySince)))
		}
		return
	}
	var body bytes.Buffer
	if ds.HistorySince == nil {
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">%s</p>\n\n", t.NotStarted)
	} else {
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">"+t.Since+"</p>\n\n", mono(date(ds.HistorySince)))
	}
	body.WriteString("<ul class=\"dh-rows dh-rows-plain dh-history\">\n")
	for _, e := range entries {
		at := e.At()
		fmt.Fprintf(&body, "<li class=\"dh-row\"><div class=\"dh-row-line\"><span>%s</span><span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s</span></div></li>\n",
			historyText(e, ds.Accounts), historyMeta(e, at, ds.Accounts))
	}
	body.WriteString("</ul>\n\n")
	latest := entries[0].At()
	hint := fmt.Sprintf(msg.Detail.HintChanges, len(entries), date(&latest))
	if len(entries) == 1 {
		hint = fmt.Sprintf(msg.Detail.HintChange, date(&latest))
	}
	writeSection(b, t.Section, hint, false, &body)
}

// writeRecentChanges schreibt die jüngsten Änderungen aller Domains. Ohne
// Änderung in den letzten recentDays Tagen fehlt der Abschnitt ganz.
func writeRecentChanges(b *bytes.Buffer, ds model.Dataset, now time.Time) {
	t := msg.History
	entries := ds.RecentChanges(now.AddDate(0, 0, -recentDays), recentMax)
	if len(entries) == 0 {
		return
	}
	// Eine Detailseite gibt es nur für Namen im Bestand
	listed := map[string]bool{}
	for _, d := range ds.Domains {
		listed[d.Name] = true
	}
	fmt.Fprintf(b, "\n<h2 class=\"dh-label\">%s</h2>\n", t.SectionRecent)
	fmt.Fprintf(b, "<p class=\"dh-note\">"+t.RecentLead+"</p>\n", recentDays)
	b.WriteString("<ul class=\"dh-rows dh-rows-plain dh-history\">\n")
	for _, e := range entries {
		at := e.At()
		name := "<span class=\"dh-domain\">" + Text(DisplayName(e.Domain)) + "</span>"
		if listed[e.Domain] {
			name = domainLink(e.Domain)
		}
		fmt.Fprintf(b, "<li class=\"dh-row\"><div class=\"dh-row-line\">%s<span>%s</span><span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s</span></div></li>\n",
			name, historyText(e, ds.Accounts), mono(date(&at)))
	}
	b.WriteString("</ul>\n\n")
}

// historyMeta ist das Datum und, wo es eine Rolle spielt, das Konto.
func historyMeta(e model.HistoryEntry, at time.Time, accounts []model.AccountStatus) string {
	meta := mono(date(&at))
	account := ""
	switch {
	case e.Change != nil && e.Change.Event == model.ChangeUpdated && e.Change.Field != model.ChangeFieldAccount:
		account = e.Change.Account
	case e.Price != nil:
		account = e.Price.Account
	}
	if account != "" {
		meta += " · " + accountLabel(account, accounts)
	}
	return meta
}

// historyText beschreibt einen Eintrag in einem Satz, alte und neue Werte
// in Mono.
func historyText(e model.HistoryEntry, accounts []model.AccountStatus) string {
	if e.Price != nil {
		return priceText(e.Price, e.PriceBefore)
	}
	t := msg.History
	c := e.Change
	switch c.Event {
	case model.ChangeAdded:
		if c.Account == "" {
			return t.AddedPlain
		}
		return fmt.Sprintf(t.Added, accountLabel(c.Account, accounts))
	case model.ChangeRemoved:
		if c.Account == "" {
			return t.RemovedPlain
		}
		return fmt.Sprintf(t.Removed, accountLabel(c.Account, accounts))
	case model.ChangeArchived:
		return t.Archived
	case model.ChangeRestored:
		return t.Restored
	}
	if c.Field == model.ChangeFieldContacts {
		roles := strings.Split(c.New, ", ")
		for i, r := range roles {
			if text, ok := msg.Detail.Roles[r]; ok {
				roles[i] = text
			} else {
				roles[i] = Text(r)
			}
		}
		return fmt.Sprintf(t.Contacts, strings.Join(roles, ", "))
	}
	label, ok := t.Fields[c.Field]
	if !ok {
		label = Text(c.Field)
	}
	return fmt.Sprintf(t.Changed, label, changeValue(c.Field, c.Old, accounts), changeValue(c.Field, c.New, accounts))
}

// changeValue zeigt einen gespeicherten Wert so, wie ihn die übrigen
// Seiten zeigen.
func changeValue(field, v string, accounts []model.AccountStatus) string {
	t := msg.History
	if v == "" {
		return mono(t.Unknown)
	}
	switch field {
	case model.ChangeFieldExpires, model.ChangeFieldCreated:
		if at, err := time.Parse(time.RFC3339, v); err == nil {
			return mono(date(&at))
		}
	case model.ChangeFieldLocked:
		if v == "true" {
			return mono(msg.Locked)
		}
		return mono(msg.Unlocked)
	case model.ChangeFieldAutoRenew:
		if v == "true" {
			return mono(t.On)
		}
		return mono(t.Off)
	case model.ChangeFieldAccount:
		return mono(accountLabel(v, accounts))
	case model.ChangeFieldNotes:
		return "<q>" + Text(v) + "</q>"
	case model.ChangeFieldNameservers:
		hosts := strings.Split(v, ", ")
		for i, h := range hosts {
			hosts[i] = Text(DisplayName(h))
		}
		return mono(strings.Join(hosts, ", "))
	}
	return mono(Text(v))
}

// priceText beschreibt einen Eintrag im Preisverlauf.
func priceText(p, before *model.PriceSnapshot) string {
	t := msg.History
	amount := mono(Text(Money(p.Amount, p.Currency)) + vatNote(p.VAT))
	switch p.Event {
	case model.PriceChanged:
		old := mono(t.Unknown)
		if before != nil {
			old = mono(Text(Money(before.Amount, before.Currency)) + vatNote(before.VAT))
		}
		return fmt.Sprintf(t.PriceChanged, priceKind(p.Kind), old, amount)
	case model.PriceRenewed:
		if p.Expires != nil {
			return fmt.Sprintf(t.PriceRenewed, mono(date(p.Expires)), amount)
		}
		return fmt.Sprintf(t.Renewed, amount)
	}
	return fmt.Sprintf(t.PriceAdded, priceKind(p.Kind), amount)
}
