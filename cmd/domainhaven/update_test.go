package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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

// withSecurityFixtures lässt offlineInternet für 0.1.0 eine Advisory und
// Funde melden; das neueste Release 0.1.1 hat keine Funde mehr.
func withSecurityFixtures(t *testing.T, internet *offlineInternet) {
	t.Helper()
	dir := t.TempDir()
	const api = "https://api.github.com/repos/domainhaven/domainhaven"
	files := map[string]string{
		update.LatestURL:              `{"tag_name": "v0.1.1", "assets": [{"id": 8, "name": "vulnerabilities.json"}]}`,
		api + "/releases/tags/v0.1.0": `{"tag_name": "v0.1.0", "assets": [{"id": 7, "name": "vulnerabilities.json"}]}`,
		api + "/releases/assets/7":    `{"schema_version": 1, "version": "0.1.0", "findings": [{"id": "CVE-2026-2222", "severity": "HIGH", "package": "stdlib"}, {"id": "CVE-2026-3333", "severity": "MEDIUM", "package": "stdlib"}]}`,
		api + "/releases/assets/8":    `{"schema_version": 1, "version": "0.1.1", "findings": []}`,
		api + "/security-advisories?state=published&per_page=100": `[{"ghsa_id": "GHSA-aaaa-bbbb-cccc", "summary": "Session cookie leaks", "severity": "high",
			"vulnerabilities": [{"vulnerable_version_range": "< 0.1.1", "patched_versions": "0.1.1"}]}]`,
	}
	i := 0
	for url, body := range files {
		i++
		path := filepath.Join(dir, strconv.Itoa(i)+".json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		internet.files[url] = path
	}
}

func TestFooterShowsSecurityNotices(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withSecurityFixtures(t, internet)
	base, stop, _ := startServeWith(t, serveVars(t.TempDir(), nil), internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()

	// Act
	footer := waitFor(t, base+"/footer.md", "known vulnerabilities")

	// Assert
	for _, want := range []string{
		`<p class="footer-update">Update available:`,
		`<p class="footer-alert"><a href="https://github.com/domainhaven/domainhaven/security/advisories/GHSA-aaaa-bbbb-cccc" title="GHSA-aaaa-bbbb-cccc: Session cookie leaks">Security update available: fixed in 0.1.1</a></p>`,
		`<p class="footer-alert"><a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" title="Vulnerability scan of this version (vulnerabilities.json in the release)">2 known vulnerabilities (1 high)</a> – fixed in <a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.1.1"`,
	} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer lacks %s:\n%s", want, footer)
		}
	}
}

func TestSecurityNotificationGoesToNtfy(t *testing.T) {
	// Arrange
	ntfy := &fakeNtfy{t: t}
	e, _, _ := ntfyEnv(t, serveVars(t.TempDir(), map[string]string{
		"DOMAINHAVEN_NTFY_URL": "https://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic",
	}), ntfy)
	e.build = update.Build{Version: "0.1.0"}
	a, err := setup("serve", nil, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := newUpdateChecker(a, e.buildInfo(), "")

	// Act: OnSecurity direkt; dass es je Befund einmal läuft, prüft das Paket update
	err = c.OnSecurity(context.Background(), []update.Notice{
		{ID: "GHSA-aaaa-bbbb-cccc", Severity: "HIGH", Summary: "Session cookie leaks", URL: "https://github.com/domainhaven/domainhaven/security/advisories/GHSA-aaaa-bbbb-cccc"},
		{ID: "CVE-2026-2222", Severity: "HIGH", Summary: "stdlib", FixedIn: "0.1.1"},
	})

	// Assert
	if err != nil || len(ntfy.requests) != 1 {
		t.Fatalf("err = %v, requests = %+v", err, ntfy.requests)
	}
	if body := ntfy.requests[0].Body; body["title"] != "Security notice for DomainHaven 0.1.0" ||
		body["click"] != "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" {
		t.Fatalf("body = %+v", body)
	}
}
