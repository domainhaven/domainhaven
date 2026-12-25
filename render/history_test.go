package render

import (
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// historyDataset ist sampleDataset mit begonnenem Verlauf für late.example.
func historyDataset() model.Dataset {
	ds := sampleDataset()
	since := fixedNow.AddDate(0, -2, 0)
	ds.HistorySince = &since
	day := func(n int) time.Time { return fixedNow.AddDate(0, 0, -n) }
	changed := func(n int, field, from, to string) model.Change {
		return model.Change{At: day(n), Event: model.ChangeUpdated, Field: field, Old: from, New: to, Account: "inwx-main", Source: model.SourceRegistrar}
	}
	ds.Changes = map[string][]model.Change{
		"late.example": {
			{At: day(50), Event: model.ChangeAdded, Account: "inwx-main", Source: model.SourceRegistrar},
			changed(40, model.ChangeFieldExpires, "2027-03-01T00:00:00Z", "2028-03-01T00:00:00Z"),
			changed(30, model.ChangeFieldLocked, "true", "false"),
			changed(20, model.ChangeFieldAutoRenew, "", "true"),
			changed(10, model.ChangeFieldAccount, "inwx-old", "inwx-main"),
			changed(9, model.ChangeFieldNameservers, "ns1.example-net.test", "ns1.xn--mnchen-3ya.test, ns2.example-net.test"),
			{At: day(8), Event: model.ChangeUpdated, Field: model.ChangeFieldContacts, New: "registrant, technical"},
			changed(7, model.ChangeFieldNotes, "", "<b>moved</b>"),
			changed(6, model.ChangeFieldStatus, "ok", "clientHold"),
			{At: day(5), Event: model.ChangeArchived},
			{At: day(4), Event: model.ChangeRestored},
		},
		"gone.example": {{At: day(2), Event: model.ChangeRemoved, Account: "inwx-main", Source: model.SourceRegistrar}},
		"old.example":  {{At: day(1), Event: model.ChangeRemoved}},
	}
	ds.Prices = map[string][]model.PriceSnapshot{"late.example": {
		{At: day(50), Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "9.90", Currency: "EUR", Account: "inwx-main"},
		{At: day(3), Event: model.PriceChanged, Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR", Account: "inwx-main"},
	}}
	return ds
}

func TestDetailPageShowsTheHistoryWithOldAndNewValues(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := historyDataset()

	// Act
	page := string(Pages(ds, fixedNow)["domain-late.example"])

	// Assert
	for _, want := range []string{
		msg.History.Section,
		`DomainHaven keeps track of changes since <span class="dh-mono">28 Sep 2026</span>`,
		`Added under INWX`,
		`Expiry date <span class="dh-mono">1 Mar 2027</span> → <span class="dh-mono">1 Mar 2028</span>`,
		`Lock <span class="dh-mono">locked</span> → <span class="dh-mono">unlocked</span>`,
		`Auto-renew – → <span class="dh-mono">on</span>`,
		`Account <span class="dh-mono">inwx&#45;old</span> → <span class="dh-mono">INWX</span>`,
		`Name servers <span class="dh-mono">ns1&#46;example&#45;net&#46;test</span> → <span class="dh-mono">ns1&#46;münchen&#46;test, ns2&#46;example&#45;net&#46;test</span>`,
		`Contacts changed: Registrant, Tech`,
		`Notes – → <q>&#60;b&#62;moved&#60;&#47;b&#62;</q>`,
		`Status <span class="dh-mono">ok</span> → <span class="dh-mono">clientHold</span>`,
		`>Archived<`,
		`>Restored from the archive<`,
		`Renewal price <span class="dh-mono">&#8364;9&#46;90</span> → <span class="dh-mono">&#8364;12&#46;90</span>`,
		`<span class="dh-mono">25 Nov 2026</span> · INWX</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page lacks %q:\n%s", want, page)
		}
	}
	newest := strings.Index(page, "Renewal price <span")
	oldest := strings.Index(page, "Added under INWX")
	if newest < 0 || oldest < 0 || newest > oldest {
		t.Errorf("history is not newest first")
	}
	if strings.Contains(page, "<b>moved</b>") {
		t.Errorf("notes are not escaped")
	}
}

func TestDetailPageSaysWhenNothingChangedSinceTheStart(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	since := fixedNow
	ds.HistorySince = &since

	// Act
	page := string(Pages(ds, fixedNow)["domain-soon.example"])

	// Assert
	if !strings.Contains(page, "No changes since ") || strings.Contains(page, msg.History.NotStarted) {
		t.Errorf("detail page lacks the empty history note:\n%s", page)
	}
}

func TestOverviewListsRecentChangesWithLinksOnlyToListedDomains(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := historyDataset()

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert
	for _, want := range []string{
		msg.History.SectionRecent,
		`<span class="dh-domain">old&#46;example</span><span>No longer listed</span>`,
		`<a class="dh-domain" href="?page=domain-gone.example">gone&#46;example</a><span>No longer listed under INWX</span>`,
		`Restored from the archive`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "Renewal price") || strings.Contains(page, "Expiry date") {
		t.Errorf("overview shows prices or changes older than %d days", recentDays)
	}
	if _, recent, _ := strings.Cut(page, msg.History.SectionRecent); strings.Count(recent, "<li class=\"dh-row\"><div class=\"dh-row-line\"><") > recentMax {
		t.Errorf("overview shows more than %d recent changes", recentMax)
	}
}

func TestOverviewLeavesOutRecentChangesWhenThereAreNone(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert
	if strings.Contains(page, msg.History.SectionRecent) {
		t.Errorf("overview shows an empty recent changes section")
	}
}

func TestOverviewLeavesOutChangesOfArchivedDomains(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := historyDataset()
	for i := range ds.Domains {
		if ds.Domains[i].Name == "late.example" {
			ds.Domains[i].ArchivedAt = ptr(fixedNow)
		}
	}

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert
	if strings.Contains(page, "late&#46;example") {
		t.Errorf("overview shows changes of an archived domain:\n%s", page)
	}
}

func TestHistoryTextCoversUnknownValuesAndRenewals(t *testing.T) {
	t.Parallel()
	// Arrange
	at := fixedNow
	until := fixedNow.AddDate(1, 0, 0)
	entries := []model.HistoryEntry{
		{Change: &model.Change{At: at, Event: model.ChangeAdded}},
		{Change: &model.Change{At: at, Event: model.ChangeUpdated, Field: "future", Old: "a", New: "b"}},
		{Change: &model.Change{At: at, Event: model.ChangeUpdated, Field: model.ChangeFieldContacts, New: "billing"}},
		{Change: &model.Change{At: at, Event: model.ChangeUpdated, Field: model.ChangeFieldCreated, New: "not a date"}},
		{Price: &model.PriceSnapshot{At: at, Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "9.90", Currency: "EUR", Expires: &until}},
		{Price: &model.PriceSnapshot{At: at, Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "9.90", Currency: "EUR"}},
		{Price: &model.PriceSnapshot{At: at, Event: model.PriceChanged, Kind: model.PriceTransfer, Amount: "5.00", Currency: "EUR"}},
	}

	// Act
	var got []string
	for _, e := range entries {
		got = append(got, historyText(e, nil))
	}

	// Assert
	want := []string{
		"Added",
		`future <span class="dh-mono">a</span> → <span class="dh-mono">b</span>`,
		"Contacts changed: billing",
		`Registration date – → <span class="dh-mono">not a date</span>`,
		`Renewed until <span class="dh-mono">28 Nov 2027</span> at <span class="dh-mono">&#8364;9&#46;90</span>`,
		`Renewed at <span class="dh-mono">&#8364;9&#46;90</span>`,
		`Transfer price – → <span class="dh-mono">&#8364;5&#46;00</span>`,
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
}
