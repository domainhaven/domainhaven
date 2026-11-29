// Package audit hält fest, was DomainHaven tut, etwa jeden Sync-Lauf. Die
// Standardimplementierung schreibt strukturierte Logzeilen mit slog.
package audit

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"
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
		slog.String("action", e.Action),
		slog.String("outcome", string(e.Outcome)),
		slog.Time("at", e.Time),
	}
	if e.Account != "" {
		attrs = append(attrs, slog.String("account", e.Account))
	}
	for _, k := range slices.Sorted(maps.Keys(e.Detail)) {
		v := e.Detail[k]
		attrs = append(attrs, slog.Any(k, v))
	}
	level := slog.LevelInfo
	if e.Outcome == OutcomeFailure {
		level = slog.LevelWarn
	}
	s.Logger.LogAttrs(ctx, level, "audit", attrs...)
}
