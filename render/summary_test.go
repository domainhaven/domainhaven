package render

import (
	"bytes"
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestSummarizeCountsLikeOverviewAndStats(t *testing.T) {
	t.Parallel()
	// Arrange: statsDataset am 28.11.2026, dazu eine archivierte Domain, die
	// sonst bald abliefe
	ds := statsDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "archived.example", Account: "inwx-main", Expires: day(2026, 12, 1),
		Locked: ptr(false), Source: model.SourceRegistrar, Cost: &model.Cost{Renewal: "99", Currency: "EUR"}, ArchivedAt: day(2026, 11, 1)})

	// Act
	got := Summarize(ds, fixedNow)

	// Assert
	want := Summary{
		Domains:          9,
		ExpiringSoon:     1, // soon.test
		Expired:          1, // gone.example
		NoExpiry:         3, // hand2.invalid, usd.invalid, bad.invalid
		Unlocked:         1, // soon.test
		NeedsAttention:   5,
		NextExpiry:       &SummaryExpiry{Domain: "soon.test", Expires: *day(2026, 12, 10), DaysLeft: 12},
		RenewalCost:      map[string]string{"EUR": "0.30", "USD": "12.00"},
		RenewalCostKnown: 3,
	}
	if got.Domains != want.Domains || got.ExpiringSoon != want.ExpiringSoon || got.Expired != want.Expired ||
		got.NoExpiry != want.NoExpiry || got.Unlocked != want.Unlocked || got.NeedsAttention != want.NeedsAttention ||
		got.RenewalCostKnown != want.RenewalCostKnown {
		t.Errorf("counts = %+v, want %+v", got, want)
	}
	if got.NextExpiry == nil || *got.NextExpiry != *want.NextExpiry {
		t.Errorf("next expiry = %+v, want %+v", got.NextExpiry, want.NextExpiry)
	}
	if len(got.RenewalCost) != 2 || got.RenewalCost["EUR"] != "0.30" || got.RenewalCost["USD"] != "12.00" {
		t.Errorf("renewal cost = %v", got.RenewalCost)
	}
	stats := computeStats(ActiveDataset(ds), fixedNow)
	if got.Domains != stats.Total || got.Expired != stats.Expired || got.ExpiringSoon != stats.Soon || got.NoExpiry != stats.NoExpiry {
		t.Errorf("summary %+v differs from the stats page %+v", got, stats)
	}
}

func TestSummarizeNextExpiry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		domains []model.Domain
		want    *SummaryExpiry
	}{
		{name: "none without domains"},
		{
			name: "none when every domain is expired or unknown",
			domains: []model.Domain{
				{Name: "gone.example", Expires: day(2026, 11, 1), Source: model.SourceRegistrar},
				{Name: "unknown.example", Source: model.SourceManual},
			},
		},
		{
			name: "earliest first, then by name, in Unicode",
			domains: []model.Domain{
				{Name: "later.example", Expires: day(2027, 3, 1), Source: model.SourceRegistrar},
				{Name: "zz.example", Expires: day(2027, 1, 1), Source: model.SourceRegistrar},
				{Name: "xn--mnchen-3ya.test", Expires: day(2027, 1, 1), Source: model.SourceRegistrar},
			},
			want: &SummaryExpiry{Domain: "münchen.test", Expires: *day(2027, 1, 1), DaysLeft: 34},
		},
		{
			name:    "expiring today counts",
			domains: []model.Domain{{Name: "today.example", Expires: ptr(fixedNow.Add(time.Hour)), Source: model.SourceRegistrar}},
			want:    &SummaryExpiry{Domain: "today.example", Expires: fixedNow.Add(time.Hour), DaysLeft: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			ds := model.NewDataset()
			ds.Domains = tt.domains

			// Act
			got := Summarize(ds, fixedNow).NextExpiry

			// Assert
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("next expiry = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSummarizeSync(t *testing.T) {
	t.Parallel()
	early := time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC)
	late := time.Date(2026, 11, 28, 7, 0, 30, 0, time.FixedZone("CET", 3600)) // 06:00:30 UTC
	lateUTC := late.UTC()
	tests := []struct {
		name     string
		accounts []model.AccountStatus
		want     SummarySync
	}{
		{
			name: "no registrar account",
			want: SummarySync{State: SyncStateNone, FailedAccounts: []SummaryAccount{}, NotConfiguredAccounts: []SummaryAccount{}},
		},
		{
			name: "all accounts synced",
			accounts: []model.AccountStatus{
				{ID: "inwx-main", Label: "INWX", LastAttempt: early, LastSuccess: &early},
				{ID: "ionos-main", LastAttempt: late, LastSuccess: &late},
			},
			want: SummarySync{State: SyncStateOK, LastAttempt: &lateUTC, Accounts: 2, FailedAccounts: []SummaryAccount{}, NotConfiguredAccounts: []SummaryAccount{}},
		},
		{
			name: "failed accounts by name, without the error",
			accounts: []model.AccountStatus{
				{ID: "ovh-main", Label: "OVHcloud", LastAttempt: late, Error: "401 invalid credentials"},
				{ID: "inwx-main", Label: "INWX", LastAttempt: early, LastSuccess: &early},
				{ID: "ionos-main", Label: "IONOS", LastAttempt: early, LastSuccess: &early, Error: "timeout"},
			},
			want: SummarySync{State: SyncStateFailed, LastAttempt: &lateUTC, Accounts: 3, Failed: 2, FailedAccounts: []SummaryAccount{
				{ID: "ionos-main", Name: "IONOS", LastSuccess: &early},
				{ID: "ovh-main", Name: "OVHcloud"},
			}, NotConfiguredAccounts: []SummaryAccount{}},
		},
		{
			name: "accounts no longer configured count apart and leave the state alone",
			accounts: []model.AccountStatus{
				{ID: "inwx-main", Label: "INWX", LastAttempt: early, LastSuccess: &early},
				{ID: "ionos-old", LastAttempt: early, LastSuccess: &early, NotConfigured: true, Domains: 54},
			},
			want: SummarySync{State: SyncStateOK, LastAttempt: &early, Accounts: 1, FailedAccounts: []SummaryAccount{},
				NotConfigured: 1, NotConfiguredAccounts: []SummaryAccount{{ID: "ionos-old", Name: "ionos-old", LastSuccess: &early}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			ds := model.NewDataset()
			ds.Accounts = tt.accounts

			// Act
			got := Summarize(ds, fixedNow).Sync

			// Assert
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tt.want)
			if !bytes.Equal(gotJSON, wantJSON) {
				t.Errorf("sync = %s\nwant   %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestSummaryJSONHasEveryFieldAlsoWhenEmpty(t *testing.T) {
	t.Parallel()
	// Act
	data, err := json.Marshal(Summarize(model.NewDataset(), fixedNow))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := `{"domains":0,"expiring_soon":0,"expired":0,"no_expiry":0,"unlocked":0,"needs_attention":0,"next_expiry":null,` +
		`"sync":{"state":"none","last_attempt":null,"accounts":0,"failed":0,"failed_accounts":[],"not_configured":0,"not_configured_accounts":[]},` +
		`"renewal_cost":{},"renewal_cost_known":0}`
	if string(data) != want {
		t.Errorf("json = %s\nwant   %s", data, want)
	}
}

func TestDecimal(t *testing.T) {
	t.Parallel()
	tests := []struct {
		units int64
		want  string
	}{
		{0, "0.00"},
		{1000, "0.10"},
		{120000, "12.00"},
		{123456, "12.3456"},
		{123450, "12.345"},
		{1234567800, "123456.78"},
	}
	for _, tt := range tests {
		if got := decimal(tt.units); got != tt.want {
			t.Errorf("decimal(%d) = %q, want %q", tt.units, got, tt.want)
		}
	}
}

var summaryKeyAttr = regexp.MustCompile(`data-dh-summary-key="([^"]*)"`)

func TestRegistrarsPageOffersTheDashboardKeyAtTheEnd(t *testing.T) {
	t.Parallel()
	for name, ds := range map[string]model.Dataset{"with domains": statsDataset(), "empty": model.NewDataset()} {
		t.Run(name, func(t *testing.T) {
			// Act
			pages := Pages(ds, fixedNow)
			page := string(pages[PageRegistrars])

			// Assert
			section := strings.Index(page, `<h2 class="dh-label" id="widget">// dashboard widget</h2>`)
			if section < 0 {
				t.Fatalf("no widget section:\n%s", page)
			}
			if last := strings.LastIndex(page, `<h2 class="dh-label"`); last != section {
				t.Error("widget section is not the last one")
			}
			if !strings.Contains(string(pages[PageStats]), `href="?page=registrars#widget"`) {
				t.Error("stats page does not link to the widget key")
			}
			m := summaryKeyAttr.FindStringSubmatch(page)
			if m == nil {
				t.Fatalf("no data-dh-summary-key:\n%s", page)
			}
			var texts map[string]string
			if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &texts); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"label", "copy", "copied", "copyFailed", "reset", "resetConfirm", "resetting", "resetDone", "loading", "unreachable", "failed"} {
				if texts[key] == "" {
					t.Errorf("text %q missing", key)
				}
			}
			if _, ok := texts["open"]; ok {
				t.Error("the key has an open button")
			}
			if !strings.Contains(texts["failed"], "{status}") {
				t.Errorf("failed text lacks {status}: %q", texts["failed"])
			}
		})
	}
}
