package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

func noAuthHandler(t *testing.T, d Domains) http.Handler {
	t.Helper()
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: NoAuth{}, UI: testUI(), Domains: d,
		Logger: slog.New(slog.NewTextHandler(&strings.Builder{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestNoAuthServesWithoutCredentials(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/", "/api/domains", "/healthz"} {
		t.Run(path, func(t *testing.T) {
			// Arrange
			h := noAuthHandler(t, nil)
			req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+path, nil)
			rec := httptest.NewRecorder()

			// Act
			h.ServeHTTP(rec, req)

			// Assert
			if rec.Code != http.StatusOK || rec.Header().Get("WWW-Authenticate") != "" {
				t.Fatalf("status = %d, WWW-Authenticate = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != ContentSecurityPolicy {
				t.Errorf("CSP = %q", got)
			}
		})
	}
}

func TestNoAuthKeepsThePostProtections(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		req  request
		want int
	}{
		"cross site":     {request{path: "/api/domains", body: `{}`, noAuth: true, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		"foreign origin": {request{path: "/api/domains/lookup", body: `{}`, noAuth: true, headers: map[string]string{"Origin": "https://attacker.example"}}, http.StatusForbidden},
		"form post":      {request{path: "/api/domains", body: "domain=example-com.test", noAuth: true, contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		"too large":      {request{path: "/api/domains", body: `{"notes": "` + strings.Repeat("x", MaxBodyBytes) + `"}`, noAuth: true}, http.StatusRequestEntityTooLarge},
		"same origin":    {request{path: "/api/domains/lookup", body: `{"domain":"example-com.test"}`, noAuth: true, headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}, http.StatusOK},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			stub := &stubDomains{}
			h := noAuthHandler(t, stub)

			// Act
			rec := do(h, c.req)

			// Assert
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, c.want, rec.Body)
			}
			if c.want != http.StatusOK && (len(stub.adds) != 0 || len(stub.lookups) != 0) {
				t.Errorf("service was called: %v %v", stub.adds, stub.lookups)
			}
		})
	}
}
