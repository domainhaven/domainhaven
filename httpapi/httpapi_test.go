package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

const (
	testUser     = "admin"
	testPassword = "correct horse battery staple"
)

// testHosts sind die Hostnamen der Test-Anfragen: der Name aus den URLs der
// Tests und example.com, das httptest.NewRequest ohne Host einsetzt.
var testHosts = []string{"domainhaven.test", "example.com"}

type stubStore struct {
	ds  model.Dataset
	err error
}

func (s stubStore) Load(context.Context) (model.Dataset, error) { return s.ds, s.err }
func (s stubStore) Save(context.Context, model.Dataset) error {
	return errors.New("stub store does not save")
}

func testUI() fstest.MapFS {
	return fstest.MapFS{
		"index.html":            {Data: []byte("<!doctype html><title>ui</title>")},
		"home.md":               {Data: []byte("# Home")},
		"pages/about.md":        {Data: []byte("# Embedded about")},
		"pages/shared.md":       {Data: []byte("# Embedded shared")},
		"assets/js/config.js":   {Data: []byte("// config")},
		"lib/markdown-pages":    {Mode: fs.ModeDir},
		".hidden":               {Data: []byte("hidden")},
		"assets/css/tokens.css": {Data: []byte(":root{}")},
		"assets/fonts/a.woff2":  {Data: []byte("wOF2")},
	}
}

type fixture struct {
	handler http.Handler
	logs    *strings.Builder
}

func newFixture(t *testing.T, st stubStore, pages fs.FS) fixture {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: st, Auth: auth, UI: testUI(), Pages: pages,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{handler: h, logs: logs}
}

func (f fixture) get(path string, withAuth bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+path, nil)
	if withAuth {
		req.SetBasicAuth(testUser, testPassword)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestNewBasicAuthRefusesMissingCredentials(t *testing.T) {
	t.Parallel()
	cases := map[string]Credentials{
		"no user":     {Password: secret.NewValue("pw")},
		"no password": {User: "admin"},
		"nothing":     {},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := NewBasicAuth(c)

			// Assert
			if !errors.Is(err, ErrNoCredentials) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestBasicAuth(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		user, password string
		send           bool
		want           int
	}{
		{"missing", "", "", false, http.StatusUnauthorized},
		{"wrong password", testUser, "wrong", true, http.StatusUnauthorized},
		{"wrong user", "root", testPassword, true, http.StatusUnauthorized},
		{"password prefix", testUser, testPassword[:5], true, http.StatusUnauthorized},
		{"empty", "", "", true, http.StatusUnauthorized},
		{"right", testUser, testPassword, true, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, stubStore{ds: model.NewDataset()}, nil)
			req := httptest.NewRequest(http.MethodGet, "/api/domains", nil)
			if tc.send {
				req.SetBasicAuth(tc.user, tc.password)
			}
			rec := httptest.NewRecorder()

			// Act
			f.handler.ServeHTTP(rec, req)

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == http.StatusUnauthorized && !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Basic ") {
				t.Errorf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
			}
		})
	}
}

func TestFailedLoginIsLoggedWithoutCredentials(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("typed-password-as-user", "another-guess")

	// Act
	f.handler.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	out := f.logs.String()
	if !strings.Contains(out, "authentication failed") || strings.Contains(out, "typed-password-as-user") || strings.Contains(out, "another-guess") {
		t.Fatalf("logs = %s", out)
	}
}

func TestAccessLogShowsRequestWithoutCredentialsQueryOrBody(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/domains?token=query-secret", strings.NewReader("body-secret"))
	req.SetBasicAuth(testUser, testPassword)
	req.Header.Set("X-Api-Key", "header-secret")
	req.RemoteAddr = "192.0.2.10:54321"

	// Act
	f.handler.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	out := f.logs.String()
	for _, want := range []string{`msg="http request"`, "method=GET", "path=/api/domains ", "status=200", "duration_ms=", "remote=192.0.2.10:54321"} {
		if !strings.Contains(out, want) {
			t.Errorf("access log lacks %q:\n%s", want, out)
		}
	}
	authHeader := req.Header.Get("Authorization")
	for _, secretPart := range []string{testPassword, authHeader, strings.TrimPrefix(authHeader, "Basic "), "query-secret", "token=", "header-secret", "body-secret"} {
		if strings.Contains(out, secretPart) {
			t.Errorf("access log contains %q:\n%s", secretPart, out)
		}
	}
}

func TestAccessLogRecordsTheStatusOfRefusedRequests(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)

	// Act
	f.get("/api/domains", false)

	// Assert
	if out := f.logs.String(); !strings.Contains(out, "status=401") || !strings.Contains(out, "path=/api/domains") {
		t.Fatalf("logs = %s", out)
	}
}

func TestHealthzIsLoggedOnlyAtDebug(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		level slog.Level
		want  bool
	}{
		"info hides it":  {slog.LevelInfo, false},
		"debug shows it": {slog.LevelDebug, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			logs := &strings.Builder{}
			h, err := NewHandler(Options{AllowedHosts: testHosts,
				Store: stubStore{}, Auth: NoAuth{}, UI: testUI(),
				Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: tc.level})),
			})
			if err != nil {
				t.Fatal(err)
			}

			// Act
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, HealthPath, nil))

			// Assert
			if got := strings.Contains(logs.String(), "path="+HealthPath); got != tc.want {
				t.Fatalf("healthz in log = %v, want %v:\n%s", got, tc.want, logs.String())
			}
		})
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		path     string
		withAuth bool
	}{
		{"healthz", "/healthz", false},
		{"unauthorised", "/", false},
		{"page", "/", true},
		{"api", "/api/domains", true},
		{"not found", "/nope.md", true},
	}
	want := map[string]string{
		"Content-Security-Policy": ContentSecurityPolicy,
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, stubStore{ds: model.NewDataset()}, nil)

			// Act
			rec := f.get(tc.path, tc.withAuth)

			// Assert
			for header, value := range want {
				if got := rec.Header().Get(header); got != value {
					t.Errorf("%s = %q, want %q", header, got, value)
				}
			}
		})
	}
}

func TestCSPForbidsFramingAndForeignScripts(t *testing.T) {
	t.Parallel()
	// Assert
	for _, part := range []string{"frame-ancestors 'none'", "script-src 'self'", "object-src 'none'", "default-src 'self'"} {
		if !strings.Contains(ContentSecurityPolicy, part) {
			t.Errorf("CSP lacks %q", part)
		}
	}
}

func TestHealthzNeedsNoAuth(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)

	// Act
	rec := f.get("/healthz", false)

	// Assert
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestListDomainsReturnsDataset(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.NewDataset()
	ds.Domains = append(ds.Domains, model.Domain{Name: "example-org.test", Source: model.SourceManual})
	f := newFixture(t, stubStore{ds: ds}, nil)

	// Act
	rec := f.get("/api/domains", true)

	// Assert
	var got model.Dataset
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got.SchemaVersion != model.CurrentSchemaVersion || len(got.Domains) != 1 || got.Domains[0].Name != "example-org.test" {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", rec.Header())
	}
}

func TestListDomainsHidesStoreErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{err: errors.New("open /data/domains.json: permission denied")}, nil)

	// Act
	rec := f.get("/api/domains", true)

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/data") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestDetailedErrorsNameTheReasonOnlyWhenOn(t *testing.T) {
	t.Parallel()
	for _, detailed := range []bool{false, true} {
		// Arrange
		h, err := NewHandler(Options{AllowedHosts: testHosts,
			Store: stubStore{err: errors.New("open /data/domains.json: permission denied\nforged line")}, Auth: NoAuth{}, UI: testUI(),
			Logger: slog.New(slog.DiscardHandler), DetailedErrors: detailed,
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()

		// Act
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/domains", nil))

		// Assert
		body := rec.Body.String()
		if rec.Code != http.StatusInternalServerError || !strings.Contains(body, "Internal Server Error") {
			t.Fatalf("detailed=%v: status = %d, body = %q", detailed, rec.Code, body)
		}
		if strings.Contains(body, "/data") != detailed {
			t.Errorf("detailed=%v: body = %q", detailed, body)
		}
		if strings.Contains(body, "\nforged") {
			t.Errorf("detailed=%v: reason not neutralised: %q", detailed, body)
		}
	}
}

func TestStaticFilesServeIndexAndMarkdown(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"/":                     "text/html; charset=utf-8",
		"/home.md":              "text/markdown; charset=utf-8",
		"/assets/js/config.js":  "text/javascript; charset=utf-8",
		"/assets/fonts/a.woff2": "font/woff2",
	}
	for path, contentType := range cases {
		t.Run(path, func(t *testing.T) {
			// Arrange
			f := newFixture(t, stubStore{}, nil)

			// Act
			rec := f.get(path, true)

			// Assert
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != contentType {
				t.Fatalf("status = %d, content type = %q", rec.Code, rec.Header().Get("Content-Type"))
			}
		})
	}
}

func TestDataPagesOverrideAndExtendEmbeddedPages(t *testing.T) {
	t.Parallel()
	// Arrange
	pages := fstest.MapFS{
		"shared.md":   {Data: []byte("# Generated shared")},
		"overview.md": {Data: []byte("# Generated overview")},
		"evil.js":     {Data: []byte("alert(1)")},
	}
	f := newFixture(t, stubStore{}, pages)

	// Act
	shared := f.get("/pages/shared.md", true)
	overview := f.get("/pages/overview.md", true)
	about := f.get("/pages/about.md", true)
	script := f.get("/pages/evil.js", true)

	// Assert
	if shared.Body.String() != "# Generated shared" {
		t.Errorf("shared = %q", shared.Body.String())
	}
	if overview.Body.String() != "# Generated overview" {
		t.Errorf("overview = %q", overview.Body.String())
	}
	if about.Body.String() != "# Embedded about" {
		t.Errorf("about = %q", about.Body.String())
	}
	if script.Code != http.StatusNotFound {
		t.Errorf("data dir served a non-Markdown file: %d", script.Code)
	}
}

func TestPathTraversalIsRefused(t *testing.T) {
	t.Parallel()
	paths := []string{
		"/../config.json",
		"/pages/../../config.json",
		"/%2e%2e/config.json",
		"/pages/%2e%2e%2fconfig.json",
		"/pages/..%2f..%2fconfig.json",
		"/pages/..%5cconfig.json",
		"/.hidden",
		"/.git/config",
		"/pages//config.json",
		"/lib/markdown-pages",
		"/" + strings.Repeat("a/", 120) + "x.md",
		"/pages/%00.md",
	}
	// Arrange
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), []byte("TOP-SECRET-CONFIG"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dataDir, "pages"), 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	pages, err := fs.Sub(root.FS(), "pages")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, stubStore{}, pages)

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			// Act
			rec := f.get(path, true)

			// Assert
			if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "TOP-SECRET") {
				t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSymlinkOutOfDataDirIsRefused(t *testing.T) {
	t.Parallel()
	// Arrange
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dataDir, "pages"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dataDir, "pages", "link.md")); err != nil {
		t.Skip("symlinks not supported:", err)
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	pages, _ := fs.Sub(root.FS(), "pages")
	f := newFixture(t, stubStore{}, pages)

	// Act
	rec := f.get("/pages/link.md", true)

	// Assert
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "TOP-SECRET") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestSafePath(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"/":                  true,
		"/home.md":           true,
		"/pages/overview.md": true,
		"/a/b-c_d.e/f.md":    true,
		"/../x":              false,
		"/pages/..":          false,
		"/.env":              false,
		"/pages/":            false,
		"//x":                false,
		"/a\\b":              false,
		"":                   false,
	}
	for in, want := range cases {
		// Act
		_, ok := safePath(in)

		// Assert
		if ok != want {
			t.Errorf("safePath(%q) = %v, want %v", in, ok, want)
		}
	}
}

func TestServeShutsDownWhenContextEnds(t *testing.T) {
	t.Parallel()
	// Arrange
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, stubStore{}, nil)
	srv := NewServer(f.handler, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln) }()
	resp, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Act
	cancel()

	// Assert
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

func TestServerHasTimeouts(t *testing.T) {
	t.Parallel()
	// Act
	srv := NewServer(http.NotFoundHandler(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Assert
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 || srv.IdleTimeout == 0 {
		t.Fatalf("server without timeouts: %+v", srv)
	}
}

func TestDebugAccessLogShowsHeaderNamesButNoValues(t *testing.T) {
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{}, Auth: auth, UI: testUI(),
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/domains?token=query-secret", nil)
	req.SetBasicAuth(testUser, testPassword)
	req.Header.Set("Cookie", "session=cookie-secret")
	req.Header.Set("X-Api-Key", "header-secret")
	req.Header.Set("User-Agent", "test-agent/1.0")

	// Act
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	out := logs.String()
	for _, want := range []string{"header_names=", "Authorization", "Cookie", "X-Api-Key", "user_agent=test-agent/1.0", "query=true", "request_bytes="} {
		if !strings.Contains(out, want) {
			t.Errorf("debug access log lacks %q:\n%s", want, out)
		}
	}
	authHeader := req.Header.Get("Authorization")
	for _, leak := range []string{testPassword, strings.TrimPrefix(authHeader, "Basic "), "cookie-secret", "session=", "header-secret", "query-secret"} {
		if strings.Contains(out, leak) {
			t.Errorf("debug access log contains %q:\n%s", leak, out)
		}
	}
}

func TestInfoAccessLogHasNoRequestDetails(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)

	// Act
	f.get("/api/domains", true)

	// Assert
	if out := f.logs.String(); strings.Contains(out, "header_names") || strings.Contains(out, "user_agent") {
		t.Fatalf("details at info:\n%s", out)
	}
}

func TestAccessLogNeutralisesLineBreaksInThePath(t *testing.T) {
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{}, Auth: NoAuth{}, UI: testUI(),
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/%0D%0Aforged", nil)

	// Act
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	out := logs.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, `"path":"/api/\\r\\nforged"`) {
		t.Fatalf("access log = %q", out)
	}
}

func TestBasicAuthKeyDiffersPerInstance(t *testing.T) {
	t.Parallel()
	// Arrange
	c := Credentials{User: testUser, Password: secret.NewValue(testPassword)}
	a, errA := NewBasicAuth(c)
	b, errB := NewBasicAuth(c)
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth(testUser, testPassword)

	// Act
	same := bytes.Equal(a.passwordMAC, b.passwordMAC)

	// Assert
	if same {
		t.Error("two instances share the same password MAC; the key is not random")
	}
	if !a.Authenticate(req) || !b.Authenticate(req) {
		t.Error("both instances must accept the right credentials")
	}
}

func TestPagesAreNotStoredByTheBrowser(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, fstest.MapFS{"overview.md": {Data: []byte("# Generated overview")}})
	cases := map[string]string{
		"/pages/overview.md":     "no-store",
		"/pages/about.md":        "no-store",
		"/":                      "private, no-cache",
		"/assets/js/config.js":   "private, no-cache",
		"/assets/css/tokens.css": "private, no-cache",
	}
	for path, want := range cases {
		// Act
		rec := f.get(path, true)

		// Assert
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != want {
			t.Errorf("%s: status = %d, Cache-Control = %q, want %q", path, rec.Code, rec.Header().Get("Cache-Control"), want)
		}
	}
}

func TestStrictTransportSecurityOnlyWithHTTPS(t *testing.T) {
	t.Parallel()
	for _, hsts := range []bool{false, true} {
		// Arrange
		h, err := NewHandler(Options{AllowedHosts: testHosts,
			Store: stubStore{ds: model.NewDataset()}, Auth: NoAuth{}, UI: testUI(), HSTS: hsts,
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/", "/api/domains", HealthPath, "/nope.md"} {
			rec := httptest.NewRecorder()

			// Act
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+path, nil))

			// Assert
			want := ""
			if hsts {
				want = StrictTransportSecurity
			}
			if got := rec.Header().Get("Strict-Transport-Security"); got != want {
				t.Errorf("hsts = %v, %s: Strict-Transport-Security = %q, want %q", hsts, path, got, want)
			}
		}
	}
}
