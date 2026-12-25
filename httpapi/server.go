// Package httpapi enthält die HTTP-Routen, Basic Auth und die Sicherheits-Header.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/store"
)

// Options sind die Abhängigkeiten des Handlers.
type Options struct {
	Store store.Store
	Auth  Authenticator
	UI    fs.FS
	Pages fs.FS       // optional: generierte Seiten aus dem Datenverzeichnis
	Sync  SyncTrigger // optional: ohne Scheduler gibt es POST /api/sync nicht
	// Domains ist optional: ohne ihn gibt es die POST-Routen für Domains nicht
	Domains Domains
	// Archive ist optional: ohne ihn gibt es die Routen zum Archivieren nicht
	Archive Archiver
	// AccountDomains ist optional: ohne ihn gibt es die Route zum Entfernen
	// der Domains eines nicht mehr konfigurierten Kontos nicht
	AccountDomains AccountDomains
	// Accounts ist optional: ohne ihn gibt es die Routen für Konten nicht
	Accounts Accounts
	// Calendar ist optional: ohne ihn gibt es weder /calendar.ics noch die
	// Routen für den Link
	Calendar Calendar
	// Notices ist optional: ohne ihn gibt es die Routen für Hinweise nicht
	Notices Notices
	// Summary ist optional: ohne ihn gibt es weder /api/summary noch die
	// Routen für den Schlüssel
	Summary Summary
	Logger  *slog.Logger
	// AllowedHosts sind die Hostnamen (ohne Port), unter denen die Instanz
	// außer über IP-Adressen und localhost erreichbar ist: der Host der
	// Basis-URL und DOMAINHAVEN_ALLOWED_HOSTS. Anfragen mit einem anderen
	// Host-Header bekommen 421.
	AllowedHosts []string
	// TrustedProxies sind die Adressen und Netze der Reverse Proxys aus
	// DOMAINHAVEN_TRUSTED_PROXIES. Kommt eine Anfrage von einem von ihnen,
	// nennt das Log den Client aus X-Forwarded-For (siehe resolveClient);
	// leer heißt immer die direkte Gegenstelle. Die Adresse steht nur im
	// Log; Anmeldung und Obergrenzen zählen für die ganze Instanz.
	TrustedProxies []netip.Prefix
	// HSTS sendet Strict-Transport-Security auf jeder Antwort; gesetzt, wenn
	// DOMAINHAVEN_BASE_URL mit https:// beginnt.
	HSTS bool
	// DetailedErrors lässt Antworten mit Status 500 den Grund nennen
	// (DOMAINHAVEN_ENV=dev); sonst steht er nur im Log.
	DetailedErrors bool
}

// NewHandler baut alle Routen. Bis auf /healthz, /calendar.ics und
// /api/summary (Schlüssel oder o.Auth) prüft o.Auth jede Route; mit
// NoAuth bleiben Sicherheits-Header und der Schutz vor fremden Ursprüngen.
// Vor der Anmeldung steht bei jeder Route außer /healthz die Prüfung des
// Host-Headers (o.AllowedHosts), mit und ohne Anmeldung gleich. Zugangsdaten
// werden nur auf einem von MaxWaitingSignIns Plätzen geprüft, sonst ist die
// Antwort 429; falsche halten ihren Platz SignInDelay lang (signInGuard). Vor allem
// außer /healthz steht die Obergrenze gleichzeitiger Anfragen
// (MaxConcurrentRequests): jede weitere bekommt sofort 503. Nachschlagen
// und Eintragen von Domains haben ein gemeinsames Kontingent (LookupBurst,
// LookupRefill), POST /api/sync einen Mindestabstand (MinSyncInterval);
// darüber ist die Antwort 429 mit Retry-After. Ganz außen
// bestimmt clientAddress die Adresse des Clients, die das Log nennt.
func NewHandler(o Options) (http.Handler, error) {
	if o.Logger == nil {
		return nil, errors.New("httpapi: store, auth, ui and logger are required")
	}
	return newHandler(o, newSignInGuard(o.Logger), newRequestLimit(MaxConcurrentRequests, o.Logger))
}

// newHandler ist NewHandler mit einer eigenen Bremse für Anmeldungen und
// einer eigenen Obergrenze für Anfragen; Tests setzen damit die Uhr.
func newHandler(o Options, guard *signInGuard, limit *requestLimit) (http.Handler, error) {
	if o.Store == nil || o.Auth == nil || o.UI == nil || o.Logger == nil {
		return nil, errors.New("httpapi: store, auth, ui and logger are required")
	}

	costs := newCostGuards(o.Logger, time.Now)
	protected := http.NewServeMux()
	protected.Handle("GET /api/domains", listDomains(o.Store, o.Logger))
	protected.Handle("GET /", staticFiles(o.UI, o.Pages))
	if o.Sync != nil {
		protected.Handle("POST /api/sync", triggerSync(o.Sync, costs, o.Logger))
	}
	if o.Domains != nil {
		// Beide fragen RDAP und teilen sich ein Kontingent (LookupBurst)
		protected.Handle("POST /api/domains/lookup", costs.limitLookups(lookupDomain(o.Domains, o.Logger)))
		protected.Handle("POST /api/domains", costs.limitLookups(addDomain(o.Domains, o.Logger)))
	}
	if o.Archive != nil {
		protected.Handle("POST /api/domains/{name}/archive", archiveDomain(o.Archive, true, o.Logger))
		protected.Handle("POST /api/domains/{name}/restore", archiveDomain(o.Archive, false, o.Logger))
	}
	if o.AccountDomains != nil {
		protected.Handle("POST /api/accounts/{id}/domains/remove", removeAccountDomains(o.AccountDomains, o.Logger))
	}
	if o.Accounts != nil {
		protected.Handle("GET /api/accounts", listAccounts(o.Accounts, o.Logger))
		protected.Handle("POST /api/accounts", createAccount(o.Accounts, o.Logger))
		protected.Handle("POST /api/accounts/{id}", updateAccount(o.Accounts, o.Logger))
		protected.Handle("POST /api/accounts/{id}/delete", removeAccount(o.Accounts, o.Logger))
	}
	if o.Calendar != nil {
		protected.Handle("GET /api/calendar", getCalendarLink(o.Calendar, o.Logger))
		protected.Handle("POST /api/calendar/reset", resetCalendarLink(o.Calendar, o.Logger))
	}
	if o.Notices != nil {
		protected.Handle("GET /api/notices", listNotices(o.Notices, o.Logger))
		protected.Handle("POST /api/notices/dismiss", dismissNotices(o.Notices, o.Logger))
	}
	if o.Summary != nil {
		protected.Handle("GET "+SummaryPath+"/key", getSummaryKey(o.Summary, o.Logger))
		protected.Handle("POST "+SummaryPath+"/key/reset", resetSummaryKey(o.Summary, o.Logger))
	}

	// Die Instanz antwortet nur unter ihren eigenen Namen. /healthz bleibt
	// frei: die Laufzeit des Containers prüft unter beliebigem Namen. Es
	// zählt auch nicht zur Obergrenze der Anfragen, damit der Health Check
	// unter Last antwortet.
	hosts := newHostCheck(o.AllowedHosts, o.Logger)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+HealthPath, healthz)
	if o.Calendar != nil {
		// Der Feed prüft selbst: Token aus dem Link oder dieselbe Anmeldung
		// wie die Oberfläche
		mux.Handle("GET "+CalendarPath, limit.handler(hosts.handler(calendarFeed(o.Calendar, o.Auth, guard, o.Logger))))
	}
	if o.Summary != nil {
		// Die Kennzahlen prüfen selbst: Schlüssel als Bearer-Token oder
		// dieselbe Anmeldung wie die Oberfläche
		mux.Handle("GET "+SummaryPath, limit.handler(hosts.handler(summaryHandler(o.Summary, o.Auth, guard, o.Logger))))
	}
	// Basic Auth schickt der Browser auch bei Anfragen fremder Seiten mit; deshalb
	// lehnt CrossOriginProtection POST von fremden Ursprüngen ab (CSRF)
	mux.Handle("/", limit.handler(hosts.handler(requireAuth(o.Auth, guard, http.NewCrossOriginProtection().Handler(protected)))))
	// Die Adresse des Clients steht vor dem Log fest, damit jede Zeile zu
	// einer Anfrage dieselbe nennt
	return &appHandler{
		Handler: clientAddress(o.TrustedProxies, accessLog(o.Logger, securityHeaders(o.HSTS, errorDetails(o.DetailedErrors, mux)))),
		events: []*eventLog{guard.failed, guard.refused, guard.tokens, guard.keys,
			limit.busy, costs.lookupLog, costs.syncLog},
	}, nil
}

// appHandler ist der Handler von NewHandler. Er ist ein io.Closer: Close hält
// die Timer seiner zusammengefassten Log-Zeilen an; Serve ruft es nach dem
// Herunterfahren auf.
type appHandler struct {
	http.Handler
	events []*eventLog
}

// Close implementiert io.Closer und liefert nie einen Fehler.
func (h *appHandler) Close() error {
	for _, e := range h.events {
		e.close()
	}
	return nil
}

// MaxConcurrentRequests ist die Zahl der Anfragen, die der Server
// gleichzeitig bearbeitet; /healthz zählt nicht mit. Jede weitere bekommt
// sofort 503 mit Retry-After und wartet nicht. Die Grenze hält die Zahl der
// Anfragen klein, die zugleich Dateien lesen, und damit die Zahl der
// Betriebssystem-Threads, die die Go-Laufzeit dafür startet. pids_limit in
// compose.yaml ist auf diese Zahl abgestimmt. Für eine Instanz, die ein
// Haushalt oder ein Team nutzt, sind 32 reichlich: ein Browser öffnet
// höchstens sechs Verbindungen je Host.
const MaxConcurrentRequests = 32

// busyRetryAfter ist der Wert von Retry-After in der Antwort 503, in
// Sekunden. Eine Anfrage ist nach Millisekunden fertig; eine Sekunde später
// ist in aller Regel wieder Platz.
const busyRetryAfter = "1"

// requestLimit lässt höchstens cap(slots) Anfragen gleichzeitig durch. Ein
// gepufferter Kanal zählt die belegten Plätze. Niemand wartet auf einen
// Platz: ist keiner frei, ist die Antwort sofort 503.
type requestLimit struct {
	slots chan struct{}
	// busy fasst die Log-Zeilen zu abgewiesenen Anfragen zusammen
	busy *eventLog
}

func newRequestLimit(n int, log *slog.Logger) *requestLimit {
	return &requestLimit{
		slots: make(chan struct{}, n),
		busy:  newEventLog(log, "request refused: too many requests at the same time"),
	}
}

// handler stellt die Obergrenze vor next. Der Platz wird auch frei, wenn
// next mit einer Panic endet.
func (l *requestLimit) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case l.slots <- struct{}{}:
		default:
			l.refuse(w, r)
			return
		}
		defer func() { <-l.slots }()
		next.ServeHTTP(w, r)
	})
}

// refuse beantwortet eine Anfrage, für die kein Platz frei war.
func (l *requestLimit) refuse(w http.ResponseWriter, r *http.Request) {
	l.busy.add(clientArgs(r, "limit", cap(l.slots), "status", http.StatusServiceUnavailable,
		"hint", "the server handles this many requests at the same time; further ones get 503 with Retry-After until one of them is answered. "+HealthPath+" is not counted")...)
	w.Header().Set("Retry-After", busyRetryAfter)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Service Unavailable: the server is answering as many requests as it handles at the same time. Try again in a moment.", http.StatusServiceUnavailable)
}

// detailKey markiert im Kontext einer Anfrage, dass Antworten mit Status 500
// den Grund nennen dürfen.
type detailKey struct{}

// errorDetails gibt Anfragen die Erlaubnis für internalMessage mit, wenn on.
func errorDetails(on bool, next http.Handler) http.Handler {
	if !on {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), detailKey{}, true)))
	})
}

// internalMessage ist der Text einer Antwort mit Status 500: msg, und nur
// mit Options.DetailedErrors dahinter der Grund. Der Grund ist derselbe Text
// wie im Log und enthält deshalb keine Geheimnisse.
func internalMessage(r *http.Request, msg string, err error) string {
	if on, _ := r.Context().Value(detailKey{}).(bool); on && err != nil {
		return msg + ": " + logsafe.Err(err)
	}
	return msg
}

// HealthPath fragt die Container-Laufzeit alle paar Sekunden ab.
const HealthPath = "/healthz"

// accessLog schreibt eine Zeile pro Anfrage: Methode, Pfad, Status, Bytes,
// Dauer und Client (remote, hinter einem vertrauten Proxy auch via, siehe
// clientAddress). Query, Header und Body nie, damit weder Zugangsdaten
// noch Parameter ins Log gelangen. /healthz steht nur auf DEBUG im Log,
// sonst füllt der Health Check von Docker das Log.
func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		level := slog.LevelInfo
		if r.URL.Path == HealthPath {
			level = slog.LevelDebug
		}
		if !log.Enabled(r.Context(), level) {
			return
		}
		attrs := []slog.Attr{
			slog.String("method", logsafe.String(r.Method)),
			slog.String("path", logsafe.String(r.URL.Path)),
			slog.Int("status", rec.statusCode()),
			slog.Int64("bytes", rec.bytes),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
		}
		attrs = append(attrs, clientOf(r).logAttrs()...)
		if log.Enabled(r.Context(), slog.LevelDebug) {
			attrs = append(attrs, requestDetails(r)...)
		}
		log.LogAttrs(r.Context(), level, "http request", attrs...)
	})
}

// requestDetails sind die Angaben, die erst auf DEBUG ins Log kommen. Von
// den Headern stehen nur die Namen da, nie die Werte, also weder
// Authorization noch Cookie; der User-Agent ist der einzige Wert.
func requestDetails(r *http.Request) []slog.Attr {
	names := slices.Sorted(maps.Keys(r.Header))
	return []slog.Attr{
		slog.String("proto", logsafe.String(r.Proto)),
		slog.Int64("request_bytes", r.ContentLength),
		slog.String("user_agent", logsafe.String(r.UserAgent())),
		slog.Any("header_names", logsafe.Strings(names)),
		slog.Bool("query", r.URL.RawQuery != ""),
	}
}

// statusRecorder merkt sich Status und Länge der Antwort.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

// Unwrap gibt http.ResponseController den ursprünglichen Writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) statusCode() int {
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}

func listDomains(s store.Store, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ds, err := s.Load(r.Context())
		if err != nil {
			// Details nur ins Log, nicht in die Antwort
			log.Error("load domains", "err", err)
			http.Error(w, internalMessage(r, http.StatusText(http.StatusInternalServerError), err), http.StatusInternalServerError)
			return
		}
		serveJSON(w, r, log, ds)
	})
}

// Timeouts des HTTP-Servers.
const (
	ReadHeaderTimeout = 5 * time.Second
	ReadTimeout       = 15 * time.Second
	WriteTimeout      = 30 * time.Second
	IdleTimeout       = 60 * time.Second
	ShutdownTimeout   = 10 * time.Second
	MaxHeaderBytes    = 16 << 10
)

// NewServer liefert einen http.Server mit Timeouts.
func NewServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: ReadHeaderTimeout,
		ReadTimeout:       ReadTimeout,
		WriteTimeout:      WriteTimeout,
		IdleTimeout:       IdleTimeout,
		MaxHeaderBytes:    MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// Serve bedient ln, bis ctx endet, und fährt den Server dann geordnet herunter.
// Ist srv.Handler ein io.Closer, wie der von NewHandler, wird er danach
// geschlossen.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener) error {
	if c, ok := srv.Handler.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
