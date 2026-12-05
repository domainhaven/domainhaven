package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

// testClock ersetzt die Uhr eines signInGuard: jede Wartezeit meldet sich
// auf entered und endet erst mit release.
type testClock struct {
	entered chan time.Duration
	gate    chan time.Time
	once    sync.Once
}

func newTestClock() *testClock {
	return &testClock{entered: make(chan time.Duration, 4*MaxWaitingSignIns), gate: make(chan time.Time)}
}

func (c *testClock) after(d time.Duration) <-chan time.Time {
	c.entered <- d
	return c.gate
}

// release beendet alle laufenden und späteren Wartezeiten.
func (c *testClock) release() { c.once.Do(func() { close(c.gate) }) }

// waitFor wartet, bis n Anfragen in ihrer Wartezeit sind.
func (c *testClock) waitFor(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-c.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("a failed sign-in did not start to wait")
		}
	}
}

// guardFixture baut den ganzen Handler mit Basic Auth, Kalender und einer
// Bremse, deren Uhr der Test stellt.
func guardFixture(t *testing.T) (http.Handler, *signInGuard, *testClock, *lockedLog) {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedLog{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	clock := newTestClock()
	t.Cleanup(clock.release)
	guard := newSignInGuard(log)
	guard.after = clock.after
	// Die Zeiträume der Log-Zeilen beendet der Test selbst mit flush
	for _, e := range []*eventLog{guard.failed, guard.refused, guard.tokens} {
		e.afterFunc = func(time.Duration, func()) {}
	}
	h, err := newHandler(Options{
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(),
		Calendar: &fakeCalendar{token: calendarTestToken}, AllowedHosts: testHosts, Logger: log,
	}, guard, newRequestLimit(MaxConcurrentRequests, log))
	if err != nil {
		t.Fatal(err)
	}
	return h, guard, clock, logs
}

// lockedLog ist ein Log im Speicher, in das mehrere Anfragen zugleich
// schreiben, während der Test es liest.
type lockedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *lockedLog) Len() int { return len(l.String()) }

// signInRequest ist GET path mit den Zugangsdaten; password "" schickt keine.
func signInRequest(path, password string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+path, nil)
	if password != "" {
		req.SetBasicAuth(testUser, password)
	}
	return req
}

// serveAsync beantwortet req im Hintergrund; done schließt mit der Antwort.
func serveAsync(h http.Handler, req *http.Request) (*httptest.ResponseRecorder, <-chan struct{}) {
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(rec, req)
	}()
	return rec, done
}

func answered(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
}

func TestFailedSignInGetsItsAnswerAfterTheDelay(t *testing.T) {
	// Arrange
	h, _, clock, _ := guardFixture(t)

	// Act
	rec, done := serveAsync(h, signInRequest("/api/domains", "wrong-password"))
	var delay time.Duration
	select {
	case delay = <-clock.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the failed sign-in did not wait")
	}
	early := answered(done)
	clock.release()
	waitDone(t, done)

	// Assert
	if delay != SignInDelay || SignInDelay != 300*time.Millisecond {
		t.Errorf("delay = %s, SignInDelay = %s, want 300ms", delay, SignInDelay)
	}
	if early {
		t.Error("the answer came before the delay was over")
	}
	if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Basic ") {
		t.Errorf("status = %d, WWW-Authenticate = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestSignInDelayIsRealThroughNewHandler(t *testing.T) {
	// Arrange
	f := newFixture(t, stubStore{ds: model.NewDataset()}, nil)
	start := time.Now()

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, signInRequest("/api/domains", "wrong-password"))
	elapsed := time.Since(start)

	// Assert
	if rec.Code != http.StatusUnauthorized || elapsed < SignInDelay {
		t.Fatalf("status = %d after %s, want 401 after at least %s", rec.Code, elapsed, SignInDelay)
	}
}

func TestOnlyWrongCredentialsWait(t *testing.T) {
	cases := map[string]struct {
		password string
		want     int
	}{
		"no credentials":    {"", http.StatusUnauthorized},
		"right credentials": {testPassword, http.StatusOK},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h, _, clock, logs := guardFixture(t)

			// Act
			rec, done := serveAsync(h, signInRequest("/api/domains", tc.password))
			waitDone(t, done)

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if len(clock.entered) != 0 {
				t.Error("the request waited")
			}
			if logs.Len() != 0 {
				t.Errorf("logged:\n%s", logs)
			}
		})
	}
}

func TestFailedSignInsAboveTheCapGet429(t *testing.T) {
	// Arrange: so viele Fehlversuche, wie warten dürfen
	h, _, clock, _ := guardFixture(t)
	waiting := make([]<-chan struct{}, 0, MaxWaitingSignIns)
	recs := make([]*httptest.ResponseRecorder, 0, MaxWaitingSignIns)
	for range MaxWaitingSignIns {
		rec, done := serveAsync(h, signInRequest("/api/domains", "wrong-password"))
		recs = append(recs, rec)
		waiting = append(waiting, done)
	}
	clock.waitFor(t, MaxWaitingSignIns)

	// Act: einer mehr, dazu Anfragen ohne Zugangsdaten und /healthz
	above := httptest.NewRecorder()
	h.ServeHTTP(above, signInRequest("/api/domains", "wrong-password"))
	without := httptest.NewRecorder()
	h.ServeHTTP(without, signInRequest("/api/domains", ""))
	health := httptest.NewRecorder()
	h.ServeHTTP(health, signInRequest(HealthPath, ""))
	feed := httptest.NewRecorder()
	h.ServeHTTP(feed, signInRequest("/calendar.ics?token="+calendarTestToken, ""))
	stillWaiting := 0
	for _, done := range waiting {
		if !answered(done) {
			stillWaiting++
		}
	}
	clock.release()
	for _, done := range waiting {
		waitDone(t, done)
	}
	after := httptest.NewRecorder()
	h.ServeHTTP(after, signInRequest("/api/domains", testPassword))

	// Assert
	if above.Code != http.StatusTooManyRequests {
		t.Fatalf("sign-in above the cap = %d, want 429", above.Code)
	}
	if got := above.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
	if above.Header().Get("WWW-Authenticate") != "" {
		t.Error("429 asks for credentials")
	}
	if len(clock.entered) != 0 {
		t.Error("the sign-in above the cap waited")
	}
	if without.Code != http.StatusUnauthorized {
		t.Errorf("request without credentials = %d, want 401", without.Code)
	}
	if health.Code != http.StatusOK || feed.Code != http.StatusOK {
		t.Errorf("/healthz = %d, calendar feed with its token = %d, want 200", health.Code, feed.Code)
	}
	if stillWaiting != MaxWaitingSignIns || MaxWaitingSignIns != 8 {
		t.Errorf("%d of %d sign-ins were still waiting, want 8", stillWaiting, MaxWaitingSignIns)
	}
	for _, rec := range recs {
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("waiting sign-in = %d, want 401", rec.Code)
		}
	}
	// Keine Sperre: sobald die Antworten verschickt sind, gilt die Anmeldung wieder
	if after.Code != http.StatusOK {
		t.Errorf("right credentials afterwards = %d, want 200", after.Code)
	}
}

// Keine Sperre: die richtigen Zugangsdaten gelten auch, solange die
// Obergrenze erreicht ist, und belegen keinen Platz.
func TestRightCredentialsPassAtTheCap(t *testing.T) {
	// Arrange
	h, guard, clock, logs := guardFixture(t)
	for range MaxWaitingSignIns {
		serveAsync(h, signInRequest("/api/domains", "wrong-password"))
	}
	clock.waitFor(t, MaxWaitingSignIns)
	before := logs.String()

	// Act
	right := httptest.NewRecorder()
	h.ServeHTTP(right, signInRequest("/api/domains", testPassword))
	wrong := httptest.NewRecorder()
	h.ServeHTTP(wrong, signInRequest("/api/domains", "wrong-password"))

	// Assert
	if right.Code != http.StatusOK {
		t.Fatalf("right credentials at the cap = %d, want 200", right.Code)
	}
	if wrong.Code != http.StatusTooManyRequests {
		t.Errorf("wrong credentials at the cap = %d, want 429", wrong.Code)
	}
	if len(clock.entered) != 0 || len(guard.slots) != MaxWaitingSignIns {
		t.Errorf("%d more waits, %d slots taken; want 0 and %d", len(clock.entered), len(guard.slots), MaxWaitingSignIns)
	}
	if after := strings.TrimPrefix(logs.String(), before); strings.Count(after, "\n") != 1 || !strings.Contains(after, `msg="sign-in refused"`) {
		t.Errorf("want one line for the refused sign-in and none for the right credentials:\n%s", after)
	}
}

func TestFailedSignInStopsWaitingWhenTheClientLeaves(t *testing.T) {
	// Arrange
	h, guard, clock, _ := guardFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	rec, done := serveAsync(h, signInRequest("/api/domains", "wrong-password").WithContext(ctx))
	clock.waitFor(t, 1)

	// Act
	cancel()
	waitDone(t, done)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d", rec.Code)
	}
	if len(guard.slots) != 0 {
		t.Errorf("%d slots still taken", len(guard.slots))
	}
}

func TestCalendarFeedWithAWrongTokenUsesTheSameDelay(t *testing.T) {
	cases := map[string]struct {
		password string
		waits    bool
		want     int
	}{
		"no credentials":    {"", false, http.StatusForbidden},
		"wrong credentials": {"wrong-password", true, http.StatusForbidden},
		"right credentials": {testPassword, false, http.StatusOK},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h, _, clock, _ := guardFixture(t)

			// Act
			rec, done := serveAsync(h, signInRequest("/calendar.ics?token=wrong-token", tc.password))
			waited := false
			select {
			case <-clock.entered:
				waited = true
				clock.release()
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("no answer")
			}
			waitDone(t, done)

			// Assert
			if waited != tc.waits || rec.Code != tc.want {
				t.Fatalf("waited = %v, status = %d; want %v, %d", waited, rec.Code, tc.waits, tc.want)
			}
		})
	}
}

func TestCalendarFeedWithAWrongTokenGets429AtTheCap(t *testing.T) {
	// Arrange
	h, _, clock, _ := guardFixture(t)
	for range MaxWaitingSignIns {
		serveAsync(h, signInRequest("/calendar.ics?token=wrong-token", "wrong-password"))
	}
	clock.waitFor(t, MaxWaitingSignIns)

	// Act
	withCredentials := httptest.NewRecorder()
	h.ServeHTTP(withCredentials, signInRequest("/calendar.ics?token=wrong-token", "wrong-password"))
	without := httptest.NewRecorder()
	h.ServeHTTP(without, signInRequest("/calendar.ics?token=wrong-token", ""))
	right := httptest.NewRecorder()
	h.ServeHTTP(right, signInRequest("/calendar.ics?token=wrong-token", testPassword))

	// Assert
	if withCredentials.Code != http.StatusTooManyRequests || without.Code != http.StatusForbidden {
		t.Fatalf("with wrong credentials = %d, without = %d; want 429 and 403", withCredentials.Code, without.Code)
	}
	if right.Code != http.StatusOK {
		t.Errorf("right credentials at the cap = %d, want the feed", right.Code)
	}
}

func TestFailedSignInsAreLoggedAsOneLinePerMinute(t *testing.T) {
	// Arrange
	h, guard, clock, logs := guardFixture(t)
	clock.release()

	// Act: fünf Fehlversuche, dann endet die Minute zweimal
	for range 5 {
		req := signInRequest("/api/domains", "a-guess-that-must-not-be-logged")
		req.RemoteAddr = "192.0.2.7:4711"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	first := logs.String()
	guard.failed.flush()
	second := strings.TrimPrefix(logs.String(), first)
	guard.failed.flush()
	third := strings.TrimPrefix(logs.String(), first+second)
	h.ServeHTTP(httptest.NewRecorder(), signInRequest("/api/domains", "wrong-password"))
	fourth := strings.TrimPrefix(logs.String(), first+second+third)

	// Assert
	if strings.Count(first, "\n") != 1 {
		t.Fatalf("%d lines for five failed sign-ins, want 1:\n%s", strings.Count(first, "\n"), first)
	}
	for _, want := range []string{"level=WARN", `msg="authentication failed"`, "remote=192.0.2.7:4711", "path=/api/domains"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line lacks %q: %s", want, first)
		}
	}
	if strings.Count(second, "\n") != 1 {
		t.Fatalf("summary is %d lines, want 1:\n%s", strings.Count(second, "\n"), second)
	}
	for _, want := range []string{"level=WARN", `msg="authentication failed"`, "count=4", "window=1m0s"} {
		if !strings.Contains(second, want) {
			t.Errorf("summary lacks %q: %s", want, second)
		}
	}
	if third != "" {
		t.Errorf("a minute without failed sign-ins logged:\n%s", third)
	}
	if strings.Count(fourth, "\n") != 1 || !strings.Contains(fourth, "path=/api/domains") {
		t.Errorf("the next failed sign-in after a quiet minute is not logged at once:\n%s", fourth)
	}
	if out := logs.String(); strings.Contains(out, "a-guess-that-must-not-be-logged") || strings.Contains(out, testUser) {
		t.Errorf("credentials in the log:\n%s", out)
	}
}

func TestRejectedCalendarTokensAreLoggedAsOneLinePerMinute(t *testing.T) {
	// Arrange
	h, guard, _, logs := guardFixture(t)

	// Act
	for range 4 {
		h.ServeHTTP(httptest.NewRecorder(), signInRequest("/calendar.ics?token=wrong-token-value", ""))
	}
	first := logs.String()
	guard.tokens.flush()
	second := strings.TrimPrefix(logs.String(), first)

	// Assert
	if strings.Count(first, "\n") != 1 || !strings.Contains(first, `msg="calendar token rejected"`) || !strings.Contains(first, "hint=") {
		t.Fatalf("want one line with the hint for four wrong tokens:\n%s", first)
	}
	if strings.Count(second, "\n") != 1 || !strings.Contains(second, `msg="calendar token rejected"`) || !strings.Contains(second, "count=3") {
		t.Fatalf("want one summary line with count=3:\n%s", second)
	}
	if strings.Contains(logs.String(), "wrong-token-value") {
		t.Errorf("token in the log:\n%s", logs)
	}
}

func TestRefusedSignInsAreLoggedAsOneLinePerMinute(t *testing.T) {
	// Arrange
	h, guard, clock, logs := guardFixture(t)
	for range MaxWaitingSignIns {
		serveAsync(h, signInRequest("/api/domains", "wrong-password"))
	}
	clock.waitFor(t, MaxWaitingSignIns)

	// Act
	for range 3 {
		h.ServeHTTP(httptest.NewRecorder(), signInRequest("/api/domains", "wrong-password"))
	}
	first := logs.String()
	guard.refused.flush()
	second := strings.TrimPrefix(logs.String(), first)

	// Assert
	if strings.Count(first, "\n") != 1 || !strings.Contains(first, `msg="sign-in refused"`) || !strings.Contains(first, "hint=") {
		t.Fatalf("want one line with the hint for three refused sign-ins:\n%s", first)
	}
	if strings.Count(second, "\n") != 1 || !strings.Contains(second, "count=2") {
		t.Fatalf("want one summary line with count=2:\n%s", second)
	}
}

func TestEventLogStartsItsWindowWithTheFirstEvent(t *testing.T) {
	// Arrange
	logs := &strings.Builder{}
	e := newEventLog(slog.New(slog.NewTextHandler(logs, nil)), "something happened")
	var windows []time.Duration
	var end func()
	e.afterFunc = func(d time.Duration, f func()) {
		windows = append(windows, d)
		end = f
	}

	// Act
	e.add("detail", "first")
	e.add("detail", "second")
	end()
	end()

	// Assert
	if len(windows) != 2 || windows[0] != time.Minute || windows[1] != time.Minute {
		t.Fatalf("windows = %v, want two of one minute: one for the events, one that stays empty", windows)
	}
	out := logs.String()
	if strings.Count(out, "\n") != 2 || !strings.Contains(out, "detail=first") || strings.Contains(out, "detail=second") || !strings.Contains(out, "count=1") {
		t.Errorf("logs:\n%s", out)
	}
}
