package calendar

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/render"
)

// ProdID nennt das erzeugende Programm, ohne Version: der Feed verrät nicht,
// welche Version läuft.
const ProdID = "-//DomainHaven//Expiry dates//EN"

// uidDomain hängt an jeder UID; die UID bleibt je Domain gleich, damit
// Kalender-Apps einen Termin bei einem neuen Ablaufdatum verschieben,
// statt einen zweiten anzulegen.
const uidDomain = "@domainhaven"

// refreshInterval schlägt Kalender-Apps vor, wie oft sie den Feed neu laden
// (RFC 7986 und die verbreitete Erweiterung X-PUBLISHED-TTL).
const refreshInterval = "PT6H"

// alarmHour ist die Uhrzeit der Erinnerungen in der Zeitzone des Kalenders:
// ein ganztägiger Termin beginnt um Mitternacht, eine Erinnerung um 09:00
// stört weniger als eine um Mitternacht.
const alarmHour = 9

// Options steuert den Feed.
type Options struct {
	// Days sind die Erinnerungen in Tagen vor dem Ablauf; leer heißt keine
	Days []int
	// BaseURL ist die Adresse der Oberfläche für den Link je Termin; optional
	BaseURL string
	// Now ist der Zeitpunkt für DTSTAMP
	Now time.Time
}

// entry ist eine Domain mit ihrem Ablaufdatum.
type entry struct {
	domain  model.Domain
	expires time.Time
}

// Build erzeugt den Kalender: je Name einen Termin am frühesten Ablauf der
// nicht archivierten Datensätze, wie bei den Erinnerungen über ntfy.
// Domains ohne Ablaufdatum fehlen.
func Build(domains []model.Domain, o Options) []byte {
	t := render.Calendar()
	var w writer
	w.line("BEGIN", "VCALENDAR")
	w.line("VERSION", "2.0")
	w.line("PRODID", ProdID)
	w.line("CALSCALE", "GREGORIAN")
	w.line("METHOD", "PUBLISH")
	w.text("NAME", t.Name)
	w.text("X-WR-CALNAME", t.Name)
	w.text("DESCRIPTION", t.Description)
	w.text("X-WR-CALDESC", t.Description)
	w.line("REFRESH-INTERVAL;VALUE=DURATION", refreshInterval)
	w.line("X-PUBLISHED-TTL", refreshInterval)
	stamp := formatDateTime(o.Now)
	list := entries(domains)
	for _, e := range list {
		writeEvent(&w, e, o, stamp)
	}
	if len(list) == 0 {
		writeUTCZone(&w)
	}
	w.line("END", "VCALENDAR")
	return w.b.Bytes()
}

// writeUTCZone füllt einen Kalender ohne Termine: RFC 5545 3.6 verlangt
// mindestens eine Komponente, und eine Zeitzone zeigt keine App an.
func writeUTCZone(w *writer) {
	w.line("BEGIN", "VTIMEZONE")
	w.line("TZID", "Etc/UTC")
	w.line("BEGIN", "STANDARD")
	w.line("DTSTART", "19700101T000000")
	w.line("TZOFFSETFROM", "+0000")
	w.line("TZOFFSETTO", "+0000")
	w.line("END", "STANDARD")
	w.line("END", "VTIMEZONE")
}

// entries sind die aktiven Domains mit Ablaufdatum, sortiert nach Datum
// und Name, damit der Feed bei gleichem Bestand gleich bleibt.
func entries(domains []model.Domain) []entry {
	byName := map[string]entry{}
	for _, d := range domains {
		if d.Archived() {
			continue
		}
		exp, _ := d.ExpiryDate()
		if exp == nil {
			continue
		}
		if prev, ok := byName[d.Name]; !ok || exp.Before(prev.expires) {
			byName[d.Name] = entry{domain: d, expires: exp.UTC()}
		}
	}
	list := make([]entry, 0, len(byName))
	for _, e := range byName {
		list = append(list, e)
	}
	slices.SortFunc(list, func(a, b entry) int {
		return cmp.Or(a.expires.Compare(b.expires), strings.Compare(a.domain.Name, b.domain.Name))
	})
	return list
}

func writeEvent(w *writer, e entry, o Options, stamp string) {
	t := render.Calendar()
	n := render.Notifications()
	name := render.DisplayName(e.domain.Name)
	day := time.Date(e.expires.Year(), e.expires.Month(), e.expires.Day(), 0, 0, 0, 0, time.UTC)

	w.line("BEGIN", "VEVENT")
	w.text("UID", "expiry-"+e.domain.Name+uidDomain)
	w.line("DTSTAMP", stamp)
	w.line("DTSTART;VALUE=DATE", formatDate(day))
	w.line("DTEND;VALUE=DATE", formatDate(day.AddDate(0, 0, 1)))
	w.text("SUMMARY", fmt.Sprintf(t.Summary, name))
	w.text("DESCRIPTION", description(e, n))
	if link := pageLink(o.BaseURL, e.domain.Name); link != "" {
		w.line("URL", link)
	}
	w.line("TRANSP", "TRANSPARENT")
	w.text("CATEGORIES", t.Category)
	for _, d := range o.Days {
		w.line("BEGIN", "VALARM")
		w.line("ACTION", "DISPLAY")
		w.text("DESCRIPTION", alarmText(n, name, d))
		w.line("TRIGGER", trigger(d))
		w.line("END", "VALARM")
	}
	w.line("END", "VEVENT")
}

// description ist derselbe Text wie in der Erinnerung über ntfy.
func description(e entry, t render.NotifyText) string {
	origin := t.FromManual
	if e.domain.Source != model.SourceManual && e.domain.Account != "" {
		origin = fmt.Sprintf(t.FromAccount, e.domain.Account)
	}
	lines := []string{fmt.Sprintf(t.ExpiryBody, e.expires.Format(t.DateLayout), origin)}
	if e.domain.AutoRenew != nil {
		if *e.domain.AutoRenew {
			lines = append(lines, t.AutoRenewOn)
		} else {
			lines = append(lines, t.AutoRenewOff)
		}
	}
	lines = append(lines, t.ExpiryHint)
	return strings.Join(lines, " ")
}

// alarmText ist der Titel der Erinnerung d Tage vor dem Ablauf.
func alarmText(t render.NotifyText, name string, d int) string {
	switch d {
	case 0:
		return fmt.Sprintf(t.ExpiresToday, name)
	case 1:
		return fmt.Sprintf(t.ExpiresTomorrow, name)
	}
	return fmt.Sprintf(t.ExpiresInDays, name, d)
}

// trigger ist die Erinnerung d Tage vor dem Termin um alarmHour, relativ
// zum Beginn des Termins um Mitternacht: 30 Tage ergeben -P29DT15H, 0 Tage
// PT9H.
func trigger(d int) string {
	if d <= 0 {
		return "PT" + strconv.Itoa(alarmHour) + "H"
	}
	return "-P" + strconv.Itoa(d-1) + "DT" + strconv.Itoa(24-alarmHour) + "H"
}

// pageLink ist der Link auf die Detailseite; ohne BaseURL keiner.
func pageLink(base, name string) string {
	page, ok := render.DomainPage(name)
	if base == "" || !ok {
		return ""
	}
	return strings.TrimRight(base, "/") + "/?page=" + url.QueryEscape(page)
}
