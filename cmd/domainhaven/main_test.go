package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
)

// testEnv setzt DOMAINHAVEN_LOG_LEVEL=info, solange vars die Variable nicht
// nennt: die meisten Tests prüfen Zeilen auf INFO, der Default in prod ist
// aber warn. Wer den Default prüft, nennt die Variable mit leerem Wert.
func testEnv(vars map[string]string) (env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	if _, set := vars["DOMAINHAVEN_LOG_LEVEL"]; !set {
		vars = maps.Clone(vars)
		if vars == nil {
			vars = map[string]string{}
		}
		vars["DOMAINHAVEN_LOG_LEVEL"] = "info"
	}
	return env{
		getenv: func(name string) string { return vars[name] },
		environ: func() []string {
			list := make([]string, 0, len(vars))
			for k, v := range vars {
				list = append(list, k+"="+v)
			}
			return list
		},
		readFile: func(string) ([]byte, error) { return nil, fs.ErrNotExist },
		stdout:   &stdout,
		stderr:   &stderr,
	}, &stdout, &stderr
}

func TestVersionPrintsBuildInfo(t *testing.T) {
	// Arrange
	e, stdout, _ := testEnv(nil)

	// Act
	code := run(context.Background(), []string{"version"}, e)

	// Assert
	if code != 0 || !strings.HasPrefix(stdout.String(), "domainhaven dev") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestServeRefusesToStartWithoutCredentials(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH_USER": "admin"})

	// Act
	code := run(context.Background(), []string{"serve"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_AUTH_PASSWORD") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestUnknownCommandShowsUsage(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(nil)

	// Act
	code := run(context.Background(), []string{"frobnicate"}, e)

	// Assert
	if code != 2 || !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

// fakeRegistry hat einen Adapter "fake", der feste Domains liefert, und
// einen Adapter "broken", der immer scheitert. Kein Netzzugriff.
func fakeRegistry(t *testing.T) *registrar.Registry {
	t.Helper()
	r := registrar.NewRegistry()
	exp := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(r.Register("fake", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return fakeReader{domains: []model.Domain{{Name: "fixture.example", Expires: &exp}}}, nil
	}))
	must(r.Register("broken", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return fakeReader{err: errors.New("registrar unavailable")}, nil
	}))
	return r
}

type fakeReader struct {
	domains []model.Domain
	err     error
}

func (f fakeReader) ListDomains(context.Context) ([]model.Domain, error) { return f.domains, f.err }

func dataDirWithConfig(t *testing.T, config string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fileEnv(vars map[string]string, registry *registrar.Registry) (env, *bytes.Buffer, *bytes.Buffer) {
	e, stdout, stderr := testEnv(vars)
	e.readFile = os.ReadFile
	e.registry = registry
	return e, stdout, stderr
}

func TestSyncWritesDomainsAndPages(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "demo", "adapter": "fake", "label": "Demo"}]}`)
	e, stdout, _ := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 0 || !strings.Contains(stdout.String(), "demo: 1 domain") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "domains.json"))
	if err != nil || !strings.Contains(string(data), `"fixture.example"`) {
		t.Fatalf("domains.json = %s, %v", data, err)
	}
	for _, page := range []string{"overview.md", "domains.md", "registrars.md", "deadlines.md", "account-demo.md"} {
		if _, err := os.Stat(filepath.Join(dir, "pages", page)); err != nil {
			t.Errorf("%s: %v", page, err)
		}
	}
}

func TestSyncFailsForUnknownAdapterBeforeAnyCall(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "demo", "adapter": "inxw"}]}`)
	e, _, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "unknown registrar adapter") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestSyncRecordsFailingAccountAndKeepsOthers(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "demo", "adapter": "fake"}, {"id": "down", "adapter": "broken"}]}`)
	e, stdout, _ := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, fakeRegistry(t))

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 1 || !strings.Contains(stdout.String(), "down: failed: registrar unavailable") || !strings.Contains(stdout.String(), "demo: 1 domain") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestSyncWithINWXAccountWithoutSecretsFailsWithoutNetwork(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "inwx-main", "adapter": "inwx", "secrets": {"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"}}]}`)
	e, stdout, _ := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, nil)

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 1 || !strings.Contains(stdout.String(), "DOMAINHAVEN_INWX_MAIN_PASSWORD") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestSyncDetectsAccountFromVariablesWithoutConfigAndReportsGap(t *testing.T) {
	// Arrange
	e, stdout, stderr := testEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR":       t.TempDir(),
		"DOMAINHAVEN_INWX_MAIN_USER": "test-only-user-value",
	})

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	out := stdout.String()
	if code != 1 || !strings.Contains(out, "inwx-main: failed") || !strings.Contains(out, "DOMAINHAVEN_INWX_MAIN_PASSWORD") {
		t.Fatalf("code = %d, stdout = %q", code, out)
	}
	logs := stderr.String()
	for _, want := range []string{`msg="account detected from environment"`, `msg="incomplete credentials`, "DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs+out, "test-only-user-value") {
		t.Errorf("secret value leaked:\n%s\n%s", logs, out)
	}
}

func TestSyncPrefersConfigAccountOverDetectedSameVariables(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "main", "adapter": "inwx", "secrets": {"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"}}]}`)
	e, stdout, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_INWX_MAIN_USER": "test-only-user-value"}, nil)

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	out := stdout.String()
	if code != 1 || !strings.Contains(out, "1 of 1 accounts failed") || strings.Contains(out, "inwx-main") {
		t.Fatalf("code = %d, stdout = %q", code, out)
	}
	if !strings.Contains(stderr.String(), "config.json takes precedence") {
		t.Errorf("log lacks the skip:\n%s", stderr.String())
	}
}

func TestSyncWithIONOSAccountWithoutKeyFailsWithoutNetwork(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "ionos-main", "adapter": "ionos", "secrets": {"api_key": "DOMAINHAVEN_IONOS_MAIN_API_KEY"}}]}`)
	e, stdout, _ := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, nil)

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 1 || !strings.Contains(stdout.String(), "DOMAINHAVEN_IONOS_MAIN_API_KEY") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestSyncWithOVHcloudAccountWithoutKeysFailsWithoutNetwork(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"accounts": [{"id": "ovhcloud-main", "adapter": "ovhcloud", "endpoint": "eu", "secrets": {"application_key": "DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_KEY", "application_secret": "DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_SECRET", "consumer_key": "DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY"}}]}`)
	e, stdout, _ := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, nil)

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	if code != 1 || !strings.Contains(stdout.String(), "DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY") {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestServeSyncsAtStartServesPagesAndAcceptsTrigger(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "accounts": [{"id": "demo", "adapter": "fake"}]}`)
	e, _, stderr := fileEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}, fakeRegistry(t))
	addr := make(chan string, 1)
	e.listen = func(network, address string) (net.Listener, error) {
		ln, err := net.Listen(network, address)
		if err == nil {
			addr <- ln.Addr().String()
		}
		return ln, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"serve"}, e) }()
	base := "http://" + <-addr
	get := func(path string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		req.SetBasicAuth("admin", "test-only-password")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	// Act
	var overview string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, overview = get("/pages/overview.md"); strings.Contains(overview, "fixture&#46;example") {
			break
		}
	}
	req, _ := http.NewRequest(http.MethodPost, base+"/api/sync", strings.NewReader("{}"))
	req.SetBasicAuth("admin", "test-only-password")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	cancel()

	// Assert
	if !strings.Contains(overview, "fixture&#46;example") {
		t.Errorf("generated overview not served:\n%s", overview)
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusConflict {
		t.Errorf("POST /api/sync = %d", resp.StatusCode)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve exit code = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestHealthcheckSucceedsWhenServerAnswers(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	}))
	defer srv.Close()
	e, stdout, _ := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LISTEN_ADDR": srv.Listener.Addr().String()})

	// Act
	code := run(context.Background(), []string{"healthcheck"}, e)

	// Assert
	if code != 0 || stdout.String() != "ok\n" {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestHealthcheckUsesLoopbackForUnspecifiedHost(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LISTEN_ADDR": ":" + port})

	// Act
	code := run(context.Background(), []string{"healthcheck"}, e)

	// Assert
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestHealthcheckFailsOnErrorStatus(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LISTEN_ADDR": srv.Listener.Addr().String()})

	// Act
	code := run(context.Background(), []string{"healthcheck"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "503") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestHealthcheckFailsWhenNothingListens(t *testing.T) {
	// Arrange
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LISTEN_ADDR": addr})

	// Act
	code := run(context.Background(), []string{"healthcheck"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "domainhaven healthcheck:") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

// logLines liest JSON-Logzeilen; jede Zeile muss ein JSON-Objekt sein.
func logLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for line := range strings.Lines(out) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %v\n%s", err, line)
		}
		lines = append(lines, entry)
	}
	return lines
}

func findLine(lines []map[string]any, msg string) map[string]any {
	for _, l := range lines {
		if l["msg"] == msg {
			return l
		}
	}
	return nil
}

func TestServeLogsJSONWithStartupSummaryAccessLogAndShutdown(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "rdap_enabled": false,
	  "accounts": [{"id": "demo", "adapter": "fake", "endpoint": "ote"}]}`)
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
		"DOMAINHAVEN_LOG_FORMAT": "json",
	}
	base, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t))

	// Act
	waitFor(t, base+"/api/domains?token=query-secret", "fixture.example")
	if status, _ := anonymous(t, http.MethodGet, base+"/healthz", nil); status != http.StatusOK {
		t.Fatalf("GET /healthz = %d", status)
	}
	// 202 erst, wenn der erste Lauf samt Logzeile fertig ist; vorher 409
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if status, _ := call(t, http.MethodPost, base+"/api/sync", ""); status == http.StatusAccepted || time.Now().After(deadline) {
			break
		}
	}
	stop()

	// Assert
	out := stderr.String()
	lines := logLines(t, out)
	start := findLine(lines, "starting")
	if start == nil || start["auth"] != "basic" || start["log_format"] != "json" || start["accounts"] != float64(1) || start["version"] != "dev" {
		t.Errorf("startup summary = %v", start)
	}
	if acc := findLine(lines, "account configured"); acc == nil || acc["account"] != "demo" || acc["adapter"] != "fake" || acc["endpoint"] != "ote" {
		t.Errorf("account line = %v", acc)
	}
	if synced := findLine(lines, "account synced"); synced == nil || synced["domains"] != float64(1) {
		t.Errorf("account synced line = %v", synced)
	}
	if finished := findLine(lines, "sync finished"); finished == nil || finished["next_run"] == nil {
		t.Errorf("sync finished line = %v", finished)
	}
	if req := findLine(lines, "http request"); req == nil || req["path"] != "/api/domains" || req["status"] != float64(200) || req["method"] != "GET" {
		t.Errorf("access log line = %v", req)
	}
	if findLine(lines, "shutting down") == nil || findLine(lines, "stopped") == nil {
		t.Errorf("shutdown is not logged:\n%s", out)
	}
	for _, leak := range []string{"test-only-password", "query-secret", "/healthz", "Authorization"} {
		if strings.Contains(out, leak) {
			t.Errorf("log contains %q:\n%s", leak, out)
		}
	}
}

func TestServeLogsTextByDefault(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none"}
	_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	stop()

	// Assert
	out := stderr.String()
	if !strings.Contains(out, "level=INFO msg=starting") || !strings.Contains(out, "log_format=text") || strings.HasPrefix(out, "{") {
		t.Fatalf("stderr = %s", out)
	}
}

func TestServeShowsBannerAndEnvironmentAtDefaultLevel(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
	}{
		{mode: "", want: "env=prod"},
		{mode: "dev", want: "env=dev"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			// Arrange
			vars := map[string]string{
				"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_ENV": tc.mode, "DOMAINHAVEN_LOG_LEVEL": "",
				"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
			}
			_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

			// Act
			stop()

			// Assert
			out := stderr.String()
			if !strings.Contains(out, startBanner) {
				t.Errorf("log lacks the banner:\n%s", out)
			}
			if !strings.Contains(out, "level=INFO msg=starting "+tc.want+" ") {
				t.Errorf("log lacks the starting line with %s:\n%s", tc.want, out)
			}
			if tc.mode == "dev" != strings.Contains(out, "DEV – do not run publicly") {
				t.Errorf("dev warning does not match mode %q:\n%s", tc.mode, out)
			}
			if strings.Contains(out, "test-only-password") {
				t.Errorf("log contains the password:\n%s", out)
			}
		})
	}
}

func TestStartBannerIsPlainNarrowASCII(t *testing.T) {
	for line := range strings.Lines(startBanner) {
		line = strings.TrimSuffix(line, "\n")
		if len(line) > 72 {
			t.Errorf("line is %d columns wide: %q", len(line), line)
		}
		for _, r := range line {
			if r < 0x20 || r > 0x7e {
				t.Errorf("line contains %U: %q", r, line)
			}
		}
	}
}

func TestServeLogsOnlyJSONWithEnvironmentAtDefaultLevel(t *testing.T) {
	// Arrange
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_LOG_LEVEL": "", "DOMAINHAVEN_LOG_FORMAT": "json",
		"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}
	_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	stop()

	// Assert
	out := stderr.String()
	lines := logLines(t, out)
	start := findLine(lines, "starting")
	if start == nil || start["env"] != "prod" || start["level"] != "INFO" || start["log_level"] != "WARN" {
		t.Errorf("startup line = %v\n%s", start, out)
	}
	if strings.Contains(out, "test-only-password") {
		t.Errorf("log contains the password:\n%s", out)
	}
}

func TestDebugLogsEffectiveConfigWithoutSecretValues(t *testing.T) {
	// Arrange
	cfg := config.Config{ListenAddr: ":8080", DataDir: "/data", Auth: config.AuthBasic, LogFormat: config.LogFormatText,
		Accounts: []model.RegistrarAccount{{ID: "inwx-main", Adapter: "inwx", Secrets: map[string]string{
			"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD", "totp_secret": "DOMAINHAVEN_INWX_MAIN_TOTP_SECRET",
		}}}}
	vars := map[string]string{
		"DOMAINHAVEN_AUTH_USER": "admin-value", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
		"DOMAINHAVEN_INWX_MAIN_USER":          "inwx-user-value",
		"DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE": "/run/secrets/inwx_password",
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Act
	logEffectiveConfig(log, cfg, cfg.Accounts, func(k string) string { return vars[k] })

	// Assert
	out := logs.String()
	for _, want := range []string{
		`msg="effective config"`, `auth_secrets.user="set via DOMAINHAVEN_AUTH_USER"`,
		`auth_secrets.password="set via DOMAINHAVEN_AUTH_PASSWORD"`,
		`secrets.user="set via DOMAINHAVEN_INWX_MAIN_USER"`,
		`secrets.password="set via DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE"`,
		`secrets.totp_secret="not set (DOMAINHAVEN_INWX_MAIN_TOTP_SECRET or DOMAINHAVEN_INWX_MAIN_TOTP_SECRET_FILE)"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{"admin-value", "test-only-password", "inwx-user-value", "/run/secrets/inwx_password"} {
		if strings.Contains(out, leak) {
			t.Errorf("log contains %q:\n%s", leak, out)
		}
	}
}

func TestInfoLogsNoEffectiveConfig(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none"}
	_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	stop()

	// Assert
	if out := stderr.String(); strings.Contains(out, "effective config") || strings.Contains(out, "level=DEBUG") {
		t.Fatalf("debug lines at info:\n%s", out)
	}
}
