package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// anonymous schickt eine Anfrage ohne Zugangsdaten.
func anonymous(t *testing.T, method, url string, headers map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(`{"domain":"example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func previewDir(t *testing.T) string {
	t.Helper()
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "rdap_enabled": false}`)
	stored := `{"schema_version": 1, "domains": [{"name": "beispiel.de", "account": "Hetzner", "source": "manual"}]}`
	if err := os.WriteFile(filepath.Join(dir, "domains.json"), []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestServeRequiresAuthByDefault(t *testing.T) {
	// Arrange
	base, stop := startServe(t, previewDir(t), newOfflineInternet(t), "-no-sync")

	// Act
	status, _ := anonymous(t, http.MethodGet, base+"/api/domains", nil)
	_, header := call(t, http.MethodGet, base+"/header.md", "")
	stop()

	// Assert
	if status != http.StatusUnauthorized {
		t.Errorf("GET /api/domains without credentials = %d, want 401", status)
	}
	if strings.Contains(header, "authentication is off") {
		t.Errorf("header.md shows the note although authentication is on:\n%s", header)
	}
}

func TestServeWithAuthOffServesWithoutCredentialsAndWarns(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none"}
	base, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	indexStatus, _ := anonymous(t, http.MethodGet, base+"/", nil)
	apiStatus, domains := anonymous(t, http.MethodGet, base+"/api/domains", nil)
	_, header := anonymous(t, http.MethodGet, base+"/header.md", nil)
	foreignStatus, _ := anonymous(t, http.MethodPost, base+"/api/domains/lookup", map[string]string{"Origin": "https://attacker.example"})
	stop()

	// Assert
	if indexStatus != http.StatusOK || apiStatus != http.StatusOK || !strings.Contains(domains, "beispiel.de") {
		t.Errorf("GET / = %d, GET /api/domains = %d %s", indexStatus, apiStatus, domains)
	}
	if !strings.Contains(header, `class="dh-header-note"`) || !strings.Contains(header, "authentication is off") {
		t.Errorf("header.md lacks the note:\n%s", header)
	}
	if foreignStatus != http.StatusForbidden {
		t.Errorf("POST from a foreign origin = %d, want 403", foreignStatus)
	}
	logs := stderr.String()
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "AUTHENTICATION IS OFF") {
		t.Errorf("no warning in the log:\n%s", logs)
	}
}

func TestServeWithAuthOffRefusesSetCredentials(t *testing.T) {
	cases := map[string]string{
		"user":          "DOMAINHAVEN_AUTH_USER",
		"password":      "DOMAINHAVEN_AUTH_PASSWORD",
		"password file": "DOMAINHAVEN_AUTH_PASSWORD_FILE",
	}
	for name, variable := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e, _, stderr := testEnv(map[string]string{
				"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "none", variable: "set",
			})

			// Act
			code := run(context.Background(), []string{"serve"}, e)

			// Assert
			if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_AUTH=none") {
				t.Fatalf("code = %d, stderr = %q", code, stderr.String())
			}
		})
	}
}

func TestServeWithUnknownAuthValueRefusesToStart(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "off",
		"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	})

	// Act
	code := run(context.Background(), []string{"serve"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_AUTH") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}
