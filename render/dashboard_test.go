package render

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func inDays(n int) *time.Time { return ptr(fixedNow.AddDate(0, 0, n)) }

func dashboardDataset(expiries map[string]*time.Time) model.Dataset {
	ds := model.NewDataset()
	for name, e := range expiries {
		ds.Domains = append(ds.Domains, model.Domain{Name: name, Account: "inwx-main", Expires: e, Locked: ptr(true), AutoRenew: ptr(true), Source: model.SourceRegistrar})
	}
	ds.Accounts = []model.AccountStatus{{ID: "inwx-main", Adapter: "inwx", Label: "INWX", LastSuccess: ptr(fixedNow), Domains: len(ds.Domains)}}
	return ds
}

func dashboardOf(t *testing.T, ds model.Dataset) string {
	t.Helper()
	page := string(Pages(ds, fixedNow)[PageOverview])
	end := strings.Index(page, msg.SectionSyncs)
	if end < 0 {
		t.Fatalf("no registrars section:\n%s", page)
	}
	return page[:end]
}

func TestBucketForUsesTheNamedThresholds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		days  int
		known bool
		want  expiryBucket
	}{
		{0, false, bucketUnknown},
		{-1, true, bucketExpired},
		{0, true, bucketImminent},
		{ImminentDays, true, bucketImminent},
		{ImminentDays + 1, true, bucketComing},
		{ComingDays, true, bucketComing},
		{ComingDays + 1, true, bucketLater},
	}
	for _, c := range cases {
		// Act
		got := bucketFor(model.Deadline{DaysLeft: c.days}, c.known)

		// Assert
		if got != c.want {
			t.Errorf("bucketFor(%d, %v) = %d, want %d", c.days, c.known, got, c.want)
		}
	}
}

func TestDashboardCountsEveryBucketAndMarksOnlyWhatNeedsAction(t *testing.T) {
	t.Parallel()
	// Arrange: sampleDataset hat je eine abgelaufene, bald fällige, späte und unbekannte Domain
	ds := sampleDataset()

	// Act
	page := dashboardOf(t, ds)

	// Assert
	for _, want := range []string{
		"// expiry",
		`<a href="?page=deadlines&amp;status=expired"><span class="dh-mark dh-mark-problem"><span aria-hidden="true">✕</span> 1 expired</span></a>`,
		`<a href="?page=deadlines&amp;status=soon"><span class="dh-mark dh-mark-soon"><span aria-hidden="true">▲</span> 1 within 30 days</span></a>`,
		`<li class="dh-bucket dh-bucket-empty">`, `<span class="dh-mono">0 in 31–90 days</span>`,
		`<span class="dh-mono">1 after 90 days</span>`,
		`<p class="dh-chart-note">1 domain without a known expiry date, not counted here.</p>`,
		`class="dh-fill-problem"`, `class="dh-fill-soon"`, `class="dh-fill-later"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("dashboard lacks %q:\n%s", want, page)
		}
	}
}

func TestDashboardWithoutFindingsStaysPlain(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := dashboardDataset(map[string]*time.Time{"a.example": inDays(60), "b.example": inDays(200)})

	// Act
	page := dashboardOf(t, ds)

	// Assert
	for _, unwanted := range []string{"dh-mark", "dh-fill-problem", "dh-fill-soon", "dh-row-soon", "expired", "status="} {
		if strings.Contains(page, unwanted) {
			t.Errorf("dashboard without findings contains %q:\n%s", unwanted, page)
		}
	}
	if !strings.Contains(page, `<span class="dh-mono">0 within 30 days</span>`) || !strings.Contains(page, `<span class="dh-mono">1 in 31–90 days</span>`) {
		t.Errorf("plain counts missing:\n%s", page)
	}
}

func TestDashboardLeavesOutArchivedDomains(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := dashboardDataset(map[string]*time.Time{"kept.example": inDays(200), "old.example": inDays(5)})
	for i := range ds.Domains {
		if ds.Domains[i].Name == "old.example" {
			ds.Domains[i].ArchivedAt = ptr(fixedNow)
		}
	}

	// Act
	page := dashboardOf(t, ds)

	// Assert
	if strings.Contains(page, "old&#46;example") || !strings.Contains(page, "0 within 30 days") {
		t.Errorf("archived domain counted:\n%s", page)
	}
}

func TestDashboardWithOnlyUnknownExpiriesHasNoBarAndNoUpcoming(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := dashboardDataset(map[string]*time.Time{"a.example": nil})

	// Act
	page := dashboardOf(t, ds)

	// Assert
	if strings.Contains(page, "dh-expiry-bar") || !strings.Contains(page, "No upcoming expiry is known.") || !strings.Contains(page, "1 domain without a known expiry date") {
		t.Errorf("dashboard:\n%s", page)
	}
}

func TestTimelineCountsMonthsMarksTodayAndPointsToLaterExpiries(t *testing.T) {
	t.Parallel()
	// Arrange: fixedNow ist der 28. November 2026, 9 Uhr
	ds := dashboardDataset(map[string]*time.Time{
		"dec.example":  ptr(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)),
		"jan.example":  ptr(time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC)),
		"far.example":  ptr(time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC)),
		"gone.example": inDays(-2),
		"oct.example":  ptr(time.Date(2027, 10, 31, 0, 0, 0, 0, time.UTC)),
	})

	// Act
	page := dashboardOf(t, ds)

	// Assert
	for _, want := range []string{
		"// next 12 months",
		`aria-label="Expiries per month, next 12 months"`,
		// Monat mit Domain innerhalb von 30 Tagen trägt das Zeichen
		`<span class="dh-timeline-label">Dec<span class="dh-visually-hidden"> 2026</span></span><span class="dh-timeline-count"><span class="dh-mark dh-mark-soon"><span aria-hidden="true">▲</span> 1</span>`,
		`<span class="dh-timeline-label">Jan<span class="dh-timeline-year">2027</span></span><span class="dh-timeline-count">1<span class="dh-visually-hidden"> expiring</span>`,
		`<li class="dh-timeline-month dh-timeline-empty"><span class="dh-timeline-label">Nov<span class="dh-timeline-year">2026</span></span><span class="dh-timeline-count">0`,
		`Later: 1. More in the <a href="?page=stats">stats</a>.`,
		// heute: Monat 0, 27 Tage und 9 Stunden von 30 Tagen
		`<rect class="dh-fill-today" x="90"`,
		// 16. Dezember: Monat 1, 15 von 31 Tagen
		`<rect class="dh-fill-soon" x="` + svgNum(100+15.0/31*100) + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("timeline lacks %q:\n%s", want, page)
		}
	}
	if strings.Count(page, `<li class="dh-timeline-month`) != statsMonths {
		t.Errorf("want %d months:\n%s", statsMonths, page)
	}
}

func TestTimelineStacksExpiriesThatAreClose(t *testing.T) {
	t.Parallel()
	// Arrange: fünf Domains am selben Tag, mehr als es Spuren gibt
	day := ptr(time.Date(2027, 3, 10, 0, 0, 0, 0, time.UTC))
	ds := dashboardDataset(map[string]*time.Time{"a.example": day, "b.example": day, "c.example": day, "d.example": day, "e.example": day})

	// Act
	page := dashboardOf(t, ds)

	// Assert: vier Spuren von unten, die fünfte liegt auf der obersten
	for lane, count := range []int{1, 1, 1, 2} {
		y := fmt.Sprintf(`y="%d" width="%d" height="%d"`, timelineHeight-3-(lane+1)*timelineLaneH, timelineMark, timelineLaneH-1)
		if got := strings.Count(page, y); got != count {
			t.Errorf("lane %d: %d marks, want %d:\n%s", lane, got, count, page)
		}
	}
}

func TestNextExpiriesListsTheEarliestFiveWithLinks(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := dashboardDataset(map[string]*time.Time{
		"one.example": inDays(3), "two.example": inDays(40), "three.example": inDays(41),
		"four.example": inDays(100), "five.example": inDays(300), "six.example": inDays(301),
		"gone.example": inDays(-1),
	})

	// Act
	page := dashboardOf(t, ds)
	_, next, found := strings.Cut(page, "// next to expire")

	// Assert
	if !found {
		t.Fatalf("no next-to-expire section:\n%s", page)
	}
	order := []string{
		`<li class="dh-row dh-row-soon"><div class="dh-row-line"><a class="dh-domain" href="?page=domain-one.example">one&#46;example</a><span class="dh-mark dh-mark-soon"><span aria-hidden="true">▲</span> 3 days left</span>`,
		`<li class="dh-row"><div class="dh-row-line"><a class="dh-domain" href="?page=domain-two.example">two&#46;example</a><span class="dh-row-meta"><span class="dh-mono">`,
		"three&#46;example", "four&#46;example", "five&#46;example",
		`<a href="?page=deadlines">All domains by expiry</a>`,
	}
	last := -1
	for _, want := range order {
		i := strings.Index(next[last+1:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", want, next)
		}
		last += 1 + i
	}
	if strings.Contains(next, "six&#46;example") || strings.Contains(next, "gone&#46;example") {
		t.Errorf("list holds more than the next five upcoming:\n%s", next)
	}
	if !strings.Contains(next, "40 days left") || !strings.Contains(next, `<a href="?page=account-inwx-main">INWX</a>`) {
		t.Errorf("meta missing:\n%s", next)
	}
}

func TestOverviewWithoutDomainsHasNoDashboard(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(model.NewDataset(), fixedNow)[PageOverview])

	// Assert
	if strings.Contains(page, "// expiry") {
		t.Errorf("empty overview shows the dashboard:\n%s", page)
	}
}
