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
	// MaxWaitingSignIns ist die Zahl der Anmeldungen mit falschen
	// Zugangsdaten, die gleichzeitig auf ihre Antwort warten dürfen. Gezählt
	// wird für die ganze Instanz und nicht je Client-Adresse, auch wenn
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
	// signInRefused: die Zugangsdaten waren falsch, und es warten schon
	// MaxWaitingSignIns Anmeldungen auf ihre Antwort; die Antwort ist 429
	// ohne Wartezeit.
	signInRefused
)

// signInGuard bremst Anmeldungen mit falschen Zugangsdaten. Jede bekommt ihre
// Antwort erst nach delay, und höchstens cap(slots) warten gleichzeitig. Ist
// kein Platz frei, bekommt eine weitere Anmeldung mit falschen Zugangsdaten
// sofort 429.
//
// Gesperrt wird dabei nichts: die richtigen Zugangsdaten gelten immer, auch
// solange alle Plätze belegt sind. Anfragen ohne Zugangsdaten warten nie und
// belegen keinen Platz.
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

// check prüft die Anmeldung von r mit auth. Geprüft wird zuerst: die
// richtigen Zugangsdaten kommen sofort durch und belegen keinen Platz.
// Falsche Zugangsdaten belegen für die Wartezeit einen Platz; ist keiner
// frei, ist das Ergebnis signInRefused.
func (g *signInGuard) check(auth Authenticator, r *http.Request) signIn {
	if auth.Authenticate(r) {
		return signedIn
	}
	if _, _, sent := r.BasicAuth(); !sent {
		return noCredentials
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return signInRefused
	}
	defer func() { <-g.slots }()
	// Wer die Verbindung schließt, bekommt keine Antwort mehr und muss
	// keinen Platz halten
	select {
	case <-g.after(g.delay):
	case <-r.Context().Done():
	}
	return signInFailed
}

// tooMany beantwortet eine Anmeldung mit falschen Zugangsdaten, für die
// kein Platz zum Warten frei war.
func (g *signInGuard) tooMany(w http.ResponseWriter, r *http.Request) {
	g.refused.add(clientArgs(r,
		"hint", "too many sign-ins with wrong credentials are waiting for their answer; further ones get 429 until one of them is answered. The right credentials still work")...)
	w.Header().Set("Retry-After", signInRetryAfter)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Too Many Requests: too many failed sign-ins are waiting for their answer. Try again in a moment.", http.StatusTooManyRequests)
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
	// afterFunc ist time.AfterFunc ohne Rückgabewert; Tests setzen eine
	// eigene Uhr ein
	afterFunc func(time.Duration, func())

	mu   sync.Mutex
	open bool // ein Zeitraum läuft
	more int  // Ereignisse in diesem Zeitraum nach dem ersten
}

func newEventLog(log *slog.Logger, msg string) *eventLog {
	return &eventLog{
		log: log, msg: msg, window: logWindow,
		afterFunc: func(d time.Duration, f func()) { time.AfterFunc(d, f) },
	}
}

// add meldet ein Ereignis. attrs stehen nur in der ersten Zeile eines
// Zeitraums.
func (e *eventLog) add(attrs ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.open {
		e.more++
		return
	}
	e.open = true
	e.log.Warn(e.msg, attrs...)
	e.afterFunc(e.window, e.flush)
}

// flush beendet einen Zeitraum: Es schreibt die Zahl der Ereignisse nach dem
// ersten und beginnt den nächsten Zeitraum, oder es schließt ab, wenn keine
// mehr kamen.
func (e *eventLog) flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.more == 0 {
		e.open = false
		return
	}
	e.log.Warn(e.msg, "count", e.more, "window", e.window.String(),
		"note", "summary of further events of this kind; the first one was logged with its details")
	e.more = 0
	e.afterFunc(e.window, e.flush)
}
