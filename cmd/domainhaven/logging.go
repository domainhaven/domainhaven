package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/update"
)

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
		"sync_interval", cfg.SyncInterval.String(), "account_time_limit", cfg.AccountTimeLimit.String(), "rdap", cfg.RDAPEnabled, "price_history", cfg.PriceHistory, "prices_with_vat", cfg.PricesWithVAT,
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
		"sync_interval", cfg.SyncInterval.String(), "account_time_limit", cfg.AccountTimeLimit.String(), "rdap", cfg.RDAPEnabled, "price_history", cfg.PriceHistory, "prices_with_vat", cfg.PricesWithVAT, "auth", string(cfg.Auth),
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
