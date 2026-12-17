package registrar

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// Grenzen des gemeinsamen HTTP-Clients.
const (
	DefaultRequestTimeout = 30 * time.Second
	DefaultMinInterval    = 500 * time.Millisecond
	dialTimeout           = 10 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	responseHeaderTimeout = 20 * time.Second
	maxRedirects          = 3
)

// ErrHostNotAllowed meldet eine Anfrage an einen Host, der nicht zu den
// bekannten API-Hosts des Adapters gehört.
var ErrHostNotAllowed = errors.New("host not allowed")

// HTTP ist der gemeinsame Ausgangspunkt für alle Anfragen an Registrare.
// Alle Konten teilen sich den Transport (und damit die Verbindungen); jedes
// Konto bekommt über Client einen eigenen Ratenbegrenzer.
type HTTP struct {
	transport      http.RoundTripper
	requestTimeout time.Duration
	minInterval    time.Duration
}

// NewHTTP liefert den Produktions-Client mit Timeouts und TLS 1.2 oder neuer.
func NewHTTP() *HTTP {
	return NewHTTPWith(newTransport(), DefaultRequestTimeout, DefaultMinInterval)
}

// NewHTTPWith erlaubt Tests einen eigenen Transport und eigene Grenzen.
func NewHTTPWith(transport http.RoundTripper, requestTimeout, minInterval time.Duration) *HTTP {
	return &HTTP{transport: transport, requestTimeout: requestTimeout, minInterval: minInterval}
}

func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   2,
		ForceAttemptHTTP2:     true,
	}
}

// Client liefert einen Client, der nur HTTPS-Anfragen an hosts zulässt und
// zwischen zwei Anfragen mindestens das Mindestintervall wartet. Jeder
// Aufruf hat einen eigenen Begrenzer; ein Adapter ruft Client einmal pro
// Konto auf.
func (h *HTTP) Client(hosts ...string) *http.Client {
	return h.client(false, hosts)
}

// ClientAllowingHTTP ist wie Client, lässt für hosts aber auch http:// zu. Nur
// für Ziele, die der Betreiber selbst einstellt, und nur in einer Umgebung,
// die das erlaubt (config.Mode.AllowsPlainHTTP), etwa ein lokaler ntfy.
func (h *HTTP) ClientAllowingHTTP(hosts ...string) *http.Client {
	return h.client(true, hosts)
}

func (h *HTTP) client(plainHTTP bool, hosts []string) *http.Client {
	allowed := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		allowed[strings.ToLower(host)] = true
	}
	return &http.Client{
		Timeout: h.requestTimeout,
		Transport: &guard{
			next:      h.transport,
			allowed:   allowed,
			plainHTTP: plainHTTP,
			limiter:   newLimiter(h.minInterval),
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			// via enthält alle bisherigen Anfragen, also die erste und jede Weiterleitung
			if len(via) > maxRedirects {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// guard prüft jede Anfrage, auch Weiterleitungen, bevor sie das Netz erreicht.
type guard struct {
	next    http.RoundTripper
	allowed map[string]bool
	// plainHTTP lässt neben https auch http zu
	plainHTTP bool
	limiter   *limiter
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	schemeOK := req.URL.Scheme == "https" || (g.plainHTTP && req.URL.Scheme == "http")
	if !schemeOK || !g.allowed[strings.ToLower(req.URL.Host)] {
		return nil, fmt.Errorf("%w: %s://%s", ErrHostNotAllowed, req.URL.Scheme, req.URL.Host)
	}
	if err := g.limiter.wait(req.Context()); err != nil {
		return nil, err
	}
	return g.next.RoundTrip(req)
}

// limiter lässt Anfragen nur im Abstand von interval durch. Der Kanal mit
// Kapazität 1 dient als Mutex, der auf den Kontext achtet.
type limiter struct {
	slot     chan struct{}
	interval time.Duration
	next     time.Time
}

func newLimiter(interval time.Duration) *limiter {
	return &limiter{slot: make(chan struct{}, 1), interval: interval}
}

func (l *limiter) wait(ctx context.Context) error {
	select {
	case l.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-l.slot }()

	if d := time.Until(l.next); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	l.next = time.Now().Add(l.interval)
	return nil
}
