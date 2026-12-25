package summary

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
)

type fakeStore struct {
	ds  model.Dataset
	err error
}

func (f fakeStore) Load(context.Context) (model.Dataset, error) { return f.ds, f.err }
func (f fakeStore) Save(context.Context, model.Dataset) error   { return nil }

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

func TestSummaryReadsTheStoreAtTheGivenTime(t *testing.T) {
	t.Parallel()
	// Arrange
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	expires := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	ds := model.Dataset{Domains: []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: &expires}}}
	s := &Service{Store: fakeStore{ds: ds}, Now: func() time.Time { return now }}

	// Act
	got, err := s.Summary(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got.Domains != 1 || got.ExpiringSoon != 1 || got.NextExpiry == nil || got.NextExpiry.DaysLeft != 5 {
		t.Errorf("summary = %+v", got)
	}
}

func TestSummaryReturnsStoreErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	s := &Service{Store: fakeStore{err: errors.New("boom")}}

	// Act
	_, err := s.Summary(context.Background())

	// Assert
	if err == nil {
		t.Error("store error not returned")
	}
}

func TestKeyResetIsAuditedAndTakesEffect(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recordingAudit{}
	s := &Service{Keys: NewKeys(t.TempDir(), nil), Audit: rec}
	old, err := s.Key(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Act
	fresh, err := s.ResetKey(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.CheckKey(context.Background(), old); ok {
		t.Error("old key still valid")
	}
	if ok, _ := s.CheckKey(context.Background(), fresh); !ok {
		t.Error("new key not valid")
	}
	if len(rec.events) != 1 || rec.events[0].Action != AuditReset || rec.events[0].Outcome != audit.OutcomeSuccess || len(rec.events[0].Detail) != 0 {
		t.Errorf("events = %+v", rec.events)
	}
}

func TestKeysLiveInSummaryJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, KeyFile), []byte(`{"schema_version":1,"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewKeys(dir, nil).Token()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "summary.json: invalid token; run domainhaven summary-key-reset") {
		t.Errorf("err = %v", err)
	}
}
