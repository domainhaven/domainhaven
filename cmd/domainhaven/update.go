package main

import (
	"context"
	"path/filepath"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/update"
)

// updateCacheFile hält das Ergebnis der letzten Abfrage bei GitHub.
const updateCacheFile = "update-check.json"

// newUpdateChecker baut den Update-Check, oder nil, wenn er aus ist oder
// der Build keine Release-Version hat. nightly und dev fragen nicht: ihr
// Stand liegt zwischen zwei Releases, ein Vergleich mit dem neuesten Release
// sagt darüber nichts (docs/releases.md). apiURL ersetzt in Tests die
// Adresse; leer heißt GitHub.
func newUpdateChecker(a app, build update.Build, apiURL string) *update.Checker {
	if !a.cfg.UpdateCheck {
		a.log.Info("update check off; " + config.EnvUpdateCheck + "=false")
		return nil
	}
	if build.Kind() != update.KindRelease {
		a.log.Info("update check skipped; only release builds compare their version with the latest release",
			"version", build.Label())
		return nil
	}
	current, _ := update.ParseVersion(build.Version)
	c := &update.Checker{
		Current: current,
		// Nur Name und Version des Programms, nichts über die Instanz
		UserAgent: "domainhaven/" + current.String() + " (+" + update.Repository + ")",
		Client:    a.http.Client(append([]string{update.APIHost}, update.AssetHosts...)...),
		URL:       apiURL,
		// Derselbe Schalter: Advisories und Fund-Datei kommen vom selben Host
		SecurityCheck: true,
		Path:          filepath.Join(a.cfg.DataDir, cacheDirName, updateCacheFile),
		Logger:        a.log,
		Now:           a.now,
	}
	if a.notifier != nil {
		notifier := a.notifier
		c.OnNew = func(ctx context.Context, r update.Release) error {
			return notify.UpdateAvailable(ctx, notifier, r.Version, current.String(), r.URL)
		}
		c.OnSecurity = func(ctx context.Context, ns []update.Notice) error {
			findings := make([]notify.SecurityFinding, 0, len(ns))
			for _, n := range ns {
				findings = append(findings, notify.SecurityFinding{ID: n.ID, Severity: n.Severity, Summary: n.Summary, FixedIn: n.FixedIn})
			}
			click := ns[0].URL
			if len(ns) > 1 {
				click = update.ReleaseURL(current.String())
			}
			return notify.SecurityNotice(ctx, notifier, current.String(), findings, click)
		}
	}
	a.log.Info("update check on; asks "+update.APIHost+" once a day for the latest release, security advisories and known vulnerabilities of this version",
		"version", current.String(), "env", config.EnvUpdateCheck+"=false turns it off")
	return c
}

// footerInfo sind die Angaben der Fußleiste; checker darf nil sein.
func footerInfo(build update.Build, checker *update.Checker) render.FooterInfo {
	f := render.FooterInfo{
		Version:    build.Label(),
		ReleaseURL: build.ReleaseURL(),
		Commit:     build.ShortCommit(),
		CommitURL:  build.CommitURL(),
		CommitDate: build.BuiltOn(),
	}
	if r, ok := checker.Available(); ok {
		f.Update = &render.FooterLink{Text: r.Version, URL: r.URL}
	}
	sec := checker.Security()
	for _, a := range sec.Advisories {
		f.Advisories = append(f.Advisories, render.FooterAdvisory{ID: a.ID, Summary: a.Summary, URL: a.URL, FixedIn: a.FixedIn})
	}
	if v := sec.Vulns; v != nil {
		f.Vulns = &render.FooterVulns{Count: v.Count, Critical: v.Critical, High: v.High, ReportURL: v.ReportURL,
			Fixed: v.Fixed, FixedIn: v.FixedIn, FixURL: v.FixURL}
	}
	return f
}
