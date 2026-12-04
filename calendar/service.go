package calendar

import (
	"context"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/store"
)

// AuditReset ist die Aktion im Audit-Log, wenn der Link erneuert wurde.
const AuditReset = "calendar.link_renewed"

// Service liefert den Feed aus dem Bestand und verwaltet den Link.
type Service struct {
	Store  store.Store
	Tokens *Tokens
	// Days sind die Erinnerungen in Tagen vor dem Ablauf; leer heißt keine
	Days []int
	// BaseURL ist die Adresse der Oberfläche für Links; optional
	BaseURL string
	// Audit ist optional; ohne ihn steht ein neuer Link nicht im Audit-Log
	Audit audit.Emitter
	Now   func() time.Time
}

// Feed erzeugt den Kalender aus dem aktuellen Bestand.
func (s *Service) Feed(ctx context.Context) ([]byte, error) {
	ds, err := s.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	return Build(ds.Domains, Options{Days: s.Days, BaseURL: s.BaseURL, Now: s.now()}), nil
}

// Token liefert das Token des Links und erzeugt es beim ersten Aufruf.
func (s *Service) Token(context.Context) (string, error) { return s.Tokens.Token() }

// ResetToken ersetzt das Token und hält das im Audit-Log fest, ohne Token.
func (s *Service) ResetToken(ctx context.Context) (string, error) {
	token, err := s.Tokens.Reset()
	if s.Audit != nil {
		ev := audit.Event{Time: s.now(), Action: AuditReset, Outcome: audit.OutcomeSuccess}
		if err != nil {
			ev.Outcome = audit.OutcomeFailure
			ev.Detail = map[string]any{"error": err}
		}
		s.Audit.Emit(ctx, ev)
	}
	return token, err
}

// CheckToken prüft ein Token in konstanter Zeit.
func (s *Service) CheckToken(_ context.Context, token string) (bool, error) {
	return s.Tokens.Check(token)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
