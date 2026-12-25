package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

// stubAccountDomains merkt sich die Aufrufe und liefert ein festes Ergebnis.
type stubAccountDomains struct {
	err   error
	calls []string
}

func (s *stubAccountDomains) RemoveAccountDomains(_ context.Context, id string) (dhsync.AccountDomainsResult, error) {
	s.calls = append(s.calls, id)
	if s.err != nil {
		return dhsync.AccountDomainsResult{}, s.err
	}
	return dhsync.AccountDomainsResult{Account: id, Domains: 54}, nil
}

func accountDomainsHandler(t *testing.T, a AccountDomains) (http.Handler, *strings.Builder) {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &strings.Builder{}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), AccountDomains: a,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

func TestRemoveAccountDomainsAnswersWithTheCount(t *testing.T) {
	t.Parallel()
	// Arrange
	a := &stubAccountDomains{}
	h, _ := accountDomainsHandler(t, a)

	// Act
	rec := do(h, request{path: "/api/accounts/ionos-old/domains/remove", body: "{}"})

	// Assert
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"account":"ionos-old","domains":54}` {
		t.Errorf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if strings.Join(a.calls, ",") != "ionos-old" {
		t.Errorf("calls = %v", a.calls)
	}
}

func TestRemoveAccountDomainsMapsErrorsAndGuardsTheRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		req  request
		want int
		body string
	}{
		{"unknown account", dhsync.ErrAccountNotFound, request{path: "/api/accounts/x/domains/remove", body: "{}"}, http.StatusNotFound, "no domains of this account"},
		{"still configured", dhsync.ErrAccountConfigured, request{path: "/api/accounts/x/domains/remove", body: "{}"}, http.StatusConflict, "still configured"},
		{"store fails", errors.New("disk full"), request{path: "/api/accounts/x/domains/remove", body: "{}"}, http.StatusInternalServerError, "Internal Server Error"},
		{"no auth", nil, request{path: "/api/accounts/x/domains/remove", body: "{}", noAuth: true}, http.StatusUnauthorized, ""},
		{"form post", nil, request{path: "/api/accounts/x/domains/remove", body: "a=b", contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType, ""},
		{"cross origin", nil, request{path: "/api/accounts/x/domains/remove", body: "{}", headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden, ""},
		{"unknown field", nil, request{path: "/api/accounts/x/domains/remove", body: `{"x":1}`}, http.StatusBadRequest, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			a := &stubAccountDomains{err: tt.err}
			h, logs := accountDomainsHandler(t, a)

			// Act
			rec := do(h, tt.req)

			// Assert
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("status = %d, body = %s", rec.Code, rec.Body)
			}
			if tt.want == http.StatusInternalServerError && (strings.Contains(rec.Body.String(), "disk full") || !strings.Contains(logs.String(), "disk full")) {
				t.Errorf("body = %s, logs = %s", rec.Body, logs)
			}
		})
	}
}

func TestRemoveAccountDomainsRouteNeedsItsDependency(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := accountDomainsHandler(t, nil)

	// Act
	rec := do(h, request{path: "/api/accounts/x/domains/remove", body: "{}"})

	// Assert
	if rec.Code == http.StatusOK {
		t.Errorf("status = %d without AccountDomains", rec.Code)
	}
}
