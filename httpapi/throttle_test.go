package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	h, guard, clock, logs, _ := countingGuardFixture(t)
	return h, guard, clock, logs
}

// countingAuth zählt, wie oft Zugangsdaten geprüft werden.
type countingAuth struct {
	Authenticator
	checks atomic.Int64
}

func (c *countingAuth) Authenticate(r *http.Request) bool {
	c.checks.Add(1)
	return c.Authenticator.Authenticate(r)
}

// countingGuardFixture ist guardFixture und zählt dazu die Prüfungen der
// Zugangsdaten.
func countingGuardFixture(t *testing.T) (http.Handler, *signInGuard, *testClock, *lockedLog, *countingAuth) {
	t.Helper()
	return countingGuardFixtureWithLimit(t, MaxConcurrentRequests)
}

// countingGuardFixtureWithLimit ist countingGuardFixture mit limit Plätzen
// für gleichzeitige Anfragen statt MaxConcurrentRequests.
func countingGuardFixtureWithLimit(t *testing.T, limit int) (http.Handler, *signInGuard, *testClock, *lockedLog, *countingAuth) {
	t.Helper()
	basic, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	auth := &countingAuth{Authenticator: basic}
	logs := &lockedLog{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	clock := newTestClock()
	t.Cleanup(clock.release)
	guard := newSignInGuard(log)
	guard.after = clock.after
	// Die Zeiträume der Log-Zeilen beendet der Test selbst mit flush
	for _, e := range []*eventLog{guard.failed, guard.refused, guard.tokens} {
		e.afterFunc = func(time.Duration, func()) func() { return func() {} }
	}
	h, err := newHandler(Options{
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(),
		Calendar: &fakeCalendar{token: calendarTestToken}, AllowedHosts: testHosts, Logger: log,
	}, guard, newRequestLimit(limit, log))
	if err != nil {
		t.Fatal(err)
	}
	return h, guard, clock, logs, auth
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
			h, guard, clock, logs := guardFixture(t)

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
			if len(guard.slots) != 0 {
				t.Errorf("%d places still taken", len(guard.slots))
			}
			if logs.Len() != 0 {
				t.Errorf("logged:\n%s", logs)
			}
		})
	}
}

func TestFailedSignInsAboveTheCapGet429(t *testing.T) {
	t.Parallel()
	// Arrange: so viele Fehlversuche, wie es Plätze gibt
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

// Die Plätze kommen vor der Prüfung: sind alle belegt, bekommen auch die
// richtigen Zugangsdaten 429, und geprüft wird keine der Anfragen. So sagt
// 429 nichts über das Passwort.
func TestEverySignInGets429WithoutACheckAtTheCap(t *testing.T) {
	t.Parallel()
	// Arrange
	h, guard, clock, logs, auth := countingGuardFixture(t)
	for range MaxWaitingSignIns {
		serveAsync(h, signInRequest("/api/domains", "wrong-password"))
	}
	clock.waitFor(t, MaxWaitingSignIns)
	checksBefore := auth.checks.Load()
	before := logs.String()

	// Act
	right := httptest.NewRecorder()
	h.ServeHTTP(right, signInRequest("/api/domains", testPassword))
	wrong := httptest.NewRecorder()
	h.ServeHTTP(wrong, signInRequest("/api/domains", "wrong-password"))

	// Assert
	for name, rec := range map[string]*httptest.ResponseRecorder{"right": right, "wrong": wrong} {
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
			t.Errorf("%s credentials at the cap = %d, Retry-After %q; want 429 and 1", name, rec.Code, rec.Header().Get("Retry-After"))
		}
		if rec.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("429 for the %s credentials asks for credentials", name)
		}
	}
	if right.Body.String() != wrong.Body.String() {
		t.Errorf("the answers differ:\n%q\n%q", right.Body.String(), wrong.Body.String())
	}
	if got := auth.checks.Load() - checksBefore; got != 0 {
		t.Errorf("%d credentials checked at the cap, want 0", got)
	}
	if len(clock.entered) != 0 || len(guard.slots) != MaxWaitingSignIns {
		t.Errorf("%d more waits, %d places taken; want 0 and %d", len(clock.entered), len(guard.slots), MaxWaitingSignIns)
	}
	if after := strings.TrimPrefix(logs.String(), before); strings.Count(after, "\n") != 1 || !strings.Contains(after, `msg="sign-in refused"`) {
		t.Errorf("want one line for the two refused sign-ins:\n%s", after)
	}
}

// Die Obergrenze: Kommen viele Versuche auf einmal, werden in einer
// Wartezeit nur so viele geprüft, wie es Plätze gibt; alle anderen bekommen
// sofort 429. Erst wenn die Wartezeit vorbei ist, sind wieder Plätze frei.
func TestAFloodChecksAtMostOnePlaceFullPerDelay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: Platz für die ganze Flut, damit nur die Bremse antwortet.
		// Mit MaxConcurrentRequests liefen unter Last mehr Anfragen zugleich,
		// als Plätze frei sind, und einige bekämen 503 statt 429.
		const flood = 200
		h, guard, clock, _, auth := countingGuardFixtureWithLimit(t, flood)
		recs := make([]*httptest.ResponseRecorder, flood)
		dones := make([]<-chan struct{}, flood)

		// Act: 200 Versuche gleichzeitig, die Uhr steht
		for i := range flood {
			recs[i], dones[i] = serveAsync(h, signInRequest("/api/domains", "guess-"+strconv.Itoa(i)))
		}
		clock.waitFor(t, MaxWaitingSignIns)
		// Wait kehrt zurück, wenn nur noch die wartenden übrig sind: alle
		// anderen sind dann beantwortet
		synctest.Wait()
		refused := 0
		for i, done := range dones {
			if answered(done) && recs[i].Code == http.StatusTooManyRequests {
				refused++
			}
		}
		checked := auth.checks.Load()
		clock.release()
		for _, done := range dones {
			waitDone(t, done)
		}
		failed := 0
		for _, rec := range recs {
			if rec.Code == http.StatusUnauthorized {
				failed++
			}
		}

		// Assert
		if checked != MaxWaitingSignIns {
			t.Errorf("%d of %d guesses checked within one delay, want %d", checked, flood, MaxWaitingSignIns)
		}
		if refused != flood-MaxWaitingSignIns || failed != MaxWaitingSignIns {
			t.Errorf("%d got 429 at once and %d got 401, want %d and %d", refused, failed, flood-MaxWaitingSignIns, MaxWaitingSignIns)
		}
		if len(guard.slots) != 0 {
			t.Errorf("%d places still taken", len(guard.slots))
		}
		// 8 Plätze je 300 ms: rund 27 geprüfte Versuche je Sekunde
		if rate := float64(MaxWaitingSignIns) / SignInDelay.Seconds(); rate > 27 {
			t.Errorf("at most %.1f checks per second, want 27 or fewer", rate)
		}
	})
}

// Die richtigen Zugangsdaten brauchen einen Platz nur für die Prüfung: sie
// warten nicht und lassen den Platz gleich wieder frei.
func TestRightCredentialsTakeAPlaceOnlyForTheCheck(t *testing.T) {
	t.Parallel()
	// Arrange: bis auf einen sind alle Plätze belegt
	h, guard, clock, _, auth := countingGuardFixture(t)
	for range MaxWaitingSignIns - 1 {
		serveAsync(h, signInRequest("/api/domains", "wrong-password"))
	}
	clock.waitFor(t, MaxWaitingSignIns-1)
	checksBefore := auth.checks.Load()

	// Act
	codes := make([]int, 0, 20)
	for range 20 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, signInRequest("/api/domains", testPassword))
		codes = append(codes, rec.Code)
	}

	// Assert
	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("request %d with the right credentials = %d, want 200", i+1, code)
		}
	}
	if got := auth.checks.Load() - checksBefore; got != 20 {
		t.Errorf("%d checks, want 20", got)
	}
	if len(clock.entered) != 0 || len(guard.slots) != MaxWaitingSignIns-1 {
		t.Errorf("%d waits, %d places taken; want 0 and %d", len(clock.entered), len(guard.slots), MaxWaitingSignIns-1)
	}
}

// Wer nach kurzer Zeit ohne Antwort abbricht, gibt den Platz nicht frei:
// sonst wüsste er schon am Ausbleiben der schnellen Antwort, dass die
// Zugangsdaten falsch waren, und hätte den Platz gleich wieder.
func TestFailedSignInKeepsItsPlaceWhenTheClientLeaves(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		h, guard, clock, _ := guardFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		rec, done := serveAsync(h, signInRequest("/api/domains", "wrong-password").WithContext(ctx))
		clock.waitFor(t, 1)

		// Act: Wait kehrt zurück, wenn die Anfrage wieder wartet oder fertig
		// ist; hätte der Abbruch sie beendet, wäre done schon zu
		cancel()
		synctest.Wait()
		early := answered(done)
		taken := len(guard.slots)
		clock.release()
		waitDone(t, done)

		// Assert
		if early || taken != 1 {
			t.Errorf("after the client left: answered = %v, %d places taken; want false and 1", early, taken)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d", rec.Code)
		}
		if len(guard.slots) != 0 {
			t.Errorf("%d places still taken after the delay", len(guard.slots))
		}
	})
}

// Mit DOMAINHAVEN_AUTH=none gibt es nichts zu prüfen: auch Anfragen mit
// Zugangsdaten kommen durch und halten keinen Platz.
func TestNoAuthPassesWithAndWithoutCredentials(t *testing.T) {
	t.Parallel()
	// Arrange
	guard := newSignInGuard(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Act
	without := guard.check(NoAuth{}, signInRequest("/api/domains", ""))
	with := guard.check(NoAuth{}, signInRequest("/api/domains", "any-password"))

	// Assert
	if without != signedIn || with != signedIn || len(guard.slots) != 0 {
		t.Errorf("without = %d, with = %d, %d places taken; want signedIn twice and 0", without, with, len(guard.slots))
	}
}

func TestCalendarFeedWithAWrongTokenUsesTheSameDelay(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	// Auch die richtigen Zugangsdaten werden ohne freien Platz nicht geprüft
	if right.Code != http.StatusTooManyRequests {
		t.Errorf("right credentials at the cap = %d, want 429", right.Code)
	}
}

func TestFailedSignInsAreLoggedAsOneLinePerMinute(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	e := newEventLog(slog.New(slog.NewTextHandler(logs, nil)), "something happened")
	var windows []time.Duration
	var end func()
	e.afterFunc = func(d time.Duration, f func()) func() {
		windows = append(windows, d)
		end = f
		return func() {}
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

func TestEventLogCloseStopsTheTimerAndWritesTheRest(t *testing.T) {
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	e := newEventLog(slog.New(slog.NewTextHandler(logs, nil)), "something happened")
	var stopped int
	var end func()
	e.afterFunc = func(_ time.Duration, f func()) func() {
		end = f
		return func() { stopped++ }
	}
	e.add()
	e.add()

	// Act
	e.close()
	e.close()
	end() // ein Timer, der beim Anhalten schon lief
	e.add()

	// Assert
	if stopped != 1 {
		t.Errorf("timer stopped %d times, want 1", stopped)
	}
	if out := logs.String(); strings.Count(out, "\n") != 2 || !strings.Contains(out, "count=1") {
		t.Errorf("want the first event and one summary:\n%s", out)
	}
}

func TestServeClosesTheHandlerAtShutdown(t *testing.T) {
	t.Parallel()
	// Arrange
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := newFixture(t, stubStore{}, nil)
	srv := NewServer(f.handler, discard)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err = Serve(ctx, srv, ln)

	// Assert
	h, ok := f.handler.(*appHandler)
	if err != nil || !ok {
		t.Fatalf("Serve = %v, handler %T", err, f.handler)
	}
	for _, e := range h.events {
		if !e.closed {
			t.Errorf("event log %q still open", e.msg)
		}
	}
}
