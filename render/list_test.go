package render

import (
	"encoding/json"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

var rowDataPattern = regexp.MustCompile(`<span class="dh-row-data" data-dh-row[^>]*></span>`)

// rowAttrs liest die data-dh-*-Attribute der Zeile von name, entschlüsselt.
func rowAttrs(t *testing.T, page, name string) map[string]string {
	t.Helper()
	attrPattern := regexp.MustCompile(`data-dh-([a-z-]+)(?:="([^"]*)")?`)
	for _, span := range rowDataPattern.FindAllString(page, -1) {
		attrs := map[string]string{}
		for _, m := range attrPattern.FindAllStringSubmatch(span, -1) {
			attrs[m[1]] = html.UnescapeString(m[2])
		}
		if attrs["name"] == name {
			return attrs
		}
	}
	t.Fatalf("no row data for %s in:\n%s", name, page)
	return nil
}

// listTexts liest das JSON aus data-dh-list; ok ist false ohne das Attribut.
func listTexts(t *testing.T, page string) (texts map[string]any, raw string, ok bool) {
	t.Helper()
	const attr = `data-dh-list="`
	start := strings.Index(page, attr)
	if start < 0 {
		return nil, "", false
	}
	raw = page[start+len(attr):]
	raw, _, _ = strings.Cut(raw, `"`)
	if err := json.Unmarshal([]byte(html.UnescapeString(raw)), &texts); err != nil {
		t.Fatalf("data-dh-list is not JSON: %v", err)
	}
	return texts, raw, true
}

func TestDomainsAndDeadlinesCarryTheListTexts(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageDomains, PageDeadlines} {
		texts, raw, ok := listTexts(t, string(pages[name]))
		if !ok {
			t.Fatalf("%s has no data-dh-list", name)
		}
		if strings.ContainsAny(raw, "<>_*`{}'") {
			t.Errorf("%s: attribute is not fully escaped: %s", name, raw)
		}
		if texts["search"] != msg.ListUI.Search || texts["count"] != msg.ListUI.Count {
			t.Errorf("%s: texts = %v", name, texts)
		}
		sources, _ := texts["sources"].(map[string]any)
		if sources["api"] != msg.SourceAPI || sources["manual-rdap"] != msg.SourceManualRDAP {
			t.Errorf("%s: sources = %v", name, sources)
		}
	}
}

func TestListControlsStayOffOtherPages(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageOverview, PageManual, PageStats, PageRegistrars, AccountPage("inwx-main")} {
		if _, _, ok := listTexts(t, string(pages[name])); ok {
			t.Errorf("%s has list controls", name)
		}
	}
}

func TestEmptyDomainsPageHasNoListControls(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(model.NewDataset(), fixedNow)[PageDomains])

	// Assert
	if _, _, ok := listTexts(t, page); ok {
		t.Errorf("empty page has list controls:\n%s", page)
	}
}

func TestDomainTableHeadersNameTheSortKeys(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	keys := regexp.MustCompile(`data-dh-sort="([a-z]+)"`)
	want := map[string][]string{
		PageDomains:   {sortName, sortAccount, sortExpiry, sortDays, sortPrice},
		PageDeadlines: {sortExpiry, sortDays, sortName, sortAccount},
	}
	for name, order := range want {
		var got []string
		for _, m := range keys.FindAllStringSubmatch(string(pages[name]), -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, order) {
			t.Errorf("%s: sort keys = %v, want %v", name, got, order)
		}
	}
}

func TestDomainTableKeepsItsAlignment(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageDomains])

	// Assert
	if !strings.Contains(page, "\n|---|---|---|---:|---|---:|\n") {
		t.Errorf("alignment row changed:\n%s", page)
	}
}

func TestRowDataCarriesFiltersAndSortValues(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	ds.Domains[0].Prices = []model.Price{{Kind: model.PriceRenewal, Amount: "12.5", Currency: "EUR", VAT: model.VATIncluded}}

	// Act
	page := string(Pages(ds, fixedNow)[PageDomains])

	// Assert
	late := rowAttrs(t, page, "late.example")
	wantLate := map[string]string{
		"row": "", "name": "late.example", "account": "inwx-main", "account-name": "INWX", "tld": "example",
		"source": "api", "expires": "2027-11-28", "until": "2027-11-28T09:00:00Z", "price": "125000", "currency": "EUR",
	}
	for k, v := range wantLate {
		if got, ok := late[k]; !ok || got != v {
			t.Errorf("late.example %s = %q, want %q", k, got, v)
		}
	}
	if _, ok := late["status"]; ok {
		t.Errorf("late.example has status %q, want none", late["status"])
	}
	if got := rowAttrs(t, page, "soon.example")["status"]; got != "unlocked renew-off" {
		t.Errorf("soon.example status = %q", got)
	}
	// Abgelaufen und bald fällig ergänzt days.js aus data-dh-until
	if gone := rowAttrs(t, page, "gone.example"); gone["status"] != "" || gone["until"] != "2026-11-25T09:00:00Z" {
		t.Errorf("gone.example = %v", gone)
	}
	unknown := rowAttrs(t, page, "unknown.example")
	for _, k := range []string{"expires", "until", "price", "status"} {
		if _, ok := unknown[k]; ok {
			t.Errorf("unknown.example has %s = %q", k, unknown[k])
		}
	}
}

func TestRowDataOfManualDomainsHasNotesAndRDAPSource(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(manualDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageDomains, PageDeadlines} {
		page := string(pages[name])
		munich := rowAttrs(t, page, "xn--mnchen-3ya.test")
		if munich["display"] != "münchen.test" || munich["source"] != "manual" || munich["tld"] != "test" || munich["notes"] != "Billing via Hetzner" {
			t.Errorf("%s: münchen.test = %v", name, munich)
		}
		manual := rowAttrs(t, page, "manual.example")
		if manual["source"] != "manual-rdap" || manual["account-name"] != "Hetzner" || manual["until"] != "2026-12-18T09:00:00Z" {
			t.Errorf("%s: manual.example = %v", name, manual)
		}
	}
}

func TestRowDataCannotInjectHTML(t *testing.T) {
	t.Parallel()
	// Arrange
	input := `"><img src=x onerror=alert(1)> | **b** data-x="1`
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "x.example", Account: input, Notes: input, Source: model.SourceManual}}

	// Act
	page := string(Pages(ds, fixedNow)[PageDomains])

	// Assert
	for _, forbidden := range []string{"<img", "onerror=", `data-x="`, "**b**"} {
		if strings.Contains(page, forbidden) {
			t.Errorf("domains page contains %q:\n%s", forbidden, page)
		}
	}
	if got := rowAttrs(t, page, "x.example")["notes"]; got != input {
		t.Errorf("notes = %q, want %q", got, input)
	}
}
