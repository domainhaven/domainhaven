package registrar

import (
	"slices"
	"strings"
	"sync"

	"github.com/domainhaven/domainhaven/model"
)

// AdapterManual ist der Adapter für Konten ohne API, etwa bei Hetzner. Solche
// Konten werden nicht synchronisiert; ihre Domains werden von Hand eingetragen.
const AdapterManual = "manual"

// HasAPI meldet, ob DomainHaven die Domains des Kontos über eine API liest.
func HasAPI(a model.RegistrarAccount) bool { return a.Adapter != AdapterManual }

// SecretSpec beschreibt ein Secret, das ein Adapter erwartet.
type SecretSpec struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// Spec beschreibt einen Adapter für die Oberfläche: Name, Endpunkte und
// Secrets. Werte stehen nie darin, nur Namen.
type Spec struct {
	Adapter string `json:"adapter"`
	Label   string `json:"label"`
	// Endpoints sind die erlaubten Werte von "endpoint"; der erste ist der
	// Default und wird als leerer Wert gespeichert.
	Endpoints []string     `json:"endpoints"`
	Secrets   []SecretSpec `json:"secrets"`
}

// ManualSpec ist der Adapter für Konten ohne API.
var ManualSpec = Spec{Adapter: AdapterManual, Label: "No API (manual)", Endpoints: []string{""}, Secrets: []SecretSpec{}}

// Secret liefert die Beschreibung des Secrets name.
func (s Spec) Secret(name string) (SecretSpec, bool) {
	i := slices.IndexFunc(s.Secrets, func(x SecretSpec) bool { return x.Name == name })
	if i < 0 {
		return SecretSpec{}, false
	}
	return s.Secrets[i], true
}

// Specs liefert die Secrets für das Formular, Pflicht vor optional.
func (c Credentials) Specs() []SecretSpec {
	out := make([]SecretSpec, 0, len(c.Required)+len(c.Optional))
	for _, name := range c.Required {
		out = append(out, SecretSpec{Name: name, Required: true})
	}
	for _, name := range c.Optional {
		out = append(out, SecretSpec{Name: name})
	}
	return out
}

// DefaultRef ist der vorgeschlagene Name der Umgebungsvariablen für ein
// Secret, z. B. DOMAINHAVEN_INWX_MAIN_USER für das Konto "inwx-main". Ein
// Präfix aus dem Adapternamen in der ID wird nicht wiederholt. Es ist die
// Umkehrung von Detect: Die Erkennung macht aus diesen Namen wieder
// dieselbe ID, für die ID "inwx" also aus DOMAINHAVEN_INWX_USER.
func DefaultRef(adapter, accountID, secretName string) string {
	prefix := "DOMAINHAVEN_" + adapter + "_"
	if accountID != adapter {
		id := strings.TrimPrefix(accountID, adapter+"-")
		if id == "" {
			id = "main"
		}
		prefix += strings.ReplaceAll(id, "-", "_") + "_"
	}
	return strings.ToUpper(prefix + secretName)
}

// AccountLister liefert die aktuell konfigurierten Konten.
type AccountLister interface {
	List() []model.RegistrarAccount
}

// StaticAccounts ist eine feste Liste von Konten.
type StaticAccounts []model.RegistrarAccount

// List implementiert AccountLister.
func (s StaticAccounts) List() []model.RegistrarAccount { return slices.Clone(s) }

// AccountSet ist eine Liste von Konten, die sich zur Laufzeit ersetzen
// lässt, etwa nach dem Speichern in der Oberfläche. Sync und Live-Abfrage
// lesen sie gleichzeitig; deshalb ist sie gesperrt.
type AccountSet struct {
	mu       sync.RWMutex
	accounts []model.RegistrarAccount
}

// NewAccountSet liefert eine Liste mit accounts.
func NewAccountSet(accounts []model.RegistrarAccount) *AccountSet {
	return &AccountSet{accounts: slices.Clone(accounts)}
}

// List implementiert AccountLister.
func (s *AccountSet) List() []model.RegistrarAccount {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.accounts)
}

// Set ersetzt die Konten.
func (s *AccountSet) Set(accounts []model.RegistrarAccount) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts = slices.Clone(accounts)
}
