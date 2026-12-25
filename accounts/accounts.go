// Package accounts legt Registrar-Konten aus der Oberfläche an, ändert und
// entfernt sie. Es schreibt nur die lokale config.json im Datenverzeichnis,
// nie etwas bei einem Registrar. Secrets sind Namen von Umgebungsvariablen;
// Werte nimmt das Paket nicht an und gibt sie nicht heraus, es meldet nur,
// ob eine Variable gesetzt ist.
package accounts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// Fehler des Dienstes.
var (
	// ErrExists meldet eine Konto-ID, die schon vergeben ist.
	ErrExists = errors.New("account already exists")
	// ErrNotFound meldet eine Konto-ID, die nicht in config.json steht.
	ErrNotFound = errors.New("account not found")
)

// ValidationError ist eine ungültige Eingabe in einem Feld des Formulars.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, format string, args ...any) *ValidationError {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// SyncTrigger startet einen Sync im Hintergrund, etwa der Scheduler.
type SyncTrigger interface {
	Trigger() error
}

// Sync-Zustand nach dem Speichern.
const (
	SyncStarted = "started" // ein Sync mit den neuen Konten läuft
	SyncRunning = "running" // ein Sync lief schon; die Änderung gilt ab dem nächsten
	SyncOff     = "off"     // ohne Scheduler (serve -no-sync)
	SyncFailed  = "failed"
)

// Service verwaltet die Konten in config.json.
type Service struct {
	DataDir  string
	ReadFile func(string) ([]byte, error)
	// Getenv prüft nur, ob eine Variable gesetzt ist; der Wert verlässt das Paket nie
	Getenv func(string) string
	// Specs sind die Adapter, die das Formular anbietet, mit registrar.ManualSpec
	Specs []registrar.Spec
	// Accounts sind die Konten, mit denen Sync und Live-Abfrage arbeiten
	Accounts *registrar.AccountSet
	// Merge ergänzt die Konten aus config.json nach dem Speichern um die
	// erkannten (optional)
	Merge func([]model.RegistrarAccount) []model.RegistrarAccount
	Sync  SyncTrigger // optional
	Audit audit.Emitter
	Now   func() time.Time

	mu sync.Mutex
}

// Input ist ein Konto aus dem Formular. Secrets ordnet dem Namen des
// Secrets den Namen der Umgebungsvariablen zu, nie einen Wert.
type Input struct {
	ID       string            `json:"id"`
	Adapter  string            `json:"adapter"`
	Label    string            `json:"label"`
	Endpoint string            `json:"endpoint"`
	Secrets  map[string]string `json:"secrets"`
}

// SecretView ist ein Secret eines Kontos: Name, Variable und ob sie gesetzt
// ist, über die Variable oder ihre _FILE-Variante.
type SecretView struct {
	Name     string `json:"name"`
	Ref      string `json:"ref"`
	Required bool   `json:"required"`
	Set      bool   `json:"set"`
}

// AccountView ist ein Konto, wie die Oberfläche es zeigt.
type AccountView struct {
	ID       string `json:"id"`
	Adapter  string `json:"adapter"`
	Label    string `json:"label,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	API      bool   `json:"api"`
	// Origin ist config (aus config.json) oder detected (aus der Umgebung
	// erkannt); erkannte Konten lassen sich in config.json übernehmen
	Origin  string       `json:"origin"`
	Secrets []SecretView `json:"secrets"`
}

// Overview ist die Antwort von GET /api/accounts.
type Overview struct {
	Accounts []AccountView    `json:"accounts"`
	Adapters []registrar.Spec `json:"adapters"`
	// Sync sagt, ob nach dem Speichern ein Sync startet
	Sync bool `json:"sync"`
}

// Result ist die Antwort nach dem Speichern oder Entfernen.
type Result struct {
	Account *AccountView `json:"account,omitempty"`
	Sync    string       `json:"sync"`
}

// List liefert die konfigurierten Konten und die Adapter des Formulars.
func (s *Service) List(_ context.Context) Overview {
	accounts := s.Accounts.List()
	out := Overview{Accounts: make([]AccountView, 0, len(accounts)), Adapters: s.Specs, Sync: s.Sync != nil}
	for _, a := range accounts {
		out.Accounts = append(out.Accounts, s.view(a))
	}
	return out
}

// Create legt ein neues Konto an.
func (s *Service) Create(ctx context.Context, in Input) (Result, error) {
	return s.change(ctx, "account.add", strings.TrimSpace(in.ID), func(accounts []model.RegistrarAccount) ([]model.RegistrarAccount, *model.RegistrarAccount, error) {
		a, err := s.normalize(in, nil)
		if err != nil {
			return nil, nil, err
		}
		if slices.ContainsFunc(accounts, func(x model.RegistrarAccount) bool { return x.ID == a.ID }) {
			return nil, nil, ErrExists
		}
		return append(accounts, a), &a, nil
	})
}

// Update ändert das Konto id. Die ID selbst bleibt, weil die Domains des
// Kontos an ihr hängen.
func (s *Service) Update(ctx context.Context, id string, in Input) (Result, error) {
	return s.change(ctx, "account.update", id, func(accounts []model.RegistrarAccount) ([]model.RegistrarAccount, *model.RegistrarAccount, error) {
		i := slices.IndexFunc(accounts, func(x model.RegistrarAccount) bool { return x.ID == id })
		if i < 0 {
			return nil, nil, ErrNotFound
		}
		if v := strings.TrimSpace(in.ID); v != "" && v != id {
			return nil, nil, invalid("id", "the account id cannot be changed; remove the account and add it again")
		}
		in.ID = id
		a, err := s.normalize(in, &accounts[i])
		if err != nil {
			return nil, nil, err
		}
		accounts[i] = a
		return accounts, &a, nil
	})
}

// Remove entfernt das Konto id. Seine Domains bleiben als "nicht
// konfiguriert" stehen, bis der Benutzer sie entfernt
// (sync.Archiver.RemoveAccountDomains) oder das Konto wieder hinzufügt.
func (s *Service) Remove(ctx context.Context, id string) (Result, error) {
	return s.change(ctx, "account.remove", id, func(accounts []model.RegistrarAccount) ([]model.RegistrarAccount, *model.RegistrarAccount, error) {
		i := slices.IndexFunc(accounts, func(x model.RegistrarAccount) bool { return x.ID == id })
		if i < 0 {
			return nil, nil, ErrNotFound
		}
		return slices.Delete(accounts, i, i+1), nil, nil
	})
}

type mutation func([]model.RegistrarAccount) ([]model.RegistrarAccount, *model.RegistrarAccount, error)

// change schreibt config.json, übernimmt die Konten für Sync und
// Live-Abfrage und startet einen Sync. Nur eine Änderung läuft zur Zeit.
func (s *Service) change(ctx context.Context, action, id string, m mutation) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var changed *model.RegistrarAccount
	accounts, err := config.UpdateAccounts(s.DataDir, s.ReadFile, func(cur []model.RegistrarAccount) ([]model.RegistrarAccount, error) {
		next, a, err := m(cur)
		changed = a
		return next, err
	})
	detail := map[string]any{}
	if changed != nil {
		detail["adapter"] = changed.Adapter
	}
	if err != nil {
		detail["error"] = err.Error()
		s.emit(ctx, audit.Event{Time: s.now(), Action: action, Outcome: audit.OutcomeFailure, Account: id, Detail: detail})
		return Result{}, err
	}
	if s.Merge != nil {
		accounts = s.Merge(accounts)
	}
	s.Accounts.Set(accounts)

	res := Result{Sync: s.trigger()}
	if changed != nil {
		v := s.view(*changed)
		res.Account = &v
	}
	detail["sync"] = res.Sync
	s.emit(ctx, audit.Event{Time: s.now(), Action: action, Outcome: audit.OutcomeSuccess, Account: id, Detail: detail})
	return res, nil
}

func (s *Service) trigger() string {
	if s.Sync == nil {
		return SyncOff
	}
	err := s.Sync.Trigger()
	switch {
	case err == nil:
		return SyncStarted
	case errors.Is(err, dhsync.ErrBusy):
		return SyncRunning
	}
	return SyncFailed
}

// normalize prüft die Eingabe und setzt für leere Pflicht-Secrets den
// vorgeschlagenen Variablennamen ein. prev ist das bisherige Konto beim
// Ändern: Variablen, die schon so in config.json stehen, bleiben erlaubt,
// auch wenn sie nicht mit DOMAINHAVEN_ beginnen.
func (s *Service) normalize(in Input, prev *model.RegistrarAccount) (model.RegistrarAccount, error) {
	var errs []error
	label, labelOK := registrar.CleanLabel(in.Label)
	a := model.RegistrarAccount{
		ID:       strings.TrimSpace(in.ID),
		Adapter:  strings.TrimSpace(in.Adapter),
		Label:    label,
		Endpoint: strings.TrimSpace(in.Endpoint),
	}
	if !model.ValidAccountID(a.ID) {
		errs = append(errs, invalid("id", "use 1 to 63 lowercase letters, digits and dashes, starting with a letter or digit"))
	}
	if !labelOK {
		errs = append(errs, invalid("label", "use at most %d printable characters", registrar.MaxLabelLength))
	}
	spec, ok := s.spec(a.Adapter)
	if !ok {
		errs = append(errs, invalid("adapter", "choose one of %s", strings.Join(s.adapterNames(), ", ")))
		return a, errors.Join(errs...)
	}

	switch {
	case a.Endpoint == "" || (len(spec.Endpoints) > 0 && a.Endpoint == spec.Endpoints[0]):
		// Der Default steht als leerer Wert in config.json
		a.Endpoint = ""
	case !slices.Contains(spec.Endpoints, a.Endpoint):
		errs = append(errs, invalid("endpoint", "choose one of %s", strings.Join(spec.Endpoints, ", ")))
	}

	for _, name := range slices.Sorted(maps.Keys(in.Secrets)) {
		if _, ok := spec.Secret(name); !ok {
			errs = append(errs, invalid("secrets."+name, "adapter %s has no secret %q", spec.Adapter, name))
		}
	}
	for _, sec := range spec.Secrets {
		ref := strings.TrimSpace(in.Secrets[sec.Name])
		if ref == "" {
			if !sec.Required {
				continue
			}
			ref = registrar.DefaultRef(spec.Adapter, a.ID, sec.Name)
		}
		if err := checkRef(ref, prev, a, sec.Name); err != nil {
			errs = append(errs, invalid("secrets."+sec.Name, "%s", err.Error()))
			continue
		}
		if a.Secrets == nil {
			a.Secrets = map[string]string{}
		}
		a.Secrets[sec.Name] = ref
	}
	return a, errors.Join(errs...)
}

// checkRef lässt nur Namen von Umgebungsvariablen zu, die mit dem Präfix
// des Adapters beginnen (DOMAINHAVEN_<ADAPTER>_) und nicht der Instanz
// selbst gehören. So nennt die Oberfläche keine fremden Variablen des
// Containers, und ein Konto bekommt kein Secret eines anderen Registrars,
// das beim Sync an dessen API ginge. Unverändert gespeicherte Namen eines
// Kontos mit demselben Adapter bleiben erlaubt.
func checkRef(ref string, prev *model.RegistrarAccount, a model.RegistrarAccount, name string) error {
	if prev != nil && prev.Adapter == a.Adapter && prev.Secrets[name] == ref {
		return nil
	}
	upper := strings.ToUpper(ref)
	example := registrar.DefaultRef(a.Adapter, a.ID, name)
	prefix := strings.ToUpper(config.EnvPrefix + a.Adapter + "_")
	switch {
	case !strings.HasPrefix(ref, config.EnvPrefix) || !secret.ValidRef(ref):
		return fmt.Errorf("enter the name of an environment variable such as %s, not the secret itself; use capital letters, digits and underscores", example)
	case !strings.HasPrefix(ref, prefix):
		return fmt.Errorf("the variable of a %s account starts with %s, such as %s", a.Adapter, prefix, example)
	case slices.Contains(config.ReservedEnv, strings.TrimSuffix(upper, "_FILE")):
		return fmt.Errorf("%s belongs to DomainHaven itself; choose another name", ref)
	case registrar.IsAccountSetting(upper):
		// Ihr Wert stünde sonst als Label oder Endpunkt in der Oberfläche
		return fmt.Errorf("%s is read as the label or endpoint of an account; choose another name", ref)
	}
	return nil
}

func (s *Service) view(a model.RegistrarAccount) AccountView {
	origin := a.Origin
	if origin == "" {
		origin = model.OriginConfig
	}
	v := AccountView{ID: a.ID, Adapter: a.Adapter, Label: a.Label, Endpoint: a.Endpoint, API: registrar.HasAPI(a), Origin: string(origin), Secrets: []SecretView{}}
	spec, known := s.spec(a.Adapter)
	if known && v.Endpoint == "" && len(spec.Endpoints) > 0 {
		v.Endpoint = spec.Endpoints[0]
	}
	seen := map[string]bool{}
	if known {
		for _, sec := range spec.Secrets {
			seen[sec.Name] = true
			if ref, ok := a.Secrets[sec.Name]; ok {
				v.Secrets = append(v.Secrets, SecretView{Name: sec.Name, Ref: ref, Required: sec.Required, Set: s.isSet(ref)})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.Secrets)) {
		if !seen[name] {
			v.Secrets = append(v.Secrets, SecretView{Name: name, Ref: a.Secrets[name], Set: s.isSet(a.Secrets[name])})
		}
	}
	return v
}

// isSet folgt der Reihenfolge von secret.Env (REF_FILE, dann REF), liest die
// Datei aber nicht und gibt keinen Wert heraus.
func (s *Service) isSet(ref string) bool {
	if s.Getenv == nil || !secret.ValidRef(ref) {
		return false
	}
	return strings.TrimSpace(s.Getenv(ref+"_FILE")) != "" || s.Getenv(ref) != ""
}

func (s *Service) spec(adapter string) (registrar.Spec, bool) {
	i := slices.IndexFunc(s.Specs, func(x registrar.Spec) bool { return x.Adapter == adapter })
	if i < 0 {
		return registrar.Spec{}, false
	}
	return s.Specs[i], true
}

func (s *Service) adapterNames() []string {
	names := make([]string, 0, len(s.Specs))
	for _, x := range s.Specs {
		names = append(names, x.Adapter)
	}
	return names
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

// ValidationErrors liefert alle Prüffehler in err, in der Reihenfolge der Felder.
func ValidationErrors(err error) []*ValidationError {
	var out []*ValidationError
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) { //nolint:errorlint // packt von Hand aus, um alle ValidationErrors zu sammeln; errors.As fände nur den ersten
		case nil:
		case *ValidationError:
			out = append(out, e)
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		}
	}
	walk(err)
	return out
}
