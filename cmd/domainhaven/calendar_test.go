package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/calendar"
)

func calendarDir(t *testing.T) string {
	t.Helper()
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "rdap_enabled": false}`)
	stored := `{"schema_version": 2, "domains": [
		{"name": "beispiel.de", "source": "manual", "expires": "2027-03-01T00:00:00Z"},
		{"name": "alt.example", "source": "manual", "expires": "2027-04-01T00:00:00Z", "archived_at": "2026-11-01T00:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(dir, "domains.json"), []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestServeOffersTheCalendarFeedWithASecretLink(t *testing.T) {
	// Arrange
	dir := calendarDir(t)
	base, stop, stderr := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
		"DOMAINHAVEN_NOTIFY_DAYS": "14,2",
	}, newOfflineInternet(t), "-no-sync")

	// Act: ein GET legt keinen Link an, erst POST /api/calendar/reset
	emptyStatus, empty := call(t, http.MethodGet, base+"/api/calendar", "")
	_, statErr := os.Stat(filepath.Join(dir, calendar.TokenFile))
	if emptyStatus != http.StatusOK || empty != "{}\n" || !errors.Is(statErr, os.ErrNotExist) {
		stop()
		t.Fatalf("GET /api/calendar before a link exists = %d %q, stat = %v", emptyStatus, empty, statErr)
	}
	status, body := call(t, http.MethodPost, base+"/api/calendar/reset", "{}")
	var link struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(body), &link); err != nil || status != http.StatusOK {
		stop()
		t.Fatalf("GET /api/calendar = %d %q (%v)", status, body, err)
	}
	token := strings.TrimPrefix(link.Path, "calendar.ics?token=")
	feedStatus, feed := anonymous(t, http.MethodGet, base+"/"+link.Path, nil)
	noTokenStatus, _ := anonymous(t, http.MethodGet, base+"/calendar.ics", nil)

	// Ein neuer Link aus einem zweiten Prozess gilt sofort
	e, stdout, cliErr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))
	code := run(context.Background(), []string{"calendar-reset"}, e)
	oldStatus, _ := anonymous(t, http.MethodGet, base+"/"+link.Path, nil)
	stop()

	// Assert
	if feedStatus != http.StatusOK || !strings.Contains(feed, "UID:expiry-beispiel.de@domainhaven") {
		t.Errorf("feed = %d:\n%s", feedStatus, feed)
	}
	if strings.Contains(feed, "alt.example") {
		t.Error("archived domain in the feed")
	}
	if !strings.Contains(feed, "TRIGGER:-P13DT15H") || !strings.Contains(feed, "TRIGGER:-P1DT15H") {
		t.Errorf("alarms do not follow DOMAINHAVEN_NOTIFY_DAYS:\n%s", feed)
	}
	if noTokenStatus != http.StatusUnauthorized {
		t.Errorf("feed without token or credentials = %d, want 401", noTokenStatus)
	}
	if code != 0 {
		t.Fatalf("calendar-reset exited with %d: %s", code, cliErr.String())
	}
	if oldStatus != http.StatusForbidden {
		t.Errorf("old link after calendar-reset = %d, want 403", oldStatus)
	}
	for name, out := range map[string]string{"serve log": stderr.String(), "calendar-reset stdout": stdout.String(), "calendar-reset stderr": cliErr.String()} {
		if strings.Contains(out, token) {
			t.Errorf("%s contains the token", name)
		}
	}
	if !strings.Contains(stdout.String(), "new calendar link created") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if !strings.Contains(cliErr.String(), calendar.AuditReset) {
		t.Errorf("calendar-reset not in the audit log:\n%s", cliErr.String())
	}
}

func TestCalendarResetReportsABrokenDataDirectory(t *testing.T) {
	dir := dataDirWithConfig(t, `{}`)
	if err := os.Mkdir(filepath.Join(dir, calendar.TokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	e, _, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))
	if code := run(context.Background(), []string{"calendar-reset"}, e); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "domainhaven calendar-reset:") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestCalendarResetRefusesUnknownFlags(t *testing.T) {
	e, _, _ := testEnv(nil)
	if code := run(context.Background(), []string{"calendar-reset", "-bogus"}, e); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}
