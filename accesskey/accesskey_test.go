package accesskey

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/store"
)

// testFile ist der Dateiname der Schlüssel in diesen Tests.
const testFile = "key.json"

func newFile(dir string) *File { return New(filepath.Join(dir, testFile), "key-reset", nil) }

func TestTokenIsCreatedOnFirstUseAndThenKept(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	keys := newFile(dir)

	// Act
	first, err := keys.Token()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newFile(dir).Token()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if first == "" || first != second {
		t.Errorf("tokens differ: %q, %q", first, second)
	}
	raw, err := encoding.DecodeString(first)
	if err != nil || len(raw) != keyBytes {
		t.Errorf("token %q is not %d bytes of base64url", first, keyBytes)
	}
	info, err := os.Stat(filepath.Join(dir, testFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCreatedAtComesFromTheClock(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 9, 30, 0, 0, time.FixedZone("CET", 3600))
	keys := New(filepath.Join(dir, testFile), "key-reset", func() time.Time { return now })

	// Act
	if _, err := keys.Token(); err != nil {
		t.Fatal(err)
	}

	// Assert
	data, err := os.ReadFile(filepath.Join(dir, testFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"created_at": "2026-12-15T08:30:00Z"`) {
		t.Errorf("file:\n%s", data)
	}
}

func TestTokensDifferBetweenFiles(t *testing.T) {
	t.Parallel()
	a, _ := newFile(t.TempDir()).Token()
	b, _ := newFile(t.TempDir()).Token()
	if a == b {
		t.Error("two files share a token")
	}
}

func TestCheckAcceptsOnlyTheCurrentToken(t *testing.T) {
	t.Parallel()
	// Arrange
	keys := newFile(t.TempDir())
	before, err := keys.Check("anything")
	if err != nil || before {
		t.Fatalf("check without a token = %v, %v; want false", before, err)
	}
	old, _ := keys.Token()

	// Act
	fresh, err := keys.Reset()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	cases := map[string]bool{fresh: true, old: false, "": false, fresh + "x": false, fresh[1:]: false}
	for candidate, want := range cases {
		if got, err := keys.Check(candidate); err != nil || got != want {
			t.Errorf("Check(%q) = %v, %v; want %v", candidate, got, err, want)
		}
	}
}

func TestResetByAnotherProcessTakesEffectAtOnce(t *testing.T) {
	t.Parallel()
	// Arrange: der Server und der Unterbefehl zum Erneuern teilen die Datei
	dir := t.TempDir()
	server := newFile(dir)
	old, _ := server.Token()

	// Act
	fresh, err := newFile(dir).Reset()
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
	t.Parallel()
	tests := map[string]string{
		"not json":       "{",
		"schema":         `{"schema_version":2,"token":"x"}`,
		"short token":    `{"schema_version":1,"token":"abc"}`,
		"not base64url":  `{"schema_version":1,"token":"` + strings.Repeat("+", 43) + `"}`,
		"missing token ": `{"schema_version":1}`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, testFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			keys := newFile(dir)

			// Act
			_, tokenErr := keys.Token()
			ok, checkErr := keys.Check("x")

			// Assert
			if tokenErr == nil || !strings.HasPrefix(strings.TrimPrefix(tokenErr.Error(), "parse "), testFile) {
				t.Errorf("Token: err = %v, want an error naming %s", tokenErr, testFile)
			}
			if checkErr == nil || ok {
				t.Errorf("Check = %v, %v; want false and an error", ok, checkErr)
			}
			if name == "schema" && !errors.Is(tokenErr, store.ErrSchemaVersion) {
				t.Errorf("err = %v, want ErrSchemaVersion", tokenErr)
			}
		})
	}
}

func TestInvalidTokenNamesTheResetCommand(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, testFile), []byte(`{"schema_version":1,"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := newFile(dir).Token()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "run domainhaven key-reset") {
		t.Errorf("err = %v, want the reset command", err)
	}
}

func TestUnreadableTokenFileIsAnError(t *testing.T) {
	t.Parallel()
	// Arrange: ein Verzeichnis an Stelle der Datei lässt sich nicht lesen
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, testFile), 0o700); err != nil {
		t.Fatal(err)
	}
	keys := newFile(dir)

	// Act
	_, tokenErr := keys.Token()
	_, resetErr := keys.Reset()

	// Assert
	if tokenErr == nil {
		t.Error("Token: no error")
	}
	if resetErr == nil {
		t.Error("Reset: no error")
	}
}

func TestConcurrentFirstUseYieldsOneToken(t *testing.T) {
	t.Parallel()
	keys := newFile(t.TempDir())
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() { got[i], _ = keys.Token() })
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

func TestResetAudited(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		unwritable  bool
		wantOutcome audit.Outcome
	}{
		{name: "success without the token", wantOutcome: audit.OutcomeSuccess},
		{name: "failure with the error", unwritable: true, wantOutcome: audit.OutcomeFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			if tt.unwritable {
				if err := os.Mkdir(filepath.Join(dir, testFile), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			rec := &recordingAudit{}
			keys := newFile(dir)

			// Act
			token, err := keys.ResetAudited(context.Background(), rec, "key.renewed")

			// Assert
			if (err != nil) != tt.unwritable {
				t.Fatalf("err = %v", err)
			}
			if len(rec.events) != 1 {
				t.Fatalf("events = %+v", rec.events)
			}
			ev := rec.events[0]
			if ev.Action != "key.renewed" || ev.Outcome != tt.wantOutcome || ev.Routine || ev.Time.IsZero() {
				t.Errorf("event = %+v", ev)
			}
			if tt.unwritable {
				if ev.Detail["error"] == nil {
					t.Errorf("failure without the error: %+v", ev)
				}
				return
			}
			if len(ev.Detail) != 0 {
				t.Errorf("event carries details: %+v", ev)
			}
			if ok, _ := keys.Check(token); !ok {
				t.Error("new token not valid")
			}
		})
	}
}

func TestResetAuditedWithoutEmitter(t *testing.T) {
	t.Parallel()
	// Arrange
	keys := newFile(t.TempDir())

	// Act
	token, err := keys.ResetAudited(context.Background(), nil, "key.renewed")

	// Assert
	if err != nil || token == "" {
		t.Errorf("ResetAudited = %q, %v", token, err)
	}
}

func TestCurrentCreatesNothing(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	keys := newFile(dir)

	// Act
	before, err := keys.Current()
	if err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(filepath.Join(dir, testFile))
	created, err := keys.Reset()
	if err != nil {
		t.Fatal(err)
	}
	after, err := keys.Current()

	// Assert
	if before != "" || !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("before = %q, stat = %v", before, statErr)
	}
	if err != nil || after != created {
		t.Errorf("after = %q, %v; want %q", after, err, created)
	}
}
