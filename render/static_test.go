package render

import (
	"encoding/json"
	"html"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestHeaderPageLinksToTheAddDomainPageAndKeepsTheMenu(t *testing.T) {
	t.Parallel()
	// Act
	page := string(HeaderPage())

	// Assert
	for _, want := range []string{msg.SkipLink, msg.HomeLabel, msg.AddDomainLink, "{{menu:main}}", `href="?page=add-domain"`, "data-dh-notice-count"} {
		if !strings.Contains(page, want) {
			t.Errorf("header.md lacks %q:\n%s", want, page)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(page), "</div>") {
		t.Errorf("header.md does not end with </div>:\n%s", page)
	}
}

func TestFooterPageShowsTheNote(t *testing.T) {
	t.Parallel()
	// Act
	page := string(FooterPage())

	// Assert
	if !strings.Contains(page, msg.FooterNote) || !strings.HasSuffix(strings.TrimSpace(page), "</div>") {
		t.Errorf("footer.md = %s", page)
	}
}

func TestAddDomainPageFieldNamesMatchTheScript(t *testing.T) {
	t.Parallel()
	// Arrange: wie fieldName in showdown-forms
	clean := regexp.MustCompile(`[^\p{L}\p{N}_-]`)
	name := func(label string) string {
		return clean.ReplaceAllString(strings.Join(strings.Fields(strings.ToLower(label)), "_"), "")
	}
	a := msg.AddDomain

	// Act
	got := []string{name(a.FieldDomain), name(a.FieldAccount), name(a.FieldExpires), name(a.FieldRenewal), name(a.FieldCurrency), name(a.FieldNotes)}

	// Assert
	if want := "domain account expires renewal_cost currency notes"; strings.Join(got, " ") != want {
		t.Errorf("field names = %v, want %s", got, want)
	}
}

func TestAddDomainPageHandsTheScriptItsTexts(t *testing.T) {
	t.Parallel()
	// Act
	page := string(AddDomainPage())

	// Assert
	found := regexp.MustCompile(`data-dh-add="([^"]*)"`).FindStringSubmatch(page)
	if found == nil || strings.Count(page, ":::form") != 2 {
		t.Fatalf("add-domain.md:\n%s", page)
	}
	var texts addScriptUI
	if err := json.Unmarshal([]byte(html.UnescapeString(found[1])), &texts); err != nil {
		t.Fatal(err)
	}
	if texts != msg.AddDomain.Script {
		t.Errorf("texts = %+v", texts)
	}
}

func TestAddDomainTextsCoverEveryKeyOfTheLookupResult(t *testing.T) {
	t.Parallel()
	// Arrange
	script, err := os.ReadFile("../web/assets/js/core-forms.js")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(script), "function accountText(")
	end := strings.Index(string(script), "function lookupPrefill(")
	if start < 0 || end < start {
		t.Fatal("core-forms.js: accountText or lookupPrefill not found")
	}
	encoded, err := json.Marshal(msg.AddDomain.Script)
	if err != nil {
		t.Fatal(err)
	}
	var texts map[string]string
	if err := json.Unmarshal(encoded, &texts); err != nil {
		t.Fatal(err)
	}

	// Act
	keys := regexp.MustCompile(`'([a-zA-Z]+)'`).FindAllStringSubmatch(string(script[start:end]), -1)

	// Assert
	used := 0
	for _, k := range keys {
		if k[1] == "manual" {
			continue
		}
		used++
		if texts[k[1]] == "" {
			t.Errorf("addScriptUI has no text for %q", k[1])
		}
	}
	if used < 20 {
		t.Errorf("found only %d keys in core-forms.js", used)
	}
}

func TestMenuPageNamesThePagesWithTheirTexts(t *testing.T) {
	t.Parallel()
	// Act
	var menu map[string][]menuItem
	err := json.Unmarshal(MenuPage(), &menu)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := []menuItem{
		{Title: msg.MenuOverview, Href: "."},
		{Title: msg.MenuDomains, Page: PageDomains},
		{Title: msg.MenuStats, Page: PageStats},
		{Title: msg.MenuRegistrars, Page: PageRegistrars},
	}
	if !slices.Equal(menu["main"], want) || len(menu) != 1 {
		t.Errorf("menu = %+v", menu)
	}
	for _, item := range want {
		if item.Title == "" {
			t.Errorf("empty menu title in %+v", item)
		}
	}
}
