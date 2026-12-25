package render

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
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

// Reihenfolge unter "needs attention": abgelaufen, bald, Transfer, entsperrt,
// unbekannt;
// innerhalb davon nach Frist.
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

	// Ein Satz: nur die Zahl, die Handlung braucht, ist hervorgehoben.
	b.WriteString("<p class=\"dh-summary\">")
	switch {
	case len(attention) > 0:
		fmt.Fprintf(&b, "<strong class=\"dh-alarm\">"+msg.NeedLook+"</strong> ", countDomains(len(attention)))
		fine := msg.AreFine
		if len(good) == 1 {
			fine = msg.IsFine
		}
		fmt.Fprintf(&b, fine, len(good))
	case len(failed) > 0:
		fmt.Fprintf(&b, "<strong class=\"dh-alarm\">"+msg.NeedLookSyncOnly+"</strong> ", countAccounts(len(failed)))
		b.WriteString(msg.AllFine)
	default:
		b.WriteString(msg.AllFine)
	}
	b.WriteString("</p>\n\n")
	writeNotices(&b)

	if len(ds.Domains) > 0 {
		writeDashboard(&b, ds.Domains, ds.Accounts, now)
	}

	// Sync-Stand je Registrar; Fehler zählen zu dem, was Handlung braucht.
	if len(ds.Accounts) > 0 {
		fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionSyncs)
		b.WriteString("<ul class=\"dh-syncs\">\n")
		for _, st := range ds.Accounts {
			if st.Error != "" {
				fmt.Fprintf(&b, "<li class=\"dh-sync dh-sync-failed\"><span class=\"dh-sync-name\">%s</span> %s <span class=\"dh-sync-time\">%s</span></li>\n",
					accountLink(st), mark("problem", "✕", msg.TagSyncFailed), fmt.Sprintf(msg.SyncFailedAt, lastSuccess(st)))
			} else {
				fmt.Fprintf(&b, "<li class=\"dh-sync\"><span class=\"dh-sync-name\">%s</span> <span class=\"dh-sync-time\">%s</span></li>\n",
					accountLink(st), fmt.Sprintf(msg.SyncedAt, lastSuccess(st)))
			}
		}
		b.WriteString("</ul>\n\n")
	}

	// Braucht einen Blick
	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionAttention)
	if len(attention)+len(failed) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n\n", msg.NothingToDo)
	} else {
		b.WriteString("<ul class=\"dh-rows\">\n")
		for _, st := range failed {
			fmt.Fprintf(&b, "<li class=\"dh-row dh-row-problem\"><div class=\"dh-row-line\"><span class=\"dh-domain\">%s</span>%s</div><p class=\"dh-hint\">%s</p></li>\n",
				accountLink(st), mark("problem", "✕", msg.TagSyncFailed), fmt.Sprintf(msg.HintSyncFailed, Text(st.Error)))
		}
		for _, row := range attention {
			writeAttentionRow(&b, row, ds.Accounts)
		}
		b.WriteString("</ul>\n\n")
	}

	// Alles in Ordnung, eingeklappt und ohne Hervorhebung
	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n", msg.SectionGood)
	if len(good) == 0 {
		fmt.Fprintf(&b, "<p class=\"dh-empty\">%s</p>\n", msg.NothingGood)
	} else {
		next := good[0]
		b.WriteString("<details class=\"dh-collapsed\"><summary>")
		fmt.Fprintf(&b, msg.GoodSummary, countDomains(len(good)), Text(DisplayName(next.domain.Name)), mono(date(&next.deadline.Expires)))
		b.WriteString("</summary>\n<ul class=\"dh-rows dh-rows-plain\">\n")
		for _, row := range good {
			fmt.Fprintf(&b, "<li class=\"dh-row\"><div class=\"dh-row-line\">%s<span class=\"dh-row-meta\">%s · %s · %s</span></div></li>\n",
				domainLink(row.domain.Name), mono(date(&row.deadline.Expires)),
				mono(fmt.Sprintf(msg.DaysLeft, countDays(row.deadline.DaysLeft))), accountRef(row.domain.Account, ds.Accounts))
		}
		b.WriteString("</ul>\n</details>\n")
	}
	fmt.Fprintf(&b, "<p class=\"dh-more\">"+msg.ShowTable+"</p>\n", PageDomains)
	writeRecentChanges(&b, ds, now)
	return b.Bytes()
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

	fmt.Fprintf(b, "<li class=\"dh-row dh-row-%s\"><div class=\"dh-row-line\">%s%s<span class=\"dh-row-meta\">%s</span></div><p class=\"dh-hint\">%s</p></li>\n",
		role, domainLink(d.Name), tag, strings.Join(meta, " · "), hint)
}

func lastSuccess(st model.AccountStatus) string {
	if st.LastSuccess == nil {
		return msg.SyncNever
	}
	return mono(dateTime(st.LastSuccess))
}

// NoticesID ist die Sprungmarke des Abschnitts mit den Hinweisen; der
// Zähler in der Kopfzeile führt dorthin.
const NoticesID = "notices"

// writeNotices schreibt den leeren, versteckten Abschnitt für die Hinweise.
// notices.js holt sie über GET /api/notices und zeigt den Abschnitt nur,
// wenn es welche gibt. Die Seite selbst enthält keinen Hinweis: welche eine
// Anfrage sehen darf, entscheidet allein der Server bei jedem Abruf.
func writeNotices(b *bytes.Buffer) {
	fmt.Fprintf(b, "<section class=\"dh-notices\" data-dh-notices hidden>\n<h2 class=\"dh-label\" id=\"%s\">%s</h2>\n<div class=\"dh-notice-list\"></div>\n</section>\n\n",
		NoticesID, msg.SectionNotices)
}
