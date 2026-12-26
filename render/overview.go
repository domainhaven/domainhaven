package render

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Die Übersicht folgt der Regel aus docs/ui-design.md: Farbe und Gewicht
// bekommt nur, was Handlung braucht. Alles andere steht eingeklappt unter
// "// all good".

// finding ist der Grund, warum eine Domain einen Blick braucht.
type finding int

const (
	findingNone finding = iota
	findingExpired
	findingSoon
	findingTransfer
	findingUnlocked
	findingUnknown
)

// overviewRow ist eine Domain mit Frist und Befund.
type overviewRow struct {
	domain   model.Domain
	deadline model.Deadline
	known    bool
	finding  finding
}

func classify(d model.Domain, now time.Time) overviewRow {
	dl, ok := model.DeadlineFor(d, now)
	return classifyDeadline(d, dl, ok)
}

// classifyDeadline ist classify mit schon bekannter Frist.
func classifyDeadline(d model.Domain, dl model.Deadline, ok bool) overviewRow {
	row := overviewRow{domain: d, deadline: dl, known: ok}
	switch {
	case ok && dl.DaysLeft < 0:
		row.finding = findingExpired
	case ok && dl.DaysLeft <= SoonDays:
		row.finding = findingSoon
	case transferInProgress(d):
		row.finding = findingTransfer
	case !ok:
		row.finding = findingUnknown
	case d.Locked != nil && !*d.Locked:
		row.finding = findingUnlocked
	}
	return row
}

// transferStates sind die Statuscodes (statusKey) eines laufenden Transfers:
// EPP und RDAP, INWX, IONOS und OVHcloud. transferperiod heißt dagegen, dass
// er abgeschlossen ist.
var transferStates = []string{"pendingtransfer", "transferpending", "transferoutinprogress", "outgoingtransfer"}

// transferInProgress meldet, ob der Status von d einen laufenden Transfer
// nennt.
func transferInProgress(d model.Domain) bool {
	status, _ := domainStatus(d)
	return slices.ContainsFunc(statusCodes(status), func(c string) bool {
		return slices.Contains(transferStates, statusKey(c))
	})
}

// Reihenfolge unter "needs a look": abgelaufen, bald, Transfer, entsperrt,
// unbekannt; innerhalb davon nach Frist.
func compareRows(a, b overviewRow) int {
	if a.finding != b.finding && a.finding != findingNone && b.finding != findingNone {
		return cmp.Compare(a.finding, b.finding)
	}
	if a.known != b.known {
		if a.known {
			return -1
		}
		return 1
	}
	return cmp.Or(a.deadline.Expires.Compare(b.deadline.Expires), strings.Compare(a.domain.Name, b.domain.Name))
}

func overview(ds model.Dataset, now time.Time) []byte {
	var attention, good []overviewRow
	for _, d := range ds.Domains {
		row := classify(d, now)
		if row.finding == findingNone {
			good = append(good, row)
		} else {
			attention = append(attention, row)
		}
	}
	slices.SortStableFunc(attention, compareRows)
	slices.SortStableFunc(good, compareRows)

	var failed []model.AccountStatus
	for _, st := range ds.Accounts {
		if st.Error != "" {
			failed = append(failed, st)
		}
	}

	var b bytes.Buffer
	writeCommand(&b, msg.OverviewTitle, "domainhaven status")

	if len(ds.Domains) == 0 && len(ds.Accounts) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-summary\">"+msg.NoDomains+"</p>\n", PageAddDomain)
		return b.Bytes()
	}

	writeSummary(&b, summarySentence{Domains: len(attention), Fine: len(good), Accounts: len(failed)})

	writeAttention(&b, attention, failed, ds.Accounts, ds.Domains)
	writeGood(&b, good, ds.Accounts)
	writeSyncLine(&b, ds.Accounts, failed)
	fmt.Fprintf(&b, "<p class=\"dh-more\">"+msg.ShowTable+"</p>\n\n", PageDomains)

	if len(ds.Domains) > 0 {
		writeDashboard(&b, ds.Domains, now)
	}
	writeRecentChanges(&b, ds, now)
	return b.Bytes()
}

// NoticesID ist die Sprungmarke der Liste, die einen Blick braucht; der
// Zähler der Hinweise in der Kopfzeile führt dorthin.
const NoticesID = "notices"

// writeAttention schreibt die eine Liste dessen, was einen Blick braucht:
// fehlgeschlagene Syncs und Domains mit Befund, eine Zeile je Konto oder
// Domain. notices.js holt die Hinweise über GET /api/notices, hängt an die
// Zeile eines Hinweises (data-dh-notice ist der Anfang seiner Kennung) den
// Knopf zum Wegklicken und fügt Hinweise ohne eigene Zeile hinzu, etwa ein
// Update. Die Seite selbst enthält keinen Hinweis: welche eine Anfrage sehen
// darf, entscheidet allein der Server bei jedem Abruf.
func writeAttention(b *bytes.Buffer, attention []overviewRow, failed, accounts []model.AccountStatus, domains []model.Domain) {
	// Ohne Zeilen bleibt der Abschnitt versteckt, bis notices.js Hinweise
	// einfügt; dass alles in Ordnung ist, sagt schon der Satz darüber
	hidden := ""
	if len(attention)+len(failed) == 0 {
		hidden = " hidden"
	}
	fmt.Fprintf(b, "<section class=\"dh-attention\" data-dh-notices%s>\n<h2 class=\"dh-label\" id=\"%s\">%s</h2>\n", hidden, NoticesID, msg.SectionAttention)
	b.WriteString("<ul class=\"dh-rows\" data-dh-attention>\n")
	for _, st := range failed {
		meta := fmt.Sprintf(msg.LastSuccess, lastSuccess(st))
		tag, hint := msg.TagSyncFailed, fmt.Sprintf(msg.HintSyncFailed, Text(st.Error))
		if st.NotConfigured {
			tag, hint = msg.TagNotConfigured, fmt.Sprintf(msg.HintNotConfigured, countDomains(st.Domains), PageRegistrars)
		}
		fmt.Fprintf(b, "<li class=\"dh-row dh-row-problem\" data-dh-notice=\"sync:%s:\"><div class=\"dh-row-line\"><span class=\"dh-domain\">%s</span>%s<span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s</span></div><p class=\"dh-hint\">%s</p>",
			Text(st.ID), accountLink(st), mark("problem", "✕", tag), meta, hint)
		writeArchiveAccount(b, st, domains)
		b.WriteString("</li>\n")
	}
	for _, row := range attention {
		writeAttentionRow(b, row, accounts)
	}
	b.WriteString("</ul>\n</section>\n\n")
}

// writeGood schreibt die Domains ohne Befund als eine eingeklappte Zeile,
// ohne Hervorhebung. Erinnerungen an einen Ablauf in mehr als SoonDays Tagen
// kennt nur der Server der Hinweise; notices.js blendet deren Domains hier
// aus, damit keine doppelt erscheint. Die data-Attribute dienen dafür.
func writeGood(b *bytes.Buffer, good []overviewRow, accounts []model.AccountStatus) {
	if len(good) == 0 {
		return
	}
	next := good[0]
	b.WriteString("<details class=\"dh-collapsed dh-good\"><summary>")
	var count bytes.Buffer
	writeCounted(&count, "data-dh-good-count", countDomains(1), "{n} "+msg.Domains, countDomains(len(good)))
	fmt.Fprintf(b, msg.GoodSummary, count.String(),
		"<span data-dh-good-name>"+Text(DisplayName(next.domain.Name))+"</span>",
		"<span data-dh-good-date>"+date(&next.deadline.Expires)+"</span>")
	b.WriteString("</summary>\n<ul class=\"dh-rows dh-rows-plain\">\n")
	for _, row := range good {
		fmt.Fprintf(b, "<li class=\"dh-row\" data-dh-good=\"%s\" data-dh-name=\"%s\" data-dh-date=\"%s\"><div class=\"dh-row-line\">%s<span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s · %s · %s</span></div></li>\n",
			Text(row.domain.Name), Text(DisplayName(row.domain.Name)), date(&row.deadline.Expires),
			domainLink(row.domain.Name), mono(date(&row.deadline.Expires)),
			mono(fmt.Sprintf(msg.DaysLeft, countDays(row.deadline.DaysLeft))), accountRef(row.domain.Account, accounts))
	}
	b.WriteString("</ul>\n</details>\n")
}

// writeCounted schreibt text mit den Texten für eine und für mehrere in
// data-Attributen, mit denen notices.js die Anzahl nachführt.
func writeCounted(b *bytes.Buffer, attr, one, other, text string) {
	b.WriteString("<span " + attr + " data-dh-one=\"" + one + "\" data-dh-other=\"" + other + "\">" + text + "</span>")
}

// writeSyncLine fasst den Sync-Stand in einer Zeile zusammen. Fehlgeschlagene
// Konten stehen mit Grund in der Liste darüber; hier zählen sie nur.
func writeSyncLine(b *bytes.Buffer, accounts, failed []model.AccountStatus) {
	if len(accounts) == 0 {
		return
	}
	parts := []string{countAccounts(len(accounts))}
	if len(failed) > 0 {
		parts = append(parts, "<strong class=\"dh-alarm\">"+fmt.Sprintf(msg.SyncsFailed, len(failed))+"</strong>")
	}
	if oldest := oldestSuccess(accounts); oldest != nil {
		parts = append(parts, fmt.Sprintf(msg.OldestSync, mono(dateTime(oldest))))
	}
	parts = append(parts, fmt.Sprintf(msg.SyncDetails, PageRegistrars))
	fmt.Fprintf(b, "<p class=\"dh-syncline\">%s</p>\n", strings.Join(parts, " · "))
}

// oldestSuccess ist der älteste letzte Erfolg der Konten, die erfolgreich
// abgerufen wurden; nil, wenn keines je erfolgreich war.
func oldestSuccess(accounts []model.AccountStatus) *time.Time {
	var oldest *time.Time
	for _, st := range accounts {
		if st.Error == "" && st.LastSuccess != nil && (oldest == nil || st.LastSuccess.Before(*oldest)) {
			oldest = st.LastSuccess
		}
	}
	return oldest
}

// attention ist der Befund einer Zeile: die Farbrolle, die Statusmarken und
// der nächste Schritt. Übersicht und Detailseite nutzen denselben Text.
func attention(row overviewRow, accounts []model.AccountStatus) (role, tag, hint string) {
	d := row.domain
	registrar := accountLabel(d.Account, accounts)
	switch row.finding {
	case findingExpired:
		role = "problem"
		tag = mark("problem", "✕", fmt.Sprintf(msg.TagExpired, countDays(-row.deadline.DaysLeft)))
		hint = fmt.Sprintf(msg.HintExpired, date(&row.deadline.Expires), registrar)
	case findingSoon:
		role = "soon"
		tag = mark("soon", "▲", fmt.Sprintf(msg.TagSoon, countDays(row.deadline.DaysLeft)))
		switch {
		case d.Source == model.SourceManual:
			hint = fmt.Sprintf(msg.HintSoonManual, registrar)
		case d.AutoRenew != nil && *d.AutoRenew:
			hint = msg.HintSoonOn
		default:
			hint = fmt.Sprintf(msg.HintSoonOff, registrar)
		}
		if d.Locked != nil && !*d.Locked {
			tag += mark("problem", "✕", msg.TagUnlocked)
			// Während eines Transfers nicht zum Sperren raten
			if !transferInProgress(d) {
				hint += " " + fmt.Sprintf(msg.HintUnlocked, registrar)
			}
		}
	case findingTransfer:
		role = "problem"
		tag = mark("problem", "✕", msg.TagTransfer)
		if d.Locked != nil && !*d.Locked {
			tag += mark("problem", "✕", msg.TagUnlocked)
		}
		hint = fmt.Sprintf(msg.HintTransfer, registrar)
	case findingUnlocked:
		role = "problem"
		tag = mark("problem", "✕", msg.TagUnlocked)
		hint = fmt.Sprintf(msg.HintUnlocked, registrar)
	case findingUnknown:
		role = "tip"
		tag = mark("tip", "i", msg.TagUnknown)
		hint = fmt.Sprintf(msg.HintUnknown, PageAddDomain)
	}
	if (row.finding == findingExpired || row.finding == findingSoon) && transferInProgress(d) {
		tag += mark("problem", "✕", msg.TagTransfer)
		hint += " " + fmt.Sprintf(msg.HintTransfer, registrar)
	}
	return role, tag, hint
}

func writeAttentionRow(b *bytes.Buffer, row overviewRow, accounts []model.AccountStatus) {
	d := row.domain
	role, tag, hint := attention(row, accounts)

	var meta []string
	if row.known {
		meta = append(meta, mono(date(&row.deadline.Expires)))
	}
	meta = append(meta, accountRef(d.Account, accounts))

	fmt.Fprintf(b, "<li class=\"dh-row dh-row-%s\" data-dh-notice=\"expiry:%s:\"><div class=\"dh-row-line\">%s%s<span class=\"dh-visually-hidden\">, </span><span class=\"dh-row-meta\">%s</span></div><p class=\"dh-hint\">%s</p></li>\n",
		role, Text(d.Name), domainLink(d.Name), tag, strings.Join(meta, " · "), hint)
}

func lastSuccess(st model.AccountStatus) string {
	if st.LastSuccess == nil {
		return msg.SyncNever
	}
	return mono(dateTime(st.LastSuccess))
}

// summarySentence sind die Zahlen hinter dem Satz über der Liste und die
// Texte, mit denen notices.js ihn neu bildet: Die Zeilen der Hinweise kennt
// nur der Server der Hinweise, und "All domains are fine." gilt nur, solange
// die Liste leer ist.
type summarySentence struct {
	Domains  int          `json:"domains"`  // Domains mit eigener Zeile
	Fine     int          `json:"fine"`     // Domains unter "All good"
	Accounts int          `json:"accounts"` // fehlgeschlagene Konten
	Texts    summaryTexts `json:"texts"`
}

// summaryTexts sind die Texte je Anzahl; {n} steht für die Zahl.
type summaryTexts struct {
	Domains  plural `json:"domains"`
	Fine     plural `json:"fine"`
	Accounts plural `json:"accounts"`
	Notices  plural `json:"notices"`
	AllFine  string `json:"allFine"`
}

type plural struct {
	One   string `json:"one"`
	Other string `json:"other"`
}

func (p plural) text(n int) string {
	if n == 1 {
		return p.One
	}
	return strings.Replace(p.Other, "{n}", strconv.Itoa(n), 1)
}

// writeSummary schreibt den Satz ohne Hinweise: Nur die Zahl, die Handlung
// braucht, ist hervorgehoben. summaryLine in core-widgets.js bildet ihn
// nach denselben Regeln.
func writeSummary(b *bytes.Buffer, s summarySentence) {
	s.Texts = summaryTexts{
		Domains:  plural{One: msg.NeedsLookOne, Other: fmt.Sprintf(msg.NeedLook, "{n} "+msg.Domains)},
		Fine:     plural{One: fmt.Sprintf(msg.IsFine, 1), Other: strings.Replace(msg.AreFine, "%d", "{n}", 1)},
		Accounts: plural{One: fmt.Sprintf(msg.NeedLookSyncOnly, "1 "+msg.RegistrarAccount), Other: fmt.Sprintf(msg.NeedLookSyncOnly, "{n} "+msg.RegistrarAccnts)},
		Notices:  plural{One: msg.NoticeNeedsLook, Other: msg.NoticesNeedLook},
		AllFine:  msg.AllFine,
	}
	data, err := json.Marshal(s)
	if err != nil {
		// Nur Zahlen und feste Strings
		panic(err)
	}

	fmt.Fprintf(b, "<p class=\"dh-summary\" data-dh-summary=\"%s\">", Text(string(data)))
	switch {
	case s.Domains > 0:
		fmt.Fprintf(b, "<strong class=\"dh-alarm\">%s</strong> %s", s.Texts.Domains.text(s.Domains), s.Texts.Fine.text(s.Fine))
	case s.Accounts > 0:
		fmt.Fprintf(b, "<strong class=\"dh-alarm\">%s</strong>", s.Texts.Accounts.text(s.Accounts))
	default:
		b.WriteString(s.Texts.AllFine)
	}
	b.WriteString("</p>\n\n")
}
