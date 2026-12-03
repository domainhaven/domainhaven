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

// Schlüssel der sortierbaren Spalten; das Skript nimmt sie in die URL.
const (
	sortName    = "name"
	sortAccount = "account"
	sortExpiry  = "expiry"
	sortDays    = "days"
	sortPrice   = "price"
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

// tableColumn ist ein Spaltenkopf; sort ist leer, wenn die Spalte nicht
// sortiert werden kann.
type tableColumn struct {
	title string
	sort  string
	right bool
}

// writeTableHead schreibt Kopf- und Ausrichtungszeile einer Markdown-Tabelle.
func writeTableHead(b *bytes.Buffer, cols []tableColumn) {
	b.WriteString("|")
	for _, c := range cols {
		title := c.title
		if c.sort != "" {
			title = `<span data-dh-sort="` + c.sort + `">` + c.title + `</span>`
		}
		b.WriteString(" " + title + " |")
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
