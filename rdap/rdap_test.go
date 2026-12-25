package rdap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fakeServers beantwortet Anfragen aus einer Tabelle URL → Antwort und
// merkt sich jede URL, die den Transport erreicht.
type fakeServers struct {
	mu        sync.Mutex
	responses map[string]*http.Response
	seen      []string
}

func (f *fakeServers) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, req.URL.String())
	if resp, ok := f.responses[req.URL.String()]; ok {
		copied := *resp
		body, _ := io.ReadAll(resp.Body)
		resp.Body = io.NopCloser(bytes.NewReader(body))
		copied.Body = io.NopCloser(bytes.NewReader(body))
		copied.Request = req
		return &copied, nil
	}
	return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: req}, nil
}

func (f *fakeServers) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func ok(body []byte) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Content-Type": {"application/rdap+json"}}}
}

func newClient(t *testing.T, responses map[string]*http.Response) (*Client, *fakeServers) {
	t.Helper()
	servers := &fakeServers{responses: map[string]*http.Response{BootstrapURL: ok(fixture(t, "dns.json"))}}
	for k, v := range responses {
		servers.responses[k] = v
	}
	h := registrar.NewHTTPWith(servers, 5*time.Second, 0)
	return New(Options{HTTP: h, CacheDir: t.TempDir(), Now: func() time.Time { return fixedNow }}), servers
}

const exampleURL = "https://rdap.registry.test/com/v1/domain/example-com.test"

// .org, .kg, .xx und .de bleiben echte Endungen: Die Fixture ordnet ihnen
// je einen eigenen Fall des Bootstraps zu (HTTPS-Vorzug, kein Server).
func TestBootstrapUsesHTTPSServersAndTheLongestMatch(t *testing.T) {
	t.Parallel()
	// Arrange
	b, err := ParseBootstrap(fixture(t, "dns.json"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"example-com.test": "https://rdap.registry.test/com/v1/",
		"example-net.test": "https://rdap.registry.test/com/v1/",
		"beispiel.org":     "https://rdap.org-registry.test/",
		"foo.second.test":  "https://rdap.second-level.test/",
		"example.kg":       "",
		"example.xx":       "",
		"example.de":       "",
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			u, found := b.Server(name)

			// Assert
			got := ""
			if found {
				got = u.String()
			}
			if got != want {
				t.Errorf("Server(%s) = %q, want %q", name, got, want)
			}
		})
	}
}

func TestParseBootstrapRejectsAFileWithoutServices(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseBootstrap([]byte(`{"services": [[["kg"], ["http://rdap.only-http.test/"]]]}`))

	// Assert
	if err == nil {
		t.Error("bootstrap without HTTPS services accepted")
	}
}

func TestDomainReadsDatesStatusRegistrarAndNameservers(t *testing.T) {
	t.Parallel()
	// Arrange
	c, _ := newClient(t, map[string]*http.Response{exampleURL: ok(fixture(t, "domain-example-com.test.json"))})

	// Act
	r, err := c.Domain(context.Background(), "example-com.test")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if r.Registrar != "Example Registrar GmbH <script>" {
		t.Errorf("registrar = %q", r.Registrar)
	}
	if strings.Join(r.Status, ",") != "client delete prohibited,client transfer prohibited,client update prohibited" {
		t.Errorf("status = %v", r.Status)
	}
	if strings.Join(r.Nameservers, ",") != "a.iana-servers.net,b.iana-servers.net" {
		t.Errorf("nameservers = %v", r.Nameservers)
	}
	if r.Expires == nil || !r.Expires.Equal(time.Date(2027, 8, 13, 4, 0, 0, 0, time.UTC)) {
		t.Errorf("expires = %v", r.Expires)
	}
	if r.Registered == nil || r.Registered.Year() != 1995 || r.LastChanged == nil || r.LastChanged.Location() != time.UTC {
		t.Errorf("registered = %v, last changed = %v", r.Registered, r.LastChanged)
	}
	if r.Server != "rdap.registry.test" {
		t.Errorf("server = %q", r.Server)
	}
}

func TestDomainReportsNotFoundAndMissingServer(t *testing.T) {
	t.Parallel()
	// Arrange
	c, servers := newClient(t, nil)

	// Act
	_, notFound := c.Domain(context.Background(), "unknown.com")
	_, noServer := c.Domain(context.Background(), "beispiel.de")

	// Assert
	if !errors.Is(notFound, ErrNotFound) {
		t.Errorf("unknown.com: %v", notFound)
	}
	if !errors.Is(noServer, ErrNoServer) {
		t.Errorf("beispiel.de: %v", noServer)
	}
	if got := servers.requests(); len(got) != 2 {
		t.Errorf("requests = %v, want bootstrap and unknown.com only", got)
	}
}

func TestDomainNeverPutsAnUnvalidatedNameIntoAURL(t *testing.T) {
	t.Parallel()
	// Arrange
	c, servers := newClient(t, nil)

	for _, name := range []string{"https://evil.test/x.com", "../../x.com", "EXAMPLE-COM.TEST", "a.com?x=1", "münchen.de"} {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := c.Domain(context.Background(), name)

			// Assert
			if err == nil {
				t.Errorf("%q accepted", name)
			}
		})
	}
	if got := servers.requests(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
}

func TestDomainRejectsAnAnswerForAnotherDomain(t *testing.T) {
	t.Parallel()
	// Arrange
	c, _ := newClient(t, map[string]*http.Response{
		"https://rdap.registry.test/com/v1/domain/other.com": ok(fixture(t, "domain-example-com.test.json")),
	})

	// Act
	_, err := c.Domain(context.Background(), "other.com")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "not \"other.com\"") {
		t.Errorf("err = %v", err)
	}
}

func TestDomainDoesNotFollowRedirectsToOtherHosts(t *testing.T) {
	t.Parallel()
	// Arrange
	redirect := &http.Response{StatusCode: http.StatusFound, Body: io.NopCloser(strings.NewReader("")),
		Header: http.Header{"Location": {"https://evil.test/domain/example-com.test"}}}
	c, servers := newClient(t, map[string]*http.Response{exampleURL: redirect})

	// Act
	_, err := c.Domain(context.Background(), "example-com.test")

	// Assert
	if !errors.Is(err, registrar.ErrHostNotAllowed) {
		t.Errorf("err = %v", err)
	}
	for _, u := range servers.requests() {
		if strings.Contains(u, "evil.test") {
			t.Errorf("request to %s", u)
		}
	}
}

func TestDomainAnswersARepeatedQueryFromMemory(t *testing.T) {
	t.Parallel()
	// Arrange
	c, servers := newClient(t, map[string]*http.Response{exampleURL: ok(fixture(t, "domain-example-com.test.json"))})
	if _, err := c.Domain(context.Background(), "example-com.test"); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := c.Domain(context.Background(), "example-com.test")

	// Assert
	if err != nil || len(servers.requests()) != 2 {
		t.Errorf("err = %v, requests = %v", err, servers.requests())
	}
}

func TestParseIgnoresOtherObjectsAndBrokenDates(t *testing.T) {
	t.Parallel()
	// Act
	_, wrongClass := Parse([]byte(`{"objectClassName": "entity"}`), "example-com.test")
	r, err := Parse([]byte(`{"objectClassName": "domain", "events": [{"eventAction": "expiration", "eventDate": "soon"}]}`), "example-com.test")

	// Assert
	if wrongClass == nil {
		t.Error("entity accepted as domain")
	}
	if err != nil || r.Expires != nil {
		t.Errorf("r = %+v, err = %v", r, err)
	}
}

func TestDomainLogsServerStatusDurationAndCacheHitsAtDebug(t *testing.T) {
	t.Parallel()
	// Arrange
	servers := &fakeServers{responses: map[string]*http.Response{
		BootstrapURL: ok(fixture(t, "dns.json")),
		exampleURL:   ok(fixture(t, "domain-example-com.test.json")),
	}}
	logs := &strings.Builder{}
	c := New(Options{
		HTTP: registrar.NewHTTPWith(servers, 5*time.Second, 0), CacheDir: t.TempDir(), Now: func() time.Time { return fixedNow },
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})

	// Act
	_, first := c.Domain(context.Background(), "example-com.test")
	_, second := c.Domain(context.Background(), "example-com.test")

	// Assert
	if first != nil || second != nil {
		t.Fatalf("errors = %v, %v", first, second)
	}
	out := logs.String()
	for _, want := range []string{
		`msg="reference data downloaded" source="RDAP bootstrap"`,
		`msg="rdap request" domain=example-com.test server=rdap.registry.test status=200 duration_ms=`,
		`msg="rdap cache hit" domain=example-com.test server=rdap.registry.test`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestDomainPausesAServerAfterTooManyRequests(t *testing.T) {
	t.Parallel()
	// Arrange
	servers := &fakeServers{responses: map[string]*http.Response{
		BootstrapURL: ok(fixture(t, "dns.json")),
		exampleURL:   {StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"120"}}, Body: io.NopCloser(strings.NewReader("{}"))},
	}}
	now := fixedNow
	c := New(Options{HTTP: registrar.NewHTTPWith(servers, 5*time.Second, 0), CacheDir: t.TempDir(), Now: func() time.Time { return now }})
	_, first := c.Domain(context.Background(), "example-com.test")

	// Act
	_, paused := c.Domain(context.Background(), "example-com.test")
	requestsWhilePaused := len(servers.requests())
	now = now.Add(121 * time.Second)
	_, _ = c.Domain(context.Background(), "example-com.test")

	// Assert
	if !errors.Is(first, ErrRateLimited) || !errors.Is(paused, ErrRateLimited) {
		t.Fatalf("errors = %v, %v", first, paused)
	}
	if requestsWhilePaused != 2 {
		t.Errorf("requests while paused = %v", servers.requests())
	}
	if got := len(servers.requests()); got != 3 {
		t.Errorf("no new request after the pause: %v", servers.requests())
	}
}

func TestRetryAfterReadsSecondsAndDatesWithinLimits(t *testing.T) {
	t.Parallel()
	// Arrange
	cases := map[string]time.Duration{
		"30": 30 * time.Second,
		fixedNow.Add(5 * time.Minute).Format(http.TimeFormat): 5 * time.Minute,
		"":       defaultRetryAfter,
		"soon":   defaultRetryAfter,
		"-5":     defaultRetryAfter,
		"999999": maxRetryAfter,
	}
	for value, want := range cases {
		// Act
		got := retryAfter(value, fixedNow)

		// Assert
		if got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}
