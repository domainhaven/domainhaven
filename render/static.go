package render

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Kopfzeile, Menü, Fußleiste und die Seite "Add domain" hängen nicht vom Bestand
// ab. Sie werden beim Start in die eingebettete Oberfläche eingesetzt (web),
// damit ihre Texte wie alle anderen in strings.go stehen.

// HeaderPage ist header.md. Die Menüeinträge kommen aus menu.json (MenuPage); den
// Zähler der Hinweise füllt notices.js.
func HeaderPage() []byte {
	var b bytes.Buffer
	b.WriteString("<div class=\"site-header\">\n")
	fmt.Fprintf(&b, "<a class=\"skip-link\" href=\"#main\">%s</a>\n", msg.SkipLink)
	fmt.Fprintf(&b, "<a class=\"brand\" href=\".\" aria-label=\"%s\"><img src=\"assets/img/mark-on-dark.svg\" alt=\"\" width=\"24\" height=\"24\"><span class=\"brand-name\" aria-hidden=\"true\">domainhaven<span class=\"brand-cursor\">_</span></span></a>\n", msg.HomeLabel)
	b.WriteString("{{menu:main}}\n")
	fmt.Fprintf(&b, "<a class=\"dh-header-action\" href=\"?page=%s\"><span aria-hidden=\"true\">+</span> %s</a>\n", PageAddDomain, msg.AddDomainLink)
	b.WriteString("<a class=\"dh-header-notices\" href=\".#notices\" data-dh-notice-count hidden></a>\n</div>\n")
	return b.Bytes()
}

// FooterPage ist footer.md ohne die Versionszeile (web.WithFooter).
func FooterPage() []byte {
	return []byte("<div class=\"site-footer\">\n<p class=\"footer-note\">" + msg.FooterNote + "</p>\n</div>\n")
}

// AddDomainPage ist pages/add-domain.md mit den beiden Formularen aus
// showdown-forms. Aus den Beschriftungen bildet showdown-forms die
// Feldnamen, die core-forms.js liest (domain, account, expires, renewal_cost,
// currency, notes); add-domain.js bekommt seine Texte als JSON.
func AddDomainPage() []byte {
	a := msg.AddDomain
	texts, err := json.Marshal(a.Script)
	if err != nil {
		// Die Texte sind feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "<h1 class=\"dh-visually-hidden\">%s</h1>\n\n", a.Title)
	b.WriteString("<p class=\"dh-command\"><span class=\"dh-prompt\" aria-hidden=\"true\">$</span> <span class=\"dh-command-text\">domainhaven add</span></p>\n\n")
	fmt.Fprintf(&b, "<p class=\"dh-lead\">%s</p>\n\n", a.Intro)
	writeDisclosure(&b, a.About, a.More)
	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n\n", a.SectionLookup)
	fmt.Fprintf(&b, ":::form\n%s* = ___\n[[ %s ]]\n:::\n\n", a.FieldDomain, a.LookUp)
	fmt.Fprintf(&b, "<h2 class=\"dh-label\">%s</h2>\n\n", a.SectionSave)
	fmt.Fprintf(&b, ":::form\n%s* = ___\n%s* = ___\n%s = ___:date\n%s = ___\n%s = {(EUR), USD, GBP, CHF}\n%s = [___]:3\n[[ %s ]]\n:::\n\n",
		a.FieldDomain, a.FieldAccount, a.FieldExpires, a.FieldRenewal, a.FieldCurrency, a.FieldNotes, a.Save)
	fmt.Fprintf(&b, "<div data-dh-add=\"%s\" hidden></div>\n", Text(string(texts)))
	return b.Bytes()
}

// menuItem ist ein Eintrag im Hauptmenü von markdown-pages.js.
type menuItem struct {
	Title string `json:"title"`
	Href  string `json:"href,omitempty"`
	Page  string `json:"page,omitempty"`
}

// MenuPage ist menu.json: das Hauptmenü der Kopfzeile ({{menu:main}}).
func MenuPage() []byte {
	menu := map[string][]menuItem{"main": {
		{Title: msg.MenuOverview, Href: "."},
		{Title: msg.MenuDomains, Page: PageDomains},
		{Title: msg.MenuStats, Page: PageStats},
		{Title: msg.MenuRegistrars, Page: PageRegistrars},
	}}
	content, err := json.MarshalIndent(menu, "", "  ")
	if err != nil {
		// Feste Strings; Marshal kann hier nicht scheitern
		panic(err)
	}
	return append(content, '\n')
}
