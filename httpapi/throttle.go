package httpapi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	// SignInDelay ist die feste Wartezeit, nach der eine Anmeldung mit
	// falschen Zugangsdaten ihre Antwort bekommt.
	SignInDelay = 300 * time.Millisecond
	// MaxWaitingSignIns ist die Zahl der Plätze für Anmeldungen. Jede
	// Anfrage mit Zugangsdaten braucht einen Platz, bevor sie geprüft wird;
	// falsche Zugangsdaten halten ihn SignInDelay lang. Damit werden höchstens
	// MaxWaitingSignIns / SignInDelay (rund 27) Zugangsdaten je Sekunde
	// geprüft. Gezählt wird für die ganze Instanz und nicht je
	// Client-Adresse, auch wenn
	// DOMAINHAVEN_TRUSTED_PROXIES die Adresse hinter einem Reverse Proxy
	// kennt: so begrenzt die Bremse die Versuche insgesamt, gleich von wie
	// vielen Adressen sie kommen, braucht keinen Zustand je Adresse und
	// hängt nicht davon ab, dass die Liste der Proxys stimmt.
	MaxWaitingSignIns = 8
	// signInRetryAfter steht als Retry-After (Sekunden) in der Antwort 429.
	signInRetryAfter = "1"
	// logWindow ist der Zeitraum, über den eventLog gleichartige Zeilen
	// zusammenfasst.
	logWindow = time.Minute
)

// signIn ist das Ergebnis von signInGuard.check.
type signIn int

const (
	// signedIn: die Anfrage ist angemeldet.
	signedIn signIn = iota
	// noCredentials: nicht angemeldet, und die Anfrage hat keine
	// Zugangsdaten geschickt.
	noCredentials
	// signInFailed: die Zugangsdaten waren falsch; die Wartezeit ist vorbei.
	signInFailed
	// signInRefused: die Anfrage hat Zugangsdaten geschickt, aber alle
	// Plätze waren belegt. Geprüft wurden die Zugangsdaten nicht; die
	// Antwort ist 429 ohne Wartezeit und sagt nichts über sie.
	signInRefused
)

// signInGuard begrenzt, wie viele Zugangsdaten geprüft werden. Jede Anfrage
// mit Zugangsdaten braucht einen von cap(slots) Plätzen, bevor sie geprüft
// wird; ist keiner frei, bekommt sie sofort 429, ohne Prüfung. Die richtigen
// Zugangsdaten geben den Platz gleich nach der Prüfung wieder frei und
// warten nicht. Falsche halten ihn für delay und bekommen erst dann ihre
// Antwort.
//
// Weil 429 vor der Prüfung kommt, verrät es nichts über das Passwort, und
// mehr als cap(slots) Versuche je delay gibt es nicht, gleich wie viele
// gleichzeitig kommen. Der Preis: während einer Flut bekommen auch die
// richtigen Zugangsdaten 429 und müssen es noch einmal versuchen. Gesperrt
// wird nichts, und es gibt keinen Zustand über die wartenden Anfragen
// hinaus. Anfragen ohne Zugangsdaten warten nie und brauchen keinen Platz.
type signInGuard struct {
	delay time.Duration
	slots chan struct{}
	// after ist time.After; Tests setzen eine eigene Uhr ein
	after func(time.Duration) <-chan time.Time

	// Log-Zeilen, je Art zusammengefasst
	failed  *eventLog
	refused *eventLog
	tokens  *eventLog
	keys    *eventLog
}

func newSignInGuard(log *slog.Logger) *signInGuard {
	return &signInGuard{
		delay:   SignInDelay,
		slots:   make(chan struct{}, MaxWaitingSignIns),
		after:   time.After,
		failed:  newEventLog(log, "authentication failed"),
		refused: newEventLog(log, "sign-in refused"),
		tokens:  newEventLog(log, "calendar token rejected"),
		keys:    newEventLog(log, "summary key rejected"),
	}
}

// check prüft die Anmeldung von r mit auth. Ohne Zugangsdaten entscheidet
// auth allein (NoAuth lässt durch), und kein Platz wird gebraucht. Mit
// Zugangsdaten kommt zuerst der Platz und dann die Prüfung; ist kein Platz
// frei, ist das Ergebnis signInRefused, ohne dass auth die Zugangsdaten
// sieht.
func (g *signInGuard) check(auth Authenticator, r *http.Request) signIn {
	if _, _, sent := r.BasicAuth(); !sent {
		if auth.Authenticate(r) {
			return signedIn
		}
		return noCredentials
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return signInRefused
	}
	if auth.Authenticate(r) {
		<-g.slots
		return signedIn
	}
	// Der Platz bleibt die ganze Wartezeit belegt, auch wenn der Client die
	// Verbindung vorher schließt. Sonst könnte er nach kurzer Zeit ohne
	// Antwort abbrechen, wüsste damit, dass die Zugangsdaten falsch waren,
	// und hätte den Platz sofort für den nächsten Versuch frei.
	<-g.after(g.delay)
	<-g.slots
	return signInFailed
}

// tooMany beantwortet eine Anfrage mit Zugangsdaten, für die kein Platz
// frei war.
func (g *signInGuard) tooMany(w http.ResponseWriter, r *http.Request) {
	g.refused.add(clientArgs(r,
		"hint", "too many sign-ins are being checked at the moment; further ones get 429 without a check until a place is free, also with the right credentials. Try again in a moment")...)
	w.Header().Set("Retry-After", signInRetryAfter)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Too Many Requests: too many sign-ins at the moment. Try again in a moment.", http.StatusTooManyRequests)
}

// eventLog schreibt gleichartige Warnungen so, dass viele von ihnen das Log
// nicht füllen: die erste steht sofort da, mit ihren Angaben. Alle weiteren
// innerhalb von window werden nur gezählt und am Ende des Zeitraums als eine
// Zeile mit count geschrieben. Solange welche kommen, ist das eine Zeile je
// Zeitraum; bleibt ein Zeitraum leer, steht die nächste wieder sofort da.
type eventLog struct {
	log    *slog.Logger
	msg    string
	window time.Duration
	// afterFunc ist time.AfterFunc und liefert nur dessen Stop; Tests setzen
	// eine eigene Uhr ein
	afterFunc func(time.Duration, func()) (stop func())

	mu   sync.Mutex
	open bool // ein Zeitraum läuft
	more int  // Ereignisse in diesem Zeitraum nach dem ersten
	// stop hält den Timer des laufenden Zeitraums an
	stop   func()
	closed bool // nach close startet kein Timer mehr
}

func newEventLog(log *slog.Logger, msg string) *eventLog {
	return &eventLog{
		log: log, msg: msg, window: logWindow,
		afterFunc: func(d time.Duration, f func()) func() {
			t := time.AfterFunc(d, f)
			return func() { t.Stop() }
		},
	}
}

// add meldet ein Ereignis. attrs stehen nur in der ersten Zeile eines
// Zeitraums.
func (e *eventLog) add(attrs ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if e.open {
		e.more++
		return
	}
	e.open = true
	e.log.Warn(e.msg, attrs...)
	e.stop = e.afterFunc(e.window, e.flush)
}

// flush beendet einen Zeitraum: Es schreibt die Zahl der Ereignisse nach dem
// ersten und beginnt den nächsten Zeitraum, oder es schließt ab, wenn keine
// mehr kamen.
func (e *eventLog) flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if e.more == 0 {
		e.open = false
		return
	}
	e.summarise()
	e.stop = e.afterFunc(e.window, e.flush)
}

// close hält den Timer beim Herunterfahren an und schreibt, was noch nur
// gezählt ist. Danach nimmt eventLog keine Ereignisse mehr an.
func (e *eventLog) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if e.stop != nil {
		e.stop()
	}
	if e.more > 0 {
		e.summarise()
	}
}

// summarise schreibt die gezählten Ereignisse als eine Zeile; e.mu ist gehalten.
func (e *eventLog) summarise() {
	e.log.Warn(e.msg, "count", e.more, "window", e.window.String(),
		"note", "summary of further events of this kind; the first one was logged with its details")
	e.more = 0
}
