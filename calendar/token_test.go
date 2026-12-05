package calendar

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
)

func TestTokenIsCreatedOnFirstUseAndThenKept(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	tokens := NewTokens(dir, nil)

	// Act
	first, err := tokens.Token()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewTokens(dir, nil).Token()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if first == "" || first != second {
		t.Errorf("tokens differ: %q, %q", first, second)
	}
	raw, err := encoding.DecodeString(first)
	if err != nil || len(raw) != tokenBytes {
		t.Errorf("token %q is not %d bytes of base64url", first, tokenBytes)
	}
	info, err := os.Stat(filepath.Join(dir, TokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestTokensDifferBetweenDataDirectories(t *testing.T) {
	a, _ := NewTokens(t.TempDir(), nil).Token()
	b, _ := NewTokens(t.TempDir(), nil).Token()
	if a == b {
		t.Error("two data directories share a token")
	}
}

func TestCheckAcceptsOnlyTheCurrentToken(t *testing.T) {
	// Arrange
	tokens := NewTokens(t.TempDir(), nil)
	before, err := tokens.Check("anything")
	if err != nil || before {
		t.Fatalf("check without a token = %v, %v; want false", before, err)
	}
	old, _ := tokens.Token()

	// Act
	fresh, err := tokens.Reset()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	cases := map[string]bool{fresh: true, old: false, "": false, fresh + "x": false, fresh[1:]: false}
	for candidate, want := range cases {
		if got, err := tokens.Check(candidate); err != nil || got != want {
			t.Errorf("Check(%q) = %v, %v; want %v", candidate, got, err, want)
		}
	}
}

func TestResetByAnotherProcessTakesEffectAtOnce(t *testing.T) {
	// Arrange: der Server und domainhaven calendar-reset teilen das Verzeichnis
	dir := t.TempDir()
	server := NewTokens(dir, nil)
	old, _ := server.Token()

	// Act
	fresh, err := NewTokens(dir, nil).Reset()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if ok, _ := server.Check(old); ok {
		t.Error("old token still valid")
	}
	if ok, _ := server.Check(fresh); !ok {
		t.Error("new token not valid")
	}
}

func TestBrokenTokenFileIsAnError(t *testing.T) {
	tests := map[string]string{
		"not json":       "{",
		"schema":         `{"schema_version":2,"token":"x"}`,
		"short token":    `{"schema_version":1,"token":"abc"}`,
		"not base64url":  `{"schema_version":1,"token":"` + strings.Repeat("+", 43) + `"}`,
		"missing token ": `{"schema_version":1}`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, TokenFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			tokens := NewTokens(dir, nil)
			if _, err := tokens.Token(); err == nil {
				t.Error("Token: no error")
			}
			if ok, err := tokens.Check("x"); err == nil || ok {
				t.Errorf("Check = %v, %v; want false and an error", ok, err)
			}
			if name == "schema" {
				_, err := tokens.Token()
				if !errors.Is(err, store.ErrSchemaVersion) {
					t.Errorf("err = %v, want ErrSchemaVersion", err)
				}
			}
		})
	}
}

func TestUnreadableTokenFileIsAnError(t *testing.T) {
	dir := t.TempDir()
	// Ein Verzeichnis an Stelle der Datei lässt sich nicht lesen
	if err := os.Mkdir(filepath.Join(dir, TokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	tokens := NewTokens(dir, nil)
	if _, err := tokens.Token(); err == nil {
		t.Error("Token: no error")
	}
	if _, err := tokens.Reset(); err == nil {
		t.Error("Reset: no error")
	}
}

func TestConcurrentFirstUseYieldsOneToken(t *testing.T) {
	tokens := NewTokens(t.TempDir(), nil)
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() { got[i], _ = tokens.Token() })
	}
	wg.Wait()
	for _, tok := range got {
		if tok != got[0] || tok == "" {
			t.Fatalf("tokens differ: %v", got)
		}
	}
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

type fakeStore struct {
	ds  model.Dataset
	err error
}

func (f fakeStore) Load(context.Context) (model.Dataset, error) { return f.ds, f.err }
func (f fakeStore) Save(context.Context, model.Dataset) error   { return nil }

func TestServiceResetIsAuditedWithoutTheToken(t *testing.T) {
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
}

func TestServiceFailedResetIsAudited(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, TokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := &recordingAudit{}
	s := &Service{Tokens: NewTokens(dir, nil), Audit: rec}
	if _, err := s.ResetToken(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if len(rec.events) != 1 || rec.events[0].Outcome != audit.OutcomeFailure {
		t.Errorf("events = %+v", rec.events)
	}
}

func TestServiceFeedReadsTheStore(t *testing.T) {
	// Arrange
	ds := model.Dataset{Domains: []model.Domain{{Name: "example.com", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}}
	s := &Service{Store: fakeStore{ds: ds}, Tokens: NewTokens(t.TempDir(), nil), Days: []int{7}}

	// Act
	feed, err := s.Feed(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(feed), "UID:expiry-example.com@domainhaven") || !strings.Contains(string(feed), "TRIGGER:-P6DT15H") {
		t.Errorf("feed:\n%s", feed)
	}
	if _, err := (&Service{Store: fakeStore{err: errors.New("boom")}}).Feed(context.Background()); err == nil {
		t.Error("store error not returned")
	}
}
