package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/domainhaven/domainhaven/logsafe"
)

// forwardedForHeader ist der Header, in dem Reverse Proxys die Adresse des
// Clients weitergeben. Forwarded (RFC 7239) wertet der Server nicht aus.
const forwardedForHeader = "X-Forwarded-For"

// clientKey ist der Schlüssel von client im Kontext einer Anfrage.
type clientKey struct{}

// client ist die Gegenstelle einer Anfrage, wie das Log sie nennt. Beide
// Felder sind schon für das Log aufbereitet.
type client struct {
	// remote ist die Adresse des Clients: aus X-Forwarded-For, wenn ein
	// vertrauter Proxy sie weitergegeben hat, sonst r.RemoteAddr mit Port
	remote string
	// via ist r.RemoteAddr, wenn remote aus X-Forwarded-For stammt, sonst
	// leer
	via string
}

// clientAddress bestimmt einmal je Anfrage die Adresse des Clients und legt
// sie in den Kontext (siehe resolveClient). Ohne vertraute Proxys gibt es
// nichts zu bestimmen: das Log nennt r.RemoteAddr wie ohne die Middleware.
func clientAddress(trusted []netip.Prefix, next http.Handler) http.Handler {
	if len(trusted) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := resolveClient(trusted, r.RemoteAddr, r.Header.Values(forwardedForHeader))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey{}, c)))
	})
}

// resolveClient bestimmt den Client aus der direkten Gegenstelle
// remoteAddr und den Werten aller X-Forwarded-For-Header in ihrer
// Reihenfolge.
//
// Steht die Gegenstelle nicht in trusted, zählt der Header nicht: jeder
// Client kann ihn schicken. Sonst geht resolveClient die Einträge von rechts
// nach links durch, über alle Header hinweg, denn jeder Proxy hängt die
// Adresse, von der er die Anfrage bekam, rechts an. Der erste Eintrag, der
// nicht in trusted steht, ist der Client; was links davon steht, kann der
// Client selbst geschrieben haben. Leere Einträge zählen nicht (RFC 9110,
// Listen). In allen anderen Fällen bleibt es bei der Gegenstelle: kein
// Header, nur vertraute Einträge, oder ein Eintrag, der keine Adresse ist,
// bevor der Client gefunden ist. Links von einem solchen Eintrag sucht
// resolveClient nicht weiter, denn dort könnte der Client die Adresse
// gewählt haben.
func resolveClient(trusted []netip.Prefix, remoteAddr string, forwarded []string) client {
	direct := client{remote: logsafe.String(remoteAddr)}
	peer, ok := parseHop(remoteAddr)
	if !ok || !isTrusted(trusted, peer) {
		return direct
	}
	for i := len(forwarded) - 1; i >= 0; i-- {
		entries := strings.Split(forwarded[i], ",")
		for j := len(entries) - 1; j >= 0; j-- {
			entry := strings.TrimSpace(entries[j])
			if entry == "" {
				continue
			}
			addr, ok := parseHop(entry)
			if !ok {
				return direct
			}
			if !isTrusted(trusted, addr) {
				// addr ist schon geparst; logsafe.String ändert daran nichts,
				// macht aber auch für die statische Analyse sichtbar, dass der
				// Wert aus dem Header neutralisiert ins Log geht
				return client{remote: logsafe.String(addr.String()), via: direct.remote}
			}
		}
	}
	return direct
}

// parseHop liest die Adresse aus r.RemoteAddr oder aus einem Eintrag von
// X-Forwarded-For: mit oder ohne Port, IPv6 auch in Klammern. Die Zone
// einer IPv6-Adresse fällt weg, und eine IPv4-Adresse in IPv6-Schreibweise
// (::ffff:192.0.2.10) wird zur IPv4-Adresse, wie in config.ParseTrustedProxies.
func parseHop(s string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().WithZone("").Unmap(), true
	}
	if inner, ok := strings.CutPrefix(s, "["); ok {
		if s, ok = strings.CutSuffix(inner, "]"); !ok {
			return netip.Addr{}, false
		}
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

// isTrusted meldet, ob addr in einem der Netze von trusted liegt.
func isTrusted(trusted []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// clientOf ist der Client von r, wie clientAddress ihn bestimmt hat; ohne
// die Middleware r.RemoteAddr.
func clientOf(r *http.Request) client {
	if c, ok := r.Context().Value(clientKey{}).(client); ok {
		return c
	}
	return client{remote: logsafe.String(r.RemoteAddr)}
}

// logAttrs sind die Felder einer Log-Zeile: remote und, nur wenn die
// Adresse aus X-Forwarded-For stammt, via mit der Adresse des Proxys.
func (c client) logAttrs() []slog.Attr {
	if c.via == "" {
		return []slog.Attr{slog.String("remote", c.remote)}
	}
	return []slog.Attr{slog.String("remote", c.remote), slog.String("via", c.via)}
}

// clientArgs sind logAttrs des Clients von r und dahinter more, als
// Argumente für eventLog.add.
func clientArgs(r *http.Request, more ...any) []any {
	attrs := clientOf(r).logAttrs()
	args := make([]any, 0, len(attrs)+len(more))
	for _, a := range attrs {
		args = append(args, a)
	}
	return append(args, more...)
}
