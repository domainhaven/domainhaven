package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/secret"
)

// ntfyStub ist ein ntfy-Server zum Testen: er merkt sich jede Anfrage und
// antwortet der Reihe nach mit statuses, danach mit 200.
type ntfyStub struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests []stubRequest
	statuses []int
}

type stubRequest struct {
	Method string
	Path   string
	Auth   string
	Type   string
	Body   publish
}

func newNtfyStub(t *testing.T, statuses ...int) *ntfyStub {
	t.Helper()
	s := &ntfyStub{statuses: statuses}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p publish
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("decode body: %v", err)
		}
		s.mu.Lock()
		s.requests = append(s.requests, stubRequest{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Type: r.Header.Get("Content-Type"), Body: p})
		status := http.StatusOK
		if len(s.statuses) > 0 {
			status, s.statuses = s.statuses[0], s.statuses[1:]
		}
		s.mu.Unlock()
		w.WriteHeader(status)
		// Eine Antwort, die nie in einer Fehlermeldung landen darf
		_, _ = w.Write([]byte(`{"error":"response-body-marker"}`))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ntfyStub) got() []stubRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *ntfyStub) ntfy() *Ntfy {
	return &Ntfy{URL: s.srv.URL, Topic: "dh-test", Client: s.srv.Client(), Backoff: time.Millisecond}
}

func TestNtfyPublishesJSONWithToken(t *testing.T) {
	// Arrange
	stub := newNtfyStub(t)
	n := stub.ntfy()
	n.URL += "/ntfy/"
	n.Token = secret.NewValue("tk_test-only-token")
	n.Tags = []string{"homelab"}

	// Act
	err := n.Notify(context.Background(), Message{Title: "Title ä", Body: "Body\nline", Priority: PriorityHigh, Tags: []string{"warning"}, Click: "https://dh.example/"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	reqs := stub.got()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d", len(reqs))
	}
	r := reqs[0]
	want := publish{Topic: "dh-test", Title: "Title ä", Message: "Body\nline", Priority: PriorityHigh, Tags: []string{"warning", "homelab"}, Click: "https://dh.example/"}
	if r.Method != http.MethodPost || r.Path != "/ntfy/" || r.Auth != "Bearer tk_test-only-token" || r.Type != "application/json" {
		t.Errorf("request = %+v", r)
	}
	if r.Body.Topic != want.Topic || r.Body.Title != want.Title || r.Body.Message != want.Message || r.Body.Priority != want.Priority ||
		!slices.Equal(r.Body.Tags, want.Tags) || r.Body.Click != want.Click {
		t.Errorf("body = %+v, want %+v", r.Body, want)
	}
}

func TestNtfyConfiguredPriorityWinsAndNoTokenMeansNoHeader(t *testing.T) {
	// Arrange
	stub := newNtfyStub(t)
	n := stub.ntfy()
	n.Priority = PriorityMin

	// Act
	err := n.Notify(context.Background(), Message{Title: "t", Body: "b", Priority: PriorityHigh})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	r := stub.got()[0]
	if r.Body.Priority != PriorityMin || r.Auth != "" || r.Path != "/" {
		t.Errorf("request = %+v", r)
	}
}

func TestNtfyRetriesServerErrorsAndRateLimits(t *testing.T) {
	// Arrange
	stub := newNtfyStub(t, http.StatusServiceUnavailable, http.StatusTooManyRequests)
	n := stub.ntfy()

	// Act
	err := n.Notify(context.Background(), Message{Body: "b"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got := len(stub.got()); got != 3 {
		t.Errorf("requests = %d, want 3", got)
	}
}

func TestNtfyGivesUpAfterTheLastAttempt(t *testing.T) {
	// Arrange
	stub := newNtfyStub(t, 500, 500, 500, 500)
	n := stub.ntfy()
	n.Attempts = 2

	// Act
	err := n.Notify(context.Background(), Message{Body: "b"})

	// Assert
	if !errors.Is(err, ErrStatus) || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
	if got := len(stub.got()); got != 2 {
		t.Errorf("requests = %d, want 2", got)
	}
}

func TestNtfyDoesNotRetryAuthErrorsAndKeepsSecretsOutOfTheError(t *testing.T) {
	for _, tc := range []struct {
		status int
		hint   string
	}{
		{http.StatusForbidden, "access token"},
		{http.StatusUnauthorized, "access token"},
		{http.StatusNotFound, "server URL"},
		{http.StatusBadRequest, "400"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			// Arrange
			stub := newNtfyStub(t, tc.status)
			n := stub.ntfy()
			n.Token = secret.NewValue("tk_test-only-token")

			// Act
			err := n.Notify(context.Background(), Message{Body: "b"})

			// Assert
			if err == nil || !strings.Contains(err.Error(), tc.hint) {
				t.Fatalf("err = %v", err)
			}
			for _, leak := range []string{"tk_test-only-token", "response-body-marker", "dh-test"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error %q contains %q", err, leak)
				}
			}
			if got := len(stub.got()); got != 1 {
				t.Errorf("requests = %d, want 1", got)
			}
		})
	}
}

func TestNtfyStopsWaitingWhenTheContextEnds(t *testing.T) {
	// Arrange
	stub := newNtfyStub(t, 503, 503)
	n := stub.ntfy()
	n.Backoff = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)

	// Act
	err := n.Notify(ctx, Message{Body: "b"})

	// Assert
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrStatus) {
		t.Fatalf("err = %v", err)
	}
}

func TestNtfyRetriesNetworkErrors(t *testing.T) {
	// Arrange: der Server ist schon geschlossen
	stub := newNtfyStub(t)
	n := stub.ntfy()
	stub.srv.Close()

	// Act
	err := n.Notify(context.Background(), Message{Body: "b"})

	// Assert
	if err == nil || !strings.HasPrefix(err.Error(), "ntfy: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestNtfyRejectsAnInvalidURL(t *testing.T) {
	// Arrange
	n := &Ntfy{URL: "https://bad host", Topic: "t", Client: http.DefaultClient}

	// Act
	err := n.Notify(context.Background(), Message{Body: "b"})

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
}
