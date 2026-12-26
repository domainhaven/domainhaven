package render

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
)

// Die Seiten sind Markdown mit eingebettetem HTML: Showdown kennt für
// Abschnitte mit Klassen keine Markdown-Syntax. Jeder Wert von außen läuft
// durch Text; Text erzeugt nur Entitäten und nie "<", ">" oder
// Anführungszeichen, deshalb ist er auch in Attributen und HTML-Blöcken sicher.

// writeCommand schreibt die Befehlszeile am Seitenanfang und darunter die
// eine Überschrift der Seite, aus der markdown-pages.js auch den Seitentitel
// nimmt. Die Zeit der letzten Aktualisierung füllt updated.js (updatedPage).
func writeCommand(b *bytes.Buffer, title, command string) {
	fmt.Fprintf(b, "<p class=\"dh-command\" data-dh-days-ui=\"%s\"><span class=\"dh-prompt\" aria-hidden=\"true\">$</span> <span class=\"dh-command-text\">%s</span> <span class=\"dh-visually-hidden\">, </span><span class=\"dh-command-meta\" data-dh-updated></span></p>\n\n",
		daysTexts(), command)
	fmt.Fprintf(b, "<h1>%s</h1>\n\n", title)
}

// Unterseiten der Domains-Ansicht; die aktuelle bekommt aria-current.
func writeDomainViews(b *bytes.Buffer, current string) {
	views := []struct{ page, title string }{
		{PageDomains, msg.ViewAll},
		{PageDeadlines, msg.ViewByExpiry},
		{PageManual, msg.ViewManual},
	}
	fmt.Fprintf(b, "<nav class=\"dh-tabs\" aria-label=\"%s\">", msg.ViewsLabel)
	for _, v := range views {
		attr := ""
		if v.page == current {
			attr = " aria-current=\"page\""
		}
		fmt.Fprintf(b, "<a href=\"?page=%s\"%s>%s</a>", v.page, attr, v.title)
	}
	b.WriteString("</nav>\n\n")
}

// domainsPage zeigt alle Domains, auch die archivierten: domain-list.js
// blendet sie aus, bis der Filter "Show: archived domains" gewählt ist.
// Die Zahl im Satz oben zählt nur die übrigen.
func domainsPage(ds model.Dataset) []byte {
	archived := 0
	for _, d := range ds.Domains {
		if d.Archived() {
			archived++
		}
	}
	var b bytes.Buffer
	writeCommand(&b, msg.DomainsTitle, "domainhaven domains")
	writeDomainViews(&b, PageDomains)
	fmt.Fprintf(&b, "<p class=\"dh-lead\">"+msg.DomainsLead+"</p>\n\n", countDomains(len(ds.Domains)-archived), countAccounts(len(ds.Accounts)))
	writeDisclosure(&b, msg.DomainsAbout, msg.DomainsMore)
	if archived > 0 {
		fmt.Fprintf(&b, "<p class=\"dh-hint\">"+msg.ArchivedHidden+"</p>\n\n", countDomains(archived))
	}
	writeFailures(&b, ds.Accounts, nil)
	if len(ds.Domains) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NoDomainsYet)
	} else {
		writeListControls(&b)
		writeDomainTable(&b, ds.Domains, ds.Accounts, true)
	}
	return b.Bytes()
}

func registrarsPage(ds model.Dataset) []byte {
	var b bytes.Buffer
	writeCommand(&b, msg.RegistrarsTitle, "domainhaven registrars")
	fmt.Fprintf(&b, "<p class=\"dh-lead\">"+msg.RegistrarsLead+"</p>\n\n", countAccounts(len(ds.Accounts)))
	writeDisclosure(&b, msg.RegistrarsAbout, fmt.Sprintf(msg.RegistrarsMore, PageManual))
	writeFailures(&b, ds.Accounts, ds.Domains)
	if len(ds.Accounts) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NoAccounts)
	} else {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", msg.ColAccount, msg.ColAdapter, msg.ColOrigin, msg.ColDomains, msg.ColLastSuccess, msg.ColStatus)
		b.WriteString("|---|---|---|---:|---|---|\n")
		for _, st := range ds.Accounts {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				accountLink(st), mono(Text(st.Adapter)), accountOrigin(st), mono(strconv.Itoa(st.Domains)), mono(dateTime(st.LastSuccess)), accountStatus(st))
		}
	}
	writeAccountsEditor(&b)
	writeWidget(&b)
	return b.Bytes()
}

// writeAccountsEditor schreibt den Abschnitt für die Konten in config.json.
// Liste und Formular baut registrars.js über GET /api/accounts; der
// Abschnitt liefert nur die Texte. Sie werden wie Daten von außen maskiert,
// damit Showdown im Attribut nichts als Markdown liest.
func writeAccountsEditor(b *bytes.Buffer) {
	texts, err := json.Marshal(msg.AccountsUI)
	if err != nil {
		// Die Texte sind feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	fmt.Fprintf(b, "\n<h2 class=\"dh-label\">%s</h2>\n\n", msg.SectionConfigured)
	writeDisclosure(b, msg.ConfiguredAbout, msg.ConfiguredLead)
	fmt.Fprintf(b, "<div class=\"dh-accounts\" data-dh-accounts=\"%s\"></div>\n", Text(string(texts)))
}

func deadlines(ds model.Dataset) []byte {
	sorted := slices.Clone(ds.Domains)
	slices.SortStableFunc(sorted, func(a, b model.Domain) int {
		ea, _ := a.ExpiryDate()
		eb, _ := b.ExpiryDate()
		switch {
		case ea == nil && eb == nil:
			return strings.Compare(a.Name, b.Name)
		case ea == nil:
			return 1
		case eb == nil:
			return -1
		}
		return cmp.Or(ea.Compare(*eb), strings.Compare(a.Name, b.Name))
	})

	var b bytes.Buffer
	writeCommand(&b, msg.DeadlinesTitle, "domainhaven domains --sort expiry")
	writeDomainViews(&b, PageDeadlines)
	writeCalendar(&b)
	fmt.Fprintf(&b, "<p class=\"dh-lead\">"+msg.DeadlinesLead+"</p>\n\n", SoonDays)
	if len(sorted) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NoDomainsYet)
		return b.Bytes()
	}
	writeListControls(&b)
	writeTableHead(&b, []tableColumn{
		{msg.ColExpires, sortExpiry, true, false}, {msg.ColDaysLeft, sortDays, true, true}, {msg.ColDomain, sortName, true, false},
		{msg.ColRegistrar, sortAccount, true, false}, {msg.ColAutoRenew, colRenew, false, false}, {msg.ColSource, colSource, false, false},
	})
	for _, d := range sorted {
		expires, _ := d.ExpiryDate()
		b.WriteString("| " + rowData(d, ds.Accounts))
		fmt.Fprintf(&b, "%s | %s | %s | %s | %s | %s |\n",
			mono(date(expires)), daysLeft(d), domainCell(d), registrarCell(d.Account, ds.Accounts), yesNo(d.AutoRenew), sourceText(d))
	}
	return b.Bytes()
}

// writeCalendar schreibt den Abschnitt mit dem Link zum Kalender-Abo. Den
// Link selbst holt keys.js über die API, damit er nicht in den
// erzeugten Seiten im Datenverzeichnis steht; die Texte kommen als JSON.
func writeCalendar(b *bytes.Buffer) {
	fmt.Fprintf(b, "\n<h2 class=\"dh-label\" id=\"calendar\">%s</h2>\n\n", msg.SectionCalendar)
	fmt.Fprintf(b, "<p class=\"dh-lead\">%s</p>\n\n", msg.CalendarLead)
	fmt.Fprintf(b, "<div class=\"dh-keylink\" data-dh-calendar=\"%s\"></div>\n", Text(string(mustJSON(msg.Calendar))))
	writeDisclosure(b, msg.CalendarAbout, msg.CalendarMore)
	b.WriteString("\n")
}

// mustJSON kodiert feste Texte für ein data-Attribut.
func mustJSON(v keyLinkUI) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		// Feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	return data
}

func accountPage(ds model.Dataset, st model.AccountStatus) []byte {
	var b bytes.Buffer
	writeCommand(&b, Text(accountName(st)), "domainhaven registrars &#34;"+Text(accountName(st))+"&#34;")
	switch {
	case st.NotConfigured:
		fmt.Fprintf(&b, "<p class=\"dh-alert dh-alert-problem\">"+msg.AccountNotConfigured+"</p>\n\n", PageRegistrars)
	case st.Error != "":
		fmt.Fprintf(&b, "<p class=\"dh-alert dh-alert-problem\">"+msg.AccountFailed+"</p>\n\n", Text(st.Error))
	}
	b.WriteString("| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColAccountID, mono(Text(st.ID)))
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColAdapter, mono(Text(st.Adapter)))
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColOrigin, accountOrigin(st))
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColLastAttempt, mono(dateTime(&st.LastAttempt)))
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColLastSuccess, mono(dateTime(st.LastSuccess)))
	fmt.Fprintf(&b, "| %s | %s |\n", msg.ColStatus, accountStatus(st))
	fmt.Fprintf(&b, "| %s | %s |\n\n", msg.ColDomains, mono(strconv.Itoa(st.Domains)))

	var own []model.Domain
	archived := 0
	for _, d := range ds.Domains {
		if d.Account != st.ID || d.Source != model.SourceRegistrar {
			continue
		}
		if d.Archived() {
			archived++
			continue
		}
		own = append(own, d)
	}
	fmt.Fprintf(&b, "<h2 class=\"dh-label\">// %s</h2>\n\n", strings.ToLower(msg.ColDomains))
	if len(own) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NoAccountDomain)
	} else {
		writeDomainTable(&b, own, ds.Accounts, false)
		writeNarrowDomains(&b, own)
	}
	if archived > 0 {
		fmt.Fprintf(&b, "\n<p class=\"dh-hint\">"+msg.AccountArchived+"</p>\n", countDomains(archived), PageDomains)
	}
	fmt.Fprintf(&b, "\n<p class=\"dh-more\">"+msg.BackToAccounts+"</p>\n", PageRegistrars)
	return b.Bytes()
}

func writeDomainTable(b *bytes.Buffer, domains []model.Domain, accounts []model.AccountStatus, withAccount bool) {
	cols := []tableColumn{{msg.ColDomain, sortName, true, false}}
	if withAccount {
		cols = append(cols, tableColumn{msg.ColRegistrar, sortAccount, true, false})
	}
	cols = append(cols, tableColumn{msg.ColExpires, sortExpiry, true, false}, tableColumn{msg.ColDaysLeft, sortDays, true, true},
		tableColumn{msg.ColAttention, colAttention, false, false}, tableColumn{msg.ColRenewal, sortPrice, true, true})
	writeTableHead(b, cols)
	for _, d := range domains {
		b.WriteString("| " + rowData(d, accounts))
		b.WriteString(domainCell(d) + " | ")
		if withAccount {
			b.WriteString(registrarCell(d.Account, accounts) + " | ")
		}
		expires, expiresFrom := d.ExpiryDate()
		fmt.Fprintf(b, "%s%s | %s | %s | %s |\n",
			mono(date(expires)), filledMark(expires != nil, expiresFrom), daysLeft(d), attentionCell(d), mono(renewalCost(d)))
	}
}

func manualPage(ds model.Dataset) []byte {
	var manual []model.Domain
	for _, d := range ds.Domains {
		if d.Source == model.SourceManual {
			manual = append(manual, d)
		}
	}
	var b bytes.Buffer
	writeCommand(&b, msg.ManualTitle, "domainhaven domains --manual")
	writeDomainViews(&b, PageManual)
	fmt.Fprintf(&b, "<p class=\"dh-lead\">"+msg.ManualLead+"</p>\n\n", PageAddDomain)
	writeDisclosure(&b, msg.ManualAbout, msg.ManualMore)
	if len(manual) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NoManualDomains)
		return b.Bytes()
	}
	fmt.Fprintf(&b, "<p>"+msg.ManualCount+"</p>\n\n", msg.Count(len(manual), msg.ManualDomain, msg.ManualDomains))
	b.WriteString("<ul class=\"dh-rows\">\n")
	for _, d := range manual {
		writeManualRow(&b, d, ds)
	}
	b.WriteString("</ul>\n")
	return b.Bytes()
}

// writeManualRow ist eine Zeile je Domain; alle weiteren Werte liegen
// eingeklappt darunter.
func writeManualRow(b *bytes.Buffer, d model.Domain, ds model.Dataset) {
	display := DisplayName(d.Name)
	name := Text(display)
	if display != d.Name {
		name += " (" + Text(d.Name) + ")"
	}
	if page, ok := DomainPage(d.Name); ok {
		name = fmt.Sprintf("<a href=\"?page=%s\">%s</a>", page, name)
	}
	expires, src := d.ExpiryDate()
	suffix := ""
	if expires != nil {
		suffix = expirySource(src)
	}
	fmt.Fprintf(b, "<li class=\"dh-row\" data-dh-days-row><div class=\"dh-row-line\"><span class=\"dh-domain\">%s</span> <span>%s</span> <span>%s%s</span> %s <span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s</span></div>\n",
		name, accountRef(d.Account, ds.Accounts), mono(date(expires)), suffix, daysLeft(d), rdapResult(d.RDAP))
	fmt.Fprintf(b, "<details class=\"dh-collapsed\"><summary>%s</summary>\n<table class=\"dh-detail-table\"><tbody>\n", msg.ShowDetails)
	row := func(label, value string) {
		fmt.Fprintf(b, "<tr><th scope=\"row\">%s</th><td>%s</td></tr>\n", label, value)
	}
	row(msg.ColRenewal, mono(renewalCost(d)))
	summary := model.SummarizePrices(ds.Prices[d.Name])
	row(msg.ColPriceAdded, snapshotText(summary.Added))
	row(msg.ColPriceRenewed, snapshotText(summary.LastRenewal))
	row(msg.ColNotes, Text(d.Notes))
	writeRDAPRows(row, d.RDAP)
	b.WriteString("</tbody></table>\n</details></li>\n")
}

// rdapResult ist der Stand der RDAP-Abfrage in wenigen Worten.
func rdapResult(info *model.RDAPInfo) string {
	switch {
	case info == nil:
		return "RDAP " + msg.RDAPNotChecked
	case info.Error != "":
		return "RDAP: " + Text(info.Error)
	}
	return "RDAP " + mono(date(&info.CheckedAt))
}

func writeRDAPRows(row func(label, value string), info *model.RDAPInfo) {
	if info == nil {
		row("RDAP", msg.RDAPNotChecked)
		return
	}
	if info.LastSuccess != nil {
		row(msg.ColRegistrarRDAP, Text(info.Registrar))
		row(msg.ColRegisteredRDAP, mono(date(info.Registered)))
		row(msg.ColChangedRDAP, mono(date(info.LastChanged)))
		row(msg.ColStatusRDAP, mono(Text(strings.Join(info.Status, ", "))))
		row(msg.ColNameserversRDAP, mono(Text(strings.Join(info.Nameservers, ", "))))
		row(msg.ColRDAPServer, mono(Text(info.Server)))
	}
	row(msg.ColRDAPChecked, mono(dateTime(&info.CheckedAt)))
	if info.Error != "" {
		row(msg.ColRDAPResult, Text(info.Error))
		if info.LastSuccess != nil {
			row(msg.ColRDAPLastSuccess, mono(dateTime(info.LastSuccess)))
		}
	}
}

// writeNarrowDomains ist die Liste der Kontoseite für schmale Bildschirme;
// app.css zeigt dort sie statt der Tabelle.
func writeNarrowDomains(b *bytes.Buffer, domains []model.Domain) {
	b.WriteString("\n<ul class=\"dh-rows dh-narrow-rows\">\n")
	for _, d := range domains {
		fmt.Fprintf(b, "<li class=\"dh-row\" data-dh-days-row><div class=\"dh-row-line\"><span class=\"dh-domain\">%s</span> %s</div></li>\n", domainCell(d), daysLeft(d))
	}
	b.WriteString("</ul>\n")
}

// writeDisclosure klappt eine längere Erklärung ein; body ist HTML.
func writeDisclosure(b *bytes.Buffer, summary, body string) {
	fmt.Fprintf(b, "<details class=\"dh-collapsed dh-about\"><summary>%s</summary><p>%s</p></details>\n\n", summary, body)
}

// writeFailures schreibt je fehlgeschlagenem Konto einen Hinweis; mit domains
// folgt einem nicht mehr konfigurierten der Knopf zum Archivieren.
func writeFailures(b *bytes.Buffer, accounts []model.AccountStatus, domains []model.Domain) {
	for _, st := range accounts {
		text := msg.SyncFailedFor
		if st.NotConfigured {
			text = msg.NotConfiguredFor
		}
		if st.Error != "" {
			fmt.Fprintf(b, "<p class=\"dh-alert dh-alert-problem\">"+text+"</p>\n\n",
				Text(accountName(st)), accountAnchor(st, msg.AccountDetails))
			writeArchiveAccount(b, st, domains)
			b.WriteString("\n")
		}
	}
}

// DisplayName zeigt einen Namen in Unicode, soweit domainname die Zeichen
// zulässt; sonst bleibt er in Punycode.
func DisplayName(ascii string) string { return domainname.ToUnicode(ascii) }

// domainStatus ist der Status vom Registrar oder, wenn er fehlt, aus RDAP,
// mit der Quelle eines ergänzten Werts.
func domainStatus(d model.Domain) (string, model.Source) {
	if d.Status == "" && d.RDAP != nil && len(d.RDAP.Status) > 0 {
		return strings.Join(d.RDAP.Status, ", "), model.SourceRDAP
	}
	return d.Status, d.FilledBy(model.FieldStatus)
}

// filledMark kennzeichnet einen vorhandenen Wert, den nicht der Registrar
// geliefert hat; die Erklärung steht im Tooltip.
func filledMark(present bool, src model.Source) string {
	if !present || src != model.SourceRDAP {
		return ""
	}
	return " <span class=\"dh-from\" title=\"" + msg.FromRDAPTitle + "\">" + msg.FromRDAP + "</span>"
}

// sourceText sagt, woher die Daten einer Zeile stammen.
func sourceText(d model.Domain) string {
	switch d.Source {
	case model.SourceRegistrar:
		return msg.SourceAPI
	case model.SourceManual:
		if d.RDAP != nil && d.RDAP.LastSuccess != nil {
			return msg.SourceManualRDAP
		}
		return msg.SourceManual
	}
	return Text(string(d.Source))
}

func expirySource(src model.Source) string {
	switch src {
	case model.SourceRDAP:
		return msg.ExpiryFromRDAP
	case model.SourceManual:
		return msg.ExpiryByHand
	case model.SourceRegistrar:
		return msg.ExpiryFromAPI
	}
	return ""
}

// Count liefert "1 domain" oder "n domains" für englische Nomen mit -s im
// Plural. Für die Kommandozeile; die Seiten nutzen msg.Count.
func Count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func countDomains(n int) string  { return msg.Count(n, msg.Domain, msg.Domains) }
func countDays(n int) string     { return msg.Count(n, msg.Day, msg.Days) }
func countAccounts(n int) string { return msg.Count(n, msg.RegistrarAccount, msg.RegistrarAccnts) }

func accountName(st model.AccountStatus) string {
	return model.RegistrarAccount{ID: st.ID, Label: st.Label}.Name()
}

// accountLink ist HTML statt Markdown, damit der Link auch in den
// HTML-Abschnitten funktioniert.
func accountLink(st model.AccountStatus) string {
	return accountAnchor(st, Text(accountName(st)))
}

// accountAnchor verlinkt label (schon maskiert) auf die Kontoseite, wenn die
// ID als Seitenname taugt.
func accountAnchor(st model.AccountStatus, label string) string {
	if !accountID.MatchString(st.ID) {
		return label
	}
	return fmt.Sprintf("<a href=\"?page=%s\">%s</a>", AccountPage(st.ID), label)
}

// accountRef verlinkt das Konto eines Datensatzes, wenn es bekannt ist.
func accountRef(id string, accounts []model.AccountStatus) string {
	if id == "" {
		return "–"
	}
	if st, ok := findAccount(id, accounts); ok {
		return accountLink(st)
	}
	return Text(id)
}

// accountLabel ist der Name des Kontos ohne Link, für Hinweistexte.
func accountLabel(id string, accounts []model.AccountStatus) string {
	if st, ok := findAccount(id, accounts); ok {
		return Text(accountName(st))
	}
	return Text(id)
}

func findAccount(id string, accounts []model.AccountStatus) (model.AccountStatus, bool) {
	for _, st := range accounts {
		if st.ID == id {
			return st, true
		}
	}
	return model.AccountStatus{}, false
}

// accountOrigin sagt, ob das Konto aus config.json stammt oder erkannt wurde.
// Daten älterer Versionen haben keine Herkunft; sie kamen aus config.json.
func accountOrigin(st model.AccountStatus) string {
	if st.Origin == model.OriginDetected {
		return msg.OriginDetected
	}
	return msg.OriginConfig
}

func accountStatus(st model.AccountStatus) string {
	if st.NotConfigured {
		return mark("problem", "✕", msg.TagNotConfigured)
	}
	if st.Error != "" {
		return mark("problem", "✕", msg.Failed)
	}
	return msg.OK
}

func date(t *time.Time) string {
	if t == nil {
		return "–"
	}
	return t.UTC().Format(msg.DateLayout)
}

func dateTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "–"
	}
	return t.UTC().Format(msg.DateTimeLayout)
}

// daysLeft ist die Stelle der verbleibenden Tage. Die Seite nennt nur den
// Zeitpunkt des Ablaufs (data-dh-until); Tage, Gruppe und Marke setzt
// days.js im Browser ein, in denselben Gruppen wie das Dashboard
// (ImminentDays, ComingDays). So ändert sich die Seite nicht mit dem Datum
// und wird nicht täglich neu geschrieben. Bis das Skript läuft, steht das
// Ablaufdatum da. Eine archivierte Domain bekommt die Tage ohne Marke
// (data-dh-plain).
func daysLeft(d model.Domain) string {
	expires, _ := d.ExpiryDate()
	if expires == nil {
		return "<span class=\"dh-days dh-days-unknown\">" + msg.DaysUnknown + "</span>"
	}
	return "<span class=\"dh-days\"" + untilAttr(d, expires) + ">" + date(expires) + "</span>"
}

// untilAttr ist der Ablauf als Zeitpunkt für days.js, sekundengenau wie in
// model.DeadlineFor.
func untilAttr(d model.Domain, expires *time.Time) string {
	attr := " data-dh-until=\"" + Text(expires.UTC().Format(time.RFC3339)) + "\""
	if d.Archived() {
		attr += " data-dh-plain"
	}
	return attr
}

// daysUI sind Texte und Grenzen für days.js, als JSON in der Befehlszeile
// jeder Seite.
type daysUI struct {
	One        string `json:"one"`     // "1 day"
	Other      string `json:"other"`   // {n}: Anzahl
	Expired    string `json:"expired"` // {days}: Anzahl Tage, z. B. "8 days"
	Soon       string `json:"soon"`    // {days}
	Left       string `json:"left"`    // {days}
	SoonDays   int    `json:"soonDays"`
	ComingDays int    `json:"comingDays"`
}

// daysTexts ist daysUI als Wert eines Attributs; die Texte sind fest.
var daysTexts = sync.OnceValue(func() string {
	data, err := json.Marshal(daysUI{
		One: countDays(1), Other: "{n} " + msg.Days,
		Expired: fmt.Sprintf(msg.Expired, "{days}"), Soon: fmt.Sprintf(msg.Soon, "{days}"), Left: fmt.Sprintf(msg.DaysLeft, "{days}"),
		SoonDays: ImminentDays, ComingDays: ComingDays,
	})
	if err != nil {
		// Feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	return Text(string(data))
})

func lockText(v *bool) string {
	switch {
	case v == nil:
		return "–"
	case *v:
		return msg.Locked
	}
	return mark("problem", "✕", msg.Unlocked)
}

func yesNo(v *bool) string {
	switch {
	case v == nil:
		return "–"
	case *v:
		return msg.Yes
	}
	return msg.No
}

// renewalCost ist der aktuelle Verlängerungspreis, von Hand eingetragen
// oder von der Registrar-API.
func renewalCost(d model.Domain) string {
	p, ok := d.RenewalPrice()
	if !ok {
		return "–"
	}
	return Text(Money(p.Amount, p.Currency)) + vatNote(p.VAT)
}

// vatNote markiert Nettopreise; brutto ist der Standard und bleibt ohne Zusatz.
func vatNote(v model.VAT) string {
	if v == model.VATExcluded {
		return msg.ExclVAT
	}
	return ""
}

// snapshotText ist ein Eintrag aus dem Preisverlauf mit Datum.
func snapshotText(s *model.PriceSnapshot) string {
	if s == nil {
		return "–"
	}
	price := mono(Text(Money(s.Amount, s.Currency)) + vatNote(s.VAT))
	if s.At.IsZero() {
		return price
	}
	return fmt.Sprintf(msg.PriceOn, price, mono(date(&s.At)))
}

func domainCell(d model.Domain) string {
	if d.Archived() {
		return domainLinkTLD(d.Name) + " <span class=\"dh-muted\">" + msg.ArchivedTag + "</span>"
	}
	return domainLinkTLD(d.Name)
}

// mono setzt Daten (Domains, Daten, Zahlen, Codes) in Monospace; s muss
// schon maskiert sein.
func mono(s string) string {
	if s == "–" {
		return s
	}
	return "<span class=\"dh-mono\">" + s + "</span>"
}

// Vor dh-row-meta und dh-command-meta steht ein unsichtbares Komma: die
// Zeilen sind Flex-Container, und Chromium lässt den Leerraum zwischen
// Flex-Elementen aus dem Barrierefreiheitsbaum weg; NVDA las sonst
// "statusupdated" und "ago20 Nov" (#142).

// mark ist eine Statusmarke mit Zeichen und Wort, damit der Status nicht
// nur an der Farbe hängt. role ist soon, problem oder tip.
func mark(role, glyph, text string) string {
	return fmt.Sprintf("<span class=\"dh-mark dh-mark-%s\"><span aria-hidden=\"true\">%s</span> %s</span>", role, glyph, text)
}

// Pages erzeugt alle Seiten, Schlüssel ist der Seitenname ohne .md.
func Pages(ds model.Dataset, now time.Time) map[string][]byte {
	return PagesWithContacts(ds, nil, now)
}

// PagesWithContacts erzeugt alle Seiten mit den Kontakten und Nameservern
// aus dem Kontakt-Cache auf den Detailseiten; contacts darf nil sein.
func PagesWithContacts(ds model.Dataset, contacts map[string]model.ContactRecord, now time.Time) map[string][]byte {
	active := ActiveDataset(ds)
	pages := map[string][]byte{
		PageOverview:   overview(active, now),
		PageDomains:    domainsPage(ds),
		PageRegistrars: registrarsPage(ds),
		PageDeadlines:  deadlines(active),
		PageManual:     manualPage(active),
		PageStats:      statsPage(active, now),
	}
	for _, st := range ds.Accounts {
		if accountID.MatchString(st.ID) {
			pages[AccountPage(st.ID)] = accountPage(ds, st)
		}
	}
	addDetailPages(pages, ds, contacts)
	return pages
}

// ActiveDataset ist ds ohne archivierte Domains, für Übersicht, Fristen und
// Statistik und künftige Erinnerungen. Preis- und Änderungsverlauf eines
// Namens, dessen Datensätze alle archiviert sind, fehlen ebenfalls; der
// Verlauf von Domains, die nicht mehr im Bestand stehen, bleibt wie bisher.
func ActiveDataset(ds model.Dataset) model.Dataset {
	archived := map[string]bool{}
	for _, d := range ds.Domains {
		if d.Archived() {
			archived[d.Name] = true
		}
	}
	if len(archived) == 0 {
		return ds
	}
	out := ds
	out.Domains = make([]model.Domain, 0, len(ds.Domains))
	for _, d := range ds.Domains {
		if !d.Archived() {
			out.Domains = append(out.Domains, d)
			delete(archived, d.Name)
		}
	}
	if ds.Prices != nil {
		out.Prices = make(map[string][]model.PriceSnapshot, len(ds.Prices))
		for name, history := range ds.Prices {
			if !archived[name] {
				out.Prices[name] = history
			}
		}
	}
	if ds.Changes != nil {
		out.Changes = make(map[string][]model.Change, len(ds.Changes))
		for name, history := range ds.Changes {
			if !archived[name] {
				out.Changes[name] = history
			}
		}
	}
	return out
}

// AccountPage ist der Seitenname eines Kontos.
func AccountPage(id string) string { return accountPagePrefix + id }

// archiveAccountData ist der Inhalt von data-dh-archive-account; archive.js
// baut daraus den Knopf. Die Texte nennen Anzahl und Konto schon.
type archiveAccountData struct {
	Account string           `json:"account"`
	Texts   archiveAccountUI `json:"texts"`
}

// writeArchiveAccount schreibt für ein nicht mehr konfiguriertes Konto die
// Stelle des Knopfs, solange es noch aktive Domains unter domains hat.
func writeArchiveAccount(b *bytes.Buffer, st model.AccountStatus, domains []model.Domain) {
	n := 0
	for _, d := range domains {
		if d.Source == model.SourceRegistrar && d.Account == st.ID && !d.Archived() {
			n++
		}
	}
	if !st.NotConfigured || n == 0 {
		return
	}
	t := msg.Detail.Archive
	data, err := json.Marshal(archiveAccountData{Account: st.ID, Texts: archiveAccountUI{
		Button:      fmt.Sprintf(msg.ArchiveAccount, countDomains(n)),
		Label:       fmt.Sprintf(msg.ArchiveAccountLabel, countDomains(n), accountName(st)),
		Confirm:     fmt.Sprintf(msg.ArchiveAccountConfirm, countDomains(n), accountName(st)),
		Done:        fmt.Sprintf(msg.ArchiveAccountDone, countDomains(n)),
		Saving:      t.Saving,
		Unreachable: t.Unreachable,
		Failed:      t.Failed,
	}})
	if err != nil {
		// Nur Strings; Marshal kann nicht scheitern
		panic(err)
	}
	fmt.Fprintf(b, "<div class=\"dh-archive\" data-dh-archive-account=\"%s\"></div>\n", Text(string(data)))
}
