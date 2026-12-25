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

	"github.com/domainhaven/domainhaven/render"
)

const summaryTestKey = "s3cr3t-summary-key_0123456789abcdefghijklm"

// fakeSummary ist ein Summary mit festem Schlüssel und festen Zahlen.
type fakeSummary struct {
	key        string
	summaryErr error
	keyErr     error
	checkErr   error
	resets     int
}

func (f *fakeSummary) Summary(context.Context) (render.Summary, error) {
	if f.summaryErr != nil {
		return render.Summary{}, f.summaryErr
	}
	return render.Summary{Domains: 3, ExpiringSoon: 1, RenewalCost: map[string]string{"EUR": "21.80"},
		Sync: render.SummarySync{State: render.SyncStateOK, Accounts: 1, FailedAccounts: []render.SummaryAccount{}}}, nil
}

func (f *fakeSummary) Key(context.Context) (string, error) { return f.key, f.keyErr }

func (f *fakeSummary) ResetKey(context.Context) (string, error) {
	if f.keyErr != nil {
		return "", f.keyErr
	}
	f.resets++
	f.key = summaryTestKey + "-new"
	return f.key, nil
}

func (f *fakeSummary) CheckKey(_ context.Context, key string) (bool, error) {
	return f.key != "" && key == f.key, f.checkErr
}

func summaryHandlerForTest(t *testing.T, auth Authenticator, s Summary) (http.Handler, *strings.Builder) {
	t.Helper()
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{}, Auth: auth, UI: testUI(), Summary: s,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

// summaryRequest schickt eine Anfrage mit dem Header Authorization, wenn
// authorization nicht leer ist, oder mit den richtigen Basic-Auth-Daten.
func summaryRequest(h http.Handler, method, target, authorization string, basic bool) *httptest.ResponseRecorder {
	req := newTestRequest(method, "http://domainhaven.test"+target)
	if basic {
		req.SetBasicAuth(testUser, testPassword)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSummaryAccess(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		noAuth        bool
		authorization string
		basic         bool
		wantStatus    int
		wantChallenge string
		wantLog       string
	}{
		{name: "key as bearer token", authorization: "Bearer " + summaryTestKey, wantStatus: http.StatusOK},
		{name: "scheme in any case", authorization: "bearer " + summaryTestKey, wantStatus: http.StatusOK},
		{name: "basic auth", basic: true, wantStatus: http.StatusOK},
		{name: "nothing", wantStatus: http.StatusUnauthorized, wantChallenge: `Basic realm="DomainHaven", charset="UTF-8"`},
		{name: "wrong key", authorization: "Bearer wrong-key-value-that-must-not-be-logged", wantStatus: http.StatusUnauthorized,
			wantChallenge: `Bearer realm="DomainHaven", error="invalid_token"`, wantLog: "summary key rejected"},
		{name: "empty key", authorization: "Bearer ", wantStatus: http.StatusUnauthorized,
			wantChallenge: `Bearer realm="DomainHaven", error="invalid_token"`, wantLog: "summary key rejected"},
		{name: "key in another scheme", authorization: "Token " + summaryTestKey, wantStatus: http.StatusUnauthorized,
			wantChallenge: `Basic realm="DomainHaven", charset="UTF-8"`},
		{name: "auth none without key", noAuth: true, wantStatus: http.StatusOK},
		{name: "auth none with a wrong key", noAuth: true, authorization: "Bearer wrong", wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			var auth Authenticator = NoAuth{}
			if !tt.noAuth {
				auth = calendarBasicAuth(t)
			}
			h, logs := summaryHandlerForTest(t, auth, &fakeSummary{key: summaryTestKey})

			// Act
			rec := summaryRequest(h, http.MethodGet, SummaryPath, tt.authorization, tt.basic)

			// Assert
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %q", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != tt.wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, tt.wantChallenge)
			}
			if tt.wantLog != "" && !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("log lacks %q:\n%s", tt.wantLog, logs.String())
			}
			if strings.Contains(logs.String(), summaryTestKey) || strings.Contains(logs.String(), "must-not-be-logged") {
				t.Errorf("key in the log:\n%s", logs.String())
			}
		})
	}
}

func TestSummaryAnswersJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := summaryHandlerForTest(t, calendarBasicAuth(t), &fakeSummary{key: summaryTestKey})

	// Act
	rec := summaryRequest(h, http.MethodGet, SummaryPath, "Bearer "+summaryTestKey, false)

	// Assert
	if ct, cc := rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"); ct != "application/json" || cc != "no-store" {
		t.Errorf("Content-Type = %q, Cache-Control = %q", ct, cc)
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("security headers missing")
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	syncState, _ := got["sync"].(map[string]any)
	cost, _ := got["renewal_cost"].(map[string]any)
	if got["domains"] != 3.0 || got["expiring_soon"] != 1.0 || syncState["state"] != "ok" || cost["EUR"] != "21.80" {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestSummaryHidesErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := summaryHandlerForTest(t, NoAuth{}, &fakeSummary{summaryErr: errors.New("disk on fire")})

	// Act
	rec := summaryRequest(h, http.MethodGet, SummaryPath, "", false)

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk on fire") {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "disk on fire") {
		t.Error("error not logged")
	}
}

func TestSummaryKeyCheckErrorFallsBackToRefusal(t *testing.T) {
	t.Parallel()
	// Arrange
	s := &fakeSummary{checkErr: errors.New("summary.json: invalid token")}
	h, logs := summaryHandlerForTest(t, calendarBasicAuth(t), s)

	// Act
	rec := summaryRequest(h, http.MethodGet, SummaryPath, "Bearer x", false)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d", rec.Code)
	}
	if !strings.Contains(logs.String(), "check summary key") {
		t.Errorf("error not logged:\n%s", logs.String())
	}
}

func TestSummaryKeyNeedsSignIn(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := summaryHandlerForTest(t, calendarBasicAuth(t), &fakeSummary{key: summaryTestKey})

	// Act
	unauth := summaryRequest(h, http.MethodGet, SummaryPath+"/key", "", false)
	withKey := summaryRequest(h, http.MethodGet, SummaryPath+"/key", "Bearer "+summaryTestKey, false)
	rec := summaryRequest(h, http.MethodGet, SummaryPath+"/key", "", true)

	// Assert
	if unauth.Code != http.StatusUnauthorized || withKey.Code != http.StatusUnauthorized {
		t.Errorf("without sign-in: status = %d, with the key only: status = %d", unauth.Code, withKey.Code)
	}
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, Cache-Control = %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var got summaryKeyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Key != summaryTestKey {
		t.Errorf("key = %q", got.Key)
	}
	if strings.Contains(logs.String(), summaryTestKey) {
		t.Errorf("key in the log:\n%s", logs.String())
	}
}

func TestSummaryKeyReportsErrorsWithoutDetails(t *testing.T) {
	t.Parallel()
	h, _ := summaryHandlerForTest(t, NoAuth{}, &fakeSummary{keyErr: errors.New("permission denied: /data/summary.json")})
	for _, req := range []struct{ method, path string }{{http.MethodGet, SummaryPath + "/key"}, {http.MethodPost, SummaryPath + "/key/reset"}} {
		rec := summaryRequest(h, req.method, req.path, "", false)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/data") {
			t.Errorf("%s %s: status = %d, body = %q", req.method, req.path, rec.Code, rec.Body.String())
		}
	}
}

func TestSummaryKeyResetReplacesTheKey(t *testing.T) {
	t.Parallel()
	// Arrange
	s := &fakeSummary{key: summaryTestKey}
	h, _ := summaryHandlerForTest(t, calendarBasicAuth(t), s)

	// Act
	rec := summaryRequest(h, http.MethodPost, SummaryPath+"/key/reset", "", true)

	// Assert
	if rec.Code != http.StatusOK || s.resets != 1 {
		t.Fatalf("status = %d, resets = %d", rec.Code, s.resets)
	}
	if !strings.Contains(rec.Body.String(), `"key":"`+summaryTestKey+`-new"`) {
		t.Errorf("body = %q", rec.Body.String())
	}
	if old := summaryRequest(h, http.MethodGet, SummaryPath, "Bearer "+summaryTestKey, false); old.Code != http.StatusUnauthorized {
		t.Errorf("old key: status = %d", old.Code)
	}
}

func TestSummaryKeyResetRefusesForeignOrigins(t *testing.T) {
	t.Parallel()
	// Arrange
	s := &fakeSummary{key: summaryTestKey}
	h, _ := summaryHandlerForTest(t, NoAuth{}, s)
	req := httptest.NewRequest(http.MethodPost, "http://domainhaven.test"+SummaryPath+"/key/reset", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusForbidden || s.resets != 0 {
		t.Errorf("status = %d, resets = %d", rec.Code, s.resets)
	}
}

func TestSummaryChecksTheHost(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := summaryHandlerForTest(t, NoAuth{}, &fakeSummary{key: summaryTestKey})
	req := httptest.NewRequest(http.MethodGet, "http://elsewhere.example"+SummaryPath, nil)
	req.Header.Set("Authorization", "Bearer "+summaryTestKey)

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("status = %d, want 421", rec.Code)
	}
}

func TestWithoutSummaryThereAreNoRoutes(t *testing.T) {
	t.Parallel()
	h, _ := summaryHandlerForTest(t, NoAuth{}, nil)
	for _, target := range []string{SummaryPath, SummaryPath + "/key"} {
		if rec := summaryRequest(h, http.MethodGet, target, "", false); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d", target, rec.Code)
		}
	}
}

func TestSummaryKeyWithoutKeyIsEmptyUntilReset(t *testing.T) {
	t.Parallel()
	// Arrange
	s := &fakeSummary{}
	h, _ := summaryHandlerForTest(t, calendarBasicAuth(t), s)

	// Act
	rec := summaryRequest(h, http.MethodGet, SummaryPath+"/key", "", true)

	// Assert
	if rec.Code != http.StatusOK || rec.Body.String() != "{}\n" || s.resets != 0 {
		t.Fatalf("status = %d, body = %q, resets = %d", rec.Code, rec.Body.String(), s.resets)
	}
}
