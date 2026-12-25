package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestDomainPageAcceptsOnlySafePunycodeNames(t *testing.T) {
	t.Parallel()
	// Arrange
	cases := map[string]bool{
		"example-com.test":  true,
		"xn--mnchen-3ya.de": true,
		"a-b.co.uk":         true,
		"../etc/passwd":     false,
		"a/b.example":       false,
		".hidden.example":   false,
		"Example-Com.test":  false,
		"münchen.de":        false,
		"exa mple.com":      false,
		"example":           false,
		"-bad.example":      false,
		"x.example%2f..":    false,
		"":                  false,
		strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + ".com": false,
	}

	for name, want := range cases {
		// Act
		page, ok := DomainPage(name)

		// Assert
		if ok != want {
			t.Errorf("DomainPage(%q) ok = %v, want %v", name, ok, want)
		}
		if ok && page != "domain-"+name {
			t.Errorf("DomainPage(%q) = %q", name, page)
		}
	}
}

func TestEveryDomainGetsADetailPage(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(manualDataset(), fixedNow)

	// Assert
	for _, name := range []string{"late.example", "soon.example", "unknown.example", "gone.example", "xn--mnchen-3ya.de", "manual.example"} {
		if _, ok := pages["domain-"+name]; !ok {
			t.Errorf("no detail page for %s", name)
		}
	}
}

func TestDomainNamesInTablesLinkToTheirDetailPage(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(manualDataset(), fixedNow)

	// Assert
	link := `<a class="dh-domain" href="?page=domain-soon.example">soon&#46;example</a>`
	if !strings.Contains(string(pages[PageOverview]), link) {
		t.Errorf("overview lacks the link %s", link)
	}
	// Tabellen setzen die Endung ab, der Link bleibt derselbe
	tableLink := `<a class="dh-domain" href="?page=domain-soon.example"><span class="dh-sld">soon</span><span class="dh-tld">&#46;example</span></a>`
	for _, name := range []string{PageDomains, PageDeadlines, PageStats, AccountPage("inwx-main")} {
		if !strings.Contains(string(pages[name]), tableLink) {
			t.Errorf("%s lacks the link %s", name, tableLink)
		}
	}
	unicode := `<a class="dh-domain" href="?page=domain-xn--mnchen-3ya.de"><span class="dh-sld">münchen</span><span class="dh-tld">&#46;de</span></a>`
	if !strings.Contains(string(pages[PageDomains]), unicode) {
		t.Errorf("domains page lacks the Unicode link %s", unicode)
	}
	if !strings.Contains(string(pages[PageManual]), `href="?page=domain-xn--mnchen-3ya.de"`) {
		t.Errorf("manual page lacks the detail link")
	}
}

func TestUnsafeNamesAreShownWithoutALink(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "../x", Source: model.SourceManual}}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	if strings.Contains(string(pages[PageDomains]), "?page=domain-") {
		t.Errorf("unsafe name was linked:\n%s", pages[PageDomains])
	}
	for name := range pages {
		if strings.HasPrefix(name, "domain-") {
			t.Errorf("page %q written for an unsafe name", name)
		}
	}
}

func TestDetailPageShowsDatesStatusAndProvenance(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	d := &ds.Domains[0]
	d.Created = ptr(time.Date(2009, 5, 4, 0, 0, 0, 0, time.UTC))
	d.FilledFrom = map[string]model.Source{model.FieldCreated: model.SourceRDAP}
	d.Status = "clientTransferProhibited, server delete prohibited, madeUpStatus"
	d.FetchedAt = ptr(fixedNow)

	// Act
	page := string(Pages(ds, fixedNow)["domain-late.example"])

	// Assert
	for _, want := range []string{
		`<h1 class="dh-visually-hidden">late&#46;example</h1>`,
		row3(`Expires`, `<span class="dh-mono">28 Nov 2027</span> · <span class="dh-mono">365 days left</span>`, "registrar API"),
		row3(`Registered`, `<span class="dh-mono">4 May 2009</span>`, "RDAP"),
		row3(`Last fetched`, `<span class="dh-mono">28 Nov 2026, 09:00 UTC</span>`, "registrar API"),
		row3(`Lock`, `locked`, "registrar API"),
		row3(`Auto-renew`, `yes`, "registrar API"),
		row3(`<span class="dh-mono">clientTransferProhibited</span>`, `The registrar blocks transfers to another registrar (transfer lock).`, "registrar API"),
		row3(`<span class="dh-mono">server delete prohibited</span>`, `The registry blocks deletion of the domain.`, "registrar API"),
		"<td>" + msg.Detail.StatusUnknown + "</td>",
		`<a href="?page=domains">Back to all domains</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page lacks %q:\n%s", want, page)
		}
	}
}

func TestProvenanceLabels(t *testing.T) {
	t.Parallel()
	// Arrange
	cases := map[model.Source]string{
		model.SourceRegistrar: "registrar API",
		model.SourceRDAP:      "RDAP",
		model.SourceManual:    "entered by hand",
		"":                    "–",
	}

	for src, want := range cases {
		// Act
		got := provenance(src)

		// Assert
		if got != want {
			t.Errorf("provenance(%q) = %q, want %q", src, got, want)
		}
	}
}

func TestDetailPageOfAManualDomainShowsNotesNameserversAndRDAP(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(manualDataset(), fixedNow)["domain-manual.example"])

	// Assert
	for _, want := range []string{
		`<tr><td>Expires</td><td><span class="dh-mono">` + fixedNow.AddDate(0, 0, 20).Format("2 Jan 2006") + `</span> · `,
		row3("Registrar (RDAP)", "Example Registrar", "RDAP"),
		"<tr><td>Entered</td>",
		`<tr><td><span class="dh-mono">ns1&#46;example</span></td><td data-label="From">RDAP</td></tr>`,
		msg.Detail.SectionNotes,
		msg.Detail.NoNotes,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page lacks %q:\n%s", want, page)
		}
	}
}

func TestDetailPageShowsPricesAndHistoryNewestFirst(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := manualDataset()
	added := time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC)
	renewed := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	ds.Prices = map[string][]model.PriceSnapshot{"xn--mnchen-3ya.de": {
		{At: added, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "8.90", Currency: "EUR", Source: model.SourceManual},
		{At: renewed, Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "9.90", Currency: "EUR", Source: model.SourceManual, Expires: ptr(renewed.AddDate(1, 0, 0))},
	}}

	// Act
	page := string(Pages(ds, fixedNow)["domain-xn--mnchen-3ya.de"])

	// Assert
	for _, want := range []string{
		row3("Renewal price", `<span class="dh-mono">&#8364;9&#46;90</span>`, "entered by hand"),
		row3("When added", `<span class="dh-mono">&#8364;8&#46;90</span> on <span class="dh-mono">10 Jan 2025</span>`, "entered by hand"),
		`Renewed until <span class="dh-mono">10 Jan 2027</span> at <span class="dh-mono">&#8364;9&#46;90</span>`,
		`Renewal price recorded: <span class="dh-mono">&#8364;8&#46;90</span>`,
		msg.History.NotStarted,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page lacks %q:\n%s", want, page)
		}
	}
	newer := strings.Index(page, `<span class="dh-row-meta"><span class="dh-mono">10 Jan 2026</span>`)
	older := strings.Index(page, `<span class="dh-row-meta"><span class="dh-mono">10 Jan 2025</span>`)
	if newer < 0 || older < 0 || newer > older {
		t.Errorf("history is not newest first:\n%s", page)
	}
}

// row3 ist eine Zeile einer dreispaltigen Tabelle der Detailseite mit der
// Herkunft in der letzten Spalte.
func row3(label, value, from string) string {
	return "<tr><td>" + label + "</td><td>" + value + "</td><td data-label=\"From\">" + from + "</td></tr>"
}

func contactsFor(name string, rec model.ContactRecord) map[string]model.ContactRecord {
	return map[string]model.ContactRecord{name: rec}
}

func TestContactsShowPublishedRedactedAndMissingRoles(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := model.ContactRecord{CheckedAt: fixedNow, LastSuccess: ptr(fixedNow), Server: "rdap.example", Contacts: []model.Contact{
		{Role: model.RoleRegistrant, Redacted: []string{model.ContactName, model.ContactEmail}},
		{Role: model.RoleTech, Organization: "Example Hosting <b>Ltd</b>", Email: "hostmaster@example-net.test", Redacted: []string{model.ContactPhone}},
	}}

	// Act
	page := string(PagesWithContacts(sampleDataset(), contactsFor("late.example", rec), fixedNow)["domain-late.example"])

	// Assert
	for _, want := range []string{
		`<tr><td>Registrant</td><td><span class="dh-muted">redacted</span></td></tr>`,
		`<tr><td>Admin</td><td><span class="dh-muted">not published</span></td></tr>`,
		`<span class="dh-muted">Organisation</span> Example Hosting &#60;b&#62;Ltd&#60;&#47;b&#62;`,
		`<span class="dh-muted">E-mail</span>`,
		`<span class="dh-muted">redacted: Phone</span>`,
		`From <span class="dh-mono">rdap&#46;example</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("contacts lack %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<b>Ltd") {
		t.Errorf("contact data was not escaped:\n%s", page)
	}
}

func TestContactsExplainRegistriesWithoutContactData(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := manualDataset()
	contacts := map[string]model.ContactRecord{
		"xn--mnchen-3ya.de": {CheckedAt: fixedNow, NoService: true},
		"late.example":      {CheckedAt: fixedNow, NoService: true},
		"soon.example":      {CheckedAt: fixedNow, LastSuccess: ptr(fixedNow), Server: "rdap.example"},
	}

	// Act
	pages := PagesWithContacts(ds, contacts, fixedNow)

	// Assert
	if !strings.Contains(string(pages["domain-xn--mnchen-3ya.de"]), "DENIC") {
		t.Errorf(".de page does not explain DENIC:\n%s", pages["domain-xn--mnchen-3ya.de"])
	}
	if !strings.Contains(string(pages["domain-late.example"]), "offers no RDAP service") {
		t.Errorf("no-service page lacks the explanation:\n%s", pages["domain-late.example"])
	}
	if !strings.Contains(string(pages["domain-soon.example"]), msg.Detail.ContactsNoneShown) {
		t.Errorf("page without contacts lacks the explanation:\n%s", pages["domain-soon.example"])
	}
	if !strings.Contains(string(pages["domain-gone.example"]), msg.Detail.ContactsNotChecked) {
		t.Errorf("unchecked page lacks the hint:\n%s", pages["domain-gone.example"])
	}
}

func TestCheckToolLinksAreExternalLinksWithoutReferrer(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)["domain-late.example"])

	// Assert
	for _, want := range []string{
		`<a href="https://www.ssllabs.com/ssltest/analyze.html?d=late.example" rel="noopener noreferrer">SSL Labs</a>`,
		`<a href="https://www.virustotal.com/gui/domain/late.example" rel="noopener noreferrer">VirusTotal</a>`,
		`<a href="https://www.shodan.io/domain/late.example" rel="noopener noreferrer">Shodan</a>`,
		`<a href="https://pagespeed.web.dev/analysis?url=https%3A%2F%2Flate.example%2F" rel="noopener noreferrer">PageSpeed Insights</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page lacks %q", want)
		}
	}
}

func TestDetailPageCannotBeInjected(t *testing.T) {
	t.Parallel()
	// Arrange
	input := `"><img src=x onerror=alert(1)> [x](javascript:alert(1)) | **b**`
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "x.example", Account: input, Notes: input, Status: input, Source: model.SourceManual,
		RDAP: &model.RDAPInfo{Registrar: input, Nameservers: []string{input}, CheckedAt: fixedNow, LastSuccess: ptr(fixedNow)}}}
	contacts := contactsFor("x.example", model.ContactRecord{CheckedAt: fixedNow, LastSuccess: ptr(fixedNow), Server: input, Error: input,
		Contacts: []model.Contact{{Role: model.RoleRegistrant, Name: input, Address: input}}})

	// Act
	page := string(PagesWithContacts(ds, contacts, fixedNow)["domain-x.example"])

	// Assert
	for _, forbidden := range []string{"<img", "](javascript", "**b**"} {
		if strings.Contains(page, forbidden) {
			t.Errorf("detail page contains %q:\n%s", forbidden, page)
		}
	}
}

func TestPublishWritesDetailPagesAndRemovesStaleOnes(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	stale := filepath.Join(dir, "domain-removed.example.md")
	if err := os.WriteFile(stale, []byte("# old"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := Renderer{Dir: dir, Now: func() time.Time { return fixedNow }}

	// Act
	err := r.Publish(context.Background(), sampleDataset())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "domain-late.example.md")); err != nil {
		t.Errorf("detail page missing: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale detail page still there: %v", err)
	}
}

func TestDuplicateNamesShareOneDetailPage(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "late.example", Account: "Hetzner", Source: model.SourceManual})

	// Act
	page := string(Pages(ds, fixedNow)["domain-late.example"])

	// Assert
	if !strings.Contains(page, "Record 1: INWX") || !strings.Contains(page, "Record 2: Hetzner") {
		t.Errorf("detail page does not show both records:\n%s", page)
	}
}
