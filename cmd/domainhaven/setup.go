package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/calendar"
	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/rdap"
	"github.com/domainhaven/domainhaven/refdata"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/registrar/inwx"
	"github.com/domainhaven/domainhaven/registrar/ionos"
	"github.com/domainhaven/domainhaven/registrar/manual"
	"github.com/domainhaven/domainhaven/registrar/ovhcloud"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/secret"
	"github.com/domainhaven/domainhaven/store"
	"github.com/domainhaven/domainhaven/summary"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// pagesDir ist das Verzeichnis der erzeugten Seiten im Datenverzeichnis.
const pagesDir = "pages"

// Referenzdateien im Datenverzeichnis. Die Public Suffix List ändert sich
// selten; publicsuffix.org bittet, sie nicht öfter als täglich zu laden.
const (
	cacheDirName      = "cache"
	suffixListFile    = "public_suffix_list.dat"
	suffixListHost    = "publicsuffix.org"
	suffixListMaxAge  = 7 * 24 * time.Hour
	suffixListMaxSize = 4 << 20
)

// app sind die Teile, die serve und sync gemeinsam haben.
type app struct {
	cfg config.Config
	// accounts sind die Konten aus config.json und die erkannten beim Start;
	// cfg.Accounts bleibt bei denen aus config.json
	accounts []model.RegistrarAccount
	// accountSet sind dieselben Konten für Sync und Live-Abfrage; die
	// Oberfläche ersetzt sie nach dem Speichern
	accountSet *registrar.AccountSet
	// detection sind die beim Start erkannten Konten; nach dem Speichern
	// werden sie wieder mit config.json zusammengeführt
	detection registrar.Detection
	log       *slog.Logger
	store     *store.JSONFile
	repo      *dhsync.Repo
	syncer    *dhsync.Syncer
	domains   *manual.Service
	archiver  *dhsync.Archiver
	secrets   secret.Backend
	// notifier ist nil, solange Benachrichtigungen aus sind
	notifier notify.Notifier
	calendar *calendar.Service
	summary  *summary.Service
	http     *registrar.HTTP
	now      func() time.Time
}

// setup liest Flags und Konfiguration und baut alle Komponenten. extra
// registriert zusätzliche Flags eines Unterbefehls.
func setup(ctx context.Context, name string, args []string, e env, extra func(*flag.FlagSet)) (app, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	dataDirFlag := flags.String("data-dir", "", "data directory (env "+config.EnvDataDir+", default "+config.DefaultDataDir+")")
	if extra != nil {
		extra(flags)
	}
	if err := parseFlags(flags, args, e); err != nil {
		return app{}, err
	}

	dataDir := config.DataDir(*dataDirFlag, e.getenv)
	cfg, err := config.Load(dataDir, e.getenv, e.readFile)
	if err != nil {
		return app{}, fmt.Errorf("config: %w", err)
	}
	log := newLogger(e.stderr, cfg.LogFormat, cfg.LogLevel)

	registry := e.registry
	if registry == nil {
		if registry, err = defaultRegistry(); err != nil {
			return app{}, err
		}
	}
	if err := registry.CheckAccounts(cfg.Accounts); err != nil {
		return app{}, fmt.Errorf("config: %w", err)
	}
	// Die Umgebung eines Prozesses ändert sich nicht; einmal beim Start
	// erkennen genügt. Dateien hinter _FILE liest jeder Sync neu.
	var detection registrar.Detection
	if e.environ != nil {
		detection = registry.Detect(config.EnvPrefix, e.environ())
		if err := errors.Join(detection.Invalid...); err != nil {
			return app{}, fmt.Errorf("config: %w", err)
		}
	}
	merged := detection.Merge(cfg.Accounts)
	logDetection(log, registry, merged)
	logUnknownVariables(log, merged)
	accounts := merged.Accounts
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return app{}, fmt.Errorf("data directory: %w", err)
	}

	now := e.now
	if now == nil {
		now = time.Now
	}
	httpClient := e.http
	if httpClient == nil {
		httpClient = registrar.NewHTTP()
	}
	cacheDir := filepath.Join(dataDir, cacheDirName)
	secrets := secret.Env{Getenv: e.getenv, ReadFile: e.readFile}
	deps := registrar.Deps{Secrets: secrets, HTTP: httpClient, Logger: log, Now: now, PricesWithVAT: cfg.PricesWithVAT}
	st := store.NewJSONFile(dataDir)
	contacts := store.NewContactsJSON(dataDir)
	repo := &dhsync.Repo{Store: st, Publisher: render.Renderer{Dir: filepath.Join(dataDir, pagesDir), Now: now, Logger: log, Contacts: contacts},
		RecordPriceChanges: cfg.PriceHistory, Now: now}
	auditLog := audit.Slog{Logger: log}
	accountSet := registrar.NewAccountSet(accounts)

	var enricher *manual.Enricher
	var rdapClient *rdap.Client
	if cfg.RDAPEnabled {
		rdapClient = rdap.New(rdap.Options{HTTP: httpClient, CacheDir: cacheDir, Logger: log, Now: now})
		enricher = &manual.Enricher{RDAP: rdapClient, Now: now, Logger: log}
	}
	suffixes := refdata.New(refdata.Source{
		Name:    "public suffix list",
		URL:     domainname.SuffixListURL,
		Path:    filepath.Join(cacheDir, suffixListFile),
		MaxAge:  suffixListMaxAge,
		MaxSize: suffixListMaxSize,
	}, domainname.ParseSuffixList, httpClient.Client(suffixListHost), log, now)

	syncer := &dhsync.Syncer{
		Accounts: accountSet,
		Registry: registry,
		Deps:     deps,
		Repo:     repo,
		Audit:    auditLog,
		Logger:   log,
		Now:      now,

		AccountTimeout: cfg.AccountTimeLimit,
	}
	// Ein nil-Zeiger in einem Interface wäre nicht nil; deshalb nur bei Bedarf setzen
	if enricher != nil {
		syncer.Manual = enricher
		syncer.Fill = rdapClient
		syncer.Contacts = contacts
	}
	notifier, err := newNotifier(ctx, cfg.Notify, cfg.Mode, secrets, httpClient)
	if err != nil {
		return app{}, err
	}
	if notifier != nil {
		syncer.Observer = &notify.Service{Notifier: notifier, State: store.NewNotifyJSON(dataDir), Days: reminderDays(cfg),
			BaseURL: cfg.BaseURL, Logger: log, Now: now}
	}
	return app{
		calendar: &calendar.Service{Store: st, Tokens: calendar.NewTokens(dataDir, now), Days: reminderDays(cfg),
			BaseURL: cfg.BaseURL, Audit: auditLog, Now: now},
		summary:    &summary.Service{Store: st, Keys: summary.NewKeys(dataDir, now), Audit: auditLog, Now: now},
		notifier:   notifier,
		http:       httpClient,
		now:        now,
		cfg:        cfg,
		accounts:   accounts,
		accountSet: accountSet,
		detection:  detection,
		log:        log,
		store:      st,
		repo:       repo,
		secrets:    secrets,
		syncer:     syncer,
		archiver:   &dhsync.Archiver{Repo: repo, Accounts: accountSet, Audit: auditLog, Now: now},
		domains: &manual.Service{
			Suffixes: suffixes,
			Enricher: enricher,
			Accounts: accountSet,
			Repo:     repo,
			Audit:    auditLog,
			Now:      now,
		},
	}, nil
}

// reminderDays sind die Schwellen der Erinnerungen an Abläufe, für ntfy und
// für die Erinnerungen im Kalender: ohne Einstellung die Standardwerte,
// mit DOMAINHAVEN_NOTIFY_DAYS=none keine.
func reminderDays(cfg config.Config) []int {
	if cfg.Notify.Days == nil {
		return notify.DefaultDays
	}
	return cfg.Notify.Days
}

// adapterSpecs sind die Adapter, die das Formular auf der Seite Registrars
// anbietet, in der Reihenfolge der Auswahl.
func adapterSpecs() []registrar.Spec {
	return []registrar.Spec{inwx.Spec, ionos.Spec, ovhcloud.Spec, registrar.ManualSpec}
}

func defaultRegistry() (*registrar.Registry, error) {
	r := registrar.NewRegistry()
	if err := inwx.Register(r); err != nil {
		return nil, err
	}
	if err := ionos.Register(r); err != nil {
		return nil, err
	}
	if err := ovhcloud.Register(r); err != nil {
		return nil, err
	}
	return r, nil
}
