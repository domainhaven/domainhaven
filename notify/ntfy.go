package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/secret"
)

// Grenzen für ntfy: wenige Versuche mit kurzer Pause, damit ein nicht
// erreichbarer Server den Scheduler kaum aufhält.
const (
	DefaultAttempts = 3
	DefaultBackoff  = time.Second
	maxResponseBody = 4 << 10
	// accessTimeout begrenzt die Frage, ob ein Topic offen ist; sie läuft
	// neben dem Start her, und ohne Antwort gilt die Ersatzregel
	accessTimeout = 10 * time.Second
)

// ErrStatus meldet eine Antwort von ntfy mit einem Fehlerstatus.
var ErrStatus = errors.New("ntfy answered")

// Ntfy schickt Nachrichten an ein Topic eines ntfy-Servers. Veröffentlicht
// wird als JSON an die Basis-URL des Servers, damit Titel und Text beliebige
// Zeichen enthalten dürfen.
type Ntfy struct {
	// URL ist die Basis-URL des Servers, etwa https://ntfy.sh
	URL   string
	Topic string
	// Token ist ein Zugriffstoken; leer heißt ohne Anmeldung
	Token secret.Value
	// Priority ersetzt die Priorität jeder Nachricht, wenn sie nicht null ist
	Priority int
	// Tags kommen zu den Tags jeder Nachricht hinzu
	Tags []string
	// Client ist der HTTP-Client mit Timeout; Pflicht
	Client *http.Client
	// Attempts und Backoff steuern die Wiederholung; null heißt Default
	Attempts int
	Backoff  time.Duration
}

// publish ist das JSON-Format von ntfy zum Veröffentlichen.
type publish struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Priority int      `json:"priority,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Click    string   `json:"click,omitempty"`
}

// Notify veröffentlicht m. Netzfehler, 429 und 5xx werden mit wachsender
// Pause wiederholt; andere Fehlerstatus nicht, sie ändern sich durch Warten
// nicht.
func (n *Ntfy) Notify(ctx context.Context, m Message) error {
	p := publish{Topic: n.Topic, Title: m.Title, Message: m.Body, Priority: m.Priority, Click: m.Click,
		Tags: slices.Concat(m.Tags, n.Tags)}
	if n.Priority != 0 {
		p.Priority = n.Priority
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	attempts := n.Attempts
	if attempts <= 0 {
		attempts = DefaultAttempts
	}
	backoff := n.Backoff
	if backoff <= 0 {
		backoff = DefaultBackoff
	}
	for attempt := 1; ; attempt++ {
		retry, err := n.post(ctx, body)
		if err == nil || !retry || attempt >= attempts {
			return err
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return errors.Join(err, ctx.Err())
		case <-t.C:
		}
		backoff *= 2
	}
}

func (n *Ntfy) post(ctx context.Context, body []byte) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL(n.URL), bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if !n.Token.IsZero() {
		req.Header.Set("Authorization", "Bearer "+n.Token.Reveal())
	}
	resp, err := n.Client.Do(req)
	if err != nil {
		return ctx.Err() == nil, fmt.Errorf("ntfy: %w", err)
	}
	defer resp.Body.Close()
	// Die Antwort wird nur gelesen, damit die Verbindung wiederverwendet
	// werden kann; ihr Inhalt kommt nirgends vor
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return true, fmt.Errorf("%w %s", ErrStatus, resp.Status)
	}
	return false, fmt.Errorf("%w %s%s", ErrStatus, resp.Status, statusHint(resp.StatusCode))
}

// Access sagt, ob sich ein Topic ohne Anmeldung lesen lässt.
type Access int

const (
	// AccessUnknown heißt, der Server ließ sich nicht fragen.
	AccessUnknown Access = iota
	// AccessOpen heißt, jeder, der den Topic-Namen kennt, kann mitlesen.
	AccessOpen
	// AccessProtected heißt, der Server verlangt zum Lesen eine Anmeldung.
	AccessProtected
)

// Access fragt den Server mit GET /<topic>/auth, ob sich das Topic ohne
// Anmeldung lesen lässt: {"success":true} heißt ja, 401 und 403 heißen nein.
// Die Anfrage geht bewusst ohne Token hinaus, folgt keiner Weiterleitung und
// wird nicht wiederholt. Geprüft wird nur das Lesen. Der Fehler steht nur bei
// AccessUnknown und nennt nie die Adresse, denn in ihr steht das Topic.
func (n *Ntfy) Access(ctx context.Context) (Access, error) {
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL(n.URL)+url.PathEscape(n.Topic)+"/auth", nil)
	if err != nil {
		return AccessUnknown, fmt.Errorf("ntfy: %w", withoutURL(err))
	}
	client := *n.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return AccessUnknown, fmt.Errorf("ntfy: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return AccessProtected, nil
	case resp.StatusCode != http.StatusOK:
		return AccessUnknown, fmt.Errorf("%w %d", ErrStatus, resp.StatusCode)
	}
	// Ein 200 allein genügt nicht: eine Anmeldeseite oder ein anderer Dienst
	// antwortet auch so
	var answer struct {
		Success bool `json:"success"`
	}
	if err != nil || json.Unmarshal(body, &answer) != nil || !answer.Success {
		return AccessUnknown, errors.New("ntfy: unexpected answer to the access check")
	}
	return AccessOpen, nil
}

// withoutURL nimmt einem Fehler des HTTP-Clients die Adresse.
func withoutURL(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}

// baseURL ist die URL zum Veröffentlichen: die Basis-URL mit Schrägstrich am
// Ende, damit ein Pfad hinter einem Reverse Proxy erhalten bleibt.
func baseURL(u string) string {
	return strings.TrimRight(u, "/") + "/"
}

func statusHint(code int) string {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "; check the access token and that it may publish to the topic"
	case http.StatusNotFound:
		return "; check the server URL"
	}
	return ""
}
