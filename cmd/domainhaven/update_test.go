package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/update"
)

const testBuildCommit = "0123456789abcdef0123456789abcdef01234567"

// withGitHubRelease lässt offlineInternet tag als neuestes Release melden.
func withGitHubRelease(t *testing.T, internet *offlineInternet, tag string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "latest.json")
	if err := os.WriteFile(path, []byte(`{"tag_name": "`+tag+`", "draft": false, "prerelease": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	internet.files[update.LatestURL] = path
}

func serveVars(dir string, extra map[string]string) map[string]string {
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func releaseBuild(version string) func(*env) {
	return func(e *env) {
		e.build = update.Build{Version: version, Commit: testBuildCommit, Date: "2026-12-04T10:00:00Z"}
	}
}

func TestFooterShowsLocalBuildWithoutAskingGitHub(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withGitHubRelease(t, internet, "v9.0.0")
	base, stop, _ := startServeWith(t, serveVars(t.TempDir(), nil), internet, nil, "--no-sync")

	// Act
	status, footer := call(t, http.MethodGet, base+"/footer.md", "")

	// Assert
	if status != http.StatusOK || !strings.Contains(footer, "<span>DomainHaven dev</span>") || strings.Contains(footer, "Update available") {
		t.Fatalf("status = %d, footer = %s", status, footer)
	}
	if !strings.Contains(footer, "footer-note") {
		t.Fatalf("footer note missing: %s", footer)
	}
	stop()
	for _, u := range internet.unexpected() {
		if strings.Contains(u, "api.github.com") {
			t.Fatalf("dev build asked GitHub: %s", u)
		}
	}
}

func TestFooterShowsUpdateForReleaseBuild(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withGitHubRelease(t, internet, "v0.2.0")
	dir := t.TempDir()
	base, stop, _ := startServeWith(t, serveVars(dir, nil), internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()

	// Act
	footer := waitFor(t, base+"/footer.md", "Update available")

	// Assert
	for _, want := range []string{
		`<a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" title="Release notes of this version">DomainHaven 0.1.0</a>`,
		`<a href="https://github.com/domainhaven/domainhaven/commit/` + testBuildCommit + `"`,
		`<code>0123456</code>`,
		`<p class="footer-update">Update available: <a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0"`,
	} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer lacks %s:\n%s", want, footer)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "update-check.json")); err != nil {
		t.Errorf("cache file: %v", err)
	}
}

func TestFooterUpToDateReleaseStaysPlain(t *testing.T) {
	internet := newOfflineInternet(t)
	withGitHubRelease(t, internet, "v0.2.0")
	dir := t.TempDir()
	base, stop, _ := startServeWith(t, serveVars(dir, nil), internet, releaseBuild("0.2.0"), "--no-sync")
	defer stop()

	waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), `"latest": "0.2.0"`)
	_, footer := call(t, http.MethodGet, base+"/footer.md", "")

	if !strings.Contains(footer, "DomainHaven 0.2.0") || strings.Contains(footer, "footer-update") {
		t.Fatalf("footer = %s", footer)
	}
}

func TestUpdateCheckCanBeSwitchedOff(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	delete(internet.files, update.LatestURL)
	dir := t.TempDir()
	base, stop, stderr := startServeWith(t, serveVars(dir, map[string]string{"DOMAINHAVEN_UPDATE_CHECK": "false"}),
		internet, releaseBuild("0.1.0"), "--no-sync")

	// Act
	_, footer := call(t, http.MethodGet, base+"/footer.md", "")
	stop()

	// Assert
	if !strings.Contains(footer, "DomainHaven 0.1.0") || strings.Contains(footer, "footer-update") {
		t.Fatalf("footer = %s", footer)
	}
	if !strings.Contains(stderr.String(), "update check off") {
		t.Fatalf("log lacks the switched-off line:\n%s", stderr)
	}
	for _, u := range internet.unexpected() {
		if strings.Contains(u, "api.github.com") {
			t.Fatalf("asked GitHub although switched off: %s", u)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "update-check.json")); err == nil {
		t.Fatal("cache file written although switched off")
	}
}

func TestUpdateNotificationGoesToNtfyOnce(t *testing.T) {
	// Arrange
	ntfy := &fakeNtfy{t: t}
	dir := t.TempDir()
	e, _, _ := ntfyEnv(t, serveVars(dir, map[string]string{
		"DOMAINHAVEN_NTFY_URL": "https://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic",
	}), ntfy)
	e.build = update.Build{Version: "0.1.0"}
	a, err := setup("serve", nil, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := newUpdateChecker(a, e.buildInfo(), "")

	// Act: OnNew direkt; dass es einmal je Version läuft, prüft das Paket update
	err = c.OnNew(context.Background(), update.Release{Version: "0.2.0", URL: update.ReleaseURL("0.2.0")})

	// Assert
	if err != nil || len(ntfy.requests) != 1 {
		t.Fatalf("err = %v, requests = %+v", err, ntfy.requests)
	}
	if body := ntfy.requests[0].Body; body["title"] != "DomainHaven 0.2.0 is available" ||
		body["click"] != "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0" {
		t.Fatalf("body = %+v", body)
	}
}

func TestNoUpdateCheckerForNightly(t *testing.T) {
	e, _, _ := fileEnv(serveVars(t.TempDir(), nil), fakeRegistry(t))
	a, err := setup("serve", nil, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := newUpdateChecker(a, update.Build{Version: "nightly", Commit: testBuildCommit}, ""); c != nil {
		t.Fatal("nightly build got an update checker")
	}
}

func waitForFile(t *testing.T, path, want string) {
	t.Helper()
	for range 250 {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never contained %s", path, want)
}
