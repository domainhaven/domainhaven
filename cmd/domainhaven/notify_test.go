package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
)

// fakeNtfy steht für einen ntfy-Server unter https://ntfy.test; es gibt
// keinen Netzzugriff. Jede andere URL ist ein Testfehler.
type fakeNtfy struct {
	t        *testing.T
	status   int
	mu       sync.Mutex
	requests []ntfyRequest
}

type ntfyRequest struct {
	URL  string
	Auth string
	Body map[string]any
}

func (f *fakeNtfy) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "ntfy.test" {
		f.t.Errorf("unexpected request to %s", req.URL)
	}
	// Die Frage beim Start, ob das Topic offen ist: geschützt, nicht gezählt
	if req.Method == http.MethodGet {
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: req}, nil
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		f.t.Error(err)
	}
	f.mu.Lock()
	f.requests = append(f.requests, ntfyRequest{URL: req.URL.String(), Auth: req.Header.Get("Authorization"), Body: body})
	f.mu.Unlock()
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: req}, nil
}

func ntfyEnv(t *testing.T, vars map[string]string, ntfy *fakeNtfy) (env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	e, stdout, stderr := fileEnv(vars, fakeRegistry(t))
	e.http = registrar.NewHTTPWith(ntfy, 5*time.Second, 0)
	return e, stdout, stderr
}

func TestNotifyTestSendsToTheConfiguredTopic(t *testing.T) {
	// Arrange
	ntfy := &fakeNtfy{t: t}
	e, stdout, stderr := ntfyEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_NTFY_URL": "https://ntfy.test/base",
		"DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic", "DOMAINHAVEN_NTFY_TOKEN": "tk_test-only-token",
		"DOMAINHAVEN_BASE_URL": "https://dh.example",
	}, ntfy)

	// Act
	code := run(context.Background(), []string{"notify-test"}, e)

	// Assert
	if code != 0 || !strings.Contains(stdout.String(), "test notification sent to https://ntfy.test/base") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	if len(ntfy.requests) != 1 {
		t.Fatalf("requests = %+v", ntfy.requests)
	}
	r := ntfy.requests[0]
	if r.URL != "https://ntfy.test/base/" || r.Auth != "Bearer tk_test-only-token" || r.Body["topic"] != "dh-test-topic" ||
		r.Body["title"] != "DomainHaven test notification" || r.Body["click"] != "https://dh.example/" {
		t.Errorf("request = %+v", r)
	}
	for _, leak := range []string{"tk_test-only-token", "dh-test-topic"} {
		if strings.Contains(stdout.String()+stderr.String(), leak) {
			t.Errorf("output contains %q", leak)
		}
	}
}

func TestNotifyTestReportsProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		vars   map[string]string
		status int
		want   string
	}{
		"off":        {vars: map[string]string{}, want: "notifications are off; set DOMAINHAVEN_NTFY_TOPIC"},
		"token file": {vars: map[string]string{"DOMAINHAVEN_NTFY_TOPIC": "t", "DOMAINHAVEN_NTFY_TOKEN_FILE": "/nonexistent/token"}, want: "ntfy token"},
		"refused":    {vars: map[string]string{"DOMAINHAVEN_NTFY_TOPIC": "t", "DOMAINHAVEN_NTFY_URL": "https://ntfy.test"}, status: http.StatusForbidden, want: "access token"},
		"bad config": {vars: map[string]string{"DOMAINHAVEN_NTFY_PRIORITY": "loud"}, want: "ntfy priority"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ntfy := &fakeNtfy{t: t, status: tc.status}
			tc.vars["DOMAINHAVEN_DATA_DIR"] = t.TempDir()
			e, _, stderr := ntfyEnv(t, tc.vars, ntfy)
			args := []string{"notify-test"}

			// Act
			code := run(context.Background(), args, e)

			// Assert
			if code != 1 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("code = %d, stderr = %q", code, stderr)
			}
		})
	}
}

func TestSyncNotifiesAFailedAccountOnce(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"rdap_enabled": false, "accounts": [{"id": "demo", "adapter": "fake"}, {"id": "down", "adapter": "broken", "label": "Down"}]}`)
	ntfy := &fakeNtfy{t: t}
	e, _, _ := ntfyEnv(t, map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_NTFY_URL": "https://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "t",
		"DOMAINHAVEN_NOTIFY_DAYS": "none"}, ntfy)

	// Act
	first := run(context.Background(), []string{"sync"}, e)
	second := run(context.Background(), []string{"sync"}, e)

	// Assert
	if first != 1 || second != 1 {
		t.Fatalf("exit codes = %d, %d", first, second)
	}
	if len(ntfy.requests) != 1 || ntfy.requests[0].Body["title"] != "Sync failed: Down" {
		t.Fatalf("requests = %+v", ntfy.requests)
	}
	data, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil || !strings.Contains(string(data), `"down"`) {
		t.Errorf("notifications.json = %s, %v", data, err)
	}
}

func TestServeLogsWhetherNotificationsAreOn(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	_, stopOff, logOff := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "none",
	}, internet, "-no-sync")
	stopOff()
	_, stopOn, logOn := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "debug",
		"DOMAINHAVEN_NTFY_TOPIC": "dh-secret-topic", "DOMAINHAVEN_NTFY_TOKEN": "tk_test-only-token", "DOMAINHAVEN_NOTIFY_DAYS": "7",
	}, internet, "-no-sync")
	stopOn()

	// Assert
	if !strings.Contains(logOff.String(), "notifications off") {
		t.Errorf("log without topic:\n%s", logOff)
	}
	on := logOn.String()
	if !strings.Contains(on, "notifications on") || !strings.Contains(on, "server=https://ntfy.sh") || !strings.Contains(on, "token=true") ||
		!strings.Contains(on, "days=[7]") || !strings.Contains(on, "set via DOMAINHAVEN_NTFY_TOKEN") {
		t.Errorf("log with topic:\n%s", on)
	}
	for _, leak := range []string{"dh-secret-topic", "tk_test-only-token"} {
		if strings.Contains(on, leak) {
			t.Errorf("log contains %q", leak)
		}
	}
}
