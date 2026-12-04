package render

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// FooterInfo sind die Angaben der Fußleiste zur laufenden Version. Weitere
// Hinweise (etwa zu Sicherheitsmeldungen) kommen als eigene Felder dazu und
// bekommen in Footer eine eigene Zeile.
type FooterInfo struct {
	Version    string    // "0.1.0", "nightly" oder "dev"
	ReleaseURL string    // Release-Notes; leer außer bei Releases
	Commit     string    // kurzer Commit; leer, wenn unbekannt
	CommitURL  string    // leer, wenn unbekannt
	CommitDate time.Time // null, wenn unbekannt
	// Update ist eine neuere Version; nil, wenn keine bekannt ist
	Update *FooterLink
}

// FooterLink ist ein Text mit Link.
type FooterLink struct {
	Text string
	URL  string
}

// Footer setzt die Zeilen der Fußleiste zur Version als HTML zusammen.
// Alle Werte werden maskiert. Ist alles in Ordnung, bleibt es bei der
// schlichten Versionszeile; nur ein Update bekommt eine Hervorhebung.
func Footer(f FooterInfo) string {
	var b strings.Builder
	b.WriteString(`<p class="footer-build">`)
	b.WriteString(footerAnchor(fmt.Sprintf(msg.FooterVersion, html.EscapeString(f.Version)), f.ReleaseURL, msg.FooterReleaseTitle))
	if f.Commit != "" {
		title := msg.FooterCommitTitle
		if !f.CommitDate.IsZero() {
			title = fmt.Sprintf(msg.FooterCommitDated, f.CommitDate.UTC().Format(msg.DateLayout))
		}
		b.WriteString(` <span aria-hidden="true">·</span> `)
		b.WriteString(footerAnchor(`<code>`+html.EscapeString(f.Commit)+`</code>`, f.CommitURL, title))
	}
	b.WriteString(`</p>`)
	if f.Update != nil {
		link := footerAnchor(html.EscapeString(f.Update.Text), f.Update.URL, msg.FooterUpdateTitle)
		fmt.Fprintf(&b, "\n"+`<p class="footer-update">%s</p>`, fmt.Sprintf(msg.FooterUpdate, link))
	}
	return b.String()
}

// footerAnchor verlinkt content (schon HTML) mit href, wenn es eines gibt.
func footerAnchor(content, href, title string) string {
	if href == "" {
		return `<span>` + content + `</span>`
	}
	return `<a href="` + html.EscapeString(href) + `" title="` + html.EscapeString(title) + `">` + content + `</a>`
}
