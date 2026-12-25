package calendar

import (
	"bytes"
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

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

type fakeStore struct {
	ds  model.Dataset
	err error
}

func (f fakeStore) Load(context.Context) (model.Dataset, error) { return f.ds, f.err }
func (f fakeStore) Save(context.Context, model.Dataset) error   { return nil }

func TestTokensLiveInCalendarJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()

	// Act
	if _, err := NewTokens(dir, nil).Token(); err != nil {
		t.Fatal(err)
	}

	// Assert
	if _, err := os.Stat(filepath.Join(dir, TokenFile)); err != nil {
		t.Errorf("no %s: %v", TokenFile, err)
	}
}

func TestBrokenTokenFileNamesCalendarReset(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, TokenFile), []byte(`{"schema_version":1,"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewTokens(dir, nil).Token()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "calendar.json: invalid token; run domainhaven calendar-reset") {
		t.Errorf("err = %v", err)
	}
}

func TestServiceResetIsAuditedWithoutTheToken(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recordingAudit{}
	s := &Service{Tokens: NewTokens(t.TempDir(), nil), Audit: rec}

	// Act
	token, err := s.ResetToken(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.events) != 1 || rec.events[0].Action != AuditReset || rec.events[0].Outcome != audit.OutcomeSuccess || rec.events[0].Routine {
		t.Fatalf("events = %+v", rec.events)
	}
	if len(rec.events[0].Detail) != 0 {
		t.Errorf("event carries the token: %+v", rec.events[0])
	}
	if ok, _ := s.CheckToken(context.Background(), token); !ok {
		t.Error("new token not valid")
	}
	if got, _ := s.Token(context.Background()); got != token {
		t.Errorf("Token = %q, want the new token", got)
	}
}

func TestServiceFailedResetIsAudited(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, TokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := &recordingAudit{}
	s := &Service{Tokens: NewTokens(dir, nil), Audit: rec}

	// Act
	_, err := s.ResetToken(context.Background())

	// Assert
	if err == nil {
		t.Fatal("no error")
	}
	if len(rec.events) != 1 || rec.events[0].Outcome != audit.OutcomeFailure {
		t.Errorf("events = %+v", rec.events)
	}
}

func TestServiceFeedReadsTheStore(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.Dataset{Domains: []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}}
	s := &Service{Store: fakeStore{ds: ds}, Tokens: NewTokens(t.TempDir(), nil), Days: []int{7}}

	// Act
	feed, err := s.Feed(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(feed), "UID:expiry-example-com.test@domainhaven") || !strings.Contains(string(feed), "TRIGGER:-P6DT15H") {
		t.Errorf("feed:\n%s", feed)
	}
	if _, err := (&Service{Store: fakeStore{err: errors.New("boom")}}).Feed(context.Background()); err == nil {
		t.Error("store error not returned")
	}
}

func TestServiceFeedStaysTheSameUntilThePortfolioChanges(t *testing.T) {
	t.Parallel()
	// Arrange
	now := stamp
	ds := model.Dataset{Domains: []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}}
	s := &Service{Store: fakeStore{ds: ds}, Now: func() time.Time { return now }}
	first, err1 := s.Feed(context.Background())

	// Act
	now = now.Add(time.Hour)
	same, err2 := s.Feed(context.Background())
	ds.Domains[0].Expires = at("2028-01-15T00:00:00Z")
	changed, err3 := s.Feed(context.Background())

	// Assert
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(same, first) || !strings.Contains(string(same), "DTSTAMP:20261204T101530Z") {
		t.Errorf("feed changed without a change of the portfolio:\n%s", same)
	}
	if !strings.Contains(string(changed), "DTSTAMP:20261204T111530Z") {
		t.Errorf("feed kept the old DTSTAMP after a change:\n%s", changed)
	}
}
