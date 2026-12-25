package audit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/config"
)

func TestSlogWritesStructuredAuditLine(t *testing.T) {
	t.Parallel()
	// Arrange
	var buf bytes.Buffer
	e := Slog{Logger: slog.New(slog.NewTextHandler(&buf, nil))}

	// Act
	e.Emit(context.Background(), Event{
		Time: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), Action: "sync.account",
		Outcome: OutcomeFailure, Account: "inwx-main", Detail: map[string]any{"error": "timeout"},
	})

	// Assert
	line := buf.String()
	for _, want := range []string{"level=WARN", "audit=true", "action=sync.account", "outcome=failure", "account=inwx-main", "error=timeout"} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %s", want, line)
		}
	}
}

func TestSlogNeutralisesLineBreaksAndKeepsTypes(t *testing.T) {
	t.Parallel()
	// Arrange
	var buf bytes.Buffer
	e := Slog{Logger: slog.New(slog.NewJSONHandler(&buf, nil))}

	// Act
	e.Emit(context.Background(), Event{
		Time: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC), Action: "domain.add", Outcome: OutcomeSuccess,
		Detail: map[string]any{"domain": "a.example\nlevel=ERROR", "records": 3, "sync": true, "error": errors.New("bad\r\nline")},
	})

	// Assert
	line := buf.String()
	if strings.Count(line, "\n") != 1 {
		t.Fatalf("want one line, got %q", line)
	}
	// logsafe macht aus dem Umbruch die zwei Zeichen \n, JSON verdoppelt den Backslash
	for _, want := range []string{`"domain":"a.example\\nlevel=ERROR"`, `"records":3`, `"sync":true`, `"error":"bad\\r\\nline"`} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %s: %s", want, line)
		}
	}
}

// logLevels sind die Stufen, auf denen eine Änderung im Log stehen muss: der
// Default einer Instanz in prod und die strengste einstellbare Stufe.
var logLevels = map[string]slog.Level{
	"prod default": config.ModeProd.DefaultLogLevel(),
	"error":        slog.LevelError,
}

func TestSlogWritesChangesAtEveryLogLevel(t *testing.T) {
	t.Parallel()
	changes := []string{
		"account.add", "account.update", "account.remove",
		"domain.add", "domain.archive", "domain.restore", "calendar.link_renewed",
	}
	outcomes := map[Outcome]string{OutcomeSuccess: "level=INFO", OutcomeFailure: "level=WARN"}
	for name, level := range logLevels {
		for outcome, wantLevel := range outcomes {
			t.Run(name+"/"+string(outcome), func(t *testing.T) {
				// Arrange
				var buf bytes.Buffer
				e := Slog{Logger: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level}))}

				// Act
				for _, action := range changes {
					e.Emit(context.Background(), Event{
						Time: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), Action: action, Outcome: outcome, Account: "inwx-main",
					})
				}

				// Assert
				lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
				if len(lines) != len(changes) {
					t.Fatalf("%d lines for %d changes:\n%s", len(lines), len(changes), buf.String())
				}
				for i, action := range changes {
					for _, want := range []string{wantLevel, "msg=audit", "audit=true", "action=" + action, "outcome=" + string(outcome), "account=inwx-main"} {
						if !strings.Contains(lines[i], want) {
							t.Errorf("line lacks %q: %s", want, lines[i])
						}
					}
				}
			})
		}
	}
}

func TestSlogWritesRoutineEventsOnlyAtTheirLevel(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		level   slog.Level
		outcome Outcome
		want    string // leer: keine Zeile
	}{
		"prod default, success": {config.ModeProd.DefaultLogLevel(), OutcomeSuccess, ""},
		"prod default, failure": {config.ModeProd.DefaultLogLevel(), OutcomeFailure, "level=WARN"},
		"info, success":         {slog.LevelInfo, OutcomeSuccess, "level=INFO"},
		"error, failure":        {slog.LevelError, OutcomeFailure, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var buf bytes.Buffer
			e := Slog{Logger: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: tc.level}))}

			// Act
			e.Emit(context.Background(), Event{
				Time: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), Action: "sync.run", Outcome: tc.outcome, Routine: true,
			})

			// Assert
			out := buf.String()
			if tc.want == "" {
				if out != "" {
					t.Fatalf("logged below the level:\n%s", out)
				}
				return
			}
			if strings.Count(out, "\n") != 1 || !strings.Contains(out, tc.want) || !strings.Contains(out, "action=sync.run") {
				t.Errorf("want one line with %s:\n%s", tc.want, out)
			}
		})
	}
}

func TestSlogKeepsTheAttributesOfTheLogger(t *testing.T) {
	t.Parallel()
	// Arrange: ein Logger mit eigenen Attributen, Stufe wie in prod
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: config.ModeProd.DefaultLogLevel()})).With("instance", "test")

	// Act
	Slog{Logger: log}.Emit(context.Background(), Event{
		Time: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), Action: "domain.add", Outcome: OutcomeSuccess,
		Detail: map[string]any{"domain": "a.example"},
	})

	// Assert
	line := buf.String()
	for _, want := range []string{`"level":"INFO"`, `"msg":"audit"`, `"instance":"test"`, `"audit":true`, `"action":"domain.add"`, `"domain":"a.example"`} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %s: %s", want, line)
		}
	}
}
