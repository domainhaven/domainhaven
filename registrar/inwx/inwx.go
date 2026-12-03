// Package inwx liest Domains über die DomRobot-JSON-RPC-API von INWX.
//
// Der Adapter ruft genau die Methoden aus readMethods auf; der Client
// kennt nur diese Allowlist.
package inwx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// AdapterName ist der Wert von "adapter" in config.json.
const AdapterName = "inwx"

// DefaultPageSize ist die Seitengröße von domain.list.
const DefaultPageSize = 100

// Bekannte API-Endpunkte. Nur diese Hosts erreicht der Adapter.
var endpoints = map[string]string{
	"":           "https://api.domrobot.com/jsonrpc/",
	"production": "https://api.domrobot.com/jsonrpc/",
	"ote":        "https://api.ote.domrobot.com/jsonrpc/",
}

// Namen der Secrets im Konto.
const (
	SecretUser       = "user"
	SecretPassword   = "password"
	SecretTOTPSecret = "totp_secret"
)

// secretNames sind die Secrets des Adapters für Factory und Erkennung.
var secretNames = registrar.Credentials{
	Required: []string{SecretUser, SecretPassword},
	Optional: []string{SecretTOTPSecret},
}

// Spec beschreibt den Adapter für das Formular der Oberfläche.
var Spec = registrar.Spec{
	Adapter:   AdapterName,
	Label:     "INWX",
	Endpoints: []string{"production", "ote"},
	Secrets:   secretNames.Specs(),
}

// EndpointURL liefert die URL zu einem Endpunktnamen aus config.json.
func EndpointURL(name string) (string, error) {
	u, ok := endpoints[name]
	if !ok {
		return "", fmt.Errorf("inwx: unknown endpoint %q (use production or ote)", name)
	}
	return u, nil
}

// Register trägt den Adapter in die Registry ein.
func Register(r *registrar.Registry) error {
	if err := r.Register(AdapterName, Factory); err != nil {
		return err
	}
	return r.SetCredentials(AdapterName, secretNames)
}

// Factory erzeugt den Reader eines INWX-Kontos aus der Konfiguration.
func Factory(ctx context.Context, account model.RegistrarAccount, deps registrar.Deps) (registrar.Reader, error) {
	if deps.HTTP == nil || deps.Secrets == nil {
		return nil, errors.New("inwx: http client and secret backend are required")
	}
	endpoint, err := EndpointURL(account.Endpoint)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	secrets, err := secretNames.Secrets(ctx, deps.Secrets, account)
	if err != nil {
		return nil, fmt.Errorf("inwx: %w", err)
	}
	return New(Options{
		AccountID:     account.ID,
		URL:           endpoint,
		User:          secrets[SecretUser],
		Password:      secrets[SecretPassword],
		TOTPSecret:    secrets[SecretTOTPSecret],
		PricesWithVAT: deps.PricesWithVAT,
		HTTPClient:    deps.HTTP.Client(u.Host),
		Logger:        deps.Logger,
		Now:           deps.Now,
	}), nil
}

// Options sind die Einstellungen eines Readers.
type Options struct {
	AccountID string
	URL       string
	User      secret.Value
	Password  secret.Value
	// TOTPSecret entsperrt Konten mit 2FA; leer heißt, das Konto hat keine
	TOTPSecret secret.Value
	// PricesWithVAT fragt die Preise mit Mehrwertsteuer ab
	PricesWithVAT bool
	PageSize      int
	HTTPClient    *http.Client
	Logger        *slog.Logger
	Now           func() time.Time
}

// Reader implementiert registrar.Reader für ein INWX-Konto.
type Reader struct {
	opts Options
	log  *slog.Logger
}

// New liefert einen Reader. Fehlende optionale Werte bekommen Defaults.
func New(opts Options) *Reader {
	if opts.PageSize <= 0 {
		opts.PageSize = DefaultPageSize
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: registrar.DefaultRequestTimeout}
	}
	return &Reader{opts: opts, log: opts.Logger.With("adapter", AdapterName, "account", opts.AccountID)}
}

// ListDomains meldet sich an, liest die vollständige Domainliste und meldet
// sich wieder ab. Jeder Aufruf hat eine eigene Sitzung.
func (r *Reader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	c, err := newClient(r.opts.URL, r.opts.HTTPClient, r.log, r.opts.Now)
	if err != nil {
		return nil, err
	}
	defer c.logout()
	if err := c.login(ctx, r.opts.User, r.opts.Password, r.opts.TOTPSecret); err != nil {
		return nil, err
	}
	items, err := c.listDomains(ctx, r.opts.PageSize)
	if err != nil {
		return nil, err
	}

	fetched := r.opts.Now().UTC()
	domains := make([]model.Domain, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		d, ok := r.parseDomain(item)
		if !ok || seen[d.Name] {
			continue
		}
		seen[d.Name] = true
		d.Account = r.opts.AccountID
		d.Source = model.SourceRegistrar
		d.FetchedAt = &fetched
		domains = append(domains, d)
	}
	slices.SortFunc(domains, func(a, b model.Domain) int { return strings.Compare(a.Name, b.Name) })
	r.addPrices(ctx, c, domains)
	return domains, nil
}

// addPrices ergänzt die Preise in derselben Sitzung. Ein Fehler lässt den
// Sync nicht scheitern: die Domains sind wichtiger als ihre Preise, die
// dann bis zum nächsten Sync unbekannt bleiben.
func (r *Reader) addPrices(ctx context.Context, c *client, domains []model.Domain) {
	items, err := c.domainPrices(ctx, tldCandidates(domains), r.opts.PricesWithVAT)
	if err != nil {
		r.log.Warn("domain prices not read, domains are kept without prices", "err", err)
		return
	}
	vat := model.VATExcluded
	if r.opts.PricesWithVAT {
		vat = model.VATIncluded
	}
	table := parsePrices(items, vat, r.log)
	for i := range domains {
		domains[i].Prices = pricesFor(table, domains[i].Name)
	}
}

// aceName ist ein Domainname in Punycode: nur Buchstaben, Ziffern,
// Bindestriche und mindestens ein Punkt.
var aceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// parseDomain liest einen Eintrag von domain.list. Die Doku nennt das Feld
// domain-ace, Client-Bibliotheken domainAce; beide werden gelesen. Ohne
// ASCII-Namen wird der Eintrag übersprungen, denn ohne IDNA-Bibliothek lässt
// sich ein Unicode-Name nicht sicher umwandeln.
func (r *Reader) parseDomain(item map[string]any) (model.Domain, bool) {
	var name string
	for _, field := range []string{"domain-ace", "domainAce", "domain"} {
		candidate := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(toString(item[field]))), ".")
		if len(candidate) <= 253 && aceName.MatchString(candidate) {
			name = candidate
			break
		}
	}
	if name == "" {
		r.log.Warn("domain entry without a valid ASCII name skipped")
		return model.Domain{}, false
	}

	d := model.Domain{Name: name, Status: strings.TrimSpace(toString(item["status"]))}
	if locked, ok := toBool(item["transferLock"]); ok {
		d.Locked = &locked
	}
	d.AutoRenew = autoRenew(toString(item["renewalMode"]))
	d.Created = r.date(name, item, "crDate")
	d.Expires = r.date(name, item, "exDate")
	return d, true
}

// autoRenew übersetzt renewalMode. Unbekannte Werte bleiben unbekannt,
// statt geraten zu werden.
func autoRenew(mode string) *bool {
	var v bool
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "AUTORENEW":
		v = true
	case "AUTODELETE", "AUTOEXPIRE":
		v = false
	default:
		return nil
	}
	return &v
}

func (r *Reader) date(domain string, item map[string]any, field string) *time.Time {
	v, present := item[field]
	if !present || v == nil {
		return nil
	}
	t, ok := parseTime(v)
	if !ok {
		r.log.Warn("unparseable date", "domain", domain, "field", field)
		return nil
	}
	return &t
}
