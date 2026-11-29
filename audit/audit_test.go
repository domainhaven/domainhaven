package audit

import (
	"bytes"
	"context"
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
