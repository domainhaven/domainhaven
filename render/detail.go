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
func addDetailPages(pages map[string][]byte, ds model.Dataset, contacts map[string]model.ContactRecord) {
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
		pages[page] = detailPage(name, byName[name], ds, rec, hasRec)
	}
}

func detailPage(name string, records []model.Domain, ds model.Dataset, rec model.ContactRecord, hasRec bool) []byte {
	t := msg.Detail
	display := DisplayName(name)
	var b bytes.Buffer
	writeCommand(&b, Text(display), "domainhaven domain "+Text(name))

	archivedAt, archived := archivedSince(records)
	if archived {
		note := t.ArchivedNote
		if allLost(records) {
			note = t.LostNote
		}
		fmt.Fprintf(&b, "<p class=\"dh-note dh-archived dh-prose\">"+note+"</p>\n\n", mono(dateTime(archivedAt)))
	}

	var missing []string
	for i, d := range records {
		if len(records) > 1 {
			fmt.Fprintf(&b, "<h2 class=\"dh-domain-heading\">"+t.RecordHeading+"</h2>\n\n", i+1, accountLabel(d.Account, ds.Accounts))
		}
		writeState(&b, d, ds.Accounts)
		writeRegistration(&b, d, rec, hasRec, &missing)
		// Bei mehreren Datensätzen gehört die Zeile zum Datensatz
		if len(records) > 1 {
			writeMissing(&b, missing)
			missing = nil
		}
	}
	writeNameservers(&b, records, rec, hasRec, &missing)
	writePrices(&b, records, ds.Prices[name], &missing)
	writeMissing(&b, missing)
	writeHistory(&b, ds, name)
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

// allLost meldet, ob der Sync alle Datensätze archiviert hat, weil ihr
// Konto sie nicht mehr nannte (LostAt).
func allLost(records []model.Domain) bool {
	for _, d := range records {
		if d.LostAt == nil {
			return false
		}
	}
	return len(records) > 0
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
	texts := t.Archive
	texts.Done = t.ArchiveDone
	if archived {
		texts.Done = t.RestoreDone
	}
	data, err := json.Marshal(archiveData{Domain: name, Archived: archived, Texts: texts})
	if err != nil {
		// Feste Strings und ein geprüfter Name; Marshal kann hier nicht scheitern
		panic(err)
	}
	var body bytes.Buffer
	fmt.Fprintf(&body, "<p class=\"dh-hint dh-prose\">%s</p>\n\n", t.ArchiveLead)
	fmt.Fprintf(&body, "<div class=\"dh-archive\" data-dh-archive=\"%s\"></div>\n", Text(string(data)))
	// Bei einer archivierten Domain ist das Wiederherstellen die Handlung
	hint := t.HintArchive
	if archived {
		hint = t.HintRestore
	}
	writeSection(b, t.SectionArchive, hint, archived, &body)
}

// writeSection schreibt einen nachrangigen Abschnitt eingeklappt: Überschrift
// und eine Zeile, was darin steht. open bleibt er, wenn er Handlung braucht.
// Ohne Leerzeilen, damit Showdown den Block als HTML durchlässt.
func writeSection(b *bytes.Buffer, title, hint string, open bool, body *bytes.Buffer) {
	attr := ""
	if open {
		attr = " open"
	}
	content := body.String()
	for strings.Contains(content, "\n\n") {
		content = strings.ReplaceAll(content, "\n\n", "\n")
	}
	fmt.Fprintf(b, "<details class=\"dh-collapsed dh-section\"%s>\n<summary><h2 class=\"dh-label\">%s</h2> <span class=\"dh-section-hint\">%s</span></summary>\n%s</details>\n\n",
		attr, title, hint, content)
}

func counted(n int, one, other string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(other, n)
}

// writeState schreibt die Zusammenfassung eines Datensatzes unter dem Namen:
// Ablauf, Sperre, Auto-Renew, Konto und, wenn etwas einen Blick braucht, den
// nächsten Schritt. Der Befund ist derselbe wie auf der Übersicht.
//
// Ob eine Domain abgelaufen oder bald fällig ist, hängt vom Datum ab und
// steht deshalb nicht fest in der Seite: Sie enthält den nächsten Schritt
// für jeden der drei Fälle (stateWhen), und days.js zeigt den, der heute
// gilt, mit seiner Farbe. Bis das Skript läuft, gilt der Fall ohne Frist.
func writeState(b *bytes.Buffer, d model.Domain, accounts []model.AccountStatus) {
	t := msg.Detail
	var facts bytes.Buffer
	fact := func(label, value string) {
		fmt.Fprintf(&facts, "<div><dt>%s</dt><dd>%s</dd></div>", label, value)
	}

	expires, expiresFrom := d.ExpiryDate()
	expiry := daysLeft(d)
	if expires != nil {
		// Die Tage setzt days.js hinter das Datum
		expiry = mono(date(expires)) + sourceMark(d.Source, expiresFrom) + "<span data-dh-left" + untilAttr(d, expires) + "></span>"
	}
	fact(msg.ColExpires, expiry)
	if d.Locked != nil {
		fact(msg.ColLock, lockText(d.Locked))
	}
	if d.AutoRenew != nil {
		fact(msg.ColAutoRenew, yesNo(d.AutoRenew))
	}
	if d.Account != "" {
		fact(msg.ColAccount, accountRef(d.Account, accounts))
	}

	// Eine archivierte Domain braucht keinen Blick
	var steps bytes.Buffer
	class, attr := "dh-row dh-state", ""
	if !d.Archived() {
		if transferInProgress(d) {
			fact(t.RowTransfer, mark("problem", "✕", msg.TagTransfer))
		}
		step := func(row overviewRow, when string) {
			if row.finding == findingNone {
				return
			}
			role, _, next := attention(row, accounts)
			marker := " data-dh-when=\"" + when + "\" data-dh-role=\"" + role + "\""
			switch when {
			case "":
				class += " dh-row-" + role
				marker = ""
			case stateLater:
				class += " dh-row-" + role
			default:
				marker += " hidden"
			}
			fmt.Fprintf(&steps, "<p class=\"dh-next dh-prose\"%s><strong>%s</strong> %s</p>", marker, t.NextStep, next)
		}
		if expires == nil {
			step(classifyDeadline(d, model.Deadline{}, false), "")
		} else {
			attr = " data-dh-state"
			for _, when := range stateWhen {
				step(classifyDeadline(d, model.Deadline{Domain: d.Name, Expires: *expires, DaysLeft: when.days}, true), when.name)
			}
		}
	}

	fmt.Fprintf(b, "<div class=\"%s\"%s><dl class=\"dh-facts\">%s</dl>%s</div>\n\n", class, attr, facts.String(), steps.String())
}

// stateLater ist der Fall ohne nahe Frist; er gilt, bis days.js läuft.
const stateLater = "later"

// stateWhen sind die Fälle, zwischen denen days.js nach dem Datum wählt
// (data-dh-when), je mit einer Zahl von Resttagen, die classifyDeadline in
// diesen Fall führt.
var stateWhen = []struct {
	name string
	days int
}{{"expired", -1}, {"soon", 0}, {stateLater, SoonDays + 1}}

// sourceMark kennzeichnet einen Wert, der nicht aus der Hauptquelle des
// Abschnitts (base) stammt.
func sourceMark(base, src model.Source) string {
	if src == "" || src == base {
		return ""
	}
	label := msg.FromRDAP
	if src == model.SourceManual {
		label = msg.Detail.MarkManual
	}
	return " <span class=\"dh-from\">" + label + "</span>"
}

// writeSourceNote nennt die Quelle eines Abschnitts; marked sagt, ob darin
// Werte aus anderer Quelle gekennzeichnet sind.
func writeSourceNote(b *bytes.Buffer, src model.Source, marked bool) {
	t := msg.Detail
	name := provenance(src)
	if name == "" {
		return
	}
	format := t.SourceNote
	if marked {
		format = t.SourceNoteMarked
	}
	fmt.Fprintf(b, "<p class=\"dh-hint dh-prose\">"+format+"</p>\n\n", name)
}

// writeMissing nennt in einer Zeile, wozu nichts bekannt ist, statt leere
// Zeilen und Abschnitte zu zeigen.
func writeMissing(b *bytes.Buffer, missing []string) {
	if len(missing) > 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty dh-prose dh-missing\">"+msg.Detail.Missing+"</p>\n\n", strings.Join(missing, ", "))
	}
}

// writeRegistration schreibt die Daten eines Datensatzes, die nicht schon in
// der Zusammenfassung stehen, die Statuscodes und bei Handeinträgen die
// Notizen. Leere Angaben kommen in missing.
func writeRegistration(b *bytes.Buffer, d model.Domain, rec model.ContactRecord, hasRec bool, missing *[]string) {
	t := msg.Detail
	tab := newTable(t.ColItem, t.ColValue)
	marked := false

	row := func(label, value string, src model.Source) {
		m := sourceMark(d.Source, src)
		marked = marked || m != ""
		tab.add(label, value+m)
	}
	if d.RDAP != nil && d.RDAP.Registrar != "" {
		tab.add(t.RowRegistrarRDAP, Text(d.RDAP.Registrar))
	}

	reg, regFrom := registeredFrom(d)
	if reg != nil {
		row(msg.ColRegistered, mono(date(reg)), regFrom)
	} else {
		*missing = append(*missing, t.MissingRegistered)
	}

	if changed, changedFrom := lastChanged(d, rec, hasRec); changed != nil {
		row(t.RowLastChanged, mono(date(changed)), changedFrom)
	} else {
		*missing = append(*missing, t.MissingChanged)
	}

	// Keine Abrufzeiten: sie änderten die Seite bei jedem Sync. Wann zuletzt
	// abgerufen wurde, steht je Konto auf der Übersicht und bei den
	// Registraren. Der Zeitpunkt eines Handeintrags bleibt fest.
	if d.Source == model.SourceManual && d.FetchedAt != nil {
		tab.add(t.RowEntered, mono(dateTime(d.FetchedAt)))
	}
	if d.Locked == nil {
		*missing = append(*missing, t.MissingLock)
	}
	if d.AutoRenew == nil {
		*missing = append(*missing, t.MissingAutoRenew)
	}

	if len(tab.rows) > 0 {
		var body bytes.Buffer
		tab.write(&body)
		writeSourceNote(&body, d.Source, marked)
		writeSection(b, t.SectionRegistration, tab.labels(), false, &body)
	}

	writeStatusCodes(b, d, missing)
	if d.Source == model.SourceManual {
		if strings.TrimSpace(d.Notes) == "" {
			*missing = append(*missing, t.MissingNotes)
		} else {
			var body bytes.Buffer
			fmt.Fprintf(&body, "<p class=\"dh-notes dh-prose\">%s</p>\n\n", Text(d.Notes))
			writeSection(b, t.SectionNotes, t.HintNotes, false, &body)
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

// provenance nennt die Quelle eines Werts in den Quellenangaben.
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
	return ""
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

func writeStatusCodes(b *bytes.Buffer, d model.Domain, missing *[]string) {
	t := msg.Detail
	status, src := domainStatus(d)
	if src == "" {
		src = d.Source
	}
	codes := statusCodes(status)
	if len(codes) == 0 {
		*missing = append(*missing, t.MissingStatus)
		return
	}
	tab := newTable(t.ColCode, t.ColMeaning)
	for _, c := range codes {
		meaning, ok := StatusExplanation(c)
		if !ok {
			meaning = t.StatusUnknown
		}
		tab.add(mono(Text(c)), meaning)
	}
	var body bytes.Buffer
	tab.write(&body)
	writeSourceNote(&body, src, false)
	// Während eines Transfers erklärt die Tabelle den Befund oben
	writeSection(b, t.SectionStatus, counted(len(codes), t.HintCode, t.HintCodes), !d.Archived() && transferInProgress(d), &body)
}

// writeNameservers zeigt die Nameserver aus RDAP: bei manuellen Domains aus
// ihren RDAP-Daten, sonst aus dem Kontakt-Cache. Die Registrar-APIs liefern
// sie DomainHaven derzeit nicht.
func writeNameservers(b *bytes.Buffer, records []model.Domain, rec model.ContactRecord, hasRec bool, missing *[]string) {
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
	if len(servers) == 0 {
		*missing = append(*missing, t.MissingNameservers)
		return
	}
	tab := newTable(t.ColNameserver)
	for _, s := range servers {
		tab.add(mono(Text(DisplayName(s))))
	}
	var body bytes.Buffer
	tab.write(&body)
	writeSourceNote(&body, model.SourceRDAP, false)
	writeSection(b, t.SectionNameservers, counted(len(servers), t.HintServer, t.HintServers), false, &body)
}

// writePrices zeigt die aktuellen Preise und den Preis bei Aufnahme und
// bei der letzten Verlängerung. Den ganzen Preisverlauf zeigt die
// Zeitleiste (writeHistory) zusammen mit den übrigen Änderungen.
func writePrices(b *bytes.Buffer, records []model.Domain, history []model.PriceSnapshot, missing *[]string) {
	t := msg.Detail
	prices := newTable(t.ColItem, t.ColValue)
	base := records[0].Source
	marked := false
	add := func(label, value string, src model.Source) {
		m := sourceMark(base, src)
		marked = marked || m != ""
		prices.add(label, value+m)
	}
	for _, d := range records {
		for _, p := range d.CurrentPrices() {
			src := model.SourceRegistrar
			if p.Kind == model.PriceRenewal && d.Cost != nil {
				src = model.SourceManual
			}
			add(priceKind(p.Kind), mono(Text(Money(p.Amount, p.Currency))+vatNote(p.VAT)), src)
		}
	}
	summary := model.SummarizePrices(history)
	if s := summary.Added; s != nil {
		add(msg.ColPriceAdded, snapshotText(s), s.Source)
	}
	if s := summary.LastRenewal; s != nil {
		add(msg.ColPriceRenewed, snapshotText(s), s.Source)
	}
	if len(prices.rows) == 0 {
		*missing = append(*missing, t.MissingPrices)
		return
	}
	var body bytes.Buffer
	prices.write(&body)
	writeSourceNote(&body, base, marked)
	writeSection(b, t.SectionPrices, prices.labels(), false, &body)
}

func priceKind(k model.PriceKind) string {
	if text, ok := msg.Detail.PriceKinds[string(k)]; ok {
		return text
	}
	return Text(string(k))
}

// writeContacts zeigt Halter, Admin- und Tech-Kontakt aus dem Kontakt-Cache.
// Was die Registry nicht nennt, heißt "not published"; was sie als
// geschwärzt kennzeichnet oder ohne Inhalt nennt, heißt "redacted".
func writeContacts(b *bytes.Buffer, name string, rec model.ContactRecord, hasRec bool) {
	t := msg.Detail
	ending := tld(name)
	// Diese Texte erklären sich selbst und brauchen keine Überschrift
	if text, ok := t.ContactsRegistry[ending]; ok {
		fmt.Fprintf(b, "<p class=\"dh-empty dh-prose dh-missing\">%s</p>\n\n", text)
		return
	}
	var body bytes.Buffer
	hint := t.HintNoContacts
	defer func() { writeSection(b, t.SectionContacts, hint, false, &body) }()
	switch {
	case !hasRec:
		fmt.Fprintf(&body, "<p class=\"dh-empty dh-prose\">%s</p>\n\n", t.ContactsNotChecked)
		return
	case rec.NoService:
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">"+t.ContactsNoService+"</p>\n\n", Text(DisplayName(ending)))
		return
	case rec.NotFound:
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">%s</p>\n\n", t.ContactsNotFound)
		return
	case rec.LastSuccess == nil:
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">"+t.ContactsFailed+"</p>\n\n", Text(rec.Error))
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
	tab.write(&body)
	hint = strings.ToLower(tab.labels())
	if published == 0 {
		fmt.Fprintf(&body, "<p class=\"dh-note dh-prose\">%s</p>\n\n", t.ContactsNoneShown)
	}
	meta := fmt.Sprintf(t.ContactsFrom, mono(Text(rec.Server)))
	if rec.Error != "" {
		meta += " " + fmt.Sprintf(t.ContactsLastFailed, Text(rec.Error))
	}
	fmt.Fprintf(&body, "<p class=\"dh-hint dh-prose\">%s %s</p>\n\n", meta, t.ContactsPrivacy)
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
	var body bytes.Buffer
	names := make([]string, 0, len(checkTools))
	fmt.Fprintf(&body, "<p class=\"dh-hint dh-prose\">%s</p>\n\n", t.ToolsLead)
	body.WriteString("<ul class=\"dh-tools\">")
	for _, tool := range checkTools {
		names = append(names, tool.label)
		fmt.Fprintf(&body, "<li><a href=\"%s\" rel=\"noopener noreferrer\">%s</a> <span class=\"dh-muted\">%s</span></li>",
			tool.url(name), tool.label, t.Tools[tool.label])
	}
	body.WriteString("</ul>\n")
	writeSection(b, t.SectionTools, strings.Join(names, ", "), false, &body)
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

// labels sind die Beschriftungen der ersten Spalte, für die Zeile eines
// eingeklappten Abschnitts.
func (t *detailTable) labels() string {
	var out []string
	for _, row := range t.rows {
		if !slices.Contains(out, row[0]) {
			out = append(out, row[0])
		}
	}
	return strings.Join(out, ", ")
}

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
