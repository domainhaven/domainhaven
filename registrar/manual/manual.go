// Package manual verwaltet Domains, die von Hand eingetragen werden, weil
// ihr Registrar keine API hat (etwa Hetzner). Die Einträge stehen in
// domains.json mit der Quelle "manual" und werden bei jedem Sync über RDAP
// ergänzt, soweit die Registry RDAP anbietet.
package manual

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/rdap"
)

// Grenzen der Eingaben.
const (
	maxAccountLength = 64
	maxNotesLength   = 1000
	maxErrorLength   = 300
	// DefaultLookupTimeout begrenzt eine RDAP-Abfrage.
	DefaultLookupTimeout = 20 * time.Second
)

// Input ist ein Eintrag aus dem Formular oder der API.
type Input struct {
	Domain   string `json:"domain"`
	Account  string `json:"account"`
	Expires  string `json:"expires"`
	Renewal  string `json:"renewal"`
	Currency string `json:"currency"`
	Notes    string `json:"notes"`
}

// ValidationError meldet eine ungültige Eingabe in einem Feld. Die Meldung
// darf dem Benutzer gezeigt werden.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

var (
	renewalPattern  = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,2})?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// NewDomain prüft die übrigen Felder von in und baut den Datensatz für die
// schon normalisierte Domain name. Die Quelle ist immer "manual".
func NewDomain(name string, in Input, now time.Time) (model.Domain, error) {
	d := model.Domain{Name: name, Source: model.SourceManual}
	var errs []error

	account := strings.Join(strings.Fields(in.Account), " ")
	switch {
	case account == "":
		errs = append(errs, invalid("account", "enter where the domain is registered, for example Hetzner"))
	case utf8.RuneCountInString(account) > maxAccountLength || !printable(account):
		errs = append(errs, invalid("account", "use at most %d printable characters", maxAccountLength))
	default:
		d.Account = account
	}

	if v := strings.TrimSpace(in.Expires); v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			errs = append(errs, invalid("expires", "use the format YYYY-MM-DD"))
		} else {
			d.Expires = &t
		}
	}

	renewal := strings.ReplaceAll(strings.TrimSpace(in.Renewal), ",", ".")
	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if renewal != "" {
		switch {
		case !renewalPattern.MatchString(renewal):
			errs = append(errs, invalid("renewal", "use a number with at most two decimals, for example 12.50"))
		case !currencyPattern.MatchString(currency):
			errs = append(errs, invalid("currency", "use a three-letter currency code, for example EUR"))
		default:
			d.Cost = &model.Cost{Renewal: renewal, Currency: currency}
		}
	}

	notes := strings.TrimSpace(strings.ReplaceAll(in.Notes, "\r\n", "\n"))
	switch {
	case utf8.RuneCountInString(notes) > maxNotesLength:
		errs = append(errs, invalid("notes", "use at most %d characters", maxNotesLength))
	case !printable(strings.ReplaceAll(notes, "\n", " ")):
		errs = append(errs, invalid("notes", "contains control characters"))
	default:
		d.Notes = notes
	}

	if err := errors.Join(errs...); err != nil {
		return model.Domain{}, err
	}
	added := now.UTC()
	d.FetchedAt = &added
	return d, nil
}

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// RDAP fragt Domaindaten ab; rdap.Client erfüllt das.
type RDAP interface {
	Domain(ctx context.Context, name string) (rdap.Result, error)
}

// Enricher ergänzt manuelle Domains um RDAP-Daten. Er erfüllt sync.Enricher.
type Enricher struct {
	RDAP    RDAP
	Now     func() time.Time
	Timeout time.Duration
	Logger  *slog.Logger
}

// Enrich fragt RDAP für d ab. Bei einem Fehler bleiben die bisherigen
// Daten stehen, und Error nennt den Grund.
func (e Enricher) Enrich(ctx context.Context, d model.Domain) *model.RDAPInfo {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = DefaultLookupTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	now := time.Now().UTC()
	if e.Now != nil {
		now = e.Now().UTC()
	}
	res, err := e.RDAP.Domain(ctx, d.Name)
	if err != nil {
		info := &model.RDAPInfo{}
		if d.RDAP != nil {
			*info = *d.RDAP
		}
		info.CheckedAt = now
		info.Error = errorText(err)
		if e.Logger != nil && !errors.Is(err, rdap.ErrNoServer) {
			e.Logger.Warn("rdap lookup failed", "domain", logsafe.String(d.Name), "err", logsafe.Err(err))
		}
		return info
	}
	return &model.RDAPInfo{
		Registrar:   res.Registrar,
		Status:      res.Status,
		Nameservers: res.Nameservers,
		Registered:  res.Registered,
		Expires:     res.Expires,
		LastChanged: res.LastChanged,
		Server:      res.Server,
		CheckedAt:   now,
		LastSuccess: &now,
	}
}

func errorText(err error) string {
	switch {
	case errors.Is(err, rdap.ErrNoServer):
		return "the registry of this top-level domain offers no RDAP service"
	case errors.Is(err, rdap.ErrNotFound):
		return "the registry does not know this domain"
	case errors.Is(err, rdap.ErrRateLimited):
		return "the RDAP server asked DomainHaven to slow down; it tries again at a later sync"
	case errors.Is(err, context.DeadlineExceeded):
		return "RDAP lookup timed out"
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if runes := []rune(s); len(runes) > maxErrorLength {
		s = string(runes[:maxErrorLength]) + "…"
	}
	return "RDAP lookup failed: " + s
}
