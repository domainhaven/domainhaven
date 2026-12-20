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

// fakeAPI steht für die GitHub-API mit Releases, Advisories und den
// Fund-Dateien der contents-API; es gibt keinen Netzzugriff.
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
	if strings.HasPrefix(r.URL.Path, "/repos/domainhaven/domainhaven/contents/") {
		if r.URL.RawQuery != "ref=vulnerability-reports" || r.Header.Get("Accept") != "application/vnd.github.raw+json" {
			http.Error(w, "want the raw file from the report branch", http.StatusBadRequest)
			return
		}
	}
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

// releaseWithAssets ist eine Antwort auf releases/latest. Assets am Release liest die
// Abfrage nicht; das untergeschobene zeigt das.
func releaseWithAssets(tag string) string {
	return `{"tag_name": "` + tag + `", "draft": false, "prerelease": false,
		"assets": [{"id": 7, "name": "vulnerabilities.json", "browser_download_url": "https://evil.invalid/x"}]}`
}

// pathReport ist die Fund-Datei einer Version in der contents-API.
func pathReport(version string) string {
	return "/repos/domainhaven/domainhaven/contents/v" + version + "/vulnerabilities.json"
}

func report(version string, findings ...Finding) string {
	data, _ := json.Marshal(Report{SchemaVersion: ReportSchema, Version: version, Findings: findings})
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
	if got := lowestAbove(mustParse("0.1.0"), ">= 0.2.0, 0.1.2, v0.1.0, junk"); got != "0.1.2" {
		t.Fatalf("lowestAbove = %q", got)
	}
	if got := lowestAbove(mustParse("0.1.0"), ""); got != "" {
		t.Fatalf("lowestAbove = %q", got)
	}
}

func TestValidGHSA(t *testing.T) {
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
	if got := truncate("  äbcdef ", 4); got != "äbc…" {
		t.Fatalf("truncate = %q", got)
	}
}

func TestAdvisoryForRunningVersion(t *testing.T) {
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
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium, low), "")
	api.set(pathReport("0.1.1"), 0, report("0.1.1", low), "")
	c := newSecChecker(t, api, "0.1.0", "")

	// Act
	c.Check(context.Background())

	// Assert: LOW zählt nicht; beide anderen fehlen in 0.1.1
	v := c.Security().Vulns
	if v == nil || v.Count != 2 || v.High != 1 || v.Critical != 0 || v.Fixed != 2 || v.FixedIn != "0.1.1" ||
		v.ReportURL != "https://github.com/domainhaven/domainhaven/blob/vulnerability-reports/v0.1.0/vulnerabilities.json" || v.FixURL != ReleaseURL("0.1.1") {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestVulnerabilitiesPartlyFixed(t *testing.T) {
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium), "")
	api.set(pathReport("0.1.1"), 0, report("0.1.1", medium), "")
	c := newSecChecker(t, api, "0.1.0", "")

	c.Check(context.Background())

	if v := c.Security().Vulns; v == nil || v.Count != 2 || v.Fixed != 1 || v.FixedIn != "0.1.1" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestVulnerabilitiesWithoutNewerRelease(t *testing.T) {
	// Arrange: die laufende Version ist die neueste
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), "")
	c := newSecChecker(t, api, "0.1.0", "")

	// Act
	c.Check(context.Background())

	// Assert
	if v := c.Security().Vulns; v == nil || v.Count != 1 || v.Fixed != 0 || v.FixedIn != "" {
		t.Fatalf("Vulns = %+v", v)
	}
	if n := api.count("/repos/domainhaven/domainhaven/releases/tags/v0.1.0"); n != 0 {
		t.Fatalf("asked for the own release %d times", n)
	}
	if n := api.count(pathReport("0.1.0")); n != 1 {
		t.Fatalf("report asked %d times", n)
	}
}

func TestCleanReportStaysPlain(t *testing.T) {
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", low), "")
	c := newSecChecker(t, api, "0.1.0", "")

	c.Check(context.Background())

	if got := c.Security(); got.Vulns != nil || len(got.Advisories) != 0 {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestReportDownloadedOnlyWhenItChanges(t *testing.T) {
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), `"l1"`)
	api.set(pathAdvisories, 0, "[]", `"a1"`)
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), `"r1"`)
	path := filepath.Join(t.TempDir(), "update-check.json")
	c := newSecChecker(t, api, "0.1.0", path)
	c.Check(context.Background())

	// Act: zweiter Lauf unverändert (304), dann erneuert der Wochen-Scan die Datei
	c.Check(context.Background())
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium), `"r2"`)
	c.Check(context.Background())

	// Assert
	if n, full := api.count(pathReport("0.1.0")), api.served(pathReport("0.1.0")); n != 3 || full != 2 {
		t.Fatalf("report asked %d times, served %d times; want 3 and 2", n, full)
	}
	if v := c.Security().Vulns; v == nil || v.Count != 2 {
		t.Fatalf("Vulns = %+v", v)
	}
	// Ein neuer Prozess liest den Stand aus der Cache-Datei
	again := newSecChecker(t, api, "0.1.0", path)
	again.nextIn() // lädt nur den Cache, ohne Abfrage
	if v := again.Security().Vulns; v == nil || v.Count != 2 {
		t.Fatalf("Vulns from cache = %+v", v)
	}
}

func TestRemovedReportClearsFindings(t *testing.T) {
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), `"r1"`)
	c := newSecChecker(t, api, "0.1.0", "")
	c.Check(context.Background())

	// Act
	api.set(pathReport("0.1.0"), http.StatusNotFound, `{"message": "Not Found"}`, "")
	c.Check(context.Background())

	// Assert
	if v := c.Security().Vulns; v != nil {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestLatestReportETagOnlyForItsVersion(t *testing.T) {
	// Arrange: 0.1.1 hat noch Funde; danach erscheint 0.1.2 mit gleichem ETag
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "[]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), `"r0"`)
	api.set(pathReport("0.1.1"), 0, report("0.1.1", high), `"same"`)
	c := newSecChecker(t, api, "0.1.0", "")
	c.Check(context.Background())
	if v := c.Security().Vulns; v == nil || v.Fixed != 0 {
		t.Fatalf("Vulns = %+v", v)
	}

	// Act
	api.set(pathLatest, 0, releaseWithAssets("v0.1.2"), "")
	api.set(pathReport("0.1.2"), 0, report("0.1.2"), `"same"`)
	c.Check(context.Background())

	// Assert
	if v := c.Security().Vulns; v == nil || v.Fixed != 1 || v.FixedIn != "0.1.2" {
		t.Fatalf("Vulns = %+v", v)
	}
}

func TestSecurityCacheStartsAfreshAfterUpgrade(t *testing.T) {
	// Arrange: 0.1.0 kennt Funde
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), `"l1"`)
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", `"a1"`)
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), "")
	api.set(pathReport("0.1.1"), 0, report("0.1.1"), "")
	path := filepath.Join(t.TempDir(), "update-check.json")
	newSecChecker(t, api, "0.1.0", path).Check(context.Background())

	// Act: nach dem Update auf 0.1.1 mit demselben Cache
	c := newSecChecker(t, api, "0.1.1", path)
	c.Check(context.Background())

	// Assert: die Advisory betrifft 0.1.1 nicht; ETags galten für 0.1.0
	if got := c.Security(); got.Vulns != nil || len(got.Advisories) != 0 {
		t.Fatalf("Security() = %+v", got)
	}
	if n := api.count(pathLatest); n != 2 {
		t.Fatalf("latest asked %d times, want 2 (once per check)", n)
	}
}

func TestSecurityErrorsKeepLastState(t *testing.T) {
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.Check(context.Background())

	// Act
	api.set(pathAdvisories, http.StatusForbidden, `{"message": "rate limit"}`, "")
	api.set(pathReport("0.1.0"), 0, `{"schema_version": 99}`, "")
	c.Check(context.Background())

	// Assert
	got := c.Security()
	if len(got.Advisories) != 1 || got.Vulns == nil || got.Vulns.Count != 1 {
		t.Fatalf("Security() = %+v", got)
	}
}

func TestReleaseWithoutReportShowsNothing(t *testing.T) {
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "[]", "")
	c := newSecChecker(t, api, "0.1.0", "")

	c.Check(context.Background())

	if got := c.Security(); got.Vulns != nil {
		t.Fatalf("Security() = %+v", got)
	}
	if n := api.count("/repos/domainhaven/domainhaven/releases/tags/v0.1.0"); n != 0 {
		t.Fatalf("own release asked %d times", n)
	}
	if a, b := api.count(pathReport("0.1.0")), api.count(pathReport("0.1.1")); a != 1 || b != 1 {
		t.Fatalf("reports asked %d and %d times", a, b)
	}
}

func TestSecurityNotificationOncePerFinding(t *testing.T) {
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium), "")
	c := newSecChecker(t, api, "0.1.0", "")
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
	if n := sent[1]; n[0].ID != "GHSA-aaaa-aaaa-aaaa" || n[0].Severity != "HIGH" || n[1].ID != "CVE-2026-2222" || n[1].Summary != "stdlib" {
		t.Fatalf("notices = %+v", n)
	}
}

func TestSecurityOffAsksOnlyForLatest(t *testing.T) {
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.SecurityCheck = false

	c.Check(context.Background())

	if api.count(pathAdvisories) != 0 || api.count(pathReport("0.1.1")) != 0 || c.Security().Vulns != nil {
		t.Fatal("security check ran although off")
	}
	var nilChecker *Checker
	if got := nilChecker.Security(); got.Vulns != nil || got.Advisories != nil {
		t.Fatal("nil checker reports findings")
	}
}

func TestResponseLargerThanLimitIsAnError(t *testing.T) {
	api := newFakeAPI()
	api.set(pathLatest, 0, strings.Repeat(" ", maxResponseBody+1), "")
	c := newSecChecker(t, api, "0.1.0", "")

	c.Check(context.Background())

	if _, ok := c.Available(); ok || api.count(pathAdvisories) != 0 {
		t.Fatal("oversized answer was used")
	}
}

func TestSecurityNotificationNotRepeatedAfterRestart(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "update-check.json")
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), "")
	var sent [][]Notice
	onSecurity := func(_ context.Context, n []Notice) error { sent = append(sent, n); return nil }
	c := newSecChecker(t, api, "0.1.0", path)
	c.OnSecurity = onSecurity
	c.Check(context.Background())

	// Act: Neustart mit demselben Cache, dann eine neue Advisory
	restarted := newSecChecker(t, api, "0.1.0", path)
	restarted.OnSecurity = onSecurity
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
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium), "")
	api.set(pathReport("0.1.1"), 0, report("0.1.1"), "")
	c := newSecChecker(t, api, "0.1.0", "")
	var logs bytes.Buffer
	c.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Act
	c.Check(context.Background())

	// Assert
	out := logs.String()
	if !strings.Contains(out, "level=INFO msg=\"security notices for this version") ||
		!strings.Contains(out, "advisories=1 vulnerabilities=2 fixed_in=0.1.1") {
		t.Fatalf("log lacks the summary:\n%s", out)
	}
	for _, detail := range []string{"GHSA-aaaa", "CVE-2026", "stdlib", "Something leaks", "level=WARN"} {
		if strings.Contains(out, detail) {
			t.Errorf("log contains %q:\n%s", detail, out)
		}
	}
}

func TestNewest(t *testing.T) {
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
	// Arrange
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.0"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "<= 0.1.0", "", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high, medium), "")
	c := newSecChecker(t, api, "0.1.0", "")
	c.OnSecurity = func(context.Context, []Notice) error { return nil }
	c.Check(context.Background())

	// Act
	got := c.SecurityNotices()
	var none *Checker

	// Assert: dieselben Befunde wie für ntfy, auch nach der Benachrichtigung
	if len(got) != 2 || got[0].ID != "GHSA-aaaa-aaaa-aaaa" || got[1].ID != "CVE-2026-2222" {
		t.Fatalf("SecurityNotices = %+v", got)
	}
	if none.SecurityNotices() != nil {
		t.Error("a nil checker has notices")
	}
}

func TestSecurityOffHidesCachedFindings(t *testing.T) {
	// Arrange: ein Lauf mit Sicherheitsabfrage hinterlässt Funde im Cache
	api := newFakeAPI()
	api.set(pathLatest, 0, releaseWithAssets("v0.1.1"), "")
	api.set(pathAdvisories, 0, "["+advisory("GHSA-aaaa-aaaa-aaaa", "< 0.1.1", "0.1.1", false)+"]", "")
	api.set(pathReport("0.1.0"), 0, report("0.1.0", high), "")
	api.set(pathReport("0.1.1"), 0, report("0.1.1"), "")
	path := filepath.Join(t.TempDir(), "update-check.json")
	newSecChecker(t, api, "0.1.0", path).Check(context.Background())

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
