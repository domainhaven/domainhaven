package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// auditLines sind die Zeilen des Audit-Logs in out, je Aktion.
func auditLines(out string) map[string][]string {
	lines := map[string][]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.Contains(line, "audit=true") {
			continue
		}
		_, rest, _ := strings.Cut(line, "action=")
		action, _, _ := strings.Cut(rest, " ")
		lines[action] = append(lines[action], line)
	}
	return lines
}

// Mit der Logstufe, die prod ohne DOMAINHAVEN_LOG_LEVEL hat, steht jede
// Änderung im Log; Sync-Läufe und Nachschlagen stehen dort nicht.
func TestServeLogsEveryChangeAtTheDefaultLogLevel(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "accounts": [{"id": "demo", "adapter": "fake"}]}`)
	base, stop, stderr := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_LOG_LEVEL": "",
		"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}, newOfflineInternet(t))
	waitFor(t, base+"/pages/overview.md", "fixture&#46;example")

	// Act
	steps := []struct {
		path, body string
		want       int
	}{
		{"/api/accounts", `{"id": "hetzner", "adapter": "manual", "label": "Hetzner"}`, http.StatusCreated},
		{"/api/accounts/hetzner", `{"adapter": "manual", "label": "Hetzner Online"}`, http.StatusOK},
		{"/api/domains/lookup", `{"domain": "example-com.test"}`, http.StatusOK},
		{"/api/domains", `{"domain": "example-com.test", "account": "Hetzner"}`, http.StatusCreated},
		{"/api/domains/example-com.test/archive", `{}`, http.StatusOK},
		{"/api/domains/example-com.test/restore", `{}`, http.StatusOK},
		{"/api/calendar/reset", `{}`, http.StatusOK},
		{"/api/accounts/hetzner/delete", `{}`, http.StatusOK},
		// Eine abgelehnte Änderung steht als Fehlschlag im Log
		{"/api/accounts/nope/delete", `{}`, http.StatusNotFound},
	}
	for _, s := range steps {
		if status, body := call(t, http.MethodPost, base+s.path, s.body); status != s.want {
			stop()
			t.Fatalf("POST %s = %d %s, want %d", s.path, status, body, s.want)
		}
	}
	stop()

	// Assert
	out := stderr.String()
	lines := auditLines(out)
	for _, action := range []string{
		"account.add", "account.update", "domain.add", "domain.archive", "domain.restore", "calendar.link_renewed",
	} {
		if len(lines[action]) != 1 || !strings.Contains(lines[action][0], "level=INFO") || !strings.Contains(lines[action][0], "outcome=success") {
			t.Errorf("want one line for %s at INFO with outcome=success, got %q", action, lines[action])
		}
	}
	removed := lines["account.remove"]
	if len(removed) != 2 || !strings.Contains(removed[0], "outcome=success") ||
		!strings.Contains(removed[1], "level=WARN") || !strings.Contains(removed[1], "outcome=failure") {
		t.Errorf("want account.remove once with success and once with failure at WARN, got %q", removed)
	}
	for action := range lines {
		if strings.HasPrefix(action, "sync.") || action == "domain.lookup" {
			t.Errorf("%s is in the log below its level: %q", action, lines[action])
		}
	}
	// Die Stufe ist wirklich warn: keine Zeile je Anfrage
	if strings.Contains(out, `msg="http request"`) {
		t.Errorf("the log has lines at INFO that are not audit lines:\n%s", out)
	}
}

// calendar-reset hat keinen laufenden Server; die Zeile steht auch dort mit
// der Stufe von prod im Log.
func TestCalendarResetIsLoggedAtTheDefaultLogLevel(t *testing.T) {
	// Arrange
	e, _, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": calendarDir(t), "DOMAINHAVEN_LOG_LEVEL": ""}, fakeRegistry(t))

	// Act
	code := run(context.Background(), []string{"calendar-reset"}, e)

	// Assert
	if code != 0 {
		t.Fatalf("calendar-reset exited with %d: %s", code, stderr.String())
	}
	lines := auditLines(stderr.String())["calendar.link_renewed"]
	if len(lines) != 1 || !strings.Contains(lines[0], "outcome=success") {
		t.Errorf("want one line for calendar.link_renewed, got %q in:\n%s", lines, stderr.String())
	}
}
