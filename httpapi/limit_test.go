package httpapi

import (
	"context"
	"errors"
	"io"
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

// blockingStore hält jede Abfrage in Load fest, bis der Test sie freigibt.
// So stehen Anfragen an GET /api/domains im Handler, solange der Test will.
type blockingStore struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingStore() *blockingStore {
	return &blockingStore{entered: make(chan struct{}, 4*MaxConcurrentRequests), release: make(chan struct{})}
}

func (s *blockingStore) Load(context.Context) (model.Dataset, error) {
	s.entered <- struct{}{}
	<-s.release
	return model.NewDataset(), nil
}

func (s *blockingStore) Save(context.Context, model.Dataset) error {
	return errors.New("blocking store does not save")
}

// free lässt alle laufenden und späteren Abfragen durch.
func (s *blockingStore) free() { s.once.Do(func() { close(s.release) }) }

// waitFor wartet, bis n Anfragen in Load stehen.
func (s *blockingStore) waitFor(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-s.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("a request did not reach the store")
		}
	}
}

// limitFixture baut den ganzen Handler mit der Obergrenze des Servers und
// einem Store, der Anfragen festhält. Die Zeiträume der Log-Zeilen beendet
// der Test selbst mit flush.
func limitFixture(t *testing.T, auth Authenticator) (http.Handler, *requestLimit, *blockingStore, *lockedLog) {
	t.Helper()
	logs := &lockedLog{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	limit := newRequestLimit(MaxConcurrentRequests, log)
	limit.busy.afterFunc = func(time.Duration, func()) func() { return func() {} }
	st := newBlockingStore()
	t.Cleanup(st.free)
	h, err := newHandler(Options{
		Store: st, Auth: auth, UI: testUI(),
		Calendar: &fakeCalendar{token: calendarTestToken}, AllowedHosts: testHosts, Logger: log,
	}, newSignInGuard(log), limit)
	if err != nil {
		t.Fatal(err)
	}
	return h, limit, st, logs
}

// fill belegt alle Plätze mit Anfragen an GET /api/domains und liefert, woran
// der Test ihre Antworten erkennt.
func fill(t *testing.T, h http.Handler, st *blockingStore, password string) ([]*httptest.ResponseRecorder, []<-chan struct{}) {
	t.Helper()
	recs := make([]*httptest.ResponseRecorder, 0, MaxConcurrentRequests)
	dones := make([]<-chan struct{}, 0, MaxConcurrentRequests)
	// Nacheinander: angemeldete Anfragen brauchen zur Prüfung einen von
	// MaxWaitingSignIns Plätzen. Kämen alle zugleich, bekämen unter Last
	// einige 429 und erreichten den Store nie
	for range MaxConcurrentRequests {
		rec, done := serveAsync(h, signInRequest("/api/domains", password))
		recs, dones = append(recs, rec), append(dones, done)
		st.waitFor(t, 1)
	}
	return recs, dones
}

func TestRequestsAboveTheCapGet503AtOnce(t *testing.T) {
	t.Parallel()
	// Arrange: 32 Anfragen stehen im Handler
	h, _, st, _ := limitFixture(t, NoAuth{})
	recs, dones := fill(t, h, st, "")
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/domains"},
		{http.MethodGet, "/"},
		{http.MethodGet, "/pages/about.md"},
		{http.MethodGet, CalendarPath + "?token=" + calendarTestToken},
		{http.MethodPost, "/api/sync"},
		{http.MethodGet, "/no-such-page"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			// Act: die Antwort kommt sofort, sonst hinge der Test hier
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tc.method, "http://domainhaven.test"+tc.path, nil))

			// Assert
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "1" {
				t.Errorf("Retry-After = %q, want 1", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("the answer lacks the security headers: X-Content-Type-Options = %q", got)
			}
			if body := rec.Body.String(); !strings.Contains(body, "Try again in a moment") {
				t.Errorf("body = %q", body)
			}
		})
	}

	// Act: der Health Check zählt nicht mit
	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+HealthPath, nil))

	// Assert
	if health.Code != http.StatusOK || health.Body.String() != "ok\n" {
		t.Errorf("%s at the cap = %d %q, want 200 ok", HealthPath, health.Code, health.Body.String())
	}
	for i, done := range dones {
		if answered(done) {
			t.Fatalf("request %d was answered while the store held it", i)
		}
	}

	// Act: die 32 werden fertig, danach ist wieder Platz
	st.free()
	for i, done := range dones {
		waitDone(t, done)
		if recs[i].Code != http.StatusOK {
			t.Errorf("request %d = %d, want 200", i, recs[i].Code)
		}
	}
	after := httptest.NewRecorder()
	h.ServeHTTP(after, httptest.NewRequest(http.MethodGet, "http://domainhaven.test/pages/about.md", nil))

	// Assert
	if after.Code != http.StatusOK {
		t.Errorf("request after the cap was free again = %d, want 200", after.Code)
	}
}

func TestTheCapComesBeforeTheSignIn(t *testing.T) {
	t.Parallel()
	// Arrange: 32 angemeldete Anfragen stehen im Handler
	basic, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	auth := &countingAuth{Authenticator: basic}
	h, _, st, _ := limitFixture(t, auth)
	fill(t, h, st, testPassword)
	checked := auth.checks.Load()
	cases := map[string]string{
		"no credentials":    "",
		"wrong password":    "wrong-password",
		"right credentials": testPassword,
	}

	for name, password := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, signInRequest("/api/domains", password))

			// Assert: 503 ohne Prüfung und damit ohne die Wartezeit eines
			// Fehlversuchs
			if got := auth.checks.Load(); got != checked {
				t.Errorf("%d sign-ins were checked above the cap", got-checked)
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", rec.Code)
			}
			if rec.Header().Get("WWW-Authenticate") != "" {
				t.Error("503 asks for credentials")
			}
		})
	}
}

func TestWaitingFailedSignInsLeaveRoomUnderTheCap(t *testing.T) {
	t.Parallel()
	// Assert: Fehlversuche warten auf einem Platz der Obergrenze. Es dürfen
	// nie so viele warten, dass für andere Anfragen kein Platz bleibt
	if MaxWaitingSignIns > MaxConcurrentRequests/2 {
		t.Errorf("MaxWaitingSignIns = %d takes more than half of MaxConcurrentRequests = %d", MaxWaitingSignIns, MaxConcurrentRequests)
	}
}

func TestRequestLimitFreesItsSlotWhenTheHandlerPanics(t *testing.T) {
	t.Parallel()
	// Arrange: ein Platz, und der erste Handler endet mit einer Panic
	limit := newRequestLimit(1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	calls := 0
	h := limit.handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			panic("boom")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/", nil)

	// Act
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	if len(limit.slots) != 0 {
		t.Errorf("%d slots still taken", len(limit.slots))
	}
	if rec.Code != http.StatusNoContent {
		t.Errorf("request after the panic = %d, want 204", rec.Code)
	}
}

func TestRefusedRequestsAreLoggedAsOneLinePerMinute(t *testing.T) {
	t.Parallel()
	// Arrange
	h, limit, st, logs := limitFixture(t, NoAuth{})
	fill(t, h, st, "")

	// Act: fünf abgewiesene Anfragen, dann endet die Minute zweimal
	for range 5 {
		req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/pages/about.md?q=must-not-be-logged", nil)
		req.RemoteAddr = "192.0.2.7:4711"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	first := logs.String()
	limit.busy.flush()
	second := strings.TrimPrefix(logs.String(), first)
	limit.busy.flush()
	third := strings.TrimPrefix(logs.String(), first+second)

	// Assert
	if strings.Count(first, "\n") != 1 {
		t.Fatalf("%d lines for five refused requests, want 1:\n%s", strings.Count(first, "\n"), first)
	}
	for _, want := range []string{"level=WARN", `msg="request refused: too many requests at the same time"`,
		"remote=192.0.2.7:4711", "limit=32", "status=503", HealthPath + " is not counted"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line lacks %q: %s", want, first)
		}
	}
	if strings.Count(second, "\n") != 1 {
		t.Fatalf("summary is %d lines, want 1:\n%s", strings.Count(second, "\n"), second)
	}
	for _, want := range []string{"level=WARN", `msg="request refused: too many requests at the same time"`, "count=4", "window=1m0s"} {
		if !strings.Contains(second, want) {
			t.Errorf("summary lacks %q: %s", want, second)
		}
	}
	if third != "" {
		t.Errorf("a minute without refused requests logged:\n%s", third)
	}
	if out := logs.String(); strings.Contains(out, "must-not-be-logged") {
		t.Errorf("query string in the log:\n%s", out)
	}
}

func TestServerKeepsTheCapOverRealConnections(t *testing.T) {
	t.Parallel()
	// Arrange: ein echter Server und 200 Verbindungen zugleich
	const clients = 200
	h, _, st, _ := limitFixture(t, NoAuth{})
	srv := httptest.NewServer(h)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}
	type answer struct {
		code       int
		retryAfter string
	}
	answers := make(chan answer, clients)

	// Act
	for range clients {
		go func() {
			resp, err := client.Get(srv.URL + "/api/domains")
			if err != nil {
				answers <- answer{}
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			answers <- answer{resp.StatusCode, resp.Header.Get("Retry-After")}
		}()
	}
	st.waitFor(t, MaxConcurrentRequests)
	next := func() answer {
		select {
		case a := <-answers:
			return a
		case <-time.After(20 * time.Second):
			t.Fatal("no answer")
			return answer{}
		}
	}

	// Assert: 32 stehen im Handler, alle anderen sind schon beantwortet
	for range clients - MaxConcurrentRequests {
		if a := next(); a.code != http.StatusServiceUnavailable || a.retryAfter != "1" {
			t.Fatalf("answer above the cap = %d with Retry-After %q, want 503 with 1", a.code, a.retryAfter)
		}
	}
	resp, err := client.Get(srv.URL + HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("%s at the cap = %d, want 200", HealthPath, resp.StatusCode)
	}

	// Act
	st.free()

	// Assert
	for range MaxConcurrentRequests {
		if a := next(); a.code != http.StatusOK {
			t.Fatalf("held request = %d, want 200", a.code)
		}
	}
}
