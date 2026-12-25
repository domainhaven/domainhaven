package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

type stubTrigger struct {
	err   error
	calls int
}

func (s *stubTrigger) Trigger() error {
	s.calls++
	return s.err
}

func syncHandler(t *testing.T, trigger SyncTrigger) http.Handler {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), Sync: trigger,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func postSync(h http.Handler, withAuth bool, headers map[string]string) *httptest.ResponseRecorder {
	req := newTestRequest(http.MethodPost, "http://domainhaven.test/api/sync")
	if withAuth {
		req.SetBasicAuth(testUser, testPassword)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPostSyncStartsSync(t *testing.T) {
	t.Parallel()
	// Arrange
	trigger := &stubTrigger{}
	h := syncHandler(t, trigger)

	// Act
	rec := postSync(h, true, map[string]string{"Sec-Fetch-Site": "same-origin"})

	// Assert
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"started"`) || trigger.calls != 1 {
		t.Fatalf("status = %d, body = %q, calls = %d", rec.Code, rec.Body.String(), trigger.calls)
	}
}

func TestPostSyncWhileRunningIsAConflict(t *testing.T) {
	t.Parallel()
	// Arrange
	h := syncHandler(t, &stubTrigger{err: dhsync.ErrBusy})

	// Act
	rec := postSync(h, true, nil)

	// Assert
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"running"`) {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPostSyncHidesUnexpectedErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	h := syncHandler(t, &stubTrigger{err: errors.New("internal detail /data")})

	// Act
	rec := postSync(h, true, nil)

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/data") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPostSyncNeedsAuthentication(t *testing.T) {
	t.Parallel()
	// Arrange
	trigger := &stubTrigger{}
	h := syncHandler(t, trigger)

	// Act
	rec := postSync(h, false, nil)

	// Assert
	if rec.Code != http.StatusUnauthorized || trigger.calls != 0 {
		t.Fatalf("status = %d, calls = %d", rec.Code, trigger.calls)
	}
}

func TestPostSyncFromForeignSiteIsRefused(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]string{
		"sec-fetch-site": {"Sec-Fetch-Site": "cross-site"},
		"origin":         {"Origin": "https://attacker.example"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			trigger := &stubTrigger{}
			h := syncHandler(t, trigger)

			// Act
			rec := postSync(h, true, headers)

			// Assert
			if rec.Code != http.StatusForbidden || trigger.calls != 0 {
				t.Fatalf("status = %d, calls = %d", rec.Code, trigger.calls)
			}
		})
	}
}

func TestSyncRouteIsAbsentWithoutScheduler(t *testing.T) {
	t.Parallel()
	// Arrange
	h := syncHandler(t, nil)

	// Act
	rec := postSync(h, true, nil)

	// Assert
	if rec.Code == http.StatusAccepted {
		t.Fatalf("status = %d", rec.Code)
	}
}

// newTestRequest gibt einem POST den Body {} mit application/json, wie ihn
// die Oberfläche sendet; andere Methoden bleiben ohne Body.
func newTestRequest(method, target string) *http.Request {
	if method != http.MethodPost {
		return httptest.NewRequest(method, target, nil)
	}
	req := httptest.NewRequest(method, target, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestPostRoutesWithoutStateRequireAnEmptyJSONBody(t *testing.T) {
	t.Parallel()
	// Arrange
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: NoAuth{}, UI: testUI(), Sync: &stubTrigger{},
		Calendar: &fakeCalendar{token: calendarTestToken}, Summary: &fakeSummary{key: summaryTestKey},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bodies := []struct {
		name, contentType, body string
		want                    int
	}{
		{"no content type", "", "{}", http.StatusUnsupportedMediaType},
		{"text", "text/plain", "{}", http.StatusUnsupportedMediaType},
		{"form", "application/x-www-form-urlencoded", "a=b", http.StatusUnsupportedMediaType},
		{"unknown field", "application/json", `{"a":1}`, http.StatusBadRequest},
		{"too large", "application/json", `{"a":"` + strings.Repeat("x", MaxBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, path := range []string{"/api/sync", "/api/calendar/reset", SummaryPath + "/key/reset"} {
		for _, b := range bodies {
			t.Run(path+" "+b.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "http://domainhaven.test"+path, strings.NewReader(b.body))
				if b.contentType != "" {
					req.Header.Set("Content-Type", b.contentType)
				}
				rec := httptest.NewRecorder()

				// Act
				h.ServeHTTP(rec, req)

				// Assert
				if rec.Code != b.want {
					t.Errorf("status = %d, want %d", rec.Code, b.want)
				}
			})
		}
	}
}
