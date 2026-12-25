package render

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Die Diagramme sind HTML-Listen mit SVG-Balken. Breiten und Höhen stehen
// als SVG-Attribute in der viewBox, Farben kommen über Klassen aus app.css;
// so braucht keine Grafik ein style-Attribut, und Dunkelmodus und
// Handybreite folgen dem Stylesheet. Jede Zahl steht zusätzlich als Text da.

func statsPage(ds model.Dataset, now time.Time) []byte {
	s := computeStats(ds, now)
	var b bytes.Buffer
	writeCommand(&b, msg.StatsTitle, "domainhaven stats")
	if s.Total == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-summary\">"+msg.NoDomains+"</p>\n", PageAddDomain)
		writeWidgetLink(&b)
		return b.Bytes()
	}
	writeStatsSummary(&b, s)
	writeExpiries(&b, s)

	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionByAccount)
	writeCountBars(&b, s.ByAccount, func(key string) string {
		if key == "" {
			return msg.NoAccountKey
		}
		return accountRef(key, ds.Accounts)
	})

	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionByTLD)
	writeCountBars(&b, s.ByTLD, func(key string) string { return "<span class=\"dh-mono\">." + Text(DisplayName(key)) + "</span>" })

	writeCosts(&b, s, ds.Accounts)
	writeRenewals(&b, s)
	writeProtection(&b, s)
	writeRegistered(&b, s)
	writePerDomain(&b, s, ds, now)
	writeWidgetLink(&b)
	return b.Bytes()
}

// WidgetID ist die Sprungmarke des Abschnitts mit dem Schlüssel für
// Dashboards.
const WidgetID = "widget"

// writeWidget schreibt den Abschnitt mit dem Schlüssel für Dashboards. Den
// Schlüssel selbst holt keys.js über die API, damit er nicht in den
// erzeugten Seiten im Datenverzeichnis steht; die Texte kommen als JSON.
func writeWidget(b *bytes.Buffer) {
	fmt.Fprintf(b, "\n<h2 class=\"dh-label\" id=\"%s\">%s</h2>\n\n", WidgetID, msg.SectionWidget)
	fmt.Fprintf(b, "<p class=\"dh-lead\">%s</p>\n\n", msg.WidgetLead)
	fmt.Fprintf(b, "<div class=\"dh-keylink\" data-dh-summary-key=\"%s\"></div>\n", Text(string(mustJSON(msg.SummaryKey))))
	writeDisclosure(b, msg.WidgetAbout, msg.WidgetMore)
}

// writeWidgetLink verweist von der Statistik auf den Schlüssel.
func writeWidgetLink(b *bytes.Buffer) {
	fmt.Fprintf(b, "<p class=\"dh-more\">"+msg.WidgetLink+"</p>\n", PageRegistrars+"#"+WidgetID)
}

// Ein Satz: nur die Zahlen, die Handlung brauchen, sind hervorgehoben.
func writeStatsSummary(b *bytes.Buffer, s stats) {
	b.WriteString("<p class=\"dh-summary\">")
	fmt.Fprintf(b, msg.StatsSummary, countDomains(s.Total), msg.Count(s.Accounts, msg.Account, msg.Accounts))
	b.WriteString(" ")
	if s.InWindow == 1 {
		b.WriteString(msg.StatsInWindowOne)
	} else {
		fmt.Fprintf(b, msg.StatsInWindow, s.InWindow)
	}
	var urgent []string
	if s.Soon > 0 {
		urgent = append(urgent, fmt.Sprintf(msg.StatsSoonPart, s.Soon, SoonDays))
	}
	if s.Expired > 0 {
		urgent = append(urgent, fmt.Sprintf(msg.StatsExpiredPart, s.Expired))
	}
	if len(urgent) > 0 {
		fmt.Fprintf(b, " <strong class=\"dh-alarm\">%s.</strong>", strings.Join(urgent, ", "))
	}
	b.WriteString("</p>\n\n")
}

func writeExpiries(b *bytes.Buffer, s stats) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionExpiries)
	top := s.Expired
	for _, m := range s.Months {
		top = max(top, m.Count)
	}

	// Das Diagramm ist für Sehende; dieselben Zahlen stehen in der Tabelle darunter.
	b.WriteString("<ol class=\"dh-months\" aria-hidden=\"true\">\n")
	if s.Expired > 0 {
		writeMonthColumn(b, "dh-month dh-month-problem", mark("problem", "✕", strconv.Itoa(s.Expired)),
			columnRects(top, 0, 0, s.Expired), msg.ExpiredColumn, "")
	}
	for i, m := range s.Months {
		value := strconv.Itoa(m.Count)
		class := "dh-month"
		switch {
		case m.Count == 0:
			class += " dh-month-empty"
		case m.Soon > 0:
			class += " dh-month-soon"
			value = mark("soon", "▲", value)
		}
		year := ""
		if i == 0 || m.Start.Month() == time.January {
			year = m.Start.Format(msg.YearLayout)
		}
		writeMonthColumn(b, class, value, columnRects(top, m.Count-m.Soon, m.Soon, 0), m.Start.Format(msg.MonthLayout), year)
	}
	b.WriteString("</ol>\n")

	var notes []string
	if s.Later > 0 {
		notes = append(notes, fmt.Sprintf(msg.ExpiriesLater, s.Later))
	}
	if s.NoExpiry > 0 {
		notes = append(notes, fmt.Sprintf(msg.ExpiriesUnknown, s.NoExpiry))
	}
	if len(notes) > 0 {
		fmt.Fprintf(b, "<p class=\"dh-chart-note\">%s</p>\n", strings.Join(notes, " "))
	}

	b.WriteString("<details class=\"dh-collapsed dh-chart-table\"><summary>" + msg.ShowAsTable + "</summary>\n")
	rows := [][]string{}
	if s.Expired > 0 {
		rows = append(rows, []string{msg.ExpiredColumn, mono(strconv.Itoa(s.Expired)), "–"})
	}
	for _, m := range s.Months {
		rows = append(rows, []string{mono(m.Start.Format(msg.MonthYearLayout)), mono(strconv.Itoa(m.Count)), mono(strconv.Itoa(m.Soon))})
	}
	writeHTMLTable(b, []string{msg.ColMonth, msg.ColExpiring, fmt.Sprintf(msg.ColWithinDays, SoonDays)}, []bool{false, true, true}, rows)
	b.WriteString("</details>\n\n")
}

func writeMonthColumn(b *bytes.Buffer, class, value, rects, label, year string) {
	if year != "" {
		year = "<span class=\"dh-month-year\">" + year + "</span>"
	}
	fmt.Fprintf(b, "<li class=\"%s\"><span class=\"dh-month-value\">%s</span><svg class=\"dh-month-bar\" viewBox=\"0 0 10 100\" preserveAspectRatio=\"none\" focusable=\"false\">%s</svg><span class=\"dh-month-label\">%s</span>%s</li>\n",
		class, value, rects, label, year)
}

// columnRects stapelt von unten: bald (Beacon), problem (Alarm), Rest (Lagune).
func columnRects(top, plain, soon, problem int) string {
	if top == 0 {
		return ""
	}
	var b strings.Builder
	y := 100.0
	for _, part := range []struct {
		n     int
		class string
	}{{soon, "dh-fill-soon"}, {problem, "dh-fill-problem"}, {plain, "dh-fill"}} {
		if part.n == 0 {
			continue
		}
		h := float64(part.n) * 100 / float64(top)
		y -= h
		fmt.Fprintf(&b, "<rect class=\"%s\" x=\"0\" y=\"%s\" width=\"10\" height=\"%s\"></rect>", part.class, svgNum(y), svgNum(h))
	}
	return b.String()
}

// barSegment ist ein Teil eines waagerechten Balkens.
type barSegment struct {
	n     int
	class string
}

// barSVG zeichnet die Segmente im Verhältnis zu total; der Rest bleibt Spur.
func barSVG(total int, segments ...barSegment) string {
	var b strings.Builder
	b.WriteString("<svg class=\"dh-bar\" viewBox=\"0 0 100 10\" preserveAspectRatio=\"none\" aria-hidden=\"true\" focusable=\"false\">")
	b.WriteString("<rect class=\"dh-fill-track\" x=\"0\" y=\"0\" width=\"100\" height=\"10\"></rect>")
	x := 0.0
	for _, seg := range segments {
		if seg.n == 0 || total == 0 {
			continue
		}
		w := float64(seg.n) * 100 / float64(total)
		fmt.Fprintf(&b, "<rect class=\"%s\" x=\"%s\" y=\"0\" width=\"%s\" height=\"10\"></rect>", seg.class, svgNum(x), svgNum(w))
		x += w
	}
	b.WriteString("</svg>")
	return b.String()
}

func svgNum(v float64) string {
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// writeBarRow schreibt eine Zeile: Beschriftung, Balken, Wert, optional
// eine Notiz darunter. Alle Teile sind schon maskiert.
func writeBarRow(b *bytes.Buffer, label, bar, value, note string) {
	if note != "" {
		note = "<span class=\"dh-bar-note\">" + note + "</span>"
	}
	fmt.Fprintf(b, "<li class=\"dh-bar-row\"><span class=\"dh-bar-label\">%s</span>%s<span class=\"dh-bar-value\">%s</span>%s</li>\n", label, bar, value, note)
}

func writeCountBars(b *bytes.Buffer, buckets []countBucket, label func(key string) string) {
	top := 0
	for _, bucket := range buckets {
		top = max(top, bucket.Count)
	}
	b.WriteString("<ul class=\"dh-bars\">\n")
	for _, bucket := range buckets {
		writeBarRow(b, label(bucket.Key), barSVG(top, barSegment{bucket.Count, "dh-fill"}), mono(strconv.Itoa(bucket.Count)), "")
	}
	b.WriteString("</ul>\n\n")
}

func writeCosts(b *bytes.Buffer, s stats, accounts []model.AccountStatus) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionCosts)
	if s.CostKnown == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">"+msg.CostsNone+"</p>\n\n", PageManual)
		return
	}
	// Balken vergleichen nur Beträge derselben Währung.
	top := map[string]int64{}
	for _, ac := range s.Costs {
		for _, m := range ac.Amounts {
			top[m.Currency] = max(top[m.Currency], m.Units)
		}
	}
	b.WriteString("<ul class=\"dh-bars\">\n")
	for _, ac := range s.Costs {
		for _, m := range ac.Amounts {
			label := msg.NoAccountKey
			if ac.Account != "" {
				label = accountRef(ac.Account, accounts)
			}
			// Beträge als Ganzzahlen, damit barSVG dieselbe Rechnung nutzt.
			bar := barSVG(int(min(top[m.Currency], 1<<40)), barSegment{int(min(m.Units, 1<<40)), "dh-fill"})
			writeBarRow(b, label, bar, mono(Text(m.String())), "")
		}
	}
	b.WriteString("</ul>\n")
	totals := make([]string, 0, len(s.CostTotals))
	for _, m := range s.CostTotals {
		totals = append(totals, mono(Text(m.String())))
	}
	fmt.Fprintf(b, "<p class=\"dh-chart-note\">"+msg.CostsKnown+"</p>\n\n", s.CostKnown, countDomains(s.Total), strings.Join(totals, ", "), PageManual)
}

func writeProtection(b *bytes.Buffer, s stats) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionProtection)
	b.WriteString("<ul class=\"dh-bars\">\n")

	lockNote := []string{fmt.Sprintf(msg.CountLocked, s.Lock.Yes)}
	if s.Lock.No > 0 {
		lockNote = append(lockNote, mark("problem", "✕", fmt.Sprintf(msg.CountUnlocked, s.Lock.No)))
	}
	if s.Lock.Unknown > 0 {
		lockNote = append(lockNote, fmt.Sprintf(msg.CountUnknown, s.Lock.Unknown))
	}
	writeBarRow(b, msg.RowLock,
		barSVG(s.Total, barSegment{s.Lock.Yes, "dh-fill"}, barSegment{s.Lock.No, "dh-fill-problem"}),
		mono(fmt.Sprintf(msg.OfTotal, s.Lock.Yes, s.Total)), strings.Join(lockNote, " · "))

	// Auto-Renew aus ist kein Befund, solange die Frist nicht nah ist; die
	// Übersicht meldet das bei "bald". Deshalb hier ohne Alarmfarbe.
	autoNote := []string{fmt.Sprintf(msg.CountOn, s.AutoRenew.Yes), fmt.Sprintf(msg.CountOff, s.AutoRenew.No)}
	if s.AutoRenew.Unknown > 0 {
		autoNote = append(autoNote, fmt.Sprintf(msg.CountUnknown, s.AutoRenew.Unknown))
	}
	writeBarRow(b, msg.RowAutoRenew,
		barSVG(s.Total, barSegment{s.AutoRenew.Yes, "dh-fill"}, barSegment{s.AutoRenew.No, "dh-fill-muted"}),
		mono(fmt.Sprintf(msg.OfTotal, s.AutoRenew.Yes, s.Total)), strings.Join(autoNote, " · "))
	b.WriteString("</ul>\n\n")
}

func writeRegistered(b *bytes.Buffer, s stats) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionRegistered)
	if s.RegisteredKnown == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", msg.RegisteredNone)
		return
	}
	writeCountBars(b, s.Decades, func(key string) string { return mono(fmt.Sprintf(msg.Decade, Text(key))) })
	fmt.Fprintf(b, "<p class=\"dh-chart-note\">"+msg.RegisteredKnown+"</p>\n\n", s.RegisteredKnown, countDomains(s.Total))
}

func writePerDomain(b *bytes.Buffer, s stats, data model.Dataset, now time.Time) {
	accounts := data.Accounts
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionPerDomain)
	b.WriteString("<details class=\"dh-collapsed\"><summary>")
	fmt.Fprintf(b, msg.PerDomainSummary, countDomains(s.Total))
	b.WriteString("</summary>\n")
	rows := make([][]string, 0, len(s.Domains))
	for _, ds := range s.Domains {
		d := ds.Domain
		age := "–"
		if ds.Registered != nil {
			age = mono(msg.Count(ageYears(*ds.Registered, now), msg.Year, msg.Years))
		}
		expires := "–"
		if ds.Known {
			_, src := d.ExpiryDate()
			expires = mono(date(&ds.Deadline.Expires)) + filledMark(true, src)
		}
		summary := model.SummarizePrices(data.Prices[d.Name])
		_, regFrom := registeredFrom(d)
		reg := mono(date(ds.Registered)) + filledMark(ds.Registered != nil, regFrom)
		rows = append(rows, []string{domainCell(d), accountRef(d.Account, accounts), reg, age, expires, daysLeft(d, now),
			mono(renewalCost(d)), snapshotText(summary.Added), snapshotText(summary.LastRenewal)})
	}
	writeHTMLTable(b, []string{msg.ColDomain, msg.ColAccount, msg.ColRegistered, msg.ColAge, msg.ColExpires, msg.ColDaysLeft, msg.ColRenewal, msg.ColPriceAdded, msg.ColPriceRenewed},
		[]bool{false, false, false, true, false, true, true, true, true}, rows)
	b.WriteString("</details>\n")
}

// writeHTMLTable schreibt eine Tabelle als HTML, weil Markdown-Tabellen in
// <details> nicht umgewandelt werden. Zellen sind schon maskiert.
func writeHTMLTable(b *bytes.Buffer, headers []string, numeric []bool, rows [][]string) {
	cell := func(tag string, i int, content string) {
		if numeric[i] {
			fmt.Fprintf(b, "<%s class=\"dh-num\">%s</%s>", tag, content, tag)
		} else {
			fmt.Fprintf(b, "<%s>%s</%s>", tag, content, tag)
		}
	}
	b.WriteString("<table>\n<thead><tr>")
	for i, h := range headers {
		cell("th", i, h)
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for _, row := range rows {
		b.WriteString("<tr>")
		for i, c := range row {
			cell("td", i, c)
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody>\n</table>\n")
}

// writeRenewals zeigt die erkannten Verlängerungen je Jahr. Ohne einen
// Eintrag im Verlauf entfällt der Abschnitt, damit keine leere Tabelle
// neben den Kosten steht.
func writeRenewals(b *bytes.Buffer, s stats) {
	if len(s.Renewals) == 0 {
		return
	}
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionRenewals)
	fmt.Fprintf(b, "<p class=\"dh-chart-note\">%s</p>\n\n", msg.RenewalsLead)
	rows := make([][]string, 0, len(s.Renewals))
	for _, yr := range s.Renewals {
		amounts := make([]string, 0, len(yr.Amounts))
		for _, m := range yr.Amounts {
			amounts = append(amounts, mono(Text(m.String())))
		}
		rows = append(rows, []string{mono(strconv.Itoa(yr.Year)), mono(strconv.Itoa(yr.Count)), strings.Join(amounts, ", ")})
	}
	writeHTMLTable(b, []string{msg.ColYear, msg.ColRenewals, msg.ColPaid}, []bool{false, true, true}, rows)
	b.WriteString("\n")
}
