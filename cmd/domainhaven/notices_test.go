package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/update"
)

// noticesDir ist ein Datenverzeichnis mit einer Domain, die in zehn Tagen
// abläuft, und einem Konto, dessen Sync gescheitert ist.
func noticesDir(t *testing.T) string {
	t.Helper()
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "rdap_enabled": false}`)
	expires := time.Now().UTC().Add(10 * 24 * time.Hour).Format(time.RFC3339)
	stored := `{"schema_version": 2, "domains": [{"name": "soon.example", "account": "inwx-main", "source": "api", "expires": "` + expires + `"}],
		"accounts": [{"id": "inwx-main", "adapter": "inwx", "last_attempt": "2026-12-04T08:00:00Z", "error": "login failed", "domains": 0}]}`
	if err := os.WriteFile(filepath.Join(dir, "domains.json"), []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// noticeIDs liest die Kennungen aus einer Antwort von /api/notices.
func noticeIDs(t *testing.T, body string) []string {
	t.Helper()
	var got struct {
		Notices []struct {
			ID string `json:"id"`
		} `json:"notices"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	ids := make([]string, 0, len(got.Notices))
	for _, n := range got.Notices {
		ids = append(ids, n.ID)
	}
	return ids
}

// TestNoticesFollowSignInAndEnv prüft die drei Fälle der Sichtbarkeit von
// Ende zu Ende: mit Anmeldung alles, ohne Anmeldung in prod nur Abläufe und
// Syncs, ohne Anmeldung in dev alles.
func TestNoticesFollowSignInAndEnv(t *testing.T) {
	cases := []struct {
		name string
		vars map[string]string
		all  bool
	}{
		{"signed in", map[string]string{"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password"}, true},
		{"no sign-in in prod", map[string]string{"DOMAINHAVEN_AUTH": "none"}, false},
		{"no sign-in in dev", map[string]string{"DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_ENV": "dev"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			internet := newOfflineInternet(t)
			withSecurityFixtures(t, internet)
			dir := noticesDir(t)
			vars := map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_UPDATE_CHECK": "all"}
			for k, v := range c.vars {
				vars[k] = v
			}
			base, stop, _ := startServeWith(t, vars, internet, releaseBuild("0.1.0"), "--no-sync")
			defer stop()
			waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), "CVE-2026-2222")

			// Act
			status, body := call(t, http.MethodGet, base+"/api/notices", "")
			_, overview := call(t, http.MethodGet, base+"/pages/overview.md", "")

			// Assert
			if status != http.StatusOK {
				t.Fatalf("GET /api/notices = %d %s", status, body)
			}
			ids := strings.Join(noticeIDs(t, body), " ")
			for _, want := range []string{"expiry:soon.example:", "sync:inwx-main:never"} {
				if !strings.Contains(ids, want) {
					t.Errorf("notices lack %q: %s", want, ids)
				}
			}
			instance := []string{"update:0.1.1", "security:GHSA-aaaa-bbbb-cccc", "security:CVE-2026-2222"}
			for _, id := range instance {
				if got := strings.Contains(ids, id); got != c.all {
					t.Errorf("notice %q shown = %v, want %v: %s", id, got, c.all, ids)
				}
			}
			if !c.all {
				for _, leak := range []string{"0.1.0", "0.1.1", "GHSA", "CVE-", "vulnerab", "Security", "is available", "release"} {
					if strings.Contains(body, leak) {
						t.Errorf("/api/notices contains %q:\n%s", leak, body)
					}
				}
			}
			// Die erzeugte Seite trägt nur den leeren Abschnitt, nie einen Hinweis
			if !strings.Contains(overview, "data-dh-notices") {
				t.Errorf("overview lacks the notices section:\n%s", overview)
			}
			for _, leak := range []string{"GHSA", "CVE-", "is available", "Sync failed"} {
				if strings.Contains(overview, leak) {
					t.Errorf("overview contains %q", leak)
				}
			}
		})
	}
}

func TestDismissedNoticeStaysAwayAndForbiddenOnesCannotBeDismissed(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withSecurityFixtures(t, internet)
	dir := noticesDir(t)
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_UPDATE_CHECK": "all"}
	base, stop, _ := startServeWith(t, vars, internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()
	waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), "CVE-2026-2222")

	// Act
	forbidden, _ := call(t, http.MethodPost, base+"/api/notices/dismiss", `{"ids": ["security:GHSA-aaaa-bbbb-cccc", "update:0.1.1"]}`)
	dismissed, after := call(t, http.MethodPost, base+"/api/notices/dismiss", `{"ids": ["sync:inwx-main:never"]}`)
	_, listed := call(t, http.MethodGet, base+"/api/notices", "")
	state, err := os.ReadFile(filepath.Join(dir, "notices.json"))

	// Assert
	if forbidden != http.StatusNotFound {
		t.Errorf("dismissing notices this instance does not show = %d, want 404", forbidden)
	}
	if dismissed != http.StatusOK || strings.Contains(after, "sync:inwx-main") || strings.Contains(listed, "sync:inwx-main") {
		t.Errorf("dismiss = %d %s; list afterwards %s", dismissed, after, listed)
	}
	if !strings.Contains(listed, "expiry:soon.example:") {
		t.Errorf("the other notice went too: %s", listed)
	}
	if err != nil || !strings.Contains(string(state), "sync:inwx-main:never") || strings.Contains(string(state), "GHSA") {
		t.Errorf("notices.json = %s, %v", state, err)
	}
}

// TestImageFindingsShowWithUpdateCheckOff prüft von Ende zu Ende: ohne
// Update-Check fragt die Instanz GitHub nicht, zeigt aber die Funde, die das
// Image mitbringt, mit dem Datum des Builds.
func TestImageFindingsShowWithUpdateCheckOff(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	writeImageScan(t, `{"version": "2.1.0", "runs": [{"results": [
		{"ruleId": "CVE-2026-2222", "message": {"text": "Package: stdlib\nInstalled Version: v1.27.0\nSeverity: HIGH\nFixed Version: 1.27.1"}},
		{"ruleId": "CVE-2026-3333", "message": {"text": "Package: stdlib\nSeverity: MEDIUM"}}]}]}`)
	sbom := `{"spdxVersion": "SPDX-2.3", "creationInfo": {"created": "2026-12-02T05:00:00Z"}}`
	if err := os.WriteFile(filepath.Join(sbomDir, update.SBOMFile), []byte(sbom), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := noticesDir(t)
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_UPDATE_CHECK": "off",
		"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password"}
	base, stop, logs := startServeWith(t, vars, internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()

	// Act
	status, body := call(t, http.MethodGet, base+"/api/notices", "")

	// Assert
	if status != http.StatusOK {
		t.Fatalf("GET /api/notices = %d %s", status, body)
	}
	ids := strings.Join(noticeIDs(t, body), " ")
	if !strings.Contains(ids, "security:CVE-2026-2222") || strings.Contains(ids, "CVE-2026-3333") || strings.Contains(ids, "update:") {
		t.Errorf("notices = %s", ids)
	}
	for _, want := range []string{"fixed upstream in 1.27.1", "Known vulnerabilities as of 2 Dec 2026, when this image was built."} {
		if !strings.Contains(body, want) {
			t.Errorf("/api/notices lacks %q:\n%s", want, body)
		}
	}
	if !strings.Contains(logs.String(), "known_up_to=2026-12-02") {
		t.Errorf("log lacks the build date of the findings:\n%s", logs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "update-check.json")); err == nil {
		t.Error("update check ran although it is off")
	}
}
