package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestNotifyStateMissingFileIsEmpty(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewNotifyJSON(t.TempDir())

	// Act
	st, err := s.LoadNotifyState(context.Background())

	// Assert
	if err != nil || st.SchemaVersion != model.NotifySchemaVersion || st.Expiry == nil || st.Accounts == nil {
		t.Errorf("LoadNotifyState = %+v, %v", st, err)
	}
}

func TestNotifyStateRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	s := NewNotifyJSON(dir)
	at := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	want := model.NotifyState{Expiry: map[string]model.ExpiryReminder{"example-com.test": {Expires: at, Days: []int{14, 30}}}}

	// Act
	err := s.SaveNotifyState(context.Background(), want)
	got, loadErr := s.LoadNotifyState(context.Background())

	// Assert
	if err != nil || loadErr != nil {
		t.Fatal(err, loadErr)
	}
	rem := got.Expiry["example-com.test"]
	if !rem.Expires.Equal(at) || !slices.Equal(rem.Days, []int{14, 30}) || got.Accounts == nil {
		t.Errorf("state = %+v", got)
	}
}

func TestNotifyStateFillsMissingMaps(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, NotifyFile), []byte(`{"schema_version": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	st, err := NewNotifyJSON(dir).LoadNotifyState(context.Background())

	// Assert
	if err != nil || st.Expiry == nil || st.Accounts == nil {
		t.Errorf("state = %+v, %v", st, err)
	}
}

func TestNotifyStateRejectsBrokenFiles(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"schema": `{"schema_version": 99}`,
		"json":   `{`,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, NotifyFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// Act
			_, err := NewNotifyJSON(dir).LoadNotifyState(context.Background())

			// Assert
			if err == nil || (name == "schema" && !errors.Is(err, ErrSchemaVersion)) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestNotifyStateReportsUnreadableAndUnwritableFiles(t *testing.T) {
	t.Parallel()
	// Arrange: ein Verzeichnis statt der Datei
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, NotifyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	s := NewNotifyJSON(dir)

	// Act
	_, loadErr := s.LoadNotifyState(context.Background())
	saveErr := NewNotifyJSON(filepath.Join(dir, "missing")).SaveNotifyState(context.Background(), model.NotifyState{})

	// Assert
	if loadErr == nil || saveErr == nil {
		t.Errorf("load = %v, save = %v", loadErr, saveErr)
	}
}
