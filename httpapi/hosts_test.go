package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

// hostFixture baut den Handler mit Anmeldung (basic) oder ohne (none). Die
// erlaubten Namen stehen für den Host der Basis-URL und einen Eintrag aus
// DOMAINHAVEN_ALLOWED_HOSTS.
func hostFixture(t *testing.T, mode string) (http.Handler, *strings.Builder) {
	t.Helper()
	var auth Authenticator = NoAuth{}
	if mode == "basic" {
		basic, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
		if err != nil {
			t.Fatal(err)
		}
		auth = basic
	}
	logs := &strings.Builder{}
	h, err := NewHandler(Options{
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(),
		Calendar:     &fakeCalendar{token: calendarTestToken},
		AllowedHosts: []string{"domains.portfolio.test", "domainhaven"},
		Logger:       slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

// getWithHost schickt GET path mit dem Host-Header host und der Anmeldung.
func getWithHost(h http.Handler, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	req.SetBasicAuth(testUser, testPassword)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var authModes = []string{"basic", "none"}

func TestHostCheckAcceptsOwnNames(t *testing.T) {
	t.Parallel()
	hosts := map[string]string{
		"ipv4":                       "192.0.2.10",
		"ipv4 with port":             "192.0.2.10:8080",
		"loopback":                   "127.0.0.1",
		"loopback with port":         "127.0.0.1:8080",
		"ipv6 in brackets":           "[2001:db8::1]",
		"ipv6 in brackets with port": "[2001:db8::1]:8080",
		"ipv6 loopback with port":    "[::1]:8080",
		"localhost":                  "localhost",
		"localhost with port":        "localhost:8080",
		"localhost upper case":       "LOCALHOST:8080",
		"localhost with final dot":   "localhost.",
		"base url host":              "domains.portfolio.test",
		"base url host with port":    "domains.portfolio.test:8443",
		"base url host upper case":   "Domains.Portfolio.TEST",
		"allowed host":               "domainhaven",
		"allowed host with port":     "domainhaven:8080",
	}
	for _, mode := range authModes {
		for name, host := range hosts {
			t.Run(mode+"/"+name, func(t *testing.T) {
				// Arrange
				h, logs := hostFixture(t, mode)

				// Act
				rec := getWithHost(h, host, "/api/domains")

				// Assert
				if rec.Code != http.StatusOK {
					t.Fatalf("Host %q: status = %d, body = %s", host, rec.Code, rec.Body)
				}
				if logs.Len() != 0 {
					t.Errorf("Host %q logged:\n%s", host, logs)
				}
			})
		}
	}
}

func TestHostCheckRefusesOtherNames(t *testing.T) {
	t.Parallel()
	hosts := map[string]string{
		"foreign name":              "other.example",
		"foreign name with port":    "other.example:8080",
		"subdomain of localhost":    "app.localhost:8080",
		"subdomain of allowed host": "www.domains.portfolio.test",
		"allowed host as prefix":    "domains.portfolio.test.other.example",
		"name that looks like ip":   "192.0.2.10.other.example",
		"two ports":                 "other.example:80:80",
		"empty":                     "",
	}
	for _, mode := range authModes {
		for name, host := range hosts {
			t.Run(mode+"/"+name, func(t *testing.T) {
				// Arrange
				h, _ := hostFixture(t, mode)

				// Act
				rec := getWithHost(h, host, "/api/domains")

				// Assert
				if rec.Code != http.StatusMisdirectedRequest {
					t.Fatalf("Host %q: status = %d, want 421", host, rec.Code)
				}
				body := rec.Body.String()
				for _, want := range []string{"DOMAINHAVEN_BASE_URL", "DOMAINHAVEN_ALLOWED_HOSTS"} {
					if !strings.Contains(body, want) {
						t.Errorf("hint lacks %s: %s", want, body)
					}
				}
				if host != "" && strings.Contains(body, strings.Split(host, ":")[0]) {
					t.Errorf("response repeats the host: %s", body)
				}
				if got := rec.Header().Get("Content-Security-Policy"); got != ContentSecurityPolicy {
					t.Errorf("CSP = %q", got)
				}
				if rec.Header().Get("WWW-Authenticate") != "" {
					t.Errorf("host check ran after the sign-in: WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
				}
			})
		}
	}
}

func TestHostCheckComesBeforeTheSignIn(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := hostFixture(t, "basic")
	req := httptest.NewRequest(http.MethodGet, "/api/domains", nil)
	req.Host = "other.example"
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusMisdirectedRequest || rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("status = %d, WWW-Authenticate = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestHostCheckCoversEveryRouteButHealthz(t *testing.T) {
	t.Parallel()
	cases := map[string]int{
		"/healthz":                http.StatusOK,
		"/":                       http.StatusMisdirectedRequest,
		"/pages/about.md":         http.StatusMisdirectedRequest,
		"/api/domains":            http.StatusMisdirectedRequest,
		"/api/calendar":           http.StatusMisdirectedRequest,
		"/calendar.ics?token=abc": http.StatusMisdirectedRequest,
		"/healthz/":               http.StatusMisdirectedRequest,
	}
	for _, mode := range authModes {
		for path, want := range cases {
			t.Run(mode+path, func(t *testing.T) {
				// Arrange
				h, _ := hostFixture(t, mode)

				// Act
				rec := getWithHost(h, "other.example:8080", path)

				// Assert
				if rec.Code != want {
					t.Fatalf("GET %s = %d, want %d", path, rec.Code, want)
				}
			})
		}
	}
}

func TestHostCheckRefusesPostBeforeItReachesTheService(t *testing.T) {
	t.Parallel()
	for _, mode := range authModes {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			stub := &stubDomains{}
			auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
			if err != nil {
				t.Fatal(err)
			}
			o := Options{Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), Domains: stub,
				Logger: slog.New(slog.NewTextHandler(&strings.Builder{}, nil))}
			if mode == "none" {
				o.Auth = NoAuth{}
			}
			h, err := NewHandler(o)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/domains", strings.NewReader(`{"domain": "example-com.test", "account": "Hetzner"}`))
			req.Host = "other.example"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "http://other.example")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.SetBasicAuth(testUser, testPassword)
			rec := httptest.NewRecorder()

			// Act
			h.ServeHTTP(rec, req)

			// Assert
			if rec.Code != http.StatusMisdirectedRequest || len(stub.adds) != 0 {
				t.Fatalf("status = %d, adds = %v", rec.Code, stub.adds)
			}
		})
	}
}

func TestHostCheckLogsEachRefusedNameOnce(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := hostFixture(t, "none")

	// Act
	for range 3 {
		getWithHost(h, "other.example:8080", "/")
	}
	getWithHost(h, "second.example", "/")

	// Assert
	out := logs.String()
	if got := strings.Count(out, "host name not allowed"); got != 2 {
		t.Fatalf("%d log lines, want 2:\n%s", got, out)
	}
	for _, want := range []string{"level=WARN", "host=other.example", "host=second.example", "DOMAINHAVEN_ALLOWED_HOSTS", "DOMAINHAVEN_BASE_URL"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestHostCheckStopsLoggingAfterManyNames(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := hostFixture(t, "none")

	// Act
	for i := range 3 * maxReportedHosts {
		getWithHost(h, fmt.Sprintf("name-%d.example", i), "/")
	}

	// Assert
	if got := strings.Count(logs.String(), "host name not allowed"); got != maxReportedHosts {
		t.Fatalf("%d log lines, want %d", got, maxReportedHosts)
	}
}

func TestHostWithoutPort(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"portfolio.test":       "portfolio.test",
		"Portfolio.TEST:8080":  "portfolio.test",
		"portfolio.test.":      "portfolio.test",
		"portfolio.test.:443":  "portfolio.test",
		"192.0.2.1:80":         "192.0.2.1",
		"[::1]":                "::1",
		"[::1]:8080":           "::1",
		"::1":                  "::1",
		"[2001:DB8::1]:8080":   "2001:db8::1",
		"":                     "",
		"portfolio.test:80:80": "portfolio.test:80:80",
		"portfolio.test:":      "portfolio.test",
		"[fe80::1%25eth0]:80":  "fe80::1%25eth0",
	}
	for in, want := range cases {
		t.Run(in, func(t *testing.T) {
			// Act
			got := hostWithoutPort(in)

			// Assert
			if got != want {
				t.Fatalf("hostWithoutPort(%q) = %q, want %q", in, got, want)
			}
		})
	}
}
