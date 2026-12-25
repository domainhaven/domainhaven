package ovhcloud

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// Schlüssel nur für den Fake-Server; keine echten Werte.
const (
	fakeAppKey      = "fixtureAppKey"
	fakeAppSecret   = "fixtureAppSecret"
	fakeConsumerKey = "fixtureConsumerKey"
)

// fixedNow ist 1795856400 als Unix-Zeit.
var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// serverDrift ist der Vorsprung der Server-Uhr gegenüber der lokalen.
const serverDrift = 42

// fakeAPI spielt die Antworten aus testdata/ ab und prüft Methode, Pfad,
// Schlüssel und Signatur wie der echte Endpunkt.
type fakeAPI struct {
	t   *testing.T
	url string

	mu       sync.Mutex
	requests []string
	// limited sind die nächsten Antworten mit HTTP 429 und ihrem Retry-After
	limited []string
	// detailStatus erzwingt einen Status für die Details
	detailStatus int
	// timestamps sind die X-Ovh-Timestamp-Werte der signierten Anfragen
	timestamps []string
}

func (f *fakeAPI) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// wantSignature rechnet die Signatur unabhängig vom Adapter nach.
func wantSignature(fullURL, timestamp string) string {
	return fmt.Sprintf("$1$%x", sha1.Sum([]byte(fakeAppSecret+"+"+fakeConsumerKey+"+GET+"+fullURL+"++"+timestamp)))
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	var limited *string
	if len(f.limited) > 0 && r.URL.Path != "/1.0/auth/time" {
		limited = &f.limited[0]
		f.limited = f.limited[1:]
	}
	f.mu.Unlock()

	if r.Method != http.MethodGet {
		f.t.Errorf("unexpected method %s", r.Method)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/1.0/auth/time" {
		if r.Header.Get("X-Ovh-Application") != "" || r.Header.Get("X-Ovh-Consumer") != "" || r.Header.Get("X-Ovh-Signature") != "" {
			f.t.Error("/auth/time must be called without keys")
		}
		_, _ = fmt.Fprint(w, fixedNow.Unix()+serverDrift)
		return
	}

	ts := r.Header.Get("X-Ovh-Timestamp")
	f.mu.Lock()
	f.timestamps = append(f.timestamps, ts)
	f.mu.Unlock()
	switch {
	case r.Header.Get("X-Ovh-Application") != fakeAppKey:
		f.serveFile(w, http.StatusForbidden, "invalid-application-key.json")
		return
	case r.Header.Get("X-Ovh-Consumer") != fakeConsumerKey:
		f.serveFile(w, http.StatusForbidden, "forbidden.json")
		return
	case r.Header.Get("X-Ovh-Signature") != wantSignature(f.url+r.URL.RequestURI(), ts):
		w.Header().Set("X-Ovh-Queryid", "EU.ext-1.fixture")
		f.serveFile(w, http.StatusBadRequest, "invalid-signature.json")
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
	case path == "/1.0/domain":
		f.serveFile(w, http.StatusOK, "domain.json")
	case strings.HasPrefix(path, "/1.0/domain/"):
		if f.detailStatus != 0 {
			w.WriteHeader(f.detailStatus)
			return
		}
		name := "domain." + strings.TrimPrefix(path, "/1.0/domain/") + ".json"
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
	fake.url = srv.URL
	u, _ := url.Parse(srv.URL)
	logs := &bytes.Buffer{}
	var slept []time.Duration
	opts.AccountID = "ovhcloud-test"
	opts.URL = srv.URL + "/1.0"
	if opts.ApplicationKey.IsZero() {
		opts.ApplicationKey = secret.NewValue(fakeAppKey)
	}
	if opts.ApplicationSecret.IsZero() {
		opts.ApplicationSecret = secret.NewValue(fakeAppSecret)
	}
	if opts.ConsumerKey.IsZero() {
		opts.ConsumerKey = secret.NewValue(fakeConsumerKey)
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

func TestSignMatchesIndependentlyComputedValues(t *testing.T) {
	t.Parallel()
	// Die erwarteten Werte stammen aus sha1sum über die Zeichenkette der
	// Doku, nicht aus diesem Paket.
	cases := []struct {
		url  string
		ts   int64
		want string
	}{
		{"https://api.eu.ovhcloud.com/1.0/domain", 1795856400, "$1$33d946f9595bac0255179f55b0181bcfe7e1628f"},
		{"https://api.eu.ovhcloud.com/1.0/domain/example-com.test?x=1", 1795856405, "$1$e68bdb13672cbb2e18b0e8a75d6ebe4aa19cc51b"},
	}
	for _, c := range cases {
		// Act
		got := sign(fakeAppSecret, fakeConsumerKey, http.MethodGet, c.url, "", c.ts)

		// Assert
		if got != c.want {
			t.Errorf("sign(%s, %d) = %s, want %s", c.url, c.ts, got, c.want)
		}
	}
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
		t.Fatalf("got %d domains, want 4 (invalid and duplicate entries skipped): %+v", len(domains), domains)
	}
	got := byName(domains)

	com := got["example-com.test"]
	if boolValue(com.Locked) != "true" || boolValue(com.AutoRenew) != "true" || com.Status != "ok" ||
		com.Expires == nil || !com.Expires.Equal(date("2027-08-13T02:00:00Z")) || com.Expires.Location() != time.UTC {
		t.Errorf("example-com.test = %+v", com)
	}
	if com.Account != "ovhcloud-test" || com.Source != model.SourceRegistrar || com.FetchedAt == nil || !com.FetchedAt.Equal(fixedNow) {
		t.Errorf("example-com.test metadata = %+v", com)
	}
	if com.Created != nil || com.Cost != nil {
		t.Errorf("example-com.test: created and cost are not read, got %+v", com)
	}

	idn := got["xn--bcher-kva.example"]
	if boolValue(idn.Locked) != "false" || boolValue(idn.AutoRenew) != "false" || idn.Status != "outgoing_transfer" ||
		idn.Expires == nil || !idn.Expires.Equal(date("2027-01-15T00:00:00Z")) {
		t.Errorf("IDN = %+v", idn)
	}

	net := got["example-net.test"]
	if net.Locked != nil || net.AutoRenew != nil || net.Expires != nil || net.Status != "expired, suspended" {
		t.Errorf("example-net.test (locking, unpaid and a bad date stay unknown) = %+v", net)
	}

	org := got["example-org.test"]
	if org.Expires != nil || org.Locked != nil || org.Status != "" || org.Account != "ovhcloud-test" {
		t.Errorf("example-org.test (details not found) = %+v", org)
	}
}

func TestRequestsAreSignedWithTheServerTime(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{}, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := strconv.FormatInt(fixedNow.Unix()+serverDrift, 10)
	f := h.fake
	f.mu.Lock()
	timestamps := append([]string(nil), f.timestamps...)
	f.mu.Unlock()
	if len(timestamps) == 0 {
		t.Fatal("no signed requests")
	}
	for _, ts := range timestamps {
		if ts != want {
			t.Errorf("timestamp = %s, want %s (local time plus server drift)", ts, want)
		}
	}
	if calls := h.fake.calls(); calls[0] != "GET /1.0/auth/time" {
		t.Errorf("first call = %s, want the time sync", calls[0])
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
	want := []string{
		"GET /1.0/auth/time",
		"GET /1.0/domain",
		"GET /1.0/domain/example-com.test",
		"GET /1.0/domain/xn--bcher-kva.example",
		"GET /1.0/domain/example-net.test",
		"GET /1.0/domain/example-org.test",
	}
	if got := h.fake.calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls =\n%s", strings.Join(got, "\n"))
	}
}

func TestAllowlistRefusesOtherEndpoints(t *testing.T) {
	t.Parallel()
	// Arrange
	c := newClient("https://api.eu.ovhcloud.com/1.0", credentials{}, &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Error("a request reached the network")
			return nil, errors.New("blocked")
		}),
	}, slog.New(slog.DiscardHandler), time.Now, sleep)
	paths := []string{
		"/domain/example-com.test/nameServer",
		"/domain/example-com.test/serviceInfos",
		"/domain/example-com.test/task",
		"/domain/contact",
		"/domain/zone",
		"/domain/../me",
		"/domain/example-com.test/../../me",
		"/domain/Example-Com.test",
		"/domain/",
		"/me",
		"/auth/credential",
	}

	for _, p := range paths {
		// Act
		err := c.get(context.Background(), p, true, maxDetailBytes, &struct{}{})

		// Assert
		if err == nil || !strings.Contains(err.Error(), "allowlist") {
			t.Errorf("%s: err = %v", p, err)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKeysAndContactDataNeverLeave(t *testing.T) {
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
	for _, leak := range []string{"fixture-owner-id", "fixture-admin-id", "ns1.example-net.test", fakeAppSecret, fakeConsumerKey, fakeAppKey} {
		if strings.Contains(string(out), leak) || strings.Contains(h.logs.String(), leak) {
			t.Errorf("%q leaked into domains or logs", leak)
		}
	}
	if strings.Contains(h.logs.String(), "/domain/example") {
		t.Error("detail paths should be logged without the domain name")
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
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests || !strings.Contains(err.Error(), "Too many requests") {
				t.Fatalf("err = %v", err)
			}
			if len(*h.slept) > maxRetries {
				t.Errorf("slept %d times", len(*h.slept))
			}
		})
	}
}

func TestWrongKeysExplainWithoutLeakingThem(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		opts Options
		want []string
	}{
		"unknown application key": {
			Options{ApplicationKey: secret.NewValue("wrongAppKey")},
			[]string{"HTTP 403", "This application key is invalid", "application_key"},
		},
		"wrong application secret": {
			Options{ApplicationSecret: secret.NewValue("wrongAppSecret")},
			[]string{"HTTP 400", "Invalid signature", "application_secret", "EU.ext-1.fixture"},
		},
		"consumer key without rights": {
			Options{ConsumerKey: secret.NewValue("wrongAppConsumer")},
			[]string{"HTTP 403", "This call has not been granted", "GET /domain/*"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t, &fakeAPI{}, c.opts)

			// Act
			_, err := h.reader.ListDomains(context.Background())

			// Assert
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message %q does not contain %q", err.Error(), w)
				}
			}
			if strings.Contains(err.Error()+h.logs.String(), "wrongApp") {
				t.Error("key leaked")
			}
		})
	}
}

func TestDetailFailureFailsTheSync(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, &fakeAPI{detailStatus: http.StatusInternalServerError}, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "/domain/{serviceName}") {
		t.Fatalf("err = %v", err)
	}
}

func TestImplausibleServerTimeFailsBeforeSigning(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, "12")
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	r := New(Options{
		URL:        srv.URL + "/1.0",
		HTTPClient: registrar.NewHTTPWith(srv.Client().Transport, 5*time.Second, 0).Client(u.Host),
	})

	// Act
	_, err := r.ListDomains(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "implausible server time") || calls.Load() != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls.Load())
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

type mapSecrets map[string]string

func (m mapSecrets) Lookup(_ context.Context, ref string) (secret.Value, error) {
	if v, ok := m[ref]; ok {
		return secret.NewValue(v), nil
	}
	return secret.Value{}, secret.ErrNotFound
}

func factoryDeps(appSecret string) registrar.Deps {
	return registrar.Deps{
		Secrets: mapSecrets{
			"DOMAINHAVEN_OVHCLOUD_TEST_APPLICATION_KEY":    fakeAppKey,
			"DOMAINHAVEN_OVHCLOUD_TEST_APPLICATION_SECRET": appSecret,
			"DOMAINHAVEN_OVHCLOUD_TEST_CONSUMER_KEY":       fakeConsumerKey,
		},
		HTTP:   registrar.NewHTTP(),
		Logger: slog.New(slog.DiscardHandler),
	}
}

func testAccount() model.RegistrarAccount {
	return model.RegistrarAccount{
		ID: "ovhcloud-test", Adapter: AdapterName,
		Secrets: map[string]string{
			SecretApplicationKey:    "DOMAINHAVEN_OVHCLOUD_TEST_APPLICATION_KEY",
			SecretApplicationSecret: "DOMAINHAVEN_OVHCLOUD_TEST_APPLICATION_SECRET",
			SecretConsumerKey:       "DOMAINHAVEN_OVHCLOUD_TEST_CONSUMER_KEY",
		},
	}
}

func TestFactoryChoosesTheRegionAndOnlyItsHost(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":   "https://api.eu.ovhcloud.com/1.0",
		"eu": "https://api.eu.ovhcloud.com/1.0",
		"ca": "https://api.ca.ovhcloud.com/1.0",
	}
	for endpoint, want := range cases {
		t.Run(endpoint, func(t *testing.T) {
			// Arrange
			account := testAccount()
			account.Endpoint = endpoint

			// Act
			r, err := Factory(context.Background(), account, factoryDeps(fakeAppSecret))

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			reader := r.(*Reader)
			if reader.opts.URL != want {
				t.Errorf("url = %q", reader.opts.URL)
			}
			_, err = reader.opts.HTTPClient.Get("https://api.us.ovhcloud.com/1.0/auth/time")
			if !errors.Is(err, registrar.ErrHostNotAllowed) {
				t.Errorf("foreign host: err = %v", err)
			}
		})
	}
}

func TestFactoryRejectsBadAccounts(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		appSecret string
		mutate    func(a *model.RegistrarAccount)
	}{
		"us endpoint":           {fakeAppSecret, func(a *model.RegistrarAccount) { a.Endpoint = "us" }},
		"missing consumer key":  {fakeAppSecret, func(a *model.RegistrarAccount) { delete(a.Secrets, SecretConsumerKey) }},
		"unknown secret":        {fakeAppSecret, func(a *model.RegistrarAccount) { a.Secrets["api_key"] = "DOMAINHAVEN_X" }},
		"unset variable":        {fakeAppSecret, func(a *model.RegistrarAccount) { a.Secrets[SecretApplicationSecret] = "DOMAINHAVEN_OVHCLOUD_OTHER" }},
		"secret with space":     {"secret value", func(*model.RegistrarAccount) {}},
		"secret with a newline": {"secret\nX-Injected: 1", func(*model.RegistrarAccount) {}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			account := testAccount()
			c.mutate(&account)

			// Act
			_, err := Factory(context.Background(), account, factoryDeps(c.appSecret))

			// Assert
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(err.Error(), c.appSecret) {
				t.Errorf("error leaks the secret: %v", err)
			}
		})
	}
}
