// Package ovhcloud liest Domains über die API von OVHcloud (/1.0/domain,
// https://eu.api.ovh.com/console/).
//
// Der Client sendet GET-Anfragen an /auth/time, /domain und
// /domain/{serviceName}, die Pfade seiner Allowlist. Jede Anfrage an /domain wird mit
// Application Key, Application Secret und Consumer Key signiert.
package ovhcloud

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

	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// AdapterName ist der Wert von "adapter" in config.json.
const AdapterName = "ovhcloud"

// Bekannte API-Endpunkte. OVHcloud hat kein Testsystem. Die US-API hat
// keine Domainnamen (nur DNS-Zonen) und fehlt deshalb.
var endpoints = map[string]string{
	"":   "https://api.eu.ovhcloud.com/1.0",
	"eu": "https://api.eu.ovhcloud.com/1.0",
	"ca": "https://api.ca.ovhcloud.com/1.0",
}

// Namen der Secrets im Konto.
const (
	SecretApplicationKey    = "application_key"
	SecretApplicationSecret = "application_secret"
	SecretConsumerKey       = "consumer_key"
)

// secretNames sind die Secrets des Adapters für Factory und Erkennung.
var secretNames = registrar.Credentials{
	Required: []string{SecretApplicationKey, SecretApplicationSecret, SecretConsumerKey},
}

// Spec beschreibt den Adapter für das Formular der Oberfläche.
var Spec = registrar.Spec{
	Adapter:   AdapterName,
	Label:     "OVHcloud",
	Endpoints: []string{"eu", "ca"},
	Secrets:   secretNames.Specs(),
}

// EndpointURL liefert die URL zu einem Endpunktnamen aus config.json.
func EndpointURL(name string) (string, error) {
	u, ok := endpoints[name]
	if !ok {
		return "", fmt.Errorf("ovhcloud: unknown endpoint %q (known: eu, ca)", name)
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

// Factory erzeugt den Reader eines OVHcloud-Kontos aus der Konfiguration.
func Factory(ctx context.Context, account model.RegistrarAccount, deps registrar.Deps) (registrar.Reader, error) {
	if deps.HTTP == nil || deps.Secrets == nil {
		return nil, errors.New("ovhcloud: http client and secret backend are required")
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
		return nil, fmt.Errorf("ovhcloud: %w", err)
	}
	for _, name := range secretNames.Required {
		if err := checkKey(name, secrets[name]); err != nil {
			return nil, err
		}
	}
	return New(Options{
		AccountID:         account.ID,
		URL:               endpoint,
		ApplicationKey:    secrets[SecretApplicationKey],
		ApplicationSecret: secrets[SecretApplicationSecret],
		ConsumerKey:       secrets[SecretConsumerKey],
		HTTPClient:        deps.HTTP.Client(u.Host),
		Logger:            deps.Logger,
		Now:               deps.Now,
	}), nil
}

// keyPattern lässt nur Zeichen zu, die sicher in einem HTTP-Header stehen.
// Die Doku nennt kein Format; die Beispiele bestehen aus Buchstaben und
// Ziffern.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// checkKey prüft nur die Form, damit ein falsch kopierter Schlüssel schon
// beim Start auffällt. Die Fehlermeldung nennt den Wert nie.
func checkKey(name string, v secret.Value) error {
	if !keyPattern.MatchString(v.Reveal()) {
		return fmt.Errorf("ovhcloud: secret %q must consist of letters, digits, '-' and '_' only, as shown when the key was created", name)
	}
	return nil
}

// Options sind die Einstellungen eines Readers.
type Options struct {
	AccountID         string
	URL               string
	ApplicationKey    secret.Value
	ApplicationSecret secret.Value
	ConsumerKey       secret.Value
	HTTPClient        *http.Client
	Logger            *slog.Logger
	Now               func() time.Time
	// Sleep wartet nach HTTP 429; Tests ersetzen es, um nicht zu warten.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Reader implementiert registrar.Reader für ein OVHcloud-Konto.
type Reader struct {
	opts Options
	log  *slog.Logger
}

// New liefert einen Reader. Fehlende optionale Werte bekommen Defaults.
func New(opts Options) *Reader {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: registrar.DefaultRequestTimeout}
	}
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	return &Reader{opts: opts, log: opts.Logger.With("adapter", AdapterName, "account", opts.AccountID)}
}

// ListDomains gleicht die Uhr ab, liest die Namensliste und danach die
// Details jeder Domain, denn nur die Details enthalten Ablaufdatum,
// Transfer-Lock und Verlängerungsstatus.
func (r *Reader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	c := newClient(r.opts.URL, credentials{
		appKey:      r.opts.ApplicationKey,
		appSecret:   r.opts.ApplicationSecret,
		consumerKey: r.opts.ConsumerKey,
	}, r.opts.HTTPClient, r.log, r.opts.Now, r.opts.Sleep)
	if err := c.syncTime(ctx); err != nil {
		return nil, err
	}
	names, err := c.listNames(ctx)
	if err != nil {
		return nil, err
	}

	fetched := r.opts.Now().UTC()
	domains := make([]model.Domain, 0, len(names))
	seen := make(map[string]bool, len(names))
	registrar.ExpectRequests(ctx, len(names))
	for _, raw := range names {
		name, ok := asciiName(raw)
		if !ok {
			r.log.Warn("domain entry without a valid name skipped")
			continue
		}
		if seen[name] {
			continue
		}
		d := model.Domain{Name: name}
		detail, err := c.domain(ctx, name)
		switch {
		case err == nil:
			d = r.mapDetail(name, detail)
		case isNotFound(err):
			// Zwischen Liste und Details gelöscht oder noch nicht bereitgestellt
			r.log.Warn("domain details not found", "domain", name)
		default:
			return nil, err
		}
		seen[name] = true
		d.Account = r.opts.AccountID
		d.Source = model.SourceRegistrar
		d.FetchedAt = &fetched
		domains = append(domains, d)
	}
	slices.SortFunc(domains, func(a, b model.Domain) int { return strings.Compare(a.Name, b.Name) })
	return domains, nil
}

// aceName ist ein Domainname in Punycode: nur Buchstaben, Ziffern,
// Bindestriche und mindestens ein Punkt.
var aceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// asciiName nimmt den Namen, wie OVHcloud ihn liefert, wenn er schon
// Punycode ist; sonst wird er umgewandelt, soweit domainname das sicher kann.
func asciiName(name string) (string, bool) {
	c := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if c != "" && len(c) <= 253 && aceName.MatchString(c) {
		return c, true
	}
	if n, err := domainname.ToASCII(name); err == nil && aceName.MatchString(n.ASCII) {
		return n.ASCII, true
	}
	return "", false
}

// mapDetail überträgt die Felder von domain.DomainService. Fehlende oder
// unbekannte Werte bleiben leer, statt geraten zu werden.
func (r *Reader) mapDetail(name string, d domainDetail) model.Domain {
	return model.Domain{
		Name:      name,
		Locked:    lockState(str(d.TransferLockStatus)),
		AutoRenew: autoRenew(str(d.RenewalState)),
		Status:    status(str(d.State), str(d.SuspensionState)),
		Expires:   r.date(name, "expirationDate", str(d.ExpirationDate)),
	}
}

func boolPtr(v bool) *bool { return &v }

// lockState kennt nur die beiden Endzustände. locking, unlocking und
// unavailable bleiben unbekannt.
func lockState(s string) *bool {
	switch s {
	case "locked":
		return boolPtr(true)
	case "unlocked":
		return boolPtr(false)
	}
	return nil
}

// autoRenew übersetzt renewalState. unpaid sagt nichts darüber, ob die
// Domain automatisch verlängert würde, und bleibt unbekannt.
func autoRenew(s string) *bool {
	switch s {
	case "automatic_renew":
		return boolPtr(true)
	case "manual_renew", "cancellation_requested", "cancellation_complete":
		return boolPtr(false)
	}
	return nil
}

// status ist state, bei einer Sperre ergänzt um suspended, etwa
// "ok" oder "expired, suspended".
func status(state, suspension string) string {
	parts := make([]string, 0, 2)
	if state != "" {
		parts = append(parts, clean(state, 64))
	}
	if suspension == "suspended" {
		parts = append(parts, "suspended")
	}
	return strings.Join(parts, ", ")
}

// date liest datetime (RFC 3339) und zur Sicherheit auch ein reines Datum.
func (r *Reader) date(domain, field, value string) *time.Time {
	if value == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t, err = time.Parse(time.DateOnly, value)
	}
	if err != nil || t.Year() < 1985 {
		r.log.Warn("unparseable date", "domain", domain, "field", field)
		return nil
	}
	t = t.UTC()
	return &t
}
