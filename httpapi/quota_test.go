package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar/manual"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// fakeClock ist eine Uhr, die nur auf Anweisung weitergeht.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestTokenBucketLetsTheBurstThroughAndRefillsOverTime(t *testing.T) {
	t.Parallel()
	// Arrange
	clock := &fakeClock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	b := newTokenBucket(3, 10*time.Second, clock.now)

	// Act
	var burst []bool
	for range 3 {
		_, ok := b.take()
		burst = append(burst, ok)
	}
	wait, fourth := b.take()
	clock.advance(4 * time.Second)
	waitLater, early := b.take()
	clock.advance(6 * time.Second)
	_, refilled := b.take()
	clock.advance(time.Hour)
	var afterPause int
	for range 5 {
		if _, ok := b.take(); ok {
			afterPause++
		}
	}

	// Assert
	if fmt.Sprint(burst) != "[true true true]" {
		t.Errorf("burst = %v", burst)
	}
	if fourth || wait != 10*time.Second {
		t.Errorf("fourth: ok = %v, wait = %v", fourth, wait)
	}
	if early || waitLater != 6*time.Second {
		t.Errorf("after 4 s: ok = %v, wait = %v", early, waitLater)
	}
	if !refilled {
		t.Error("no look-up after the refill interval")
	}
	if afterPause != 3 {
		t.Errorf("after a long pause %d went through, want the capacity of 3", afterPause)
	}
}

func TestSyncGateKeepsTheIntervalFromTheLastAcceptedSync(t *testing.T) {
	t.Parallel()
	// Arrange
	clock := &fakeClock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	g := &syncGate{interval: time.Minute, now: clock.now}
	starts := 0
	start := func() error { starts++; return nil }
	busy := func() error { starts++; return dhsync.ErrBusy }

	// Act
	wait1, err1 := g.try(start)
	clock.advance(20 * time.Second)
	wait2, _ := g.try(start)
	clock.advance(40 * time.Second)
	_, errBusy := g.try(busy)
	wait3, err3 := g.try(start)
	clock.advance(30 * time.Second)
	wait4, _ := g.try(start)

	// Assert
	if wait1 != 0 || err1 != nil {
		t.Errorf("first: wait = %v, err = %v", wait1, err1)
	}
	if wait2 != 40*time.Second {
		t.Errorf("after 20 s: wait = %v", wait2)
	}
	// Ein laufender Sync verbraucht den Abstand nicht
	if !errors.Is(errBusy, dhsync.ErrBusy) || wait3 != 0 || err3 != nil {
		t.Errorf("after 60 s: busy err = %v, then wait = %v, err = %v", errBusy, wait3, err3)
	}
	if wait4 != 30*time.Second {
		t.Errorf("30 s after the second sync: wait = %v", wait4)
	}
	if starts != 3 {
		t.Errorf("start was called %d times, want 3", starts)
	}
}

func TestRetrySecondsRoundsUpToAtLeastOne(t *testing.T) {
	t.Parallel()
	cases := map[time.Duration]int{0: 1, time.Millisecond: 1, time.Second: 1, 1500 * time.Millisecond: 2, time.Minute: 60}
	for in, want := range cases {
		if got := retrySeconds(in); got != want {
			t.Errorf("retrySeconds(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestLookupsShareAQuotaAndAnswer429WhenItIsUsedUp(t *testing.T) {
	t.Parallel()
	// Arrange
	d := &stubDomains{}
	h, logs := domainsHandler(t, d)

	// Act
	for i := range LookupBurst {
		path := "/api/domains/lookup"
		body := `{"domain": "example-com.test"}`
		if i%2 == 1 {
			path, body = "/api/domains", `{"domain": "example-com.test", "account": "Hetzner"}`
		}
		if rec := do(h, request{path: path, body: body}); rec.Code/100 != 2 {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}
	lookup := do(h, request{path: "/api/domains/lookup", body: `{"domain": "example-com.test"}`})
	add := do(h, request{path: "/api/domains", body: `{"domain": "example-com.test", "account": "Hetzner"}`})

	// Assert
	for name, rec := range map[string]*httptest.ResponseRecorder{"lookup": lookup, "add": add} {
		res := rec.Result()
		var body errorBody
		_ = json.NewDecoder(res.Body).Decode(&body)
		if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" || !strings.Contains(body.Error, "Too many look-ups") {
			t.Errorf("%s: status = %d, Retry-After = %q, error = %q", name, res.StatusCode, res.Header.Get("Retry-After"), body.Error)
		}
	}
	if got := len(d.lookups) + len(d.adds); got != LookupBurst {
		t.Errorf("the service was called %d times, want %d", got, LookupBurst)
	}
	if strings.Count(logs.String(), "look-up quota used up") != 1 {
		t.Errorf("logs = %q", logs.String())
	}
}

func TestLookupQuotaDoesNotCountRefusedRequests(t *testing.T) {
	t.Parallel()
	// Arrange
	d := &stubDomains{}
	h, _ := domainsHandler(t, d)

	// Act: ohne Anmeldung und mit falschem Typ fragt niemand RDAP
	for range LookupBurst + 5 {
		do(h, request{path: "/api/domains/lookup", body: `{"domain": "example-com.test"}`, noAuth: true})
	}
	rec := do(h, request{path: "/api/domains/lookup", body: `{"domain": "example-com.test"}`})

	// Assert
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestAddAtTheLimitOfManualDomainsIsAConflict(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := domainsHandler(t, &stubDomains{addErr: manual.ErrLimit})

	// Act
	rec := do(h, request{path: "/api/domains", body: `{"domain": "example-com.test", "account": "Hetzner"}`})

	// Assert
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), fmt.Sprintf("at most %d manually added domains", manual.MaxManualDomains)) {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPostSyncTooSoonAfterTheLastIsRefusedWithRetryAfter(t *testing.T) {
	t.Parallel()
	// Arrange
	trigger := &stubTrigger{}
	h := syncHandler(t, trigger)
	headers := map[string]string{"Sec-Fetch-Site": "same-origin"}

	// Act
	first := postSync(h, true, headers)
	second := postSync(h, true, headers)

	// Assert
	if first.Code != http.StatusAccepted {
		t.Fatalf("first: status = %d", first.Code)
	}
	var body struct {
		Status     string `json:"status"`
		RetryAfter int    `json:"retry_after"`
	}
	_ = json.NewDecoder(second.Body).Decode(&body)
	if second.Code != http.StatusTooManyRequests || body.Status != "too_soon" || body.RetryAfter < 59 || body.RetryAfter > 60 ||
		second.Header().Get("Retry-After") != strconv.Itoa(body.RetryAfter) {
		t.Errorf("second: status = %d, Retry-After = %q, body = %+v", second.Code, second.Header().Get("Retry-After"), body)
	}
	if trigger.calls != 1 {
		t.Errorf("Trigger was called %d times, want 1", trigger.calls)
	}
}

func TestPostSyncWhileRunningDoesNotStartTheInterval(t *testing.T) {
	t.Parallel()
	// Arrange
	trigger := &stubTrigger{err: dhsync.ErrBusy}
	h := syncHandler(t, trigger)
	headers := map[string]string{"Sec-Fetch-Site": "same-origin"}

	// Act
	busy := postSync(h, true, headers)
	trigger.err = nil
	started := postSync(h, true, headers)

	// Assert
	if busy.Code != http.StatusConflict || started.Code != http.StatusAccepted {
		t.Errorf("status = %d, then %d", busy.Code, started.Code)
	}
}
