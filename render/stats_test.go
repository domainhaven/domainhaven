package render

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func day(y int, m time.Month, d int) *time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &t
}

// fixedNow ist der 28. November 2026, 09:00 UTC.
func statsDataset() model.Dataset {
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "gone.example", Account: "inwx-main", Expires: day(2026, 11, 20), Source: model.SourceRegistrar},
		{Name: "soon.test", Account: "inwx-main", Expires: day(2026, 12, 10), Locked: ptr(false), AutoRenew: ptr(false), Source: model.SourceRegistrar},
		{Name: "dec.test", Account: "inwx-main", Expires: day(2026, 12, 30), Locked: ptr(true), AutoRenew: ptr(true), Created: day(2019, 4, 30), Source: model.SourceRegistrar},
		{Name: "last.example", Account: "ionos-main", Expires: day(2027, 10, 31), Locked: ptr(true), AutoRenew: ptr(true), Source: model.SourceRegistrar},
		{Name: "later.example", Account: "ionos-main", Expires: day(2027, 11, 1), Locked: ptr(true), AutoRenew: ptr(false), Source: model.SourceRegistrar},
		{Name: "hand.invalid", Account: "Hetzner", Source: model.SourceManual,
			Cost: &model.Cost{Renewal: "0.10", Currency: "EUR"},
			RDAP: &model.RDAPInfo{Registered: day(1995, 8, 31), Expires: day(2027, 2, 10)}},
		{Name: "hand2.invalid", Account: "Hetzner", Source: model.SourceManual, Cost: &model.Cost{Renewal: "0.2", Currency: "EUR"}},
		{Name: "usd.invalid", Account: "Hetzner", Source: model.SourceManual, Cost: &model.Cost{Renewal: "12", Currency: "USD"}},
		{Name: "bad.invalid", Account: "Hetzner", Source: model.SourceManual, Cost: &model.Cost{Renewal: "1e3", Currency: "EUR"}},
	}
	return ds
}

func TestStatsCountsExpiriesPerMonthFromTheCurrentMonth(t *testing.T) {
	t.Parallel()
	// Act
	s := computeStats(statsDataset(), fixedNow)

	// Assert
	if len(s.Months) != 12 || !s.Months[0].Start.Equal(*day(2026, 11, 1)) || !s.Months[11].Start.Equal(*day(2027, 10, 1)) {
		t.Fatalf("months from %v to %v", s.Months[0].Start, s.Months[len(s.Months)-1].Start)
	}
	if s.Months[1].Count != 2 || s.Months[1].Soon != 1 {
		t.Errorf("December: %+v, want 2 with 1 soon", s.Months[1])
	}
	if s.Months[3].Count != 1 || s.Months[11].Count != 1 {
		t.Errorf("February %+v, October %+v, want 1 each", s.Months[3], s.Months[11])
	}
	got := []int{s.Expired, s.Soon, s.InWindow, s.Later, s.NoExpiry}
	if want := []int{1, 1, 4, 1, 3}; !slices.Equal(got, want) {
		t.Errorf("expired, soon, in window, later, unknown = %v, want %v", got, want)
	}
}

func TestStatsGroupsByAccountAndTopLevelDomainLargestFirst(t *testing.T) {
	t.Parallel()
	// Act
	s := computeStats(statsDataset(), fixedNow)

	// Assert
	wantAccounts := []countBucket{{"Hetzner", 4}, {"inwx-main", 3}, {"ionos-main", 2}}
	if !slices.Equal(s.ByAccount, wantAccounts) || s.Accounts != 3 {
		t.Errorf("accounts = %v (%d), want %v", s.ByAccount, s.Accounts, wantAccounts)
	}
	wantTLDs := []countBucket{{"invalid", 4}, {"example", 3}, {"test", 2}}
	if !slices.Equal(s.ByTLD, wantTLDs) {
		t.Errorf("TLDs = %v, want %v", s.ByTLD, wantTLDs)
	}
}

func TestStatsSumsKnownCostsPerAccountAndCurrencyWithoutRounding(t *testing.T) {
	t.Parallel()
	// Act
	s := computeStats(statsDataset(), fixedNow)

	// Assert
	if s.CostKnown != 3 {
		t.Errorf("known costs = %d, want 3 (the unparsable one is unknown)", s.CostKnown)
	}
	want := []accountCost{{Account: "Hetzner", Amounts: []money{{"EUR", 3000}, {"USD", 120000}}}}
	if len(s.Costs) != 1 || !slices.Equal(s.Costs[0].Amounts, want[0].Amounts) || s.Costs[0].Account != "Hetzner" {
		t.Errorf("costs = %+v, want %+v", s.Costs, want)
	}
	if got := s.CostTotals[0].String(); got != "€0.30" {
		t.Errorf("EUR total = %q, want €0.30", got)
	}
}

func TestRenewalMoneyRejectsWhatIsNotAPlainAmount(t *testing.T) {
	t.Parallel()
	for _, renewal := range []string{"", "1.23456", "-5", "1,50", "abc", ".5", "1e3"} {
		// Act
		_, ok := renewalMoney(model.Domain{Cost: &model.Cost{Renewal: renewal, Currency: "EUR"}})

		// Assert
		if ok {
			t.Errorf("%q accepted", renewal)
		}
	}
}

func TestStatsCountsLockAndAutoRenewWithUnknowns(t *testing.T) {
	t.Parallel()
	// Act
	s := computeStats(statsDataset(), fixedNow)

	// Assert
	if s.Lock != (triState{Yes: 3, No: 1, Unknown: 5}) {
		t.Errorf("lock = %+v", s.Lock)
	}
	if s.AutoRenew != (triState{Yes: 2, No: 2, Unknown: 5}) {
		t.Errorf("auto-renew = %+v", s.AutoRenew)
	}
}

func TestStatsTakesRegistrationFromRegistrarOrRDAPAndSortsOldestFirst(t *testing.T) {
	t.Parallel()
	// Act
	s := computeStats(statsDataset(), fixedNow)

	// Assert
	if want := []countBucket{{"1990", 1}, {"2010", 1}}; !slices.Equal(s.Decades, want) || s.RegisteredKnown != 2 {
		t.Errorf("decades = %v (%d known), want %v", s.Decades, s.RegisteredKnown, want)
	}
	if s.Domains[0].Domain.Name != "hand.invalid" || s.Domains[1].Domain.Name != "dec.test" || s.Domains[2].Registered != nil {
		t.Errorf("order: %s, %s, %s", s.Domains[0].Domain.Name, s.Domains[1].Domain.Name, s.Domains[2].Domain.Name)
	}
}

func TestAgeCountsOnlyFullYears(t *testing.T) {
	t.Parallel()
	// Arrange
	reg := *day(1995, 11, 29)

	// Act
	before := ageYears(reg, *day(2026, 11, 28))
	on := ageYears(reg, *day(2026, 11, 29))

	// Assert
	if before != 30 || on != 31 {
		t.Errorf("age = %d before and %d on the anniversary, want 30 and 31", before, on)
	}
}

func TestStatsPageColoursOnlyWhatNeedsALook(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(statsDataset(), fixedNow)[PageStats])

	// Assert
	for _, want := range []string{
		"domainhaven stats",
		"9 domains in 3 accounts. 4 expire in the next 12 months. <strong class=\"dh-alarm\">1 within 30 days, 1 already expired.</strong>",
		`<li class="dh-month dh-month-soon">`,
		`<li class="dh-month dh-month-problem">`,
		`<rect class="dh-fill-problem" x="0" y="50" width="10" height="50">`,
		`<rect class="dh-fill-problem" x="33.33" y="0" width="11.11" height="10">`,
		"Known for 3 of 9 domains.",
		`<span class="dh-mark dh-mark-problem"><span aria-hidden="true">✕</span> 1 unlocked</span>`,
		"2 on · 2 off · 5 unknown",
		"<td class=\"dh-num\"><span class=\"dh-mono\">31 years</span></td>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(page, "style=") {
		t.Error("the page uses a style attribute")
	}
}

func TestStatsPageEscapesAccountNames(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "x.example", Account: `<script>alert(1)</script>`, Source: model.SourceManual}}

	// Act
	page := string(Pages(ds, fixedNow)[PageStats])

	// Assert
	if strings.Contains(page, "<script>") {
		t.Errorf("account name not escaped:\n%s", page)
	}
}

func TestStatsPageWithoutDomainsPointsToAddDomain(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(model.NewDataset(), fixedNow)[PageStats])

	// Assert
	if !strings.Contains(page, "?page=add-domain") || strings.Contains(page, "dh-months") {
		t.Errorf("unexpected page:\n%s", page)
	}
}

func TestMoneyFormatsAmountsTheEnGBWay(t *testing.T) {
	t.Parallel()
	cases := map[[2]string]string{
		{"1234.50", "EUR"}:    "€1,234.50",
		{"12.00", "GBP"}:      "£12.00",
		{"9.99", "USD"}:       "US$9.99",
		{"1234567.10", "CHF"}: "CHF 1,234,567.10",
		{"0.1234", "EUR"}:     "€0.1234",
	}
	for in, want := range cases {
		// Act
		got := Money(in[0], in[1])

		// Assert
		if got != want {
			t.Errorf("Money(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestStatsSumsRecordedRenewalsPerYear(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.Dataset{Prices: map[string][]model.PriceSnapshot{
		"a.invalid": {
			{At: time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC), Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "0.10", Currency: "EUR"},
			{At: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "0.10", Currency: "EUR"},
		},
		"b.invalid": {
			{At: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "99.00", Currency: "EUR"},
			{At: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "0.20", Currency: "EUR"},
		},
	}}

	// Act
	got := renewalsPerYear(ds.Prices)

	// Assert
	if len(got) != 2 || got[0].Year != 2026 || got[0].Count != 2 || got[0].Amounts[0].String() != "€0.30" || got[1].Year != 2025 {
		t.Errorf("renewals = %+v", got)
	}
}
