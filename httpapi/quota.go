package httpapi

import (
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/logsafe"
)

const (
	// LookupBurst ist die Zahl der Abfragen über POST /api/domains/lookup
	// und POST /api/domains, die direkt nacheinander durchgehen. Beide
	// fragen RDAP; das Kontingent ist gemeinsam.
	LookupBurst = 20
	// LookupRefill ist der Abstand, in dem das Kontingent um eine Abfrage
	// wieder wächst, bis LookupBurst erreicht ist. Auf Dauer sind das vier
	// Abfragen in der Minute; wer von Hand Domains einträgt, merkt davon
	// nichts.
	LookupRefill = 15 * time.Second
	// MinSyncInterval ist der Mindestabstand zwischen zwei Syncs, die
	// POST /api/sync startet. Jeder Sync meldet sich bei jedem Konto an und
	// holt die ganze Domainliste.
	MinSyncInterval = time.Minute
)

// tokenBucket ist ein Kontingent: höchstens capacity Abfragen auf einmal,
// danach eine je refill. Gezählt wird für die ganze Instanz, aus demselben
// Grund wie bei der Bremse für Anmeldungen (MaxWaitingSignIns).
type tokenBucket struct {
	capacity float64
	refill   time.Duration
	now      func() time.Time

	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func newTokenBucket(capacity int, refill time.Duration, now func() time.Time) *tokenBucket {
	return &tokenBucket{capacity: float64(capacity), refill: refill, now: now, tokens: float64(capacity), last: now()}
}

// take verbraucht eine Abfrage. Ist keine übrig, ist ok false und wait die
// Zeit, bis wieder eine da ist.
func (b *tokenBucket) take() (wait time.Duration, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens = math.Min(b.capacity, b.tokens+float64(elapsed)/float64(b.refill))
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return 0, true
	}
	return time.Duration((1 - b.tokens) * float64(b.refill)), false
}

// syncGate hält den Mindestabstand zwischen zwei Syncs von Hand ein. Der
// Abstand zählt ab dem letzten angenommenen Sync; abgewiesene Anfragen und
// solche, die auf einen laufenden Sync treffen, zählen nicht.
type syncGate struct {
	interval time.Duration
	now      func() time.Time

	mu   sync.Mutex
	last time.Time
}

// try ruft start auf, wenn der Abstand eingehalten ist, und merkt sich die
// Zeit, wenn start gelingt. Sonst ist wait die Zeit bis zum nächsten
// möglichen Sync, und start wird nicht aufgerufen.
func (g *syncGate) try(start func() error) (wait time.Duration, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if !g.last.IsZero() {
		if left := g.interval - now.Sub(g.last); left > 0 {
			return left, nil
		}
	}
	if err := start(); err != nil {
		return 0, err
	}
	g.last = now
	return 0, nil
}

// costGuards sind die Grenzen für Aktionen, die Registrare oder RDAP-Server
// fragen.
type costGuards struct {
	lookups *tokenBucket
	sync    *syncGate
	// Log-Zeilen, je Art zusammengefasst
	lookupLog *eventLog
	syncLog   *eventLog
}

func newCostGuards(log *slog.Logger, now func() time.Time) *costGuards {
	return &costGuards{
		lookups:   newTokenBucket(LookupBurst, LookupRefill, now),
		sync:      &syncGate{interval: MinSyncInterval, now: now},
		lookupLog: newEventLog(log, "request refused: look-up quota used up"),
		syncLog:   newEventLog(log, "request refused: manual sync too soon"),
	}
}

// limitLookups stellt das Kontingent vor next. Ist es aufgebraucht, ist die
// Antwort 429 mit Retry-After, und next fragt niemanden.
func (c *costGuards) limitLookups(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wait, ok := c.lookups.take()
		if !ok {
			secs := retrySeconds(wait)
			c.lookupLog.add(clientArgs(r, "path", logsafe.String(r.URL.Path), "status", http.StatusTooManyRequests, "retry_after_s", secs,
				"hint", fmt.Sprintf("look-ups and new manual domains ask RDAP; %d go through at once, then one every %s", LookupBurst, LookupRefill))...)
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeJSON(w, http.StatusTooManyRequests, errorBody{Error: fmt.Sprintf("Too many look-ups in a short time. Try again in %d seconds.", secs)})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// retrySeconds rundet wait für Retry-After auf ganze Sekunden auf,
// mindestens eine.
func retrySeconds(wait time.Duration) int {
	return max(1, int(math.Ceil(wait.Seconds())))
}
