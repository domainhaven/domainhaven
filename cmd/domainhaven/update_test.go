package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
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
		"DOMAINHAVEN_UPDATE_CHECK": "all",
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

func TestFooterShowsVersionButNoUpdateHint(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withGitHubRelease(t, internet, "v0.2.0")
	dir := t.TempDir()
	base, stop, _ := startServeWith(t, serveVars(dir, nil), internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()
	waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), `"latest": "0.2.0"`)

	// Act
	_, footer := call(t, http.MethodGet, base+"/footer.md", "")

	// Assert
	for _, want := range []string{
		`<a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" title="Release notes of this version">DomainHaven 0.1.0</a>`,
		`<a href="https://github.com/domainhaven/domainhaven/commit/` + testBuildCommit + `"`,
		`<code>0123456</code>`,
	} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer lacks %s:\n%s", want, footer)
		}
	}
	if strings.Contains(footer, "0.2.0") || strings.Contains(footer, "Update available") {
		t.Errorf("footer shows the update:\n%s", footer)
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
	for _, value := range []string{"off", ""} {
		t.Run("value "+value, func(t *testing.T) {
			testUpdateCheckOff(t, value)
		})
	}
}

// testUpdateCheckOff prüft eine Instanz mit value als Modus; leer heißt
// ohne Variable, also der Default.
func testUpdateCheckOff(t *testing.T, value string) {
	// Arrange
	internet := newOfflineInternet(t)
	delete(internet.files, update.LatestURL)
	dir := t.TempDir()
	vars := serveVars(dir, map[string]string{"DOMAINHAVEN_UPDATE_CHECK": value})
	if value == "" {
		delete(vars, "DOMAINHAVEN_UPDATE_CHECK")
	}
	base, stop, stderr := startServeWith(t, vars, internet, releaseBuild("0.1.0"), "--no-sync")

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
	a, err := setup(context.Background(), "serve", nil, e, nil)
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

func TestNoUpdateCheckerForEdge(t *testing.T) {
	e, _, _ := fileEnv(serveVars(t.TempDir(), nil), fakeRegistry(t))
	a, err := setup(context.Background(), "serve", nil, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := newUpdateChecker(a, update.Build{Version: "edge", Commit: testBuildCommit}, ""); c != nil {
		t.Fatal("edge build got an update checker")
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
	writeImageScan(t, `{"version": "2.1.0", "runs": [{"results": [
		{"ruleId": "CVE-2026-2222", "message": {"text": "Package: stdlib\nInstalled Version: v1.27.0\nSeverity: HIGH\nFixed Version: 1.27.1"}},
		{"ruleId": "CVE-2026-3333", "message": {"text": "Package: stdlib\nSeverity: MEDIUM"}}]}]}`)
	const api = "https://api.github.com/repos/domainhaven/domainhaven"
	files := map[string]string{
		update.LatestURL: `{"tag_name": "v0.1.1", "body": "Notes\n<!-- domainhaven-findings\n-->"}`,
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

func TestFooterHasNoSecurityNotices(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withSecurityFixtures(t, internet)
	dir := t.TempDir()
	base, stop, stderr := startServeWith(t, serveVars(dir, nil), internet, releaseBuild("0.1.0"), "--no-sync")
	waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), "CVE-2026-2222")

	// Act
	_, footer := call(t, http.MethodGet, base+"/footer.md", "")
	stop()

	// Assert
	if !strings.Contains(footer, "DomainHaven 0.1.0") {
		t.Fatalf("footer = %s", footer)
	}
	for _, hint := range []string{"footer-alert", "footer-update", "vulnerab", "Security", "GHSA", "0.1.1"} {
		if strings.Contains(footer, hint) {
			t.Errorf("footer contains %q:\n%s", hint, footer)
		}
	}
	// Ohne ntfy: keine Kennungen und Pakete im Log; die Zusammenfassung
	// prüft das Paket update (TestWithoutNotifierLogsOnlyASummary)
	log := stderr.String()
	if !strings.Contains(log, "set DOMAINHAVEN_NTFY_TOPIC to receive them") {
		t.Errorf("log lacks the summary:\n%s", log)
	}
	for _, detail := range []string{"GHSA-aaaa", "CVE-2026", "Session cookie"} {
		if strings.Contains(log, detail) {
			t.Errorf("log contains %q:\n%s", detail, log)
		}
	}
}

// noSignInPaths sind die Antworten, die ohne Anmeldung (DOMAINHAVEN_AUTH=none)
// jeder bekommt, der die Adresse erreicht.
var noSignInPaths = []string{"/", "/index.html", "/footer.md", "/header.md", "/menu.json", "/pages/overview.md",
	"/pages/dashboard.md", "/api/domains", "/api/accounts", "/api/notices", "/healthz", "/does-not-exist"}

func TestNoVersionWithoutSignIn(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withSecurityFixtures(t, internet)
	dir := t.TempDir()
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_UPDATE_CHECK": "all"}
	base, stop, _ := startServeWith(t, vars, internet, releaseBuild("0.1.0"), "--no-sync")
	defer stop()
	waitForFile(t, filepath.Join(dir, "cache", "update-check.json"), "CVE-2026-2222")

	for _, path := range noSignInPaths {
		// Act
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		// Assert
		var headers strings.Builder
		_ = resp.Header.Write(&headers)
		for _, leak := range []string{"0.1.0", "0.1.1", testBuildCommit[:7], "footer-build", "Update available", "vulnerab", "GHSA"} {
			if strings.Contains(string(data), leak) || strings.Contains(headers.String(), leak) {
				t.Errorf("%s (status %d) contains %q:\n%s\n%s", path, resp.StatusCode, leak, headers.String(), data)
			}
		}
	}
	if _, body := call(t, http.MethodGet, base+"/footer.md", ""); !strings.Contains(body, "footer-note") {
		t.Fatalf("footer without its note: %s", body)
	}
}

// ntfyAndInternet schickt Anfragen an ntfy.test an ntfy, alle anderen an
// internet.
type ntfyAndInternet struct {
	ntfy     *fakeNtfy
	internet *offlineInternet
}

func (r ntfyAndInternet) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "ntfy.test" {
		return r.ntfy.RoundTrip(req)
	}
	return r.internet.RoundTrip(req)
}

func TestUpdateAndSecurityNoticesGoToNtfy(t *testing.T) {
	// Arrange
	internet := newOfflineInternet(t)
	withSecurityFixtures(t, internet)
	ntfy := &fakeNtfy{t: t}
	dir := t.TempDir()
	vars := serveVars(dir, map[string]string{"DOMAINHAVEN_NTFY_URL": "https://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic"})
	adjust := func(e *env) {
		releaseBuild("0.1.0")(e)
		e.http = registrar.NewHTTPWith(ntfyAndInternet{ntfy: ntfy, internet: internet}, 5*time.Second, 0)
	}
	cache := filepath.Join(dir, "cache", "update-check.json")

	// Act: dass es nach einem Neustart nicht noch einmal meldet, prüft das
	// Paket update (TestOnNewOncePerVersion, TestSecurityNotificationNotRepeatedAfterRestart)
	_, stop, _ := startServeWith(t, vars, internet, adjust, "--no-sync")
	waitForFile(t, cache, `"notified": "0.1.1"`)
	waitForFile(t, cache, `"notified": [`)
	stop()

	// Assert
	var titles []string
	ntfy.mu.Lock()
	for _, r := range ntfy.requests {
		titles = append(titles, fmt.Sprint(r.Body["title"]))
	}
	ntfy.mu.Unlock()
	want := []string{"DomainHaven 0.1.1 is available", "Security notice for DomainHaven 0.1.0"}
	slices.Sort(titles)
	slices.Sort(want)
	if !slices.Equal(titles, want) {
		t.Fatalf("ntfy titles = %q, want %q", titles, want)
	}
}

func TestSecurityNotificationGoesToNtfy(t *testing.T) {
	// Arrange
	ntfy := &fakeNtfy{t: t}
	e, _, _ := ntfyEnv(t, serveVars(t.TempDir(), map[string]string{
		"DOMAINHAVEN_NTFY_URL": "https://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic",
	}), ntfy)
	e.build = update.Build{Version: "0.1.0"}
	a, err := setup(context.Background(), "serve", nil, e, nil)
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

func TestUpdateCheckModes(t *testing.T) {
	tests := []struct {
		mode              string
		version, security bool
		urls              []string
		notURLs           []string
	}{
		{mode: "version", version: true, urls: []string{update.LatestURL}, notURLs: []string{"security-advisories", "scan.sarif"}},
		// Auch ohne Versionshinweis fragt security nach dem neuesten Release:
		// daraus kommt "behoben in"
		{mode: "security", security: true, urls: []string{update.LatestURL, "security-advisories"}},
		{mode: "all", version: true, security: true, urls: []string{update.LatestURL, "security-advisories"}},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			// Arrange
			var logs bytes.Buffer
			e, _, _ := fileEnv(serveVars(t.TempDir(), map[string]string{"DOMAINHAVEN_UPDATE_CHECK": tt.mode}), fakeRegistry(t))
			e.build = update.Build{Version: "0.1.0"}
			a, err := setup(context.Background(), "serve", nil, e, nil)
			if err != nil {
				t.Fatal(err)
			}
			a.log = slog.New(slog.NewTextHandler(&logs, nil))

			// Act
			c := newUpdateChecker(a, e.buildInfo(), "")

			// Assert
			if c == nil || c.VersionCheck != tt.version || c.SecurityCheck != tt.security {
				t.Fatalf("checker = %+v, want VersionCheck %v, SecurityCheck %v", c, tt.version, tt.security)
			}
			line := logs.String()
			if !strings.Contains(line, "update check on") || !strings.Contains(line, "mode="+tt.mode) {
				t.Fatalf("log lacks the mode:\n%s", line)
			}
			for _, u := range tt.urls {
				if !strings.Contains(line, u) {
					t.Fatalf("log lacks %s:\n%s", u, line)
				}
			}
			for _, u := range tt.notURLs {
				if strings.Contains(line, u) {
					t.Fatalf("log names %s:\n%s", u, line)
				}
			}
		})
	}
}

// writeImageScan legt scan.sarif so ab, wie das Image es unter /usr/share/sbom
// mitbringt, und zeigt sbomDir bis zum Ende des Tests darauf.
func writeImageScan(t *testing.T, sarif string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, update.ScanFile), []byte(sarif), 0o600); err != nil {
		t.Fatal(err)
	}
	old := sbomDir
	sbomDir = dir
	t.Cleanup(func() { sbomDir = old })
}
