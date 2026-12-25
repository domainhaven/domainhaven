package ionos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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
	return registrar.Retry(ctx, c.log, logPath(path), c.sleep, func(attempt int) (time.Duration, error) {
		return c.try(ctx, path, target, limit, out, attempt)
	})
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
			return registrar.RetryWait(resp.Header.Get("Retry-After"), time.Now(), attempt), apiErr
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
	body := registrar.ReadErrorBody(resp.Body)
	var list []apiErrorBody
	var single apiErrorBody
	switch {
	case json.Unmarshal(body, &list) == nil && len(list) > 0:
		single = list[0]
	case json.Unmarshal(body, &single) == nil:
	}
	e.Code = registrar.CleanText(single.Code, 64)
	e.Message = registrar.CleanText(single.Message, 200)
	return e
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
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
