package calendar

import (
	"bytes"
	"context"
	"sync"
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

	mu sync.Mutex
	// last ist der zuletzt gelieferte Feed, lastStamp sein DTSTAMP
	last      []byte
	lastStamp time.Time
}

// Feed erzeugt den Kalender aus dem aktuellen Bestand. DTSTAMP ist der
// Zeitpunkt, zu dem sich der Inhalt zuletzt geändert hat, nicht der des
// Abrufs: so bleibt der Feed bei gleichem Bestand Byte für Byte gleich, und
// eine Kalender-App bekommt mit ihrem ETag 304. Der Aufrufer darf das
// Ergebnis nicht verändern.
func (s *Service) Feed(ctx context.Context) ([]byte, error) {
	ds, err := s.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	o := Options{Days: s.Days, BaseURL: s.BaseURL}
	s.mu.Lock()
	defer s.mu.Unlock()
	o.Now = s.lastStamp
	if s.last != nil && bytes.Equal(Build(ds.Domains, o), s.last) {
		return s.last, nil
	}
	o.Now = s.now()
	s.last, s.lastStamp = Build(ds.Domains, o), o.Now
	return s.last, nil
}

// Token liefert das Token des Links, "" wenn es noch keines gibt; erst
// ResetToken legt eines an.
func (s *Service) Token(context.Context) (string, error) { return s.Tokens.Current() }

// ResetToken ersetzt das Token und hält das im Audit-Log fest, ohne Token.
func (s *Service) ResetToken(ctx context.Context) (string, error) {
	return s.Tokens.ResetAudited(ctx, s.Audit, AuditReset)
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
