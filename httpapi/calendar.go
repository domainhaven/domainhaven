package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/domainhaven/domainhaven/logsafe"
)

// CalendarPath ist der Pfad des Kalender-Abos.
const CalendarPath = "/calendar.ics"

// calendarTokenParam ist der Query-Parameter mit dem Token. Das Token steht
// in der Query und nicht im Pfad, weil das Zugriffslog nur den Pfad
// schreibt (siehe accessLog).
const calendarTokenParam = "token"

// Calendar liefert den Feed und verwaltet das Token des Links;
// calendar.Service erfüllt das.
type Calendar interface {
	Feed(ctx context.Context) ([]byte, error)
	// Token liefert das Token des Links, "" wenn es noch keines gibt
	Token(ctx context.Context) (string, error)
	ResetToken(ctx context.Context) (string, error)
	CheckToken(ctx context.Context, token string) (bool, error)
}

// calendarLink ist die Antwort von GET /api/calendar: der Link relativ zur
// Oberfläche, damit er auch hinter einem Reverse Proxy mit Pfad stimmt.
// Ohne Token ist sie {}.
type calendarLink struct {
	Path string `json:"path,omitempty"`
}

func linkFor(token string) calendarLink {
	if token == "" {
		return calendarLink{}
	}
	return calendarLink{Path: CalendarPath[1:] + "?" + url.Values{calendarTokenParam: {token}}.Encode()}
}

// calendarFeed beantwortet GET /calendar.ics. Kalender-Apps können mit
// Basic Auth schlecht umgehen; deshalb genügt das Token aus dem Link. Ohne
// Token gilt dieselbe Anmeldung wie für die Oberfläche, mit
// DOMAINHAVEN_AUTH=none also keine. Für Zugangsdaten gelten hier dieselben
// Plätze und dieselbe Wartezeit wie überall (guard).
func calendarFeed(c Calendar, auth Authenticator, guard *signInGuard, log *slog.Logger) http.Handler {
	feed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := c.Feed(r.Context())
		if err != nil {
			log.Error("build calendar", "err", logsafe.Err(err))
			http.Error(w, internalMessage(r, http.StatusText(http.StatusInternalServerError), err), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Disposition", `inline; filename="domainhaven.ics"`)
		// Der Link enthält das Token; kein Cache soll die Antwort aufheben.
		// Kalender-Apps, die ihre Kopie des Feeds behalten, fragen mit dem
		// ETag nach und bekommen 304.
		newContent("text/calendar; charset=utf-8", body).serve(w, r, cacheNever)
	})
	withAuth := requireAuth(auth, guard, feed)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get(calendarTokenParam)
		if token == "" {
			withAuth.ServeHTTP(w, r)
			return
		}
		ok, err := c.CheckToken(r.Context(), token)
		if err != nil {
			log.Error("check calendar token", "err", logsafe.Err(err))
		}
		if ok {
			feed.ServeHTTP(w, r)
			return
		}
		// Das Token ist falsch; dann zählt die Anmeldung
		switch guard.check(auth, r) {
		case signedIn:
			feed.ServeHTTP(w, r)
			return
		case signInRefused:
			guard.tooMany(w, r)
			return
		case signInFailed, noCredentials:
		}
		// Weder Token noch Wert ins Log, nur dass ein falsches kam. Ohne
		// WWW-Authenticate, damit die Kalender-App nicht nach einem
		// Passwort fragt, wo der Link selbst falsch ist.
		guard.tokens.add(clientArgs(r,
			"hint", "the calendar link was renewed; subscribe again with the link from the by-expiry list")...)
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	})
}

// getCalendarLink beantwortet GET /api/calendar. Ein GET legt nichts an:
// ohne Token ist die Antwort {}, und erst POST /api/calendar/reset erzeugt
// eines.
func getCalendarLink(c Calendar, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := c.Token(r.Context())
		if err != nil {
			log.Error("calendar link", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the calendar link could not be read; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, linkFor(token))
	})
}

// resetCalendarLink beantwortet POST /api/calendar/reset: ein neues Token,
// der alte Link gilt nicht mehr. Der Body ist ein leeres JSON-Objekt.
func resetCalendarLink(c Calendar, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		token, err := c.ResetToken(r.Context())
		if err != nil {
			log.Error("renew calendar link", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the calendar link could not be renewed; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, linkFor(token))
	})
}
