package inwx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/secret"
)

// maxPages beendet die Schleife, falls die API immer volle Seiten liefert.
const maxPages = 100

// maxResponseBytes begrenzt eine Antwort, wie bei IONOS und OVHcloud. 53
// Domains brauchten im Test weniger als 1 MiB; die Grenze liegt mit dem
// dekodierten Ergebnis deutlich unter dem Speicherlimit von 128 MiB aus
// compose.yaml.
const maxResponseBytes = 8 << 20

// maxListBytes begrenzt alle Seiten von domain.list zusammen, damit nicht
// erst viele volle Seiten den Speicher füllen.
const maxListBytes = 8 << 20

// ErrTwoFactorSetupRequired meldet einen INWX-Benutzer, für den INWX eine
// Zwei-Faktor-Anmeldung verlangt, die noch nicht eingerichtet ist (reason
// Error_2faSetupRequired). Benutzer und Passwort stimmen dann.
var ErrTwoFactorSetupRequired = errors.New("inwx: two-factor authentication is required for this user but not set up")

// errTooLarge meldet eine Antwort über der Grenze.
var errTooLarge = errors.New("response too large")

// countingReader zählt die gelesenen Bytes.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// readMethods sind die einzigen DomRobot-Methoden, die der Client aufruft.
// Sie sind die vollständige Allowlist; call prüft sie vor jeder Anfrage.
var readMethods = map[string]bool{
	"account.login":  true,
	"account.unlock": true,
	"account.logout": true,
	"domain.list":    true,
	"domain.info":    true,
	// domain.getPrices liefert die Preisliste des Kontos
	"domain.getPrices": true,
}

// successCodes sind die Codes, die INWX als Erfolg dokumentiert; 1200 ist
// trotz des Bereichs ein Fehler.
var successCodes = map[int]bool{1000: true, 1001: true, 1300: true, 1301: true, 1500: true}

// APIError ist eine DomRobot-Antwort mit einem Code, der kein Erfolg ist.
type APIError struct {
	Method string
	Code   int
	Msg    string
	Reason string
	Hint   string
}

// Unwrap liefert ErrTwoFactorSetupRequired, wenn INWX die Einrichtung der
// Zwei-Faktor-Anmeldung verlangt.
func (e *APIError) Unwrap() error {
	if twoFactorSetupRequired(e.Reason) {
		return ErrTwoFactorSetupRequired
	}
	return nil
}

func twoFactorSetupRequired(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "2fasetuprequired")
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("inwx %s: code %d: %s", e.Method, e.Code, e.Msg)
	if e.Reason != "" {
		s += " (" + e.Reason + ")"
	}
	if e.Hint != "" {
		s += "; " + e.Hint
	}
	return s
}

// hint erklärt einen Code anhand der Einstellungen des Kontos. Die Codes
// stehen in Kapitel 4 der INWX-API-Dokumentation.
func hint(method string, code int, reason, url string) string {
	switch {
	case twoFactorSetupRequired(reason):
		return "two-factor authentication is required for this INWX user but not set up: set it up at INWX and add its TOTP secret as the account's totp_secret, for example DOMAINHAVEN_INWX_MAIN_TOTP_SECRET (see docs/registrars/inwx.md, Troubleshooting); user and password are fine"
	case code == 1200:
		return "check the account's password secret"
	case code == 2200 && method == "account.unlock":
		return "the TAN was rejected: the totp_secret no longer matches the one registered at INWX, for example after two-factor authentication was set up again; or the system clock is off"
	case code == 2200 || code == 2501:
		return "check the user and password secrets, and that the account belongs to " + url +
			" (production and OTE accounts are separate)"
	case code == 2201:
		return "the API user lacks the rights for " + method + ", check its roles in INWX"
	case code == 2002:
		return "no valid session"
	case code == 2502:
		return "too many open API sessions, they expire after a while"
	case code == 2400 || code == 2500:
		return "temporary INWX failure, retried at the next sync"
	case code >= 2000 && code <= 2005, code >= 2101 && code <= 2103:
		return "the API did not accept the request, please report it with log level debug output"
	}
	return ""
}

// client ist eine DomRobot-Sitzung; das Sitzungs-Cookie liegt in einem
// eigenen Cookie-Jar, damit sich Konten nie eine Sitzung teilen.
type client struct {
	url  string
	http *http.Client
	log  *slog.Logger
	now  func() time.Time
	// loggedIn ist gesetzt, sobald account.login gelang; nur dann läuft logout
	loggedIn bool
}

func newClient(url string, hc *http.Client, log *slog.Logger, now func() time.Time) (*client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	copied := *hc
	copied.Jar = jar
	return &client{url: url, http: &copied, log: log, now: now}, nil
}

func (c *client) call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	res, _, err := c.callLimit(ctx, method, params, maxResponseBytes)
	return res, err
}

// callLimit ist call mit einer Grenze für die Antwort in Bytes; read sind
// die gelesenen Bytes. Eine größere Antwort ergibt errTooLarge.
func (c *client) callLimit(ctx context.Context, method string, params map[string]any, limit int64) (res map[string]any, read int64, err error) {
	if !readMethods[method] {
		return nil, 0, fmt.Errorf("inwx %s: method is not on the allowlist", method)
	}
	body, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, 0, fmt.Errorf("inwx %s: encode request: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("inwx %s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "domainhaven")

	c.log.Debug("request", "method", method, "params", redactedJSON(params))
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("inwx %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("inwx %s: HTTP %d", method, resp.StatusCode)
	}

	var raw map[string]any
	// Ein Byte mehr als erlaubt: so ist eine zu große Antwort von einer
	// abgeschnittenen zu unterscheiden
	counted := &countingReader{r: io.LimitReader(resp.Body, limit+1)}
	dec := json.NewDecoder(counted)
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		if counted.n > limit {
			return nil, counted.n, fmt.Errorf("inwx %s: %w (more than %d bytes)", method, errTooLarge, limit)
		}
		return nil, counted.n, fmt.Errorf("inwx %s: decode response: %w", method, err)
	}
	// Mit der rohen Antwort lassen sich Feldnamen beim ersten echten Aufruf prüfen
	c.log.Debug("raw response", "method", method, "duration_ms", time.Since(start).Milliseconds(), "body", redactedJSON(raw))

	code, _ := toInt(raw["code"])
	if !successCodes[code] {
		return nil, counted.n, &APIError{
			Method: method,
			Code:   code,
			Msg:    toString(raw["msg"]),
			Reason: toString(raw["reason"]),
			Hint:   hint(method, code, toString(raw["reason"]), c.url),
		}
	}
	res, _ = raw["resData"].(map[string]any)
	if res == nil {
		res = map[string]any{}
	}
	return res, counted.n, nil
}

// login entsperrt ein Konto mit 2FA per TOTP, wenn ein Secret gesetzt ist.
func (c *client) login(ctx context.Context, user, password, totpSecret secret.Value) error {
	// Ohne case-insensitive unterscheidet INWX Groß- und Kleinschreibung, eine häufige Ursache für 2200
	res, err := c.call(ctx, "account.login", map[string]any{
		"user": user.Reveal(), "pass": password.Reveal(), "case-insensitive": true,
	})
	if err != nil {
		return err
	}
	c.loggedIn = true
	tfa := toString(res["tfa"])
	if tfa == "" || tfa == "0" {
		return nil
	}
	if totpSecret.IsZero() {
		return fmt.Errorf("inwx account.login: account requires two-factor authentication (tfa=%s), set the totp_secret secret or use an API user without 2FA", tfa)
	}
	tan, err := totp(totpSecret.Reveal(), c.now())
	if err != nil {
		return fmt.Errorf("inwx account.unlock: %w", err)
	}
	_, err = c.call(ctx, "account.unlock", map[string]any{"tan": tan})
	return err
}

// logout beendet die Sitzung mit eigenem Kontext, damit sie auch nach einem
// Timeout des Syncs noch läuft.
func (c *client) logout() {
	if !c.loggedIn {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.call(ctx, "account.logout", map[string]any{}); err != nil {
		c.log.Debug("logout failed", "err", err)
	}
}

func (c *client) listDomains(ctx context.Context, pageSize int) ([]map[string]any, error) {
	var all []map[string]any
	budget := int64(maxListBytes)
	for page := 1; page <= maxPages; page++ {
		limit := min(budget, maxResponseBytes)
		res, read, err := c.callLimit(ctx, "domain.list", map[string]any{"wide": 2, "page": page, "pagelimit": pageSize}, limit)
		if errors.Is(err, errTooLarge) && limit < maxResponseBytes {
			return nil, fmt.Errorf("inwx domain.list: all pages together are larger than %d bytes, stopped", maxListBytes)
		}
		if err != nil {
			return nil, err
		}
		budget -= read
		list, _ := res["domain"].([]any)
		for _, v := range list {
			if m, ok := v.(map[string]any); ok {
				all = append(all, m)
			}
		}
		total, hasTotal := toInt(res["count"])
		if len(list) < pageSize || (hasTotal && len(all) >= total) {
			return all, nil
		}
	}
	return nil, fmt.Errorf("inwx domain.list: more than %d pages", maxPages)
}

// domainPrices liest die Preise für die TLDs tlds mit domain.getPrices,
// in einem Aufruf, mit oder ohne Mehrwertsteuer (Parameter vat). Die Antwort enthält je TLD die Preise für Registrierung,
// Verlängerung und Transfer in der Währung des Kontos.
func (c *client) domainPrices(ctx context.Context, tlds []string, withVAT bool) ([]map[string]any, error) {
	if len(tlds) == 0 {
		return nil, nil
	}
	res, err := c.call(ctx, "domain.getPrices", map[string]any{"tld": tlds, "vat": withVAT})
	if err != nil {
		return nil, err
	}
	list, _ := res["price"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, v := range list {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}
