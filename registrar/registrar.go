// Package registrar definiert die Schnittstelle zu Registraren und die
// Registry der Adapter. Die Schnittstelle listet Domains und ruft ihre
// Details ab.
package registrar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

// Reader liest die Domains eines Registrar-Kontos.
type Reader interface {
	// ListDomains liefert alle Domains des Kontos mit Ablaufdatum,
	// Sperrstatus, Auto-Renew, Status und Registrierungsdatum, soweit die API
	// sie kennt. Namen sind Punycode in Kleinbuchstaben.
	//
	// Die Zeit für ein Konto ist begrenzt (WithTimeLimit). Wer jede Domain
	// einzeln abfragt, kündigt die Anfragen mit ExpectRequests an.
	ListDomains(ctx context.Context) ([]model.Domain, error)
}

// Deps sind die Abhängigkeiten, die ein Adapter beim Erzeugen bekommt.
type Deps struct {
	Secrets secret.Backend
	HTTP    *HTTP
	Logger  *slog.Logger
	Now     func() time.Time
	// PricesWithVAT fragt Preise mit Mehrwertsteuer ab, wo die API das
	// unterscheidet (prices_with_vat in config.json oder DOMAINHAVEN_PRICES_WITH_VAT).
	PricesWithVAT bool
}

// Factory erzeugt einen Reader für ein Konto. Sie prüft die Einstellungen
// des Kontos und löst dessen Secret-Referenzen auf.
type Factory func(ctx context.Context, account model.RegistrarAccount, deps Deps) (Reader, error)

// ErrUnknownAdapter meldet einen Adapternamen, der nicht registriert ist.
var ErrUnknownAdapter = errors.New("unknown registrar adapter")

// Registry ordnet Adapternamen aus config.json ihre Factory zu. Sie ist kein
// globaler Zustand, sondern wird in cmd/domainhaven/ gebaut.
type Registry struct {
	factories   map[string]Factory
	credentials map[string]Credentials
}

// Credentials sind die Namen der Secrets eines Adapters: Required braucht
// er immer, Optional versteht er zusätzlich. Die Factory prüft ein Konto
// gegen diese Listen; die Erkennung aus der Umgebung (Detect) baut aus ihnen
// die Namen der Variablen.
type Credentials struct {
	Required []string
	Optional []string
}

// NewRegistry liefert eine leere Registry.
func NewRegistry() *Registry {
	return &Registry{factories: map[string]Factory{}, credentials: map[string]Credentials{}}
}

// SetCredentials hinterlegt die Secrets eines registrierten Adapters. Nur
// Adapter mit Credentials werden in der Umgebung erkannt.
func (r *Registry) SetCredentials(name string, c Credentials) error {
	if !r.Has(name) {
		return fmt.Errorf("registrar: credentials for unregistered adapter %q", name)
	}
	if len(c.Required) == 0 {
		return fmt.Errorf("registrar: adapter %q needs at least one required secret", name)
	}
	r.credentials[name] = c
	return nil
}

// Secrets löst die Secret-Referenzen eines Kontos gegen c auf, wie die
// gleichnamige Funktion des Pakets.
func (c Credentials) Secrets(ctx context.Context, backend secret.Backend, account model.RegistrarAccount) (map[string]secret.Value, error) {
	return Secrets(ctx, backend, account, c.Required, c.Optional)
}

// Register fügt einen Adapter hinzu. Doppelte oder leere Namen sind ein Fehler.
func (r *Registry) Register(name string, f Factory) error {
	if name == "" || f == nil {
		return errors.New("registrar: adapter name and factory are required")
	}
	if _, ok := r.factories[name]; ok {
		return fmt.Errorf("registrar: adapter %q registered twice", name)
	}
	r.factories[name] = f
	return nil
}

// Has meldet, ob ein Adapter dieses Namens registriert ist.
func (r *Registry) Has(name string) bool {
	_, ok := r.factories[name]
	return ok
}

// Names liefert die registrierten Adapternamen, sortiert.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.factories))
	for name := range r.factories {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// New erzeugt den Reader für account über die Factory seines Adapters.
func (r *Registry) New(ctx context.Context, account model.RegistrarAccount, deps Deps) (Reader, error) {
	f, ok := r.factories[account.Adapter]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrUnknownAdapter, account.Adapter)
	}
	return f(ctx, account, deps)
}

// CheckAccounts prüft, ob es für jedes Konto einen Adapter gibt, damit ein
// Tippfehler schon beim Start auffällt und nicht erst beim ersten Sync.
// Konten ohne API (AdapterManual) brauchen keinen.
func (r *Registry) CheckAccounts(accounts []model.RegistrarAccount) error {
	var errs []error
	for _, a := range accounts {
		if HasAPI(a) && !r.Has(a.Adapter) {
			errs = append(errs, fmt.Errorf("account %q: %w %q (known: %v)", a.ID, ErrUnknownAdapter, a.Adapter, r.Names()))
		}
	}
	return errors.Join(errs...)
}

// Secrets löst die Secret-Referenzen eines Kontos auf. required müssen in
// der Konfiguration stehen, optional dürfen fehlen. Andere Namen sind ein
// Fehler, damit Tippfehler auffallen. Alle Fehler werden gemeinsam gemeldet.
func Secrets(ctx context.Context, backend secret.Backend, account model.RegistrarAccount, required, optional []string) (map[string]secret.Value, error) {
	var errs []error
	values := make(map[string]secret.Value, len(account.Secrets))
	for name := range account.Secrets {
		if !slices.Contains(required, name) && !slices.Contains(optional, name) {
			errs = append(errs, fmt.Errorf("secret %q is not used by adapter %q", name, account.Adapter))
		}
	}
	for _, name := range append(slices.Clone(required), optional...) {
		ref, ok := account.Secrets[name]
		if !ok {
			if slices.Contains(required, name) {
				errs = append(errs, fmt.Errorf("secret %q is missing in the account configuration", name))
			}
			continue
		}
		v, err := backend.Lookup(ctx, ref)
		if err != nil {
			errs = append(errs, fmt.Errorf("secret %q: %w", name, err))
			continue
		}
		values[name] = v
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return values, nil
}
