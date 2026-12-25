package render

import (
	"encoding/json"
	"html"
	"regexp"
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
