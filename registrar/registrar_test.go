package registrar

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

type stubReader struct{}

func (stubReader) ListDomains(context.Context) ([]model.Domain, error) { return nil, nil }

func stubFactory(context.Context, model.RegistrarAccount, Deps) (Reader, error) {
	return stubReader{}, nil
}

func TestRegistryCreatesReaderForRegisteredAdapter(t *testing.T) {
	t.Parallel()
	// Arrange
	r := NewRegistry()
	if err := r.Register("stub", stubFactory); err != nil {
		t.Fatal(err)
	}

	// Act
	reader, err := r.New(context.Background(), model.RegistrarAccount{ID: "a", Adapter: "stub"}, Deps{})

	// Assert
	if err != nil || reader == nil {
		t.Fatalf("reader = %v, err = %v", reader, err)
	}
}

func TestRegistryRefusesDuplicateAndEmptyAdapters(t *testing.T) {
	t.Parallel()
	// Arrange
	r := NewRegistry()
	_ = r.Register("stub", stubFactory)

	// Act
	dup := r.Register("stub", stubFactory)
	empty := r.Register("", stubFactory)

	// Assert
	if dup == nil || empty == nil {
		t.Fatalf("dup = %v, empty = %v", dup, empty)
	}
}

func TestRegistryReportsUnknownAdapters(t *testing.T) {
	t.Parallel()
	// Arrange
	r := NewRegistry()
	_ = r.Register("stub", stubFactory)
	accounts := []model.RegistrarAccount{{ID: "ok", Adapter: "stub"}, {ID: "typo", Adapter: "inxw"}}

	// Act
	checkErr := r.CheckAccounts(accounts)
	_, newErr := r.New(context.Background(), accounts[1], Deps{})

	// Assert
	if !errors.Is(checkErr, ErrUnknownAdapter) || !strings.Contains(checkErr.Error(), `"typo"`) || strings.Contains(checkErr.Error(), `"ok"`) {
		t.Errorf("CheckAccounts = %v", checkErr)
	}
	if !errors.Is(newErr, ErrUnknownAdapter) {
		t.Errorf("New = %v", newErr)
	}
}

type mapSecrets map[string]string

func (m mapSecrets) Lookup(_ context.Context, ref string) (secret.Value, error) {
	if v, ok := m[ref]; ok {
		return secret.NewValue(v), nil
	}
	return secret.Value{}, secret.ErrNotFound
}

func TestSecretsResolvesRequiredAndOptional(t *testing.T) {
	t.Parallel()
	// Arrange
	backend := mapSecrets{"DOMAINHAVEN_A_USER": "u", "DOMAINHAVEN_A_PASSWORD": "p"}
	account := model.RegistrarAccount{ID: "a", Adapter: "x", Secrets: map[string]string{"user": "DOMAINHAVEN_A_USER", "password": "DOMAINHAVEN_A_PASSWORD"}}

	// Act
	values, err := Secrets(context.Background(), backend, account, []string{"user", "password"}, []string{"totp_secret"})

	// Assert
	if err != nil || values["user"].Reveal() != "u" || values["password"].Reveal() != "p" || !values["totp_secret"].IsZero() {
		t.Fatalf("values = %v, err = %v", values, err)
	}
}

func TestSecretsReportsAllProblems(t *testing.T) {
	t.Parallel()
	// Arrange
	account := model.RegistrarAccount{ID: "a", Adapter: "x", Secrets: map[string]string{"pasword": "DOMAINHAVEN_A_PW", "totp_secret": "DOMAINHAVEN_A_TOTP"}}

	// Act
	_, err := Secrets(context.Background(), mapSecrets{}, account, []string{"user", "password"}, []string{"totp_secret"})

	// Assert
	for _, want := range []string{`"pasword" is not used`, `"user" is missing`, `"password" is missing`, `"totp_secret"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestClientRefusesUnknownHostsAndPlainHTTP(t *testing.T) {
	t.Parallel()
	cases := []string{
		"https://attacker.example/",
		"http://api.example.test/",
		"https://api.example.test.attacker.example/",
	}
	for _, target := range cases {
		t.Run(target, func(t *testing.T) {
			// Arrange
			c := NewHTTPWith(http.DefaultTransport, time.Second, 0).Client("api.example.test")

			// Act
			_, err := c.Get(target)

			// Assert
			if !errors.Is(err, ErrHostNotAllowed) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestClientAllowingHTTPReachesAllowedHostOverPlainHTTP(t *testing.T) {
	t.Parallel()
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c := NewHTTPWith(http.DefaultTransport, time.Second, 0).ClientAllowingHTTP(u.Host)

	// Act
	resp, err := c.Get(srv.URL)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestClientAllowingHTTPStillRefusesOtherHostsAndSchemes(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"http://attacker.example/", "ftp://api.example.test/", "http://api.example.test.attacker.example/"} {
		t.Run(target, func(t *testing.T) {
			// Arrange
			c := NewHTTPWith(http.DefaultTransport, time.Second, 0).ClientAllowingHTTP("api.example.test")

			// Act
			_, err := c.Get(target)

			// Assert
			if !errors.Is(err, ErrHostNotAllowed) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestClientRefusesRedirectToUnknownHost(t *testing.T) {
	t.Parallel()
	// Arrange
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://attacker.example/steal", http.StatusFound)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c := NewHTTPWith(srv.Client().Transport, time.Second, 0).Client(u.Host)

	// Act
	_, err := c.Get(srv.URL)

	// Assert
	if !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("err = %v", err)
	}
}

func TestClientReachesAllowedHostWithRateLimit(t *testing.T) {
	t.Parallel()
	// Arrange
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	const interval = 50 * time.Millisecond
	c := NewHTTPWith(srv.Client().Transport, time.Second, interval).Client(u.Host)
	start := time.Now()

	// Act
	for range 3 {
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}

	// Assert
	if elapsed := time.Since(start); elapsed < 2*interval {
		t.Fatalf("3 requests took %s, want at least %s", elapsed, 2*interval)
	}
}

func TestLimiterStopsWaitingWhenContextEnds(t *testing.T) {
	t.Parallel()
	// Arrange
	l := newLimiter(time.Hour)
	if err := l.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	// Act
	err := l.wait(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestDefaultRefFollowsTheAccountID(t *testing.T) {
	t.Parallel()
	cases := []struct{ adapter, id, secret, want string }{
		{"inwx", "inwx-main", "user", "DOMAINHAVEN_INWX_MAIN_USER"},
		{"inwx", "inwx-ote-test", "totp_secret", "DOMAINHAVEN_INWX_OTE_TEST_TOTP_SECRET"},
		{"ionos", "work", "api_key", "DOMAINHAVEN_IONOS_WORK_API_KEY"},
		{"ovhcloud", "ovhcloud", "consumer_key", "DOMAINHAVEN_OVHCLOUD_CONSUMER_KEY"},
		{"inwx", "", "user", "DOMAINHAVEN_INWX_MAIN_USER"},
	}
	for _, c := range cases {
		// Act
		got := DefaultRef(c.adapter, c.id, c.secret)

		// Assert
		if got != c.want || !secret.ValidRef(got) {
			t.Errorf("DefaultRef(%q, %q, %q) = %q, want %q", c.adapter, c.id, c.secret, got, c.want)
		}
	}
}

func TestManualAccountsNeedNoAdapter(t *testing.T) {
	t.Parallel()
	// Arrange
	r := NewRegistry()
	accounts := []model.RegistrarAccount{{ID: "hetzner", Adapter: AdapterManual}}

	// Act
	err := r.CheckAccounts(accounts)

	// Assert
	if err != nil || HasAPI(accounts[0]) {
		t.Fatalf("err = %v", err)
	}
	if err := r.CheckAccounts([]model.RegistrarAccount{{ID: "x", Adapter: "typo"}}); !errors.Is(err, ErrUnknownAdapter) {
		t.Errorf("unknown adapter: err = %v", err)
	}
}

func TestAccountSetReturnsCopies(t *testing.T) {
	t.Parallel()
	// Arrange
	set := NewAccountSet([]model.RegistrarAccount{{ID: "a"}})

	// Act
	list := set.List()
	list[0].ID = "changed"
	set.Set([]model.RegistrarAccount{{ID: "b"}, {ID: "c"}})

	// Assert
	if got := set.List(); len(got) != 2 || got[0].ID != "b" {
		t.Errorf("list = %+v", got)
	}
}
