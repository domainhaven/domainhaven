package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNoticeStateMissingFileIsEmpty(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewNoticesJSON(t.TempDir())

	// Act
	st, err := s.LoadNoticeState(context.Background())

	// Assert
	if err != nil || st.SchemaVersion != NoticesSchemaVersion || st.Dismissed == nil || len(st.Dismissed) != 0 {
		t.Errorf("LoadNoticeState = %+v, %v", st, err)
	}
}

func TestNoticeStateRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewNoticesJSON(t.TempDir())
	at := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

	// Act
	err := s.SaveNoticeState(context.Background(), NoticeState{Dismissed: map[string]time.Time{"sync:inwx-main:never": at}})
	got, loadErr := s.LoadNoticeState(context.Background())
	emptyErr := s.SaveNoticeState(context.Background(), NoticeState{})
	empty, _ := s.LoadNoticeState(context.Background())

	// Assert
	if err != nil || loadErr != nil || !got.Dismissed["sync:inwx-main:never"].Equal(at) || got.SchemaVersion != NoticesSchemaVersion {
		t.Errorf("round trip = %+v, %v, %v", got, err, loadErr)
	}
	if emptyErr != nil || empty.Dismissed == nil {
		t.Errorf("empty state = %+v, %v", empty, emptyErr)
	}
}

func TestNoticeStateRejectsBrokenFiles(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"invalid JSON":   "{",
		"unknown schema": `{"schema_version": 9, "dismissed": {}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, NoticesFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// Act
			_, err := NewNoticesJSON(dir).LoadNoticeState(context.Background())

			// Assert
			if err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestNoticeStateWithoutDismissedIsEmpty(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, NoticesFile), []byte(`{"schema_version": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	st, err := NewNoticesJSON(dir).LoadNoticeState(context.Background())

	// Assert
	if err != nil || st.Dismissed == nil {
		t.Errorf("LoadNoticeState = %+v, %v", st, err)
	}
}

func TestNoticeStateReportsUnreadableFile(t *testing.T) {
	t.Parallel()
	// Arrange: ein Verzeichnis an Stelle der Datei
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, NoticesFile), 0o700); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewNoticesJSON(dir).LoadNoticeState(context.Background())

	// Assert
	if err == nil || errors.Is(err, ErrSchemaVersion) {
		t.Fatalf("err = %v", err)
	}
}
