package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// toServer leitet jede Anfrage an den lokalen Testserver um, auch die an
// den öffentlichen ntfy-Server; so gibt es keinen Netzzugriff.
type toServer struct{ srv *httptest.Server }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	u, err := url.Parse(s.srv.URL)
	if err != nil {
		return nil, err
	}
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(req)
}

func TestCheckTopicAccessWarnsAboutAnOpenTopic(t *testing.T) {
	const (
		shortTopic = "dh-short-topic"
		longTopic  = "dh-k8x2q7wz-4m9p1r"
		public     = config.DefaultNtfyURL
		own        = "https://ntfy.portfolio.test"
		openLine   = `level=WARN msg="the ntfy topic can be read without signing in`
		shortLine  = `level=WARN msg="the ntfy topic is short for the public server`
		askLine    = `level=INFO msg="could not ask the ntfy server`
	)
	cases := map[string]struct {
		server, topic, token string
		status               int // 0: die Verbindung bricht ab
		wantOpen, wantShort  bool
		wantAsk              bool
	}{
		"own server, open":            {server: own, topic: longTopic, status: 200, wantOpen: true},
		"own server, open, token set": {server: own, topic: shortTopic, token: "tk_test-only-token", status: 200, wantOpen: true},
		"own server, protected":       {server: own, topic: shortTopic, status: 403},
		"own server, check fails":     {server: own, topic: shortTopic, wantAsk: true},
		"public, open, short":         {server: public, topic: shortTopic, status: 200, wantOpen: true},
		"public, open, long":          {server: public, topic: longTopic, status: 200},
		"public, reserved, short":     {server: public, topic: shortTopic, status: 403},
		"public, check fails, short":  {server: public, topic: shortTopic, status: 500, wantShort: true, wantAsk: true},
		"public, fails, token set":    {server: public, topic: shortTopic, token: "tk_test-only-token", wantShort: true, wantAsk: true},
		"public, check fails, long":   {server: public, topic: longTopic, status: 500, wantAsk: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("the access check carries the token")
				}
				if tc.status == 0 {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"success":true}`))
			}))
			defer srv.Close()
			ntfy := &notify.Ntfy{URL: tc.server, Topic: tc.topic, Token: secret.NewValue(tc.token), Client: &http.Client{Transport: toServer{srv}}}
			var log bytes.Buffer
			var open atomic.Bool

			// Act
			checkTopicAccess(context.Background(), slog.New(slog.NewTextHandler(&log, nil)),
				config.Notify{NtfyURL: tc.server, Topic: tc.topic}, ntfy, &open)

			// Assert
			out := log.String()
			for line, want := range map[string]bool{openLine: tc.wantOpen, shortLine: tc.wantShort, askLine: tc.wantAsk} {
				if got := strings.Contains(out, line); got != want {
					t.Errorf("line %q = %v, want %v:\n%s", line, got, want, out)
				}
			}
			if open.Load() != tc.wantOpen {
				t.Errorf("open = %v, want %v", open.Load(), tc.wantOpen)
			}
			for _, leak := range []string{shortTopic, longTopic, "tk_test-only-token"} {
				if strings.Contains(out, leak) {
					t.Errorf("log contains %q:\n%s", leak, out)
				}
			}
		})
	}
}

func TestCheckTopicAccessSaysNothingWhenServeStops(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var log bytes.Buffer
	var open atomic.Bool
	ntfy := &notify.Ntfy{URL: config.DefaultNtfyURL, Topic: "t", Client: http.DefaultClient}

	// Act
	checkTopicAccess(ctx, slog.New(slog.NewTextHandler(&log, nil)), config.Notify{NtfyURL: config.DefaultNtfyURL, Topic: "t"}, ntfy, &open)

	// Assert
	if log.Len() != 0 || open.Load() {
		t.Fatalf("open = %v, log = %s", open.Load(), log.String())
	}
}

func TestServeShowsANoticeForAnOpenTopicWithoutWaitingForTheServer(t *testing.T) {
	// Arrange: die Antwort auf die Frage kommt erst, wenn serve schon läuft
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	vars := serveVars(t.TempDir(), map[string]string{"DOMAINHAVEN_NTFY_URL": "https://ntfy.portfolio.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test-topic"})
	base, stop, stderr := startServeWith(t, vars, newOfflineInternet(t), func(e *env) {
		e.http = registrar.NewHTTPWith(toServer{srv}, 5*time.Second, 0)
	}, "-no-sync")

	// Act
	_, before := call(t, http.MethodGet, base+"/api/notices", "")
	close(release)
	after := waitFor(t, base+"/api/notices", "ntfy:open")
	stop()

	// Assert
	if strings.Contains(before, "ntfy:open") {
		t.Errorf("notice before the server answered: %s", before)
	}
	if !strings.Contains(after, "Your ntfy topic is open") || strings.Contains(after, "dh-test-topic") {
		t.Errorf("notices = %s", after)
	}
	if out := stderr.String(); !strings.Contains(out, "can be read without signing in") || strings.Contains(out, "dh-test-topic") {
		t.Errorf("log:\n%s", out)
	}
}
