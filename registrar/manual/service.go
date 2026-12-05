package manual

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// DefaultAccountTimeout begrenzt die Abfrage eines Registrar-Kontos bei der
// Live-Abfrage. Zusammen mit RDAP bleibt sie unter dem Schreib-Timeout des
// HTTP-Servers.
const DefaultAccountTimeout = 20 * time.Second

// Fehler des Dienstes.
var (
	// ErrExists meldet eine Domain, die schon im Bestand steht.
	ErrExists = errors.New("domain already exists")
	// ErrUnavailable meldet, dass die Public Suffix List noch nicht geladen
	// werden konnte.
	ErrUnavailable = errors.New("public suffix list not available")
)

// Suffixes liefert die Public Suffix List, etwa aus einem refdata.Cache.
type Suffixes interface {
	Get(ctx context.Context) (*domainname.SuffixList, error)
}

// Service prüft und speichert manuelle Domains.
type Service struct {
	Suffixes Suffixes
	Enricher *Enricher // optional: ohne ihn keine RDAP-Abfrage
	// Accounts liefert die konfigurierten Konten, bei jeder Anfrage neu
	Accounts registrar.AccountLister
	Registry *registrar.Registry
	Deps     registrar.Deps
	Repo     *dhsync.Repo
	Audit    audit.Emitter
	Now      func() time.Time
	// AccountTimeout begrenzt die Abfrage je Konto; null heißt DefaultAccountTimeout.
	AccountTimeout time.Duration
}

// Existing beschreibt einen vorhandenen Datensatz derselben Domain.
type Existing struct {
	Account string       `json:"account,omitempty"`
	Source  model.Source `json:"source"`
}

// AccountCheck ist das Ergebnis der Abfrage eines Registrar-Kontos.
type AccountCheck struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Adapter string `json:"adapter"`
	Managed bool   `json:"managed"`
	Error   string `json:"error,omitempty"`
}

// LookupResult ist die Antwort der Live-Abfrage. Sie wird nicht gespeichert.
type LookupResult struct {
	Domain   string          `json:"domain"`
	Unicode  string          `json:"unicode"`
	Existing []Existing      `json:"existing"`
	Accounts []AccountCheck  `json:"accounts"`
	RDAP     *model.RDAPInfo `json:"rdap,omitempty"`
}

// Normalize wandelt input in Punycode um und prüft, ob er eine
// registrierbare Domain ist.
func (s *Service) Normalize(ctx context.Context, input string) (domainname.Name, error) {
	name, err := domainname.ToASCII(input)
	if err != nil {
		return domainname.Name{}, &ValidationError{Field: "domain", Message: strings.TrimPrefix(err.Error(), domainname.ErrInvalid.Error()+": ")}
	}
	list, err := s.Suffixes.Get(ctx)
	if err != nil {
		return domainname.Name{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := list.Registrable(name); err != nil {
		return domainname.Name{}, &ValidationError{Field: "domain", Message: err.Error()}
	}
	return name, nil
}

// Lookup prüft input, fragt alle Registrar-Konten und RDAP ab
// und meldet, ob die Domain schon im Bestand steht.
func (s *Service) Lookup(ctx context.Context, input string) (LookupResult, error) {
	name, err := s.Normalize(ctx, input)
	if err != nil {
		return LookupResult{}, err
	}
	ds, err := s.Repo.Load(ctx)
	if err != nil {
		return LookupResult{}, err
	}
	res := LookupResult{Domain: name.ASCII, Unicode: name.Unicode, Existing: existing(ds, name.ASCII)}

	var wg sync.WaitGroup
	wg.Go(func() { res.Accounts = s.checkAccounts(ctx, name.ASCII) })
	if s.Enricher != nil {
		wg.Go(func() { res.RDAP = s.Enricher.Enrich(ctx, model.Domain{Name: name.ASCII}) })
	}
	wg.Wait()

	managed := 0
	for _, a := range res.Accounts {
		if a.Managed {
			managed++
		}
	}
	// Nachschlagen ändert nichts und folgt deshalb der Logstufe
	s.emit(ctx, audit.Event{Time: s.now(), Action: "domain.lookup", Outcome: audit.OutcomeSuccess, Routine: true,
		Detail: map[string]any{"domain": name.ASCII, "accounts": len(res.Accounts), "managed": managed}})
	return res, nil
}

// checkAccounts fragt alle Konten gleichzeitig ab; jedes hat einen eigenen
// Client und Ratenbegrenzer.
func (s *Service) checkAccounts(ctx context.Context, name string) []AccountCheck {
	timeout := s.AccountTimeout
	if timeout <= 0 {
		timeout = DefaultAccountTimeout
	}
	var accounts []model.RegistrarAccount
	for _, a := range s.accounts() {
		if registrar.HasAPI(a) {
			accounts = append(accounts, a)
		}
	}
	checks := make([]AccountCheck, len(accounts))
	var wg sync.WaitGroup
	for i, account := range accounts {
		checks[i] = AccountCheck{ID: account.ID, Label: account.Name(), Adapter: account.Adapter}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			managed, err := s.manages(ctx, account, name)
			checks[i].Managed = managed
			if err != nil {
				checks[i].Error = shortError(err)
			}
		})
	}
	wg.Wait()
	return checks
}

func (s *Service) manages(ctx context.Context, account model.RegistrarAccount, name string) (bool, error) {
	reader, err := s.Registry.New(ctx, account, s.Deps)
	if err != nil {
		return false, err
	}
	domains, err := reader.ListDomains(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(domains, func(d model.Domain) bool { return d.Name == name }), nil
}

// Add prüft in, fragt RDAP ab und speichert die Domain. Steht sie schon im
// Bestand, egal aus welcher Quelle, ist das ErrExists.
func (s *Service) Add(ctx context.Context, in Input) (model.Domain, error) {
	name, err := s.Normalize(ctx, in.Domain)
	if err != nil {
		return model.Domain{}, err
	}
	d, err := NewDomain(name.ASCII, in, s.now())
	if err != nil {
		return model.Domain{}, err
	}
	for _, a := range s.accounts() {
		switch {
		case registrar.HasAPI(a) && strings.EqualFold(a.ID, d.Account):
			return model.Domain{}, invalid("account", "%q is a registrar account with API; its domains are added by the sync", d.Account)
		case !registrar.HasAPI(a) && (strings.EqualFold(a.ID, d.Account) || strings.EqualFold(a.Label, d.Account)):
			// Ein Konto ohne API gibt die Schreibweise vor
			d.Account = a.Name()
		}
	}
	if s.Enricher != nil {
		d.RDAP = s.Enricher.Enrich(ctx, d)
	}

	_, err = s.Repo.Update(ctx, func(ds *model.Dataset) error {
		if len(existing(*ds, d.Name)) > 0 {
			return ErrExists
		}
		ds.Domains = append(ds.Domains, d)
		return nil
	})
	outcome, detail := audit.OutcomeSuccess, map[string]any{"domain": d.Name, "account": d.Account}
	if err != nil {
		outcome = audit.OutcomeFailure
		detail["error"] = err.Error()
	}
	s.emit(ctx, audit.Event{Time: s.now(), Action: "domain.add", Outcome: outcome, Detail: detail})
	if err != nil {
		return model.Domain{}, err
	}
	return d, nil
}

func (s *Service) accounts() []model.RegistrarAccount {
	if s.Accounts == nil {
		return nil
	}
	return s.Accounts.List()
}

func existing(ds model.Dataset, name string) []Existing {
	out := []Existing{}
	for _, d := range ds.Domains {
		if d.Name == name {
			out = append(out, Existing{Account: d.Account, Source: d.Source})
		}
	}
	return out
}

func shortError(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if runes := []rune(s); len(runes) > maxErrorLength {
		s = string(runes[:maxErrorLength]) + "…"
	}
	return s
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) emit(ctx context.Context, e audit.Event) {
	if s.Audit != nil {
		s.Audit.Emit(ctx, e)
	}
}
