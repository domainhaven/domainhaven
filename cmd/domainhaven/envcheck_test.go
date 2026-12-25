package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/update"
)

func TestEditDistance(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"AUTH", "AUTH", 0},
		{"", "ENV", 3},
		{"AUHT", "AUTH", 1},
		{"EVN", "ENV", 1},
		{"PASWORD", "PASSWORD", 1},
		{"PASSWROD", "PASSWORD", 1},
		{"LISTEN", "LISTEN_ADDR", 5},
		{"LOG_LEVEL_FILE", "LOG_LEVEL", 5},
		{"TÖPIC", "TOPIC", 1},
	}
	for _, tc := range cases {
		t.Run(tc.a+"/"+tc.b, func(t *testing.T) {
			// Act
			got, back := editDistance(tc.a, tc.b), editDistance(tc.b, tc.a)

			// Assert
			if got != tc.want || back != tc.want {
				t.Errorf("editDistance = %d and %d the other way, want %d", got, back, tc.want)
			}
		})
	}
}

func TestSimilarName(t *testing.T) {
	known := config.KnownEnv()
	cases := map[string]string{
		"DOMAINHAVEN_AUHT":           "DOMAINHAVEN_AUTH",
		"DOMAINHAVEN_EVN":            "DOMAINHAVEN_ENV",
		"DOMAINHAVEN_env":            "DOMAINHAVEN_ENV",
		"DOMAINHAVEN_LISTEN":         "DOMAINHAVEN_LISTEN_ADDR",
		"DOMAINHAVEN_NTFY_URl":       "DOMAINHAVEN_NTFY_URL",
		"DOMAINHAVEN_LOG_LEVEL_FILE": "DOMAINHAVEN_LOG_LEVEL",
		"DOMAINHAVEN_SYNC_INTERVALL": "DOMAINHAVEN_SYNC_INTERVAL",
		"DOMAINHAVEN_PRICE_WITH_VAT": "DOMAINHAVEN_PRICES_WITH_VAT",
		"DOMAINHAVEN_AUTH_PASSWORT":  "DOMAINHAVEN_AUTH_PASSWORD",
		"DOMAINHAVEN_LIST":           "DOMAINHAVEN_LISTEN_ADDR",
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got := similarName(name, known)

			// Assert
			if got != want {
				t.Errorf("similarName(%s) = %s, want %s", name, got, want)
			}
		})
	}
	if got := similarName("DOMAINHAVEN_EVN", nil); got != "" {
		t.Errorf("without known names: %q", got)
	}
}

func TestServeWarnsAboutEveryUnknownVariableAtTheDefaultLevel(t *testing.T) {
	// Arrange: Tippfehler, die bisher still wirkungslos waren, zwischen
	// bekannten Namen; jeder Wert ist eindeutig, damit er im Log auffiele
	typos := map[string]string{
		"DOMAINHAVEN_AUHT":           "DOMAINHAVEN_AUTH",
		"DOMAINHAVEN_EVN":            "DOMAINHAVEN_ENV",
		"DOMAINHAVEN_LISTEN":         "DOMAINHAVEN_LISTEN_ADDR",
		"DOMAINHAVEN_NTFY_URl":       "DOMAINHAVEN_NTFY_URL",
		"DOMAINHAVEN_LOG_LEVEL_FILE": "DOMAINHAVEN_LOG_LEVEL",
		"DOMAINHAVEN_SYNC_INTERVALL": "DOMAINHAVEN_SYNC_INTERVAL",
		"DOMAINHAVEN_PRICE_WITH_VAT": "DOMAINHAVEN_PRICES_WITH_VAT",
	}
	vars := map[string]string{
		"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LOG_LEVEL": "",
		"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
		"DOMAINHAVEN_BASE_URL": "https://domains.portfolio.test", "DOMAINHAVEN_UPDATE_CHECK": "off",
		// Nur compose.yaml liest diese beiden; sie sind kein Tippfehler
		"DOMAINHAVEN_VERSION": "edge", "DOMAINHAVEN_PORT": "8080",
		// Leer zählt als nicht gesetzt
		"DOMAINHAVEN_EMPTY_TYPO": "",
		// Mit dem Präfix eines Adapters: die Zeile der Kontenerkennung
		"DOMAINHAVEN_INWX_MAIN_PASSWROD": "typo-value-registrar",
		"PATH":                           "/usr/bin",
	}
	for name := range typos {
		vars[name] = "typo-value-" + strings.ToLower(strings.TrimPrefix(name, config.EnvPrefix))
	}
	// Die eingebauten Adapter, damit INWX als Präfix bekannt ist
	_, stop, stderr := startServeWith(t, vars, newOfflineInternet(t), func(e *env) { e.registry = nil }, "-no-sync")

	// Act
	stop()

	// Assert
	out := stderr.String()
	if got := strings.Count(out, `msg="unknown variable; it has no effect, check the name"`); got != len(typos) {
		t.Errorf("%d lines about unknown variables, want %d:\n%s", got, len(typos), out)
	}
	for name, similar := range typos {
		want := "level=WARN msg=\"unknown variable; it has no effect, check the name\" variable=" + name + " similar=" + similar + " "
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	registrarLine := `variable=DOMAINHAVEN_INWX_MAIN_PASSWROD similar=DOMAINHAVEN_INWX_MAIN_PASSWORD `
	if !strings.Contains(out, "variable not recognised as registrar credentials") || !strings.Contains(out, registrarLine) {
		t.Errorf("log lacks the line for the registrar variable with %q:\n%s", registrarLine, out)
	}
	for _, name := range []string{"DOMAINHAVEN_VERSION", "DOMAINHAVEN_PORT", "DOMAINHAVEN_EMPTY_TYPO", "DOMAINHAVEN_BASE_URL", "DOMAINHAVEN_AUTH_USER", "PATH"} {
		if strings.Contains(out, "variable="+name+" ") {
			t.Errorf("%s is reported:\n%s", name, out)
		}
	}
	if strings.Contains(out, "typo-value") || strings.Contains(out, "test-only-password") {
		t.Errorf("log contains a value:\n%s", out)
	}
}

func TestServeNamesTheNtfyServerAtTheDefaultLevelAndWarnsAboutAShortTopic(t *testing.T) {
	const shortTopic, longTopic = "dh-short-topic", "dh-k8x2q7wz-4m9p1r"
	cases := map[string]struct {
		vars       map[string]string
		wantServer string // leer: keine Zeile "notifications on"
		wantWarn   bool
	}{
		"off":                     {nil, "", false},
		"short topic":             {map[string]string{"DOMAINHAVEN_NTFY_TOPIC": shortTopic}, "https://ntfy.sh", true},
		"short topic with token":  {map[string]string{"DOMAINHAVEN_NTFY_TOPIC": shortTopic, "DOMAINHAVEN_NTFY_TOKEN": "tk_test-only-token"}, "https://ntfy.sh", false},
		"long topic":              {map[string]string{"DOMAINHAVEN_NTFY_TOPIC": longTopic}, "https://ntfy.sh", false},
		"short topic, own server": {map[string]string{"DOMAINHAVEN_NTFY_TOPIC": shortTopic, "DOMAINHAVEN_NTFY_URL": "https://ntfy.portfolio.test"}, "https://ntfy.portfolio.test", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			vars := map[string]string{
				"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LOG_LEVEL": "",
				"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
			}
			for k, v := range tc.vars {
				vars[k] = v
			}
			_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

			// Act
			stop()

			// Assert
			out := stderr.String()
			on := `level=INFO msg="notifications on" channel=ntfy server=` + tc.wantServer + " "
			if got := strings.Contains(out, "notifications on"); got != (tc.wantServer != "") || (got && !strings.Contains(out, on)) {
				t.Errorf("want the line %q (if a server is named):\n%s", on, out)
			}
			if got := strings.Contains(out, "level=WARN msg=\"the ntfy topic is short for the public server"); got != tc.wantWarn {
				t.Errorf("warning about the short topic = %v, want %v:\n%s", got, tc.wantWarn, out)
			}
			if tc.wantWarn && !strings.Contains(out, "min_length=16") {
				t.Errorf("warning lacks min_length=16:\n%s", out)
			}
			for _, leak := range []string{shortTopic, longTopic, "tk_test-only-token"} {
				if strings.Contains(out, leak) {
					t.Errorf("log contains %q:\n%s", leak, out)
				}
			}
		})
	}
}

// buildOf setzt die Build-Infos einer Instanz im Test.
func buildOf(version string, age time.Duration) func(*env) {
	return func(e *env) {
		e.build = update.Build{Version: version, Commit: "0123456789abcdef0123456789abcdef01234567",
			Date: time.Now().Add(-age).UTC().Format(time.RFC3339Nano)}
	}
}

func TestServeReportsAnOldBuildWithoutAVersionNumber(t *testing.T) {
	const day = 24 * time.Hour
	const line = `level=WARN msg="this build has no version number and is old; it does not check for updates or security notices"`
	signedIn := map[string]string{"DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password"}
	cases := map[string]struct {
		build      func(*env)
		auth       map[string]string
		wantLog    string // leer: keine Zeile
		wantNotice bool
	}{
		"edge, 45 days":              {buildOf("edge", 45*day), signedIn, "version=edge", true},
		"edge, 45 days, sign-in off": {buildOf("edge", 45*day), map[string]string{"DOMAINHAVEN_AUTH": "none"}, "version=edge", false},
		"edge, 3 days":               {buildOf("edge", 3*day), signedIn, "", false},
		"release, 400 days":          {buildOf("0.1.0", 400*day), signedIn, "", false},
		"local build with a date":    {buildOf("dev", 31*day), signedIn, "version=dev", true},
		"local build without a date": {nil, signedIn, "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: ohne Update-Check, damit der Release-Build kein Netz braucht
			vars := map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_LOG_LEVEL": "", "DOMAINHAVEN_UPDATE_CHECK": "off"}
			for k, v := range tc.auth {
				vars[k] = v
			}
			base, stop, stderr := startServeWith(t, vars, newOfflineInternet(t), tc.build, "-no-sync")

			// Act
			status, body := call(t, http.MethodGet, base+"/api/notices", "")
			stop()

			// Assert
			out := stderr.String()
			if got := strings.Count(out, line); got > 1 || (got == 1) != (tc.wantLog != "") {
				t.Errorf("%d lines about the old build, want one = %v:\n%s", got, tc.wantLog != "", out)
			}
			if tc.wantLog != "" && (!strings.Contains(out, tc.wantLog+" ") || !strings.Contains(out, "age_days=") || !strings.Contains(out, "commit_date=")) {
				t.Errorf("line lacks %s, commit_date or age_days:\n%s", tc.wantLog, out)
			}
			if status != http.StatusOK {
				t.Fatalf("GET /api/notices = %d %s", status, body)
			}
			ids := strings.Join(noticeIDs(t, body), " ")
			if got := strings.Contains(ids, "build:"); got != tc.wantNotice {
				t.Errorf("notice about the old build = %v, want %v: %s", got, tc.wantNotice, body)
			}
			if !tc.wantNotice && (strings.Contains(body, "days old") || strings.Contains(body, "version number")) {
				t.Errorf("/api/notices says something about the build:\n%s", body)
			}
		})
	}
}

func TestWarnOldBuildWarnsWhenTheBuildGetsOldWhileRunning(t *testing.T) {
	cases := map[string]struct {
		stop     bool // der Server endet, bevor der Build alt ist
		wantLine bool
	}{
		"keeps running": {false, true},
		"stopped first": {true, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Arrange: in einer Stunde ist der Build alt
				var e env
				buildOf("edge", update.StaleAfter-time.Hour)(&e)
				out := &lockedBuffer{}
				log := slog.New(slog.NewTextHandler(out, nil))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var wg sync.WaitGroup
				warnOldBuild(ctx, &wg, log, e.build, time.Now)
				synctest.Wait()
				if out.String() != "" {
					t.Fatalf("warned before the build was old: %s", out.String())
				}

				// Act
				if tc.stop {
					cancel()
				}
				// Virtuelle Zeit von synctest, kein echtes Warten
				time.Sleep(time.Hour)
				synctest.Wait()

				// Assert
				if got := strings.Contains(out.String(), "it does not check for updates"); got != tc.wantLine {
					t.Errorf("warned = %v, want %v: %s", got, tc.wantLine, out.String())
				}
				if tc.wantLine && !strings.Contains(out.String(), "age_days=30") {
					t.Errorf("line lacks age_days=30: %s", out.String())
				}
				cancel()
				wg.Wait()
			})
		})
	}
}

// lockedBuffer ist ein Log im Speicher, in das der Timer schreibt, während
// der Test es liest.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
