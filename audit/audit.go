// Package audit hält fest, was DomainHaven tut, etwa jeden Sync-Lauf. Die
// Standardimplementierung schreibt strukturierte Logzeilen mit slog.
package audit

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/domainhaven/domainhaven/logsafe"
)

// Outcome ist das Ergebnis einer Aktion.
type Outcome string

const (
	OutcomeSuccess Outcome = "success"
	OutcomeFailure Outcome = "failure"
)

// Event ist ein Eintrag im Audit-Log. Detail darf keine Geheimnisse enthalten.
type Event struct {
	Time    time.Time
	Action  string
	Outcome Outcome
	Account string
	Detail  map[string]any
}

// Emitter nimmt Audit-Ereignisse entgegen.
type Emitter interface {
	Emit(ctx context.Context, e Event)
}

// Slog schreibt Ereignisse als Logzeilen mit dem Attribut audit=true.
type Slog struct {
	Logger *slog.Logger
}

// Emit implementiert Emitter.
func (s Slog) Emit(ctx context.Context, e Event) {
	attrs := []slog.Attr{
		slog.Bool("audit", true),
		slog.String("action", logsafe.String(e.Action)),
		slog.String("outcome", logsafe.String(string(e.Outcome))),
		slog.Time("at", e.Time),
	}
	if e.Account != "" {
		attrs = append(attrs, slog.String("account", logsafe.String(e.Account)))
	}
	for _, k := range slices.Sorted(maps.Keys(e.Detail)) {
		attrs = append(attrs, slog.Attr{Key: logsafe.String(k), Value: detailValue(e.Detail[k])})
	}
	level := slog.LevelInfo
	if e.Outcome == OutcomeFailure {
		level = slog.LevelWarn
	}
	s.Logger.LogAttrs(ctx, level, "audit", attrs...)
}

// detailValue bereitet einen Wert aus Event.Detail für das Log auf. Texte
// können aus Eingaben oder Registrar-Antworten stammen (Domainnamen,
// Fehlermeldungen) und gehen deshalb durch logsafe; Zahlen, Wahrheitswerte
// und Zeiten bleiben typisiert, damit der JSON-Handler sie als solche schreibt.
func detailValue(v any) slog.Value {
	switch x := v.(type) {
	case nil:
		return slog.AnyValue(nil)
	case string:
		return slog.StringValue(logsafe.String(x))
	case error:
		return slog.StringValue(logsafe.Err(x))
	case bool:
		return slog.BoolValue(x)
	case int:
		return slog.IntValue(x)
	case int64:
		return slog.Int64Value(x)
	case float64:
		return slog.Float64Value(x)
	case time.Time:
		return slog.TimeValue(x)
	case time.Duration:
		return slog.DurationValue(x)
	default:
		return slog.StringValue(logsafe.String(fmt.Sprint(x)))
	}
}
