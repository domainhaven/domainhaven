package manual

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/domainname"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// MaxManualDomains ist die Zahl der von Hand eingetragenen Domains, die der
// Bestand höchstens hält. Jede wird bei jedem Sync über RDAP abgefragt und
// steht auf allen Seiten; die Grenze hält Speicher, Platte und die Zahl der
// Abfragen klein. Domains von Registrar-Konten zählen nicht mit.
const MaxManualDomains = 1000

// Fehler des Dienstes.
var (
	// ErrExists meldet eine Domain, die schon im Bestand steht.
	ErrExists = errors.New("domain already exists")
	// ErrUnavailable meldet, dass die Public Suffix List noch nicht geladen
	// werden konnte.
	ErrUnavailable = errors.New("public suffix list not available")
	// ErrLimit meldet, dass der Bestand schon MaxManualDomains von Hand
	// eingetragene Domains hält.
	ErrLimit = errors.New("too many manual domains")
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
	Repo     *dhsync.Repo
	Audit    audit.Emitter
	Now      func() time.Time
}

// Existing beschreibt einen vorhandenen Datensatz derselben Domain.
type Existing struct {
	Account string       `json:"account,omitempty"`
	Source  model.Source `json:"source"`
}

// AccountCheck sagt, ob ein Registrar-Konto die Domain verwaltet, nach
// seinen Domains aus dem letzten erfolgreichen Sync (SyncedAt).
type AccountCheck struct {
	ID       string     `json:"id"`
	Label    string     `json:"label"`
	Adapter  string     `json:"adapter"`
	Managed  bool       `json:"managed"`
	SyncedAt *time.Time `json:"synced_at,omitempty"`
	Error    string     `json:"error,omitempty"`
}

// LookupResult ist die Antwort des Nachschlagens. Sie wird nicht gespeichert.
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

// Lookup prüft input, fragt RDAP ab und meldet, ob die Domain schon im
// Bestand steht und welches Registrar-Konto sie verwaltet. Das Konto
// beantwortet der gespeicherte Bestand aus dem letzten Sync; Registrare
// werden dafür nicht gefragt.
func (s *Service) Lookup(ctx context.Context, input string) (LookupResult, error) {
	name, err := s.Normalize(ctx, input)
	if err != nil {
		return LookupResult{}, err
	}
	ds, err := s.Repo.Load(ctx)
	if err != nil {
		return LookupResult{}, err
	}
	res := LookupResult{Domain: name.ASCII, Unicode: name.Unicode, Existing: existing(ds, name.ASCII),
		Accounts: s.checkAccounts(ds, name.ASCII)}
	if s.Enricher != nil {
		res.RDAP = s.Enricher.Enrich(ctx, model.Domain{Name: name.ASCII})
	}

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

// checkAccounts meldet für jedes Konto mit API, ob seine Domains aus dem
// letzten erfolgreichen Sync name enthalten. Ein Konto ohne erfolgreichen
// Sync bekommt einen Fehler statt einer Antwort.
func (s *Service) checkAccounts(ds model.Dataset, name string) []AccountCheck {
	status := make(map[string]model.AccountStatus, len(ds.Accounts))
	for _, st := range ds.Accounts {
		status[st.ID] = st
	}
	checks := []AccountCheck{}
	for _, account := range s.accounts() {
		if !registrar.HasAPI(account) {
			continue
		}
		c := AccountCheck{ID: account.ID, Label: account.Name(), Adapter: account.Adapter}
		st, ok := status[account.ID]
		switch {
		case !ok || st.LastSuccess == nil && st.Error == "":
			c.Error = "not synced yet"
		case st.LastSuccess == nil:
			c.Error = "not synced yet: " + st.Error
		default:
			c.SyncedAt = st.LastSuccess
			c.Managed = slices.ContainsFunc(ds.Domains, func(d model.Domain) bool {
				return d.Name == name && d.Source == model.SourceRegistrar && d.Account == account.ID
			})
		}
		checks = append(checks, c)
	}
	return checks
}

// Add prüft in, fragt RDAP ab und speichert die Domain. Steht sie schon im
// Bestand, egal aus welcher Quelle, ist das ErrExists; hält der Bestand
// schon MaxManualDomains von Hand eingetragene Domains, ErrLimit.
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
	// Vorab prüfen, damit ein voller Bestand RDAP nicht fragt; maßgeblich
	// ist die Prüfung unter der Sperre von Repo.Update
	ds, err := s.Repo.Load(ctx)
	if err != nil {
		return model.Domain{}, err
	}
	if err := checkRoom(ds); err != nil {
		return model.Domain{}, err
	}
	if s.Enricher != nil {
		d.RDAP = s.Enricher.Enrich(ctx, d)
	}

	_, err = s.Repo.Update(ctx, func(ds *model.Dataset) error {
		if len(existing(*ds, d.Name)) > 0 {
			return ErrExists
		}
		if err := checkRoom(*ds); err != nil {
			return err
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

// checkRoom meldet ErrLimit, wenn ds schon MaxManualDomains von Hand
// eingetragene Domains hält.
func checkRoom(ds model.Dataset) error {
	n := 0
	for _, d := range ds.Domains {
		if d.Source == model.SourceManual {
			n++
		}
	}
	if n >= MaxManualDomains {
		return ErrLimit
	}
	return nil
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
