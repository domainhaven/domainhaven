package main

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/update"
)

// sbomDir ist das Verzeichnis im Image mit SBOM und Funden; Tests setzen es um.
var sbomDir = update.SBOMDir

// updateCacheFile hält das Ergebnis der letzten Abfrage bei GitHub.
const updateCacheFile = "update-check.json"

// newUpdateChecker baut den Update-Check, oder nil, wenn er aus ist oder
// der Build keine Release-Version hat. edge und dev fragen nicht: ihr
// Stand liegt zwischen zwei Releases, ein Vergleich mit dem neuesten Release
// sagt darüber nichts (docs/releases.md). apiURL ersetzt in Tests die
// Adresse; leer heißt GitHub.
func newUpdateChecker(a app, build update.Build, apiURL string) *update.Checker {
	mode := a.cfg.UpdateCheck
	if !mode.On() {
		a.log.Info("update check off; no connection to "+update.APIHost, "env", config.EnvUpdateCheck+"=version, security or all turns it on")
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
		UserAgent:     "domainhaven/" + current.String() + " (+" + update.Repository + ")",
		Client:        a.http.Client(update.APIHost),
		URL:           apiURL,
		VersionCheck:  mode.Version(),
		SecurityCheck: mode.Security(),
		SBOMDir:       sbomDir,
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
	} else {
		a.log.Info("update and security notices show on the overview after sign-in (or with " + config.EnvMode + "=dev); set " + config.EnvNtfyTopic + " to receive them through ntfy as well")
	}
	a.log.Info("update check on; asks "+update.APIHost+" once a day", "mode", string(mode), "version", current.String(),
		"urls", strings.Join(c.URLs(), " "), "env", config.EnvUpdateCheck+"=off turns it off")
	return c
}

// footerInfo sind die Angaben der Fußleiste.
func footerInfo(build update.Build) render.FooterInfo {
	return render.FooterInfo{
		Version:    build.Label(),
		ReleaseURL: build.ReleaseURL(),
		Commit:     build.ShortCommit(),
		CommitURL:  build.CommitURL(),
		CommitDate: build.BuiltOn(),
	}
}
