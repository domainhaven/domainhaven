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
	// Advisories sind Sicherheitsmeldungen zur laufenden Version
	Advisories []FooterAdvisory
	// Vulns sind bekannte Schwachstellen im Image; nil ohne
	Vulns *FooterVulns
}

// FooterAdvisory ist eine Sicherheitsmeldung, die die laufende Version
// betrifft.
type FooterAdvisory struct {
	ID      string // GHSA-…
	Summary string
	URL     string
	// FixedIn ist die veröffentlichte Version mit der Korrektur; leer, wenn
	// es noch keine gibt
	FixedIn string
}

// FooterVulns fasst die bekannten Schwachstellen der laufenden Version
// zusammen.
type FooterVulns struct {
	Count, Critical, High int
	ReportURL             string // Release der laufenden Version
	// Fixed Funde behebt die Version FixedIn (FixURL); null, wenn keine
	Fixed   int
	FixedIn string
	FixURL  string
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
	for _, a := range f.Advisories {
		text := msg.FooterAdvisoryOpen
		if a.FixedIn != "" {
			text = fmt.Sprintf(msg.FooterAdvisoryFixed, html.EscapeString(a.FixedIn))
		}
		title := a.ID
		if a.Summary != "" {
			title = fmt.Sprintf(msg.FooterAdvisoryTitle, a.ID, a.Summary)
		}
		fmt.Fprintf(&b, "\n"+`<p class="footer-alert">%s</p>`, footerAnchor(text, a.URL, title))
	}
	if v := f.Vulns; v != nil && v.Count > 0 {
		fmt.Fprintf(&b, "\n"+`<p class="footer-alert">%s</p>`, footerVulns(*v))
	}
	return b.String()
}

// footerVulns ist die Zeile zu bekannten Schwachstellen, etwa
// "2 known vulnerabilities (1 high) – fixed in 0.1.1".
func footerVulns(v FooterVulns) string {
	count := msg.FooterVulnOne
	if v.Count != 1 {
		count = fmt.Sprintf(msg.FooterVulnMany, v.Count)
	}
	var severe []string
	if v.Critical > 0 {
		severe = append(severe, fmt.Sprintf(msg.FooterVulnCritical, v.Critical))
	}
	if v.High > 0 {
		severe = append(severe, fmt.Sprintf(msg.FooterVulnHigh, v.High))
	}
	if len(severe) > 0 {
		count += " (" + strings.Join(severe, ", ") + ")"
	}
	count = footerAnchor(count, v.ReportURL, msg.FooterVulnTitle)
	switch {
	case v.Fixed <= 0 || v.FixedIn == "":
		return fmt.Sprintf(msg.FooterVulnOpen, count)
	case v.Fixed >= v.Count:
		return fmt.Sprintf(msg.FooterVulnFixed, count, footerAnchor(html.EscapeString(v.FixedIn), v.FixURL, msg.FooterVulnFixTitle))
	}
	return fmt.Sprintf(msg.FooterVulnSomeFixed, count, v.Fixed, footerAnchor(html.EscapeString(v.FixedIn), v.FixURL, msg.FooterVulnFixTitle))
}

// footerAnchor verlinkt content (schon HTML) mit href, wenn es eines gibt.
func footerAnchor(content, href, title string) string {
	if href == "" {
		return `<span>` + content + `</span>`
	}
	return `<a href="` + html.EscapeString(href) + `" title="` + html.EscapeString(title) + `">` + content + `</a>`
}
