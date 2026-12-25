package ionos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// Schlüssel nur für den Fake-Server; kein echter Wert.
const fakeKey = "fixtureprefix.fixture-secret-1"

// fixtureAuthCode steht in den aufgezeichneten Details und darf nirgends
// auftauchen.
const fixtureAuthCode = "FIXTURE-AUTH-CODE"

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// fakeAPI spielt die aufgezeichneten Antworten aus testdata/ ab und prüft
// Methode, Pfad und Schlüssel wie der echte Endpunkt.
type fakeAPI struct {
	t *testing.T

	mu       sync.Mutex
	requests []string
	// limited sind die nächsten Antworten mit HTTP 429 und ihrem Retry-After
	limited []string
	// detailStatus erzwingt einen Status für die Details
	detailStatus int
}

func (f *fakeAPI) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	var limited *string
	if len(f.limited) > 0 {
		limited = &f.limited[0]
		f.limited = f.limited[1:]
	}
	f.mu.Unlock()

	if r.Method != http.MethodGet {
		f.t.Errorf("unexpected method %s", r.Method)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("X-API-Key") != fakeKey {
		f.serveFile(w, http.StatusUnauthorized, "unauthorized.json")
		return
	}
	if limited != nil {
		if *limited != "" {
			w.Header().Set("Retry-After", *limited)
		}
		f.serveFile(w, http.StatusTooManyRequests, "rate-limited.json")
		return
	}

	switch path := r.URL.Path; {
	case path == "/domains/v1/domainitems":
		f.serveList(w, r.URL.Query())
	case strings.HasPrefix(path, "/domains/v1/domainitems/"):
		if f.detailStatus != 0 {
			w.WriteHeader(f.detailStatus)
			return
		}
		if r.URL.Query().Get("includeDomainStatus") != "true" {
			f.t.Errorf("details without includeDomainStatus: %s", r.URL.RequestURI())
		}
		id := strings.TrimPrefix(path, "/domains/v1/domainitems/")
		name := "domainitem." + id + ".json"
		if _, err := os.Stat(filepath.Join("testdata", name)); err != nil {
			f.serveFile(w, http.StatusNotFound, "not-found.json")
			return
		}
		f.serveFile(w, http.StatusOK, name)
	default:
		f.t.Errorf("unexpected path %q", path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAPI) serveFile(w http.ResponseWriter, status int, name string) {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// serveList schneidet aus der aufgezeichneten Liste die angefragte Seite.
func (f *fakeAPI) serveList(w http.ResponseWriter, q url.Values) {
	data, err := os.ReadFile(filepath.Join("testdata", "domainitems.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	var full struct {
		Count   int               `json:"count"`
		Domains []json.RawMessage `json:"domains"`
	}
	if err := json.Unmarshal(data, &full); err != nil {
		f.t.Fatal(err)
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = 100
	}
	start := min(offset, len(full.Domains))
	end := min(start+limit, len(full.Domains))
	full.Domains = full.Domains[start:end]
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(full)
}

type harness struct {
	fake   *fakeAPI
	reader *Reader
	logs   *bytes.Buffer
	slept  *[]time.Duration
}

func newHarness(t *testing.T, fake *fakeAPI, opts Options) harness {
	t.Helper()
	fake.t = t
	srv := httptest.NewTLSServer(fake)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	logs := &bytes.Buffer{}
	var slept []time.Duration
	opts.AccountID = "ionos-test"
	opts.URL = srv.URL + "/domains"
	if opts.APIKey.IsZero() {
		opts.APIKey = secret.NewValue(fakeKey)
	}
	opts.HTTPClient = registrar.NewHTTPWith(srv.Client().Transport, 5*time.Second, 0).Client(u.Host)
	opts.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	opts.Now = func() time.Time { return fixedNow }
	opts.Sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	return harness{fake: fake, reader: New(opts), logs: logs, slept: &slept}
}

func byName(domains []model.Domain) map[string]model.Domain {
	m := make(map[string]model.Domain, len(domains))
	for _, d := range domains {
		m[d.Name] = d
	}
	return m
}

func date(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func boolValue(b *bool) string {
	if b == nil {
		return "unknown"
	}
	return strconv.FormatBool(*b)
}

func TestListDomainsMapsRecordedResponse(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(domains) != 4 {
		t.Fatalf("got %d domains, want 4 (entry without name skipped): %+v", len(domains), domains)
	}
	got := byName(domains)

	com := got["example-com.test"]
	if boolValue(com.Locked) != "true" || boolValue(com.AutoRenew) != "true" || com.Status != "ACTIVE" ||
		com.Expires == nil || !com.Expires.Equal(date("2027-08-13T04:00:00Z")) {
		t.Errorf("example-com.test = %+v", com)
	}
	if com.Account != "ionos-test" || com.Source != model.SourceRegistrar || com.FetchedAt == nil || !com.FetchedAt.Equal(fixedNow) {
		t.Errorf("example-com.test metadata = %+v", com)
	}
	if com.Created != nil || com.Cost != nil {
		t.Errorf("example-com.test: created and cost are not in the API, got %+v", com)
	}

	idn := got["xn--bcher-kva.example"]
	if boolValue(idn.Locked) != "false" || boolValue(idn.AutoRenew) != "false" || idn.Status != "ACTIVE, TRANSFER_OUT_IN_PROGRESS" ||
		idn.Expires == nil || !idn.Expires.Equal(date("2027-01-15T00:00:00Z")) {
		t.Errorf("IDN (cancelOnExpire overrides autoRenew) = %+v", idn)
	}

	net := got["example-net.test"]
	if net.Locked != nil || net.AutoRenew != nil || net.Expires == nil || !net.Expires.Equal(date("2026-12-12T05:00:00Z")) {
		t.Errorf("example-net.test (unknown values stay empty, setToExpireOn as fallback) = %+v", net)
	}

	org := got["example-org.test"]
	if org.Expires != nil || org.Locked != nil || org.Status != "" || org.Account != "ionos-test" {
		t.Errorf("example-org.test (details not found) = %+v", org)
	}
}

func TestListDomainsPagesThroughTheList(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{PageSize: 2})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(domains) != 4 {
		t.Fatalf("got %d domains", len(domains))
	}
	var lists []string
	for _, c := range h.fake.calls() {
		if strings.HasPrefix(c, "GET /domains/v1/domainitems?") {
			lists = append(lists, c)
		}
	}
	want := []string{
		"GET /domains/v1/domainitems?limit=2&offset=0",
		"GET /domains/v1/domainitems?limit=2&offset=2",
		"GET /domains/v1/domainitems?limit=2&offset=4",
	}
	if strings.Join(lists, "\n") != strings.Join(want, "\n") {
		t.Errorf("list requests =\n%s", strings.Join(lists, "\n"))
	}
}

func TestOnlyReadEndpointsAreCalled(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range h.fake.calls() {
		method, uri, _ := strings.Cut(c, " ")
		path, _, _ := strings.Cut(uri, "?")
		if method != http.MethodGet || !allowedPath(strings.TrimPrefix(path, "/domains")) {
			t.Errorf("request outside the allowlisted endpoints: %s", c)
		}
	}
}

func TestAllowlistRefusesOtherEndpoints(t *testing.T) {
	t.Parallel()
	// Arrange
	c := newClient("https://api.hosting.ionos.com/domains", secret.NewValue(fakeKey), &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Error("a request reached the network")
			return nil, errors.New("blocked")
		}),
	}, slog.New(slog.DiscardHandler), sleep)
	paths := []string{
		"/v1/domainitems/11111111-1111-4111-8111-111111111111/contacts",
		"/v1/domainitems/11111111-1111-4111-8111-111111111111/nameservers",
		"/v1/domainitems/11111111-1111-4111-8111-111111111111/ownership",
		"/v1/domainitems/../requests/1",
		"/v1/domainitems/tlds",
		"/v1/domainitems/domains",
		"/v1/requests/1",
	}

	for _, p := range paths {
		// Act
		err := c.get(context.Background(), p, nil, maxDetailBytes, &struct{}{})

		// Assert
		if err == nil || !strings.Contains(err.Error(), "allowlist") {
			t.Errorf("%s: err = %v", p, err)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAuthCodeAndPersonalDataNeverLeave(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(domains)
	for _, leak := range []string{fixtureAuthCode, "erika@example-org.test", fakeKey, "fixture-secret-1"} {
		if strings.Contains(string(out), leak) || strings.Contains(h.logs.String(), leak) {
			t.Errorf("%q leaked into domains or logs", leak)
		}
	}
	if strings.Contains(h.logs.String(), "11111111-1111") {
		t.Error("domain ids should not be logged")
	}
}

func TestRateLimitRespectsRetryAfterAndRetries(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{limited: []string{"7", ""}}, Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(domains) != 4 {
		t.Errorf("got %d domains", len(domains))
	}
	want := []time.Duration{7 * time.Second, 2 * baseBackoff}
	if len(*h.slept) != 2 || (*h.slept)[0] != want[0] || (*h.slept)[1] != want[1] {
		t.Errorf("slept %v, want %v", *h.slept, want)
	}
}

func TestRateLimitGivesUpAfterTooLongOrTooManyWaits(t *testing.T) {
	t.Parallel()
	cases := map[string][]string{
		"retry-after too long": {"7200"},
		"too many retries":     {"1", "1", "1", "1"},
	}
	for name, limited := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t, &fakeAPI{limited: limited}, Options{})

			// Act
			_, err := h.reader.ListDomains(context.Background())

			// Assert
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests || !strings.Contains(err.Error(), "API rate limit exceeded") {
				t.Fatalf("err = %v", err)
			}
			if len(*h.slept) > maxRetries {
				t.Errorf("slept %d times", len(*h.slept))
			}
		})
	}
}

func TestUnauthorizedExplainsWithoutLeakingTheKey(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{APIKey: secret.NewValue("wrongprefix.wrong-secret")})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err == nil {
		t.Fatal("want error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 401") || !strings.Contains(msg, "UNAUTHORIZED") || !strings.Contains(msg, "api_key") {
		t.Errorf("message = %q", msg)
	}
	if strings.Contains(msg+h.logs.String(), "wrong-secret") {
		t.Error("key leaked")
	}
}

func TestDetailFailureFailsTheSync(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{detailStatus: http.StatusInternalServerError}, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "/v1/domainitems/{domainId}") {
		t.Fatalf("err = %v", err)
	}
}

func TestRetryWait(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		header  string
		attempt int
		want    time.Duration
	}{
		{"30", 0, 30 * time.Second},
		{"0", 0, time.Second},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 0, 90 * time.Second},
		{"", 0, baseBackoff},
		{"", 2, 4 * baseBackoff},
		{"soon", 1, 2 * baseBackoff},
		{"3600", 0, time.Hour},
		{"-5", 0, time.Second},
		{"99999999999", 0, math.MaxInt32 * time.Second},
	}
	for _, c := range cases {
		// Act
		got := retryWait(c.header, now, c.attempt)

		// Assert
		if got != c.want {
			t.Errorf("retryWait(%q, %d) = %v, want %v", c.header, c.attempt, got, c.want)
		}
	}
}

func TestFlexValues(t *testing.T) {
	t.Parallel()
	// Arrange
	var v struct {
		A, B, C, D flexBool
		S, T       flexString
	}
	data := `{"A": true, "B": "false", "C": "maybe", "S": "x", "T": 12}`

	// Act
	err := json.Unmarshal([]byte(data), &v)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if boolValue(v.A.ptr()) != "true" || boolValue(v.B.ptr()) != "false" || v.C.ptr() != nil || v.D.ptr() != nil {
		t.Errorf("bools = %+v", v)
	}
	if v.S != "x" || v.T != "" {
		t.Errorf("strings = %q %q", v.S, v.T)
	}
}

type mapSecrets map[string]string

func (m mapSecrets) Lookup(_ context.Context, ref string) (secret.Value, error) {
	if v, ok := m[ref]; ok {
		return secret.NewValue(v), nil
	}
	return secret.Value{}, secret.ErrNotFound
}

func factoryDeps(key string) registrar.Deps {
	return registrar.Deps{
		Secrets: mapSecrets{"DOMAINHAVEN_IONOS_TEST_API_KEY": key},
		HTTP:    registrar.NewHTTP(),
		Logger:  slog.New(slog.DiscardHandler),
	}
}

func testAccount() model.RegistrarAccount {
	return model.RegistrarAccount{
		ID: "ionos-test", Adapter: AdapterName,
		Secrets: map[string]string{SecretAPIKey: "DOMAINHAVEN_IONOS_TEST_API_KEY"},
	}
}

func TestFactoryUsesTheProductionEndpointAndOnlyItsHost(t *testing.T) {
	t.Parallel()
	// Act
	r, err := Factory(context.Background(), testAccount(), factoryDeps(fakeKey))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	reader := r.(*Reader)
	if reader.opts.URL != "https://api.hosting.ionos.com/domains" {
		t.Errorf("url = %q", reader.opts.URL)
	}
	_, err = reader.opts.HTTPClient.Get("https://example-org.test/")
	if !errors.Is(err, registrar.ErrHostNotAllowed) {
		t.Errorf("foreign host: err = %v", err)
	}
}

func TestFactoryRejectsBadAccounts(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		key    string
		mutate func(a *model.RegistrarAccount)
	}{
		"unknown endpoint": {fakeKey, func(a *model.RegistrarAccount) { a.Endpoint = "ote" }},
		"missing key":      {fakeKey, func(a *model.RegistrarAccount) { delete(a.Secrets, SecretAPIKey) }},
		"unknown secret":   {fakeKey, func(a *model.RegistrarAccount) { a.Secrets["password"] = "DOMAINHAVEN_X" }},
		"unset variable":   {fakeKey, func(a *model.RegistrarAccount) { a.Secrets[SecretAPIKey] = "DOMAINHAVEN_IONOS_OTHER_API_KEY" }},
		"key without dot":  {"onlyonepart", func(*model.RegistrarAccount) {}},
		"key with space":   {"prefix.sec ret", func(*model.RegistrarAccount) {}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			account := testAccount()
			c.mutate(&account)

			// Act
			_, err := Factory(context.Background(), account, factoryDeps(c.key))

			// Assert
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(err.Error(), c.key) {
				t.Errorf("error leaks the key: %v", err)
			}
		})
	}
}
