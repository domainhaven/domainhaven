package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Suche, Filter und Sortierung der Domainliste laufen im Browser
// (web/assets/js/domain-list.js). Die Seite bleibt eine vollständige
// Tabelle; das Skript braucht nur drei Dinge, die hier entstehen:
//   - ein Element mit data-dh-list und den Texten als JSON,
//   - Spaltenköpfe mit data-dh-sort, die sortiert werden können,
//   - in jeder Zeile ein leeres Element mit data-dh-row und den Werten,
//     nach denen gesucht, gefiltert und sortiert wird.
// Alle Werte laufen durch Text und sind damit auch in Attributen sicher.

// Schlüssel der Spalten (data-dh-col). Die sortierbaren nimmt das Skript
// in die URL; über alle legt die kompakte Ansicht fest, was sie zeigt.
const (
	sortName    = "name"
	sortAccount = "account"
	sortExpiry  = "expiry"
	sortDays    = "days"
	sortPrice   = "price"
	colLock     = "lock"
	colRenew    = "renew"
	colStatus   = "status"
	colSource   = "source"
)

// Werte von data-dh-source; die Texte dazu kommen aus den Quellen der Tabellen.
const (
	listSourceAPI        = "api"
	listSourceManual     = "manual"
	listSourceManualRDAP = "manual-rdap"
)

// Werte in data-dh-status, durch Leerzeichen getrennt.
const (
	listStatusExpired  = "expired"
	listStatusSoon     = "soon"
	listStatusUnlocked = "unlocked"
	listStatusRenewOff = "renew-off"
)

// tableColumn ist ein Spaltenkopf mit seinem Schlüssel; sortable sagt, ob
// die Liste nach ihm sortiert werden kann.
type tableColumn struct {
	title    string
	key      string
	sortable bool
	right    bool
}

// writeTableHead schreibt Kopf- und Ausrichtungszeile einer Markdown-Tabelle.
func writeTableHead(b *bytes.Buffer, cols []tableColumn) {
	b.WriteString("|")
	for _, c := range cols {
		attrs := ` data-dh-col="` + c.key + `"`
		if c.sortable {
			attrs += ` data-dh-sort="` + c.key + `"`
		}
		b.WriteString(" <span" + attrs + ">" + c.title + "</span> |")
	}
	b.WriteString("\n|")
	for _, c := range cols {
		if c.right {
			b.WriteString("---:|")
		} else {
			b.WriteString("---|")
		}
	}
	b.WriteString("\n")
}

// writeListControls schreibt den Platz für Suche und Filter vor die Tabelle.
func writeListControls(b *bytes.Buffer) {
	texts := msg.ListUI
	texts.Sources = map[string]string{
		listSourceAPI:        msg.SourceAPI,
		listSourceManual:     msg.SourceManual,
		listSourceManualRDAP: msg.SourceManualRDAP,
	}
	data, err := json.Marshal(texts)
	if err != nil {
		// Die Texte sind feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	fmt.Fprintf(b, "<div class=\"dh-list\" data-dh-list=\"%s\"></div>\n\n", Text(string(data)))
}

// rowData ist das leere Element einer Zeile mit den Werten für das Skript.
func rowData(d model.Domain, accounts []model.AccountStatus, now time.Time) string {
	var b strings.Builder
	b.WriteString("<span class=\"dh-row-data\" data-dh-row")
	attr := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, " data-dh-%s=\"%s\"", name, Text(value))
		}
	}
	attr("name", d.Name)
	if display := DisplayName(d.Name); display != d.Name {
		attr("display", display)
	}
	attr("account", d.Account)
	if d.Account != "" {
		name := d.Account
		if st, ok := findAccount(d.Account, accounts); ok {
			name = accountName(st)
		}
		attr("account-name", name)
	}
	attr("registrar", registrarName(d.Account, accounts))
	attr("tld", tld(d.Name))
	attr("source", listSource(d))
	attr("status", strings.Join(listStatus(d, now), " "))
	if expires, _ := d.ExpiryDate(); expires != nil {
		attr("expires", expires.UTC().Format(time.DateOnly))
	}
	if dl, ok := model.DeadlineFor(d, now); ok {
		attr("days", strconv.Itoa(dl.DaysLeft))
	}
	if p, ok := d.RenewalPrice(); ok {
		if units, ok := model.AmountUnits(p.Amount); ok {
			attr("price", strconv.FormatInt(units, 10))
			attr("currency", p.Currency)
		}
	}
	attr("notes", d.Notes)
	if d.Archived() {
		attr("archived", "yes")
	}
	b.WriteString("></span>")
	return b.String()
}

// listSource entspricht der Spalte Source (sourceText).
func listSource(d model.Domain) string {
	switch d.Source {
	case model.SourceRegistrar:
		return listSourceAPI
	case model.SourceManual:
		if d.RDAP != nil && d.RDAP.LastSuccess != nil {
			return listSourceManualRDAP
		}
		return listSourceManual
	}
	return string(d.Source)
}

// listStatus sind die Befunde einer Domain, nach denen gefiltert werden kann;
// dieselben Grenzen wie in der Spalte Days left.
func listStatus(d model.Domain, now time.Time) []string {
	var status []string
	if dl, ok := model.DeadlineFor(d, now); ok {
		switch {
		case dl.DaysLeft < 0:
			status = append(status, listStatusExpired)
		case dl.DaysLeft <= SoonDays:
			status = append(status, listStatusSoon)
		}
	}
	if d.Locked != nil && !*d.Locked {
		status = append(status, listStatusUnlocked)
	}
	if d.AutoRenew != nil && !*d.AutoRenew {
		status = append(status, listStatusRenewOff)
	}
	return status
}

// registrarLabels sind die Namen der Registrare zu den Adaptern, wie sie
// auch das Formular auf der Seite Registrars zeigt (registrar.Spec.Label).
var registrarLabels = map[string]string{
	"inwx":     "INWX",
	"ionos":    "IONOS",
	"ovhcloud": "OVHcloud",
}

// registrarName ist der Registrar eines Kontos. Bei Konten ohne API und bei
// Einträgen von Hand, deren Konto nicht in der Liste steht, ist es der Name
// des Kontos selbst, etwa "Hetzner".
func registrarName(id string, accounts []model.AccountStatus) string {
	if id == "" {
		return ""
	}
	st, ok := findAccount(id, accounts)
	if !ok {
		return id
	}
	if label, ok := registrarLabels[st.Adapter]; ok {
		return label
	}
	return accountName(st)
}

// registrarCell zeigt den Registrar und daneben leise das Konto, verlinkt
// auf die Kontoseite. Heißt das Konto wie der Registrar, steht der Name
// nur einmal da.
func registrarCell(id string, accounts []model.AccountStatus) string {
	if id == "" {
		return "–"
	}
	st, ok := findAccount(id, accounts)
	registrar := registrarName(id, accounts)
	if !ok || strings.EqualFold(registrar, accountName(st)) {
		return "<span class=\"dh-registrar\">" + accountRef(id, accounts) + "</span>"
	}
	return "<span class=\"dh-registrar\">" + Text(registrar) + "</span> " +
		"<span class=\"dh-registrar-account\">" + accountLink(st) + "</span>"
}

// domainNameTLD setzt den Namen mit abgesetzter Endung: zwei Spans ohne
// Zwischenraum, damit Kopieren und Screenreader ihn als ein Wort behalten.
func domainNameTLD(name string) string {
	display := DisplayName(name)
	i := strings.LastIndexByte(display, '.')
	if i <= 0 || i == len(display)-1 {
		return Text(display)
	}
	return "<span class=\"dh-sld\">" + Text(display[:i]) + "</span><span class=\"dh-tld\">" + Text(display[i:]) + "</span>"
}

// domainLinkTLD ist domainLink mit abgesetzter Endung, für die Listen.
func domainLinkTLD(name string) string {
	label := domainNameTLD(name)
	page, ok := DomainPage(name)
	if !ok {
		return "<span class=\"dh-domain\">" + label + "</span>"
	}
	return fmt.Sprintf("<a class=\"dh-domain\" href=\"?page=%s\">%s</a>", page, label)
}
