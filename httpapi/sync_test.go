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
	req := httptest.NewRequest(http.MethodPost, "http://domainhaven.test/api/sync", nil)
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
	// Arrange
	h := syncHandler(t, nil)

	// Act
	rec := postSync(h, true, nil)

	// Assert
	if rec.Code == http.StatusAccepted {
		t.Fatalf("status = %d", rec.Code)
	}
}
