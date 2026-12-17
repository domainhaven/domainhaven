package httpapi

import "net/http"

// ContentSecurityPolicy entspricht der Vorlage von markdown-pages.js: alles
// nur vom eigenen Ursprung. 'unsafe-inline' bei style-src braucht Showdown
// für Tabellenausrichtung; Skripte bleiben streng auf 'self' beschränkt.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; " +
	"base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// StrictTransportSecurity ist der Wert von Strict-Transport-Security, wenn
// die Basis-URL mit https:// beginnt: ein Jahr, ohne Subdomains, weil die
// Instanz nur für ihren eigenen Namen sprechen kann.
const StrictTransportSecurity = "max-age=31536000"

// securityHeaders setzt die Sicherheits-Header auf jeder Antwort; mit hsts
// auch Strict-Transport-Security.
func securityHeaders(hsts bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if hsts {
			h.Set("Strict-Transport-Security", StrictTransportSecurity)
		}
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		next.ServeHTTP(w, r)
	})
}
