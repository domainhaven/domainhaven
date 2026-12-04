package render

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// FooterInfo sind die Angaben der Fußleiste zur laufenden Version. Die
// Fußleiste bekommt sie nur mit Anmeldung (cmd/domainhaven serve); Hinweise
// auf Updates und Sicherheitsmeldungen gehen über ntfy, nicht in die
// Oberfläche.
type FooterInfo struct {
	Version    string    // "0.1.0", "nightly" oder "dev"
	ReleaseURL string    // Release-Notes; leer außer bei Releases
	Commit     string    // kurzer Commit; leer, wenn unbekannt
	CommitURL  string    // leer, wenn unbekannt
	CommitDate time.Time // null, wenn unbekannt
}

// Footer setzt die Versionszeile der Fußleiste als HTML zusammen. Alle Werte
// werden maskiert.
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
	return b.String()
}

// footerAnchor verlinkt content (schon HTML) mit href, wenn es eines gibt.
func footerAnchor(content, href, title string) string {
	if href == "" {
		return `<span>` + content + `</span>`
	}
	return `<a href="` + html.EscapeString(href) + `" title="` + html.EscapeString(title) + `">` + content + `</a>`
}
