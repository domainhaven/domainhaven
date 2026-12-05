package httpapi

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/logsafe"
)

// misdirectedMessage ist der Text der Antwort 421. Er nennt die beiden
// Einstellungen, aber nicht den Host der Anfrage.
const misdirectedMessage = "Misdirected Request: this instance does not answer under this host name. " +
	"Set " + config.EnvBaseURL + " to the address of the UI, or add the host name to " + config.EnvAllowedHosts + "."

// Grenzen für die Log-Zeilen zu abgelehnten Hostnamen: je Name eine Zeile,
// insgesamt höchstens maxReportedHosts, damit fremde Anfragen das Log nicht
// füllen.
const (
	maxReportedHosts  = 16
	maxHostNameLength = 253
)

// hostCheck lässt nur Anfragen durch, deren Host-Header zu dieser Instanz
// gehört: eine IP-Adresse, localhost oder einer der eingestellten Namen.
// Verglichen wird ohne Port und ohne Rücksicht auf Groß- und
// Kleinschreibung. Die Prüfung steht vor der Anmeldung und gilt mit und
// ohne Anmeldung gleich.
type hostCheck struct {
	names map[string]bool
	log   *slog.Logger

	mu       sync.Mutex
	reported map[string]bool
}

// newHostCheck erlaubt zusätzlich zu IP-Adressen und localhost die Namen in
// names (ohne Port).
func newHostCheck(names []string, log *slog.Logger) *hostCheck {
	c := &hostCheck{names: make(map[string]bool, len(names)), log: log, reported: make(map[string]bool)}
	for _, n := range names {
		if n = normaliseHost(n); n != "" {
			c.names[n] = true
		}
	}
	return c
}

// handler antwortet mit 421, wenn der Host der Anfrage nicht erlaubt ist,
// und reicht sie sonst an next weiter.
func (c *hostCheck) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := hostWithoutPort(r.Host)
		if !c.allowed(host) {
			c.report(host)
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, misdirectedMessage, http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allowed prüft einen Host ohne Port, wie hostWithoutPort ihn liefert.
func (c *hostCheck) allowed(host string) bool {
	if host == "localhost" || c.names[host] {
		return true
	}
	_, err := netip.ParseAddr(host)
	return err == nil
}

// report schreibt für jeden abgelehnten Namen einmal eine Warnung, damit der
// Betreiber hinter einem Proxy den Grund für 421 im Log findet.
func (c *hostCheck) report(host string) {
	if len(host) > maxHostNameLength {
		host = host[:maxHostNameLength]
	}
	c.mu.Lock()
	first := !c.reported[host] && len(c.reported) < maxReportedHosts
	if first {
		c.reported[host] = true
	}
	c.mu.Unlock()
	if first {
		c.log.Warn("request refused: host name not allowed; further requests under this name are not logged",
			"host", logsafe.String(host), "status", http.StatusMisdirectedRequest,
			"fix", "set "+config.EnvBaseURL+" to the address of the UI or add the name to "+config.EnvAllowedHosts)
	}
}

// hostWithoutPort ist der Host aus einem Host-Header: ohne Port, ohne die
// Klammern um eine IPv6-Adresse, klein geschrieben und ohne Punkt am Ende.
func hostWithoutPort(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return normaliseHost(host)
}

func normaliseHost(host string) string {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	return strings.TrimSuffix(strings.ToLower(host), ".")
}
