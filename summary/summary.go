// Package summary liefert die Kennzahlen für Dashboards wie Homepage
// (GET /api/summary) und verwaltet den Schlüssel, mit dem ein Dashboard sie
// ohne die Anmeldung der Oberfläche abfragt.
package summary

import (
	"context"
	"path/filepath"
	"time"

	"github.com/domainhaven/domainhaven/accesskey"
	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/store"
)

// KeyFile ist der Dateiname des Schlüssels im Datenverzeichnis.
const KeyFile = "summary.json"

// ResetCommand ist der Unterbefehl, der einen neuen Schlüssel erzeugt.
const ResetCommand = "summary-key-reset"

// AuditReset ist die Aktion im Audit-Log, wenn der Schlüssel erneuert wurde.
const AuditReset = "summary.key_renewed"

// NewKeys liefert die Verwaltung für dataDir/summary.json. now darf nil sein.
func NewKeys(dataDir string, now func() time.Time) *accesskey.File {
	return accesskey.New(filepath.Join(dataDir, KeyFile), ResetCommand, now)
}

// Service rechnet die Kennzahlen aus dem Bestand und verwaltet den
// Schlüssel.
type Service struct {
	Store store.Store
	Keys  *accesskey.File
	// Audit ist optional; ohne ihn steht ein neuer Schlüssel nicht im
	// Audit-Log
	Audit audit.Emitter
	Now   func() time.Time
}

// Summary rechnet die Kennzahlen aus dem aktuellen Bestand.
func (s *Service) Summary(ctx context.Context) (render.Summary, error) {
	ds, err := s.Store.Load(ctx)
	if err != nil {
		return render.Summary{}, err
	}
	return render.Summarize(ds, s.now()), nil
}

// Key liefert den Schlüssel, "" wenn es noch keinen gibt; erst ResetKey
// legt einen an.
func (s *Service) Key(context.Context) (string, error) { return s.Keys.Current() }

// ResetKey ersetzt den Schlüssel und hält das im Audit-Log fest, ohne
// Schlüssel.
func (s *Service) ResetKey(ctx context.Context) (string, error) {
	return s.Keys.ResetAudited(ctx, s.Audit, AuditReset)
}

// CheckKey prüft einen Schlüssel in konstanter Zeit.
func (s *Service) CheckKey(_ context.Context, key string) (bool, error) {
	return s.Keys.Check(key)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
