package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

// Adressen der Tests: das Docker-Netz der Proxys, der TLS-Proxy auf dem
// Host als Gateway dieses Netzes, der Proxy im Netz (die direkte
// Gegenstelle) und Clients aus den Dokumentationsnetzen.
const (
	proxyNet      = "172.18.0.0/16"
	proxyNet6     = "2001:db8:1::/48"
	hostProxy     = "172.18.0.1"
	directProxy   = "172.18.0.2:40000"
	visitor       = "198.51.100.7"
	forgedVisitor = "203.0.113.66"
)

func trustedNets(t *testing.T, list ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func TestResolveClient(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		remote    string
		forwarded []string
		want      client
	}{
		{"foreign peer with a forged header", visitor + ":51000", []string{forgedVisitor},
			client{remote: visitor + ":51000"}},
		{"foreign peer with a forged trusted address", visitor + ":51000", []string{hostProxy},
			client{remote: visitor + ":51000"}},
		{"one trusted proxy", directProxy, []string{visitor},
			client{remote: visitor, via: directProxy}},
		{"chain of two trusted proxies", directProxy, []string{visitor + ", " + hostProxy},
			client{remote: visitor, via: directProxy}},
		{"forged entries left of the client", directProxy, []string{forgedVisitor + ", " + hostProxy + ", " + visitor + ", " + hostProxy},
			client{remote: visitor, via: directProxy}},
		{"every entry trusted", directProxy, []string{hostProxy + ", 172.18.0.5"},
			client{remote: directProxy}},
		{"trusted proxy without header", directProxy, nil,
			client{remote: directProxy}},
		{"several headers", directProxy, []string{forgedVisitor, visitor + ", " + hostProxy},
			client{remote: visitor, via: directProxy}},
		{"client in an earlier header", directProxy, []string{visitor, hostProxy},
			client{remote: visitor, via: directProxy}},
		{"empty header", directProxy, []string{""},
			client{remote: directProxy}},
		{"empty entries", directProxy, []string{" , " + visitor + " ,, ", ""},
			client{remote: visitor, via: directProxy}},
		{"broken entry right of the client", directProxy, []string{visitor + ", unknown"},
			client{remote: directProxy}},
		{"broken entry between trusted ones", directProxy, []string{visitor + ", not-an-address, " + hostProxy},
			client{remote: directProxy}},
		{"broken entry left of the client", directProxy, []string{"not-an-address, " + visitor},
			client{remote: visitor, via: directProxy}},
		{"line break in the header", directProxy, []string{visitor + "\nlevel=ERROR msg=forged"},
			client{remote: directProxy}},
		{"ipv4 entry with port", directProxy, []string{visitor + ":51234"},
			client{remote: visitor, via: directProxy}},
		{"ipv4 entry with an invalid port", directProxy, []string{visitor + ":99999"},
			client{remote: directProxy}},
		{"ipv6 entry", directProxy, []string{"2001:db8:2::7"},
			client{remote: "2001:db8:2::7", via: directProxy}},
		{"ipv6 entry in brackets", directProxy, []string{"[2001:db8:2::7]"},
			client{remote: "2001:db8:2::7", via: directProxy}},
		{"ipv6 entry with port", directProxy, []string{"[2001:DB8:2::7]:443"},
			client{remote: "2001:db8:2::7", via: directProxy}},
		{"ipv6 entry with a zone", directProxy, []string{"fe80::7%eth0"},
			client{remote: "fe80::7", via: directProxy}},
		{"ipv6 entry with an open bracket", directProxy, []string{"[2001:db8:2::7"},
			client{remote: directProxy}},
		{"trusted ipv6 proxy", "[2001:db8:1::2]:40000", []string{visitor + ", 2001:db8:1::1"},
			client{remote: visitor, via: "[2001:db8:1::2]:40000"}},
		{"foreign ipv6 peer", "[2001:db8:2::7]:51000", []string{forgedVisitor},
			client{remote: "[2001:db8:2::7]:51000"}},
		{"4in6 peer", "[::ffff:172.18.0.2]:40000", []string{visitor},
			client{remote: visitor, via: "[::ffff:172.18.0.2]:40000"}},
		{"4in6 entries", directProxy, []string{"::ffff:" + visitor + ", ::ffff:" + hostProxy},
			client{remote: visitor, via: directProxy}},
		{"peer without port", "172.18.0.2", []string{visitor},
			client{remote: visitor, via: "172.18.0.2"}},
		{"peer that is no address", "@", []string{visitor},
			client{remote: "@"}},
	}
	trusted := trustedNets(t, proxyNet, proxyNet6)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := resolveClient(trusted, tc.remote, tc.forwarded)

			// Assert
			if got != tc.want {
				t.Fatalf("resolveClient(%q, %q) = %+v, want %+v", tc.remote, tc.forwarded, got, tc.want)
			}
		})
	}
}

// proxyLogFixture baut den ganzen Handler mit Basic Auth und Kalender. Die
// Obergrenze hat limit Plätze und die Bremse waiting; mit 0 weisen sie jede
// Anfrage ab. Die Bremse wartet nicht, und die Log-Zeilen fasst kein Timer
// zusammen.
func proxyLogFixture(t *testing.T, trusted []netip.Prefix, limit, waiting int) (http.Handler, *lockedLog) {
	t.Helper()
	auth, err := NewBasicAuth(Credentials{User: testUser, Password: secret.NewValue(testPassword)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedLog{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	guard := newSignInGuard(log)
	guard.slots = make(chan struct{}, waiting)
	guard.after = func(time.Duration) <-chan time.Time {
		done := make(chan time.Time, 1)
		done <- time.Time{}
		return done
	}
	requests := newRequestLimit(limit, log)
	for _, e := range []*eventLog{guard.failed, guard.refused, guard.tokens, requests.busy} {
		e.afterFunc = func(time.Duration, func()) func() { return func() {} }
	}
	h, err := newHandler(Options{
		Store: stubStore{ds: model.NewDataset()}, Auth: auth, UI: testUI(),
		Calendar: &fakeCalendar{token: calendarTestToken}, AllowedHosts: testHosts, Logger: log,
		TrustedProxies: trusted,
	}, guard, requests)
	if err != nil {
		t.Fatal(err)
	}
	return h, logs
}

// logLine ist die erste Zeile von logs mit msg.
func logLine(logs, msg string) string {
	for line := range strings.Lines(logs) {
		if strings.Contains(line, msg) {
			return line
		}
	}
	return ""
}

func TestLogLinesNameTheClientBehindATrustedProxy(t *testing.T) {
	t.Parallel()
	places := []struct {
		name     string
		limit    int
		waiting  int
		path     string
		password string
		msg      string
	}{
		{"request log", MaxConcurrentRequests, MaxWaitingSignIns, "/api/domains", testPassword, `msg="http request"`},
		{"busy", 0, MaxWaitingSignIns, "/api/domains", testPassword, `msg="request refused: too many requests at the same time"`},
		{"failed sign-in", MaxConcurrentRequests, MaxWaitingSignIns, "/api/domains", "wrong", `msg="authentication failed"`},
		{"refused sign-in", MaxConcurrentRequests, 0, "/api/domains", "wrong", `msg="sign-in refused"`},
		{"rejected calendar key", MaxConcurrentRequests, MaxWaitingSignIns, CalendarPath + "?token=wrong", "", `msg="calendar token rejected"`},
	}
	setups := []struct {
		name    string
		trusted []netip.Prefix
		want    string
		absent  []string
	}{
		{"trusted proxy", trustedNets(t, proxyNet), "remote=" + visitor + " via=" + directProxy, []string{forgedVisitor}},
		{"no trusted proxies", nil, "remote=" + directProxy, []string{"via=", visitor, forgedVisitor}},
	}
	for _, place := range places {
		for _, setup := range setups {
			t.Run(place.name+"/"+setup.name, func(t *testing.T) {
				// Arrange
				h, logs := proxyLogFixture(t, setup.trusted, place.limit, place.waiting)
				req := signInRequest(place.path, place.password)
				req.RemoteAddr = directProxy
				req.Header.Add(forwardedForHeader, forgedVisitor)
				req.Header.Add(forwardedForHeader, visitor+", "+hostProxy)

				// Act
				h.ServeHTTP(httptest.NewRecorder(), req)

				// Assert
				line := logLine(logs.String(), place.msg)
				if !strings.Contains(line, setup.want) {
					t.Fatalf("line %s lacks %q:\n%s", place.msg, setup.want, logs.String())
				}
				for _, not := range setup.absent {
					if strings.Contains(line, not) {
						t.Errorf("line %s contains %q:\n%s", place.msg, not, line)
					}
				}
			})
		}
	}
}

func TestLogLinesNameTheDirectPeerWhenTheHeaderIsForged(t *testing.T) {
	t.Parallel()
	// Arrange
	h, logs := proxyLogFixture(t, trustedNets(t, proxyNet), MaxConcurrentRequests, MaxWaitingSignIns)
	req := signInRequest("/api/domains", "wrong")
	req.RemoteAddr = visitor + ":51000"
	req.Header.Set(forwardedForHeader, forgedVisitor)

	// Act
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	out := logs.String()
	for _, msg := range []string{`msg="authentication failed"`, `msg="http request"`} {
		if line := logLine(out, msg); !strings.Contains(line, "remote="+visitor+":51000") || strings.Contains(line, "via=") || strings.Contains(line, forgedVisitor) {
			t.Errorf("line %s:\n%s", msg, line)
		}
	}
}

func TestClientAddressLeavesTheRequestUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	var seen *http.Request
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r })
	h := clientAddress(trustedNets(t, proxyNet), next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = directProxy
	req.Header.Set(forwardedForHeader, visitor)

	// Act
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	if seen.RemoteAddr != directProxy || seen.Header.Get(forwardedForHeader) != visitor {
		t.Fatalf("RemoteAddr = %q, %s = %q", seen.RemoteAddr, forwardedForHeader, seen.Header.Get(forwardedForHeader))
	}
	if got := clientOf(seen); got != (client{remote: visitor, via: directProxy}) {
		t.Fatalf("clientOf = %+v", got)
	}
}

func TestClientOfWithoutTheMiddlewareIsTheNeutralisedPeer(t *testing.T) {
	t.Parallel()
	// Arrange
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:1\nlevel=ERROR"

	// Act
	got := clientOf(req)

	// Assert
	if got != (client{remote: `192.0.2.10:1\nlevel=ERROR`}) {
		t.Fatalf("clientOf = %+v", got)
	}
}
