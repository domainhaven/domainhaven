package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestServeInDevShowsVersionWithoutSignInAndMarksTheUI(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_ENV": "dev", "DOMAINHAVEN_LOG_LEVEL": ""}
	base, stop, stderr := startServeWith(t, vars, newOfflineInternet(t), releaseBuild("0.1.0"), "-no-sync")

	// Act
	_, footer := anonymous(t, http.MethodGet, base+"/footer.md", nil)
	_, header := anonymous(t, http.MethodGet, base+"/header.md", nil)
	stop()

	// Assert
	if !strings.Contains(footer, "DomainHaven 0.1.0") || !strings.Contains(footer, testBuildCommit[:7]) {
		t.Errorf("footer lacks version and commit in dev:\n%s", footer)
	}
	if !strings.Contains(header, "dh-header-note-dev") || !strings.Contains(header, "> – do not run publicly</span>") {
		t.Errorf("header.md lacks the development note:\n%s", header)
	}
	if !strings.Contains(header, "entication is</span> off") {
		t.Errorf("header.md lacks the note on authentication:\n%s", header)
	}
	logs := stderr.String()
	for _, want := range []string{"env=dev", "DEV – do not run publicly", "level=DEBUG"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
}

func TestServeInProdHasNoDevelopmentNoteAndLogsWarningsOnly(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": ""}
	base, stop, stderr := startServeWith(t, vars, newOfflineInternet(t), releaseBuild("0.1.0"), "-no-sync")

	// Act
	_, header := anonymous(t, http.MethodGet, base+"/header.md", nil)
	stop()

	// Assert
	if strings.Contains(header, "do not run publicly") {
		t.Errorf("header.md shows the development note in prod:\n%s", header)
	}
	logs := stderr.String()
	// Default in prod ist warn: nur Warnungen und die Zeile beim Start, die
	// immer im Log steht; sonst keine INFO- oder DEBUG-Zeilen
	if strings.Contains(logs, "DEV – do not run publicly") || strings.Contains(logs, "level=DEBUG") || strings.Count(logs, "level=INFO") != 1 ||
		!strings.Contains(logs, "level=INFO msg=starting env=prod ") {
		t.Errorf("unexpected log in prod at the default level:\n%s", logs)
	}
	if !strings.Contains(logs, "AUTHENTICATION IS OFF") {
		t.Errorf("prod with %s lacks the warning:\n%s", "DOMAINHAVEN_AUTH=none", logs)
	}
}

func TestServeWithUnknownEnvRefusesToStart(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_ENV": "production"})

	// Act
	code := run(context.Background(), []string{"serve"}, e)

	// Assert
	if code != 1 || !strings.Contains(stderr.String(), "DOMAINHAVEN_ENV") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestNotifyTestOverPlainHTTPOnlyInDev(t *testing.T) {
	for _, mode := range []string{"prod", "dev"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			ntfy := &fakeNtfy{t: t}
			e, _, stderr := ntfyEnv(t, map[string]string{
				"DOMAINHAVEN_DATA_DIR": t.TempDir(), "DOMAINHAVEN_ENV": mode,
				"DOMAINHAVEN_NTFY_URL": "http://ntfy.test", "DOMAINHAVEN_NTFY_TOPIC": "dh-test",
			}, ntfy)

			// Act
			code := run(context.Background(), []string{"notify-test"}, e)

			// Assert
			if mode == "prod" {
				if code != 1 || len(ntfy.requests) != 0 || !strings.Contains(stderr.String(), "https://") {
					t.Fatalf("prod: code = %d, requests = %d, stderr = %q", code, len(ntfy.requests), stderr.String())
				}
				return
			}
			if code != 0 || len(ntfy.requests) != 1 || !strings.HasPrefix(ntfy.requests[0].URL, "http://ntfy.test") {
				t.Fatalf("dev: code = %d, requests = %+v, stderr = %q", code, ntfy.requests, stderr.String())
			}
		})
	}
}

func TestServeInProdLogsTheEnvironmentAtInfo(t *testing.T) {
	// Arrange
	vars := map[string]string{"DOMAINHAVEN_DATA_DIR": previewDir(t), "DOMAINHAVEN_AUTH": "none", "DOMAINHAVEN_LOG_LEVEL": "info"}
	_, stop, stderr := startServeWithEnv(t, vars, newOfflineInternet(t), "-no-sync")

	// Act
	stop()

	// Assert
	if logs := stderr.String(); !strings.Contains(logs, "msg=starting env=prod") {
		t.Errorf("start line lacks env=prod:\n%s", logs)
	}
}
