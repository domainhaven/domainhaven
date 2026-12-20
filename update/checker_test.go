package update

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeGitHub steht für die Releases-API; es gibt keinen Netzzugriff.
type fakeGitHub struct {
	mu       sync.Mutex
	status   int
	body     string
	etag     string
	requests []*http.Request
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Clone(context.Background()))
	if f.etag != "" && r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if f.etag != "" {
		w.Header().Set("ETag", f.etag)
	}
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(f.body))
}

func (f *fakeGitHub) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeGitHub) set(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newChecker(t *testing.T, gh *fakeGitHub, current string, path string) (*Checker, *clock, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	v, ok := ParseVersion(current)
	if !ok {
		t.Fatalf("bad version %q", current)
	}
	clk := &clock{t: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	var logs bytes.Buffer
	return &Checker{
		Current:      v,
		UserAgent:    "domainhaven/" + current + " (+" + Repository + ")",
		Client:       &http.Client{Timeout: 5 * time.Second},
		URL:          srv.URL + "/repos/domainhaven/domainhaven/releases/latest",
		VersionCheck: true,
		Path:         path,
		Logger:       slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:          clk.now,
	}, clk, &logs
}

// roundTripFunc beantwortet eine Anfrage mit einer Funktion.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// inMemoryClient schickt jede Anfrage im Speicher an h, ohne Socket. In einer
// synctest-Bubble zählt Warten auf das Netz nicht als blockiert; mit dem
// Testserver kehrte synctest.Wait nie zurück.
func inMemoryClient(h http.Handler) *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Result(), nil
	})}
}

func release(tag string) string {
	return `{"tag_name": "` + tag + `", "draft": false, "prerelease": false, "html_url": "https://example.invalid/evil"}`
}

func TestCheckFindsNewerRelease(t *testing.T) {
	// Arrange
	gh := &fakeGitHub{body: release("v0.2.0")}
	c, _, _ := newChecker(t, gh, "0.1.0", "")

	// Act
	c.Check(context.Background())

	// Assert
	r, ok := c.Available()
	if !ok || r.Version != "0.2.0" || r.URL != "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0" {
		t.Fatalf("Available() = %+v, %v", r, ok)
	}
	req := gh.request(0)
	if req.Method != http.MethodGet || req.Header.Get("User-Agent") != "domainhaven/0.1.0 (+https://github.com/domainhaven/domainhaven)" ||
		req.Header.Get("Accept") != "application/vnd.github+json" || req.Header.Get("Authorization") != "" ||
		req.Header.Get("Cookie") != "" || req.URL.RawQuery != "" {
		t.Fatalf("request = %s %s, headers %v", req.Method, req.URL, req.Header)
	}
}

func TestCheckShowsNothingWhenUpToDateOrOlder(t *testing.T) {
	for _, tag := range []string{"v0.2.0", "v0.1.9", "v0.2.0-rc.1"} {
		t.Run(tag, func(t *testing.T) {
			// Arrange
			gh := &fakeGitHub{body: release(tag)}
			c, _, _ := newChecker(t, gh, "0.2.0", "")

			// Act
			c.Check(context.Background())

			// Assert
			if r, ok := c.Available(); ok {
				t.Fatalf("Available() = %+v, want none", r)
			}
		})
	}
}

func TestCheckOnPreReleaseBuildOffersFinalRelease(t *testing.T) {
	gh := &fakeGitHub{body: release("v0.2.0")}
	c, _, _ := newChecker(t, gh, "0.2.0-rc.1", "")

	c.Check(context.Background())

	if r, ok := c.Available(); !ok || r.Version != "0.2.0" {
		t.Fatalf("Available() = %+v, %v", r, ok)
	}
}

func TestCheckWithoutReleaseIsQuiet(t *testing.T) {
	// Arrange: GitHub antwortet 404, solange es kein Release gibt
	gh := &fakeGitHub{status: http.StatusNotFound, body: `{"message": "Not Found"}`}
	c, _, logs := newChecker(t, gh, "0.1.0", "")

	// Act
	c.Check(context.Background())

	// Assert
	if _, ok := c.Available(); ok {
		t.Fatal("update offered without a release")
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("warning logged for a missing release:\n%s", logs)
	}
}

func TestCheckIgnoresUnexpectedReleases(t *testing.T) {
	for name, body := range map[string]string{
		"draft":       `{"tag_name": "v9.0.0", "draft": true}`,
		"pre-release": `{"tag_name": "v9.0.0-rc.1", "prerelease": true}`,
		"odd tag":     `{"tag_name": "latest-and-greatest"}`,
		"html in tag": `{"tag_name": "v9.0.0\"><script>"}`,
	} {
		t.Run(name, func(t *testing.T) {
			gh := &fakeGitHub{body: body}
			c, _, _ := newChecker(t, gh, "0.1.0", "")

			c.Check(context.Background())

			if r, ok := c.Available(); ok {
				t.Fatalf("Available() = %+v", r)
			}
		})
	}
}

func TestCheckFailureKeepsLastResultAndWarnsOnce(t *testing.T) {
	// Arrange
	gh := &fakeGitHub{body: release("v0.2.0")}
	c, clk, logs := newChecker(t, gh, "0.1.0", "")
	c.Check(context.Background())
	gh.set(http.StatusForbidden, `{"message": "API rate limit exceeded <b>"}`)

	// Act
	clk.add(25 * time.Hour)
	c.Check(context.Background())
	clk.add(2 * time.Hour)
	c.Check(context.Background())
	gh.set(http.StatusOK, `not json`)
	c.Check(context.Background())

	// Assert
	if r, ok := c.Available(); !ok || r.Version != "0.2.0" {
		t.Fatalf("Available() = %+v, %v after failures", r, ok)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("%d warnings, want 1:\n%s", n, logs)
	}
	if strings.Contains(logs.String(), "rate limit") {
		t.Fatalf("response text in the log:\n%s", logs)
	}
}

func TestCheckUsesETag(t *testing.T) {
	// Arrange
	gh := &fakeGitHub{body: release("v0.2.0"), etag: `"abc"`}
	c, _, _ := newChecker(t, gh, "0.1.0", "")
	c.Check(context.Background())

	// Act
	c.Check(context.Background())

	// Assert
	if got := gh.request(1).Header.Get("If-None-Match"); got != `"abc"` {
		t.Fatalf("If-None-Match = %q", got)
	}
	if r, ok := c.Available(); !ok || r.Version != "0.2.0" {
		t.Fatalf("Available() = %+v, %v after 304", r, ok)
	}
}

func TestCachePersistsAcrossRestarts(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "cache", "update-check.json")
	gh := &fakeGitHub{body: release("v0.2.0")}
	first, clk, _ := newChecker(t, gh, "0.1.0", path)
	first.Check(context.Background())

	// Act: ein neuer Prozess eine Stunde später
	second, _, _ := newChecker(t, gh, "0.1.0", path)
	clk.add(time.Hour)
	second.Now = clk.now
	wait := second.nextIn()

	// Assert
	if r, ok := second.Available(); !ok || r.Version != "0.2.0" {
		t.Fatalf("Available() = %+v, %v from the cache", r, ok)
	}
	if wait != 23*time.Hour {
		t.Fatalf("next check in %v, want 23h", wait)
	}
	if gh.count() != 1 {
		t.Fatalf("%d requests, want 1", gh.count())
	}
}

func TestNextCheckAfterFailureWaitsForRetryInterval(t *testing.T) {
	gh := &fakeGitHub{status: http.StatusBadGateway}
	c, _, _ := newChecker(t, gh, "0.1.0", "")
	if wait := c.nextIn(); wait > 0 {
		t.Fatalf("first check waits %v, want now", wait)
	}

	c.Check(context.Background())

	if wait := c.nextIn(); wait != RetryInterval {
		t.Fatalf("next check in %v, want %v", wait, RetryInterval)
	}
}

func TestBrokenCacheStartsAfresh(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "update-check.json")
	if err := os.WriteFile(path, []byte(`{"latest": "<script>", "checked_at": "2026-12-04T09:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _, _ := newChecker(t, &fakeGitHub{}, "0.1.0", path)

	// Act
	_ = c.nextIn()

	// Assert
	if _, ok := c.Available(); ok {
		t.Fatal("invalid cached version offered")
	}

	if err := os.WriteFile(path, []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	c2, _, logs := newChecker(t, &fakeGitHub{}, "0.1.0", path)
	if wait := c2.nextIn(); wait > 0 || !strings.Contains(logs.String(), "starting afresh") {
		t.Fatalf("wait = %v, logs:\n%s", wait, logs)
	}
}

func TestOnNewOncePerVersion(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "update-check.json")
	gh := &fakeGitHub{body: release("v0.2.0")}
	c, _, _ := newChecker(t, gh, "0.1.0", path)
	var got []string
	fail := true
	c.OnNew = func(_ context.Context, r Release) error {
		got = append(got, r.Version)
		if fail {
			fail = false
			return errors.New("ntfy unreachable")
		}
		return nil
	}

	// Act: erst scheitert die Nachricht, dann geht sie; danach nie wieder
	c.Check(context.Background())
	c.Check(context.Background())
	c.Check(context.Background())
	restarted, _, _ := newChecker(t, gh, "0.1.0", path)
	restarted.OnNew = c.OnNew
	restarted.Check(context.Background())
	gh.set(http.StatusOK, release("v0.3.0"))
	restarted.Check(context.Background())

	// Assert
	want := []string{"0.2.0", "0.2.0", "0.3.0"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("notified %v, want %v", got, want)
	}
}

func TestRunChecksAndStopsWithContext(t *testing.T) {
	// Arrange
	gh := &fakeGitHub{body: release("v0.2.0")}
	c, _, _ := newChecker(t, gh, "0.1.0", "")
	c.Client = inMemoryClient(gh)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		// Act: Wait kehrt zurück, sobald Run nach der ersten Abfrage auf den
		// nächsten Termin wartet
		go func() { c.Run(ctx); close(done) }()
		synctest.Wait()
		requests := gh.count()
		_, available := c.Available()
		cancel()
		synctest.Wait()

		// Assert
		select {
		case <-done:
		default:
			t.Fatal("Run did not stop")
		}
		if requests != 1 {
			t.Fatalf("%d requests, want 1 (the next is due in 24h)", requests)
		}
		if !available {
			t.Fatal("no update after Run")
		}
	})
}

func TestAvailableOnNilChecker(t *testing.T) {
	var c *Checker
	if _, ok := c.Available(); ok {
		t.Fatal("nil checker offered an update")
	}
}

func (f *fakeGitHub) request(i int) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func TestNoUpdateNoticeWithoutVersionCheck(t *testing.T) {
	// Arrange
	gh := &fakeGitHub{status: http.StatusOK, body: `{"tag_name": "v0.2.0", "draft": false, "prerelease": false}`}
	c, _, _ := newChecker(t, gh, "0.1.0", "")
	c.VersionCheck = false
	notified := 0
	c.OnNew = func(context.Context, Release) error { notified++; return nil }

	// Act
	c.Check(context.Background())

	// Assert
	if _, ok := c.Available(); ok || notified != 0 {
		t.Fatalf("Available ok = %v, notified = %d; want no notice without VersionCheck", ok, notified)
	}
	if c.st.Latest != "0.2.0" {
		t.Fatalf("Latest = %q; the latest release is still needed for \"fixed in\"", c.st.Latest)
	}
}

func TestURLs(t *testing.T) {
	// Arrange
	c := &Checker{Current: Version{Minor: 1}}

	// Act
	only := c.URLs()
	c.SecurityCheck = true
	all := c.URLs()

	// Assert
	if !slices.Equal(only, []string{LatestURL}) {
		t.Fatalf("URLs = %v", only)
	}
	want := []string{LatestURL,
		APIBase + "/repos/domainhaven/domainhaven/security-advisories?state=published&per_page=100",
		APIBase + "/repos/domainhaven/domainhaven/contents/v0.1.0/vulnerabilities.json?ref=vulnerability-reports",
		APIBase + "/repos/domainhaven/domainhaven/contents/vX.Y.Z/vulnerabilities.json?ref=vulnerability-reports"}
	if !slices.Equal(all, want) {
		t.Fatalf("URLs = %v\nwant %v", all, want)
	}
}
