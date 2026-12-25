package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// statusWithHost schickt GET url mit dem Host-Header host und der Anmeldung
// der Tests.
func statusWithHost(t *testing.T, url, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.SetBasicAuth("admin", "test-only-password")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestServeAnswersOnlyUnderItsOwnHostNames(t *testing.T) {
	modes := map[string]map[string]string{
		"basic": {"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password"},
		"none":  {"DOMAINHAVEN_AUTH": "none"},
	}
	hosts := map[string]int{
		"":                            http.StatusOK, // die Adresse des Listeners, eine IP-Adresse
		"localhost:8080":              http.StatusOK,
		"domains.portfolio.test":      http.StatusOK,
		"Domains.Portfolio.test:8443": http.StatusOK,
		"domainhaven:8080":            http.StatusOK,
		"proxy.internal":              http.StatusOK,
		"other.example:8080":          http.StatusMisdirectedRequest,
		"www.domains.portfolio.test":  http.StatusMisdirectedRequest,
	}
	for mode, vars := range modes {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			vars["DOMAINHAVEN_DATA_DIR"] = previewDir(t)
			vars["DOMAINHAVEN_BASE_URL"] = "https://domains.portfolio.test/"
			vars["DOMAINHAVEN_ALLOWED_HOSTS"] = "domainhaven, Proxy.Internal"
			base, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

			// Act
			got := make(map[string]int, len(hosts))
			for host := range hosts {
				got[host], _ = statusWithHost(t, base+"/api/domains", host)
			}
			healthStatus, _ := statusWithHost(t, base+"/healthz", "other.example:8080")
			_, hint := statusWithHost(t, base+"/", "other.example:8080")
			stop()

			// Assert
			for host, want := range hosts {
				if got[host] != want {
					t.Errorf("Host %q: status = %d, want %d", host, got[host], want)
				}
			}
			if healthStatus != http.StatusOK {
				t.Errorf("GET /healthz under a foreign name = %d, want 200", healthStatus)
			}
			if !strings.Contains(hint, "DOMAINHAVEN_BASE_URL") || !strings.Contains(hint, "DOMAINHAVEN_ALLOWED_HOSTS") {
				t.Errorf("hint = %q", hint)
			}
			if logs := stderr.String(); strings.Count(logs, "host name not allowed") != 2 || !strings.Contains(logs, "host=other.example") {
				t.Errorf("log should name each refused host once:\n%s", logs)
			}
		})
	}
}

func TestServeRefusesInvalidAllowedHosts(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
		"DOMAINHAVEN_ALLOWED_HOSTS": "https://domains.portfolio.test",
	})

	// Act
	code := run(context.Background(), []string{"serve"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_ALLOWED_HOSTS") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}
