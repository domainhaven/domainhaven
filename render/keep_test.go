package render

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

// Tests zu #126: Konten, die nicht mehr konfiguriert sind, und Domains, die
// der Sync archiviert hat.

func notConfiguredDataset() model.Dataset {
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "fine.example", Account: "a", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), Source: model.SourceRegistrar},
		{Name: "kept.example", Account: "old", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), Source: model.SourceRegistrar},
		{Name: "kept2.example", Account: "old", Expires: ptr(fixedNow.AddDate(1, 0, 0)), Locked: ptr(true), Source: model.SourceRegistrar},
	}
	ds.Accounts = []model.AccountStatus{
		{ID: "a", Adapter: "inwx", LastAttempt: fixedNow, LastSuccess: ptr(fixedNow), Domains: 1},
		{ID: "old", Adapter: "ionos", Label: "Old IONOS", LastAttempt: fixedNow.AddDate(0, 0, -2), LastSuccess: ptr(fixedNow.AddDate(0, 0, -2)), Domains: 2, NotConfigured: true},
	}
	return ds
}

func TestOverviewListsAnAccountThatIsNoLongerConfiguredUnderNeedsALook(t *testing.T) {
	t.Parallel()
	// Act
	page := string(Pages(notConfiguredDataset(), fixedNow)[PageOverview])

	// Assert
	order := []string{
		`<strong class="dh-alarm">1 registrar account not configured any more.</strong> All domains are fine.`,
		"// needs a look",
		`<li class="dh-row dh-row-problem"><div class="dh-row-line"><span class="dh-domain"><a href="?page=account-old">Old IONOS</a></span>`,
		"account not configured",
		"DomainHaven keeps its 2 domains as they were at the last successful sync.",
		`<a href="?page=account-old">account page</a>`,
		"All good: ",
		`<strong class="dh-alarm">1 not configured</strong>`,
	}
	last := -1
	for _, want := range order {
		i := strings.Index(page[last+1:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", want, page)
		}
		last += 1 + i
	}
	if strings.Contains(page, "data-dh-notices hidden") || strings.Contains(page, "sync failed") {
		t.Errorf("overview:\n%s", page)
	}
	// Der älteste Sync zählt nur Konten, die noch abgerufen werden
	if !strings.Contains(page, "oldest sync <span class=\"dh-mono\">"+dateTime(ptr(fixedNow))) {
		t.Errorf("oldest sync counts the unconfigured account:\n%s", page)
	}
}

func TestAccountPageOfAnUnconfiguredAccountOffersToRemoveItsDomains(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(notConfiguredDataset(), fixedNow)

	// Assert
	page := string(pages[AccountPage("old")])
	for _, want := range []string{
		"<strong>This account is not configured any more.</strong> DomainHaven keeps its 2 domains",
		"kept&#46;example", "kept2&#46;example",
		"Removing takes the domains of this account",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("account page lacks %q:\n%s", want, page)
		}
	}
	match := regexp.MustCompile(`data-dh-remove-domains="([^"]*)"`).FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("no remove button data:\n%s", page)
	}
	var data removeDomainsData
	if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &data); err != nil {
		t.Fatal(err)
	}
	if data.Account != "old" || data.Count != "2 domains" || data.Texts != msg.RemoveDomains {
		t.Errorf("data = %+v", data)
	}
	if other := string(pages[AccountPage("a")]); strings.Contains(other, "data-dh-remove-domains") || strings.Contains(other, "not configured") {
		t.Errorf("configured account page:\n%s", other)
	}
}

func TestRegistrarsAndDomainsPagesMarkAnUnconfiguredAccount(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(notConfiguredDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageRegistrars, PageDomains} {
		page := string(pages[name])
		if !strings.Contains(page, "<strong>Old IONOS is not configured any more.</strong> DomainHaven keeps its domains") {
			t.Errorf("%s lacks the alert:\n%s", name, page)
		}
	}
	if page := string(pages[PageRegistrars]); !strings.Contains(page, `✕</span> not configured`) {
		t.Errorf("registrars table lacks the status:\n%s", page)
	}
}

func TestDetailPageSaysTheSyncArchivedALostDomain(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	lost := model.Domain{Name: "lost.example", Account: "a", Source: model.SourceRegistrar, ArchivedAt: ptr(fixedNow), LostAt: ptr(fixedNow)}
	user := model.Domain{Name: "user.example", Account: "a", Source: model.SourceRegistrar, ArchivedAt: ptr(fixedNow)}
	ds.Domains = []model.Domain{lost, user}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	lostPage, _ := DomainPage("lost.example")
	if page := string(pages[lostPage]); !strings.Contains(page, "<strong>Archived by the sync on") || strings.Contains(page, "<strong>Archived on") {
		t.Errorf("lost page:\n%s", page)
	}
	userPage, _ := DomainPage("user.example")
	if page := string(pages[userPage]); strings.Contains(page, "Archived by the sync") || !strings.Contains(page, "<strong>Archived on") {
		t.Errorf("user page:\n%s", page)
	}
}
