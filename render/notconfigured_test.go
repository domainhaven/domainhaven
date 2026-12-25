package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

// Ein Konto, das nicht mehr konfiguriert ist, behält seine Domains; die
// Seiten sagen, warum, und was zu tun ist.
func TestPagesExplainAnAccountThatIsNoLongerConfigured(t *testing.T) {
	t.Parallel()
	// Arrange
	success := fixedNow.AddDate(0, 0, -1)
	ds := model.NewDataset()
	ds.Accounts = []model.AccountStatus{{
		ID: "inwx-main", Adapter: "inwx", LastAttempt: success, LastSuccess: &success,
		Error: "this account is no longer configured", NotConfigured: true, Domains: 2,
	}}
	for _, name := range []string{"a.example", "b.example"} {
		exp := fixedNow.AddDate(1, 0, 0)
		ds.Domains = append(ds.Domains, model.Domain{Name: name, Account: "inwx-main", Source: model.SourceRegistrar, Expires: &exp})
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	checks := map[string][]string{
		PageOverview:             {msg.TagNotConfigured, fmt.Sprintf(msg.HintNotConfigured, countDomains(2), PageRegistrars)},
		AccountPage("inwx-main"): {fmt.Sprintf(msg.AccountNotConfigured, PageRegistrars), "a.example", "b.example"},
		PageRegistrars:           {fmt.Sprintf(msg.NotConfiguredFor, Text("inwx-main"), accountAnchor(ds.Accounts[0], msg.AccountDetails)), msg.TagNotConfigured},
	}
	for page, wants := range checks {
		got := string(pages[page])
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q:\n%s", page, want, got)
			}
		}
		if strings.Contains(got, msg.TagSyncFailed) {
			t.Errorf("%s calls it a failed sync:\n%s", page, got)
		}
	}
}

func TestDetailPageSaysTheSyncArchivedALostDomain(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = []model.Domain{
		{Name: "lost.example", Account: "a", Source: model.SourceRegistrar, ArchivedAt: ptr(fixedNow), LostAt: ptr(fixedNow)},
		{Name: "user.example", Account: "a", Source: model.SourceRegistrar, ArchivedAt: ptr(fixedNow)},
	}

	// Act
	pages := Pages(ds, fixedNow)

	// Assert
	lost, _ := DomainPage("lost.example")
	if page := string(pages[lost]); !strings.Contains(page, "<strong>Archived by the sync on") || strings.Contains(page, "<strong>Archived on") {
		t.Errorf("lost page:\n%s", page)
	}
	user, _ := DomainPage("user.example")
	if page := string(pages[user]); strings.Contains(page, "Archived by the sync") || !strings.Contains(page, "<strong>Archived on") {
		t.Errorf("user page:\n%s", page)
	}
}
