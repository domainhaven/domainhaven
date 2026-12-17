package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	dhsync "github.com/domainhaven/domainhaven/sync"
)

// SyncTrigger startet einen Sync im Hintergrund, etwa der Scheduler.
type SyncTrigger interface {
	Trigger() error
}

// triggerSync startet einen Sync und wartet nicht auf sein Ende: 202, wenn
// er angenommen ist, 409, wenn schon einer läuft, 429 mit Retry-After, wenn
// der letzte Sync von Hand weniger als MinSyncInterval zurückliegt. Das
// Ergebnis steht danach in GET /api/domains unter "accounts". Der Body ist
// ein leeres JSON-Objekt, wie bei jedem POST (decodeJSON).
func triggerSync(t SyncTrigger, c *costGuards, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !decodeJSON(w, r, &empty) {
			return
		}
		status, body := http.StatusAccepted, map[string]any{"status": "started"}
		wait, err := c.sync.try(t.Trigger)
		switch {
		case wait > 0:
			secs := retrySeconds(wait)
			c.syncLog.add(clientArgs(r, "status", http.StatusTooManyRequests, "retry_after_s", secs,
				"hint", fmt.Sprintf("a manual sync can start at most once every %s", MinSyncInterval))...)
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			status, body = http.StatusTooManyRequests, map[string]any{"status": "too_soon", "retry_after": secs}
		case errors.Is(err, dhsync.ErrBusy):
			status, body = http.StatusConflict, map[string]any{"status": "running"}
		case err != nil:
			log.Error("trigger sync", "err", err)
			status, body = http.StatusInternalServerError, map[string]any{"status": "error"}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})
}
