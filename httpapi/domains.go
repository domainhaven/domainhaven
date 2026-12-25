package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar/manual"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// MaxBodyBytes begrenzt den Body der POST-Routen für Domains.
const MaxBodyBytes = 8 << 10

// Domains ist die Live-Abfrage und das Hinzufügen manueller Domains;
// manual.Service erfüllt das.
type Domains interface {
	Lookup(ctx context.Context, input string) (manual.LookupResult, error)
	Add(ctx context.Context, in manual.Input) (model.Domain, error)
}

type errorBody struct {
	Error string `json:"error"`
	Field string `json:"field,omitempty"`
}

// lookupDomain beantwortet POST /api/domains/lookup. Nichts wird gespeichert.
func lookupDomain(d Domains, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Domain string `json:"domain"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		res, err := d.Lookup(r.Context(), req.Domain)
		if err != nil {
			writeDomainError(w, r, log, "lookup domain", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// addDomain beantwortet POST /api/domains: speichert eine manuelle Domain
// und erzeugt die Seiten neu.
func addDomain(d Domains, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in manual.Input
		if !decodeJSON(w, r, &in) {
			return
		}
		saved, err := d.Add(r.Context(), in)
		if err != nil {
			writeDomainError(w, r, log, "add domain", err)
			return
		}
		writeJSON(w, http.StatusCreated, saved)
	})
}

// Archiver archiviert Domains in DomainHaven und stellt sie wieder her;
// dhsync.Archiver erfüllt das.
type Archiver interface {
	SetArchived(ctx context.Context, name string, archived bool) (dhsync.ArchiveResult, error)
}

// archiveDomain beantwortet POST /api/domains/{name}/archive und
// /restore. name ist Punycode wie im Seitennamen der Detailseite. Der Body
// ist ein leeres JSON-Objekt, damit dieselbe CSRF-Regel gilt wie bei den
// anderen POST-Routen.
func archiveDomain(a Archiver, archived bool, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		res, err := a.SetArchived(r.Context(), r.PathValue("name"), archived)
		switch {
		case errors.Is(err, dhsync.ErrDomainNotFound):
			writeJSON(w, http.StatusNotFound, errorBody{Error: "this domain is not in DomainHaven"})
		case err != nil:
			log.Error("archive domain", "archived", archived, "err", err)
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, http.StatusText(http.StatusInternalServerError), err)})
		default:
			writeJSON(w, http.StatusOK, res)
		}
	})
}

// AccountDomains entfernt die Domains eines Kontos, das nicht mehr
// konfiguriert ist; dhsync.Archiver erfüllt das.
type AccountDomains interface {
	RemoveAccountDomains(ctx context.Context, id string) (dhsync.AccountDomainsResult, error)
}

// removeAccountDomains beantwortet POST /api/accounts/{id}/domains/remove.
// Der Body ist ein leeres JSON-Objekt wie beim Archivieren.
func removeAccountDomains(a AccountDomains, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		res, err := a.RemoveAccountDomains(r.Context(), r.PathValue("id"))
		switch {
		case errors.Is(err, dhsync.ErrAccountNotFound):
			writeJSON(w, http.StatusNotFound, errorBody{Error: "DomainHaven has no domains of this account"})
		case errors.Is(err, dhsync.ErrAccountConfigured):
			writeJSON(w, http.StatusConflict, errorBody{Error: "this account is still configured; remove the account first"})
		case err != nil:
			log.Error("remove account domains", "err", err)
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, http.StatusText(http.StatusInternalServerError), err)})
		default:
			writeJSON(w, http.StatusOK, res)
		}
	})
}

// decodeJSON verlangt Content-Type application/json. Ein HTML-Formular einer
// fremden Seite kann diesen Typ nicht senden, und fetch von dort bräuchte
// einen CORS-Preflight, den der Server nie erlaubt. Zusammen mit
// CrossOriginProtection schützt das vor CSRF.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, errorBody{Error: "the request body must be JSON (Content-Type: application/json)"})
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	err = dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("more than one JSON value")
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "the request body is too large"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the request body is not valid JSON for this endpoint"})
		return false
	}
	return true
}

// writeDomainError zeigt Prüffehler dem Benutzer, alles andere nur im Log
// (in dev auch in der Antwort, siehe internalMessage).
func writeDomainError(w http.ResponseWriter, r *http.Request, log *slog.Logger, action string, err error) {
	var verr *manual.ValidationError
	switch {
	case errors.As(err, &verr):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: verr.Message, Field: verr.Field})
	case errors.Is(err, manual.ErrExists):
		writeJSON(w, http.StatusConflict, errorBody{Error: "this domain is already in DomainHaven", Field: "domain"})
	case errors.Is(err, manual.ErrLimit):
		writeJSON(w, http.StatusConflict, errorBody{Error: fmt.Sprintf("DomainHaven holds at most %d manually added domains, archived ones included", manual.MaxManualDomains)})
	case errors.Is(err, manual.ErrUnavailable):
		log.Warn(action, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the public suffix list could not be loaded yet; try again later"})
	default:
		log.Error(action, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, http.StatusText(http.StatusInternalServerError), err)})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
