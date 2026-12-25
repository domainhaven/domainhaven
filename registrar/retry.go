package registrar

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Grenzen der Wiederholung nach HTTP 429 oder 503.
const (
	// MaxRetries ist die Zahl der Wiederholungen.
	MaxRetries = 3
	// MaxRetryWait ist die längste Wartezeit, die ein Retry-After auslösen
	// darf; verlangt der Server mehr, scheitert der Sync und läuft beim
	// nächsten Termin erneut.
	MaxRetryWait = 5 * time.Minute
	// BaseBackoff ist die erste Wartezeit, wenn Retry-After fehlt.
	BaseBackoff = 10 * time.Second
)

// Retry ruft try auf und wiederholt es, solange try eine Wartezeit größer
// null liefert, höchstens MaxRetries Mal. Vor jeder Pause prüft CheckWait,
// ob sie sich lohnt. logPath geht in das Log und darf keine Domain nennen.
func Retry(ctx context.Context, log *slog.Logger, logPath string, sleep func(context.Context, time.Duration) error, try func(attempt int) (wait time.Duration, err error)) error {
	for attempt := 0; ; attempt++ {
		wait, err := try(attempt)
		if wait == 0 || attempt >= MaxRetries {
			return err
		}
		if waitErr := CheckWait(ctx, wait, MaxRetryWait); waitErr != nil {
			return fmt.Errorf("%w; %w", err, waitErr)
		}
		log.Warn("rate limited, waiting", "path", logPath, "wait", wait.String(), "attempt", attempt+1)
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// RetryWait liest Retry-After (Sekunden oder HTTP-Datum). Fehlt der Header,
// verdoppelt sich die Wartezeit mit jedem Versuch. Ob sich das Warten
// lohnt, entscheidet CheckWait.
func RetryWait(header string, now time.Time, attempt int) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return BaseBackoff << attempt
	}
	var d time.Duration
	if secs, err := strconv.Atoi(header); err == nil {
		// Die Obergrenze verhindert einen Überlauf von Duration
		d = time.Duration(min(secs, math.MaxInt32)) * time.Second
	} else if t, err := http.ParseTime(header); err == nil {
		d = t.Sub(now)
	} else {
		return BaseBackoff << attempt
	}
	return max(d, time.Second)
}

// Sleep wartet d oder bis ctx endet.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
