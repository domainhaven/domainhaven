// Package config lädt die Einstellungen aus <data>/config.json und den
// Umgebungsvariablen. Geheimnisse stehen nie in der Konfiguration, nur
// Referenzen darauf.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
	"github.com/domainhaven/domainhaven/store"
)

// Namen der Umgebungsvariablen. Alle beginnen mit EnvPrefix.
const (
	EnvPrefix     = "DOMAINHAVEN_"
	EnvDataDir    = EnvPrefix + "DATA_DIR"
	EnvListenAddr = EnvPrefix + "LISTEN_ADDR"
	EnvLogLevel   = EnvPrefix + "LOG_LEVEL"
	EnvLogFormat  = EnvPrefix + "LOG_FORMAT"
	EnvAuth       = EnvPrefix + "AUTH"
	// Umgebung der Instanz: prod (Default) oder dev
	EnvMode = EnvPrefix + "ENV"
	// Zugangsdaten der Oberfläche, jeweils auch mit _FILE
	EnvAuthUser     = EnvPrefix + "AUTH_USER"
	EnvAuthPassword = EnvPrefix + "AUTH_PASSWORD"
	// Adresse der Oberfläche für Links in Benachrichtigungen
	EnvBaseURL = EnvPrefix + "BASE_URL"
	// Weitere Hostnamen, unter denen die Instanz erreichbar ist, durch Komma
	// getrennt (siehe Config.HostNames)
	EnvAllowedHosts = EnvPrefix + "ALLOWED_HOSTS"
	// Adressen und Netze der Reverse Proxys, deren X-Forwarded-For der
	// Server glaubt, durch Komma getrennt (siehe ParseTrustedProxies)
	EnvTrustedProxies = EnvPrefix + "TRUSTED_PROXIES"
	// Benachrichtigungen über ntfy; das Token auch mit _FILE
	EnvNtfyURL      = EnvPrefix + "NTFY_URL"
	EnvNtfyTopic    = EnvPrefix + "NTFY_TOPIC"
	EnvNtfyToken    = EnvPrefix + "NTFY_TOKEN"
	EnvNtfyPriority = EnvPrefix + "NTFY_PRIORITY"
	EnvNtfyTags     = EnvPrefix + "NTFY_TAGS"
	EnvNotifyDays   = EnvPrefix + "NOTIFY_DAYS"
	// Einmal am Tag bei GitHub nach einer neuen Version fragen (Default aus)
	EnvUpdateCheck = EnvPrefix + "UPDATE_CHECK"
	// Abstand der Syncs, als Go-Dauer wie 6h oder 90m
	EnvSyncInterval = EnvPrefix + "SYNC_INTERVAL"
	// Zeitgrenze eines Kontos beim Sync ohne die Zuschläge je Domain, als
	// Go-Dauer wie 10m
	EnvAccountTimeLimit = EnvPrefix + "ACCOUNT_TIME_LIMIT"
	// Schalter, jeweils true oder false (siehe ParseBool)
	EnvRDAPEnabled   = EnvPrefix + "RDAP_ENABLED"
	EnvPriceHistory  = EnvPrefix + "PRICE_HISTORY"
	EnvPricesWithVAT = EnvPrefix + "PRICES_WITH_VAT"
)

// ReservedEnv sind die Variablen der Instanz selbst. Ein Registrar-Konto aus
// der Oberfläche darf sie nicht als Secret nennen, sonst ginge etwa das
// Passwort der Oberfläche an einen Registrar.
var ReservedEnv = []string{EnvDataDir, EnvListenAddr, EnvLogLevel, EnvLogFormat, EnvAuth, EnvMode, EnvAuthUser, EnvAuthPassword,
	EnvBaseURL, EnvAllowedHosts, EnvTrustedProxies, EnvNtfyURL, EnvNtfyTopic, EnvNtfyToken, EnvNtfyPriority, EnvNtfyTags, EnvNotifyDays, EnvUpdateCheck,
	EnvSyncInterval, EnvAccountTimeLimit, EnvRDAPEnabled, EnvPriceHistory, EnvPricesWithVAT}

// SecretEnv sind die Variablen der Instanz, die ein Geheimnis tragen. Nur
// sie gibt es auch mit der Endung _FILE.
var SecretEnv = []string{EnvAuthUser, EnvAuthPassword, EnvNtfyToken}

// ComposeEnv sind Namen, die nur compose.yaml auswertet (Image-Tag und Port
// auf dem Host). Das Programm liest sie nicht; wer .env mit --env-file in
// den Container gibt, soll dafür aber keine Warnung bekommen.
var ComposeEnv = []string{EnvPrefix + "VERSION", EnvPrefix + "PORT"}

// KnownEnv sind alle Namen mit EnvPrefix, die die Instanz selbst liest:
// ReservedEnv und die _FILE-Varianten von SecretEnv. Die Variablen der
// Registrar-Konten kennt registrar.Registry.
func KnownEnv() []string {
	known := slices.Clone(ReservedEnv)
	for _, name := range SecretEnv {
		known = append(known, name+"_FILE")
	}
	return known
}

// LogFormat bestimmt das Format der Logzeilen.
type LogFormat string

const (
	// LogFormatText sind key=value-Zeilen zum Lesen (Default).
	LogFormatText LogFormat = "text"
	// LogFormatJSON ist ein JSON-Objekt pro Zeile für Log-Sammler.
	LogFormatJSON LogFormat = "json"
)

// AuthMode bestimmt, wie sich Oberfläche und API anmelden.
type AuthMode string

const (
	// AuthBasic verlangt HTTP Basic Auth (Default).
	AuthBasic AuthMode = "basic"
	// AuthNone schaltet die Anmeldung ab: für die lokale Entwicklung oder
	// hinter einem Reverse Proxy, der selbst anmeldet.
	AuthNone AuthMode = "none"
)

const (
	DefaultDataDir      = "/data"
	DefaultListenAddr   = ":8080"
	DefaultSyncInterval = 6 * time.Hour
	MinSyncInterval     = time.Minute
	// DefaultAccountTimeLimit entspricht sync.DefaultAccountTimeout
	DefaultAccountTimeLimit = 6 * time.Minute
	// Unter einer Minute bliebe kaum Zeit für Anmeldung und Listen, über
	// einer Stunde hielte ein hängendes Konto den Sync zu lange auf
	MinAccountTimeLimit = time.Minute
	MaxAccountTimeLimit = time.Hour
	FileName            = "config.json"
)

// Config sind die geprüften Einstellungen einer Instanz.
type Config struct {
	DataDir      string
	ListenAddr   string
	LogLevel     slog.Level
	LogFormat    LogFormat
	SyncInterval time.Duration
	// AccountTimeLimit ist die Zeitgrenze eines Kontos beim Sync, ohne die
	// Zuschläge je einzeln abgefragter Domain
	AccountTimeLimit time.Duration
	Accounts         []model.RegistrarAccount
	// RDAPEnabled schaltet RDAP-Abfragen ein (Default): für manuelle Domains
	// und zum Ergänzen von Feldern, die ein Registrar leer lässt.
	RDAPEnabled bool
	// PriceHistory speichert bei jedem Sync geänderte Preise im Verlauf
	// (Default). Aufnahme und Verlängerung werden immer gespeichert.
	PriceHistory bool
	// PricesWithVAT fragt Preise mit Mehrwertsteuer ab, wo die API das
	// unterscheidet (Default).
	PricesWithVAT bool
	Auth          AuthMode
	// Mode ist die Umgebung (prod oder dev). Sie bestimmt den Default der
	// Log-Stufe und, was nach außen und in der Oberfläche erlaubt ist.
	Mode Mode
	// BaseURL ist die Adresse der Oberfläche, wie der Browser sie aufruft;
	// leer heißt keine Links in Benachrichtigungen
	BaseURL string
	// AllowedHosts sind die Hostnamen aus DOMAINHAVEN_ALLOWED_HOSTS, klein
	// geschrieben und ohne Port (siehe HostNames)
	AllowedHosts []string
	// TrustedProxies sind die Adressen und Netze aus
	// DOMAINHAVEN_TRUSTED_PROXIES (siehe ParseTrustedProxies). Nur bei
	// Anfragen von ihnen nimmt der Server die Adresse des Clients aus
	// X-Forwarded-For; leer heißt bei keiner.
	TrustedProxies []netip.Prefix
	Notify         Notify
	// UpdateCheck legt fest, wonach die Instanz einmal am Tag bei GitHub
	// fragt; Default aus. Nur Release-Builds fragen.
	UpdateCheck UpdateCheckMode
}

// DefaultNtfyURL ist der öffentliche ntfy-Server.
const DefaultNtfyURL = "https://ntfy.sh"

// Notify sind die Einstellungen der Benachrichtigungen. Sie sind aus,
// solange kein Topic gesetzt ist. Das Zugriffstoken steht nicht hier: es
// ist ein Secret und kommt aus EnvNtfyToken.
type Notify struct {
	NtfyURL string
	Topic   string
	// Priority ist 1 bis 5 für alle Nachrichten; null heißt je nach Art
	Priority int
	Tags     []string
	// Days sind die Schwellen der Erinnerungen in Tagen vor dem Ablauf;
	// nil heißt Default, leer heißt keine Erinnerungen
	Days []int
}

// Enabled meldet, ob Benachrichtigungen verschickt werden.
func (n Notify) Enabled() bool { return n.Topic != "" }

// file ist das Format von config.json. Alle Felder sind optional.
type file struct {
	ListenAddr    string                   `json:"listen_addr,omitempty"`
	LogLevel      string                   `json:"log_level,omitempty"`
	LogFormat     string                   `json:"log_format,omitempty"`
	SyncInterval  string                   `json:"sync_interval,omitempty"`
	AccountLimit  string                   `json:"account_time_limit,omitempty"`
	Accounts      []model.RegistrarAccount `json:"accounts"`
	RDAPEnabled   *bool                    `json:"rdap_enabled,omitempty"`
	PriceHistory  *bool                    `json:"price_history,omitempty"`
	PricesWithVAT *bool                    `json:"prices_with_vat,omitempty"`
	BaseURL       string                   `json:"base_url,omitempty"`
	NtfyURL       string                   `json:"ntfy_url,omitempty"`
	NtfyTopic     string                   `json:"ntfy_topic,omitempty"`
	NtfyPriority  string                   `json:"ntfy_priority,omitempty"`
	NtfyTags      string                   `json:"ntfy_tags,omitempty"`
	NotifyDays    string                   `json:"notify_days,omitempty"`
	UpdateCheck   *string                  `json:"update_check,omitempty"`
}

// DataDir bestimmt das Datenverzeichnis: Flag vor Umgebungsvariable vor Default.
func DataDir(flagValue string, getenv func(string) string) string {
	if v := strings.TrimSpace(flagValue); v != "" {
		return v
	}
	if v := strings.TrimSpace(getenv(EnvDataDir)); v != "" {
		return v
	}
	return DefaultDataDir
}

// Load liest config.json aus dataDir, wendet Umgebungsvariablen an und prüft
// das Ergebnis. Fehlt config.json, gelten die Defaults. Alle Fehler werden
// gemeinsam gemeldet.
func Load(dataDir string, getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	cfg := Config{
		DataDir:      dataDir,
		ListenAddr:   DefaultListenAddr,
		LogLevel:     slog.LevelInfo,
		LogFormat:    LogFormatText,
		SyncInterval: DefaultSyncInterval,

		AccountTimeLimit: DefaultAccountTimeLimit,
		RDAPEnabled:      true,
		PriceHistory:     true,
		PricesWithVAT:    true,
		Auth:             AuthBasic,
	}

	var f file
	data, err := readFile(filepath.Join(dataDir, FileName))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return cfg, fmt.Errorf("read %s: %w", FileName, err)
	default:
		dec := json.NewDecoder(bytes.NewReader(data))
		// Tippfehler in Schlüsseln sollen auffallen statt still ignoriert zu werden
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return cfg, fmt.Errorf("parse %s: %w", FileName, err)
		}
	}

	var errs []error
	// Nur aus der Umgebung, aus demselben Grund wie die Anmeldung unten. Die
	// Umgebung steht zuerst fest, weil sie Defaults und Prüfungen bestimmt.
	cfg.Mode, err = ParseMode(getenv(EnvMode))
	errs = append(errs, err)
	cfg.LogLevel = cfg.Mode.DefaultLogLevel()
	if v := firstNonEmpty(getenv(EnvListenAddr), f.ListenAddr); v != "" {
		cfg.ListenAddr = v
	}
	if v := firstNonEmpty(getenv(EnvLogLevel), f.LogLevel); v != "" {
		cfg.LogLevel, err = ParseLevel(v)
		errs = append(errs, err)
	}
	if v := firstNonEmpty(getenv(EnvLogFormat), f.LogFormat); v != "" {
		cfg.LogFormat, err = ParseLogFormat(v)
		errs = append(errs, err)
	}
	errs = append(errs, loadSyncInterval(&cfg, f, getenv), loadAccountTimeLimit(&cfg, f, getenv))
	// Nur aus der Umgebung, nicht aus config.json: wer in das Datenverzeichnis
	// schreiben kann, soll die Anmeldung nicht abschalten können
	cfg.Auth, err = ParseAuthMode(getenv(EnvAuth))
	errs = append(errs, err)
	cfg.Accounts = f.Accounts
	for i := range cfg.Accounts {
		cfg.Accounts[i].Origin = model.OriginConfig
	}
	for _, b := range []struct {
		env    string
		file   *bool
		target *bool
	}{
		{EnvRDAPEnabled, f.RDAPEnabled, &cfg.RDAPEnabled},
		{EnvPriceHistory, f.PriceHistory, &cfg.PriceHistory},
		{EnvPricesWithVAT, f.PricesWithVAT, &cfg.PricesWithVAT},
	} {
		if b.file != nil {
			*b.target = *b.file
		}
		if v := strings.TrimSpace(getenv(b.env)); v != "" {
			on, err := ParseBool(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", b.env, err))
				continue
			}
			*b.target = on
		}
	}

	cfg.UpdateCheck = UpdateCheckOff
	if f.UpdateCheck != nil {
		if m, err := ParseUpdateCheck(*f.UpdateCheck); err != nil {
			errs = append(errs, fmt.Errorf("config.json update_check: %w", err))
		} else {
			cfg.UpdateCheck = m
		}
	}
	if v := getenv(EnvUpdateCheck); strings.TrimSpace(v) != "" {
		if m, err := ParseUpdateCheck(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", EnvUpdateCheck, err))
		} else {
			cfg.UpdateCheck = m
		}
	}

	// Nur aus der Umgebung: die Liste gehört zur Art, wie die Instanz
	// betrieben wird (Proxy, Netz), nicht zu den Daten
	cfg.AllowedHosts, err = ParseAllowedHosts(getenv(EnvAllowedHosts))
	errs = append(errs, err)
	// Nur aus der Umgebung, aus demselben Grund wie die Anmeldung: wer in
	// das Datenverzeichnis schreiben kann, soll nicht bestimmen, welcher
	// Gegenstelle der Server die Adresse des Clients glaubt
	cfg.TrustedProxies, err = ParseTrustedProxies(getenv(EnvTrustedProxies))

	errs = append(errs, err, loadNotify(&cfg, f, getenv), cfg.Validate())
	return cfg, errors.Join(errs...)
}

// loadSyncInterval setzt den Abstand der Syncs: Umgebung vor config.json.
// Die Mindestdauer prüft Validate.
func loadSyncInterval(cfg *Config, f file, getenv func(string) string) error {
	name, v := EnvSyncInterval, strings.TrimSpace(getenv(EnvSyncInterval))
	if v == "" {
		name, v = "sync_interval", strings.TrimSpace(f.SyncInterval)
	}
	if v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("%s: %q must be a duration such as 6h or 90m", name, v)
	}
	cfg.SyncInterval = d
	return nil
}

// loadAccountTimeLimit setzt die Zeitgrenze eines Kontos: Umgebung vor
// config.json.
func loadAccountTimeLimit(cfg *Config, f file, getenv func(string) string) error {
	name, v := EnvAccountTimeLimit, strings.TrimSpace(getenv(EnvAccountTimeLimit))
	if v == "" {
		name, v = "account_time_limit", strings.TrimSpace(f.AccountLimit)
	}
	if v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < MinAccountTimeLimit || d > MaxAccountTimeLimit {
		return fmt.Errorf("%s: %q must be a duration from 1m to 1h, such as 6m or 15m", name, v)
	}
	cfg.AccountTimeLimit = d
	return nil
}

// ParseBool akzeptiert true und false ohne Rücksicht auf Groß- und
// Kleinschreibung. Jeder andere Wert ist ein Fehler, auch 1, 0 und yes: ein
// Tippfehler soll nicht still etwas ein- oder ausschalten.
func ParseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("must be true or false, not %q", s)
}

// maxHostNameLength ist die größte Länge eines Hostnamens im DNS.
const maxHostNameLength = 253

// hostName entspricht einem Hostnamen ohne Port: Labels aus Buchstaben,
// Ziffern, Bindestrich und Unterstrich (den erlauben Namen von Containern).
var hostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*$`)

// ParseAllowedHosts liest eine Liste von Hostnamen wie
// "domains.portfolio.example, domainhaven": klein geschrieben, ohne Punkt am Ende
// und ohne Doppelte. Ein Eintrag ist ein Name ohne Schema, Port und Pfad.
// IP-Adressen und localhost nimmt der Server immer an; sie müssen nicht in
// der Liste stehen. Alle ungültigen Einträge werden gemeinsam gemeldet.
func ParseAllowedHosts(s string) ([]string, error) {
	var hosts []string
	var errs []error
	for h := range strings.SplitSeq(s, ",") {
		h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
		if h == "" {
			continue
		}
		if len(h) > maxHostNameLength || !hostName.MatchString(h) {
			errs = append(errs, fmt.Errorf("%s: %q must be a host name without scheme, port or path, for example domains.portfolio.example", EnvAllowedHosts, h))
			continue
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	return hosts, errors.Join(errs...)
}

// errNotAProxy beschreibt einen Eintrag von DOMAINHAVEN_TRUSTED_PROXIES,
// der weder Adresse noch Netz ist.
var errNotAProxy = errors.New("must be an IP address or a network in CIDR notation, without port or brackets, " +
	"for example 192.0.2.10, 2001:db8::10 or 172.18.0.0/16")

// ParseTrustedProxies liest eine Liste von Adressen und Netzen wie
// "172.18.0.0/16, 2001:db8::10", durch Komma getrennt. Eine Adresse steht
// für sich allein (/32 oder /128). Eine IPv4-Adresse in IPv6-Schreibweise
// (::ffff:192.0.2.10, als Netz ab /96) zählt als IPv4-Adresse, so wie der
// Server auch die Adressen der Anfragen vergleicht. Ports, Klammern, Zonen
// und Netze mit gesetzten Bits hinter der Präfixlänge (192.0.2.7/24) sind
// Fehler: ein Tippfehler soll nicht still einem anderen Netz vertrauen.
// Doppelte fallen weg. Alle ungültigen Einträge werden gemeinsam gemeldet.
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	var errs []error
	for entry := range strings.SplitSeq(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		p, err := parseTrustedProxy(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q %w", EnvTrustedProxies, entry, err))
			continue
		}
		if !slices.Contains(prefixes, p) {
			prefixes = append(prefixes, p)
		}
	}
	return prefixes, errors.Join(errs...)
}

// parseTrustedProxy liest einen Eintrag ohne Leerzeichen.
func parseTrustedProxy(entry string) (netip.Prefix, error) {
	if !strings.Contains(entry, "/") {
		addr, err := netip.ParseAddr(entry)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, errNotAProxy
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	p, err := netip.ParsePrefix(entry)
	if err != nil {
		return netip.Prefix{}, errNotAProxy
	}
	if p.Masked() != p {
		return netip.Prefix{}, fmt.Errorf("has bits set after the prefix length; write %s for the network, or the address without /%d", p.Masked(), p.Bits())
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p, nil
}

// TrustedProxiesForEveryAddress sind die Einträge von TrustedProxies, die
// alle Adressen einer Familie umfassen (0.0.0.0/0, ::/0). Mit ihnen kann
// jeder Client die Adresse, die das Log für ihn nennt, über X-Forwarded-For
// selbst wählen.
func (c Config) TrustedProxiesForEveryAddress() []netip.Prefix {
	var all []netip.Prefix
	for _, p := range c.TrustedProxies {
		if p.Bits() == 0 {
			all = append(all, p)
		}
	}
	return all
}

// Kürzeste Präfixlänge, die TrustedProxiesTooWide noch als Netz von Proxys
// gelten lässt. Ein Docker-Netz ist meist /16 bis /24 (IPv6 /64 und länger);
// kürzere Netze umfassen Teile des Internets.
const (
	minTrustedProxyBits4 = 8
	minTrustedProxyBits6 = 32
)

// TrustedProxiesTooWide sind die Einträge von TrustedProxies, die sehr
// große Netze umfassen: IPv4 kürzer als /8, IPv6 kürzer als /32, ohne die
// Einträge für alle Adressen (TrustedProxiesForEveryAddress). Jedes Gerät
// darin kann die Adresse, die das Log für es nennt, selbst wählen. Auch
// eine Liste, die alle Adressen in Teilen abdeckt (0.0.0.0/1,128.0.0.0/1),
// fällt so auf.
func (c Config) TrustedProxiesTooWide() []netip.Prefix {
	var wide []netip.Prefix
	for _, p := range c.TrustedProxies {
		limit := minTrustedProxyBits6
		if p.Addr().Is4() {
			limit = minTrustedProxyBits4
		}
		if p.Bits() > 0 && p.Bits() < limit {
			wide = append(wide, p)
		}
	}
	return wide
}

// HostNames sind die Hostnamen, unter denen der Server Anfragen annimmt,
// zusätzlich zu IP-Adressen und localhost: der Host der BaseURL und die
// Namen aus DOMAINHAVEN_ALLOWED_HOSTS.
func (c Config) HostNames() []string {
	names := slices.Clone(c.AllowedHosts)
	if u, err := url.Parse(c.BaseURL); err == nil && u.Hostname() != "" {
		if h := strings.TrimSuffix(strings.ToLower(u.Hostname()), "."); !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	return names
}

// HTTPS meldet, ob die Oberfläche laut BaseURL über HTTPS aufgerufen wird.
// Dann sendet der Server Strict-Transport-Security.
func (c Config) HTTPS() bool {
	return strings.HasPrefix(c.BaseURL, "https://")
}

// PlainHTTPHost ist der Host der BaseURL, wenn sie mit http:// beginnt und
// der Host nicht lokal ist (siehe isLocalHost), sonst "". Dann gehen
// Passwort und Bestand unverschlüsselt über das Netz.
func (c Config) PlainHTTPHost() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme != "http" || isLocalHost(u.Hostname()) {
		return ""
	}
	return u.Hostname()
}

// localSuffixes sind Namensräume, die nur im eigenen Netz gelten.
var localSuffixes = []string{".localhost", ".local", ".lan", ".home.arpa", ".internal"}

// isLocalHost erkennt Hosts im eigenen Rechner oder Netz: localhost,
// Loopback-, private und Link-Local-Adressen, Namen ohne Punkt und Namen
// unter localSuffixes.
func isLocalHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "" {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	if h == "localhost" || !strings.Contains(h, ".") {
		return true
	}
	for _, s := range localSuffixes {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// ErrFile meldet eine config.json, die sich nicht lesen oder nicht parsen
// lässt. Sie wird dann nicht überschrieben.
var ErrFile = errors.New("config file")

// UpdateAccounts liest die Konten aus config.json im Verzeichnis dataDir,
// gibt sie update und schreibt das Ergebnis zurück. Alle anderen
// Einstellungen bleiben stehen. Die Datei wird atomar ersetzt; fehlt sie,
// entsteht sie neu. Ist sie ungültig oder meldet update einen Fehler, bleibt
// sie unverändert. Secrets sind auch hier nur Namen von Umgebungsvariablen.
// Der Aufrufer sorgt dafür, dass nicht zwei Änderungen gleichzeitig laufen.
func UpdateAccounts(dataDir string, readFile func(string) ([]byte, error),
	update func([]model.RegistrarAccount) ([]model.RegistrarAccount, error)) ([]model.RegistrarAccount, error) {
	path := filepath.Join(dataDir, FileName)
	var f file
	data, err := readFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("%w: read %s: %w", ErrFile, FileName, err)
	default:
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%w: parse %s: %w", ErrFile, FileName, err)
		}
	}
	accounts, err := update(slices.Clone(f.Accounts))
	if err != nil {
		return nil, err
	}
	if err := (Config{DataDir: dataDir, ListenAddr: DefaultListenAddr, SyncInterval: DefaultSyncInterval, Accounts: accounts}).Validate(); err != nil {
		return nil, err
	}
	f.Accounts = accounts
	if f.Accounts == nil {
		f.Accounts = []model.RegistrarAccount{}
	}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := store.WriteFileAtomic(path, append(out, '\n')); err != nil {
		return nil, fmt.Errorf("write %s: %w", FileName, err)
	}
	// Wie bei Load: was in config.json steht, stammt aus config.json
	for i := range f.Accounts {
		f.Accounts[i].Origin = model.OriginConfig
	}
	return f.Accounts, nil
}

// Validate prüft die Einstellungen und meldet alle Fehler gemeinsam.
func (c Config) Validate() error {
	var errs []error
	if c.DataDir == "" {
		errs = append(errs, errors.New("data directory must not be empty"))
	}
	if _, port, err := net.SplitHostPort(c.ListenAddr); err != nil || port == "" {
		errs = append(errs, fmt.Errorf("listen address %q must be host:port or :port", c.ListenAddr))
	}
	if c.SyncInterval < MinSyncInterval {
		errs = append(errs, fmt.Errorf("sync_interval (or %s) must be at least %s, got %s", EnvSyncInterval, MinSyncInterval, c.SyncInterval))
	}
	seen := make(map[string]bool, len(c.Accounts))
	for i, a := range c.Accounts {
		if !model.ValidAccountID(a.ID) {
			errs = append(errs, fmt.Errorf("accounts[%d]: id %q must be lowercase letters, digits and dashes", i, a.ID))
		} else if seen[a.ID] {
			errs = append(errs, fmt.Errorf("accounts[%d]: duplicate id %q", i, a.ID))
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Adapter) == "" {
			errs = append(errs, fmt.Errorf("accounts[%d]: adapter must be set", i))
		}
		for name, ref := range a.Secrets {
			if !secret.ValidRef(ref) {
				errs = append(errs, fmt.Errorf("accounts[%d]: secret %q must reference an environment variable name, got %q", i, name, ref))
			}
		}
	}
	return errors.Join(errs...)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// ParseLevel akzeptiert debug, info, warn und error ohne Rücksicht auf Groß-
// und Kleinschreibung. Leer bedeutet info.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("unknown log level %q (use debug, info, warn or error)", s)
}

// ParseLogFormat akzeptiert text und json ohne Rücksicht auf Groß- und
// Kleinschreibung. Leer bedeutet text.
func ParseLogFormat(s string) (LogFormat, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", string(LogFormatText):
		return LogFormatText, nil
	case string(LogFormatJSON):
		return LogFormatJSON, nil
	}
	return LogFormatText, fmt.Errorf("unknown log format %q (use text or json)", s)
}

// ParseAuthMode akzeptiert basic und none ohne Rücksicht auf Groß- und
// Kleinschreibung. Leer bedeutet basic. Jeder andere Wert ist ein Fehler:
// ein Tippfehler soll weder still anmelden noch still nicht anmelden.
func ParseAuthMode(s string) (AuthMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", string(AuthBasic):
		return AuthBasic, nil
	case string(AuthNone):
		return AuthNone, nil
	}
	return AuthBasic, fmt.Errorf("%s: unknown value %q (use basic or none)", EnvAuth, s)
}
