package ovhcloud

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // G505: OVHcloud schreibt SHA-1 für X-Ovh-Signature vor
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// Grenzen des Clients.
const (
	// maxListBytes begrenzt die Namensliste, maxDetailBytes eine Domain und
	// maxTimeBytes die Antwort von /auth/time.
	maxListBytes   = 8 << 20
	maxDetailBytes = 1 << 20
	maxTimeBytes   = 64
	// maxErrorBytes begrenzt, was von einer Fehlerantwort gelesen wird.
	maxErrorBytes = 64 << 10
	// maxRetries ist die Zahl der Wiederholungen nach HTTP 429 oder 503.
	maxRetries = 3
	// maxRetryWait ist die längste Wartezeit, die ein Retry-After auslösen
	// darf; verlangt der Server mehr, scheitert der Sync und läuft beim
	// nächsten Termin erneut.
	maxRetryWait = 5 * time.Minute
	// baseBackoff ist die erste Wartezeit, wenn Retry-After fehlt.
	baseBackoff = 10 * time.Second
)

// Pfade, die der Client mit GET aufruft. Das ist die vollständige
// Allowlist.
const (
	pathTime   = "/auth/time"
	pathList   = "/domain"
	pathDetail = "/domain/"
)

// APIError ist eine Antwort mit einem HTTP-Status, der kein Erfolg ist.
type APIError struct {
	Path    string
	Status  int
	Class   string
	Message string
	QueryID string
	Hint    string
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("ovhcloud GET %s: HTTP %d", e.Path, e.Status)
	if e.Class != "" {
		s += " " + e.Class
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.Hint != "" {
		s += "; " + e.Hint
	}
	if e.QueryID != "" {
		s += " (query id " + e.QueryID + ")"
	}
	return s
}

func isNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// hint erklärt einen Status anhand der Einstellungen des Kontos.
func hint(status int) string {
	switch status {
	case http.StatusBadRequest:
		// Live gesehen: "Invalid signature" und "Query out of time"
		return "check application_secret and consumer_key; \"Query out of time\" means the request time was rejected"
	case http.StatusUnauthorized:
		return "the API did not accept the authentication headers"
	case http.StatusForbidden:
		// Live gesehen: unbekannter Application Key, unbekannter Consumer Key und fehlende Rechte
		return "check application_key and consumer_key, and that the consumer key is validated, not expired and granted GET /domain and GET /domain/*"
	case http.StatusTooManyRequests:
		return "rate limited by OVHcloud, retried at the next sync"
	}
	if status >= 500 {
		return "temporary OVHcloud failure, retried at the next sync"
	}
	return ""
}

// credentials sind die drei Werte, mit denen jede Anfrage signiert wird.
type credentials struct {
	appKey      secret.Value
	appSecret   secret.Value
	consumerKey secret.Value
}

type client struct {
	base  string
	creds credentials
	http  *http.Client
	log   *slog.Logger
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
	// delta ist Serverzeit minus lokale Zeit in Sekunden, aus /auth/time
	delta int64
}

func newClient(base string, creds credentials, hc *http.Client, log *slog.Logger, now func() time.Time, sleep func(context.Context, time.Duration) error) *client {
	return &client{base: strings.TrimSuffix(base, "/"), creds: creds, http: hc, log: log, now: now, sleep: sleep}
}

// allowedPath prüft, ob path auf der Allowlist steht. Ein Domainname im
// Pfad muss Punycode ohne Schrägstrich sein, damit jede Anfrage auf den
// Pfaden der Allowlist bleibt.
func allowedPath(path string) bool {
	if path == pathTime || path == pathList {
		return true
	}
	name, ok := strings.CutPrefix(path, pathDetail)
	return ok && aceName.MatchString(name)
}

// sign berechnet X-Ovh-Signature nach der Doku von OVHcloud:
// "$1$" + SHA1_HEX(AS+"+"+CK+"+"+METHOD+"+"+URL+"+"+BODY+"+"+TIMESTAMP).
// URL ist die vollständige URL mit Query-String, BODY bei GET leer.
func sign(appSecret, consumerKey, method, fullURL, body string, timestamp int64) string {
	sum := sha1.Sum([]byte(appSecret + "+" + consumerKey + "+" + method + "+" + fullURL + "+" + body + "+" + strconv.FormatInt(timestamp, 10))) //nolint:gosec // G401: Signaturformat der OVHcloud-API, nicht frei wählbar
	return "$1$" + hex.EncodeToString(sum[:])
}

// syncTime liest die Serverzeit, damit eine falsch gehende Uhr im Container
// keine abgelaufenen Signaturen erzeugt. Der Endpunkt braucht keine
// Anmeldung; es werden keine Schlüssel mitgeschickt.
func (c *client) syncTime(ctx context.Context) error {
	var server int64
	if err := c.get(ctx, pathTime, false, maxTimeBytes, &server); err != nil {
		return err
	}
	// Plausibilitätsprüfung: vor 2020 oder nach 2200 ist keine echte Uhrzeit
	if server < 1577836800 || server > 7258118400 {
		return fmt.Errorf("ovhcloud GET %s: implausible server time", pathTime)
	}
	c.delta = server - c.now().Unix()
	return nil
}

// get führt eine GET-Anfrage aus und dekodiert die Antwort in out. Nach
// HTTP 429 oder 503 wartet es wie verlangt und versucht es erneut.
func (c *client) get(ctx context.Context, path string, signed bool, limit int64, out any) error {
	if !allowedPath(path) {
		return fmt.Errorf("ovhcloud GET %s: path is not on the allowlist", logPath(path))
	}
	target := c.base + path
	for attempt := 0; ; attempt++ {
		wait, err := c.try(ctx, path, target, signed, limit, out, attempt)
		if wait == 0 || attempt >= maxRetries {
			return err
		}
		if waitErr := registrar.CheckWait(ctx, wait, maxRetryWait); waitErr != nil {
			return fmt.Errorf("%w; %w", err, waitErr)
		}
		c.log.Warn("rate limited, waiting", "path", logPath(path), "wait", wait.String(), "attempt", attempt+1)
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// try führt eine Anfrage aus. wait ist größer null, wenn sie nach dieser
// Zeit wiederholt werden soll.
func (c *client) try(ctx context.Context, path, target string, signed bool, limit int64, out any, attempt int) (wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("ovhcloud GET %s: %w", logPath(path), err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "domainhaven")
	if signed {
		// Jede Wiederholung bekommt einen frischen Zeitstempel
		ts := c.now().Unix() + c.delta
		req.Header.Set("X-Ovh-Application", c.creds.appKey.Reveal())
		req.Header.Set("X-Ovh-Consumer", c.creds.consumerKey.Reveal())
		req.Header.Set("X-Ovh-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-Ovh-Signature", sign(c.creds.appSecret.Reveal(), c.creds.consumerKey.Reveal(), http.MethodGet, target, "", ts))
	}

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("ovhcloud GET %s: %w", logPath(path), err)
	}
	defer resp.Body.Close()
	// Antworten werden nie roh geloggt: Die Details enthalten Kontaktdaten
	c.log.Debug("response", "path", logPath(path), "status", resp.StatusCode, "duration_ms", time.Since(start).Milliseconds())

	if resp.StatusCode != http.StatusOK {
		apiErr := readError(resp, path)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			return retryWait(resp.Header.Get("Retry-After"), time.Now(), attempt), apiErr
		}
		return 0, apiErr
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, limit))
	if err := dec.Decode(out); err != nil {
		return 0, fmt.Errorf("ovhcloud GET %s: decode response: %w", logPath(path), err)
	}
	return 0, nil
}

// logPath ersetzt den Domainnamen, damit Logs nur zeigen, welcher Endpunkt lief.
func logPath(path string) string {
	if strings.HasPrefix(path, pathDetail) {
		return pathDetail + "{serviceName}"
	}
	return path
}

// readError liest den Fehlerkörper. Die Doku zeigt {"class": ...,
// "message": ...}; die Query-ID hilft dem Support von OVHcloud.
func readError(resp *http.Response, path string) *APIError {
	e := &APIError{
		Path:    logPath(path),
		Status:  resp.StatusCode,
		QueryID: clean(resp.Header.Get("X-Ovh-Queryid"), 80),
		Hint:    hint(resp.StatusCode),
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	var b struct {
		Class     string `json:"class"`
		ErrorCode string `json:"errorCode"`
		Message   string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &b) == nil {
		e.Class = clean(b.Class, 64)
		if e.Class == "" {
			e.Class = clean(b.ErrorCode, 64)
		}
		e.Message = clean(b.Message, 200)
	}
	return e
}

// clean kürzt Text aus Antworten auf höchstens limit Bytes und ersetzt
// Steuer- und Formatzeichen (auch C1 und Bidi-Overrides) durch Leerzeichen,
// bevor er in Logs und domains.json landet. Gekürzt wird nur an einer
// Zeichengrenze; ungültiges UTF-8 wird zu U+FFFD.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// retryWait liest Retry-After (Sekunden oder HTTP-Datum). Fehlt der Header,
// verdoppelt sich die Wartezeit mit jedem Versuch. Ob sich das Warten
// lohnt, entscheidet registrar.CheckWait.
func retryWait(header string, now time.Time, attempt int) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return baseBackoff << attempt
	}
	var d time.Duration
	if secs, err := strconv.Atoi(header); err == nil {
		// Die Obergrenze verhindert einen Überlauf von Duration
		d = time.Duration(min(secs, math.MaxInt32)) * time.Second
	} else if t, err := http.ParseTime(header); err == nil {
		d = t.Sub(now)
	} else {
		return baseBackoff << attempt
	}
	return max(d, time.Second)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// listNames liest GET /domain: eine Liste der Domainnamen ohne Paging.
func (c *client) listNames(ctx context.Context) ([]string, error) {
	var names []json.RawMessage
	if err := c.get(ctx, pathList, true, maxListBytes, &names); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(names))
	for _, raw := range names {
		var s string
		// Einträge, die kein String sind, werden später als ungültig übersprungen
		_ = json.Unmarshal(raw, &s)
		out = append(out, s)
	}
	return out, nil
}

// domain liest GET /domain/{serviceName}. name ist schon geprüfter Punycode.
func (c *client) domain(ctx context.Context, name string) (domainDetail, error) {
	var d domainDetail
	err := c.get(ctx, pathDetail+url.PathEscape(name), true, maxDetailBytes, &d)
	return d, err
}

// domainDetail ist der Teil von domain.DomainService, den DomainHaven nutzt.
// Kontakte (contactOwner, contactAdmin, ...), whoisOwner und Nameserver
// fehlen absichtlich, damit sie nach dem Dekodieren nirgends im Speicher des
// Adapters stehen. Die Felder sind any, damit ein unerwarteter Typ den Wert
// unbekannt lässt, statt die ganze Antwort scheitern zu lassen.
type domainDetail struct {
	ExpirationDate     any `json:"expirationDate"`
	RenewalState       any `json:"renewalState"`
	State              any `json:"state"`
	SuspensionState    any `json:"suspensionState"`
	TransferLockStatus any `json:"transferLockStatus"`
}

// str liefert v als String, wenn es einer ist; sonst leer.
func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}
