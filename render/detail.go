package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Detailseiten: eine Seite je Domainname, domain-<punycode>.md, aufgerufen
// mit ?page=domain-<punycode>. Der Name im Seitennamen ist immer Punycode;
// angezeigt wird die Unicode-Form.

const domainPagePrefix = "domain-"

// detailName lässt nur Punycode-Namen aus Buchstaben, Ziffern, Bindestrich
// und Punkt zu. Damit taugt der Name als Dateiname und als Wert von ?page=
// (dieselbe Regel wie safePath in httpapi und isSafePath in
// markdown-pages.js): kein Schrägstrich, kein führender Punkt, kein "..".
var detailName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// maxDetailName hält "pages/domain-<name>.md" unter der Längengrenze von
// 200 Zeichen in httpapi und markdown-pages.js.
const maxDetailName = 180

// DomainPage ist der Seitenname der Detailseite von name (Punycode). ok ist
// false, wenn name sich nicht als Dateiname eignet; dann gibt es keine Seite.
func DomainPage(name string) (page string, ok bool) {
	if len(name) > maxDetailName || !detailName.MatchString(name) {
		return "", false
	}
	return domainPagePrefix + name, true
}

// domainLink ist der Name einer Domain in Unicode, verlinkt auf ihre
// Detailseite, falls es eine gibt.
func domainLink(name string) string {
	label := Text(DisplayName(name))
	page, ok := DomainPage(name)
	if !ok {
		return "<span class=\"dh-domain\">" + label + "</span>"
	}
	return fmt.Sprintf("<a class=\"dh-domain\" href=\"?page=%s\">%s</a>", page, label)
}

// addDetailPages ergänzt pages um eine Detailseite je Domainname. Steht ein
// Name mehrfach im Bestand (etwa bei zwei Konten), zeigt seine Seite alle
// Datensätze.
func addDetailPages(pages map[string][]byte, ds model.Dataset, contacts map[string]model.ContactRecord, now time.Time) {
	byName := map[string][]model.Domain{}
	var names []string
	for _, d := range ds.Domains {
		if _, ok := DomainPage(d.Name); !ok {
			continue
		}
		if _, seen := byName[d.Name]; !seen {
			names = append(names, d.Name)
		}
		byName[d.Name] = append(byName[d.Name], d)
	}
	for _, name := range names {
		rec, hasRec := contacts[name]
		page, _ := DomainPage(name)
		pages[page] = detailPage(name, byName[name], ds, rec, hasRec, now)
	}
}

func detailPage(name string, records []model.Domain, ds model.Dataset, rec model.ContactRecord, hasRec bool, now time.Time) []byte {
	t := msg.Detail
	display := DisplayName(name)
	var b bytes.Buffer
	writeCommand(&b, Text(display), "domainhaven domain "+Text(name), now)

	lead := "<span class=\"dh-detail-name\">" + Text(display) + "</span>"
	if display != name {
		lead += " <span class=\"dh-mono dh-muted\">" + Text(name) + "</span>"
	}
	fmt.Fprintf(&b, "<p class=\"dh-lead\">%s</p>\n\n", lead)
	archivedAt, archived := archivedSince(records)
	if archived {
		fmt.Fprintf(&b, "<p class=\"dh-note dh-archived\">"+t.ArchivedNote+"</p>\n\n", mono(dateTime(archivedAt)))
	}

	for i, d := range records {
		if len(records) > 1 {
			fmt.Fprintf(&b, "<h2 class=\"dh-domain-heading\">"+t.RecordHeading+"</h2>\n\n", i+1, accountLabel(d.Account, ds.Accounts))
		}
		writeRegistration(&b, d, ds.Accounts, rec, hasRec, now)
	}
	writeNameservers(&b, records, rec, hasRec)
	writePrices(&b, records, ds.Prices[name])
	writeContacts(&b, name, rec, hasRec)
	writeCheckTools(&b, name)
	writeArchive(&b, name, archived)
	fmt.Fprintf(&b, "\n<p class=\"dh-more\">"+t.Back+"</p>\n", PageDomains)
	return b.Bytes()
}

// archivedSince meldet, ob alle Datensätze archiviert sind, mit dem
// frühesten Zeitpunkt. Ist einer nicht archiviert, gilt die Domain als
// aktiv; der Knopf archiviert dann alle.
func archivedSince(records []model.Domain) (*time.Time, bool) {
	var first *time.Time
	for _, d := range records {
		if !d.Archived() {
			return nil, false
		}
		if first == nil || d.ArchivedAt.Before(*first) {
			first = d.ArchivedAt
		}
	}
	return first, first != nil
}

// archiveData ist der Inhalt von data-dh-archive; archive.js baut daraus
// den Knopf.
type archiveData struct {
	Domain   string    `json:"domain"`
	Archived bool      `json:"archived"`
	Texts    archiveUI `json:"texts"`
}

// writeArchive schreibt den Abschnitt zum Archivieren oder Wiederherstellen.
// Den Knopf setzt archive.js ein, weil die Seite kein Skript enthalten darf
// (CSP). name ist durch DomainPage geprüft; die Daten laufen trotzdem durch
// Text, damit Showdown im Attribut nichts als Markdown liest.
func writeArchive(b *bytes.Buffer, name string, archived bool) {
	t := msg.Detail
	data, err := json.Marshal(archiveData{Domain: name, Archived: archived, Texts: t.Archive})
	if err != nil {
		// Feste Strings und ein geprüfter Name; Marshal kann hier nicht scheitern
		panic(err)
	}
	fmt.Fprintf(b, "\n<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionArchive)
	fmt.Fprintf(b, "<p class=\"dh-hint\">%s</p>\n\n", t.ArchiveLead)
	fmt.Fprintf(b, "<div class=\"dh-archive\" data-dh-archive=\"%s\"></div>\n", Text(string(data)))
}

// writeRegistration schreibt Registrar, Daten, Status, Sperre und
// Auto-Renew eines Datensatzes mit der Herkunft jedes Werts.
func writeRegistration(b *bytes.Buffer, d model.Domain, accounts []model.AccountStatus, rec model.ContactRecord, hasRec bool, now time.Time) {
	t := msg.Detail
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionRegistration)
	tab := newTable(t.ColItem, t.ColValue, t.ColFrom)

	row := func(label, value string, src model.Source) {
		from := "–"
		if value != "–" {
			from = provenance(src)
		}
		tab.add(label, value, from)
	}
	row(msg.ColAccount, accountRef(d.Account, accounts), d.Source)
	if d.RDAP != nil && d.RDAP.Registrar != "" {
		row(t.RowRegistrarRDAP, Text(d.RDAP.Registrar), model.SourceRDAP)
	}

	expires, expiresFrom := d.ExpiryDate()
	expiry := mono(date(expires))
	// Eine archivierte Domain braucht keinen Blick: Frist ohne Marke
	dl, ok := model.DeadlineFor(d, now)
	switch {
	case ok && d.Archived() && dl.DaysLeft < 0:
		expiry += " · " + fmt.Sprintf(msg.Expired, countDays(-dl.DaysLeft))
	case ok && (dl.DaysLeft > SoonDays || d.Archived()):
		expiry += " · " + mono(fmt.Sprintf(msg.DaysLeft, countDays(dl.DaysLeft)))
	case ok:
		expiry += " · " + daysLeft(d, now)
	}
	row(msg.ColExpires, expiry, expiresFrom)

	reg, regFrom := registeredFrom(d)
	if reg != nil && regFrom == "" {
		regFrom = d.Source
	}
	row(msg.ColRegistered, mono(date(reg)), regFrom)

	changed, changedFrom := lastChanged(d, rec, hasRec)
	row(t.RowLastChanged, mono(date(changed)), changedFrom)

	fetched := t.RowFetched
	if d.Source == model.SourceManual {
		fetched = t.RowEntered
	}
	row(fetched, mono(dateTime(d.FetchedAt)), d.Source)
	if checked := rdapChecked(d, rec, hasRec); checked != nil {
		row(t.RowRDAPChecked, mono(dateTime(checked)), model.SourceRDAP)
	}

	lockFrom, renewFrom := d.Source, d.Source
	row(msg.ColLock, lockText(d.Locked), lockFrom)
	row(msg.ColAutoRenew, yesNo(d.AutoRenew), renewFrom)
	tab.write(b)

	writeStatusCodes(b, d)
	if d.Source == model.SourceManual {
		fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionNotes)
		if strings.TrimSpace(d.Notes) == "" {
			fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", t.NoNotes)
		} else {
			fmt.Fprintf(b, "<p class=\"dh-notes\">%s</p>\n\n", Text(d.Notes))
		}
	}
}

// lastChanged ist die letzte Änderung laut RDAP: bei manuellen Domains aus
// ihren RDAP-Daten, sonst aus dem Kontakt-Cache.
func lastChanged(d model.Domain, rec model.ContactRecord, hasRec bool) (*time.Time, model.Source) {
	if d.RDAP != nil && d.RDAP.LastChanged != nil {
		return d.RDAP.LastChanged, model.SourceRDAP
	}
	if hasRec && rec.LastChanged != nil {
		return rec.LastChanged, model.SourceRDAP
	}
	return nil, ""
}

// rdapChecked ist die jüngste RDAP-Abfrage zu dieser Domain.
func rdapChecked(d model.Domain, rec model.ContactRecord, hasRec bool) *time.Time {
	var latest *time.Time
	consider := func(t *time.Time) {
		if t != nil && !t.IsZero() && (latest == nil || t.After(*latest)) {
			latest = t
		}
	}
	if d.RDAP != nil {
		consider(&d.RDAP.CheckedAt)
	}
	consider(d.RDAPCheckedAt)
	if hasRec {
		consider(&rec.CheckedAt)
	}
	return latest
}

// provenance nennt die Quelle eines Werts für die Spalte "From".
func provenance(src model.Source) string {
	t := msg.Detail
	switch src {
	case model.SourceRegistrar:
		return t.FromRegistrar
	case model.SourceRDAP:
		return t.FromRDAP
	case model.SourceManual:
		return t.FromManual
	}
	return "–"
}

// statusCodes zerlegt den Status in einzelne Codes; der Registrar liefert
// einen Wert, RDAP eine Liste, die beim Ergänzen mit Kommas verbunden wurde.
func statusCodes(status string) []string {
	var codes []string
	for _, c := range strings.Split(status, ",") {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	return codes
}

// statusKey vereinheitlicht EPP-Codes ("clientTransferProhibited") und
// RDAP-Namen ("client transfer prohibited") für die Erklärungen.
func statusKey(code string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' {
			return -1
		}
		return r
	}, strings.ToLower(code))
}

// StatusExplanation ist die kurze Erklärung eines Statuscodes; ok ist
// false für unbekannte Codes.
func StatusExplanation(code string) (string, bool) {
	text, ok := msg.Detail.StatusCodes[statusKey(code)]
	return text, ok
}

func writeStatusCodes(b *bytes.Buffer, d model.Domain) {
	t := msg.Detail
	status, src := domainStatus(d)
	if src == "" {
		src = d.Source
	}
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionStatus)
	codes := statusCodes(status)
	if len(codes) == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", t.NoStatus)
		return
	}
	tab := newTable(t.ColCode, t.ColMeaning, t.ColFrom)
	for _, c := range codes {
		meaning, ok := StatusExplanation(c)
		if !ok {
			meaning = t.StatusUnknown
		}
		tab.add(mono(Text(c)), meaning, provenance(src))
	}
	tab.write(b)
}

// writeNameservers zeigt die Nameserver aus RDAP: bei manuellen Domains aus
// ihren RDAP-Daten, sonst aus dem Kontakt-Cache. Die Registrar-APIs liefern
// sie DomainHaven derzeit nicht.
func writeNameservers(b *bytes.Buffer, records []model.Domain, rec model.ContactRecord, hasRec bool) {
	t := msg.Detail
	var servers []string
	for _, d := range records {
		if d.RDAP != nil && len(d.RDAP.Nameservers) > 0 {
			servers = d.RDAP.Nameservers
			break
		}
	}
	if len(servers) == 0 && hasRec {
		servers = rec.Nameservers
	}
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionNameservers)
	if len(servers) == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", t.NoNameservers)
		return
	}
	tab := newTable(t.ColNameserver, t.ColFrom)
	for _, s := range servers {
		tab.add(mono(Text(DisplayName(s))), t.FromRDAP)
	}
	tab.write(b)
}

// writePrices zeigt die aktuellen Preise, den Preis bei Aufnahme und bei
// der letzten Verlängerung und den ganzen Preisverlauf, neueste zuerst.
func writePrices(b *bytes.Buffer, records []model.Domain, history []model.PriceSnapshot) {
	t := msg.Detail
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionPrices)
	prices := newTable(t.ColItem, t.ColValue, t.ColFrom)
	for _, d := range records {
		for _, p := range d.CurrentPrices() {
			src := model.SourceRegistrar
			if p.Kind == model.PriceRenewal && d.Cost != nil {
				src = model.SourceManual
			}
			prices.add(priceKind(p.Kind), mono(Text(Money(p.Amount, p.Currency))+vatNote(p.VAT)), provenance(src))
		}
	}
	summary := model.SummarizePrices(history)
	prices.add(msg.ColPriceAdded, snapshotText(summary.Added), snapshotFrom(summary.Added))
	prices.add(msg.ColPriceRenewed, snapshotText(summary.LastRenewal), snapshotFrom(summary.LastRenewal))
	prices.write(b)

	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionHistory)
	if len(history) == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", t.NoHistory)
		return
	}
	tab := newTable(t.ColDate, t.ColEvent, t.ColKind, t.ColPrice, t.ColFrom)
	for i := len(history) - 1; i >= 0; i-- {
		p := history[i]
		tab.add(mono(date(&p.At)), priceEvent(p), priceKind(p.Kind), mono(Text(Money(p.Amount, p.Currency))+vatNote(p.VAT)), provenance(p.Source))
	}
	tab.write(b)
}

func snapshotFrom(s *model.PriceSnapshot) string {
	if s == nil {
		return "–"
	}
	return provenance(s.Source)
}

func priceKind(k model.PriceKind) string {
	if text, ok := msg.Detail.PriceKinds[string(k)]; ok {
		return text
	}
	return Text(string(k))
}

func priceEvent(p model.PriceSnapshot) string {
	t := msg.Detail
	switch p.Event {
	case model.PriceAdded:
		return t.EventAdded
	case model.PriceChanged:
		return t.EventChanged
	case model.PriceRenewed:
		if p.Expires != nil {
			return fmt.Sprintf(t.EventRenewedUntil, mono(date(p.Expires)))
		}
		return t.EventRenewed
	}
	return Text(string(p.Event))
}

// writeContacts zeigt Halter, Admin- und Tech-Kontakt aus dem Kontakt-Cache.
// Was die Registry nicht nennt, heißt "not published"; was sie als
// geschwärzt kennzeichnet oder ohne Inhalt nennt, heißt "redacted".
func writeContacts(b *bytes.Buffer, name string, rec model.ContactRecord, hasRec bool) {
	t := msg.Detail
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionContacts)
	ending := tld(name)
	if text, ok := t.ContactsRegistry[ending]; ok {
		fmt.Fprintf(b, "<p class=\"dh-note\">%s</p>\n\n", text)
		return
	}
	switch {
	case !hasRec:
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", t.ContactsNotChecked)
		return
	case rec.NoService:
		fmt.Fprintf(b, "<p class=\"dh-note\">"+t.ContactsNoService+"</p>\n\n", Text(DisplayName(ending)))
		return
	case rec.NotFound:
		fmt.Fprintf(b, "<p class=\"dh-note\">%s</p>\n\n", t.ContactsNotFound)
		return
	case rec.LastSuccess == nil:
		fmt.Fprintf(b, "<p class=\"dh-note\">"+t.ContactsFailed+"</p>\n\n", Text(rec.Error))
		return
	}

	tab := newTable(t.ColRole, t.ColContact)
	published := 0
	for _, role := range model.ContactRoles {
		c, ok := rec.ContactFor(role)
		if ok && c.Visible() {
			published++
		}
		tab.add(t.Roles[role], contactCell(c, ok))
	}
	tab.write(b)
	if published == 0 {
		fmt.Fprintf(b, "<p class=\"dh-note\">%s</p>\n\n", t.ContactsNoneShown)
	}
	meta := fmt.Sprintf(t.ContactsFrom, mono(Text(rec.Server)), mono(dateTime(rec.LastSuccess)))
	if rec.Error != "" {
		meta += " " + fmt.Sprintf(t.ContactsLastFailed, Text(rec.Error))
	}
	fmt.Fprintf(b, "<p class=\"dh-hint\">%s %s</p>\n\n", meta, t.ContactsPrivacy)
}

// contactCell ist der Inhalt einer Zeile der Kontakttabelle.
func contactCell(c model.Contact, found bool) string {
	t := msg.Detail
	switch {
	case !found:
		return "<span class=\"dh-muted\">" + t.NotPublished + "</span>"
	case !c.Visible():
		return "<span class=\"dh-muted\">" + t.Redacted + "</span>"
	}
	var parts []string
	add := func(field, value string) {
		if value != "" {
			parts = append(parts, "<span class=\"dh-muted\">"+t.ContactFields[field]+"</span> "+Text(value))
		}
	}
	add(model.ContactName, c.Name)
	add(model.ContactOrganization, c.Organization)
	add(model.ContactEmail, c.Email)
	add(model.ContactPhone, c.Phone)
	add(model.ContactAddress, c.Address)
	add(model.ContactCountry, c.Country)
	var hidden []string
	for _, f := range model.ContactFields {
		if slices.Contains(c.Redacted, f) {
			hidden = append(hidden, t.ContactFields[f])
		}
	}
	if len(hidden) > 0 {
		parts = append(parts, "<span class=\"dh-muted\">"+fmt.Sprintf(t.RedactedFields, strings.Join(hidden, ", "))+"</span>")
	}
	return strings.Join(parts, "<br>")
}

// checkTool ist ein externer Dienst, der eine Domain prüft. URL bekommt den
// Namen schon für eine URL maskiert.
type checkTool struct {
	label string
	url   func(name string) string
}

var checkTools = []checkTool{
	{"SSL Labs", func(n string) string { return "https://www.ssllabs.com/ssltest/analyze.html?d=" + url.QueryEscape(n) }},
	{"VirusTotal", func(n string) string { return "https://www.virustotal.com/gui/domain/" + url.PathEscape(n) }},
	{"Shodan", func(n string) string { return "https://www.shodan.io/domain/" + url.PathEscape(n) }},
	{"PageSpeed Insights", func(n string) string {
		return "https://pagespeed.web.dev/analysis?url=" + url.QueryEscape("https://"+n+"/")
	}},
}

// writeCheckTools verlinkt externe Prüfdienste. Es sind einfache Links;
// DomainHaven ruft die Dienste nicht selbst auf. name ist durch DomainPage
// geprüft und enthält nur Buchstaben, Ziffern, Punkt und Bindestrich.
func writeCheckTools(b *bytes.Buffer, name string) {
	t := msg.Detail
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n\n", t.SectionTools)
	fmt.Fprintf(b, "<p class=\"dh-hint\">%s</p>\n\n", t.ToolsLead)
	b.WriteString("<ul class=\"dh-tools\">")
	for _, tool := range checkTools {
		fmt.Fprintf(b, "<li><a href=\"%s\" rel=\"noopener noreferrer\">%s</a> <span class=\"dh-muted\">%s</span></li>",
			tool.url(name), tool.label, t.Tools[tool.label])
	}
	b.WriteString("</ul>\n")
}

// detailTable ist eine HTML-Tabelle der Detailseite. Anders als die
// Markdown-Tabellen trägt sie eine Klasse, damit sie auf Handybreite als
// gestapelte Zeilen erscheint, und jede Zelle ab der zweiten ihren
// Spaltennamen in data-label. Die Zellen sind schon maskiert.
type detailTable struct {
	head []string
	rows [][]string
}

func newTable(head ...string) *detailTable { return &detailTable{head: head} }

// unlabelled sind Spalten, deren Name auf Handybreite nichts erklärt: der
// Wert selbst steht schon unter seiner Beschriftung.
func unlabelled(head string) bool {
	t := msg.Detail
	return head == t.ColValue || head == t.ColMeaning || head == t.ColContact
}

func (t *detailTable) add(cells ...string) { t.rows = append(t.rows, cells) }

func (t *detailTable) write(b *bytes.Buffer) {
	b.WriteString("<table class=\"dh-detail-table\">\n<thead><tr>")
	for _, h := range t.head {
		fmt.Fprintf(b, "<th>%s</th>", h)
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for _, row := range t.rows {
		b.WriteString("<tr>")
		for i, cell := range row {
			if i == 0 || i >= len(t.head) || unlabelled(t.head[i]) {
				fmt.Fprintf(b, "<td>%s</td>", cell)
				continue
			}
			fmt.Fprintf(b, "<td data-label=\"%s\">%s</td>", t.head[i], cell)
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody>\n</table>\n\n")
}
