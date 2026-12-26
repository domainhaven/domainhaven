package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/domainhaven/domainhaven/accounts"
	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/httpapi"
	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/notice"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/store"
	dhsync "github.com/domainhaven/domainhaven/sync"
	"github.com/domainhaven/domainhaven/update"
	"github.com/domainhaven/domainhaven/web"
)

func serve(ctx context.Context, args []string, e env) error {
	var noSync *bool
	a, err := setup(ctx, "serve", args, e, func(f *flag.FlagSet) {
		noSync = f.Bool("no-sync", false, "do not sync; serve the pages rendered from domains.json (for example for a preview)")
	})
	if err != nil {
		return err
	}
	auth, err := newAuth(ctx, a.cfg, a.secrets)
	if err != nil {
		return err
	}
	ui := web.FS()
	if note := headerNotes(a.cfg); note != "" {
		if ui, err = web.WithHeaderNote(ui, note); err != nil {
			return err
		}
	}
	build := e.buildInfo()
	checker := newUpdateChecker(a, build, e.updateURL)
	// Version und Commit in prod nur mit Anmeldung: ohne sie sähe jeder, der
	// die Adresse erreicht, welche Version läuft. Dieselbe Entscheidung gilt
	// für die Hinweise auf Updates und Sicherheitsmeldungen (notice).
	if a.cfg.ShowsInstanceDetails() {
		footer := render.Footer(footerInfo(build))
		if ui, err = web.WithFooter(ui, func() string { return footer }); err != nil {
			return err
		}
	}

	// os.Root hält Zugriffe im Datenverzeichnis, auch bei Symlinks nach außen
	root, err := os.OpenRoot(a.cfg.DataDir)
	if err != nil {
		return fmt.Errorf("data directory: %w", err)
	}
	defer root.Close()
	pages, err := fs.Sub(root.FS(), pagesDir)
	if err != nil {
		return fmt.Errorf("pages directory: %w", err)
	}

	// Wahr, sobald die Frage beim ntfy-Server ein offenes Topic bestätigt
	var openTopic atomic.Bool
	notices := newNotices(a, build, checker)
	notices.OpenTopic = openTopic.Load

	opts := httpapi.Options{
		Store:    a.store,
		Auth:     auth,
		UI:       ui,
		Pages:    pages,
		Domains:  a.domains,
		Archive:  a.archiver,
		Calendar: a.calendar,
		Summary:  a.summary,
		Notices:  notices,
		Logger:   a.log,
		// Unter anderen Namen als diesen, einer IP-Adresse oder localhost
		// antwortet der Server mit 421
		AllowedHosts: a.cfg.HostNames(),
		// Nur von diesen Gegenstellen nimmt das Log den Client aus
		// X-Forwarded-For
		TrustedProxies: a.cfg.TrustedProxies,
		// Mit einer Basis-URL über HTTPS soll der Browser nur noch HTTPS nehmen
		HSTS: a.cfg.HTTPS(),
		// In dev nennen Antworten mit 500 den Grund, in prod nur das Log
		DetailedErrors: a.cfg.Mode.DetailedErrors(),
	}
	accountsService := &accounts.Service{
		DataDir:  a.cfg.DataDir,
		ReadFile: e.readFile,
		Getenv:   e.getenv,
		Specs:    adapterSpecs(),
		Accounts: a.accountSet,
		// Erkannte Konten bleiben nach dem Speichern erhalten, solange
		// config.json sie nicht übernimmt
		Merge: func(configured []model.RegistrarAccount) []model.RegistrarAccount {
			return a.detection.Merge(configured).Accounts
		},
		Audit: audit.Slog{Logger: a.log},
		Now:   e.now,
	}
	var scheduler *dhsync.Scheduler
	if *noSync {
		// Ohne Sync die Seiten einmal aus domains.json erzeugen, etwa für eine Vorschau
		if err := a.repo.Republish(ctx); err != nil {
			return fmt.Errorf("render pages: %w", err)
		}
	} else {
		// Die Seiten gleich aus domains.json erzeugen, damit die Seite Registrars
		// mit dem Formular schon da ist, bevor der erste Sync fertig ist
		if err := a.repo.Republish(ctx); err != nil {
			a.log.Warn("render pages before the first sync", "err", err)
		}
		scheduler = dhsync.NewScheduler(a.syncer, a.cfg.SyncInterval, a.log)
		opts.Sync = scheduler
		accountsService.Sync = scheduler
	}
	opts.Accounts = accountsService
	handler, err := httpapi.NewHandler(opts)
	if err != nil {
		return err
	}

	listen := e.listen
	if listen == nil {
		listen = net.Listen
	}
	ln, err := listen("tcp", a.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	logStartup(e.stderr, a.log, a.cfg, build, a.accounts, ln.Addr().String(), scheduler != nil, e.getenv)
	waitShutdownLog := logShutdown(ctx, a.log)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	warnOldBuild(ctx, &wg, a.log, build, a.now)
	// Neben dem Start her, damit ein langsamer Server nichts aufhält
	if ntfy, ok := a.notifier.(topicAccess); ok {
		wg.Go(func() { checkTopicAccess(ctx, a.log, a.cfg.Notify, ntfy, &openTopic) })
	}
	if scheduler != nil {
		wg.Go(func() { scheduler.Run(ctx) })
	}
	if checker != nil {
		wg.Go(func() { checker.Run(ctx) })
	}

	err = httpapi.Serve(ctx, httpapi.NewServer(handler, a.log), ln)
	// Ein laufender Sync bricht mit dem Kontext ab; erst danach endet serve
	cancel()
	wg.Wait()
	waitShutdownLog()
	if err != nil {
		a.log.Error("stopped with an error", "err", err)
		return err
	}
	a.log.Info("stopped")
	return nil
}

// newNotices baut die Hinweise der Oberfläche, unabhängig von ntfy. Ohne
// Update-Check (edge, dev oder abgeschaltet) gibt es keine Hinweise auf
// Updates und Advisories; die Funde, die das Image mitbringt, zeigt die
// Instanz trotzdem, denn sie brauchen kein Netz. Welche Arten die Instanz
// zeigt, legt notice.VisibilityFor fest.
func newNotices(a app, build update.Build, checker *update.Checker) *notice.Service {
	s := &notice.Service{Domains: a.store, State: store.NewNoticesJSON(a.cfg.DataDir), Current: build.Label(), Build: build,
		Days: reminderDays(a.cfg), Visibility: notice.VisibilityFor(a.cfg), Now: a.now,
		Image: readImageScan(a), ImageURL: build.ReleaseURL()}
	// Ein nil-Zeiger in einem Interface wäre nicht nil
	if checker != nil {
		s.Updates = checker
	}
	return s
}

// readImageScan liest die Funde, die das Image mitbringt, einmal beim Start.
// Ein Fehler steht im Log; die Instanz läuft ohne diese Hinweise weiter.
func readImageScan(a app) update.ImageScan {
	scan, err := update.ReadImageScan(sbomDir)
	if err != nil {
		a.log.Warn("vulnerabilities in the image not readable; no notices for them", "err", logsafe.Err(err))
		return update.ImageScan{}
	}
	if len(scan.Findings) > 0 {
		built := ""
		if !scan.Built.IsZero() {
			built = scan.Built.UTC().Format(time.DateOnly)
		}
		a.log.Info("known vulnerabilities in this image", "count", len(scan.Findings), "known_up_to", built)
	}
	return scan
}

// headerNotes sind die Hinweise am Ende der Kopfzeile (HTML): abgeschaltete
// Anmeldung und Entwicklungsumgebung, leer, wenn keiner gilt.
func headerNotes(cfg config.Config) string {
	var notes []string
	if cfg.Mode.Dev() {
		notes = append(notes, render.DevModeNote())
	}
	if cfg.Auth == config.AuthNone {
		notes = append(notes, render.AuthOffNote())
	}
	return strings.Join(notes, "\n")
}

// logShutdown loggt, sobald ctx endet, etwa durch SIGTERM von docker stop.
// Docker wartet danach 10 s bis SIGKILL; die Zeile zeigt, dass das Signal
// angekommen ist. Die gelieferte Funktion wartet, bis die Zeile geschrieben
// ist, falls sie schon läuft, damit nach serve nichts mehr ins Log schreibt.
func logShutdown(ctx context.Context, log *slog.Logger) (wait func()) {
	logged := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(logged)
		log.Info("shutting down", "reason", context.Cause(ctx).Error(), "timeout", httpapi.ShutdownTimeout.String())
	})
	return func() {
		if !stop() {
			<-logged
		}
	}
}
