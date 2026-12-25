package registrar

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tlsServer startet einen HTTPS-Server, der nur die TLS-Versionen von min
// bis max spricht, und liefert einen Produktions-Transport, der dem
// Zertifikat des Servers vertraut.
func tlsServer(t *testing.T, minVersion, maxVersion uint16) (*httptest.Server, *http.Transport) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	srv.TLS = &tls.Config{MinVersion: minVersion, MaxVersion: maxVersion}
	// Abgelehnte Handshakes nicht ins Testlog schreiben
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr := newTransport()
	tr.TLSClientConfig.RootCAs = pool
	tr.Proxy = nil
	t.Cleanup(tr.CloseIdleConnections)
	return srv, tr
}

func TestTransportRequiresTLS12OrNewer(t *testing.T) {
	t.Parallel()
	// Arrange
	srv, tr := tlsServer(t, tls.VersionTLS10, tls.VersionTLS11)
	u, _ := url.Parse(srv.URL)
	c := NewHTTPWith(tr, 5*time.Second, 0).Client(u.Host)

	// Act
	resp, err := c.Get(srv.URL)

	// Assert
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a server with TLS 1.1 at most was accepted")
	}
	if !strings.Contains(err.Error(), "protocol version") {
		t.Errorf("err = %v, want a TLS protocol version error", err)
	}
}

func TestTLS11ServerIsReachableWithoutTheMinimum(t *testing.T) {
	t.Parallel()
	// Gegenprobe: der Server aus dem Test oben spricht wirklich TLS 1.1. So
	// scheitert der Test oben an der Mindestversion des Transports und nicht
	// an einem Server, der gar nicht antwortet.
	// Arrange
	srv, tr := tlsServer(t, tls.VersionTLS10, tls.VersionTLS11)
	tr.TLSClientConfig.MinVersion = tls.VersionTLS10
	u, _ := url.Parse(srv.URL)
	c := NewHTTPWith(tr, 5*time.Second, 0).Client(u.Host)

	// Act
	resp, err := c.Get(srv.URL)

	// Assert
	if err != nil {
		t.Fatalf("TLS 1.1 handshake failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS11 {
		t.Fatalf("TLS state = %+v, want TLS 1.1", resp.TLS)
	}
}

func TestTransportAcceptsTLS12AndTLS13(t *testing.T) {
	t.Parallel()
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		t.Run(tls.VersionName(version), func(t *testing.T) {
			// Arrange
			srv, tr := tlsServer(t, version, version)
			u, _ := url.Parse(srv.URL)
			c := NewHTTPWith(tr, 5*time.Second, 0).Client(u.Host)

			// Act
			resp, err := c.Get(srv.URL)

			// Assert
			if err != nil {
				t.Fatalf("GET: %v", err)
			}
			_ = resp.Body.Close()
			if resp.TLS == nil || resp.TLS.Version != version {
				t.Fatalf("TLS state = %+v, want %s", resp.TLS, tls.VersionName(version))
			}
		})
	}
}

func TestProductionTransportSetsTheMinimumVersion(t *testing.T) {
	t.Parallel()
	// Act
	tr := newTransport()

	// Assert
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatalf("TLS config = %+v, want MinVersion TLS 1.2 or newer", tr.TLSClientConfig)
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("certificate verification is switched off")
	}
}

// redirectServer leitet /hop/n weiter nach /hop/n-1 und antwortet bei
// /hop/0 mit 200. requests zählt alle Anfragen.
func redirectServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if n == 0 {
			_, _ = io.WriteString(w, "arrived")
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop/%d", n-1), http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestClientFollowsAtMostThreeRedirects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		hops    int
		wantErr bool
	}{
		{hops: 0},
		{hops: 1},
		{hops: maxRedirects},
		{hops: maxRedirects + 1, wantErr: true},
		{hops: 10, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.hops), func(t *testing.T) {
			// Arrange
			srv, requests := redirectServer(t)
			u, _ := url.Parse(srv.URL)
			c := NewHTTPWith(srv.Client().Transport, 5*time.Second, 0).Client(u.Host)

			// Act
			resp, err := c.Get(fmt.Sprintf("%s/hop/%d", srv.URL, tt.hops))

			// Assert
			if tt.wantErr {
				if err == nil {
					_ = resp.Body.Close()
					t.Fatalf("%d redirects were followed", tt.hops)
				}
				if !strings.Contains(err.Error(), "too many redirects") {
					t.Errorf("err = %v", err)
				}
				// Die Anfrage, die zu viel wäre, erreicht den Server nie
				if got := requests.Load(); got != maxRedirects+1 {
					t.Errorf("server saw %d requests, want %d", got, maxRedirects+1)
				}
				return
			}
			if err != nil {
				t.Fatalf("GET after %d redirects: %v", tt.hops, err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || string(body) != "arrived" {
				t.Fatalf("status %d, body %q", resp.StatusCode, body)
			}
		})
	}
}

func TestRedirectLimitAppliesToClientAllowingHTTP(t *testing.T) {
	t.Parallel()
	// Arrange
	srv, _ := redirectServer(t)
	u, _ := url.Parse(srv.URL)
	c := NewHTTPWith(srv.Client().Transport, 5*time.Second, 0).ClientAllowingHTTP(u.Host)

	// Act
	_, err := c.Get(fmt.Sprintf("%s/hop/%d", srv.URL, maxRedirects+1))

	// Assert
	var uerr *url.Error
	if !errors.As(err, &uerr) || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("err = %v", err)
	}
}
