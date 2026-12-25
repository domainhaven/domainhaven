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

	"github.com/domainhaven/domainhaven/notice"
)

// fakeNotices merkt sich die weggeklickten Kennungen.
type fakeNotices struct {
	list      []notice.Notice
	listErr   error
	dismissed []string
	err       error
}

func (f *fakeNotices) List(context.Context) ([]notice.Notice, error) { return f.list, f.listErr }

func (f *fakeNotices) Dismiss(_ context.Context, ids []string) ([]notice.Notice, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.dismissed = append(f.dismissed, ids...)
	return nil, nil
}

func noticesHandler(t *testing.T, n Notices) (http.Handler, *strings.Builder) {
	t.Helper()
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{}, Auth: calendarBasicAuth(t), UI: testUI(), Notices: n,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

func noticesDo(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://domainhaven.test"+target, strings.NewReader(body))
	req.SetBasicAuth(testUser, testPassword)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestListNoticesSendsNoticesAndTexts(t *testing.T) {
	t.Parallel()
	// Arrange
	f := &fakeNotices{list: []notice.Notice{{ID: "sync:inwx-main:never", Kind: notice.KindSync, Level: notice.LevelAlarm, Title: "Sync failed: inwx-main"}}}
	h, _ := noticesHandler(t, f)

	// Act
	rec := noticesDo(h, http.MethodGet, "/api/notices", "")
	var got struct {
		Notices []notice.Notice   `json:"notices"`
		Texts   map[string]string `json:"texts"`
	}
	err := json.Unmarshal(rec.Body.Bytes(), &got)

	// Assert
	if rec.Code != http.StatusOK || err != nil || len(got.Notices) != 1 || got.Notices[0].ID != "sync:inwx-main:never" || got.Texts["dismiss"] == "" {
		t.Fatalf("GET /api/notices = %d %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestListNoticesSendsAnEmptyListAsArray(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := noticesHandler(t, &fakeNotices{})

	// Act
	rec := noticesDo(h, http.MethodGet, "/api/notices", "")

	// Assert
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"notices":[]`) {
		t.Fatalf("GET /api/notices = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDismissNotices(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		body   string
		status int
	}{
		{"dismissed", nil, `{"ids": ["update:0.2.0"]}`, http.StatusOK},
		{"unknown notice", notice.ErrNoNotice, `{"ids": ["x"]}`, http.StatusNotFound},
		{"too many", notice.ErrTooMany, `{"ids": ["x"]}`, http.StatusBadRequest},
		{"store fails", errors.New("disk full"), `{"ids": ["x"]}`, http.StatusInternalServerError},
		{"unknown field", nil, `{"id": "x"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			f := &fakeNotices{err: c.err}
			h, logs := noticesHandler(t, f)

			// Act
			rec := noticesDo(h, http.MethodPost, "/api/notices/dismiss", c.body)

			// Assert
			if rec.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, c.status, rec.Body.String())
			}
			if c.status == http.StatusOK && (len(f.dismissed) != 1 || !strings.Contains(rec.Body.String(), `"notices":[]`)) {
				t.Errorf("dismissed = %v, body %s", f.dismissed, rec.Body.String())
			}
			if c.status == http.StatusInternalServerError && (strings.Contains(rec.Body.String(), "disk full") || !strings.Contains(logs.String(), "disk full")) {
				t.Errorf("body %s; log %s", rec.Body.String(), logs.String())
			}
		})
	}
}

func TestListNoticesHidesTheReasonOfAnError(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := noticesHandler(t, &fakeNotices{listErr: errors.New("notices.json: permission denied")})

	// Act
	rec := noticesDo(h, http.MethodGet, "/api/notices", "")

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "permission") || !strings.Contains(logs.String(), "permission") {
		t.Fatalf("status = %d, body = %s, log = %s", rec.Code, rec.Body.String(), logs.String())
	}
}

func TestNoticesNeedSignIn(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := noticesHandler(t, &fakeNotices{})
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/notices", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}
