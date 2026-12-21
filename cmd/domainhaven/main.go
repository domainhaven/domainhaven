// Command domainhaven ist der Einstiegspunkt: Unterbefehle und Verdrahtung
// aller Komponenten. Hier entstehen alle Abhängigkeiten; es gibt keinen
// globalen Zustand außer den Build-Infos.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/accounts"
	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/calendar"
	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/httpapi"
	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/notice"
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
	"github.com/domainhaven/domainhaven/update"
	"github.com/domainhaven/domainhaven/web"
)

// Build-Infos, gesetzt per -ldflags "-X main.version=...". Nur main liest
// sie und gibt sie über env weiter.
var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

// Referenzen der Zugangsdaten für die Oberfläche, jeweils auch mit _FILE.
const (
	envAuthUser     = config.EnvAuthUser
	envAuthPassword = config.EnvAuthPassword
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

const usage = `Usage: domainhaven <command> [flags]

Commands:
  serve        run the web server and the sync scheduler (default command in the container)
  sync         run one sync of all registrar accounts and exit
  healthcheck  check that the local server answers on /healthz (container health check)
  notify-test  send a test notification to the configured ntfy topic and exit
  calendar-reset
               create a new calendar subscription link; the old link stops working
  summary-key-reset
               create a new key for dashboards (/api/summary); the old key stops working
  version      print version information
`

// env sind die Verbindungen zur Außenwelt; Tests ersetzen sie.
type env struct {
	getenv func(string) string
	// environ listet alle Variablen für die Erkennung von Konten; nil heißt
	// keine Erkennung
	environ  func() []string
	readFile func(string) ([]byte, error)
	stdout   io.Writer
	stderr   io.Writer
	// registry ist optional; ohne sie gelten die eingebauten Adapter
	registry *registrar.Registry
	// listen ist optional; Tests erfahren darüber die Adresse
	listen func(network, address string) (net.Listener, error)
	now    func() time.Time
	// build sind die Build-Infos; leere Felder heißen dev und unknown
	build update.Build
	// updateURL ersetzt in Tests die Adresse der Releases-API
	updateURL string
	// http ist optional; Tests setzen einen Transport ohne Netz ein
	http *registrar.HTTP
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], env{getenv: os.Getenv, environ: os.Environ, readFile: os.ReadFile, stdout: os.Stdout, stderr: os.Stderr,
		build: update.Build{Version: version, Commit: commit, Date: date}})
	stop()
	os.Exit(code)
}

// buildInfo sind die Build-Infos mit den Defaults für leere Felder.
func (e env) buildInfo() update.Build {
	b := e.build
	if b.Version == "" {
		b.Version = update.VersionDev
	}
	if b.Commit == "" {
		b.Commit = "unknown"
	}
	if b.Date == "" {
		b.Date = "unknown"
	}
	return b
}

func run(ctx context.Context, args []string, e env) int {
	if len(args) == 0 {
		fmt.Fprint(e.stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		if err := serve(ctx, args[1:], e); err != nil {
			fmt.Fprintln(e.stderr, "domainhaven serve:", err)
			return 1
		}
		return 0
	case "sync":
		return syncOnce(ctx, args[1:], e)
	case "healthcheck":
		if err := healthcheck(ctx, args[1:], e); err != nil {
			fmt.Fprintln(e.stderr, "domainhaven healthcheck:", err)
			return 1
		}
		return 0
	case "notify-test":
		if err := notifyTest(ctx, args[1:], e); err != nil {
			fmt.Fprintln(e.stderr, "domainhaven notify-test:", err)
			return 1
		}
		return 0
	case "calendar-reset":
		if err := calendarReset(ctx, args[1:], e); err != nil {
			fmt.Fprintln(e.stderr, "domainhaven calendar-reset:", err)
			return 1
		}
		return 0
	case summary.ResetCommand:
		if err := summaryKeyReset(ctx, args[1:], e); err != nil {
			fmt.Fprintln(e.stderr, "domainhaven "+summary.ResetCommand+":", err)
			return 1
		}
		return 0
	case "version":
		b := e.buildInfo()
		fmt.Fprintf(e.stdout, "domainhaven %s (commit %s, built %s)\n", b.Version, b.Commit, b.Date)
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(e.stdout, usage)
		return 0
	}
	fmt.Fprintf(e.stderr, "unknown command %q\n\n%s", args[0], usage)
	return 2
}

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
func setup(name string, args []string, e env, extra func(*flag.FlagSet)) (app, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	dataDirFlag := flags.String("data-dir", "", "data directory (env "+config.EnvDataDir+", default "+config.DefaultDataDir+")")
	if extra != nil {
		extra(flags)
	}
	if err := flags.Parse(args); err != nil {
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
	}
	// Ein nil-Zeiger in einem Interface wäre nicht nil; deshalb nur bei Bedarf setzen
	if enricher != nil {
		syncer.Manual = enricher
		syncer.Fill = rdapClient
		syncer.Contacts = contacts
	}
	notifier, err := newNotifier(cfg.Notify, cfg.Mode, secrets, httpClient)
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
		archiver:   &dhsync.Archiver{Repo: repo, Audit: auditLog, Now: now},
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

// newNotifier baut den Kanal für Benachrichtigungen, oder nil, solange
// kein Topic gesetzt ist. Das Token ist optional; eine Datei hinter _FILE,
// die sich nicht lesen lässt, ist aber ein Fehler. http:// geht nur, wenn
// mode es erlaubt; config.Load hat die URL schon danach geprüft.
func newNotifier(cfg config.Notify, mode config.Mode, secrets secret.Backend, httpClient *registrar.HTTP) (notify.Notifier, error) {
	if !cfg.Enabled() {
		return nil, nil
	}
	u, err := url.Parse(cfg.NtfyURL)
	if err != nil {
		return nil, fmt.Errorf("config: ntfy URL: %w", err)
	}
	token, err := secrets.Lookup(context.Background(), config.EnvNtfyToken)
	if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return nil, fmt.Errorf("ntfy token: %w", err)
	}
	client := httpClient.Client(u.Host)
	if mode.AllowsPlainHTTP() {
		client = httpClient.ClientAllowingHTTP(u.Host)
	}
	return &notify.Ntfy{URL: cfg.NtfyURL, Topic: cfg.Topic, Token: token, Priority: cfg.Priority, Tags: cfg.Tags,
		Client: client}, nil
}

// notifyTest schickt eine Testnachricht an das eingestellte Topic. Ein
// Unterbefehl statt eines Knopfs in der Oberfläche: er läuft im Container
// mit docker exec, zeigt einen Fehler direkt an und braucht keinen neuen
// Endpunkt in der API.
func notifyTest(ctx context.Context, args []string, e env) error {
	a, err := setup("notify-test", args, e, nil)
	if err != nil {
		return err
	}
	if a.notifier == nil {
		return fmt.Errorf("notifications are off; set %s (see README.md)", config.EnvNtfyTopic)
	}
	if err := notify.Test(ctx, a.notifier, e.buildInfo().Label(), a.cfg.BaseURL); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "test notification sent to %s\n", a.cfg.Notify.NtfyURL)
	return nil
}

// calendarReset erzeugt einen neuen Link zum Kalender-Abo, etwa wenn der
// alte in falsche Hände geraten ist. Das Token steht nicht in der Ausgabe:
// sie kann in Logs landen. Den neuen Link zeigt die Seite Deadlines; ein
// laufender Server liest das neue Token beim nächsten Abruf.
func calendarReset(ctx context.Context, args []string, e env) error {
	a, err := setup("calendar-reset", args, e, nil)
	if err != nil {
		return err
	}
	if _, err := a.calendar.ResetToken(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "new calendar link created; the old link stops working. "+
		"Copy the new link from the calendar section of the by-expiry list (Deadlines) and subscribe again in your calendar apps.")
	return nil
}

// summaryKeyReset erzeugt einen neuen Schlüssel für Dashboards, etwa wenn
// der alte in falsche Hände geraten ist. Der Schlüssel steht nicht in der
// Ausgabe: sie kann in Logs landen. Den neuen zeigt die Statistik-Seite;
// ein laufender Server liest ihn beim nächsten Abruf.
func summaryKeyReset(ctx context.Context, args []string, e env) error {
	a, err := setup(summary.ResetCommand, args, e, nil)
	if err != nil {
		return err
	}
	if _, err := a.summary.ResetKey(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "new summary key created; the old key stops working. "+
		"Copy the new key from // dashboard widget on the stats page and put it into your dashboard.")
	return nil
}

// newLogger schreibt nach w, im Container stderr: Docker sammelt stdout und
// stderr, das Image schreibt keine Logdateien.
func newLogger(w io.Writer, format config.LogFormat, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == config.LogFormatJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// startBanner steht im Textformat vor der Zeile "starting": links die
// Bildmarke (das D als Hafenbecken mit Mole und Leuchtfeuer), rechts der
// Schriftzug wie in der Kopfzeile. Nur ASCII, keine Farben, damit es in
// jedem Log-Betrachter gleich aussieht.
const startBanner = `======================================================================
----------------------------------------------------------------------
.----------.
| ,---.    |       _                _      _
| |    \   |    __| |___ _ __  __ _(_)_ _ | |_  __ ___ _____ _ _
| |     |  |   / _` + "`" + ` / _ \ '  \/ _` + "`" + ` | | ' \| ' \/ _` + "`" + ` \ V / -_) ' \
| |     *  |   \__,_\___/_|_|_\__,_|_|_||_|_||_\__,_|\_/\___|_||_|___
| '==      |
'----------'
----------------------------------------------------------------------
======================================================================
`

// logAlways schreibt einen Eintrag an der eingestellten Logstufe vorbei.
// Nur für die Zeile beim Start: Umgebung und Version sollen auch bei warn
// im Log stehen, ohne dass alle anderen INFO-Zeilen mitkommen.
func logAlways(ctx context.Context, log *slog.Logger, msg string, args ...any) {
	r := slog.NewRecord(time.Now(), slog.LevelInfo, msg, 0)
	r.Add(args...)
	// Ein Fehler beim Schreiben ins Log hat keinen Ort, an dem er sich melden könnte
	_ = log.Handler().Handle(ctx, r)
}

// logStartup fasst beim Start zusammen, womit serve läuft: ohne Geheimnisse,
// die Konten nur mit ID, Adapter und Endpunkt. Banner und Zeile "starting"
// stehen unabhängig von der Logstufe im Log; im JSON-Format entfällt das
// Banner, damit jede Zeile ein JSON-Objekt bleibt.
func logStartup(w io.Writer, log *slog.Logger, cfg config.Config, build update.Build, accounts []model.RegistrarAccount, addr string, syncOn bool, getenv func(string) string) {
	if cfg.LogFormat != config.LogFormatJSON {
		fmt.Fprint(w, startBanner)
	}
	logAlways(context.Background(), log, "starting", "env", string(cfg.Mode), "version", build.Version, "commit", build.Commit, "addr", addr, "data_dir", cfg.DataDir,
		"auth", string(cfg.Auth), "accounts", len(accounts), "sync", syncOn,
		"sync_interval", cfg.SyncInterval.String(), "rdap", cfg.RDAPEnabled, "price_history", cfg.PriceHistory, "prices_with_vat", cfg.PricesWithVAT,
		"log_level", cfg.LogLevel.String(), "log_format", string(cfg.LogFormat))
	for _, a := range accounts {
		endpoint := a.Endpoint
		if endpoint == "" {
			endpoint = "default"
		}
		log.Info("account configured", "account", a.ID, "adapter", a.Adapter, "endpoint", endpoint, "origin", string(a.Origin))
	}
	if len(accounts) == 0 && syncOn {
		log.Info("no registrar accounts configured; set credential variables such as " +
			config.EnvPrefix + "INWX_MAIN_USER and " + config.EnvPrefix + "INWX_MAIN_PASSWORD, " +
			"or add accounts on the registrars page or to config.json in the data directory")
	}
	// Das Topic ist bei öffentlichen Servern so geheim wie ein Passwort und
	// steht deshalb nicht im Log, das Token ohnehin nicht
	if cfg.Notify.Enabled() {
		days := "default"
		if cfg.Notify.Days != nil {
			days = fmt.Sprint(cfg.Notify.Days)
		}
		token := strings.TrimSpace(getenv(config.EnvNtfyToken+"_FILE")) != "" || getenv(config.EnvNtfyToken) != ""
		// Wohin die Benachrichtigungen gehen, steht auf jeder Logstufe im Log
		logAlways(context.Background(), log, "notifications on", "channel", "ntfy", "server", cfg.Notify.NtfyURL, "days", days,
			"token", token,
			"links", cfg.BaseURL != "")
		if cfg.Notify.ShortPublicTopic() && !token {
			log.Warn("the ntfy topic is short for the public server: there, anyone who knows a topic name can read it; "+
				"use a long random topic, an access token or your own ntfy server",
				"server", cfg.Notify.NtfyURL, "min_length", config.MinPublicTopicLength,
				"fix", fmt.Sprintf("set %s to at least %d random characters, or set %s, or use your own server with %s",
					config.EnvNtfyTopic, config.MinPublicTopicLength, config.EnvNtfyToken, config.EnvNtfyURL))
		}
	} else {
		log.Info("notifications off; set " + config.EnvNtfyTopic + " to send expiry reminders, sync failures, update and security notices to ntfy")
	}
	if cfg.Auth == config.AuthNone {
		log.Warn("AUTHENTICATION IS OFF: anyone who can reach this address can use the UI and the API; "+
			"use this only for local development or behind a reverse proxy that handles authentication",
			"addr", addr, "env", config.EnvAuth+"="+string(config.AuthNone))
	}
	if host := cfg.PlainHTTPHost(); host != "" {
		log.Warn("the base URL uses http:// for a host outside the local network: the password and the portfolio would cross the network unencrypted; "+
			"put a reverse proxy with TLS in front of DomainHaven",
			"host", host, "env", config.EnvBaseURL, "fix", "serve DomainHaven through a reverse proxy with TLS and set "+config.EnvBaseURL+" to its https:// address")
	}
	if all := cfg.TrustedProxiesForEveryAddress(); len(all) > 0 {
		log.Warn("trusted proxies include every address: any client can choose the address the log shows for it with X-Forwarded-For",
			"entries", prefixList(all), "env", config.EnvTrustedProxies,
			"fix", "list only the addresses or networks of your reverse proxies in "+config.EnvTrustedProxies)
	}
	if wide := cfg.TrustedProxiesTooWide(); len(wide) > 0 {
		log.Warn("trusted proxies include very large networks: every device in them can choose the address the log shows for it with X-Forwarded-For",
			"entries", prefixList(wide), "env", config.EnvTrustedProxies,
			"fix", "list the addresses of your reverse proxies, or a network that holds only them and DomainHaven, in "+config.EnvTrustedProxies)
	}
	if cfg.Mode.Dev() {
		log.Warn("DEV – do not run publicly; "+
			"it allows http:// for ntfy, shows the version without sign-in, puts error details into responses and logs at debug by default",
			"addr", addr, "env", config.EnvMode+"="+string(config.ModeDev), "fix", "unset "+config.EnvMode+" or set it to "+string(config.ModeProd))
	}
	if log.Enabled(context.Background(), slog.LevelDebug) {
		logEffectiveConfig(log, cfg, accounts, getenv)
	}
}

// warnOldBuild meldet einen Build ohne Versionsnummer (edge, dev), der
// älter als update.StaleAfter ist: beim Start, oder in dem Moment, in dem er
// es bei laufendem Server wird. Solche Builds fragen weder nach Updates noch
// nach Sicherheitsmeldungen; das Datum aus dem Binary ist der Hinweis, der
// ohne Netz auskommt. Die Oberfläche zeigt dasselbe als Hinweis
// (notice.KindBuild). Der Timer läuft in wg, damit nach serve nichts mehr
// ins Log schreibt.
func warnOldBuild(ctx context.Context, wg *sync.WaitGroup, log *slog.Logger, build update.Build, now func() time.Time) {
	wait, ok := build.StaleIn(now())
	if !ok {
		return
	}
	warn := func() {
		built := build.BuiltOn().UTC()
		log.Warn("this build has no version number and is old; it does not check for updates or security notices",
			"version", build.Label(), "commit_date", built.Format(time.DateOnly), "age_days", int(now().Sub(built)/(24*time.Hour)),
			"fix", "pull the current image and start the container again, or switch to a released version")
	}
	if wait <= 0 {
		warn()
		return
	}
	wg.Go(func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
			warn()
		case <-ctx.Done():
		}
	})
}

// logDetection meldet die aus der Umgebung erkannten Konten, nur mit Namen
// von Variablen. Unvollständige Sets bleiben Konten: ihr Sync scheitert mit
// dem fehlenden Namen, damit die Lücke auch auf der Registrars-Seite steht.
func logDetection(log *slog.Logger, registry *registrar.Registry, m registrar.Merged) {
	for _, set := range m.Detected {
		log.Info("account detected from environment", "account", set.Account.ID, "adapter", set.Account.Adapter,
			"variables", strings.Join(set.Found, ","))
		if !set.Complete() {
			missing := make([]string, len(set.Missing))
			for i, ref := range set.Missing {
				missing[i] = ref + " or " + ref + "_FILE"
			}
			log.Warn("incomplete credentials; the account fails at every sync until they are set",
				"account", set.Account.ID, "adapter", set.Account.Adapter, "missing", strings.Join(missing, ", "))
		}
	}
	for _, s := range m.Skipped {
		log.Info("detected credentials ignored; config.json takes precedence", "account", s.Set.Account.ID,
			"config_account", s.ConfigID, "reason", s.Reason)
	}
	for _, name := range m.Unrecognised {
		log.Warn("variable not recognised as registrar credentials; check the name",
			"variable", name, "similar", similarName(name, registry.Candidates(config.EnvPrefix, name)),
			"expected", config.EnvPrefix+"<ADAPTER>_<NAME>_<SECRET>, see README.md")
	}
}

// logEffectiveConfig zeigt auf DEBUG die geltenden Einstellungen. Von
// Geheimnissen steht nur da, ob und woher sie gesetzt sind, nie der Wert;
// Dateien hinter _FILE werden dafür nicht gelesen.
func logEffectiveConfig(log *slog.Logger, cfg config.Config, accounts []model.RegistrarAccount, getenv func(string) string) {
	log.Debug("effective config", "env", string(cfg.Mode), "listen_addr", cfg.ListenAddr, "data_dir", cfg.DataDir,
		"sync_interval", cfg.SyncInterval.String(), "rdap", cfg.RDAPEnabled, "price_history", cfg.PriceHistory, "prices_with_vat", cfg.PricesWithVAT, "auth", string(cfg.Auth),
		"log_level", cfg.LogLevel.String(), "log_format", string(cfg.LogFormat),
		slog.Group("auth_secrets", "user", secretSource(getenv, envAuthUser), "password", secretSource(getenv, envAuthPassword)),
		"base_url", cfg.BaseURL, "allowed_hosts", strings.Join(cfg.HostNames(), ","), "trusted_proxies", prefixList(cfg.TrustedProxies),
		slog.Group("notify", "ntfy_url", cfg.Notify.NtfyURL, "topic_set", cfg.Notify.Enabled(), "priority", cfg.Notify.Priority,
			"tags", strings.Join(cfg.Notify.Tags, ","), "days", fmt.Sprint(cfg.Notify.Days), "token", secretSource(getenv, config.EnvNtfyToken)))
	for _, a := range accounts {
		secrets := make([]any, 0, 2*len(a.Secrets))
		for _, name := range slices.Sorted(maps.Keys(a.Secrets)) {
			secrets = append(secrets, name, secretSource(getenv, a.Secrets[name]))
		}
		log.Debug("effective account config", "account", a.ID, "adapter", a.Adapter, "endpoint", a.Endpoint,
			"label", a.Label, "origin", string(a.Origin), slog.Group("secrets", secrets...))
	}
}

// prefixList schreibt Netze für das Log, durch Komma getrennt.
func prefixList(prefixes []netip.Prefix) string {
	list := make([]string, len(prefixes))
	for i, p := range prefixes {
		list[i] = p.String()
	}
	return strings.Join(list, ",")
}

// secretSource sagt, ob die Referenz ref gesetzt ist und woher, in derselben
// Reihenfolge wie secret.Env: zuerst REF_FILE, dann REF. Der Wert selbst
// kommt nie vor.
func secretSource(getenv func(string) string, ref string) string {
	switch {
	case strings.TrimSpace(getenv(ref+"_FILE")) != "":
		return "set via " + ref + "_FILE"
	case getenv(ref) != "":
		return "set via " + ref
	}
	return "not set (" + ref + " or " + ref + "_FILE)"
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

// syncOnce führt einen Sync aus. Der Exit-Code ist 1, wenn ein Konto oder
// das Schreiben der Dateien fehlgeschlagen ist.
func syncOnce(ctx context.Context, args []string, e env) int {
	a, err := setup("sync", args, e, nil)
	if err != nil {
		fmt.Fprintln(e.stderr, "domainhaven sync:", err)
		return 1
	}
	res, err := a.syncer.Run(ctx)
	for _, st := range res.Accounts {
		if st.Error != "" {
			fmt.Fprintf(e.stdout, "%s: failed: %s\n", st.ID, st.Error)
		} else {
			fmt.Fprintf(e.stdout, "%s: %s\n", st.ID, render.Count(st.Domains, "domain"))
		}
	}
	if err != nil {
		fmt.Fprintln(e.stderr, "domainhaven sync:", err)
		return 1
	}
	fmt.Fprintf(e.stdout, "%s, %d of %d accounts failed\n", render.Count(res.Domains, "domain"), res.Failed(), len(res.Accounts))
	if res.Failed() > 0 {
		return 1
	}
	return 0
}

func serve(ctx context.Context, args []string, e env) error {
	var noSync *bool
	a, err := setup("serve", args, e, func(f *flag.FlagSet) {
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

	opts := httpapi.Options{
		Store:    a.store,
		Auth:     auth,
		UI:       ui,
		Pages:    pages,
		Domains:  a.domains,
		Archive:  a.archiver,
		Calendar: a.calendar,
		Summary:  a.summary,
		Notices:  newNotices(a, build, checker),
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

// newAuth baut die Anmeldung. Ohne Anmeldung dürfen keine Zugangsdaten
// gesetzt sein: wer sie setzt, erwartet, dass sie gelten. Mit Anmeldung
// verlangt die Umgebung eine Mindestlänge des Passworts
// (config.Mode.MinPasswordLength); ein kürzeres ist ein Startfehler.
func newAuth(ctx context.Context, cfg config.Config, secrets secret.Backend) (httpapi.Authenticator, error) {
	if cfg.Auth == config.AuthNone {
		for _, ref := range []string{envAuthUser, envAuthPassword} {
			if _, err := secrets.Lookup(ctx, ref); !errors.Is(err, secret.ErrNotFound) {
				return nil, fmt.Errorf("%s=%s, but %s or %s_FILE is set; unset it or remove %s",
					config.EnvAuth, config.AuthNone, ref, ref, config.EnvAuth)
			}
		}
		return httpapi.NoAuth{}, nil
	}
	user, userErr := secrets.Lookup(ctx, envAuthUser)
	password, passwordErr := secrets.Lookup(ctx, envAuthPassword)
	if err := errors.Join(userErr, passwordErr); err != nil {
		return nil, fmt.Errorf("basic auth credentials are required: %w", err)
	}
	// Zeichen, nicht Bytes: ein Passwort mit Umlauten zählt wie getippt. Die
	// Meldung nennt weder das Passwort noch seine Länge.
	if minLength := cfg.Mode.MinPasswordLength(); utf8.RuneCountInString(password.Reveal()) < minLength {
		return nil, fmt.Errorf("the sign-in password in %s (or the file named by %s_FILE) is shorter than %d characters; "+
			"with %s=%s it needs at least %d. Generate one, for example with: openssl rand -base64 24",
			envAuthPassword, envAuthPassword, minLength, config.EnvMode, cfg.Mode, minLength)
	}
	return httpapi.NewBasicAuth(httpapi.Credentials{User: user.Reveal(), Password: password})
}

// healthTimeout begrenzt die Prüfung, damit sie vor dem Timeout von Docker endet.
const healthTimeout = 3 * time.Second

// healthcheck ruft /healthz des lokalen Servers auf. Das Image enthält weder
// Shell noch curl; der Container prüft sich deshalb mit dem eigenen Binary.
// Die Adresse kommt aus derselben Konfiguration wie bei serve.
func healthcheck(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	dataDirFlag := flags.String("data-dir", "", "data directory (env "+config.EnvDataDir+", default "+config.DefaultDataDir+")")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(config.DataDir(*dataDirFlag, e.getenv), e.getenv, e.readFile)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	host, port, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	// Lauscht der Server auf allen Adressen, ist er über Loopback erreichbar
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}

	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	// Ohne Proxy aus der Umgebung: geprüft wird der eigene Server
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	fmt.Fprintln(e.stdout, "ok")
	return nil
}
