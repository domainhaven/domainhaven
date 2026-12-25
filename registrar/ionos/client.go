package ionos

import (
	"bytes"
	"context"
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
	// maxPages beendet die Schleife, falls die API immer volle Seiten liefert.
	maxPages = 100
	// maxListBytes begrenzt eine Seite der Liste, maxDetailBytes eine Domain.
	maxListBytes   = 8 << 20
	maxDetailBytes = 1 << 20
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

// Pfade, die der Client aufruft: Liste und Details der Domains API, beide
// mit GET. Das ist die vollständige Allowlist.
const (
	pathList   = "/v1/domainitems"
	pathDetail = "/v1/domainitems/"
)

// APIError ist eine Antwort mit einem HTTP-Status, der kein Erfolg ist.
type APIError struct {
	Path    string
	Status  int
	Code    string
	Message string
	Hint    string
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("ionos GET %s: HTTP %d", e.Path, e.Status)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.Hint != "" {
		s += "; " + e.Hint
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
	case http.StatusUnauthorized:
		return "check the api_key secret (prefix.secret) and that API access is enabled for the IONOS account"
	case http.StatusForbidden:
		return "the API key may not read domains, check the key in the IONOS Developer Portal"
	case http.StatusTooManyRequests:
		return "rate limit of the API key reached (1200 requests per hour), retried at the next sync"
	case http.StatusBadRequest:
		return "the API did not accept the request, please report it with log level debug output"
	}
	if status >= 500 {
		return "temporary IONOS failure, retried at the next sync"
	}
	return ""
}

type client struct {
	base  string
	key   secret.Value
	http  *http.Client
	log   *slog.Logger
	sleep func(ctx context.Context, d time.Duration) error
}

func newClient(base string, key secret.Value, hc *http.Client, log *slog.Logger, sleep func(context.Context, time.Duration) error) *client {
	return &client{base: strings.TrimSuffix(base, "/"), key: key, http: hc, log: log, sleep: sleep}
}

// allowedPath prüft, ob path auf der Allowlist steht.
func allowedPath(path string) bool {
	if path == pathList {
		return true
	}
	id, ok := strings.CutPrefix(path, pathDetail)
	return ok && validID.MatchString(id)
}

// get führt eine GET-Anfrage aus und dekodiert die Antwort in out. Nach
// HTTP 429 oder 503 wartet es wie verlangt und versucht es erneut.
func (c *client) get(ctx context.Context, path string, query url.Values, limit int64, out any) error {
	if !allowedPath(path) {
		return fmt.Errorf("ionos GET %s: path is not on the allowlist", path)
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		wait, err := c.try(ctx, path, target, limit, out, attempt)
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
func (c *client) try(ctx context.Context, path, target string, limit int64, out any, attempt int) (wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("ionos GET %s: %w", path, err)
	}
	req.Header.Set("X-API-Key", c.key.Reveal())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "domainhaven")

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("ionos GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	// Antworten werden nie roh geloggt: Die Details enthalten vertrauliche Daten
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
		return 0, fmt.Errorf("ionos GET %s: decode response: %w", path, err)
	}
	return 0, nil
}

// logPath ersetzt die Domain-ID, damit Logs nur zeigen, welcher Endpunkt lief.
func logPath(path string) string {
	if strings.HasPrefix(path, pathDetail) {
		return pathDetail + "{domainId}"
	}
	return path
}

// readError liest den Fehlerkörper. Die Spezifikation beschreibt ein Array
// von {code, message}; bei 429 nennt die Doku {"message": "..."}.
func readError(resp *http.Response, path string) *APIError {
	e := &APIError{Path: logPath(path), Status: resp.StatusCode, Hint: hint(resp.StatusCode)}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	body = bytes.TrimSpace(body)
	var list []apiErrorBody
	var single apiErrorBody
	switch {
	case json.Unmarshal(body, &list) == nil && len(list) > 0:
		single = list[0]
	case json.Unmarshal(body, &single) == nil:
	}
	e.Code = clean(single.Code, 64)
	e.Message = clean(single.Message, 200)
	return e
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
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

// listItem ist die kleine Darstellung aus GET /v1/domainitems.
type listItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	EncodedName string `json:"encodedName"`
}

type listPage struct {
	Count   *int       `json:"count"`
	Domains []listItem `json:"domains"`
}

// listDomains liest alle Seiten über offset und limit. count ist laut
// Spezifikation die Gesamtzahl; fehlt sie, endet die Schleife an der
// ersten Seite, die nicht voll ist.
func (c *client) listDomains(ctx context.Context, pageSize int) ([]listItem, error) {
	var all []listItem
	for page := 0; page < maxPages; page++ {
		q := url.Values{}
		q.Set("offset", strconv.Itoa(page*pageSize))
		q.Set("limit", strconv.Itoa(pageSize))
		var p listPage
		if err := c.get(ctx, pathList, q, maxListBytes, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Domains...)
		if len(p.Domains) < pageSize || (p.Count != nil && len(all) >= *p.Count) {
			return all, nil
		}
	}
	return nil, fmt.Errorf("ionos GET %s: more than %d pages, stopped", pathList, maxPages)
}

// domain liest die große Darstellung einer Domain mit Statusangaben.
func (c *client) domain(ctx context.Context, id string) (domainDetail, error) {
	q := url.Values{}
	q.Set("includeDomainStatus", "true")
	var d domainDetail
	err := c.get(ctx, pathDetail+url.PathEscape(id), q, maxDetailBytes, &d)
	return d, err
}

// domainDetail ist der Teil der großen Darstellung, den DomainHaven nutzt.
// Alle anderen Felder fehlen absichtlich, damit vertrauliche Daten nach dem
// Dekodieren nirgends im Speicher des Adapters stehen.
type domainDetail struct {
	TransferLock   flexBool    `json:"transferLock"`
	AutoRenew      flexBool    `json:"autoRenew"`
	CancelOnExpire flexBool    `json:"cancelOnExpire"`
	ExpirationDate flexString  `json:"expirationDate"`
	Status         *itemStatus `json:"status"`
}

type itemStatus struct {
	ProvisioningStatus *struct {
		Type          flexString `json:"type"`
		SetToExpireOn flexString `json:"setToExpireOn"`
	} `json:"provisioningStatus"`
	ProcessStatus *struct {
		Type flexString `json:"type"`
	} `json:"processStatus"`
}
