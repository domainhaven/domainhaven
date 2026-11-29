package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	dhsync "github.com/domainhaven/domainhaven/sync"
)

// SyncTrigger startet einen Sync im Hintergrund, etwa der Scheduler.
type SyncTrigger interface {
	Trigger() error
}

// triggerSync startet einen Sync und wartet nicht auf sein Ende: 202, wenn
// er angenommen ist, 409, wenn schon einer läuft. Das Ergebnis steht danach
// in GET /api/domains unter "accounts".
func triggerSync(t SyncTrigger, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		status, body := http.StatusAccepted, "started"
		if err := t.Trigger(); err != nil {
			status, body = http.StatusConflict, "running"
			if !errors.Is(err, dhsync.ErrBusy) {
				log.Error("trigger sync", "err", err)
				status, body = http.StatusInternalServerError, "error"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": body})
	})
}
