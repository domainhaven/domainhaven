// Package ionos liest Domains über die Domains API des IONOS Developer
// Portals (https://developer.hosting.ionos.com/docs/domains).
//
// Der Client sendet GET-Anfragen an die beiden Pfade seiner Allowlist.
package ionos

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
const AdapterName = "ionos"

// DefaultPageSize ist der Standardwert von limit laut Spezifikation.
const DefaultPageSize = 100

// Bekannte API-Endpunkte. IONOS hat kein Testsystem; nur dieser Host wird
// erreicht.
var endpoints = map[string]string{
	"":           "https://api.hosting.ionos.com/domains",
	"production": "https://api.hosting.ionos.com/domains",
}

// SecretAPIKey ist der Name des Secrets im Konto: der API-Schlüssel in der
// Form "prefix.secret", wie ihn das Developer Portal anzeigt.
const SecretAPIKey = "api_key"

// secretNames sind die Secrets des Adapters für Factory und Erkennung.
var secretNames = registrar.Credentials{Required: []string{SecretAPIKey}}

// Spec beschreibt den Adapter für das Formular der Oberfläche.
var Spec = registrar.Spec{
	Adapter:   AdapterName,
	Label:     "IONOS",
	Endpoints: []string{"production"},
	Secrets:   secretNames.Specs(),
}

// EndpointURL liefert die URL zu einem Endpunktnamen aus config.json.
func EndpointURL(name string) (string, error) {
	u, ok := endpoints[name]
	if !ok {
		return "", fmt.Errorf("ionos: unknown endpoint %q (only production exists)", name)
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

// Factory erzeugt den Reader eines IONOS-Kontos aus der Konfiguration.
func Factory(ctx context.Context, account model.RegistrarAccount, deps registrar.Deps) (registrar.Reader, error) {
	if deps.HTTP == nil || deps.Secrets == nil {
		return nil, errors.New("ionos: http client and secret backend are required")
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
		return nil, fmt.Errorf("ionos: %w", err)
	}
	key := secrets[SecretAPIKey]
	if err := checkAPIKey(key); err != nil {
		return nil, err
	}
	return New(Options{
		AccountID:  account.ID,
		URL:        endpoint,
		APIKey:     key,
		HTTPClient: deps.HTTP.Client(u.Host),
		Logger:     deps.Logger,
		Now:        deps.Now,
	}), nil
}

// checkAPIKey prüft nur die Form, damit ein falsch kopierter Schlüssel schon
// beim Start auffällt. Die Fehlermeldung nennt den Wert nie.
func checkAPIKey(key secret.Value) error {
	prefix, rest, ok := strings.Cut(key.Reveal(), ".")
	if !ok || prefix == "" || rest == "" || strings.ContainsAny(key.Reveal(), " \t\r\n") {
		return fmt.Errorf("ionos: secret %q must have the form prefix.secret as shown when the key was created", SecretAPIKey)
	}
	return nil
}

// Options sind die Einstellungen eines Readers.
type Options struct {
	AccountID  string
	URL        string
	APIKey     secret.Value
	PageSize   int
	HTTPClient *http.Client
	Logger     *slog.Logger
	Now        func() time.Time
	// Sleep wartet nach HTTP 429; Tests ersetzen es, um nicht zu warten.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Reader implementiert registrar.Reader für ein IONOS-Konto.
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
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	return &Reader{opts: opts, log: opts.Logger.With("adapter", AdapterName, "account", opts.AccountID)}
}

// ListDomains liest die Domainliste und danach die Details jeder Domain,
// denn nur die Details enthalten Ablaufdatum, Transfer-Lock und Auto-Renew.
func (r *Reader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	c := newClient(r.opts.URL, r.opts.APIKey, r.opts.HTTPClient, r.log, r.opts.Sleep)
	items, err := c.listDomains(ctx, r.opts.PageSize)
	if err != nil {
		return nil, err
	}

	fetched := r.opts.Now().UTC()
	domains := make([]model.Domain, 0, len(items))
	seen := make(map[string]bool, len(items))
	registrar.ExpectRequests(ctx, len(items))
	for _, item := range items {
		name, ok := asciiName(item.EncodedName, item.Name)
		if !ok {
			r.log.Warn("domain entry without a valid name skipped")
			continue
		}
		if seen[name] {
			continue
		}
		d := model.Domain{Name: name}
		if validID.MatchString(item.ID) {
			detail, err := c.domain(ctx, item.ID)
			switch {
			case err == nil:
				d = r.mapDetail(name, detail)
			case isNotFound(err):
				// Zwischen Liste und Details gelöscht oder noch nicht bereitgestellt
				r.log.Warn("domain details not found", "domain", name)
			default:
				return nil, err
			}
		} else {
			r.log.Warn("domain entry with an unusable id, details skipped", "domain", name)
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

// validID verlangt eine UUID, wie sie die Spezifikation in allen Beispielen
// zeigt. So kann eine ID nie einen anderen Pfad wie "transfers" oder "tlds"
// treffen, bevor sie Teil des Pfads wird.
var validID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// aceName ist ein Domainname in Punycode: nur Buchstaben, Ziffern,
// Bindestriche und mindestens ein Punkt.
var aceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// asciiName bevorzugt encodedName, das IONOS bei IDN mitliefert. Fehlt es,
// wird name umgewandelt, soweit domainname das sicher kann.
func asciiName(encoded, name string) (string, bool) {
	for _, candidate := range []string{encoded, name} {
		c := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(candidate)), ".")
		if c != "" && len(c) <= 253 && aceName.MatchString(c) {
			return c, true
		}
	}
	if n, err := domainname.ToASCII(name); err == nil {
		return n.ASCII, true
	}
	return "", false
}

// mapDetail überträgt die Felder der großen Darstellung. Fehlende Felder
// bleiben leer, statt geraten zu werden.
func (r *Reader) mapDetail(name string, d domainDetail) model.Domain {
	out := model.Domain{Name: name, Locked: d.TransferLock.ptr(), AutoRenew: d.AutoRenew.ptr()}
	// cancelOnExpire heißt, die Domain wird zum Ablaufdatum gekündigt
	if c := d.CancelOnExpire.ptr(); c != nil && *c {
		v := false
		out.AutoRenew = &v
	}
	out.Status = status(d.Status)
	out.Expires = r.date(name, "expirationDate", string(d.ExpirationDate))
	if out.Expires == nil && d.Status != nil && d.Status.ProvisioningStatus != nil {
		out.Expires = r.date(name, "setToExpireOn", string(d.Status.ProvisioningStatus.SetToExpireOn))
	}
	return out
}

// status fasst Bereitstellungs- und Prozessstatus zusammen, etwa
// "ACTIVE" oder "ACTIVE, TRANSFER_OUT_IN_PROGRESS".
func status(s *itemStatus) string {
	if s == nil {
		return ""
	}
	var parts []string
	if s.ProvisioningStatus != nil && s.ProvisioningStatus.Type != "" {
		parts = append(parts, strings.TrimSpace(string(s.ProvisioningStatus.Type)))
	}
	if s.ProcessStatus != nil && s.ProcessStatus.Type != "" {
		parts = append(parts, strings.TrimSpace(string(s.ProcessStatus.Type)))
	}
	return strings.Join(parts, ", ")
}

func (r *Reader) date(domain, field, value string) *time.Time {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil || t.Year() < 1985 {
		r.log.Warn("unparseable date", "domain", domain, "field", field)
		return nil
	}
	t = t.UTC()
	return &t
}
