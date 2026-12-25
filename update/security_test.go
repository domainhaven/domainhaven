package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	pathLatest     = "/repos/domainhaven/domainhaven/releases/latest"
	pathAdvisories = "/repos/domainhaven/domainhaven/security-advisories"
)

// fakeAPI steht für die GitHub-API mit Releases und Advisories; es gibt
// keinen Netzzugriff.
type fakeAPI struct {
	mu     sync.Mutex
	routes map[string]fakeRoute
	hits   map[string]int
	// full zählt die Antworten mit Inhalt, ohne 304
	full map[string]int
}

type fakeRoute struct {
	status int
	body   string
	etag   string
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{routes: map[string]fakeRoute{}, hits: map[string]int{}, full: map[string]int{}}
}

func (f *fakeAPI) set(path string, status int, body, etag string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = fakeRoute{status: status, body: body, etag: etag}
}

func (f *fakeAPI) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fakeAPI) served(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.full[path]
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[r.URL.Path]++
	if r.URL.Path == pathAdvisories && r.URL.RawQuery != "state=published&per_page=100" {
		http.Error(w, "bad query "+r.URL.RawQuery, http.StatusBadRequest)
		return
	}
	route, ok := f.routes[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if route.etag != "" && r.Header.Get("If-None-Match") == route.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if route.etag != "" {
		w.Header().Set("ETag", route.etag)
	}
	if route.status == 0 {
		route.status = http.StatusOK
	}
	f.full[r.URL.Path]++
	w.WriteHeader(route.status)
	_, _ = w.Write([]byte(route.body))
}

func newSecChecker(t *testing.T, api *fakeAPI, current, path string) *Checker {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	v, ok := ParseVersion(current)
	if !ok {
		t.Fatalf("bad version %q", current)
	}
	clk := &clock{t: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	return &Checker{
		Current: v, UserAgent: "domainhaven/" + current, Client: &http.Client{Timeout: 5 * time.Second},
		URL: srv.URL + pathLatest, APIBase: srv.URL, VersionCheck: true, SecurityCheck: true, Path: path,
		Logger: slog.New(slog.DiscardHandler), Now: clk.now,
	}
}

// releaseWithAssets ist eine Antwort auf releases/latest mit der Liste der
// Funde in den Notizen. Assets am Release liest die Abfrage nicht; das
// untergeschobene zeigt das.
func releaseWithAssets(tag string, findings ...Finding) string {
	var keys []string
	for _, f := range findings {
		keys = append(keys, f.key())
	}
	body, _ := json.Marshal("Notes\n\n" + FindingsMarker + "\n" + strings.Join(keys, "\n") + "\n-->\n")
	return releaseJSON(tag, string(body))
}

func releaseJSON(tag, body string) string {
	return `{"tag_name": "` + tag + `", "draft": false, "prerelease": false, "body": ` + body + `,
		"assets": [{"id": 7, "name": "scan.sarif", "browser_download_url": "https://evil.invalid/x"}]}`
}

// scanDir legt scan.sarif und die SBOM so ab, wie das Image sie mitbringt.
func scanDir(t *testing.T, findings ...Finding) string {
	t.Helper()
	dir := t.TempDir()
	writeScan(t, dir, findings...)
	return dir
}

func writeScan(t *testing.T, dir string, findings ...Finding) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ScanFile), []byte(sarif(findings...)), 0o600); err != nil {
		t.Fatal(err)
	}
	sbom := `{"spdxVersion": "SPDX-2.3", "creationInfo": {"created": "2026-12-01T08:30:00Z"}}`
	if err := os.WriteFile(filepath.Join(dir, SBOMFile), []byte(sbom), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sarif ist ein Bericht im Aufbau von Trivy.
func sarif(findings ...Finding) string {
	type result struct {
		RuleID  string            `json:"ruleId"`
		Message map[string]string `json:"message"`
	}
	results := []result{}
	for _, f := range findings {
		text := fmt.Sprintf("Package: %s\nInstalled Version: %s\nVulnerability %s\nSeverity: %s\nFixed Version: %s\nLink: [%s](https://avd.aquasec.com/nvd/x)",
			f.Package, f.InstalledVersion, f.ID, f.Severity, f.FixedVersion, f.ID)
		results = append(results, result{RuleID: f.ID, Message: map[string]string{"text": text}})
	}
	data, _ := json.Marshal(map[string]any{"version": "2.1.0", "runs": []any{map[string]any{"results": results}}})
	return string(data)
}

func advisory(id, vulnRange, patched string, withdrawn bool) string {
	w := "null"
	if withdrawn {
		w = `"2026-12-01T00:00:00Z"`
	}
	return fmt.Sprintf(`{"ghsa_id": %q, "html_url": "https://evil.invalid/", "summary": "Something leaks", "severity": "high",
		"withdrawn_at": %s, "vulnerabilities": [{"package": {"ecosystem": "go", "name": "github.com/domainhaven/domainhaven"},
		"vulnerable_version_range": %q, "patched_versions": %q}]}`, id, w, vulnRange, patched)
}

var (
	high   = Finding{ID: "CVE-2026-2222", Severity: SeverityHigh, Package: "stdlib"}
	medium = Finding{ID: "CVE-2026-3333", Severity: SeverityMedium, Package: "stdlib"}
	low    = Finding{ID: "CVE-2026-1111", Severity: SeverityLow, Package: "tzdata"}
)

func TestInRange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		version, r string
		want       bool
	}{
		{"0.1.1", ">= 0.1.0, < 0.1.2", true},
		{"0.1.2", ">= 0.1.0, < 0.1.2", false},
		{"0.0.9", ">= 0.1.0, < 0.1.2", false},
		{"0.1.0", "<= v0.1.0", true},
		{"0.1.0", "= 0.1.0", true},
		{"0.1.0", "0.1.0", true},
		{"0.1.1", "> 0.1.0", true},
		{"0.1.0", "> 0.1.0", false},
	}
	for _, tc := range cases {
		got, err := InRange(mustParse(tc.version), tc.r)
		if err != nil || got != tc.want {
			t.Errorf("InRange(%s, %q) = %v, %v; want %v", tc.version, tc.r, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "< 1.x", ">= 0.1"} {
		if _, err := InRange(mustParse("0.1.0"), bad); err == nil {
			t.Errorf("InRange accepted %q", bad)
		}
	}
}

func TestLowestAbove(t *testing.T) {
	t.Parallel()
	if got := lowestAbove(mustParse("0.1.0"), ">= 0.2.0, 0.1.2, v0.1.0, junk"); got != "0.1.2" {
		t.Fatalf("lowestAbove = %q", got)
	}
	if got := lowestAbove(mustParse("0.1.0"), ""); got != "" {
		t.Fatalf("lowestAbove = %q", got)
	}
}

func TestValidGHSA(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]bool{
		"GHSA-4946-22jg-pg7m": true, "GHSA-4946-22jg": false, "GHSA-4946-22JG-pg7m": false,
		"GHSA-49/6-22jg-pg7m": false, "CVE-2026-1-2": false,
	} {
		if validGHSA(id) != want {
			t.Errorf("validGHSA(%q) != %v", id, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	t.Parallel()
	if got := truncate("  äbcdef ", 4); got != "äbc…" {
		t.Fatalf("truncate = %q", got)
	}
}

func TestAdvisoryForRunningVersion(t *testing.T) {
	t.Parallel()
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.2"), "")
	api.set(pathAdvisories, 0, "["+strings.Join([]string{
		advisory("GHSA-aaaa-aaaa-aaaa", ">= 0.1.0, < 0.1.2", "0.1.2", false),
		advisory("GHSA-bbbb-bbbb-bbbb", "< 0.1.0", "0.1.0", false),
		advisory("GHSA-cccc-cccc-cccc", "<= 0.1.0", "0.1.1", true),
		advisory("GHSA-dddd-dddd-dddd", "<= 0.2.0", "0.2.1", false),
		advisory("GHSA-eeee-eeee-eeee", "every version", "", false),
		advisory("not-an-id", "<= 0.2.0", "", false),
	}, ",")+"]", "")
	c := newSecChecker(t, api, "0.1.0", "")

	// Act
	c.Check(context.Background())

	// Assert: a ist im Release 0.1.2 behoben, d noch nicht veröffentlicht
	got := c.Security()
	if len(got.Advisories) != 2 || got.Vulns != nil {
		t.Fatalf("Security() = %+v", got)
	}
	a, d := got.Advisories[0], got.Advisories[1]
	if a.ID != "GHSA-aaaa-aaaa-aaaa" || a.FixedIn != "0.1.2" || a.Summary != "Something leaks" ||
		a.URL != "https://github.com/domainhaven/domainhaven/security/advisories/GHSA-aaaa-aaaa-aaaa" {
		t.Fatalf("advisory = %+v", a)
	}
	if d.ID != "GHSA-dddd-dddd-dddd" || d.FixedIn != "" || d.Patched != "0.2.1" {
		t.Fatalf("advisory = %+v", d)
	}
}

func TestVulnerabilitiesFixedInLatestRelease(t *testing.T) {
	t.Parallel()
	// Arrange: die laufende Version bringt ihre Funde im Image mit, das neue
	// Release nennt in seinen Notizen nur noch LOW
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1", low), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high, medium, low)

	// Act
	c.Check(context.Background())

	// Assert: LOW zählt nicht; beide anderen fehlen in 0.1.1
	v := c.Security().Vulns
	if v == nil || v.Count != 2 || v.High != 1 || v.Critical != 0 || v.Fixed != 2 || v.FixedIn != "0.1.1" ||
		v.ReleaseURL != ReleaseURL("0.1.0") || v.FixURL != ReleaseURL("0.1.1") ||
		!v.Built.Equal(time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)) {
		t.Fatalf("Vulns = %+v", v)
	}
	for _, path := range []string{"/repos/domainhaven/domainhaven/releases/tags/v0.1.0", "/repos/domainhaven/domainhaven/releases/tags/v0.1.1"} {
		if n := api.count(path); n != 0 {
			t.Fatalf("asked for %s %d times", path, n)
		}
	}
}

func TestVulnerabilitiesPartlyFixed(t *testing.T) {
	t.Parallel()
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1", medium), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high, medium)

	c.Check(context.Background())

	if v := c.Security().Vulns; v == nil || v.Count != 2 || v.Fixed != 1 || v.FixedIn != "0.1.1" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestVulnerabilitiesWithoutNewerRelease(t *testing.T) {
	t.Parallel()
	// Arrange: die laufende Version ist die neueste
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0", high), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high)

	// Act
	c.Check(context.Background())

	// Assert
	if v := c.Security().Vulns; v == nil || v.Count != 1 || v.Fixed != 0 || v.FixedIn != "" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestLatestNotesWithoutFindingsListFixNothing(t *testing.T) {
	t.Parallel()
	// Arrange: Notizen eines Releases ohne Liste (etwa von Hand geschrieben)
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseJSON("v0.1.1", `"Just notes"`), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high)

	c.Check(context.Background())

	if v := c.Security().Vulns; v == nil || v.Count != 1 || v.Fixed != 0 || v.FixedIn != "" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestCleanScanStaysPlain(t *testing.T) {
	t.Parallel()
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, low)

	c.Check(context.Background())

	if got := c.Security(); got.Vulns != nil || len(got.Advisories) != 0 {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestImageWithoutScanShowsNothing(t *testing.T) {
	t.Parallel()
	// Arrange: lokaler Build ohne die Dateien unter SBOMDir
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = t.TempDir()

	c.Check(context.Background())

	if got := c.Security(); got.Vulns != nil {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestLatestFindingsKeptOn304AndFetchedAfterEnablingSecurity(t *testing.T) {
	t.Parallel()
	// Arrange: erst nur die Versionsabfrage, die ETag und Release im Cache lässt
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1", medium), `"l1"`)
	api.set(pathAdvisories, 0, "[]", "")
	path := filepath.Join(t.TempDir(), "update-check.json")
	versionOnly := newSecChecker(t, api, "0.1.0", path)
	versionOnly.SecurityCheck = false
	versionOnly.Check(context.Background())

	// Act: Modus all mit demselben Cache; dann ein zweiter Lauf mit 304
	c := newSecChecker(t, api, "0.1.0", path)
	c.SBOMDir = scanDir(t, high, medium)
	c.Check(context.Background())
	c.Check(context.Background())

	// Assert: die Notizen kamen einmal voll (ohne ETag), danach bleibt der Stand
	if v := c.Security().Vulns; v == nil || v.Fixed != 1 || v.FixedIn != "0.1.1" {
		t.Fatalf("Vulns = %+v", v)
	}
	if n, full := api.count(pathLatest), api.served(pathLatest); n != 3 || full != 2 {
		t.Fatalf("latest asked %d times, served %d times; want 3 and 2", n, full)
	}
	// Ein neuer Prozess liest den Stand aus der Cache-Datei
	again := newSecChecker(t, api, "0.1.0", path)
	again.nextIn() // lädt nur den Cache, ohne Abfrage
	if v := again.Security().Vulns; v == nil || v.Count != 2 || v.Fixed != 1 {
		t.Fatalf("Vulns from cache = %+v", v)
	}
}

func TestNewReleaseReplacesLatestFindings(t *testing.T) {
	t.Parallel()
	// Arrange: 0.1.1 hat noch Funde; danach erscheint 0.1.2 ohne
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1", high), `"l1"`)
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high)
	c.Check(context.Background())
	if v := c.Security().Vulns; v == nil || v.Fixed != 0 {
		t.Fatalf("Vulns = %+v", v)
	}

	// Act
	api.set(pathLatest, 0, releaseWithAssets("v0.1.2"), `"l2"`)
	c.Check(context.Background())

	// Assert
	if v := c.Security().Vulns; v == nil || v.Fixed != 1 || v.FixedIn != "0.1.2" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestSecurityCacheStartsAfreshAfterUpgrade(t *testing.T) {
	t.Parallel()
	// Arrange: 0.1.0 kennt Funde
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), `"l1"`)
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", `"a1"`)
	path := filepath.Join(t.TempDir(), "update-check.json")
	old := newSecChecker(t, api, "0.1.0", path)
	old.SBOMDir = scanDir(t, high)
	old.Check(context.Background())

	// Act: nach dem Update auf 0.1.1 mit demselben Cache und neuem Image
	c := newSecChecker(t, api, "0.1.1", path)
	c.SBOMDir = scanDir(t)
	c.Check(context.Background())

	// Assert: die Advisory betrifft 0.1.1 nicht, die alten Funde sind weg
	if got := c.Security(); got.Vulns != nil || len(got.Advisories) != 0 {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestSecurityErrorsKeepLastState(t *testing.T) {
	t.Parallel()
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high)
	c.Check(context.Background())

	// Act: GitHub verweigert die Advisories, die Datei im Image ist kaputt
	api.set(pathAdvisories, http.StatusForbidden, `{"message": "rate limit"}`, "")
	if err := os.WriteFile(filepath.Join(c.SBOMDir, ScanFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Check(context.Background())

	// Assert
	got := c.Security()
	if len(got.Advisories) != 1 || got.Vulns == nil || got.Vulns.Count != 1 {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestSecurityNotificationOncePerFinding(t *testing.T) {
	t.Parallel()
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high, medium)
	var sent [][]Notice
	fail := true
	c.OnSecurity = func(_ context.Context, n []Notice) error {
		sent = append(sent, n)
		if fail {
			fail = false
			return errors.New("ntfy down")
		}
		return nil
	}

	// Act: erster Versuch scheitert, zweiter geht durch, dritter hat nichts Neues
	c.Check(context.Background())
	c.Check(context.Background())
	c.Check(context.Background())

	// Assert: MEDIUM geht nicht an ntfy
	if len(sent) != 2 || len(sent[1]) != 2 {
		t.Fatalf("sent = %+v", sent)
	}
	if n := sent[1]; n[0].ID != "GHSA-aaaa-aaaa-aaaa" || n[0].Severity != "HIGH" || n[1].ID != "CVE-2026-2222" || n[1].Summary != "stdlib" ||
		n[1].URL != ReleaseURL("0.1.0") {
		t.Fatalf("notices = %+v", n)
	}
}

func TestSecurityOffAsksOnlyForLatest(t *testing.T) {
	t.Parallel()
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SecurityCheck = false
	c.SBOMDir = scanDir(t, high)

	c.Check(context.Background())

	if api.count(pathAdvisories) != 0 || c.Security().Vulns != nil {
		t.Fatal("security check ran although off")
	}
	var nilChecker *Checker
	if got := nilChecker.Security(); got.Vulns != nil || got.Advisories != nil {
		t.Fatal("nil checker reports findings")
	}
}

func TestResponseLargerThanLimitIsAnError(t *testing.T) {
	t.Parallel()
	api := newFakeAPI()
	api.set(pathLatest, 0, strings.Repeat(" ", maxResponseBody+1), "")
	c := newSecChecker(t, api, "0.1.0", "")

	c.Check(context.Background())

	if _, ok := c.Available(); ok || api.count(pathAdvisories) != 0 {
		t.Fatal("oversized answer was used")
	}
}

func TestSecurityNotificationNotRepeatedAfterRestart(t *testing.T) {
	t.Parallel()
	// Arrange
	path := filepath.Join(t.TempDir(), "update-check.json")
	dir := scanDir(t, high)
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	var sent [][]Notice
	onSecurity := func(_ context.Context, n []Notice) error { sent = append(sent, n); return nil }
	c := newSecChecker(t, api, "0.1.0", path)
	c.SBOMDir, c.OnSecurity = dir, onSecurity
	c.Check(context.Background())

	// Act: Neustart mit demselben Cache, dann eine neue Advisory
	restarted := newSecChecker(t, api, "0.1.0", path)
	restarted.SBOMDir, restarted.OnSecurity = dir, onSecurity
	restarted.Check(context.Background())
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+","+
		advisory("GHSA-bbbb-bbbb-bbbb", "<= 0.1.0", "", false)+"]", "")
	restarted.Check(context.Background())

	// Assert
	if len(sent) != 2 || len(sent[0]) != 2 || len(sent[1]) != 1 || sent[1][0].ID != "GHSA-bbbb-bbbb-bbbb" {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestWithoutNotifierLogsOnlyASummary(t *testing.T) {
	t.Parallel()
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high, medium)
	var logs bytes.Buffer
	c.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Act
	c.Check(context.Background())

	// Assert
	out := logs.String()
	if !strings.Contains(out, "level=INFO msg=\"security notices for this version") ||
		!strings.Contains(out, "advisories=1 vulnerabilities=2 fixed_in=0.1.1 known_up_to=2026-12-01") {
		t.Fatalf("log lacks the summary:\n%s", out)
	}
	for _, detail := range []string{"GHSA-aaaa", "CVE-2026", "stdlib", "Something leaks", "level=WARN"} {
		if strings.Contains(out, detail) {
			t.Errorf("log contains %q:\n%s", detail, out)
		}
	}
}

func TestNewest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ a, b, want string }{
		{"", "0.1.1", "0.1.1"},
		{"0.1.2", "0.1.1", "0.1.2"},
		{"0.1.1", "0.2.0", "0.2.0"},
		{"0.1.1", "x", "0.1.1"},
	} {
		if got := newest(tc.a, tc.b); got != tc.want {
			t.Errorf("newest(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSecurityNoticesKeepNotifiedFindings(t *testing.T) {
	t.Parallel()
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SBOMDir = scanDir(t, high, medium)
	c.OnSecurity = func(context.Context, []Notice) error { return nil }
	c.Check(context.Background())

	// Act
	got := c.SecurityNotices()
	var none *Checker

	// Assert: dieselben Befunde wie für ntfy, auch nach der Benachrichtigung
	if len(got) != 2 || got[0].ID != "GHSA-aaaa-aaaa-aaaa" || got[1].ID != "CVE-2026-2222" {
		t.Fatalf("SecurityNotices = %+v", got)
	}
	if !got[0].KnownUpTo.IsZero() || !got[1].KnownUpTo.Equal(time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)) {
		t.Errorf("KnownUpTo = %v, %v; want only the finding to carry the SBOM date", got[0].KnownUpTo, got[1].KnownUpTo)
	}
	if none.SecurityNotices() != nil {
		t.Error("a nil checker has notices")
	}
}

func TestSecurityOffHidesCachedFindings(t *testing.T) {
	t.Parallel()
	// Arrange: ein Lauf mit Sicherheitsabfrage hinterlässt Funde im Cache
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", "")
	path := filepath.Join(t.TempDir(), "update-check.json")
	first := newSecChecker(t, api, "0.1.0", path)
	first.SBOMDir = scanDir(t, high)
	first.Check(context.Background())

	// Act: derselbe Cache, Modus nur version
	c := newSecChecker(t, api, "0.1.0", path)
	c.SecurityCheck = false

	// Assert
	if got := c.Security(); got.Vulns != nil || len(got.Advisories) != 0 {
		t.Fatalf("Security() = %+v, want nothing from the old cache", got)
	}
	if got := c.SecurityNotices(); len(got) != 0 {
		t.Fatalf("SecurityNotices() = %+v, want nothing from the old cache", got)
	}
}
