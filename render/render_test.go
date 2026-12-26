package render

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func sampleDataset() model.Dataset {
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "late.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), AutoRenew: ptr(true), Status: "OK", Source: model.SourceRegistrar},
		{Name: "soon.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(0, 0, 10)), Locked: ptr(false), AutoRenew: ptr(false), Status: "OK", Source: model.SourceRegistrar},
		{Name: "unknown.example", Account: "inwx-main", Source: model.SourceRegistrar},
		{Name: "gone.example", Account: "inwx-main", Expires: ptr(fixedNow.AddDate(0, 0, -3)), Source: model.SourceRegistrar},
	}
	ds.Accounts = []model.AccountStatus{
		{ID: "inwx-main", Adapter: "inwx", Label: "INWX", LastAttempt: fixedNow, LastSuccess: ptr(fixedNow), Domains: 4},
		{ID: "inwx-ote", Adapter: "inwx", LastAttempt: fixedNow, Error: "inwx account.login: code 2200: Authentication error"},
	}
	return ds
}

func TestPublishWritesOverviewDeadlinesAndAccountPages(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := filepath.Join(t.TempDir(), "pages")
	r := Renderer{Dir: dir, Now: func() time.Time { return fixedNow }}

	// Act
	err := r.Publish(context.Background(), sampleDataset())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"overview.md", "domains.md", "registrars.md", "deadlines.md", "manual.md", "stats.md", "account-inwx-main.md", "account-inwx-ote.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDeadlinesAreSortedByExpiryWithUnknownLast(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageDeadlines])

	// Assert
	order := []string{"gone&#46;example", "soon&#46;example", "late&#46;example", "unknown&#46;example"}
	last := -1
	for _, name := range order {
		i := strings.Index(page, name)
		if i <= last {
			t.Fatalf("%s at %d, after %d:\n%s", name, i, last, page)
		}
		last = i
	}
	// Die Tage rechnet days.js aus dem Zeitpunkt; bis dahin steht das Datum da
	if !strings.Contains(page, `<span class="dh-days" data-dh-until="2026&#45;12&#45;08T09&#58;00&#58;00Z">8 Dec 2026</span>`) || strings.Contains(page, "dh-mark") {
		t.Errorf("days left carry no expiry time or a mark:\n%s", page)
	}
}

func TestOverviewLinksAccountsAndFlagsFailures(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageOverview])

	// Assert
	for _, want := range []string{
		`<a href="?page=account-inwx-main">INWX</a>`,
		`<a href="?page=account-inwx-ote">inwx&#45;ote</a>`,
		"sync failed",
		`<strong class="dh-alarm">3 domains need a look.</strong> 1 is fine.</p>`,
		`<a href="?page=domains">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q:\n%s", want, page)
		}
	}
}

func TestOverviewOrdersFindingsAndCollapsesTheRest(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageOverview])

	// Assert
	order := []string{
		"// needs a look",
		"gone&#46;example", "expired 3 days ago",
		"soon&#46;example", "10 days left", "unlocked", "Auto-renew is off",
		"unknown&#46;example", "no expiry date",
		"<details", "All good: ", ">1 domain</span>", "late&#46;example",
		"// expiry",
	}
	last := -1
	for _, want := range order {
		i := strings.Index(page[last+1:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", want, page)
		}
		last += 1 + i
	}
}

func TestOverviewWithoutFindingsHasNoAlarm(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "fine.example", Account: "a", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), Source: model.SourceRegistrar}}
	ds.Accounts = []model.AccountStatus{{ID: "a", Adapter: "inwx", LastSuccess: ptr(fixedNow), Domains: 1}}

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert
	if strings.Contains(page, "dh-alarm") || strings.Contains(page, "dh-row-problem") || !strings.Contains(page, "All domains are fine.") || !strings.Contains(page, "data-dh-notices hidden") {
		t.Errorf("overview:\n%s", page)
	}
}

func TestAccountPageShowsErrorAndOwnDomainsOnly(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	ote := string(pages["account-inwx-ote"])
	if !strings.Contains(ote, "The last sync failed") || !strings.Contains(ote, "code 2200") || strings.Contains(ote, "late&#46;example") {
		t.Errorf("ote page:\n%s", ote)
	}
	if main := string(pages["account-inwx-main"]); !strings.Contains(main, "late&#46;example") {
		t.Errorf("main page:\n%s", main)
	}
}

func TestRegistrarDataCannotInjectMarkdownOrHTML(t *testing.T) {
	t.Parallel()
	// Arrange
	evil := []string{
		"<script>alert(1)</script>",
		"[click](javascript:alert(1))",
		"![x](https://tracker.example/p.png)",
		"a | b | c",
		"line\n# Heading\n<img src=x onerror=alert(1)>",
		"**bold** _em_ `code` ~~del~~ :smile:",
		"\u202Eevil",
		"&lt;script&gt;",
	}
	for _, input := range evil {
		t.Run(input, func(t *testing.T) {
			ds := model.NewDataset()
			ds.Domains = []model.Domain{{Name: "x.example", Account: "a", Status: input, Source: model.SourceRegistrar}}
			ds.Accounts = []model.AccountStatus{{ID: "a", Adapter: "inwx", Label: input, Error: input}}

			// Act
			pages := Pages(ds, fixedNow)

			// Assert
			for name, content := range pages {
				body := string(content)
				// Die Seiten enthalten eigenes HTML; verboten ist HTML aus den Daten.
				for _, forbidden := range []string{"<script", "<img", "onerror=", "](javascript", "![", "\u202E", "**bold", ":smile:", "`", "\n# Heading"} {
					if strings.Contains(body, forbidden) {
						t.Errorf("%s contains %q:\n%s", name, forbidden, body)
					}
				}
			}
		})
	}
}

func TestTextKeepsLettersAndEncodesTheRest(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Müller GmbH":  "Müller GmbH",
		"a|b":          "a&#124;b",
		"x.example":    "x&#46;example",
		"tab\tnewline": "tab newline",
		"":             "–",
		"\u0000":       "–",
	}
	for in, want := range cases {
		// Act
		got := Text(in)

		// Assert
		if got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPublishRemovesPagesOfRemovedAccounts(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	stale := filepath.Join(dir, "account-removed.md")
	own := filepath.Join(dir, "notes.md")
	for _, p := range []string{stale, own} {
		if err := os.WriteFile(p, []byte("# old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := Renderer{Dir: dir, Now: func() time.Time { return fixedNow }}

	// Act
	err := r.Publish(context.Background(), sampleDataset())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale account page still there: %v", err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("unrelated page removed: %v", err)
	}
}

func TestPagesAreDeterministic(t *testing.T) {
	t.Parallel()
	// Act
	first := Pages(sampleDataset(), fixedNow)
	second := Pages(sampleDataset(), fixedNow)

	// Assert
	for name := range first {
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs between runs", name)
		}
	}
}

func manualDataset() model.Dataset {
	ds := sampleDataset()
	rdapExpiry := fixedNow.AddDate(0, 0, 20)
	ds.Domains = append(ds.Domains,
		model.Domain{Name: "xn--mnchen-3ya.test", Account: "Hetzner", Expires: ptr(fixedNow.AddDate(0, 6, 0)), Source: model.SourceManual,
			Cost: &model.Cost{Renewal: "9.90", Currency: "EUR"}, Notes: "Billing via Hetzner",
			RDAP: &model.RDAPInfo{CheckedAt: fixedNow, Error: "the registry of this top-level domain offers no RDAP service"}},
		model.Domain{Name: "manual.example", Account: "Hetzner", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Source: model.SourceManual,
			RDAP: &model.RDAPInfo{Registrar: "Example Registrar", Expires: &rdapExpiry, Nameservers: []string{"ns1.example", "ns2.example"},
				CheckedAt: fixedNow, LastSuccess: ptr(fixedNow), Server: "rdap.example"}},
	)
	return ds
}

func TestManualPageShowsInputRDAPDataAndSources(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(manualDataset(), fixedNow)[PageManual])

	// Assert
	for _, want := range []string{
		`<span class="dh-domain"><a href="?page=domain-xn--mnchen-3ya.test">münchen&#46;test (xn&#45;&#45;mnchen&#45;3ya&#46;test)</a></span>`,
		"(entered by hand)",
		"offers no RDAP service",
		`<tr><th scope="row">Registrar (RDAP)</th><td>Example Registrar</td></tr>`,
		`<span class="dh-mono">` + fixedNow.AddDate(0, 0, 20).Format("2 Jan 2006") + "</span> (RDAP)",
		"ns1&#46;example&#44; ns2&#46;example",
		"Billing via Hetzner",
		"2 manual domains",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("manual page lacks %q:\n%s", want, page)
		}
	}
}

func TestTablesMarkTheSourceAndPreferTheRDAPExpiry(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(manualDataset(), fixedNow)
	domains, deadlines := string(pages[PageDomains]), string(pages[PageDeadlines])

	// Assert
	// Die Quelle steht seit #103 nur noch im Filter (data-dh-source) und auf der Detailseite
	if !strings.Contains(domains, `data-dh-source="manual&#45;rdap"`) || !strings.Contains(domains, `data-dh-source="api"`) || !strings.Contains(domains, `data-dh-source="manual"`) {
		t.Errorf("domains page lacks source markers:\n%s", domains)
	}
	if !strings.Contains(domains, `<span class="dh-days" data-dh-until="2026&#45;12&#45;18T09&#58;00&#58;00Z">18 Dec 2026</span>`) {
		t.Errorf("RDAP expiry not used for days left:\n%s", domains)
	}
	if strings.Index(deadlines, "manual&#46;example") > strings.Index(deadlines, "münchen&#46;test") {
		t.Errorf("deadlines not sorted by the RDAP expiry:\n%s", deadlines)
	}
}

func TestManualDataCannotInjectMarkdownOrHTML(t *testing.T) {
	t.Parallel()
	// Arrange
	input := "<img src=x onerror=alert(1)> [x](javascript:alert(1)) | **b**"
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "x.example", Account: input, Notes: input, Source: model.SourceManual,
		RDAP: &model.RDAPInfo{Registrar: input, Status: []string{input}, Server: input, CheckedAt: fixedNow, LastSuccess: ptr(fixedNow), Error: input}}}

	// Act
	page := string(Pages(ds, fixedNow)[PageManual])

	// Assert
	for _, forbidden := range []string{"<img", "](javascript", "**b**"} {
		if strings.Contains(page, forbidden) {
			t.Errorf("manual page contains %q:\n%s", forbidden, page)
		}
	}
}

func TestDisplayNameKeepsLookalikeScriptsInPunycode(t *testing.T) {
	t.Parallel()
	// Act
	latin, cyrillic := DisplayName("xn--mnchen-3ya.test"), DisplayName("xn--80ak6aa92e.example")

	// Assert
	if latin != "münchen.test" || cyrillic != "xn--80ak6aa92e.example" {
		t.Errorf("latin = %q, cyrillic = %q", latin, cyrillic)
	}
}

func TestPublishLogsRenderedPagesAtDebug(t *testing.T) {
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	r := Renderer{Dir: filepath.Join(t.TempDir(), "pages"), Now: func() time.Time { return fixedNow },
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}

	// Act
	err := r.Publish(context.Background(), sampleDataset())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := `msg="pages rendered" pages="[account-inwx-main account-inwx-ote deadlines domains manual overview registrars stats]" detail_pages=4 count=12 written=12 removed=0 domains=4 duration_ms=`
	if !strings.Contains(logs.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, logs.String())
	}
}

func TestRegistrarsPageCarriesTheAccountFormTexts(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()

	// Act
	page := string(Pages(ds, fixedNow)[PageRegistrars])

	// Assert
	if !strings.Contains(page, msg.SectionConfigured) || !strings.Contains(page, msg.NoAccounts) {
		t.Fatalf("page = %s", page)
	}
	const attr = `data-dh-accounts="`
	start := strings.Index(page, attr)
	if start < 0 {
		t.Fatalf("no %s in %s", attr, page)
	}
	raw := page[start+len(attr):]
	raw, _, _ = strings.Cut(raw, `"`)
	// Markdown-Zeichen und spitze Klammern stehen nur als Entitäten im Attribut
	if strings.ContainsAny(raw, "<>_*`{}'") {
		t.Errorf("attribute is not fully escaped: %s", raw)
	}
	var texts map[string]any
	if err := json.Unmarshal([]byte(html.UnescapeString(raw)), &texts); err != nil {
		t.Fatalf("attribute is not JSON: %v", err)
	}
	if texts["save"] != msg.AccountsUI.Save || texts["notSetHint"] != msg.AccountsUI.NotSetHint {
		t.Errorf("texts = %v", texts)
	}
}

func TestRegistrarsPageShowsWhereAccountsComeFrom(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Accounts = []model.AccountStatus{
		{ID: "inwx-main", Adapter: "inwx", Origin: model.OriginConfig, LastAttempt: fixedNow},
		{ID: "ionos", Adapter: "ionos", Origin: model.OriginDetected, LastAttempt: fixedNow, Error: "secret not found"},
		{ID: "old", Adapter: "inwx", LastAttempt: fixedNow},
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	list := string(pages[PageRegistrars])
	for _, want := range []string{"| Origin |", "| <code>config.json</code> |", "| detected |"} {
		if !strings.Contains(list, want) {
			t.Errorf("registrars page lacks %q:\n%s", want, list)
		}
	}
	if strings.Count(list, "<code>config.json</code> |") != 2 {
		t.Errorf("account without origin should count as config.json:\n%s", list)
	}
	if detail := string(pages[AccountPage("ionos")]); !strings.Contains(detail, "| Origin | detected |") {
		t.Errorf("account page lacks the origin:\n%s", detail)
	}
}

func TestDomainTableMarksValuesFilledFromRDAPOnly(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "filled.example", Account: "ionos", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Status: "active", Source: model.SourceRegistrar,
			FilledFrom: map[string]model.Source{model.FieldExpires: model.SourceRDAP}},
		{Name: "api.example", Account: "ionos", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Status: "active", Source: model.SourceRegistrar},
	}

	// Act
	page := string(Pages(ds, fixedNow)[PageDomains])

	// Assert
	mark := "<span class=\"dh-from\" title=\"" + msg.FromRDAPTitle + "\">" + msg.FromRDAP + "</span>"
	var filledRow, apiRow string
	for line := range strings.Lines(page) {
		switch {
		case strings.Contains(line, "filled&#46;example"):
			filledRow = line
		case strings.Contains(line, "api&#46;example"):
			apiRow = line
		}
	}
	if strings.Count(filledRow, mark) != 1 {
		t.Errorf("filled row should carry one mark:\n%s", filledRow)
	}
	if strings.Contains(apiRow, "dh-from") {
		t.Errorf("registrar row carries a mark:\n%s", apiRow)
	}
}

func TestOverviewRowsCarryTheKeyOfTheirNotice(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageOverview])

	// Assert: notices.js findet die Zeile über den Anfang der Kennung
	for _, want := range []string{
		`<section class="dh-attention" data-dh-notices>`,
		`<h2 class="dh-label" id="notices">// needs a look</h2>`,
		`<li class="dh-row dh-row-problem" data-dh-notice="sync:inwx&#45;ote:">`,
		`<li class="dh-row dh-row-problem" data-dh-notice="expiry:gone&#46;example:">`,
		`<li class="dh-row dh-row-soon" data-dh-notice="expiry:soon&#46;example:">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %q:\n%s", want, page)
		}
	}
}

func TestOverviewSumsUpTheSyncsInOneLine(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(sampleDataset(), fixedNow)[PageOverview])

	// Assert: der fehlgeschlagene Sync steht mit Grund in der Liste, die Zeile zählt nur
	want := `<p class="dh-syncline">2 registrar accounts · <strong class="dh-alarm">1 failed to sync</strong> · oldest sync <span class="dh-mono">28 Nov 2026, 09:00 UTC</span> · <a href="?page=registrars">Sync per account</a></p>`
	if !strings.Contains(page, want) {
		t.Errorf("overview lacks the sync line %q:\n%s", want, page)
	}
	if !strings.Contains(page, "last success never") || strings.Contains(page, "// registrars") {
		t.Errorf("sync state not moved into the list:\n%s", page)
	}
}

func TestOverviewWithNothingToDoIsShort(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{{Name: "fine.example", Account: "a", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), Source: model.SourceRegistrar}}
	ds.Accounts = []model.AccountStatus{{ID: "a", Adapter: "inwx", LastSuccess: ptr(fixedNow), Domains: 1}}

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert: die versteckte Liste für Hinweise, Ablaufbalken und Zeitleiste
	if n := strings.Count(page, "<h2"); n != 3 {
		t.Errorf("%d headings, want 3:\n%s", n, page)
	}
	if !strings.Contains(page, `<ul class="dh-rows" data-dh-attention>`+"\n</ul>") {
		t.Errorf("list of what needs a look is not empty:\n%s", page)
	}
}

func TestOverviewNeverListsADomainAsBothNeedingALookAndGood(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(manualDataset(), fixedNow)[PageOverview])

	// Assert
	rows := regexp.MustCompile(`data-dh-notice="expiry:([^:"]+):"`).FindAllStringSubmatch(page, -1)
	good := regexp.MustCompile(`data-dh-good="([^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(rows) == 0 || len(good) == 0 {
		t.Fatalf("rows = %v, good = %v", rows, good)
	}
	for _, g := range good {
		for _, r := range rows {
			if g[1] == r[1] {
				t.Errorf("%s is in both places", g[1])
			}
		}
	}
	for _, want := range []string{"data-dh-summary", "data-dh-good-count", "data-dh-good-name", "data-dh-good-date"} {
		if !strings.Contains(page, want) {
			t.Errorf("overview lacks %s", want)
		}
	}
}

func TestEveryPageHasOneVisibleTitleBelowTheCommandLine(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)
	pages["add-domain"] = AddDomainPage()

	// Assert
	for name, content := range pages {
		page := string(content)
		if strings.Count(page, "<h1") != 1 || strings.Contains(page, "<h1 ") || strings.Index(page, "<h1>") < strings.Index(page, "dh-command") {
			t.Errorf("%s: want one visible h1 below the command line:\n%s", name, page)
		}
	}
}

// Scheitert nur ein Konto, nennt der Satz das Konto und nicht "alles in
// Ordnung"; die Zeile steht ja in der Liste.
func TestOverviewSummaryNamesFailedAccountsInsteadOfAllFine(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := sampleDataset()
	ds.Domains = nil

	// Act
	page := string(Pages(ds, fixedNow)[PageOverview])

	// Assert
	if !strings.Contains(page, `<strong class="dh-alarm">1 registrar account failed to sync.</strong></p>`) {
		t.Errorf("overview lacks the account sentence:\n%s", page)
	}
	if strings.Contains(page, `</strong> All domains are fine.`) {
		t.Errorf("overview says all is fine above a row:\n%s", page)
	}
}

// Ohne Trenner liest ein Screenreader Text und Metadaten in Flex-Zeilen
// zusammen, etwa "statusupdated" (#142).
func TestMetadataIsSpokenApartFromTheTextBeforeIt(t *testing.T) {
	// Arrange
	pages := Pages(sampleDataset(), fixedNow)
	sep := `<span class="dh-visually-hidden">, </span>`

	// Act & Assert
	seen := 0
	for name, body := range pages {
		page := string(body)
		for _, class := range []string{`<span class="dh-row-meta">`, `<span class="dh-command-meta"`} {
			for i := strings.Index(page, class); i >= 0; {
				seen++
				if !strings.HasSuffix(page[:i], sep) {
					t.Errorf("%s: %s without spoken separator", name, class)
				}
				next := strings.Index(page[i+1:], class)
				if next < 0 {
					break
				}
				i += 1 + next
			}
		}
	}
	if seen == 0 {
		t.Fatal("no metadata found in the sample pages")
	}
}
