package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/render"
)

// SummaryPath ist der Pfad der Kennzahlen für Dashboards.
const SummaryPath = "/api/summary"

// Summary liefert die Kennzahlen und verwaltet den Schlüssel, mit dem ein
// Dashboard sie abfragt; summary.Service erfüllt das.
type Summary interface {
	Summary(ctx context.Context) (render.Summary, error)
	// Key liefert den Schlüssel, "" wenn es noch keinen gibt
	Key(ctx context.Context) (string, error)
	ResetKey(ctx context.Context) (string, error)
	CheckKey(ctx context.Context, key string) (bool, error)
}

// summaryKeyBody ist die Antwort von GET /api/summary/key und
// POST /api/summary/key/reset. Gibt es noch keinen Schlüssel, ist sie {}.
type summaryKeyBody struct {
	Key string `json:"key,omitempty"`
}

// bearerKey liefert den Schlüssel aus "Authorization: Bearer <key>"
// (RFC 6750). ok ist false, wenn der Header fehlt oder ein anderes Schema
// nennt, etwa Basic.
func bearerKey(r *http.Request) (key string, ok bool) {
	scheme, key, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(key), true
}

// summaryHandler beantwortet GET /api/summary. Ein Dashboard schickt den
// Schlüssel als Bearer-Token im Header und nicht in der Query, damit er in
// keinem Log eines Proxys und in keiner Fehlermeldung des Dashboards mit
// Adresse steht. Ohne Bearer-Token gilt dieselbe Anmeldung wie für die
// Oberfläche, mit DOMAINHAVEN_AUTH=none also keine.
func summaryHandler(s Summary, auth Authenticator, guard *signInGuard, log *slog.Logger) http.Handler {
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sum, err := s.Summary(r.Context())
		if err != nil {
			log.Error("build summary", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the summary could not be built; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, sum)
	})
	withAuth := requireAuth(auth, guard, serve)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := bearerKey(r)
		if !ok {
			withAuth.ServeHTTP(w, r)
			return
		}
		valid, err := s.CheckKey(r.Context(), key)
		if err != nil {
			log.Error("check summary key", "err", logsafe.Err(err))
		}
		// Ohne Anmeldung (DOMAINHAVEN_AUTH=none) ist die Route offen, auch
		// mit einem falschen Schlüssel, wie der Kalender-Feed. Basic-Auth-
		// Zugangsdaten kann die Anfrage neben dem Bearer-Token nicht tragen.
		if valid || auth.Authenticate(r) {
			serve.ServeHTTP(w, r)
			return
		}
		// Weder Schlüssel noch Wert ins Log, nur dass ein falscher kam
		guard.keys.add(clientArgs(r,
			"hint", "the summary key was renewed or is wrong; copy the current key from // dashboard widget on the stats page")...)
		w.Header().Set("WWW-Authenticate", `Bearer realm="DomainHaven", error="invalid_token"`)
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "the summary key is not valid"})
	})
}

// getSummaryKey beantwortet GET /api/summary/key. Ein GET legt nichts an:
// ohne Schlüssel ist die Antwort {}, und erst POST /api/summary/key/reset
// erzeugt einen.
func getSummaryKey(s Summary, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, err := s.Key(r.Context())
		if err != nil {
			log.Error("summary key", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the summary key could not be read; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, summaryKeyBody{Key: key})
	})
}

// resetSummaryKey beantwortet POST /api/summary/key/reset: ein neuer
// Schlüssel, der alte gilt nicht mehr. Der Body ist ein leeres JSON-Objekt.
func resetSummaryKey(s Summary, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		key, err := s.ResetKey(r.Context())
		if err != nil {
			log.Error("renew summary key", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the summary key could not be renewed; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, summaryKeyBody{Key: key})
	})
}
