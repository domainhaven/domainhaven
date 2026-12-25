package render

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

var archivedTime = time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)

// archiveDataset ist sampleDataset mit einer archivierten Domain, die bald
// abläuft und entsperrt ist: ohne Archiv bräuchte sie einen Blick.
func archiveDataset() model.Dataset {
	ds := sampleDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "letgo.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(0, 0, 5)),
		Locked: ptr(false), Cost: &model.Cost{Renewal: "99.00", Currency: "EUR"}, Source: model.SourceRegistrar, ArchivedAt: ptr(archivedTime)})
	ds.Prices = map[string][]model.PriceSnapshot{
		"letgo.example": {{At: fixedNow.AddDate(-1, 0, 0), Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "99.00", Currency: "EUR", Source: model.SourceRegistrar}},
		"late.example":  {{At: fixedNow.AddDate(-1, 0, 0), Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "10.00", Currency: "EUR", Source: model.SourceRegistrar}},
	}
	return ds
}

const letgo = "letgo&#46;example"

func TestArchivedDomainsAreLeftOutOfOverviewDeadlinesStatsAndAccountPages(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(archiveDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageOverview, PageDeadlines, PageStats, PageManual, AccountPage("inwx-main")} {
		if strings.Contains(string(pages[name]), letgo) {
			t.Errorf("%s shows the archived domain", name)
		}
	}
	if stats := string(pages[PageStats]); strings.Contains(stats, "99&#46;00") {
		t.Error("stats count the cost or renewal of the archived domain")
	}
	if account := string(pages[AccountPage("inwx-main")]); !strings.Contains(account, "1 domain of this account archived") {
		t.Errorf("account page lacks the archive note:\n%s", account)
	}
}

func TestDomainsPageKeepsArchivedRowsForTheFilterAndCountsTheOthers(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(archiveDataset(), fixedNow)[PageDomains])

	// Assert
	attrs := rowAttrs(t, page, "letgo.example")
	if attrs["archived"] != "yes" {
		t.Errorf("archived row attrs = %v", attrs)
	}
	if other := rowAttrs(t, page, "late.example"); other["archived"] != "" {
		t.Errorf("active row marked archived: %v", other)
	}
	if !strings.Contains(page, "4 domains from") || !strings.Contains(page, "1 domain archived") {
		t.Errorf("lead does not count the active and archived domains:\n%s", page)
	}
	if !strings.Contains(page, `<span class="dh-sld">letgo</span><span class="dh-tld">&#46;example</span></a> <span class="dh-muted">archived</span>`) {
		t.Error("archived row lacks its mark")
	}
	texts, _, ok := listTexts(t, page)
	if !ok || texts["show"] == nil || texts["showArchived"] == nil {
		t.Errorf("list texts lack the show filter: %v", texts)
	}
}

func TestDomainsPageWithoutArchivedDomainsHasNoArchiveNote(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageDomains])

	// Assert
	if strings.Contains(page, "archived: hidden here") {
		t.Error("archive note on a page without archived domains")
	}
}

func archiveAttr(t *testing.T, page string) archiveData {
	t.Helper()
	m := regexp.MustCompile(`data-dh-archive="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no data-dh-archive in:\n%s", page)
	}
	var data archiveData
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDetailPageOffersArchiveOrRestore(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(archiveDataset(), fixedNow)
	archived := string(pages["domain-letgo.example"])
	active := string(pages["domain-late.example"])

	// Assert
	if data := archiveAttr(t, archived); data.Domain != "letgo.example" || !data.Archived || data.Texts.Restore == "" {
		t.Errorf("archived page data = %+v", data)
	}
	if !strings.Contains(archived, "Archived on <span class=\"dh-mono\">20 Nov 2026, 08:30 UTC</span>") {
		t.Errorf("archived page lacks the note with the date:\n%s", archived)
	}
	if data := archiveAttr(t, active); data.Domain != "late.example" || data.Archived {
		t.Errorf("active page data = %+v", data)
	}
	if strings.Contains(active, "Archived on") {
		t.Error("active page says it is archived")
	}
	for _, page := range []string{archived, active} {
		if !strings.Contains(page, "You can restore it at any time.") {
			t.Error("detail page lacks the archive lead")
		}
	}
}

func TestDetailPageIsActiveWhileOneRecordIsActive(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	ds.Domains = []model.Domain{
		{Name: "two.example", Account: "a", Source: model.SourceRegistrar, ArchivedAt: ptr(archivedTime)},
		{Name: "two.example", Account: "b", Source: model.SourceRegistrar},
	}

	// Act
	page := string(Pages(ds, fixedNow)["domain-two.example"])

	// Assert
	if data := archiveAttr(t, page); data.Archived {
		t.Error("partly archived domain shown as archived")
	}
}

func TestActiveDatasetKeepsHistoryOfRemovedAndPartlyArchivedNames(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := archiveDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "late.example", Account: "other", ArchivedAt: ptr(archivedTime)})
	ds.Prices["removed.example"] = []model.PriceSnapshot{{Kind: model.PriceRenewal, Amount: "1.00", Currency: "EUR"}}

	// Act
	active := ActiveDataset(ds)

	// Assert
	if len(active.Domains) != 4 {
		t.Errorf("domains = %d, want 4", len(active.Domains))
	}
	if _, ok := active.Prices["letgo.example"]; ok {
		t.Error("history of the archived name kept")
	}
	for _, name := range []string{"late.example", "removed.example"} {
		if _, ok := active.Prices[name]; !ok {
			t.Errorf("history of %s dropped", name)
		}
	}
	if len(ds.Domains) != 6 || len(ds.Prices) != 3 {
		t.Error("ActiveDataset changed its input")
	}
}

func TestActiveDatasetWithoutArchivedDomainsIsUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()

	// Act
	active := ActiveDataset(ds)

	// Assert
	if len(active.Domains) != len(ds.Domains) || &active.Domains[0] != &ds.Domains[0] {
		t.Error("dataset without archived domains was copied or changed")
	}
}

func TestArchivedDomainsCarryNoSoonOrExpiredMark(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	ds.Domains = []model.Domain{
		{Name: "soon.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(0, 0, 10)), Source: model.SourceRegistrar, ArchivedAt: ptr(archivedTime)},
		{Name: "gone.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(0, 0, -3)), Source: model.SourceRegistrar, ArchivedAt: ptr(archivedTime)},
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	for _, name := range []string{PageDomains, "domain-soon.example", "domain-gone.example"} {
		if page := string(pages[name]); strings.Contains(page, "dh-mark-soon") || strings.Contains(page, "dh-mark-problem") {
			t.Errorf("%s marks an archived domain:\n%s", name, page)
		}
	}
	// days.js schreibt die Tage ohne Marke, wenn data-dh-plain gesetzt ist
	if !strings.Contains(string(pages["domain-soon.example"]), `<span data-dh-left data-dh-until="2026&#45;12&#45;08T09&#58;00&#58;00Z" data-dh-plain></span>`) || strings.Contains(string(pages["domain-gone.example"]), "data-dh-state") {
		t.Errorf("detail pages do not ask for plain days left:\n%s", pages["domain-soon.example"])
	}
}
