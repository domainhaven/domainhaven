package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/secret"
)

// Credentials sind die Zugangsdaten für HTTP Basic Auth.
type Credentials struct {
	User     string
	Password secret.Value
}

// ErrNoCredentials verhindert, dass der Server ohne Anmeldung startet.
var ErrNoCredentials = errors.New("basic auth user and password must be set")

// Authenticator prüft, ob eine Anfrage angemeldet ist.
type Authenticator interface {
	Authenticate(r *http.Request) bool
}

// BasicAuth prüft Benutzer und Passwort in konstanter Zeit.
//
// Verglichen werden HMAC-SHA-256-Werte mit einem Schlüssel, den jeder
// Prozess beim Start zufällig erzeugt. Sie dienen nur dem Vergleich und
// liegen nur im Speicher; ohne den Schlüssel lassen sie sich auch nicht
// mit vorberechneten Tabellen zurückrechnen.
type BasicAuth struct {
	key         []byte
	userMAC     []byte
	passwordMAC []byte
}

// macKeySize ist die Länge des HMAC-Schlüssels, so lang wie der Block von SHA-256.
const macKeySize = sha256.BlockSize

// NewBasicAuth verlangt Benutzer und Passwort; leere Werte sind ein Fehler.
func NewBasicAuth(c Credentials) (*BasicAuth, error) {
	if c.User == "" || c.Password.IsZero() {
		return nil, ErrNoCredentials
	}
	key := make([]byte, macKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	b := &BasicAuth{key: key}
	b.userMAC = b.mac(c.User)
	b.passwordMAC = b.mac(c.Password.Reveal())
	return b, nil
}

// Authenticate implementiert Authenticator. Durch die HMAC-Werte sind beide
// Vergleiche gleich lang, und beide werden immer ausgeführt, damit die
// Laufzeit nicht verrät, ob schon der Benutzername falsch war.
func (b *BasicAuth) Authenticate(r *http.Request) bool {
	user, password, ok := r.BasicAuth()
	userOK := subtle.ConstantTimeCompare(b.mac(user), b.userMAC)
	passwordOK := subtle.ConstantTimeCompare(b.mac(password), b.passwordMAC)
	return ok && userOK&passwordOK == 1
}

// mac ist HMAC-SHA-256 von s mit dem Schlüssel dieses Prozesses.
func (b *BasicAuth) mac(s string) []byte {
	m := hmac.New(sha256.New, b.key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

// NoAuth lässt jede Anfrage durch (DOMAINHAVEN_AUTH=none). Alle anderen
// Schutzmaßnahmen des Handlers bleiben, auch die gegen fremde Ursprünge.
type NoAuth struct{}

// Authenticate implementiert Authenticator.
func (NoAuth) Authenticate(*http.Request) bool { return true }

// requireAuth lässt nur angemeldete Anfragen zu next durch. Zugangsdaten
// werden nur geprüft, wenn guard einen Platz frei hat, sonst ist die Antwort
// 429; falsche bekommen ihre Antwort erst nach der Wartezeit von guard. Eine
// Anfrage ohne Zugangsdaten bekommt 401 sofort.
func requireAuth(auth Authenticator, guard *signInGuard, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch guard.check(auth, r) {
		case signedIn:
			next.ServeHTTP(w, r)
			return
		case signInRefused:
			guard.tooMany(w, r)
			return
		case signInFailed:
			// Den Benutzernamen nicht loggen: dort landen manchmal versehentlich Passwörter
			guard.failed.add(clientArgs(r, "path", logsafe.String(r.URL.Path))...)
		case noCredentials:
			// Der Browser fragt nach der Antwort unten nach den Zugangsdaten
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="DomainHaven", charset="UTF-8"`)
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
	})
}
