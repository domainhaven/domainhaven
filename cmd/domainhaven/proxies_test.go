package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestServeLogsTheClientBehindATrustedProxy(t *testing.T) {
	// Arrange: der Test verbindet sich von 127.0.0.1, wie ein Proxy auf
	// demselben Rechner
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "debug",
		"DOMAINHAVEN_TRUSTED_PROXIES": "127.0.0.1, 2001:db8::/32",
	}
	base, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	status, _ := anonymous(t, http.MethodGet, base+"/api/domains", map[string]string{"X-Forwarded-For": "203.0.113.66, 198.51.100.7"})
	stop()

	// Assert
	logs := stderr.String()
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(logs, "remote=198.51.100.7 via=127.0.0.1:") || strings.Contains(logs, "203.0.113.66") {
		t.Errorf("request line does not name the client behind the proxy:\n%s", logs)
	}
	if !strings.Contains(logs, "trusted_proxies=127.0.0.1/32,2001:db8::/32") {
		t.Errorf("effective config lacks the trusted proxies:\n%s", logs)
	}
	if strings.Contains(logs, "trusted proxies include") {
		t.Errorf("warning for a list of proxies only:\n%s", logs)
	}
}

func TestServeWarnsWhenTrustedProxiesIncludeVeryLargeNetworks(t *testing.T) {
	// Arrange: zwei Hälften decken alle IPv4-Adressen ab, ohne /0 zu sein;
	// die Warnung steht auch auf dem Default warn im Log
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "",
		"DOMAINHAVEN_TRUSTED_PROXIES": "172.18.0.0/16, 0.0.0.0/1, 128.0.0.0/1",
	}

	// Act
	_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")
	stop()

	// Assert
	logs := stderr.String()
	if !strings.Contains(logs, "level=WARN msg=\"trusted proxies include very large networks") ||
		!strings.Contains(logs, "entries=0.0.0.0/1,128.0.0.0/1 ") {
		t.Fatalf("no warning naming the large networks:\n%s", logs)
	}
	if strings.Contains(logs, "172.18.0.0/16 env=") || strings.Contains(logs, "include every address") {
		t.Errorf("warning names the wrong entries:\n%s", logs)
	}
}

func TestServeWarnsWhenTrustedProxiesIncludeEveryAddress(t *testing.T) {
	cases := map[string]string{
		"every ipv4":         "172.18.0.0/16, 0.0.0.0/0",
		"every ipv6":         "::/0",
		"every ipv4 as 4in6": "::ffff:0:0/96",
	}
	for name, list := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: die Warnung steht auch auf dem Default warn im Log
			vars := map[string]string{
				"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "",
				"DOMAINHAVEN_TRUSTED_PROXIES": list,
			}

			// Act
			_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")
			stop()

			// Assert
			logs := stderr.String()
			if !strings.Contains(logs, "level=WARN msg=\"trusted proxies include every address") || !strings.Contains(logs, "DOMAINHAVEN_TRUSTED_PROXIES") {
				t.Fatalf("no warning for %q:\n%s", list, logs)
			}
		})
	}
}

func TestServeRefusesInvalidTrustedProxies(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "none",
		"DOMAINHAVEN_TRUSTED_PROXIES": "172.18.0.0/16, proxy.internal",
	})

	// Act
	code := run(context.Background(), []string{"serve"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_TRUSTED_PROXIES") || !strings.Contains(stderr.String(), `"proxy.internal"`) {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestServeFollowsTheSchemeOfTheBaseURL(t *testing.T) {
	cases := map[string]struct {
		baseURL string
		hsts    bool
		warn    bool
	}{
		"https":              {"https://domains.portfolio.test", true, false},
		"http outside":       {"http://domains.portfolio.test:8080", false, true},
		"http local network": {"http://192.168.1.20:8080", false, false},
		"not set":            {"", false, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: die Warnung steht auch auf dem Default warn im Log
			vars := map[string]string{
				"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "",
				"DOMAINHAVEN_BASE_URL": c.baseURL,
			}

			// Act
			base, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")
			resp, err := http.Get(base + "/healthz")
			stop()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if got := resp.Header.Get("Strict-Transport-Security") != ""; got != c.hsts {
				t.Errorf("Strict-Transport-Security = %q", resp.Header.Get("Strict-Transport-Security"))
			}
			logs := stderr.String()
			if got := strings.Contains(logs, `level=WARN msg="the base URL uses http://`); got != c.warn {
				t.Errorf("warning = %v, want %v:\n%s", got, c.warn, logs)
			}
		})
	}
}
