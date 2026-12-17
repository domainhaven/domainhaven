package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/summary"
)

func TestServeOffersTheSummaryWithAKeyForDashboards(t *testing.T) {
	// Arrange: calendarDir hat eine aktive und eine archivierte Domain
	dir := calendarDir(t)
	base, stop, stderr := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}, newOfflineInternet(t), "-no-sync")

	// Act: ein GET legt keinen Schlüssel an, erst POST /api/summary/key/reset
	emptyStatus, empty := call(t, http.MethodGet, base+"/api/summary/key", "")
	if emptyStatus != http.StatusOK || empty != "{}\n" {
		stop()
		t.Fatalf("GET /api/summary/key before a key exists = %d %q", emptyStatus, empty)
	}
	status, body := call(t, http.MethodPost, base+"/api/summary/key/reset", "{}")
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &key); err != nil || status != http.StatusOK || key.Key == "" {
		stop()
		t.Fatalf("GET /api/summary/key = %d %q (%v)", status, body, err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + key.Key}
	withKeyStatus, withKey := anonymous(t, http.MethodGet, base+"/api/summary", bearer)
	basicStatus, _ := call(t, http.MethodGet, base+"/api/summary", "")
	noKeyStatus, _ := anonymous(t, http.MethodGet, base+"/api/summary", nil)

	// Ein neuer Schlüssel aus einem zweiten Prozess gilt sofort
	e, stdout, cliErr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))
	code := run(context.Background(), []string{summary.ResetCommand}, e)
	oldStatus, _ := anonymous(t, http.MethodGet, base+"/api/summary", bearer)
	stop()

	// Assert
	if withKeyStatus != http.StatusOK || !strings.Contains(withKey, `"domains":1,`) || !strings.Contains(withKey, `"state":"none"`) {
		t.Errorf("summary with the key = %d %s", withKeyStatus, withKey)
	}
	if basicStatus != http.StatusOK {
		t.Errorf("summary with Basic Auth = %d, want 200", basicStatus)
	}
	if noKeyStatus != http.StatusUnauthorized {
		t.Errorf("summary without key or credentials = %d, want 401", noKeyStatus)
	}
	if code != 0 {
		t.Fatalf("%s exited with %d: %s", summary.ResetCommand, code, cliErr.String())
	}
	if oldStatus != http.StatusUnauthorized {
		t.Errorf("old key after %s = %d, want 401", summary.ResetCommand, oldStatus)
	}
	for name, out := range map[string]string{"serve log": stderr.String(), "stdout": stdout.String(), "stderr": cliErr.String()} {
		if strings.Contains(out, key.Key) {
			t.Errorf("%s contains the key", name)
		}
	}
	if !strings.Contains(stdout.String(), "new summary key created") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if !strings.Contains(cliErr.String(), summary.AuditReset) {
		t.Errorf("%s not in the audit log:\n%s", summary.ResetCommand, cliErr.String())
	}
}

func TestSummaryKeyResetReportsABrokenDataDirectory(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{}`)
	if err := os.Mkdir(filepath.Join(dir, summary.KeyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	e, _, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))

	// Act
	code := run(context.Background(), []string{summary.ResetCommand}, e)

	// Assert
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "domainhaven "+summary.ResetCommand+":") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestSummaryKeyResetRefusesUnknownFlags(t *testing.T) {
	e, _, _ := testEnv(nil)
	if code := run(context.Background(), []string{summary.ResetCommand, "-bogus"}, e); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}
