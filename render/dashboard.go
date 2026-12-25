package render

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Das Dashboard steht oben auf der Übersicht, der Startseite: ein Balken
// mit den Domains nach Ablauf, eine Zeitleiste der nächsten zwölf Monate
// und die nächsten Abläufe. Alles ist HTML, das ohne Skript lesbar ist;
// Balken und Zeitleiste sind SVG mit Klassen statt style-Attributen (CSP),
// und jede Zahl steht zusätzlich als Text da.

// Grenzen der Ablaufgruppen in Tagen. Bis ImminentDays gilt eine Domain als
// bald fällig und braucht Handlung (wie überall sonst SoonDays); bis
// ComingDays steht sie bevor; danach kommt "später".
const (
	ImminentDays = SoonDays
	ComingDays   = 90
)

// dashboardNext ist die Zahl der Domains unter "// next to expire".
const dashboardNext = 5

// Zeitleiste: jede Monatsspalte ist timelineSlot Einheiten breit, ein
// Ablauf ist ein Strich von timelineMark Einheiten. Liegen zwei Striche
// näher als timelineGap beieinander, rückt der zweite eine Spur höher.
const (
	timelineSlot   = 100
	timelineMark   = 8
	timelineGap    = 10
	timelineLanes  = 4
	timelineLaneH  = 9
	timelineHeight = timelineLanes*timelineLaneH + 8
)

// expiryBucket ist die Gruppe einer Domain nach ihrem Ablauf.
type expiryBucket int

const (
	bucketUnknown expiryBucket = iota
	bucketExpired
	bucketImminent
	bucketComing
	bucketLater
)

func bucketFor(dl model.Deadline, known bool) expiryBucket {
	switch {
	case !known:
		return bucketUnknown
	case dl.DaysLeft < 0:
		return bucketExpired
	case dl.DaysLeft <= ImminentDays:
		return bucketImminent
	case dl.DaysLeft <= ComingDays:
		return bucketComing
	default:
		return bucketLater
	}
}

// fillClass ist die Farbe einer Gruppe in Balken und Zeitleiste: nur was
// Handlung braucht, bekommt Beacon oder Alarmrot.
func (b expiryBucket) fillClass() string {
	switch b {
	case bucketExpired:
		return "dh-fill-problem"
	case bucketImminent:
		return "dh-fill-soon"
	case bucketComing:
		return "dh-fill"
	default:
		return "dh-fill-later"
	}
}

// dashboard sind die Zahlen hinter Balken, Zeitleiste und Liste.
type dashboard struct {
	Counts   map[expiryBucket]int
	Upcoming []overviewRow // nicht abgelaufen, früheste zuerst
	Months   []monthBucket // Abläufe je Monat ab dem laufenden; Soon = innerhalb ImminentDays
	Later    int           // nach dem letzten Monat der Zeitleiste
	First    time.Time     // Beginn des ersten Monats
}

func computeDashboard(domains []model.Domain, now time.Time) dashboard {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	d := dashboard{Counts: map[expiryBucket]int{}, Months: make([]monthBucket, statsMonths), First: first}
	for i := range d.Months {
		d.Months[i].Start = first.AddDate(0, i, 0)
	}
	for _, dom := range domains {
		dl, ok := model.DeadlineFor(dom, now)
		bucket := bucketFor(dl, ok)
		d.Counts[bucket]++
		if bucket == bucketUnknown || bucket == bucketExpired {
			continue
		}
		d.Upcoming = append(d.Upcoming, overviewRow{domain: dom, deadline: dl, known: true})
		i := monthIndex(first, dl.Expires)
		if i >= len(d.Months) {
			d.Later++
			continue
		}
		d.Months[i].Count++
		if bucket == bucketImminent {
			d.Months[i].Soon++
		}
	}
	slices.SortStableFunc(d.Upcoming, func(a, b overviewRow) int {
		return cmp.Or(a.deadline.Expires.Compare(b.deadline.Expires), strings.Compare(a.domain.Name, b.domain.Name))
	})
	return d
}

func monthIndex(first, t time.Time) int {
	t = t.UTC()
	return (t.Year()-first.Year())*12 + int(t.Month()) - int(first.Month())
}

// timelineX ist die Lage eines Zeitpunkts in der Zeitleiste: Monatsspalte
// plus Anteil des Monats, damit die Beschriftung darunter genau passt.
func timelineX(first, t time.Time) float64 {
	t = t.UTC()
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	length := start.AddDate(0, 1, 0).Sub(start)
	return (float64(monthIndex(first, t)) + float64(t.Sub(start))/float64(length)) * timelineSlot
}

// writeDashboard schreibt Balken, Zeitleiste und nächste Abläufe.
func writeDashboard(b *bytes.Buffer, domains []model.Domain, accounts []model.AccountStatus, now time.Time) {
	d := computeDashboard(domains, now)
	writeExpiryBar(b, d)
	writeTimeline(b, d, now)
	writeNextExpiries(b, d, accounts)
}

func writeExpiryBar(b *bytes.Buffer, d dashboard) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionExpiry)
	order := []expiryBucket{bucketExpired, bucketImminent, bucketComing, bucketLater}
	known := 0
	segments := make([]barSegment, 0, len(order))
	for _, bucket := range order {
		known += d.Counts[bucket]
		segments = append(segments, barSegment{d.Counts[bucket], bucket.fillClass()})
	}
	b.WriteString("<div class=\"dh-expiry\">\n")
	if known > 0 {
		// Der Balken ist für Sehende; die Liste darunter nennt dieselben Zahlen.
		bar := strings.Replace(barSVG(known, segments...), "class=\"dh-bar\"", "class=\"dh-bar dh-expiry-bar\"", 1)
		b.WriteString(bar + "\n")
	}
	fmt.Fprintf(b, "<ul class=\"dh-buckets\" aria-label=\"%s\">\n", msg.BucketsLabel)
	for _, bucket := range order {
		n := d.Counts[bucket]
		if bucket == bucketExpired && n == 0 {
			continue
		}
		writeBucket(b, bucket, n)
	}
	b.WriteString("</ul>\n")
	if n := d.Counts[bucketUnknown]; n > 0 {
		fmt.Fprintf(b, "<p class=\"dh-chart-note\">"+msg.BucketUnknown+"</p>\n", countDomains(n))
	}
	b.WriteString("</div>\n\n")
}

// writeBucket schreibt eine Gruppe mit Farbfeld, Zeichen und Zahl. Farbe
// und Zeichen gibt es nur, wenn die Gruppe Domains hat, die Handlung brauchen.
func writeBucket(b *bytes.Buffer, bucket expiryBucket, n int) {
	var text, href, role, glyph string
	switch bucket {
	case bucketExpired:
		text = fmt.Sprintf(msg.BucketExpired, n)
		href = "?page=" + PageDeadlines + "&amp;status=" + listStatusExpired
		role, glyph = "problem", "✕"
	case bucketImminent:
		text = fmt.Sprintf(msg.BucketImminent, n, ImminentDays)
		href = "?page=" + PageDeadlines + "&amp;status=" + listStatusSoon
		role, glyph = "soon", "▲"
	case bucketComing:
		text = fmt.Sprintf(msg.BucketComing, n, ImminentDays+1, ComingDays)
	default:
		text = fmt.Sprintf(msg.BucketLater, n, ComingDays)
	}
	// Eine leere Gruppe bekommt ein farbloses Feld: nichts braucht Handlung.
	fill := bucket.fillClass()
	if n == 0 {
		fill = "dh-fill-track"
	}
	swatch := "<svg class=\"dh-swatch\" viewBox=\"0 0 10 10\" aria-hidden=\"true\" focusable=\"false\"><rect class=\"" + fill + "\" x=\"0\" y=\"0\" width=\"10\" height=\"10\"></rect></svg>"
	if n == 0 {
		fmt.Fprintf(b, "<li class=\"dh-bucket dh-bucket-empty\">%s<span class=\"dh-mono\">%s</span></li>\n", swatch, text)
		return
	}
	if role != "" {
		text = mark(role, glyph, text)
	} else {
		text = mono(text)
	}
	if href != "" {
		text = "<a href=\"" + href + "\">" + text + "</a>"
	}
	fmt.Fprintf(b, "<li class=\"dh-bucket\">%s%s</li>\n", swatch, text)
}

// writeTimeline zeichnet die nächsten zwölf Monate als Streifen mit einem
// Strich je Ablauf und einer Linie für heute. Darunter steht je Monat die
// Zahl als Text; der Streifen selbst ist für Screenreader ausgeblendet.
func writeTimeline(b *bytes.Buffer, d dashboard, now time.Time) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", fmt.Sprintf(msg.SectionTimeline, len(d.Months)))
	width := len(d.Months) * timelineSlot
	b.WriteString("<div class=\"dh-timeline\">\n")
	fmt.Fprintf(b, "<svg class=\"dh-timeline-strip\" viewBox=\"0 0 %d %d\" preserveAspectRatio=\"none\" aria-hidden=\"true\" focusable=\"false\">", width, timelineHeight)
	for i := 1; i < len(d.Months); i++ {
		fmt.Fprintf(b, "<rect class=\"dh-fill-track\" x=\"%d\" y=\"0\" width=\"1\" height=\"%d\"></rect>", i*timelineSlot, timelineHeight)
	}
	fmt.Fprintf(b, "<rect class=\"dh-fill-axis\" x=\"0\" y=\"%d\" width=\"%d\" height=\"2\"></rect>", timelineHeight-2, width)
	lanes := make([]float64, timelineLanes)
	for i := range lanes {
		lanes[i] = -timelineGap
	}
	limit := float64(width)
	for _, row := range d.Upcoming {
		x := timelineX(d.First, row.deadline.Expires)
		if x >= limit {
			break
		}
		// Erste freie Spur von unten; sind alle belegt, die oberste.
		lane := timelineLanes - 1
		for i, last := range lanes {
			if x-last >= timelineGap {
				lane = i
				break
			}
		}
		lanes[lane] = x
		y := timelineHeight - 3 - (lane+1)*timelineLaneH
		fmt.Fprintf(b, "<rect class=\"%s\" x=\"%s\" y=\"%d\" width=\"%d\" height=\"%d\"></rect>",
			bucketFor(row.deadline, true).fillClass(), svgNum(min(x, limit-timelineMark)), y, timelineMark, timelineLaneH-1)
	}
	// Auf den Tag gerundet, sonst änderte die Uhrzeit die Übersicht mehrmals am Tag
	today := now.UTC().Truncate(24 * time.Hour)
	fmt.Fprintf(b, "<rect class=\"dh-fill-today\" x=\"%s\" y=\"0\" width=\"3\" height=\"%d\"></rect>", svgNum(timelineX(d.First, today)), timelineHeight)
	b.WriteString("</svg>\n")

	fmt.Fprintf(b, "<ol class=\"dh-timeline-months\" aria-label=\"%s\">\n", fmt.Sprintf(msg.TimelineLabel, len(d.Months)))
	for i, m := range d.Months {
		year := m.Start.Format(msg.YearLayout)
		if i == 0 || m.Start.Month() == time.January {
			year = "<span class=\"dh-timeline-year\">" + year + "</span>"
		} else {
			year = "<span class=\"dh-visually-hidden\"> " + year + "</span>"
		}
		class := "dh-timeline-month"
		count := strconv.Itoa(m.Count)
		switch {
		case m.Count == 0:
			class += " dh-timeline-empty"
		case m.Soon > 0:
			count = mark("soon", "▲", count)
		}
		fmt.Fprintf(b, "<li class=\"%s\"><span class=\"dh-timeline-label\">%s%s</span><span class=\"dh-timeline-count\">%s<span class=\"dh-visually-hidden\"> %s</span></span></li>\n",
			class, m.Start.Format(msg.MonthLayout), year, count, msg.TimelineExpiring)
	}
	b.WriteString("</ol>\n</div>\n")
	if d.Later > 0 {
		fmt.Fprintf(b, "<p class=\"dh-chart-note\">"+msg.TimelineLater+"</p>\n", d.Later, PageStats)
	}
	b.WriteString("\n")
}

func writeNextExpiries(b *bytes.Buffer, d dashboard, accounts []model.AccountStatus) {
	fmt.Fprintf(b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionNext)
	if len(d.Upcoming) == 0 {
		fmt.Fprintf(b, "<p class=\"dh-empty\">%s</p>\n\n", msg.NextNone)
		return
	}
	b.WriteString("<ul class=\"dh-rows dh-rows-plain dh-next\">\n")
	for _, row := range d.Upcoming[:min(dashboardNext, len(d.Upcoming))] {
		dl := row.deadline
		class, tag := "dh-row", ""
		days := fmt.Sprintf(msg.DaysLeft, countDays(dl.DaysLeft))
		if bucketFor(dl, true) == bucketImminent {
			class += " dh-row-soon"
			tag = mark("soon", "▲", days)
		}
		meta := []string{mono(date(&dl.Expires))}
		if tag == "" {
			meta = append(meta, mono(days))
		}
		meta = append(meta, accountRef(row.domain.Account, accounts))
		fmt.Fprintf(b, "<li class=\"%s\"><div class=\"dh-row-line\">%s%s<span class=\"dh-row-meta\">%s</span></div></li>\n",
			class, domainLink(row.domain.Name), tag, strings.Join(meta, " · "))
	}
	b.WriteString("</ul>\n")
	fmt.Fprintf(b, "<p class=\"dh-more\">"+msg.NextAll+"</p>\n\n", PageDeadlines)
}
