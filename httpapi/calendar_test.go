package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/secret"
)

const calendarTestToken = "s3cr3t-calendar-token_0123456789abcdefghijk"

// fakeCalendar ist ein Calendar mit festem Token.
type fakeCalendar struct {
	token    string
	feedErr  error
	tokenErr error
	checkErr error
	resets   int
}

func (f *fakeCalendar) Feed(context.Context) ([]byte, error) {
	if f.feedErr != nil {
		return nil, f.feedErr
	}
	return []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"), nil
}

func (f *fakeCalendar) Token(context.Context) (string, error) { return f.token, f.tokenErr }

func (f *fakeCalendar) ResetToken(context.Context) (string, error) {
	if f.tokenErr != nil {
		return "", f.tokenErr
	}
	f.resets++
	f.token = calendarTestToken + "-new"
	return f.token, nil
}

func (f *fakeCalendar) CheckToken(_ context.Context, token string) (bool, error) {
	return token == f.token, f.checkErr
}

func calendarHandler(t *testing.T, auth Authenticator, c Calendar) (http.Handler, *strings.Builder) {
	t.Helper()
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{}, Auth: auth, UI: testUI(), Calendar: c,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

func calendarBasicAuth(t *testing.T) Authenticator {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func calendarDo(h http.Handler, method, target string, withAuth bool) *httptest.ResponseRecorder {
	req := newTestRequest(method, "http://domainhaven.test"+target)
	if withAuth {
		req.SetBasicAuth(testUser, testPassword)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCalendarFeedWithTheTokenNeedsNoSignIn(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := calendarHandler(t, calendarBasicAuth(t), &fakeCalendar{token: calendarTestToken})

	// Act
	rec := calendarDo(h, http.MethodGet, "/calendar.ics?token="+calendarTestToken, false)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/calendar; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if !strings.HasPrefix(rec.Body.String(), "BEGIN:VCALENDAR\r\n") {
		t.Errorf("body = %q", rec.Body.String())
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("security headers missing")
	}
	if strings.Contains(logs.String(), calendarTestToken) {
		t.Errorf("token in the log:\n%s", logs.String())
	}
}

func TestCalendarFeedWithAWrongTokenIsForbiddenAndLoggedWithoutIt(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := calendarHandler(t, calendarBasicAuth(t), &fakeCalendar{token: calendarTestToken})
	wrong := "wrong-token-value-that-must-not-be-logged"

	// Act
	rec := calendarDo(h, http.MethodGet, "/calendar.ics?token="+wrong, false)

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") != "" {
		t.Error("a wrong link asks for a password")
	}
	if !strings.Contains(logs.String(), "calendar token rejected") {
		t.Errorf("rejection not logged:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), wrong) || strings.Contains(logs.String(), calendarTestToken) {
		t.Errorf("token in the log:\n%s", logs.String())
	}
}

func TestCalendarFeedWithoutTokenUsesBasicAuth(t *testing.T) {
	t.Parallel()
	h, _ := calendarHandler(t, calendarBasicAuth(t), &fakeCalendar{token: calendarTestToken})

	if rec := calendarDo(h, http.MethodGet, "/calendar.ics", false); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("without credentials: status = %d", rec.Code)
	}
	if rec := calendarDo(h, http.MethodGet, "/calendar.ics", true); rec.Code != http.StatusOK {
		t.Errorf("with credentials: status = %d", rec.Code)
	}
	// Ein alter Link im Browser mit Anmeldung funktioniert weiter
	if rec := calendarDo(h, http.MethodGet, "/calendar.ics?token=old", true); rec.Code != http.StatusOK {
		t.Errorf("old token with credentials: status = %d", rec.Code)
	}
}

func TestCalendarFeedFollowsAuthNone(t *testing.T) {
	t.Parallel()
	h, _ := calendarHandler(t, NoAuth{}, &fakeCalendar{token: calendarTestToken})
	for _, target := range []string{"/calendar.ics", "/calendar.ics?token=" + calendarTestToken, "/calendar.ics?token=old"} {
		if rec := calendarDo(h, http.MethodGet, target, false); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d", target, rec.Code)
		}
	}
}

func TestCalendarFeedHidesErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	c := &fakeCalendar{token: calendarTestToken, feedErr: errors.New("disk on fire")}
	h, logs := calendarHandler(t, calendarBasicAuth(t), c)

	// Act
	rec := calendarDo(h, http.MethodGet, "/calendar.ics?token="+calendarTestToken, false)

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk on fire") {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "disk on fire") {
		t.Error("error not logged")
	}
}

func TestCalendarTokenCheckErrorFallsBackToSignIn(t *testing.T) {
	t.Parallel()
	c := &fakeCalendar{token: "", checkErr: errors.New("calendar.json: invalid token")}
	h, logs := calendarHandler(t, calendarBasicAuth(t), c)

	if rec := calendarDo(h, http.MethodGet, "/calendar.ics?token=x", false); rec.Code != http.StatusForbidden {
		t.Errorf("without credentials: status = %d", rec.Code)
	}
	if rec := calendarDo(h, http.MethodGet, "/calendar.ics?token=x", true); rec.Code != http.StatusOK {
		t.Errorf("with credentials: status = %d", rec.Code)
	}
	if !strings.Contains(logs.String(), "check calendar token") {
		t.Error("error not logged")
	}
}

func TestCalendarLinkNeedsSignInAndIsRelative(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := calendarHandler(t, calendarBasicAuth(t), &fakeCalendar{token: calendarTestToken})

	// Act
	unauth := calendarDo(h, http.MethodGet, "/api/calendar", false)
	rec := calendarDo(h, http.MethodGet, "/api/calendar", true)

	// Assert
	if unauth.Code != http.StatusUnauthorized {
		t.Errorf("without credentials: status = %d", unauth.Code)
	}
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, Cache-Control = %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var got calendarLink
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Path != "calendar.ics?token="+calendarTestToken {
		t.Errorf("path = %q", got.Path)
	}
	if strings.Contains(logs.String(), calendarTestToken) {
		t.Errorf("token in the log:\n%s", logs.String())
	}
}

func TestCalendarLinkReportsErrorsWithoutDetails(t *testing.T) {
	t.Parallel()
	h, _ := calendarHandler(t, NoAuth{}, &fakeCalendar{tokenErr: errors.New("permission denied: /data/calendar.json")})
	for _, req := range []struct{ method, path string }{{http.MethodGet, "/api/calendar"}, {http.MethodPost, "/api/calendar/reset"}} {
		rec := calendarDo(h, req.method, req.path, false)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/data") {
			t.Errorf("%s %s: status = %d, body = %q", req.method, req.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCalendarResetReplacesTheToken(t *testing.T) {
	t.Parallel()
	// Arrange
	c := &fakeCalendar{token: calendarTestToken}
	h, _ := calendarHandler(t, calendarBasicAuth(t), c)

	// Act
	rec := calendarDo(h, http.MethodPost, "/api/calendar/reset", true)

	// Assert
	if rec.Code != http.StatusOK || c.resets != 1 {
		t.Fatalf("status = %d, resets = %d", rec.Code, c.resets)
	}
	if !strings.Contains(rec.Body.String(), `"path":"calendar.ics?token=`+calendarTestToken+`-new"`) {
		t.Errorf("body = %q", rec.Body.String())
	}
	if old := calendarDo(h, http.MethodGet, "/calendar.ics?token="+calendarTestToken, false); old.Code != http.StatusForbidden {
		t.Errorf("old link: status = %d", old.Code)
	}
}

func TestCalendarResetRefusesForeignOrigins(t *testing.T) {
	t.Parallel()
	// Arrange
	c := &fakeCalendar{token: calendarTestToken}
	h, _ := calendarHandler(t, NoAuth{}, c)
	req := httptest.NewRequest(http.MethodPost, "http://domainhaven.test/api/calendar/reset", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusForbidden || c.resets != 0 {
		t.Errorf("status = %d, resets = %d", rec.Code, c.resets)
	}
}

func TestWithoutCalendarThereIsNoFeed(t *testing.T) {
	t.Parallel()
	h, _ := calendarHandler(t, NoAuth{}, nil)
	if rec := calendarDo(h, http.MethodGet, "/calendar.ics?token=x", false); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestCalendarLinkWithoutTokenIsEmptyUntilReset(t *testing.T) {
	t.Parallel()
	// Arrange
	c := &fakeCalendar{}
	h, _ := calendarHandler(t, calendarBasicAuth(t), c)

	// Act
	rec := calendarDo(h, http.MethodGet, "/api/calendar", true)

	// Assert
	if rec.Code != http.StatusOK || rec.Body.String() != "{}\n" || c.resets != 0 {
		t.Fatalf("status = %d, body = %q, resets = %d", rec.Code, rec.Body.String(), c.resets)
	}
}
