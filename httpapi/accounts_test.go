package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/accounts"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// Nur Platzhalter, keine echten Zugangsdaten.
const fakeSecretValue = "test-only-not-a-real-password"

var testSpecs = []registrar.Spec{
	{Adapter: "inwx", Label: "INWX", Endpoints: []string{"production", "ote"}, Secrets: []registrar.SecretSpec{
		{Name: "user", Required: true}, {Name: "password", Required: true}, {Name: "totp_secret"},
	}},
	registrar.ManualSpec,
}

type accountsFixture struct {
	handler  http.Handler
	dir      string
	accounts *registrar.AccountSet
	trigger  *stubTrigger
	logs     *strings.Builder
}

func newAccountsFixture(t *testing.T, auth Authenticator, initial string) accountsFixture {
	t.Helper()
	dir := t.TempDir()
	if initial != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"DOMAINHAVEN_INWX_MAIN_USER": "inwx-user", "DOMAINHAVEN_INWX_MAIN_PASSWORD": fakeSecretValue}
	set := registrar.NewAccountSet(nil)
	trigger := &stubTrigger{}
	logs := &strings.Builder{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	svc := &accounts.Service{
		DataDir: dir, ReadFile: os.ReadFile, Getenv: func(k string) string { return env[k] },
		Specs: testSpecs, Accounts: set, Sync: trigger,
	}
	h, err := NewHandler(Options{AllowedHosts: testHosts, Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(), Accounts: svc, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	return accountsFixture{handler: h, dir: dir, accounts: set, trigger: trigger, logs: logs}
}

func basicAuth(t *testing.T) Authenticator {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func (f accountsFixture) configFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f accountsFixture) list(t *testing.T) accounts.Overview {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/accounts", nil)
	req.SetBasicAuth(testUser, testPassword)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out accounts.Overview
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("GET /api/accounts: status = %d, body = %s", rec.Code, rec.Body)
	}
	return out
}

func TestCreateAccountWritesConfigAndReloadsWithoutRestart(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newAccountsFixture(t, basicAuth(t), `{"sync_interval": "2h", "rdap_enabled": false}`)

	// Act
	rec := do(f.handler, request{path: "/api/accounts", body: `{"id": "inwx-main", "adapter": "inwx", "label": "INWX", "endpoint": "ote", "secrets": {"user": "", "password": ""}}`})

	// Assert
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"sync":"started"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	cfg := f.configFile(t)
	for _, want := range []string{`"sync_interval": "2h"`, `"rdap_enabled": false`, `"endpoint": "ote"`, `"user": "DOMAINHAVEN_INWX_MAIN_USER"`, `"password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.json lacks %s:\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, "totp_secret") || strings.Contains(cfg, fakeSecretValue) {
		t.Errorf("config.json has an unused optional secret or a value:\n%s", cfg)
	}
	if got := f.accounts.List(); len(got) != 1 || got[0].ID != "inwx-main" {
		t.Errorf("live accounts = %+v", got)
	}
	if f.trigger.calls != 1 {
		t.Errorf("sync triggered %d times", f.trigger.calls)
	}
}

func TestListAccountsShowsWhetherVariablesAreSetButNeverValues(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newAccountsFixture(t, basicAuth(t), `{"accounts": [{"id": "inwx-main", "adapter": "inwx", "secrets": {
		"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD", "totp_secret": "DOMAINHAVEN_INWX_MAIN_TOTP_SECRET"}}]}`)
	if rec := do(f.handler, request{path: "/api/accounts/inwx-main", body: `{"adapter": "inwx", "secrets": {"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_MAIN_PASSWORD", "totp_secret": "DOMAINHAVEN_INWX_MAIN_TOTP_SECRET"}}`}); rec.Code != http.StatusOK {
		t.Fatalf("update: status = %d, body = %s", rec.Code, rec.Body)
	}

	// Act
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/accounts", nil)
	req.SetBasicAuth(testUser, testPassword)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)

	// Assert
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, fakeSecretValue) || strings.Contains(body, "inwx-user") {
		t.Fatalf("status = %d, body = %s", rec.Code, body)
	}
	out := f.list(t)
	set := map[string]bool{}
	for _, s := range out.Accounts[0].Secrets {
		set[s.Name] = s.Set
	}
	if !set["user"] || !set["password"] || set["totp_secret"] {
		t.Errorf("set = %v", set)
	}
	if out.Accounts[0].Endpoint != "production" || len(out.Adapters) != len(testSpecs) || !out.Sync {
		t.Errorf("overview = %+v", out)
	}
	if strings.Contains(f.logs.String(), fakeSecretValue) {
		t.Errorf("log contains a secret value: %s", f.logs)
	}
}

func TestAccountFormValidatesOnTheServer(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body  string
		field string
	}{
		"bad id":           {`{"id": "Main Account", "adapter": "inwx"}`, "id"},
		"unknown adapter":  {`{"id": "x", "adapter": "godaddy"}`, "adapter"},
		"unknown endpoint": {`{"id": "x", "adapter": "inwx", "endpoint": "https://evil.example"}`, "endpoint"},
		"secret value":     {`{"id": "x", "adapter": "inwx", "secrets": {"password": "hunter2 is my password"}}`, "secrets.password"},
		"lowercase ref":    {`{"id": "x", "adapter": "inwx", "secrets": {"password": "domainhaven_x_password"}}`, "secrets.password"},
		"foreign variable": {`{"id": "x", "adapter": "inwx", "secrets": {"password": "AWS_SECRET_ACCESS_KEY"}}`, "secrets.password"},
		"ui password":      {`{"id": "x", "adapter": "inwx", "secrets": {"password": "DOMAINHAVEN_AUTH_PASSWORD"}}`, "secrets.password"},
		"ui password file": {`{"id": "x", "adapter": "inwx", "secrets": {"password": "DOMAINHAVEN_AUTH_PASSWORD_FILE"}}`, "secrets.password"},
		"unknown secret":   {`{"id": "x", "adapter": "inwx", "secrets": {"api_key": "DOMAINHAVEN_X_API_KEY"}}`, "secrets.api_key"},
		"other registrar":  {`{"id": "x", "adapter": "inwx", "secrets": {"password": "DOMAINHAVEN_IONOS_MAIN_API_KEY"}}`, "secrets.password"},
		"other prefix":     {`{"id": "x", "adapter": "inwx", "secrets": {"password": "DOMAINHAVEN_INWXX_PASSWORD"}}`, "secrets.password"},
		"no adapter":       {`{"id": "x", "adapter": "inwx", "secrets": {"password": "DOMAINHAVEN_PASSWORD"}}`, "secrets.password"},
		"control in label": {`{"id": "x", "adapter": "inwx", "label": "a\u0007b"}`, "label"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newAccountsFixture(t, basicAuth(t), "")

			// Act
			rec := do(f.handler, request{path: "/api/accounts", body: c.body})

			// Assert
			var body accountErrorBody
			if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
			}
			found := false
			for _, fe := range body.Fields {
				found = found || fe.Field == c.field
			}
			if !found {
				t.Errorf("fields = %+v, want %s", body.Fields, c.field)
			}
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("the response repeats the value: %s", rec.Body)
			}
			if _, err := os.Stat(filepath.Join(f.dir, "config.json")); !os.IsNotExist(err) {
				t.Errorf("config.json was written: %v", err)
			}
			if f.trigger.calls != 0 {
				t.Errorf("sync triggered")
			}
		})
	}
}

func TestAccountRequestsCannotCarrySecretValues(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newAccountsFixture(t, basicAuth(t), "")

	// Act
	rec := do(f.handler, request{path: "/api/accounts", body: `{"id": "x", "adapter": "inwx", "password": "` + fakeSecretValue + `"}`})

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestUpdateAndRemoveAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newAccountsFixture(t, basicAuth(t), `{"listen_addr": ":9090", "accounts": [
		{"id": "inwx-main", "adapter": "inwx", "secrets": {"user": "INWX_USER", "password": "INWX_PASSWORD"}},
		{"id": "hetzner", "adapter": "manual", "label": "Hetzner"}]}`)

	// Act: Label ändern, die alten Variablen ohne Präfix bleiben erlaubt
	update := do(f.handler, request{path: "/api/accounts/inwx-main", body: `{"id": "inwx-main", "adapter": "inwx", "label": "INWX work", "secrets": {"user": "INWX_USER", "password": "INWX_PASSWORD"}}`})
	rename := do(f.handler, request{path: "/api/accounts/inwx-main", body: `{"id": "inwx-other", "adapter": "inwx"}`})
	missing := do(f.handler, request{path: "/api/accounts/nope", body: `{"adapter": "inwx"}`})
	duplicate := do(f.handler, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`})
	remove := do(f.handler, request{path: "/api/accounts/hetzner/delete", body: `{}`})

	// Assert
	if update.Code != http.StatusOK || rename.Code != http.StatusBadRequest || missing.Code != http.StatusNotFound ||
		duplicate.Code != http.StatusConflict || remove.Code != http.StatusOK {
		t.Fatalf("update %d %s, rename %d, missing %d, duplicate %d, remove %d", update.Code, update.Body, rename.Code, missing.Code, duplicate.Code, remove.Code)
	}
	cfg := f.configFile(t)
	if !strings.Contains(cfg, `"label": "INWX work"`) || strings.Contains(cfg, "hetzner") || !strings.Contains(cfg, `"listen_addr": ":9090"`) {
		t.Errorf("config.json:\n%s", cfg)
	}
	if got := f.accounts.List(); len(got) != 1 || got[0].Label != "INWX work" {
		t.Errorf("live accounts = %+v", got)
	}
}

func TestInvalidConfigFileIsNotOverwritten(t *testing.T) {
	t.Parallel()
	// Arrange
	broken := `{"acounts": []}`
	f := newAccountsFixture(t, basicAuth(t), broken)

	// Act
	rec := do(f.handler, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`})

	// Assert
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "config.json") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := f.configFile(t); got != broken {
		t.Errorf("config.json changed to %s", got)
	}
}

func TestAccountRoutesRefuseUnsafeRequests(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		auth Authenticator
		req  request
		want int
	}{
		"no auth":                 {nil, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`, noAuth: true}, http.StatusUnauthorized},
		"form post":               {nil, request{path: "/api/accounts", body: "id=hetzner&adapter=manual", contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		"cross site":              {nil, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		"foreign origin delete":   {nil, request{path: "/api/accounts/hetzner/delete", body: `{}`, headers: map[string]string{"Origin": "https://attacker.example"}}, http.StatusForbidden},
		"delete without json":     {nil, request{path: "/api/accounts/hetzner/delete", body: ``, contentType: "text/plain"}, http.StatusUnsupportedMediaType},
		"too large":               {nil, request{path: "/api/accounts", body: `{"label": "` + strings.Repeat("x", MaxBodyBytes) + `"}`}, http.StatusRequestEntityTooLarge},
		"auth off, cross site":    {NoAuth{}, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`, noAuth: true, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		"auth off, same origin":   {NoAuth{}, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`, noAuth: true, headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}, http.StatusCreated},
		"basic auth, same origin": {nil, request{path: "/api/accounts", body: `{"id": "hetzner", "adapter": "manual"}`, headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}, http.StatusCreated},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			auth := c.auth
			if auth == nil {
				auth = basicAuth(t)
			}
			f := newAccountsFixture(t, auth, `{"accounts": [{"id": "hetzner", "adapter": "manual"}]}`)
			if c.want == http.StatusCreated {
				f = newAccountsFixture(t, auth, "")
			}

			// Act
			rec := do(f.handler, c.req)

			// Assert
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, c.want, rec.Body)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != ContentSecurityPolicy {
				t.Errorf("CSP = %q", got)
			}
			if c.want != http.StatusCreated && strings.Contains(f.configFile(t), "label") {
				t.Errorf("config.json changed: %s", f.configFile(t))
			}
		})
	}
}

func TestAccountRoutesAreAbsentWithoutService(t *testing.T) {
	t.Parallel()
	// Arrange
	h, _ := domainsHandler(t, nil)

	// Act
	rec := do(h, request{path: "/api/accounts", body: `{}`})

	// Assert
	if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
		t.Errorf("status = %d", rec.Code)
	}
}
