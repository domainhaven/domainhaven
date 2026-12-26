package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/secret"
)

const secretTopic = "dh-secret-topic"

// accessServer beantwortet die Frage nach dem Zugriff mit handler und prüft
// jede Anfrage: GET auf <Pfad>/<topic>/auth, ohne Anmeldung.
func accessServer(t *testing.T, handler http.HandlerFunc) *Ntfy {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/base/"+secretTopic+"/auth" || r.URL.RawQuery != "" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Error("the access check carries an Authorization header")
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Ntfy{URL: srv.URL + "/base", Topic: secretTopic, Token: secret.NewValue("tk_test-only-token"), Client: srv.Client()}
}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestAccessReadsTheAnswerOfTheServer(t *testing.T) {
	cases := map[string]struct {
		handler http.HandlerFunc
		want    Access
	}{
		"open":                 {answer(http.StatusOK, `{"success":true}`+"\n"), AccessOpen},
		"protected, forbidden": {answer(http.StatusForbidden, `{"code":40301,"http":403}`), AccessProtected},
		"protected, no login":  {answer(http.StatusUnauthorized, ``), AccessProtected},
		"not found":            {answer(http.StatusNotFound, ``), AccessUnknown},
		"rate limited":         {answer(http.StatusTooManyRequests, ``), AccessUnknown},
		"server error":         {answer(http.StatusBadGateway, ``), AccessUnknown},
		"a login page":         {answer(http.StatusOK, `<!doctype html><title>Sign in</title>`), AccessUnknown},
		"another service":      {answer(http.StatusOK, `{"status":"ok"}`), AccessUnknown},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/login", http.StatusFound)
		}, AccessUnknown},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			n := accessServer(t, tc.handler)

			// Act
			got, err := n.Access(context.Background())

			// Assert
			if got != tc.want || (err != nil) != (tc.want == AccessUnknown) {
				t.Fatalf("Access = %v, %v, want %v", got, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), secretTopic) {
				t.Fatalf("error names the topic: %v", err)
			}
		})
	}
}

func TestAccessGivesUpAtTheTimeLimit(t *testing.T) {
	// Arrange: der Server antwortet erst, wenn die Anfrage abgebrochen ist
	n := accessServer(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	// Act
	got, err := n.Access(ctx)

	// Assert
	if got != AccessUnknown || err == nil || strings.Contains(err.Error(), secretTopic) {
		t.Fatalf("Access = %v, %v", got, err)
	}
}

func TestAccessKeepsTheTopicOutOfErrorsAboutTheAddress(t *testing.T) {
	// Arrange
	n := &Ntfy{URL: "https://ntfy.test/%zz", Topic: secretTopic, Client: http.DefaultClient}

	// Act
	got, err := n.Access(context.Background())

	// Assert
	if got != AccessUnknown || err == nil || strings.Contains(err.Error(), secretTopic) {
		t.Fatalf("Access = %v, %v", got, err)
	}
}
