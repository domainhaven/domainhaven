package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/notice"
	"github.com/domainhaven/domainhaven/render"
)

// Notices liefert die Hinweise der Oberfläche und klickt sie weg;
// notice.Service erfüllt das. Welche Arten eine Instanz zeigt, entscheidet
// der Service, nicht diese Routen.
type Notices interface {
	List(ctx context.Context) ([]notice.Notice, error)
	Dismiss(ctx context.Context, ids []string) ([]notice.Notice, error)
}

// noticesBody ist die Antwort von GET /api/notices und POST
// /api/notices/dismiss. Die Texte kommen mit, weil der Zähler in der
// Kopfzeile auf jeder Seite steht.
type noticesBody struct {
	Notices []notice.Notice    `json:"notices"`
	Texts   render.NoticesText `json:"texts"`
}

func noticesResponse(ns []notice.Notice) noticesBody {
	if ns == nil {
		ns = []notice.Notice{}
	}
	return noticesBody{Notices: ns, Texts: render.Notices()}
}

// dismissRequest ist der Body von POST /api/notices/dismiss.
type dismissRequest struct {
	IDs []string `json:"ids"`
}

// listNotices beantwortet GET /api/notices.
func listNotices(n Notices, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ns, err := n.List(r.Context())
		if err != nil {
			log.Error("list notices", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the notices could not be read; see the log", err)})
			return
		}
		writeJSON(w, http.StatusOK, noticesResponse(ns))
	})
}

// dismissNotices beantwortet POST /api/notices/dismiss und liefert die
// übrigen Hinweise.
func dismissNotices(n Notices, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req dismissRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		ns, err := n.Dismiss(r.Context(), req.IDs)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, noticesResponse(ns))
		case errors.Is(err, notice.ErrTooMany):
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		case errors.Is(err, notice.ErrNoNotice):
			writeJSON(w, http.StatusNotFound, errorBody{Error: "no such notice; reload the page"})
		default:
			log.Error("dismiss notices", "err", logsafe.Err(err))
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: internalMessage(r, "the notice could not be dismissed; see the log", err)})
		}
	})
}
