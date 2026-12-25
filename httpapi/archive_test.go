package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// stubArchiver merkt sich die Aufrufe und liefert ein festes Ergebnis.
type stubArchiver struct {
	err   error
	calls []string
}

func (s *stubArchiver) SetArchived(_ context.Context, name string, archived bool) (dhsync.ArchiveResult, error) {
	action := "restore"
	if archived {
		action = "archive"
	}
	s.calls = append(s.calls, action+" "+name)
	if s.err != nil {
		return dhsync.ArchiveResult{}, s.err
	}
	res := dhsync.ArchiveResult{Domain: name, Archived: archived, Records: 1}
	if archived {
		at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
		res.ArchivedAt = &at
	}
	return res, nil
}

func archiveHandler(t *testing.T, a Archiver) (http.Handler, *strings.Builder) {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), Archive: a,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

func TestArchiveAndRestoreAnswerWithTheNewState(t *testing.T) {
	t.Parallel()
	// Arrange
	a := &stubArchiver{}
	h, _ := archiveHandler(t, a)

	// Act
	archived := do(h, request{path: "/api/domains/old.example/archive", body: "{}"})
	restored := do(h, request{path: "/api/domains/old.example/restore", body: "{}"})

	// Assert
	if archived.Code != http.StatusOK || restored.Code != http.StatusOK {
		t.Fatalf("status = %d, %d", archived.Code, restored.Code)
	}
	var got dhsync.ArchiveResult
	if err := json.Unmarshal(archived.Body.Bytes(), &got); err != nil || !got.Archived || got.ArchivedAt == nil || got.Domain != "old.example" {
		t.Errorf("archive body = %s (%v)", archived.Body, err)
	}
	if !strings.Contains(restored.Body.String(), `"archived":false`) || strings.Contains(restored.Body.String(), "archived_at") {
		t.Errorf("restore body = %s", restored.Body)
	}
	if strings.Join(a.calls, ",") != "archive old.example,restore old.example" {
		t.Errorf("calls = %v", a.calls)
	}
}

func TestArchiveRefusesUnsafeRequests(t *testing.T) {
	t.Parallel()
	// Arrange
	a := &stubArchiver{}
	h, _ := archiveHandler(t, a)
	cases := []struct {
		name string
		req  request
		want int
	}{
		{"no auth", request{path: "/api/domains/x.example/archive", body: "{}", noAuth: true}, http.StatusUnauthorized},
		{"form post", request{path: "/api/domains/x.example/archive", body: "a=b", contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		{"cross origin", request{path: "/api/domains/x.example/archive", body: "{}", headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		{"unknown field", request{path: "/api/domains/x.example/restore", body: `{"x":1}`}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			rec := do(h, tc.req)

			// Assert
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
	if len(a.calls) != 0 {
		t.Errorf("archiver called: %v", a.calls)
	}
}

func TestArchiveErrorsAreMappedAndInternalDetailsHidden(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"unknown domain", dhsync.ErrDomainNotFound, http.StatusNotFound},
		{"store failure", errors.New("disk full at /data/domains.json"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			h, logs := archiveHandler(t, &stubArchiver{err: tc.err})

			// Act
			rec := do(h, request{path: "/api/domains/x.example/archive", body: "{}"})

			// Assert
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
			if strings.Contains(rec.Body.String(), "/data") {
				t.Errorf("body leaks details: %s", rec.Body)
			}
			if tc.want == http.StatusInternalServerError && !strings.Contains(logs.String(), "disk full") {
				t.Errorf("log lacks the reason: %s", logs)
			}
		})
	}
}

func TestArchiveRoutesAreAbsentWithoutService(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := archiveHandler(t, nil)

	// Act
	rec := do(h, request{path: "/api/domains/x.example/archive", body: "{}"})

	// Assert
	if rec.Code == http.StatusOK {
		t.Errorf("status = %d, want the route to be absent", rec.Code)
	}
}

func (s *stubArchiver) ArchiveAccount(_ context.Context, id string) (dhsync.AccountArchiveResult, error) {
	s.calls = append(s.calls, "account "+id)
	if s.err != nil {
		return dhsync.AccountArchiveResult{}, s.err
	}
	return dhsync.AccountArchiveResult{Account: id, Domains: 2}, nil
}

func TestArchiveAccountAnswersAndMapsErrors(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err    error
		status int
		body   string
	}{
		"success":        {nil, http.StatusOK, `"domains":2`},
		"configured":     {dhsync.ErrAccountConfigured, http.StatusConflict, "still configured"},
		"unknown":        {dhsync.ErrNoUnconfiguredAccount, http.StatusNotFound, "no unconfigured account"},
		"internal error": {errors.New("disk at /data"), http.StatusInternalServerError, "Internal Server Error"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			a := &stubArchiver{err: c.err}
			h, _ := archiveHandler(t, a)

			// Act
			got := do(h, request{path: "/api/accounts/old/archive", body: "{}"})

			// Assert
			if got.Code != c.status || !strings.Contains(got.Body.String(), c.body) || strings.Contains(got.Body.String(), "/data") {
				t.Errorf("answer = %d %s", got.Code, got.Body)
			}
			if strings.Join(a.calls, ",") != "account old" {
				t.Errorf("calls = %v", a.calls)
			}
		})
	}
}

func TestArchiveAccountRefusesABodyThatIsNotAnEmptyObject(t *testing.T) {
	t.Parallel()
	// Arrange
	a := &stubArchiver{}
	h, _ := archiveHandler(t, a)

	// Act
	got := do(h, request{path: "/api/accounts/old/archive", body: `{"x":1}`})

	// Assert
	if got.Code != http.StatusBadRequest || len(a.calls) != 0 {
		t.Errorf("answer = %d, calls = %v", got.Code, a.calls)
	}
}
