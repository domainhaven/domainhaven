package rdap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/refdata"
	"github.com/domainhaven/domainhaven/registrar"
)

// Grenzen des Clients.
const (
	BootstrapMaxAge  = 24 * time.Hour
	bootstrapMaxSize = 2 << 20
	responseMaxSize  = 1 << 20
	resultCacheTTL   = 10 * time.Minute
	resultCacheMax   = 256
	maxListItems     = 20
	maxTextLength    = 200
	// BootstrapCacheFile liegt im Cache-Verzeichnis.
	BootstrapCacheFile = "rdap-dns.json"
	// Pause nach 429, wenn der Server keine oder eine unbrauchbare
	// Retry-After-Angabe schickt, und die längste Pause, die er verlangen kann.
	defaultRetryAfter = time.Minute
	maxRetryAfter     = time.Hour
)

// Fehler einer Abfrage.
var (
	ErrNoServer    = errors.New("no RDAP service for this top-level domain")
	ErrNotFound    = errors.New("domain not found in RDAP")
	ErrRateLimited = errors.New("RDAP server asked to slow down")
)

// Result sind die Daten, die DomainHaven aus einer RDAP-Antwort liest.
type Result struct {
	Name        string
	Registrar   string
	Status      []string
	Nameservers []string
	Registered  *time.Time
	Expires     *time.Time
	LastChanged *time.Time
	Server      string // Host des RDAP-Servers
	// Contacts sind Halter, Admin- und Tech-Kontakt, soweit die Registry sie nennt
	Contacts []model.Contact
}

// Options sind die Einstellungen des Clients.
type Options struct {
	HTTP     *registrar.HTTP
	CacheDir string // leer heißt: Bootstrap nur im Speicher
	Logger   *slog.Logger
	Now      func() time.Time
}

// Client fragt RDAP-Server ab. Je Server gibt es einen eigenen
// Ratenbegrenzer; kurz zurückliegende Ergebnisse kommen aus dem Speicher,
// damit Abfrage und Speichern im Formular nur eine Anfrage auslösen.
type Client struct {
	http      *registrar.HTTP
	bootstrap *refdata.Cache[*Bootstrap]
	now       func() time.Time
	log       *slog.Logger

	mu      sync.Mutex
	clients map[string]*http.Client
	results map[string]cachedResult
	// blocked hält je Host fest, bis wann er nach einer 429-Antwort keine
	// Anfrage mehr bekommt
	blocked map[string]time.Time
}

type cachedResult struct {
	result Result
	at     time.Time
}

// New liefert einen Client.
func New(o Options) *Client {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	path := ""
	if o.CacheDir != "" {
		path = filepath.Join(o.CacheDir, BootstrapCacheFile)
	}
	src := refdata.Source{Name: "RDAP bootstrap", URL: BootstrapURL, Path: path, MaxAge: BootstrapMaxAge, MaxSize: bootstrapMaxSize}
	return &Client{
		http:      o.HTTP,
		bootstrap: refdata.New(src, ParseBootstrap, o.HTTP.Client(hostOf(BootstrapURL)), o.Logger, o.Now),
		now:       o.Now,
		log:       o.Logger,
		clients:   map[string]*http.Client{},
		results:   map[string]cachedResult{},
		blocked:   map[string]time.Time{},
	}
}

func hostOf(raw string) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(raw, "https://"), "/")
	return host
}

// asciiName ist ein Domainname in Punycode; nur solche Namen gehen in eine URL.
var asciiName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Domain fragt name (Punycode, Kleinbuchstaben) beim zuständigen RDAP-Server ab.
func (c *Client) Domain(ctx context.Context, name string) (Result, error) {
	if len(name) > 253 || !asciiName.MatchString(name) {
		return Result{}, fmt.Errorf("rdap: invalid domain name %q", name)
	}
	logDomain := logsafe.String(name)
	if r, ok := c.cached(name); ok {
		c.log.Debug("rdap cache hit", "domain", logDomain, "server", logsafe.String(r.Server))
		return r, nil
	}
	bootstrap, err := c.bootstrap.Get(ctx)
	if err != nil {
		return Result{}, err
	}
	server, ok := bootstrap.Server(name)
	if !ok {
		c.log.Debug("rdap no server in bootstrap", "domain", logDomain)
		return Result{}, ErrNoServer
	}
	u := server.JoinPath("domain", url.PathEscape(name))
	logServer := logsafe.String(u.Host)
	if until, ok := c.blockedUntil(u.Host); ok {
		c.log.Debug("rdap server paused after rate limit", "domain", logDomain, "server", logServer, "until", until)
		return Result{}, fmt.Errorf("rdap %s: %w", u.Host, ErrRateLimited)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	start := time.Now()
	resp, err := c.client(u.Host).Do(req)
	if err != nil {
		c.log.Debug("rdap request failed", "domain", logDomain, "server", logServer, "duration_ms", millis(time.Since(start)), "err", logsafe.Err(err))
		return Result{}, fmt.Errorf("rdap %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	// Die Antwort selbst nie loggen: sie kann Kontaktdaten enthalten
	c.log.Debug("rdap request", "domain", logDomain, "server", logServer, "status", resp.StatusCode, "duration_ms", millis(time.Since(start)))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return Result{}, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		wait := retryAfter(resp.Header.Get("Retry-After"), c.now())
		c.block(u.Host, wait)
		c.log.Warn("rdap server rate limit, pausing requests to it", "server", logServer, "pause", wait.String())
		return Result{}, fmt.Errorf("rdap %s: %w", u.Host, ErrRateLimited)
	case resp.StatusCode != http.StatusOK:
		return Result{}, fmt.Errorf("rdap %s: unexpected status %d", u.Host, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, responseMaxSize+1))
	if err != nil {
		return Result{}, fmt.Errorf("rdap %s: %w", u.Host, err)
	}
	if len(data) > responseMaxSize {
		return Result{}, fmt.Errorf("rdap %s: response too large", u.Host)
	}
	result, err := Parse(data, name)
	if err != nil {
		return Result{}, fmt.Errorf("rdap %s: %w", u.Host, err)
	}
	result.Server = u.Host
	c.remember(name, result)
	return result, nil
}

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// client liefert den Client eines Servers. Er lässt nur dessen Host zu,
// Weiterleitungen eingeschlossen.
func (c *Client) client(host string) *http.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hc, ok := c.clients[host]; ok {
		return hc
	}
	hc := c.http.Client(host)
	c.clients[host] = hc
	return hc
}

func (c *Client) blockedUntil(host string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.blocked[host]
	if !ok || !c.now().Before(until) {
		delete(c.blocked, host)
		return time.Time{}, false
	}
	return until, true
}

func (c *Client) block(host string, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blocked[host] = c.now().Add(d)
}

// retryAfter liest Retry-After (Sekunden oder HTTP-Datum, RFC 9110) und
// begrenzt die Pause, damit ein Server RDAP nicht beliebig lange abschaltet.
func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	d := time.Duration(0)
	if secs, err := strconv.Atoi(value); err == nil {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(value); err == nil {
		d = t.Sub(now)
	}
	switch {
	case d <= 0:
		return defaultRetryAfter
	case d > maxRetryAfter:
		return maxRetryAfter
	}
	return d
}

func (c *Client) cached(name string) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.results[name]
	if !ok || c.now().Sub(r.at) > resultCacheTTL {
		return Result{}, false
	}
	return r.result, true
}

func (c *Client) remember(name string, r Result) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.results) >= resultCacheMax {
		clear(c.results)
	}
	c.results[name] = cachedResult{result: r, at: c.now()}
}

// Format einer Domain-Antwort nach RFC 9083, nur die gelesenen Felder.
type domainResponse struct {
	ObjectClassName string   `json:"objectClassName"`
	LDHName         string   `json:"ldhName"`
	Status          []string `json:"status"`
	Events          []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
	Entities    []entity `json:"entities"`
	Nameservers []struct {
		LDHName string `json:"ldhName"`
	} `json:"nameservers"`
	Redacted []redaction `json:"redacted"`
}

type entity struct {
	Roles    []string        `json:"roles"`
	VCard    json.RawMessage `json:"vcardArray"`
	Entities []entity        `json:"entities"`
}

// Parse liest eine RDAP-Antwort für name. Antwortet der Server für eine
// andere Domain, ist das ein Fehler.
func Parse(data []byte, name string) (Result, error) {
	var resp domainResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return Result{}, fmt.Errorf("invalid response: %w", err)
	}
	if resp.ObjectClassName != "" && resp.ObjectClassName != "domain" {
		return Result{}, fmt.Errorf("unexpected object class %q", cleanText(resp.ObjectClassName))
	}
	if got := strings.TrimSuffix(strings.ToLower(resp.LDHName), "."); got != "" && got != name {
		return Result{}, fmt.Errorf("response is for %q, not %q", cleanText(got), name)
	}

	r := Result{Name: name}
	for _, s := range resp.Status {
		if s = cleanText(s); s != "" && len(r.Status) < maxListItems && !slices.Contains(r.Status, s) {
			r.Status = append(r.Status, s)
		}
	}
	for _, e := range resp.Events {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(e.Date))
		if err != nil {
			continue
		}
		t = t.UTC()
		switch strings.ToLower(strings.TrimSpace(e.Action)) {
		case "registration":
			r.Registered = &t
		case "expiration":
			r.Expires = &t
		case "last changed":
			r.LastChanged = &t
		}
	}
	for _, ns := range resp.Nameservers {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ns.LDHName)), ".")
		if asciiName.MatchString(host) && len(r.Nameservers) < maxListItems && !slices.Contains(r.Nameservers, host) {
			r.Nameservers = append(r.Nameservers, host)
		}
	}
	slices.Sort(r.Nameservers)
	r.Registrar = registrarName(resp.Entities, 0)
	r.Contacts = parseContacts(resp.Entities, resp.Redacted)
	return r, nil
}

// registrarName sucht die Entität mit der Rolle "registrar" und liest
// deren vCard-Feld "fn". Verschachtelung ist auf wenige Ebenen begrenzt.
func registrarName(entities []entity, depth int) string {
	if depth > 3 {
		return ""
	}
	for _, e := range entities {
		if slices.ContainsFunc(e.Roles, func(r string) bool { return strings.EqualFold(r, "registrar") }) {
			if fn := vcardFN(e.VCard); fn != "" {
				return fn
			}
		}
	}
	for _, e := range entities {
		if fn := registrarName(e.Entities, depth+1); fn != "" {
			return fn
		}
	}
	return ""
}

// vcardFN liest "fn" aus einem jCard (RFC 7095): ["vcard", [[name, params, type, value], ...]].
func vcardFN(raw json.RawMessage) string {
	var card []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &card) != nil || len(card) != 2 {
		return ""
	}
	var props [][]json.RawMessage
	if json.Unmarshal(card[1], &props) != nil {
		return ""
	}
	for _, p := range props {
		if len(p) < 4 {
			continue
		}
		var key, value string
		if json.Unmarshal(p[0], &key) != nil || !strings.EqualFold(key, "fn") || json.Unmarshal(p[3], &value) != nil {
			continue
		}
		return cleanText(value)
	}
	return ""
}

// cleanText entfernt Steuerzeichen und kürzt lange Werte; maskiert wird
// erst beim Rendern.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > maxTextLength {
		s = string(runes[:maxTextLength]) + "…"
	}
	return s
}
