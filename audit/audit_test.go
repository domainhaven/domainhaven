package audit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestSlogWritesStructuredAuditLine(t *testing.T) {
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
