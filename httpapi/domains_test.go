package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar/manual"
	"github.com/domainhaven/domainhaven/secret"
)

// stubDomains merkt sich die Eingaben und liefert feste Ergebnisse.
type stubDomains struct {
	lookupErr error
	addErr    error
	lookups   []string
	adds      []manual.Input
}

func (s *stubDomains) Lookup(_ context.Context, input string) (manual.LookupResult, error) {
	s.lookups = append(s.lookups, input)
	if s.lookupErr != nil {
		return manual.LookupResult{}, s.lookupErr
	}
	return manual.LookupResult{Domain: "example-com.test", Unicode: "example-com.test", Existing: []manual.Existing{}, Accounts: []manual.AccountCheck{}}, nil
}

func (s *stubDomains) Add(_ context.Context, in manual.Input) (model.Domain, error) {
	s.adds = append(s.adds, in)
	if s.addErr != nil {
		return model.Domain{}, s.addErr
	}
	return model.Domain{Name: "example-com.test", Account: in.Account, Source: model.SourceManual}, nil
}

func domainsHandler(t *testing.T, d Domains) (http.Handler, *strings.Builder) {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), Domains: d,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

type request struct {
	path        string
	body        string
	contentType string
	noAuth      bool
	headers     map[string]string
}

func do(h http.Handler, r request) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://domainhaven.test"+r.path, strings.NewReader(r.body))
	if !r.noAuth {
		req.SetBasicAuth(testUser, testPassword)
	}
	ct := r.contentType
	if ct == "" {
		ct = "application/json"
	}
	req.Header.Set("Content-Type", ct)
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLookupReturnsTheResultAsJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	stub := &stubDomains{}
	h, _ := domainsHandler(t, stub)

	// Act
	rec := do(h, request{path: "/api/domains/lookup", body: `{"domain": "Example-Com.test"}`, contentType: "application/json; charset=utf-8"})

	// Assert
	var res manual.LookupResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Domain != "example-com.test" {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(stub.lookups) != 1 || stub.lookups[0] != "Example-Com.test" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("lookups = %v, headers = %v", stub.lookups, rec.Header())
	}
}

func TestAddReturnsCreated(t *testing.T) {
	t.Parallel()
	// Arrange
	stub := &stubDomains{}
	h, _ := domainsHandler(t, stub)

	// Act
	rec := do(h, request{path: "/api/domains", body: `{"domain": "example-com.test", "account": "Hetzner", "renewal": "9.90", "currency": "EUR"}`})

	// Assert
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"account":"Hetzner"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(stub.adds) != 1 || stub.adds[0].Renewal != "9.90" {
		t.Errorf("adds = %+v", stub.adds)
	}
}

func TestDomainRoutesRefuseUnsafeRequests(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		req  request
		want int
	}{
		"no auth":            {request{path: "/api/domains", body: `{}`, noAuth: true}, http.StatusUnauthorized},
		"form post":          {request{path: "/api/domains", body: "domain=example-com.test", contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		"text plain":         {request{path: "/api/domains/lookup", body: `{"domain":"example-com.test"}`, contentType: "text/plain"}, http.StatusUnsupportedMediaType},
		"cross site":         {request{path: "/api/domains", body: `{}`, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		"foreign origin":     {request{path: "/api/domains/lookup", body: `{}`, headers: map[string]string{"Origin": "https://attacker.example"}}, http.StatusForbidden},
		"unknown field":      {request{path: "/api/domains", body: `{"domain": "example-com.test", "source": "registrar"}`}, http.StatusBadRequest},
		"two values":         {request{path: "/api/domains/lookup", body: `{"domain": "a.example"} {"domain": "b.example"}`}, http.StatusBadRequest},
		"not json":           {request{path: "/api/domains/lookup", body: `domain`}, http.StatusBadRequest},
		"wrong type":         {request{path: "/api/domains/lookup", body: `{"domain": 1}`}, http.StatusBadRequest},
		"too large":          {request{path: "/api/domains", body: `{"notes": "` + strings.Repeat("x", MaxBodyBytes) + `"}`}, http.StatusRequestEntityTooLarge},
		"same origin header": {request{path: "/api/domains/lookup", body: `{"domain":"example-com.test"}`, headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}, http.StatusOK},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			stub := &stubDomains{}
			h, _ := domainsHandler(t, stub)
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

func TestDomainErrorsAreMappedAndInternalDetailsHidden(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err       error
		want      int
		body      string
		notInBody string
	}{
		"validation":  {&manual.ValidationError{Field: "domain", Message: "bad name"}, http.StatusBadRequest, `"field":"domain"`, ""},
		"exists":      {manual.ErrExists, http.StatusConflict, "already in DomainHaven", ""},
		"unavailable": {errors.Join(manual.ErrUnavailable, errors.New("dial tcp 192.0.2.1")), http.StatusServiceUnavailable, "public suffix list", "192.0.2.1"},
		"internal":    {errors.New("open /data/domains.json: permission denied"), http.StatusInternalServerError, "Internal Server Error", "/data"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h, logs := domainsHandler(t, &stubDomains{addErr: c.err})

			// Act
			rec := do(h, request{path: "/api/domains", body: `{"domain": "example-com.test"}`})

			// Assert
			body := rec.Body.String()
			if rec.Code != c.want || !strings.Contains(body, c.body) {
				t.Fatalf("status = %d, body = %s", rec.Code, body)
			}
			if c.notInBody != "" && (strings.Contains(body, c.notInBody) || !strings.Contains(logs.String(), c.notInBody)) {
				t.Errorf("body = %s, logs = %s", body, logs)
			}
		})
	}
}

func TestDomainRoutesAreAbsentWithoutService(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := domainsHandler(t, nil)

	// Act
	rec := do(h, request{path: "/api/domains", body: `{}`})

	// Assert
	if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
		t.Errorf("status = %d", rec.Code)
	}
}
