package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/domainhaven/domainhaven/accounts"
	"github.com/domainhaven/domainhaven/config"
)

// Accounts verwaltet die Registrar-Konten in config.json; accounts.Service
// erfüllt das. Es schreibt nur die lokale Datei, nie bei einem Registrar.
type Accounts interface {
	List(ctx context.Context) accounts.Overview
	Create(ctx context.Context, in accounts.Input) (accounts.Result, error)
	Update(ctx context.Context, id string, in accounts.Input) (accounts.Result, error)
	Remove(ctx context.Context, id string) (accounts.Result, error)
}

type fieldError struct {
	Field string `json:"field"`
	Error string `json:"error"`
}

type accountErrorBody struct {
	Error  string       `json:"error"`
	Field  string       `json:"field,omitempty"`
	Fields []fieldError `json:"fields,omitempty"`
}

// listAccounts beantwortet GET /api/accounts: Konten mit den Namen der
// Variablen und ob sie gesetzt sind, nie mit Werten.
func listAccounts(a Accounts, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveJSON(w, r, log, a.List(r.Context()))
	})
}

// createAccount beantwortet POST /api/accounts.
func createAccount(a Accounts, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in accounts.Input
		if !decodeJSON(w, r, &in) {
			return
		}
		res, err := a.Create(r.Context(), in)
		if err != nil {
			writeAccountError(w, r, log, "add account", err)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	})
}

// updateAccount beantwortet POST /api/accounts/{id}.
func updateAccount(a Accounts, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in accounts.Input
		if !decodeJSON(w, r, &in) {
			return
		}
		res, err := a.Update(r.Context(), r.PathValue("id"), in)
		if err != nil {
			writeAccountError(w, r, log, "update account", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// removeAccount beantwortet POST /api/accounts/{id}/delete. Auch hier ist
// der Body JSON (ein leeres Objekt), damit dieselbe CSRF-Regel gilt wie
// bei den anderen POST-Routen.
func removeAccount(a Accounts, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		res, err := a.Remove(r.Context(), r.PathValue("id"))
		if err != nil {
			writeAccountError(w, r, log, "remove account", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// writeAccountError zeigt Prüffehler dem Benutzer, alles andere nur im Log
// (in dev auch in der Antwort, siehe internalMessage).
func writeAccountError(w http.ResponseWriter, r *http.Request, log *slog.Logger, action string, err error) {
	if verrs := accounts.ValidationErrors(err); len(verrs) > 0 {
		body := accountErrorBody{Error: verrs[0].Message, Field: verrs[0].Field}
		for _, v := range verrs {
			body.Fields = append(body.Fields, fieldError{Field: v.Field, Error: v.Message})
		}
		writeJSON(w, http.StatusBadRequest, body)
		return
	}
	switch {
	case errors.Is(err, accounts.ErrExists):
		writeJSON(w, http.StatusConflict, accountErrorBody{Error: "an account with this id already exists", Field: "id"})
	case errors.Is(err, accounts.ErrNotFound):
		writeJSON(w, http.StatusNotFound, accountErrorBody{Error: "this account is not in config.json"})
	case errors.Is(err, config.ErrFile):
		// Der Grund steht im Log; die Datei bleibt, wie sie ist
		log.Warn(action, "err", err)
		writeJSON(w, http.StatusConflict, accountErrorBody{Error: "config.json in the data directory cannot be read; fix or remove it by hand, the log has the reason"})
	default:
		log.Error(action, "err", err)
		writeJSON(w, http.StatusInternalServerError, accountErrorBody{Error: internalMessage(r, http.StatusText(http.StatusInternalServerError), err)})
	}
}
