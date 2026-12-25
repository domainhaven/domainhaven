package render

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestDomainPageAcceptsOnlySafePunycodeNames(t *testing.T) {
	t.Parallel()
	// Arrange
	cases := map[string]bool{
		"example-com.test":    true,
		"xn--mnchen-3ya.test": true,
		"a-b.co.uk":           true,
		"../etc/passwd":       false,
		"a/b.example":         false,
		".hidden.example":     false,
		"Example-Com.test":    false,
		"münchen.test":        false,
		"exa mple.com":        false,
		"example":             false,
		"-bad.example":        false,
		"x.example%2f..":      false,
		"":                    false,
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
	for _, name := range []string{"late.example", "soon.example", "unknown.example", "gone.example", "xn--mnchen-3ya.test", "manual.example"} {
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
	unicode := `<a class="dh-domain" href="?page=domain-xn--mnchen-3ya.test"><span class="dh-sld">münchen</span><span class="dh-tld">&#46;test</span></a>`
	if !strings.Contains(string(pages[PageDomains]), unicode) {
		t.Errorf("domains page lacks the Unicode link %s", unicode)
	}
	if !strings.Contains(string(pages[PageManual]), `href="?page=domain-xn--mnchen-3ya.test"`) {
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
		`<h1>late&#46;example</h1>`,
		`<dt>Expires</dt><dd><span class="dh-mono">28 Nov 2027</span><span data-dh-left data-dh-until="2027&#45;11&#45;28T09&#58;00&#58;00Z"></span></dd>`,
		`<dt>Lock</dt><dd>locked</dd>`,
		`<dt>Auto-renew</dt><dd>yes</dd>`,
		row2(`Registered`, `<span class="dh-mono">4 May 2009</span> <span class="dh-from">rdap</span>`),
		"From the registrar API unless marked.",
		row2(`<span class="dh-mono">clientTransferProhibited</span>`, `The registrar blocks transfers to another registrar (transfer lock).`),
		row2(`<span class="dh-mono">server delete prohibited</span>`, `The registry blocks deletion of the domain.`),
		"From the registrar API.",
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
		model.SourceRegistrar: "the registrar API",
		model.SourceRDAP:      "RDAP",
		model.SourceManual:    "the entry by hand",
		"":                    "",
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
		`<dt>Expires</dt><dd><span class="dh-mono">` + fixedNow.AddDate(0, 0, 20).Format("2 Jan 2006") + `</span>`,
		row2("Registrar (RDAP)", "Example Registrar"),
		`<tr><td><span class="dh-mono">ns1&#46;example</span></td></tr>`,
		"From RDAP.",
		"notes",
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
	ds.Prices = map[string][]model.PriceSnapshot{"xn--mnchen-3ya.test": {
		{At: added, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "8.90", Currency: "EUR", Source: model.SourceManual},
		{At: renewed, Event: model.PriceRenewed, Kind: model.PriceRenewal, Amount: "9.90", Currency: "EUR", Source: model.SourceManual, Expires: ptr(renewed.AddDate(1, 0, 0))},
	}}

	// Act
	page := string(Pages(ds, fixedNow)["domain-xn--mnchen-3ya.test"])

	// Assert
	for _, want := range []string{
		row2("Renewal price", `<span class="dh-mono">&#8364;9&#46;90</span>`),
		row2("When added", `<span class="dh-mono">&#8364;8&#46;90</span> on <span class="dh-mono">10 Jan 2025</span>`),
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

// row2 ist eine Zeile einer zweispaltigen Tabelle der Detailseite.
func row2(label, value string) string {
	return "<tr><td>" + label + "</td><td>" + value + "</td></tr>"
}

func TestDetailSummaryNamesTheNextStep(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	expired := fixedNow.AddDate(0, 0, -3)
	later := fixedNow.AddDate(1, 0, 0)
	ds.Domains = []model.Domain{
		{Name: "gone.example", Account: "Hetzner", Source: model.SourceManual, Expires: &expired, Locked: ptr(false)},
		{Name: "moving.example", Account: "Hetzner", Source: model.SourceRegistrar, Expires: &later, Status: "ACTIVE, TRANSFER_OUT_IN_PROGRESS", Locked: ptr(false)},
		{Name: "fine.example", Account: "Hetzner", Source: model.SourceRegistrar, Expires: &later, Locked: ptr(true)},
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	cases := map[string][]string{
		"domain-gone.example":   {"dh-row dh-state dh-row-problem", msg.Detail.NextStep, "Renew it at Hetzner"},
		"domain-moving.example": {"dh-row dh-state dh-row-problem", "<dt>Transfer</dt>", "If you did not start it, stop it at Hetzner", "A transfer to another registrar is in progress."},
	}
	for page, wants := range cases {
		for _, want := range wants {
			if !strings.Contains(string(pages[page]), want) {
				t.Errorf("%s lacks %q:\n%s", page, want, pages[page])
			}
		}
	}
	// Ohne Befund ist kein Schritt sichtbar; die für abgelaufen und bald
	// fällig liegen versteckt bereit, bis days.js den heutigen zeigt
	fine := string(pages["domain-fine.example"])
	if strings.Contains(fine, "dh-row-problem") || strings.Count(fine, msg.Detail.NextStep) != strings.Count(fine, `" hidden><strong>`) {
		t.Errorf("a fine domain shows a next step:\n%s", fine)
	}
}

func TestDetailPageCollapsesWhatIsNotKnown(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "bare.example", Account: "Hetzner", Source: model.SourceManual}}

	// Act
	page := string(Pages(ds, fixedNow)["domain-bare.example"])

	// Assert
	want := "No data for: registration date, last change, lock, auto-renew, status codes, notes, name servers, prices."
	if !strings.Contains(page, want) {
		t.Errorf("page lacks %q:\n%s", want, page)
	}
	for _, label := range []string{msg.Detail.SectionStatus, msg.Detail.SectionNameservers, msg.Detail.SectionPrices, msg.History.Section, "<td>–</td>"} {
		if strings.Contains(page, label) {
			t.Errorf("empty page still shows %q:\n%s", label, page)
		}
	}
}

func TestEveryKnownStatusCodeIsExplained(t *testing.T) {
	t.Parallel()
	// Codes aus den Vorschaudaten und den Testdaten der Adapter und von RDAP
	codes := []string{
		"OK", "ok", "ACTIVE", "TRANSFER_OUT_IN_PROGRESS", "TRANSFER PENDING",
		"expired", "suspended", "outgoing_transfer",
		"client delete prohibited", "client transfer prohibited", "client update prohibited",
	}

	for _, code := range codes {
		// Act
		_, ok := StatusExplanation(code)

		// Assert
		if !ok {
			t.Errorf("status code %q has no explanation", code)
		}
	}
}

func TestATransferInProgressNeedsALook(t *testing.T) {
	t.Parallel()
	// Arrange
	later := fixedNow.AddDate(1, 0, 0)
	cases := []string{"ACTIVE, TRANSFER_OUT_IN_PROGRESS", "TRANSFER PENDING", "outgoing_transfer", "pending transfer"}

	for _, status := range cases {
		// Act
		row := classify(model.Domain{Name: "a.example", Expires: &later, Status: status}, fixedNow)

		// Assert
		if row.finding != findingTransfer {
			t.Errorf("classify(%q) finding = %v, want transfer", status, row.finding)
		}
	}
	if row := classify(model.Domain{Name: "a.example", Expires: &later, Status: "transfer period"}, fixedNow); row.finding != findingNone {
		t.Errorf("a finished transfer needs a look: %v", row.finding)
	}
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
	// Der Hinweis zu DENIC hängt an der Endung .de selbst
	ds.Domains = append(ds.Domains, model.Domain{Name: "xn--mnchen-3ya.de", Source: model.SourceManual})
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

func TestDetailPageCollapsesOnlySectionsThatNeedNoAction(t *testing.T) {
	t.Parallel()
	// Arrange
	locked := true
	archivedAt := fixedNow.AddDate(0, 0, -1)
	domain := func(name, status string, archived *time.Time) model.Domain {
		return model.Domain{Name: name, Account: "a", Status: status, Locked: &locked, ArchivedAt: archived,
			Expires: ptr(fixedNow.AddDate(1, 0, 0)), Source: model.SourceRegistrar}
	}
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		domain("calm.example", "active", nil),
		domain("moving.example", "pendingTransfer", nil),
		domain("kept.example", "active", &archivedAt),
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	open := regexp.MustCompile(`<details class="dh-collapsed dh-section" open>\n<summary><h2 class="dh-label">([^<]*)</h2>`)
	for name, want := range map[string][]string{
		"calm.example":   nil,
		"moving.example": {msg.Detail.SectionStatus},
		"kept.example":   {msg.Detail.SectionArchive},
	} {
		page := string(pages["domain-"+name])
		var got []string
		for _, m := range open.FindAllStringSubmatch(page, -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: open sections = %v, want %v", name, got, want)
		}
		if !strings.Contains(page, `<span class="dh-section-hint">1 code</span>`) {
			t.Errorf("%s lacks the status hint:\n%s", name, page)
		}
		if strings.Index(page, "dh-state") > strings.Index(page, "<details") {
			t.Errorf("%s: the summary must come before the collapsed sections", name)
		}
	}
}

func TestDetailSummaryHoldsTheNextStepForEveryDateState(t *testing.T) {
	t.Parallel()
	// Arrange: weit vor dem Ablauf, entsperrt, Auto-Renew aus
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "open.example", Account: "Hetzner", Source: model.SourceRegistrar,
		Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(false), AutoRenew: ptr(false)}}

	// Act
	page := string(Pages(ds, fixedNow)["domain-open.example"])

	// Assert: sichtbar ist der Schritt ohne Frist, die anderen liegen bereit
	for _, want := range []string{
		`<div class="dh-row dh-state dh-row-problem" data-dh-state>`,
		`<p class="dh-next dh-prose" data-dh-when="expired" data-dh-role="problem" hidden><strong>Next step:</strong> Expired on 28 Nov 2027. Renew it at Hetzner if you still need it.</p>`,
		`<p class="dh-next dh-prose" data-dh-when="soon" data-dh-role="soon" hidden><strong>Next step:</strong> ` + fmt.Sprintf(msg.HintSoonOff, "Hetzner") + " " + fmt.Sprintf(msg.HintUnlocked, "Hetzner") + `</p>`,
		`<p class="dh-next dh-prose" data-dh-when="later" data-dh-role="problem"><strong>Next step:</strong> ` + fmt.Sprintf(msg.HintUnlocked, "Hetzner") + `</p>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s:\n%s", want, page)
		}
	}
}

func TestDetailSummaryWithoutExpiryHasOneFixedNextStep(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "nodate.example", Account: "Hetzner", Source: model.SourceRegistrar}}

	// Act
	page := string(Pages(ds, fixedNow)["domain-nodate.example"])

	// Assert
	if !strings.Contains(page, `<div class="dh-row dh-state dh-row-tip"><dl`) || strings.Contains(page, "data-dh-when") || strings.Count(page, msg.Detail.NextStep) != 1 {
		t.Errorf("page without expiry date:\n%s", page)
	}
}
